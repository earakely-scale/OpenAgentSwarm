#!/usr/bin/env node
/**
 * The flake list of the stress workflow (.github/workflows/stress.yml), which runs every e2e mode and the visual one
 * several times on main as CI does. Each of its jobs keeps the outcomes its tests had (e2e/outcomes.mjs) as an artifact
 * of its own, stress-outcomes-<part>-r<repeat>, the part's modes and shard (or visual and its engine) with a dash for
 * each space and slash; this reads a directory of them, a folder per artifact, and says which tests passed in one repeat
 * and failed in another (the flakes), which failed in every repeat that ran them, and which jobs wrote no outcomes
 * (stopped past their timeout) or none at all (never given a runner) of those --expect names.
 *
 *   node e2e/flakes.mjs <artifacts dir> [--expect '{"parts":["current 1/3",…],"repeats":3}'] [--json <file>]
 *
 * It prints the list as Markdown, for the job's summary, and with --json writes it as data. It exits 0 whatever it
 * finds: the jobs whose tests failed have failed already.
 */
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { timeless } from "./shards.mjs";

const FAILED = new Set(["failed", "timedOut", "interrupted"]);

/** A part as its artifacts name it. */
export const slug = (part) => part.replace(/[ /]/g, "-");

const jsonFiles = (dir) =>
  readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    return statSync(p).isDirectory() ? jsonFiles(p) : f.endsWith(".json") ? [p] : [];
  });

/** The artifact folders' outcomes: each test, by its mode and timeless line, with what each repeat made of it. */
export function collect(root) {
  const tests = new Map();
  const jobs = [];
  for (const job of readdirSync(root).filter((d) => statSync(join(root, d)).isDirectory())) {
    const m = /^stress-outcomes-(.+)-r(\d+)$/.exec(job);
    if (!m) continue;
    const [, part, repeat] = m;
    const files = jsonFiles(join(root, job)).map((f) => JSON.parse(readFileSync(f, "utf8")));
    jobs.push({ part, repeat: Number(repeat), files: files.length });
    for (const { mode, tests: got } of files) {
      for (const [line, outcomes] of Object.entries(got)) {
        const key = `${mode}\n${timeless(line)}`;
        const t = tests.get(key) ?? { mode, line: timeless(line), runs: [] };
        for (const o of outcomes) t.runs.push({ part, repeat: Number(repeat), status: o.status, error: o.error });
        tests.set(key, t);
      }
    }
  }
  return { tests: [...tests.values()], jobs };
}

/** The tests that passed and failed across the repeats, those that failed in all, and the jobs that wrote nothing. */
export function judge({ tests, jobs }, expected) {
  const count = (t, pred) => t.runs.filter(pred).length;
  const passed = (r) => r.status === "passed";
  const failed = (r) => FAILED.has(r.status);
  const row = (t) => ({
    mode: t.mode,
    test: t.line,
    passed: count(t, passed),
    failed: count(t, failed),
    repeats: [...new Set(t.runs.filter(failed).map((r) => r.repeat))].sort((a, b) => a - b),
    error: t.runs.find(failed)?.error ?? "",
  });
  const byName = (a, b) => (a.mode + a.test < b.mode + b.test ? -1 : 1);
  const flakes = tests.filter((t) => count(t, passed) && count(t, failed)).map(row).sort(byName);
  const broken = tests.filter((t) => !count(t, passed) && count(t, failed)).map(row).sort(byName);
  const named = new Map((expected?.parts ?? []).map((p) => [slug(p), p]));
  const silent = jobs.filter((j) => !j.files).map((j) => `${named.get(j.part) ?? j.part}, repeat ${j.repeat}: no outcomes`);
  const missing = [];
  if (expected) {
    const have = new Set(jobs.map((j) => `${j.part}\n${j.repeat}`));
    for (const part of expected.parts) for (let r = 1; r <= expected.repeats; r++) if (!have.has(`${slug(part)}\n${r}`)) missing.push(`${part}, repeat ${r}: no artifact`);
  }
  const ran = tests.reduce((n, t) => n + t.runs.length, 0);
  return { tests: tests.length, ran, jobs: jobs.length, flakes, broken, silent: [...silent, ...missing] };
}

/** Text from a test's title or error, safe in a Markdown table cell. */
const cell = (s) => String(s).slice(0, 240).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/\|/g, "\\|").replace(/[\r\n]+/g, " ").replace(/`/g, "'");

export function markdown(v) {
  const out = [`## Stress: ${v.flakes.length ? `${v.flakes.length} flaky ${v.flakes.length === 1 ? "test" : "tests"}` : "no flaky test"}`, ""];
  out.push(`${v.tests} tests, ${v.ran} runs of them, from ${v.jobs} jobs.`, "");
  const table = (rows) => [
    "| Mode | Test | Passed | Failed (repeats) | First error |",
    "| --- | --- | --- | --- | --- |",
    ...rows.map((r) => `| ${r.mode} | ${cell(r.test)} | ${r.passed} | ${r.failed} (${r.repeats.join(", ")}) | ${cell(r.error)} |`),
  ];
  if (v.flakes.length) out.push("### Passed in one repeat, failed in another", "", ...table(v.flakes), "");
  if (v.broken.length) out.push("### Failed in every repeat that ran it", "", ...table(v.broken), "");
  if (v.silent.length) out.push("### Jobs with nothing to compare", "", ...v.silent.map((s) => `- ${s}`), "");
  return `${out.join("\n")}\n`;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2);
  const take = (flag) => {
    const i = args.indexOf(flag);
    return i < 0 ? undefined : args.splice(i, 2)[1];
  };
  const json = take("--json");
  const expect = take("--expect");
  const [root] = args;
  if (!root || !existsSync(root)) {
    console.error(`node e2e/flakes.mjs <artifacts dir> [--expect '{"parts":["current 1/3",…],"repeats":3}'] [--json <file>]`);
    process.exit(2);
  }
  const verdict = judge(collect(root), expect && JSON.parse(expect));
  process.stdout.write(markdown(verdict));
  if (json) writeFileSync(json, `${JSON.stringify(verdict, null, 1)}\n`);
  for (const f of verdict.flakes) console.error(`::warning title=Flaky in ${f.mode}::${f.test}: passed ${f.passed}, failed ${f.failed}`);
}
