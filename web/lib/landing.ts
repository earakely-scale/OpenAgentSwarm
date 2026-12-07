import { isLeaving, leave } from "./leaving";

/** Whether a read of the page that the page started itself (AutoRefresh's refresh) has yet to land. */
let landing = false;

/**
 * Marks a read the page started itself as landing, or landed. Meanwhile a navigation the browser starts (an address
 * typed, a bookmark, Reload) is the reader leaving (lib/leaving.ts): beforeunload says so then and only then, as Firefox
 * keeps no page that listens for it in its back-forward cache.
 */
export function setLanding(on: boolean) {
  if (on === landing) return;
  landing = on;
  if (on) window.addEventListener("beforeunload", leave);
  else window.removeEventListener("beforeunload", leave);
}

export const isLanding = () => landing;

/**
 * Puts the page's own address in place of the one it has (a filter, a picked agent, a moment), as replaceState does.
 * Written with the history entry's state as it is, Next's router never hears of it and nothing renders again; but a
 * read the page started itself, landing, takes the address the router knew and puts it back. While one may, the
 * router is told too, and the read gives way to the reader's address. Never while the reader is leaving the page: told
 * then, the router would give up the move to where they're going.
 */
export function replaceAddress(url: string | URL) {
  history.replaceState(landing && !isLeaving() ? null : history.state, "", url);
}
