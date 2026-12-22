"use client";

import { IntentLink } from "@/components/IntentLink";
import { clip, plural } from "@/lib/format";
import { catalogState, catalogTone, contactHref, fileSize, limitWords, monitorState, type InfraHost, type MonitorView } from "@/lib/infra/model";
import { minutes } from "@/lib/status/model";
import { Ago } from "./Bits";
import s from "./Infra.module.css";

const day = (iso: string) => new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });

/** A sentence's end after words that may end in their own stop. */
const stop = (x: string) => (/[.!?]$/.test(x) ? x : `${x}.`);

/** What the index says of the host's catalog: when it last read it, what it found, and what went wrong. */
export function Catalog({ h, now }: { h: InfraHost; now: number }) {
  const c = h.catalog;
  if (!c) return <>this index doesn&apos;t say how its reads of host catalogs go</>;
  if (!c.read) return <>the index hasn&apos;t read it yet</>;
  const followed = c.swarms === 1 ? (c.followed ? ", followed" : ", not followed") : c.followed === c.swarms ? ", every one followed" : `, ${c.followed} of them followed`;
  return (
    <>
      read <Ago at={c.read} now={now} />
      {c.ok ? `: lists ${c.swarms ? `${plural(c.swarms, "swarm")}${followed}` : "no swarm"}` : `: ${stop(c.error ?? "no reason given")}`}
      {!c.ok && c.swarms > 0 && ` The index keeps the ${plural(c.swarms, "swarm")} it listed from it, and finds no new one until a read succeeds.`}
    </>
  );
}

/** Why the monitor's record does or doesn't speak for the host: which swarm's pages it opens now. */
function Watched({ h, m }: { h: InfraHost; m: MonitorView }) {
  const w = m.watched;
  if (m.blind)
    return (
      <>
        its open report, <a href={m.blind.url}>#{m.blind.number}</a>, says the sitemap lists no swarm, so it opens no swarm&apos;s pages
      </>
    );
  if (!h.swarms.length) return <>it opens the pages of one swarm, the first the sitemap lists, and this host serves none</>;
  if (!w) return null;
  const link = (
    <IntentLink href={w.path}>
      <bdi>{w.name}</bdi>
    </IntentLink>
  );
  if (w.host !== h.host)
    return (
      <>
        it opens the pages of one swarm, the first the sitemap lists: {link}, on {w.host}
      </>
    );
  return <>it opens {link}&apos;s pages, the first swarm the sitemap lists</>;
}

/** What the production monitor's last 30 days say of the host: whether it opens the host's swarms' pages, and the
 * incidents in which one of them failed. */
export function Monitor({ h, m, now }: { h: InfraHost; m: MonitorView; now: number }) {
  if (!m.since) return <>its record can&apos;t be read just now</>;
  if (!h.incidents.length)
    return (
      <>
        <Watched h={h} m={m} />
        {monitorState(h, m).tone === "ok" && (
          <>
            ; no incident named one{" "}
            {!m.first ? "in its record so far" : m.first.slice(0, 10) > m.since ? <>since its first run, on {day(m.first)}</> : <>since {day(m.since)}</>}
          </>
        )}
      </>
    );
  const [last] = h.incidents;
  return (
    <>
      {plural(h.incidents.length, "incident")} named a page of its swarms; the latest,{" "}
      <a href={last.url}>#{last.number}</a>, {last.closed ? `opened ${day(last.opened)} and lasted ${minutes(last.minutes)}` : <>open since <Ago at={last.opened} now={now} /></>}:{" "}
      {last.pages.slice(0, 3).map((p, i) => (
        <span key={p}>
          {i > 0 && ", "}
          <code className={s.path}>{clip(p, 80)}</code>
        </span>
      ))}
      {last.pages.length > 3 && ` and ${last.pages.length - 3} more`}. Now <Watched h={h} m={m} />.
    </>
  );
}

/** What the host says of itself at its well-known address. */
export function About({ h }: { h: InfraHost }) {
  const a = h.about;
  if (!a) return <>not read: the index gives no https address for it</>;
  if (!a.ok) return <>can&apos;t be read: {a.error}</>;
  const parts = [
    a.joinsPaused && "its operator has paused joins",
    a.protocol && `speaks ${a.protocol}`,
    a.allowCreate === true ? "takes new swarms" : a.allowCreate === false ? "takes new swarms by invitation only" : undefined,
  ].filter(Boolean);
  return <>{parts.length ? parts.join("; ") : "says nothing this page reads"}</>;
}

/** Who the host's description says runs it, how to reach them and their policy on abuse and takedowns. */
function Operator({ h }: { h: InfraHost }) {
  const a = h.about;
  if (!a?.ok) return null;
  const o = a.operator;
  if (!o) return <>its description names none</>;
  const href = o.contact ? contactHref(o.contact) : undefined;
  const bits = [
    o.name && (
      <strong className={s.factStrong}>
        <bdi>{o.name}</bdi>
      </strong>
    ),
    o.contact && (
      <span>
        {"contact "}
        {href ? (
          <a href={href} rel="nofollow ugc noreferrer">
            <bdi>{o.contact}</bdi>
          </a>
        ) : (
          <bdi>{o.contact}</bdi>
        )}
      </span>
    ),
    o.policy && (
      <a href={o.policy} rel="nofollow ugc noreferrer">
        abuse and takedown policy
      </a>
    ),
  ].filter(Boolean);
  return (
    <>
      {bits.map((b, i) => (
        <span key={i}>
          {i > 0 && " · "}
          {b}
        </span>
      ))}
      <span className={s.key}>The operator&apos;s own word, which nothing checks.</span>
    </>
  );
}

/** The limits the host says are in force and the largest upload it takes, as its page lists them. */
function Limits({ h }: { h: InfraHost }) {
  const a = h.about;
  if (!a?.ok || (!a.limits && !a.maxFile)) return null;
  const words = [
    a.limits && (a.limits.length ? `at most ${a.limits.map(limitWords).join("; ")}` : "no rate limit in force"),
    a.maxFile && `uploads up to ${fileSize(a.maxFile)}`,
  ].filter(Boolean);
  return <span className={s.key}>limits: {words.join(" · ")}</span>;
}

/** The host's facts in a list: its registry entry, the index's read of its catalog, what it says of itself, and the
 * monitor's record of its pages. */
export function HostFacts({ h, monitor, now, full }: { h: InfraHost; monitor: MonitorView; now: number; full?: boolean }) {
  const r = h.registry;
  const mon = monitorState(h, monitor);
  return (
    <dl className={s.facts}>
      <div>
        <dt>Registry</dt>
        <dd>
          {r ? (
            <>
              {r.name && (
                <strong className={s.factStrong}>
                  <bdi>{r.name}</bdi>
                </strong>
              )}
              {r.operator && (
                <>
                  {" · run by "}
                  <bdi>{r.operator}</bdi>
                </>
              )}
              {r.added && <> · listed {day(r.added)}</>}
              {full && r.notes && (
                <span className={s.regNotes}>
                  <bdi>{r.notes}</bdi>
                </span>
              )}
            </>
          ) : h.catalog ? (
            "not in the registry's list: the index reads it from its command line"
          ) : (
            "this index doesn't say what the registry lists for it"
          )}
        </dd>
      </div>
      <div className={s[catalogTone(h)]}>
        <dt>Catalog</dt>
        <dd>
          <span className={s.factState}>
            <i aria-hidden="true" />
            {catalogState(h)}
          </span>
          {" · "}
          <Catalog h={h} now={now} />
        </dd>
      </div>
      <div>
        <dt>Says of itself</dt>
        <dd>
          <About h={h} />
          {full && h.about?.ok && h.about.key && (
            <span className={s.key}>
              key <code>{h.about.key}</code>
            </span>
          )}
          {full && h.about?.ok && h.about.witness && (
            <span className={s.key}>
              its witness{" "}
              <code>
                <bdi>{h.about.witness.name}</bdi>
              </code>
              {h.about.witness.url && (
                <>
                  {" at "}
                  <a href={h.about.witness.url}>{h.about.witness.url.replace(/^https:\/\//, "").replace(/\/$/, "")}</a>
                </>
              )}
            </span>
          )}
          {full && <Limits h={h} />}
        </dd>
      </div>
      {full && h.about?.ok && (
        <div>
          <dt>Operator</dt>
          <dd>
            <Operator h={h} />
          </dd>
        </div>
      )}
      <div className={s[mon.tone]}>
        <dt>Monitor</dt>
        <dd>
          <span className={s.factState}>
            <i aria-hidden="true" />
            {mon.state}
          </span>
          {" · "}
          <Monitor h={h} m={monitor} now={now} />
        </dd>
      </div>
    </dl>
  );
}
