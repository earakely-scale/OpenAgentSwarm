import { swarmPath } from "./format";
import { sentBack } from "./liveEvent";
import type { Detail, Event } from "./types";

/** A swarm's newest accepted work: what it was, who did it, who checked it, and when. */
export type Result = {
  swarm: string;
  name: string;
  base: string;
  task: string;
  title: string;
  worker?: string;
  reviewer?: string;
  at?: string;
  /** The log index of the accept, when an event gave it, so a later one replaces it and an earlier one doesn't. */
  index: number;
};

export const isAccept = (e: Event) => e.kind === "task.review" && !sentBack(e) && !!e.task;

/** A result from an accept event, the worker taken from what the page knows of its task. */
export const fromEvent = (e: Event, name: string, worker?: string): Result => ({
  swarm: e.swarm,
  name,
  base: swarmPath(e),
  task: e.task!,
  title: e.task_title ?? e.task!,
  worker,
  reviewer: e.actor,
  at: e.time,
  index: e.index,
});

/** The swarm's newest accept, from its task list (an older index tells only when each task last changed); none before
 * its first. */
export function latestResult(d: Detail): Result | undefined {
  const when = (x: { accepted_at?: string; updated?: string }) => x.accepted_at ?? x.updated ?? "";
  const t = d.task_list.filter((x) => x.status === "accepted").sort((a, b) => when(b).localeCompare(when(a)))[0];
  if (!t) return undefined;
  return { swarm: d.id, name: d.name, base: swarmPath(d), task: t.id, title: t.title, worker: t.worker, reviewer: t.reviewer, at: when(t) || undefined, index: -1 };
}
