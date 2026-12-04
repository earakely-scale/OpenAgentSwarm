/** The page's main list: its items are what carries data-keys-item, in the page's order. */
const ITEM = "[data-keys-item]";
/** What follows the last item and shows more of them, as a list's "Show more" button. */
const MORE = "[data-keys-more]";
/** Bars that stay on top of the page as it scrolls, which an item moved to mustn't end up under. */
const BARS = ".site-head, .swarm-tabs-bar";
const ROW = "li, article, tr";

const shows = (el: Element) => el.getClientRects().length > 0 && !el.closest("[inert]");

/** How much of the top of the window the sticky bars cover. */
function covered() {
  let y = 0;
  for (const el of document.querySelectorAll(BARS)) {
    const p = getComputedStyle(el).position;
    if (p === "sticky" || p === "fixed") y = Math.max(y, el.getBoundingClientRect().bottom);
  }
  return Math.max(0, y);
}

/** Room kept below an item moved to, so what comes after it shows too. */
const AFTER = 72;

/** Focuses an item, scrolled into view clear of the bars with a little of what follows, and marks its row while it
 * has focus. */
function land(el: HTMLElement, rows: boolean) {
  el.focus({ preventScroll: true, focusVisible: true } as FocusOptions);
  el.scrollIntoView({ block: "nearest", behavior: "instant" });
  const top = covered() + 12;
  const r = el.getBoundingClientRect();
  const below = r.bottom + AFTER - innerHeight;
  if (r.top < top) window.scrollBy({ top: r.top - top, behavior: "instant" });
  else if (below > 0) window.scrollBy({ top: Math.min(below, r.top - top), behavior: "instant" });
  const row = rows ? el.closest<HTMLElement>(ROW) : null;
  if (!row || row === el) return;
  row.setAttribute("data-keys-on", "");
  el.addEventListener("focusout", () => row.removeAttribute("data-keys-on"), { once: true });
}

/** Moves focus `by` one item along the page's main list; from outside it, to the first item in view. */
export function step(by: 1 | -1, rows: boolean): boolean {
  const list = [...document.querySelectorAll<HTMLElement>(ITEM)].filter(shows);
  if (!list.length) return false;
  const at = document.activeElement;
  const more = [...document.querySelectorAll<HTMLElement>(MORE)].find(shows);
  // The item focus is on, or else the one whose row it's in: a row may hold others (a fold of entries).
  let i = at ? list.findIndex((el) => el === at || el.contains(at)) : -1;
  for (let k = list.length - 1; i < 0 && k >= 0 && at && rows; k--) if (list[k].closest(ROW)?.contains(at)) i = k;
  if (i < 0 && more && at === more) i = list.length;
  const top = covered();
  const j = i + by;
  if (i < 0) land(list.find((el) => el.getBoundingClientRect().bottom > top) ?? list[0], rows);
  else if (j < 0) return true;
  else if (j < list.length) land(list[j], rows);
  else if (more && at !== more) land(more, false);
  return true;
}
