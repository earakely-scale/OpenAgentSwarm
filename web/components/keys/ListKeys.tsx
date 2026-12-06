"use client";

import { lists, useShortcuts } from "./registry";

/**
 * Declares j and k for the page's main list: they move focus through its items (what carries data-keys-item, each a
 * link or a button), which Enter opens; past the last, to what carries data-keys-more. Mount it where the list is
 * drawn, so the keys are declared only while there's a list. `rows` marks the row an item is in, where the item alone
 * is too small to show where focus is.
 */
export function ListKeys({ one, rows = false }: { one: string; rows?: boolean }) {
  useShortcuts([
    { keys: ["j"], does: `Next ${one}`, run: () => lists.step?.(1, rows) ?? false, repeats: true },
    { keys: ["k"], does: `Previous ${one}`, run: () => lists.step?.(-1, rows) ?? false, repeats: true },
    { keys: ["Enter"], does: `Open the ${one} in focus` },
  ]);
  return null;
}
