import type { IntelSymbol } from "./intelTypes";
import type { Found } from "./search";

/** The index's search answer (internal/index/search.go): one page of hits of one kind, best first. Declarations
 * (internal/index/searchnames.go) are found by name. */
export type SearchKind = "code" | "decls" | "tasks" | "talk";

export type Declaration = { kind: string; name?: string; full?: string; line: number };

/** A line of a snippet: where the terms match, as [start, end) in UTF-16 code units, and, from the site, its tokens
 * with their colours (lib/codeColour.ts's pairs) when the file's language is one the site highlights. */
export type SnippetLine = { text: string; ranges?: [number, number][]; tokens?: [string, string?][] };

export type Snippet = { line: number; field?: "body" | "criteria" | "summary"; lines: SnippetLine[]; decl?: Declaration };

/** The worker who holds a declaration's lines: more of them than any other and than no task brought. */
export type Holder = { agent: string; harness?: string; lines: number; of: number };

/** One worker's share of the declarations a query matches. */
export type HolderCount = { agent: string; harness?: string; decls: number };

/** Where a declaration is used, as the code views' references count it. */
export type DeclUses = { files: number; total: number; maybe_files?: number; maybe?: number; truncated?: boolean };

export type SearchHit = {
  kind: "code" | "task" | "talk" | "decl";
  score: number;
  /** For a declaration, its terms' worst match: exact, prefix, part or fuzzy. */
  match: "definition" | "exact" | "word" | "partial" | "prefix" | "part" | "fuzzy";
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
  /** A declaration: what it is, as the code views give it; where the terms match in its full name; its uses, left out
   * while the search hasn't counted them; and who holds its lines. */
  symbol?: IntelSymbol;
  full_ranges?: [number, number][];
  /** A Python declaration inside a function: that function's full name, the only place its name means it. */
  inside?: string;
  uses?: DeclUses;
  holder?: Holder;
  /** From the site: a declaration's signature, line by line in its colours. */
  signature?: SnippetLine[];
  /** Site-wide, the swarm a hit is in. */
  swarm?: SwarmRef;
};

export type SearchedRepo = {
  name: string;
  ref?: string;
  head?: string;
  files: number;
  skipped?: number;
  building?: boolean;
  hits: number;
  /** Declarations: whether the holders are counted at the commit searched, or still being counted. */
  holders?: "counted" | "counting";
};

/** How many hits each kind has: an index from before declarations counts none of them. */
export type SearchCounts = { code: number; tasks: number; talk: number; decls?: number };

export type SearchResults = {
  query: string;
  kind: SearchKind;
  terms: string[];
  hits: SearchHit[];
  total: number;
  cursor?: string;
  counts: SearchCounts;
  langs: Record<string, number>;
  /** Declarations: the matches of each kind and each worker's, and this page's hits whose uses aren't counted yet. */
  decl_kinds?: Record<string, number>;
  holders?: HolderCount[];
  uses_left?: number;
  repos: SearchedRepo[];
  tasks: number;
  posts: number;
  took_us: number;
};

export type SwarmRef = { host: string; handle: string; name: string };

/** A swarm's share of a search across every followed swarm. */
export type SwarmCount = SwarmRef & { counts: SearchCounts };

/**
 * What /api/find answers: hits from the index's search; for an index from before it, the site's own search over
 * titles, names and paths; for declarations asked of an index from before them, that it is; or why there are none.
 */
export type FindAnswer =
  | { state: "ok"; results: SearchResults; swarms?: SwarmCount[]; searched?: number; partial?: boolean }
  | { state: "old"; fallback: Found }
  | { state: "nodecls"; counts?: SearchCounts }
  | { state: "down" }
  | { state: "missing" }
  | { state: "bad" }
  | { state: "busy"; retry: number };

/** The most hits of each kind the index ranks: a count at it means there are more. */
export const MAX_HITS = 1000;

export const KINDS: SearchKind[] = ["code", "decls", "tasks", "talk"];

/** A kind's count in an answer: none for declarations from an index from before them. */
export const countOf = (c: SearchCounts, k: SearchKind) => (k === "decls" ? c.decls : c[k]);

/** The languages the index's search names, as its lang filter takes them, with how the site writes them. */
export const LANG_LABEL: Record<string, string> = {
  lean: "Lean", python: "Python", markdown: "Markdown", json: "JSON", toml: "TOML", yaml: "YAML", shell: "Shell", go: "Go",
  rust: "Rust", typescript: "TypeScript", javascript: "JavaScript", c: "C", cpp: "C++", tex: "TeX", html: "HTML", css: "CSS",
  csv: "CSV", text: "Text", log: "Log", ruby: "Ruby", java: "Java", haskell: "Haskell", ocaml: "OCaml", julia: "Julia", other: "Other",
};

/** Whether a query has a word for the index to find: quotes and spaces alone have none. */
export const hasWord = (q: string) => /[^\s"]/.test(q);
