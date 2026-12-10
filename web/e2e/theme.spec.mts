import { expect, test, type Page } from "@playwright/test";
import { listen } from "./checks.mts";
import { HOST } from "./fake-index.mjs";

const BIG = `/s/${HOST}/big`;
const GROUND = { dark: "rgb(7, 9, 12)", light: "rgb(245, 246, 248)" };

/**
 * Records the scheme <html> carries at the moment the body is first inserted, before anything of the page is drawn: a
 * page that set it any later would flash the other scheme first.
 */
function firstPaint() {
  const w = window as unknown as { __scheme?: string };
  new MutationObserver((_, o) => {
    if (!document.body) return;
    w.__scheme = document.documentElement.dataset.theme ?? "none";
    o.disconnect();
  }).observe(document, { childList: true, subtree: true });
}

/**
 * Records the scheme <html> carries when the page's main landmark is first inserted: on a page Next serves as a shell
 * its client renders (one not found, or one that failed), the body is empty until then, and what the reader first sees
 * is that render.
 */
function firstContent() {
  const w = window as unknown as { __content?: string };
  new MutationObserver((_, o) => {
    if (!document.querySelector("main")) return;
    w.__content = document.documentElement.dataset.theme ?? "none";
    o.disconnect();
  }).observe(document, { childList: true, subtree: true });
}

const atFirstPaint = (p: Page) => p.evaluate(() => (window as unknown as { __scheme?: string }).__scheme);
const scheme = (p: Page) => p.evaluate(() => document.documentElement.dataset.theme);
const ground = (p: Page) => p.evaluate(() => getComputedStyle(document.body).backgroundColor);
/** The scheme the stylesheet draws in, which its tokens for each scheme set. */
const drawn = (p: Page) => p.evaluate(() => getComputedStyle(document.documentElement).colorScheme);
const menuButton = (p: Page) => p.getByRole("banner").getByRole("button", { name: /^Theme:/ });
const atFirstContent = (p: Page) => p.evaluate(() => (window as unknown as { __content?: string }).__content);
/** The scheme the bare canvas is drawn in, before any stylesheet: the browser's Canvas colour, light or dark. */
const canvas = (p: Page) =>
  p.evaluate(() => {
    const probe = document.createElement("div");
    probe.style.background = "Canvas";
    document.documentElement.append(probe);
    const [r, g, b] = getComputedStyle(probe).backgroundColor.match(/\d+/g)!.map(Number);
    probe.remove();
    return r + g + b > 382 ? "light" : "dark";
  });

test.describe("the light and dark schemes", () => {
  test.beforeEach(async ({ page }) => {
    await page.addInitScript(firstPaint);
  });

  test("a page follows the system's scheme from its first paint", async ({ page }) => {
    const { problems } = listen(page, () => page.url());
    for (const [s, path] of [
      ["light", BIG],
      ["dark", "/learn"],
    ] as const) {
      await page.emulateMedia({ colorScheme: s });
      await page.goto(path, { waitUntil: "load" });
      expect(await atFirstPaint(page), `in ${s}, the body is drawn in ${s}`).toBe(s);
      expect(await ground(page)).toBe(GROUND[s]);
      await expect(menuButton(page)).toHaveAttribute("aria-label", "Theme: System");
    }
    // The system changes its mind while the page is open: the page follows at once.
    await page.emulateMedia({ colorScheme: "light" });
    await expect.poll(() => scheme(page)).toBe("light");
    expect(problems, "the console stays quiet").toEqual([]);
  });

  test("the header's menu keeps a choice over the system's, and System gives it back", async ({ page }) => {
    const { problems } = listen(page, () => page.url());
    await page.emulateMedia({ colorScheme: "dark" });
    await page.goto(BIG, { waitUntil: "load" });
    await menuButton(page).click();
    const menu = page.getByRole("menu", { name: "Theme" });
    await expect(menu.getByRole("menuitemradio", { name: "System" })).toHaveAttribute("aria-checked", "true");
    await menu.getByRole("menuitemradio", { name: "Light" }).click();
    await expect(menu).toBeHidden();
    expect(await scheme(page)).toBe("light");
    await expect(menuButton(page)).toHaveAttribute("aria-label", "Theme: Light");
    await expect(menuButton(page)).toBeFocused();
    expect(await page.evaluate(() => localStorage.getItem("oas:theme"))).toBe("light");

    // Kept: the next page, on a dark system, is light from its first paint, as is every page after.
    await page.goto(`${BIG}/tasks`, { waitUntil: "load" });
    expect(await atFirstPaint(page)).toBe("light");
    expect(await ground(page)).toBe(GROUND.light);

    await menuButton(page).click();
    await page.getByRole("menuitemradio", { name: "System" }).click();
    expect(await scheme(page)).toBe("dark");
    expect(await page.evaluate(() => localStorage.getItem("oas:theme"))).toBeNull();
    expect(problems, "the console stays quiet").toEqual([]);
  });

  test("the menu works from the keyboard", async ({ page }) => {
    await page.emulateMedia({ colorScheme: "light" });
    await page.goto("/learn", { waitUntil: "load" });
    await menuButton(page).focus();
    await page.keyboard.press("Enter");
    const system = page.getByRole("menuitemradio", { name: "System" });
    await expect(system, "the menu opens on the kept choice").toBeFocused();
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
    await expect(page.getByRole("menuitemradio", { name: "Dark" })).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(page.getByRole("menuitemcheckbox", { name: "Hold still" }), "past the schemes, the choice to hold still").toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(system, "the arrows wrap").toBeFocused();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("menu")).toBeHidden();
    await expect(menuButton(page), "Escape gives focus back to the button").toBeFocused();
    expect(await scheme(page), "nothing was chosen").toBe("light");
    await page.keyboard.press("ArrowUp");
    await page.keyboard.press("End");
    await page.keyboard.press("ArrowUp");
    await page.keyboard.press("Enter");
    expect(await scheme(page)).toBe("dark");
    // Tab leaves the menu closed and goes on past the button, not to the top of the page.
    await page.keyboard.press("Enter");
    await expect(page.getByRole("menuitemradio", { name: "Dark" })).toBeFocused();
    // Option-Tab in WebKit on a Mac, whose Tab reaches only fields (as pages.mts's nextKey).
    await page.keyboard.press(page.context().browser()?.browserType().name() === "webkit" && process.platform === "darwin" ? "Alt+Tab" : "Tab");
    await expect(page.getByRole("menu")).toBeHidden();
    expect(await page.evaluate(() => !!document.activeElement?.closest("main"))).toBe(true);
  });

  test("a page not found, which Next serves as a shell its client renders, is in the kept scheme or the system's from its first render", async ({ page }) => {
    await page.addInitScript(firstContent);
    const { problems } = listen(page, () => page.url(), /status of 404/);
    const rounds = [
      ["light", null, "light"],
      ["dark", "light", "light"],
      ["light", "dark", "dark"],
    ] as const;
    for (const [visit, [system, kept, shows]] of rounds.entries()) {
      await page.emulateMedia({ colorScheme: system });
      // A page Firefox has seen comes from its cache, which it then revalidates as a navigation of its own that Playwright
      // waits on; that one lands during the next one on a slow runner and is never done. A new address each time.
      await page.goto(`/learn?visit=${visit}`, { waitUntil: "load" });
      await page.evaluate((k) => (k ? localStorage.setItem("oas:theme", k) : localStorage.removeItem("oas:theme")), kept);
      const res = await page.goto(`/s/${HOST}/no-such-swarm`, { waitUntil: "load" });
      expect(res?.status()).toBe(404);
      await expect(page.getByRole("heading", { name: "Not in the directory" })).toBeVisible();
      expect(await atFirstContent(page), `on a ${system} system, kept ${kept ?? "nothing"}, the page is first drawn ${shows}`).toBe(shows);
      expect(await ground(page)).toBe(GROUND[shows]);
      await expect(menuButton(page)).toHaveAttribute("aria-label", `Theme: ${kept === "light" ? "Light" : kept === "dark" ? "Dark" : "System"}`);
    }
    // Following the system there too, once it's what the reader keeps.
    await page.evaluate(() => localStorage.removeItem("oas:theme"));
    await page.reload({ waitUntil: "load" });
    await page.emulateMedia({ colorScheme: "dark" });
    await expect.poll(() => scheme(page)).toBe("dark");
    expect(problems, "the console stays quiet").toEqual([]);
  });

  test("a page not found is in the system's scheme before its client renders, never white", async ({ page }) => {
    // The shell holds no stylesheet until its client renders: with its scripts held back, its bare canvas is what shows.
    await page.route(/\/_next\/static\/chunks\/.*\.js$/, (r) => r.abort());
    for (const s of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: s });
      const res = await page.goto(`/s/${HOST}/no-such-swarm?bare=${s}`, { waitUntil: "load" });
      expect(res?.status()).toBe(404);
      expect(await scheme(page), "nothing has run to set the scheme").toBeUndefined();
      expect(await canvas(page), `in ${s}, the canvas is ${s}`).toBe(s);
    }
  });

  test("a page that isn't an embed takes no ?theme=, so the header's menu still chooses", async ({ page }) => {
    await page.emulateMedia({ colorScheme: "dark" });
    await page.goto("/learn?theme=light", { waitUntil: "load" });
    expect(await atFirstPaint(page)).toBe("dark");
    await menuButton(page).click();
    await page.getByRole("menuitemradio", { name: "Light" }).click();
    expect(await scheme(page)).toBe("light");
    await menuButton(page).click();
    await page.getByRole("menuitemradio", { name: "Dark" }).click();
    expect(await scheme(page)).toBe("dark");
  });

  test("the page the proxy serves for an address it can't read, which runs no script, follows the system's scheme", async ({ page }) => {
    for (const s of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: s });
      const res = await page.goto(`/s/${HOST}/big/tasks/%E0%A4%A`, { waitUntil: "load" });
      expect(res?.status()).toBe(400);
      expect(await ground(page)).toBe(GROUND[s]);
      expect(await drawn(page)).toBe(s);
    }
  });

  test("the embed code fixes the embed's colours when its sheet is told to", async ({ page }) => {
    await page.emulateMedia({ colorScheme: "dark" });
    await page.goto(BIG, { waitUntil: "load" });
    await page.getByRole("button", { name: "Share" }).click();
    await page.getByRole("menuitem", { name: /Badge and embed options/ }).click();
    const sheet = page.getByRole("dialog", { name: /Badge and embed/ });
    const colours = sheet.getByRole("group", { name: "Its colours" });
    await expect(colours.getByRole("radio", { name: "as the reader's system" })).toBeChecked();
    const code = sheet.locator(".cmd pre").last();
    await expect(code).toContainText(`/embed/${HOST}/big" title=`);
    await colours.getByRole("radio", { name: "light" }).check();
    await expect(code).toContainText(`/embed/${HOST}/big?theme=light" title=`);
    const preview = sheet.locator("iframe");
    await expect(preview).toHaveAttribute("src", `/embed/${HOST}/big?theme=light`);
    await expect.poll(() => preview.contentFrame().locator("html").getAttribute("data-theme")).toBe("light");
    await colours.getByRole("radio", { name: "dark" }).check();
    await expect(code).toContainText(`/embed/${HOST}/big?theme=dark" title=`);
  });

  test("an embed takes ?theme=, over the scheme of the page that frames it", async ({ page }) => {
    for (const [system, asked] of [
      ["dark", "light"],
      ["light", "dark"],
    ] as const) {
      await page.emulateMedia({ colorScheme: system });
      await page.goto(`/embed/${HOST}/big?theme=${asked}`, { waitUntil: "load" });
      expect(await atFirstPaint(page)).toBe(asked);
      expect(await drawn(page)).toBe(asked);
    }
    await page.emulateMedia({ colorScheme: "light" });
    await page.goto(`/embed/${HOST}/big`, { waitUntil: "load" });
    expect(await atFirstPaint(page), "without it, the embed follows the scheme it's shown in").toBe("light");
  });
});
