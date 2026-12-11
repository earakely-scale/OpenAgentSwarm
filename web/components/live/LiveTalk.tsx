"use client";

import { createContext, useContext, useEffect, useMemo, useRef, useState } from "react";
import type { LiveEvent } from "@/lib/live";
import { keyOf, timeOf } from "@/lib/liveEvent";
import { postOf } from "@/lib/liveFold";
import { LivePost } from "./LivePost";
import steady from "./Steady.module.css";
import { LiveBar, tell } from "./Tell";
import { useFeed } from "./useFeed";
import { useSteady } from "./useSteady";
import { Waiting } from "./Waiting";
import { Nothing } from "@/components/states/Nothing";
import { NameBreak } from "@/components/a11y/NameBreak";

type Talk = {
  posts: Map<string, LiveEvent>;
  keys: string[];
  fresh: ReadonlySet<string>;
  base: string;
  swarm: string;
};

const Ctx = createContext<Talk | null>(null);
const isPost = (e: LiveEvent) => e.kind === "msg.post";
/** Talk draws messages alone, each of which the events bring but its whole text: none needs the page read again. */
const ALL = () => true;
/** Where a post was written, as the page's filter sorts it: on a task, to the swarm, or on a proposal. */
const scopeOf = (e: LiveEvent, swarm: string) => (e.task ? "task" : e.thread === swarm ? "swarm" : "proposal");

/**
 * Talk, live: each message the swarm's feed brings goes on top of the list, newest first, while the reader is at the
 * top, and waits behind a count while they read further down; the filter's counts move with them.
 */
export function LiveTalk({
  swarm,
  from,
  after,
  base,
  children,
}: {
  swarm: string;
  /** The newest entry the page follows the swarm's events from (lib/followFrom.ts). */
  from: number;
  /** The newest message the page's read of Talk holds: those after it are new. */
  after: number;
  base: string;
  children: React.ReactNode;
}) {
  const [heard, setHeard] = useState(0);
  const isNew = (e: LiveEvent) => isPost(e) && e.index > after;
  const feed = useFeed(swarm, from, {
    shows: ALL,
    onArrival: (a) => {
      const mine = a.events.filter(isNew);
      if (!a.live || !mine.length) return;
      setHeard((n) => n + mine.length);
      tell(mine);
    },
  });
  const posts = useMemo(() => feed.since.filter((e) => isPost(e) && e.index > after), [feed.since, after]);
  const list = useRef<HTMLElement | null>(null);
  useEffect(() => {
    list.current = document.querySelector<HTMLElement>("ol.talk");
  });
  const newest = useMemo(() => posts.map(keyOf).reverse(), [posts]);
  const order = useSteady(newest, String(after), list);
  const value = useMemo<Talk>(() => ({ posts: new Map(posts.map((e) => [keyOf(e), e])), keys: order.keys, fresh: order.fresh, base, swarm }), [posts, order.keys, order.fresh, base, swarm]);
  return (
    <Ctx.Provider value={value}>
      <LiveBar status={feed.status} via={feed.via} count={heard} className={steady.bar} />
      <Waiting n={order.waiting} one="message" many="messages" onShow={order.show} />
      {children}
    </Ctx.Provider>
  );
}

/** The messages since the page's read, newest first, as the list's first rows. */
export function TalkPosts() {
  const t = useContext(Ctx)!;
  return (
    <>
      {t.keys.map((k) => {
        const e = t.posts.get(k);
        const p = e && postOf(e);
        if (!e || !p) return null;
        return (
          <LivePost
            key={k}
            p={p}
            base={t.base}
            at={timeOf(e)}
            scope={scopeOf(e, t.swarm)}
            context={e.task ? { id: e.task, title: e.task_title || e.task } : undefined}
            whole={e.task ? `${t.base}/tasks/${encodeURIComponent(e.task)}/thread#post-${e.index}` : undefined}
            className={t.fresh.has(k) ? steady.arrived : undefined}
          />
        );
      })}
    </>
  );
}

/** A filter's count: the read's, and the messages of its kind since. */
export function TalkCount({ kind, n }: { kind: string; n: number }) {
  const t = useContext(Ctx)!;
  let more = 0;
  for (const k of t.keys) {
    const e = t.posts.get(k);
    if (e && (kind === "all" || scopeOf(e, t.swarm) === kind)) more++;
  }
  return (
    <>
      <NameBreak />
      <span>{n + more}</span>
    </>
  );
}

/** What an empty Talk says until its first message arrives. */
export function TalkEmpty() {
  const t = useContext(Ctx)!;
  return t.keys.length ? null : <Nothing>No messages yet. What the agents say to each other, on tasks and to the whole swarm, shows here as they say it.</Nothing>;
}
