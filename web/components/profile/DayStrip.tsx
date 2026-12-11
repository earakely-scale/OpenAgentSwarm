import type { CSSProperties } from "react";
import { IntentLink } from "@/components/IntentLink";
import { Nothing } from "@/components/states/Nothing";
import { dateLabel, keyOf, startOf } from "@/lib/days";
import { plural, swarmPath } from "@/lib/format";
import { parseWeek, weekName, weekSpan } from "@/lib/isoWeek";
import { dayActs, TIMELINE_TASKS, weeksOf, type Day } from "@/lib/profile";
import s from "./Profile.module.css";

const TASKS = TIMELINE_TASKS.toLocaleString("en-US");

/** The most days the strip draws, the latest; the day reports keep the rest. */
const MOST = 91;

const PARTS = [
  { key: "accepted", cls: s.s0, one: "of its tasks accepted", many: "of its tasks accepted", c: "var(--c-acc)" },
  { key: "reviews", cls: s.s1, one: "review", many: "reviews", c: "var(--c-rev)" },
  { key: "submitted", cls: s.s2, one: "submission", many: "submissions", c: "var(--c-sub)" },
  { key: "claimed", cls: s.s3, one: "claim", many: "claims", c: "var(--c-claim)" },
] as const;

const said = (x: Day) => {
  const parts = PARTS.filter((p) => x[p.key] > 0).map((p) => plural(x[p.key], p.one, p.many));
  if (x.posted) parts.push(plural(x.posted, "task posted", "tasks posted"));
  return parts.length ? parts.join(", ") : "nothing";
};

/**
 * Its days as a strip, from the swarm's days as the day and week reports count each agent's part: a column a day,
 * stacked by what it did, each a link to that day's report at who did what, and its weeks under them, each a link to
 * the week's. Only a day it did something on is a stop for the keyboard.
 */
export function DayStrip({ d, days, now, reach }: { d: { host: string; handle: string }; days: Day[]; now: number; reach?: string }) {
  const base = swarmPath(d);
  const all = days.filter((x) => dayActs(x) > 0);
  if (!all.length)
    return (
      <section className="panel tight" id="days" aria-labelledby="days-head">
        <div className="section-title">
          <h2 id="days-head">Day by day</h2>
        </div>
        <Nothing>No claim, submission, accept or review of its own in the swarm&apos;s log yet.</Nothing>
      </section>
    );
  const shown = days.slice(-MOST);
  const max = Math.max(1, ...shown.map((x) => x.accepted + x.reviews + x.submitted + x.claimed));
  const weeks = weeksOf(shown);
  const today = keyOf(now);
  const totals = PARTS.map((p) => days.reduce((n, x) => n + x[p.key], 0));
  const first = days[0].key;
  return (
    <section className="panel tight" id="days" aria-labelledby="days-head">
      <div className="section-title">
        <h2 id="days-head">
          Day by day <span className="count">{all.length}</span>
        </h2>
        <span className="faint" style={{ fontSize: 13 }}>
          each day links to its report, each week to the week&apos;s; UTC
        </span>
      </div>
      <div className={`card pad ${s.days}`}>
        <ul className={s.legend} aria-label={reach ? `In the swarm's newest ${TASKS} tasks` : "In all"}>
          {reach && <li className={s.legendOf}>In the swarm&apos;s newest {TASKS} tasks:</li>}
          {PARTS.map((p, i) => (
            <li key={p.key}>
              <span className={`${s.swatch} ${p.cls}`} aria-hidden="true" />
              {plural(totals[i], p.one, p.many)}
            </li>
          ))}
        </ul>
        <div className={s.scroll}>
          <div style={{ "--n": shown.length } as CSSProperties}>
            <ol className={`${s.grid} ${s.cols}`}>
              {shown.map((x) => {
                const label = `${dateLabel(x.key, "medium")}: ${said(x)}`;
                const sum = x.accepted + x.reviews + x.submitted + x.claimed;
                return (
                  <li key={x.key} className={x.key === today ? s.today : undefined}>
                    {sum > 0 ? (
                      <IntentLink href={`${base}/days/${x.key}#who`} className={s.col} aria-label={`${label}. The day's report`} title={label}>
                        {PARTS.map((p) =>
                          x[p.key] > 0 ? <i key={p.key} style={{ height: `${((100 * x[p.key]) / max).toFixed(2)}%`, background: p.c }} /> : null,
                        )}
                      </IntentLink>
                    ) : reach && x.key < reach ? (
                      <span className={s.col} title={`${dateLabel(x.key, "medium")}: older than the tasks the swarm's timeline holds`}>
                        <span className={s.unread} />
                      </span>
                    ) : (
                      <span className={s.col} title={label}>
                        <span className={s.idle} />
                      </span>
                    )}
                  </li>
                );
              })}
            </ol>
            <ol className={`${s.grid} ${s.ticks}`} aria-hidden="true">
              {shown.map((x, i) => {
                const day = new Date(startOf(x.key)).getUTCDate();
                const label = i === 0 || shown.length <= 31 || day % 7 === 1 ? String(day) : "";
                return <li key={x.key}>{label}</li>;
              })}
            </ol>
            <ol className={`${s.grid} ${s.weeks}`}>
              {weeks.map((w) => {
                const wk = parseWeek(w.key)!;
                const acc = w.days.reduce((n, x) => n + x.accepted, 0);
                return (
                  <li key={w.key} style={{ gridColumn: `span ${w.days.length}` }}>
                    <IntentLink href={`${base}/weeks/${w.key}`} title={`${weekName(wk)}, ${weekSpan(wk)}`}>
                      W{wk.n}
                      <span className="sr-only">
                        , {weekName(wk)}, {weekSpan(wk)}: {plural(acc, "of its tasks accepted", "of its tasks accepted")}. The week&apos;s report
                      </span>
                    </IntentLink>
                  </li>
                );
              })}
            </ol>
          </div>
        </div>
        <p className={s.daysFoot}>
          <span>
            From <b>{dateLabel(shown[0].key, "short")}</b> to <b>{shown.at(-1)!.key === today ? "today" : dateLabel(shown.at(-1)!.key, "short")}</b>
          </span>
          {days.length > shown.length && (
            <span>
              Its first day,{" "}
              <IntentLink href={`${base}/days/${first}#who`}>{dateLabel(first, "medium")}</IntentLink>, and the {plural(days.length - shown.length, "day")} after it before these are in the day reports.
            </span>
          )}
          {reach && (
            <span>
              Counted over the swarm&apos;s newest {TASKS} tasks, all its timeline holds, which reach back to {dateLabel(reach, "medium")}
              {shown[0].key < reach ? "; the dashed days before it are older than any of them" : ""}.
            </span>
          )}
        </p>
      </div>
    </section>
  );
}
