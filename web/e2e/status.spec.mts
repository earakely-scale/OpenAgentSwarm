import { expect, test } from "@playwright/test";
import { build, type FakeRun } from "./fake-index.mjs";

/**
 * The status page's record of the production monitor, from the fake's GitHub (e2e/fake-github.mjs), whose last day
 * alone holds more runs than one page of a hundred: every earlier day is counted, a few per read of the record, each
 * as GitHub counts it, and the runs GitHub skipped or cancelled aren't the monitor's latest.
 */

const { runs } = build(process.env.FAKE_INDEX_NOW ? new Date(process.env.FAKE_INDEX_NOW) : undefined).github;
const day = (r: FakeRun) => r.created_at.slice(0, 10);
const checked = (r: FakeRun) => r.status === "completed" && r.conclusion !== "skipped" && r.conclusion !== "cancelled";
/** The oldest day of the newest hundred runs: the days after it are counted from those runs, the rest one read each. */
const edge = day(runs[99]);

type History = { ok: true; days: { day: string; runs?: number; tone: string }[]; latest: { at: string; url: string }[]; monitor: { run?: { at: string; passed: boolean } } };

test.describe("the monitor's record", () => {
  test.beforeEach(({}, info) => test.skip(info.project.name !== "desktop", "the record is the same at every size"));

  test("counts every earlier day in a few reads, as GitHub counts it", async ({ request }) => {
    let h: History | undefined;
    await expect
      .poll(
        async () => {
          h = (await (await request.get("/api/status/history")).json()) as History;
          return h.days.filter((d) => d.tone === "unread").map((d) => d.day);
        },
        { message: "a later read counts the days an earlier one left", timeout: 120_000, intervals: [3000] },
      )
      .toEqual([]);
    const today = new Date().toISOString().slice(0, 10);
    for (const d of h!.days.filter((x) => x.day < today)) {
      const want = runs.filter((r) => day(r) === d.day && (d.day > edge ? checked(r) : true)).length;
      expect(d.runs, `${d.day}'s runs`).toBe(want);
    }
  });

  test("its latest run is the newest that checked the site", async ({ request }) => {
    const h = (await (await request.get("/api/status/history")).json()) as History;
    const newest = runs.find(checked)!;
    expect(h.monitor.run).toEqual(expect.objectContaining({ at: newest.run_started_at, passed: true }));
    // By the run each links to: the fake's clock is to the minute, so a skipped run can start in the same second as one
    // that checked.
    const skipped = runs.filter((r) => r.status === "completed" && !checked(r)).map((r) => `/actions/runs/${r.id}`);
    expect(skipped.length, "the fake skips one run and cancels another").toBe(2);
    expect(h.latest.filter((r) => skipped.some((s) => r.url.endsWith(s))).map((r) => r.at), "the newest runs leave out those that checked nothing").toEqual([]);
  });

  test("infrastructure says the record starts where the monitor first ran, not where the window does", async ({ request }) => {
    const first = runs.map(day).sort()[0];
    let m: { since?: string; first?: string } = {};
    await expect
      .poll(
        async () => {
          m = ((await (await request.get("/api/infrastructure")).json()) as { monitor: typeof m }).monitor;
          return m.first;
        },
        { message: "once every day is counted, the record's first day is the fake monitor's", timeout: 120_000, intervals: [3000] },
      )
      .toBe(first);
    expect(m.first! > m.since!, "the fake's monitor starts after the window does").toBe(true);
  });
});
