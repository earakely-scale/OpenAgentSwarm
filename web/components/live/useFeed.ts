"use client";

import { useCallback, useEffect, useMemo, useRef, useSyncExternalStore } from "react";
import { follow, wantRead } from "@/components/AutoRefresh";
import type { LiveEvent } from "@/lib/live";
import { heldStill } from "@/lib/still";
import { listen, snapshot, watch, type Arrival, type FeedSnap } from "./feed";

const NONE: FeedSnap = { status: "connecting", via: "stream", events: [], latest: -1, from: Infinity };
const NONE_HELD: FeedSnap = { ...NONE, status: "held" };

export type FeedOptions = {
  /** A screen left showing the swarm, as Watch is: when the feed has to poll, it keeps its full pace. */
  steady?: boolean;
  /** Called with each arrival from now on. */
  onArrival?: (a: Arrival) => void;
  /** Which events the part shows in place: AutoRefresh reads the page again, rarely, only for those no part shows. */
  shows?: (e: LiveEvent) => boolean;
  /** The events after which what the server drew beside the part would contradict it: the page is read again soon. */
  soon?: (e: LiveEvent) => boolean;
  /** When the part's read goes out of date with no event to say so, in ms (a claim's lease running out), as the events
   * so far leave it: asked again each time AutoRefresh looks. */
  due?: () => number | undefined;
};

/**
 * A swarm's events as the tab follows them (components/live/feed.ts), from the one after `after`, the newest the
 * page's read of the index holds. Every part that calls it shares one connection. A gap the feed can't fill asks the
 * page to read the index again, once the reader is still.
 */
export function useFeed(swarm: string, after: number, { steady = false, onArrival, shows, soon, due }: FeedOptions = {}) {
  const snap = useSyncExternalStore(
    useCallback((f: () => void) => watch(swarm, f), [swarm]),
    () => snapshot(swarm) ?? (heldStill() ? NONE_HELD : NONE),
    () => NONE,
  );
  const opts = useRef({ onArrival, shows, soon, due });
  opts.current = { onArrival, shows, soon, due };
  useEffect(() => listen(swarm, after, { arrival: (a) => opts.current.onArrival?.(a), gap: wantRead }, { steady }), [swarm, after, steady]);
  useEffect(
    () =>
      follow({
        swarm,
        after,
        snap: () => snapshot(swarm),
        shows: (e) => !!opts.current.shows?.(e),
        soon: (e) => !!opts.current.soon?.(e),
        due: () => opts.current.due?.(),
      }),
    [swarm, after],
  );
  const since = useMemo(() => snap.events.filter((e) => e.index > after), [snap.events, after]);
  return { ...snap, since };
}
