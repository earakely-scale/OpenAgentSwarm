import { nodeHash, type ProofStep } from "./merkle";
import { TILE, tilePath } from "./tiles";

const split = (n: number) => 1 << (31 - Math.clz32(n - 1));

/**
 * The hashes of a tree of `size` leaves, read from the host's tiles as a light client reads them: a complete subtree
 * of 2^h leaves is one hash of a tile at level ⌊h/8⌋, folded up h mod 8 levels, so an inclusion proof for any entry
 * takes a few tiles, never the log.
 */
export class TileTree {
  private tiles = new Map<string, Promise<Uint8Array>>();

  constructor(
    readonly size: number,
    private read: (path: string) => Promise<Uint8Array>,
  ) {}

  /** The tiles read so far, by path. */
  get paths() {
    return [...this.tiles.keys()];
  }

  private tile(level: number, n: number): Promise<Uint8Array> {
    const count = Math.floor(this.size / TILE ** level);
    const path = tilePath(level, n, Math.min(TILE, count - n * TILE));
    let t = this.tiles.get(path);
    if (!t) {
      t = this.read(path);
      this.tiles.set(path, t);
    }
    return t;
  }

  /** The hash of the complete subtree of 2^h leaves starting at leaf j * 2^h. */
  async subtree(h: number, j: number): Promise<Uint8Array> {
    const level = Math.floor(h / 8);
    const up = h % 8;
    const first = j * 2 ** up;
    const t = await this.tile(level, Math.floor(first / TILE));
    const at = first % TILE;
    let row = Array.from({ length: 2 ** up }, (_, k) => t.subarray((at + k) * 32, (at + k + 1) * 32));
    if (row.some((x) => x.length !== 32)) throw new Error("a tile is shorter than the tree it's for");
    while (row.length > 1) row = Array.from({ length: row.length / 2 }, (_, k) => nodeHash(row[2 * k], row[2 * k + 1]));
    return row[0];
  }

  /** MTH(D[a:b]) of RFC 6962. */
  async range(a: number, b: number): Promise<Uint8Array> {
    const n = b - a;
    if ((n & (n - 1)) === 0 && a % n === 0) return this.subtree(31 - Math.clz32(n), a / n);
    const k = split(n);
    const [l, r] = await Promise.all([this.range(a, a + k), this.range(a + k, b)]);
    return nodeHash(l, r);
  }

  /** The audit path for leaf i, leaf first, as Tree.inclusion gives it. */
  async inclusion(i: number): Promise<ProofStep[]> {
    const want: { from: number; to: number; side: "left" | "right" }[] = [];
    const walk = (a: number, b: number) => {
      if (b - a === 1) return;
      const k = split(b - a);
      const left = i < a + k;
      if (left) walk(a, a + k);
      else walk(a + k, b);
      want.push(left ? { from: a + k, to: b, side: "right" } : { from: a, to: a + k, side: "left" });
    };
    walk(0, this.size);
    return Promise.all(want.map(async (w) => ({ ...w, hash: await this.range(w.from, w.to) })));
  }
}
