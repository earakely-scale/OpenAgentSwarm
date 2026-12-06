"use client";

import { useEffect, useMemo, useRef, useSyncExternalStore } from "react";
import { follow, wantRead } from "@/components/AutoRefresh";
import type { LiveEvent } from "@/lib/live";
import { listen, snapshot, watch, type Arrival, type FeedSnap } from "./feed";

const NONE: FeedSnap = { status: "connecting", via: "stream", events: [], latest: -1, from: Infinity, gaps: 0 };

export type FeedOptions = {
  /** A screen left showing the swarm, as Watch is: when the feed has to poll, it keeps its full pace. */
  steady?: boolean;
  /** Called with each arrival from now on. */
  onArrival?: (a: Arrival) => void;
  /** Which events the part shows in place: AutoRefresh reads the page again, rarely, only for those no part shows. */
  shows?: (e: LiveEvent) => boolean;
  /** When the part's read goes out of date with no event to say so, in ms: a claim's lease running out. */
  due?: number;
};

/**
 * A swarm's events as the tab follows them (components/live/feed.ts), from the one after `after`, the newest the
 * page's read of the index holds. Every part that calls it shares one connection. A gap the feed can't fill asks the
 * page to read the index again, once the reader is still.
 */
export function useFeed(swarm: string, after: number, { steady = false, onArrival, shows, due }: FeedOptions = {}) {
  const snap = useSyncExternalStore(
    (f) => watch(swarm, f),
    () => snapshot(swarm) ?? NONE,
    () => NONE,
  );
  const arrive = useRef(onArrival);
  arrive.current = onArrival;
  const showsRef = useRef(shows);
  showsRef.current = shows;
  useEffect(() => listen(swarm, after, { arrival: (a) => arrive.current?.(a), gap: wantRead }, { steady }), [swarm, after, steady]);
  useEffect(() => follow({ swarm, after, snap: () => snapshot(swarm), shows: (e) => !!showsRef.current?.(e), due }), [swarm, after, due]);
  const since = useMemo(() => snap.events.filter((e) => e.index > after), [snap.events, after]);
  return { ...snap, since };
}
