import "server-only";
import { getSwarms, SAMPLE } from "./api";
import type { FindAnswer, HolderCount, SearchHit, SearchKind, SearchResults, SwarmCount } from "./findTypes";
import type { Detail } from "./types";
import { DECL_KIND_LABEL } from "./declKinds";
import { countOf, hasWord, KINDS, LANG_LABEL } from "./findTypes";
import { colourPair } from "./codeColour";
import { langOfPath, tokenLines } from "./highlight";
import { cleanQuery, search } from "./search";
import { listedSwarm } from "./swarmEntry";

const INDEX = (process.env.OAS_INDEX_URL || "http://localhost:8094").replace(/\/$/, "");
const TIMEOUT_MS = 4000;
/** Swarms a search across every followed swarm reads at most, a few at a time, and how long it waits for them. */
const MAX_SWARMS = 24;
const PARALLEL = 6;
const BUDGET_MS = 3000;
/** Hits a page shows; across swarms, the best of each swarm's first page. */
export const PAGE = 20;
const ACROSS = 50;
/** Above this, a snippet's code is shown without its colours. */
const MAX_TOKENIZED = 6000;

export type FindQuery = { q: string; kind: SearchKind; repo?: string; path?: string; lang?: string; cursor?: string; declKind?: string; holder?: string };

type IndexRead = { ok: true; data: SearchResults } | { ok: false; error: "old" | "nodecls" | "down" | "missing" | "bad" };

/** The parameters of a query the index's search takes, by their name there. */
const PARAMS = [
  ["repo", "repo"],
  ["path", "path"],
  ["lang", "lang"],
  ["cursor", "cursor"],
  ["declKind", "decl_kind"],
  ["holder", "holder"],
] as const;

/**
 * The index's search of one swarm. An index from before it answers its mux's own not-found, which says so, and one
 * from before declarations refuses their kind as one it doesn't know. It isn't kept in Next's data cache, which would
 * hold an answer the index gave while still reading a head: /api/find's own Cache-Control has the CDN keep each
 * answer as long as it should.
 */
export async function indexSearch(id: string, f: FindQuery, limit: number): Promise<IndexRead> {
  if (SAMPLE) return { ok: false, error: "old" };
  const p = new URLSearchParams({ q: f.q, kind: f.kind, limit: String(limit) });
  for (const [k, name] of PARAMS) if (f[k]) p.set(name, f[k]!);
  try {
    const res = await fetch(`${INDEX}/v1/swarms/${encodeURIComponent(id)}/search?${p}`, { cache: "no-store", signal: AbortSignal.timeout(TIMEOUT_MS) });
    if (res.status === 404) return { ok: false, error: (await res.text()).startsWith("404 page not found") ? "old" : "missing" };
    if (res.status === 400) return { ok: false, error: f.kind === "decls" && (await res.text()).startsWith("kind is code, tasks or talk") ? "nodecls" : "bad" };
    if (!res.ok) return { ok: false, error: "down" };
    return { ok: true, data: (await res.json()) as SearchResults };
  } catch {
    return { ok: false, error: "down" };
  }
}

/** A text's lines in its language's colours, token by token, or undefined when they can't be. */
async function colourLines(text: string, lang: string): Promise<[string, string?][][] | undefined> {
  if (text.length > MAX_TOKENIZED) return undefined;
  const lines = await tokenLines(text, lang).catch(() => undefined);
  return lines?.map((l) => l.map((t): [string, string?] => (t.color ? [t.content, colourPair(t.color, t.light)] : [t.content])));
}

/** Colours each code hit's snippets as the files view colours its language, token by token, and each declaration's
 * signature. */
async function colour(hits: SearchHit[]) {
  for (const h of hits) {
    const lang = h.path ? langOfPath(h.path) : undefined;
    if (h.kind === "decl" && h.symbol?.signature) {
      const text = h.symbol.signature;
      const tokens = lang ? await colourLines(text, lang) : undefined;
      h.signature = text.split("\n").map((line, i) => (tokens?.[i] && tokens[i].map((t) => t[0]).join("") === line ? { text: line, tokens: tokens[i] } : { text: line }));
    }
    if (h.kind !== "code" || !lang) continue;
    for (const sn of h.snippets ?? []) {
      const lines = await colourLines(sn.lines.map((l) => l.text).join("\n"), lang);
      if (!lines || lines.length !== sn.lines.length) continue;
      sn.lines.forEach((l, i) => {
        if (lines[i].map((t) => t[0]).join("") === l.text) l.tokens = lines[i];
      });
    }
  }
}

/** Fills in what the site's own search finds, for an index from before search: titles, names and paths alone. */
async function fallback(q: string, here?: string): Promise<FindAnswer> {
  const found = await search(q, here);
  if (found.error) return { state: "down" };
  if (here) {
    const base = `/s/${here.split("/").map(encodeURIComponent).join("/")}/`;
    found.groups = found.groups
      .filter((g) => g.kind !== "swarm" && g.kind !== "page" && g.kind !== "search")
      .map((g) => ({ ...g, hits: g.hits.filter((h) => h.href.startsWith(base)) }))
      .filter((g) => g.hits.length);
  } else found.groups = found.groups.filter((g) => g.kind !== "search");
  return { state: "old", fallback: found };
}

/** A search of one swarm, by its host and handle. */
export async function findIn(host: string, handle: string, f: FindQuery, limit = PAGE): Promise<FindAnswer> {
  const r = await listedSwarm(host, handle);
  if (!r.ok) return r.error === "not found" ? { state: "missing" } : { state: "down" };
  if (!r.data.followed) return { state: "missing" };
  const got = await indexSearch(r.data.id, f, limit);
  if (!got.ok) {
    if (got.error === "old") return fallback(f.q, `${host}/${handle}`);
    if (got.error === "nodecls") {
      // The other kinds' counts, which the code's search gives.
      const code = await indexSearch(r.data.id, { ...f, kind: "code", cursor: undefined }, 1);
      return code.ok ? { state: "nodecls", counts: code.data.counts } : { state: "nodecls" };
    }
    return { state: got.error };
  }
  await colour(got.data.hits);
  return { state: "ok", results: got.data };
}

/** Runs the reads a few at a time. */
async function inBatches<T>(items: T[], f: (x: T) => Promise<unknown>) {
  let next = 0;
  await Promise.all(
    Array.from({ length: Math.min(PARALLEL, items.length) }, async () => {
      while (next < items.length) await f(items[next++]);
    }),
  );
}

/**
 * A search across every followed swarm: each one's first page of the kind asked, merged by score, which every swarm's
 * index computes alike, with each swarm's counts so a reader can go on in one. Swarms not read within the budget are
 * left out and the answer says it is partial.
 */
export async function findEverywhere(f: FindQuery): Promise<FindAnswer> {
  const list = await getSwarms();
  if (!list.ok) return { state: "down" };
  const followed = list.data.filter((s) => s.followed).slice(0, MAX_SWARMS);
  const got = new Map<string, IndexRead>();
  const asked: FindQuery = { q: f.q, kind: f.kind, lang: f.lang, declKind: f.declKind, holder: f.holder };
  const all = inBatches(followed, async (s) => got.set(s.id, await indexSearch(s.id, asked, ACROSS)));
  const late = await Promise.race([all.then(() => false), new Promise<boolean>((r) => setTimeout(() => r(true), BUDGET_MS))]);
  const reads = followed.map((s) => ({ s, r: got.get(s.id) }));
  const failed = (r: IndexRead | undefined, why: string) => !r || (!r.ok && r.error === why);
  if (reads.length && reads.every(({ r }) => r && failed(r, "old"))) return fallback(f.q);
  if (reads.length && reads.every(({ r }) => r && (failed(r, "old") || failed(r, "nodecls")))) return { state: "nodecls" };
  const ok = reads.filter((x): x is { s: (typeof followed)[number]; r: Extract<IndexRead, { ok: true }> } => !!x.r?.ok);
  if (!ok.length && reads.some(({ r }) => failed(r, "down"))) return { state: "down" };
  if (!ok.length && reads.some(({ r }) => failed(r, "bad"))) return { state: "bad" };
  const swarms: SwarmCount[] = ok
    .map(({ s, r }) => ({ host: s.host, handle: s.handle, name: s.name, counts: r.data.counts }))
    .filter((s) => KINDS.some((k) => (countOf(s.counts, k) ?? 0) > 0))
    .sort((a, b) => (countOf(b.counts, f.kind) ?? 0) - (countOf(a.counts, f.kind) ?? 0) || a.name.localeCompare(b.name));
  const hits = ok
    .flatMap(({ s, r }) => r.data.hits.map((h) => ({ ...h, swarm: { host: s.host, handle: s.handle, name: s.name } })))
    .sort((a, b) => b.score - a.score)
    .slice(0, ACROSS);
  await colour(hits);
  const sum = (k: SearchKind) => ok.reduce((n, { r }) => n + (countOf(r.data.counts, k) ?? 0), 0);
  const langs: Record<string, number> = {};
  for (const { r } of ok) for (const [l, n] of Object.entries(r.data.langs)) langs[l] = (langs[l] ?? 0) + n;
  // Each swarm's kinds and holders, added up: an agent id is one swarm's, so the same id in two swarms counts as one.
  const kinds = new Map<string, number>();
  const holders = new Map<string, HolderCount>();
  for (const { r } of ok) {
    for (const [k, n] of Object.entries(r.data.decl_kinds ?? {})) kinds.set(k, (kinds.get(k) ?? 0) + n);
    for (const h of r.data.holders ?? []) {
      const had = holders.get(h.agent);
      holders.set(h.agent, had ? { ...had, decls: had.decls + h.decls } : { ...h });
    }
  }
  const first = ok[0]?.r.data;
  const results: SearchResults = {
    query: f.q,
    kind: f.kind,
    terms: first?.terms ?? [],
    hits,
    total: ok.reduce((n, { r }) => n + r.data.total, 0),
    counts: { code: sum("code"), tasks: sum("tasks"), talk: sum("talk"), ...(ok.some(({ r }) => r.data.counts.decls !== undefined) ? { decls: sum("decls") } : {}) },
    langs,
    ...(f.kind === "decls"
      ? {
          decl_kinds: Object.fromEntries(kinds),
          holders: [...holders.values()].sort((a, b) => b.decls - a.decls || (a.agent < b.agent ? -1 : a.agent > b.agent ? 1 : 0)),
          uses_left: ok.reduce((n, { r }) => n + (r.data.uses_left ?? 0), 0) || undefined,
        }
      : {}),
    repos: ok.flatMap(({ r }) => r.data.repos),
    tasks: ok.reduce((n, { r }) => n + r.data.tasks, 0),
    posts: ok.reduce((n, { r }) => n + r.data.posts, 0),
    took_us: Math.max(0, ...ok.map(({ r }) => r.data.took_us)),
  };
  return { state: "ok", results, swarms, searched: ok.length, partial: late || reads.some(({ r }) => !r) };
}

/** A query as /api/find takes it, or undefined for one with no words. A language or kind of declaration the index
 * doesn't name is left out. */
export function readQuery(u: URL): FindQuery | undefined {
  const q = cleanQuery(u.searchParams.get("q") ?? "");
  if (!hasWord(q)) return undefined;
  const lang = u.searchParams.get("lang") ?? "";
  const kind = u.searchParams.get("kind");
  const declKind = u.searchParams.get("decl_kind") ?? "";
  const one = (k: string, n: number) => u.searchParams.get(k)?.slice(0, n) || undefined;
  return {
    q,
    kind: kind === "tasks" || kind === "talk" || kind === "decls" ? kind : "code",
    repo: one("repo", 100),
    path: one("path", 300),
    lang: Object.hasOwn(LANG_LABEL, lang) ? lang : undefined,
    cursor: /^\d{1,4}$/.test(u.searchParams.get("cursor") ?? "") ? u.searchParams.get("cursor")! : undefined,
    declKind: Object.hasOwn(DECL_KIND_LABEL, declKind) ? declKind : undefined,
    holder: one("holder", 200),
  };
}

const LANG_EXT: Record<string, string> = { lean: "lean", lean4: "lean", mathlib: "lean", python: "py", go: "go", rust: "rs", typescript: "ts" };

/**
 * Queries a search page offers before one is typed, from the swarm's own files and tasks: the names of two files in
 * its language (the one its tags name, else its commonest), and a phrase from its latest accepted task.
 */
export function examplesOf(d: Pick<Detail, "tags" | "task_list">, paths: string[]): string[] {
  const exts = new Map<string, number>();
  for (const p of paths) {
    const ext = p.includes(".") ? p.split(".").pop()!.toLowerCase() : "";
    if (ext && ext.length <= 4) exts.set(ext, (exts.get(ext) ?? 0) + 1);
  }
  const tagged = (d.tags ?? []).map((t) => t.toLowerCase()).find((t) => Object.hasOwn(LANG_EXT, t));
  const ext = tagged ? LANG_EXT[tagged] : [...exts.entries()].sort((a, b) => b[1] - a[1])[0]?.[0];
  const stems = [...new Set(paths.filter((p) => p.toLowerCase().endsWith(`.${ext}`)).map((p) => p.split("/").pop()!.replace(/\.[^.]+$/, "")))]
    .filter((x) => /^[\p{L}][\p{L}\p{N}_]{2,24}$/u.test(x) && !/^(readme|index|main|init|test|mod|lib)$/i.test(x))
    .sort((a, b) => Number(/\d/.test(a)) - Number(/\d/.test(b)) || a.length - b.length || a.localeCompare(b));
  const out = stems.slice(0, 2);
  const latest = d.task_list
    .filter((t) => t.status === "accepted")
    .sort((a, b) => (b.accepted_at ?? "").localeCompare(a.accepted_at ?? ""))[0];
  const words = (latest?.title ?? "").split(/\s+/).map((w) => w.replace(/^[^\p{L}]+|[^\p{L}]+$/gu, ""));
  for (let i = 0; i + 1 < words.length; i++)
    if (/^\p{L}{4,}$/u.test(words[i]) && /^\p{L}{4,}$/u.test(words[i + 1])) {
      out.push(`"${words[i].toLowerCase()} ${words[i + 1].toLowerCase()}"`);
      break;
    }
  return out;
}
