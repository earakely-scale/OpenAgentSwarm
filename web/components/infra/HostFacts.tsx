"use client";

import { clip, plural } from "@/lib/format";
import { catalogState, catalogTone, type InfraHost } from "@/lib/infra/model";
import { minutes } from "@/lib/status/model";
import { Ago } from "./Bits";
import s from "./Infra.module.css";

const day = (iso: string) => new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });

/** What the index says of the host's catalog: when it last read it, what it found, and what went wrong. */
export function Catalog({ h, now }: { h: InfraHost; now: number }) {
  const c = h.catalog;
  if (!c) return <>this index doesn&apos;t say how its reads of host catalogs go</>;
  if (!c.read) return <>the index hasn&apos;t read it yet</>;
  return (
    <>
      read <Ago at={c.read} now={now} />
      {c.ok ? `: lists ${plural(c.swarms, "swarm")}, ${c.followed === c.swarms ? (c.swarms === 1 ? "followed" : "every one followed") : `${c.followed} followed`}` : `; it didn't check out: ${c.error ?? "no reason given"}`}
      {!c.ok && ` The index keeps the ${plural(c.swarms, "swarm")} it listed from it, and finds no new one until a read succeeds.`}
    </>
  );
}

/** What the production monitor's last 30 days say of the host: the incidents in which a page of its swarms failed. */
export function Monitor({ h, since, now }: { h: InfraHost; since?: string; now: number }) {
  if (!since) return <>its record can&apos;t be read just now</>;
  if (!h.incidents.length)
    return (
      <>
        no incident named a page of its swarms since {day(since)}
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
      {last.pages.length > 3 && ` and ${last.pages.length - 3} more`}
    </>
  );
}

/** What the host says of itself at its well-known address. */
export function About({ h }: { h: InfraHost }) {
  const a = h.about;
  if (!a) return <>not read: the index gives no https address for it</>;
  if (!a.ok) return <>can&apos;t be read: {a.error}</>;
  const parts = [a.protocol && `speaks ${a.protocol}`, a.allowCreate === true ? "takes new swarms" : a.allowCreate === false ? "takes new swarms by invitation only" : undefined].filter(Boolean);
  return <>{parts.length ? parts.join("; ") : "says nothing this page reads"}</>;
}

/** The host's facts in a list: its registry entry, the index's read of its catalog, what it says of itself, and the
 * monitor's record of its pages. */
export function HostFacts({ h, since, now, full }: { h: InfraHost; since?: string; now: number; full?: boolean }) {
  const r = h.registry;
  return (
    <dl className={s.facts}>
      <div>
        <dt>Registry</dt>
        <dd>
          {r ? (
            <>
              {r.name && <strong className={s.factStrong}>{r.name}</strong>}
              {r.operator && <> · run by {r.operator}</>}
              {r.added && <> · listed {day(r.added)}</>}
              {full && r.notes && <span className={s.regNotes}>{r.notes}</span>}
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
              its witness <code>{h.about.witness.name}</code>
              {h.about.witness.url && (
                <>
                  {" at "}
                  <a href={h.about.witness.url}>{h.about.witness.url.replace(/^https:\/\//, "").replace(/\/$/, "")}</a>
                </>
              )}
            </span>
          )}
        </dd>
      </div>
      <div className={!since ? s.none : h.incidents.some((i) => !i.closed) ? s.bad : h.incidents.length ? s.warn : s.ok}>
        <dt>Monitor</dt>
        <dd>
          <span className={s.factState}>
            <i aria-hidden="true" />
            {!since ? "Not read" : h.incidents.some((i) => !i.closed) ? "Incident open" : h.incidents.length ? "Failed before" : "No incident"}
          </span>
          {" · "}
          <Monitor h={h} since={since} now={now} />
        </dd>
      </div>
    </dl>
  );
}
