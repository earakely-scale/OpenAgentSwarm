import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { testLine } from "./shards.mjs";

/**
 * How long each test of a run took, in seconds, by its test-list line (null for one that didn't pass, whose time says
 * nothing of the next run's), to test-results/durations/<mode>[-<shard>].json: what e2e/durations.json is refreshed from
 * (e2e/shards.mjs), and how e2e/run.mjs counts what its shard ran.
 */
export default class Durations {
  seconds = new Map();

  printsToStdio() {
    return false;
  }

  onTestEnd(test, result) {
    const [, project, file, ...titles] = test.titlePath();
    const ok = result.status === "passed" || result.status === "skipped";
    this.seconds.set(testLine(project, file, titles), ok ? Math.round(result.duration / 100) / 10 : null);
  }

  onEnd(result) {
    const mode = process.env.E2E_MODE ?? "current";
    const dir = join(dirname(fileURLToPath(import.meta.url)), "..", "test-results", "durations");
    mkdirSync(dir, { recursive: true });
    const name = [mode, process.env.E2E_SHARD?.replace("/", "-of-")].filter(Boolean).join("-");
    const tests = Object.fromEntries([...this.seconds].sort(([a], [b]) => (a < b ? -1 : 1)));
    writeFileSync(join(dir, `${name}.json`), `${JSON.stringify({ mode, status: result.status, tests }, null, 1)}\n`);
  }
}
