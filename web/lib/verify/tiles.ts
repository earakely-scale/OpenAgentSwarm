/** c2sp.org/tlog-tiles at height 8, as the host serves them under /s/<handle>/tile/. */
export const TILE = 256;

/** A tile index as the path spells it: three-digit groups, each but the last prefixed with x. */
export function tileIndex(n: number): string {
  let s = String(n % 1000).padStart(3, "0");
  for (let m = Math.floor(n / 1000); m > 0; m = Math.floor(m / 1000)) s = `x${String(m % 1000).padStart(3, "0")}/${s}`;
  return s;
}

/** The path of the hash tile at level (or of the entry bundle, level "entries") index n, w hashes wide. */
export const tilePath = (level: number | "entries", n: number, w = TILE) =>
  `${level === "entries" ? "entries" : level}/${tileIndex(n)}${w < TILE ? `.p/${w}` : ""}`;

/**
 * The tiles a tree of size n is stored in: at each level, the full tiles and a partial one at the right edge. A tile at
 * level L holds the hashes of the tree's subtrees of 256^L leaves, from left to right.
 */
export function tilesOf(size: number): { level: number; n: number; w: number }[] {
  const out: { level: number; n: number; w: number }[] = [];
  for (let level = 0, count = size; count > 0; level++, count = Math.floor(count / TILE)) {
    for (let n = 0; n * TILE < count; n++) out.push({ level, n, w: Math.min(TILE, count - n * TILE) });
    if (count < TILE) break;
  }
  return out;
}
