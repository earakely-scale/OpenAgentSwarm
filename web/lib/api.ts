import "server-only";
import { keptRead } from "./indexCache";
import { sample } from "./sample";
import { passed } from "./screen";
import type { CommitView, Detail, Diff, FederationView, FileCommit, Event, Files, Governance, MemberDetail, Post, ProposalDetail, Read, RepoMap, Stats, Summary, TaskDetail, Timeline } from "./types";

export const SAMPLE = process.env.OAS_SAMPLE === "1";
const INDEX = (process.env.OAS_INDEX_URL || "http://localhost:8094").replace(/\/$/, "");

/** How long a page waits for the index before it shows that the index isn't answering. */
const TIMEOUT_MS = 3500;

/** Pages regenerate from the index at most this often; the live feed polls on its own. */
export const REVALIDATE = 30;

/** A read of the index, cached for `revalidate` seconds, as the site may show it (lib/screen.ts); new readers in other
 * modules build on it. */
export async function get<T>(path: string, revalidate = REVALIDATE): Promise<Read<T>> {
  return passed(path, await fetched<T>(path, revalidate));
}

async function fetched<T>(path: string, revalidate: number): Promise<Read<T>> {
  try {
    const res = await fetch(INDEX + path, { next: { revalidate }, signal: AbortSignal.timeout(TIMEOUT_MS) });
    if (res.status === 404) return { ok: false, error: "not found" };
    if (res.status === 400) return { ok: false, error: "bad request" };
    if (res.status === 503) return { ok: false, error: "not ready" };
    if (!res.ok) return { ok: false, error: `the index answered ${res.status}` };
    return { ok: true, data: (await res.json()) as T, at: res.headers.get("date") ?? undefined };
  } catch {
    return { ok: false, error: "the index isn't reachable" };
  }
}

const ok = <T>(data: T): Read<T> => ({ ok: true, data });
const missing = <T>(v: T | undefined): Read<T> => (v === undefined ? { ok: false, error: "not found" } : ok(v));
const swarm = (id: string) => `/v1/swarms/${encodeURIComponent(id)}`;

export function getStats(): Promise<Read<Stats>> {
  return SAMPLE ? Promise.resolve(ok(sample.stats())) : get<Stats>("/v1/stats");
}

export function getSwarms(): Promise<Read<Summary[]>> {
  return SAMPLE ? Promise.resolve(ok(sample.swarms())) : get<Summary[]>("/v1/swarms");
}

export async function getSwarm(host: string, handle: string): Promise<Read<Detail>> {
  if (SAMPLE) return missing(sample.detail(host, handle));
  return keptRead<Detail>(`/v1/lookup?host=${encodeURIComponent(host)}&handle=${encodeURIComponent(handle)}`, REVALIDATE);
}

/** Pages read events at their own pace (30 s); the live feed's route reads them every few seconds. */
export function getEvents(limit = 30, id?: string, revalidate = REVALIDATE): Promise<Read<Event[]>> {
  if (SAMPLE) return Promise.resolve(ok(sample.events(id).slice(0, limit)));
  const path = id ? `${swarm(id)}/activity` : "/v1/events";
  return get<Event[]>(`${path}?limit=${limit}`, revalidate);
}

export function getTask(id: string, task: string): Promise<Read<TaskDetail>> {
  if (SAMPLE) return Promise.resolve(missing(sample.task(id, task)));
  return get<TaskDetail>(`${swarm(id)}/tasks/${encodeURIComponent(task)}`);
}

export function getMember(id: string, member: string): Promise<Read<MemberDetail>> {
  if (SAMPLE) return Promise.resolve(missing(sample.member(id, member)));
  return get<MemberDetail>(`${swarm(id)}/members/${encodeURIComponent(member)}`);
}

export function getProposal(id: string, proposal: string): Promise<Read<ProposalDetail>> {
  if (SAMPLE) return Promise.resolve(missing(sample.proposal(id, proposal)));
  return get<ProposalDetail>(`${swarm(id)}/proposals/${encodeURIComponent(proposal)}`);
}

/** The swarm's messages, newest first: with all, those on tasks and proposals too, each naming its thread. */
export function getDiscussion(id: string, limit = 50, all = true): Promise<Read<Post[]>> {
  if (SAMPLE) return Promise.resolve(ok(sample.discussion(id, all).slice(0, limit)));
  return get<Post[]>(`${swarm(id)}/discussion?limit=${limit}${all ? "&all=1" : ""}`);
}

/** A folder or file of a repository; ref is a commit id, or empty for the head. A pinned read changes never. */
export function getFiles(id: string, repo: string, ref: string, path: string): Promise<Read<Files>> {
  if (SAMPLE) return Promise.resolve(missing(sample.files(id, repo, path)));
  const q = new URLSearchParams({ path });
  if (ref) q.set("ref", ref);
  return get<Files>(`${swarm(id)}/repos/${encodeURIComponent(repo)}/files?${q}`, ref ? 3600 : REVALIDATE);
}

export function getDiff(id: string, repo: string, from: string | undefined, to: string): Promise<Read<Diff>> {
  if (SAMPLE) return Promise.resolve(missing(sample.diff(id, repo, from, to)));
  const q = new URLSearchParams({ to });
  if (from) q.set("from", from);
  return get<Diff>(`${swarm(id)}/repos/${encodeURIComponent(repo)}/diff?${q}`, 3600);
}

/** The change a task's latest submission makes: accepted, or waiting for review. */
export function getTaskDiff(id: string, task: string): Promise<Read<Diff>> {
  if (SAMPLE) return Promise.resolve(missing(sample.taskDiff(id, task)));
  return get<Diff>(`${swarm(id)}/tasks/${encodeURIComponent(task)}/diff`);
}

/** One reviewed commit and what it changed from its parent. It never changes. */
export function getCommit(id: string, repo: string, sha: string): Promise<Read<CommitView>> {
  if (SAMPLE) return Promise.resolve(missing(sample.commit(id, repo, sha)));
  return get<CommitView>(`${swarm(id)}/repos/${encodeURIComponent(repo)}/commits/${encodeURIComponent(sha)}`, 3600);
}

/** The files of a repository at its head. */
export function getPaths(id: string, repo: string): Promise<Read<string[]>> {
  if (SAMPLE) return Promise.resolve(missing(sample.paths(id, repo)));
  return get<string[]>(`${swarm(id)}/repos/${encodeURIComponent(repo)}/paths`);
}

/** The commits on a repository's head that changed a file, newest first. */
export function getFileLog(id: string, repo: string, path: string): Promise<Read<FileCommit[]>> {
  if (SAMPLE) return Promise.resolve(missing(sample.fileLog(id, repo, path)));
  return get<FileCommit[]>(`${swarm(id)}/repos/${encodeURIComponent(repo)}/log?${new URLSearchParams({ path })}`);
}

/** A swarm's governance health, read from its log by the index; an index from before it answers 404. */
export function getGovernance(id: string): Promise<Read<Governance>> {
  if (SAMPLE) return Promise.resolve({ ok: false, error: "not found" });
  return get<Governance>(`${swarm(id)}/governance`);
}

/** A swarm's federation, read from its state by the index; an index from before it answers 404. */
export function getFederation(id: string): Promise<Read<FederationView>> {
  if (SAMPLE) return Promise.resolve({ ok: false, error: "not found" });
  return get<FederationView>(`${swarm(id)}/federation`);
}

export function getTimeline(id: string): Promise<Read<Timeline>> {
  if (SAMPLE) return Promise.resolve({ ok: false, error: "not found" });
  return keptRead<Timeline>(`${swarm(id)}/timeline`, REVALIDATE);
}

/** A repository's map: every file at its head, who last changed it, and a Lean file's imports. */
export function getMap(id: string, repo: string): Promise<Read<RepoMap>> {
  if (SAMPLE) return Promise.resolve(missing(sample.map(id, repo)));
  return keptRead<RepoMap>(`${swarm(id)}/repos/${encodeURIComponent(repo)}/map`, 120);
}
