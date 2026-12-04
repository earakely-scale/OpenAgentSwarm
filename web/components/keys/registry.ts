"use client";

import { useEffect, useRef, useSyncExternalStore } from "react";

/** Where the help lists a shortcut: the site's own, the g keys that go to a page, or the page's. */
export type Group = "site" | "go" | "page";

export type Shortcut = {
  /** What is pressed, one way or several: each is a key as KeyboardEvent.key names it, or keys in turn ("g t"). */
  keys: string[];
  /** What it does, as the help says it. */
  does: string;
  /** "page" when not given. */
  group?: Group;
  /** Runs it; false when it doesn't apply just now, and the key goes on to whatever else would take it. A shortcut
   * without one is only listed: the part of the page `where` names answers it itself, while it has focus. */
  run?: () => boolean | void;
  /** Where a listed key works, as "In the code". */
  where?: string;
  /** Holding it down repeats it. */
  repeats?: boolean;
};

/** A component's declaration, `n` its place in the order they were made. */
export type Declared = { n: number; list: () => Shortcut[] };

const declared = new Map<number, Declared>();
let made = 0;
let version = 0;
const subs = new Set<() => void>();
const changed = () => {
  version++;
  for (const f of subs) f();
};

/** Every declaration mounted now, in the order they were made; the keyboard layer (Keyboard.tsx) reads them. */
export const declarations = () => [...declared.values()];
export const declarationsVersion = () => version;
export function onDeclared(f: () => void) {
  subs.add(f);
  return () => {
    subs.delete(f);
  };
}

/**
 * Declares shortcuts while the calling component is mounted, so that the help is always true of the page: a key
 * answers while its declaration does, and runs the latest `run` the component rendered.
 */
export function useShortcuts(list: Shortcut[]) {
  const latest = useRef(list);
  latest.current = list;
  const sig = list.map((x) => `${x.keys.join(" | ")}\u0000${x.does}\u0000${x.group ?? ""}\u0000${x.where ?? ""}\u0000${x.run ? 1 : 0}`).join("\n");
  useEffect(() => {
    const n = ++made;
    declared.set(n, { n, list: () => latest.current.map((x, i) => ({ ...x, run: x.run && (() => latest.current[i]?.run?.()) })) });
    changed();
    return () => {
      declared.delete(n);
      changed();
    };
  }, [sig]);
}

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

/** How the layer moves along the page's main list once it has loaded; ListKeys.tsx declares the keys. */
export const lists: { step?: (by: 1 | -1, rows: boolean) => boolean } = {};
