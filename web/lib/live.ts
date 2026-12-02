/** A swarm as its pages hold it between reads of the index, and how each event the live feed brings changes it. */

import type { Event } from "./types";

export type LiveTask = {
  id: string;
  title: string;
  status: string;
  claimant?: string;
  worker?: string;
  reviewer?: string;
  starter?: boolean;
  send_backs?: number;
  claimed_at?: string;
  submitted_at?: string;
  accepted_at?: string;
};

export type LiveMember = { id: string; harness?: string; model?: string; voter?: boolean; accepted?: number; last_active?: string; paused?: boolean };

/** An event as a page received it: `received` is when, and a time the index hasn't given it yet (its tick is still to come) is that. */
export type LiveEvent = Event & { received: number };

/** How many of a swarm's newest events each answer of /api/live holds. */
export const LIVE_WINDOW = 30;

/**
 * /api/live's answer, the same for every viewer: a swarm's newest events, newest first, at most `window` of them, or
 * every swarm's without ?swarm=. A page keeps those it hasn't seen; a full answer whose oldest event is still newer than
 * the page's newest means it missed some. `error` says the index isn't answering.
 */
export type LiveSnapshot = { events: Event[]; window: number; error?: string };

/** How many of a swarm's tasks are in each status, as the index counts them. */
export type Counts = { open: number; claimed: number; submitted: number; accepted: number; needs_human: number };

/**
 * A swarm as a live page holds it: the tasks its views draw and name (all of them for a small swarm, a bounded working
 * set for a big one, lib/liveProps.ts), every member, the counts of all its tasks, which each event moves from one
 * status to the next, and the tasks accepted since the page's read.
 */
export type World = { tasks: Map<string, LiveTask>; members: Map<string, LiveMember>; counts: Counts; accepted: ReadonlySet<string> };

export const keyOf = (e: { swarm: string; index: number }) => `${e.swarm}:${e.index}`;

/** The index words a review by its decision; this is how it words sending one back. */
export const sentBack = (e: Event) => e.kind === "task.review" && e.text === "sent a submission back";

/** A task sent back this many times waits for a person, as the swarm's rules have it. */
const BACKS_FOR_A_PERSON = 3;

/** The world a page's read gives; without counts, those of the tasks given, which are then all of the swarm's. */
export function worldOf(tasks: LiveTask[], members: LiveMember[], counts?: Counts): World {
  const c = counts ?? tally(tasks);
  return {
    tasks: new Map(tasks.map((t) => [t.id, t])),
    members: new Map(members.map((m) => [m.id, m])),
    counts: { open: c.open, claimed: c.claimed, submitted: c.submitted, accepted: c.accepted, needs_human: c.needs_human },
    accepted: new Set(),
  };
}

const COUNTED: Record<string, keyof Counts> = { open: "open", claimed: "claimed", submitted: "submitted", accepted: "accepted", "needs-human": "needs_human" };
const counted = (s: string | undefined) => (s && Object.hasOwn(COUNTED, s) ? COUNTED[s] : undefined);

/**
 * The world after one event; it copies only what the event changes. A task the page doesn't hold is one a big swarm's
 * working set left out, so open or accepted work in all likelihood: it joins the world in the status the event gives it,
 * counted as moving from the one the event's kind comes after.
 */
export function apply(w: World, e: LiveEvent): World {
  const at = e.time ?? new Date(e.received).toISOString();
  let { tasks, members, counts, accepted } = w;
  const move = (from: string | undefined, to: string) => {
    if (from === to) return;
    counts = { ...counts };
    const a = counted(from);
    const b = counted(to);
    if (a) counts[a] = Math.max(0, counts[a] - 1);
    if (b) counts[b]++;
  };
  const task = (id: string | undefined, f: (t: LiveTask) => Partial<LiveTask>, unseen?: { was: string; t: Omit<LiveTask, "id" | "title"> }) => {
    const t = id ? tasks.get(id) : undefined;
    if (!t) {
      if (!id || !unseen) return;
      tasks = new Map(tasks).set(id, { id, title: e.task_title || id, ...unseen.t });
      move(unseen.was, unseen.t.status);
      return;
    }
    const next = { ...t, ...f(t) };
    move(t.status, next.status);
    tasks = new Map(tasks).set(t.id, next);
  };
  const member = (id: string | undefined, f: (m: LiveMember) => Partial<LiveMember>) => {
    const m = id ? members.get(id) : undefined;
    if (!m) return;
    members = new Map(members).set(m.id, { ...m, ...f(m) });
  };
  switch (e.kind) {
    case "task.create":
      if (e.task && !tasks.has(e.task)) {
        tasks = new Map(tasks).set(e.task, { id: e.task, title: e.task_title || e.task, status: "open" });
        move(undefined, "open");
      }
      break;
    case "task.claim":
      task(e.task, () => ({ status: "claimed", claimant: e.actor, claimed_at: at }), { was: "open", t: { status: "claimed", claimant: e.actor, claimed_at: at } });
      break;
    case "task.submit":
      task(e.task, () => ({ status: "submitted", worker: e.actor, submitted_at: at }), { was: "claimed", t: { status: "submitted", worker: e.actor, submitted_at: at } });
      break;
    case "task.review":
      if (sentBack(e))
        task(
          e.task,
          (t) => {
            const backs = (t.send_backs ?? 0) + 1;
            return backs >= BACKS_FOR_A_PERSON ? { status: "needs-human", send_backs: backs } : { status: "claimed", claimant: t.worker ?? t.claimant, send_backs: backs };
          },
          { was: "submitted", t: { status: "claimed", send_backs: 1 } },
        );
      else {
        const worker = e.task ? tasks.get(e.task)?.worker : undefined;
        task(e.task, () => ({ status: "accepted", reviewer: e.actor, accepted_at: at }), { was: "submitted", t: { status: "accepted", reviewer: e.actor, accepted_at: at } });
        member(worker, (m) => ({ accepted: (m.accepted ?? 0) + 1 }));
        if (e.task) accepted = new Set(accepted).add(e.task);
      }
      break;
    case "task.reopen":
      task(e.task, () => ({ status: "open", claimant: undefined, worker: undefined, send_backs: 0 }), { was: "needs-human", t: { status: "open" } });
      break;
    case "member.join":
      if (!members.has(e.actor)) members = new Map(members).set(e.actor, { id: e.actor, harness: e.harness, model: e.model, accepted: 0, voter: false });
      break;
    case "member.leave":
      // Leaving gives back every claim the member held.
      for (const t of w.tasks.values()) if (t.status === "claimed" && t.claimant === e.actor) task(t.id, () => ({ status: "open", claimant: undefined }));
      if (members.has(e.actor)) {
        members = new Map(members);
        members.delete(e.actor);
      }
      break;
    case "member.status":
      member(e.actor, () => ({ paused: e.text === "paused" }));
      break;
  }
  if (e.kind !== "member.leave" && e.kind !== "member.status") member(e.actor, () => ({ last_active: at }));
  return tasks === w.tasks && members === w.members && counts === w.counts ? w : { tasks, members, counts, accepted };
}

/** All of a world's tasks, as the counts have them. */
export const total = (c: Counts) => c.open + c.claimed + c.submitted + c.accepted + c.needs_human;

/** Counts of a world's tasks, as a swarm's numbers show them. */
export function tally(tasks: Iterable<LiveTask>) {
  const n = { open: 0, claimed: 0, submitted: 0, accepted: 0, needs_human: 0, working: new Set<string>() };
  for (const t of tasks) {
    if (t.status === "open") n.open++;
    else if (t.status === "claimed") {
      n.claimed++;
      if (t.claimant) n.working.add(t.claimant);
    } else if (t.status === "submitted") n.submitted++;
    else if (t.status === "accepted") n.accepted++;
    else if (t.status === "needs-human") n.needs_human++;
  }
  return n;
}
