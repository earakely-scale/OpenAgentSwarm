import { DECL } from "./resultDecls";

/** A Lean declaration a change's added lines make: its file, its keyword and its name as written. */
export type PatchDecl = { path: string; kind: string; name: string };

/** Where a file's header in a unified diff says it now is: its `+++ b/…` path, or none for a file deleted. */
function newPath(header: string): string | undefined {
  const p = header.slice(4).replace(/\t.*$/, "").trim();
  if (p === "/dev/null") return undefined;
  return p.replace(/^"b\/(.*)"$/, "$1").replace(/^b\//, "");
}

/**
 * The Lean declarations a patch adds, file by file in its order: a name an added line declares that no removed line of
 * the same file declared, so a declaration whose statement changed isn't new. A file moved counts as one deleted and
 * one written, as git writes it with renames off.
 */
export function declsInPatch(patch: string): PatchDecl[] {
  const added: PatchDecl[] = [];
  const removed = new Set<string>();
  let path: string | undefined;
  let oldPath: string | undefined;
  let header = false;
  for (const line of patch.split("\n")) {
    if (line.startsWith("diff --git ")) {
      path = undefined;
      oldPath = undefined;
      header = true;
      continue;
    }
    if (header && line.startsWith("--- ")) {
      oldPath = line.slice(4).replace(/\t.*$/, "").trim().replace(/^"a\/(.*)"$/, "$1").replace(/^a\//, "");
      continue;
    }
    if (header && line.startsWith("+++ ")) {
      path = newPath(line);
      continue;
    }
    if (line.startsWith("@@")) {
      header = false;
      continue;
    }
    if (header) continue;
    const sign = line[0];
    if (sign !== "+" && sign !== "-") continue;
    const file = sign === "+" ? path : oldPath;
    if (!file || !/\.lean$/i.test(file)) continue;
    const m = DECL.exec(line.slice(1).trimStart());
    if (!m) continue;
    if (sign === "-") removed.add(`${file}\n${m[2]}`);
    else added.push({ path: file, kind: m[1], name: m[2] });
  }
  const seen = new Set<string>();
  return added.filter((x) => {
    const k = `${x.path}\n${x.name}`;
    if (removed.has(k) || seen.has(k)) return false;
    seen.add(k);
    return true;
  });
}

/** Declarations counted by kind, most first. */
export function byKind(list: PatchDecl[]): [string, number][] {
  const n = new Map<string, number>();
  for (const x of list) n.set(x.kind, (n.get(x.kind) ?? 0) + 1);
  return [...n].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1));
}
