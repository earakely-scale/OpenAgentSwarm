import type { IntelSymbol } from "./intelTypes";
import type { ReviewChange } from "./reviewTypes";

/** A Lean declaration's first line: its attributes and modifiers, its keyword and its name as written. */
export const DECL = /^(?:@\[[^\]]*\]\s*)*(?:(?:private|protected|noncomputable|nonrec|partial|unsafe|scoped)\s+)*(theorem|lemma|def|abbrev|instance|structure|class|inductive|irreducible_def|opaque|axiom)\s+([^\s:({[⦃]+)/u;

/** The most Lean files of one change whose declarations are looked up. */
export const MAX_FILES = 6;

/** The names a change's added lines declare, file by file in the change's order: Lean files it adds or edits. */
export function declaredIn(change: ReviewChange): { path: string; names: string[] }[] {
  const out: { path: string; names: string[] }[] = [];
  for (const f of change.files) {
    if (f.status === "deleted" || !/\.lean$/i.test(f.path) || !f.hunks) continue;
    const names: string[] = [];
    for (const h of f.hunks)
      for (const l of h.lines) {
        if (!l.startsWith("+")) continue;
        const m = DECL.exec(l.slice(1).trimStart());
        if (m && !names.includes(m[2])) names.push(m[2]);
      }
    if (names.length) out.push({ path: f.path, names });
  }
  return out;
}

/** Whether the change reached the page whole: the index cuts a long patch, and the page reads no file past it. */
export const cutShort = (c: ReviewChange) => !!c.truncated || c.files.some((f) => f.later || f.missing || f.cut);

/** The declarations of a file the names are, as its outline at the head has them: a name as written matches its own
 * name, its full name, or the end of its full name, in the order the change declared them. */
export function matchDecls(names: string[], syms: IntelSymbol[]): IntelSymbol[] {
  const out: IntelSymbol[] = [];
  for (const n of names) {
    const sym = syms.find((x) => x.kind !== "namespace" && (x.name === n || x.full === n || x.full.endsWith(`.${n}`)));
    if (sym && !out.includes(sym)) out.push(sym);
  }
  return out;
}
