"use client";

import { useLayoutEffect, useRef } from "react";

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
 * answers while its declaration does, and runs the latest `run` the component rendered. Declared as the page that holds
 * them is put in place, in the same commit: a move's passive effects can come a moment after its page is drawn (later
 * still under a view transition), and a key pressed in between would answer for the page before.
 */
export function useShortcuts(list: Shortcut[]) {
  const latest = useRef(list);
  latest.current = list;
  const sig = list.map((x) => `${x.keys.join(" | ")}\u0000${x.does}\u0000${x.group ?? ""}\u0000${x.where ?? ""}\u0000${x.run ? 1 : 0}`).join("\n");
  useLayoutEffect(() => {
    const n = ++made;
    declared.set(n, { n, list: () => latest.current.map((x, i) => ({ ...x, run: x.run && (() => latest.current[i]?.run?.()) })) });
    changed();
    return () => {
      declared.delete(n);
      changed();
    };
  }, [sig]);
}

/** How the layer moves along the page's main list once it has loaded; ListKeys.tsx declares the keys. */
export const lists: { step?: (by: 1 | -1, rows: boolean) => boolean } = {};
