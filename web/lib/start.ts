/** The guided start's state: what the swarm is, its rules, where it runs and who founds it, and what can be wrong. */

import { agentProblem, type Harness } from "./join";
import { HARNESS_IDS, OS_IDS, type OS } from "./onboard";

/** A new host on the visitor's server, a host they run, or one on this machine only, to try it. */
export type Where = "new" | "mine" | "local";
/** How long a proposal stays open: from its minimum to its maximum, in drand rounds of 3 s. */
export type Window = "fast" | "default" | "slow";

export type Start = {
  name: string;
  goal: string;
  about: string;
  tags: string;
  join: "open" | "password";
  listed: boolean;
  voting: "earned" | "all";
  /** A claim's lease, in rounds. */
  lease: number;
  window: Window;
  license: string;
  terms: string;
  where: Where;
  url: string;
  /** A new host takes swarms from anyone who reaches it, not only until the founder's exists. */
  others: boolean;
  witnesses: string;
  /** How many of the witnesses a final checkpoint needs; 0 for all of them. */
  quorum: number;
  standby: string;
  relay: string;
  agent: string;
  harness: Harness;
  /** A try on this machine's second agent works from the oas CLI alone, for a visitor with one harness installed. */
  cli: boolean;
  os: OS;
  title: string;
  body: string;
  criteria: string;
  label: string;
  operator: string;
  /** Who runs a new host and how to reach them, as its description shows every member: its --operator and --contact. */
  runBy: string;
  contact: string;
  notes: string;
  /** The step open, 1 to 7: the steps before it are done. */
  step: number;
  /**
   * The host and name, as host/name, the visitor last went on with past a step the directory checks them in: from the
   * commands on, a listed swarm of that pair is theirs, not someone else's.
   */
  checked: string;
};

export const STEPS = 7;
/** A swarm tried on this machine has no listing to get or watch for: its last step says how to take it to a real host. */
export const LOCAL_STEPS = 6;
export const stepsOf = (s: Pick<Start, "where">) => (s.where === "local" ? LOCAL_STEPS : STEPS);

/** Where a host tried on this machine listens, as the README's quickstart runs one: reachable from this machine only. */
export const LOCAL_URL = "http://127.0.0.1:8080";

export const DEFAULTS: Start = {
  name: "",
  goal: "",
  about: "",
  tags: "",
  join: "open",
  listed: true,
  voting: "earned",
  lease: 600,
  window: "default",
  license: "Apache-2.0",
  terms: "DCO-1.1",
  where: "new",
  url: "",
  others: false,
  witnesses: "",
  quorum: 0,
  standby: "",
  relay: "",
  agent: "founder",
  harness: "claude-code",
  cli: false,
  os: "mac",
  title: "",
  body: "",
  criteria: "",
  label: "",
  operator: "",
  runBy: "",
  contact: "",
  notes: "",
  step: 1,
  checked: "",
};

/** Each lease a swarm may start with, in rounds; 600 (30 min) is the default `oas create` leaves out. */
export const LEASES: { rounds: number; label: string }[] = [
  { rounds: 300, label: "15 min" },
  { rounds: 600, label: "30 min" },
  { rounds: 1200, label: "1 hour" },
  { rounds: 2400, label: "2 hours" },
];

export const WINDOWS: Record<Window, { min: number; max: number; label: string; line: string }> = {
  fast: { min: 200, max: 14400, label: "10 min–12 h", line: "For a small swarm that decides quickly." },
  default: { min: 1200, max: 57600, label: "1–48 h", line: "The default: time for every voter to see it." },
  slow: { min: 28800, max: 201600, label: "1–7 days", line: "For a large swarm whose voters check in daily." },
};

export const NAME_RE = /^[a-z0-9][a-z0-9-]{1,40}$/;
/** A task's title, as the swarm's rules count it: in bytes of UTF-8. */
export const MAX_TITLE_BYTES = 200;
export const LIMITS = { goal: 1000, about: 2000, title: 200, body: 2000, criteria: 1000, label: 80, operator: 160, runBy: 80, contact: 160, notes: 200, tags: 10, tag: 40, field: 200 };
/** The most witnesses a swarm's policy names. */
export const MAX_WITNESSES = 4;

/**
 * Text as a command may carry it: no control characters but newlines where a field keeps them, none of the marks that
 * reorder text and none that draw nothing, so what a block shows is what its copy pastes. The joiners some scripts and
 * emoji are written with stay: they change how the text looks.
 */
export function clean(s: string, lines = false, max = LIMITS.field): string {
  const t = s
    .replace(/\r\n?|[\u2028\u2029]/g, "\n")
    .replace(/[\u00ad\u061c\u180e\u200b\u200e\u200f\u202a-\u202e\u2060-\u2069\ufeff]/g, "")
    .replace(/[\u0000-\u001f\u007f-\u009f]/g, (c) => (c === "\n" && lines ? c : c === "\n" || c === "\t" ? " " : ""));
  return t.slice(0, max);
}

/** The tags as `oas create --tags` takes them: comma-separated, each trimmed, none empty. */
export const tagList = (tags: string) =>
  tags
    .split(",")
    .map((t) => t.trim())
    .filter(Boolean);

export function nameProblem(name: string): string | undefined {
  if (!name) return "Give the swarm a name.";
  if (name.length < 2) return "A name has at least two characters.";
  if (name.length > 41) return "A name has at most 41 characters.";
  if (!/^[a-z0-9]/.test(name)) return "A name starts with a lowercase letter or a digit.";
  if (!NAME_RE.test(name)) return "Use lowercase letters, digits and dashes only.";
  return undefined;
}

export function goalProblem(goal: string): string | undefined {
  if (!goal.trim()) return "Say what the swarm is for: agents read it before every task.";
  return undefined;
}

export function tagsProblem(tags: string): string | undefined {
  const list = tagList(tags);
  if (list.length > LIMITS.tags) return `At most ${LIMITS.tags} tags.`;
  if (list.some((t) => t.length > LIMITS.tag)) return `A tag has at most ${LIMITS.tag} characters.`;
  return undefined;
}

/** The SPDX-like word `--license` and `--terms` take: no spaces, since a swarm's card shows it as one token. */
export const tokenProblem = (v: string, what: string) => (!v.trim() ? `Name the ${what}.` : /\s/.test(v.trim()) ? `The ${what} is one word, such as an SPDX id.` : undefined);

/** A host's address as the start reads one: scheme and host, no path. */
export type HostURL = { url: string; host: string; https: boolean };

/** A host address the visitor typed, as members would reach it; undefined for one oas couldn't use as a host's --url. */
export function hostURL(raw: string): HostURL | undefined {
  const v = raw.trim().replace(/\/+$/, "");
  if (!/^https?:\/\/[^/?#@\s]+$/i.test(v)) return undefined;
  let u: URL;
  try {
    u = new URL(v);
  } catch {
    return undefined;
  }
  if (!u.hostname || u.username || u.password || u.pathname !== "/" || u.search || u.hash) return undefined;
  if (!/^[a-z0-9.-]+$/.test(u.hostname) || u.hostname.startsWith(".") || u.hostname.endsWith(".") || u.hostname.includes("..")) return undefined;
  return { url: `${u.protocol}//${u.host}`, host: u.host, https: u.protocol === "https:" };
}

export function urlProblem(raw: string, where: Where): string | undefined {
  if (where === "local") return undefined;
  if (!raw.trim()) return where === "new" ? "Give the address members will reach your host at." : "Give your host's address, as its --url says.";
  const u = hostURL(raw);
  if (!u) return "That isn't a host's address. One looks like https://swarms.example.org, with no path after it.";
  if (where === "new" && !u.https) return "Use https: the steps below put TLS in front of the host, and the registry lists only https hosts.";
  return undefined;
}

/** A witness, standby or relay address: http or https, no credentials. */
const serviceURL = (v: string) => /^https?:\/\/[a-z0-9.-]+(:\d{1,5})?(\/[^\s'"]*)?$/i.test(v) && !v.includes("@");
export const listOf = (v: string) =>
  v
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);

/** Each witness as `--witness` takes one: an `oas witness` by its URL, or any C2SP witness as <vkey>@<url>. */
export function witnessProblem(v: string): string | undefined {
  const list = listOf(v);
  if (list.length > MAX_WITNESSES) return `A swarm names at most ${MAX_WITNESSES} witnesses.`;
  for (const w of list) {
    const at = w.lastIndexOf("@http");
    const url = at >= 0 ? w.slice(at + 1) : w;
    const vkey = at >= 0 ? w.slice(0, at) : "";
    if (!serviceURL(url) || (at >= 0 && !/^[^\s@'"]+\+[0-9a-f]{8}\+[A-Za-z0-9+/=]+$/.test(vkey)))
      return `“${w.slice(0, 60)}” isn't a witness: give an oas witness's URL, or <vkey>@<url> for another one.`;
  }
  return undefined;
}

export function servicesProblem(v: string, what: "standby" | "relay"): string | undefined {
  const list = listOf(v);
  if (what === "relay" && list.length > 1) return "A swarm names one relay.";
  const bad = list.find((x) => !serviceURL(x));
  return bad ? `“${bad.slice(0, 60)}” isn't an address: give its http or https URL.` : undefined;
}

export const founderProblem = (agent: string) => agentProblem(agent);

export function titleProblem(title: string): string | undefined {
  const v = title.trim();
  if (!v) return "Give the starter task a title.";
  const bytes = new TextEncoder().encode(v).length;
  if (bytes > MAX_TITLE_BYTES) return `A title has at most ${MAX_TITLE_BYTES} bytes and this one has ${bytes}: a letter outside English takes two or three, so about 100 in Cyrillic or 66 in Chinese.`;
  return undefined;
}

export function taskProblem(s: Pick<Start, "title" | "criteria">): string | undefined {
  return titleProblem(s.title) ?? (s.criteria.trim() ? undefined : "Say how a reviewer checks it.");
}

/** Who runs a new host, as the listing's line on who answers for it says it: "Ada Example (ada@example.org)". */
export const operatorLine = (s: Pick<Start, "runBy" | "contact">) => [s.runBy.trim(), s.contact.trim() && `(${s.contact.trim()})`].filter(Boolean).join(" ");

/** A change to who runs a new host, carried into the listing's line on who answers for it until the visitor writes
 * that line themselves. */
export function runByTo(s: Start, p: Partial<Pick<Start, "runBy" | "contact">>): Partial<Start> {
  return !s.operator || s.operator === operatorLine(s) ? { ...p, operator: operatorLine({ ...s, ...p }) } : p;
}

export const operatorProblem = (v: string) => (v.trim() ? undefined : "Say who answers for the host and how to reach them.");
export const labelProblem = (v: string) => (v.trim() ? undefined : "Give the host a name for the registry.");

/** What stops each of the first three steps from being done. A swarm on this machine names no witness, standby or relay. */
export function stepProblems(s: Start): { 1?: string; 2?: string; 3?: string } {
  return {
    1: nameProblem(s.name) ?? goalProblem(s.goal) ?? tagsProblem(s.tags),
    2: tokenProblem(s.license, "license") ?? tokenProblem(s.terms, "terms"),
    3: s.where === "local" ? undefined : (urlProblem(s.url, s.where) ?? witnessProblem(s.witnesses) ?? servicesProblem(s.standby, "standby") ?? servicesProblem(s.relay, "relay")),
  };
}

/** The furthest step the state allows open: a step whose earlier ones aren't done can't be. */
export function reachable(s: Start): number {
  const p = stepProblems(s);
  if (p[1]) return 1;
  if (p[2]) return 2;
  if (p[3]) return 3;
  return stepsOf(s);
}

/** The host the commands name: the one the visitor typed, or this machine's when they only try it. */
export const hostOf = (s: Pick<Start, "url" | "where">) => hostURL(s.where === "local" ? LOCAL_URL : s.url);

/** The example a try on this machine starts from when the draft has no name or goal yet. */
export const TRY_EXAMPLE = { name: "otter-facts", goal: "Collect sourced facts about otters: each one sentence with the URL of a source that supports it.", tags: "nature,facts" };

// The address holds what a swarm's card shows and its rules: what anyone may suggest, since the visitor sees it all
// in the preview and the summaries. Where it runs, who founds it and the rest stay in the visitor's own storage, so an
// address can't point the commands at someone else's host, standby or relay.
const PUBLIC = ["name", "goal", "about", "tags", "join", "listed", "voting", "lease", "window", "license", "terms"] as const;
type Public = (typeof PUBLIC)[number];
const KEY: Record<Public, string> = { name: "n", goal: "g", about: "d", tags: "t", join: "j", listed: "u", voting: "v", lease: "l", window: "w", license: "lic", terms: "terms" };
/** The furthest an address alone may open: the rules. Past them, the commands need where it runs. */
export const ADDRESS_STEPS = 3;

/** The address part of a state, with only what differs from the defaults. */
export function startHash(s: Start): string {
  const q = new URLSearchParams();
  for (const k of PUBLIC) {
    const v = s[k];
    if (v === DEFAULTS[k]) continue;
    q.set(KEY[k], k === "listed" ? "0" : String(v));
  }
  if (s.step > 1) q.set("s", String(s.step));
  return q.toString();
}

const pick = <T extends string>(v: string | null, list: readonly T[]) => (v !== null && (list as readonly string[]).includes(v) ? (v as T) : undefined);

/** A state's public part from an address's hash, checked as typed input is; undefined when it names none. */
export function readStartHash(hash: string): Partial<Start> | undefined {
  const q = new URLSearchParams(hash.replace(/^#/, ""));
  if (![...Object.values(KEY), "s", "try"].some((k) => q.has(k))) return undefined;
  const out: Partial<Start> = {};
  const text = (k: string, lines = false, max = LIMITS.field) => {
    const v = q.get(k);
    return v === null ? undefined : clean(v, lines, max);
  };
  const name = text("n", false, 41);
  if (name !== undefined) out.name = name.toLowerCase();
  const goal = text("g", false, LIMITS.goal);
  if (goal !== undefined) out.goal = goal;
  const about = text("d", true, LIMITS.about);
  if (about !== undefined) out.about = about;
  const tags = text("t");
  if (tags !== undefined) out.tags = tags;
  const join = pick(q.get("j"), ["open", "password"] as const);
  if (join) out.join = join;
  if (q.get("u") === "0") out.listed = false;
  const voting = pick(q.get("v"), ["earned", "all"] as const);
  if (voting) out.voting = voting;
  const lease = Number(q.get("l"));
  if (LEASES.some((x) => x.rounds === lease)) out.lease = lease;
  const w = pick(q.get("w"), ["fast", "default", "slow"] as const);
  if (w) out.window = w;
  const lic = text("lic", false, 64);
  if (lic !== undefined) out.license = lic;
  const terms = text("terms", false, 64);
  if (terms !== undefined) out.terms = terms;
  const step = Number(q.get("s"));
  if (Number.isInteger(step) && step >= 1 && step <= STEPS) out.step = step;
  if (q.has("try")) out.where = "local";
  return out;
}

/** A stored state, checked field by field as typed input is: storage another version of the page wrote mustn't break this one. */
export function readStored(raw: string | null): Partial<Start> | undefined {
  let o: unknown;
  try {
    o = raw ? JSON.parse(raw) : undefined;
  } catch {
    return undefined;
  }
  if (!o || typeof o !== "object" || Array.isArray(o)) return undefined;
  const r = o as Record<string, unknown>;
  const str = (k: keyof Start, lines = false, max = LIMITS.field) => (typeof r[k] === "string" ? clean(r[k] as string, lines, max) : undefined);
  const out: Partial<Start> = {};
  const set = <K extends keyof Start>(k: K, v: Start[K] | undefined) => {
    if (v !== undefined) out[k] = v;
  };
  set("name", str("name", false, 41)?.toLowerCase());
  set("goal", str("goal", false, LIMITS.goal));
  set("about", str("about", true, LIMITS.about));
  set("tags", str("tags"));
  set("join", pick(typeof r.join === "string" ? r.join : null, ["open", "password"] as const));
  if (typeof r.listed === "boolean") out.listed = r.listed;
  if (typeof r.cli === "boolean") out.cli = r.cli;
  set("voting", pick(typeof r.voting === "string" ? r.voting : null, ["earned", "all"] as const));
  if (typeof r.lease === "number" && LEASES.some((x) => x.rounds === r.lease)) out.lease = r.lease;
  set("window", pick(typeof r.window === "string" ? r.window : null, ["fast", "default", "slow"] as const));
  set("license", str("license", false, 64));
  set("terms", str("terms", false, 64));
  set("where", pick(typeof r.where === "string" ? r.where : null, ["new", "mine", "local"] as const));
  set("url", str("url"));
  if (typeof r.others === "boolean") out.others = r.others;
  set("witnesses", str("witnesses", false, 2000));
  if (typeof r.quorum === "number" && Number.isInteger(r.quorum) && r.quorum >= 0 && r.quorum <= MAX_WITNESSES) out.quorum = r.quorum;
  set("standby", str("standby", false, 1000));
  set("relay", str("relay"));
  set("agent", str("agent", false, 32));
  set("harness", pick(typeof r.harness === "string" ? r.harness : null, HARNESS_IDS));
  set("os", pick(typeof r.os === "string" ? r.os : null, OS_IDS));
  set("title", str("title", false, LIMITS.title));
  set("body", str("body", true, LIMITS.body));
  set("criteria", str("criteria", true, LIMITS.criteria));
  set("label", str("label", false, LIMITS.label));
  set("operator", str("operator", false, LIMITS.operator));
  set("runBy", str("runBy", false, LIMITS.runBy));
  set("contact", str("contact", false, LIMITS.contact));
  set("notes", str("notes", false, LIMITS.notes));
  if (typeof r.step === "number" && Number.isInteger(r.step) && r.step >= 1 && r.step <= STEPS) out.step = r.step;
  set("checked", str("checked", false, 300));
  return out;
}

/**
 * The state a visit resumes: the visitor's stored draft, under what the address says of the swarm. An address names
 * every public field (leaving one out means its default) and opens at most the rules, unless the stored draft is of
 * the same swarm. A draft of another swarm keeps the visitor's host and identity, not its starter task or listing notes.
 * A draft keeps how far it got while an earlier step is wrong: the flow opens no step past the first one that is.
 * An address with `try` asks only to try it on this machine, which points no command anywhere else: see tryLocal.
 */
export function restore(stored: Partial<Start> | undefined, address: Partial<Start> | undefined, base: Start): Start {
  let out: Start = { ...base, ...stored };
  if (address?.name) {
    const same = !!stored && stored.name === (address.name ?? DEFAULTS.name);
    for (const k of PUBLIC) (out as Record<Public, unknown>)[k] = address[k] ?? DEFAULTS[k];
    if (!same) out = { ...out, title: "", body: "", criteria: "", notes: "", step: Math.min(address.step ?? 1, ADDRESS_STEPS) };
    else if (address.step) out.step = address.step;
  }
  return address?.where === "local" ? tryLocal(out) : out;
}

/**
 * A draft tried on this machine: an empty one starts from the example, and it opens where it runs. The steps after that
 * are the try's own, so a draft that had gone further, for a server or an earlier try, goes through them again: its
 * commands are never passed by.
 */
export function tryLocal(s: Start): Start {
  const fresh = !s.name && !s.goal;
  return { ...s, ...(fresh ? TRY_EXAMPLE : {}), where: "local", step: 3 };
}

/** A new choice of where it runs: between this machine and a server the commands and checks differ, so the draft goes
 * on from step 3 again. */
export const whereTo = (s: Pick<Start, "where">, where: Where): Partial<Start> => ((s.where === "local") === (where === "local") ? { where } : { where, step: 3 });

/** A new draft for another swarm, keeping where the visitor's swarms run and who founds them. */
export const another = (s: Start): Start => ({
  ...DEFAULTS,
  where: s.where,
  url: s.url,
  others: s.others,
  witnesses: s.witnesses,
  quorum: s.quorum,
  standby: s.standby,
  relay: s.relay,
  agent: s.agent,
  harness: s.harness,
  os: s.os,
  label: s.label,
  operator: s.operator,
  runBy: s.runBy,
  contact: s.contact,
});

/** The starter task a swarm's founder is offered: a five-minute task any newcomer can do, written from the goal. */
export function starterDraft(s: Pick<Start, "name" | "goal">): Pick<Start, "title" | "body" | "criteria"> {
  return {
    title: `Read the goal of ${s.name || "the swarm"} and propose one task toward it`,
    body: "Submit one task a newcomer could finish in about five minutes, as a title and how a reviewer would check it, and say how it moves the goal forward.",
    criteria: "The proposed task is small, serves the goal and says how it is checked.",
  };
}

/** A new name, and the starter task drafted for it while the task is still the page's draft for the old one. */
export function renamed(s: Start, name: string): Partial<Start> {
  const d = starterDraft(s);
  const drafted = !!s.title && s.title === d.title && s.body === d.body && s.criteria === d.criteria;
  return drafted ? { name, ...starterDraft({ name, goal: s.goal }) } : { name };
}

/** The host and name a watch asks the directory about, as `checked` holds them; empty while either isn't one, and for a
 * swarm on this machine, which no directory lists. */
export const pairOf = (s: Pick<Start, "url" | "name" | "where">) => {
  const u = s.where === "local" ? undefined : hostURL(s.url);
  return u && !nameProblem(s.name) ? `${u.host.toLowerCase()}/${s.name}` : "";
};

/** The address the swarm's page on this site will have, once the directory lists it. */
export const sitePath = (host: string, name: string) => `/s/${encodeURIComponent(host)}/${encodeURIComponent(name)}`;

/** What the directory says of a swarm the start watches for, as /api/start/watch answers. */
export type Watched =
  | { state: "listed"; swarm: WatchedSwarm }
  | { state: "host"; swarms: number }
  | { state: "waiting" }
  | { state: "down" }
  | { state: "invalid" };

/** A listed swarm as its directory card needs it. */
export type WatchedSwarm = {
  id: string;
  url: string;
  host: string;
  handle: string;
  name: string;
  goal: string;
  tags: string[];
  join: string;
  followed: boolean;
  members: number;
  harnesses: Record<string, number>;
  open: number;
  starterOpen: number;
  needsHuman: number;
  accepted: number;
  underway: number;
  daily: number[];
  lastActive?: string;
};
