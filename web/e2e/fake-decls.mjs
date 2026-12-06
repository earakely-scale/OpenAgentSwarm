/**
 * The index's declarations search (internal/index/searchnames.go), in small, for the fake index: a swarm's named
 * declarations and namespaces found by name, each term as the whole name or a dotted end of it (exact), its start or a
 * dotted part's (prefix), a part's start (part: at dots, underscores, case and digits), or its parts' starts in order
 * (fuzzy). Each term's class leads, a class lower in a language the swarm's tags don't name, then the swarm's own, then
 * how much of the name the terms cover.
 * A hit names its holder from the fake's blame of its file, and its uses as the fake's references count them; the
 * first ask of a query leaves every hit's uses past the page's third to the next ask, as the index does past its time.
 */

/** Text folded for matching, one character at a time so offsets stay: lower case, accents dropped. */
const foldChar = (c) => {
  const f = c.normalize("NFKD").replace(/\p{M}+/gu, "").toLowerCase();
  return f.length === c.length ? f : c.toLowerCase().length === c.length ? c.toLowerCase() : c;
};
const fold = (t) => Array.from(t, foldChar).join("");
const IDENT = /[\p{L}\p{N}_'₀-₉ₐ-ₜᵢ-ᵪ]/u;
const isIdent = (c) => !!c && IDENT.test(c);
const lower = (c) => /\p{Ll}/u.test(c ?? "");
const upper = (c) => /\p{Lu}/u.test(c ?? "");
const letter = (c) => /\p{L}/u.test(c ?? "");
const digit = (c) => /\p{N}/u.test(c ?? "");
/** Whether a name breaks into parts between a and b, as partBreak does. */
const breaks = (a, b) => a === "_" || b === "_" || (lower(a) && upper(b)) || (letter(a) && digit(b)) || (digit(a) && letter(b));

/** Each part of s, [start, end) in UTF-16 code units: the runs between dots, underscores and what no name holds. */
function parts(s) {
  const out = [];
  let start = -1;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === "." || c === "_" || !isIdent(c)) {
      if (start >= 0) out.push([start, i]);
      start = -1;
      continue;
    }
    if (start >= 0 && breaks(s[i - 1], c)) {
      out.push([start, i]);
      start = -1;
    }
    if (start < 0) start = i;
  }
  if (start >= 0) out.push([start, s.length]);
  return out;
}

export const DECL_KINDS = new Set(["theorem", "lemma", "def", "abbrev", "instance", "structure", "class", "inductive", "axiom", "opaque", "example", "irreducible_def", "alias", "namespace"]);
const KIND_BONUS = { theorem: 20, lemma: 20, def: 20, structure: 20, class: 20, inductive: 20, abbrev: 15, namespace: 10, instance: 5 };

/** A query's words: a leading # dropped, each with a letter or digit, eight at most. */
function terms(q) {
  const out = [];
  for (const w0 of q.slice(0, 200).split(/[\s",\u0000-\u001f]+/)) {
    const w = w0.replace(/^#+/, "");
    if (!/[\p{L}\p{N}]/u.test(w)) continue;
    const text = fold(w);
    if (out.some((t) => t.text === text)) continue;
    if (out.length === 8) break;
    out.push({ text, dotted: w.includes("."), parts: parts(w).map(([a, b]) => fold(w.slice(a, b))) });
  }
  return out;
}

/** How a term matches a row: its class, and where it matches in its full name. */
function match(row, t) {
  const from = t.dotted ? 0 : row.nameAt;
  const region = row.fold.slice(from);
  const n = t.text.length;
  if (region === t.text) return [4, [[from, from + n]], 1];
  if (region.endsWith("." + t.text)) return [4, [[row.fold.length - n, row.fold.length]], 1];
  if (region.startsWith(t.text)) return [3, [[from, from + n]], n / region.length];
  const dot = region.indexOf("." + t.text);
  if (dot >= 0) return [3, [[from + dot + 1, from + dot + 1 + n]], n / (row.fold.length - from - dot - 1)];
  for (let i = region.indexOf(t.text), k = 0; i >= 0 && k < 32; i = region.indexOf(t.text, i + 1), k++) {
    const at = from + i;
    const prev = row.full[at - 1];
    if (at === 0 || !isIdent(prev) || prev === "_" || row.full[at] === "_" || breaks(prev, row.full[at])) return [2, [[at, at + n]], n / region.length];
  }
  if (t.parts.length >= 2) {
    const spans = [];
    let k = 0;
    for (const [a, b] of parts(row.full.slice(from))) {
      if (k === t.parts.length) break;
      if (row.fold.slice(from + a, from + b).startsWith(t.parts[k])) {
        spans.push([from + a, from + a + t.parts[k].length]);
        k++;
      }
    }
    if (k === t.parts.length) return [1, spans, n / region.length / 2];
  }
  return [0];
}

/** A row of the declarations search: a declaration or namespace with its place, its full name folded, and where its
 * own name starts in it. */
export function row(sym, lang, before = []) {
  const nameAt = sym.kind === "namespace" ? sym.full.lastIndexOf(".") + 1 : sym.full.endsWith(sym.name) ? sym.full.length - sym.name.length : 0;
  // A Python declaration inside a function, as nameRow's nested reads it: one whose owner, the latest declaration
  // before it of the full name it is in, isn't a class.
  const dot = sym.full.lastIndexOf(".");
  const owner = lang === "python" && dot > 0 ? before.findLast((b) => b.full === sym.full.slice(0, dot)) : undefined;
  const inside = lang === "python" && dot > 0 && owner?.kind !== "class" ? sym.full.slice(0, dot) : undefined;
  return { sym, lang, fold: fold(sym.full), full: sym.full, nameAt, ...(inside ? { inside } : {}) };
}

const NAMES = ["", "fuzzy", "part", "prefix", "exact"];

/**
 * The search's answer for kind=decls over rows: the page asked, the counts each filter leaves, and each hit's holder
 * (holderOf(path, from, to)) and uses (usesOf(sym)). `fresh` says this query is asked for the first time.
 */
export function declSearch({ rows, q, declKind, holder, prefix, own, cursor, limit, holderOf, usesOf, fresh }) {
  const ts = terms(q);
  const all = [];
  for (const r of rows) {
    if (prefix && !r.sym.path.startsWith(prefix)) continue;
    let primary = 0;
    let cover = 0;
    let cls = 4;
    let spans = [];
    for (const t of ts) {
      const [c, sp, cv] = match(r, t);
      if (!c) {
        primary = 0;
        break;
      }
      primary += c;
      cover += cv;
      cls = Math.min(cls, c);
      spans = spans.concat(sp);
    }
    if (!primary) continue;
    const classes = own.has(r.lang) ? primary * 100_000 + 20_000 : (primary - ts.length) * 100_000;
    const score = classes + Math.floor((400 * cover) / ts.length) + (r.sym.private ? 0 : 30) + (KIND_BONUS[r.sym.kind] ?? 0);
    all.push({ r, score, cls, spans, holder: r.sym.kind === "namespace" ? undefined : holderOf(r.sym.path, r.sym.line, r.sym.end) });
  }
  const kinds = {};
  const by = new Map();
  const list = [];
  for (const m of all) {
    const held = !holder || m.holder?.agent === holder;
    if (held) kinds[m.r.sym.kind] = (kinds[m.r.sym.kind] ?? 0) + 1;
    if (declKind && m.r.sym.kind !== declKind) continue;
    if (m.holder) {
      const c = by.get(m.holder.agent) ?? { agent: m.holder.agent, ...(m.holder.harness ? { harness: m.holder.harness } : {}), decls: 0 };
      c.decls++;
      by.set(m.holder.agent, c);
    }
    if (held) list.push(m);
  }
  list.sort((a, b) => b.score - a.score || (a.r.full < b.r.full ? -1 : a.r.full > b.r.full ? 1 : 0) || (a.r.sym.path < b.r.sym.path ? -1 : a.r.sym.path > b.r.sym.path ? 1 : 0) || a.r.sym.head - b.r.sym.head);
  const ranked = list.slice(0, 1000);
  const from = Number(cursor) || 0;
  let left = 0;
  const hits = ranked.slice(from, from + limit).map((m, k) => {
    const sym = m.r.sym;
    const ranges = m.spans.sort((a, b) => a[0] - b[0]).reduce((out, [a, b]) => (out.length && a <= out.at(-1)[1] ? ((out.at(-1)[1] = Math.max(out.at(-1)[1], b)), out) : [...out, [a, b]]), []);
    const h = { kind: "decl", score: m.score, match: NAMES[m.cls], matches: m.spans.length, repo: m.r.repo, path: sym.path, lang: m.r.lang, line_count: m.r.lines, symbol: sym, full_ranges: ranges };
    if (sym.kind !== "namespace") {
      if (fresh && k >= 3) left++;
      else h.uses = usesOf(sym);
    }
    if (m.r.inside) h.inside = m.r.inside;
    if (m.holder) h.holder = m.holder;
    return h;
  });
  return {
    total: ranked.length,
    count: Math.min(all.length, 1000),
    hits,
    decl_kinds: kinds,
    holders: [...by.values()].sort((a, b) => b.decls - a.decls || (a.agent < b.agent ? -1 : a.agent > b.agent ? 1 : 0)),
    ...(left ? { uses_left: left } : {}),
    ...(from + limit < ranked.length ? { cursor: String(from + limit) } : {}),
  };
}

/**
 * Who holds lines from through to of a file, as a blame's runs credit them: the worker whose changes brought more of
 * them than any other's and than no change did.
 */
export function holderOf(blame, from, to) {
  if (!blame?.ranges?.length) return undefined;
  const per = new Map();
  let none = 0;
  let of = 0;
  for (const [start, n, c] of blame.ranges) {
    const a = Math.max(start, from);
    const b = Math.min(start + n - 1, to);
    if (b < a) continue;
    of += b - a + 1;
    const ch = blame.commits[c]?.change;
    const change = ch === undefined ? undefined : blame.changes[ch];
    if (!change?.author) none += b - a + 1;
    else per.set(change.author, { harness: change.harness, n: (per.get(change.author)?.n ?? 0) + b - a + 1 });
  }
  let lead;
  let next = none;
  for (const [agent, v] of per) {
    if (!lead || v.n > lead.n) {
      if (lead) next = Math.max(next, lead.n);
      lead = { agent, ...v };
    } else next = Math.max(next, v.n);
  }
  return lead && lead.n > next ? { agent: lead.agent, ...(lead.harness ? { harness: lead.harness } : {}), lines: lead.n, of } : undefined;
}
