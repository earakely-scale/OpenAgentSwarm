import { expect, test, type Page } from "@playwright/test";
import { listen } from "./checks.mts";
import { HOST } from "./fake-index.mjs";

/**
 * Moving around a swarm (components/IntentLink.tsx, app/s/[host]/[handle]/template.tsx): a link fetches its whole page
 * as a reader's pointer or keyboard rests on it and the click answers from that, while a click before that page is in
 * reads it once, itself; a quick move by a link fades the page while a refresh or Back changes it in place and a reader
 * who asks for less motion gets none; a move that takes a moment shows a bar and, to a task, an agent or code, a
 * skeleton of the page (components/nav/Pending.tsx), then the page unfaded; and a move anywhere else is a plain one.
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

/** Opens a page of the swarm and waits until it has hydrated, its keyboard layer up: what these tests look at (a reach's
 * fetch, a bar, a skeleton, a fade) is the hydrated page's. A click while the page hydrates has a test of its own. */
async function open(p: Page, path: string) {
  await p.goto(path, { waitUntil: "load" });
  await expect(p.locator("footer section[aria-labelledby]"), "the keyboard layer is up").toBeAttached();
}

/** Resolves once the whole page at path, fetched as a link to it is reached for, has arrived, and the page knows it
 * has: the page learns of the fetch from its resource timing (components/nav/track.ts), which a busy browser writes a
 * moment after the network is done with it, and a move before that is one that waits on the server. */
async function arrival(p: Page, path: string) {
  const r = await p.waitForResponse((r) => new URL(r.url()).pathname === path && !r.request().headers()["next-router-prefetch"]);
  await r.finished();
  await p.waitForFunction((url) => performance.getEntriesByName(url).length > 0, r.url());
}

/** Records, from before the first script runs, each view transition the page starts, the class its page carried as it
 * started (whether the site meant it to fade), and whether anything in it moves. */
function recordTransitions() {
  const w = window as unknown as { __vt: { as: string; faded: boolean; why?: string }[]; __vtBegun: Promise<void>[] };
  w.__vt = [];
  w.__vtBegun = [];
  const start = document.startViewTransition?.bind(document);
  if (start)
    document.startViewTransition = ((arg: StartViewTransitionOptions | ViewTransitionUpdateCallback) => {
      const as = [...new Set([...document.querySelectorAll("body *")].map((e) => getComputedStyle(e).viewTransitionClass).filter((c) => c && c !== "none"))].join(" ") || "none";
      const t = start(arg as StartViewTransitionOptions);
      const vt: { as: string; faded: boolean; why?: string } = { as, faded: false };
      w.__vt.push(vt);
      const moving = () =>
        document.getAnimations().some((a) => {
          const e = a.effect as KeyframeEffect | null;
          return !!e?.pseudoElement?.startsWith("::view-transition") && Number(e.getComputedTiming().duration) > 0;
        });
      // Looked for from the moment it's ready until it has finished, a frame at a time: Firefox can start its
      // pseudo-elements' animations a frame or more after ready.
      w.__vtBegun.push(
        t.ready.then(
          () =>
            new Promise<void>((done) => {
              let over = false;
              t.finished.then(
                () => (over = true),
                () => (over = true),
              );
              const ready = `the root ${document.documentElement.hasAttribute("data-moving") ? "moving" : "not moving"} at ready, its animations ${document.getAnimations().map((a) => `${(a.effect as KeyframeEffect | null)?.pseudoElement ?? "element"} ${(a as CSSAnimation).animationName ?? ""}`).join(", ") || "none"}`;
              const look = () => {
                if (moving()) vt.faded = true;
                if (vt.faded || over) {
                  if (!vt.faded) vt.why = ready;
                  return done();
                }
                requestAnimationFrame(look);
              };
              look();
            }),
          (e) => void (vt.why = `skipped, ${e}`),
        ),
      );
      return t;
    }) as typeof document.startViewTransition;
}
/** How many view transitions have started so far, and how many of them animated, once those started have begun to move
 * or have finished without moving, however long a busy browser takes to get there. `said` names each one's class as it
 * started, and why it was skipped if it was, for a failure to say. */
async function transitions(p: Page) {
  await p.waitForTimeout(300);
  const vt = await p.evaluate(async () => {
    const w = window as unknown as { __vt: { as: string; faded: boolean; why?: string }[]; __vtBegun: Promise<void>[] };
    await Promise.all(w.__vtBegun);
    return w.__vt;
  });
  return { started: vt.length, faded: vt.filter((t) => t.faded).length, said: vt.map((t) => `${t.as}${t.faded ? "" : ` (nothing moved: ${t.why ?? "not ready yet"})`}`).join(", ") };
}
/** Checks the transitions so far against what's wanted, saying each one's class and fate when they differ. */
async function expectTransitions(p: Page, what: string, want: { started: number; faded: number }) {
  const { said, ...got } = await transitions(p);
  expect(got, `${what}: ${said || "none started"}`).toEqual(want);
}

test.describe("moving around a swarm", () => {
  test("a tab a reader reaches for answers the click from what the reach fetched", async ({ page }, info) => {
    const { problems } = listen(page, () => page.url());
    const all = reads(page);
    await page.goto(BIG, { waitUntil: "load" });
    const tasks = tab(page, "/tasks");
    if (info.project.use.hasTouch) await tasks.tap();
    else {
      const fetched = arrival(page, `${BIG}/tasks`);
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
    await open(page, `${BIG}/tasks`);
    const supported = await page.evaluate(() => typeof document.startViewTransition === "function");
    const still = await page.evaluate(() => matchMedia("(prefers-reduced-motion: reduce)").matches);
    await page.evaluate(() => (window as unknown as { next: { router: { refresh: () => void } } }).next.router.refresh());
    await page.waitForTimeout(500);
    await expectTransitions(page, "a refresh changes the page in place", { started: 0, faded: 0 });
    const agents = tab(page, "/agents");
    if (info.project.use.hasTouch) await agents.tap();
    else {
      // A move the reach fetched for fades; one that waits on the server shows its page unfaded.
      const fetched = arrival(page, `${BIG}/agents`);
      await agents.hover();
      await fetched;
      await agents.click();
    }
    await expect(page).toHaveURL(`${BIG}/agents`);
    await expect(agents).toHaveAttribute("aria-current", "page");
    const moved = supported && !still ? 1 : 0;
    await expectTransitions(page, "a move by a link fades the page, and a reader who asks for less motion gets no transition", { started: moved, faded: moved });
    await page.goBack();
    await expect(page).toHaveURL(`${BIG}/tasks`);
    await expectTransitions(page, "Back changes the page in place", { started: moved, faded: moved });
  });

  test("a move that waits on the server shows a bar until its page is shown, unfaded", async ({ page }, info) => {
    test.skip(info.project.name !== "desktop", "the bar is the same in every browser and at every size");
    await page.addInitScript(recordTransitions);
    await open(page, `${BIG}/tasks`);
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
    await expectTransitions(page, "the page appears as it arrives, without the fade", { started: 0, faded: 0 });
  });

  test("a click that comes before the reach's page has arrived reads the page once, and shows its skeleton unfaded", async ({ page }, info) => {
    test.skip(!!info.project.use.hasTouch, "a finger fetches a link's route alone");
    await page.addInitScript(recordTransitions);
    await open(page, `${BIG}/tasks`);
    const link = page.locator(`main a[href^="${BIG}/tasks/t-"]`).nth(3);
    const href = (await link.getAttribute("href"))!;
    // Every read of the task held back, its route's included, so the click comes while the reach still waits on it.
    await page.route(
      (url) => url.pathname === href,
      async (route) => {
        await new Promise((r) => setTimeout(r, 600));
        await route.continue().catch(() => {});
      },
    );
    const all = reads(page);
    await link.hover();
    await page.waitForTimeout(100);
    await link.click();
    await expect(page.locator('[data-skeleton="task"]')).toBeVisible();
    await expect(page).toHaveURL(href, { timeout: 10_000 });
    await expect(page.locator(".task-head h1")).toBeVisible();
    await page.waitForTimeout(800);
    expect(all.filter((p) => p === href), "the click read the page itself, and the reach sent no read of it after").toEqual([href]);
    await expectTransitions(page, "the page appears as it arrives, without the fade", { started: 0, faded: 0 });
  });

  test("a click that comes while the page hydrates moves with its bar and its page's skeleton", async ({ page }, info) => {
    test.skip(info.project.name !== "desktop", "the CPU is slowed through Chromium's own protocol, so that the page still hydrates once it has loaded");
    // Slowed fourfold on purpose, as a slow phone is: the test is as slow.
    test.slow();
    await (await page.context().newCDPSession(page)).send("Emulation.setCPUThrottlingRate", { rate: 4 });
    // The page clicks a task in the first moment after its load, every script in: whether React had reached the link by
    // then, and what the move showed.
    await page.addInitScript(() => {
      const w = window as unknown as { __click?: { href: string; hydrating: boolean }; __seen: { bar: boolean; skeleton: boolean } };
      w.__seen = { bar: false, skeleton: false };
      new MutationObserver(() => {
        if (document.querySelector(".nav-progress[data-on]")) w.__seen.bar = true;
        if (document.querySelector('[data-skeleton="task"]')) w.__seen.skeleton = true;
      }).observe(document, { childList: true, subtree: true, attributes: true });
      const fiber = (n: object) => Object.keys(n).some((k) => k.startsWith("__reactFiber"));
      addEventListener("load", () => {
        const next = new MessageChannel();
        next.port1.onmessage = () => {
          const a = document.querySelectorAll<HTMLAnchorElement>('main a[href*="/tasks/t-"]')[4];
          if (!a || !Object.keys(document).some((k) => k.startsWith("__reactContainer"))) return void next.port2.postMessage(0);
          w.__click = { href: a.getAttribute("href")!, hydrating: !fiber(a) };
          a.click();
        };
        next.port2.postMessage(0);
      });
    });
    // A task's read held a moment, so the move waits on the server.
    await page.route(
      (url) => /\/tasks\/t-/.test(url.pathname),
      async (route) => {
        if (!route.request().isNavigationRequest()) await new Promise((r) => setTimeout(r, 1500));
        await route.continue().catch(() => {});
      },
    );
    const loads: string[] = [];
    page.on("request", (r) => r.isNavigationRequest() && r.frame() === page.mainFrame() && loads.push(new URL(r.url()).pathname));
    await page.goto(`${BIG}/tasks`, { waitUntil: "commit" });
    const click = await (await page.waitForFunction(() => (window as unknown as { __click?: { href: string; hydrating: boolean } }).__click)).jsonValue();
    expect(click!.hydrating, "the click came while React hydrated the page").toBe(true);
    await expect(page).toHaveURL(click!.href, { timeout: 30_000 });
    await expect(page.locator(".task-head h1")).toBeVisible({ timeout: 30_000 });
    expect(await page.evaluate(() => (window as unknown as { __seen: unknown }).__seen), "the move showed its bar, then its page's skeleton").toEqual({ bar: true, skeleton: true });
    expect(loads, "the router made the move: the browser loaded no page of its own").toEqual([`${BIG}/tasks`]);
  });

  test("a read of the page in flight as the reader leaves by the address bar lets them go, its address's fragment and all", async ({ page }) => {
    // The network with an agent picked, which its address holds, and its read of itself held, so that the browser's
    // navigation meets the read in flight: Safari and Firefox call it off, and Next loads the page's own address again.
    await open(page, `${BIG}/network#a=founder`);
    let sent!: () => void;
    const out = new Promise<void>((r) => (sent = r));
    await page.route(
      (url) => url.pathname === `${BIG}/network` && url.searchParams.has("_rsc"),
      (route) => (route.request().headers()["next-router-prefetch"] ? route.continue() : (sent(), new Promise<void>(() => {}))),
    );
    await page.evaluate(() => (window as unknown as { next: { router: { refresh: () => void } } }).next.router.refresh());
    await out;
    await page.goto(`${BIG}/agents/founder`);
    await expect(page, "the reader reaches the page they asked for").toHaveURL(`${BIG}/agents/founder`);
    await expect(page.getByRole("heading", { level: 1, name: "founder" })).toBeVisible();
    await page.unrouteAll({ behavior: "ignoreErrors" });
  });

  test("keys stepping through a list fetch the whole page only of the item they stop on", async ({ page }, info) => {
    test.skip(!!info.project.use.hasTouch, "the list's keys are a keyboard's");
    await open(page, `${BIG}/tasks`);
    const all = reads(page);
    // Pressed one after another, each well inside the 250 ms a reach rests before it fetches the whole page.
    for (let i = 0; i < 10; i++) await page.keyboard.press("j");
    const focused = await page.evaluate(() => new URL((document.activeElement as HTMLAnchorElement).href).pathname);
    // The task focus rests on is read once its rest is over, whenever the router gets to it.
    await expect.poll(() => all.includes(focused), "the task focus rests on is read").toBe(true);
    expect(all.filter((p) => p.startsWith(`${BIG}/tasks/t-`)), "only the task focus rests on is read").toEqual([focused]);
  });

  test("a move between pages outside a swarm's is a plain one", async ({ page }) => {
    await page.goto("/docs", { waitUntil: "load" });
    const link = page.locator('main a[href^="/docs/"]').first();
    const href = (await link.getAttribute("href"))!;
    await link.hover();
    await page.waitForTimeout(200);
    await link.click();
    await expect(page).toHaveURL(href);
    expect(await page.evaluate(() => document.documentElement.dataset.moving), "nothing follows the move").toBeUndefined();
  });

  test("a move to a task that takes a moment shows a skeleton of it until it is shown, and a quick one shows none", async ({ page }, info) => {
    const { problems } = listen(page, () => page.url());
    await open(page, `${BIG}/tasks`);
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
      const fetched = arrival(page, href);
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
