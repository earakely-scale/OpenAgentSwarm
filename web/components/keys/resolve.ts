import { useSyncExternalStore } from "react";
import { declarations, declarationsVersion, onDeclared, type Group, type Shortcut } from "./registry";

/** A shortcut as the help shows it. */
export type Listed = Shortcut & { group: Group; id: string };

const RANK: Record<Group, number> = { site: 0, go: 1, page: 2 };
const groupOf = (x: Shortcut) => x.group ?? "page";

/** The shortcuts that answer `keys`, best first, to try in turn until one applies: a page's before the site's, the later
 * declared before the earlier. */
export function answering(keys: string): Shortcut[] {
  return declarations()
    .flatMap((e) => e.list().map((x) => ({ x, n: e.n })))
    .filter(({ x }) => x.run && x.keys.includes(keys))
    .sort((a, b) => RANK[groupOf(b.x)] - RANK[groupOf(a.x)] || b.n - a.n)
    .map(({ x }) => x);
}

/** Whether some shortcut starts with `key` and goes on with another. */
export const starts = (key: string) => declarations().some((e) => e.list().some((x) => x.run && x.keys.some((k) => k.startsWith(`${key} `))));

/** Every shortcut declared now, in the order they were declared; a key that several declare is listed once, with the
 * one that answers it. */
function active(): Listed[] {
  const all = declarations().flatMap((e) => e.list().map((x, i) => ({ ...x, group: groupOf(x), id: `${e.n}.${i}`, n: e.n })));
  const best = [...all].sort((a, b) => RANK[b.group] - RANK[a.group] || b.n - a.n);
  const taken = new Set<string>();
  const kept = new Map<string, string[]>();
  for (const x of best) {
    if (!x.run) continue;
    kept.set(x.id, x.keys.filter((k) => !taken.has(k)));
    for (const k of x.keys) taken.add(k);
  }
  return all.map(({ n: _, ...x }) => (x.run ? { ...x, keys: kept.get(x.id)! } : x)).filter((x) => x.keys.length > 0);
}

let at = -1;
let listed: Listed[] = [];
const snapshot = () => {
  if (at !== declarationsVersion()) {
    at = declarationsVersion();
    listed = active();
  }
  return listed;
};

/** The shortcuts in force, for the help and the page's list of them. */
export const useShortcutList = () => useSyncExternalStore(onDeclared, snapshot, snapshot);
