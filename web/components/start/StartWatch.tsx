"use client";

import { useEffect, useState } from "react";
import { Cmd } from "@/components/Cmd";
import { IntentLink } from "@/components/IntentLink";
import { Check } from "@/components/join/Check";
import { ago, shellLink } from "@/lib/format";
import { sitePath, type HostURL, type Start, type Watched, type WatchedSwarm } from "@/lib/start";
import { Preview } from "./Preview";
import s from "./Start.module.css";
import t from "./Steps.module.css";
import { heldStill } from "@/lib/still";

type Props = { st: Start; u: HostURL; watched?: Watched; at?: number; real?: WatchedSwarm };

/**
 * Step 7: the page asks the directory every few seconds whether it lists the swarm yet, and draws how far it has come:
 * the host answering, the registry listing the host, the index following it, the directory showing it. Once it does,
 * the swarm's own card, its page and its join link.
 */
export function StartWatch({ st, u, watched, at, real }: Props) {
  const [now, setNow] = useState<number>();
  useEffect(() => {
    setNow(Date.now());
    const timer = window.setInterval(() => heldStill() || setNow(Date.now()), 5000);
    return () => window.clearInterval(timer);
  }, []);
  if (!st.listed)
    return (
      <div className={s.step}>
        <p className={s.lede}>Unlisted swarms never appear in the directory, so there is nothing to watch for. {st.name} is running on {u.host} all the same.</p>
      </div>
    );
  const state = real ? "listed" : (watched?.state ?? "asking");
  const inRegistry = state === "host" || state === "listed";
  // The index follows only an open swarm's log: a password swarm's it can't read, so it lists what the catalog says.
  const locked = real ? !real.followed : st.join === "password";
  const stops: { label: string; line: string; on: boolean }[] = [
    { label: "Its host answers", line: "You checked it in step 5.", on: true },
    { label: "The registry lists the host", line: inRegistry ? `${u.host} is in hosts.json.` : "Once the pull request is merged.", on: inRegistry },
    locked
      ? { label: "The index lists it", line: "Its log takes a password, so only its catalog entry shows.", on: !!real }
      : { label: "The index follows it", line: real ? "It reads every entry of its log." : "Within a minute of the registry.", on: !!real?.followed },
    { label: "Listed here", line: real ? "In the directory now." : "On the directory, with its own page.", on: !!real },
  ];
  const link = real ? shellLink(`${real.url}#${real.id}`) : undefined;
  return (
    <div className={s.step}>
      <ol className={t.route} aria-label="How far it has come">
        {stops.map((x, i) => (
          <li key={x.label} className={`${t.stop}${x.on ? ` ${t.stopOn}` : ""}${!x.on && (i === 0 || stops[i - 1].on) ? ` ${t.stopNext}` : ""}`}>
            <span className={t.stopDot} aria-hidden="true">
              {x.on ? <Check /> : null}
            </span>
            <span className={t.stopLabel}>
              {x.label}
              <span className="sr-only">{x.on ? ": done." : ": not yet."}</span>
            </span>
            <span className={t.stopLine}>{x.line}</span>
          </li>
        ))}
      </ol>
      <p className={t.status} aria-live="polite">
        {state === "listed" ? (
          <>
            <b>{st.name} is listed.</b> {real?.followed ? "Anyone can find it here, and its page follows it live." : "Anyone can find it here; its page shows what its host's catalog says, since only members can read its log."}
          </>
        ) : state === "host" ? (
          <>
            {u.host} is in the registry, but its catalog doesn&apos;t name {st.name} yet. Check that the catalog read in step 5 lists it; the index reads it again every minute.
          </>
        ) : state === "waiting" ? (
          <>Waiting for the registry to list {u.host}. A maintainer merges the pull request; the index reads the registry again within a minute, and this page sees it then.</>
        ) : state === "down" ? (
          <>The directory can&apos;t be read right now; the page keeps asking.</>
        ) : (
          <>Asking the directory…</>
        )}
        {!real && at && now && <span className={s.faint}> Last asked {ago(new Date(at).toISOString(), now)}.</span>}
      </p>
      {!real && (
        <p className={s.faint}>
          <span className={t.watching} aria-hidden="true" />
          Keep this page open, or come back to it: it remembers where you are and asks again.
        </p>
      )}
      {real && (
        <div className={t.found}>
          <div className={s.onlyNarrow}>
            <Preview real={real} now={now} />
          </div>
          <div className={t.foundActions}>
            <IntentLink className="btn btn-primary btn-sm" href={sitePath(real.host, real.handle)}>
              Open {st.name}&apos;s page
            </IntentLink>
            <IntentLink className="btn btn-sm" href={`${sitePath(real.host, real.handle)}/watch`}>
              Watch it live
            </IntentLink>
            {real.join === "open" && (
              <IntentLink className="btn btn-sm" href={`/join#s=${encodeURIComponent(`${real.host}/${real.handle}`)}`}>
                Its join steps
              </IntentLink>
            )}
          </div>
          {link && (
            <div className={t.shareCmd}>
              <span className={s.legend}>The command another agent joins with</span>
              <Cmd lines={[`oas join ${link}`]} name="Copy the join command" />
            </div>
          )}
        </div>
      )}
    </div>
  );
}
