"use client";

import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { help } from "./settings";

/** How long after the page starts the layer is fetched, out of the way of what the page does first. */
const LATER_MS = 300;
const Nothing = () => null;

/**
 * The keyboard layer (Keyboard.tsx, with its stylesheet and the footer's line that opens the help), fetched once the
 * page is up so no page waits for it. The line ends the footer's first column, shorter than the next, so nothing moves
 * when it comes. Offline the layer waits for the connection unless the help is asked for; one it can't fetch is left
 * out, and the help with it, until it's asked for again or the browser is back online.
 */
export function KeysHint() {
  const [up, setUp] = useState(false);
  const [tries, setTries] = useState(0);
  const failed = useRef(false);
  const Keyboard = useMemo(
    () =>
      lazy(() =>
        import("./Keyboard").then(
          (m) => {
            failed.current = false;
            return m;
          },
          () => {
            failed.current = true;
            help.set(false);
            addEventListener("online", () => setTries((n) => n + 1), { once: true });
            return { default: Nothing };
          },
        ),
      ),
    [tries],
  );
  useEffect(
    () =>
      help.subscribe(() => {
        if (!help.get()) return;
        setUp(true);
        if (failed.current) setTries((n) => n + 1);
      }),
    [],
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
  return up ? (
    <Suspense fallback={null}>
      <Keyboard />
    </Suspense>
  ) : null;
}
