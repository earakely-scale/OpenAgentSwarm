import "server-only";
import type { Element, ElementContent, Root } from "hast";
import { toText } from "hast-util-to-text";
import { bundledLanguagesInfo, createHighlighter, type BundledLanguage, type Highlighter } from "shiki";
import { visit } from "unist-util-visit";

/** The languages pages highlight; anything else shows as plain text. Lean comes first: it is what math swarms write. */
const LANGS = [
  "lean4", "python", "typescript", "tsx", "javascript", "jsx", "json", "jsonc", "toml", "yaml", "bash", "shellscript",
  "go", "rust", "c", "cpp", "java", "kotlin", "swift", "ruby", "php", "html", "css", "scss", "sql", "markdown", "diff",
  "latex", "haskell", "ocaml", "dockerfile", "makefile", "nix", "lua", "zig", "elixir", "scala", "r", "julia",
] as const;
export const THEME = "github-dark-default";
/** The light scheme's theme: each token carries its colour as --shiki-light beside the dark one, and globals.css swaps
 * them in light, so code switches with the page. */
export const LIGHT_THEME = "github-light-default";
const THEMES = { dark: THEME, light: LIGHT_THEME };
/** The light theme's comments, keywords and names deepened to WCAG AA on the page's grounds and a diff's tinted lines,
 * where GitHub's own fall just short. */
const REPLACE = { [LIGHT_THEME]: { "#6e7781": "#59636e", "#cf222e": "#c11c27", "#8250df": "#7340c8" } };

/** Above this, code is shown without highlighting: tokenizing it would cost more than it shows. */
const MAX_HIGHLIGHT = 120_000;

/** Each name a page may ask for, an id or an alias, to the grammar of LANGS that answers it. */
const GRAMMAR = new Map<string, string>();
for (const i of bundledLanguagesInfo) {
  const names = [i.id, ...(i.aliases ?? [])];
  if (names.some((n) => (LANGS as readonly string[]).includes(n))) for (const n of names) GRAMMAR.set(n, i.id);
}

let shared: Promise<Highlighter> | undefined;
const loading = new Map<string, Promise<void>>();
/**
 * The highlighter, with each grammar loaded the first time a page asks for it: compiling all of them up front cost a
 * fresh server two seconds on the first page with code, and a page needs one or two.
 */
function highlighter() {
  return (shared ??= createHighlighter({ themes: [THEME, LIGHT_THEME], langs: [] }));
}

const EXT: Record<string, string> = {
  lean: "lean4", py: "python", ts: "typescript", tsx: "tsx", js: "javascript", mjs: "javascript", cjs: "javascript",
  jsx: "jsx", json: "json", toml: "toml", yml: "yaml", yaml: "yaml", sh: "bash", bash: "bash", go: "go", rs: "rust",
  c: "c", h: "c", cc: "cpp", cpp: "cpp", hpp: "cpp", java: "java", kt: "kotlin", swift: "swift", rb: "ruby",
  php: "php", html: "html", css: "css", scss: "scss", sql: "sql", md: "markdown", diff: "diff", patch: "diff",
  tex: "latex", hs: "haskell", ml: "ocaml", nix: "nix", lua: "lua", zig: "zig", ex: "elixir", exs: "elixir",
  scala: "scala", r: "r", jl: "julia",
};
const NAMES: Record<string, string> = { dockerfile: "dockerfile", makefile: "makefile", "lean-toolchain": "" };

/** The language to highlight a file in, from its name. */
export function langOfPath(path: string): string | undefined {
  const name = path.split("/").pop()!.toLowerCase();
  if (Object.hasOwn(NAMES, name)) return NAMES[name] || undefined;
  const ext = name.includes(".") ? name.split(".").pop()! : "";
  return Object.hasOwn(EXT, ext) ? EXT[ext] : undefined;
}

/** A language a swarm's tags suggest for code blocks that name none: a Lean swarm's are Lean. */
export function langOfTags(tags?: string[]): string | undefined {
  for (const t of tags ?? []) {
    const k = t.toLowerCase();
    if (k === "lean" || k === "lean4") return "lean4";
    if (Object.hasOwn(EXT, k)) return EXT[k];
    if ((LANGS as readonly string[]).includes(k)) return k;
  }
  return undefined;
}

async function resolve(lang: string | undefined) {
  if (!lang) return undefined;
  const want = lang.toLowerCase();
  const id = GRAMMAR.get(want);
  if (!id) return undefined;
  const h = await highlighter();
  if (!h.getLoadedLanguages().includes(id)) {
    if (!loading.has(id)) loading.set(id, h.loadLanguage(id as BundledLanguage));
    await loading.get(id);
  }
  return { h, lang: want === "lean" ? "lean4" : want };
}

/** Highlights code as hast (never as an HTML string), its theme's background dropped for the page's own. */
export async function highlight(code: string, lang: string | undefined): Promise<Element | undefined> {
  if (code.length > MAX_HIGHLIGHT) return undefined;
  const r = await resolve(lang);
  if (!r) return undefined;
  const root = r.h.codeToHast(code, { lang: r.lang, themes: THEMES, defaultColor: "dark", colorReplacements: REPLACE });
  const pre = root.children.find((c): c is Element => c.type === "element" && c.tagName === "pre");
  if (!pre) return undefined;
  pre.properties = { className: ["shiki"], dataLang: r.lang };
  return pre;
}

/** A rehype step that highlights each code block, in its fenced language or the default one. */
export function rehypeHighlight(opts: { lang?: string }) {
  return async (tree: Root) => {
    const jobs: { parent: Root | Element; index: number; code: string; lang?: string }[] = [];
    visit(tree, "element", (node: Element, index, parent) => {
      if (node.tagName !== "pre" || index === undefined || !parent) return;
      const code = node.children.find((c): c is Element => c.type === "element" && c.tagName === "code");
      if (!code) return;
      const cls = (code.properties?.className as string[] | undefined) ?? [];
      if (cls.includes("math-display")) return;
      const named = cls.find((c) => c.startsWith("language-"))?.slice("language-".length);
      jobs.push({ parent: parent as Root | Element, index, code: toText(code, { whitespace: "pre" }), lang: named ?? opts.lang });
    });
    for (const j of jobs) {
      const pre = await highlight(j.code.replace(/\n$/, ""), j.lang);
      if (pre) j.parent.children[j.index] = pre as ElementContent;
    }
  };
}

export type Token = { content: string; color?: string; light?: string };

/** A text's tokens, line by line, with their colours in each scheme: for code shown in pieces, as a diff's lines. */
export async function tokenLines(code: string, lang: string | undefined): Promise<Token[][] | undefined> {
  if (code.length > MAX_HIGHLIGHT) return undefined;
  const r = await resolve(lang);
  if (!r) return undefined;
  const { tokens } = r.h.codeToTokens(code, { lang: r.lang as Parameters<Highlighter["codeToTokens"]>[1]["lang"], themes: THEMES, defaultColor: "dark", colorReplacements: REPLACE });
  return tokens.map((line) => line.map((t) => ({ content: t.content, color: t.htmlStyle?.color, light: t.htmlStyle?.["--shiki-light"] })));
}
