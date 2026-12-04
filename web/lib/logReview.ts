import "server-only";
import { getMember, getTask } from "./api";
import type { ReviewOutcome } from "./logEffects";
import type { EntryView } from "./logEntry";
import type { Detail, Post } from "./types";

/** The posts a task's thread keeps, newest (MaxThreadPosts in internal/index). */
const THREAD_MAX = 400;

const isReview = (p: Post, decision: string) => p.kind === "task.review" && p.decision === decision;

/**
 * What came of a review entry, read from the index's replay of the task: the thread holds only the entries the rules
 * applied. An accept is the one the task stands on when the task is accepted by its author and no later accept is
 * logged, and it is a credit when its worker's credits name it. A send-back is counted from the task's last opening:
 * its creation, a reopen, or an accept a reset later undid. Whatever the replay doesn't settle is left out.
 */
export async function reviewOutcome(d: Detail, v: EntryView): Promise<ReviewOutcome> {
  if (!v.task) return {};
  const r = await getTask(d.id, v.task);
  if (!r.ok) return {};
  const t = r.data;
  const at = t.thread.findIndex((p) => p.index === v.index);
  if (at < 0) return {};
  if (v.decision === "accept") {
    const worker = t.submission?.by ?? t.worker;
    if (t.status !== "accepted" || t.reviewer !== v.author || !worker || t.thread.slice(at + 1).some((p) => isReview(p, "accept"))) return {};
    const o: ReviewOutcome = { worker, own: t.creator === v.author };
    if ((d.rules ?? 1) < 3) return o;
    const m = await getMember(d.id, worker);
    return m.ok ? { ...o, credit: (m.data.credit_list ?? []).some((c) => c.task === t.id && c.reviewer === v.author) } : o;
  }
  let sendBacks = 0;
  let opened = t.thread[0].kind === "task.create" || t.thread.length < THREAD_MAX;
  for (const p of t.thread.slice(0, at + 1)) {
    if (p.kind === "task.reopen" || isReview(p, "accept")) [sendBacks, opened] = [0, true];
    else if (isReview(p, "send_back")) sendBacks++;
  }
  return opened ? { sendBacks } : {};
}
