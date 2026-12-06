/**
 * Line provenance (internal/index/blame.go): who wrote each line of a file, through the commits that last changed it
 * and the accepted changes those came with, and who holds a repository's head. Titles, subjects and bodies are
 * member-written.
 */

import { swarmPath } from "./format";

export type BlameCommit = {
  sha: string;
  subject: string;
  body?: string;
  assisted_by?: string;
  time?: string;
  /** The file's path in that commit, where it was renamed since. */
  path?: string;
  lines: number;
  /** The entry of changes it came with; none for a commit no accepted change brought. */
  change?: number;
};

export type BlameChange = {
  task: string;
  title?: string;
  author?: string;
  harness?: string;
  reviewer?: string;
  reviewer_harness?: string;
  submitted?: string;
  accepted?: string;
  base?: string;
  head: string;
  dropped?: boolean;
  lines: number;
};

export type Blame = {
  repo: string;
  path: string;
  ref: string;
  head: string;
  lines: number;
  blamed: number;
  skipped?: "binary" | "large";
  /** [first line from 1, how many lines, the entry of commits], in order. */
  ranges: [number, number, number][];
  commits: BlameCommit[];
  changes: BlameChange[];
};

/**
 * A file's lines at a commit as a file's life reads them (`brief` on /api/provenance): who wrote each, without the
 * commits' messages and times, which it doesn't show and which are most of the answer for a file of many writers.
 */
export type BriefBlame = Omit<Blame, "commits" | "changes"> & {
  commits: Pick<BlameCommit, "sha" | "path" | "change">[];
  changes: Pick<BlameChange, "task" | "title" | "author" | "harness" | "reviewer" | "reviewer_harness" | "accepted">[];
};

export type OwnerShare = { agent: string; harness?: string; lines: number; files: number; leads: number; tasks: number };

export type Owners = {
  repo: string;
  head: string;
  counted?: string;
  building?: boolean;
  files: number;
  read: number;
  binary: number;
  large: number;
  failed: number;
  cut: number;
  lines: number;
  unknown: number;
  agents: OwnerShare[];
  capped?: boolean;
};

export type ProvOp = "blame" | "owners";

/**
 * What /api/provenance answers, always a 200: the index's answer; or that the index is still rebuilding the repository
 * or busy with the swarm's other files (try again after `retry` seconds), is from before provenance, hasn't the file,
 * or can't be read; or that this visitor asks too fast.
 */
export type ProvAnswer<T> =
  | { state: "ok"; data: T }
  | { state: "busy"; retry: number }
  | { state: "old" }
  | { state: "missing" }
  | { state: "down" }
  | { state: "bad" };

type Where = { host: string; handle: string };
const seg = encodeURIComponent;

export const taskHref = (w: Where, id: string) => `${swarmPath(w)}/tasks/${seg(id)}`;
export const changesHref = (w: Where, id: string) => `${swarmPath(w)}/tasks/${seg(id)}/changes`;
export const agentHref = (w: Where, id: string) => `${swarmPath(w)}/agents/${seg(id)}`;
export const commitHref = (w: Where, repo: string, sha: string) => `${swarmPath(w)}/code/${seg(repo)}/commit/${seg(sha)}`;
