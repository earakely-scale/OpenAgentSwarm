import "server-only";
import { getTask, getTimeline } from "./api";
import { healthOf, sendBackTasks, type Health, type Note } from "./health";
import type { Detail } from "./types";

/** Reviewers' notes are read from this many of the week's sent-back tasks, the newest first. */
const NOTE_TASKS = 12;
const WEEK = 7 * 86_400_000;

/** A swarm's health as of `now`: its detail, its timeline and the week's send-back notes. An index that lacks the
 * timeline or a task's page leaves out what they'd say, and the page says so. */
export async function loadHealth(d: Detail, now: number): Promise<Health> {
  const tl = await getTimeline(d.id);
  const pick = sendBackTasks(d, tl.ok ? tl.data : undefined, now, NOTE_TASKS);
  const reads = await Promise.all(pick.ids.map((id) => getTask(d.id, id)));
  let read = 0;
  const notes: Note[] = [];
  for (const r of reads) {
    if (!r.ok) continue;
    read++;
    for (const p of r.data.thread) {
      const at = Date.parse(p.time ?? "");
      if (p.kind === "task.review" && p.decision === "send_back" && p.text && at > now - WEEK && at <= now)
        notes.push({ task: r.data.id, title: r.data.title, actor: p.actor, at, text: p.text });
    }
  }
  notes.sort((a, b) => b.at - a.at);
  return healthOf(d, tl, pick.ids.length ? { notes, read, withBacks: pick.of } : undefined, now);
}
