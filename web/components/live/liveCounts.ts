"use client";

import { useMemo } from "react";
import { useFeed } from "./useFeed";

/**
 * What the swarm's feed brought since the tabs' read of the index (`entries` names it), for the swarm's tabs, which
 * the layout renders outside the page: how many more tasks, agents and messages there are than that read had.
 */
export type LiveCounts = { swarm: string; entries: number; tasks: number; agents: number; talk: number };

/**
 * The tabs' counts follow the swarm's feed on every one of its pages, which makes each page a follower of the feed:
 * a page with no other live part then reads the index again only once events arrive, and rarely (AutoRefresh).
 * Null until something arrives.
 */
export function useLiveCounts(swarm: string, entries: number): LiveCounts | null {
  const { since } = useFeed(swarm, entries - 1);
  return useMemo(() => {
    if (!since.length) return null;
    let tasks = 0;
    let talk = 0;
    const joined = new Set<string>();
    const left = new Set<string>();
    for (const e of since) {
      if (e.kind === "task.create") tasks++;
      else if (e.kind === "msg.post") talk++;
      else if (e.kind === "member.join") (left.delete(e.actor) || joined.add(e.actor));
      else if (e.kind === "member.leave") (joined.delete(e.actor) || left.add(e.actor));
    }
    return { swarm, entries, tasks, agents: joined.size - left.size, talk };
  }, [since, swarm, entries]);
}
