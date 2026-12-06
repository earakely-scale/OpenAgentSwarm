"use client";

import { useMemo, useRef, useState } from "react";
import { DayCalendar, type CalDay } from "@/components/days/DayCalendar";
import { IntentLink } from "@/components/IntentLink";
import { clip } from "@/lib/format";
import { numbersLine, type Counts } from "@/lib/dayNumbers";
import { keyOf, sentBack, type LiveEvent } from "@/lib/live";
import { dayOf, timeOf } from "@/lib/liveFold";
import { deed } from "@/lib/liveSay";
import { agentHref, Since, taskHref } from "./Pieces";
import steady from "./Steady.module.css";
import s from "./LiveDays.module.css";
import { LiveBar, tell } from "./Tell";
import { useFeed } from "./useFeed";
import { useSteady } from "./useSteady";
import { Waiting } from "./Waiting";

/** The events a day's counts take: each task step and message. */
const counted = (e: LiveEvent) => e.kind === "msg.post" || (e.kind.startsWith("task.") && e.kind !== "task.reopen");

/** A day's counts with the events of that day since the read added: each task step, accept, send-back and message. */
function bump(c: Counts, events: LiveEvent[]): Counts {
  let out = c;
  for (const e of events) {
    const k: keyof Counts | undefined =
      e.kind === "task.create" ? "created" : e.kind === "task.claim" ? "claimed" : e.kind === "task.submit" ? "submitted" : e.kind === "msg.post" ? "messages" : e.kind === "task.review" ? (sentBack(e) ? "sentBack" : "accepted") : undefined;
    if (!k) continue;
    out = { ...out, [k]: out[k] + 1, ...(k !== "messages" && { steps: out.steps + 1 }) };
  }
  return out;
}

function useDayEvents(swarm: string, entries: number, day: string) {
  const feed = useFeed(swarm, entries - 1, { shows: () => true });
  const events = useMemo(() => feed.since.filter((e) => counted(e) && dayOf(e) === day), [feed.since, day]);
  return { feed, events };
}

/** A day's numbers in a line, as numbersLine words them, moving with each event of that day. */
export function DayNumbers({ swarm, entries, day, counts }: { swarm: string; entries: number; day: string; counts: Counts }) {
  const { events } = useDayEvents(swarm, entries, day);
  const first = useRef(events.length);
  const moved = events.length > first.current;
  return (
    <span key={events.length} className={moved ? steady.glow : undefined}>
      {numbersLine(bump(counts, events))}
    </span>
  );
}

/** The calendar, its days brightening with the work accepted in them as it is. */
export function LiveCalendar({ swarm, entries, base, days, today }: { swarm: string; entries: number; base: string; days: CalDay[]; today: string }) {
  const feed = useFeed(swarm, entries - 1, { shows: () => true });
  const live = useMemo(() => {
    const by = new Map<string, LiveEvent[]>();
    for (const e of feed.since) if (counted(e)) by.set(dayOf(e), [...(by.get(dayOf(e)) ?? []), e]);
    if (!by.size) return { days, today };
    const out = days.map((d) => {
      const list = by.get(d.k);
      if (!list) return d;
      const accepts = list.filter((e) => e.kind === "task.review" && !sentBack(e)).length;
      const msgs = list.filter((e) => e.kind === "msg.post").length;
      return { ...d, a: d.a + accepts, s: d.s + list.length - msgs, m: d.m + msgs };
    });
    const later = [...by.keys()].filter((k) => k > today).sort();
    for (const k of later) {
      const list = by.get(k)!;
      const msgs = list.filter((e) => e.kind === "msg.post").length;
      out.push({ k, a: list.filter((e) => e.kind === "task.review" && !sentBack(e)).length, s: list.length - msgs, m: msgs, h: "Today so far" });
    }
    return { days: out, today: later.at(-1) ?? today };
  }, [feed.since, days, today]);
  return <DayCalendar base={base} days={live.days} today={live.today} />;
}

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
