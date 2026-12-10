"use client";

import { useEffect, useMemo, useState, type ComponentProps } from "react";
import { TimeMachine } from "@/components/TimeMachine";
import steady from "./Steady.module.css";
import { stepOf } from "./historyStep";
import { LiveBar, tell } from "./Tell";
import { useFeed } from "./useFeed";

type Props = ComponentProps<typeof TimeMachine>;
type Extend = typeof import("./historyExtend").extend;

/** The time machine draws tasks, members and messages; votes and proposals it never shows. */
const shows = () => true;

/**
 * History, live: the events since the page's read extend the story at its end, so a visitor at now stays at now and
 * sees each step land, and one in the past stays at their moment, as a fresh read of the page would leave them.
 */
export function LiveHistory({ swarm, entries, ...props }: Props & { swarm: string; entries: number }) {
  const [heard, setHeard] = useState(0);
  const feed = useFeed(swarm, entries - 1, {
    shows,
    onArrival: (a) => {
      if (!a.live) return;
      setHeard((n) => n + a.events.length);
      tell(a.events.filter((e) => stepOf(e) || e.kind === "member.join" || e.kind === "msg.post"));
    },
  });
  const since = feed.since;
  const { history, members, talk, messages, counts } = props;
  const read = useMemo(() => ({ history, members, talk, messages, counts }), [history, members, talk, messages, counts]);
  // What folds the events into the story loads with the first of them: most visits hear none.
  const [extend, setExtend] = useState<Extend>();
  useEffect(() => {
    if (since.length && !extend) void import("./historyExtend").then((m) => setExtend(() => m.extend));
  }, [since.length, extend]);
  const grown = useMemo(() => (since.length && extend ? extend({ ...read } as Props, since) : undefined), [since, read, extend]);
  return (
    <>
      <LiveBar status={feed.status} via={feed.via} count={heard} className={steady.bar} />
      <TimeMachine {...props} {...grown} />
    </>
  );
}
