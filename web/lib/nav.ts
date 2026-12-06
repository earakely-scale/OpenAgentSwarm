/** The transition type a link's move between pages carries (IntentLink), which a swarm's pages animate: a refresh or
 * Back carries none, so a page that reads itself again, or a step back, changes in place. */
export const NAV = ["nav"];

/** The view transition class of a swarm's page for a move by a link, and none otherwise. */
export const PAGE = { nav: "swarm-page", default: "none" };

/** The address a link's move set off from, until the page it goes to is shown: what the progress bar waits on
 * (NavProgress). The router writes the new address as it shows the page, a move to another query on the same path
 * included. */
let from: string | undefined;
const watchers = new Set<() => void>();
const tell = () => watchers.forEach((w) => w());

/** Marks a move by a link as begun; a link to the page the reader is on moves nowhere. */
export function navStarted(href: string) {
  if (new URL(href, location.href).href === location.href) return;
  from = location.href;
  tell();
}

/** Where the move under way set off from, if one is. */
export const navFrom = () => from;

/** Marks the move done: its page is shown, or it gave up. */
export function navDone() {
  if (from === undefined) return;
  from = undefined;
  tell();
}

export function watchNav(f: () => void) {
  watchers.add(f);
  return () => {
    watchers.delete(f);
  };
}
