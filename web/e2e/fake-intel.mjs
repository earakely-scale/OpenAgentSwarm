/**
 * The index's code navigation (internal/index/intel.go), in small, for the fake index: a file's outline and the names
 * it uses that resolve, where a name is declared, and a declaration's uses. A name resolves to a declaration of its own
 * file or of a file it imports that the fake holds whole (NAV's), and an import to the file it names; no scope rules
 * beyond that. NAV are files on big that no listing names, so its tree and counts stay as they were, made for the
 * suite: a definition in one file used across another, a doc comment with markup in it, names a plain object owns, and
 * an outline long enough to filter.
 */
export const NAV = new Map([
  [
    "Swarm/Nav/Basic.lean",
    [
      "import Mathlib.Data.Nat.Basic",
      "",
      "/-!",
      "# Fixtures the code views read",
      "-/",
      "",
      "namespace Swarm.Nav",
      "",
      "/-- The square of a number, `n * n`. -/",
      "def sq (n : ℕ) : ℕ := n * n",
      "",
      '/-- Squares are positive away from zero. </textarea><img src=x onerror="window.__xss=13"> -/',
      "theorem sq_pos {n : ℕ} (h : 0 < n) : 0 < sq n := Nat.mul_pos h h",
      "",
      "theorem sq_mono {m n : ℕ} (h : m ≤ n) : sq m ≤ sq n := Nat.mul_le_mul h h",
      "",
      "end Swarm.Nav",
      "",
    ].join("\n"),
  ],
  [
    "Swarm/Nav/Use.lean",
    [
      "import Swarm.Nav.Basic",
      "",
      "namespace Swarm.Nav",
      "",
      "/-- Every use of `sq` here links back to Basic. -/",
      "theorem sq_two : sq 2 = 4 := rfl",
      "",
      "theorem sq_pos_three : 0 < sq 3 := sq_pos (by norm_num)",
      "",
      "theorem twice (n : ℕ) (hn : 0 < n) : 0 < sq n + sq n := Nat.add_pos (sq_pos hn) (sq_pos hn)",
      "",
      "theorem __proto__ : sq 0 = 0 := rfl",
      "",
      "theorem constructor : __proto__ = __proto__ := rfl",
      "",
      "end Swarm.Nav",
      "",
    ].join("\n"),
  ],
  [
    "Swarm/Nav/Many.lean",
    ["namespace Swarm.Nav.Many", "", ..."abcdefghijklmn".split("").map((c, i) => `def ol_${c} : ℕ := ${i}`), "", "end Swarm.Nav.Many", ""].join("\n"),
  ],
  [
    // Modelled on erdos's ErdosSwarm/Erdos30.lean: the declaration the cite tests cite, Erdos30.card_le_h.
    "ErdosSwarm/Erdos30.lean",
    [
      "import Mathlib.Combinatorics.Additive.Sidon",
      "",
      "namespace ErdosSwarm.Erdos30",
      "",
      "/-- The largest Sidon subset of `[1, N]`, `h N`. -/",
      "noncomputable def h (N : ℕ) : ℕ := sSup {k | ∃ A : Finset ℕ, IsSidon (A : Set ℕ) ∧ A ⊆ Finset.Icc 1 N ∧ A.card = k}",
      "",
      "theorem h_bdd (N : ℕ) : BddAbove {k | ∃ A : Finset ℕ, IsSidon (A : Set ℕ) ∧ A ⊆ Finset.Icc 1 N ∧ A.card = k} := by",
      "  refine ⟨N, ?_⟩",
      "  rintro k ⟨A, -, hA, rfl⟩",
      "  simpa using Finset.card_le_card hA",
      "",
      // Its last line, 21, ends the first run of lines its blame credits to one change; the blank line and the comment
      // after it, which the index's end takes, are the next run's, another change's, and the blank line in its proof no one's.
      "/-- A Sidon subset of `[1, N]` has at most `h N` elements. -/",
      "theorem card_le_h {F : Finset ℕ} {N : ℕ} (hS : IsSidon (F : Set ℕ)) (hF : F ⊆ Finset.Icc 1 N) :",
      "    F.card ≤ h N := by",
      "  classical",
      "",
      "  -- `h N` bounds every size a Sidon subset of `[1, N]` reaches, and `F.card` is one.",
      "  apply le_csSup (h_bdd N)",
      "  refine ⟨F, hS, hF, ?_⟩",
      "  rfl",
      "",
      "-- The bound on a larger interval, from the one on a smaller.",
      "theorem card_le_h_of_le {F : Finset ℕ} {M N : ℕ} (hS : IsSidon (F : Set ℕ)) (hF : F ⊆ Finset.Icc 1 M) (hMN : M ≤ N) : F.card ≤ h N := by",
      "  exact card_le_h hS (hF.trans (Finset.Icc_subset_Icc_right hMN))",
      "",
      "end ErdosSwarm.Erdos30",
      "",
    ].join("\n"),
  ],
  [
    "tools/nav/core.py",
    ['"""Fixtures the code views read."""', "", "", "def helper(x):", '    """Doubles x."""', "    return 2 * x", "", "", "def uses_helper():", "    def twice(y):", "        return helper(y) + helper(y)", "", "    return twice(2) + helper(3)", ""].join("\n"),
  ],
  ["tools/nav/cli.py", ["from core import helper", "", "", "def main():", "    return helper(1)", ""].join("\n")],
]);

const LEAN_DECL = /^(?:@\[[^\]]*\]\s*)*(?:(?:private|protected|noncomputable)\s+)*(theorem|lemma|def|abbrev|structure|instance|class|inductive)\s+([^\s:({[⦃⟨]+)/;
const PY_DECL = /^(\s*)(def|class)\s+([A-Za-z_]\w*)/;
const NAME = /[A-Za-z_][A-Za-z0-9_'.]*/g;
const langOf = (p) => (p.endsWith(".lean") ? "lean" : p.endsWith(".py") ? "python" : "");

/** A file's declarations and namespaces, in order, each with its place, signature and doc comment. */
export function outline(path, text) {
  const lang = langOf(path);
  const lines = text.replace(/\n$/, "").split("\n");
  const out = [];
  const spaces = [];
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    if (lang === "lean") {
      const ns = /^namespace (\S+)/.exec(l);
      if (ns) {
        const close = lines.findIndex((x, j) => j > i && x === `end ${ns[1]}`);
        const sym = { kind: "namespace", name: ns[1], full: ns[1], path, line: i + 1, head: i + 1, end: close < 0 ? lines.length : close + 1, col: 10, files: 1 };
        spaces.push(sym);
        out.push(sym);
        continue;
      }
      const m = LEAN_DECL.exec(l);
      if (!m) continue;
      const doc = /^\/--\s*(.*?)\s*-\/$/.exec(lines[i - 1] ?? "");
      const within = spaces.filter((s) => s.line < i + 1 && i + 1 <= s.end);
      let end = i + 1;
      // As the index's outline: a declaration runs to the next line of code at the first column, past blank lines and
      // line comments.
      while (end < lines.length && (lines[end] === "" || /^\s/.test(lines[end]) || lines[end].startsWith("--"))) end++;
      const sym = { kind: m[1], name: m[2], full: [...within.map((s) => s.full), m[2]].join("."), path, line: doc ? i : i + 1, head: i + 1, end: Math.max(i + 1, end), col: l.indexOf(m[2], m[0].length - m[2].length), depth: within.length, signature: l.split(" :=")[0] };
      if (doc) sym.doc = doc[1];
      out.push(sym);
    } else if (lang === "python") {
      const m = PY_DECL.exec(l);
      if (!m) continue;
      let end = i + 1;
      while (end < lines.length && (lines[end] === "" || lines[end].length - lines[end].trimStart().length > m[1].length)) end++;
      const doc = /^\s*"""(.*)"""$/.exec(lines[i + 1] ?? "");
      // In the functions and classes it is inside, as their indentation says.
      const around = out.filter((o) => o.head < i + 1 && i + 1 <= o.end && PY_DECL.exec(lines[o.head - 1])[1].length < m[1].length);
      const sym = { kind: m[2], name: m[3], full: [...around.map((o) => o.name), m[3]].join("."), path, line: i + 1, head: i + 1, end, col: m[1].length + m[2].length + 1, signature: l.trim() };
      if (around.length) sym.depth = around.length;
      if (doc) sym.doc = doc[1];
      out.push(sym);
    }
  }
  return { lang, lines, symbols: out };
}

/** What a file's names resolve to: [line, column, length, the symbol it means], in order. */
function linksOf(path, text, read) {
  const own = outline(path, text);
  const known = new Map();
  const add = (sym) => (known.has(sym.name) ? known.get(sym.name).push(sym) : known.set(sym.name, [sym]));
  own.symbols.filter((x) => x.kind !== "namespace").forEach(add);
  const links = [];
  own.lines.forEach((l, i) => {
    const code = own.lang === "lean" ? l.split("--")[0] : l.split("#")[0];
    if (/^\s*(\/-|-\/|"""|end |namespace )/.test(code) || /^\s*"""/.test(code)) return;
    const imp = own.lang === "lean" ? /^import (\S+)/.exec(code) : /^from (\S+) import (.+)$/.exec(code);
    if (imp) {
      const target = own.lang === "lean" ? imp[1].replaceAll(".", "/") + ".lean" : path.replace(/[^/]+$/, "") + imp[1] + ".py";
      const body = read(target);
      if (body === undefined) return;
      const mod = { kind: "module", name: imp[1], full: imp[1], path: target, line: 1, head: 1, end: body.split("\n").length };
      links.push([i + 1, code.indexOf(imp[1]), imp[1].length, [mod]]);
      if (NAV.has(target)) outline(target, body).symbols.filter((x) => x.kind !== "namespace").forEach(add);
      if (own.lang === "python") for (const n of imp[2].split(",").map((x) => x.trim())) if (known.has(n)) links.push([i + 1, code.indexOf(n, code.indexOf(" import ")), n.length, known.get(n)]);
      return;
    }
    for (const m of code.matchAll(NAME)) {
      const name = m[0].split(".").pop();
      const at = m.index + m[0].length - name.length;
      if (!known.has(name) || own.symbols.some((x) => x.head === i + 1 && x.col === at)) continue;
      links.push([i + 1, at, name.length, known.get(name)]);
    }
  });
  return { own, links };
}

/** A declaration's name whose definition the index answers is still being read (503). */
export const READING = "catching_up";

/** The Lean file every change the fake index gives edits, which its head holds (e2e/fake-index.mjs's REVIEW). */
const CHANGED = ["Swarm/Core/Bounds.lean"];

/** The answer to /symbols, /definition or /references on one swarm's repository, or a 404. */
export function intelAnswer(op, q, repo, read) {
  if (!repo || q.get("repo") !== repo.name) return [404, "not in this index"];
  const path = q.get("path") ?? "";
  if (op === "symbols") {
    if (!path || path.split("/").some((x) => x === "" || x === "." || x === "..")) return [400, "path is a file of the repository, relative, with no empty, . or .. parts"];
    const text = read(path);
    if (text === undefined) return [404, "not in this index"];
    const { own, links } = linksOf(path, text, read);
    const symbols = own.symbols;
    const elsewhere = [];
    const resolved = [];
    const keyOf = new Map();
    const uses = links.map(([line, col, len, to]) => {
      const res = { name: own.lines[line - 1].slice(col, col + len), how: to[0].kind === "module" ? "module" : to.some((x) => x.path !== path) ? (own.lang === "python" ? "import" : "scope") : "scope", sure: to.length === 1 };
      for (const t of to) {
        const i = symbols.indexOf(t);
        if (i >= 0) (res.symbols ??= []).push(i);
        else {
          let j = elsewhere.findIndex((x) => x.path === t.path && x.head === t.head && x.kind === t.kind);
          if (j < 0) j = elsewhere.push(t) - 1;
          (res.elsewhere ??= []).push(j);
        }
      }
      const key = JSON.stringify(res);
      if (!keyOf.has(key)) keyOf.set(key, resolved.push(res) - 1);
      return [line, col, len, keyOf.get(key)];
    });
    return [200, { repo: repo.name, path, ref: repo.head, lang: own.lang || "other", lines: own.lines.length, symbols, elsewhere, resolved, uses }];
  }
  const name = q.get("name") ?? "";
  if (!name || name.length > 200 || /[\s()]/.test(name)) return [400, "name is a name as the code writes it, dotted or not, at most 200 bytes"];
  // NAV's files, and the file at the head every fake change adds declarations to, so a result's declarations, read
  // from its change and the file's outline, are found by name as the index finds them.
  const texts = new Map([...NAV, ...CHANGED.map((p) => [p, read(p)]).filter(([, t]) => t !== undefined)]);
  const files = [...texts.keys()];
  // A declaration the index is still reading the code of, as it does for a minute or so after every accept.
  if (op === "definition" && name.split(".").pop() === READING) return [503, "the index is still reading this repository at its latest change", { "Retry-After": "5" }];
  if (op === "definition") {
    const line = Number(q.get("line") ?? 0);
    let to = [];
    if (path && line) {
      const text = read(path);
      if (text === undefined) return [404, "not in this index"];
      const { own, links } = linksOf(path, text, read);
      const hit = links.find(([l, c, n]) => l === line && text.split("\n")[l - 1].slice(c, c + n) === name.split(".").pop());
      const self = own.symbols.find((x) => x.head === line && x.name === name.split(".").pop() && x.kind !== "namespace");
      to = self ? [self] : hit ? hit[3] : [];
    } else to = files.flatMap((p) => outline(p, texts.get(p)).symbols.filter((x) => x.full === name || x.full.endsWith("." + name)));
    return [200, { repo: repo.name, name, ...(path ? { path, line } : {}), ref: repo.head, ...(to.length ? { how: "scope" } : {}), sure: to.length === 1, targets: to }];
  }
  const decls = files.flatMap((p) => outline(p, texts.get(p)).symbols.filter((x) => x.full === name && (!path || x.path === path)));
  if (!decls.length) return [404, "not in this index"];
  const hits = [];
  for (const p of files) {
    const { own, links } = linksOf(p, texts.get(p), read);
    for (const [line, col, len, to] of links) {
      if (!to.some((t) => t.path === decls[0].path && t.full === decls[0].full)) continue;
      const within = own.symbols.filter((x) => x.kind !== "namespace" && x.line <= line && line <= x.end).pop();
      hits.push({ path: p, line, col, len, text: own.lines[line - 1], sure: true, ...(within ? { in: within.full } : {}) });
    }
  }
  const cursor = Number(q.get("cursor") ?? 0) || 0;
  const limit = Math.min(Number(q.get("limit")) || 100, 500);
  const page = hits.slice(cursor, cursor + limit);
  return [200, { repo: repo.name, name, ref: repo.head, declarations: decls, total: hits.length, files: new Set(hits.map((x) => x.path)).size, maybe: 0, maybe_files: 0, hits: page, ...(cursor + limit < hits.length ? { cursor: String(cursor + limit) } : {}) }];
}
