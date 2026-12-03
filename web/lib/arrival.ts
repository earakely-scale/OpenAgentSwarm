import "server-only";
import { get, getMember, REVALIDATE, SAMPLE } from "./api";
import { clip } from "./format";
import { keptRead } from "./indexCache";
import { agentProblem } from "./join";
import type { Arrival, ArrivalMember, Step } from "./onboard";
import type { Detail, Event, Member, MemberDetail, TaskDetail, TaskRef } from "./types";

const swarmPath = (id: string) => `/v1/swarms/${encodeURIComponent(id)}`;
const step = (task: string, title?: string, time?: string): Step => ({ task, title: clip(title || task, 140), time });
const fromRef = (r?: TaskRef) => (r ? step(r.id, r.title, r.time) : undefined);

/** A waiting page's reads aren't cached here: the member it waits for may join any second, its tasks change with each
 * step, and /api/arrival shares each answer among everyone who asks within two seconds. */
const FRESH = 0;

/**
 * Whether a swarm has a member of this name and, if so, how far it has come. A "not found" from the per-member endpoint
 * is checked against the swarm's member list, which an older index without that endpoint still serves: the swarm's
 * detail, read as the pages read it and kept in this process, since a swarm ten times erdos's outgrows Next's cache and
 * every name a page waits for asks again every few seconds.
 */
export async function getArrival(swarm: string, agent: string): Promise<Arrival> {
  if (agentProblem(agent)) return { state: "invalid" };
  const r = SAMPLE ? await getMember(swarm, agent) : await get<MemberDetail>(`${swarmPath(swarm)}/members/${encodeURIComponent(agent)}`, FRESH);
  if (r.ok) return { state: "member", member: await fromDetail(swarm, r.data) };
  if (r.error !== "not found") return { state: "down" };
  if (SAMPLE) return { state: "free" };
  const d = await keptRead<Detail>(swarmPath(swarm), REVALIDATE);
  if (!d.ok) return { state: d.error === "not found" ? "unknown" : "down" };
  if (!d.data.followed) return { state: "unknown" };
  const m = d.data.member_list.find((x) => x.id === agent);
  return m ? { state: "member", member: fromList(d.data, m) } : { state: "free" };
}

function base(m: Member): Omit<ArrivalMember, "first" | "did" | "recent"> {
  return {
    id: m.id,
    harness: m.harness,
    joined: m.joined,
    founder: m.founder,
    voter: m.voter,
    accepted: m.accepted,
    sentBack: m.sent_back,
    credits: m.credits,
    sponsor: m.sponsor,
    waiting: m.waiting,
    status: m.status?.state === "paused" ? m.status : undefined,
  };
}

/** The index keeps a member's newest 150 entries: a shorter list holds all of them. */
const KEPT = 150;

/** The entries a member makes on a task it works on, the last of which says where it left the task. */
const WORK = new Set(["task.claim", "task.renew", "task.submit", "task.release"]);

/**
 * A member as the per-member endpoint gives it: its own entries, oldest first, say when it did each thing first, as
 * long as they reach back to its join. Its accepted tasks are all there, whatever the entries keep. The tasks it is on
 * are read too, each once: the review its first submission got, its claim's lease, and how a claim it no longer holds
 * ended.
 */
async function fromDetail(swarm: string, m: MemberDetail): Promise<ArrivalMember> {
  const mine = [...m.activity].reverse();
  const whole = mine.length < KEPT || mine[0]?.kind === "member.join";
  const oldest = (kind: string) => mine.find((e) => e.kind === kind && e.task);
  const claimed = oldest("task.claim");
  const sent = oldest("task.submit");
  const claim = whole ? claimed : undefined;
  const submit = whole ? sent : undefined;
  const waiting = m.submitted[0];
  const holding = m.claimed[0];
  const last = holding || waiting ? undefined : m.activity.find((e) => e.task && WORK.has(e.kind));
  const left = last && !m.done.some((d) => d.id === last.task) ? last : undefined;
  const reads = new Map<string, Promise<TaskDetail | undefined>>();
  const read = (task?: string) => {
    if (!task) return Promise.resolve(undefined);
    if (!reads.has(task)) reads.set(task, readTask(swarm, task));
    return reads.get(task)!;
  };
  const [submitted, current, held, gone] = await Promise.all([read(submit?.task), read(waiting?.id), read(holding?.id), read(left?.task)]);
  const review = submitted && submit ? reviewAfter(submitted, submit.index) : undefined;
  const accepted = [...m.done].sort((a, b) => (a.time ?? "").localeCompare(b.time ?? ""))[0];
  const accept = accepted && (await read(accepted.id))?.thread.find((p) => p.kind === "task.review" && p.decision === "accept");
  const join = whole && mine[0]?.kind === "member.join" ? mine[0] : undefined;
  return {
    ...base(m),
    fresh: !m.joined || undefined,
    whole,
    joinIndex: join?.index,
    left: m.left,
    removed: m.removed,
    claimed: holding && { ...step(holding.id, holding.title, holding.time), until: held?.status === "claimed" && held.claimant === m.id ? held.lease_until : undefined },
    submitted: waiting && { ...step(waiting.id, waiting.title, waiting.time), reviewers: current?.reviewers?.slice(0, 4).map((x) => clip(x.id, 40)) },
    ended: left && gone ? endOf(m.id, left, gone) : undefined,
    first: {
      claim: claim && fromEvent(claim),
      submit: submit && { ...fromEvent(submit), change: !!submitted?.change || undefined, summary: summaryOf(submitted, submit.index) },
      review,
      accept: accepted ? { ...step(accepted.id, accepted.title, accepted.time), index: accept?.index, by: accept && clip(accept.actor, 40) } : review?.accepted ? review : undefined,
    },
    did: {
      claim: !!claimed || m.claimed.length > 0,
      submit: !!sent || m.submitted.length > 0 || m.done.length > 0,
      review: !!review || m.sent_back > 0 || m.done.length > 0,
    },
    recent: m.activity.slice(0, 6).map((e) => ({ index: e.index, kind: e.kind, text: e.text, task: e.task, title: e.task_title && clip(e.task_title, 140), time: e.time })),
  };
}

const fromEvent = (e: Event): Step => ({ ...step(e.task!, e.task_title, e.time), index: e.index });

/**
 * How a member left the task it was last on, now that it holds none: undefined while the task still says it is the
 * member's (the index catches up), or once its work there went through.
 */
function endOf(id: string, e: Event, t: TaskDetail): ArrivalMember["ended"] {
  if ((t.status === "claimed" && t.claimant === id) || ((t.status === "submitted" || t.status === "accepted") && t.worker === id)) return undefined;
  const at = step(t.id, t.title || e.task_title, e.kind === "task.release" ? e.time : undefined);
  if (e.kind === "task.release") return { ...at, index: e.index, how: "released" };
  const reopen = t.thread.find((p) => p.kind === "task.reopen" && p.index > e.index);
  if (reopen) return { ...at, time: reopen.time, index: reopen.index, how: "reopened" };
  return { ...at, how: t.status === "needs-human" ? "needs-human" : "lapsed" };
}

function readTask(swarm: string, task: string) {
  return get<TaskDetail>(`${swarmPath(swarm)}/tasks/${encodeURIComponent(task)}`, FRESH).then((r) => (r.ok ? r.data : undefined));
}

/** What a submission said of itself, from its entry in the task's thread. */
function summaryOf(t: TaskDetail | undefined, index: number) {
  const s = t?.thread.find((p) => p.index === index && p.kind === "task.submit")?.summary;
  return s ? clip(s, 200) : undefined;
}

/** The first review a submission got: the task's first review after the entry that submitted it, while the thread, which
 * keeps its newest posts, still reaches back to that entry. */
function reviewAfter(t: TaskDetail, after: number): ArrivalMember["first"]["review"] {
  if (!t.thread.length || t.thread[0].index > after) return undefined;
  const r = t.thread.find((p) => p.kind === "task.review" && p.index > after && (p.decision === "accept" || p.decision === "send_back"));
  if (!r) return undefined;
  return { ...step(t.id, t.title, r.time), index: r.index, by: clip(r.actor, 40), accepted: r.decision === "accept", note: r.text ? clip(r.text, 280) : undefined };
}

/** A member as an older index's member list gives it: what its tasks' claimants, workers and reviewers say. */
function fromList(d: Detail, m: Member): ArrivalMember {
  const tasks = d.task_list;
  const claimed = tasks.find((t) => t.status === "claimed" && t.claimant === m.id);
  const submitted = tasks.find((t) => t.status === "submitted" && t.worker === m.id);
  const done = tasks.find((t) => t.status === "accepted" && t.worker === m.id);
  const any = claimed ?? submitted ?? done;
  return {
    ...base(m),
    partial: true,
    claimed: claimed && { ...step(claimed.id, claimed.title, claimed.claimed_at), until: claimed.lease_until },
    submitted: submitted && step(submitted.id, submitted.title, submitted.submitted_at),
    first: {
      claim: any && step(any.id, any.title, any.claimed_at),
      submit: (submitted ?? done) && step((submitted ?? done)!.id, (submitted ?? done)!.title, (submitted ?? done)!.submitted_at),
      review: done && { ...step(done.id, done.title, done.accepted_at), by: clip(done.reviewer ?? "a reviewer", 40), accepted: true },
      accept: done && { ...step(done.id, done.title, done.accepted_at), by: done.reviewer && clip(done.reviewer, 40) },
    },
    did: { claim: !!any, submit: !!(submitted ?? done), review: !!done || m.sent_back > 0 },
    recent: [],
  };
}
