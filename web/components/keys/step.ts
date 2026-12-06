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

/** Whether el, or a box it's in, keeps its place as the page scrolls, so that scrolling can't bring it into the clear. */
function pinned(el: Element) {
  for (let a: Element | null = el; a && a !== document.body; a = a.parentElement) {
    const p = getComputedStyle(a).position;
    if (p === "fixed" || p === "sticky") return true;
  }
  return false;
}

/**
 * Brings what the keyboard focused out from under the sticky bars, from a focusin anywhere on the page. The root's
 * scroll-padding keeps the bars clear of what the browser scrolls into view, but Firefox scrolls focus only out of the
 * window, so Shift+Tab there could leave it under them.
 */
export function clearBars(e: FocusEvent) {
  const el = e.target;
  if (!(el instanceof HTMLElement) || el.closest('[role="dialog"], dialog')) return;
  let frames = 0;
  const clear = () => {
    if (document.activeElement !== el || !el.matches(":focus-visible")) return;
    const r = el.getBoundingClientRect();
    // WebKit, busy, can scroll what took focus into view a frame or more after the focus: until then it's off the
    // screen, and it's looked at again.
    if (r.bottom <= 0 || r.top >= innerHeight) {
      if (++frames < 10) requestAnimationFrame(clear);
      return;
    }
    if (r.top >= covered() || pinned(el)) return;
    const pad = parseFloat(getComputedStyle(document.documentElement).scrollPaddingTop) || covered() + 12;
    window.scrollBy({ top: r.top - pad, behavior: "instant" });
  };
  requestAnimationFrame(clear);
}

const items = () => [...document.querySelectorAll<HTMLElement>(ITEM)].filter(shows);

/** How many items there were when a list's "more" was last focused or pressed: from it, j goes on with the first item
 * the press revealed and k back to the one before, as from where the list ended. */
const ended = new WeakMap<Element, number>();

/** Notes that, from a focusin or a click (caught on its way down) anywhere on the page. */
export function noteMore(e: Event) {
  const more = e.target instanceof Element ? e.target.closest(MORE) : null;
  if (more) ended.set(more, items().length);
}

/** Moves focus `by` one item along the page's main list; from outside it, to the first item in view. */
export function step(by: 1 | -1, rows: boolean): boolean {
  const list = items();
  if (!list.length) return false;
  const at = document.activeElement;
  const more = [...document.querySelectorAll<HTMLElement>(MORE)].find(shows);
  if (more && at === more) {
    const end = Math.min(ended.get(more) ?? list.length, list.length);
    const to = list[by > 0 ? end : end - 1];
    if (to) land(to, rows);
    return true;
  }
  // The item focus is on, or else the one whose row it's in: a row may hold others (a fold of entries).
  let i = at ? list.findIndex((el) => el === at || el.contains(at)) : -1;
  for (let k = list.length - 1; i < 0 && k >= 0 && at && rows; k--) if (list[k].closest(ROW)?.contains(at)) i = k;
  const top = covered();
  const j = i + by;
  if (i < 0) land(list.find((el) => el.getBoundingClientRect().bottom > top) ?? list[0], rows);
  else if (j < 0) return true;
  else if (j < list.length) land(list[j], rows);
  else if (more) land(more, false);
  return true;
}
