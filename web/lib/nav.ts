import { leave } from "./leaving";

const still = typeof window === "undefined" ? undefined : window.matchMedia("(prefers-reduced-motion: reduce)");

/** How long a move takes before it shows that it is under way, with the bar (NavProgress, whose delay moves.css
 * repeats): a quicker one shows none. A move that waits on the server, its page not fetched as the reader reached for
 * its link (a tap, a key), shows a skeleton of the page it goes to too (Pending) once it has taken as long, and then
 * its page the moment it arrives, without the fade: the reader has waited already, and the fade's snapshot of the page
 * it leaves would hold the new one back by two frames more, some 80 ms on a slow phone. */
export const LATE_MS = 180;

/** How long a page fetched as the reader reached for its link answers a move to it: the router's own (next.config.ts
 * staleTimes.static). */
const REACHED_MS = 90_000;
/** When each page's address, fetched as the reader reached for a link to it (IntentLink), was asked for. */
const reached = new Map<string, number>();

/** Notes that a link's page is being fetched as the reader reaches for it, so a move to it is answered from that. */
export function navReached(href: string) {
  const url = new URL(href, location.href);
  reached.set(url.pathname + url.search, Date.now());
}

/** How long a move's view transition plays on once its page is shown: longer than any of a page's (moves.css). */
const PLAYED_MS = 400;

/** The address a link's move set off from, until the page it goes to is shown: what the progress bar waits on
 * (NavProgress). The router writes the new address as it shows the page, a move to another query on the same path
 * included. */
let from: string | undefined;
/** The path that move goes to. */
let to: string | undefined;
let played: number | undefined;
/** Whether the move under way waits on the server and has taken LATE_MS. */
let late = false;
let lateTimer: number | undefined;
const watchers = new Set<() => void>();
const tell = () => watchers.forEach((w) => w());

/**
 * Marks a move by a link as begun; a link to the page the reader is on moves nowhere. Unless the reader asks for less
 * motion, the root carries data-moving from now until the move's view transition has played: what the moves' styles
 * (moves.css) and the swarm page's transition (PageTransition) key on, rather than the transition's types, which
 * React gives whichever transition commits first, a lazy part of the page revealed while the move waits included.
 */
export function navStarted(href: string) {
  const url = new URL(href, location.href);
  if (url.href === location.href) return;
  from = location.href;
  to = url.pathname;
  late = false;
  window.clearTimeout(played);
  window.clearTimeout(lateTimer);
  const answered = Date.now() - (reached.get(url.pathname + url.search) ?? -Infinity) < REACHED_MS;
  if (!answered)
    lateTimer = window.setTimeout(() => {
      late = true;
      tell();
    }, LATE_MS);
  if (!still?.matches) document.documentElement.dataset.moving = "";
  tell();
}

/** Where the move under way set off from, if one is. */
export const navFrom = () => from;

/** The path the move under way goes to, if one is. */
export const navTo = () => to;

/** Whether the move under way waits on the server and has taken LATE_MS. */
export const navLate = () => late;

/** Whether a move under way is one a swarm's page fades for: one answered from what the reach fetched, or quick, for a
 * reader who doesn't ask for less motion. */
export const navFades = () => from !== undefined && !late && !still?.matches;

/** Marks the move done: its page is shown, or it gave up. */
export function navDone() {
  if (from === undefined) return;
  from = undefined;
  to = undefined;
  late = false;
  window.clearTimeout(lateTimer);
  played = window.setTimeout(() => delete document.documentElement.dataset.moving, PLAYED_MS);
  tell();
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

/** Moves to a page as following a link to it does, for a key that stands for one: the reader is leaving, the bar waits
 * on the page, and the move fades as a link's does. */
export function navigate(router: { push: (href: string) => void }, href: string) {
  leave();
  navStarted(href);
  router.push(href);
}
