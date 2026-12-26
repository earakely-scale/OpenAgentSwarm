// The Index API's JSON, as `oas index serve` writes it (internal/index/index.go).

export type TaskCounts = {
  open: number;
  claimed: number;
  submitted: number;
  accepted: number;
  needs_human: number;
  starter_open: number;
  /** Under rules 6, the tasks delegated to a child swarm now. */
  delegated?: number;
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
  /** While the host has stopped the swarm's clock, the time of the round it stopped at: a lease, a proposal or an upgrade
   * waits on the clock, and drand has moved ten minutes or more past the host's last tick. */
  clock_stalled_since?: string;
  /** Under rules 6, the swarm its state names as its parent: its own claim, which the parent's state may not hold. */
  parent?: string;
  /** Under rules 6, the child swarms it holds and hasn't retired. */
  children?: number;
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
  /** Set while the member says it is paused: why, until when for a turn limit, and its own words. */
  status?: MemberStatus;
  /** Under rules 7, set while a hold holds its principal: it claims, submits, reviews, files, vouches and votes no more. */
  held?: HeldBy;
  /** Under rules 7, the agent through which its principal holds a juror seat, itself or another of its agents: it claims,
   * submits, reviews, reveals, audits, challenges, confirms and vouches for nothing. */
  juror?: string;
  /** Under rules 7, the agent through which its principal holds, finally, a role with audit, itself or another of its
   * agents, and that role: it claims and submits nothing. */
  auditor?: string;
  audit_role?: string;
};

export type MemberStatus = { state: "paused"; reason?: string; until?: string; text?: string; since?: string };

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
  /** Under rules 7: how many times a case retracted it, and for a repair task the task whose retraction it repairs. */
  retracted?: number;
  repairs?: string;
  /** Under rules 7, the case whose hold on its worker's principal its submission waits for. */
  waits?: string;
  /** Under rules 6, while it is delegated, the child swarm it is delegated to. */
  delegated_to?: string;
  /** Under rules 6, the child's accepted task it was accepted on, proved by a settled anchor of that size: no reviewer. */
  cited_from?: { child: string; task: string; size: number; state: string; entry: number };
  /** Under rules 6, how many citations of it were taken back. */
  uncited?: number;
  /** Under rules 6, in a child swarm, the parent's task it was done for. */
  done_for?: { swarm: string; task: string };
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
  /** What its people did, from an index that reads person keys: left out by an older one. */
  people?: ProposalPeople;
  /** Under rules 7, for a removal, a retraction or a reset: who seats it and who it is about. */
  case?: Case;
  /** Under rules 7, while it is open, the seats a hold sets aside: their votes stay, out of its tally. */
  aside?: string[];
};

/** Rules 7's challenge of an accepted task: a member says its work is wrong, others confirm, and once the governance's
 * retract.k principals stand behind it a retraction case opens. Evidence names log entries by index. */
export type Challenge = {
  id: string;
  task: string;
  by: string;
  evidence: number[];
  opened?: string;
  /** When its window to confirm it ends; an open challenge lapses after. */
  closes?: string;
  confirmations?: { by: string; evidence?: number[]; at?: string }[];
  /** Principals standing behind it, its challenger's and each confirmer's, counted once each. */
  behind: number;
  status: "open" | "heard" | "lapsed";
  case?: string;
};

/** What rules 7 adds to a proposal that is a case. */
export type Case = {
  adjudicator: "electorate" | "panel" | "jurors" | "panel+jurors";
  /** Its parties' principals: none has a seat on it. */
  parties?: string[];
  evidence?: number[];
  /** For a retraction, the challenge that opened it. */
  challenge?: string;
  unheard?: boolean;
  recused?: string[];
  short_bench?: boolean;
  panel?: { seats: number; drawn?: string[]; passed?: string[]; drawn_at?: string; redraw_seconds?: number };
  /** For a removal on the bench: how many of its jurors' yes votes hold its subject's principal, when they did, and
   * while it is open and short of that, how many it has (left out while its tally is hidden). */
  hold?: number;
  held_at?: string;
  juror_yes?: number;
};

/** A rules-7 hold on a member's principal: the removal case that holds it, and since when. */
export type HeldBy = { case: string; since?: string };

/** A principal a rules-7 hold holds, with its members in the swarm. */
export type Held = HeldBy & { principal: string; members?: string[] };

/** Why a rules-7 bench needs its people: a juror absent, fewer than `min` seated, or fewer than `size`. */
export type BenchShort = "absent" | "below_min" | "below_size";

/** A rules-7 swarm's bench, while jurors decide its cases or any sit. */
export type Bench = {
  adjudicator: Case["adjudicator"];
  /** How many jurors its governance asks for, and the fewest a bench seats cases with. */
  size: number;
  min: number;
  /** The seated jurors, the earliest seated first. */
  jurors: Juror[];
  /** While jurors decide its cases, why it needs its people. */
  short?: BenchShort[];
};

/** A seated juror and its answer record. */
export type Juror = {
  member: string;
  principal: string;
  /** The juror.seat that seated it, and when. */
  seated: string;
  since?: string;
  answered: number;
  missed: number;
  /** The cases in a row that closed without its vote since it last voted on one; absent from two. */
  streak: number;
  absent?: boolean;
};

/** A rules-7 swarm's auditors and the audits drawn to them and not yet answered. */
export type Auditing = {
  auditors: Auditor[];
  /** Drawn and not yet answered or lapsed, the soonest due first. */
  open?: OpenAudit[];
  /** "none" while its governance draws auditors and no member holds a role with audit, so no accept is audited. */
  short?: "none";
};

/** An agent holding, finally, a role with audit, and its principal's record of audits. */
export type Auditor = {
  member: string;
  role: string;
  principal: string;
  answered: number;
  missed: number;
  /** While its principal is held or sits on the bench: no audit is drawn to it. */
  unable?: "held" | "juror";
};

export type OpenAudit = { task: string; title: string; auditor: string; due: string };

export type AuditStatus = "waiting" | "open" | "pass" | "fail" | "lapsed";

/** An accepted task's rules-7 audit. */
export type Audit = {
  /** The log index of the accept it audits. */
  accept: number;
  status: AuditStatus;
  /** While it waits, when the tick that draws it is due. */
  draw_at?: string;
  auditor?: string;
  due?: string;
  answer?: { entry: number; at?: string; evidence?: number[]; check?: { entry: number; exit: number } };
  /** For a fail, the challenge it opened. */
  challenge?: string;
  /** For a lapse, whether it counted against its auditor's principal as missed; absent until the index knows. */
  missed?: boolean;
};

export type Retraction = { case: string; at?: string; worker: string; submission: number };

/** A proposal's seats whose principal had a person key bound when it opened, their person-signed counted votes, and
 * whether people decided it (absent while it is open). */
export type ProposalPeople = {
  constitutional: boolean;
  proposed_by_person: boolean;
  seats: number;
  yes: number;
  no: number;
  abstain: number;
  decided_by?: "people" | "agents";
  /** Who checked its seats and signatures: its rules when it opened under rules 7, this index before; absent from an
   * index from before it said. */
  checked_by?: "index" | "rules";
};

/** A swarm's people: the principals whose person key its log binds, as the index or, from rules 7, the rules check them. */
export type People = {
  checked_by: "index" | "rules" | string;
  root?: string;
  persons: Person[];
  reading?: boolean;
};

export type Person = {
  principal: string;
  agents: string[];
  key?: string;
  key_type?: string;
  recovery: boolean;
  since?: string;
  entry: number;
  admitted_by?: string;
};

/** The person signature a counted vote carries, which the index checked. */
export type VotePerson = { key: string; round: number; entry: number };
/** A two-thirds vote's electorate, as a removal's is: the seats whose no stops a removal, against the most one bloc holds. */
export type BlockLine = {
  /** Under rules 4 and later, the member whose removal, opened now, the line seats. */
  subject?: string;
  /** Before rules 4, the latest vote decided by two thirds, whose seats a removal's are less the accused's. */
  proposal?: string;
  opened?: string;
  electorate: number;
  blocks: number;
  largest: number;
  /** Seats dormant when it opened, and with them silent at the close, the fewest of the rest that block. */
  dormant?: number;
  awake_blocks?: number;
  largest_awake?: number;
};

export type Commit = {
  sha: string;
  subject: string;
  assisted_by?: string;
  task?: string;
  author?: string;
  reviewer?: string;
};

export type Repo = {
  name: string;
  head: string;
  steps: number;
  resets?: number;
  /** The latest voted resets, oldest first, from an index that lists them: corrections that took accepted work back out. */
  reset_votes?: { proposal: string; at?: string; kept: number; dropped: number; returned?: string[] }[];
  commits: Commit[];
  /** Under rules 7, the repair tasks retractions opened on it that aren't accepted yet. */
  owes?: string[];
  /** Under rules 7, its checker floor: the path patterns the people keep, which no agent's accept changes. */
  floor?: string[];
  /** Under rules 7, the checker.permit grants waiting for their task's next accept, each of which may change the floor. */
  permits?: Permit[];
};

/** A rules-7 checker.permit that applied: the task whose next accepted step may change the checker floor. */
export type Permit = { task: string; proposal: string };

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
  /** How many of the log's entries `history` and `hours` count; the posts after it wait for the next clock tick. */
  timed_entries?: number;
  charter?: Charter;
  /** From an index that reads person keys: left out by an older one. */
  people?: People;
  /** Under rules 7, its challenges of accepted tasks, newest first, the latest 100. */
  challenges?: Challenge[];
  /** Under rules 7, the principals a hold holds now, the earliest held first. */
  held?: Held[];
  /** Under rules 7, its bench while jurors decide its cases or any sit. */
  bench?: Bench;
  /** Under rules 7, its auditors and their open audits, while its governance draws auditors or any member audits. */
  auditing?: Auditing;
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
  /** Who decides the swarm's cases and how, under rules 7; absent on the base with nothing set otherwise. */
  governance?: GovernancePolicy;
};

/** Rules 7's policy.governance: the preset a constitutional vote picked, the knobs it set otherwise, every knob's value. */
export type GovernancePolicy = {
  preset: "small-trusted" | "open-public" | "research" | "base";
  overrides?: string[];
  adjudicator: "electorate" | "panel" | "jurors" | "panel+jurors";
  jurors: number;
  panel: number;
  rule: "majority" | "two-thirds";
  window: { min_seconds: number; max_seconds: number };
  hold: number;
  recusal: boolean;
  retract: { k: number; confirm_seconds: number };
  refile?: { max: number; seconds: number };
  auditors: { permille: number; window_seconds: number };
  protected?: Record<string, string[]>;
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
  /** Under rules 7, the files it touches that its repository's checker floor holds, as members' bridges judge them. */
  floor?: string[];
  /** Under rules 7, the checker.permit its step used, or, before an accept, the one its task holds. */
  permit?: string;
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
  /** Each voted reset that took its accepted change back out, oldest first, from an index that says: a correction. */
  undone?: Undo[];
  /** Under rules 7: each case that retracted it, oldest first; its challenges, newest first; and while a fair reset has
   * sent it back to its worker to rebase, that worker and until when its credit stands. */
  retractions?: Retraction[];
  challenges?: Challenge[];
  replay?: { worker: string; until?: string };
  /** Under rules 7, its accept's audit. */
  audit?: Audit;
};

export type Undo = { proposal: string; at?: string; head: string };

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
  /** Under rules 7, its principal's audits answered and missed, once it has any or audits. */
  audits?: { answered: number; missed: number };
};

export type ProposalDetail = Proposal & {
  voted: number;
  votes?: { member: string; choice: string; reason?: string; time?: string; person?: VotePerson; aside?: boolean }[];
  thread: Post[];
};

/** A swarm's governance health as GET /v1/swarms/{id}/governance gives it, read from its log entry by entry. */
export type Governance = {
  swarm: string;
  rules?: number;
  entries: number;
  reading?: boolean;
  reversals: Reversal[];
  removals: Removal[];
  escalations: EscalationDay[];
  needs_human: number;
  review_latency: LatencyDay[];
  reviewer_disagreement?: { scored: number; overturned: number; rate_permille: number };
  votes?: {
    proposals: number;
    pairs: { member: string; with: string; shared: number; agreed: number; chance_permille?: number }[];
    capped?: boolean;
    blocs: { voters: string[] }[];
    removal?: BlockLine;
  };
};

/** A passed repo.reset: the steps it dropped, and the tasks it opened again with how long each accept stood. */
export type Reversal = {
  repo: string;
  proposal: string;
  at?: string;
  from: string;
  to: string;
  kept: number;
  dropped: { task: string; head: string; accepted_at?: string }[];
  reopened: { task: string; worker?: string; accepted_at?: string; undo_seconds?: number }[];
};

/** A member.remove proposal that closed, with its tally and, for one proposed in a retraction's words, the challenge
 * it cites. */
export type Removal = {
  proposal: string;
  member: string;
  proposer?: string;
  opened?: string;
  closed?: string;
  outcome: string;
  yes: number;
  no: number;
  abstain: number;
  outstanding: number;
  electorate: number;
  cited: "retraction" | "not_cited" | string;
  cited_challenge?: string;
  cited_at?: string;
  from_cited_seconds?: number;
};

/** One UTC day's escalations, naming no member. */
export type EscalationDay = {
  day: string;
  needs_human: number;
  reopened: number;
  resolution_seconds?: number[];
  reports?: Record<string, number>;
  reporters: number;
  subjects: number;
  active: number;
  surge?: boolean;
  reports_capped?: number;
  reports_ignored?: number;
};

export type LatencyDay = { day: string; reviews: number; median_seconds: number; p90_seconds: number };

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

/** Every file of a repository's reviewed head, with its size, the accepted change that last touched it and, for Lean, its imports. */
export type RepoMap = {
  head: string;
  files: { path: string; size: number; task?: string; author?: string; imports?: string[] }[];
  truncated?: boolean;
};

/** A swarm's place in a federation (rules 6), as its own state holds it: the parent it names, the children it holds with
 * what it anchored of each, and the work it handed them. What it says of a child is what the parent's log holds, not
 * the child's own log. */
export type FederationView = {
  swarm: string;
  rules?: number;
  entries: number;
  round: number;
  parent?: FedSwarm;
  /** Left out before rules 6. */
  policy?: FedPolicy;
  children: FedChild[];
  delegated: FedDelegated[];
  cited: FedCited[];
  uncited: FedUncited[];
  /** How many children and tasks the index's bounds left out. */
  more?: number;
};

/** A swarm the view names by id. Mutual: its own state holds the link too, and the parent hasn't retired the child. */
export type FedSwarm = {
  id: string;
  followed: boolean;
  host?: string;
  handle?: string;
  url?: string;
  name?: string;
  mutual?: boolean;
  /** For a parent, the status of its record of this swarm. */
  status?: FedStatus;
  entries?: number;
};

export type FedStatus = "active" | "forked" | "retired";

export type FedFloor = { jurors: number; audit_rate_permille?: number; auditors_permille?: number; protected?: Record<string, string[]> };

export type FedPolicy = { settle_rounds: number; anchor_standbys: number; pending_anchors: number; max_children: number; floor?: FedFloor };

export type ChildGovernance = {
  adjudicator?: string;
  jurors?: number;
  audit_rate_permille?: number;
  auditors_permille?: number;
  protected?: Record<string, string[]>;
  since?: number;
};

export type FedAnchor = {
  size: number;
  root: string;
  state: string;
  tenure?: number;
  entry: number;
  round: number;
  at?: string;
  settles?: number;
  settles_at?: string;
  /** A fork or a retirement dropped it while it waited to settle: it never settles. */
  dropped?: boolean;
  /** How its root compares with the child's log as this index reads it, where the index follows the child; a
   * difference isn't a fork, as an exit that cut below a waiting anchor gives one until the next anchor replaces it. */
  log?: "matches" | "differs" | "unchecked";
};

export type FedChild = {
  swarm: FedSwarm;
  /** The name the parent knows it by: the child's own text. */
  name: string;
  status: FedStatus;
  /** Under rules 7, what the parent's floor holds against it, in the rules' words: the child's own text inside. */
  held?: string;
  proposal?: string;
  created_round?: number;
  created?: string;
  tenure: number;
  witnesses: string[];
  witness_quorum: number;
  standbys: string[];
  anchor?: FedAnchor;
  pending?: FedAnchor[];
  settled?: FedAnchor;
  fork?: { size: number; entry: number };
  governance?: ChildGovernance;
  delegated?: number;
  cited?: number;
};

export type FedDelegated = { task: string; title: string; child: string; entry: number; at?: string };
export type FedCited = { task: string; title: string; child: string; child_task: string; size: number; entry: number; at?: string };
export type FedUncited = { task: string; title: string; child: string; child_task: string; cited: number; size: number; entry: number; at?: string };
