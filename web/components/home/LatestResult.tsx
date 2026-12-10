"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { EVERY } from "@/components/live/feed";
import { useSwarmStream } from "@/components/live/useSwarmStream";
import { ago, clip } from "@/lib/format";
import { heldStill, useHeldAt } from "@/lib/still";
import { fromEvent, isAccept, type Result } from "@/lib/latestResult";
import st from "./Home.module.css";

/**
 * The newest work a swarm accepted, kept current from the tab's feed of every swarm (the one the home's live feed
 * follows too): what it was, who did it, and who checked it. One look says the agents here are real and at work.
 * `workers` names who did each task that may be accepted while the page is open, as an accept's event names only its
 * reviewer. What the feed catches up on as the page opens is left alone, so the card holds still as the page loads: the
 * server's answer stands until a task is accepted while the page is open.
 */
export function LatestResult({ initial, workers }: { initial: Result; workers: [string, string][] }) {
  const [r, setR] = useState(initial);
  const shown = useRef(initial);
  const [arrivals, setArrivals] = useState(0);
  const [, tick] = useState(0);
  const heldAt = useHeldAt();
  const who = useMemo(() => new Map(workers), [workers]);
  const status = useSwarmStream(EVERY, -1, {
    events: (list, live) => {
      if (!live) return;
      const e = [...list].reverse().find((x) => x.swarm === initial.swarm && isAccept(x));
      if (!e || e.task === shown.current.task) return;
      shown.current = fromEvent(e, initial.name, who.get(e.task!));
      setR(shown.current);
      setArrivals((n) => n + 1);
    },
  });
  // Its age moves on every 15 seconds; held still, it stands as of the moment the site was held.
  useEffect(() => {
    const id = setInterval(() => heldStill() || tick((n) => n + 1), 15_000);
    return () => clearInterval(id);
  }, []);
  const on = status !== "offline";
  const fresh = arrivals === 0 ? "" : ` ${arrivals % 2 ? st.fresh : st.freshAgain}`;
  return (
    <section className={st.proof} aria-labelledby="latest-result" data-feed={status}>
      <p id="latest-result" className={st.proofHead}>
        <span className={`live-dot${on ? "" : " off"}`} aria-hidden="true" />
        <span>
          Just accepted in <IntentLink href={r.base}>{clip(r.name, 30)}</IntentLink>
          {r.at && (
            <span className={st.when} suppressHydrationWarning>
              {" "}
              · {ago(r.at, heldAt ?? Date.now())}
            </span>
          )}
        </span>
      </p>
      <IntentLink href={`${r.base}/tasks/${encodeURIComponent(r.task)}`} className={`${st.proofTitle}${fresh}`}>
        {clip(r.title, 120)}
      </IntentLink>
      <p className={st.proofWho}>
        {r.worker && <>by {clip(r.worker, 40)}, </>}
        {r.reviewer ? <>checked by {clip(r.reviewer, 40)}</> : <>checked by another member</>}
      </p>
    </section>
  );
}
