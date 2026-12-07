"use client";

import { useRouter } from "next/navigation";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { refresh, wantRefresh } from "@/components/AutoRefresh";
import { apply, keyOf, total, worldOf, type Counts, type HoldRow, type LiveEvent, type LiveMember, type World } from "@/lib/live";
import { unpackTasks, type PackedTasks } from "@/lib/livePack";
import type { Event } from "@/lib/types";
import { publishCounts } from "./liveCounts";
import { useSwarmStream, type LiveStatus } from "./useSwarmStream";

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

const KEEP = 500;
const SHOWN = 80;
/** How soon a page that missed events reads the index again. */
const GAP_REFRESH_MS = 1200;

/**
 * A swarm's page, live: it follows the swarm's events and applies each to the snapshot the server rendered, so counts,
 * the orbit and the feed change within seconds of something happening. What events don't carry (leases, the server's
 * lists) catches up at the layout's next scheduled read, which a page with nothing new since its snapshot skips.
 * `steady` keeps a screen left showing the swarm, as Watch is, polling at full pace however long nothing happens.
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
  children,
}: {
  swarm: string;
  /** How many entries of the log the snapshot reflects: events from this index on aren't in it. */
  entries: number;
  /** How many its hourly counts reflect, when the index says; else as many as the snapshot. */
  timed?: number;
  initial: Event[];
  /** The tasks the page holds (lib/liveProps.ts), packed (lib/livePack.ts), and the counts of all the swarm's and what
   * each agent holds of them, when those are fewer. */
  tasks: PackedTasks;
  counts?: Counts;
  holds?: HoldRow[];
  members: LiveMember[];
  steady?: boolean;
  children: React.ReactNode;
}) {
  const router = useRouter();
  const [got, setGot] = useState<LiveEvent[]>([]);
  const [fresh, setFresh] = useState<Set<string>>(() => new Set());

  const [mountedAt] = useState(() => Date.now());
  // The page's events and its snapshot are separate reads of the index, either the newer: an event the snapshot
  // lacks counts whether the live feed brought it or the page did.
  const all = useMemo(() => {
    const byIndex = new Map<number, LiveEvent>();
    for (const e of got) byIndex.set(e.index, e);
    // The index's own copy wins: it carries the time of the tick that followed the event.
    for (const e of initial) byIndex.set(e.index, { ...e, received: byIndex.get(e.index)?.received ?? mountedAt });
    return [...byIndex.values()].sort((a, b) => a.index - b.index);
  }, [got, initial, mountedAt]);
  const snapshot = useMemo(() => worldOf(unpackTasks(tasks), members, counts, holds), [tasks, members, counts, holds]);
  const since = useMemo(() => all.filter((e) => e.index >= entries), [all, entries]);
  const untimed = useMemo(() => all.filter((e) => e.index >= (timed ?? entries)), [all, timed, entries]);
  const world = useMemo(() => since.reduce(apply, snapshot), [since, snapshot]);
  const worldRef = useRef(world);
  worldRef.current = world;
  const entriesRef = useRef(entries);
  entriesRef.current = entries;

  const listeners = useRef(new Set<(a: Arrival) => void>());
  const listen = useCallback((f: (a: Arrival) => void) => {
    listeners.current.add(f);
    return () => {
      listeners.current.delete(f);
    };
  }, []);

  const behind = useRef(0);
  behind.current = since.length;
  useEffect(() => wantRefresh(() => behind.current > 0), []);
  const routerRef = useRef(router);
  routerRef.current = router;

  const onEvents = useCallback((list: LiveEvent[], live: boolean) => {
    const before = worldRef.current;
    worldRef.current = list.filter((e) => e.index >= entriesRef.current).reduce(apply, before);
    setGot((g) => [...[...list].reverse(), ...g].slice(0, KEEP));
    setFresh(new Set(list.map(keyOf)));
    for (const f of listeners.current) f({ events: list, before, live });
  }, []);
  // More happened than an answer holds: only a fresh read has it all, which a background tab puts off until it's seen.
  const gapTimer = useRef<number | undefined>(undefined);
  const missed = useRef(false);
  const catchUp = useCallback(() => {
    if (!missed.current || document.visibilityState !== "visible") return;
    missed.current = false;
    window.clearTimeout(gapTimer.current);
    gapTimer.current = window.setTimeout(() => refresh(routerRef.current), GAP_REFRESH_MS);
  }, []);
  const onGap = useCallback(() => {
    missed.current = true;
    catchUp();
  }, [catchUp]);
  useEffect(() => {
    document.addEventListener("visibilitychange", catchUp);
    return () => {
      document.removeEventListener("visibilitychange", catchUp);
      window.clearTimeout(gapTimer.current);
    };
  }, [catchUp]);

  const after = useMemo(() => initial.reduce((n, e) => Math.max(n, e.index), -1), [initial]);
  const status = useSwarmStream(swarm, after, { events: onEvents, gap: onGap }, { steady });

  const events = useMemo(() => all.slice(-SHOWN).reverse(), [all]);

  useEffect(() => {
    publishCounts({
      swarm,
      entries,
      tasks: total(world.counts) - total(snapshot.counts),
      agents: world.members.size - snapshot.members.size,
      talk: since.filter((e) => e.kind === "msg.post").length,
    });
  }, [swarm, entries, world, snapshot, since]);

  const value = useMemo<Live>(() => ({ status, events, fresh, world, since, untimed, listen }), [status, events, fresh, world, since, untimed, listen]);
  return <LiveContext.Provider value={value}>{children}</LiveContext.Provider>;
}
