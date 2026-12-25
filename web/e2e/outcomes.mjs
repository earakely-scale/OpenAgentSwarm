import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { testLine } from "./shards.mjs";

const ANSI = /\u001b\[[0-9;]*m/g;

/**
 * Each test's outcomes in a run, by its test-list line, with the first line of each one's first error, to
 * test-results/outcomes/<mode>[-<shard>].json: one outcome each, or one per repeat with --repeat-each, and one more for a
 * visual test tried again after a stall, but none for a retry the visual spec refused. What the stress workflow compares
 * its repeats by (e2e/flakes.mjs), a test that passed in one and failed in another being a flake.
 */
export default class Outcomes {
  outcomes = new Map();

  printsToStdio() {
    return false;
  }

  onTestEnd(test, result) {
    if (result.annotations.some((a) => a.type === "retry refused")) return;
    const [, project, file, ...titles] = test.titlePath();
    const error = result.errors[0]?.message?.replace(ANSI, "").trim().split("\n")[0];
    const line = testLine(project, file, titles);
    this.outcomes.set(line, [...(this.outcomes.get(line) ?? []), { status: result.status, ...(error && { error: error.slice(0, 300) }) }]);
  }

  onEnd(result) {
    const mode = process.env.E2E_MODE ?? "current";
    const shard = process.env.E2E_SHARD;
    const dir = join(dirname(fileURLToPath(import.meta.url)), "..", "test-results", "outcomes");
    mkdirSync(dir, { recursive: true });
    const name = [mode, shard?.replace("/", "-of-")].filter(Boolean).join("-");
    const tests = Object.fromEntries([...this.outcomes].sort(([a], [b]) => (a < b ? -1 : 1)));
    writeFileSync(join(dir, `${name}.json`), `${JSON.stringify({ mode, ...(shard && { shard }), status: result.status, tests }, null, 1)}\n`);
  }
}
