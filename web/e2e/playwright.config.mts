import { defineConfig, devices } from "@playwright/test";

/** Run through e2e/run.mjs, which starts the fake index and a production server for each mode, then runs this with the
 * mode's projects. */
const mode = process.env.E2E_MODE ?? "current";

export default defineConfig({
  testDir: ".",
  outputDir: `../test-results/${mode}`,
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: 0,
  workers: process.env.CI ? 4 : 6,
  timeout: 60_000,
  expect: { timeout: 10_000 },
  reporter: [[process.env.CI ? "github" : "line"], ["html", { open: "never", outputFolder: `../playwright-report/${mode}` }], ["./durations.mjs"], ["./outcomes.mjs"]],
  use: {
    baseURL: `http://127.0.0.1:${process.env.E2E_PORT ?? 3100}`,
    browserName: "chromium",
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    // Each context would install the service worker and its offline shell on its first visit; pwa.spec allows it.
    serviceWorkers: "block",
    // The site follows the system's scheme: the suite reads it dark, as it always has, and the light projects again in
    // light.
    colorScheme: "dark",
  },
  // The phones ask for less motion too, so the suite checks that pages honour it. Safari on an iPhone and Firefox on a
  // desktop are the other engines visitors bring: they open the pages and the app (run.mjs's webkit and firefox modes);
  // what a crawler, a feed reader, the vitals endpoint or the status record is served doesn't depend on the browser, and
  // the one vitals test a browser runs expects a layout shift score, which only Chromium measures.
  projects: [
    { name: "desktop", use: { viewport: { width: 1280, height: 900 } } },
    { name: "phone", use: { viewport: { width: 390, height: 844 }, deviceScaleFactor: 3, isMobile: true, hasTouch: true, reducedMotion: "reduce" } },
    { name: "iphone", testMatch: ["pages.spec.mts", "pwa.spec.mts", "security.spec.mts", "theme.spec.mts", "cite.spec.mts", "instant.spec.mts", "a11y.spec.mts"], use: { ...devices["iPhone 15"], browserName: "webkit", reducedMotion: "reduce" } },
    { name: "firefox", testMatch: ["pages.spec.mts", "pwa.spec.mts", "security.spec.mts", "theme.spec.mts", "cite.spec.mts", "instant.spec.mts", "a11y.spec.mts"], use: { browserName: "firefox", viewport: { width: 1280, height: 900 } } },
    // The light scheme (run.mjs's light mode): every page's checks again, axe's contrast above all, at both sizes.
    { name: "desktop-light", testMatch: ["pages.spec.mts", "a11y.spec.mts"], use: { viewport: { width: 1280, height: 900 }, colorScheme: "light" } },
    {
      name: "phone-light",
      testMatch: ["pages.spec.mts", "a11y.spec.mts"],
      use: { viewport: { width: 390, height: 844 }, deviceScaleFactor: 3, isMobile: true, hasTouch: true, reducedMotion: "reduce", colorScheme: "light" },
    },
    // The other engines in the light scheme (run.mjs's light-engines mode): every page and the accessibility checks.
    { name: "iphone-light", testMatch: ["pages.spec.mts", "a11y.spec.mts"], use: { ...devices["iPhone 15"], browserName: "webkit", reducedMotion: "reduce", colorScheme: "light" } },
    { name: "firefox-light", testMatch: ["pages.spec.mts", "a11y.spec.mts"], use: { browserName: "firefox", viewport: { width: 1280, height: 900 }, colorScheme: "light" } },
  ],
});
