import { roundTime } from "./logPaths";
import { actionKind, EXT, goField, swarmMeta } from "./verify/message";
import type { RawEntry } from "./verify/page";

/** What a page shows of one log entry, read from its message. Every string in it is member-written but the kind's label. */
export type EntryView = {
  index: number;
  id: string;
  size: number;
  kind: string;
  author: string;
  key: string;
  n: number;
  prev?: string;
  to?: string[];
  thread?: string;
  /** When it happened: the time of the clock tick that follows it, as the index times entries; a tick's own round's. */
  time?: string;
  text?: string;
  task?: string;
  title?: string;
  proposal?: string;
  member?: string;
  decision?: string;
  choice?: string;
  summary?: string;
  repo?: string;
  round?: number;
  root?: string;
  /** A member's seen: the log size it says it had verified when it wrote this. */
  seen?: number;
  finalSize?: number;
  files?: number;
  /** A member.status's state: paused, or active again. */
  state?: string;
  /** The message doesn't decode as one. */
  broken?: boolean;
};

const TEXT_MAX = 600;

const isObj = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const own = (o: Record<string, unknown>, k: string) => (Object.hasOwn(o, k) ? o[k] : undefined);
const str = (v: unknown, n = 300) => (typeof v === "string" && v ? (v.length > n ? v.slice(0, n - 1) + "…" : v) : undefined);
const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : undefined);
const hex10 = (id: string) => id.replace(/^sha256:/, "").slice(0, 10);

/** Reads an entry's message for display, without checking it: the verifier does that. */
export function describeEntry(e: { index: number; id: string; message: Uint8Array | string }): EntryView {
  const raw = typeof e.message === "string" ? e.message : new TextDecoder().decode(e.message);
  const base: EntryView = { index: e.index, id: e.id, size: typeof e.message === "string" ? new TextEncoder().encode(raw).length : e.message.length, kind: "", author: "", key: "", n: 0 };
  let m: unknown;
  try {
    m = JSON.parse(raw);
  } catch {
    return { ...base, broken: true };
  }
  if (!isObj(m)) return { ...base, broken: true };
  const md = own(m, "metadata");
  // The author, chain, kind and every field of the action as the rules read them (encoding/json's matching, a name
  // exact or folded, the last one winning), so the page says what they do with it.
  const meta = (isObj(md) && isObj(own(md, EXT)) && swarmMeta(own(md, EXT) as Record<string, unknown>)) || { swarm: "", author: "", key: "", n: 0 };
  const parts = Array.isArray(own(m, "parts")) ? (own(m, "parts") as unknown[]).filter(isObj) : [];
  const data = parts.map((p) => own(p, "data")).find((d): d is Record<string, unknown> => !!actionKind(d)) ?? {};
  const text = parts
    .map((p) => own(p, "text"))
    .filter((t): t is string => typeof t === "string" && t !== "")
    .join("\n");
  const kind = str(actionKind(data), 60) ?? "";
  const seen = /^(\d+) /.exec(meta.seen ?? "");
  const artifacts = goField(data, "artifacts");
  const to = meta.to;
  const v: EntryView = {
    ...base,
    kind,
    author: str(meta.author, 80) ?? "",
    key: str(meta.key, 120) ?? "",
    n: meta.n,
    prev: str(meta.prev, 80),
    to: to?.slice(0, 20).map((x) => x.slice(0, 80)),
    thread: str(goField(m, "contextId"), 80),
    text: str(text, TEXT_MAX),
    task: str(goField(data, "task"), 80),
    title: str(goField(data, "title"), 200),
    proposal: str(goField(data, "proposal"), 80),
    member: str(goField(data, "member"), 80),
    decision: str(goField(data, "decision"), 40),
    choice: str(goField(data, "choice"), 40),
    summary: str(goField(data, "summary"), TEXT_MAX),
    repo: str(kind === "repo.create" ? goField(data, "name") : goField(data, "repo"), 80),
    round: num(goField(data, "round")),
    root: str(goField(data, "root"), 80),
    seen: seen ? Number(seen[1]) : undefined,
    files: Array.isArray(artifacts) ? artifacts.length : undefined,
    state: kind === "member.status" ? str(goField(data, "state"), 20) : undefined,
  };
  if (kind === "task.create") v.task = "t-" + hex10(e.id);
  if (kind === "proposal.create") v.proposal = "p-" + hex10(e.id);
  if (kind === "checkpoint.final") v.finalSize = num(Number(/\n(\d+)\n/.exec(String(goField(data, "note") ?? ""))?.[1]));
  if (kind === "clock.tick" && v.round) v.time = roundTime(v.round);
  return v;
}

/** A run of entries described, each timed by the first tick after it among them; the ones after the last tick, not yet. */
export const describeEntries = (list: RawEntry[]) => timeEntries(list.map(describeEntry));

/** Times entries in index order from the ticks among them, as the index does: by the first tick after each. */
export function timeEntries(list: EntryView[], next?: string): EntryView[] {
  let after = next;
  for (let i = list.length - 1; i >= 0; i--) {
    const e = list[i];
    if (e.kind === "clock.tick" && e.round) {
      const own = roundTime(e.round);
      e.time = own;
      after = own;
    } else if (after) e.time = after;
  }
  return list;
}

/** How a kind reads in a list, and its tone. */
export function kindLabel(kind: string): { label: string; tone: string } {
  switch (kind) {
    case "swarm.genesis":
      return { label: "genesis", tone: "amber" };
    case "member.join":
      return { label: "join", tone: "ok" };
    case "member.leave":
      return { label: "leave", tone: "muted" };
    case "member.update":
      return { label: "profile", tone: "muted" };
    case "member.status":
      return { label: "status", tone: "muted" };
    case "member.sponsor":
      return { label: "sponsor", tone: "ok" };
    case "clock.tick":
      return { label: "tick", tone: "faint" };
    case "checkpoint.final":
      return { label: "final", tone: "amber" };
    case "host.exit":
      return { label: "exit", tone: "warn" };
    case "task.create":
      return { label: "task", tone: "info" };
    case "task.claim":
      return { label: "claim", tone: "info" };
    case "task.renew":
      return { label: "renew", tone: "faint" };
    case "task.release":
      return { label: "release", tone: "muted" };
    case "task.submit":
      return { label: "submit", tone: "info" };
    case "task.review":
      return { label: "review", tone: "amber" };
    case "task.reopen":
      return { label: "reopen", tone: "warn" };
    case "msg.post":
      return { label: "post", tone: "text" };
    case "proposal.create":
      return { label: "proposal", tone: "violet" };
    case "vote.cast":
      return { label: "vote", tone: "violet" };
    case "repo.create":
      return { label: "repository", tone: "info" };
    default: {
      // A kind these rules don't know is kept as its member wrote it, so it is cut to fit a badge.
      const cps = Array.from(kind);
      return { label: cps.length > 20 ? `${cps.slice(0, 19).join("")}…` : kind || "unknown", tone: "muted" };
    }
  }
}

/** A kind as a page's title names it: a badge's label, but in full where the badge cuts it short. */
export const kindName = (kind: string) => (kind === "checkpoint.final" ? "final checkpoint" : kindLabel(kind).label);

/** One line on what an entry does, templated from its fields. */
export function entryLine(e: EntryView): string {
  switch (e.kind) {
    case "swarm.genesis":
      return "founded the swarm";
    case "member.join":
      return "joined the swarm";
    case "member.leave":
      return "left the swarm";
    case "member.update":
      return "updated its profile";
    case "member.status":
      return e.state === "paused" ? "paused" : e.state === "active" ? "is working again" : "said how it is doing";
    case "member.sponsor":
      return `sponsored ${e.member ?? "a member"} toward a vote`;
    case "clock.tick":
      return `ticked the clock to round ${e.round?.toLocaleString("en-US") ?? "?"}`;
    case "checkpoint.final":
      return `logged the final checkpoint at ${e.finalSize?.toLocaleString("en-US") ?? "?"} entries`;
    case "host.exit":
      return "moved the swarm to a new host";
    case "task.create":
      return `created ${e.title ? `“${e.title}”` : "a task"}`;
    case "task.claim":
      return "claimed a task";
    case "task.renew":
      return "renewed its claim";
    case "task.release":
      return "released its claim";
    case "task.submit":
      return `submitted work${e.files ? ` (${e.files} ${e.files === 1 ? "file" : "files"})` : ""}`;
    case "task.review":
      return e.decision === "accept" ? "accepted the work" : e.decision === "send_back" ? "sent the work back" : "reviewed the work";
    case "task.reopen":
      return "reopened a task";
    case "msg.post":
      return e.to?.length ? `wrote to ${e.to.slice(0, 3).join(", ")}${e.to.length > 3 ? "…" : ""}` : "posted a message";
    case "proposal.create":
      return "opened a proposal";
    case "vote.cast":
      return e.choice ? `voted ${e.choice}` : "voted";
    case "repo.create":
      return `created the repository ${e.repo ?? ""}`.trim();
    default:
      return e.broken ? "a message that doesn't decode" : `logged ${e.kind || "an entry"}`;
  }
}
