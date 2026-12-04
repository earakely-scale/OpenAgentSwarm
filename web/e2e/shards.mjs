#!/usr/bin/env node
/**
 * Shards that take about as long as each other. Playwright's own --shard cuts a mode's tests into runs of equal count,
 * and its tests are far from equal: a heavy page's checks take a minute on a CI runner, a fetch skipped at phone size
 * none, so one shard took twice another. e2e/run.mjs deals a mode's tests out instead, longest first, each to the shard
 * with the least time so far, by the seconds e2e/durations.json gives each test (a test it doesn't know, the median of
 * those it does), and runs its shard's with --test-list.
 *
 * Every shard deals the same list the same way, so together they run each test once: run.mjs checks that its shard ran
 * every test it was dealt and nothing else, and writes the deal's fingerprint to test-results/plans/, which CI compares
 * across the shards of a mode (`node e2e/shards.mjs --check <dir>`).
 *
 * Each run writes how long its tests took to test-results/durations/ (e2e/durations.mjs), which CI keeps as the
 * artifact web-e2e-durations-<job>. To refresh durations.json from a run, after a change that moves where the time goes:
 *
 *   gh run download <run id> -p 'web-e2e-durations-*' -D /tmp/durations && node e2e/shards.mjs /tmp/durations
 */
import { createHash } from "node:crypto";
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export const DURATIONS = join(dirname(fileURLToPath(import.meta.url)), "durations.json");

/** A test as a line of Playwright's --test-list: "[project] › file › describe › title". */
export const testLine = (project, file, titles) => [`[${project}]`, file, ...titles].join(" › ");

/** A test's line without the moments it names: some titles carry a day or a time of the fake index's data, which
 * follows when each shard's run started. */
export const timeless = (line) => line.replace(/\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}(:\d{2}(\.\d+)?)?Z?)?/g, "<time>");

/** The test-list lines of a `playwright test --list --reporter=json` report, in its order. */
export function listed(report) {
  const lines = [];
  const walk = (suite, titles) => {
    for (const spec of suite.specs ?? []) for (const t of spec.tests) lines.push(testLine(t.projectName, spec.file, [...titles, spec.title]));
    for (const s of suite.suites ?? []) walk(s, [...titles, s.title]);
  };
  for (const file of report.suites) walk(file, []);
  for (const line of lines) if (line.split(" › ").length !== line.split("›").length) throw new Error(`a test's title holds "›", which --test-list can't name: ${line}`);
  return lines;
}

const median = (xs) => {
  const s = [...xs].sort((a, b) => a - b);
  return s.length ? s[Math.floor(s.length / 2)] : 1;
};

/**
 * The mode's tests dealt into `of` shards: each shard's lines in the list's order, its estimated seconds, and the deal's
 * fingerprint, the same in every shard that dealt the same tests by the same durations.
 */
export function deal(lines, known, of) {
  const keys = lines.map(timeless);
  const guess = median(Object.values(known));
  const seconds = keys.map((k) => known[k] ?? guess);
  const order = lines.map((_, i) => i).sort((a, b) => seconds[b] - seconds[a] || (keys[a] < keys[b] ? -1 : keys[a] > keys[b] ? 1 : a - b));
  const loads = Array.from({ length: of }, () => 0);
  const shardOf = new Array(lines.length);
  for (const i of order) {
    const s = loads.indexOf(Math.min(...loads));
    shardOf[i] = s;
    loads[s] += seconds[i];
  }
  const shards = Array.from({ length: of }, (_, s) => lines.filter((_, i) => shardOf[i] === s));
  const fingerprint = createHash("sha256").update(JSON.stringify([of, keys, seconds])).digest("hex").slice(0, 16);
  return { shards, loads, fingerprint };
}

/** What durations.json knows of a mode's tests, by their timeless lines. */
export function durations(mode) {
  return existsSync(DURATIONS) ? (JSON.parse(readFileSync(DURATIONS, "utf8"))[mode] ?? {}) : {};
}

const jsonFiles = (dir) =>
  readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    return statSync(p).isDirectory() ? jsonFiles(p) : f.endsWith(".json") ? [p] : [];
  });

/** Takes each mode a run's reports cover as they measured it, keeping a test's last duration where it failed. */
function refresh(dirs) {
  const all = existsSync(DURATIONS) ? JSON.parse(readFileSync(DURATIONS, "utf8")) : {};
  const fresh = new Map();
  for (const file of dirs.flatMap(jsonFiles)) {
    const report = JSON.parse(readFileSync(file, "utf8"));
    if (!report.tests) continue;
    const mode = fresh.get(report.mode) ?? new Map();
    for (const [line, s] of Object.entries(report.tests)) {
      const key = timeless(line);
      const was = all[report.mode]?.[key];
      const took = s ?? was;
      if (took !== undefined) mode.set(key, Math.max(took, mode.get(key) ?? 0));
    }
    fresh.set(report.mode, mode);
  }
  for (const [mode, tests] of fresh) all[mode] = Object.fromEntries([...tests].sort(([a], [b]) => (a < b ? -1 : 1)));
  const sorted = Object.fromEntries(Object.entries(all).sort(([a], [b]) => (a < b ? -1 : 1)));
  writeFileSync(DURATIONS, `${JSON.stringify(sorted, null, 1)}\n`);
  for (const [mode, tests] of fresh) {
    const total = [...tests.values()].reduce((a, b) => a + b, 0);
    console.log(`${mode}: ${tests.size} tests, ${(total / 60).toFixed(1)} minutes of tests`);
  }
}

/** Fails unless every mode's shards dealt the same tests the same way, one plan for each shard. */
function check(dirs) {
  const modes = new Map();
  for (const file of dirs.flatMap(jsonFiles)) {
    const plan = JSON.parse(readFileSync(file, "utf8"));
    if (plan.fingerprint === undefined) continue;
    modes.set(plan.mode, [...(modes.get(plan.mode) ?? []), plan]);
  }
  const problems = [];
  for (const [mode, plans] of modes) {
    const of = plans[0].of;
    const shards = plans.map((p) => p.shard).sort((a, b) => a - b);
    if (new Set(plans.map((p) => `${p.of} ${p.fingerprint} ${p.total}`)).size !== 1) problems.push(`${mode}: its shards dealt different tests or by different durations: ${plans.map((p) => `${p.shard}/${p.of} ${p.fingerprint}`).join(", ")}`);
    if (shards.join() !== Array.from({ length: of }, (_, i) => i + 1).join()) problems.push(`${mode}: of ${of} shards, plans came from ${shards.join(", ") || "none"}`);
    const ran = plans.reduce((a, p) => a + p.tests, 0);
    if (ran !== plans[0].total) problems.push(`${mode}: its shards ran ${ran} of its ${plans[0].total} tests`);
    if (!problems.length) console.log(`${mode}: ${of} shards ran its ${ran} tests, each once (${plans[0].fingerprint})`);
  }
  if (!modes.size) problems.push("no shard wrote a plan");
  for (const p of problems) console.error(p);
  process.exit(problems.length ? 1 : 0);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2);
  if (args[0] === "--check") check(args.slice(1));
  else if (args.length) refresh(args);
  else {
    console.error("node e2e/shards.mjs <reports dir>...  |  node e2e/shards.mjs --check <plans dir>...");
    process.exit(2);
  }
}
