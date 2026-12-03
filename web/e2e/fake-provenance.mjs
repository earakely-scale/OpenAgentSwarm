/**
 * Line provenance as the fake index answers it (internal/index/blame.go): who wrote each line of a file, made up from a
 * seed of its path, and who holds a repository's head, from its map. A file is a few dozen of the repository's
 * changes, in runs of a line to a few dozen, one run in seventeen from a commit no task names; a file over 1 MiB is
 * skipped, and past 10,000 lines none is credited, as the index's own bounds have it.
 */
import { createHash } from "node:crypto";

export const MAX_BLAME_BYTES = 1 << 20;
export const MAX_BLAME_LINES = 10_000;

const seeded = (s) => {
  let x = createHash("sha256").update(s).digest().readUInt32LE(0) || 1;
  return () => {
    x ^= x << 13;
    x ^= x >>> 17;
    x ^= x << 5;
    return (x >>> 0) / 2 ** 32;
  };
};

const lineCount = (text) => (text ? text.replace(/\n$/, "").split("\n").length : 0);

/**
 * A file's blame. `steps` are the repository's accepted changes oldest first, each { sha, subject, task, title, author,
 * harness, reviewer, reviewer_harness, submitted, accepted, base }; `seed` is the commit no task names.
 */
export function blameOf({ repo, path, ref, head, text, size, steps, seed }) {
  const out = { repo, path, ref, head, lines: lineCount(text), blamed: 0, ranges: [], commits: [], changes: [] };
  if (size > MAX_BLAME_BYTES) return { ...out, lines: 0, skipped: "large" };
  out.blamed = Math.min(out.lines, MAX_BLAME_LINES);
  if (!out.blamed || !steps.length) return out;
  const r = seeded(`${repo}/${path}`);
  const pool = Array.from({ length: Math.min(steps.length, 3 + Math.floor(r() * 30)) }, () => Math.floor(r() * steps.length));
  const commitAt = new Map();
  const commitOf = (key, make) => {
    if (!commitAt.has(key)) {
      commitAt.set(key, out.commits.length);
      out.commits.push(make());
    }
    return commitAt.get(key);
  };
  for (let line = 1, n = 0; line <= out.blamed; n++) {
    const len = Math.min(out.blamed - line + 1, 1 + Math.floor(r() ** 2 * 40));
    const none = n % 17 === 16;
    const k = none ? -1 : pool[Math.floor(r() * pool.length)];
    const c = none
      ? commitOf("seed", () => ({ sha: seed, subject: "Seed the repository", time: steps[0].submitted, lines: 0 }))
      : commitOf(k, () => {
          const s = steps[k];
          return { sha: s.sha, subject: s.subject, ...(s.body ? { body: s.body } : {}), assisted_by: s.assisted_by, time: s.submitted, ...(k % 23 === 5 ? { path: `old/${path}` } : {}), lines: 0, step: k };
        });
    const last = out.ranges[out.ranges.length - 1];
    if (last && last[2] === c) last[1] += len;
    else out.ranges.push([line, len, c]);
    out.commits[c].lines += len;
    line += len;
  }
  // The changes in the order they were accepted, each commit naming its own.
  const used = [...new Set(out.commits.filter((c) => c.step !== undefined).map((c) => c.step))].sort((a, b) => a - b);
  const pos = new Map(used.map((k, j) => [k, j]));
  out.changes = used.map((k) => {
    const s = steps[k];
    return { task: s.task, title: s.title, author: s.author, harness: s.harness, reviewer: s.reviewer, reviewer_harness: s.reviewer_harness, submitted: s.submitted, accepted: s.accepted, ...(s.base ? { base: s.base } : {}), head: s.sha, lines: 0 };
  });
  for (const c of out.commits) {
    if (c.step === undefined) continue;
    c.change = pos.get(c.step);
    out.changes[c.change].lines += c.lines;
    delete c.step;
  }
  return out;
}

/** Who holds a repository's head: each file of its map is its last change's worker's, at a line per 40 bytes. */
export function ownersOf({ repo, head, files, harnessOf }) {
  const out = { repo, head, counted: head, files: files.length, read: 0, binary: 0, large: 0, failed: 0, cut: 0, lines: 0, unknown: 0, agents: [] };
  const by = new Map();
  for (const f of files) {
    if (/\.(png|pdf|npy)$/.test(f.path)) {
      out.binary++;
      continue;
    }
    if (f.size > MAX_BLAME_BYTES) {
      out.large++;
      continue;
    }
    out.read++;
    const n = Math.max(1, Math.round(f.size / 40));
    if (n > MAX_BLAME_LINES) out.cut++;
    const lines = Math.min(n, MAX_BLAME_LINES);
    out.lines += lines;
    if (!f.author) {
      out.unknown += lines;
      continue;
    }
    const a = by.get(f.author) ?? { agent: f.author, harness: harnessOf(f.author), lines: 0, files: 0, leads: 0, tasks: new Set() };
    a.lines += lines;
    a.files++;
    a.leads++;
    if (f.task) a.tasks.add(f.task);
    by.set(f.author, a);
  }
  out.agents = [...by.values()].map((a) => ({ ...a, tasks: a.tasks.size })).sort((x, y) => y.lines - x.lines || (x.agent < y.agent ? -1 : 1));
  return out;
}
