import "server-only";
import { colourPair } from "./codeColour";
import { langOfPath, tokenLines, type Token } from "./highlight";
import type { FileLines, Hunk, ReviewChange, ReviewFile } from "./reviewTypes";
import type { Diff } from "./types";

/** Characters of a change's lines a page carries; the browser reads the rest of a longer change when it needs it. */
const INLINE_CHARS = 48_000;
/** Characters coloured per change in all, and per side of a file; past them, lines show plain. */
const COLOUR_CHARS = 400_000;
const COLOUR_SIDE = 120_000;
/** Deleted and added files compared for a move at most (their product); a larger change pairs only identical ones. */
const PAIRS = 400;
/** Lines a moved file may have for its edits to be worked out line by line. */
const MOVE_LINES = 3000;

type Raw = {
  a?: string;
  b?: string;
  hdr: string;
  added: boolean;
  deleted: boolean;
  binary: boolean;
  oldMode?: string;
  newMode?: string;
  oldBlob?: string;
  newBlob?: string;
  hunks: Hunk[];
  cut: boolean;
};

const ESC: Record<string, number> = { a: 7, b: 8, t: 9, n: 10, v: 11, f: 12, r: 13, '"': 34, "\\": 92 };

/** A path as git quotes one with unusual characters: C escapes, and octal for raw bytes. */
function unquote(s: string): string {
  const body = s.slice(1, s.length > 1 && s.endsWith('"') ? -1 : undefined);
  const enc = new TextEncoder();
  const bytes: number[] = [];
  for (let i = 0; i < body.length; ) {
    const cp = body.codePointAt(i)!;
    const ch = String.fromCodePoint(cp);
    i += ch.length;
    if (ch !== "\\") {
      bytes.push(...enc.encode(ch));
      continue;
    }
    const n = body[i] ?? "";
    if (/[0-7]/.test(n)) {
      const oct = /^[0-7]{1,3}/.exec(body.slice(i))![0];
      bytes.push(parseInt(oct, 8) & 255);
      i += oct.length;
    } else {
      bytes.push(Object.hasOwn(ESC, n) ? ESC[n] : n.charCodeAt(0) & 255);
      i += 1;
    }
  }
  return new TextDecoder().decode(new Uint8Array(bytes));
}

/** The end of a quoted path that starts a string, past its closing quote. */
function quoted(s: string): number {
  for (let i = 1; i < s.length; i++) {
    if (s[i] === "\\") i++;
    else if (s[i] === '"') return i + 1;
  }
  return s.length;
}

/** A path of a `---` or `+++` line: undefined for /dev/null. Git ends one holding a space with a tab. */
function sidePath(s: string, prefix: string): string | undefined {
  let t = s.endsWith("\t") ? s.slice(0, -1) : s;
  if (t === "/dev/null") return undefined;
  if (t.startsWith('"')) t = unquote(t);
  return t.startsWith(prefix) ? t.slice(prefix.length) : t;
}

/** The path a `diff --git a/X b/X` line names; with renames off, both sides name the same one. */
function headerPath(rest: string): string {
  if (rest.startsWith('"')) {
    const end = quoted(rest);
    const second = rest.slice(end + 1);
    const p = second.startsWith('"') ? unquote(second) : second;
    return p.startsWith("b/") ? p.slice(2) : p;
  }
  const len = (rest.length - 5) / 2;
  if (Number.isInteger(len) && rest.startsWith("a/") && rest.slice(2 + len, 5 + len) === " b/" && rest.slice(2, 2 + len) === rest.slice(5 + len)) {
    return rest.slice(5 + len);
  }
  const b = rest.lastIndexOf(" b/");
  if (b >= 0) return rest.slice(b + 3);
  return rest.startsWith("a/") ? rest.slice(2) : rest;
}

/** A unified diff, file by file, as git writes one: headers, modes, blob ids and hunks. */
export function parsePatch(patch: string, truncated = false): Raw[] {
  const out: Raw[] = [];
  let f: Raw | undefined;
  let h: Hunk | undefined;
  let oLeft = 0;
  let nLeft = 0;
  const lines = patch.split("\n");
  if (lines[lines.length - 1] === "") lines.pop();
  for (const raw of lines) {
    const line = raw.endsWith("\r") ? raw.slice(0, -1) : raw;
    if (h && (oLeft > 0 || nLeft > 0 || line.startsWith("\\"))) {
      const c = line === "" ? " " : line[0];
      if (c === " " || c === "+" || c === "-" || c === "\\") {
        h.lines.push(line === "" ? " " : line);
        if (c === "+") nLeft--;
        else if (c === "-") oLeft--;
        else if (c === " ") {
          oLeft--;
          nLeft--;
        }
        continue;
      }
    }
    h = undefined;
    if (line.startsWith("diff --git ")) {
      f = { hdr: headerPath(line.slice(11)), added: false, deleted: false, binary: false, hunks: [], cut: false };
      out.push(f);
      continue;
    }
    if (!f) continue;
    const m = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@ ?(.*)$/.exec(line);
    if (m) {
      h = { o: +m[1], oc: m[2] === undefined ? 1 : +m[2], n: +m[3], nc: m[4] === undefined ? 1 : +m[4], lines: [] };
      if (m[5]) h.head = m[5].slice(0, 300);
      oLeft = h.oc;
      nLeft = h.nc;
      f.hunks.push(h);
    } else if (line.startsWith("--- ")) f.a = sidePath(line.slice(4), "a/");
    else if (line.startsWith("+++ ")) f.b = sidePath(line.slice(4), "b/");
    else if (line.startsWith("new file mode ")) {
      f.added = true;
      f.newMode = line.slice(14);
    } else if (line.startsWith("deleted file mode ")) {
      f.deleted = true;
      f.oldMode = line.slice(18);
    } else if (line.startsWith("old mode ")) f.oldMode = line.slice(9);
    else if (line.startsWith("new mode ")) f.newMode = line.slice(9);
    else if (line.startsWith("index ")) {
      const ix = /^index ([0-9a-f]+)\.\.([0-9a-f]+)/.exec(line);
      if (ix) {
        f.oldBlob = ix[1];
        f.newBlob = ix[2];
      }
    } else if (line.startsWith("Binary files ") || line === "GIT binary patch") {
      f.binary = true;
      if (line.startsWith("Binary files /dev/null and ")) f.added = true;
      else if (line.endsWith(" and /dev/null differ")) f.deleted = true;
    }
  }
  const last = out[out.length - 1];
  if (last && (oLeft > 0 || nLeft > 0 || (truncated && !patch.endsWith("\n")))) last.cut = true;
  return out;
}

const zero = (s?: string) => !s || /^0+$/.test(s);
const sameBlob = (x?: string, y?: string) => !zero(x) && !zero(y) && x!.length >= 7 && y!.length >= 7 && (x!.startsWith(y!) || y!.startsWith(x!));
const ext = (p: string) => {
  const name = p.slice(p.lastIndexOf("/") + 1);
  return name.includes(".") ? name.slice(name.lastIndexOf(".") + 1).toLowerCase() : name.toLowerCase();
};

/** A short stable anchor for a file's section, from its path. */
function anchor(path: string): string {
  let x = 0x811c9dc5;
  for (let i = 0; i < path.length; i++) {
    x ^= path.charCodeAt(i);
    x = Math.imul(x, 0x01000193) >>> 0;
  }
  return "f-" + x.toString(36);
}

/** The side of a whole-file hunk: every line a file had or has, when the patch holds it all. */
const body = (f: ReviewFile, mark: "+" | "-") => (f.hunks ?? []).flatMap((h) => h.lines.filter((l) => l[0] === mark).map((l) => l.slice(1)));

/** How alike two texts are by their lines, 0 to 1: the lines they share, counted with repeats, over both. */
function alike(a: string[], b: string[]): number {
  if (!a.length || !b.length) return 0;
  const count = new Map<string, number>();
  for (const l of a) count.set(l, (count.get(l) ?? 0) + 1);
  let common = 0;
  for (const l of b) {
    const c = count.get(l);
    if (c) {
      common++;
      count.set(l, c - 1);
    }
  }
  return (2 * common) / (a.length + b.length);
}

type Edit = "=" | "-" | "+";

/** The lines to keep, remove and add to turn a into b: a longest common subsequence, after their shared ends. */
function lineEdits(a: string[], b: string[]): Edit[] | undefined {
  let pre = 0;
  while (pre < a.length && pre < b.length && a[pre] === b[pre]) pre++;
  let suf = 0;
  while (suf < a.length - pre && suf < b.length - pre && a[a.length - 1 - suf] === b[b.length - 1 - suf]) suf++;
  const x = a.slice(pre, a.length - suf);
  const y = b.slice(pre, b.length - suf);
  if ((x.length + 1) * (y.length + 1) > 4_000_000) return undefined;
  const n = x.length;
  const m = y.length;
  const lcs = Array.from({ length: n + 1 }, () => new Uint16Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) lcs[i][j] = x[i] === y[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
  const mid: Edit[] = [];
  let i = 0;
  let j = 0;
  while (i < n && j < m) {
    if (x[i] === y[j]) {
      mid.push("=");
      i++;
      j++;
    } else if (lcs[i + 1][j] >= lcs[i][j + 1]) {
      mid.push("-");
      i++;
    } else {
      mid.push("+");
      j++;
    }
  }
  while (i++ < n) mid.push("-");
  while (j++ < m) mid.push("+");
  return [...Array<Edit>(pre).fill("="), ...mid, ...Array<Edit>(suf).fill("=")];
}

/** Hunks as git would write them for a list of edits, with three lines around each change. */
function hunksOf(edits: Edit[], a: string[], b: string[], context = 3): Hunk[] {
  const at: { e: Edit; i: number; j: number }[] = [];
  let i = 0;
  let j = 0;
  for (const e of edits) {
    at.push({ e, i, j });
    if (e !== "+") i++;
    if (e !== "-") j++;
  }
  const keep = new Uint8Array(at.length);
  at.forEach((x, k) => {
    if (x.e === "=") return;
    for (let t = Math.max(0, k - context); t <= Math.min(at.length - 1, k + context); t++) keep[t] = 1;
  });
  const out: Hunk[] = [];
  let h: Hunk | undefined;
  at.forEach((x, k) => {
    if (!keep[k]) {
      h = undefined;
      return;
    }
    if (!h) {
      h = { o: x.i + 1, oc: 0, n: x.j + 1, nc: 0, lines: [] };
      out.push(h);
    }
    if (x.e === "=") {
      h.lines.push(" " + a[x.i]);
      h.oc++;
      h.nc++;
    } else if (x.e === "-") {
      h.lines.push("-" + a[x.i]);
      h.oc++;
    } else {
      h.lines.push("+" + b[x.j]);
      h.nc++;
    }
  });
  for (const x of out) {
    if (x.oc === 0) x.o--;
    if (x.nc === 0) x.n--;
  }
  return out;
}

/**
 * The index diffs with renames off, so a moved file comes as one deleted and one added. Pairs whose blobs are the same
 * become a move; with a small enough change, so do pairs of the same kind of file whose lines are at least half the
 * same, with the edits between them.
 */
function pairMoves(files: Work[]): Work[] {
  const gone = new Set<ReviewFile>();
  const dels = files.filter((f) => f.status === "deleted" && !f.cut && !f.missing);
  const adds = files.filter((f) => f.status === "added" && !f.cut && !f.missing);
  const blobs = new Map<ReviewFile, { old?: string; new?: string }>(files.map((f) => [f, f.blobs ?? {}]));
  const moved = new Map<ReviewFile, Work>();
  for (const d of dels) {
    const a = adds.find((x) => !moved.has(x) && sameBlob(blobs.get(d)!.old, blobs.get(x)!.new) && x.binary === d.binary && (x.binary || x.added > 0));
    if (!a) continue;
    moved.set(a, { ...a, from: d.path, status: "renamed", same: true, hunks: [], added: 0, removed: 0, size: 0 });
    gone.add(d);
  }
  const restD = dels.filter((d) => !gone.has(d) && !d.binary);
  const restA = adds.filter((a) => !moved.has(a) && !a.binary);
  if (restD.length * restA.length <= PAIRS) {
    const cands: { d: ReviewFile; a: ReviewFile; s: number; x: string[]; y: string[] }[] = [];
    for (const d of restD) {
      const x = body(d, "-");
      if (x.length > MOVE_LINES) continue;
      for (const a of restA) {
        if (ext(a.path) !== ext(d.path)) continue;
        const y = body(a, "+");
        if (y.length > MOVE_LINES) continue;
        const s = alike(x, y);
        if (s >= 0.5) cands.push({ d, a, s, x, y });
      }
    }
    cands.sort((p, q) => q.s - p.s);
    for (const c of cands) {
      if (gone.has(c.d) || moved.has(c.a)) continue;
      const edits = lineEdits(c.x, c.y);
      if (!edits) continue;
      const hunks = hunksOf(edits, c.x, c.y);
      const added = edits.filter((e) => e === "+").length;
      const removed = edits.filter((e) => e === "-").length;
      moved.set(c.a, { ...c.a, from: c.d.path, status: "renamed", same: added + removed === 0, hunks, added, removed, size: hunks.reduce((n, h) => n + h.lines.length, 0) });
      gone.add(c.d);
    }
  }
  return files.filter((f) => !gone.has(f)).map((f) => moved.get(f) ?? f);
}

type Work = ReviewFile & { blobs?: { old?: string; new?: string } };

/** Files in the order a tree lists them, so the diff reads as the tree does: a folder's folders, then its files. */
function treeOrder(a: string, b: string): number {
  const x = a.split("/");
  const y = b.split("/");
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const xd = i < x.length - 1;
    const yd = i < y.length - 1;
    if (xd !== yd) return xd ? -1 : 1;
    if (x[i] !== y[i]) return x[i].localeCompare(y[i], "en", { numeric: true }) || (x[i] < y[i] ? -1 : 1);
  }
  return x.length - y.length;
}

const pathOf = (r: Raw) => (r.deleted ? (r.a ?? r.hdr) : (r.b ?? r.a ?? r.hdr));

/** A patch's files in its order, each with the path it names, decoded as git quotes it, and its hunks. */
export function patchFiles(patch: string): { path: string; binary: boolean; hunks: Hunk[] }[] {
  return parsePatch(patch).map((r) => ({ path: pathOf(r), binary: r.binary, hunks: r.hunks }));
}

/** A file's status and paths from what its patch says. */
function fileOf(r: Raw): Work {
  const path = pathOf(r);
  let added = 0;
  let removed = 0;
  let size = 0;
  for (const h of r.hunks) {
    size += h.lines.length;
    for (const l of h.lines) {
      if (l[0] === "+") added++;
      else if (l[0] === "-") removed++;
    }
  }
  const f: Work = { id: "", path, status: r.added ? "added" : r.deleted ? "deleted" : "modified", added, removed, size, hunks: r.hunks, blobs: { old: r.oldBlob, new: r.newBlob } };
  if (r.binary) f.binary = true;
  if (r.cut) f.cut = true;
  if (!r.added && !r.deleted && r.oldMode && r.newMode && r.oldMode !== r.newMode) f.mode = `${r.oldMode} → ${r.newMode}`;
  return f;
}

/** A line's colours as runs of [length, palette index], adjacent runs of one colour joined; 0 when it has none. */
function runs(tokens: Token[] | undefined, palette: Map<string, number>): number[] | 0 {
  if (!tokens?.length) return 0;
  const out: number[] = [];
  for (const t of tokens) {
    if (!t.content) continue;
    const k = colourPair(t.color, t.light);
    const c = k ? (palette.get(k) ?? palette.set(k, palette.size).get(k)!) : -1;
    if (out.length && out[out.length - 1] === c) out[out.length - 2] += t.content.length;
    else out.push(t.content.length, c);
  }
  return out.length === 2 && out[1] === -1 ? 0 : out;
}

/**
 * Colours a file's lines in its language. The lines as they are (unchanged and added) and as they were (unchanged and
 * removed) are each tokenized as one text, so a construct spanning lines keeps its colours; `left` is the budget.
 */
async function colour(f: ReviewFile, palette: Map<string, number>, left: { chars: number }) {
  const lang = langOfPath(f.path);
  if (!lang || f.binary || !f.hunks?.length) return;
  const after: [Hunk, number][] = [];
  const before: [Hunk, number][] = [];
  for (const h of f.hunks) {
    h.lines.forEach((l, i) => {
      if (l[0] === " " || l[0] === "+") after.push([h, i]);
      if (l[0] === " " || l[0] === "-") before.push([h, i]);
    });
  }
  const text = (xs: [Hunk, number][]) => xs.map(([h, i]) => h.lines[i].slice(1)).join("\n");
  const a = text(after);
  const b = text(before);
  if (a.length > COLOUR_SIDE || b.length > COLOUR_SIDE || a.length + b.length > left.chars) return;
  left.chars -= a.length + b.length;
  const [ta, tb] = await Promise.all([tokenLines(a, lang), tokenLines(b, lang)]);
  for (const h of f.hunks) h.tok = h.lines.map(() => 0);
  after.forEach(([h, i], k) => {
    h.tok![i] = runs(ta?.[k], palette);
  });
  before.forEach(([h, i], k) => {
    if (h.lines[i][0] === "-") h.tok![i] = runs(tb?.[k], palette);
  });
}

/** Every file the index counted, in the review's order, with the patch's hunks for those it holds, moves paired, and
 * each with its section's anchor. */
function reviewFiles(diff: Pick<Diff, "patch" | "truncated" | "files">): Work[] {
  const patched = new Map<string, Work>();
  for (const r of parsePatch(diff.patch, diff.truncated)) {
    const f = fileOf(r);
    if (!patched.has(f.path)) patched.set(f.path, f);
  }
  const files: Work[] = [];
  const seen = new Set<string>();
  for (const s of diff.files ?? []) {
    if (seen.has(s.path)) continue;
    seen.add(s.path);
    const p = patched.get(s.path);
    if (p) {
      if (!p.cut) Object.assign(p, { added: s.added, removed: s.removed });
      if (s.binary) p.binary = true;
      files.push(p);
    } else {
      files.push({ id: "", path: s.path, status: "modified", added: s.added, removed: s.removed, binary: s.binary || undefined, missing: true, size: s.added + s.removed });
    }
  }
  for (const f of patched.values()) if (!seen.has(f.path)) files.push(f);

  const paired = pairMoves(files).sort((p, q) => treeOrder(p.path, q.path));
  const ids = new Set<string>();
  for (const f of paired) {
    let id = anchor(f.path);
    while (ids.has(id)) id += "x";
    ids.add(id);
    f.id = id;
    delete f.blobs;
  }
  return paired;
}

/** The review's section for each path a change's patch names: a move's for both the path it left and the one it took. */
export function reviewSections(diff: Pick<Diff, "patch" | "truncated" | "files">): Map<string, ReviewFile> {
  const at = new Map<string, ReviewFile>();
  for (const f of reviewFiles(diff)) {
    at.set(f.path, f);
    if (f.from) at.set(f.from, f);
  }
  return at;
}

/**
 * A change ready to review: every file the index counted, in its order, with the patch's hunks for those it holds,
 * moves paired, and the lines coloured. Past `inline` characters, files carry no lines and are marked `later`.
 */
export async function prepareChange(diff: Diff, inline = INLINE_CHARS): Promise<ReviewChange> {
  const paired = reviewFiles(diff);
  let chars = 0;
  for (const f of paired) {
    if (!f.hunks?.length) continue;
    chars += f.hunks.reduce((n, h) => n + h.lines.reduce((m, l) => m + l.length + 1, 0), 0);
    if (chars > inline) {
      delete f.hunks;
      f.later = true;
    }
  }
  const palette = new Map<string, number>();
  const left = { chars: COLOUR_CHARS };
  for (const f of paired) await colour(f, palette, left);
  return {
    key: `${diff.from ?? ""}..${diff.to}`,
    from: diff.from,
    to: diff.to,
    files: paired,
    palette: [...palette.keys()],
    added: paired.reduce((n, f) => n + f.added, 0),
    removed: paired.reduce((n, f) => n + f.removed, 0),
    ...(diff.truncated ? { truncated: true } : {}),
  };
}

/** A file's text at one commit as lines, coloured, for the unchanged lines between a patch's hunks. */
export async function prepareLines(text: string, path: string, truncated?: boolean): Promise<FileLines> {
  const lines = text.split("\n").map((l) => (l.endsWith("\r") ? l.slice(0, -1) : l));
  if (lines[lines.length - 1] === "") lines.pop();
  const palette = new Map<string, number>();
  const lang = langOfPath(path);
  const toks = lang && text.length <= COLOUR_SIDE ? await tokenLines(lines.join("\n"), lang) : undefined;
  const out: FileLines = { lines, palette: [] };
  if (toks) out.tok = lines.map((_, i) => runs(toks[i], palette));
  out.palette = [...palette.keys()];
  if (truncated) out.truncated = true;
  return out;
}
