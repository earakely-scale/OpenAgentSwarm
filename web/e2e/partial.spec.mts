import { expect, test, type Page } from "@playwright/test";
import { check, OUTAGE, SERVER_RENDER_FAILED } from "./checks.mts";
import { PAGES, SWARMS, TRIED_AGAIN, visits } from "./pages.mts";

/**
 * Every page on an index too loaded to answer all of its reads (e2e/fake-index.mjs's /partial): the directory, each
 * swarm's detail, its tasks and its files answer, its activity, talk, timeline, search, members, proposals, pending
 * changes, repository maps and single commits don't, an agent id's swarms answer only after the site stopped waiting,
 * and its host doesn't answer at all. A page shows what it read and says, part by part, what it couldn't and why, never
 * passing a failed read off as nothing there or as an older index; a page with nothing to show without its read says
 * the index isn't answering (a swarm's page by answering 500, so a render cached from before keeps being served; an
 * agent's, across swarms or in one, in the page, answering 200). Nothing breaks, overflows or fails axe meanwhile.
 */

/** The browser's word for a read of the partial index it made itself (a part read in the browser), which the page
 * says in its own words; for a page it prefetched that has nothing to show without its read, which answers 500; and
 * React's that such a page didn't render on the server. */
const ALLOW = new RegExp(
  `^Failed to load resource: the server responded with a status of (503 \\(Service Unavailable\\)|500 \\(Internal Server Error\\) \\S+\\?_rsc=)|${SERVER_RENDER_FAILED.source}`,
);
/** What a page with nothing to show without its read says: the index isn't answering, or, of a declaration, that the
 * index is still reading the code (its 503's meaning there). */
const SAYS_WHY = new RegExp(`${OUTAGE.source}|Catching up with the latest change`);

/** What a page says of an index older than it, which the partial index isn't. */
const OLDER = /older than the page|from this index|index( serving this page)? doesn.t give|needs a newer index/;

/** What the page's document answered. */
function documentStatus(page: Page) {
  let status = 0;
  page.on("response", (r) => {
    if (r.request().isNavigationRequest() && r.frame() === page.mainFrame()) status = r.status();
  });
  return () => status;
}

const newborn = SWARMS.find((s) => s.handle === "newborn")!;
const big = SWARMS.find((s) => s.handle === "big")!;
/** A row's page once, though several rows open it. A day's page is the exception: its date is the fake index's, from
 * the clock, so whether two rows' days fall on the same date depends on the hour a shard lists its tests, and a mode's
 * shards must list the same tests (e2e/shards.mjs). Each row's day is its own test. */
const DAY = /\/days\/\d{4}-\d{2}-\d{2}$/;
const seen = new Set<string>();
for (const row of PAGES) {
  if (row.fetch || row.static || row.name.startsWith("states: ")) continue;
  const all = visits(row);
  const one = all.find((v) => v.swarm === "newborn") ?? all[0];
  const key = one && (DAY.test(one.path) ? `${row.name}\n${one.path}` : one.path);
  if (!one || seen.has(key)) continue;
  seen.add(key);
  test(`${row.name}${one.swarm ? ` on ${one.swarm}` : ""} (${one.path})`, async ({ page }, info) => {
    test.skip(info.project.name !== "desktop", "what a loaded index leaves out shows in what a page holds; the states' rows below are at both sizes");
    if (row.slow) test.slow();
    const status = documentStatus(page);
    // An item the lists don't name may be one the reads that didn't answer would have found: its page can say so rather
    // than that it isn't there.
    // A page that goes on to another address by design (the swarm watched last, none yet, opens the directory) is read
    // once it's there, not as it leaves.
    await check(page, one.path, { name: row.name, status: [row.status ?? 200, 200, 500], storage: row.storage, allow: ALLOW, axeSkips: row.axeSkips, url: row.url });
    if (status() === 500 || (row.status === 404 && status() === 200)) await expect(page.locator("body"), "a page with nothing to show without its read says why").toContainText(SAYS_WHY);
    await expect(page.locator("main"), "a failed read is never passed off as an older index").not.toContainText(OLDER);
  });
}

/** The parts each kind of a swarm's pages couldn't read, said where they'd be, at both sizes. (The site's own pages are
 * prerendered by the build from the current index, and served as built until they regenerate.) */
const STATES: { name: string; path: string; status?: number; says: RegExp[] }[] = [
  { name: "overview", path: newborn.base, says: [/The latest talk can.t be read right now/] },
  { name: "agent", path: `${newborn.base}/agents/founder`, says: [/This agent.s own record, its activity and the tasks it created, can.t be read right now/, /Its history over time, from the swarm.s timeline, can.t be read right now/, /What it said can.t be read right now/, /Its other swarms can.t be read right now/] },
  // An agent with nothing to show without the read that didn't answer says so in the page, which answers 200: thrown, the
  // first render after a deploy, with nothing cached to fall back on, answers 500.
  { name: "agent across swarms", path: "/agents/founder", says: [/This agent.s swarms can.t be read right now/, /The index isn.t answering/] },
  { name: "agent who left", path: `${big.base}/agents/${encodeURIComponent(big.left!)}`, says: [/This agent can.t be read right now/] },
  { name: "card of an agent who left", path: `${big.base}/agents/${encodeURIComponent(big.left!)}/card`, says: [/This agent.s card can.t be read right now/] },
  { name: "talk", path: `${newborn.base}/talk`, says: [/The swarm.s talk can.t be read right now/] },
  { name: "governance", path: `${newborn.base}/governance`, says: [/Its governance health can.t be read right now/] },
  { name: "governance health", path: `${newborn.base}/governance/health`, says: [/The swarm.s governance health can.t be read right now/] },
  { name: "history", path: `${newborn.base}/history`, says: [/Its history, the swarm.s timeline, can.t be read right now/, /What its agents said can.t be read right now/] },
  { name: "code", path: `${newborn.base}/code`, says: [/The map of its files can.t be read right now/] },
  { name: "days", path: `${newborn.base}/days`, status: 500, says: [/The days can.t be read right now/, /It tries again every 20 seconds on its own/] },
  { name: "log", path: `${newborn.base}/log`, status: 500, says: [/The log can.t be read right now/, /The swarm.s host, which keeps its log, isn.t answering/] },
  { name: "search", path: `${newborn.base}/search?q=bound`, says: [/Search can.t be read right now/] },
];

for (const s of STATES) {
  test(`states: ${s.name}, partly read (${s.path})`, async ({ page }) => {
    await check(page, s.path, { name: s.name, status: s.status ?? 200, allow: ALLOW });
    for (const said of s.says) await expect(page.locator("main"), "the part says what couldn't be read and why").toContainText(said);
    if (s.status !== 500 && s.name !== "search") {
      const part = page.locator('[data-state="partial"], [data-state="down"]').first();
      await part.getByRole("button", { name: "Try again" }).click();
      await expect(part.getByRole("status"), "a try that comes back without the part says when it was, and why").toHaveText(TRIED_AGAIN, { timeout: 20_000 });
    }
  });
}

/** The week across swarms, told from every swarm's days: on this index none of their timelines answer, so its render
 * after the build's must throw and the build's be served, never a quiet week or a week of swarms left out. The build's
 * render is older than the page's half minute, so the first ask regenerates it and the next ones are served what that
 * left. */
test("the week keeps its last render while the swarms' days can't be read", async ({ request }, info) => {
  test.skip(info.project.name !== "desktop", "what the server serves is the same at every size");
  for (let i = 0; i < 3; i++) {
    const res = await request.get("/this-week");
    const body = await res.text();
    expect(res.status(), "the week answers").toBe(200);
    expect(body, "the week isn't told from swarms it couldn't read").not.toMatch(/A quiet week|Part of the week can.t be read/);
    expect(body, "the week is the one read before").toContain("Swarm by swarm");
    await new Promise((r) => setTimeout(r, 3000));
  }
});

/** The Index API through the site, on an index too loaded to answer some reads: each it answers is kept by its class,
 * and each it can't is a 503 kept nowhere, so the CDN never serves a copy of the index being busy once it isn't. */
test("the Index API keeps what the index answered and none of its 503s", async ({ request }, info) => {
  test.skip(info.project.name !== "desktop", "what the server serves is the same at every size");
  const kept = await request.get("/v1/swarms");
  expect(kept.status()).toBe(200);
  expect(kept.headers()["vercel-cdn-cache-control"]).toBe("max-age=5, stale-while-revalidate=30");
  for (const path of ["/v1/stats", `/v1/swarms/${big.id}/activity`, `/v1/swarms/${big.id}/timeline`]) {
    const res = await request.get(path, { maxRedirects: 0 });
    expect(res.status(), path).toBe(503);
    expect(res.headers()["cache-control"], path).toBe("no-store");
    expect(res.headers()["vercel-cdn-cache-control"], path).toBeUndefined();
  }
});
