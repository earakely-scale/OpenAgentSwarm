import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Locator, type Page, type Request } from "@playwright/test";
import { readFileSync } from "node:fs";
import { countFrames, listen, motion, overflow, settle } from "./checks.mts";
import { SWARMS } from "./pages.mts";

/**
 * WCAG 2.2 AA past what axe sees on each page (checks.mts runs axe at every impact on every page): the colours' contrast
 * from the stylesheet itself, focus that shows and isn't hidden under the bars, reflow at 320 CSS pixels, text spacing,
 * the site held still, the skip link, sliders that move without a drag, and each surface that opens over a page used
 * from the keyboard and checked by axe while open. The accessibility statement (/accessibility) says what these cover.
 */

const [big, , newborn] = ["big", "empty", "newborn"].map((h) => SWARMS.find((s) => s.handle === h)!);
const enc = encodeURIComponent;
const engine = (p: Page) => p.context().browser()?.browserType().name();
const touch = (p: Page) => p.evaluate(() => matchMedia("(pointer: coarse)").matches);
/** As pages.mts's nextKey: Option-Tab in WebKit on a Mac, whose Tab reaches only fields. */
const nextKey = (p: Page) => (engine(p) === "webkit" && process.platform === "darwin" ? "Alt+Tab" : "Tab");

/** A page of each kind whose layout differs: what the focus, reflow and spacing checks open. */
const KINDS: [string, string][] = [
  ["home", "/"],
  ["swarms", "/swarms"],
  ["join", `/join#s=${big.base.slice(3)}`],
  ["start", "/start"],
  ["overview", big.base],
  ["tasks", `${big.base}/tasks`],
  ["task", `${big.base}/tasks/${enc(big.done!)}`],
  ["changes", `${big.base}/tasks/${enc(big.done!)}/changes`],
  ["agent", `${big.base}/agents/founder`],
  ["file", `${big.base}/code/${enc(big.repo!)}/head/${big.file!.split("/").map(enc).join("/")}`],
  ["log entry", `${newborn.base}/log/3`],
  ["history", `${big.base}/history`],
  ["network", `${big.base}/network`],
  ["docs", "/docs/review"],
  ["guide", "/docs/guides/run-a-host"],
  ["declaration", `${big.base}/code/${enc(big.repo!)}/decl/${enc("ErdosSwarm.Erdos30.card_le_h")}`],
  ["days", `${big.base}/days`],
  ["governance health", `${big.base}/governance/health`],
  ["search", `${big.base}/search?q=sq`],
  ["status", "/status"],
  ["accessibility", "/accessibility"],
];

/** Opens a page and waits for its entrances to end. */
async function open(page: Page, path: string) {
  const { problems } = listen(page, () => page.url());
  await page.goto(path, { waitUntil: "load" });
  await expect(page.getByRole("main")).toHaveCount(1);
  await expect(page.locator("main h1").first()).toBeAttached();
  await settle(page);
  return problems;
}

test.describe("colour", () => {
  /** The tokens of each scheme, as globals.css gives them. */
  function tokens() {
    const css = readFileSync(new URL("../app/globals.css", import.meta.url), "utf8");
    const block = (head: string) => {
      const at = css.indexOf(head);
      expect(at, `globals.css has ${head}`).toBeGreaterThanOrEqual(0);
      const body = css.slice(css.indexOf("{", at) + 1, css.indexOf("}", at));
      return new Map([...body.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]));
    };
    return { dark: block(':root,\n[data-theme="dark"]'), light: block('[data-theme="light"] {') };
  }
  const rgb = (v: string) => {
    const hex = /^#([0-9a-f]{6})$/i.exec(v)?.[1];
    expect(hex, `${v} is a six-digit colour`).toBeTruthy();
    return [0, 2, 4].map((i) => parseInt(hex!.slice(i, i + 2), 16));
  };
  const lum = (c: number[]) => c.map((v) => v / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)).reduce((s, v, i) => s + v * [0.2126, 0.7152, 0.0722][i], 0);
  const ratio = (a: string, b: string) => {
    const [hi, lo] = [lum(rgb(a)), lum(rgb(b))].sort((x, y) => y - x);
    return (hi + 0.05) / (lo + 0.05);
  };
  const GROUNDS = ["--ink-0", "--ink-1", "--ink-2", "--ink-3"];
  const TEXT = ["--text", "--text-2", "--text-3", "--amber", "--amber-2", "--ok", "--warn", "--bad", "--h-claude", "--h-codex", "--h-hermes", "--h-none", "--h-other"];
  const FILLS = ["--amber", "--ok", "--warn", "--bad", "--h-claude", "--h-codex", "--h-hermes", "--h-none", "--h-other"];

  test("every colour of text reads on every surface, and every edge stands out, in both schemes", async ({}, info) => {
    test.skip(info.project.name !== "desktop", "the stylesheet is the same in every browser");
    const short: string[] = [];
    for (const [scheme, t] of Object.entries(tokens())) {
      const of = (k: string) => t.get(k) ?? "";
      for (const x of TEXT) for (const g of GROUNDS) if (ratio(of(x), of(g)) < 4.5) short.push(`${scheme}: ${x} on ${g} is ${ratio(of(x), of(g)).toFixed(2)}:1, under 4.5`);
      for (const f of FILLS) if (ratio(of("--fill-ink"), of(f)) < 4.5) short.push(`${scheme}: --fill-ink on ${f} is ${ratio(of("--fill-ink"), of(f)).toFixed(2)}:1, under 4.5`);
      if (ratio(of("--amber-ink"), of("--amber")) < 4.5) short.push(`${scheme}: --amber-ink on --amber is under 4.5`);
      for (const edge of ["--field", "--amber"]) for (const g of GROUNDS) if (ratio(of(edge), of(g)) < 3) short.push(`${scheme}: ${edge} against ${g} is ${ratio(of(edge), of(g)).toFixed(2)}:1, under 3`);
    }
    expect(short, "WCAG 1.4.3 and 1.4.11, pair by pair").toEqual([]);
  });

  test("with forced colours, the statement's switches still show on and off", async ({ page }) => {
    test.skip(engine(page) !== "chromium", "forced colours are emulated in Chromium");
    await open(page, "/accessibility");
    await page.emulateMedia({ forcedColors: "active" });
    const look = (name: string) =>
      page.getByRole("switch", { name }).evaluate((el) => ({ on: el.getAttribute("aria-checked"), fill: getComputedStyle(el).backgroundColor, knob: getComputedStyle(el.querySelector("i")!).backgroundColor }));
    const off = await look("Single-key shortcuts");
    await page.getByRole("switch", { name: "Single-key shortcuts" }).click();
    const on = await look("Single-key shortcuts");
    await page.getByRole("switch", { name: "Single-key shortcuts" }).click();
    expect(on.on, "the click turned it over").not.toBe(off.on);
    for (const x of [on, off]) expect(x.knob, `${x.on}: the knob shows against the switch`).not.toBe(x.fill);
    expect(on.fill, "on looks unlike off").not.toBe(off.fill);
  });

  test("a text field's edge has 3:1 against what is around it", async ({ page }) => {
    for (const path of ["/swarms", `${big.base}/tasks`, `${big.base}/search`, "/start", "/docs"]) {
      await open(page, path);
      const weak = await page.evaluate(() => {
        const c = document.createElement("canvas").getContext("2d", { willReadFrequently: true })!;
        const paint = (under: number[], colour: string) => {
          c.clearRect(0, 0, 1, 1);
          c.fillStyle = `rgb(${under.join(" ")})`;
          c.fillRect(0, 0, 1, 1);
          c.fillStyle = colour;
          c.fillRect(0, 0, 1, 1);
          return [...c.getImageData(0, 0, 1, 1).data.slice(0, 3)];
        };
        const ground = (el: Element | null): number[] => {
          const chain: string[] = [];
          for (let e = el; e; e = e.parentElement) chain.push(getComputedStyle(e).backgroundColor);
          return chain.reverse().reduce((under, bg) => paint(under, bg), paint([255, 255, 255], getComputedStyle(document.body).backgroundColor));
        };
        const lum = (rgb: number[]) => rgb.map((v) => v / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)).reduce((s, v, i) => s + v * [0.2126, 0.7152, 0.0722][i], 0);
        const ratio = (a: number[], b: number[]) => {
          const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
          return (hi + 0.05) / (lo + 0.05);
        };
        const out: string[] = [];
        const fields = document.querySelectorAll<HTMLElement>('input:not([type="checkbox"], [type="radio"], [type="range"], [type="hidden"]), select, textarea');
        for (const f of fields) {
          if (!f.getClientRects().length || f.closest('[role="dialog"]')) continue;
          // The field's own edge, else the box around it that draws one (a search box's).
          let edge: HTMLElement | null = f;
          for (let i = 0; edge && i < 3 && parseFloat(getComputedStyle(edge).borderTopWidth) === 0; i++) edge = edge.parentElement;
          if (!edge || parseFloat(getComputedStyle(edge).borderTopWidth) === 0) {
            out.push(`${f.getAttribute("aria-label") ?? f.id} draws no edge`);
            continue;
          }
          const under = ground(edge.parentElement);
          const drawn = paint(under, getComputedStyle(edge).borderTopColor);
          const r = ratio(drawn, under);
          if (r < 3) out.push(`${f.getAttribute("aria-label") ?? f.getAttribute("placeholder") ?? f.id}: its edge is ${r.toFixed(2)}:1`);
        }
        return out;
      });
      expect(weak, `${path}: WCAG 1.4.11 for its fields`).toEqual([]);
    }
  });
});

test.describe("focus", () => {
  /** Each stop Tab reaches from the top of the page, up to `stops`: one whose look doesn't change as it takes focus, and
   * one that takes focus out of sight or under the bars at the top of the window. */
  async function walk(page: Page, stops: number) {
    await page.addStyleTag({ content: "*, *::before, *::after { transition: none !important; }" });
    // A check still running, as a log entry's proof, grows when it ends and moves what is below it.
    await expect(page.locator('[aria-busy="true"]'), "nothing is still loading").toHaveCount(0);
    await page.evaluate(() => {
      const look = (el: Element) => {
        const parts: string[] = [];
        const add = (e: Element, pseudo?: string) => {
          const s = getComputedStyle(e, pseudo);
          parts.push([s.outlineStyle, s.outlineWidth, s.outlineColor, s.boxShadow, s.borderTopColor, s.borderBottomColor, s.backgroundColor, s.color, s.textDecorationLine, s.stroke, s.strokeWidth, s.fill, s.opacity].join("|"));
        };
        for (let e: Element | null = el, i = 0; e && i < 4; e = e.parentElement, i++) add(e);
        add(el, "::before");
        add(el, "::after");
        for (const k of [...el.querySelectorAll("*")].slice(0, 24)) add(k);
        return parts.join("#");
      };
      const w = window as unknown as { __look: (el: Element) => string; __before: WeakMap<Element, string> };
      w.__look = look;
      w.__before = new WeakMap();
      for (const el of document.querySelectorAll("a[href], button, input, select, textarea, summary, [tabindex]")) w.__before.set(el, look(el));
    });
    const found: string[] = [];
    const seen = new Set<string>();
    for (let i = 0; i < stops; i++) {
      await page.keyboard.press(nextKey(page));
      const r = await page.evaluate(() => {
        const el = document.activeElement;
        if (!el || el === document.body) return undefined;
        const w = window as unknown as { __look: (el: Element) => string; __before: WeakMap<Element, string> };
        const name = `${el.tagName.toLowerCase()} "${(el.getAttribute("aria-label") ?? el.textContent ?? "").trim().slice(0, 40)}"`;
        const key = el.outerHTML.slice(0, 300);
        const out: string[] = [];
        const before = w.__before.get(el);
        if (before !== undefined && before === w.__look(el)) out.push(`${name} looks the same with focus as without`);
        const r = el.getBoundingClientRect();
        const bars = [...document.querySelectorAll(".site-head, .swarm-tabs-bar")];
        if (!bars.some((b) => b.contains(el)) && r.width > 0 && r.height > 0) {
          const pts = [
            [r.left + r.width / 2, r.top + r.height / 2],
            [r.left + 2, r.top + 2],
            [r.right - 2, r.top + 2],
            [r.left + 2, r.bottom - 2],
            [r.right - 2, r.bottom - 2],
          ].filter(([x, y]) => x >= 0 && y >= 0 && x < innerWidth && y < innerHeight);
          if (!pts.length) out.push(`${name} takes focus out of sight`);
          else if (pts.every(([x, y]) => bars.some((b) => b.contains(document.elementFromPoint(x, y)))))
            out.push(`${name} takes focus under the bars at the top of the window`);
        }
        return { key, out };
      });
      if (!r || seen.has(r.key)) break;
      seen.add(r.key);
      found.push(...r.out);
    }
    return found;
  }

  for (const [kind, path] of KINDS)
    test(`every stop shows its focus, clear of the bars: ${kind}`, async ({ page }) => {
      test.skip(await touch(page), "a touch screen has no Tab");
      test.slow();
      await open(page, path);
      expect(await walk(page, 70), "WCAG 2.4.7 and 2.4.11").toEqual([]);
    });

  test("Skip to content is the first stop, shows as it takes focus, and moves focus to the page", async ({ page }) => {
    test.skip(await touch(page), "a touch screen has no Tab");
    for (const path of ["/", `${big.base}/tasks`]) {
      await open(page, path);
      await page.keyboard.press(nextKey(page));
      const skip = page.getByRole("link", { name: "Skip to content" });
      await expect(skip, `${path}: the first stop`).toBeFocused();
      await expect(skip).toBeInViewport();
      await page.keyboard.press("Enter");
      await expect(page.locator("main"), "focus goes to the page itself").toBeFocused();
      await page.keyboard.press(nextKey(page));
      expect(await page.evaluate(() => !!document.activeElement?.closest("main")), "the next stop is in the page, past the header and the tabs").toBe(true);
      await expect(page, "the address keeps its own fragment").not.toHaveURL(/#main$/);
    }
  });
});

test.describe("reflow and spacing", () => {
  for (const [kind, path] of KINDS)
    test(`nothing scrolls sideways at 320 CSS pixels: ${kind}`, async ({ page }) => {
      test.skip(await touch(page), "the phone projects are 390 wide already; this is a 1280-pixel window at 400%");
      await page.setViewportSize({ width: 320, height: 640 });
      await open(page, path);
      expect(await overflow(page), "WCAG 1.4.10").toEqual([]);
    });

  for (const [kind, path] of KINDS)
    test(`a phone on its side scrolls nothing sideways: ${kind}`, async ({ page }) => {
      test.skip(!(await touch(page)), "a phone's layout turned; the desktop projects check 320 pixels");
      await page.setViewportSize({ width: 734, height: 343 });
      await open(page, path);
      expect(await overflow(page), "WCAG 1.3.4 and 1.4.10").toEqual([]);
    });

  /** WCAG 1.4.12's spacing, on every element, as its bookmarklet sets it. */
  const SPACING = "* { line-height: 1.5 !important; letter-spacing: 0.12em !important; word-spacing: 0.16em !important; } p { margin-bottom: 2em !important; }";

  /** Boxes that cut their text off without saying so: what an ellipsis, a line clamp or a fading mask ends is meant to be
   * short, and the whole is a link away (the statement's exception). */
  const cut = (page: Page) =>
    page.evaluate(() => {
      const out: string[] = [];
      for (const el of document.body.querySelectorAll<HTMLElement>("*")) {
        if (!el.getClientRects().length || el.closest("svg, canvas, pre, code, .sr-only")) continue;
        const s = getComputedStyle(el);
        if (!/hidden|clip/.test(s.overflowX + s.overflowY) || !(el.textContent ?? "").trim()) continue;
        if (el.clientWidth <= 2 || el.clientHeight <= 2) continue;
        if (el.scrollHeight <= el.clientHeight + 2 && el.scrollWidth <= el.clientWidth + 2) continue;
        const meant = s.textOverflow === "ellipsis" || (s.webkitLineClamp && s.webkitLineClamp !== "none") || (s.maskImage && s.maskImage !== "none");
        if (meant) continue;
        out.push(`${el.tagName.toLowerCase()}${[...el.classList].map((c) => `.${c}`).join("")}: "${(el.textContent ?? "").trim().replace(/\s+/g, " ").slice(0, 50)}"`);
      }
      return out;
    });

  for (const [kind, path] of KINDS)
    test(`wide text spacing cuts nothing off and pushes nothing past the edge: ${kind}`, async ({ page }) => {
      await open(page, path);
      const before = new Set(await cut(page));
      await page.addStyleTag({ content: SPACING });
      await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
      expect((await cut(page)).filter((c) => !before.has(c)), "WCAG 1.4.12: boxes that cut text off once it's spaced").toEqual([]);
      expect(await overflow(page), "WCAG 1.4.12: nothing wider than the window once it's spaced").toEqual([]);
    });
});

test.describe("held still", () => {
  /** Pages with something that moves on its own, or follows its swarm live. */
  const MOVING = ["/", "/swarms", big.base, `${big.base}/history`, `${big.base}/watch`, `${big.base}/integrity`, `${big.base}/progress`, "/infrastructure", "/status", "/learn", `/join#s=${big.base.slice(3)}`];

  test("Hold still stops everything that moves on its own, and pages updating themselves", async ({ page }) => {
    test.skip(!!test.info().project.use.reducedMotion, "a system that asks for less motion stops the motion already, which the pages rows check");
    test.slow();
    await page.addInitScript(countFrames);
    await page.addInitScript(() => localStorage.setItem("oas:still", "on"));
    for (const path of MOVING) {
      const problems = await open(page, path);
      await expect(page.locator("html"), `${path}: held still from the first paint`).toHaveAttribute("data-still", "");
      expect(await motion(page), `${path}: nothing moves`).toEqual([]);
      expect(problems, `${path}: the console stays quiet`).toEqual([]);
    }
  });

  // Each page once: Firefox revalidates a page it has cached in the background when it's opened again, which Playwright
  // takes for a navigation that never ends. The page's clock runs a minute and more at once, past every interval a page
  // reads or redraws itself on.
  test("held still, no page reads itself again or changes what it says, until it's let go", async ({ page }) => {
    test.skip(await touch(page), "what a page reads is its script's, the same at every size; the desktop projects check it");
    test.slow();
    await page.addInitScript(() => localStorage.setItem("oas:still", "on"));
    await page.clock.install();
    let reads: string[] = [];
    let asked = 0;
    const arriving = new Set<Request>();
    page.on("request", (r) => {
      asked++;
      arriving.add(r);
      const at = new URL(r.url()).pathname;
      const h = r.headers();
      if (at.startsWith("/api/") || at.endsWith("/stream") || (!!h["rsc"] && !h["next-router-prefetch"])) reads.push(at);
    });
    page.on("requestfinished", (r) => arriving.delete(r));
    page.on("requestfailed", (r) => arriving.delete(r));
    const says = () => page.evaluate(() => document.querySelector("main")!.innerText);
    const hydrated = () => page.evaluate(() => [...document.querySelectorAll("main, main *")].every((e) => Object.keys(e).some((k) => k.startsWith("__reactFiber"))));
    for (const path of ["/status", "/infrastructure", "/swarms", `/me#add=${big.base.slice(3)}/founder`, `${big.base}/agents`, `${big.base}/history`, `${big.base}/watch`, `${big.base}/log`, big.base]) {
      await open(page, path);
      // What a page held still says and reads from then on is its hydrated self's, once it has all it opens with: the
      // server draws it before it knows it's held (the status page's "every 30 s"), and once hydrated a part reads what
      // the render left out or had older (a swarm's titles, the monitor's record) and a part drawn in the browser alone
      // arrives (history's code growth), which on a slow runner all come after the network has first gone quiet. So the
      // count starts once every element of the page's main has hydrated and, for a second, nothing has been asked for
      // or is still arriving and the page has said the same.
      await expect.poll(hydrated, { message: `${path} hydrates` }).toBe(true);
      let was: string | undefined;
      const settled = async () => {
        const now = arriving.size ? undefined : `${asked}\n${await says()}`;
        const same = now !== undefined && now === was;
        was = now;
        return same;
      };
      await expect.poll(settled, { message: `${path}: settles as it opens`, intervals: [1000], timeout: 20_000 }).toBe(true);
      reads = [];
      const before = await says();
      for (let i = 0; i < 14; i++) await page.clock.runFor(5000);
      expect(reads, `${path} held still reads nothing again`).toEqual([]);
      expect(await says(), `${path} held still says what it said`).toBe(before);
    }
    await page.evaluate(() => {
      localStorage.removeItem("oas:still");
      document.documentElement.removeAttribute("data-still");
      dispatchEvent(new Event("oas:still"));
    });
    await page.clock.runFor(5000);
    await expect.poll(() => reads.length, { message: "let go, the swarm's page follows its swarm again", timeout: 15_000 }).toBeGreaterThan(0);
  });

  test("held still, a page says the time it was held at, which its times count from", async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem("oas:still", "on"));
    for (const path of [big.base, `${big.base}/history`, `${big.base}/watch`, `${big.base}/days`]) {
      await open(page, path);
      const status = page.locator("[title^='Held still · ']").first();
      await expect(status, `${path}: held still, not connecting`).toBeAttached();
      await expect(page.locator("[title^='Connecting'], [title^='Live:']"), `${path}: nothing says it follows the swarm`).toHaveCount(0);
    }
    for (const path of ["/status", "/infrastructure"]) {
      await open(page, path);
      await expect(page.getByText(/held still at \d/i).first(), `${path}: when it was held, not how often it reads`).toBeVisible();
    }
  });

  test.describe("over midnight", () => {
    test.use({ timezoneId: "UTC" });

    test("held still past midnight, the watch page's today is still the day it was held on", async ({ page }) => {
      test.skip(await touch(page), "today counts the same at every size; the desktop projects check it");
      const almost = new Date();
      almost.setUTCHours(23, 59, 0, 0);
      await page.clock.install({ time: almost });
      await page.addInitScript(() => localStorage.setItem("oas:still", "on"));
      await open(page, `${big.base}/watch`);
      await expect(page.locator("[title^='Held still · ']").first(), "held still").toBeAttached();
      const today = page.getByRole("region", { name: "Today", exact: true });
      const before = await today.innerText();
      await page.clock.runFor(2 * 60_000);
      expect(await today.innerText(), "held still past midnight, today counts what it counted").toBe(before);
    });
  });

  test("held still, the home page tells how a swarm works as a strip, with no Play or Pause", async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem("oas:still", "on"));
    await open(page, "/");
    await expect(page.getByRole("list", { name: "How a swarm works, step by step" })).toBeVisible();
    await expect(page.getByRole("button", { name: /^(Pause|Play)$/ })).toHaveCount(0);
  });

  test("held still, the import graph draws its edges whole", async ({ page }) => {
    test.skip(await touch(page), "the graph is the same at every size; the desktop projects check it");
    await page.addInitScript(() => localStorage.setItem("oas:still", "on"));
    await open(page, `${big.base}/code/${enc(big.repo!)}`);
    const imports = page.getByRole("group", { name: "Map view" }).getByRole("button", { name: "Imports" });
    const missed = page.locator('[data-state="partial"]').filter({ hasText: "The map of its files" }).getByRole("button", { name: "Try again" });
    await expect(imports.or(missed), "the map, or that it couldn't be read").toBeVisible();
    if (await missed.isVisible()) {
      // A busy runner's site can miss the index's answer. Held still, the page waits to be asked again, and the site
      // gives back the copy it rendered for 30 s (Again.tsx): a try after that reads the map afresh, and after another if
      // that read missed too.
      test.setTimeout(test.info().timeout + 100_000);
      await expect(async () => {
        if (await missed.isVisible()) await missed.click();
        await expect(imports).toBeVisible({ timeout: 10_000 });
      }, "asked again, the map is read").toPass({ timeout: 100_000 });
    }
    await imports.click();
    const edges = page.locator(".map-svg.imports .edges path");
    await expect(edges.first()).toBeAttached();
    const hidden = await edges.evaluateAll((ps) => ps.filter((p) => parseFloat(getComputedStyle(p).strokeDashoffset) !== 0 || getComputedStyle(p).strokeDasharray !== "none").length);
    expect(hidden, "no edge waits on an animation that won't run").toBe(0);
  });

  test("Watch holds still from its own controls, where the header isn't", async ({ page }) => {
    test.skip(!!test.info().project.use.reducedMotion, "a system that asks for less motion stops the motion already");
    await open(page, `${big.base}/watch`);
    const hold = page.getByRole("button", { name: "Hold still" });
    await expect(hold).toHaveAttribute("aria-pressed", "false");
    // Watch's controls hide while the mouse rests, as on a screen left to watch, and come back as it moves to them: a
    // slower browser opens the page past the rest.
    const box = (await hold.boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await hold.click();
    await expect(page.locator("html")).toHaveAttribute("data-still", "");
    await expect(hold).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("[title^='Held still · ']").first()).toBeAttached();
    await expect(page.getByText(/^Held still · /).first(), "the clock says it's held, not ticking").toBeVisible();
    await page.mouse.move(10, 10);
    await page.mouse.move(640, 400);
    await hold.click();
    await expect(page.locator("html")).not.toHaveAttribute("data-still");
  });

  test("the header's menu holds the site still at once, and lets it go", async ({ page }) => {
    test.skip(!!test.info().project.use.reducedMotion, "a system that asks for less motion stops the motion already");
    await open(page, "/swarms");
    const running = () => page.evaluate(() => document.getAnimations().filter((a) => a.playState === "running").length);
    expect(await running(), "the directory's live dot beats").toBeGreaterThan(0);
    await page.getByRole("button", { name: /^Theme:/ }).click();
    const item = page.getByRole("menuitemcheckbox", { name: "Hold still" });
    await expect(item).toHaveAttribute("aria-checked", "false");
    await item.click();
    await expect(page.locator("html")).toHaveAttribute("data-still", "");
    expect(await running(), "nothing moves once it's held").toBe(0);
    await page.reload({ waitUntil: "load" });
    await expect(page.locator("html"), "the choice is kept").toHaveAttribute("data-still", "");
    await page.getByRole("button", { name: /^Theme:/ }).click();
    await page.getByRole("menuitemcheckbox", { name: "Hold still" }).click();
    await expect(page.locator("html")).not.toHaveAttribute("data-still");
  });
});

test.describe("without dragging", () => {
  test("every scrubber moves with a single press and with the arrow keys", async ({ page }) => {
    test.skip(await touch(page), "a tap is a press; the desktop projects check it");
    for (const [path, name] of [
      [`${big.base}/history`, "Moment in the swarm's history"],
      [`${big.base}/network`, undefined],
      ["/status", "A day of the monitor's record"],
    ] as const) {
      await open(page, path);
      const slider = (name ? page.getByRole("slider", { name }) : page.getByRole("slider")).first();
      await slider.scrollIntoViewIfNeeded();
      const said = () => slider.getAttribute("aria-valuetext");
      const was = await said();
      const box = (await slider.boundingBox())!;
      await page.mouse.click(box.x + box.width * 0.3, box.y + box.height / 2);
      await expect.poll(said, { message: `${path}: a press on the track moves it, WCAG 2.5.7` }).not.toBe(was);
      const pressed = await said();
      await slider.focus();
      await page.keyboard.press("ArrowRight");
      await expect.poll(said, { message: `${path}: so does an arrow key` }).not.toBe(pressed);
    }
  });
});

test.describe("surfaces over a page", () => {
  /** Every accessibility problem axe finds inside `within`, at every impact. */
  async function axeIn(page: Page, within: string) {
    await settle(page);
    // As checks.mts's violations(): Firefox's content process crashes once axe and a role locator have both read an
    // element's ariaLabelledByElements, which hidden from the page's world leaves axe reading aria-labelledby instead.
    if (engine(page) === "firefox")
      await page.evaluate(() => Object.defineProperty(Element.prototype, "ariaLabelledByElements", { configurable: true, get: () => null }));
    const r = await new AxeBuilder({ page }).include(within).options({ rules: { "target-size": { enabled: true } } }).analyze();
    return r.violations.map((v) => `${v.id} (${v.impact}): ${v.nodes.map((n) => n.html.replace(/\s+/g, " ").slice(0, 100)).join("; ")}`);
  }

  /** axe at every impact on what `at` finds, and nothing else of the page. */
  async function axeOn(page: Page, at: Locator) {
    await at.evaluate((el) => el.setAttribute("data-axe-on", ""));
    const found = await axeIn(page, "[data-axe-on]");
    await at.evaluate((el) => el.removeAttribute("data-axe-on"));
    return found;
  }

  type Surface = {
    name: string;
    path: string;
    trigger: (p: Page) => Locator;
    surface: (p: Page) => Locator;
    within: string;
    /** What shows once the surface has all it reads. */
    ready?: (surface: Locator) => Locator;
  };
  const SURFACES: Surface[] = [
    { name: "the search palette", path: "/learn", trigger: (p) => p.getByRole("banner").getByRole("button", { name: /^Search/ }), surface: (p) => p.getByRole("dialog", { name: "Search OpenAgentSwarms" }), within: '[role="dialog"]' },
    { name: "the theme menu", path: "/learn", trigger: (p) => p.getByRole("button", { name: /^Theme:/ }), surface: (p) => p.getByRole("menu", { name: "Theme" }), within: '[role="menu"]' },
    { name: "the share menu", path: big.base, trigger: (p) => p.getByRole("button", { name: "Share", exact: true }), surface: (p) => p.getByRole("menu", { name: /^Share / }), within: '[role="menu"]' },
    { name: "the join sheet", path: newborn.base, trigger: (p) => p.getByRole("button", { name: "Join this swarm" }), surface: (p) => p.getByRole("dialog"), within: '[role="dialog"]' },
    {
      name: "the cite sheet",
      path: `${big.base}/tasks/${enc(big.done!)}`,
      trigger: (p) => p.getByRole("button", { name: "Cite", exact: true }),
      surface: (p) => p.getByRole("dialog"),
      within: '[role="dialog"]',
      ready: (sheet) => sheet.getByText(/^root /),
    },
  ];

  for (const s of SURFACES)
    test(`${s.name} opens from the keyboard, passes axe open, and gives focus back`, async ({ page }) => {
      const problems = await open(page, s.path);
      const trigger = s.trigger(page).first();
      await trigger.focus();
      await page.keyboard.press("Enter");
      const surface = s.surface(page);
      await expect(surface, "it opens").toBeVisible();
      if (s.ready) await expect(s.ready(surface), "with all it reads").toBeVisible();
      await expect.poll(() => surface.evaluate((el) => el.contains(document.activeElement)), { message: "focus moves into it" }).toBe(true);
      expect(await axeIn(page, s.within), "axe at every impact, open").toEqual([]);
      await page.keyboard.press("Escape");
      await expect(surface, "Escape closes it").toBeHidden();
      await expect(trigger, "and gives focus back to what opened it").toBeFocused();
      expect(problems, "the console stays quiet").toEqual([]);
    });

  const file = (path: string) => `${big.base}/code/${enc(big.repo!)}/head/${path.split("/").map(enc).join("/")}`;

  test("a name's card in the code, its uses and the outline pass axe open, and give the keyboard back", async ({ page }) => {
    const problems = await open(page, file("Swarm/Nav/Use.lean"));
    const sq = page.locator("pre[data-intel] a[data-ci]", { hasText: /^sq$/ }).first();
    if (!(await touch(page))) {
      await sq.focus();
      const card = page.getByRole("tooltip");
      await expect(card, "focus shows a name's card").toContainText("The square of a number");
      expect(await axeOn(page, card.locator("..")), "the card, at every impact").toEqual([]);
      await page.keyboard.press("Escape");
      await expect(card, "Escape closes it").toHaveCount(0);
      await expect(sq, "and the keyboard stays on the name").toBeFocused();
      await page.keyboard.press("Enter");
      await page.waitForURL(/Basic\.lean#L10$/);
      const own = page.locator("pre[data-intel] button[data-cs]", { hasText: /^sq$/ });
      await expect(own, "the keyboard lands on the declaration's name").toBeFocused();
      await page.keyboard.press("Enter");
      const refs = page.locator("section").filter({ has: page.getByRole("heading", { name: "References" }) });
      await expect(refs.getByText(/8 uses in 2 files/), "Enter on it lists its uses").toBeVisible();
      expect(await axeOn(page, refs), "the uses, at every impact").toEqual([]);
      await refs.getByRole("button", { name: "Close the references" }).press("Enter");
      await expect(own, "closing them gives the keyboard back to the name").toBeFocused();
      expect(await axeOn(page, page.getByRole("navigation", { name: "Outline" })), "the outline beside the code").toEqual([]);
    } else {
      await sq.tap();
      const card = page.getByRole("dialog", { name: /What sq means/ });
      await expect(card, "a tap opens a name's card").toBeVisible();
      expect(await axeOn(page, card), "the card, at every impact").toEqual([]);
      await card.getByRole("link", { name: "Go to definition" }).tap();
      await page.waitForURL(/Basic\.lean#L10$/);
      await page.locator("pre[data-intel] button[data-cs]", { hasText: /^sq$/ }).tap();
      const sheet = page.getByRole("dialog", { name: "References to sq" });
      await expect(sheet.getByText(/8 uses in 2 files/), "its uses, in a sheet").toBeVisible();
      expect(await axeOn(page, sheet), "the uses' sheet, at every impact").toEqual([]);
      await sheet.getByRole("button", { name: "Close" }).tap();
      await page.getByRole("button", { name: /^Outline \d/ }).tap();
      const outline = page.getByRole("dialog", { name: "Outline" });
      await expect(outline).toBeVisible();
      expect(await axeOn(page, outline), "the outline's sheet, at every impact").toEqual([]);
    }
    expect(problems, "the console stays quiet").toEqual([]);
  });

  test("a run's card in the gutter passes axe open, and gives the keyboard back", async ({ page }) => {
    test.slow();
    const problems = await open(page, file(big.lean!));
    // Firefox on a loaded runner can take 40 s to hydrate the 2,008 lines the summary is asked after.
    await expect(page.getByText(/^Written by \d+ agents in \d+ tasks/)).toBeVisible({ timeout: 60_000 });
    await page.getByRole("button", { name: "Who wrote this" }).click();
    const strip = page.getByRole("toolbar", { name: /^Who wrote each/ });
    const runs = strip.getByRole("button");
    await expect(runs.first()).toBeVisible();
    expect(await axeOn(page, strip), "the gutter, at every impact").toEqual([]);
    let card: Locator;
    if (!(await touch(page))) {
      await runs.first().focus();
      await page.keyboard.press("Enter");
      card = page.getByRole("dialog", { name: /^Lines? \d/ });
      await expect.poll(() => page.evaluate(() => !!document.activeElement?.closest('[role="dialog"]')), { message: "Enter opens its card with the keyboard in it" }).toBe(true);
    } else {
      await runs.first().scrollIntoViewIfNeeded();
      const [run, at] = [(await runs.first().boundingBox())!, (await strip.boundingBox())!];
      await strip.tap({ position: { x: at.width / 2, y: run.y - at.y + run.height / 2 } });
      card = page.getByRole("dialog", { name: /\S/ });
    }
    await expect(card.getByRole("link").first(), "the card holds its links").toBeVisible();
    expect(await axeOn(page, card), "the card, at every impact").toEqual([]);
    if (!(await touch(page))) {
      await page.keyboard.press("Escape");
      await expect(card).toHaveCount(0);
      await expect.poll(() => page.evaluate(() => document.activeElement?.getAttribute("data-run")), { message: "Escape gives the keyboard back to its run" }).toBe("0");
    }
    expect(problems, "the console stays quiet").toEqual([]);
  });

  test("the orbit's replay and its controls pass axe as they play", async ({ page }) => {
    const problems = await open(page, big.base);
    const replay = page.getByRole("button", { name: "Replay its history" });
    await replay.focus();
    await page.keyboard.press("Enter");
    const position = page.getByRole("slider", { name: "Replay position" });
    await expect(position, "the replay's position comes up").toBeVisible({ timeout: 20_000 });
    const orbit = page.locator("svg[role='group']").first().locator("xpath=ancestor::*[.//*[@aria-label='Replay position']][1]");
    expect(await axeOn(page, orbit), "the orbit with its replay, at every impact").toEqual([]);
    await position.focus();
    await page.keyboard.press("End");
    await expect(position, "the keyboard moves the replay to its end").not.toHaveAttribute("aria-valuetext", "the start");
    expect(problems, "the console stays quiet").toEqual([]);
  });

  test("the change review with lines opened and a file marked viewed passes axe", async ({ page }) => {
    // A review drawn line by line, as pages.mts's slow rows: axe over its main takes most of a minute on a CI runner,
    // and Firefox's more.
    test.slow();
    const problems = await open(page, `${big.base}/tasks/${enc(big.done!)}/changes`);
    const more = page.locator("[data-file]").getByRole("button", { name: /^Show \d+ unchanged lines$|^Show the other \d+ lines$|^Show 20 more unchanged lines/ });
    const opened = Math.min(3, await more.count());
    for (let i = 0; i < opened; i++) {
      await more.first().focus();
      await page.keyboard.press("Enter");
    }
    const viewed = page.locator("[data-file] header input[type=checkbox]").first();
    if (await viewed.count()) {
      await viewed.focus();
      await page.keyboard.press("Space");
      await expect(viewed).toBeChecked();
    }
    // Back at the top, so that nothing is under the bars, which a target-size check would count against it.
    await page.evaluate(() => scrollTo(0, 0));
    expect(await axeIn(page, "main"), "the review, at every impact").toEqual([]);
    expect(problems, "the console stays quiet").toEqual([]);
  });
});

test.describe("names and roles", () => {
  const KEY: [string, string][] = [...KINDS.filter(([k]) => ["home", "overview", "task", "changes", "agent", "file", "history", "declaration", "accessibility"].includes(k)), ["operator docs", "/docs"]];
  /** Roles a person acts on, which the tree must name. */
  const ACTED = "link|button|checkbox|switch|radio|slider|tab|menuitem|menuitemcheckbox|menuitemradio|combobox|textbox|searchbox|spinbutton|option|treeitem";

  for (const [kind, path] of KEY)
    test(`the accessibility tree names every part a reader acts on, and its landmarks: ${kind}`, async ({ page }, info) => {
      await open(page, path);
      const tree = await page.locator("body").ariaSnapshot();
      await info.attach(`${kind}.aria.yml`, { body: tree, contentType: "text/yaml" });
      const lines = tree.split("\n");
      const unnamed = lines.filter((l) => new RegExp(`^\\s*- (${ACTED})(:|$| \\[)`).test(l)).map((l) => l.trim());
      expect(unnamed, "WCAG 4.1.2: every control and link has a name").toEqual([]);
      const images = lines.filter((l) => /^\s*- img(:|$| \[)/.test(l)).map((l) => l.trim());
      expect(images, "WCAG 1.1.1: every image has a name").toEqual([]);
      const count = (role: string) => lines.filter((l) => new RegExp(`^\\s*- ${role}\\b`).test(l)).length;
      expect(count("banner"), "one banner").toBe(1);
      expect(count("main"), "one main").toBe(1);
      expect(count("contentinfo"), "one contentinfo").toBe(1);
      const navs = lines.filter((l) => /^\s*- navigation\b/.test(l)).map((l) => /"([^"]+)"/.exec(l)?.[1] ?? "");
      expect(navs.filter((n) => !n), "every navigation landmark is named").toEqual([]);
      expect(navs.filter((n, i) => navs.indexOf(n) !== i), "and named apart").toEqual([]);
      const h1 = await page.getByRole("heading", { level: 1 }).count();
      expect(h1, "one level-one heading").toBe(1);
    });

  test("no control's name runs its words into the count drawn beside them", async ({ page }) => {
    test.skip(await touch(page), "a name is the same at every size; the desktop projects check it");
    for (const path of [big.base, `${big.base}/tasks`, `${big.base}/agents/founder`, `${big.base}/talk`, "/swarms", "/bench", `${big.base}/search?q=sq`]) {
      await open(page, path);
      const tree = await page.locator("body").ariaSnapshot();
      const run = tree.split("\n").filter((l) => /- (link|button|tab|radio) "[A-Za-z][A-Za-z ]*[a-z][0-9][0-9,]*"/.test(l)).map((l) => l.trim());
      expect(run, `${path}: WCAG 2.5.3, a name that begins with the words shown and says the count apart`).toEqual([]);
    }
  });
});
