/**
 * A swarm's events as one tab follows them: one connection per swarm however many parts of the page listen, kept
 * across the tab's moves between the swarm's pages. It reads the index's event stream through the site
 * (/v1/swarms/{id}/stream, which the index pushes each event down as it logs it); when the stream can't be had (an index
 * serving all the streams it can, one older than streams, a network that cuts them) it polls /api/live, an answer every
 * viewer shares through the CDN, and tries the stream again now and then. Either way a dropped connection is tried
 * again less and less often, a hidden tab lets go of it and catches up when it's seen again, and a part that starts
 * listening late finds what the tab has already heard.
 *
 * Every swarm page follows its feed, but only once it is up, so the connection's code (feedEngine.ts) loads as the
 * first part listens rather than with the page: the stream it opens asks for the events after the newest the page
 * holds, so nothing logged meanwhile is missed.
 */

import type { LiveEvent } from "@/lib/live";

/**
 * live: events reach the page within seconds (`via` says how). connecting: not yet. offline: neither the stream nor the
 * polls are answered, and the tab keeps trying, less and less often. held: the reader holds the site still
 * (lib/still.ts), and the tab follows nothing until they let it go, when it catches up.
 */
export type FeedStatus = "connecting" | "live" | "offline" | "held";
export type Via = "stream" | "poll";

/** A batch of events as it reached the tab, oldest first. `live` is false for those it found catching up: when it
 * connected, or came back to a tab hidden a while. */
export type Arrival = { events: LiveEvent[]; live: boolean };

export type FeedSnap = {
  status: FeedStatus;
  via: Via;
  /** Every event the tab has heard and still keeps, oldest first. */
  events: readonly LiveEvent[];
  /** The newest event's index the tab knows of, -1 before any. */
  latest: number;
  /** The oldest index the kept events answer for: an event after it the tab has, or never heard of. */
  from: number;
  /** The latest arrival, the same object until the next. */
  last?: Arrival;
};

export type Listener = { arrival?: (a: Arrival) => void; gap?: () => void };

/** Every swarm's newest events, which the index has no stream of: the feed by this key only polls. */
export const EVERY = "*";

type Engine = typeof import("./feedEngine");
let engine: Engine | undefined;
let loading: Promise<Engine> | undefined;

/** Does `use` with the engine, at once if it's loaded, else when it is; returns how to undo it, even before then. */
function withEngine(use: (e: Engine) => () => void): () => void {
  if (engine) return use(engine);
  let undo: (() => void) | undefined;
  let gone = false;
  void (loading ??= import("./feedEngine").then((m) => (engine = m))).then((e) => {
    if (!gone) undo = use(e);
  });
  return () => {
    gone = true;
    undo?.();
  };
}

/**
 * Listens to a swarm's feed (or every swarm's, EVERY) from the event after `after`, the newest the page already shows;
 * returns how to stop. The first listener opens the feed, and it closes a while after the last stops. With `replay`, a
 * listener that comes late is handed, as one arrival, what the tab already heard after `after`; one that reads the
 * feed's snapshot (useFeed) has those already.
 */
export function listen(key: string, after: number, on: Listener = {}, opts: { steady?: boolean; replay?: boolean } = {}): () => void {
  return withEngine((e) => e.listen(key, after, on, opts));
}

/** For useSyncExternalStore: calls f whenever the feed's snapshot changes, and once when the engine it waited for has
 * loaded, since what React read before then (no feed yet) may differ from the feed's snapshot by now. */
export function watch(key: string, f: () => void): () => void {
  const late = !engine;
  return withEngine((e) => {
    const undo = e.watch(key, f);
    if (late) f();
    return undo;
  });
}

export const snapshot = (key: string): FeedSnap | undefined => engine?.snapshot(key);
