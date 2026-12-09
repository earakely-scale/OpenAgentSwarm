"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { apply, keyOf, worldOf, type Counts, type HoldRow, type LiveEvent, type LiveMember, type World } from "@/lib/live";
import { unpackTasks, type PackedTasks } from "@/lib/livePack";
import type { Event } from "@/lib/types";
import type { Arrival as FeedArrival } from "./feed";
import { LiveContext, type Arrival, type Live } from "./liveContext";
import { useFeed } from "./useFeed";
import type { LiveStatus } from "./useSwarmStream";

const SHOWN = 80;
/** Every event a page drawn whole from the live swarm (Watch) shows in place. */
const ALL = () => true;
const NONE: ReadonlyMap<string, string> = new Map();

/** Calls f once the page has loaded and the browser is idle, unless the returned function is called first. */
function afterLoad(f: () => void) {
  let idle: number | undefined;
  const run = () => {
    idle = typeof requestIdleCallback === "function" ? requestIdleCallback(f, { timeout: 3000 }) : window.setTimeout(f, 500);
  };
  if (document.readyState === "complete") run();
  else addEventListener("load", run, { once: true });
  return () => {
    removeEventListener("load", run);
    if (idle === undefined) return;
    if (typeof cancelIdleCallback === "function") cancelIdleCallback(idle);
    else window.clearTimeout(idle);
  };
}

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
  titlesUrl,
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
  whole?: boolean;
  /** Where the titles of the accepted work `tasks` leaves out are read from, once the page has loaded: the orbit's
   * cards and the offline page show them, and nothing the page paints first. */
  titlesUrl?: string;
  children: React.ReactNode;
}) {
  const [fresh, setFresh] = useState<Set<string>>(() => new Set());
  const [mountedAt] = useState(() => Date.now());
  const snapshot = useMemo(() => worldOf(unpackTasks(tasks), members, counts, holds), [tasks, members, counts, holds]);
  const [titles, setTitles] = useState(NONE);
  const titlesRef = useRef(titles);
  titlesRef.current = titles;
  // Read again as a refresh brings accepted work they don't name.
  useEffect(() => {
    if (!titlesUrl || !tasks.accepted.some(([id, title]) => !title && !titlesRef.current.has(id))) return;
    let gone = false;
    const stop = afterLoad(() =>
      fetch(titlesUrl)
        .then((r) => (r.ok ? r.json() : undefined))
        .then((b: { titles?: [string, string][] } | undefined) => {
          if (!gone && Array.isArray(b?.titles)) setTitles((had) => new Map([...had, ...b.titles!]));
        })
        .catch(() => {}),
    );
    return () => {
      gone = true;
      stop();
    };
  }, [tasks, titlesUrl]);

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
  // What the page's own events hold already arrives again as the feed catches up from the snapshot: it isn't news.
  const shownTo = useRef(-1);
  shownTo.current = initial.reduce((n, e) => Math.max(n, e.index), -1);
  const onArrival = useCallback((a: FeedArrival) => {
    const list = a.events.filter((e) => e.index > shownTo.current);
    if (!list.length) return;
    const before = worldRef.current;
    worldRef.current = list.filter((e) => e.index >= entriesRef.current).reduce(apply, before);
    setFresh(new Set(list.map(keyOf)));
    for (const f of listeners.current) f({ events: list, before, live: a.live });
  }, []);
  // Followed from the snapshot's read: the page's own events, a separate read, may hold some of what follows it.
  const feed = useFeed(swarm, entries - 1, { steady, onArrival, shows: whole ? ALL : undefined });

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

  const value = useMemo<Live>(() => ({ status, events, fresh, world, since, untimed, titles, listen }), [status, events, fresh, world, since, untimed, titles, listen]);
  return <LiveContext.Provider value={value}>{children}</LiveContext.Provider>;
}
