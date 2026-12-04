/**
 * A file's life, change by change, as the file view's player plays it: the commits that changed it (the index's file
 * history, oldest first), its text after each, and who wrote each of its lines then. Who wrote a line comes from the
 * index's blame at that commit where the player read one, and otherwise from the steps before it, each step's new
 * lines its own, carried through the diff from one step's text to the next.
 */

import type { Blame } from "./provenanceTypes";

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
  /** The file's lines at the head, which the growth chart is drawn to until the steps it reads say more. */
  lines: number;
  /** The commit the page shows, when it isn't the head: the player opens at it. */
  at?: string;
};

/** As many changes as the index lists of a file's history (internal/index/code.go's MaxFileLog). */
export const MAX_FILE_LOG = 30;

/** The address's fragment that opens the player, at a step when it names one by its commit: #life, #life-1a2b3c4. */
export function lifeHash(hash: string): { sha?: string } | undefined {
  const m = /^#life(?:-([0-9a-f]{7,40}))?$/.exec(hash);
  return m ? { sha: m[1] } : undefined;
}

export const lifeAnchor = (sha: string) => `#life-${sha.slice(0, 7)}`;

/** The step a fragment names: the commit it gives by a prefix of its id, else the first. */
export function stepOf(steps: LifeStep[], sha?: string) {
  if (!sha) return 0;
  const i = steps.findIndex((s) => s.sha.startsWith(sha));
  return i < 0 ? 0 : i;
}

/** What changed from one text to the next: old lines [a0, a1) became new lines [b0, b1), in order. */
export type Region = { a0: number; a1: number; b0: number; b1: number };

/** Past this many lines changed between two steps, the part between their common start and end is taken as rewritten. */
const MAX_EDITS = 800;

/**
 * Myers' shortest edit script between two sequences of line ids: 0 a line kept, 1 one of `a` dropped, 2 one of `b`
 * added, in order; undefined past `max` edits.
 */
function myers(a: Int32Array, b: Int32Array, max: number): Uint8Array | undefined {
  const n = a.length;
  const m = b.length;
  const off = max + 1;
  const v = new Int32Array(2 * max + 3).fill(-1);
  v[off + 1] = 0;
  const trace: Int32Array[] = [];
  /** The furthest x diagonal k reaches at step d from the row before, and whether it got there by adding a line. */
  const reach = (snap: (k: number) => number, k: number, d: number): [number, boolean] => {
    const down = d === 0 || k < d ? snap(k + 1) : -1;
    const right = k > -d && snap(k - 1) >= 0 ? snap(k - 1) + 1 : -1;
    const downOk = down >= 0 && down - k >= 0 && down - k <= m && down <= n;
    const rightOk = right >= 0 && right <= n && right - k >= 0 && right - k <= m;
    if (downOk && (!rightOk || down >= right)) return [down, true];
    return rightOk ? [right, false] : [-1, false];
  };
  for (let d = 0; d <= max; d++) {
    trace.push(v.slice(off - d - 1, off + d + 2));
    for (let k = -d; k <= d; k += 2) {
      let [x] = reach((j) => v[off + j], k, d);
      if (x < 0) {
        v[off + k] = -1;
        continue;
      }
      let y = x - k;
      while (x < n && y < m && a[x] === b[y]) {
        x++;
        y++;
      }
      v[off + k] = x;
      if (x === n && y === m) {
        const ops: number[] = [];
        for (let e = d; e > 0; e--) {
          const snap = trace[e];
          const k2 = x - y;
          const [px, added] = reach((j) => snap[j + e + 1], k2, e);
          const pk = added ? k2 + 1 : k2 - 1;
          const from = added ? px : px - 1;
          const fy = from - pk;
          while (x > px && y > px - k2) {
            ops.push(0);
            x--;
            y--;
          }
          ops.push(added ? 2 : 1);
          x = from;
          y = fy;
        }
        while (x > 0 && y > 0) {
          ops.push(0);
          x--;
          y--;
        }
        return Uint8Array.from(ops.reverse());
      }
    }
  }
  return undefined;
}

/** What changed from `a` to `b`, line by line. */
export function lineDiff(a: readonly string[], b: readonly string[]): Region[] {
  const n = a.length;
  const m = b.length;
  let start = 0;
  while (start < n && start < m && a[start] === b[start]) start++;
  let end = 0;
  while (end < n - start && end < m - start && a[n - 1 - end] === b[m - 1 - end]) end++;
  const whole: Region = { a0: start, a1: n - end, b0: start, b1: m - end };
  if (whole.a0 === whole.a1 && whole.b0 === whole.b1) return [];
  if (whole.a0 === whole.a1 || whole.b0 === whole.b1) return [whole];
  const ids = new Map<string, number>();
  const id = (s: string) => ids.get(s) ?? (ids.set(s, ids.size), ids.size - 1);
  const x = Int32Array.from(a.slice(whole.a0, whole.a1), id);
  const y = Int32Array.from(b.slice(whole.b0, whole.b1), id);
  const ops = myers(x, y, Math.min(MAX_EDITS, x.length + y.length));
  if (!ops) return [whole];
  const out: Region[] = [];
  let i = whole.a0;
  let j = whole.b0;
  let open: Region | undefined;
  for (const op of ops) {
    if (op === 0) {
      if (open) out.push(open);
      open = undefined;
      i++;
      j++;
      continue;
    }
    open ??= { a0: i, a1: i, b0: j, b1: j };
    if (op === 1) open.a1 = ++i;
    else open.b1 = ++j;
  }
  if (open) out.push(open);
  return out;
}

/**
 * Who wrote each line: a step's index, UNKNOWN, or an older commit blame credits (ELDER - its index among the
 * player's older commits), which the history the index lists starts after, or which wrote the line at another path.
 */
export const UNKNOWN = -1;
export const ELDER = -2;

/** A commit older than the listed history, or at another path, that blame credits with lines of the file. */
export type Elder = {
  sha: string;
  subject: string;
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
export function fromBlame(blame: Blame, length: number, steps: Map<string, number>, elders: Elder[], index: Map<string, number>): Int32Array {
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
        elders.push({ sha: c.sha, subject: c.subject, path: c.path, task: ch?.task, title: ch?.title, author: ch?.author, harness: ch?.harness, reviewer: ch?.reviewer, accepted: ch?.accepted });
        index.set(c.sha + "\u0000" + (c.path ?? ""), e);
      }
      who = ELDER - e;
    }
    for (let i = start - 1; i < start - 1 + count && i < length; i++) if (i >= 0) out[i] = who;
  }
  return out;
}

/** A row of a step's view: a line kept, added or dropped (with the line it rewrites, if any), or unchanged ones folded. */
export type Row =
  | { k: "keep"; n: number }
  | { k: "add"; n: number; pair?: number }
  | { k: "del"; o: number; pair?: number }
  | { k: "fold"; at: number; count: number; id: string; added?: boolean };

/** Unchanged lines shown on each side of a change. */
export const CONTEXT = 3;
/** Lines of a step that writes the whole file shown before the rest is folded. */
export const SHOWN = 200;

/**
 * A step's rows: what changed, with CONTEXT unchanged lines either side and the rest folded unless `open` names the
 * fold. A step with nothing before it to compare (`whole`) shows all its lines, as far as SHOWN.
 */
export function rowsOf(regions: Region[], length: number, open: ReadonlySet<string>, whole = false): Row[] {
  const out: Row[] = [];
  const keep = (from: number, to: number, lead: boolean, trail: boolean) => {
    const n = to - from;
    const head = lead ? 0 : CONTEXT;
    const tail = trail ? 0 : CONTEXT;
    const id = `k${from}`;
    if (whole || n <= head + tail + 1 || open.has(id)) {
      for (let i = from; i < to; i++) out.push({ k: "keep", n: i });
      return;
    }
    for (let i = from; i < from + head; i++) out.push({ k: "keep", n: i });
    out.push({ k: "fold", at: from + head, count: n - head - tail, id });
    for (let i = to - tail; i < to; i++) out.push({ k: "keep", n: i });
  };
  let b = 0;
  regions.forEach((r, x) => {
    if (r.b0 > b) keep(b, r.b0, x === 0, false);
    const pairs = Math.min(r.a1 - r.a0, r.b1 - r.b0);
    for (let i = r.a0; i < r.a1; i++) out.push({ k: "del", o: i, pair: i - r.a0 < pairs ? r.b0 + i - r.a0 : undefined });
    for (let i = r.b0; i < r.b1; i++) out.push({ k: "add", n: i, pair: i - r.b0 < pairs ? r.a0 + i - r.b0 : undefined });
    b = r.b1;
  });
  if (b < length) keep(b, length, regions.length === 0, true);
  if (!whole) return out;
  // A whole file is shown as far as SHOWN lines, the rest folded until asked for.
  const lines = out.filter((r) => r.k !== "del").length;
  if (lines <= SHOWN || open.has("rest")) return out;
  let seen = 0;
  const cut = out.findIndex((r) => r.k !== "del" && ++seen > SHOWN);
  const rest = out.slice(cut).filter((r) => r.k !== "del");
  const first = rest[0] as { n: number };
  return [...out.slice(0, cut), { k: "fold", at: first.n, count: rest.length, id: "rest", added: rest.every((r) => r.k === "add") }];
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

/** Shades of a harness's colour for its second, third and fourth agent of a file, as Who wrote this draws them. */
const SHADES = [100, 72, 52, 38];

/**
 * Each agent's colour: its harness's, an agent after the first of a harness a lighter shade of it, in the order the
 * agents first wrote the file, so a colour stays an agent's as the player moves.
 */
export function agentColours(agents: { agent: string; harness?: string }[], harnessColour: (h?: string) => string): Map<string, string> {
  const out = new Map<string, string>();
  const seen = new Map<string, number>();
  for (const a of agents) {
    if (!a.agent || out.has(a.agent)) continue;
    const c = harnessColour(a.harness);
    const k = seen.get(c) ?? 0;
    seen.set(c, k + 1);
    out.set(a.agent, k ? `color-mix(in srgb, ${c} ${SHADES[k % 4]}%, #ffffff)` : c);
  }
  return out;
}
