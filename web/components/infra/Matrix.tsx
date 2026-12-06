"use client";

import { IntentLink } from "@/components/IntentLink";
import { plural } from "@/lib/format";
import { byKind, catalogLags, lags, PARTS, type Filter, type InfraHost, type InfraSwarm } from "@/lib/infra/model";
import { TONE_WORD, type Check, type Kind } from "@/lib/status/model";
import { Ago, Bits } from "./Bits";
import s from "./Infra.module.css";

const HEAD: Record<string, string> = { host: "Checkpoint", copy: "Index copy", witness: "Witnesses", standby: "Standbys", relay: "Relay", alarms: "Alarms" };

/** Checks whose words carry the moments the page is for: a checkpoint's cosignature and tick, a witness's cosignature. */
const TIMED = new Set<Kind>(["host", "witness"]);

function Cell({ checks, f, now, whole }: { checks: Check[]; f: Filter; now: number; whole?: boolean }) {
  return (
    <td className={s.cell}>
      {checks.map((c) => (
        <div key={c.id} className={`${s.check} ${s[c.tone]}${f !== "all" && !lags(c, f) ? ` ${s.quiet}` : ""}`}>
          <span className={s.checkState}>
            <i aria-hidden="true" />
            {c.state}
            {c.tone !== "none" && c.state !== TONE_WORD[c.tone] && <span className="sr-only"> ({TONE_WORD[c.tone].toLowerCase()})</span>}
          </span>
          {c.who && (c.kind === "witness" || c.kind === "standby") && (
            <span className={s.checkWho}>
              <bdi>{c.who}</bdi>
            </span>
          )}
          {c.tone !== "none" && (
            <span className={`${s.checkValue}${c.tone === "ok" && !whole && !TIMED.has(c.kind) ? ` ${s.clamp}` : ""}`}>
              <Bits bits={c.value} now={now} />
            </span>
          )}
        </div>
      ))}
    </td>
  );
}

function Row({ swarm, f, now, whole }: { swarm: InfraSwarm; f: Filter; now: number; whole?: boolean }) {
  const head = (
    <th scope="row" className={s.rowHead}>
      <IntentLink href={`${swarm.path}/integrity`} className={s.swarmLink}>
        <bdi>{swarm.name}</bdi>
      </IntentLink>
      <span className={s.rowMeta}>
        {plural(swarm.entries, "entry", "entries")}
        {swarm.lastActive && (
          <>
            {" · active "}
            <Ago at={swarm.lastActive} now={now} />
          </>
        )}
      </span>
    </th>
  );
  if (!swarm.checks)
    return (
      <tr>
        {head}
        <td colSpan={PARTS.length} className={s.unchecked}>
          {swarm.followed ? (
            <>
              Not checked here: the status checks the most recently active swarms. <IntentLink href={`${swarm.path}/integrity`}>Its integrity page</IntentLink> shows what the index checked.
            </>
          ) : swarm.join === "password" ? (
            "Not followed: it takes a password to join, so the index reads only its catalog entry and nothing of its log."
          ) : (
            "Not read yet: the index hasn't read its log since it last started, and checks it once it has."
          )}
        </td>
      </tr>
    );
  return (
    <tr>
      {head}
      {PARTS.map((k) => (
        <Cell key={k} checks={byKind(swarm, k as Kind)} f={f} now={now} whole={whole} />
      ))}
    </tr>
  );
}

/** Whether a swarm has anything the filter shows. */
export const swarmShown = (x: InfraSwarm, f: Filter) => f === "all" || (x.checks ?? []).some((c) => lags(c, f));

/**
 * A host's swarms, one row each, and every part each runs on: the checkpoint its host signs, the index's copy, its
 * witnesses, standbys and relay, and its alarms, each with the state and words of its check on the status page. This is
 * the graph's ties as a table. A working part's words, alike across swarms, take two lines unless `whole`, but for
 * those that say how fresh a checkpoint and its cosignatures are.
 */
export function Matrix({ host, f, now, id, whole }: { host: InfraHost; f: Filter; now: number; id: string; whole?: boolean }) {
  const rows = host.swarms.filter((x) => swarmShown(x, f));
  if (!host.swarms.length) return <p className={s.empty}>The index lists no swarm on this host.</p>;
  if (!rows.length)
    return (
      <p className={s.empty}>
        {f !== "all" && catalogLags(host, f) ? "Of this host, only its catalog is to look at under this filter: it doesn't check out, as its Catalog above says." : "Nothing on this host to look at under this filter."}
      </p>
    );
  return (
    <>
      <p className={s.sideways} aria-hidden="true">
        It scrolls sideways, part by part.
      </p>
      <div className={s.tableWrap} role="region" aria-labelledby={id} tabIndex={0}>
        <table className={s.matrix}>
          <caption id={id} className="sr-only">
            The swarms {host.host} serves, and each part they run on
          </caption>
          <thead>
            <tr>
              <th scope="col">Swarm</th>
              {PARTS.map((k) => (
                <th key={k} scope="col">
                  {HEAD[k]}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((x) => (
              <Row key={x.id} swarm={x} f={f} now={now} whole={whole} />
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
