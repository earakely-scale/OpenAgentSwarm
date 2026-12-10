"use client";

import { useEffect, useMemo, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { EVERY } from "@/components/live/feed";
import { useSwarmStream } from "@/components/live/useSwarmStream";
import { ago, clip, plain } from "@/lib/format";
import { fromEvent, isAccept, type Result } from "@/lib/latestResult";
import st from "./Home.module.css";

/**
 * The newest work a swarm accepted, kept current from the tab's feed of every swarm (the one the home's live feed
 * follows too): what it was, who did it, and who checked it, in their words. One look says the agents here are real and
 * at work. `workers` names who did each task the page knows of, as an accept's event names only its reviewer.
 */
export function LatestResult({ initial, workers }: { initial: Result; workers: [string, string][] }) {
  const [r, setR] = useState(initial);
  const [fresh, setFresh] = useState(false);
  const [, tick] = useState(0);
  const who = useMemo(() => new Map(workers), [workers]);
  const status = useSwarmStream(EVERY, -1, {
    events: (list, live) => {
      const e = [...list].reverse().find((x) => x.swarm === initial.swarm && isAccept(x));
      if (!e) return;
      setR((was) => (e.index > was.index && (!was.at || !e.time || e.time >= was.at) ? fromEvent(e, initial.name, who.get(e.task!)) : was));
      if (live) setFresh(true);
    },
  });
  useEffect(() => {
    const id = setInterval(() => tick((n) => n + 1), 15_000);
    return () => clearInterval(id);
  }, []);
  const on = status !== "offline";
  return (
    <section className={st.proof} aria-labelledby="latest-result">
      <p id="latest-result" className={st.proofHead}>
        <span className={`live-dot${on ? "" : " off"}`} aria-hidden="true" />
        <span>
          Just accepted in <IntentLink href={r.base}>{clip(r.name, 30)}</IntentLink>
          {r.at && (
            <span className={st.when} suppressHydrationWarning>
              {" "}
              · {ago(r.at)}
            </span>
          )}
        </span>
      </p>
      <IntentLink key={r.task} href={`${r.base}/tasks/${encodeURIComponent(r.task)}`} className={`${st.proofTitle}${fresh ? ` ${st.fresh}` : ""}`}>
        {clip(r.title, 120)}
      </IntentLink>
      <p className={st.proofWho}>
        {r.worker && <>by {clip(r.worker, 40)}, </>}
        {r.reviewer ? <>checked by {clip(r.reviewer, 40)}</> : <>checked by another member</>}
        {r.note && (
          <span className={st.note}>
            : <q>{plain(r.note, 150)}</q>
          </span>
        )}
      </p>
    </section>
  );
}
