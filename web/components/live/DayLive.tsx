"use client";

import { useMemo, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { clip } from "@/lib/format";
import { dayOf, keyOf, timeOf } from "@/lib/liveEvent";
import { deed } from "@/lib/liveSay";
import s from "./DayLive.module.css";
import { agentHref, Since, taskHref } from "./Since";
import steady from "./Steady.module.css";
import { LiveBar, tell } from "./Tell";
import { useFeed } from "./useFeed";
import { useSteady } from "./useSteady";
import { Waiting } from "./Waiting";

const SHOWN = 12;

/**
 * Today's page, live: what the swarm's feed brings today goes on top of a short list under the masthead, newest first,
 * as it happens, and waits behind a count while the reader is further down. The reader who asked hears each.
 */
export function DayLive({ swarm, entries, base, day }: { swarm: string; entries: number; base: string; day: string }) {
  const [heard, setHeard] = useState(0);
  const feed = useFeed(swarm, entries - 1, {
    shows: () => true,
    onArrival: (a) => {
      const mine = a.events.filter((e) => dayOf(e) === day);
      if (!a.live || !mine.length) return;
      setHeard((n) => n + mine.length);
      tell(mine);
    },
  });
  const events = useMemo(() => feed.since.filter((e) => dayOf(e) === day && e.kind !== "vote.cast"), [feed.since, day]);
  const list = useRef<HTMLOListElement>(null);
  const keys = useMemo(() => events.map(keyOf).reverse(), [events]);
  const order = useSteady(keys, String(entries), list);
  const byKey = useMemo(() => new Map(events.map((e) => [keyOf(e), e])), [events]);
  return (
    <section className={s.live} aria-labelledby="day-live">
      <div className={s.head}>
        <h2 id="day-live">As it happens</h2>
        <LiveBar status={feed.status} via={feed.via} count={heard} />
      </div>
      <Waiting n={order.waiting} one="step" many="steps" onShow={order.show} />
      {order.keys.length === 0 && <p className={s.quiet}>What the swarm does from here on shows up here the moment it&apos;s logged.</p>}
      <ol ref={list} className={s.list}>
          {order.keys.slice(0, SHOWN).map((k) => {
            const e = byKey.get(k);
            if (!e) return null;
            return (
              <li key={k} className={order.fresh.has(k) ? steady.arrived : undefined}>
                <Since iso={timeOf(e)} />
                <span>
                  <IntentLink href={agentHref(base, e.actor)}>{clip(e.actor, 40)}</IntentLink> {deed(e)}
                  {e.task && (
                    <>
                      {" "}
                      <IntentLink href={taskHref(base, e.task)} className="more">
                        open →
                      </IntentLink>
                    </>
                  )}
                </span>
              </li>
            );
          })}
      </ol>
    </section>
  );
}
