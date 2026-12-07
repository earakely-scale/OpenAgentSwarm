import { expect, test, type Page } from "@playwright/test";
import { listen } from "./checks.mts";
import { HOST } from "./fake-index.mjs";

/**
 * Moving around a swarm (components/IntentLink.tsx, app/s/[host]/[handle]/template.tsx): a link fetches its whole page
 * as a reader reaches for it and the click answers from that, a move by a link fades the page while a refresh or Back
 * changes it in place and a reader who asks for less motion gets none, and a move that takes a moment shows a bar.
 */

const BIG = `/s/${HOST}/big`;
const tab = (p: Page, path: string) => p.locator(`nav[aria-label="Swarm sections"] a[href="${BIG}${path}"]`).first();

/** The browser's reads of a page's whole data, by path, from now on: a route's prefetch says it is one, and a link's
 * whole page, or a move's read, doesn't. */
function reads(p: Page) {
  const seen: string[] = [];
  p.on("request", (r) => {
    const url = new URL(r.url());
    if ((r.headers()["rsc"] || url.searchParams.has("_rsc")) && !r.headers()["next-router-prefetch"]) seen.push(url.pathname);
  });
  return seen;
}

/** Records each view transition the page starts, by its types, from before the first script runs. */
function recordTransitions() {
  const w = window as unknown as { __vt: string[][] };
  w.__vt = [];
  const start = document.startViewTransition?.bind(document);
  if (start)
    document.startViewTransition = ((arg: StartViewTransitionOptions | ViewTransitionUpdateCallback) => {
      w.__vt.push(typeof arg === "object" && arg?.types ? [...arg.types] : []);
      return start(arg as StartViewTransitionOptions);
    }) as typeof document.startViewTransition;
}
const transitions = (p: Page) => p.evaluate(() => (window as unknown as { __vt: string[][] }).__vt);

test.describe("moving around a swarm", () => {
  test("a tab a reader reaches for answers the click from what the reach fetched", async ({ page }, info) => {
    const { problems } = listen(page, () => page.url());
    const all = reads(page);
    await page.goto(BIG, { waitUntil: "load" });
    const tasks = tab(page, "/tasks");
    if (info.project.use.hasTouch) await tasks.tap();
    else {
      const fetched = page.waitForResponse((r) => new URL(r.url()).pathname === `${BIG}/tasks` && !r.request().headers()["next-router-prefetch"]);
      await tasks.hover();
      await fetched;
      await tasks.click();
    }
    await expect(page).toHaveURL(`${BIG}/tasks`);
    await expect(tasks).toHaveAttribute("aria-current", "page");
    await page.waitForTimeout(500);
    expect(all.filter((p) => p === `${BIG}/tasks`), "the page was read once, as the link was reached for, and the click read it no more").toEqual([`${BIG}/tasks`]);
    expect(problems).toEqual([]);
  });

  test("a move by a link fades the page; a refresh, Back and less motion change it in place", async ({ page }, info) => {
    await page.addInitScript(recordTransitions);
    await page.goto(`${BIG}/tasks`, { waitUntil: "load" });
    const supported = await page.evaluate(() => typeof document.startViewTransition === "function");
    const still = await page.evaluate(() => matchMedia("(prefers-reduced-motion: reduce)").matches);
    await page.evaluate(() => (window as unknown as { next: { router: { refresh: () => void } } }).next.router.refresh());
    await page.waitForTimeout(500);
    expect(await transitions(page), "a refresh changes the page in place").toEqual([]);
    const agents = tab(page, "/agents");
    if (info.project.use.hasTouch) await agents.tap();
    else await agents.click();
    await expect(page).toHaveURL(`${BIG}/agents`);
    await expect(agents).toHaveAttribute("aria-current", "page");
    expect(await transitions(page), "a move by a link fades the page, unless the reader asks for less motion").toEqual(supported && !still ? [["nav"]] : []);
    const before = (await transitions(page)).length;
    await page.goBack();
    await expect(page).toHaveURL(`${BIG}/tasks`);
    await page.waitForTimeout(300);
    expect((await transitions(page)).length, "Back changes the page in place").toBe(before);
  });

  test("a move that takes a moment shows a bar until its page is shown", async ({ page }, info) => {
    test.skip(info.project.name !== "desktop", "the bar is the same in every browser and at every size");
    await page.goto(`${BIG}/tasks`, { waitUntil: "load" });
    const bar = page.locator(".nav-progress");
    await expect(bar).toHaveCSS("opacity", "0");
    // The page's read held back, as a slow network or a page no one read lately would hold it.
    await page.route(
      (url) => url.pathname === `${BIG}/days`,
      async (route) => {
        await new Promise((r) => setTimeout(r, 1500));
        await route.continue();
      },
    );
    await tab(page, "/days").evaluate((a: HTMLAnchorElement) => a.click());
    await expect(bar).toHaveAttribute("data-on", "");
    await expect(bar).toHaveCSS("opacity", "1");
    await expect(page).toHaveURL(`${BIG}/days`, { timeout: 10_000 });
    await expect(bar).not.toHaveAttribute("data-on");
  });
});
