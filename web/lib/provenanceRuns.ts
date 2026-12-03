import { clip } from "./format";
import type { Blame, BlameChange } from "./provenanceTypes";

/** A run of a file's lines that one accepted change holds (or, for none, one commit), with the commits in it. */
export type Run = { start: number; count: number; change: number; commits: number[] };

/** The file's runs: the index's ranges, those next to each other that came with one change joined. */
export function toRuns(b: Blame): Run[] {
  const out: Run[] = [];
  for (const [start, count, commit] of b.ranges) {
    const c = b.commits[commit];
    if (!c || count < 1) continue;
    const change = c.change ?? -1;
    const last = out[out.length - 1];
    if (last && last.start + last.count === start && last.change === change && (change >= 0 || last.commits[0] === commit)) {
      last.count += count;
      if (!last.commits.includes(commit)) last.commits.push(commit);
      continue;
    }
    out.push({ start, count, change, commits: [commit] });
  }
  return out;
}

/** When a change landed: its accept, else its submission. */
export const landed = (ch: BlameChange) => ch.accepted || ch.submitted || "";

export type Share = { agent: string; harness?: string; lines: number };

/** What the summary says of a file: who wrote how many of its lines, in how many tasks, first and latest. */
export function summarize(b: Blame) {
  const by = new Map<string, Share>();
  const tasks = new Set<string>();
  let none = 0;
  for (const ch of b.changes) {
    tasks.add(ch.task);
    const who = ch.author ?? "";
    const s = by.get(who) ?? { agent: who, harness: ch.harness, lines: 0 };
    s.lines += ch.lines;
    by.set(who, s);
  }
  for (const c of b.commits) if (c.change === undefined) none += c.lines;
  const dated = b.changes.filter((c) => landed(c)).sort((x, y) => (landed(x) < landed(y) ? -1 : landed(x) > landed(y) ? 1 : 0));
  return {
    shares: [...by.values()].sort((x, y) => y.lines - x.lines || (x.agent < y.agent ? -1 : 1)),
    tasks: tasks.size,
    none,
    first: dated[0],
    latest: dated[dated.length - 1],
  };
}

/**
 * How new each change is among the file's, 0 for the oldest to 1 for the newest, by when it landed: the gutter draws
 * newer work brighter.
 */
export function newness(b: Blame): number[] {
  const order = b.changes.map((c, i) => [landed(c), i] as const).sort((x, y) => (x[0] < y[0] ? -1 : x[0] > y[0] ? 1 : x[1] - y[1]));
  const out = new Array<number>(b.changes.length).fill(1);
  order.forEach(([, i], k) => (out[i] = order.length > 1 ? k / (order.length - 1) : 1));
  return out;
}

/** A short age for the gutter: 40s, 12m, 5h, 3d, 8w. */
export function shortAge(iso: string | undefined, now = Date.now()) {
  const t = iso ? Date.parse(iso) : NaN;
  if (Number.isNaN(t)) return "";
  const s = Math.max(0, (now - t) / 1000);
  if (s < 60) return `${Math.round(s)}s`;
  if (s < 3600) return `${Math.round(s / 60)}m`;
  if (s < 172800) return `${Math.round(s / 3600)}h`;
  if (s < 60 * 86400) return `${Math.round(s / 86400)}d`;
  return `${Math.round(s / (7 * 86400))}w`;
}

/** Lines from start, count long, in words. */
export const linesLabel = (start: number, count: number) => (count === 1 ? `Line ${start}` : `Lines ${start}–${start + count - 1}`);

/** A run as a screen reader hears it. */
export function runLabel(b: Blame, r: Run) {
  const ch = b.changes[r.change];
  const where = linesLabel(r.start, r.count);
  if (!ch) return `${where}: a commit no accepted change brought, ${clip(b.commits[r.commits[0]]?.subject, 80)}`;
  return `${where}: ${clip(ch.title || ch.task, 100)}, by ${clip(ch.author || "an unknown worker", 40)}${ch.reviewer ? `, reviewed by ${clip(ch.reviewer, 40)}` : ""}`;
}
