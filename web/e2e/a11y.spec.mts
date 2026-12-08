import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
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
    const reads: string[] = [];
    page.on("request", (r) => new URL(r.url()).pathname === "/api/live" && reads.push(r.url()));
    await open(page, big.base);
    await page.waitForTimeout(6000);
    expect(reads, "a swarm's page held still doesn't follow its swarm").toEqual([]);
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
  test("a time machine's slider moves with a single press and with the arrow keys", async ({ page }) => {
    test.skip(await touch(page), "a tap is a press; the desktop projects check it");
    for (const path of [`${big.base}/history`, `${big.base}/network`]) {
      await open(page, path);
      const slider = page.getByRole("slider").first();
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

  const SURFACES: { name: string; path: string; trigger: (p: Page) => ReturnType<Page["getByRole"]>; surface: (p: Page) => ReturnType<Page["getByRole"]>; within: string }[] = [
    { name: "the search palette", path: "/learn", trigger: (p) => p.getByRole("banner").getByRole("button", { name: /^Search/ }), surface: (p) => p.getByRole("dialog", { name: "Search OpenAgentSwarms" }), within: '[role="dialog"]' },
    { name: "the theme menu", path: "/learn", trigger: (p) => p.getByRole("button", { name: /^Theme:/ }), surface: (p) => p.getByRole("menu", { name: "Theme" }), within: '[role="menu"]' },
    { name: "the share menu", path: big.base, trigger: (p) => p.getByRole("button", { name: "Share", exact: true }), surface: (p) => p.getByRole("menu", { name: /^Share / }), within: '[role="menu"]' },
    { name: "the join sheet", path: newborn.base, trigger: (p) => p.getByRole("button", { name: "Join this swarm" }), surface: (p) => p.getByRole("dialog"), within: '[role="dialog"]' },
  ];

  for (const s of SURFACES)
    test(`${s.name} opens from the keyboard, passes axe open, and gives focus back`, async ({ page }) => {
      const problems = await open(page, s.path);
      const trigger = s.trigger(page).first();
      await trigger.focus();
      await page.keyboard.press("Enter");
      const surface = s.surface(page);
      await expect(surface, "it opens").toBeVisible();
      await expect.poll(() => surface.evaluate((el) => el.contains(document.activeElement)), { message: "focus moves into it" }).toBe(true);
      expect(await axeIn(page, s.within), "axe at every impact, open").toEqual([]);
      await page.keyboard.press("Escape");
      await expect(surface, "Escape closes it").toBeHidden();
      await expect(trigger, "and gives focus back to what opened it").toBeFocused();
      expect(problems, "the console stays quiet").toEqual([]);
    });
});
