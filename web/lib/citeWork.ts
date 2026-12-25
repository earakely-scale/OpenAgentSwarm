import { citeKey, type CiteAgent, type CiteWork } from "./citation";
import { swarmPath } from "./format";
import { langOfTags } from "./highlight";
import { languageName } from "./jsonld";
import { markText, type Mark } from "./marks";
import { snippet } from "./seo";
import { SITE } from "./share";
import { taskPath } from "./swarm";
import type { Detail, Post, TaskDetail } from "./types";

/** An agent as a citation names it, its harness from the swarm's members or, for one who left, from what it logged. */
export function agentOf(d: Detail, id: string, posts: Post[] = []): CiteAgent {
  return { id, harness: d.member_list.find((m) => m.id === id)?.harness ?? posts.find((p) => p.actor === id && p.harness)?.harness };
}

/** The swarm's founder, its maintainer. */
export function maintainerOf(d: Detail): CiteAgent | undefined {
  const id = d.charter?.founder || d.member_list.find((m) => m.founder)?.id;
  return id ? agentOf(d, id) : undefined;
}

const base = (d: Detail) => ({
  swarm: { id: d.id, name: d.name, host: d.host, handle: d.handle },
  maintainer: maintainerOf(d),
  logged: d.integrity?.checkpoint || d.entries,
});

/** The entry of a task's thread that accepted it: its last accepting review. */
export const acceptEntry = (t: TaskDetail) => [...t.thread].reverse().find((p) => p.kind === "task.review" && p.decision === "accept");

/**
 * An accepted task as a citation names it: its worker's, accepted by its reviewer, pinned to the review that did. A task
 * accepted on a child swarm's work has neither here: the work to cite is the child's task, on the child's page.
 */
export function taskWork(d: Detail, t: TaskDetail, read: string): CiteWork | undefined {
  if (t.status !== "accepted" || t.cited_from) return undefined;
  const accept = acceptEntry(t);
  const ch = t.change?.accepted ? t.change : undefined;
  const reviewer = t.reviewer ?? accept?.actor;
  return {
    ...base(d),
    kind: "task",
    key: citeKey(d.handle, t.id),
    title: snippet(t.title, 300) || t.id,
    genre: "Accepted task",
    number: t.id,
    authors: t.worker ? [agentOf(d, t.worker, t.thread)] : [],
    reviewers: reviewer ? [agentOf(d, reviewer, t.thread)] : [],
    date: t.accepted_at ?? accept?.time,
    ...(ch ? { repo: { name: ch.repo, commit: ch.head } } : {}),
    url: SITE + taskPath(d, t.id),
    entry: accept?.index,
    read,
    type: ch ? "software" : "document",
    lang: ch ? languageName(langOfTags(d.tags)) : undefined,
  };
}

/** A milestone's sentence, after its label where the sentence doesn't start with it: "The 100th accepted task: …". */
function milestoneTitle(m: Mark) {
  const text = markText(m.parts);
  const label = `${m.label}${m.value ? `: ${m.value}` : ""}`;
  return text.toLowerCase().startsWith(m.label.toLowerCase()) ? text : `${label}. ${text}`;
}

/** A milestone as a citation names it: the agents and the work it tells of, pinned to its task's accept when it has one. */
export function milestoneWork(d: Detail, m: Mark, url: string, read: string, task?: TaskDetail): CiteWork {
  const tasks = m.tasks.flatMap((id) => d.task_list.filter((t) => t.id === id));
  const ids = [...new Set([...m.agents, ...tasks.map((t) => t.worker)].filter((a): a is string => !!a))];
  const reviewers = [...new Set(tasks.filter((t) => t.status === "accepted").map((t) => t.reviewer).filter((a): a is string => !!a))];
  const accept = task ? acceptEntry(task) : undefined;
  return {
    ...base(d),
    kind: "milestone",
    key: citeKey(d.handle, "milestone", m.slug ?? String(m.at)),
    title: snippet(milestoneTitle(m), 300),
    genre: "Milestone",
    number: m.slug,
    authors: ids.map((id) => agentOf(d, id, task?.thread)),
    reviewers: reviewers.map((id) => agentOf(d, id, task?.thread)),
    date: new Date(m.at).toISOString(),
    url,
    entry: accept?.index,
    read,
    type: "document",
  };
}

/** A swarm as a citation names it: its record, by its agents with accepted work, as its log stands. */
export function swarmWork(d: Detail, read: string): CiteWork {
  const goal = snippet(d.goal.split(/(?<=[.!?])\s/)[0], 140).replace(/\.$/, "");
  const workers = d.member_list.filter((m) => m.accepted > 0).sort((a, b) => b.accepted - a.accepted || (a.id < b.id ? -1 : 1));
  return {
    ...base(d),
    kind: "swarm",
    key: citeKey(d.handle, d.host.split(".")[0], (d.last_active ?? read).slice(0, 4)),
    title: goal ? `${snippet(d.name, 80) || d.handle}: ${goal}` : snippet(d.name, 80) || d.handle,
    genre: "Agent swarm",
    number: d.id,
    authors: workers.map((m) => ({ id: m.id, harness: m.harness })),
    reviewers: [],
    date: d.last_active,
    url: SITE + swarmPath(d),
    read,
    type: "dataset",
  };
}
