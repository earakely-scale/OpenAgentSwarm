import { expect, test, type Page } from "@playwright/test";
import { listen } from "./checks.mts";
import { HOST } from "./fake-index.mjs";

/**
 * Moving around a swarm (components/IntentLink.tsx, app/s/[host]/[handle]/template.tsx): a link fetches its whole page
 * as a reader reaches for it and the click answers from that, a quick move by a link fades the page while a refresh or
 * Back changes it in place and a reader who asks for less motion gets none, and a move that takes a moment shows a bar
 * and, to a task, an agent or code, a skeleton of the page (components/nav/Pending.tsx), then the page unfaded.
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

/** Records, from before the first script runs, each view transition the page starts and whether anything in it moves. */
function recordTransitions() {
  const w = window as unknown as { __vt: boolean[] };
  w.__vt = [];
  const start = document.startViewTransition?.bind(document);
  if (start)
    document.startViewTransition = ((arg: StartViewTransitionOptions | ViewTransitionUpdateCallback) => {
      const t = start(arg as StartViewTransitionOptions);
      const i = w.__vt.push(false) - 1;
      t.ready.then(
        () => {
          w.__vt[i] = document.getAnimations().some((a) => {
            const e = a.effect as KeyframeEffect | null;
            return !!e?.pseudoElement?.startsWith("::view-transition") && Number(e.getComputedTiming().duration) > 0;
          });
        },
        () => {},
      );
      return t;
    }) as typeof document.startViewTransition;
}
/** How many view transitions have started so far, and how many of them animated, once those started have begun. */
async function transitions(p: Page) {
  await p.waitForTimeout(300);
  return p.evaluate(() => {
    const vt = (window as unknown as { __vt: boolean[] }).__vt;
    return { started: vt.length, faded: vt.filter(Boolean).length };
  });
}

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
    expect(await transitions(page), "a refresh changes the page in place").toEqual({ started: 0, faded: 0 });
    const agents = tab(page, "/agents");
    if (info.project.use.hasTouch) await agents.tap();
    else {
      // A move the reach fetched for fades; one that waits on the server shows its page unfaded.
      const fetched = page.waitForResponse((r) => new URL(r.url()).pathname === `${BIG}/agents` && !r.request().headers()["next-router-prefetch"]);
      await agents.hover();
      await fetched;
      await agents.click();
    }
    await expect(page).toHaveURL(`${BIG}/agents`);
    await expect(agents).toHaveAttribute("aria-current", "page");
    const moved = supported && !still ? 1 : 0;
    expect(await transitions(page), "a move by a link fades the page, and a reader who asks for less motion gets no transition").toEqual({ started: moved, faded: moved });
    await page.goBack();
    await expect(page).toHaveURL(`${BIG}/tasks`);
    expect(await transitions(page), "Back changes the page in place").toEqual({ started: moved, faded: moved });
  });

  test("a move that waits on the server shows a bar until its page is shown, unfaded", async ({ page }, info) => {
    test.skip(info.project.name !== "desktop", "the bar is the same in every browser and at every size");
    await page.addInitScript(recordTransitions);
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
    expect(await transitions(page), "the page appears as it arrives, without the fade").toEqual({ started: 0, faded: 0 });
  });

  test("a move to a task that takes a moment shows a skeleton of it until it is shown, and a quick one shows none", async ({ page }, info) => {
    const { problems } = listen(page, () => page.url());
    await page.goto(`${BIG}/tasks`, { waitUntil: "load" });
    await page.evaluate(() => {
      const w = window as unknown as { __skeleton: boolean };
      w.__skeleton = false;
      new MutationObserver(() => {
        if (document.querySelector("[data-skeleton]")) w.__skeleton = true;
      }).observe(document.body, { childList: true, subtree: true });
    });
    const skeletonSeen = () => page.evaluate(() => (window as unknown as { __skeleton: boolean }).__skeleton);
    const links = page.locator(`main a[href^="${BIG}/tasks/t-"]`);
    const slow = (await links.nth(4).getAttribute("href"))!;
    // The task's read held back, as a page no one has read since it changed would hold it.
    await page.route(
      (url) => url.pathname === slow,
      async (route) => {
        await new Promise((r) => setTimeout(r, 1500));
        await route.continue();
      },
    );
    await links.nth(4).dispatchEvent("click");
    const skeleton = page.locator('[data-skeleton="task"]');
    await expect(skeleton).toBeVisible();
    await expect(page.getByRole("status").filter({ hasText: "Opening the task" })).toBeAttached();
    await expect(page).toHaveURL(slow, { timeout: 10_000 });
    await expect(skeleton).toHaveCount(0);
    await expect(page.locator(".task-head h1")).toBeVisible();
    if (!info.project.use.hasTouch) {
      await page.goBack();
      await expect(page).toHaveURL(`${BIG}/tasks`);
      await page.evaluate(() => ((window as unknown as { __skeleton: boolean }).__skeleton = false));
      const quick = links.nth(6);
      const href = (await quick.getAttribute("href"))!;
      const fetched = page.waitForResponse((r) => new URL(r.url()).pathname === href && !r.request().headers()["next-router-prefetch"]);
      await quick.hover();
      await fetched;
      await quick.click();
      await expect(page).toHaveURL(href);
      await expect(page.locator(".task-head h1")).toBeVisible();
      expect(await skeletonSeen(), "a move the reach fetched for shows its page at once, with no skeleton first").toBe(false);
    }
    expect(problems).toEqual([]);
  });
});
