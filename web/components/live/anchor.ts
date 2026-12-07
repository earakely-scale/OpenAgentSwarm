/**
 * Keeps what the reader looks at where it is while a live change lands above it. Chromium and Firefox anchor the
 * scroll themselves (overflow-anchor); WebKit doesn't, so there the element at the top of the window is noted before
 * the change and the page scrolled by however far it moved, before the next frame is painted.
 */

let native: boolean | undefined;

/** The element under the top of the window, below the sticky bars, and where it is now. */
function anchorAt(): { el: Element; top: number } | undefined {
  const bars = parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--bars")) || 0;
  const el = document.elementFromPoint(Math.min(window.innerWidth / 2, 160), bars + 12);
  return el && el !== document.documentElement && el !== document.body ? { el, top: el.getBoundingClientRect().top } : undefined;
}

/** Notes the anchor before a live change; the returned function, called once React has drawn it, puts it back. */
export function holdPlace(): () => void {
  native ??= CSS.supports("overflow-anchor", "auto");
  if (native || window.scrollY < 1) return () => {};
  const a = anchorAt();
  return () => {
    if (!a?.el.isConnected) return;
    const moved = a.el.getBoundingClientRect().top - a.top;
    if (Math.abs(moved) >= 1) window.scrollBy(0, moved);
  };
}
