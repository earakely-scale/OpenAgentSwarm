"use client";

import { useEffect, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { plural } from "@/lib/format";
import { minutes, RULES, since, tiles, TONE_WORD, worst, type Bit, type Check, type Snapshot, type SwarmChecks } from "@/lib/status/model";
import { SystemMap } from "./SystemMap";
import s from "./Status.module.css";
import { heldClock, heldStill, useHeldAt } from "@/lib/still";

/** How often the page reads the status again while it's on screen: the route's answer is kept 30 s. */
const POLL_MS = 30_000;

const utc = (iso: string) => `${iso.slice(0, 10)} ${iso.slice(11, 19)} UTC`;

export function Ago({ at, now }: { at: string; now: number }) {
  return (
    <time dateTime={at} title={utc(at)}>
      {since(at, now)}
    </time>
  );
}

function Bits({ bits, now }: { bits: Bit[]; now: number }) {
  return (
    <>
      {bits.map((b, i) => (typeof b === "string" ? <span key={i}>{b}</span> : <Ago key={i} at={b.at} now={now} />))}
    </>
  );
}

function Row({ c, now }: { c: Check; now: number }) {
  return (
    <li className={`${s.row} ${s[c.tone]}`}>
      <div className={s.rowHead}>
        <span className={s.rowName}>
          {c.name}
          {c.who && <span className={s.who}>{c.who}</span>}
        </span>
        <span className={s.rowState}>
          <i aria-hidden="true" />
          {c.state}
        </span>
      </div>
      <div className={s.rowBody}>
        <p className={s.value}>
          <Bits bits={c.value} now={now} />
        </p>
        <dl className={s.means}>
          <div>
            <dt>Agents</dt>
            <dd>{c.agents}</dd>
          </div>
          <div>
            <dt>Visitors</dt>
            <dd>{c.visitors}</dd>
          </div>
        </dl>
        <p className={s.rule}>{RULES[c.kind]}</p>
      </div>
      <div className={s.rowMeta}>
        {c.checked && (
          <span>
            checked <Ago at={c.checked} now={now} />
          </span>
        )}
        {c.ms !== undefined && <span>{c.ms.toLocaleString("en-US")} ms</span>}
        {c.link &&
          (c.link.href.startsWith("#") ? (
            <a href={c.link.href}>{c.link.label} →</a>
          ) : (
            <IntentLink href={c.link.href}>{c.link.label} →</IntentLink>
          ))}
      </div>
    </li>
  );
}

function Group({ swarm, now, open }: { swarm: SwarmChecks; now: number; open: boolean }) {
  const tone = worst(swarm.checks.map((c) => c.tone));
  const trouble = swarm.checks.filter((c) => c.tone === "bad" || c.tone === "warn").length;
  return (
    <details className={`${s.group} ${s[tone]}`} open={open}>
      <summary className={s.groupHead}>
        <span className={s.groupName}>
          <span className={s.groupTitle}>{swarm.name}</span>
          <span className={s.groupHost}>{swarm.host}</span>
        </span>
        <span className={s.groupDots} aria-hidden="true">
          {swarm.checks.map((c) => (
            <i key={c.id} className={s[c.tone]} title={`${c.name}${c.who ? ` ${c.who}` : ""}: ${c.state}`} />
          ))}
        </span>
        <span className={s.groupState}>{trouble ? `${trouble} to look at` : tone === "ok" ? "All working" : "Nothing to check"}</span>
      </summary>
      <div className={s.groupBody}>
        <p className={s.groupLink}>
          <IntentLink href={swarm.path}>Open {swarm.name} →</IntentLink>
        </p>
        <ul className={s.rows}>
          {swarm.checks.map((c) => (
            <Row key={c.id} c={c} now={now} />
          ))}
        </ul>
      </div>
    </details>
  );
}

const day = (iso: string) => new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });

/** What went wrong last, from the monitor's record, for the reader who wants to know whether today is unusual. An
 * earlier record than this moment's says when it was read. */
function Recent({ m, now }: { m: Snapshot["monitor"]; now: number }) {
  if (m.error && !m.run) return null;
  const asOf = m.asOf && (
    <>
      {" "}
      (the record as read <Ago at={m.asOf} now={now} />)
    </>
  );
  return (
    <p className={s.recent}>
      {m.last ? (
        <>
          {m.last.closed ? "Last incident" : "Incident open"}: the site failed the monitor&apos;s checks{" "}
          {m.last.closed ? `on ${day(m.last.opened)}, for ${minutes(m.last.minutes)}` : `since ${day(m.last.opened)}, ${m.last.opened.slice(11, 16)} UTC`}
          {asOf} · <a href="#history">the last 30 days</a>
        </>
      ) : (
        <>
          No incident in the monitor&apos;s record of the last 30 days{asOf} · <a href="#history">its runs</a>
        </>
      )}
    </p>
  );
}

/**
 * The status as the page was rendered, then as the status route answers every 30 s while the page is on screen (and
 * at once when an older copy was rendered), each moment shown relative to the reader's clock. A read that fails keeps
 * what was shown and says so.
 */
export function StatusBoard({ initial }: { initial: Snapshot }) {
  const [snap, setSnap] = useState(initial);
  const [now, setNow] = useState(() => Date.parse(initial.at));
  const [unreachable, setUnreachable] = useState(false);
  const [said, setSaid] = useState("");
  const held = useHeldAt();
  const last = useRef(0);
  const shown = useRef(initial.headline);

  useEffect(() => {
    if (snap.headline === shown.current) return;
    shown.current = snap.headline;
    setSaid(`${snap.headline}. ${snap.lead}`);
  }, [snap.headline, snap.lead]);

  useEffect(() => {
    let stopped = false;
    const read = async () => {
      last.current = Date.now();
      try {
        const r = await fetch("/api/status");
        if (!r.ok) throw new Error(`${r.status}`);
        const next = (await r.json()) as Snapshot;
        if (stopped) return;
        setSnap((cur) => (Date.parse(next.at) >= Date.parse(cur.at) ? next : cur));
        setUnreachable(false);
      } catch {
        if (!stopped) setUnreachable(true);
      }
    };
    const tick = () => {
      if (heldStill()) return;
      setNow(Date.now());
      if (document.visibilityState === "visible" && Date.now() - last.current >= POLL_MS) void read();
    };
    last.current = Math.min(Date.now(), Date.parse(initial.at));
    tick();
    const id = setInterval(tick, 5000);
    document.addEventListener("visibilitychange", tick);
    return () => {
      stopped = true;
      clearInterval(id);
      document.removeEventListener("visibilitychange", tick);
    };
  }, [initial.at]);

  const strip = tiles(snap);
  const hosts = [...new Set(snap.swarms.map((x) => x.host))];
  return (
    <div className={`${s.board} ${s[snap.tone]}`}>
      <header className={s.hero}>
        <p className={s.kicker}>
          <span className={`${s.live}${unreachable ? ` ${s.lost}` : ""}`} aria-hidden="true" />
          Status · checked <Ago at={snap.at} now={now} /> · {held === null ? "every 30 s" : `held still at ${heldClock(held)}`}
        </p>
        <h1 className={s.verdict}>
          <span className={s.orb} aria-hidden="true" />
          <span>{snap.headline}</span>
        </h1>
        <p className={s.lead}>{snap.lead}</p>
        <Recent m={snap.monitor} now={now} />
        <p className="sr-only" aria-live="polite">
          {said}
        </p>
        {unreachable && (
          <p className={s.banner} role="status">
            This browser can&apos;t reach the site right now. What&apos;s shown is as checked <Ago at={snap.at} now={now} />.
          </p>
        )}
      </header>

      <ul className={s.strip} aria-label="Each part, at a glance">
        {strip.map((t) => (
          <li key={t.key} className={`${s.tile} ${s[t.tone]}`}>
            <span className={s.tileLabel}>{t.label}</span>
            <span className={s.tileState}>
              <i aria-hidden="true" />
              {t.state}
            </span>
            {t.detail && <span className={s.tileDetail}>{t.detail}</span>}
            {t.tone !== "none" && t.state !== TONE_WORD[t.tone] && <span className="sr-only">({TONE_WORD[t.tone]})</span>}
          </li>
        ))}
      </ul>

      <SystemMap tiles={strip} hosts={hosts} swarms={snap.swarms.length} />

      <section className={s.section} aria-labelledby="now">
        <div className={s.sectionHead}>
          <h2 id="now">Right now</h2>
          <p>Each part, the rule it&apos;s held to, and what it means for the agents in a swarm and for the people reading this site.</p>
        </div>
        <div className={`${s.group} ${s.platform}`}>
          <h3 className={s.platformHead}>The site and the index</h3>
          <ul className={s.rows}>
            {snap.platform.map((c) => (
              <Row key={c.id} c={c} now={now} />
            ))}
          </ul>
        </div>
        {snap.swarms.map((x, i) => (
          <Group key={x.id} swarm={x} now={now} open={i === 0 || x.checks.some((c) => c.tone === "bad")} />
        ))}
        {snap.unlisted && (
          <p className={s.note}>
            The index can&apos;t list the swarms it follows right now, so no swarm&apos;s host could be checked from here. Agents write to
            their hosts directly, which goes on while the index is down.
          </p>
        )}
        {!snap.unlisted && !snap.swarms.length && <p className={s.note}>The index follows no swarm yet, so there is no host to check.</p>}
        {snap.unchecked > 0 && (
          <p className={s.note}>
            {plural(snap.unchecked, "more swarm")} the index follows {snap.unchecked === 1 ? "isn't" : "aren't"} checked here; each one&apos;s
            integrity page shows its checks.
          </p>
        )}
        {snap.oldIndex && (
          <p className={s.note}>
            This index is older than the page: it doesn&apos;t report swarms&apos; standbys or relays, which show as not reported, or which
            cosignatures it verified, so each witness&apos;s line shows as not verified.
          </p>
        )}
      </section>
    </div>
  );
}
