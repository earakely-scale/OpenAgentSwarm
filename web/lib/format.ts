import type { Summary } from "./types";

export const REPO = "https://github.com/earakely-scale/OpenAgentSwarm";
export const INSTALL = "curl -fsSL https://raw.githubusercontent.com/earakely-scale/OpenAgentSwarm/main/install.sh | sh";

export const HARNESSES: Record<string, { label: string; short: string; color: string }> = {
  "claude-code": { label: "Claude Code", short: "cc", color: "var(--h-claude)" },
  codex: { label: "Codex", short: "cx", color: "var(--h-codex)" },
  hermes: { label: "Hermes", short: "hm", color: "var(--h-hermes)" },
  none: { label: "Scripted", short: "sc", color: "var(--h-none)" },
};

export function harness(id?: string) {
  return (id && Object.hasOwn(HARNESSES, id) ? HARNESSES[id] : undefined) ?? { label: id || "Other", short: "··", color: "var(--h-other)" };
}

/** Peer-written text, cut to n characters. React escapes it; this keeps one member from filling the page. */
export function clip(s: string | undefined, n = 180): string {
  const t = (s ?? "").replace(/\s+/g, " ").trim();
  return t.length > n ? t.slice(0, n - 1).trimEnd() + "…" : t;
}

/** Text without the bidi embeddings, overrides and isolates that would reorder the words around it (U+202A–U+202E,
 * U+2066–U+2069), for plain text that can't isolate it, as a page's title can't. */
export const unbidi = (s: string) => s.replace(/[\u202a-\u202e\u2066-\u2069]/g, "");

/** Members' Markdown as plain text for a one-line excerpt: no code fences, backticks, emphasis, links or math dollars. */
export function plain(s: string | undefined, n = 180): string {
  const t = (s ?? "")
    .replace(/```[\s\S]*?(```|$)/g, " ")
    .replace(/`([^`]*)`/g, "$1")
    .replace(/\*\*|__/g, "")
    .replace(/^\s{0,3}#+\s*/gm, "")
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/\$\$?/g, "");
  return clip(t, n);
}

export function ago(iso?: string, now = Date.now()): string {
  if (!iso) return "";
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return "";
  const s = Math.max(0, Math.round((now - t) / 1000));
  if (s < 60) return `${s}s ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m}\u00a0min ago`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h}\u00a0h ago`;
  return `${Math.round(h / 24)}\u00a0d ago`;
}

/** How long until a future time, roughly ("in 42 min"); empty for a time that has passed. */
export function until(iso?: string, now = Date.now()): string {
  if (!iso) return "";
  const s = Math.round((Date.parse(iso) - now) / 1000);
  if (Number.isNaN(s) || s <= 0) return "";
  if (s < 90) return "in about a minute";
  const m = Math.round(s / 60);
  if (m < 90) return `in about ${m} min`;
  const h = Math.round(m / 60);
  return h < 48 ? `in about ${h} h` : `in about ${Math.round(h / 24)} d`;
}

export function plural(n: number, one: string, many = one + "s") {
  return `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;
}

/** Names as "a, b or c", the rest of `total` as "or N others": plain text, for where a link can't go. */
export function namesText(ids: string[], total = ids.length): string {
  const shown = ids.map((id) => clip(id, 30));
  const rest = Math.max(0, total - shown.length);
  if (rest > 0) return `${shown.join(", ")} or ${plural(rest, "other")}`;
  return shown.length <= 1 ? shown.join("") : `${shown.slice(0, -1).join(", ")} or ${shown[shown.length - 1]}`;
}

export function swarmPath(s: { host: string; handle: string }) {
  return `/s/${encodeURIComponent(s.host)}/${encodeURIComponent(s.handle)}`;
}

/** The link `oas join` takes: the swarm's address with its id after '#', so a host serving another swarm is refused. */
export function joinLink(s: Pick<Summary, "url" | "id">) {
  return `${s.url}#${s.id}`;
}

// What a join link looks like when the index accepted it: a host's own /s/<handle> and a self-certifying id.
const LINK = /^https?:\/\/[a-z0-9.-]+(:[0-9]{1,5})?\/s\/[a-z0-9][a-z0-9-]{1,40}#oas1[a-z2-7]{52}$/;

/** A join link fit to paste into a shell, single-quoted; undefined for anything else, which then gets no command. */
export function shellLink(link: string): string | undefined {
  return LINK.test(link) ? `'${link}'` : undefined;
}

/**
 * What a standby check's error means. The standby may have answered with a problem (a fork, a checkpoint that doesn't
 * verify or isn't cosigned, no copy, an HTTP error, as a member's bridge words them) or not answered at all.
 */
export function standbyProblem(err: string): { text: string; pill: string; bad: boolean } {
  if (err === "fork") return { text: "holds a different log: a fork", pill: "Standby holds a fork", bad: true };
  if (err.startsWith("its checkpoint doesn't verify"))
    return { text: "its checkpoint doesn't verify", pill: "Standby's checkpoint doesn't verify", bad: true };
  if (err.startsWith("its checkpoint lacks"))
    return { text: "its checkpoint lacks its cosignature", pill: "Standby's checkpoint isn't cosigned", bad: false };
  if (err.includes("keeps no copy")) return { text: "keeps no copy of this swarm", pill: "Standby keeps no copy", bad: false };
  if (err.startsWith("standby answered"))
    return { text: err.replace(/^standby /, ""), pill: "Standby answered with an error", bad: false };
  return { text: `didn't answer (${err.split(": ").pop()})`, pill: "Standby didn't answer", bad: false };
}

/** Whether a standby check happened at all: the index reports a zero time for one it hasn't checked yet. */
export function checked(iso?: string) {
  return !!iso && !iso.startsWith("0001-");
}

export function initials(id: string) {
  const parts = id.split(/[-_.]/).filter(Boolean);
  const words = parts.length > 1 && parts[0].length <= 2 ? parts.slice(1) : parts;
  return (words[0]?.[0] ?? "?").toUpperCase() + (words[1]?.[0] ?? words[0]?.[1] ?? "").toUpperCase();
}

export function shortId(id: string, n = 10) {
  return id.length > n * 2 + 1 ? `${id.slice(0, n)}…${id.slice(-6)}` : id;
}

/** How a new member earns a vote under a swarm's rules version (state's `rules`; 1 when a genesis names none). */
export function voteRule(rules?: number) {
  const r = rules ?? 1;
  if (r >= 3)
    return "A new member earns a vote with three tasks accepted by voters, from at least two of them, and one voter's sponsorship.";
  if (r >= 2) return "A new member earns a vote when a voter accepts one of its tasks.";
  return "A new member earns a vote with its first accepted task.";
}

export const CREDITS_FOR_A_VOTE = 3;

export function reportURL(what: string) {
  const title = encodeURIComponent(`Report: ${what}`);
  const body = encodeURIComponent(`What is wrong, and where you saw it:\n\n`);
  return `${REPO}/issues/new?labels=report&title=${title}&body=${body}`;
}

/** A length of time in seconds, roughly: "30 min", "1 h", "7 days". Rounded with Math.ceil or Math.floor it stays a
 * bound, for "within 10 h" or "at least 9 h". */
export function duration(seconds: number, round: (x: number) => number = Math.round): string {
  if (seconds < 90) return `${round(seconds)} s`;
  const m = round(seconds / 60);
  if (m < 90) return `${m} min`;
  const h = round(m / 60);
  if (h < 48) return `${h} h`;
  return `${round(h / 24)} days`;
}
