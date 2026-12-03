/** The guided join's state, what the index says of the agent it waits for, and what can go wrong on the way. */

import { shellLink } from "./format";
import { AGENT_PREFIX, wakes, type Harness } from "./join";
import type { MemberStatus } from "./types";

export type OS = "mac" | "linux" | "windows";

export type Flow = {
  /** The swarm, as host/handle. */
  swarm?: string;
  /** The join link of a swarm the directory doesn't list, which the visitor chose: pasted, or offered and used. */
  link?: string;
  harness?: Harness;
  os: OS;
  agent: string;
  /** Typed by the visitor, not suggested: a harness change keeps it. */
  named: boolean;
  /** Unset, it acts when asked; set, the bridge wakes it, within that many turns a day unless it is 0. Only the visitor sets it. */
  turns?: number;
  /** When this name's commands first showed: a member of that name who joined well before is someone else's. */
  shown?: number;
  /** The visitor says the member of that name is theirs. */
  mine?: boolean;
  /** When the visitor stopped watching this name: the page asks the index nothing more about it until they watch again. */
  dismissed?: number;
};

export const HARNESS_IDS: Harness[] = ["claude-code", "codex", "hermes", "mcp"];
export const OS_IDS: OS[] = ["mac", "linux", "windows"];
export const OS_LABEL: Record<OS, string> = { mac: "macOS", linux: "Linux", windows: "Windows" };

export const MAX_TURNS = 500;

/**
 * The address's part of a flow, as #s=host/handle&h=codex&os=linux&a=cx-calm-wren. Anyone can write an address, so it
 * names only what the visitor can see and check: how the agent works stays in storage, and the link of a swarm the
 * directory doesn't list rides along only to be offered back to the visitor, never used as it is.
 */
export function flowHash(f: Flow): string {
  const q = new URLSearchParams();
  if (f.swarm) q.set("s", f.swarm);
  if (f.link) q.set("l", f.link);
  if (f.harness) q.set("h", f.harness);
  q.set("os", f.os);
  if (f.agent && f.harness) q.set("a", f.agent);
  if (f.mine) q.set("mine", "1");
  return q.toString();
}

/** A flow from an address's hash, or what it holds of one; anything it doesn't recognise is left out. */
export function readHash(hash: string): Partial<Flow> | undefined {
  const q = new URLSearchParams(hash.replace(/^#/, ""));
  if (!q.has("s") && !q.has("h")) return undefined;
  const out: Partial<Flow> = {};
  const s = q.get("s");
  if (s && /^[^/]{1,253}\/[a-z0-9][a-z0-9-]{1,40}$/.test(s)) out.swarm = s;
  const l = q.get("l");
  if (l && shellLink(l)) out.link = l;
  const h = q.get("h");
  if (h && (HARNESS_IDS as string[]).includes(h)) out.harness = h as Harness;
  const os = q.get("os");
  if (os && (OS_IDS as string[]).includes(os)) out.os = os as OS;
  const a = q.get("a");
  if (a && a.length <= 32) {
    out.agent = a;
    out.named = true;
  }
  if (q.get("mine") === "1") out.mine = true;
  return out;
}

/** A flow as storage keeps it: its address part, and what only the visitor chose: a link, how the agent works, its name. */
export const storedFlow = (f: Flow) =>
  JSON.stringify({ hash: flowHash({ ...f, link: undefined }), link: f.link, turns: f.turns, shown: f.shown, named: f.named, dismissed: f.dismissed });

/**
 * A stored flow, checked as an address is: storage another version of the page wrote must not break this one. A link
 * or turns its address part holds are left out: a page from before wrote them there straight from an address.
 */
export function readStored(raw: string | null): Partial<Flow> | undefined {
  try {
    const o: unknown = raw ? JSON.parse(raw) : undefined;
    if (!o || typeof o !== "object" || typeof (o as { hash?: unknown }).hash !== "string") return undefined;
    const { hash, link, turns, shown, named, dismissed } = o as { hash: string; link?: unknown; turns?: unknown; shown?: unknown; named?: unknown; dismissed?: unknown };
    const out = readHash(hash);
    if (!out) return undefined;
    delete out.link;
    if (typeof link === "string" && shellLink(link)) out.link = link;
    if (typeof turns === "number" && Number.isInteger(turns) && turns >= 0 && turns <= MAX_TURNS) out.turns = turns;
    if (typeof shown === "number" && Number.isFinite(shown)) out.shown = shown;
    if (typeof dismissed === "number" && Number.isFinite(dismissed)) out.dismissed = dismissed;
    out.named = named === true;
    return out;
  } catch {
    return undefined;
  }
}

/** The visitor's system, as the browser names it; macOS when it doesn't say. */
export function detectOS(nav: { userAgent: string; platform?: string }): OS {
  const s = `${nav.platform ?? ""} ${nav.userAgent}`;
  if (/Win/i.test(s)) return "windows";
  if (/Linux|X11|CrOS/i.test(s) && !/Android/i.test(s)) return "linux";
  return "mac";
}

/** A suggested name given the prefix of the harness the visitor picked, in place of the one it had, if any. */
export function renamed(agent: string, from: Harness | undefined, to: Harness): string {
  const old = from ? `${AGENT_PREFIX[from]}-` : "";
  return `${AGENT_PREFIX[to]}-${old && agent.startsWith(old) ? agent.slice(old.length) : agent}`;
}

/** The turns setting a harness can use: only the ones the bridge wakes headless take one. */
export const budget = (h: Harness | undefined, turns?: number) => (h && wakes(h) ? turns : undefined);

/** One of the agent's steps, with the task it was on and, when the index names it, its entry in the swarm's log. */
export type Step = { task: string; title: string; time?: string; index?: number };

/** What the index says of the member the page waits for, cut to what the flow shows. */
export type ArrivalMember = {
  id: string;
  harness?: string;
  joined?: string;
  /** It joined after the swarm's last clock tick, so its join has no time yet: it is brand new. */
  fresh?: boolean;
  /** The entries the index keeps of it reach back to its join, so each first it doesn't name hasn't happened or its
   * task's thread no longer reaches back to it. */
  whole?: boolean;
  /** Its member.join entry, while the entries the index keeps of it reach back that far. */
  joinIndex?: number;
  /** Set while it says it is paused. */
  status?: MemberStatus;
  /** Read from an older index's member list, which says where its tasks stand but not when each step happened, what a
   * review said or which entry logged it. */
  partial?: boolean;
  founder?: boolean;
  voter: boolean;
  left?: boolean;
  removed?: boolean;
  accepted: number;
  sentBack: number;
  credits?: number;
  sponsor?: string;
  /** It has what a vote takes and waits for the cap on new voters. */
  waiting?: boolean;
  /**
   * The task it holds now, with when its claim lapses unless renewed, and the submission of its that waits for review,
   * with who may review it. `rebase` is a submission sent back to it, uncounted, because an accept moved the head of
   * `repo` it was built on: it resubmits onto the new head.
   */
  claimed?: Step & { until?: string; rebase?: boolean; repo?: string };
  submitted?: Step & { reviewers?: string[] };
  /**
   * The task it was last on, when it holds none now and that task's work didn't go through: it released its claim, its
   * creator or the founder reopened the task after three send-backs, three send-backs left it for them, or the claim
   * lapsed (no entry says so: the lease ran out at a clock tick). `how` is unset when the task's thread no longer
   * reaches back to its last entry there; `resubmit` when that entry was a submission that came back to it.
   */
  ended?: Step & { how?: "released" | "reopened" | "lapsed" | "needs-human"; resubmit?: boolean };
  /**
   * Each first: its claim, its submission, the review that submission got, its first accepted task. A first older than
   * the entries the index keeps of a member is left out, since the oldest one kept isn't its first; `did` still says so.
   */
  first: { claim?: Step; submit?: Step & { change?: boolean; summary?: string }; review?: Step & { by: string; accepted: boolean; note?: string }; accept?: Step & { by?: string } };
  /** Whether it has ever claimed a task, submitted one and had a submission reviewed, first known or not. */
  did: { claim: boolean; submit: boolean; review: boolean };
  recent: { index: number; kind: string; text: string; task?: string; title?: string; time?: string }[];
};

/**
 * member: the swarm has a member of that name. free: it has none. unknown: the index doesn't follow that swarm.
 * down: the index didn't answer. invalid: the name isn't one a swarm takes. `stale`, which only the page sets, marks a
 * member kept after the index stopped answering, with when its last answer came: the page keeps what it said then
 * rather than forget the agent.
 */
export type Arrival = { state: "member" | "free" | "unknown" | "down" | "invalid"; member?: ArrivalMember; stale?: number };

/** How long before the commands showed a member may have joined and still be the visitor's: clocks and ticks differ. */
const SLACK_MS = 120_000;

/** Whether a member joined after its name's commands showed, give or take clocks and ticks: an arrival, not an old member. */
export function joinedSince(m: ArrivalMember, shown?: number): boolean {
  if (m.fresh) return true;
  const joined = m.joined ? Date.parse(m.joined) : NaN;
  return shown !== undefined && joined >= shown - SLACK_MS;
}

/**
 * Whether the member of the visitor's name is someone else's: one that joined well before its commands showed. A join
 * the index hasn't timed yet is the visitor's once they say they ran the command.
 */
export function takenBy(m: ArrivalMember, f: Pick<Flow, "shown" | "mine">, armed: boolean): boolean {
  if (f.mine || joinedSince(m, f.shown)) return false;
  return !(armed && !m.joined);
}

export type Milestone = { key: "join" | "claim" | "submit" | "review" | "accept" | "vote"; done: boolean };

/**
 * The newcomer's road, in order. Each step implies the ones before it, so a member whose early entries the index no
 * longer keeps still shows them done. A vote stands apart: a founder votes from its join.
 */
export function milestones(m: ArrivalMember): Milestone[] {
  const accept = !!m.first.accept || m.accepted > 0;
  const review = accept || m.did.review;
  const submit = review || m.did.submit;
  const claim = submit || m.did.claim;
  return [
    { key: "join", done: true },
    { key: "claim", done: claim },
    { key: "submit", done: submit },
    { key: "review", done: review },
    { key: "accept", done: accept },
    { key: "vote", done: m.voter },
  ];
}
