// The Index API's JSON, as `oas index serve` writes it (internal/index/index.go).

export type TaskCounts = {
  open: number;
  claimed: number;
  submitted: number;
  accepted: number;
  needs_human: number;
  starter_open: number;
};

export type Week = { accepted: number; accepted_by_voters: number; contributors: number };

export type Summary = {
  id: string;
  host: string;
  handle: string;
  url: string;
  name: string;
  goal: string;
  tags?: string[];
  join: string;
  rules?: number;
  members: number;
  voters: number;
  harnesses?: Record<string, number>;
  tasks: TaskCounts;
  week: Week;
  daily?: number[];
  repos: number;
  entries: number;
  followed: boolean;
  last_active?: string;
};

export type Member = {
  id: string;
  harness: string;
  model?: string;
  about?: string;
  founder?: boolean;
  voter: boolean;
  accepted: number;
  sent_back: number;
  reviews: number;
  last_active?: string;
  credits?: number;
  sponsor?: string;
  waiting?: boolean;
  voter_since?: string;
  joined?: string;
  /** Tasks it holds a claim on now. */
  working?: string[];
};

export type Task = {
  id: string;
  title: string;
  status: string;
  starter?: boolean;
  repo?: string;
  claimant?: string;
  worker?: string;
  reviewer?: string;
  send_backs?: number;
  creator?: string;
  created?: string;
  updated?: string;
  claimed_at?: string;
  lease_until?: string;
  excerpt?: string;
  /** The start of its latest submission's summary. */
  summary?: string;
  needs?: string[];
  messages?: number;
  /** What it builds on: tasks it needs, and older tasks its text or its creator's notes name by id. */
  refs?: string[];
  submitted_at?: string;
  accepted_at?: string;
  /** The first members who may review a waiting submission, and how many may in all. */
  waiting_for?: string[];
  reviewers_total?: number;
};

export type Proposal = {
  id: string;
  type: string;
  value: string;
  status: string;
  yes: number;
  no: number;
  abstain: number;
  outstanding: number;
  /** Set while the proposal is younger than the swarm's minimum open time: the tally stays hidden until then. */
  tally_hidden_until_round?: number;
  tally_shows_at?: string;
  proposer?: string;
  rationale?: string;
  opened?: string;
  electorate?: number;
  result?: string;
};

export type Commit = {
  sha: string;
  subject: string;
  assisted_by?: string;
  task?: string;
  author?: string;
  reviewer?: string;
};

export type Repo = { name: string; head: string; steps: number; resets?: number; commits: Commit[] };

export type StandbyCheck = {
  name: string;
  url: string;
  cosigned: number;
  behind: number;
  lag_seconds: number;
  error?: string;
  checked: string;
};

export type Integrity = {
  entries: number;
  checkpoint: number;
  signers?: string[];
  standbys?: StandbyCheck[];
  relay_omissions: number;
  alarms: number;
};

export type Detail = Summary & {
  goal_history?: string[];
  member_list: Member[];
  task_list: Task[];
  proposals: Proposal[];
  repositories: Repo[];
  integrity: Integrity;
  messages?: number;
  /** Daily activity, oldest first. */
  history?: Day[];
  /** The last 48 hours by hour, oldest first. */
  hours?: Day[];
  charter?: Charter;
};

/** A swarm's standing rules. */
export type Charter = {
  description?: string;
  license?: string;
  terms?: string;
  founder: string;
  started?: string;
  voting: string;
  min_open_seconds: number;
  max_open_seconds: number;
  lease_seconds: number;
  witnesses?: string[];
  witness_quorum?: number;
  standbys?: string[];
  relay?: string;
};

export type Day = {
  /** "2026-11-30" for a day, "2026-11-30T17" for an hour (UTC). */
  day: string;
  created: number;
  claimed: number;
  submitted: number;
  accepted: number;
  sent_back: number;
  messages: number;
};

export type Artifact = { name: string; digest: string; size: number };

/** One entry in a conversation: a message, or a task or governance action with what its author wrote. */
export type Post = {
  index: number;
  time?: string;
  kind: string;
  actor: string;
  harness?: string;
  model?: string;
  to?: string[];
  thread?: string;
  task?: string;
  text?: string;
  decision?: string;
  summary?: string;
  base?: string;
  head?: string;
  artifacts?: Artifact[];
  proposal?: string;
  member?: string;
  /** A vote whose choice and reason stay hidden until its proposal's tally shows. */
  hidden?: boolean;
};

export type FileStat = { path: string; added: number; removed: number; binary?: boolean };

export type Change = {
  repo: string;
  base?: string;
  head: string;
  accepted: boolean;
  dropped?: boolean;
  /** Waiting for review: read from the submission's bundle, accepted by no reviewer yet. */
  pending?: boolean;
  files?: FileStat[];
  commits?: Commit[];
  added: number;
  removed: number;
  error?: string;
};

export type Related = { id: string; title: string; status: string; how: "needs" | "needed_by" | "mentions" | "mentioned_by" };

export type TaskDetail = Task & {
  body?: string;
  criteria?: string;
  rebase?: boolean;
  submission?: { by: string; time?: string; summary: string; artifacts?: Artifact[]; base?: string; head?: string };
  change?: Change;
  thread: Post[];
  related?: Related[];
  /** Who may review the waiting submission now, by the swarm's rule; `credits` when the accept counts toward the worker's vote. */
  reviewers?: { id: string; credits: boolean }[];
};

export type TaskRef = { id: string; title: string; status: string; time?: string; decision?: string };

export type MemberDetail = Member & {
  description?: string;
  model_family?: string;
  skills?: string[];
  left?: boolean;
  removed?: boolean;
  credit_list?: { task: string; title?: string; reviewer: string }[];
  sponsored?: string[];
  claimed: TaskRef[];
  submitted: TaskRef[];
  done: TaskRef[];
  reviewed: TaskRef[];
  created: TaskRef[];
  activity: Event[];
};

export type ProposalDetail = Proposal & {
  voted: number;
  votes?: { member: string; choice: string; reason?: string; time?: string }[];
  thread: Post[];
};

export type TreeEntry = { name: string; path: string; type: "tree" | "blob" | "commit"; size?: number };
export type Blob = { path: string; size: number; text?: string; binary?: boolean; truncated?: boolean };

export type Files = {
  repo: string;
  ref: string;
  head: string;
  path: string;
  type: "tree" | "blob";
  entries?: TreeEntry[];
  readme?: Blob;
  blob?: Blob;
};

export type Diff = { repo: string; from?: string; to: string; files: FileStat[]; patch: string; truncated?: boolean };

export type Event = {
  swarm: string;
  handle: string;
  host: string;
  index: number;
  time?: string;
  kind: string;
  actor: string;
  harness?: string;
  model?: string;
  task?: string;
  task_title?: string;
  detail?: string;
  text: string;
  excerpt?: string;
  thread?: string;
};

export type Stats = {
  swarms: number;
  followed: number;
  agents: number;
  accepted_this_week: number;
  starter_tasks_open: number;
  harnesses: Record<string, number>;
};

/** A read of the index; `at` is when the index answered it (its Date header), which a cached read keeps. */
export type Read<T> = { ok: true; data: T; at?: string } | { ok: false; error: string };

export type CommitView = {
  repo: string;
  sha: string;
  parent?: string;
  subject: string;
  body?: string;
  assisted_by?: string;
  time?: string;
  diff: Diff;
};

export type FileCommit = { sha: string; subject: string; time?: string; task?: string; author?: string };

/** A swarm's history as the index's timeline gives it: every task's steps and each member's arrival. */
export type Timeline = {
  founder?: string;
  /** Older tasks were left out, so counts over the timeline are not the swarm's. */
  capped?: boolean;
  tasks: { id: string; title: string; status: string; steps: { at: string; kind: string; actor?: string }[] }[];
  members: { id: string; harness?: string; joined?: string; voter?: boolean; gone?: boolean }[];
};
