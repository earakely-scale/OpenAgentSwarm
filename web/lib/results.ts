import { plain } from "./format";
import type { Detail, Post, Task, Timeline } from "./types";
import { latestVerdict, type Verdict } from "./verdict";

/**
 * A swarm's results: every task its members accepted, as its own words tell it, grouped by the Erdős problem its title
 * names, with who did it, who reviewed it, when, and where the swarm's independent check of its code leaves it. Nothing
 * here is written by a model: each sentence is a template filled from the swarm's record.
 */

/** Where the swarm's independent check leaves a result: passed or failed at a head that holds its change, accepted
 * after the latest check, taken out of the code by a voted reset, or, with no check that says, its review alone. */
export type CheckState = "verified" | "failed" | "pending" | "dropped" | "reviewed";

export const CHECK_STATES: CheckState[] = ["verified", "failed", "pending", "dropped", "reviewed"];

export const CHECK_LABEL: Record<CheckState, string> = {
  verified: "Verified",
  failed: "Not verified",
  pending: "Not checked yet",
  dropped: "Dropped by a reset",
  reviewed: "Reviewed",
};

/** A check that covers a result: its verdict, at which head, when, and why it failed. */
export type Seen = { ok: boolean; head: string; at?: string; reason?: string; post: number };

export type Check = { state: CheckState; by?: Seen; earlier?: Seen; latest?: Seen };

export type Result = {
  id: string;
  title: string;
  /** The start of its accepted submission's summary, as plain text. */
  summary: string;
  worker?: string;
  reviewer?: string;
  /** When it was accepted. */
  at?: string;
  repo?: string;
  starter?: boolean;
  sendBacks?: number;
  /** It was accepted on a child swarm's accepted task (rules 6): no member of this swarm did it or reviewed it. */
  cited?: boolean;
  problems: number[];
  check: Check;
};

export type Tally = { id: string; n: number };

export type Group = {
  /** Its address under the results page: the problem's number, or "other". */
  key: string;
  problem?: number;
  results: Result[];
  workers: Tally[];
  reviewers: Tally[];
  first?: string;
  last?: string;
  states: Map<CheckState, number>;
};

export type Results = {
  results: Result[];
  problems: Group[];
  other?: Group;
  workers: Tally[];
  reviewers: Tally[];
  states: Map<CheckState, number>;
  /** The newest independent check of each repository, newest first. */
  checks: (Seen & { repo?: string })[];
  numbered: boolean;
};

/** Whether the swarm works on Erdős problems by number (its goal names erdosproblems.com, or a tag names them), so a
 * title's bare "#530" is problem 530. Anywhere else only "Erdős #530" is. */
export const numbered = (d: { goal: string; tags?: string[] }) => /erdosproblems\.com/i.test(d.goal) || (d.tags ?? []).some((t) => /^erd[őöo]s/i.test(t));

const NAMED = /Erd[őöo]s(?:['’]s)?(?:\s+problems?)?\s*#\s?(\d{1,4})((?:\s*(?:\/|,|and|or)\s*#\s?\d{1,4})*)/giu;
const LISTED = /#\s?(\d{1,4})/g;
/** A Formal Conjectures statement's name, erdos_261 or erdos_261.variants.i, but not a name inside another's path:
 * minimum_overlap.variants.upper.erdos_1955 is after Erdős's paper of 1955. */
const FORMAL = /(?<![\p{L}\p{N}_.])erdos_(\d{1,4})(?!\d)/gu;
/** A file, folder or module named after a problem: experiments/erdos530/, Erdos5.lean, ErdosSwarm.Erdos530Gap. */
const FILED = /(?<![\p{L}\p{N}_])[Ee]rdos(\d{1,4})(?=[/A-Z._]|$)/gu;
/** A bare "#530", but not a pull request's, an issue's or a log entry's number. */
const BARE = /(?<![\p{L}\p{N}&_#])(?<!\b(?:PRs?|pull request|pull|issues?|entry|entries|msg|message)\s*)#(\d{1,4})(?!\d)/giu;

/** The problems a text names outright: "Erdős #629/#901" and Formal Conjectures' names. */
function namedIn(text: string, add: (s: string) => void) {
  for (const m of text.matchAll(NAMED)) {
    add(m[1]);
    for (const k of (m[2] ?? "").matchAll(LISTED)) add(k[1]);
  }
  for (const m of text.matchAll(FORMAL)) add(m[1]);
}

/**
 * The Erdős problems a task names, in the order it names them, the plainest way it names any: "Erdős #629/#901" or a
 * Formal Conjectures name in its title; else a file or module named after one in its title; else, in a numbered swarm,
 * a bare "#530" there; else any of those but a bare number in its summary. A problem a title only cites beside the one
 * it names ("Erdős #44 … from the accepted #30 bound") isn't one it worked on.
 */
export function problemsOf(title: string, isNumbered: boolean, summary = ""): number[] {
  const out: number[] = [];
  const add = (s: string) => {
    const n = Number(s);
    if (n > 0 && !out.includes(n)) out.push(n);
  };
  namedIn(title, add);
  if (!out.length) for (const m of title.matchAll(FILED)) add(m[1]);
  if (!out.length && isNumbered) for (const m of title.matchAll(BARE)) add(m[1]);
  if (!out.length) {
    namedIn(summary, add);
    for (const m of summary.matchAll(FILED)) add(m[1]);
  }
  return out;
}

/** A problem's page on erdosproblems.com. */
export const problemURL = (n: number) => `https://www.erdosproblems.com/${n}`;

/** Every independent check among a swarm's own messages, newest first. */
export function verdictsOf(d: Detail, posts: Post[]): Verdict[] {
  const out: Verdict[] = [];
  let rest = posts;
  for (let v = latestVerdict(d, rest); v; v = latestVerdict(d, rest)) {
    out.push(v);
    const at = rest.findIndex((p) => p.index === v!.index);
    rest = rest.slice(at + 1);
  }
  return out;
}

type Change = { head: string; task?: string; dropped?: boolean };
/** A repository's accepted changes, oldest first, and whether the list reaches back to its first. */
type History = { list: Change[]; whole: boolean };

/** The timeline's repositories, which an index from before them leaves out. */
export type TimelineRepos = Timeline & { repos?: { name: string; steps: { head: string; task?: string; at?: string; dropped?: string }[] }[] };

/** Each repository's accepted changes: every one from the timeline where the index gives them, else the latest the
 * swarm's view lists. */
function histories(d: Detail, tl?: TimelineRepos): Map<string, History> {
  const out = new Map<string, History>();
  if (tl?.repos?.length) {
    for (const r of tl.repos) out.set(r.name, { list: r.steps.map((s) => ({ head: s.head, task: s.task, dropped: !!s.dropped })), whole: true });
    return out;
  }
  for (const r of d.repositories)
    out.set(r.name, { list: [...r.commits].reverse().map((c) => ({ head: c.sha, task: c.task })), whole: r.commits.length >= r.steps });
  return out;
}

const lastIndex = <T>(xs: T[], ok: (x: T) => boolean) => {
  for (let i = xs.length - 1; i >= 0; i--) if (ok(xs[i])) return i;
  return -1;
};

/** A check placed in its repository's history: where its head is, or -1 for a head older than the history lists. */
type Placed = Seen & { repo: string; pos: number; time: number };

function place(v: Verdict, hs: Map<string, History>): Placed | undefined {
  const seen: Seen = { ok: v.ok, head: v.head, at: v.checked, reason: v.reason, post: v.index };
  const time = Date.parse(v.checked ?? "") || 0;
  for (const [repo, h] of hs) {
    const pos = lastIndex(h.list, (c) => c.head.startsWith(v.head));
    if (pos >= 0) return { ...seen, repo, pos, time };
  }
  // A head older than every listed change of the one repository there is: placed before them all.
  if (hs.size === 1) {
    const [repo, h] = [...hs][0];
    if (!h.whole) return { ...seen, repo, pos: -1, time };
  }
  return undefined;
}

const seenOf = ({ ok, head, at, reason, post }: Placed): Seen => ({ ok, head, at, reason, post });

/**
 * Where the checks leave a result. The newest check of its repository covers it when its change is at or before the
 * checked head; one accepted after that head waits for the next check. A change the list doesn't hold is older than
 * the list when the list is the latest few; past the start of a whole one, there is no change to check.
 */
function checkOf(t: Task, hs: Map<string, History>, placed: Placed[]): Check {
  const h = t.repo ? hs.get(t.repo) : undefined;
  if (!h) return { state: "reviewed" };
  const i = lastIndex(h.list, (c) => c.task === t.id);
  if (i < 0 && h.whole) return { state: "reviewed" };
  if (i >= 0 && h.list[i].dropped) return { state: "dropped" };
  const mine = placed.filter((v) => v.repo === t.repo);
  const latest = mine[0];
  if (!latest) return { state: "reviewed" };
  const covers = (v: Placed) => (i >= 0 ? v.pos >= i : v.pos >= 0);
  if (covers(latest)) {
    const earlier = latest.ok ? undefined : mine.find((v) => v.ok && covers(v));
    return { state: latest.ok ? "verified" : "failed", by: seenOf(latest), ...(earlier ? { earlier: seenOf(earlier) } : {}) };
  }
  const after = i >= 0 || (Date.parse(t.accepted_at ?? "") || 0) > latest.time;
  return after ? { state: "pending", latest: seenOf(latest) } : { state: "reviewed" };
}

function tally(ids: (string | undefined)[]): Tally[] {
  const n = new Map<string, number>();
  for (const id of ids) if (id) n.set(id, (n.get(id) ?? 0) + 1);
  return [...n].map(([id, k]) => ({ id, n: k })).sort((a, b) => b.n - a.n || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
}

export function statesOf(rs: Result[]): Map<CheckState, number> {
  const m = new Map<CheckState, number>();
  for (const r of rs) m.set(r.check.state, (m.get(r.check.state) ?? 0) + 1);
  return m;
}

function group(key: string, rs: Result[], problem?: number): Group {
  return {
    key,
    problem,
    results: rs,
    workers: tally(rs.map((r) => r.worker)),
    reviewers: tally(rs.map((r) => r.reviewer)),
    first: rs.at(-1)?.at,
    last: rs[0]?.at,
    states: statesOf(rs),
  };
}

const newest = (a: Result, b: Result) => String(b.at ?? "").localeCompare(String(a.at ?? "")) || (a.id < b.id ? -1 : 1);

/** A swarm's results from its view, the checks among its latest messages, and its timeline when the index gives one. */
export function resultsOf(d: Detail, posts: Post[] = [], tl?: TimelineRepos): Results {
  const isNumbered = numbered(d);
  const hs = histories(d, tl);
  const placed = verdictsOf(d, posts)
    .map((v) => place(v, hs))
    .filter((v): v is Placed => !!v);
  const results: Result[] = d.task_list
    .filter((t) => t.status === "accepted")
    .map((t) => ({
      id: t.id,
      title: t.title,
      summary: plain(t.summary, 320),
      worker: t.worker,
      reviewer: t.reviewer,
      at: t.accepted_at ?? t.updated,
      repo: t.repo,
      starter: t.starter,
      sendBacks: t.send_backs,
      cited: !!t.cited_from || undefined,
      problems: problemsOf(t.title, isNumbered, t.summary),
      check: checkOf(t, hs, placed),
    }))
    .sort(newest);
  const byProblem = new Map<number, Result[]>();
  for (const r of results) for (const n of r.problems) byProblem.set(n, [...(byProblem.get(n) ?? []), r]);
  const problems = [...byProblem]
    .map(([n, rs]) => group(String(n), rs, n))
    .sort((a, b) => b.results.length - a.results.length || String(b.last ?? "").localeCompare(String(a.last ?? "")) || a.problem! - b.problem!);
  const rest = results.filter((r) => r.problems.length === 0);
  const repos = new Set<string>();
  const checks = placed.filter((v) => !repos.has(v.repo) && repos.add(v.repo)).map((v) => ({ ...seenOf(v), repo: v.repo }));
  return {
    results,
    problems,
    other: rest.length ? group("other", rest) : undefined,
    workers: tally(results.map((r) => r.worker)),
    reviewers: tally(results.map((r) => r.reviewer)),
    states: statesOf(results),
    checks,
    numbered: isNumbered,
  };
}

/** Results a group's page lists, newest first; later ones go on its numbered pages. */
export const PER_PAGE = 50;

/** How many pages a group's results fill. */
export const pagesOf = (g: Group) => Math.max(1, Math.ceil(g.results.length / PER_PAGE));

/** The group an address under the results page names: a problem by its number as the page writes it, or "other". */
export function groupAt(r: Results, key: string): Group | undefined {
  if (key === "other") return r.other;
  return /^[1-9]\d{0,3}$/.test(key) ? r.problems.find((g) => g.key === key) : undefined;
}

/** What a group is called: "Erdős Problem #530", or the rest. */
export const groupName = (g: Group, all = false) => (g.problem !== undefined ? `Erdős Problem #${g.problem}` : all ? "Accepted work" : "Other accepted work");

/** The states a filter offers: those the results hold, when they hold more than one. */
export const offered = (states: Map<CheckState, number>) => {
  const have = CHECK_STATES.filter((s) => (states.get(s) ?? 0) > 0);
  return have.length > 1 ? have : [];
};

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** A day as the results say it, in UTC: "3 Dec 2026". */
export function dayOf(iso?: string): string {
  const t = Date.parse(iso ?? "");
  if (Number.isNaN(t)) return "";
  const d = new Date(t);
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]} ${d.getUTCFullYear()}`;
}

/** Two days as a span: "2–10 Dec 2026", "28 Nov – 3 Dec 2026", or one day. */
export function spanOf(from?: string, to?: string): string {
  const [a, b] = [dayOf(from), dayOf(to)];
  if (!a || !b || a === b) return a || b;
  const [ad, am, ay] = a.split(" ");
  const [, bm, by] = b.split(" ");
  if (ay !== by) return `${a} – ${b}`;
  return am === bm ? `${ad}–${b}` : `${ad} ${am} – ${b}`;
}

/** Results per UTC day from `start` to `end`, for a strip of bars. */
export function perDay(rs: Result[], start: number, end: number): number[] {
  const day = 86_400_000;
  const first = Math.floor(start / day);
  const n = Math.max(1, Math.floor(end / day) - first + 1);
  const out = new Array<number>(n).fill(0);
  for (const r of rs) {
    const t = Date.parse(r.at ?? "");
    if (Number.isNaN(t)) continue;
    const i = Math.floor(t / day) - first;
    if (i >= 0 && i < n) out[i]++;
  }
  return out;
}
