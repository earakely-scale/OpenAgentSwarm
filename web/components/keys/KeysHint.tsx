"use client";

import { lazy, Suspense, useEffect, useState } from "react";

/** The keyboard layer, its line in the footer and its stylesheet, loaded once the page is up: no page waits for them. */
const Keyboard = lazy(() => import("./Keyboard"));
/** How long after the page starts the layer is fetched, out of the way of what the page does first. */
const LATER_MS = 300;

/**
 * Where the footer says how to see the keyboard shortcuts, and the keyboard layer that says it. Both come with the
 * browser's script, since without it there are no shortcuts; the line's room is kept from the first paint, so that
 * nothing below it moves when it shows.
 */
export function KeysHint() {
  const [up, setUp] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setUp(true), LATER_MS);
    return () => clearTimeout(t);
  }, []);
  return (
    <div style={{ marginTop: 14, minHeight: 28 }}>
      {up && (
        <Suspense fallback={null}>
          <Keyboard />
        </Suspense>
      )}
    </div>
  );
}
