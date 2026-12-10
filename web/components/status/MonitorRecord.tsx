"use client";

import { useEffect, useRef, useState } from "react";
import { heldStill, onLetGo } from "@/lib/still";
import { plural } from "@/lib/format";
import { COVERAGE, type Incident, type MonitorDay, type MonitorHistory } from "@/lib/status/historyModel";
import { minutes } from "@/lib/status/model";
import s from "./Status.module.css";
import { StateCard } from "@/components/states/StateCard";

/** How often an open page reads the record again: it changes at most every five minutes, or every half minute while
 * some days' counts are still to come. */
const REREAD_MS = 5 * 60_000;
const UNREAD_MS = 30_000;
/** A render older than this is read again at once: the page may come from a cache that kept it since. */
const OLD_MS = 60_000;

const dayLabel = (day: string, weekday = true) =>
  new Date(`${day}T00:00:00Z`).toLocaleDateString("en-US", { ...(weekday ? { weekday: "short" } : {}), month: "short", day: "numeric", timeZone: "UTC" });
const when = (iso: string) => `${dayLabel(iso.slice(0, 10), false)}, ${iso.slice(11, 16)} UTC`;

function dayText(d: MonitorDay, first?: string): string {
  const date = dayLabel(d.day);
  if (d.tone === "unread" && !d.failed) return `${date}: not read from GitHub yet`;
  if (first && d.day < first.slice(0, 10) && !d.runs) return `${date}: before the monitor's first run in the record`;
  const runs =
    d.runs === undefined
      ? plural(d.failed, "failed run")
      : d.runs === 0
        ? "the monitor didn't run"
        : `${plural(d.runs, "run")}, ${d.failed ? `${d.failed} failed` : "all passed"}`;
  const inc = d.failingMin ? `; failing ${minutes(d.failingMin)} (${d.incidents.map((n) => `incident #${n}`).join(", ")})` : "";
  return `${date}: ${runs}${inc}`;
}

/**
 * A bar per day, one control: arrow keys, Home and End move along the days, and a pointer picks the day under it,
 * which the line below the bars describes. A mouse drags along the days; a finger taps one or slides sideways, and a
 * vertical swipe scrolls the page as anywhere else.
 */
function Days({ days, first }: { days: MonitorDay[]; first?: string }) {
  const [sel, setSel] = useState(days.length - 1);
  const box = useRef<HTMLDivElement>(null);
  const touch = useRef<{ id: number; x: number; y: number } | null>(null);
  const at = (i: number) => Math.max(0, Math.min(days.length - 1, i));
  const pick = (x: number) => {
    const r = box.current?.getBoundingClientRect();
    if (r && r.width > 0) setSel(at(Math.floor(((x - r.left) / r.width) * days.length)));
  };
  const keys: Record<string, (i: number) => number> = {
    ArrowLeft: (i) => i - 1,
    ArrowDown: (i) => i - 1,
    ArrowRight: (i) => i + 1,
    ArrowUp: (i) => i + 1,
    PageDown: (i) => i - 7,
    PageUp: (i) => i + 7,
    Home: () => 0,
    End: () => days.length - 1,
  };
  const d = days[at(sel)];
  return (
    <div className={s.days}>
      <div
        ref={box}
        className={s.bars}
        role="slider"
        tabIndex={0}
        aria-label="A day of the monitor's record"
        aria-valuemin={0}
        aria-valuemax={days.length - 1}
        aria-valuenow={at(sel)}
        aria-valuetext={dayText(d, first)}
        onKeyDown={(e) => {
          const f = Object.hasOwn(keys, e.key) ? keys[e.key] : undefined;
          if (!f) return;
          e.preventDefault();
          setSel((i) => at(f(i)));
        }}
        onPointerDown={(e) => {
          if (e.pointerType !== "mouse") {
            touch.current = { id: e.pointerId, x: e.clientX, y: e.clientY };
            return;
          }
          e.currentTarget.setPointerCapture(e.pointerId);
          pick(e.clientX);
        }}
        onPointerMove={(e) => {
          const t = touch.current;
          if (t?.id === e.pointerId ? Math.abs(e.clientX - t.x) > Math.abs(e.clientY - t.y) : e.pointerType === "mouse" && e.currentTarget.hasPointerCapture(e.pointerId)) pick(e.clientX);
        }}
        onPointerUp={(e) => {
          if (touch.current?.id !== e.pointerId) return;
          touch.current = null;
          pick(e.clientX);
        }}
        onPointerCancel={() => {
          touch.current = null;
        }}
      >
        {days.map((x, i) => (
          <span key={x.day} className={`${s.bar} ${s[x.tone]}${i === at(sel) ? ` ${s.picked}` : ""}`} />
        ))}
      </div>
      <div className={s.axis} aria-hidden="true">
        <span>{dayLabel(days[0].day, false)}</span>
        <span>Today</span>
      </div>
      <p className={s.readout} aria-hidden="true">
        <span className={`${s.readDot} ${s[d.tone]}`} />
        {dayText(d, first)}
      </p>
    </div>
  );
}

function IncidentCard({ i }: { i: Incident }) {
  return (
    <li className={`card ${s.incident} ${i.closed ? s.warn : s.bad}`}>
      <div className={s.incHead}>
        <span className={s.incState}>{i.closed ? "Resolved" : "Open now"}</span>
        <h4>{dayLabel(i.opened.slice(0, 10), false)}: the site failed the monitor&apos;s checks</h4>
        <a href={i.url} className={s.incLink}>
          Issue #{i.number} →
        </a>
      </div>
      <p className={s.incWhen}>
        Opened {when(i.opened)} · {i.closed ? `closed ${when(i.closed)}, after ${minutes(i.minutes)}` : `open for ${minutes(i.minutes)}`}
        {i.runs > 0 && ` · ${plural(i.runs, "failed run")}`}
      </p>
      {(i.checks || i.failed.length > 0 || i.note) && (
        <div className={s.incWhat}>
          <p>
            {i.checks
              ? `What failed: ${i.checks.failed} of ${i.checks.total} checks, in the issue's last report.`
              : "What failed, in the issue's last report:"}
          </p>
          {i.failed.length > 0 && (
            <ul>
              {i.failed.map((f, k) => (
                <li key={k}>
                  <code>{f.what}</code> {f.why}
                </li>
              ))}
              {i.more > 0 && <li>and {plural(i.more, "more check")}</li>}
            </ul>
          )}
          {i.note && <p>{i.note}</p>}
        </div>
      )}
    </li>
  );
}

const partial = (h: MonitorHistory) => h.ok && h.days.some((d) => d.tone === "unread");

/**
 * The production monitor's last 30 days, as the page rendered them, read again from the history route every five
 * minutes while the page is open (every half minute while some days are still to come), and at once when the render
 * had none, an earlier copy, or is more than a minute old.
 */
export function MonitorRecord({ initial }: { initial: MonitorHistory }) {
  const [h, setH] = useState(initial);
  const shown = useRef(initial);
  useEffect(() => {
    shown.current = h;
  }, [h]);
  useEffect(() => {
    let stopped = false;
    let last = Date.now();
    const read = async () => {
      last = Date.now();
      try {
        const r = await fetch("/api/status/history");
        const next = (await r.json()) as MonitorHistory;
        if (!stopped) setH((cur) => (next.ok || !cur.ok ? next : cur));
      } catch {}
    };
    if (!initial.ok || initial.stale || Date.now() - Date.parse(initial.at) > OLD_MS) void read();
    const due = () => {
      if (document.visibilityState === "visible" && !heldStill() && Date.now() - last >= (partial(shown.current) ? UNREAD_MS : REREAD_MS)) void read();
    };
    const id = setInterval(due, UNREAD_MS);
    const letGo = onLetGo(due);
    return () => {
      stopped = true;
      clearInterval(id);
      letGo();
    };
  }, [initial]);

  if (!h.ok)
    return (
      <StateCard kind="partial" eyebrow="Not read" as="h3" title="The monitor's record isn't available" foot={COVERAGE}>
        <p>{h.error}. The checks above don&apos;t wait for it: without it, the site&apos;s row goes by this page&apos;s render alone.</p>
      </StateCard>
    );

  const failing = h.incidents.reduce((m, i) => m + i.minutes, 0);
  const ev = h.byEvent;
  const how = [
    ev.deploy && `${ev.deploy.toLocaleString("en-US")} after deploys`,
    ev.hand && `${ev.hand.toLocaleString("en-US")} by hand`,
    ev.schedule ? `${ev.schedule.toLocaleString("en-US")} on its schedule` : "none on its schedule",
    ev.other && `${ev.other.toLocaleString("en-US")} otherwise`,
  ].filter(Boolean);
  return (
    <>
      <div className={s.recordHead}>
        <dl className={s.figures}>
          <div>
            <dt>runs</dt>
            <dd>{h.total.toLocaleString("en-US")}</dd>
          </div>
          <div className={h.failed ? s.bad : undefined}>
            <dt>failed</dt>
            <dd>{h.failed.toLocaleString("en-US")}</dd>
          </div>
          <div className={h.incidents.length ? s.warn : undefined}>
            <dt>{h.incidents.length === 1 ? "incident" : "incidents"}</dt>
            <dd>{h.incidents.length}</dd>
          </div>
          <div>
            <dt>failing in all</dt>
            <dd>{failing ? minutes(failing) : "none"}</dd>
          </div>
        </dl>
      </div>
      <div className={`card ${s.record}`}>
        <Days days={h.days} first={h.first} />
        <ul className={s.legend} aria-label="What a bar's colour means">
          <li className={s.ok}>every run passed</li>
          <li className={s.warn}>failed for under an hour</li>
          <li className={s.bad}>failed an hour or more</li>
          <li className={s.none}>the monitor didn&apos;t run</li>
          {h.days.some((d) => d.tone === "unread") && <li className={s.unread}>not read yet</li>}
        </ul>
        {h.latest.length > 0 && (
          <div className={s.latest}>
            <p className={s.latestLabel}>The newest {plural(h.latest.length, "run")}, oldest first</p>
            <div
              className={s.runDots}
              role="img"
              aria-label={`The newest ${plural(h.latest.length, "run")}: ${h.latest.filter((r) => r.passed).length} passed, ${h.latest.filter((r) => !r.passed).length} didn't. The newest ${h.latest.at(-1)!.passed ? "passed" : "didn't pass"}, ${when(h.latest.at(-1)!.at)}.`}
            >
              {h.latest.map((r) => (
                <span key={r.url} className={r.passed ? s.ok : s.bad} title={`${when(r.at)} · ${r.event === "deploy" ? "after a deploy" : r.event === "schedule" ? "on schedule" : r.event === "hand" ? "by hand" : "run"} · ${r.passed ? "passed" : "failed"}`} />
              ))}
            </div>
          </div>
        )}
      </div>

      <h3 className={s.subhead}>Incidents</h3>
      {h.incidents.length ? (
        <ol className={s.incidents}>
          {h.incidents.map((i) => (
            <IncidentCard key={i.number} i={i} />
          ))}
        </ol>
      ) : (
        <p className={s.note}>
          No incident was recorded in these 30 days. The monitor opens an issue the first time a check fails and closes it when every
          check passes again; it opened none.
        </p>
      )}

      <div className={s.coverage}>
        <p>{COVERAGE}</p>
        <p>
          In these 30 days it ran {plural(h.total, "time")}
          {h.read < h.total ? `; of the newest ${h.read.toLocaleString("en-US")}, which say what started them` : ""}: {how.join(", ")}.
          {h.first && h.first.slice(0, 10) > h.since && ` Its record here starts ${when(h.first)}, its first run in the window; the days before have nothing to show.`}{" "}
          A day the monitor didn&apos;t run says nothing either way.
        </p>
        {h.partial && <p>{h.partial}</p>}
        {h.stale && (
          <p>
            Shown as read {when(h.at)}: {h.stale}.
          </p>
        )}
      </div>
    </>
  );
}
