import "server-only";
import { getCommit, getTimeline } from "./api";
import { clip } from "./format";
import type { HistoryTimeline } from "./history";
import { MAX_FILE_LOG, type LifeProps, type LifeStep } from "./life";
import type { Detail, FileCommit, Repo } from "./types";
import { readNamed } from "./unnamed";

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

/**
 * The step a page pinned at a commit shows: the commit itself where it changed the file, else the newest change
 * reviewers had accepted (or, for a commit inside a change, made) by the time they accepted the pinned one, which the
 * swarm's latest commits or its timeline say; where neither does (a commit inside a change, or an index whose timeline
 * has no changes), the newest made by the pinned commit's own date, read as the commit's page reads it, within the
 * budget of reads no shared read names. The start, where nothing says, or where the listed history starts after it.
 */
async function pinnedStep(d: Detail, repo: Repo, steps: LifeStep[], ref: string): Promise<number> {
  const own = steps.findIndex((s) => s.sha === ref);
  if (own >= 0) return own;
  const listed = repo.commits.find((c) => c.sha === ref);
  let moment = listed?.task ? d.task_list.find((t) => t.id === listed.task)?.accepted_at : undefined;
  if (!moment) {
    const tl = await getTimeline(d.id);
    moment = tl.ok ? (tl.data as HistoryTimeline).repos?.find((r) => r.name === repo.name)?.steps.find((s) => s.head === ref)?.at : undefined;
  }
  let by = Date.parse(moment ?? "");
  let when = (s: LifeStep) => s.accepted ?? s.time;
  if (Number.isNaN(by)) {
    const c = await readNamed(`commit ${d.id} ${repo.name} ${ref}`, !!listed, () => getCommit(d.id, repo.name, ref)).catch(() => undefined);
    by = Date.parse((c?.ok && c.data.time) || "");
    when = (s) => s.time;
  }
  let at = 0;
  steps.forEach((s, i) => {
    if (Date.parse(when(s) ?? "") <= by) at = i;
  });
  return at;
}

/** What the file view hands the player of a text file with a history. */
export async function lifeProps(d: Detail, repo: Repo, path: string, log: FileCommit[], lines: number, ref: string, pinned: boolean): Promise<LifeProps> {
  const steps = lifeSteps(d, log);
  return {
    host: d.host,
    handle: d.handle,
    swarm: d.id,
    repo: repo.name,
    path,
    steps,
    cut: log.length >= MAX_FILE_LOG,
    lines,
    commit: ref,
    at: pinned ? await pinnedStep(d, repo, steps, ref) : undefined,
  };
}
