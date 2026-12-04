import "server-only";
import { unstable_cache } from "next/cache";
import { cache } from "react";
import { get, getProposal, getTimeline } from "./api";
import { buildDays, type Days } from "./days";
import type { HistoryTimeline } from "./history";
import { buildStory, type FirstMessage, type FirstVote, type Story } from "./marks";
import type { Detail, Post } from "./types";

/** The most proposals read for the first vote: each is opened after the one before, so the first vote is almost always
 * on the first. */
const VOTE_READS = 6;
/** The index's talk, read back a page at a time: it keeps a swarm's latest messages, this many in all. */
const PAGE = 300;
const RECENT = 1000;

/** What a story is told from, and which of the index's reads behind it didn't answer just now. */
export type Told = { story: Story; days?: Days; tl?: HistoryTimeline; missed: ("timeline" | "proposals" | "messages")[] };

/** The story of the swarm a request reads, told once for its metadata, its page and its card. */
export const storyOf = cache((d: Detail) => loadStory(d));

/** A read of something the index may or may not hold: what it found, or that it didn't answer. */
type Got<T> = { value?: T; failed?: boolean };

/**
 * A swarm's milestones from its detail, its timeline and its first proposal, vote and message. A read that fails leaves
 * out what it would tell and says so in `missed`, so the rest is still told: an index older than the timeline tells
 * only what the task list does.
 */
export async function loadStory(d: Detail, now = Date.now()): Promise<Told> {
  const [tl, opening, vote, message] = await Promise.all([
    getTimeline(d.id),
    keptFirst(d, "opening", () => firstOpening(d)),
    keptFirst(d, "vote", () => firstVote(d)),
    keptFirst(d, "message", () => firstMessage(d)),
  ]);
  const t = tl.ok ? (tl.data as HistoryTimeline) : undefined;
  const days = t
    ? buildDays({ name: d.name, tl: t, tasks: d.task_list, members: d.member_list, proposals: d.proposals, history: d.history, started: d.charter?.started, now })
    : undefined;
  const missed: Told["missed"] = [];
  if (!tl.ok && tl.error !== "not found") missed.push("timeline");
  if (opening.failed || vote.failed) missed.push("proposals");
  if (message.failed) missed.push("messages");
  const logged = opening.value ? new Map([opening.value]) : undefined;
  return { story: buildStory({ d, tl: t, days, vote: vote.value, logged, message: message.value, now }), days, tl: t, missed };
}

/**
 * A first never changes once found, so it is kept from then on, in the data cache under its swarm and the swarm's start:
 * it stays told when the index's windows of recent messages and thread entries have moved past it, or the index doesn't
 * answer. Until it is found it is read afresh each time.
 */
async function keptFirst<T>(d: Detail, name: string, read: () => Promise<Got<T>>): Promise<Got<T>> {
  let got: Got<T> = { failed: true };
  const kept = unstable_cache(
    async () => {
      got = await read();
      if (got.value === undefined) throw new Error(`no ${name} found yet`);
      return got.value;
    },
    ["milestones-first", "1", name, d.id, d.charter?.started ?? ""],
    { revalidate: false },
  );
  return kept().then(
    (value) => ({ value }),
    () => got,
  );
}

/** The proposals in the order they opened, or none when one has no opening time. */
function opened(d: Detail) {
  const list = d.proposals
    .map((p) => ({ p, at: Date.parse(p.opened ?? "") }))
    .filter((x) => Number.isFinite(x.at))
    .sort((a, b) => a.at - b.at);
  return list.length < d.proposals.length ? [] : list;
}

/** A proposal's thread from its creation, or none when the index's cap on a thread has cut its start. */
async function thread(d: Detail, id: string): Promise<Got<Post[]>> {
  const r = await getProposal(d.id, id);
  if (!r.ok) return r.error === "not found" ? {} : { failed: true };
  return r.data.thread[0]?.kind === "proposal.create" ? { value: r.data.thread } : {};
}

/** When the first proposal's entry was logged: the tick after it, as every other moment is timed, where its `opened`
 * is the clock round it opened in, which may begin ticks before. */
async function firstOpening(d: Detail): Promise<Got<[string, number]>> {
  const first = opened(d)[0];
  if (!first) return {};
  const th = await thread(d, first.p.id);
  const at = Date.parse(th.value?.[0].time ?? "");
  return Number.isFinite(at) ? { value: [first.p.id, at] } : { failed: th.failed };
}

/** The first vote cast, from the proposals' threads in the order they opened: a vote comes after its proposal opened,
 * so the reads stop once the next opened after the earliest vote found; none where that can't be known. */
async function firstVote(d: Detail): Promise<Got<FirstVote>> {
  const list = opened(d);
  let best: FirstVote | undefined;
  for (const [i, { p, at }] of list.entries()) {
    if (best && at > best.at) break;
    if (i >= VOTE_READS) return {};
    const th = await thread(d, p.id);
    if (!th.value) return { failed: th.failed };
    for (const v of th.value) {
      const t = Date.parse(v.time ?? "");
      if (v.kind !== "vote.cast" || !Number.isFinite(t)) continue;
      if (!best || t < best.at) best = { member: v.actor, at: t, proposal: p.id, type: p.type, choice: v.hidden ? undefined : v.decision };
      break;
    }
  }
  return { value: best };
}

/** The swarm's first message, read back through the index's recent messages when they reach back to it. */
async function firstMessage(d: Detail): Promise<Got<FirstMessage>> {
  if (!d.messages || d.messages > RECENT) return {};
  const said: Post[] = [];
  let before = 0;
  for (let read = 0; read < RECENT + PAGE; ) {
    const r = await get<Post[]>(`/v1/swarms/${encodeURIComponent(d.id)}/discussion?limit=${PAGE}&all=1${before ? `&before=${before}` : ""}`);
    if (!r.ok) return r.error === "not found" ? {} : { failed: true };
    // An index that can't page back answers `before` with its newest messages again.
    if (before && r.data.some((p) => p.index >= before)) break;
    said.push(...r.data.filter((p) => p.kind === "msg.post"));
    read += r.data.length;
    if (r.data.length < PAGE) break;
    before = r.data.at(-1)!.index;
  }
  if (said.length < d.messages) return {};
  const p = said.at(-1)!;
  const at = Date.parse(p.time ?? "");
  return Number.isFinite(at) ? { value: { actor: p.actor, at, task: p.task, proposal: p.proposal } } : {};
}
