"use client";

import { createContext, useCallback, useContext, useMemo, useRef, useState } from "react";
import { apply, keyOf, worldOf, type Counts, type HoldRow, type LiveEvent, type LiveMember, type LiveTask, type World } from "@/lib/live";
import type { Event } from "@/lib/types";
import type { Arrival as FeedArrival } from "./feed";
import { useFeed } from "./useFeed";
import type { LiveStatus } from "./useSwarmStream";

/** A batch of events as it arrived, with the swarm as it stood just before it, which a play-by-play words them against. */
export type Arrival = { events: LiveEvent[]; before: World; live: boolean };

type Live = {
  status: LiveStatus;
  /** Every event the page knows, newest first. */
  events: LiveEvent[];
  /** The events of the latest arrival, by key. */
  fresh: Set<string>;
  /** The swarm as the page's last read of the index had it, with every event since applied. */
  world: World;
  /** The events since that read, oldest first. */
  since: LiveEvent[];
  /** The events the read's hourly counts don't hold yet, oldest first: those after the last clock tick it had seen. */
  untimed: LiveEvent[];
  /** Calls f with each arrival from now on; returns how to stop. */
  listen: (f: (a: Arrival) => void) => () => void;
};

const LiveContext = createContext<Live | null>(null);

/** The live swarm around a component, or null outside one: a component then reads the index on its own. */
export const useLive = () => useContext(LiveContext);

const SHOWN = 80;
/** Every event a page drawn whole from the live swarm (Watch) shows in place. */
const ALL = () => true;

/**
 * A swarm's page, live: it follows the swarm's events (the tab's one feed of the swarm, feed.ts) and applies each to
 * the snapshot the server rendered, so counts, the orbit and the feed change within seconds of something happening.
 * A page drawn `whole` from the live swarm, as Watch is, reads the index again only when the feed misses events; any
 * other reads itself rarely, for its parts the server draws (AutoRefresh). `steady` keeps a screen left showing the
 * swarm, as Watch is, at full pace however long nothing happens, should the feed have to poll.
 */
export function LiveSwarm({
  swarm,
  entries,
  timed,
  initial,
  tasks,
  counts,
  holds,
  members,
  steady,
  whole,
  children,
}: {
  swarm: string;
  /** How many entries of the log the snapshot reflects: events from this index on aren't in it. */
  entries: number;
  /** How many its hourly counts reflect, when the index says; else as many as the snapshot. */
  timed?: number;
  initial: Event[];
  /** The tasks the page holds (lib/liveProps.ts), and the counts of all the swarm's and what each agent holds of them,
   * when those are fewer. */
  tasks: LiveTask[];
  counts?: Counts;
  holds?: HoldRow[];
  members: LiveMember[];
  steady?: boolean;
  whole?: boolean;
  children: React.ReactNode;
}) {
  const [fresh, setFresh] = useState<Set<string>>(() => new Set());
  const [mountedAt] = useState(() => Date.now());
  const snapshot = useMemo(() => worldOf(tasks, members, counts, holds), [tasks, members, counts, holds]);
  const after = useMemo(() => initial.reduce((n, e) => Math.max(n, e.index), entries - 1), [initial, entries]);

  const listeners = useRef(new Set<(a: Arrival) => void>());
  const listen = useCallback((f: (a: Arrival) => void) => {
    listeners.current.add(f);
    return () => {
      listeners.current.delete(f);
    };
  }, []);
  const worldRef = useRef<World>(snapshot);
  const entriesRef = useRef(entries);
  entriesRef.current = entries;
  const onArrival = useCallback((a: FeedArrival) => {
    const list = a.events;
    const before = worldRef.current;
    worldRef.current = list.filter((e) => e.index >= entriesRef.current).reduce(apply, before);
    setFresh(new Set(list.map(keyOf)));
    for (const f of listeners.current) f({ events: list, before, live: a.live });
  }, []);
  const feed = useFeed(swarm, after, { steady, onArrival, shows: whole ? ALL : undefined });

  // The page's events and its snapshot are separate reads of the index, either the newer: an event the snapshot
  // lacks counts whether the feed brought it or the page did.
  const all = useMemo(() => {
    const byIndex = new Map<number, LiveEvent>();
    for (const e of feed.since) byIndex.set(e.index, e);
    // The index's own copy wins: it carries the time of the tick that followed the event.
    for (const e of initial) byIndex.set(e.index, { ...e, received: byIndex.get(e.index)?.received ?? mountedAt });
    return [...byIndex.values()].sort((a, b) => a.index - b.index);
  }, [feed.since, initial, mountedAt]);
  const since = useMemo(() => all.filter((e) => e.index >= entries), [all, entries]);
  const untimed = useMemo(() => all.filter((e) => e.index >= (timed ?? entries)), [all, timed, entries]);
  const world = useMemo(() => since.reduce(apply, snapshot), [since, snapshot]);
  worldRef.current = world;
  const status = feed.status;
  const events = useMemo(() => all.slice(-SHOWN).reverse(), [all]);

  const value = useMemo<Live>(() => ({ status, events, fresh, world, since, untimed, listen }), [status, events, fresh, world, since, untimed, listen]);
  return <LiveContext.Provider value={value}>{children}</LiveContext.Provider>;
}
