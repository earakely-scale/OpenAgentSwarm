import type { Found } from "./search";

/** The index's search answer (internal/index/search.go): one page of hits of one kind, best first. */
export type SearchKind = "code" | "tasks" | "talk";

export type Declaration = { kind: string; name?: string; full?: string; line: number };

/** A line of a snippet: where the terms match, as [start, end) in UTF-16 code units, and, from the site, its tokens
 * with their colours (lib/codeColour.ts's pairs) when the file's language is one the site highlights. */
export type SnippetLine = { text: string; ranges?: [number, number][]; tokens?: [string, string?][] };

export type Snippet = { line: number; field?: "body" | "criteria" | "summary"; lines: SnippetLine[]; decl?: Declaration };

export type SearchHit = {
  kind: "code" | "task" | "talk";
  score: number;
  match: "definition" | "exact" | "word" | "partial";
  matches: number;
  repo?: string;
  path?: string;
  path_ranges?: [number, number][];
  lang?: string;
  line_count?: number;
  task?: string;
  title?: string;
  title_ranges?: [number, number][];
  status?: string;
  post?: number;
  post_kind?: string;
  actor?: string;
  harness?: string;
  decision?: string;
  proposal?: string;
  time?: string;
  snippets?: Snippet[];
  /** Site-wide, the swarm a hit is in. */
  swarm?: SwarmRef;
};

export type SearchedRepo = { name: string; ref?: string; head?: string; files: number; skipped?: number; building?: boolean; hits: number };

export type SearchResults = {
  query: string;
  kind: SearchKind;
  terms: string[];
  hits: SearchHit[];
  total: number;
  cursor?: string;
  counts: Record<SearchKind, number>;
  langs: Record<string, number>;
  repos: SearchedRepo[];
  tasks: number;
  posts: number;
  took_us: number;
};

export type SwarmRef = { host: string; handle: string; name: string };

/** A swarm's share of a search across every followed swarm. */
export type SwarmCount = SwarmRef & { counts: Record<SearchKind, number> };

/**
 * What /api/find answers: hits from the index's search; for an index from before it, the site's own search over
 * titles, names and paths; or why there are none.
 */
export type FindAnswer =
  | { state: "ok"; results: SearchResults; swarms?: SwarmCount[]; searched?: number; partial?: boolean }
  | { state: "old"; fallback: Found }
  | { state: "down" }
  | { state: "missing" }
  | { state: "bad" }
  | { state: "busy"; retry: number };

/** The most hits of each kind the index ranks: a count at it means there are more. */
export const MAX_HITS = 1000;

export const KINDS: SearchKind[] = ["code", "tasks", "talk"];

/** The languages the index's search names, as its lang filter takes them, with how the site writes them. */
export const LANG_LABEL: Record<string, string> = {
  lean: "Lean", python: "Python", markdown: "Markdown", json: "JSON", toml: "TOML", yaml: "YAML", shell: "Shell", go: "Go",
  rust: "Rust", typescript: "TypeScript", javascript: "JavaScript", c: "C", cpp: "C++", tex: "TeX", html: "HTML", css: "CSS",
  csv: "CSV", text: "Text", log: "Log", ruby: "Ruby", java: "Java", haskell: "Haskell", ocaml: "OCaml", julia: "Julia", other: "Other",
};

/** Whether a query has a word for the index to find: quotes and spaces alone have none. */
export const hasWord = (q: string) => /[^\s"]/.test(q);
