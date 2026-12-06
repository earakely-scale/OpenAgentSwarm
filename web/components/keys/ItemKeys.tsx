"use client";

import { useRouter } from "next/navigation";
import type { Neighbour } from "@/lib/neighbours";
import { useShortcuts, type Shortcut } from "./registry";
import { leave } from "@/lib/leaving";

/**
 * Declares [ and ] on an item's page for the items either side of it, in the order its list has them. A link the page
 * shows to either carries data-keys="prev" or "next", and the keyboard layer says on it which key activates it.
 */
export function ItemKeys({ one, prev, next }: { one: string; prev?: Neighbour; next?: Neighbour }) {
  const router = useRouter();
  const keys: Shortcut[] = [];
  if (prev) keys.push({ keys: ["["], does: `Previous ${one}: ${prev.title}`, run: () => (leave(), router.push(prev.href)) });
  if (next) keys.push({ keys: ["]"], does: `Next ${one}: ${next.title}`, run: () => (leave(), router.push(next.href)) });
  useShortcuts(keys);
  return null;
}
