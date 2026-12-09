import { leave } from "./leaving";

/** What follows the moves between a swarm's pages (components/nav/track.ts): only a swarm's page installs it
 * (NavProgress), so a move anywhere else is a plain one and the site's other pages don't load it. */
export type Tracker = { reached: (href: string) => void; started: (href: string) => void };
let tracker: Tracker | undefined;

export function setTracker(t: Tracker | undefined) {
  tracker = t;
}

/** Notes that a link's page is being fetched as the reader reaches for it (IntentLink). */
export const navReached = (href: string) => tracker?.reached(href);

/** Marks a move by a link as begun: the reader is leaving, so the page doesn't refresh itself over the move. */
export function navStarted(href: string) {
  leave();
  tracker?.started(href);
}

/** Moves to a page as following a link to it does, for a key that stands for one. */
export function navigate(router: { push: (href: string) => void }, href: string) {
  navStarted(href);
  router.push(href);
}
