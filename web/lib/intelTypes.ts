/**
 * The index's code navigation (internal/index/intel.go): a file's outline and what its names mean, where a name is
 * declared, and a declaration's uses. Every name and text in it is member-written.
 */

export type IntelSymbol = {
  kind: string;
  name: string;
  full: string;
  path: string;
  line: number;
  head: number;
  end: number;
  col?: number;
  depth?: number;
  signature?: string;
  doc?: string;
  private?: boolean;
  files?: number;
};

export type Resolution = {
  name: string;
  how: "scope" | "import" | "field" | "namespace" | "module";
  sure: boolean;
  symbols?: number[];
  elsewhere?: number[];
};

export type Symbols = {
  repo: string;
  path: string;
  ref: string;
  building?: boolean;
  lang: string;
  lines: number;
  symbols: IntelSymbol[];
  elsewhere: IntelSymbol[];
  resolved: Resolution[];
  /** [line, column, length, entry of resolved], columns in UTF-16 code units. */
  uses: [number, number, number, number][];
  truncated?: boolean;
};

export type Definition = {
  repo: string;
  name: string;
  path?: string;
  line?: number;
  ref: string;
  building?: boolean;
  how?: Resolution["how"] | "local";
  sure: boolean;
  targets: IntelSymbol[];
};

export type RefHit = { path: string; line: number; col: number; len: number; text: string; sure: boolean; in?: string };

export type References = {
  repo: string;
  name: string;
  ref: string;
  building?: boolean;
  declarations: IntelSymbol[];
  /** Uses that surely mean it, and the files they are in. */
  total: number;
  files: number;
  /** Uses that may mean it, and the files they are in; a file can hold both kinds. */
  maybe: number;
  maybe_files: number;
  hits: RefHit[];
  cursor?: string;
  truncated?: boolean;
};

export type IntelOp = "symbols" | "definition" | "references";

/**
 * What /api/intel answers, always a 200: the index's answer; or that the index is still reading the repository (try
 * again after `retry` seconds), is from before code navigation, hasn't the file, or can't be read; or that this
 * visitor asks too fast.
 */
export type IntelAnswer<T> =
  | { state: "ok"; data: T }
  | { state: "building"; retry: number }
  | { state: "old" }
  | { state: "missing" }
  | { state: "down" }
  | { state: "bad" }
  | { state: "busy"; retry: number };

/** The languages the index navigates. */
export const NAVIGATED = new Set(["lean", "python"]);

/** A file's language as the index names it, from its extension. */
export const intelLang = (path: string) => (/\.lean$/i.test(path) ? "lean" : /\.py$/i.test(path) ? "python" : undefined);
