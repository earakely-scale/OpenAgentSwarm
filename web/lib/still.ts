import { useEffect, useState, useSyncExternalStore } from "react";

/** The localStorage key that holds "on" while a reader holds the site still. */
export const STILL_KEY = "oas:still";
const REDUCE = "(prefers-reduced-motion: reduce)";

/**
 * Whether nothing on the page should move on its own (WCAG 2.2.2): the reader asked their system for less motion, or the
 * site itself to hold still. <html data-still> says the latter, set before the first paint by the head's script
 * (lib/theme.ts) and kept in step with other tabs.
 */
export function isStill(): boolean {
  return matchMedia(REDUCE).matches || heldStill();
}

/** Whether the reader asked the site itself to hold still, which alone stops a page updating itself: a system's reduced
 * motion stops what moves, not what a page says. */
export function heldStill(): boolean {
  return document.documentElement.hasAttribute("data-still");
}

/** The reader's own choice, kept in this browser. */
export function keptStill(): boolean {
  try {
    return localStorage.getItem(STILL_KEY) === "on";
  } catch {
    return false;
  }
}

/** Keeps the choice, shows it, and says so to this tab (other tabs hear of it from storage). */
export function setStill(on: boolean) {
  try {
    if (on) localStorage.setItem(STILL_KEY, "on");
    else localStorage.removeItem(STILL_KEY);
  } catch {}
  document.documentElement.toggleAttribute("data-still", on);
  dispatchEvent(new Event(STILL_KEY));
}

type Listener = (e: { matches: boolean }) => void;

/**
 * What moves asks this where it would ask matchMedia("(prefers-reduced-motion: reduce)"): the same answer and the same
 * change events, from the system's setting and from the reader's choice here.
 */
export function stillQuery() {
  const mq = matchMedia(REDUCE);
  const wrapped = new Map<Listener, () => void>();
  return {
    get matches() {
      return isStill();
    },
    addEventListener(_: "change", cb: Listener) {
      const on = () => cb({ matches: isStill() });
      wrapped.set(cb, on);
      mq.addEventListener("change", on);
      addEventListener(STILL_KEY, on);
      addEventListener("storage", on);
    },
    removeEventListener(_: "change", cb: Listener) {
      const on = wrapped.get(cb);
      if (!on) return;
      wrapped.delete(cb);
      mq.removeEventListener("change", on);
      removeEventListener(STILL_KEY, on);
      removeEventListener("storage", on);
    },
  };
}

function onKept(cb: () => void) {
  const on = (e: StorageEvent) => (e.key === null || e.key === STILL_KEY) && cb();
  addEventListener("storage", on);
  addEventListener(STILL_KEY, cb);
  return () => {
    removeEventListener("storage", on);
    removeEventListener(STILL_KEY, cb);
  };
}

/** The reader's own choice to hold the site still, as a component renders it. */
export const useKeptStill = () => useSyncExternalStore(onKept, keptStill, () => false);

/** Calls `cb` when the reader lets the site go, in this tab or another: a page that read nothing meanwhile catches up. */
export function onLetGo(cb: () => void) {
  let held = keptStill();
  return onKept(() => {
    const was = held;
    held = keptStill();
    if (was && !held) cb();
  });
}

/**
 * When what the part shows was held still: the moment the reader held the site, or the part first showed held (a page
 * opened or moved to while held reads as it was then); null while it isn't held. Its relative times ("3 min ago") hold
 * as of then, and the part says so.
 */
export function useHeldAt(): number | null {
  const held = useKeptStill();
  const [at, setAt] = useState<number | null>(null);
  useEffect(() => setAt(held ? Date.now() : null), [held]);
  return at;
}

/** The reader's time of day a part was held still at, as "14:03". */
export const heldClock = (at: number) => new Date(at).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });

/** A status held still says since when, which is the moment its times ("3 min ago") count from. */
export const heldBadge = (at: number) => ({
  label: `Held still · ${heldClock(at)}`,
  means: `you held the site still at ${heldClock(at)}, so the page shows what it had then, its times as they stood then, until you let it go`,
});
