/**
 * Files of big whose lives the file view plays (its "Its life" player), each made change by change from big's accepted
 * changes so that its history, its text at each of them and its blame at each agree, as a real index's do: Growth, its
 * whole life of two dozen changes; Once, one change; Moved, whose history starts where a change moved it from another
 * path, its older lines credited to the commits that wrote them there; Long, of 34 changes, of which the index lists
 * the latest 30 (internal/index/code.go's MaxFileLog); Again, deleted by its third change and written anew by its
 * fourth, whose history lists the deleting commit as `git log -- path` does, though the index has no file there; and
 * Root, a root module of 32 changes, the first 230 imports and each later one an import past its 200th line, so the
 * earliest the index lists adds one line among older ones. They are on no listing but the head's paths, so big's tree,
 * map and counts stay as they were.
 */
import { createHash } from "node:crypto";

export const LIFE = { growth: "Life/Growth.lean", once: "Life/Once.lean", moved: "Life/Moved.lean", long: "Life/Long.lean", again: "Life/Again.lean", root: "Life/Root.lean" };
/** Where Moved was before the change that moved it. */
export const LIFE_FROM = "Life/Old.lean";
/** As many commits as the index lists of a file's history. */
export const MAX_FILE_LOG = 30;
/** Which of Again's changes deleted it, from 0. */
export const LIFE_GONE = 2;

const seeded = (s) => {
  let x = createHash("sha256").update(s).digest().readUInt32LE(0) || 1;
  return () => {
    x ^= x << 13;
    x ^= x >>> 17;
    x ^= x << 5;
    return (x >>> 0) / 2 ** 32;
  };
};

const textOf = (lines) => lines.map((l) => l.text).join("\n") + "\n";

/** A theorem a change adds: its statement, a proof of a line or two, and now and then a hostile comment. */
function block(r, n, k) {
  const name = `step_${n}_${k}`;
  const lines = [`theorem ${name} (a b : ℕ) (h : a ≤ b) : a ≤ b + ${n} := by`, `  omega`];
  if (r() < 0.3) lines.unshift(`/-- The ${n}th bound: a ≤ b gives a ≤ b + ${n}. -/`);
  if (k === 3) lines.push(`-- </textarea><script>window.__xss=11</script> ${"a".repeat(40)} وكيل`);
  return [...lines, ""];
}

/**
 * A file's text after each of its changes, every line knowing the change that wrote it (its index in `changes`): the
 * first writes its header and a theorem, each later one adds a theorem, rewrites a proof or a statement, or drops one.
 * The change `gone` deletes the file, null its text, and the next writes it anew.
 */
function grow(name, changes, from = 0, gone = -1) {
  const r = seeded(name);
  const texts = [];
  let lines = [];
  for (let k = 0; k < changes; k++) {
    if (k === gone) {
      texts.push(null);
      continue;
    }
    if (k === 0 || k === gone + 1) {
      lines = ["import Mathlib", "", "namespace Life", "", ...block(r, 0, k), "end Life"].map((text) => ({ text, by: k }));
    } else {
      const roll = r();
      const end = lines.findIndex((l) => l.text.startsWith("end Life"));
      const proofs = lines.map((l, i) => (l.text.startsWith("  ") ? i : -1)).filter((i) => i >= 0);
      if (k === from && from > 0) {
        // The move: it renames the namespace and keeps the rest as it was.
        lines[2] = { text: "namespace Life.Moved", by: k };
        lines[lines.length - 1] = { text: "end Life.Moved", by: k };
      } else if (roll < 0.55 || proofs.length < 2) {
        const at = end < 0 ? lines.length : end;
        lines.splice(at, 0, ...block(r, k, k).map((text) => ({ text, by: k })));
      } else if (roll < 0.8) {
        const i = proofs[Math.floor(r() * proofs.length)];
        lines[i] = { text: r() < 0.5 ? "  exact Nat.le_add_right_of_le h" : "  simpa using Nat.le_add_right_of_le h", by: k };
        if (r() < 0.5) lines.splice(i + 1, 0, { text: "  -- the same bound, by the library", by: k });
      } else {
        const starts = lines.map((l, i) => (l.text.startsWith("theorem ") ? i : -1)).filter((i) => i >= 0);
        const i = starts[Math.floor(r() * starts.length)];
        let j = i + 1;
        while (j < lines.length && lines[j].text !== "") j++;
        lines.splice(i, j - i + 1);
      }
      const ends = lines.findIndex((l) => l.text.startsWith("end Life"));
      if (ends < 0) lines.push({ text: from > 0 && k >= from ? "end Life.Moved" : "end Life", by: k });
      // A commit the history lists changed the file: one that left its text as it was adds a theorem instead.
      if (textOf(lines) === textOf(texts[k - 1])) {
        const at = lines.findIndex((l) => l.text.startsWith("end Life"));
        lines.splice(at, 0, ...block(r, k, k).map((text) => ({ text, by: k })));
      }
    }
    texts.push(lines.map((l) => ({ ...l })));
  }
  return texts;
}

/** A root module's text after each change: the first writes 230 imports and a closing note, each later one an import
 * of its own after those of the changes before it, past the module's 200th line and before its last imports. */
function root(changes) {
  const texts = [];
  let lines = [];
  for (let k = 0; k < changes; k++) {
    if (k === 0) {
      const imports = Array.from({ length: 230 }, (_, i) => `import Life.Part${i}`);
      lines = ["/-! Every part of the library, in the order it came. -/", "", ...imports, "", "-- scripts/check.sh builds each of them."].map((text) => ({ text, by: 0 }));
    } else lines.splice(212 + k, 0, { text: `import Life.Extra${k}`, by: k });
    texts.push(lines.map((l) => ({ ...l })));
  }
  return texts;
}

/**
 * Each fixture's changes among the swarm's accepted ones (`steps`, oldest first, as line provenance takes them), its
 * text after each, and which of them its history lists: all but those before a move or past the index's 30.
 */
function fixtures(steps) {
  const plan = {
    [LIFE.growth]: { n: 24, off: 3 },
    [LIFE.once]: { n: 1, off: 40 },
    [LIFE.moved]: { n: 6, off: 7, from: 2 },
    [LIFE.long]: { n: 34, off: 1 },
    [LIFE.again]: { n: 6, off: 11, gone: LIFE_GONE },
    [LIFE.root]: { n: 32, off: 2, root: true },
  };
  const out = new Map();
  for (const [path, p] of Object.entries(plan)) {
    const span = Math.max(1, steps.length - p.off - 1);
    const at = Array.from({ length: p.n }, (_, j) => Math.min(steps.length - 1, p.off + Math.floor(((j + 1) * span) / (p.n + 1))));
    for (let j = 1; j < at.length; j++) if (at[j] <= at[j - 1]) at[j] = Math.min(steps.length - 1, at[j - 1] + 1);
    const texts = p.root ? root(p.n) : grow(path, p.n, p.from ?? 0, p.gone);
    const first = p.from ?? Math.max(0, p.n - MAX_FILE_LOG);
    out.set(path, { at, texts, first, from: p.from });
  }
  return out;
}

/**
 * The swarm's accepted changes in the order reviewers accepted them, each at its task's submit and accept, so a
 * fixture's history reads in the order its page tells it.
 */
function inOrder(steps, tasks) {
  const byId = new Map(tasks.map((t) => [t.id, t]));
  return steps
    .map((s) => {
      const t = byId.get(s.task);
      return t?.accepted_at ? { ...s, submitted: t.submitted_at ?? t.accepted_at, accepted: t.accepted_at } : undefined;
    })
    .filter(Boolean)
    .sort((a, b) => (a.accepted < b.accepted ? -1 : a.accepted > b.accepted ? 1 : 0));
}

const cache = new WeakMap();
const fixturesOf = (provSteps, tasks) => {
  if (!cache.has(provSteps)) {
    const steps = inOrder(provSteps, tasks);
    cache.set(provSteps, { steps, fixtures: fixtures(steps) });
  }
  return cache.get(provSteps);
};

/**
 * A commit of the swarm between two of a fixture's changes, the latest such, that didn't touch it, and the change of
 * its listed history (counted from 0, oldest first) a page pinned there shows.
 */
export function lifeBetween(provSteps, tasks, path) {
  const { steps, fixtures } = fixturesOf(provSteps, tasks);
  const f = fixtures.get(path);
  for (let j = f.at.length - 2; j >= f.first; j--) if (f.at[j + 1] > f.at[j] + 1) return { sha: steps[f.at[j] + 1].sha, step: j - f.first };
  return undefined;
}

/** The head's paths, with the fixtures. */
export const lifePaths = () => Object.values(LIFE);

/**
 * Which of a fixture's changes a ref names: the latest at the head, one of its own by a prefix of its id, else the
 * latest accepted at or before it.
 */
function changeAt(f, steps, ref, head) {
  if (!ref || head.startsWith(ref)) return f.at.length - 1;
  const own = f.at.findIndex((k) => steps[k].sha.startsWith(ref));
  if (own >= 0) return own;
  const pos = steps.findIndex((s) => s.sha.startsWith(ref));
  if (pos < 0) return -1;
  let k = -1;
  f.at.forEach((p, j) => {
    if (p <= pos) k = j;
  });
  return k;
}

/**
 * The fake index's answer for a fixture (`op` files, log or blame), or undefined for any other path. `provSteps` are
 * the swarm's accepted changes oldest first, each { sha, subject, task, title, author, harness, reviewer,
 * reviewer_harness, submitted, accepted, base }, and `tasks` its task list; `top` is what a files answer starts with.
 */
export function lifeAnswer(op, provSteps, tasks, path, ref, top) {
  const { steps, fixtures } = fixturesOf(provSteps, tasks);
  const f = fixtures.get(path);
  if (!f) return undefined;
  if (op === "log") {
    const listed = f.at.slice(f.first).map((k) => steps[k]);
    return [200, listed.reverse().map((s) => ({ sha: s.sha, subject: s.subject, time: s.submitted, task: s.task, author: s.author }))];
  }
  const k = changeAt(f, steps, ref, top.head);
  // Before its first change the file isn't there, nor after a change that deleted it; before the move it was at the
  // old path.
  const lines = k < 0 || (f.from && k < f.from) ? null : f.texts[k];
  if (!lines) return [404, "not in this index"];
  // As a real index, the commit asked for, resolved, not the change that last touched the file before it.
  const at = ref ? (steps.find((s) => s.sha.startsWith(ref))?.sha ?? steps[f.at[k]].sha) : top.ref;
  if (op === "files") {
    const text = textOf(lines);
    return [200, { ...top, ref: at, path, type: "blob", blob: { path, size: Buffer.byteLength(text), text } }];
  }
  const out = { repo: top.repo, path, ref: at, head: top.head, lines: lines.length, blamed: lines.length, ranges: [], commits: [], changes: [] };
  const commitOf = new Map();
  for (const [i, l] of lines.entries()) {
    if (!commitOf.has(l.by)) {
      const s = steps[f.at[l.by]];
      commitOf.set(l.by, out.commits.length);
      out.changes.push({ task: s.task, title: s.title, author: s.author, harness: s.harness, reviewer: s.reviewer, reviewer_harness: s.reviewer_harness, submitted: s.submitted, accepted: s.accepted, ...(s.base ? { base: s.base } : {}), head: s.sha, lines: 0 });
      out.commits.push({ sha: s.sha, subject: s.subject, time: s.submitted, ...(f.from && l.by < f.from ? { path: LIFE_FROM } : {}), lines: 0, change: out.changes.length - 1 });
    }
    const c = commitOf.get(l.by);
    const last = out.ranges[out.ranges.length - 1];
    if (last && last[2] === c && last[0] + last[1] === i + 1) last[1]++;
    else out.ranges.push([i + 1, 1, c]);
    out.commits[c].lines++;
    out.changes[out.commits[c].change].lines++;
  }
  return [200, out];
}
