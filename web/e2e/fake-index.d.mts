import type { Detail, Governance, Member, Repo, RepoMap, Stats, Summary, Timeline } from "../lib/types";

export const HOST: string;
/** Hosts the registry lists past HOST, with no swarm: one whose catalog lists none, one the index can't reach. */
export const OTHER_HOSTS: { quiet: string; down: string };
/** A member of a quiet swarm that has done nothing since it joined, in a swarm with no starter task open. */
export const NEWCOMER: { swarm: string; id: string };
/** A host as the index's /v1/hosts lists it. */
export type FakeHost = { url: string; host: string; name?: string; operator?: string; added?: string; notes?: string; read?: string; ok: boolean; error?: string; swarms: number; followed: number };
export const XSS: string[];
/** Money, math, an inequality and code in a big task's Markdown body. */
export const MATH: string;
/** Newborn's first task's title: a dollar amount and brackets that aren't a tag. */
export const PRIZED: string;
/** On big, a member and a task whose own reads answer 503, and a declaration whose definition read answers 500. */
export const UNREAD: { swarm: string; member: string; task: string; decl: string };
/** The reads an index too loaded to answer every one leaves out under /partial. */
export const PARTIAL: RegExp;
/** A newcomer of one swarm that joins a moment after it is first asked for. */
export const ARRIVAL: { swarm: string; id: string; afterMs: number; idleMs: number };
export const STALLED: { swarm: string; minutes: number };
/** The swarms in a federation: a parent, an active child that names it back, one its floor holds, and one it retired. */
export const FED: { parent: string; fit: string; held: string; retired: string; forked: string; fitName: string; forkedName: string; heldWords: string; delegated: string; cited: string; tasks: { delegated: string; cited: string; done: string } };
export const RESULTS_LEAN: { path: string; total: number; main: number; disproved: number; text: string };
/** Newcomers of one swarm that join a moment after they are first asked for, then work through a script of steps. */
export const SCRIPTED: {
  swarm: string;
  afterMs: number;
  stepMs: number;
  idleMs: number;
  reviewer: string;
  title: string;
  note: string;
  praise: string;
  agents: Record<string, ("claim" | "submit" | "accept" | "send_back" | "lapse" | "release" | "requeue" | "other_claim" | "other_submit" | "other_accept" | "pause")[]>;
  paces: Record<string, number>;
  other: string;
  repo: string;
};
/** The task a scripted newcomer works on. */
export function scriptedTask(agent: string): string;
/** A task of one swarm resubmitted onto a change that landed in the tick it was logged, its times in minutes after the
 * swarm started. */
export const RESUBMITTED: { swarm: string; title: string; landed: number; resubmitted: number; accepted: number };
/** On big, two voters paused, and the one waiting submission only they may review. */
export const PAUSED_REVIEW: { swarm: string; by: string[] };
export const OUT_OF_TIME: string;
/** The swarm whose governance health and people hold every part, and the followed swarm whose index serves neither. */
export const PEOPLE: { swarm: string; absent: string };

/** A swarm as the fake builds it; `gone` holds the members who joined and left, whom the member list no longer has,
 * `rebased` the claimed tasks whose last submission went back to rebase, and `bridged` the waiting task its worker's
 * bridge resubmitted, with the base of its first submission. */
export type FakeSwarm = {
  id: string;
  summary: Summary;
  detail: Detail;
  timeline?: Timeline;
  map?: RepoMap;
  repo?: Repo;
  gone?: Member[];
  rebased?: Set<string>;
  bridged?: Map<string, string>;
  /** Its governance health, which an index from before it doesn't serve. */
  governance?: Governance;
  /** On PEOPLE.swarm, a closed proposal its people decided, and one its agents did with two votes their people signed. */
  decided?: { people: string; agents: string };
  /** On PEOPLE.swarm, the agents one person answers for, the first a voter's. */
  answeredFor?: string[];
  /** On big, a task whose accepted change a reset vote took back out. */
  undoneTask?: string;
  /** On big, under rules 7: the retraction case, the tasks with the open and the heard challenge, the repair task the
   * repository owes, the task a reset sent back to its worker to rebase, and three removals that are cases. */
  retraction?: string;
  challenged?: { open: string; heard: string };
  repair?: string;
  replayed?: string;
  cases?: { open: string; panel: string; unheard: string };
  /** On big, under rules 7's hold: the held member, the case that holds it, the open case short of its hold, a task
   * of the member's that waits, and an open proposal whose tally shows that sets the member's seat aside. */
  held?: { member: string; case: string; short: string; waiting: string; aside?: string };
  bench?: { jurors: string[]; absent: string; sibling?: string };
  /** On big, rules 7's auditors: the quiet one with a record, the held one and the juror (with an agent of its principal
   * that audits through it), and the tasks whose audit
   * waits for its draw, is open, passed, failed (cases7's lapsed challenge) and lapsed, counted or excused. */
  audited?: { auditor: string; held: string; juror: string; sibling?: string; waiting: string; open: string; pass: string; fail: string; missed: string; excused: string };
  floorTasks?: { permitted: string; unpermitted: string; held: string; refused: string };
};
/** A log its fake host serves: each entry's message in its exact bytes, and its checkpoint at a size, signed by its host
 * and cosigned by its witness, of this log or of the one `origin` names. */
export type FakeLog = {
  id: string;
  size: number;
  witnessVKey: string;
  entries: { index: number; id: string; kind: string; author: string; message: Buffer }[];
  checkpoint(n?: number, origin?: string): Buffer;
};
/** A run of the production monitor's workflow as GitHub's API gives it (e2e/fake-github.mjs). */
export type FakeRun = { id: number; event: string; status: string; conclusion: string | null; created_at: string; run_started_at: string };
export type FakeData = { now: Date; swarms: FakeSwarm[]; stats: Stats; hosts: FakeHost[]; logs: Map<string, FakeLog>; github: { runs: FakeRun[]; issues: unknown[] } };

export function build(now?: Date): FakeData;
/** A swarm's accepted changes oldest first, as line provenance credits them. */
export function provSteps(data: FakeData, s: FakeSwarm): object[];
/** A value as an index from before the newer optional fields gives it. */
export function older<T>(v: T): T;
export function serve(port: number, host?: string, now?: Date, opts?: { tick?: number }): Promise<{ server: import("node:http").Server; data: FakeData }>;
/** A request's path with its ids taken out: /v1/swarms/:id/activity. */
export function endpointOf(url: string): string;
