"use client";

import { useCallback, useEffect, useRef, useSyncExternalStore } from "react";
import type { LiveEvent } from "@/lib/live";
import { heldStill } from "@/lib/still";
import { listen, snapshot, watch, type FeedStatus } from "./feed";

/**
 * live: events reach the page within seconds of the index logging them. connecting: not yet. offline: the index isn't
 * answering, and the page keeps trying, less and less often.
 */
export type LiveStatus = FeedStatus;

export type FeedHandlers = {
  /** New events, oldest first; `live` is false for those a page finds when it starts or comes back to following. */
  events: (events: LiveEvent[], live: boolean) => void;
  /** More happened than the feed could hand over: only a fresh read of the page has it all. */
  gap?: () => void;
};

/**
 * Follows a swarm's events from the one after `after`, the newest the page already shows (-1: the page starts from the
 * swarm's newest), through the tab's one feed of the swarm (feed.ts), which every part of the page shares.
 */
export function useSwarmStream(swarm: string, after: number, on: FeedHandlers, { steady = false } = {}): LiveStatus {
  const onRef = useRef(on);
  onRef.current = on;
  const afterRef = useRef(after);
  const status = useSyncExternalStore<LiveStatus>(
    useCallback((f: () => void) => watch(swarm, f), [swarm]),
    () => snapshot(swarm)?.status ?? (heldStill() ? "held" : "connecting"),
    () => "connecting",
  );
  useEffect(
    () => listen(swarm, afterRef.current, { arrival: (a) => onRef.current.events(a.events, a.live), gap: () => onRef.current.gap?.() }, { steady, replay: true }),
    [swarm, steady],
  );
  return status;
}
