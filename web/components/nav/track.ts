import type { Tracker } from "@/lib/nav";

const still = typeof window === "undefined" ? undefined : window.matchMedia("(prefers-reduced-motion: reduce)");

/** How long a move takes before it shows that it is under way, with the bar (NavProgress, whose delay moves.css
 * repeats): a quicker one shows none. A move that waits on the server, its page not yet in from a reach for its link
 * (a tap, a key, a click before the reach's fetch arrived), shows a skeleton of the page it goes to too (Pending) once
 * it has taken as long, and then its page the moment it arrives, without the fade: the reader has waited already, and
 * the fade's snapshot of the page it leaves would hold the new one back by two frames more, some 80 ms on a slow
 * phone. */
export const LATE_MS = 180;

/** How long a page fetched as the reader reached for its link answers a move to it: the router's own (next.config.ts
 * staleTimes.static). */
const REACHED_MS = 90_000;

/** A page's address as its fetch names it: its path and query, without the router's cache key. */
function page(href: string) {
  const url = new URL(href, location.href);
  url.searchParams.delete("_rsc");
  return url.pathname + url.search;
}

/** When the fetch of each page the reader reached for a link to (IntentLink) was asked for, until it arrives. */
const asked = new Map<string, number>();
/** When each of those pages arrived: a move to one in time is answered from it. */
const arrived = new Map<string, number>();
/** Each page fetch that arrives, as the browser times it: the router says nothing when a prefetch is in. */
let arrivals: PerformanceObserver | undefined;

function note(entries: PerformanceEntryList) {
  for (const e of entries as PerformanceResourceTiming[]) {
    if (e.initiatorType !== "fetch") continue;
    const at = page(e.name);
    const since = asked.get(at);
    if (since === undefined || e.startTime < since) continue;
    asked.delete(at);
    arrived.set(at, Date.now());
  }
}

function reached(href: string) {
  asked.set(page(href), performance.now());
  if (arrivals) return;
  arrivals = new PerformanceObserver((list) => note(list.getEntries()));
  arrivals.observe({ type: "resource" });
}

/** How long a move's view transition plays on once its page is shown: longer than any of a page's (moves.css). */
const PLAYED_MS = 400;
/** How long the root waits, once a fading move's page is shown, for the move's view transition to begin: a busy browser
 * readies one well after it has drawn the page (Firefox on a loaded machine, over 400 ms after), and the fade's styles
 * apply only while the root carries data-moving. */
const BEGINS_MS = 4000;

/** The address a link's move set off from, until the page it goes to is shown: what the progress bar waits on
 * (NavProgress). The router writes the new address as it shows the page, a move to another query on the same path
 * included. */
let from: string | undefined;
/** The path that move goes to. */
let to: string | undefined;
let played: number | undefined;
/** Which move is under way, and whether its view transition has begun (navBegins) and not yet ended. */
let move = 0;
let begun = false;
let playing = false;
const unmark = () => delete document.documentElement.dataset.moving;
/** Whether the move under way waits on the server and has taken LATE_MS. */
let late = false;
let lateTimer: number | undefined;
const watchers = new Set<() => void>();
const tell = () => watchers.forEach((w) => w());

/**
 * Marks a move by a link as begun; a link to the page the reader is on moves nowhere. Unless the reader asks for less
 * motion, the root carries data-moving from now until the move's view transition has played: what the moves' styles
 * (moves.css) and the swarm page's transition (PageTransition) key on, rather than the transition's types, which
 * React gives whichever transition commits first, a lazy part of the page revealed while the move waits included. A
 * move to a page whose reach hasn't arrived reads it itself, so that reach no longer answers for the page.
 */
function started(href: string) {
  const url = new URL(href, location.href);
  if (url.href === location.href) return;
  const at = page(href);
  // A fetch that arrived a moment ago may not have reached the observer yet.
  if (arrivals) note(arrivals.takeRecords());
  asked.delete(at);
  from = location.href;
  to = url.pathname;
  late = false;
  move++;
  begun = false;
  playing = false;
  window.clearTimeout(played);
  window.clearTimeout(lateTimer);
  if (!(Date.now() - (arrived.get(at) ?? -Infinity) < REACHED_MS))
    lateTimer = window.setTimeout(() => {
      late = true;
      tell();
    }, LATE_MS);
  if (!still?.matches) document.documentElement.dataset.moving = "";
  tell();
}

/** What a swarm's page installs to follow its moves (lib/nav.ts). */
export const tracker: Tracker = { reached, started };

/** Where the move under way set off from, if one is. */
export const navFrom = () => from;

/** The path the move under way goes to, if one is. */
export const navTo = () => to;

/** Whether the move under way waits on the server and has taken LATE_MS. */
export const navLate = () => late;

/** Whether a move under way is one a swarm's page fades for: one answered from what the reach fetched, or quick, for a
 * reader who doesn't ask for less motion. */
export const navFades = () => from !== undefined && !late && !still?.matches;

/** Marks the move done: its page is shown, or it gave up. The root keeps data-moving while the move's view transition
 * plays, and for a fading move whose transition hasn't begun yet, until it begins or BEGINS_MS has passed. */
export function navDone() {
  if (from === undefined) return;
  const fading = navFades() && "startViewTransition" in document;
  from = undefined;
  to = undefined;
  late = false;
  window.clearTimeout(lateTimer);
  window.clearTimeout(played);
  if (!playing) played = window.setTimeout(unmark, fading && !begun ? BEGINS_MS : PLAYED_MS);
  tell();
}

/**
 * Says that the fading move's view transition has begun (PageTransition's onUpdate), and returns what ends it, which
 * React calls once the transition has finished: from then the root takes data-moving away, once the move is done.
 */
export function navBegins() {
  const at = move;
  begun = true;
  playing = true;
  window.clearTimeout(played);
  return () => {
    if (at !== move) return;
    playing = false;
    if (from === undefined) unmark();
  };
}

/** A step through the history ends any move and changes the page in place, however soon after one. */
if (typeof window !== "undefined")
  addEventListener("popstate", () => {
    window.clearTimeout(played);
    window.clearTimeout(lateTimer);
    delete document.documentElement.dataset.moving;
    if (from === undefined) return;
    from = undefined;
    to = undefined;
    late = false;
    tell();
  });

export function watchNav(f: () => void) {
  watchers.add(f);
  return () => {
    watchers.delete(f);
  };
}
