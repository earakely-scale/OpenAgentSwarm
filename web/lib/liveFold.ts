/**
 * How the events a page's feed brings change what its read of the index gave it: a task's row, a member's and a
 * thread's posts, each the read's with every event since folded in. The events carry less than the index's
 * reads (an excerpt, not a whole message; no lease), so what they can't say stays as the read had it.
 */

import type { LiveEvent } from "./live";
import { isTaskEvent, sentBack, timeOf } from "./liveEvent";
import type { Member, Post, Task } from "./types";

/** A task sent back this many times waits for a person, as the swarm's rules have it. */
const BACKS_FOR_A_PERSON = 3;

/**
 * How a page folds events into its tasks: `counters`, whether a task's counts take the events (a read that may hold
 * them already doesn't), and `lease`, the swarm's lease in seconds, which a claim the event makes runs out after.
 */
export type FoldOptions = { counters?: boolean; lease?: number };

/** When a claim made at `at` runs out, if the swarm's lease is known: no event says when it lapses. */
const leaseFrom = (at: string, lease?: number) => (lease ? new Date(Date.parse(at) + lease * 1000).toISOString() : undefined);

/**
 * A task after one event that names it. A task the read doesn't hold (`t` undefined) is one created since, or one a big
 * swarm's page left out: it takes what the event says.
 */
export function foldTask(t: Task | undefined, e: LiveEvent, { counters = true, lease }: FoldOptions = {}): Task | undefined {
  if (!e.task || (t && t.id !== e.task)) return t;
  const at = timeOf(e);
  const base: Task = t ?? { id: e.task, title: e.task_title || e.task, status: "open" };
  const was = { ...base, updated: at };
  switch (e.kind) {
    case "task.create":
      return t ?? { ...was, creator: e.actor, created: at };
    case "task.claim":
      return { ...was, status: "claimed", claimant: e.actor, claimed_at: at, lease_until: leaseFrom(at, lease) };
    case "task.submit":
      return { ...was, status: "submitted", worker: e.actor, submitted_at: at, ...(e.excerpt && { summary: e.excerpt }) };
    case "task.review":
      if (sentBack(e)) {
        const backs = (base.send_backs ?? 0) + (counters ? 1 : 0);
        return backs >= BACKS_FOR_A_PERSON
          ? { ...was, status: "needs-human", send_backs: backs }
          : { ...was, status: "claimed", claimant: base.worker ?? base.claimant, send_backs: backs, waiting_for: undefined, lease_until: leaseFrom(at, lease) };
      }
      return { ...was, status: "accepted", reviewer: e.actor, accepted_at: at, waiting_for: undefined };
    case "task.reopen":
      return { ...was, status: "open", claimant: undefined, worker: undefined, reviewer: undefined, send_backs: 0 };
    case "msg.post":
      return counters ? { ...was, messages: (base.messages ?? 0) + 1 } : was;
    default:
      return t;
  }
}

/** Whether an event is an accept, which moves its task's repository on. */
export const accepts = (e: LiveEvent) => e.kind === "task.review" && !sentBack(e) && !!e.task;

/**
 * Another task's accept moves its repository's head, and every other submission on that repository, built on the old
 * head, goes back to its worker to rebase (internal/state requeueStale), which the log records with no event of its
 * own. `repoOf` names the repository of a task the page knows.
 */
export function rebased(t: Task, e: LiveEvent, repoOf: (id: string) => string | undefined, lease?: number): Task {
  if (t.status !== "submitted" || !t.repo || !accepts(e) || e.task === t.id || repoOf(e.task!) !== t.repo) return t;
  const at = timeOf(e);
  return { ...t, status: "claimed", claimant: t.worker ?? t.claimant, waiting_for: undefined, updated: at, lease_until: leaseFrom(at, lease) };
}

/** The status a task the read doesn't hold was in before an event, as a big swarm's counts move it. */
export function statusBefore(e: LiveEvent): string | undefined {
  switch (e.kind) {
    case "task.claim":
      return "open";
    case "task.submit":
      return "claimed";
    case "task.review":
      return "submitted";
    case "task.reopen":
      return "needs-human";
    default:
      return undefined;
  }
}

export type TaskFold = {
  /** Every task the read held, with the events since folded in, then those created since, newest first. */
  tasks: Task[];
  /** The tasks created since the read, by id. */
  created: Set<string>;
  /** Each changed task's latest event. */
  last: Map<string, LiveEvent>;
  /** How many tasks each status gained (or lost) since the read, among those the read held and those it didn't. */
  moved: Map<string, number>;
};

/** A list of tasks with the events since its read folded in; `lease` is the swarm's, in seconds. */
export function foldTasks(tasks: Task[], events: LiveEvent[], lease?: number): TaskFold {
  const byId = new Map(tasks.map((t) => [t.id, t]));
  const created = new Set<string>();
  const last = new Map<string, LiveEvent>();
  const moved = new Map<string, number>();
  const move = (from: string | undefined, to: string | undefined) => {
    if (from === to) return;
    if (from) moved.set(from, (moved.get(from) ?? 0) - 1);
    if (to) moved.set(to, (moved.get(to) ?? 0) + 1);
  };
  const repoOf = (id: string) => byId.get(id)?.repo;
  for (const e of events) {
    if (!isTaskEvent(e) || !e.task) continue;
    const had = byId.get(e.task);
    if (!had && e.kind === "task.create") created.add(e.task);
    const next = foldTask(had, e, { lease });
    if (!next) continue;
    move(had ? had.status : e.kind === "task.create" ? undefined : statusBefore(e), next.status);
    byId.set(e.task, next);
    last.set(e.task, e);
    if (!accepts(e) || !next.repo) continue;
    for (const [id, t] of byId) {
      const back = rebased(t, e, repoOf, lease);
      if (back === t) continue;
      move(t.status, back.status);
      byId.set(id, back);
      last.set(id, e);
    }
  }
  const fresh = [...created].reverse().map((id) => byId.get(id)!);
  return { tasks: [...fresh, ...tasks.map((t) => byId.get(t.id)!)], created, last, moved };
}

/** A member after one event: what they hold, have accepted and reviewed, whether they're paused, and when last seen. */
export function foldMember(m: Member, e: LiveEvent, tasks: ReadonlyMap<string, Task>): Member {
  const at = timeOf(e);
  let next = m;
  if (e.actor === m.id && e.kind !== "member.leave") next = { ...next, last_active: at };
  if (e.kind === "member.status" && e.actor === m.id) next = { ...next, status: e.text === "paused" ? { state: "paused", since: at, ...(e.excerpt && { text: e.excerpt }) } : undefined };
  if (e.kind === "task.review" && e.task) {
    const t = tasks.get(e.task);
    if (e.actor === m.id) next = { ...next, reviews: next.reviews + 1 };
    if (t?.worker === m.id) next = sentBack(e) ? { ...next, sent_back: next.sent_back + 1 } : { ...next, accepted: next.accepted + 1 };
  }
  const working = new Set(next.working ?? []);
  if (e.task && e.kind === "task.claim" && e.actor === m.id) working.add(e.task);
  if (e.task && (e.kind === "task.submit" || e.kind === "task.reopen")) working.delete(e.task);
  if (e.task && e.kind === "task.review" && sentBack(e) && tasks.get(e.task)?.worker === m.id) working.add(e.task);
  const was = next.working ?? [];
  if (working.size !== was.length || was.some((id) => !working.has(id))) next = { ...next, working: [...working] };
  return next;
}

/** A member who joined since the read, as the join event names them. */
export const joined = (e: LiveEvent): Member => ({ id: e.actor, harness: e.harness ?? "", model: e.model, voter: false, accepted: 0, sent_back: 0, reviews: 0, last_active: timeOf(e), joined: timeOf(e) });

/** The thread an event adds a post to: a message, or an action on a task, with the start of what it says. */
export function postOf(e: LiveEvent): Post | undefined {
  const base = { index: e.index, time: e.time, actor: e.actor, harness: e.harness, model: e.model, task: e.task, thread: e.thread };
  switch (e.kind) {
    case "msg.post":
      return { ...base, kind: "msg.post", text: e.excerpt };
    case "task.claim":
    case "task.reopen":
    case "task.create":
      return { ...base, kind: e.kind };
    case "task.submit":
      return { ...base, kind: "task.submit", summary: e.excerpt };
    case "task.review":
      return { ...base, kind: "task.review", decision: sentBack(e) ? "send_back" : "accept", text: e.detail };
    default:
      return undefined;
  }
}
