import { leave } from "./leaving";

const still = typeof window === "undefined" ? undefined : window.matchMedia("(prefers-reduced-motion: reduce)");

/** How long a move takes before it shows that it is under way, with the bar (NavProgress, whose delay moves.css
 * repeats) and a skeleton of the page it goes to (Pending): a quicker one shows neither. */
export const LATE_MS = 180;

/** How long a move's view transition plays on once its page is shown: longer than any of a page's (moves.css). */
const PLAYED_MS = 400;

/** The address a link's move set off from, until the page it goes to is shown: what the progress bar waits on
 * (NavProgress). The router writes the new address as it shows the page, a move to another query on the same path
 * included. */
let from: string | undefined;
/** The path that move goes to. */
let to: string | undefined;
let played: number | undefined;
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
  window.clearTimeout(played);
  if (!still?.matches) document.documentElement.dataset.moving = "";
  tell();
}

/** Where the move under way set off from, if one is. */
export const navFrom = () => from;

/** The path the move under way goes to, if one is. */
export const navTo = () => to;

/** Whether a move under way is one a swarm's page fades for. */
export const navFades = () => from !== undefined && !still?.matches;

/** Marks the move done: its page is shown, or it gave up. */
export function navDone() {
  if (from === undefined) return;
  from = undefined;
  to = undefined;
  played = window.setTimeout(() => delete document.documentElement.dataset.moving, PLAYED_MS);
  tell();
}

/** A step through the history ends any move and changes the page in place, however soon after one. */
if (typeof window !== "undefined")
  addEventListener("popstate", () => {
    window.clearTimeout(played);
    delete document.documentElement.dataset.moving;
    if (from === undefined) return;
    from = undefined;
    to = undefined;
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
