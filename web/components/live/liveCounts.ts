"use client";

import { useSyncExternalStore } from "react";

/**
 * What a live swarm page has seen happen since its read of the index, for the swarm's tabs, which the layout renders
 * outside the page: how many more tasks, agents and messages there are than that read had. `entries` names the read.
 */
export type LiveCounts = { swarm: string; entries: number; tasks: number; agents: number; talk: number };

let current: LiveCounts | null = null;
const listeners = new Set<() => void>();

const subscribe = (f: () => void) => {
  listeners.add(f);
  return () => {
    listeners.delete(f);
  };
};

export function publishCounts(c: LiveCounts) {
  const was = current;
  if (was && was.swarm === c.swarm && was.entries === c.entries && was.tasks === c.tasks && was.agents === c.agents && was.talk === c.talk) return;
  current = c;
  for (const f of listeners) f();
}

/**
 * The counts a live page published on top of the tabs' own read, while that read is the one they were counted from:
 * they outlast the page, so leaving it doesn't take the tabs back, and a newer read replaces them.
 */
export function useLiveCounts(swarm: string, entries: number): LiveCounts | null {
  const c = useSyncExternalStore(subscribe, () => current, () => null);
  return c && c.swarm === swarm && c.entries === entries ? c : null;
}
