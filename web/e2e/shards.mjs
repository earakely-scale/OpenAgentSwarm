#!/usr/bin/env node
/**
 * Shards that take about as long as each other. Playwright's own --shard cuts a mode's tests into runs of equal count,
 * and its tests are far from equal: a change review's checks take a minute and a half on a CI runner, a fetch skipped at
 * phone size none, so one shard took twice another. e2e/run.mjs deals a mode's tests out instead, longest first, each
 * to the shard with the least time so far, by the seconds e2e/durations.json gives each test (one it doesn't know, the
 * median of those it does), and runs its shard's with --test-list.
 *
 * Every shard deals the same list the same way, so together they run each test once: run.mjs checks that its shard ran
 * every test it was dealt and nothing else, and writes the deal's fingerprint to test-results/plans/, which CI compares
 * across a mode's shards (`node e2e/shards.mjs --check <dir>`).
 *
 * durations.json holds each mode's tests by a digest of their test-list lines, the moments a title names taken out.
 * Each run writes how long its tests took to test-results/durations/ (e2e/durations.mjs), which CI keeps as the
 * artifact <job>-durations-<shard>, with its plan. When a change moves where the time goes, refresh it from runs whose
 * shards all reported, a directory per run:
 *
 *   gh run download <run id> -p '*-durations-*' -D /tmp/durations && node e2e/shards.mjs /tmp/durations
 */
import { createHash } from "node:crypto";
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export const DURATIONS = join(dirname(fileURLToPath(import.meta.url)), "durations.json");

/** A test as a line of Playwright's --test-list: "[project] › file › describe › title". */
export const testLine = (project, file, titles) => [`[${project}]`, file, ...titles].join(" › ");

/** A test's line without the days and times some titles carry from the fake index's data, which follows when each
 * shard's run started: the same test on another day. */
export const timeless = (line) => line.replace(/\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}(:\d{2}(\.\d+)?)?Z?)?/g, "<time>");

/** What durations.json knows a test by: its timeless line's digest. */
export const testKey = (line) => createHash("sha256").update(timeless(line)).digest("hex").slice(0, 10);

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
 * The mode's tests dealt into `of` shards: each shard's lines in the list's order and its estimated seconds, how many
 * tests durations.json didn't know, and the deal's fingerprint, the same in every shard that dealt the same tests by
 * the same durations.
 */
export function deal(lines, known, of) {
  const keys = lines.map(testKey);
  const guess = median(Object.values(known));
  const seconds = keys.map((k) => known[k] ?? guess);
  const order = keys.map((_, i) => i).sort((a, b) => seconds[b] - seconds[a] || (keys[a] < keys[b] ? -1 : keys[a] > keys[b] ? 1 : a - b));
  const loads = Array.from({ length: of }, () => 0);
  const shardOf = [];
  for (const i of order) {
    const s = loads.indexOf(Math.min(...loads));
    shardOf[i] = s;
    loads[s] += seconds[i];
  }
  const shards = loads.map((_, s) => lines.filter((_, i) => shardOf[i] === s));
  const unknown = keys.filter((k) => known[k] === undefined).length;
  const fingerprint = createHash("sha256").update(JSON.stringify([of, keys, seconds])).digest("hex").slice(0, 16);
  return { shards, loads, unknown, fingerprint };
}

/** What durations.json knows of a mode's tests: seconds by testKey. */
export function durations(mode) {
  return existsSync(DURATIONS) ? (JSON.parse(readFileSync(DURATIONS, "utf8"))[mode] ?? {}) : {};
}

const jsonFiles = (dir) =>
  readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    return statSync(p).isDirectory() ? jsonFiles(p) : f.endsWith(".json") ? [p] : [];
  });

/**
 * Takes each mode the runs cover as they measured it: a test's mean over the runs it passed in, since runners differ in
 * speed by half, or its last duration where it passed in none. Each directory is one run's artifacts, and a mode is
 * taken from a run only when every shard its plans name reported every test it was dealt: a shard stopped past its
 * timeout writes no report, and a mode taken from the rest would forget the tests it ran.
 */
function refresh(dirs) {
  const all = existsSync(DURATIONS) ? JSON.parse(readFileSync(DURATIONS, "utf8")) : {};
  const fresh = new Map();
  for (const dir of dirs) {
    const plans = new Map();
    const reports = new Map();
    for (const file of jsonFiles(dir)) {
      const j = JSON.parse(readFileSync(file, "utf8"));
      const into = j.fingerprint !== undefined ? plans : j.tests ? reports : undefined;
      into?.set(j.mode, [...(into.get(j.mode) ?? []), j]);
    }
    for (const [name, got] of reports) {
      const [plan] = plans.get(name) ?? [];
      const ran = got.reduce((a, r) => a + Object.keys(r.tests).length, 0);
      if (!plan || got.length !== plan.of || ran !== plan.total) {
        const why = plan ? `${got.length} of its ${plan.of} shards reported, ${ran} of its ${plan.total} tests` : "it has no shard's plan";
        console.error(`${dir}: ${name} left as it was, as ${why}`);
        continue;
      }
      const mode = fresh.get(name) ?? new Map();
      for (const [line, s] of got.flatMap((r) => Object.entries(r.tests))) {
        const key = testKey(line);
        mode.set(key, [...(mode.get(key) ?? []), ...(s === null ? [] : [s])]);
      }
      fresh.set(name, mode);
    }
  }
  for (const [mode, tests] of fresh) {
    const mean = (xs) => Math.round((xs.reduce((a, b) => a + b, 0) / xs.length) * 10) / 10;
    const known = [...tests].map(([k, xs]) => [k, xs.length ? mean(xs) : all[mode]?.[k]]).filter(([, s]) => s !== undefined);
    all[mode] = Object.fromEntries(known.sort(([a], [b]) => (a < b ? -1 : 1)));
    fresh.set(mode, new Map(known));
  }
  const sorted = Object.fromEntries(Object.entries(all).sort(([a], [b]) => (a < b ? -1 : 1)));
  writeFileSync(DURATIONS, `${JSON.stringify(sorted, null, 1)}\n`);
  for (const [mode, tests] of fresh) {
    const total = [...tests.values()].reduce((a, b) => a + b, 0);
    console.log(`${mode}: ${tests.size} tests, ${(total / 60).toFixed(1)} test-minutes`);
  }
}

/** Fails unless each mode's shards dealt the same tests the same way, a plan from every shard. */
function check(dirs) {
  const modes = new Map();
  for (const file of dirs.flatMap(jsonFiles)) {
    const plan = JSON.parse(readFileSync(file, "utf8"));
    if (plan.fingerprint !== undefined) modes.set(plan.mode, [...(modes.get(plan.mode) ?? []), plan]);
  }
  const problems = [];
  if (!modes.size) problems.push("no shard wrote a plan");
  for (const [mode, plans] of modes) {
    const [{ of, total, fingerprint }] = plans;
    const shards = plans.map((p) => p.shard).sort((a, b) => a - b);
    const ran = plans.reduce((a, p) => a + p.tests, 0);
    const before = problems.length;
    if (plans.some((p) => p.of !== of || p.total !== total || p.fingerprint !== fingerprint)) problems.push(`${mode}: its shards dealt different tests, or by different durations: ${plans.map((p) => `${p.shard}/${p.of} ${p.fingerprint}`).join(", ")}`);
    if (shards.join() !== Array.from({ length: of }, (_, i) => i + 1).join()) problems.push(`${mode}: of its ${of} shards, plans came from ${shards.join(", ")}`);
    if (ran !== total) problems.push(`${mode}: its shards ran ${ran} of its ${total} tests`);
    if (problems.length === before) console.log(`${mode}: ${of} shards ran its ${total} tests, each once (deal ${fingerprint})`);
  }
  for (const p of problems) console.error(p);
  process.exit(problems.length ? 1 : 0);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [first, ...rest] = process.argv.slice(2);
  if (first === "--check") check(rest);
  else if (first) refresh([first, ...rest]);
  else {
    console.error("node e2e/shards.mjs <reports dir>...   refreshes e2e/durations.json\nnode e2e/shards.mjs --check <plans dir>...   checks a run's shards");
    process.exit(2);
  }
}
