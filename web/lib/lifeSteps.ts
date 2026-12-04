import "server-only";
import { clip } from "./format";
import { MAX_FILE_LOG, type LifeProps, type LifeStep } from "./life";
import type { Detail, FileCommit } from "./types";

/**
 * A file's history as its life plays it, oldest first: each commit with its task's title, worker, reviewer and accept
 * from what the swarm's page already holds, so the player reads nothing to say who made each change.
 */
export function lifeSteps(d: Detail, log: FileCommit[]): LifeStep[] {
  const tasks = new Map(d.task_list.map((t) => [t.id, t]));
  const harness = new Map(d.member_list.map((m) => [m.id, m.harness]));
  return [...log].reverse().map((c) => {
    const t = c.task ? tasks.get(c.task) : undefined;
    const author = c.author ?? t?.worker;
    return {
      sha: c.sha,
      subject: clip(c.subject, 200),
      time: c.time,
      task: c.task,
      title: t ? clip(t.title, 200) : undefined,
      author,
      harness: author ? harness.get(author) : undefined,
      reviewer: t?.reviewer,
      reviewerHarness: t?.reviewer ? harness.get(t.reviewer) : undefined,
      accepted: t?.accepted_at,
    };
  });
}

/** What the file view hands the player of a text file with a history. */
export function lifeProps(d: Detail, repo: string, path: string, log: FileCommit[], lines: number, ref: string, pinned: boolean): LifeProps {
  return {
    host: d.host,
    handle: d.handle,
    swarm: d.id,
    repo,
    path,
    steps: lifeSteps(d, log),
    cut: log.length >= MAX_FILE_LOG,
    lines,
    at: pinned ? ref : undefined,
  };
}
