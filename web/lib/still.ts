import { useSyncExternalStore } from "react";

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
