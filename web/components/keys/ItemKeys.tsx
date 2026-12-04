"use client";

import { useRouter } from "next/navigation";
import { useEffect } from "react";
import type { Neighbour } from "@/lib/neighbours";
import { useKeysOn, useShortcuts, type Shortcut } from "./registry";

/**
 * Declares [ and ] on an item's page for the items either side of it, in the order its list has them. A link the page
 * shows to either (marked data-keys="prev" or "next") is said to be what the key activates, while the keys are on.
 */
export function ItemKeys({ one, prev, next }: { one: string; prev?: Neighbour; next?: Neighbour }) {
  const router = useRouter();
  const on = useKeysOn();
  const keys: Shortcut[] = [];
  if (prev) keys.push({ keys: ["["], does: `Previous ${one}: ${prev.title}`, run: () => router.push(prev.href) });
  if (next) keys.push({ keys: ["]"], does: `Next ${one}: ${next.title}`, run: () => router.push(next.href) });
  useShortcuts(keys);
  useEffect(() => {
    const marked = [...document.querySelectorAll<HTMLAnchorElement>('a[data-keys="prev"], a[data-keys="next"]')];
    for (const a of marked) {
      if (on) a.setAttribute("aria-keyshortcuts", a.dataset.keys === "prev" ? "[" : "]");
      else a.removeAttribute("aria-keyshortcuts");
    }
  }, [on, prev?.href, next?.href]);
  return null;
}
