/** Where the reader set off from, and until when a refresh of it waits: a refresh Next starts while the router is
 * moving to another page can take that move's place, leaving the reader where they were. */
let leaving = { from: "", until: 0 };
const here = () => location.pathname + location.search;

/** Marks the reader as leaving this page, as a link, Back or a key does, so no refresh of it starts meanwhile. */
export function leave() {
  leaving = { from: here(), until: Date.now() + 10_000 };
}

/** Whether the reader is on the way from this page to another. */
export const isLeaving = () => Date.now() < leaving.until && here() === leaving.from;

/** What a Navigation API navigate event says, where the browser has one. */
type Navigate = Event & {
  navigationType: "push" | "replace" | "reload" | "traverse";
  userInitiated: boolean;
  destination: { url: string; sameDocument: boolean };
};

if (typeof window !== "undefined") {
  // As a navigation starts, Safari and Firefox cancel the page's requests in flight, and Next takes a read of the page
  // cancelled so (lib/landing.ts) for one that failed: it loads the page again, which calls off the reader's navigation
  // and keeps them here. While they leave, a load of the page they're leaving that the page starts itself is called off.
  (window as { navigation?: EventTarget }).navigation?.addEventListener("navigate", (e) => {
    const n = e as Navigate;
    if (!isLeaving() || n.userInitiated || !n.cancelable || n.destination.sameDocument || (n.navigationType !== "push" && n.navigationType !== "replace")) return;
    const to = new URL(n.destination.url);
    if (to.origin === location.origin && to.pathname + to.search === leaving.from) n.preventDefault();
  });
}

/** How long after the reader's last click, key, scroll or touch a page still counts them as busy with it. */
const STILL_MS = 6000;
let touched = 0;
let pressed = false;

if (typeof window !== "undefined") {
  const touch = () => {
    touched = Date.now();
  };
  const opts = { passive: true, capture: true };
  for (const t of ["keydown", "wheel", "scroll", "touchmove"]) window.addEventListener(t, touch, opts);
  window.addEventListener("pointerdown", () => ((pressed = true), touch()), opts);
  for (const t of ["pointerup", "pointercancel", "blur"]) window.addEventListener(t, () => ((pressed = false), touch()), opts);
}

const EDITING = 'input:not([type="checkbox"]):not([type="radio"]):not([type="button"]):not([type="submit"]), textarea, select, [contenteditable=""], [contenteditable="true"]';

/**
 * Whether a refresh now would land on the reader: they're leaving, holding a button down, typing, have text selected,
 * or clicked, pressed a key or scrolled a moment ago. A page reads itself again only once they're still.
 */
export function isBusy() {
  if (isLeaving() || pressed || Date.now() - touched < STILL_MS) return true;
  const sel = document.getSelection();
  if (sel && !sel.isCollapsed && sel.toString().trim()) return true;
  return !!document.activeElement?.matches(EDITING);
}
