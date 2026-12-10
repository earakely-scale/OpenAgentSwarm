/**
 * The orbit's replay: a swarm's timeline as events, and the swarm after any number of them. Apart from the orbit's
 * geometry, so a page loads it only when a reader asks for a replay.
 */

import { stateOf, type Ev, type Snap } from "./orbit";
import { withRebases } from "./rebases";
import type { Timeline } from "./types";

const IDLE_CAP_MS = 8 * 60_000;

/** A tick's joins come before its steps, so an agent is on the ring for its first claim. */
const tie = (kind: string) => (kind === "joined" ? -1 : 0);

/**
 * The replay's events, each with a virtual time in which long idle stretches are cut short. Each task's last event also
 * sets its status now, for what its steps can't say (a lapsed lease, a person's call), with its holder as `now` has it.
 * Given each task's repository, submissions an accept sent back to rebase go back when it did.
 */
export function eventsOf(tl: Timeline, now?: Snap, repoOf?: Map<string, string>): Ev[] {
  const joins: Omit<Ev, "v">[] = [];
  for (const m of tl.members) {
    const at = m.joined ? Date.parse(m.joined) : NaN;
    if (Number.isFinite(at)) joins.push({ at, kind: "joined", member: m.id, actor: m.id });
  }
  const lines = tl.tasks.map((t) => ({
    id: t.id,
    status: t.status,
    repo: repoOf?.get(t.id),
    steps: t.steps.map((s) => ({ at: Date.parse(s.at), kind: s.kind, task: t.id, actor: s.actor })).filter((s) => Number.isFinite(s.at)),
  }));
  const raw: Omit<Ev, "v">[] = [...joins, ...withRebases(lines)];
  raw.sort((a, b) => a.at - b.at || tie(a.kind) - tie(b.kind));
  let v = 0;
  const events: Ev[] = raw.map((e, i) => {
    if (i > 0) v += Math.min(e.at - raw[i - 1].at, IDLE_CAP_MS);
    return { ...e, v };
  });
  const last = new Map<string, number>();
  events.forEach((e, i) => e.task && last.set(e.task, i));
  for (const t of tl.tasks) {
    const i = last.get(t.id);
    if (i === undefined) continue;
    const s = stateOf(t.status);
    const cur = now?.tasks.get(t.id);
    events[i].end = { s, who: cur?.s === s ? cur.who : undefined };
  }
  return events;
}

/** A replay in progress: the swarm after its first `upto` events. */
export type Replay = { snap: Snap; upto: number; backs: Map<string, number>; order: number };

export const replayStart = (): Replay => ({ snap: { tasks: new Map(), members: new Set() }, upto: 0, backs: new Map(), order: 0 });

/** The replay after `upto` events: played on from where it is, or from the start again when it goes back. */
export function replayTo(r: Replay, events: Ev[], upto: number): Replay {
  if (upto < r.upto) r = replayStart();
  for (; r.upto < Math.min(upto, events.length); r.upto++) play(r, events[r.upto]);
  return r;
}

function play(r: Replay, e: Ev) {
  const { tasks, members } = r.snap;
  if (e.kind === "joined" && e.member) members.add(e.member);
  if (!e.task) return;
  const cur = tasks.get(e.task);
  switch (e.kind) {
    case "created":
    case "reopened":
    case "released":
      tasks.set(e.task, { s: "open" });
      break;
    case "claimed":
      tasks.set(e.task, { s: "claimed", who: e.actor });
      break;
    case "submitted":
      tasks.set(e.task, { s: "submitted", who: e.actor });
      break;
    case "rebased":
      if (cur?.s === "submitted") tasks.set(e.task, { s: "claimed", who: cur.who });
      break;
    case "accepted":
      tasks.set(e.task, { s: "accepted", who: cur?.who, order: r.order++ });
      break;
    case "sent_back": {
      // A task sent back three times waits for a person, as the swarm's rules have it.
      const backs = (r.backs.get(e.task) ?? 0) + 1;
      r.backs.set(e.task, backs);
      tasks.set(e.task, backs >= 3 ? { s: "human" } : { s: "claimed", who: cur?.who });
      break;
    }
  }
  if (e.kind === "reopened") r.backs.delete(e.task);
  const end = e.end;
  const got = tasks.get(e.task);
  if (!end || (got?.s === end.s && (!end.who || got.who === end.who))) return;
  const holds = end.s === "claimed" || end.s === "submitted";
  tasks.set(e.task, {
    s: end.s,
    who: holds ? (end.who ?? got?.who ?? e.actor) : end.who,
    order: end.s === "accepted" ? (got?.s === "accepted" ? got.order : r.order++) : undefined,
  });
}
