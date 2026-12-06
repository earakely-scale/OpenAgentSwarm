import "server-only";
import { getFiles, getTask, SAMPLE } from "./api";
import { citeKey, type CiteAgent, type CiteWork } from "./citation";
import { acceptEntry, agentOf, maintainerOf } from "./citeWork";
import { DECL_KIND_LABEL } from "./declKinds";
import { declPath } from "./declPaths";
import type { Definition, IntelSymbol, References } from "./intelTypes";
import { languageName } from "./jsonld";
import { langOfPath } from "./highlight";
import type { Blame } from "./provenanceTypes";
import { SITE } from "./share";
import { codePath } from "./swarm";
import type { Detail } from "./types";
import { readNamed } from "./unnamed";

const INDEX = (process.env.OAS_INDEX_URL || "http://localhost:8094").replace(/\/$/, "");

/** Why a read of the index has no answer: an index from before what it reads, nothing by that name, still reading
 * the repository, not answering, or a name the index refuses. */
type Failure = { ok: false; error: "old" | "missing" | "busy" | "down" | "bad" };
type Answer<T> = { ok: true; data: T } | Failure;

/** A read of the index kept for `revalidate` seconds, told apart as /api/intel tells its answers apart: its mux's own
 * not-found is an index from before the read. */
async function read<T>(path: string, revalidate: number, timeout: number): Promise<Answer<T>> {
  try {
    const res = await fetch(INDEX + path, { next: { revalidate }, signal: AbortSignal.timeout(timeout) });
    if (res.status === 404) return { ok: false, error: (await res.text()).startsWith("404 page not found") ? "old" : "missing" };
    if (res.status === 400) return { ok: false, error: "bad" };
    if (res.status === 503) return { ok: false, error: "busy" };
    if (!res.ok) return { ok: false, error: "down" };
    return { ok: true, data: (await res.json()) as T };
  } catch {
    return { ok: false, error: "down" };
  }
}

/** One accepted change's share of a declaration's lines: who did it, who accepted it, and when. */
export type Share = { task?: string; title?: string; author?: string; harness?: string; reviewer?: string; reviewerHarness?: string; accepted?: string; lines: number };

export type DeclView = {
  repo: string;
  /** The commit the index read it at: its repository's reviewed head then. */
  ref: string;
  sym: IntelSymbol;
  /** Other declarations of the same full name, in other files. */
  twins: IntelSymbol[];
  /** Its lines by the changes that brought them, most first, and how many no accepted change brought. */
  shares: Share[];
  unknown: number;
  /** Whether the index could say who wrote its lines. */
  credited: boolean;
  /** Its lines as written, from its first, at most SHOWN of them. */
  source?: string[];
  /** The accepted change it was last touched by, with the log entry that accepted it. */
  last?: Share & { entry?: number };
  uses?: { total: number; files: number };
};

/** The lines of a declaration its page shows. */
export const SHOWN = 60;

export type DeclRead = { ok: true; view: DeclView } | { ok: false; error: Failure["error"] };

const swarm = (id: string) => `/v1/swarms/${encodeURIComponent(id)}`;

/**
 * A declaration by its full name in one of a swarm's repositories, as its page, its card and its citation show it:
 * what it states, who wrote its lines and who accepted them, and the log entry of its latest accept. What the definition
 * read finds is no shared read's,
 * so it spends the budget of reads no address names (lib/unnamed.ts); the rest follow from it.
 */
export async function readDecl(d: Detail, repoName: string, full: string, o: { path?: string; visitor?: () => number } = {}): Promise<DeclRead> {
  if (SAMPLE) return { ok: false, error: "old" };
  const repo = d.repositories.find((r) => r.name === repoName);
  if (!d.followed || !repo || !full || full.length > 200 || /[\s()]/.test(full)) return { ok: false, error: "missing" };
  const q = new URLSearchParams({ repo: repo.name, name: full });
  const def = await readNamed(`definition ${d.id} ${q}`, false, () => read<Definition>(`${swarm(d.id)}/definition?${q}`, 30, 5000), o.visitor);
  if (!def.ok) return def;
  const named = def.data.targets.filter((t) => t.kind !== "namespace" && t.kind !== "module");
  // A name the code writes only the end of is the one declaration it ends, if it ends one; the page's own address and
  // its citation name the declaration by its full name.
  const exact = named.filter((t) => t.full === full);
  const same = exact.length ? exact : named.length === 1 ? named : [];
  if (!same.length) return { ok: false, error: "missing" };
  const sym = same.find((t) => t.path === o.path) ?? same[0];
  const path = new URLSearchParams({ path: sym.path });
  const [blame, file, refs] = await Promise.all([
    read<Blame>(`${swarm(d.id)}/repos/${encodeURIComponent(repo.name)}/blame?${path}`, 30, 8000),
    getFiles(d.id, repo.name, "", sym.path),
    read<References>(`${swarm(d.id)}/references?${new URLSearchParams({ repo: repo.name, name: sym.full, path: sym.path, limit: "1" })}`, 30, 5000),
  ]);
  const { shares, unknown } = blame.ok ? sharesOf(blame.data, sym.line, sym.end) : { shares: [], unknown: 0 };
  const text = file.ok ? file.data.blob?.text : undefined;
  const source = text?.split("\n").slice(sym.line - 1, Math.min(sym.end, sym.line - 1 + SHOWN));
  const lastShare = shares.filter((s) => s.accepted && s.task).sort((a, b) => (b.accepted! < a.accepted! ? -1 : 1))[0];
  let last: DeclView["last"];
  if (lastShare) {
    const t = await getTask(d.id, lastShare.task!);
    last = { ...lastShare, entry: t.ok ? acceptEntry(t.data)?.index : undefined };
  }
  return {
    ok: true,
    view: {
      repo: repo.name,
      ref: blame.ok ? blame.data.ref : def.data.ref,
      sym,
      twins: same.filter((t) => t !== sym),
      shares,
      unknown,
      credited: blame.ok && !blame.data.skipped,
      source,
      last,
      uses: refs.ok ? { total: refs.data.total, files: refs.data.files } : undefined,
    },
  };
}

/** Each accepted change's lines among lines [from, to] of a file's blame, most first, and the lines none brought. */
export function sharesOf(b: Blame, from: number, to: number): { shares: Share[]; unknown: number } {
  const by = new Map<number, number>();
  let unknown = 0;
  for (const [start, n, c] of b.ranges) {
    const lines = Math.min(start + n - 1, to) - Math.max(start, from) + 1;
    if (lines <= 0) continue;
    const change = b.commits[c]?.change;
    if (change === undefined || !b.changes[change]) unknown += lines;
    else by.set(change, (by.get(change) ?? 0) + lines);
  }
  const shares = [...by].map(([k, lines]): Share => {
    const ch = b.changes[k];
    return { task: ch.task, title: ch.title, author: ch.author, harness: ch.harness, reviewer: ch.reviewer, reviewerHarness: ch.reviewer_harness, accepted: ch.accepted, lines };
  });
  return { shares: shares.sort((a, b) => b.lines - a.lines || ((a.accepted ?? "") < (b.accepted ?? "") ? -1 : 1)), unknown };
}

/** Its writers, each once, by the lines they hold, most first. */
export function writersOf(v: DeclView): (CiteAgent & { lines: number })[] {
  const by = new Map<string, CiteAgent & { lines: number }>();
  for (const s of v.shares) {
    if (!s.author) continue;
    const a = by.get(s.author) ?? { id: s.author, harness: s.harness, lines: 0 };
    a.lines += s.lines;
    by.set(s.author, a);
  }
  return [...by.values()].sort((a, b) => b.lines - a.lines || (a.id < b.id ? -1 : 1));
}

/** The worker who holds a declaration's lines, as the search names one: more of them than any other and than no task brought. */
export function holderOf(v: DeclView) {
  const [top, next] = writersOf(v);
  return top && top.lines > (next?.lines ?? 0) && top.lines > v.unknown ? top : undefined;
}

/** What a declaration is, as a citation and its page say it: "Lean theorem", "Python def". */
export function declGenre(sym: IntelSymbol) {
  const lang = languageName(langOfPath(sym.path));
  const kind = Object.hasOwn(DECL_KIND_LABEL, sym.kind) ? DECL_KIND_LABEL[sym.kind].toLowerCase() : sym.kind;
  return lang ? `${lang} ${kind}` : kind.charAt(0).toUpperCase() + kind.slice(1);
}

/** A declaration as a citation names it: by its writers, accepted by its lines' reviewers, at the commit read, pinned to
 * the accept that last changed it. */
export function declWork(d: Detail, v: DeclView, read: string): CiteWork {
  const sym = v.sym;
  const reviewers = new Map<string, CiteAgent>();
  for (const s of v.shares) if (s.reviewer && !reviewers.has(s.reviewer)) reviewers.set(s.reviewer, { id: s.reviewer, harness: s.reviewerHarness ?? agentOf(d, s.reviewer).harness });
  return {
    kind: "decl",
    key: citeKey(d.handle, sym.full.split(".").slice(-2).join("."), v.ref.slice(0, 7)),
    title: sym.full,
    genre: declGenre(sym),
    swarm: { id: d.id, name: d.name, host: d.host, handle: d.handle },
    maintainer: maintainerOf(d),
    authors: writersOf(v).map(({ id, harness }) => ({ id, harness })),
    reviewers: [...reviewers.values()],
    date: v.last?.accepted,
    repo: { name: v.repo, commit: v.ref },
    url: SITE + declPath(d, v.repo, sym.full),
    pinned: `${SITE}${codePath(d, v.repo, v.ref, sym.path)}#L${sym.head}`,
    entry: v.last?.entry,
    logged: d.integrity?.checkpoint || d.entries,
    read,
    type: "software",
    lang: languageName(langOfPath(sym.path)),
  };
}
