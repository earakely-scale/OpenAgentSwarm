import { defineConfig, devices } from "@playwright/test";

/**
 * The visual spec, run through e2e/run.mjs's visual mode, which serves a build whose clock is fixed (e2e/fixed-clock.mjs)
 * against a fake index pinned to the same moment. Its baselines are per engine and per platform under e2e/visual/; only
 * Linux's, the platform CI runs on, are committed (see web/README.md).
 */
/** How a shot is compared: a project's own `expect` takes the place of the config's whole, so each states it all. */
const shot = { animations: "disabled", caret: "hide", scale: "css", threshold: 0.05 } as const;

export default defineConfig({
  testDir: ".",
  testMatch: "visual.spec.mts",
  outputDir: "../test-results/visual",
  snapshotPathTemplate: "{testDir}/visual/{projectName}/{arg}-{platform}{ext}",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: 0,
  workers: process.env.CI ? 3 : 4,
  timeout: 90_000,
  expect: {
    timeout: 20_000,
    // A run on the same platform draws the same image, so no pixel may differ. The comparator's threshold is a quarter
    // of its default, which would pass a border moved on this site's dark cards, whose lines are close to the ground
    // they're on, and still lets through a rasterizer's last-bit rounding on another CPU.
    toHaveScreenshot: { ...shot, maxDiffPixels: 0 },
  },
  reporter: [[process.env.CI ? "github" : "line"], ["html", { open: "never", outputFolder: "../playwright-report/visual" }]],
  use: {
    baseURL: `http://127.0.0.1:${process.env.E2E_PORT ?? 3100}`,
    timezoneId: "UTC",
    locale: "en-US",
    reducedMotion: "reduce",
    colorScheme: "dark",
    serviceWorkers: "block",
    // A failure's expected, actual and diff say what changed; a trace of each would be most of the report's size.
    trace: "off",
  },
  projects: [
    { name: "desktop", use: { browserName: "chromium", viewport: { width: 1280, height: 900 }, launchOptions: { args: (process.env.E2E_CHROMIUM_ARGS ?? "").split(" ").filter(Boolean) } } },
    { name: "phone", use: { browserName: "chromium", viewport: { width: 390, height: 844 }, deviceScaleFactor: 3, isMobile: true, hasTouch: true } },
    // On Linux, Firefox and WebKit draw the heading font's bold glyphs a little differently from one run to the next
    // (a hundred to some 3,000 pixels of a page, in its letters alone, the most where headings crowd as on the days
    // page), so their pages may differ by 0.3%: far below a line that wraps or a card that moves, tens of thousands of
    // pixels, which is what they're shot for. Chromium is exact.
    { name: "iphone", use: { ...devices["iPhone 15"], browserName: "webkit" }, expect: { timeout: 20_000, toHaveScreenshot: { ...shot, maxDiffPixelRatio: 0.003 } } },
    { name: "firefox", use: { browserName: "firefox", viewport: { width: 1280, height: 900 } }, expect: { timeout: 20_000, toHaveScreenshot: { ...shot, maxDiffPixelRatio: 0.003 } } },
  ],
});
