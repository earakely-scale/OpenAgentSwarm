/**
 * A file's life, change by change, as the file view's player plays it: the commits that changed it (the index's file
 * history, oldest first), its text after each, and who wrote each of its lines then. Who wrote a line comes from the
 * index's blame at that commit where the player read one, and otherwise from the steps before it, each step's new
 * lines its own, carried through the diff from one step's text to the next.
 */

import type { BriefBlame } from "./provenanceTypes";

/** One commit that changed the file, credited, where the swarm says, to the accepted change whose head it is. */
export type LifeStep = {
  sha: string;
  subject: string;
  /** The commit's date. */
  time?: string;
  task?: string;
  title?: string;
  author?: string;
  harness?: string;
  reviewer?: string;
  reviewerHarness?: string;
  /** When reviewers accepted its change. */
  accepted?: string;
};

export type LifeProps = {
  host: string;
  handle: string;
  /** The swarm's id, which the site's reads of a file at a commit take. */
  swarm: string;
  repo: string;
  path: string;
  steps: LifeStep[];
  /** The index lists a file's latest changes only (30): a file with that many may have older ones its life starts after. */
  cut: boolean;
  /** The file's lines as its page shows it, the height the growth is drawn to until a step read has more. */
  lines: number;
  /** The commit the page shows, whose blame Who wrote this draws: the player colours the file's agents as it does. */
  commit: string;
  /** On a page pinned at a commit, the step it shows (the newest at or before it), where the player opens, paused. */
  at?: number;
};

/** As many changes as the index lists of a file's history (internal/index/code.go's MaxFileLog). */
export const MAX_FILE_LOG = 30;

/** What changed from one text to the next: old lines [a0, a1) became new lines [b0, b1), in order. */
export type Region = { a0: number; a1: number; b0: number; b1: number };

/** What changed between two texts, and whether it is the shortest such list: a rewrite too big to diff in good time
 * is taken as one region from where the texts part to where they meet again, which counts kept lines as changed. */
export type LineDiff = { regions: Region[]; exact: boolean };

/** How far a diff may search in all (each diagonal it tries, each kept line it follows), about a twentieth of a
 * second's work, before the rest is taken as rewritten. */
const WORK = 20_000_000;

type Walk = { a: Int32Array; b: Int32Array; out: Region[]; work: number; exact: boolean };

function emit(w: Walk, a0: number, a1: number, b0: number, b1: number) {
  if (a0 === a1 && b0 === b1) return;
  const last = w.out[w.out.length - 1];
  if (last && last.a1 === a0 && last.b1 === b0) {
    last.a1 = a1;
    last.b1 = b1;
  } else w.out.push({ a0, a1, b0, b1 });
}

/**
 * Where a shortest edit of a[a0, a1) into b[b0, b1) crosses its middle (Myers' middle snake, searched from both ends at
 * once, in space linear in the lines): a point the edit passes, "none" when the two share no line, undefined past WORK.
 */
function middle(w: Walk, a0: number, a1: number, b0: number, b1: number): [number, number] | "none" | undefined {
  const { a, b } = w;
  const n = a1 - a0;
  const m = b1 - b0;
  const most = Math.ceil((n + m) / 2);
  const off = most + 1;
  const size = 2 * most + 3;
  const fwd = new Int32Array(size).fill(-1);
  const back = new Int32Array(size).fill(-1);
  fwd[off + 1] = 0;
  back[off + 1] = 0;
  const delta = n - m;
  const odd = (delta & 1) !== 0;
  let k1lo = 0;
  let k1hi = 0;
  let k2lo = 0;
  let k2hi = 0;
  for (let d = 0; d < most; d++) {
    if (w.work > WORK) return undefined;
    for (let k = -d + k1lo; k <= d - k1hi; k += 2) {
      const i = off + k;
      let x = k === -d || (k !== d && fwd[i - 1] < fwd[i + 1]) ? fwd[i + 1] : fwd[i - 1] + 1;
      let y = x - k;
      const x0 = x;
      while (x < n && y < m && a[a0 + x] === b[b0 + y]) {
        x++;
        y++;
      }
      w.work += 1 + x - x0;
      fwd[i] = x;
      if (x > n) k1hi += 2;
      else if (y > m) k1lo += 2;
      else if (odd) {
        const j = off + delta - k;
        if (j >= 0 && j < size && back[j] !== -1 && x >= n - back[j]) return [a0 + x, b0 + y];
      }
    }
    for (let k = -d + k2lo; k <= d - k2hi; k += 2) {
      const i = off + k;
      let x = k === -d || (k !== d && back[i - 1] < back[i + 1]) ? back[i + 1] : back[i - 1] + 1;
      let y = x - k;
      const x0 = x;
      while (x < n && y < m && a[a1 - 1 - x] === b[b1 - 1 - y]) {
        x++;
        y++;
      }
      w.work += 1 + x - x0;
      back[i] = x;
      if (x > n) k2hi += 2;
      else if (y > m) k2lo += 2;
      else if (!odd) {
        const j = off + delta - k;
        if (j >= 0 && j < size && fwd[j] !== -1) {
          const fx = fwd[j];
          if (fx >= n - x) return [a0 + fx, b0 + fx - (j - off)];
        }
      }
    }
  }
  return "none";
}

/** The edit of a[a0, a1) into b[b0, b1), its regions emitted in order: what the two share at either end kept, the rest
 * split where its shortest edit crosses the middle. */
function walk(w: Walk, a0: number, a1: number, b0: number, b1: number) {
  while (a0 < a1 && b0 < b1 && w.a[a0] === w.b[b0]) {
    a0++;
    b0++;
  }
  while (a0 < a1 && b0 < b1 && w.a[a1 - 1] === w.b[b1 - 1]) {
    a1--;
    b1--;
  }
  if (a0 === a1 || b0 === b1) return emit(w, a0, a1, b0, b1);
  const mid = middle(w, a0, a1, b0, b1);
  if (mid === "none") return emit(w, a0, a1, b0, b1);
  if (!mid || (mid[0] === a0 && mid[1] === b0) || (mid[0] === a1 && mid[1] === b1)) {
    w.exact = false;
    return emit(w, a0, a1, b0, b1);
  }
  walk(w, a0, mid[0], b0, mid[1]);
  walk(w, mid[0], a1, mid[1], b1);
}

/** What changed from `a` to `b`, line by line: the fewest lines dropped and added that make one the other. */
export function lineDiff(a: readonly string[], b: readonly string[]): LineDiff {
  const ids = new Map<string, number>();
  const id = (s: string) => ids.get(s) ?? (ids.set(s, ids.size), ids.size - 1);
  const w: Walk = { a: Int32Array.from(a, id), b: Int32Array.from(b, id), out: [], work: 0, exact: true };
  // Texts that share no line, a whole rewrite, are one region at once: no need to search for what they keep.
  const kept = new Uint8Array(ids.size);
  for (const x of w.a) kept[x] = 1;
  if (w.b.some((y) => kept[y] === 1)) walk(w, 0, a.length, 0, b.length);
  else emit(w, 0, a.length, 0, b.length);
  return { regions: w.out, exact: w.exact };
}

/** A text's lines, as git counts them: a last newline ends the last line rather than starting another. */
export const lineCount = (text: string) => (text ? text.replace(/\n$/, "").split("\n").length : 0);

/**
 * Who wrote each line: a step's index, UNKNOWN, or an older commit blame credits (ELDER - its index among the
 * player's older commits), which the history the index lists starts after, or which wrote the line at another path.
 */
export const UNKNOWN = -1;
export const ELDER = -2;

/** A commit older than the listed history, or at another path, that blame credits with lines of the file. */
export type Elder = {
  sha: string;
  path?: string;
  task?: string;
  title?: string;
  author?: string;
  harness?: string;
  reviewer?: string;
  accepted?: string;
};

/** The lines of a step carried from the one before through what changed, its new lines its own. */
export function carry(before: Int32Array, regions: Region[], length: number, step: number): Int32Array {
  const out = new Int32Array(length);
  let a = 0;
  let b = 0;
  for (const r of regions) {
    while (b < r.b0) out[b++] = before[a++];
    a = r.a1;
    while (b < r.b1) out[b++] = step;
  }
  while (b < length) out[b++] = before[a++] ?? UNKNOWN;
  return out;
}

/**
 * Who blame says wrote each line, as steps where it credits one of them and as older commits otherwise, those added to
 * `elders` as it meets them. Lines past what blame credits are unknown.
 */
export function fromBlame(blame: BriefBlame, length: number, steps: Map<string, number>, elders: Elder[], index: Map<string, number>): Int32Array {
  const out = new Int32Array(length).fill(UNKNOWN);
  for (const [start, count, at] of blame.ranges) {
    const c = blame.commits[at];
    if (!c) continue;
    let who = steps.get(c.sha);
    if (who === undefined || c.path) {
      let e = index.get(c.sha + "\u0000" + (c.path ?? ""));
      if (e === undefined) {
        const ch = c.change !== undefined ? blame.changes[c.change] : undefined;
        e = elders.length;
        elders.push({ sha: c.sha, path: c.path, task: ch?.task, title: ch?.title, author: ch?.author, harness: ch?.harness, reviewer: ch?.reviewer, accepted: ch?.accepted });
        index.set(c.sha + "\u0000" + (c.path ?? ""), e);
      }
      who = ELDER - e;
    }
    for (let i = start - 1; i < start - 1 + count && i < length; i++) if (i >= 0) out[i] = who;
  }
  return out;
}

/**
 * A row of a step's view: a line kept, added or dropped (with the line it rewrites, if any), or kept lines folded: those
 * the step left as they were, those from before a step with nothing before it to compare (`whose` "before"), or the
 * rest of a whole file that step wrote ("step").
 */
export type Row =
  | { k: "keep"; n: number }
  | { k: "add"; n: number; pair?: number }
  | { k: "del"; o: number; pair?: number }
  | { k: "fold"; at: number; count: number; id: string; whose?: "before" | "step" };

/** Unchanged lines shown on each side of a change. */
export const CONTEXT = 3;
/** Lines of a step that writes the whole file shown before the rest is folded. */
export const SHOWN = 200;

/** Runs of kept lines among rows, CONTEXT of them left beside a change and the rest folded unless `open` names the fold. */
function folded(rows: Row[], open: ReadonlySet<string>, whose?: "before"): Row[] {
  const out: Row[] = [];
  for (let i = 0; i < rows.length; ) {
    const r = rows[i];
    if (r.k !== "keep") {
      out.push(r);
      i++;
      continue;
    }
    let j = i;
    while (j < rows.length && rows[j].k === "keep") j++;
    const head = i === 0 ? 0 : CONTEXT;
    const tail = j === rows.length ? 0 : CONTEXT;
    const id = `k${r.n}`;
    if (j - i <= head + tail + 1 || open.has(id)) out.push(...rows.slice(i, j));
    else out.push(...rows.slice(i, i + head), { k: "fold", at: r.n + head, count: j - i - head - tail, id, whose }, ...rows.slice(j - tail, j));
    i = j;
  }
  return out;
}

/**
 * A step's rows: what changed, with CONTEXT unchanged lines either side and the rest folded unless `open` names the
 * fold. A step with nothing before it to compare (`whole`) shows all its lines as far as SHOWN; past them, the rest is
 * folded where the step wrote all of it, and otherwise what it wrote shows, the lines from before it folded around it.
 */
export function rowsOf(regions: Region[], length: number, open: ReadonlySet<string>, whole = false): Row[] {
  const out: Row[] = [];
  let b = 0;
  for (const r of regions) {
    while (b < r.b0) out.push({ k: "keep", n: b++ });
    const pairs = Math.min(r.a1 - r.a0, r.b1 - r.b0);
    for (let i = r.a0; i < r.a1; i++) out.push({ k: "del", o: i, pair: i - r.a0 < pairs ? r.b0 + i - r.a0 : undefined });
    for (let i = r.b0; i < r.b1; i++) out.push({ k: "add", n: i, pair: i - r.b0 < pairs ? r.a0 + i - r.b0 : undefined });
    b = r.b1;
  }
  while (b < length) out.push({ k: "keep", n: b++ });
  if (!whole) return folded(out, open);
  const lines = out.filter((r) => r.k !== "del").length;
  if (lines <= SHOWN || open.has("rest")) return out;
  let seen = 0;
  const cut = out.findIndex((r) => r.k !== "del" && ++seen > SHOWN);
  const rest = out.slice(cut).filter((r) => r.k !== "del");
  if (!rest.every((r) => r.k === "add")) return [...out.slice(0, cut), ...folded(out.slice(cut), open, "before")];
  const first = rest[0] as { n: number };
  return [...out.slice(0, cut), { k: "fold", at: first.n, count: rest.length, id: "rest", whose: "step" }];
}

/** Regions that say which lines a step wrote among those blame gives it, the others taken as there before it. */
export function ownRegions(origins: Int32Array, step: number): Region[] {
  const out: Region[] = [];
  let a = 0;
  for (let i = 0; i < origins.length; i++) {
    if (origins[i] !== step) {
      a++;
      continue;
    }
    const last = out[out.length - 1];
    if (last && last.b1 === i) last.b1++;
    else out.push({ a0: a, a1: a, b0: i, b1: i + 1 });
  }
  return out;
}

/** A line's writer's key: its agent's id, "" for none known. */
export function writerOf(o: number, steps: LifeStep[], elders: Elder[]): { agent: string; harness?: string } {
  if (o >= 0) return { agent: steps[o]?.author ?? "", harness: steps[o]?.harness };
  if (o <= ELDER) {
    const e = elders[ELDER - o];
    return { agent: e?.author ?? "", harness: e?.harness };
  }
  return { agent: "" };
}

/** How many of a step's lines each agent wrote, "" for lines no one is credited with. */
export function sharesOf(origins: Int32Array, steps: LifeStep[], elders: Elder[]): Map<string, number> {
  const by = new Map<number, number>();
  for (const o of origins) by.set(o, (by.get(o) ?? 0) + 1);
  const out = new Map<string, number>();
  for (const [o, n] of by) {
    const { agent } = writerOf(o, steps, elders);
    out.set(agent, (out.get(agent) ?? 0) + n);
  }
  return out;
}
