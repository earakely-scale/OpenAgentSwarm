"use client";

import { lazy, Suspense, useEffect, useMemo, useState } from "react";

/** How long after the page starts the layer is fetched, out of the way of what the page does first. */
const LATER_MS = 300;
const Nothing = () => null;

/**
 * Where the footer says how to see the keyboard shortcuts, and the keyboard layer that says it (Keyboard.tsx, with
 * its stylesheet), fetched once the page is up, so no page waits for it. Both come with the browser's script, since
 * without it there are no shortcuts; the line's room is kept from the first paint, so nothing below it moves when it
 * shows. Offline it waits for the connection; one it can't fetch (a deploy took its file away) is left out, and asked
 * for again when the browser is next back online.
 */
export function KeysHint() {
  const [up, setUp] = useState(false);
  const [tries, setTries] = useState(0);
  const Keyboard = useMemo(
    () =>
      lazy(() =>
        import("./Keyboard").catch(() => {
          addEventListener("online", () => setTries((n) => n + 1), { once: true });
          return { default: Nothing };
        }),
      ),
    [tries],
  );
  useEffect(() => {
    const go = () => setUp(true);
    if (!navigator.onLine) {
      addEventListener("online", go, { once: true });
      return () => removeEventListener("online", go);
    }
    const t = setTimeout(go, LATER_MS);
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
