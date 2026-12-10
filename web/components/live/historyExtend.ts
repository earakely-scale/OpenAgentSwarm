import type { ComponentProps } from "react";
import type { TimeMachine } from "@/components/TimeMachine";
import type { HPost, HTask, HistoryTimeline } from "@/lib/history";
import { pack, unpack } from "@/lib/historyPack";
import type { LiveEvent } from "@/lib/live";
import { timeOf } from "@/lib/liveEvent";
import { foldTask, statusBefore } from "@/lib/liveFold";
import type { Task } from "@/lib/types";
import { stepOf } from "./historyStep";

type Props = ComponentProps<typeof TimeMachine>;

/** The history the server sent with the events since its read added at its end: each step, newcomer and message. */
export function extend(p: Props, events: LiveEvent[]): Props {
  const { timeline, tasks } = unpack(p.history);
  const byId = new Map<string, HTask>(tasks.map((t) => [t.id, t]));
  const added: HTask[] = [];
  const tl: HistoryTimeline | undefined = timeline && { ...timeline, members: [...timeline.members], tasks: [...timeline.tasks] };
  const steps = new Map(tl?.tasks.map((t, i) => [t.id, i]));
  const members = [...p.members];
  const talk: HPost[] = [];
  let counts = p.counts;
  for (const e of events) {
    const at = timeOf(e);
    if (e.kind === "member.join" && !members.some((m) => m.id === e.actor)) {
      members.push({ id: e.actor, harness: e.harness, voter: false, accepted: 0, last_active: at, joined: at });
      tl?.members.push({ id: e.actor, harness: e.harness, joined: at });
    } else if (e.kind === "member.leave" && tl) {
      tl.members = tl.members.map((m) => (m.id === e.actor ? { ...m, gone: true } : m));
    } else if (e.kind === "msg.post") {
      talk.unshift({ index: e.index, time: at, kind: "msg.post", actor: e.actor, harness: e.harness, task: e.task, text: e.excerpt });
    }
    const step = stepOf(e);
    if (!step || !e.task) continue;
    const was = byId.get(e.task);
    const next = foldTask(was as Task | undefined, e) as (Task & HTask) | undefined;
    if (!next) continue;
    const now: HTask = { id: next.id, title: next.title, status: next.status, claimant: next.status === "claimed" ? next.claimant : undefined, worker: next.worker, since: at, repo: was?.repo };
    if (!was) added.push(now);
    byId.set(e.task, now);
    if (counts) {
      const from = was ? was.status : e.kind === "task.create" ? undefined : statusBefore(e);
      const key = (s?: string) => (s === "needs-human" ? "needs_human" : s) as keyof NonNullable<Props["counts"]> | undefined;
      const a = key(from);
      const b = key(now.status);
      if (a !== b) counts = { ...counts, ...(a && { [a]: Math.max(0, counts[a] - 1) }), ...(b && { [b]: (counts[b] ?? 0) + 1 }) };
    }
    if (!tl) continue;
    const i = steps.get(e.task);
    const entry = { at, kind: step, actor: e.actor };
    if (i === undefined) {
      steps.set(e.task, tl.tasks.length);
      tl.tasks.push({ id: e.task, title: "", status: now.status, steps: [entry] });
    } else tl.tasks[i] = { ...tl.tasks[i], status: now.status, steps: [...tl.tasks[i].steps, entry] };
  }
  const all = [...tasks.map((t) => byId.get(t.id)!), ...added];
  return {
    ...p,
    history: pack(tl, all),
    members,
    talk: [...talk, ...p.talk],
    messages: p.messages + talk.length,
    counts,
  };
}
