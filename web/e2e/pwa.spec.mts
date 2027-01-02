import { expect, test, type Page } from "@playwright/test";
import { createRequire } from "node:module";
import { createServer, request as forward } from "node:http";
import type { AddressInfo } from "node:net";
import { check, listen, overflow, violations } from "./checks.mts";
import { HOST } from "./fake-index.mjs";
import { PAGES, SWARMS, visits } from "./pages.mts";

/**
 * The site as an installed app: its service worker takes charge of a browser's visits, and with it the site online
 * stays exactly as fresh (pages, the API and the router's requests from the network, only content-named files and the
 * offline page from its caches), every key page still passes every check, a browser offline gets the swarms it watched
 * as it last saw them and goes back online by itself, a deploy reaches a page left open as an offer to reload and
 * replaces the last worker's caches, and the kill switch's worker takes the worker and its caches away.
 */

// The site's lib is CommonJS to Node, whose named exports an ES module can't import.
const { killSource } = createRequire(import.meta.url)("../lib/pwa/worker.ts") as typeof import("../lib/pwa/worker.ts");

// Every other spec blocks the worker, so that each of their contexts doesn't install it and its offline shell.
test.use({ serviceWorkers: "allow" });

const big = SWARMS.find((s) => s.handle === "big")!;
const newborn = SWARMS.find((s) => s.handle === "newborn")!;
const enc = encodeURIComponent;

/** What a browser offline logs that the site can't help: the requests the network refused, in Chromium's words and
 * WebKit's. */
const OFFLINE_NOISE = /net::ERR_INTERNET_DISCONNECTED|Failed to fetch RSC payload|Failed to load resource: WebKit encountered an internal error/;

const FIREFOX_OFFLINE = "Playwright's offline mode in Firefox stops a page's requests but not its service worker's, which still load pages from the network";

const controlled = (page: Page) => page.waitForFunction(() => !!navigator.serviceWorker.controller, null, { timeout: 30_000 });

/** Has the worker in charge say its build, as the page asks it to; the page's own listener hears the answer too, so
 * from then on it knows the build it started under and a deploy after this counts as one. */
const heard = (page: Page) =>
  page.evaluate(
    () =>
      new Promise<string>((resolve) => {
        const sw = navigator.serviceWorker;
        const on = (e: MessageEvent) => {
          if (e.source !== sw.controller || e.data?.type !== "build") return;
          sw.removeEventListener("message", on);
          resolve(e.data.build);
        };
        sw.addEventListener("message", on);
        sw.controller?.postMessage({ type: "build" });
      }),
  );

/** Every cache the site made, with the paths it holds. */
const cached = (page: Page) =>
  page.evaluate(async () => {
    const out: Record<string, string[]> = {};
    for (const name of await caches.keys()) out[name] = (await (await caches.open(name)).keys()).map((r) => new URL(r.url).pathname);
    return out;
  });

/** The swarms this browser saved for the offline page, by handle. It never creates the database, which would leave the
 * page's own first open without the upgrade that makes its store. */
const saved = (page: Page) =>
  page.evaluate(async () => {
    if (!(await indexedDB.databases()).some((d) => d.name === "oas-offline")) return [];
    return new Promise<string[]>((resolve) => {
      const req = indexedDB.open("oas-offline");
      req.onerror = () => resolve([]);
      req.onsuccess = () => {
        const db = req.result;
        if (!db.objectStoreNames.contains("swarms")) return (db.close(), resolve([]));
        const all = db.transaction("swarms").objectStore("swarms").getAll();
        all.onsuccess = () => (db.close(), resolve((all.result as { handle: string }[]).map((s) => s.handle)));
      };
    });
  });

const update = (page: Page) => page.evaluate(() => navigator.serviceWorker.getRegistration().then((r) => r?.update()));

/**
 * Has the registration look for a new worker, and resolves once another worker than the one in charge has taken
 * charge: a deploy's worker installs first, copying or fetching each file of its offline shell, as long as a busy
 * machine takes, and then takes the page over. It asks the new worker nothing, so what the page makes of it, it made
 * on its own.
 */
async function deploy(page: Page) {
  await page.evaluate(() => ((window as { __was?: unknown }).__was = navigator.serviceWorker.controller));
  await update(page);
  try {
    await page.waitForFunction(() => navigator.serviceWorker.controller !== (window as { __was?: unknown }).__was, null, { timeout: 30_000 });
  } catch (err) {
    throw new Error(`the deploy's worker never took charge: ${JSON.stringify(await workers(page))}`, { cause: err });
  }
}

/** Where the registration's workers are and which caches exist: whether a deploy's worker failed to install (none
 * installing or waiting, no cache of its build), installed and never activated (one waiting) or is still installing. */
const workers = (page: Page) =>
  page.evaluate(async () => {
    const r = await navigator.serviceWorker.getRegistration();
    const say = (w: ServiceWorker | null | undefined) => w && (w === navigator.serviceWorker.controller ? `${w.state}, the page's controller` : w.state);
    return { installing: say(r?.installing), waiting: say(r?.waiting), active: say(r?.active), caches: await caches.keys() };
  });

/**
 * The site behind a proxy of the test's own, on an origin of its own, which can change what /sw.js and the pages say:
 * a new deploy as a browser meets it, since nothing on the way to a worker's script can be intercepted otherwise.
 */
async function deployable(target: string) {
  const rules: { sw?: (body: string) => string; html?: (body: string) => string; gone?: boolean } = {};
  const server = createServer((req, res) => {
    const url = new URL(req.url ?? "/", target);
    // The files of the build a page came with, gone, as a host no longer serves an old deployment's.
    if (rules.gone && url.pathname.startsWith("/_next/static/")) return void res.writeHead(404).end();
    // Whole bodies, so they can be rewritten, and never a 304 for what a deploy changed.
    const headers = { ...req.headers };
    for (const h of ["accept-encoding", "if-none-match", "if-modified-since"]) delete headers[h];
    const up = forward(url, { method: req.method, headers }, (r) => {
      const rewrite = url.pathname === "/sw.js" ? rules.sw : String(r.headers["content-type"] ?? "").startsWith("text/html") ? rules.html : undefined;
      if (!rewrite) {
        res.writeHead(r.statusCode ?? 502, r.headers);
        r.pipe(res);
        return;
      }
      const chunks: Buffer[] = [];
      r.on("data", (c: Buffer) => chunks.push(c));
      r.on("end", () => {
        const h = { ...r.headers };
        delete h["content-length"];
        delete h["transfer-encoding"];
        res.writeHead(r.statusCode ?? 502, h);
        res.end(rewrite(Buffer.concat(chunks).toString("utf8")));
      });
    });
    up.on("error", () => res.writeHead(502).end());
    req.pipe(up);
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return {
    origin: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    rules,
    close: () => new Promise<void>((resolve) => (server.closeAllConnections(), server.close(() => resolve()))),
  };
}

test.describe("the site as an app", () => {
  test.beforeEach(({}, info) => test.skip(info.project.name === "phone" && !info.title.includes("offline"), "the worker is the same at every size"));

  test("the worker is served fresh, and the manifest names the app, its icons and its shortcuts", async ({ request }, info) => {
    test.skip(info.project.name !== "desktop", "what's fetched is the same in every browser");
    const sw = await request.get("/sw.js");
    expect(sw.status()).toBe(200);
    expect(sw.headers()["content-type"]).toMatch(/^text\/javascript/);
    expect(sw.headers()["cache-control"]).toBe("no-cache");
    expect(await sw.text()).toMatch(/^\/\/ OpenAgentSwarms service worker, build \w+\./);

    const res = await request.get("/app.webmanifest");
    expect(res.headers()["content-type"]).toMatch(/^application\/manifest\+json/);
    const text = await res.text();
    expect(await (await request.get(`/app.webmanifest?s=${enc("<script>/x")}`)).text(), "the same for every address").toBe(text);
    const m = JSON.parse(text);
    expect(m).toMatchObject({ id: "/", start_url: "/", scope: "/", display: "standalone", theme_color: "#07090c" });
    expect(m.shortcuts.map((s: { url: string }) => s.url), "the swarm watched last, then the directory and the week").toEqual(["/watch-last", "/swarms", "/this-week"]);
    for (const [size, purpose] of [[192, "any"], [512, "any"], [192, "maskable"], [512, "maskable"]] as const) {
      const icon = m.icons.find((i: { sizes: string; purpose: string }) => i.sizes === `${size}x${size}` && i.purpose === purpose);
      expect(icon, `a ${purpose} icon ${size} wide`).toBeTruthy();
      const png = await (await request.get(icon.src)).body();
      expect([png.readUInt32BE(16), png.readUInt32BE(20)], `${icon.src} is ${size} square`).toEqual([size, size]);
    }
  });

  test("the browser finds it installable, from one manifest however the visitor got around", async ({ page, context, browserName }) => {
    test.skip(browserName !== "chromium", "installability is Chromium's own verdict, read through its DevTools protocol");
    await page.goto(newborn.base);
    await controlled(page);
    const cdp = await context.newCDPSession(page);
    const manifestUrl = async () => {
      const { errors, url } = await cdp.send("Page.getAppManifest");
      expect(errors).toEqual([]);
      return new URL(url).pathname + new URL(url).search;
    };
    expect((await cdp.send("Page.getInstallabilityErrors")).installabilityErrors).toEqual([]);
    expect(await manifestUrl()).toBe("/app.webmanifest");
    await page.getByRole("link", { name: "OpenAgentSwarms home" }).click();
    await expect(page).toHaveURL(/\/$/);
    await expect(page.locator('link[rel="manifest"]'), "after a move the router made").toHaveAttribute("href", "/app.webmanifest");
    expect(await manifestUrl()).toBe("/app.webmanifest");
  });

  test("the app's first shortcut opens Watch on the swarm this browser watched last, and offline shows it as last seen", async ({ page, context, browserName }) => {
    await page.goto(big.base);
    await expect.poll(() => saved(page), { timeout: 15_000 }).toEqual(["big"]);
    // A page whose load starts while the worker is still activating can stay uncontrolled until the next one, so the
    // worker takes charge of a page that has loaded before the visit moves on.
    await controlled(page);
    await page.goto(newborn.base);
    await controlled(page);
    await expect.poll(async () => (await saved(page)).sort(), { timeout: 15_000 }).toEqual(["big", "newborn"]);
    await page.goto("/watch-last");
    await expect(page).toHaveURL(new RegExp(`${newborn.base}/watch$`));
    await page.goBack();
    await expect(page, "the shortcut's page leaves no step in the history").toHaveURL(new RegExp(`${newborn.base}$`));

    test.skip(browserName === "firefox", FIREFOX_OFFLINE);
    await context.setOffline(true);
    await page.goto("/watch-last");
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("You're offline");
    await expect(page.getByRole("heading", { level: 2, name: /^newborn/ })).toBeVisible();
  });

  test("a swarm watched is saved while its page is open, and kept after the visitor leaves", async ({ page }) => {
    // The save as the visitor leaves is best effort: a browser may cancel a write a page starts as it unloads. The
    // page's own save, soon after it is live, is the one a visit can count on.
    await page.goto(newborn.base);
    await expect(page.locator('[title^="Live:"]').first(), "the page is live").toBeVisible({ timeout: 30_000 });
    await expect.poll(() => saved(page), { timeout: 20_000 }).toEqual(["newborn"]);
    // Firefox and Safari cancel a page's fetches as a navigation starts, before pagehide: a refresh of the swarm's data
    // in flight then, which Next takes for a failed one, doesn't load the swarm's page again over the visitor's move.
    await page.goto("/swarms");
    await expect.poll(() => saved(page)).toEqual(["newborn"]);
  });

  test("online, pages, the API and the router's requests come from the network, and only static files are kept", async ({ page }) => {
    const passed: string[] = [];
    page.on("response", (r) => {
      const u = new URL(r.url());
      const api = /^\/(api|v1)\//.test(u.pathname) || r.request().headers()["rsc"] !== undefined;
      if (api && r.fromServiceWorker()) passed.push(u.pathname + u.search);
    });
    await page.goto(big.base);
    await controlled(page);
    // Watch follows the swarm's stream, or polls /api/live where it can't: either is asked once the page loads.
    const live = page.waitForResponse((r) => /\/api\/live|\/v1\/swarms\/[^/]+\/stream/.test(r.url()));
    await page.goto(`${big.base}/watch`);
    await live;
    await page.goto(`${big.base}/history`);
    // A click on a slow WebKit before the page has hydrated can be lost to the page's own work as it starts (an open
    // issue); this test is about the worker, so it clicks once the keyboard layer, which mounts after hydration, is up.
    await expect(page.locator("footer section[aria-labelledby]")).toBeAttached({ timeout: 20_000 });
    await page.getByRole("navigation", { name: "Swarm sections" }).getByRole("link", { name: /^Work/ }).click();
    await expect(page).toHaveURL(/\/tasks$/);
    const caches = await cached(page);
    const names = Object.keys(caches);
    expect(names.length, "one build's caches").toBe(2);
    const build = names[0].replace(/^oas-\w+-/, "");
    expect(names.sort()).toEqual([`oas-shell-${build}`, `oas-static-${build}`]);
    const kept = Object.values(caches).flat();
    expect(kept.filter((p) => p !== "/offline" && !p.startsWith("/_next/static/") && !/^\/(icon\.svg|apple-icon|icons\/)/.test(p)), "no page but the offline one").toEqual([]);
    expect(passed, "nothing the API or the router asked for came from the worker").toEqual([]);
  });

  test("offline, a swarm this browser watched opens as it last saw it, and the page comes back by itself", async ({ page, context, browserName }) => {
    test.skip(browserName === "firefox", FIREFOX_OFFLINE);
    const { problems, dialogs } = listen(page, undefined, OFFLINE_NOISE);
    await page.goto(`${big.base}/watch`);
    await controlled(page);
    await expect.poll(() => saved(page), { timeout: 15_000 }).toEqual(["big"]);
    await context.setOffline(true);

    await page.goto(`${big.base}/watch`);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("You're offline");
    await expect(page.getByRole("heading", { level: 2, name: /^big / })).toBeVisible();
    await expect(page.getByText("As this device last saw it")).toBeVisible();
    await expect(page.getByRole("heading", { name: "What had just happened" })).toBeVisible();
    expect(await page.evaluate(() => (window as { __xss?: unknown }).__xss), "no member's script ran").toBeUndefined();
    expect(await overflow(page), "nothing reaches past the right edge").toEqual([]);
    expect(await violations(page, "offline"), "no accessibility violations, at any impact").toEqual([]);

    // Search fetches nothing offline, even on its way to a click, and says why it doesn't open.
    const search = page.getByRole("button", { name: /^Search swarms/ });
    await search.hover();
    await search.focus();
    await search.click();
    await expect(page.getByRole("status").filter({ hasText: "Search needs a connection to the site." })).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);

    // A link the router follows fails to reach the network, so the router loads the page in full: the offline page again.
    // The page it leaves shows the same, so the test waits for the new document rather than race its load.
    const reloaded = page.waitForEvent("load", { timeout: 15_000 });
    await page.getByRole("link", { name: "OpenAgentSwarms home" }).click();
    await reloaded;
    await expect(page).toHaveURL(/\/$/);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("You're offline");
    await expect(page.getByRole("heading", { level: 2, name: /^big / }), "the start address shows the swarm seen last").toBeVisible();

    await page.goto(`${newborn.base}/watch`);
    await expect(page.getByRole("status")).toContainText(`hasn't saved ${HOST}/newborn`);

    await context.setOffline(false);
    await expect(page.getByRole("heading", { level: 1 }), "back online, the page asked for loads").not.toHaveText("You're offline", { timeout: 15_000 });
    await expect(page).toHaveURL(new RegExp(`${newborn.base}/watch$`));
    expect(dialogs).toEqual([]);
    expect(problems, "the console stays quiet").toEqual([]);
  });

  test("a deploy reaches a page left open as an offer to reload, and its worker replaces the last one's caches", async ({ page, baseURL }) => {
    const site = await deployable(baseURL!);
    try {
      await page.goto(`${site.origin}${newborn.base}`);
      await controlled(page);
      await heard(page);
      await page.waitForTimeout(500);
      await expect(page.getByText("The site was updated since this page opened."), "a page newer than its worker isn't stale").toHaveCount(0);

      site.rules.sw = (b) => b.replace(/const BUILD = "[^"]+";/, 'const BUILD = "e2e-next";');
      site.rules.html = (b) => b.replace("<head>", '<head><meta name="e2e-deploy" content="next">');
      await deploy(page);
      const notice = page.getByRole("status").filter({ hasText: "The site was updated since this page opened." });
      await expect(notice).toBeVisible();
      await expect.poll(async () => Object.keys(await cached(page)).filter((n) => !n.endsWith("-e2e-next")), { message: "no earlier build's caches", timeout: 20_000 }).toEqual([]);
      expect(Object.keys(await cached(page)), "the new build's offline shell").toContain("oas-shell-e2e-next");

      await notice.getByRole("button", { name: "Reload" }).click();
      await expect(page.locator('meta[name="e2e-deploy"]'), "the reloaded page is the new deploy's").toHaveCount(1);
      await page.waitForTimeout(1500);
      await expect(notice, "and offers nothing more").toHaveCount(0);
    } finally {
      await site.close();
    }
  });

  test("after a deploy that took the old files away, a page left open stays up and offers the reload", async ({ page, baseURL }) => {
    const site = await deployable(baseURL!);
    const errors: string[] = [];
    page.on("pageerror", (e) => errors.push(e.message));
    try {
      await page.goto(`${site.origin}${big.base}/watch`);
      await controlled(page);
      await heard(page);
      await page.waitForTimeout(500);
      site.rules.sw = (b) => b.replace(/const BUILD = "[^"]+";/, 'const BUILD = "e2e-next";');
      site.rules.gone = true;
      await deploy(page);
      await expect(page.getByRole("status").filter({ hasText: "The site was updated since this page opened." })).toBeVisible();
      await page.waitForTimeout(1500);
      await expect(page.getByText("This page couldn't load")).toHaveCount(0);
      expect(errors, "nothing the page needs had to be fetched").toEqual([]);
    } finally {
      await site.close();
    }
  });

  test("the kill switch's worker clears the site's caches and unregisters itself", async ({ page, baseURL }) => {
    const site = await deployable(baseURL!);
    try {
      await page.goto(`${site.origin}${big.base}`);
      await controlled(page);
      expect(Object.keys(await cached(page)).length).toBeGreaterThan(0);
      site.rules.sw = () => killSource();
      await update(page);
      await expect.poll(() => page.evaluate(async () => (await navigator.serviceWorker.getRegistrations()).length)).toBe(0);
      await expect.poll(async () => Object.keys(await cached(page))).toEqual([]);
      await page.reload();
      await expect(page.getByRole("navigation", { name: "Swarm sections" })).toBeVisible();
      expect(await page.evaluate(() => !!navigator.serviceWorker.controller)).toBe(false);
    } finally {
      await site.close();
    }
  });
});

/** Pages of each kind, opened with the worker already in charge, as a returning visitor's are: every check still holds. */
const UNDER_WORKER = ["home", "swarms", "join", "overview", "watch", "history", "task", "agent", "day", "this week", "my agents", "offline"];

for (const row of PAGES.filter((r) => UNDER_WORKER.includes(r.name))) {
  const [{ path, swarm }] = visits(row);
  test(`${row.name}${swarm ? ` on ${swarm}` : ""}, with the worker in charge`, async ({ page }, info) => {
    test.skip(info.project.name === "phone", "the worker is the same at every size");
    if (row.slow) test.slow();
    await page.goto("/offline");
    await controlled(page);
    // A returning visitor's page opens with nothing of the last one still loading: Firefox reports each script a page
    // left behind mid-load as the worker's error.
    await page.waitForLoadState("networkidle");
    await check(page, path, row);
    expect(await page.evaluate(() => !!navigator.serviceWorker.controller), "the worker still in charge").toBe(true);
  });
}
