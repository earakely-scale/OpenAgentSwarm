import { equal } from "./bytes";
import { sha256 } from "./sha256";

/** RFC 6962 hashing, as golang.org/x/mod/sumdb/tlog and c2sp.org/tlog-tiles do it. */
const ZERO = new Uint8Array([0]);
const ONE = new Uint8Array([1]);

export const leafHash = (leaf: Uint8Array) => sha256(ZERO, leaf);
export const nodeHash = (l: Uint8Array, r: Uint8Array) => sha256(ONE, l, r);
export const EMPTY_ROOT = sha256();

/** The largest power of two below n (1 < n < 2^31). */
const split = (n: number) => 1 << (31 - Math.clz32(n - 1));

/** A growing list of 32-byte hashes in one buffer. */
class Hashes {
  buf = new Uint8Array(32 * 64);
  n = 0;
  push(h: Uint8Array) {
    if ((this.n + 1) * 32 > this.buf.length) {
      const next = new Uint8Array(this.buf.length * 2);
      next.set(this.buf);
      this.buf = next;
    }
    this.buf.set(h, this.n * 32);
    this.n++;
  }
  at(i: number) {
    return this.buf.subarray(i * 32, i * 32 + 32);
  }
}

/**
 * An RFC 6962 tree grown one leaf at a time, keeping every complete subtree's hash: the root at any size it holds,
 * the hash of any range and an inclusion proof each cost O(log n).
 */
export class Tree {
  private levels: Hashes[] = [new Hashes()];

  get size() {
    return this.levels[0].n;
  }

  /** Appends a leaf by its record hash, leafHash(entry). */
  addHash(record: Uint8Array) {
    this.levels[0].push(record);
    let i = this.levels[0].n - 1;
    for (let k = 0; i % 2 === 1; k++, i = (i - 1) / 2) {
      const lv = this.levels[k];
      if (!this.levels[k + 1]) this.levels.push(new Hashes());
      this.levels[k + 1].push(nodeHash(lv.at(i - 1), lv.at(i)));
    }
  }

  /** The record hash of leaf i. */
  record(i: number) {
    return this.levels[0].at(i);
  }

  /** The hash of the complete subtree of 2^k leaves starting at leaf j * 2^k. */
  subtree(k: number, j: number) {
    return this.levels[k].at(j);
  }

  /** MTH(D[a:b]) of RFC 6962 over the leaves held. */
  range(a: number, b: number): Uint8Array {
    if (b > this.size || a >= b) throw new Error(`the tree holds ${this.size} leaves, not [${a}, ${b})`);
    const n = b - a;
    if ((n & (n - 1)) === 0 && a % n === 0) return this.subtree(31 - Math.clz32(n), a / n);
    const k = split(n);
    return nodeHash(this.range(a, a + k), this.range(a + k, b));
  }

  root(n = this.size): Uint8Array {
    return n === 0 ? EMPTY_ROOT : this.range(0, n);
  }

  /** The RFC 6962 audit path for leaf i in the tree of size n, leaf first: each sibling, its side and its leaves. */
  inclusion(i: number, n = this.size): ProofStep[] {
    const steps: ProofStep[] = [];
    const walk = (a: number, b: number) => {
      if (b - a === 1) return;
      const k = split(b - a);
      const left = i < a + k;
      if (left) walk(a, a + k);
      else walk(a + k, b);
      const [from, to] = left ? [a + k, b] : [a, a + k];
      steps.push({ hash: this.range(from, to), side: left ? "right" : "left", from, to });
    };
    walk(0, n);
    return steps;
  }

  /** The tree's right edge at its size: the complete subtrees its size decomposes into, largest first. */
  frontier(): Uint8Array[] {
    const out: Uint8Array[] = [];
    let at = 0;
    for (let k = 31; k >= 0; k--) {
      const w = 2 ** k;
      if (this.size - at >= w) {
        out.push(this.subtree(k, at / w).slice());
        at += w;
      }
    }
    return out;
  }
}

export type ProofStep = { hash: Uint8Array; side: "left" | "right"; from: number; to: number };

/**
 * A tree known only by its right edge, as a browser keeps one between visits: leaves added to it give the root of the
 * longer tree, so checking that root against a newer checkpoint proves the newer tree extends the one verified before.
 */
export class Frontier {
  constructor(
    public size: number,
    private edge: Uint8Array[],
  ) {}

  static of(tree: Tree) {
    return new Frontier(tree.size, tree.frontier());
  }

  /** The subtree sizes of the edge, largest first. */
  private widths() {
    const out: number[] = [];
    for (let k = 31; k >= 0; k--) if (this.size & 2 ** k) out.push(2 ** k);
    return out;
  }

  addHash(record: Uint8Array) {
    const widths = this.widths();
    let h = record;
    let w = 1;
    while (widths.length && widths[widths.length - 1] === w) {
      widths.pop();
      h = nodeHash(this.edge.pop()!, h);
      w *= 2;
    }
    this.edge.push(h);
    this.size++;
  }

  root(): Uint8Array {
    if (this.edge.length === 0) return EMPTY_ROOT;
    let h = this.edge[this.edge.length - 1];
    for (let i = this.edge.length - 2; i >= 0; i--) h = nodeHash(this.edge[i], h);
    return h;
  }

  hashes() {
    return this.edge.map((h) => h.slice());
  }
}

/** Checks an RFC 6962 audit path (RFC 9162, 2.1.3.2) and returns the root it leads to, or undefined if it's malformed. */
export function rootFromInclusion(index: number, size: number, record: Uint8Array, proof: Uint8Array[]): Uint8Array | undefined {
  if (index >= size) return undefined;
  let fn = index;
  let sn = size - 1;
  let r = record;
  for (const p of proof) {
    if (sn === 0) return undefined;
    if (fn % 2 === 1 || fn === sn) {
      r = nodeHash(p, r);
      if (fn % 2 === 0) while (fn % 2 === 0 && fn !== 0) [fn, sn] = [fn / 2, Math.floor(sn / 2)];
    } else r = nodeHash(r, p);
    fn = Math.floor(fn / 2);
    sn = Math.floor(sn / 2);
  }
  return sn === 0 ? r : undefined;
}

/** Checks an RFC 6962 consistency proof from size m to n (RFC 9162, 2.1.4.2), as Go's tlog.CheckTree does. */
export function consistent(m: number, n: number, oldRoot: Uint8Array, newRoot: Uint8Array, proof: Uint8Array[]): boolean {
  if (m > n) return false;
  if (m === n) return proof.length === 0 && equal(oldRoot, newRoot);
  if (m === 0) return proof.length === 0;
  const path = (m & (m - 1)) === 0 ? [oldRoot, ...proof] : proof;
  if (path.length === 0) return false;
  let fn = m - 1;
  let sn = n - 1;
  while (fn % 2 === 1) [fn, sn] = [(fn - 1) / 2, Math.floor(sn / 2)];
  let fr = path[0];
  let sr = path[0];
  for (const c of path.slice(1)) {
    if (sn === 0) return false;
    if (fn % 2 === 1 || fn === sn) {
      fr = nodeHash(c, fr);
      sr = nodeHash(c, sr);
      if (fn % 2 === 0) while (fn % 2 === 0 && fn !== 0) [fn, sn] = [fn / 2, Math.floor(sn / 2)];
    } else sr = nodeHash(sr, c);
    fn = Math.floor(fn / 2);
    sn = Math.floor(sn / 2);
  }
  return sn === 0 && equal(fr, oldRoot) && equal(sr, newRoot);
}
