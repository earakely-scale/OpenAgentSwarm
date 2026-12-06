"use client";

import { useSyncExternalStore } from "react";

/** The localStorage key that holds "off" while a reader has the single-key shortcuts off. */
export const KEYS_KEY = "oas:keys";

export function keysOn(): boolean {
  try {
    return localStorage.getItem(KEYS_KEY) !== "off";
  } catch {
    return true;
  }
}

export function setKeysOn(on: boolean) {
  try {
    if (on) localStorage.removeItem(KEYS_KEY);
    else localStorage.setItem(KEYS_KEY, "off");
  } catch {}
  dispatchEvent(new Event(KEYS_KEY));
}

function onKeysOn(cb: () => void) {
  const on = (e: StorageEvent) => (e.key === null || e.key === KEYS_KEY) && cb();
  addEventListener("storage", on);
  addEventListener(KEYS_KEY, cb);
  return () => {
    removeEventListener("storage", on);
    removeEventListener(KEYS_KEY, cb);
  };
}

/** Whether the single-key shortcuts answer: on until the reader turns them off. */
export const useKeysOn = () => useSyncExternalStore(onKeysOn, keysOn, () => true);

/** A small store of one value, which components read with useSyncExternalStore. */
export function cell<T>(first: T) {
  let v = first;
  const fs = new Set<() => void>();
  return {
    get: () => v,
    set: (next: T) => {
      v = next;
      for (const f of fs) f();
    },
    subscribe: (f: () => void) => {
      fs.add(f);
      return () => {
        fs.delete(f);
      };
    },
  };
}

/** Whether the shortcuts' help is open, wherever it's asked for: a key, a button, the palette. */
export const help = cell(false);
export const openHelp = () => help.set(true);

/** A word of what a key did where nothing on the page shows it, as a theme kept that the system's already is. */
export const said = cell({ text: "", n: 0 });
export const announce = (text: string) => said.set({ text, n: said.get().n + 1 });
