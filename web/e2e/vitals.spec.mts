import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type APIRequestContext } from "@playwright/test";
import { SWARMS } from "./pages.mts";

/**
 * Real visitors' Core Web Vitals: a page's own report reaches /api/vitals and the site's log as one `web-vital` line a
 * metric, by path without its query; what another site's page, a robot or a malformed body sends is turned away or
 * dropped. The server's log is the file e2e/run.mjs writes it to.
 */

const LOG = join(import.meta.dirname, "..", "test-results", `${process.env.E2E_MODE ?? "current"}-server.log`);
const VISITOR = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36";

type Line = { path: string; name: string; value: number; rating: string; nav?: string; width?: number; why?: Record<string, unknown> };
const logged = (path: string): Line[] =>
  readFileSync(LOG, "utf8")
    .split("\n")
    .filter((l) => l.startsWith("web-vital "))
    .map((l) => JSON.parse(l.slice("web-vital ".length)) as Line)
    .filter((l) => l.path === path);

/** Each test's requests come from a visitor of their own, so one test's don't spend another's share of the limit, in
 * whichever worker it runs. */
const visitor = () => randomUUID();

const send = (request: APIRequestContext, data: unknown, headers: Record<string, string> = {}) =>
  request.post("/api/vitals", { data, headers: { "User-Agent": VISITOR, "Sec-Fetch-Site": "same-origin", ...headers } });

test.describe("Core Web Vitals", () => {
  test.beforeEach(({}, info) => test.skip(info.project.name !== "desktop", "the reports are the same at every size"));

  test("a page's own report is logged by path, a line a metric, rated by the site", async ({ request }) => {
    const path = `/e2e/vitals/${Date.now()}`;
    const ip = { "X-Real-IP": visitor() };
    const res = await send(request, {
      width: 390,
      net: "4g",
      m: [
        { path: `${path}?q=secret#t=1`, name: "LCP", value: 2600.4, nav: "navigate", why: { target: "main > h1", renderDelay: 900.2, loadDelay: -5, extra: "dropped", constructor: 1 } },
        { path, name: "CLS", value: 0.04321, nav: "navigate", why: { target: "div.card", state: "complete" } },
        { path, name: "INP", value: 120, nav: "soft-navigation", why: { type: "pointer", state: "nonsense", script: "/_next/static/chunks/a.js onClick", scriptTime: 80.4 } },
        { path, name: "TTFB", value: 99999999 },
        { path: "https://elsewhere.example/x", name: "FCP", value: 10 },
        { path, name: "toString", value: 10 },
      ],
    }, ip);
    expect(res.status()).toBe(204);
    await expect.poll(() => logged(path).length).toBe(3);
    const [lcp, cls, inp] = logged(path);
    expect(lcp).toMatchObject({ name: "LCP", value: 2600, rating: "needs-improvement", nav: "navigate", width: 390, why: { target: "main > h1", renderDelay: 900 } });
    expect(Object.keys(lcp.why!).sort()).toEqual(["renderDelay", "target"]);
    expect(cls).toMatchObject({ name: "CLS", value: 0.043, rating: "good", why: { target: "div.card", state: "complete" } });
    expect(inp).toMatchObject({ name: "INP", value: 120, rating: "good", nav: "soft-navigation", why: { type: "pointer", script: "/_next/static/chunks/a.js onClick", scriptTime: 80 } });
    expect(inp.why).not.toHaveProperty("state");
    expect(readFileSync(LOG, "utf8")).not.toContain("q=secret");
  });

  test("another site's page, a robot and a body out of shape are turned away, and a phone named like a robot isn't", async ({ request }) => {
    const path = `/e2e/vitals/refused/${Date.now()}`;
    const one = { m: [{ path, name: "LCP", value: 1000 }] };
    const ip = { "X-Real-IP": visitor() };
    expect((await send(request, one, { ...ip, "Sec-Fetch-Site": "cross-site" })).status()).toBe(403);
    expect((await send(request, one, { ...ip, "User-Agent": "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)" })).status()).toBe(204);
    expect((await send(request, one, { ...ip, "User-Agent": "AdsBot-Google (+http://www.google.com/adsbot.html)" })).status()).toBe(204);
    expect((await send(request, one, { ...ip, "User-Agent": "Mozilla/5.0 (X11; Linux x86_64) HeadlessChrome/158.0.0.0" })).status()).toBe(204);
    const phone = `${path}/phone`;
    const cubot = "Mozilla/5.0 (Linux; Android 10; CUBOT X30) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36";
    expect((await send(request, { m: [{ path: phone, name: "LCP", value: 1000 }] }, { ...ip, "User-Agent": cubot })).status()).toBe(204);
    await expect.poll(() => logged(phone).length, "a phone whose name ends in bot").toBe(1);
    expect((await send(request, { m: [] }, ip)).status()).toBe(400);
    expect((await send(request, { m: Array.from({ length: 13 }, () => one.m[0]) }, ip)).status()).toBe(400);
    expect((await send(request, [one], ip)).status()).toBe(400);
    expect((await request.post("/api/vitals", { data: "{", headers: { ...ip, "User-Agent": VISITOR, "Content-Type": "application/json" } })).status()).toBe(400);
    expect(logged(path)).toEqual([]);
  });

  test("a visitor who sends too many is told to wait", async ({ request }) => {
    const ip = { "X-Real-IP": visitor() };
    const path = `/e2e/vitals/many/${Date.now()}`;
    const statuses: number[] = [];
    for (let i = 0; i < 10; i++) statuses.push((await send(request, { m: [{ path, name: "FCP", value: 900 }] }, ip)).status());
    expect(statuses.slice(0, 8)).toEqual(Array(8).fill(204));
    expect(statuses.slice(8)).toEqual([429, 429]);
    await expect.poll(() => logged(path).length, "what it sent before it was told to wait").toBe(8);
  });

  test("a page a visitor opens reports its load when it's hidden", async ({ browser }) => {
    const context = await browser.newContext({ userAgent: VISITOR });
    // A visitor's browser, one of the page loads sampled; the test's browser is neither.
    await context.addInitScript(() => {
      Object.defineProperty(Navigator.prototype, "webdriver", { get: () => false });
      Math.random = () => 0;
    });
    // A stream of the swarm's events stays open, so the network never goes quiet: the page is turned away from it,
    // as an index serving all the streams it can turns one away, and follows the swarm by polls instead.
    await context.route(/\/v1\/swarms\/[^/]+\/stream/, (r) => r.fulfill({ status: 503, body: "busy" }));
    const page = await context.newPage();
    const big = SWARMS.find((s) => s.handle === "big")!;
    const path = `${big.base}/days`;
    const before = logged(path).length;
    // Once the page has loaded what it loads after it starts, the vitals among it, a visitor clicks.
    await page.goto(`${path}?from=e2e`, { waitUntil: "networkidle" });
    await page.getByRole("heading", { name: "Day by day" }).click();
    await page.waitForTimeout(1000);
    await page.evaluate(() => {
      Object.defineProperty(document, "visibilityState", { value: "hidden", configurable: true });
      document.dispatchEvent(new Event("visibilitychange", { bubbles: true }));
    });
    const names = () => new Set(logged(path).slice(before).map((l) => l.name));
    await expect.poll(() => [...names()].sort(), "its TTFB, FCP, LCP and CLS").toEqual(expect.arrayContaining(["CLS", "FCP", "LCP", "TTFB"]));
    expect(readFileSync(LOG, "utf8")).not.toContain("from=e2e");
    await context.close();
  });
});
