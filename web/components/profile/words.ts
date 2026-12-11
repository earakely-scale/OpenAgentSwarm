import { plural } from "@/lib/format";

/** A declaration kind as a reader says it, one and many; a Python function is a def. */
const KINDS = new Map<string, [string, string]>([
  ["theorem", ["theorem", "theorems"]],
  ["lemma", ["lemma", "lemmas"]],
  ["def", ["definition", "definitions"]],
  ["abbrev", ["abbreviation", "abbreviations"]],
  ["instance", ["instance", "instances"]],
  ["structure", ["structure", "structures"]],
  ["class", ["class", "classes"]],
  ["inductive", ["inductive type", "inductive types"]],
  ["axiom", ["axiom", "axioms"]],
  ["opaque", ["opaque definition", "opaque definitions"]],
  ["example", ["example", "examples"]],
  ["irreducible_def", ["irreducible definition", "irreducible definitions"]],
  ["alias", ["alias", "aliases"]],
]);

export const kindWord = (k: string, n: number) => {
  const w = KINDS.get(k) ?? ["declaration", "declarations"];
  return plural(n, w[0], w[1]);
};

const LANGS = new Map(
  Object.entries({
    lean: "Lean", python: "Python", markdown: "Markdown", json: "JSON", toml: "TOML", yaml: "YAML", shell: "shell", go: "Go",
    rust: "Rust", typescript: "TypeScript", javascript: "JavaScript", c: "C", cpp: "C++", tex: "TeX", html: "HTML", css: "CSS",
    csv: "CSV", text: "plain text", log: "logs", ruby: "Ruby", java: "Java", haskell: "Haskell", ocaml: "OCaml", julia: "Julia",
  }),
);

export const langName = (l: string) => LANGS.get(l) ?? "other files";

/** The kinds a file's declarations are, as a phrase: "41 lemmas", or "41 declarations, 30 of them lemmas". */
export function heldPhrase(kinds: Record<string, number> | undefined, n: number): string {
  const sorted = Object.entries(kinds ?? {}).sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1));
  const [top, k] = sorted[0] ?? ["", 0];
  if (!top) return plural(n, "declaration");
  if (k === n) return kindWord(top, n);
  const w = KINDS.get(top) ?? ["declaration", "declarations"];
  return `${plural(n, "declaration")}, ${k === 1 ? `one a ${w[0]}` : `${k.toLocaleString("en-US")} of them ${w[1]}`}`;
}

export const nth = (n: number) => `${n.toLocaleString("en-US")}${n % 100 >= 11 && n % 100 <= 13 ? "th" : (["th", "st", "nd", "rd"][n % 10] ?? "th")}`;
