import "server-only";
import { unstable_cache } from "next/cache";
import { getTask, getTaskDiff } from "./api";
import { codeOfDay, postsOfDay, threadsOf, type CodeDay } from "./dayRead";
import { DAY_MS, HOUR, type Days } from "./days";
import { declsInPatch, type PatchDecl } from "./declsPatch";
import { highlightsOf, type Report } from "./digest";
import { plain } from "./format";
import type { HistoryTimeline } from "./history";
import type { Detail, FileStat, Post, Read, TaskDetail } from "./types";

/** One of the span's results told in full, from its task's own record and its change: what its reviewer wrote on
 * accepting it, the files it changed and the Lean declarations it added. `unread` when its record didn't answer. */
export type Highlight = {
  task: string;
  note?: string;
  reviewer?: string;
  repo?: string;
  head?: string;
  /** Its change's files with the most changed lines, and how many it changed in all. */
  files?: FileStat[];
  fileCount?: number;
  added?: number;
  removed?: number;
  decls?: PatchDecl[];
  declsCut?: boolean;
  unread?: boolean;
};

/** A thread argued over in the span: a task's with a send-back or many messages, or a vote's. Counts are of the span. */
export type Debate = {
  key: string;
  task?: string;
  proposal?: string;
  messages: number;
  backs: number;
  people: string[];
  /** The latest send-back's note, and the latest message, in the span. */
  note?: { by: string; at: number; text: string };
  last?: { actor: string; at: number; text: string };
};

export type ReportReads = {
  /** The span's messages as the index's latest it keeps hold them: how many, whether they reach back to its start, and
   * who said how many. */
  said: { n: number; complete: boolean; byAgent: [string, number][] };
  debates: Debate[];
  highlights: Highlight[];
  code: CodeDay[];
  /** Reads that didn't answer, so their parts say so: the talk, a task's record, a result's change, the code. */
  failed: ("talk" | "tasks" | "changes" | "code")[];
};

/** How many results a span tells in full, and how many threads it reads to find its debates. */
export const HIGHLIGHTS = 6;
const DEBATE_READS = 6;
export const DEBATES = 5;
/** A thread with this many messages in the span is a debate without a send-back. */
const MANY = 3;
/** The most files a highlight names. */
const FILES = 4;

const churn = (f: FileStat) => (f.binary ? 1 : f.added + f.removed);
const within = (p: Post, r: Pick<Report, "start" | "end">) => {
  const t = Date.parse(p.time ?? "");
  return t >= r.start && t < r.end;
};

/** A highlight from its task's record and its change's patch. */
function highlightOf(id: string, t: Read<TaskDetail>, diff: Read<{ patch: string; truncated?: boolean }> | undefined, r: Report): Highlight {
  if (!t.ok) return { task: id, unread: true };
  const accept = [...t.data.thread].reverse().find((p) => p.kind === "task.review" && p.decision === "accept" && within(p, r));
  const ch = t.data.change;
  const files = ch?.accepted && ch.files ? [...ch.files].sort((a, b) => churn(b) - churn(a)) : undefined;
  return {
    task: id,
    note: accept?.text ? plain(accept.text, 280) : undefined,
    reviewer: accept?.actor,
    ...(ch?.accepted ? { repo: ch.repo, head: ch.head, added: ch.added, removed: ch.removed } : {}),
    ...(files ? { files: files.slice(0, FILES), fileCount: files.length } : {}),
    ...(diff?.ok && ch?.accepted ? { decls: declsInPatch(diff.data.patch ?? ""), ...(diff.data.truncated ? { declsCut: true } : {}) } : {}),
  };
}

/** A task's thread as a debate, counted over the span. */
function debateOf(t: TaskDetail, r: Report): Debate {
  const mine = t.thread.filter((p) => within(p, r));
  const said = mine.filter((p) => p.kind === "msg.post");
  const backs = mine.filter((p) => p.kind === "task.review" && p.decision !== "accept");
  const people = [...new Set([...said, ...backs].map((p) => p.actor))];
  const back = backs.at(-1);
  const last = said.at(-1);
  return {
    key: `t ${t.id}`,
    task: t.id,
    messages: said.length,
    backs: backs.length,
    people,
    ...(back?.text ? { note: { by: back.actor, at: Date.parse(back.time!), text: plain(back.text, 260) } } : {}),
    ...(last ? { last: { actor: last.actor, at: Date.parse(last.time!), text: plain(last.text, 220) } } : {}),
  };
}

/** The tasks whose threads may hold the span's debates, likeliest first: those sent back in it, those its messages
 * crowd, and those with many messages in all that moved in it. */
function candidates(d: Detail, r: Report, threads: ReturnType<typeof threadsOf>): string[] {
  const score = new Map<string, number>();
  const add = (id: string, n: number) => score.set(id, (score.get(id) ?? 0) + n);
  for (const b of r.backs) add(b.task, 4);
  for (const t of threads) if (t.task) add(t.task, t.posts.length);
  const moved = new Set([...r.accepts.map((a) => a.task), ...r.backs.map((b) => b.task)]);
  for (const t of d.task_list) if (moved.has(t.id) && (t.messages ?? 0) >= 2 * MANY) add(t.id, (t.messages ?? 0) / 4);
  return [...score].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1)).map(([id]) => id);
}

/** What the span's report reads beyond its facts. With `strict`, a read that fails throws, so nothing failed is kept. */
async function readsOf(d: Detail, tl: HistoryTimeline, r: Report, days: Days, strict: boolean): Promise<ReportReads> {
  const failed = new Set<ReportReads["failed"][number]>();
  const fail = (what: ReportReads["failed"][number], error: string) => {
    if (strict) throw new Error(error);
    failed.add(what);
  };
  const [talk, code] = await Promise.all([
    postsOfDay(d.id, r, strict),
    codeOfDay(d, tl, r, days, strict).catch((e) => {
      fail("code", String(e));
      return [] as CodeDay[];
    }),
  ]);
  if (talk.failed) failed.add("talk");
  const said = talk.posts.filter((p) => p.kind === "msg.post");
  const spoke = new Map<string, number>();
  for (const p of said) spoke.set(p.actor, (spoke.get(p.actor) ?? 0) + 1);
  const threads = threadsOf(said);

  const picked = highlightsOf(r, HIGHLIGHTS).map((a) => a.task);
  const debating = candidates(d, r, threads).slice(0, DEBATE_READS);
  const ids = [...new Set([...picked, ...debating])];
  const reads = new Map(await Promise.all(ids.map(async (id) => [id, await getTask(d.id, id)] as const)));
  const diffs = new Map(await Promise.all(picked.map(async (id) => [id, await getTaskDiff(d.id, id)] as const)));
  for (const t of reads.values()) if (!t.ok) fail("tasks", t.error);
  for (const x of diffs.values()) if (!x.ok && x.error !== "not found") fail("changes", x.error);

  const debates: Debate[] = [];
  for (const id of debating) {
    const t = reads.get(id);
    if (!t?.ok) continue;
    const x = debateOf(t.data, r);
    if (x.backs > 0 || x.messages >= MANY) debates.push(x);
  }
  for (const t of threads)
    if (t.proposal && t.posts.length >= MANY) {
      const last = t.posts.at(-1)!;
      debates.push({ key: t.key, proposal: t.proposal, messages: t.posts.length, backs: 0, people: t.people, last: { actor: last.actor, at: Date.parse(last.time!), text: plain(last.text, 220) } });
    }
  debates.sort((a, b) => b.backs * 4 + b.messages - (a.backs * 4 + a.messages) || (b.last?.at ?? 0) - (a.last?.at ?? 0));

  return {
    said: { n: said.length, complete: talk.complete, byAgent: [...spoke] },
    debates: debates.slice(0, DEBATES),
    highlights: picked.map((id) => highlightOf(id, reads.get(id)!, diffs.get(id), r)),
    code,
    failed: [...failed],
  };
}

/** How long after a span ends the index may still be taking in its last entries, before its reads are kept. */
const SETTLE_MS = HOUR;

/**
 * A span's reads, kept for a day once the span is over and settled, since what was said, accepted and changed in it
 * doesn't change after; a span under way is read afresh. A read that fails isn't kept.
 */
export async function reportReads(d: Detail, tl: HistoryTimeline, r: Report, days: Days, now: number): Promise<ReportReads> {
  if (now >= r.end + SETTLE_MS) {
    const kept = unstable_cache(() => readsOf(d, tl, r, days, true), ["report-reads", "1", d.id, r.key], { revalidate: DAY_MS / 1000 });
    const got = await kept().catch(() => undefined);
    if (got) return got;
  }
  return readsOf(d, tl, r, days, false);
}
