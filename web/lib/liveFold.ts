/**
 * How the events a page's feed brings change what its read of the index gave it: a task's row, a member's, a thread's
 * posts and a day's counts, each the read's with every event since folded in. The events carry less than the index's
 * reads (an excerpt, not a whole message; no lease), so what they can't say stays as the read had it.
 */

import { sentBack, type LiveEvent } from "./live";
import type { Day, Member, Post, Task } from "./types";

/** A task sent back this many times waits for a person, as the swarm's rules have it. */
const BACKS_FOR_A_PERSON = 3;

/** When an event happened, as the index words it: the time of the tick after it, or when the page heard it. */
export const timeOf = (e: LiveEvent) => e.time ?? new Date(e.received).toISOString();

export const isTaskEvent = (e: LiveEvent) => e.kind.startsWith("task.") || (e.kind === "msg.post" && !!e.task);

/**
 * A task after one event that names it. A task the read doesn't hold (`t` undefined) is one created since, or one a big
 * swarm's page left out: it takes what the event says.
 */
export function foldTask(t: Task | undefined, e: LiveEvent, counters = true): Task | undefined {
  if (!e.task || (t && t.id !== e.task)) return t;
  const at = timeOf(e);
  const base: Task = t ?? { id: e.task, title: e.task_title || e.task, status: "open" };
  const was = { ...base, updated: at };
  switch (e.kind) {
    case "task.create":
      return t ?? { ...was, creator: e.actor, created: at };
    case "task.claim":
      return { ...was, status: "claimed", claimant: e.actor, claimed_at: at, lease_until: undefined };
    case "task.submit":
      return { ...was, status: "submitted", worker: e.actor, submitted_at: at, ...(e.excerpt && { summary: e.excerpt }) };
    case "task.review":
      if (sentBack(e)) {
        const backs = (base.send_backs ?? 0) + (counters ? 1 : 0);
        return backs >= BACKS_FOR_A_PERSON
          ? { ...was, status: "needs-human", send_backs: backs }
          : { ...was, status: "claimed", claimant: base.worker ?? base.claimant, send_backs: backs, waiting_for: undefined };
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

/** A list of tasks with the events since its read folded in. */
export function foldTasks(tasks: Task[], events: LiveEvent[]): TaskFold {
  const byId = new Map(tasks.map((t) => [t.id, t]));
  const created = new Set<string>();
  const last = new Map<string, LiveEvent>();
  const moved = new Map<string, number>();
  const move = (from: string | undefined, to: string | undefined) => {
    if (from === to) return;
    if (from) moved.set(from, (moved.get(from) ?? 0) - 1);
    if (to) moved.set(to, (moved.get(to) ?? 0) + 1);
  };
  for (const e of events) {
    if (!isTaskEvent(e) || !e.task) continue;
    const had = byId.get(e.task);
    if (!had && e.kind === "task.create") created.add(e.task);
    const next = foldTask(had, e);
    if (!next) continue;
    move(had ? had.status : e.kind === "task.create" ? undefined : statusBefore(e), next.status);
    byId.set(e.task, next);
    last.set(e.task, e);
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

/** Whether an excerpt the index cut short: it ends in an ellipsis where the whole text went on. */
export const cut = (text?: string) => !!text && text.endsWith("…");

/** The UTC day an event happened on, YYYY-MM-DD. */
export const dayOf = (e: LiveEvent) => timeOf(e).slice(0, 10);

/** A day's counts with the events since the read folded in: each claim, submission, accept, send-back and message. */
export function foldDay(d: Day, events: LiveEvent[]): Day {
  let out = d;
  for (const e of events) {
    if (dayOf(e) !== d.day.slice(0, 10)) continue;
    const k =
      e.kind === "task.create" ? "created" : e.kind === "task.claim" ? "claimed" : e.kind === "task.submit" ? "submitted" : e.kind === "msg.post" ? "messages" : e.kind === "task.review" ? (sentBack(e) ? "sent_back" : "accepted") : undefined;
    if (k) out = { ...out, [k]: out[k] + 1 };
  }
  return out;
}
