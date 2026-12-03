import "server-only";
import { cache } from "react";
import { getDiscussion, getProposal, getTimeline } from "./api";
import { buildDays, type Days } from "./days";
import type { HistoryTimeline } from "./history";
import { buildStory, type FirstMessage, type FirstVote, type Story } from "./marks";
import type { Detail } from "./types";

/** The most proposals read for the first vote: each is opened after the one before, so the first vote is almost always
 * on the first. */
const VOTE_READS = 6;
/** The talk a single read reaches back through; a swarm with more messages has its first out of reach. */
const TALK = 300;

export type Told = { story: Story; days?: Days; tl?: HistoryTimeline };

/** The story of the swarm a request reads, told once for its metadata, its page and its card. */
export const storyOf = cache((d: Detail) => loadStory(d));

/** A swarm's milestones from its detail, timeline and first proposals and messages. An index older than the timeline
 * tells only what the task list does; one that fails to answer throws, so the last good page stays up. */
export async function loadStory(d: Detail, now = Date.now()): Promise<Told> {
  const [tl, { vote, logged }, message] = await Promise.all([getTimeline(d.id), firstVote(d), firstMessage(d)]);
  if (!tl.ok && tl.error !== "not found") throw new Error(`the index isn't answering: ${tl.error}`);
  const t = tl.ok ? (tl.data as HistoryTimeline) : undefined;
  const days = t
    ? buildDays({ name: d.name, tl: t, tasks: d.task_list, members: d.member_list, proposals: d.proposals, history: d.history, started: d.charter?.started, now })
    : undefined;
  return { story: buildStory({ d, tl: t, days, vote, logged, message, now }), days, tl: t };
}

/** The first vote cast, from the proposals' threads in the order they opened: a vote comes after its proposal opened,
 * so the reads stop once the next opened after the earliest vote found; none where that can't be known. With it, when
 * each proposal read was logged: the time of the tick after its entry, as every other moment is timed, where its
 * `opened` is the round it opened in, which may be ticks before. */
async function firstVote(d: Detail): Promise<{ vote?: FirstVote; logged: Map<string, number> }> {
  const logged = new Map<string, number>();
  return { vote: await scan(d, logged), logged };
}

async function scan(d: Detail, logged: Map<string, number>): Promise<FirstVote | undefined> {
  const list = d.proposals
    .map((p) => ({ p, at: Date.parse(p.opened ?? "") }))
    .filter((x) => Number.isFinite(x.at))
    .sort((a, b) => a.at - b.at);
  if (list.length < d.proposals.length) return undefined;
  let best: FirstVote | undefined;
  for (const [i, { p, at }] of list.entries()) {
    if (best && at > best.at) return best;
    if (i >= VOTE_READS) return undefined;
    const r = await getProposal(d.id, p.id);
    if (!r.ok) {
      if (r.error === "not found") return undefined;
      throw new Error(`the index isn't answering: ${r.error}`);
    }
    const th = r.data.thread;
    // A thread past the index's cap starts later than its proposal did.
    if (th[0]?.kind !== "proposal.create") return undefined;
    const made = Date.parse(th[0].time ?? "");
    if (Number.isFinite(made)) logged.set(p.id, made);
    for (const v of th) {
      const t = Date.parse(v.time ?? "");
      if (v.kind !== "vote.cast" || !Number.isFinite(t)) continue;
      if (!best || t < best.at) best = { member: v.actor, at: t, proposal: p.id, type: p.type, choice: v.hidden ? undefined : v.decision };
      break;
    }
  }
  return best;
}

/** The swarm's first message, when one read of its talk reaches back to it. */
async function firstMessage(d: Detail): Promise<FirstMessage | undefined> {
  if (!d.messages || d.messages > TALK) return undefined;
  const r = await getDiscussion(d.id, TALK, true);
  if (!r.ok) {
    if (r.error === "not found") return undefined;
    throw new Error(`the index isn't answering: ${r.error}`);
  }
  const said = r.data.filter((p) => p.kind === "msg.post");
  if (said.length < d.messages) return undefined;
  const p = said.at(-1)!;
  const at = Date.parse(p.time ?? "");
  if (!Number.isFinite(at)) return undefined;
  return { actor: p.actor, at, task: p.task, proposal: p.proposal };
}
