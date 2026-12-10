import { swarmPath } from "./format";
import { sentBack } from "./liveEvent";
import type { Detail, Event } from "./types";

/** A swarm's newest accepted work: what it was, who did it, who checked it and what they wrote, and when. */
export type Result = {
  swarm: string;
  name: string;
  base: string;
  task: string;
  title: string;
  worker?: string;
  reviewer?: string;
  at?: string;
  note?: string;
  /** The log index of the accept, when an event gave it, so a later one replaces it and an earlier one doesn't. */
  index: number;
};

export const isAccept = (e: Event) => e.kind === "task.review" && !sentBack(e) && !!e.task;

/** A result from an accept event, the worker taken from what the page knows of its task. */
export function fromEvent(e: Event, name: string, worker?: string): Result {
  return {
    swarm: e.swarm,
    name,
    base: swarmPath(e),
    task: e.task!,
    title: e.task_title ?? e.task!,
    worker,
    reviewer: e.actor,
    at: e.time,
    note: e.detail?.trim() || undefined,
    index: e.index,
  };
}

/**
 * The swarm's newest accept: from its recent events, which carry what the reviewer wrote, or else from its task list,
 * which keeps every accept but not the note. None before its first.
 */
export function latestResult(d: Detail, events: Event[]): Result | undefined {
  const workers = new Map(d.task_list.map((t) => [t.id, t.worker]));
  const e = events.find(isAccept);
  const byList = d.task_list.filter((t) => t.status === "accepted" && t.accepted_at).sort((a, b) => b.accepted_at!.localeCompare(a.accepted_at!))[0];
  if (e && (!byList || !e.time || e.time >= byList.accepted_at!)) return fromEvent(e, d.name, workers.get(e.task!));
  if (!byList) return undefined;
  return { swarm: d.id, name: d.name, base: swarmPath(d), task: byList.id, title: byList.title, worker: byList.worker, reviewer: byList.reviewer, at: byList.accepted_at, index: -1 };
}
