/** The transition type a link's move between pages carries (IntentLink), which a swarm's pages animate: a refresh or
 * Back carries none, so a page that reads itself again, or a step back, changes in place. */
export const NAV = ["nav"];

/** The view transition class of a swarm's page for a move by a link, and none otherwise. */
export const PAGE = { nav: "swarm-page", default: "none" };
