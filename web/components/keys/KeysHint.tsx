"use client";

import { lazy, Suspense, useEffect, useState, type CSSProperties } from "react";
import { openHelp, useKeysOn } from "./registry";

/** The keyboard layer and its stylesheet, loaded once the page is up: no page waits for them. */
const Keyboard = lazy(() => import("./Keyboard"));

/** Styled inline, so that no page's first paint waits for a stylesheet of its own. */
const HINT: CSSProperties = {
  display: "inline-flex",
  alignItems: "center",
  gap: 6,
  minHeight: 28,
  padding: 0,
  border: 0,
  background: "none",
  color: "var(--text-3)",
  font: "inherit",
  fontSize: 13,
  cursor: "pointer",
};
const CAP: CSSProperties = {
  display: "inline-grid",
  placeItems: "center",
  minWidth: "1.85em",
  height: "1.85em",
  padding: "0 0.45em",
  fontFamily: "var(--font-mono)",
  fontSize: "0.8em",
  lineHeight: 1,
  color: "var(--text)",
  background: "var(--ink-2)",
  border: "1px solid var(--line-2)",
  borderBottomWidth: 2,
  borderRadius: 6,
};

/**
 * The footer's line about the keyboard shortcuts, a button that opens their help, and the keyboard layer itself. Both
 * come with the browser's script, since without it there are no shortcuts. A touch screen, which has no keys to press
 * unless a keyboard is joined to it, keeps the button for a screen reader alone. Its room is kept from the first
 * paint, so nothing below it moves when it shows.
 */
export function KeysHint() {
  const on = useKeysOn();
  const [up, setUp] = useState(false);
  const [touch, setTouch] = useState<boolean>();
  useEffect(() => {
    setTouch(matchMedia("(hover: none) and (pointer: coarse)").matches);
    if (!window.requestIdleCallback) {
      const t = window.setTimeout(() => setUp(true), 200);
      return () => window.clearTimeout(t);
    }
    const id = window.requestIdleCallback(() => setUp(true), { timeout: 1500 });
    return () => window.cancelIdleCallback(id);
  }, []);
  return (
    <div style={{ marginTop: 14, minHeight: 28 }}>
      {touch !== undefined && (
        <button type="button" className={touch ? "sr-only" : undefined} style={touch ? undefined : HINT} onClick={openHelp} aria-haspopup="dialog" aria-keyshortcuts={on ? "?" : undefined}>
          {on ? (
            <>
              Press <kbd style={CAP}>?</kbd> for keyboard shortcuts
            </>
          ) : (
            "Keyboard shortcuts are off"
          )}
        </button>
      )}
      {up && (
        <Suspense fallback={null}>
          <Keyboard />
        </Suspense>
      )}
    </div>
  );
}
