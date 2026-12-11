import "server-only";
import { unstable_cache } from "next/cache";
import { get, getDiff, getTask, getTimeline } from "./api";
import { buildDays, DAY_MS, HOUR, type DayFacts, type Days } from "./days";
import { declsInPatch, type PatchDecl } from "./declsPatch";
import { plain } from "./format";
import { headAt, type HistoryTimeline, type Step } from "./history";
import type { Detail, FileStat, Post, Read } from "./types";

/** A swarm's days, told from its timeline; "not found" from an index older than the timeline. */
export async function loadDays(d: Detail, now = Date.now()): Promise<Read<Days> & { tl?: HistoryTimeline }> {
  const tl = await getTimeline(d.id);
  if (!tl.ok) return tl;
  const days = buildDays({
    name: d.name,
    tl: tl.data,
    tasks: d.task_list,
    members: d.member_list,
    proposals: d.proposals,
    history: d.history,
    started: d.charter?.started,
    now,
  });
  return { ok: true, data: days, tl: tl.data };
}

/** A stretch of the swarm's life a page tells: a day or a week, from its start to just before its end. */
export type Span = { start: number; end: number };

/** The index pages back through its latest messages this many at a time, and keeps this many in all. */
const PAGE = 300;
const RECENT = 1000;

/** `failed` when a read of the talk didn't answer, which `complete` alone can't tell from talk older than the index keeps. */
export type DayPosts = { posts: Post[]; complete: boolean; failed?: boolean };

/** The day's messages, oldest first, read back page by page from the newest until the day's start is passed.
 * `complete` unless the index's recent messages begin after the day did, or the index is one that can't page back
 * and answers `before` with its newest messages again. With `strict`, a failed read throws. */
export async function postsOfDay(id: string, f: Span, strict = false): Promise<DayPosts> {
  const out: Post[] = [];
  let before = 0;
  let read = 0;
  for (let page = 0; page * PAGE < RECENT + PAGE; page++) {
    const q = `/v1/swarms/${encodeURIComponent(id)}/discussion?limit=${PAGE}&all=1${before ? `&before=${before}` : ""}`;
    const r = await get<Post[]>(q);
    if (!r.ok) {
      if (strict) throw new Error(r.error);
      return { posts: out.reverse(), complete: false, failed: true };
    }
    if (before && r.data.some((p) => p.index >= before)) return { posts: out.reverse(), complete: false };
    const list = r.data;
    read += list.length;
    for (const p of list) {
      const t = Date.parse(p.time ?? "");
      if (t >= f.start && t < f.end) out.push(p);
    }
    const oldest = list.at(-1);
    if (!oldest) return { posts: out.reverse(), complete: read < RECENT };
    if (Date.parse(oldest.time ?? "") < f.start) return { posts: out.reverse(), complete: true };
    if (list.length < PAGE) return { posts: out.reverse(), complete: read < RECENT };
    before = oldest.index;
  }
  return { posts: out.reverse(), complete: false };
}

/** The most send-backs a day reads the notes of, newest first. */
const NOTES = 8;

/** What each reviewer wrote when sending work back that day, by task and time, from the tasks' threads. */
export async function sendBackNotes(id: string, f: DayFacts, strict = false): Promise<Map<string, string>> {
  const tasks = [...new Set([...f.backs].reverse().map((b) => b.task))].slice(0, NOTES);
  const reads = await Promise.all(tasks.map((t) => getTask(id, t)));
  const out = new Map<string, string>();
  for (const r of reads) {
    if (!r.ok) {
      if (strict) throw new Error(r.error);
      continue;
    }
    for (const p of r.data.thread) {
      const t = Date.parse(p.time ?? "");
      if (p.kind === "task.review" && p.decision !== "accept" && t >= f.start && t < f.end && p.text) out.set(`${r.data.id} ${t}`, plain(p.text, 260));
    }
  }
  return out;
}

export type CodeChange = Step & { subject?: string; title?: string };
/** A repository's day; one with no changes is a day older than every commit this index lists. */
export type CodeDay = {
  repo: string;
  changes: CodeChange[];
  from?: string;
  to?: string;
  /** What changed over the day, from its head at the start to its head at the end. */
  files?: FileStat[];
  added?: number;
  removed?: number;
  /** The index lists only the repository's latest commits, so the day's changes may be more than these. */
  partial: boolean;
  /** The Lean declarations its changes added over the span, read from the diff, which the index cuts past its size
   * limit (`declsCut`). */
  decls?: PatchDecl[];
  declsCut?: boolean;
};

/** How many commits a repository's entry in the swarm's detail lists at most. */
const LISTED = 40;

/**
 * Each repository's accepted changes that day, and what they changed together: from the timeline's record of every
 * change when the index gives one, else from the latest commits, timed by their tasks' accepts.
 */
export async function codeOfDay(d: Detail, tl: HistoryTimeline, f: Span, days: Days, strict = false): Promise<CodeDay[]> {
  const accepted = new Map<string, number>();
  for (const s of days.steps) if (s.kind === "accepted") accepted.set(s.task, s.at);
  const out: CodeDay[] = [];
  for (const repo of d.repositories.slice(0, 4)) {
    const subject = new Map(repo.commits.map((c) => [c.sha, c.subject]));
    let list: Step[];
    let partial: boolean;
    const lives = tl.repos?.find((r) => r.name === repo.name);
    if (lives) {
      list = lives.steps
        .map((s) => ({ head: s.head, task: s.task, author: s.author, at: Date.parse(s.at ?? ""), dropped: s.dropped ? Date.parse(s.dropped) : undefined }))
        .filter((s) => Number.isFinite(s.at));
      partial = false;
    } else {
      list = repo.commits.flatMap((c) => {
        const at = c.task ? accepted.get(c.task) : undefined;
        return at === undefined ? [] : [{ head: c.sha, task: c.task, author: c.author, at }];
      });
      partial = repo.commits.length >= LISTED;
    }
    list.sort((a, b) => a.at - b.at);
    const changes = list.filter((s) => s.at >= f.start && s.at < f.end).map((s) => ({ ...s, subject: subject.get(s.head), title: s.task ? days.titleOf.get(s.task) : undefined }));
    // A day older than the commits listed is one this index can't tell the code of.
    const unknown = partial && (!list.length || f.start < list[0].at);
    if (!changes.length) {
      if (unknown && f.end <= (list[0]?.at ?? Infinity)) out.push({ repo: repo.name, changes: [], partial: true });
      continue;
    }
    const to = headAt(list, f.end - 1).step?.head;
    const before = headAt(list, f.start - 1).step?.head;
    const known = before !== undefined || !partial;
    const day: CodeDay = { repo: repo.name, changes, from: before, to, partial: partial && before === undefined };
    if (to && known && to !== before) {
      const diff = await getDiff(d.id, repo.name, before, to);
      if (diff.ok)
        Object.assign(day, {
          files: diff.data.files,
          added: sum(diff.data.files, "added"),
          removed: sum(diff.data.files, "removed"),
          decls: declsInPatch(diff.data.patch ?? ""),
          ...(diff.data.truncated ? { declsCut: true } : {}),
        });
      else if (strict) throw new Error(diff.error);
    }
    out.push(day);
  }
  return out;
}

const sum = (files: FileStat[], k: "added" | "removed") => files.reduce((n, x) => n + x[k], 0);

/** What a day's page reads beyond its facts: its messages, its send-back notes and its code. */
export type DayReads = { talk: DayPosts; notes: Map<string, string>; code: CodeDay[] };

/** How long after a day ends the index may still be taking in its last entries, before its reads are kept. */
const SETTLE_MS = HOUR;

async function readsOf(d: Detail, tl: HistoryTimeline, f: DayFacts, days: Days, strict: boolean) {
  const [talk, notes, code] = await Promise.all([postsOfDay(d.id, f, strict), sendBackNotes(d.id, f, strict), codeOfDay(d, tl, f, days, strict)]);
  return { talk, notes: [...notes], code };
}

/**
 * A day's reads, kept for a day once the day is over and settled, since what it said, what was sent back and what
 * the code became don't change after; today's are read afresh. A read that fails isn't kept.
 */
export async function dayReads(d: Detail, tl: HistoryTimeline, f: DayFacts, days: Days, now: number): Promise<DayReads> {
  let r: Awaited<ReturnType<typeof readsOf>> | undefined;
  if (now >= f.end + SETTLE_MS) {
    const kept = unstable_cache(() => readsOf(d, tl, f, days, true), ["day-reads", d.id, f.key], { revalidate: DAY_MS / 1000 });
    r = await kept().catch(() => undefined);
  }
  r ??= await readsOf(d, tl, f, days, false);
  return { talk: r.talk, notes: new Map(r.notes), code: r.code };
}

export type Thread = { key: string; task?: string; proposal?: string; posts: Post[]; people: string[] };

/** The day's conversations, the busiest first: a task's thread, a proposal's, or the swarm's own. */
export function threadsOf(posts: Post[]): Thread[] {
  const by = new Map<string, Thread>();
  for (const p of posts) {
    const key = p.task ? `t ${p.task}` : p.proposal ? `p ${p.proposal}` : "swarm";
    let t = by.get(key);
    if (!t) by.set(key, (t = { key, task: p.task, proposal: p.proposal, posts: [], people: [] }));
    t.posts.push(p);
    if (!t.people.includes(p.actor)) t.people.push(p.actor);
  }
  return [...by.values()].sort((a, b) => b.posts.length - a.posts.length || (b.posts.at(-1)?.index ?? 0) - (a.posts.at(-1)?.index ?? 0));
}
