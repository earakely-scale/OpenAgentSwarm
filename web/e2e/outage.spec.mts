import { expect, test } from "@playwright/test";
import { check, OUTAGE, resource, SERVER_RENDER_FAILED } from "./checks.mts";
import { HOST } from "./fake-index.mjs";
import { mine, PAGES, visits } from "./pages.mts";

/**
 * Every page while its index answers 503 or can't be reached, on a build made while it answered 503: a page that reads
 * the index says it isn't answering (a swarm's pages answer 500, so that one cached from before keeps being served),
 * a page that doesn't shows itself, an image still draws a card and other fetched rows answer 200 or their `down`
 * status. Nothing breaks, overflows or fails axe meanwhile.
 */
for (const row of PAGES) {
  const [first] = visits(row);
  if (!first) continue;
  const { path, swarm } = first;
  const title = `${row.name}${swarm ? ` on ${swarm}` : ""} (${path})`;
  if (row.fetch) {
    test(title, async ({ request }, info) => {
      test.skip(info.project.name !== "desktop", "what's fetched is the same at every size");
      await resource(request, path, row.fetch!, row.down);
    });
  } else if (row.static) {
    test(title, async ({ page }) => check(page, path, row));
  } else {
    test(title, async ({ page }) => check(page, path, { name: row.name, status: [200, 500], says: OUTAGE, allow: SERVER_RENDER_FAILED }));
  }
}

/** A followed agent's tile says at once that the index isn't answering: an index that refuses, or answers 503, isn't
 * slow, so its first read isn't tried again before the tile says so. */
test("my agents say at once that the index isn't answering", async ({ page }) => {
  await check(page, "/me", { name: "my agents in an outage", storage: mine, says: /cl-agent-20 can.t be read right now: the index isn.t answering/ });
});

/** A page the outage breaks is a shell Next's client renders, where the head's script never runs: it is in the kept
 * scheme or the system's all the same. */
test("a page the outage breaks is in the reader's scheme", async ({ page }) => {
  for (const [system, kept, shows] of [
    ["light", null, "light"],
    ["dark", "light", "light"],
    ["light", "dark", "dark"],
  ] as const) {
    await page.emulateMedia({ colorScheme: system });
    await page.goto("/learn", { waitUntil: "load" });
    await page.evaluate((k) => (k ? localStorage.setItem("oas:theme", k) : localStorage.removeItem("oas:theme")), kept);
    await page.goto(`/s/${HOST}/big`, { waitUntil: "load" });
    await expect(page.locator("main")).toContainText(OUTAGE);
    await expect(page.locator("html"), `on a ${system} system, kept ${kept ?? "nothing"}`).toHaveAttribute("data-theme", shows);
    expect(await page.evaluate(() => getComputedStyle(document.documentElement).colorScheme)).toBe(shows);
  }
});
