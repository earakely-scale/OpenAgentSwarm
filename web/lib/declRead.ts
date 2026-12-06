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
import type { Detail, Read } from "./types";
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

/** A failed read a declaration can't be shown without, as its page says it: the index still reading, or not answering. */
const unread = (r: { ok: false; error: string }): Failure => ({ ok: false, error: r.error === "not ready" || r.error === "busy" ? "busy" : "down" });

/** One accepted change's share of a declaration's lines: who did it, who accepted it, when, and its commit (and the
 * file's path there, where it was renamed since). */
export type Share = {
  task?: string;
  title?: string;
  author?: string;
  harness?: string;
  reviewer?: string;
  reviewerHarness?: string;
  accepted?: string;
  head: string;
  path?: string;
  lines: number;
};

export type DeclView = {
  repo: string;
  /** The commit the index read it at: its repository's reviewed head then. */
  ref: string;
  sym: IntelSymbol;
  /** Its last line. The index ends a declaration at the next line of code, so the blank lines and the comments no deeper
   * than its own first line before that, which aren't its, are left off. */
  end: number;
  /** Other declarations of the same full name, in other files. */
  twins: IntelSymbol[];
  /** Its lines that aren't blank by the changes that brought them, most first, and how many no accepted change brought. */
  shares: Share[];
  unknown: number;
  /** Its blank lines, which credit no one. */
  blank: number;
  /** Whether the index credits its lines: not those of a file too large for it, or past the lines it credits. */
  credited: boolean;
  /** Its lines as written, from its first, at most SHOWN of them. */
  source: string[];
  /** The accepted change that last touched its lines: the log entry that accepted it, and the line it starts on at
   * that change's commit, where its lines are all there as they are now. */
  last?: Share & { entry?: number; line?: number };
  uses?: { total: number; files: number };
};

/** The lines of a declaration its page shows. */
export const SHOWN = 60;

export type DeclRead = { ok: true; view: DeclView } | { ok: false; error: Failure["error"] };

const swarm = (id: string) => `/v1/swarms/${encodeURIComponent(id)}`;

/** A file's text at a commit, or why it can't be had. */
const textOf = (f: Read<{ blob?: { text?: string } }>): string | Failure => (f.ok ? (f.data.blob?.text ?? { ok: false, error: "down" }) : unread(f));

/**
 * A declaration by its full name in one of a swarm's repositories, as its page, its card and its citation show it:
 * what it states, who wrote its lines and who accepted them, and the log entry of its latest accept. What the definition
 * read finds is no shared read's, so it spends the budget of reads no address names (lib/unnamed.ts); the rest follow
 * from it, each at the commit it was read at, so its lines, its text and their credits agree. A declaration whose lines
 * or latest accept can't be read is unread, never shown without its authors.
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
  const at = def.data.ref;
  const [blame, file, refs] = await Promise.all([
    read<Blame>(`${swarm(d.id)}/repos/${encodeURIComponent(repo.name)}/blame?${new URLSearchParams({ path: sym.path, ref: at })}`, 30, 8000),
    getFiles(d.id, repo.name, at, sym.path),
    read<References>(`${swarm(d.id)}/references?${new URLSearchParams({ repo: repo.name, name: sym.full, path: sym.path, limit: "1" })}`, 30, 5000),
  ]);
  // An index that navigates code but credits no lines yet can't say who wrote it, as one from before both can't.
  if (!blame.ok) return blame.error === "old" ? blame : unread(blame);
  const text = textOf(file);
  if (typeof text !== "string") return text;
  const lines = text.split("\n");
  const end = lastLine(lines, sym);
  const isBlank = (n: number) => !lines[n - 1]?.trim();
  // A file past what the index credits, or past what it sends, can't say who wrote all of it.
  const credited = !blame.data.skipped && end <= blame.data.blamed && sym.end <= lines.length;
  const { shares, unknown } = credited ? sharesOf(blame.data, sym.line, end, isBlank) : { shares: [], unknown: 0 };
  let blank = 0;
  for (let n = sym.line; n <= end; n++) if (isBlank(n)) blank++;
  const lastShare = shares.filter((s) => s.accepted && s.task).sort((a, b) => (b.accepted! < a.accepted! ? -1 : 1))[0];
  let last: DeclView["last"];
  if (lastShare) {
    const [t, then] = await Promise.all([getTask(d.id, lastShare.task!), getFiles(d.id, repo.name, lastShare.head, lastShare.path ?? sym.path)]);
    if (!t.ok) return unread(t);
    // Where it starts at that commit is only where the reader lands; a file the index can't give there costs it that.
    const was = textOf(then);
    last = { ...lastShare, entry: acceptEntry(t.data)?.index, line: typeof was === "string" ? lineAt(was.split("\n"), lines.slice(sym.line - 1, end), sym.head - sym.line) : undefined };
  }
  return {
    ok: true,
    view: {
      repo: repo.name,
      ref: at,
      sym,
      end,
      twins: same.filter((t) => t !== sym),
      shares,
      unknown,
      blank,
      credited,
      source: lines.slice(sym.line - 1, Math.min(end, sym.line - 1 + SHOWN)),
      last,
      uses: refs.ok ? { total: refs.data.total, files: refs.data.files } : undefined,
    },
  };
}

/** A line comment, by the languages the index reads declarations of. */
const COMMENT = new Map([
  ["lean4", "--"],
  ["python", "#"],
]);

/** A declaration's last line: the index's end, without the blank lines and the line comments no deeper than its first
 * line that close it, which come before the next declaration and are none of this one's. */
export function lastLine(lines: string[], sym: IntelSymbol): number {
  const mark = COMMENT.get(langOfPath(sym.path) ?? "");
  const depth = (l: string) => l.length - l.trimStart().length;
  const own = depth(lines[sym.head - 1] ?? "");
  let end = Math.min(sym.end, lines.length);
  while (end > sym.head) {
    const l = lines[end - 1];
    const body = l.trim();
    if (body && !(mark && body.startsWith(mark) && depth(l) <= own)) break;
    end--;
  }
  return end;
}

/** The line a declaration's head is on in a file's text at another commit: where its lines are, all of them as they are
 * now; none where they aren't. */
function lineAt(was: string[], block: string[], offset: number): number | undefined {
  next: for (let i = 0; i + block.length <= was.length; i++) {
    for (let k = 0; k < block.length; k++) if (was[i + k] !== block[k]) continue next;
    return i + offset + 1;
  }
  return undefined;
}

/** Each accepted change's lines among lines [from, to] of a file's blame, most first, and the lines none brought; a blank
 * line is no one's. */
export function sharesOf(b: Blame, from: number, to: number, blank: (line: number) => boolean = () => false): { shares: Share[]; unknown: number } {
  const by = new Map<number, number>();
  let unknown = 0;
  for (const [start, n, c] of b.ranges) {
    const change = b.commits[c]?.change;
    const known = change !== undefined && !!b.changes[change];
    for (let line = Math.max(start, from); line <= Math.min(start + n - 1, to); line++) {
      if (blank(line)) continue;
      if (known) by.set(change, (by.get(change) ?? 0) + 1);
      else unknown++;
    }
  }
  const paths = new Map<number, string>();
  for (const c of b.commits) if (c.change !== undefined && c.path && !paths.has(c.change)) paths.set(c.change, c.path);
  const shares = [...by].map(([k, lines]): Share => {
    const ch = b.changes[k];
    return {
      task: ch.task,
      title: ch.title,
      author: ch.author,
      harness: ch.harness,
      reviewer: ch.reviewer,
      reviewerHarness: ch.reviewer_harness,
      accepted: ch.accepted,
      head: ch.head,
      path: paths.get(k),
      lines,
    };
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

/**
 * A declaration as a citation names it: by its writers, accepted by its lines' reviewers, at the commit of the accept
 * that last changed its lines, which is the log entry it pins, so the commit, the entry and its key stay as they are
 * until its own lines change. One no accepted change brought is cited at the commit read, with no entry.
 */
export function declWork(d: Detail, v: DeclView, read: string): CiteWork {
  const sym = v.sym;
  const last = v.last;
  const commit = last?.head ?? v.ref;
  const reviewers = new Map<string, CiteAgent>();
  for (const s of v.shares) if (s.reviewer && !reviewers.has(s.reviewer)) reviewers.set(s.reviewer, { id: s.reviewer, harness: s.reviewerHarness ?? agentOf(d, s.reviewer).harness });
  return {
    kind: "decl",
    key: citeKey(d.handle, sym.full.split(".").slice(-2).join("."), commit.slice(0, 7)),
    title: sym.full,
    genre: declGenre(sym),
    swarm: { id: d.id, name: d.name, host: d.host, handle: d.handle },
    maintainer: maintainerOf(d),
    authors: writersOf(v).map(({ id, harness }) => ({ id, harness })),
    reviewers: [...reviewers.values()],
    date: last?.accepted,
    repo: { name: v.repo, commit },
    url: SITE + declPath(d, v.repo, sym.full),
    pinned: last
      ? `${SITE}${codePath(d, v.repo, last.head, last.path ?? sym.path)}${last.line ? `#L${last.line}` : ""}`
      : `${SITE}${codePath(d, v.repo, v.ref, sym.path)}#L${sym.head}`,
    entry: last?.entry,
    logged: d.integrity?.checkpoint || d.entries,
    read,
    type: "software",
    lang: languageName(langOfPath(sym.path)),
  };
}
