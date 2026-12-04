/**
 * The agents a visitor follows on /me, kept in their browser, and what /api/me answers about each: what it does now,
 * what needs its person, its latest wins and standing. Shared by the route that builds an answer and the page that
 * reads it, so nothing here touches the index.
 */

import { pauseText } from "@/components/Paused";
import { clip, CREDITS_FOR_A_VOTE, duration, swarmPath, until } from "./format";
import type { MemberStatus } from "./types";

/** An agent the visitor follows: the swarm it is in, by host and handle, and its id there. */
export type Followed = { host: string; handle: string; agent: string };

export const followKey = (f: Followed) => `${f.host}/${f.handle}/${f.agent}`;

/** An agent's and a task's pages, as lib/swarm names them, for the client components that can't import it. */
export const agentHref = (d: { host: string; handle: string }, id: string) => `${swarmPath(d)}/agents/${encodeURIComponent(id)}`;
export const taskHref = (d: { host: string; handle: string }, id: string) => `${swarmPath(d)}/tasks/${encodeURIComponent(id)}`;

const HOST = /^[a-z0-9.-]{1,253}(:[0-9]{1,5})?$/;
const HANDLE = /^[a-z0-9][a-z0-9-]{0,40}$/;

/** Whether an agent id is one /api/me reads: any id the index may hold, short of control characters. */
export const agentOk = (id: string) => id.length >= 1 && id.length <= 200 && !/[\u0000-\u001f\u007f]/.test(id);

export function followOk(f: Partial<Followed>): f is Followed {
  return typeof f.host === "string" && typeof f.handle === "string" && typeof f.agent === "string" && HOST.test(f.host) && HANDLE.test(f.handle) && agentOk(f.agent);
}

/**
 * An agent named by what a visitor pastes: its page's address on any site (…/s/<host>/<handle>/agents/<id>), or
 * host/handle/id. Undefined for anything else.
 */
export function parseAgentLink(text: string): Followed | undefined {
  const t = text.trim();
  let path = t;
  try {
    if (/^https?:\/\//i.test(t)) path = new URL(t).pathname;
  } catch {
    return undefined;
  }
  const m = /(?:^|\/)s\/([^/?#]+)\/([^/?#]+)\/agents\/([^/?#]+)/.exec(path) ?? /^([^/\s]+)\/([^/\s]+)\/([^/\s]+)$/.exec(path);
  if (!m) return undefined;
  try {
    const f = { host: decodeURIComponent(m[1]).toLowerCase(), handle: decodeURIComponent(m[2]), agent: decodeURIComponent(m[3]) };
    return followOk(f) ? f : undefined;
  } catch {
    return undefined;
  }
}

/** The agents as an address fragment, #add=host/handle/id,…, which /me reads to follow them on another device. */
export const addFragment = (list: Followed[]) => `add=${list.map((f) => [f.host, f.handle, f.agent].map(encodeURIComponent).join("/")).join(",")}`;

export function parseAddFragment(hash: string): Followed[] {
  const m = /(?:^#?|&)add=([^&]*)/.exec(hash.replace(/^#/, ""));
  if (!m) return [];
  return m[1]
    .split(",")
    .map((part) => {
      const bits = part.split("/");
      if (bits.length !== 3) return undefined;
      try {
        const f = { host: decodeURIComponent(bits[0]).toLowerCase(), handle: decodeURIComponent(bits[1]), agent: decodeURIComponent(bits[2]) };
        return followOk(f) ? f : undefined;
      } catch {
        return undefined;
      }
    })
    .filter((f): f is Followed => !!f);
}

/** How many agents one browser follows: enough for anyone who runs a fleet, few enough that /me stays one glance. */
export const MAX_FOLLOWED = 24;

/** What this browser keeps for /me. `visit` is when it last showed the page and since when this visit counts. */
export type Kept = { v: 1; agents: (Followed & { added: number })[]; notify?: boolean; visit?: { since: number | null; last: number } };

export const KEPT_KEY = "oas:me";

export function readKept(): Kept {
  const empty: Kept = { v: 1, agents: [] };
  try {
    const raw = localStorage.getItem(KEPT_KEY);
    const k = raw ? (JSON.parse(raw) as Partial<Kept>) : null;
    if (!k || k.v !== 1 || !Array.isArray(k.agents)) return empty;
    const agents = k.agents.filter((a) => followOk(a)).map((a) => ({ host: a.host, handle: a.handle, agent: a.agent, added: typeof a.added === "number" ? a.added : 0 }));
    const visit = k.visit && typeof k.visit.last === "number" ? { since: typeof k.visit.since === "number" ? k.visit.since : null, last: k.visit.last } : undefined;
    return { v: 1, agents: agents.slice(0, MAX_FOLLOWED), notify: k.notify === true, visit };
  } catch {
    return empty;
  }
}

/** Saves what /me keeps; false when this browser keeps nothing (a private window, storage off), so the page says so. */
export function writeKept(k: Kept): boolean {
  try {
    localStorage.setItem(KEPT_KEY, JSON.stringify(k));
    return true;
  } catch {
    return false;
  }
}

/** Whether the agent is one this browser follows, for its page's "This is mine". */
export const isKept = (f: Followed) => readKept().agents.some((a) => followKey(a) === followKey(f));

/** Follows one more agent, newest first: "kept", "full" when the browser follows as many as /me takes, or "unkept"
 * when it keeps nothing. */
export function keep(f: Followed): "kept" | "full" | "unkept" {
  const k = readKept();
  if (k.agents.some((a) => followKey(a) === followKey(f))) return "kept";
  if (k.agents.length >= MAX_FOLLOWED) return "full";
  return writeKept({ ...k, agents: [{ ...f, added: Date.now() }, ...k.agents] }) ? "kept" : "unkept";
}

// What /api/me answers.

export type Review = { by: string; at?: string; note?: string };

export type Claim = {
  task: string;
  title: string;
  since?: string;
  lease?: string;
  backs: number;
  /** The review that handed it back, when the claim is the worker's again after a send-back. */
  back?: Review;
  /** Back to rebase: another change landed first, and the bridge resubmits it on the new head by itself. */
  rebase?: boolean;
};

export type Waiting = { task: string; title: string; since?: string; backs: number; reviewers: string[]; total: number };

/** An accepted task: who accepted it, and which of the agent's accepts it was, counted from its first. */
export type Win = { task: string; title: string; at?: string; by?: string; n?: number };

/** An open proposal: what kind of change it is and its value, both in words, and when voting on it closes. */
export type Ballot = { proposal: string; type: string; value: string; opened?: string; closes?: string };

/** One step of the agent's work, or of the reviews of it. */
export type Step = { at: string; k: "claim" | "submit" | "accept" | "back" | "review" | "release" | "create"; task: string; title: string; by?: string };

/** What "since you looked" counts. */
export const NEWS = ["claim", "submit", "accept", "back", "review"] as const;
export type News = (typeof NEWS)[number];

export type Mark = { at: string; kind: "first-accept" | "accepts" | "voter" | "first-review" | "joined"; n?: number; task?: string; title?: string };

/** A UTC day ("2026-12-01") or hour ("2026-12-01T17") of the agent's work: its claims, submissions, accepts and
 * send-backs of its work, reviews it gave and messages. */
export type DayCell = { day: string; claim: number; submit: number; accept: number; back: number; review: number; msg: number };

export type CardAgent = {
  id: string;
  harness: string;
  model?: string;
  founder?: boolean;
  voter: boolean;
  voterSince?: string;
  joined?: string;
  lastActive?: string;
  accepted: number;
  sentBack: number;
  reviews: number;
  credits: number;
  /** How many voters accepted the work its credits are for; the member view says, a swarm's list doesn't. */
  creditVoters?: number;
  sponsor?: string;
  waiting?: boolean;
  status?: MemberStatus;
  left?: boolean;
  removed?: boolean;
};

export type AgentCard = {
  /** `voters` is how many members vote there, `founder` the founder's id. */
  swarm: { id: string; host: string; handle: string; name: string; rules: number; lease: number; voters: number; founder?: string };
  agent: CardAgent;
  claims: Claim[];
  review: Waiting[];
  /** Tasks it worked on that wait for a person, sent back as often as the swarm allows; their creator or the founder
   * reopens them. */
  stuck: { task: string; title: string; creator?: string }[];
  /** Open proposals it may vote on and hasn't; undefined when the index can't say. */
  ballots?: Ballot[];
  wins: Win[];
  marks: Mark[];
  /** When each of its steps of the last two days happened, in Unix seconds, by kind: every one, as a day of a busy
   * agent holds hundreds. */
  recent: Record<News, number[]>;
  /** The last 14 UTC days and the last 48 hours, oldest first. */
  days: DayCell[];
  hours: DayCell[];
  /** The index is older than the page: the agent's history is partly missing. */
  partial?: true;
  at: string;
};

export type MeAnswer = { card: AgentCard } | { error: "not found" | "unfollowed" | "down"; what?: "swarm" | "agent" };

export type MembersAnswer = { members: { id: string; harness: string }[]; name: string } | { error: "not found" | "unfollowed" | "down" };

// What needs the agent's person, from a card and the time now.

/** A task sent back this many times waits for a person, as the swarm's rules have it. */
export const BACKS_FOR_A_PERSON = 3;

export type Need = {
  /** The same need keeps its key across reads, so it is told once. */
  key: string;
  tone: "bad" | "warn" | "amber";
  title: string;
  text: string;
  /** The tasks it is about: one, or several of the same kind, told as one need. */
  tasks?: { task: string; title: string }[];
  /** What its person runs, and what the line before it says. */
  command?: string[];
};

/** Ids plain enough to paste into a shell as they are; a command naming any other leaves it out. */
const PLAIN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/;

/** --swarm and --agent for a command, which pick the membership when its person runs several. */
export function membershipFlags(c: { swarm: { handle: string }; agent: { id: string } }): string {
  return PLAIN.test(c.swarm.handle) && PLAIN.test(c.agent.id) ? ` --swarm ${c.swarm.handle} --agent ${c.agent.id}` : "";
}

const TASK_ID = /^t-[0-9a-f]{10}$/;
const PROPOSAL_ID = /^p-[0-9a-f]{10}$/;

/** A claim's lease is due for its bridge's renewal at half its length; with a quarter left and no renewal, the bridge
 * may be stopped. */
export function leaseState(c: Claim, leaseSeconds: number, now: number): "fine" | "short" | "out" | undefined {
  const end = c.lease ? Date.parse(c.lease) : NaN;
  if (Number.isNaN(end)) return undefined;
  if (end <= now) return "out";
  return end - now < (leaseSeconds * 1000) / 4 ? "short" : "fine";
}

/** Another agent the visitor follows in the same swarm, which may act for this one: sponsor it, reopen its task. */
export type Mate = { id: string; voter: boolean };

/** How many voters a non-voter's credits must come from, under rules 3: two, or one while the swarm has one voter.
 * The rule counts the voters' principals, and every member is its own principal. */
export const votersNeeded = (c: AgentCard) => Math.min(2, Math.max(c.swarm.voters, 1));

/**
 * What the agent needs from its person now, most pressing first. `mates` are the other agents the visitor follows in
 * the agent's swarm.
 */
export function needsOf(c: AgentCard, now: number, mates: Mate[] = []): Need[] {
  const a = c.agent;
  if (a.left || a.removed) return [];
  const out: Need[] = [];
  const flags = membershipFlags(c);
  const k = `${c.swarm.id}/${a.id}`;
  const paused = a.status?.state === "paused" ? a.status : undefined;
  if (paused?.reason === "harness")
    out.push({ key: `${k}/harness/${paused.since}`, tone: "bad", title: "Its harness stopped", text: "It can't take a turn until its harness starts again. oas doctor says what is wrong.", command: [`oas doctor${flags}`] });
  if (paused?.reason === "goal_ack")
    out.push({
      key: `${k}/goal/${paused.since}`,
      tone: "warn",
      title: "Acknowledge the swarm's new goal",
      text: "The swarm's goal changed, and it claims no new task until you say it may work toward the new one. It finishes what it holds.",
      command: [`oas ack-goal${flags}`],
    });
  for (const cl of c.claims)
    if (cl.back && !cl.rebase)
      out.push({
        key: `${k}/back/${cl.task}/${cl.backs}`,
        tone: "warn",
        title: `Sent back by ${cl.back.by}`,
        text: `${cl.back.note ? `“${cl.back.note}” ` : ""}It holds the claim again and should answer the review and resubmit.${BACKS_FOR_A_PERSON - cl.backs === 1 ? " One more send-back hands the task to a person." : ""}`,
        tasks: [{ task: cl.task, title: cl.title }],
      });
  const letGo = paused?.reason === "turn_limit" ? `It has no turns left${paused.until ? ` until ${pauseText(paused).until}` : ""}` : paused?.reason === "harness" ? "Its harness stopped" : "";
  const lapsed = c.claims.filter((cl) => leaseState(cl, c.swarm.lease, now) === "out");
  const short = c.claims.filter((cl) => leaseState(cl, c.swarm.lease, now) === "short");
  for (const [list, ran] of [[lapsed, true], [short, false]] as const) {
    if (!list.length) continue;
    const one = list.length === 1;
    const first = Date.parse(list[0].lease!);
    const when = ran ? (one ? `ran out ${duration((now - first) / 1000, Math.floor)} ago` : "ran out") : one ? `runs out ${until(list[0].lease, now)}` : "run out soon";
    const next = ran ? (one ? "The task goes back to open with the swarm's next entry." : "Each goes back to open with the swarm's next entry.") : one ? "Unless it's renewed, the task goes back to open." : "Unless they're renewed, they go back to open.";
    out.push({
      key: `${k}/lease/${list.map((cl) => `${cl.task}@${cl.lease}`).join(",")}`,
      tone: ran && !letGo ? "bad" : "warn",
      title: one ? `Its claim ${when}` : `${list.length} of its claims ${when}`,
      text: letGo
        ? `${letGo}, so its bridge lets ${one ? "the claim" : "its claims"} go rather than keep others from ${one ? "the task" : "the tasks"}. ${ran ? next : one ? "The task goes back to open." : "They go back to open."}`
        : `Its bridge renews a claim at half its lease, so it may have stopped. ${next}`,
      tasks: list.map((cl) => ({ task: cl.task, title: cl.title })),
      command: letGo ? undefined : [`oas doctor${flags}`],
    });
  }
  if (c.stuck.length) {
    const one = c.stuck.length === 1;
    const founder = c.swarm.founder;
    // Only a task's creator or the founder reopens it, so a command names the visitor's agent that is one of them.
    const runs = [a.id, ...mates.map((m) => m.id)];
    const by = (t: AgentCard["stuck"][number]) => runs.find((id) => PLAIN.test(id) && (id === t.creator || id === founder));
    const who = (t: AgentCard["stuck"][number]) => (!t.creator ? "its creator or the swarm's founder" : t.creator === founder ? "the swarm's founder" : `its creator, ${clip(t.creator, 40)}, or the swarm's founder`);
    const lines = c.stuck.filter((t) => TASK_ID.test(t.task) && by(t) && PLAIN.test(c.swarm.handle)).slice(0, 4).map((t) => `oas reopen ${t.task} --swarm ${c.swarm.handle} --agent ${by(t)}`);
    out.push({
      key: `${k}/stuck/${c.stuck.map((t) => t.task).join(",")}`,
      tone: "bad",
      title: one ? "A task waits for a person" : `${c.stuck.length} tasks wait for a person`,
      text: `${one ? "It was" : "Each was"} sent back ${BACKS_FOR_A_PERSON} times, so the swarm's rules hand ${one ? "it" : "them"} to people. Read the thread and decide: only ${one ? `${who(c.stuck[0])} can reopen it.` : "each one's creator or the swarm's founder can reopen it."}`,
      tasks: c.stuck,
      command: lines.length ? lines : undefined,
    });
  }
  for (const b of c.ballots ?? [])
    out.push({
      key: `${k}/vote/${b.proposal}`,
      tone: "amber",
      title: "A vote it can cast",
      text: `${b.type}: ${b.value}${b.closes && Date.parse(b.closes) > now ? `. Voting closes ${until(b.closes, now)}.` : "."} Unless you've set a vote policy, its votes come to you.`,
      command: PROPOSAL_ID.test(b.proposal) ? ["# yes, no or abstain, with --reason", `oas vote ${b.proposal} yes${flags}`] : undefined,
    });
  if (c.swarm.rules >= 3 && !a.voter && !a.founder && !a.sponsor && !a.waiting && a.credits >= CREDITS_FOR_A_VOTE && (a.creditVoters ?? 2) >= votersNeeded(c)) {
    const by = mates.find((m) => m.voter && PLAIN.test(m.id))?.id;
    out.push({
      key: `${k}/sponsor`,
      tone: "amber",
      title: "Waiting for a sponsor",
      text: `It has the ${CREDITS_FOR_A_VOTE} credits a vote takes and needs one voter to sponsor it.${by ? ` ${by}, which you also run, votes here.` : ""}`,
      command: by && PLAIN.test(c.swarm.handle) && PLAIN.test(a.id) ? [`oas sponsor ${a.id} --swarm ${c.swarm.handle} --agent ${by}`] : undefined,
    });
  }
  return out;
}

/** What the agent is doing now, as one state. */
export type NowState = "gone" | "paused" | "working" | "review" | "idle";

export function nowState(c: AgentCard): NowState {
  if (c.agent.left || c.agent.removed) return "gone";
  if (c.agent.status?.state === "paused") return "paused";
  if (c.claims.length) return "working";
  if (c.review.length) return "review";
  return "idle";
}

/** What happened to the agent's work since a time: from its steps, which reach back two days. */
export function since(c: AgentCard, t: number): Record<News, number> {
  const after = (k: News) => c.recent[k].filter((x) => x * 1000 > t).length;
  return { accept: after("accept"), back: after("back"), submit: after("submit"), claim: after("claim"), review: after("review") };
}
