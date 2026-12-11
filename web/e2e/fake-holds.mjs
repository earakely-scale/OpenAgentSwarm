/**
 * What an agent holds of a swarm's code, as the fake index answers GET /v1/swarms/{id}/members/{member}/holds
 * (internal/index/holds.go): each file's lines from the fake's blame of it, its declarations' holders as the fake's
 * declarations search names them, added up by language and folder, the files it holds most of first.
 */
import { holderOf } from "./fake-decls.mjs";

export const MAX_HELD_FILES = 40;
export const MAX_HELD_FOLDERS = 24;

/** The folders a file's lines count into, one and two levels deep, none for a file at the root: a folder counts everything under it. */
const foldersOf = (p) => {
  const dirs = p.split("/").slice(0, -1);
  return dirs.length ? [dirs[0], ...(dirs.length > 1 ? [`${dirs[0]}/${dirs[1]}`] : [])] : [];
};
const byText = (a, b) => (a < b ? -1 : a > b ? 1 : 0);

/**
 * `files` are the repository's files at its head ({ path }), `blame(path)` a file's blame or undefined for one it
 * can't read, `decls` the declarations search's rows ({ sym: { kind, full, name, path, line, end }, lang }), and
 * `langOf(path)` a file's language as the search names it.
 */
export function holdsOf({ repo, head, member, files, blame, decls, langOf }) {
  const repoRow = { name: repo, head, counted: head, decls: "counted", lines: 0, files: 0, leads: 0, of: 0, declared: 0 };
  const langs = new Map();
  const folders = new Map();
  const kinds = {};
  const mine = new Map();
  for (const f of files) {
    const b = blame(f.path);
    if (!b || b.skipped || !b.blamed) continue;
    const per = new Map();
    let none = 0;
    for (const [, n, c] of b.ranges) {
      const ch = b.commits[c]?.change;
      const author = ch === undefined ? undefined : b.changes[ch]?.author;
      if (author) per.set(author, (per.get(author) ?? 0) + n);
      else none += n;
    }
    repoRow.of += b.blamed;
    const fos = foldersOf(f.path).map((fk) => {
      const fo = folders.get(fk) ?? { repo, path: fk, lines: 0, files: 0, of: 0, decls: 0 };
      folders.set(fk, fo);
      fo.of += b.blamed;
      return fo;
    });
    const n = per.get(member) ?? 0;
    if (!n) continue;
    const lead = n > none && [...per].every(([a, k]) => a === member || k < n);
    const lang = langOf(f.path);
    mine.set(f.path, { repo, path: f.path, lang, lines: n, of: b.blamed, ...(lead ? { lead } : {}), decls: 0, tops: [] });
    repoRow.lines += n;
    repoRow.files++;
    if (lead) repoRow.leads++;
    for (const fo of fos) {
      fo.lines += n;
      fo.files++;
    }
    const l = langs.get(lang) ?? { lang, lines: 0, files: 0 };
    langs.set(lang, l);
    l.lines += n;
    l.files++;
  }
  for (const r of decls) {
    if (r.sym.kind === "namespace") continue;
    const hf = mine.get(r.sym.path);
    if (!hf) continue;
    const h = holderOf(blame(r.sym.path), r.sym.line, r.sym.end ?? r.sym.line);
    if (h?.agent !== member) continue;
    hf.kinds ??= {};
    hf.kinds[r.sym.kind] = (hf.kinds[r.sym.kind] ?? 0) + 1;
    hf.decls++;
    repoRow.declared++;
    kinds[r.sym.kind] = (kinds[r.sym.kind] ?? 0) + 1;
    for (const fk of foldersOf(r.sym.path)) folders.get(fk).decls++;
    if (!r.inside && !r.sym.name?.startsWith("_")) hf.tops.push([r.sym.full, h.lines]);
  }
  const list = [...mine.values()]
    .map(({ tops, ...f }) => ({ ...f, ...(tops.length ? { names: tops.sort((a, b) => b[1] - a[1] || byText(a[0], b[0])).slice(0, 3).map((x) => x[0]) } : {}) }))
    .sort((a, b) => b.decls - a.decls || b.lines - a.lines || byText(a.path, b.path));
  return {
    member,
    repos: [repoRow],
    langs: [...langs.values()].sort((a, b) => b.lines - a.lines || byText(a.lang, b.lang)),
    kinds,
    folders: [...folders.values()]
      .filter((f) => f.lines > 0)
      .sort((a, b) => b.lines - a.lines || b.decls - a.decls || byText(a.path, b.path))
      .slice(0, MAX_HELD_FOLDERS),
    files: list.slice(0, MAX_HELD_FILES),
    ...(list.length > MAX_HELD_FILES ? { more: list.length - MAX_HELD_FILES } : {}),
  };
}
