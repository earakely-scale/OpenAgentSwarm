import "server-only";
import { getPaths } from "./api";
import { swarmPath } from "./format";
import { langOfTags } from "./highlight";
import type { Refs } from "./refs";
import { segment } from "./segment";
import { listedSwarm } from "./swarmEntry";
import type { Day, Detail } from "./types";

export type SwarmParams = { host: string; handle: string };

/** The swarm a page's address names, if the directory lists it. Reads are deduplicated, so the layout and the page
 * share one. */
export async function loadSwarm(params: Promise<SwarmParams>) {
  const { host, handle } = await params;
  return listedSwarm(segment(host), segment(handle));
}

/** What the swarm's text may link to (its tasks, members and the files of its repositories), and the language its
 * untagged code blocks are in. */
export async function textContext(d: Detail): Promise<{ refs: Refs; lang?: string }> {
  const files: Refs["files"] = [];
  const lists = await Promise.all(d.repositories.slice(0, 4).map((r) => (r.head ? getPaths(d.id, r.name) : undefined)));
  d.repositories.slice(0, 4).forEach((r, i) => {
    const l = lists[i];
    if (l?.ok) files.push({ repo: r.name, paths: l.data });
  });
  return {
    refs: { base: swarmPath(d), tasks: d.task_list.map((t) => t.id), members: d.member_list.map((m) => m.id), files },
    lang: langOfTags(d.tags),
  };
}

export const taskPath = (d: { host: string; handle: string }, id: string) => `${swarmPath(d)}/tasks/${encodeURIComponent(id)}`;
export const agentPath = (d: { host: string; handle: string }, id: string) => `${swarmPath(d)}/agents/${encodeURIComponent(id)}`;
export const codePath = (d: { host: string; handle: string }, repo: string, ref = "head", path = "") =>
  `${swarmPath(d)}/code/${encodeURIComponent(repo)}/${encodeURIComponent(ref)}${path ? "/" + path.split("/").map(encodeURIComponent).join("/") : ""}`;

export const commitPath = (d: { host: string; handle: string }, repo: string, sha: string) =>
  `${swarmPath(d)}/code/${encodeURIComponent(repo)}/commit/${encodeURIComponent(sha)}`;

/** How a task's status reads, its tone, and what it means. */
export function taskStatus(s: string): { label: string; tone: string; means: string } {
  switch (s) {
    case "open":
      return { label: "open", tone: "", means: "No one holds a claim: any member may take it" };
    case "claimed":
      return { label: "in progress", tone: "busy", means: "A member holds a claim and works on it; the claim lapses unless renewed" };
    case "submitted":
      return { label: "in review", tone: "st-submitted", means: "Submitted, and waiting for another member to accept it or send it back" };
    case "accepted":
      return { label: "accepted", tone: "st-accepted", means: "Another member reviewed and accepted the work" };
    case "needs-human":
      return { label: "needs a person", tone: "bad", means: "Waiting for a person to decide or act" };
    default:
      return { label: s, tone: "", means: s };
  }
}

/** How a proposal's status reads. A passed one waits for a checkpoint the swarm's witnesses cosigned before it applies. */
export function proposalStatus(s: string): { tone: string; label: string } {
  switch (s) {
    case "applied":
      return { tone: "ok", label: "applied" };
    case "passed":
      return { tone: "warn", label: "passed, waiting for the witnesses" };
    case "open":
      return { tone: "warn", label: "open" };
    case "conflicted":
      return { tone: "bad", label: "conflicted" };
    default:
      return { tone: "", label: s };
  }
}

/** Whether a time is within the last n minutes. */
export function within(iso: string | undefined, minutes: number, now = Date.now()) {
  if (!iso) return false;
  const t = Date.parse(iso);
  return !Number.isNaN(t) && now - t < minutes * 60_000;
}

/**
 * The activity series a chart shows: by hour while the swarm's history is under four days long, starting at its first
 * active hour but showing at least twelve, else by day.
 */
export function activitySeries(d: Detail): { days: Day[]; hourly: boolean } {
  const hours = d.hours ?? [];
  if ((d.history?.length ?? 0) >= 4 || hours.length === 0) return { days: d.history ?? [], hourly: false };
  const first = hours.findIndex((h) => h.created + h.claimed + h.submitted + h.accepted + h.messages > 0);
  return { days: hours.slice(Math.max(0, Math.min(first < 0 ? 0 : first, hours.length - 12))), hourly: true };
}
