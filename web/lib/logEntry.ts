import { roundTime } from "./logPaths";
import { timeEntries, type EntryView } from "./logView";
import { actionKind, EXT, goField, swarmMeta } from "./verify/message";
import type { RawEntry } from "./verify/page";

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
