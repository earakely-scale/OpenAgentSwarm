#!/usr/bin/env node
/**
 * Lab vitals: the pages in PAGES loaded one at a time on a production build against the fake index, in Chromium as a
 * mid-range phone on a slow 4G network (Lighthouse's mobile profile: 412×823 at 1.75×, 150 ms round trips, 1.6 Mbps
 * down and 750 kbps up as DevTools throttles them, and the CPU slowed to a fixed speed), each held to its budgets in
 * scripts/vitals-budgets.json: largest contentful paint, cumulative layout shift, the pixels its content moved after
 * it first painted, total blocking time, and the bytes it transfers until it's quiet. The pages visitors land on are
 * loaded again as a first visit meets them on narrower phones (LATE): their fonts held back until after the first
 * paint, so the text is drawn in the fallback faces first, and their layout shift held to a budget of its own.
 *
 * Every load of a page measures the same, so a budget can be close: one moment, a whole minute as the fake index
 * keeps its own clock, is now for the fake index, the site's server and the browser (as in the visual mode), so every
 * "3 min ago" reads the same in each load; the site's fonts are in the browser's cache as they are after a visitor's
 * first page (a first visit's fonts race its first paint, and the page shifts or not as the race goes); and the CPU is
 * slowed to the same speed on any machine, not by the same factor: a benchmark in the browser says how fast this
 * machine is (`index`, as Lighthouse's BenchmarkIndex does), and the throttle is that over TARGET, so a fast laptop and
 * a CI runner block for about as long on the same page. Chrome leaves moves under 3 px out of CLS, so `moved` counts
 * them: the pixels each of the first two screens' elements moved in the layout after the first paint, up to 3 px an
 * element, so a move CLS sees counts 3 however far it went. A sum of every pixel multiplied how a machine lays out text
 * (its hinting, its fonts for the scripts the site's don't draw) by every element a move carried: the file view's list,
 * when it went down about 130 px once who wrote the file loaded, some twenty elements with it, measured 3,493 px on CI's
 * runners and 3,358 on a laptop. Capped, a move counts the same however far, while a 1 px shift still adds a pixel for
 * every element that wasn't moving. A page over a budget is loaded twice more, and fails if the median of its three
 * loads is over it too.
 *
 *   node scripts/vitals-lab.mjs [--build] [--only name,...] [--runs n] [--prove] [--update] [--regress block|shift|fallback --on name] [--why]
 *
 * `--prove`, once every page is within its budgets, loads the first page again with a deliberate 300 ms task once it
 * has loaded (block), every page with everything moved down 1 px once it has painted (shift), and the first late-fonts
 * page with every fallback face drawn 15% wider (fallback), and fails unless the budgets catch every one, so a budget
 * can't drift loose enough to let any through. `--regress` adds one of them to one page (`--on`, the first by default)
 * in the ordinary check. `--update` loads each page three times and sets its budgets at the median plus a margin
 * (MARGIN), for a change that means to move them; its commit says why. `--why` prints each load's layout shifts with
 * what moved.
 *
 * It builds the site against the fake index when there's no such build (or with --build), as scripts/fuzz.mjs does,
 * whose build it reuses: VITALS_PORT (3300) is the site's port and FAKE_INDEX_PORT (8200) the fake index's.
 */
import { spawn } from "node:child_process";
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { connect } from "node:net";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { parseArgs } from "node:util";
import { chromium } from "playwright-core";
import { HOST, serve } from "../e2e/fake-index.mjs";

const WEB = join(dirname(fileURLToPath(import.meta.url)), "..");
const NEXT = join(WEB, "node_modules", ".bin", "next");
const BUDGETS = join(WEB, "scripts", "vitals-budgets.json");
const PORT = Number(process.env.VITALS_PORT ?? 3300);
const FAKE = Number(process.env.FAKE_INDEX_PORT ?? 8200);
const INDEX = `http://127.0.0.1:${FAKE}`;
const SITE = `http://127.0.0.1:${PORT}`;
const ENV = { OAS_INDEX_URL: INDEX, OAS_HOST_URLS: `${HOST}=${INDEX}/_host`, OAS_GITHUB_API: `${INDEX}/_github`, NEXT_TELEMETRY_DISABLED: "1" };

/** Lighthouse's slow 4G as DevTools applies it: its round trip and throughput, adjusted for throttling per request. */
const NETWORK = { offline: false, latency: 150 * 3.75, downloadThroughput: (1638.4 * 0.9 * 1024) / 8, uploadThroughput: (750 * 0.9 * 1024) / 8 };
/** The benchmark index the CPU is slowed to: a fifth of a 2024 laptop's, about Lighthouse's mobile throttle there. */
const TARGET = 4000;
const PHONE = {
  viewport: { width: 412, height: 823 },
  deviceScaleFactor: 1.75,
  isMobile: true,
  hasTouch: true,
  userAgent: "Mozilla/5.0 (Linux; Android 11; moto g power (2022)) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Mobile Safari/537.36",
  locale: "en-US",
  timezoneId: "UTC",
  // The worker would precache the offline shell after the first load, bytes a visitor's first visit spends but that
  // say nothing about the page.
  serviceWorkers: "block",
};
/** How long the page must be quiet (no request in flight) after it loads before its numbers are read, and the most a
 * page may take in all. */
const QUIET_MS = 1500;
const MAX_MS = 30_000;
/** The farthest an element's move counts toward `moved`: the 3 px from which Chrome counts it in CLS. */
const MOVE_CAP = 3;
/** The pages loaded again as a first visit on a narrower phone meets them, with their fonts held back `delay` ms past
 * the request: a swarm's head in both its forms, code, and the landing page. A late load is held to its layout shift
 * alone, since what it downloads and how soon it paints are the fonts' and the ordinary load measures the rest. */
const LATE = { pages: ["overview", "file", "home"], phones: [{ width: 360, height: 800 }, { width: 390, height: 844 }], delay: 1500 };
/** Each budget over the median of three loads, the larger of a ratio and a floor: room for a CI runner's
 * differences from the machine the budgets were set on, and no more. TBT's room stays well under the 250 ms a 300 ms
 * task adds. `moved`'s room is a few pixels, for a stray pixel of rounding on another machine or a mover more or
 * fewer, and fewer than the elements a 1 px shift of a page moves (19 on the sparsest). */
const MARGIN = { lcp: [1.15, 250], cls: [1.05, 0.0005], moved: [1, 8], tbt: [1.25, 60], kb: [1.08, 8] };
const budgetOf = (m, keys = Object.keys(MARGIN)) =>
  Object.fromEntries(
    keys.map((k) => {
      const [ratio, floor] = MARGIN[k];
      const b = Math.max(m[k] * ratio, m[k] + floor);
      return [k, k === "cls" ? Math.ceil(b * 1e4) / 1e4 : Math.ceil(b)];
    }),
  );

const { values: opt } = parseArgs({
  options: {
    build: { type: "boolean" },
    only: { type: "string", default: "" },
    runs: { type: "string", default: "1" },
    update: { type: "boolean" },
    prove: { type: "boolean" },
    regress: { type: "string" },
    on: { type: "string" },
    why: { type: "boolean" },
  },
});

/** Each page by name, from what the fake index serves on big, then LATE's pages at each of its phones' widths. */
async function pages() {
  const big = await (await fetch(`${INDEX}/v1/lookup?host=${HOST}&handle=big`)).json();
  const base = `/s/${HOST}/big`;
  const repo = encodeURIComponent(big.repositories[0].name);
  const writer = big.task_list.find((t) => t.status === "accepted" && t.worker && /^[a-z]/.test(t.worker))?.worker ?? "founder";
  const list = [
    ["home", "/"],
    ["overview", base],
    ["file", `${base}/code/${repo}/head/Swarm/Nav/Use.lean`],
    ["search", `${base}/search?q=central_binom_bounds`],
    ["milestones", `${base}/milestones`],
    ["milestone", `${base}/milestones/fastest-claim-to-accept`],
    ["agent-card", `${base}/agents/${encodeURIComponent(writer)}/card`],
    ["infrastructure", "/infrastructure"],
    ["host", `/infrastructure/${HOST}`],
    ["docs", "/docs"],
    ["docs-command", "/docs/host"],
    ["guides", "/docs/guides"],
    ["guide", "/docs/guides/join-with-your-agent"],
    ["join", "/join"],
    ["status", "/status"],
  ];
  const late = LATE.pages.flatMap((name) => LATE.phones.map((phone) => [`${name}@${phone.width} late`, list.find(([n]) => n === name)[1], phone]));
  return [...list, ...late];
}

const children = new Set();
const stop = () => children.forEach((c) => c.kill("SIGTERM"));
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => (stop(), process.exit(130)));

function run(cmd, argv, env) {
  return new Promise((resolve) => {
    const c = spawn(cmd, argv, { cwd: WEB, env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "pipe"] });
    children.add(c);
    let log = "";
    c.stdout.on("data", (b) => (log += b));
    c.stderr.on("data", (b) => (log += b));
    c.on("exit", (code) => (children.delete(c), resolve({ code, log })));
  });
}

const vacant = (port) =>
  new Promise((resolve, reject) => {
    const c = connect(port, "127.0.0.1");
    c.once("connect", () => (c.destroy(), reject(new Error(`something already listens on 127.0.0.1:${port}; stop it, or set VITALS_PORT`))));
    c.once("error", () => resolve());
  });

/** What the page reports of itself, gathered from its first moment (paints, layout shifts, long tasks, where its
 * content first was), and read once it's quiet with `__lab()`. */
function observe() {
  const lab = { lcp: 0, fcp: 0, shifts: [], tasks: [] };
  // Where the first two screens' content is laid out as it first paints, to count every pixel it moves after: its
  // place in the layout, not on the screen, since what a transform or an animation moves isn't a layout shift.
  const at = (el) => {
    let [x, y] = [0, 0];
    for (let e = el; e; e = e.offsetParent) [x, y] = [x + e.offsetLeft, y + e.offsetTop];
    return [x, y];
  };
  const placed = [];
  const place = () => {
    for (const el of document.body.querySelectorAll("h1, h2, h3, h4, p, li, a, button, img, pre, td, label, input, time")) {
      const r = el.getBoundingClientRect();
      if (el instanceof HTMLElement && r.width && r.height && r.top < 2 * innerHeight && r.bottom > 0) placed.push([el, ...at(el)]);
    }
  };
  window.__lab = (cap) => {
    const moved = placed.filter(([el]) => el.isConnected).reduce((n, [el, x, y]) => {
      const [x1, y1] = at(el);
      return n + Math.min(cap, Math.abs(x1 - x) + Math.abs(y1 - y));
    }, 0);
    // A fallback face whose every local font this machine lacks, which a late load would measure in another face.
    const missing = [...document.fonts].filter((f) => / Fallback"?$/.test(f.family) && f.status === "error").map((f) => `${f.family.replaceAll('"', "")} ${f.weight}`);
    return { ...lab, moved, placed: placed.length, missing };
  };
  new PerformanceObserver((l) => l.getEntries().forEach((e) => (lab.lcp = e.renderTime || e.loadTime || e.startTime))).observe({ type: "largest-contentful-paint", buffered: true });
  new PerformanceObserver((l) =>
    l.getEntries().forEach((e) => {
      if (e.name !== "first-contentful-paint") return;
      lab.fcp = e.startTime;
      place();
    }),
  ).observe({ type: "paint", buffered: true });
  const label = (n) => (n instanceof Element ? `${n.localName}${n.id ? `#${n.id}` : ""}${n.classList[0] ? `.${n.classList[0]}` : ""}` : (n?.nodeName ?? "?"));
  const source = (x) => `${label(x.node)} ${Math.round(x.previousRect.y)}→${Math.round(x.currentRect.y)} h${Math.round(x.previousRect.height)}→${Math.round(x.currentRect.height)}`;
  // Every shift, those Chrome marks as just after input too: the lab sends none, and Chrome marks a shift so when the
  // layout viewport has just changed size, as when text drawn too wide in a fallback widens the page and its font
  // narrows it again, a jump a visitor sees all the same.
  new PerformanceObserver((l) => l.getEntries().forEach((e) => lab.shifts.push([e.startTime, e.value, e.sources.map(source).join("; ")]))).observe({ type: "layout-shift", buffered: true });
  new PerformanceObserver((l) => l.getEntries().forEach((e) => lab.tasks.push([e.startTime, e.duration]))).observe({ type: "longtask", buffered: true });
}

/** The deliberate regressions --regress adds: a 300 ms task once the page has loaded, the page moved down 1 px once it
 * has painted, or every fallback face drawn 15% wider than the font it stands in for. */
const REGRESSIONS = {
  block: {
    init: () =>
      addEventListener("load", () => {
        const end = performance.now() + 300;
        while (performance.now() < end);
      }),
  },
  shift: {
    init: () => addEventListener("load", () => setTimeout(() => document.body.style.setProperty("padding-top", "1px"), 200)),
  },
  fallback: {
    async route(context) {
      let widened = 0;
      await context.route("**/*.css", async (route) => {
        const response = await route.fetch();
        const body = (await response.text()).replace(/@font-face\s*\{[^}]*Fallback[^}]*\}/g, (face) =>
          face.replace(/size-adjust:\s*([\d.]+)%/, (_, v) => (widened++, `size-adjust:${(Number(v) * 1.15).toFixed(2)}%`)),
        );
        await route.fulfill({ response, body });
      });
      return () => widened > 0 || "no stylesheet had a fallback face to widen";
    },
  },
};
/** The budgets that must catch each, so another number a load happens to go over doesn't stand in for them. */
const CATCHES = { block: ["tbt"], shift: ["cls", "moved"], fallback: ["cls"] };

/** CLS as the web-vitals library counts it: the largest session window of shifts, each under a second apart and five
 * seconds long at most. */
function cls(shifts) {
  let best = 0;
  let sum = 0;
  let first = 0;
  let last = 0;
  for (const [t, v] of shifts) {
    if (sum && (t - last >= 1000 || t - first >= 5000)) sum = 0;
    if (!sum) first = t;
    sum += v;
    last = t;
    best = Math.max(best, sum);
  }
  return best;
}

/** TBT as Lighthouse counts it: each long task's time past 50 ms, after the first contentful paint. */
const tbt = (tasks, fcp) => tasks.reduce((n, [start, d]) => n + Math.max(0, start + d - Math.max(start, fcp) - 50), 0);

/** How fast this machine runs the browser's JavaScript, unthrottled: string building and array copying for half a
 * second each, in iterations a second, the median of three runs, as Lighthouse's BenchmarkIndex. */
async function benchmark(browser) {
  const page = await browser.newPage();
  const runs = [];
  for (let i = 0; i < 3; i++)
    runs.push(
      await page.evaluate(() => {
        const rate = (work) => {
          const start = performance.now();
          let n = 0;
          while (performance.now() - start < 500) {
            work();
            n++;
          }
          return n / ((performance.now() - start) / 1000);
        };
        const strings = rate(() => {
          let s = "";
          for (let j = 0; j < 10000; j++) s += "a";
          return s.length;
        });
        const arrays = rate(() => {
          const a = new Array(100000).fill(1);
          return a.slice().length;
        });
        return (strings / 10 + arrays) / 2;
      }),
    );
  await page.close();
  return runs.sort((a, b) => a - b)[1];
}

/** The site's font files, as the build serves them. */
const fontsOf = () =>
  readdirSync(join(WEB, ".next", "static", "media"))
    .filter((f) => f.endsWith(".woff2"))
    .map((f) => `/_next/static/media/${f}`);

/** One load of a page as the phone, or with `late` as a first visit on that narrower phone, its fonts held back: its
 * numbers once it has been quiet for QUIET_MS after it loaded. */
async function load(browser, path, rate, regress, fonts, now, late) {
  const context = await browser.newContext(late ? { ...PHONE, viewport: late } : PHONE);
  await context.clock.setFixedTime(now);
  await context.addInitScript(observe);
  if (REGRESSIONS[regress]?.init) await context.addInitScript(REGRESSIONS[regress].init);
  const applied = REGRESSIONS[regress]?.route ? await REGRESSIONS[regress].route(context) : undefined;
  if (late)
    await context.route("**/*.woff2", async (route) => {
      await new Promise((r) => setTimeout(r, LATE.delay));
      await route.continue();
    });
  const page = await context.newPage();
  // The site's fonts, which a visitor's browser keeps from the first page it opened, before the page is opened as the
  // phone: a first visit's fonts race its first paint, and the layout the page draws in them would shift or not as
  // the race goes. A late load is that first visit, so its fonts come only once the page has painted without them.
  await page.goto(`${SITE}/robots.txt`);
  if (!late) await page.evaluate((urls) => Promise.all(urls.map((u) => fetch(u).then((r) => r.arrayBuffer()))), fonts);
  const cdp = await context.newCDPSession(page);
  await cdp.send("Network.enable");
  await cdp.send("Network.emulateNetworkConditions", NETWORK);
  await cdp.send("Emulation.setCPUThrottlingRate", { rate });
  let bytes = 0;
  const inFlight = new Set();
  let lastChange = Date.now();
  // A swarm's page keeps a stream of its events open as long as it's open: that's not a load still going on.
  const stream = /^\/v1\/swarms\/[^/]+\/stream$/;
  cdp.on("Network.requestWillBeSent", (e) => {
    if (stream.test(new URL(e.request.url).pathname)) return;
    inFlight.add(e.requestId);
    lastChange = Date.now();
  });
  cdp.on("Network.loadingFinished", (e) => ((bytes += e.encodedDataLength), inFlight.delete(e.requestId), (lastChange = Date.now())));
  cdp.on("Network.loadingFailed", (e) => (inFlight.delete(e.requestId), (lastChange = Date.now())));
  const start = Date.now();
  const res = await page.goto(SITE + path, { waitUntil: "load", timeout: MAX_MS });
  if (!res?.ok()) throw new Error(`${path} answered ${res?.status()}`);
  while (Date.now() - start < MAX_MS && (inFlight.size > 0 || Date.now() - lastChange < QUIET_MS)) await new Promise((r) => setTimeout(r, 100));
  const lab = await page.evaluate((cap) => window.__lab(cap), MOVE_CAP);
  await context.close();
  const unapplied = applied?.();
  if (typeof unapplied === "string") throw new Error(`the deliberate ${regress} didn't apply to ${path}: ${unapplied}`);
  if (late && lab.missing.length)
    throw new Error(`this machine has none of the local fonts ${lab.missing.join(", ")} names (app/fallbacks.css), so a late load would measure another face: install Arial and Menlo, or fonts-liberation and fonts-dejavu-core`);
  if (opt.why) {
    for (const [t, v, what] of lab.shifts) console.log(`  ${path} shift at ${Math.round(t)} ms (fcp ${Math.round(lab.fcp)}): ${v.toFixed(4)} ${what}`);
    console.log(`  ${path}: ${Math.round(lab.moved)} px moved, of ${lab.placed} elements placed at its first paint`);
  }
  return { lcp: Math.round(lab.lcp), cls: Number(cls(lab.shifts).toFixed(4)), moved: Math.round(lab.moved), tbt: Math.round(tbt(lab.tasks, lab.fcp)), kb: Math.round(bytes / 1000) };
}

const median = (xs) => [...xs].sort((a, b) => a - b)[Math.floor(xs.length / 2)];
const METRICS = ["lcp", "cls", "moved", "tbt", "kb"];
/** What a late load is held to: the layout shift its fonts' arrival brings, beside what the page shifts anyway. */
const LATE_METRICS = ["cls"];
const medians = (loads) => Object.fromEntries(METRICS.map((k) => [k, median(loads.map((l) => l[k]))]));
const over = (m, b) => METRICS.filter((k) => b?.[k] !== undefined && m[k] > b[k]);
const UNIT = { lcp: " ms", cls: "", moved: " px", tbt: " ms", kb: " kB" };

async function main() {
  const fake = await serve(FAKE);
  const manifest = join(WEB, ".next", "routes-manifest.json");
  const built = existsSync(manifest) && readFileSync(manifest, "utf8").includes(INDEX) && existsSync(join(WEB, ".next", "BUILD_ID"));
  if (opt.build || !built) {
    console.log(`vitals-lab: building the site against the fake index at ${INDEX}`);
    const b = await run(NEXT, ["build"], ENV);
    if (b.code !== 0) throw new Error(`the build failed:\n${b.log.slice(-4000)}`);
  }
  await new Promise((r) => (fake.server.close(r), fake.server.closeAllConnections()));
  // One moment is now for the fake index, the site's server and the browser, as in the visual mode: every "3 min ago"
  // is the same in each load, so no line wraps in one load and not the next. It is a whole minute, since the fake index
  // starts its swarms' clocks at the minute, so a change made "now" reads "0s ago" in every run rather than as many
  // seconds as the run started past the minute. Timers run in real time. It is past the revalidation of every page the
  // build rendered, so the first visit to each renders it again at this moment.
  const now = new Date(Math.ceil(Math.max(Date.now(), statSync(join(WEB, ".next", "BUILD_ID")).mtimeMs + 60_000) / 60_000) * 60_000);
  const stoppedIndex = await serve(FAKE, undefined, now, { stopped: true });
  await vacant(PORT);
  const stopped = { TZ: "UTC", OAS_FIXED_NOW: now.toISOString(), NODE_OPTIONS: [process.env.NODE_OPTIONS, `--import=${pathToFileURL(join(WEB, "e2e", "fixed-clock.mjs")).href}`].filter(Boolean).join(" ") };
  const server = spawn(NEXT, ["start", "-p", String(PORT), "-H", "127.0.0.1"], { cwd: WEB, env: { ...process.env, ...ENV, ...stopped }, stdio: "ignore" });
  children.add(server);
  for (let i = 0; ; i++) {
    if (i > 240) throw new Error("the site didn't start");
    if (await fetch(`${SITE}/robots.txt`).then((r) => r.ok, () => false)) break;
    await new Promise((r) => setTimeout(r, 250));
  }

  const all = await pages();
  const only = new Set(opt.only.split(",").filter(Boolean));
  const list = only.size ? all.filter(([n]) => only.has(n)) : all;
  // Each page rendered and cached before it's measured, as a visitor after the first finds it: a page the build
  // rendered is older than its revalidation, so its first answer starts a render from the fake index of now.
  const warm = () => Promise.all(list.map(([, path]) => fetch(SITE + path.split("#")[0]).then((r) => r.arrayBuffer())));
  await warm();
  await new Promise((r) => setTimeout(r, 3000));
  await warm();

  const fonts = fontsOf();
  // Text laid out unhinted, as on the Android phone it plays and on a Mac: the headless shell hints glyphs fully on
  // Linux, which snaps their advances to whole pixels, so a CI runner drew Liberation Sans's bold 3% narrower than a
  // Mac draws Arial's and Inter's 3% wider, and a row of buttons that wraps in the fonts fit on one line before them.
  const browser = await chromium.launch({ args: ["--font-render-hinting=none"] });
  const index = await benchmark(browser);
  const rate = Math.max(1, Math.min(30, index / TARGET));
  console.log(`vitals-lab: this machine's benchmark index is ${Math.round(index)}, so the CPU is slowed ${rate.toFixed(2)}× to ${TARGET}`);
  const budgets = existsSync(BUDGETS) ? JSON.parse(readFileSync(BUDGETS, "utf8")) : { pages: {} };
  const failed = [];

  /** A page's numbers: `runs` loads, and two more when their median is over a budget. */
  const measure = async (name, path, regress, late) => {
    const loads = [];
    for (let i = 0; i < Number(opt.runs); i++) loads.push(await load(browser, path, rate, regress, fonts, now, late));
    if (over(medians(loads), budgets.pages[name]).length) while (loads.length < 3) loads.push(await load(browser, path, rate, regress, fonts, now, late));
    return { m: medians(loads), loads };
  };

  {
    const t = Date.now();
    const rows = [];
    for (const [name, path, late] of list) {
      const regress = opt.regress && (opt.on ?? list[0][0]) === name ? opt.regress : undefined;
      if (opt.update) {
        const loads = [];
        for (let i = 0; i < 3; i++) loads.push(await load(browser, path, rate, undefined, fonts, now, late));
        const m = medians(loads);
        budgets.pages[name] = budgetOf(m, late ? LATE_METRICS : undefined);
        rows.push({ name, m, loads, b: budgets.pages[name] });
        continue;
      }
      const { m, loads } = await measure(name, path, regress, late);
      const b = budgets.pages[name];
      const bad = b ? over(m, b) : ["budget"];
      if (bad.length) failed.push(`${name} is over budget (${bad.map((k) => (k === "budget" ? "it has none" : `${k} ${m[k]}${UNIT[k]} > ${b[k]}`)).join(", ")})`);
      rows.push({ name, m, loads, b, bad, regress });
    }
    console.log(`${"page".padEnd(20)}${["LCP ms", "CLS", "moved px", "TBT ms", "kB"].map((h) => h.padStart(14)).join("")}  loads`);
    for (const r of rows) {
      const cell = (k) => `${r.m[k]}/${r.b?.[k] ?? "-"}`.padStart(14);
      const each = r.loads.length > 1 ? `  ${r.loads.map((l) => METRICS.map((k) => l[k]).join(" ")).join(" | ")}` : "";
      console.log(`${r.name.padEnd(20)}${METRICS.map(cell).join("")}  ${r.loads.length}${r.regress ? `  (with a deliberate ${r.regress})` : ""}${r.bad?.length ? "  OVER" : ""}${each}`);
    }
    console.log(`(each cell: the median of the page's loads / its budget, a late load held to its CLS alone; ${((Date.now() - t) / 1000).toFixed(0)} s)`);
    if (opt.update) {
      budgets.profile = {
        network: "slow 4G (Lighthouse mobile, DevTools throttling)",
        phone: "412x823 at 1.75x",
        cpu: `benchmark index ${TARGET}`,
        late: `fonts ${LATE.delay} ms late, at ${LATE.phones.map((p) => `${p.width}x${p.height}`).join(" and ")}`,
      };
      writeFileSync(BUDGETS, JSON.stringify(budgets, null, 2) + "\n");
      console.log(`vitals-lab: wrote ${rows.length} pages' budgets, the median of three loads plus a margin, to scripts/vitals-budgets.json`);
    }
  }
  if (opt.prove && !opt.update && !failed.length) {
    // The block and the shift on the first page, the shift again on each page that moves after its first paint, whose
    // budget's room past its margin is pixels the shift must still not fit in, and the wider fallbacks on the first late
    // page. One load each: a deliberate regression is far over (the block, the fallbacks) or over by as many pixels as
    // the elements it moves (the shift), which every load measures alike.
    const ordinary = list.filter(([, , late]) => !late);
    const moving = ordinary.slice(1).filter(([n]) => budgets.pages[n]?.moved > MARGIN.moved[1]);
    const firstLate = list.find(([, , late]) => late);
    const trials = [
      ...ordinary.slice(0, 1).flatMap(([name, path]) => [[name, path, undefined, "block"], [name, path, undefined, "shift"]]),
      ...moving.map(([name, path]) => [name, path, undefined, "shift"]),
      ...(firstLate ? [[...firstLate, "fallback"]] : []),
    ];
    for (const [name, path, late, regress] of trials) {
      const m = await load(browser, path, rate, regress, fonts, now, late);
      const caught = over(m, budgets.pages[name]).filter((k) => CATCHES[regress].includes(k));
      console.log(`${name} with a deliberate ${regress}: ${caught.length ? `caught (${caught.map((k) => `${k} ${m[k]}${UNIT[k]} > ${budgets.pages[name][k]}`).join(", ")})` : "NOT caught"}`);
      if (!caught.length) failed.push(`${name}'s deliberate ${regress} wasn't caught`);
    }
  }
  await browser.close();
  server.kill("SIGTERM");
  stoppedIndex.server.close();
  stoppedIndex.server.closeAllConnections();
  if (failed.length) {
    console.error(`vitals-lab: ${failed.join("; ")}`);
    console.error("Find what grew (a long task in a client component, content that moves once it has painted, a heavy import); if it's meant, run node scripts/vitals-lab.mjs --update and say why in the commit.");
    process.exit(1);
  }
  console.log(`vitals-lab: ${list.length} pages within their budgets${opt.prove ? ", and every deliberate regression caught" : ""}`);
}

main().catch((e) => {
  console.error(e);
  stop();
  process.exit(1);
});
