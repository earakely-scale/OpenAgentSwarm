"use client";

import { useEffect } from "react";

/**
 * Brings what takes focus inside an SVG into view, as every browser does for HTML: Firefox places a focused SVG link by
 * where it would be untransformed, and leaves one the orbit has moved off the screen (WCAG 2.4.11). The page scrolls by
 * the box the link is drawn in, below the bars at the top (the root's scroll-padding); where it's in view already, as
 * other browsers leave it, nothing moves.
 */
export function FocusInView() {
  useEffect(() => {
    const on = (e: FocusEvent) => {
      if (!(e.target instanceof SVGElement)) return;
      const r = e.target.getBoundingClientRect();
      const top = parseFloat(getComputedStyle(document.documentElement).scrollPaddingTop) || 0;
      if (r.top < top) scrollBy(0, r.top - top);
      else if (r.bottom > innerHeight) scrollBy(0, Math.min(r.bottom - innerHeight + 8, r.top - top));
    };
    document.addEventListener("focusin", on);
    return () => document.removeEventListener("focusin", on);
  }, []);
  return null;
}
