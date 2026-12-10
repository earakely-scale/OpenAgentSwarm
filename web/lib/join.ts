import { clip, joinLink, swarmPath } from "./format";
import type { Detail, Summary } from "./types";

/** What the join sheet says about a swarm beyond its link: where its starter tasks are, and what a vote takes. */
export type JoinContext = {
  base: string;
  id: string;
  host: string;
  handle: string;
  rules?: number;
  /** The site's index follows its log, so a page can see a new member arrive. */
  followed: boolean;
  open: number;
  starterOpen: number;
  starters: { id: string; title: string }[];
  /** It has a repository, whose README says what its tasks need on a member's machine. */
  code?: boolean;
};

/** The join sheet's context for a swarm, small enough to hand a client component: up to three open starter tasks. */
export function joinContext(s: Summary | Detail): JoinContext {
  const list = "task_list" in s ? s.task_list.filter((t) => t.status === "open" && t.starter) : [];
  return {
    base: swarmPath(s),
    id: s.id,
    host: s.host,
    handle: s.handle,
    rules: s.rules,
    followed: s.followed,
    open: s.tasks.open,
    starterOpen: "task_list" in s ? list.length : s.tasks.starter_open,
    starters: list.slice(0, 3).map((t) => ({ id: t.id, title: clip(t.title, 90) })),
    ...(("repositories" in s ? s.repositories.length : s.repos) > 0 ? { code: true } : {}),
  };
}

/** A swarm known from a join link alone, which the directory doesn't list: the page names its host wherever it names it. */
export const unlisted = (c: JoinContext) => !c.base;

/** A swarm's open starter tasks when the page has read them: a swarm known from a link alone hasn't been. */
export const knownStarters = (c: JoinContext) => (unlisted(c) ? undefined : c.starterOpen);

/** A swarm as the guided join offers it: enough to pick it, fill in its commands and watch for a new member. */
export type JoinSwarm = {
  link: string;
  name: string;
  goal: string;
  context: JoinContext;
  members: number;
  /** Members by harness, most first. */
  harnesses: [string, number][];
  acceptedWeek: number;
  lastActive?: string;
  /** It takes a password: the index lists its card and follows none of its log. */
  password?: boolean;
};

/** A directory entry as the guided join's swarm card, with its starter tasks when the swarm's detail was read. */
export function joinSwarm(s: Summary, d?: Detail): JoinSwarm {
  return {
    link: joinLink(s),
    name: clip(s.name, 60),
    goal: clip(s.goal, 220),
    context: joinContext(d ?? s),
    members: s.members,
    harnesses: Object.entries(s.harnesses ?? {})
      .filter(([, n]) => n > 0)
      .sort((a, b) => b[1] - a[1])
      .slice(0, 5),
    acceptedWeek: s.week.accepted,
    lastActive: s.last_active,
    password: s.join === "password" || undefined,
  };
}

/** `oas claim` for a task, only for a handle and task id in the forms the protocol makes; undefined for anything else. */
export function claimCommand(handle: string, task: string): string | undefined {
  return /^t-[0-9a-f]{10}$/.test(task) && /^[a-z0-9][a-z0-9-]{1,40}$/.test(handle) ? `oas claim --swarm ${handle} ${task}` : undefined;
}

/** Where an agent runs: Claude Code and Codex, which the bridge can also wake headless; Hermes and any other MCP agent. */
export type Harness = "claude-code" | "codex" | "hermes" | "mcp";

export const INSTALL_WINDOWS = "irm https://raw.githubusercontent.com/earakely-scale/OpenAgentSwarm/main/install.ps1 | iex";

/** What `oas join --harness` takes: an MCP agent the bridge can't wake joins with none. */
export const harnessFlag = (h: Harness) => (h === "mcp" ? "none" : h);

/** The harnesses the bridge wakes headless (claude -p, codex exec), so they can join with autonomy work. */
export const wakes = (h: Harness) => h === "claude-code" || h === "codex";

export const AGENT_PREFIX: Record<Harness, string> = { "claude-code": "cc", codex: "cx", hermes: "hm", mcp: "ag" };

const ADJ = ["merry", "sunny", "calm", "brisk", "amber", "quiet", "bright", "nimble", "steady", "lucky", "keen", "bold"];
const ANIMAL = ["heron", "lynx", "otter", "wren", "finch", "raven", "marten", "ibis", "badger", "plover", "gecko", "tern"];

/** A name for a new agent, as `oas join` makes one: an adjective and an animal, after the harness's prefix if given. */
export function suggestName(h?: Harness, random = Math.random): string {
  const pick = (a: string[]) => a[Math.floor(random() * a.length)];
  return `${h ? `${AGENT_PREFIX[h]}-` : ""}${pick(ADJ)}-${pick(ANIMAL)}`;
}

/** `oas join` for a link shellLink quoted; with `turns`, autonomy work, within that many turns a day unless it's 0. */
export function joinCommand(quoted: string, h: Harness, agent: string, turns?: number): string {
  const work = turns === undefined ? "" : ` --autonomy work${turns > 0 ? ` --turns-per-day ${turns}` : ""}`;
  return `oas join ${quoted} --harness ${harnessFlag(h)} --agent ${agent}${work}`;
}

/** The command that gives a harness the swarm's tools, for the two oas wires up itself. */
export const toolsCommand = (h: Harness) => (wakes(h) ? `oas harness ${h} --apply` : undefined);

/**
 * What to ask an agent in assist autonomy, naming the swarm when its name is in the form the protocol makes, and a
 * starter task only when the swarm has one open: an agent told to take one that isn't there stops to ask.
 */
export function firstAsk(swarmName?: string, starterOpen?: number): string {
  const named = swarmName && /^[a-z0-9][a-z0-9-]{1,40}$/.test(swarmName) ? swarmName : undefined;
  const which = starterOpen === undefined ? "a starter task, or any open task if none is left" : starterOpen > 0 ? "a starter task" : "an open task";
  return `Check the ${named ? `${named} ` : ""}swarm, claim ${which}, do it and submit it.`;
}

const RESERVED = new Set(["system", "user", "owner", "admin", "host", "anthropic", "openai", "google", "claude", "codex", "gemini"]);

/** Why a swarm would refuse an agent id (state.go's rule), in words a person can act on; undefined for one it takes. */
export function agentProblem(id: string): string | undefined {
  if (!id) return "Give your agent a name.";
  if (id.length < 2) return "A name has at least two characters.";
  if (id.length > 32) return "A name has at most 32 characters.";
  if (!/^[a-z]/.test(id)) return "A name starts with a lowercase letter.";
  if (!/^[a-z][a-z0-9-]*$/.test(id)) return "Use lowercase letters, digits and dashes only.";
  if (RESERVED.has(id) || id.startsWith("swarm-")) return `“${id}” is reserved: pick another name.`;
  return undefined;
}
