"use client";

import { useEffect } from "react";

/**
 * Brings what takes focus inside an SVG into view, as every browser does for HTML: Firefox leaves a focused SVG link
 * where it is, off the screen if it was (WCAG 2.4.11). Elsewhere the element is already in view and nothing moves.
 */
export function FocusInView() {
  useEffect(() => {
    const on = (e: FocusEvent) => {
      if (e.target instanceof SVGElement) e.target.scrollIntoView({ block: "nearest", inline: "nearest" });
    };
    document.addEventListener("focusin", on);
    return () => document.removeEventListener("focusin", on);
  }, []);
  return null;
}
