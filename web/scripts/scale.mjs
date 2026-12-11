#!/usr/bin/env node
/**
 * The site at ten times erdos: a production build against the fake index's scale swarm, huge (e2e/fake-scale.mjs:
 * 10,000 tasks, 60 agents, three repositories of 10,000 files and 3,000 accepted changes, 20,000 messages, a log of
 * 60,000 entries, 90 days), and every page and API of it measured. For each page: the server's time to answer it the
 * first time (Next renders it then, as it regenerates it every 30 seconds after), the least of two passes on fresh
 * servers with huge's first read timed apart, its HTML and the RSC payload a client navigation reads, and in Chromium at 1280×900, its CPU slowed four times as a mid-range phone's is, the JavaScript
 * it loads, the main thread's long tasks until it's quiet, the JS heap and the DOM's size. Then what a visitor does on it: Cmd-K, the tasks page's filter, Watch for 20
 * seconds, My agents with three of huge's agents, and the verifier over the whole log, timing its run and the longest
 * the page went without a frame. It prints a table, fails on a page past the caps below, and with --save keeps the
 * numbers, which --compare puts beside a later run's.
 *
 *   node scripts/scale.mjs [--skip-build] [--build-dir dir] [--only name,…] [--no-browser] [--cpu 4] [--passes 2]
 *                          [--save file.json] [--compare file.json]
 *
 * It serves the fake index on 8815 (--index) and the site on 3805 (--site), builds into .e2e/scale/site (or measures
 * the build already in --build-dir), keeping its server's log in .e2e/scale/server.log, and needs Chromium from
 * Playwright (npx playwright install chromium).
 */
import { spawn, execFileSync } from "node:child_process";
import { constants, cpSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";
import { chromium } from "playwright-core";
import { HOST, serve } from "../e2e/fake-index.mjs";

const WEB = join(dirname(fileURLToPath(import.meta.url)), "..");
const OUT = join(WEB, ".e2e", "scale");
const NEXT = join(WEB, "node_modules", ".bin", "next");
const arg = (name, fallback) => {
  const i = process.argv.indexOf(`--${name}`);
  return i >= 0 ? process.argv[i + 1] : fallback;
};
const flag = (name) => process.argv.includes(`--${name}`);
const SITE = Number(arg("site", 3805));
const PORT = Number(arg("index", 8815));
const INDEX = `http://127.0.0.1:${PORT}`;
const ORIGIN = `http://localhost:${SITE}`;
const only = arg("only")?.split(",");
const CPU = Number(arg("cpu", 4));
const PASSES = Number(arg("passes", 2));

/** What a page may cost on huge: past these, the run fails. */
export const CAPS = { serverMs: 1000, htmlKB: 1024, rscKB: 1024, apiKB: 2048, longestTaskMs: 400, frameGapMs: 250 };

const children = new Set();
for (const sig of ["SIGINT", "SIGTERM"]) {
  process.on(sig, () => {
    for (const c of children) c.kill("SIGTERM");
    process.exit(130);
  });
}

function run(cmd, argv, env) {
  return new Promise((resolve) => {
    const c = spawn(cmd, argv, { cwd: WEB, env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "pipe"] });
    children.add(c);
    let log = "";
    c.stdout.on("data", (b) => (log += b));
    c.stderr.on("data", (b) => (log += b));
    c.on("exit", (code) => {
      children.delete(c);
      resolve({ code, log });
    });
  });
}

const env = { OAS_INDEX_URL: INDEX, OAS_HOST_URLS: `${HOST}=${INDEX}/_host`, NEXT_TELEMETRY_DISABLED: "1" };

process.env.FAKE_INDEX_NOW ??= new Date().toISOString();
const t0 = Date.now();
const { server: fake, data } = await serve(PORT, "127.0.0.1", new Date(process.env.FAKE_INDEX_NOW), { scale: true });
const huge = data.swarms.find((s) => s.summary.handle === "huge");
console.log(`fake index on ${INDEX} with huge (${huge.detail.task_list.length.toLocaleString()} tasks, ${data.logs.get("huge").size.toLocaleString()} log entries) in ${((Date.now() - t0) / 1000).toFixed(1)}s`);

const dir = arg("build-dir") ? join(WEB, arg("build-dir")) : join(OUT, "site");
if (!arg("build-dir") && (!flag("skip-build") || !existsSync(join(dir, ".next")))) {
  const t = Date.now();
  const { code, log } = await run(NEXT, ["build"], env);
  if (code !== 0) {
    process.stderr.write(log);
    throw new Error("the build failed");
  }
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true });
  cpSync(join(WEB, ".next"), join(dir, ".next"), { recursive: true, filter: (src) => src !== join(WEB, ".next", "cache") });
  for (const f of ["next.config.ts", "package.json"]) cpSync(join(WEB, f), join(dir, f));
  const warned = [...new Set(log.match(/Failed to set Next\.js data cache[^\n]*/g) ?? [])];
  console.log(`built in ${((Date.now() - t) / 1000).toFixed(0)}s${warned.length ? `; the build warned ${warned.length} times that a read was too big to cache` : ""}`);
}

// Each pass serves a fresh copy, so nothing an earlier one rendered or cached answers for it.
const fresh = join(OUT, "run");
let site;
let serverLog = "";
async function startSite() {
  rmSync(fresh, { recursive: true, force: true });
  cpSync(dir, fresh, { recursive: true, mode: constants.COPYFILE_FICLONE });
  site = spawn(NEXT, ["start", fresh, "-p", String(SITE)], { cwd: WEB, env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "pipe"] });
  children.add(site);
  site.stdout.on("data", (b) => (serverLog += b));
  site.stderr.on("data", (b) => (serverLog += b));
  for (let k = 0; ; k++) {
    try {
      await fetch(`${ORIGIN}/robots.txt`);
      return;
    } catch {
      if (k > 240) throw new Error("the site didn't start");
      await new Promise((r) => setTimeout(r, 250));
    }
  }
}
async function stopSite() {
  site.kill("SIGTERM");
  await new Promise((r) => (site.exitCode !== null ? r() : site.once("exit", r)));
  children.delete(site);
}

// What the pages are about: huge's busiest and largest things.
const d = huge.detail;
const enc = encodeURIComponent;
const base = `/s/${HOST}/huge`;
const tasks = d.task_list;
const busiest = [...tasks].sort((a, b) => (b.messages ?? 0) - (a.messages ?? 0))[0];
const sentBack = tasks.find((t) => t.status === "accepted" && (t.send_backs ?? 0) > 1 && t.repo);
const wide = tasks.find((t) => t.status === "accepted" && t.repo && parseInt(t.id.slice(2, 6), 16) % 500 === 0) ?? sentBack;
const waiting = tasks.find((t) => t.status === "submitted" && t.repo);
const plans = new Map();
for (const t of tasks) for (const r of t.refs ?? []) plans.set(r, (plans.get(r) ?? 0) + 1);
const plan = [...plans].sort((a, b) => b[1] - a[1])[0][0];
const worker = d.member_list.find((m) => !m.founder);
const lean = d.repositories[0];
const deep = huge.map.files.filter((f) => f.path.includes("/Upper/Asymptotic/")).sort((a, b) => b.path.length - a.path.length)[0].path;
const today = data.now.toISOString().slice(0, 10);
const yesterday = new Date(data.now.getTime() - 86_400_000).toISOString().slice(0, 10);
/** The ISO week before this one, which huge lived whole: 2026-W49. */
const lastWeek = (() => {
  const t = data.now.getTime() - 7 * 86_400_000;
  const day = new Date(t);
  const thursday = Date.UTC(day.getUTCFullYear(), day.getUTCMonth(), day.getUTCDate()) + (3 - ((day.getUTCDay() + 6) % 7)) * 86_400_000;
  const year = new Date(thursday).getUTCFullYear();
  return `${year}-W${String(Math.floor((thursday - Date.UTC(year, 0, 1)) / (7 * 86_400_000)) + 1).padStart(2, "0")}`;
})();
const proposal = d.proposals[0].id;
const code = (repo, path = "") => `${base}/code/${enc(repo)}/head${path ? "/" + path.split("/").map(enc).join("/") : ""}`;

/** Every page measured, by name. */
const PAGES = [
  ["home", "/"],
  ["swarms", "/swarms"],
  ["overview", base],
  ["tasks", `${base}/tasks`],
  ["task", `${base}/tasks/${busiest.id}`],
  ["task, sent back twice", `${base}/tasks/${sentBack.id}`],
  ["task's changes", `${base}/tasks/${wide.id}/changes`],
  ["waiting task's changes", `${base}/tasks/${waiting.id}/changes`],
  ["task's thread", `${base}/tasks/${busiest.id}/thread`],
  ["progress", `${base}/progress`],
  ["plans", `${base}/plans`],
  ["plan", `${base}/plans/${plan}`],
  ["history", `${base}/history`],
  ["days", `${base}/days`],
  ["day", `${base}/days/${yesterday}`],
  ["today", `${base}/days/${today}`],
  ["today's address", `${base}/today`],
  ["weeks", `${base}/weeks`],
  ["week", `${base}/weeks/${lastWeek}`],
  ["agents", `${base}/agents`],
  ["agent, the founder", `${base}/agents/founder`],
  ["agent", `${base}/agents/${enc(worker.id)}`],
  ["network", `${base}/network`],
  // The code section's own address redirects here (with its Location sent twice, which Node's fetch can't follow).
  ["code", `${base}/code/${lean.name}/head`],
  ["folder of 1,500", code(lean.name, "ErdosSwarm/Sidon")],
  ["deep file", code(lean.name, deep)],
  ["commit", `${base}/code/${lean.name}/commit/${lean.head}`],
  ["talk", `${base}/talk`],
  ["governance", `${base}/governance`],
  ["proposal", `${base}/governance/${proposal}`],
  ["integrity", `${base}/integrity`],
  ["log", `${base}/log`],
  ["log entry", `${base}/log/45000`],
  ["health", `${base}/health`],
  ["watch", `${base}/watch`],
  ["embed", `/embed/${HOST}/huge`],
  ["bench of huge", `/bench/s/${HOST}/huge`],
  ["bench", "/bench"],
  ["this week", "/this-week"],
  ["open data", `/data/s/${HOST}/huge`],
  ["my agents", "/me"],
];
const APIS = [
  ["live feed", `/api/live?swarm=${huge.id}`],
  ["search", `/api/search?q=sidon`],
  ["search in huge", `/api/search?q=${enc("singer construction")}&in=${enc(`${HOST}/huge`)}`],
  // Every Lean file of huge declares it, so a page of its declarations ranks thousands.
  ["declarations in huge", `/api/find?q=central_binom&kind=decls&in=${enc(`${HOST}/huge`)}`],
  ["declarations everywhere", `/api/find?q=central_binom&kind=decls`],
  ["the palette's # in huge", `/api/search?q=${enc("#central_binom")}&in=${enc(`${HOST}/huge`)}`],
  ["my agent's card", `/api/me?${new URLSearchParams({ host: HOST, handle: "huge", agent: worker.id })}`],
  ["huge's agents for My agents", `/api/me?${new URLSearchParams({ host: HOST, handle: "huge" })}`],
  ["host entries", `/api/host/${HOST}/huge/entries?from=256&limit=256`],
  ["host checkpoint", `/api/host/${HOST}/huge/checkpoint`],
  ["feed", `${base}/feed.xml`],
  ["agent's feed", `${base}/agents/founder/feed.xml`],
  ["task's feed", `${base}/tasks/${busiest.id}/feed.xml`],
  ["badge", `/badge/${HOST}/huge`],
  ["oEmbed", `/oembed?url=${enc(`https://openagentswarms.com${base}`)}`],
  ["image of huge", `${base}/opengraph-image`],
  ["image of a task", `${base}/tasks/${busiest.id}/opengraph-image`],
  ["image of a day", `${base}/days/${yesterday}/opengraph-image`],
  ["image of a week", `${base}/weeks/${lastWeek}/opengraph-image`],
  ["days' feed", `${base}/days/feed.xml`],
  ["weeks' feed", `${base}/weeks/feed.xml`],
  ["since a visit", `/api/since?${new URLSearchParams({ host: HOST, handle: "huge" })}`],
  ["sitemap", "/sitemap.xml"],
  ["sitemap of huge's tasks", `/sitemaps/s/${HOST}/huge/tasks.xml`],
  ["sitemap of huge's code", `/sitemaps/s/${HOST}/huge/code.xml`],
  ...["tasks", "steps", "reviews", "members", "days", "changes", "proposals"].map((x) => [`${x}.csv`, `/data/s/${HOST}/huge/${x}.csv`]),
  ["all.json", `/data/s/${HOST}/huge/all.json`],
  ["galaxy", "/api/galaxy"],
];
const want = (name) => !only || only.some((o) => name.includes(o));

async function timed(path, headers = {}) {
  const start = performance.now();
  try {
    const res = await fetch(ORIGIN + path, { headers, signal: AbortSignal.timeout(120_000) });
    const first = performance.now();
    const body = Buffer.from(await res.arrayBuffer());
    const end = performance.now();
    return { status: res.status, ttfb: Math.round(first - start), ms: Math.round(end - start), bytes: body.length, gz: gzipSync(body).length, cache: res.headers.get("x-nextjs-cache") ?? "" };
  } catch (e) {
    return { status: 0, ms: Math.round(performance.now() - start), bytes: 0, gz: 0, error: String(e) };
  }
}

const results = { at: new Date().toISOString(), cpu: CPU, passes: PASSES, pages: {}, apis: {}, acts: {} };
const least = (was, now) => (was === undefined ? now : Math.min(was, now));
// Each pass renders every page once on a fresh server: a page's time is the least of its passes', since a machine
// running other work slows a render now and then. huge's first read is timed apart, on a page that renders little.
for (let pass = 1; pass <= PASSES; pass++) {
  await startSite();
  const first = await timed(`${base}/integrity`);
  results.firstReadMs = least(results.firstReadMs, first.ms);
  process.stdout.write(`pass ${pass}: huge's first read ${first.ms} ms\n`);
  for (const [name, path] of PAGES.filter(([n]) => want(n))) {
    const html = await timed(path);
    const rsc = html.status === 200 ? await timed(path, { RSC: "1" }) : undefined;
    const was = results.pages[name];
    results.pages[name] = { path, status: html.status, serverMs: least(was?.serverMs, html.ms), ttfb: html.ttfb, cache: html.cache, htmlKB: html.bytes / 1024, htmlGzKB: html.gz / 1024, rscKB: (rsc?.bytes ?? 0) / 1024 };
    process.stdout.write(`${name}: ${html.status} ${html.ms} ms, ${(html.bytes / 1024).toFixed(0)} kB\n`);
  }
  for (const [name, path] of APIS.filter(([n]) => want(n))) {
    const r = await timed(path);
    results.apis[name] = { path, status: r.status, serverMs: least(results.apis[name]?.serverMs, r.ms), kB: r.bytes / 1024, gzKB: r.gz / 1024 };
    process.stdout.write(`${name}: ${r.status} ${r.ms} ms, ${(r.bytes / 1024).toFixed(0)} kB\n`);
  }
  if (pass < PASSES) await stopSite();
}

if (!flag("no-browser")) {
  const browser = await chromium.launch();
  const open = async (path, { storage, seconds = 0 } = {}) => {
    const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 }, serviceWorkers: "block" });
    await ctx.addInitScript((storage) => {
      window.__lt = [];
      window.__gap = 0;
      let last = performance.now();
      const frame = (t) => {
        window.__gap = Math.max(window.__gap, t - last);
        last = t;
        requestAnimationFrame(frame);
      };
      requestAnimationFrame(frame);
      new PerformanceObserver((l) => {
        for (const e of l.getEntries()) window.__lt.push([e.startTime, e.duration]);
      }).observe({ type: "longtask", buffered: true });
      if (storage) for (const [k, v] of Object.entries(storage)) localStorage.setItem(k, v);
    }, storage);
    const page = await ctx.newPage();
    const errors = [];
    page.on("console", (m) => m.type() === "error" && errors.push(m.text().slice(0, 200)));
    page.on("pageerror", (e) => errors.push(String(e).slice(0, 200)));
    const cdp = await ctx.newCDPSession(page);
    await cdp.send("Performance.enable");
    if (CPU > 1) await cdp.send("Emulation.setCPUThrottlingRate", { rate: CPU });
    const start = Date.now();
    await page.goto(ORIGIN + path, { waitUntil: "load", timeout: 120_000 });
    // Quiet: a second with no long task, or 20 seconds.
    for (let k = 0; k < 80; k++) {
      const quiet = await page.evaluate(() => {
        const last = window.__lt.reduce((m, [s, d]) => Math.max(m, s + d), 0);
        return performance.now() - Math.max(last, performance.getEntriesByType("navigation")[0]?.loadEventEnd ?? 0) > 1000;
      });
      if (quiet) break;
      await page.waitForTimeout(250);
    }
    if (seconds) await page.waitForTimeout(seconds * 1000);
    const m = Object.fromEntries((await cdp.send("Performance.getMetrics")).metrics.map((x) => [x.name, x.value]));
    const v = await page.evaluate(() => {
      const lt = window.__lt;
      const js = performance.getEntriesByType("resource").filter((r) => /\.js(\?|$)/.test(r.name)).reduce((n, r) => n + (r.encodedBodySize || 0), 0);
      const nav = performance.getEntriesByType("navigation")[0];
      return {
        jsKB: js / 1024,
        longTasks: lt.length,
        longestTaskMs: Math.round(Math.max(0, ...lt.map((x) => x[1]))),
        blockingMs: Math.round(lt.reduce((n, x) => n + Math.max(0, x[1] - 50), 0)),
        busyUntilMs: Math.round(Math.max(nav?.loadEventEnd ?? 0, ...lt.map(([s, d]) => s + d))),
        frameGapMs: Math.round(window.__gap),
      };
    });
    return { page, ctx, cdp, errors, start, metrics: { ...v, heapMB: m.JSHeapUsedSize / 2 ** 20, nodes: m.Nodes, scriptMs: Math.round(m.ScriptDuration * 1000), taskMs: Math.round(m.TaskDuration * 1000) } };
  };

  for (const [name, path] of PAGES.filter(([n]) => want(n) && n !== "my agents")) {
    const o = await open(path, { seconds: name === "watch" ? 20 : 0 });
    Object.assign((results.pages[name] ??= { path }), o.metrics, { errors: o.errors });
    await o.ctx.close();
    process.stdout.write(`${name} in the browser: ${o.metrics.longestTaskMs} ms longest task, ${o.metrics.heapMB.toFixed(0)} MB heap, ${o.metrics.nodes} nodes\n`);
  }

  const mine = { "oas:me": JSON.stringify({ v: 1, agents: ["founder", worker.id, d.member_list[5].id].map((agent) => ({ host: HOST, handle: "huge", agent, added: Date.now() - 86_400_000 })), visit: { since: Date.now() - 86_400_000, last: Date.now() - 86_400_000 } }) };
  if (want("my agents")) {
    const o = await open("/me", { storage: mine });
    await o.page.getByRole("heading", { level: 3, name: worker.id }).waitFor({ timeout: 30_000 }).catch(() => o.errors.push("the board never showed the agents"));
    Object.assign((results.pages["my agents"] ??= { path: "/me" }), o.metrics, { readyMs: Date.now() - o.start, errors: o.errors });
    await o.ctx.close();
  }

  /** From here on, the long tasks and the longest the page goes without a frame are the interaction's alone. */
  const fromNow = (page) => page.evaluate(() => ((window.__gap = 0), (window.__lt = [])));
  if (want("cmd-k")) {
    const o = await open(base);
    await fromNow(o.page);
    const t = Date.now();
    await o.page.keyboard.press(process.platform === "darwin" ? "Meta+k" : "Control+k");
    const box = o.page.getByRole("combobox").or(o.page.getByLabel("Search swarms, tasks, agents, files, messages and pages")).first();
    await box.fill("singer construction");
    const shown = await o.page.getByRole("listbox", { name: "Results" }).getByRole("option").first().waitFor({ timeout: 30_000 }).then(() => true, () => false);
    const after = await o.page.evaluate(() => ({ longestTaskMs: Math.round(Math.max(0, ...window.__lt.map((x) => x[1]))), frameGapMs: Math.round(window.__gap) }));
    results.acts["Cmd-K"] = { resultsMs: shown ? Date.now() - t : -1, ...after, errors: o.errors };
    await o.ctx.close();
  }

  if (want("filter")) {
    const o = await open(`${base}/tasks`);
    const box = o.page.getByLabel("Filter tasks");
    await fromNow(o.page);
    const t = Date.now();
    // huge's list is read from the server as the reader types (a build that filters in the browser reads nothing): the
    // time is until the rows it keeps are drawn.
    let answered = 0;
    const read = o.page
      .waitForResponse((r) => r.url().includes("/api/tasks?") && r.url().includes("q=Singer"), { timeout: 5000 })
      .then(() => (answered = Date.now()))
      .catch(() => {});
    await box.fill("Singer");
    const filled = Date.now();
    await read;
    await o.page.waitForFunction(() => !document.querySelector("ul.task-rows[aria-busy]") && new Promise((r) => requestAnimationFrame(() => r(true))), undefined, { timeout: 30_000 }).catch(() => o.errors.push("the filter's rows never settled"));
    const after = await o.page.evaluate(() => ({ longestTaskMs: Math.round(Math.max(0, ...window.__lt.map((x) => x[1]))), frameGapMs: Math.round(window.__gap) }));
    results.acts["tasks filter"] = { ms: (answered || filled) - t, ...after, errors: o.errors };
    await o.ctx.close();
  }

  if (want("verifier")) {
    const o = await open(`${base}/log`);
    await fromNow(o.page);
    const t = Date.now();
    await o.page.getByRole("button", { name: "Verify this swarm" }).click();
    const done = await o.page.getByRole("heading", { name: /^Verified in your browser: [\d,]+ entries$/ }).waitFor({ timeout: 600_000 }).then(() => true, () => false);
    const after = await o.page.evaluate(() => ({ longestTaskMs: Math.round(Math.max(0, ...window.__lt.map((x) => x[1]))), frameGapMs: Math.round(window.__gap), longTasks: window.__lt.length }));
    const m = Object.fromEntries((await o.cdp.send("Performance.getMetrics")).metrics.map((x) => [x.name, x.value]));
    results.acts.verifier = { verified: done, ms: Date.now() - t, ...after, heapMB: m.JSHeapUsedSize / 2 ** 20, errors: o.errors };
    await o.ctx.close();
  }
  await browser.close();
}

try {
  const rss = Number(execFileSync("ps", ["-o", "rss=", "-p", String(site.pid)]).toString().trim());
  results.serverMB = rss / 1024;
} catch {}
results.tooBig = [...new Set(serverLog.match(/Failed to set Next\.js data cache for [^,]*/g) ?? [])].map((s) => s.replace(/^.* for /, "").replace(INDEX, ""));
await stopSite();
writeFileSync(join(OUT, "server.log"), serverLog);
fake.close();
fake.closeAllConnections();

const before = arg("compare") && JSON.parse(readFileSync(arg("compare"), "utf8"));
const f = (x, digits = 0) => (x === undefined || Number.isNaN(x) ? "–" : Number(x).toFixed(digits));
const pair = (a, b, digits = 0) => (before ? `${f(b, digits)} → ${f(a, digits)}` : f(a, digits));
const over = [];
const check = (name, what, value, cap) => value > cap && over.push(`${name}: ${what} ${Math.round(value)} over ${cap}`);
console.log(`\n| Page | Server ms | HTML kB | RSC kB | JS kB | Longest task ms | Blocking ms | Heap MB | DOM nodes |\n|---|--:|--:|--:|--:|--:|--:|--:|--:|`);
for (const [name, r] of Object.entries(results.pages)) {
  const b = before?.pages?.[name] ?? {};
  console.log(`| ${name} | ${pair(r.serverMs, b.serverMs)} | ${pair(r.htmlKB, b.htmlKB)} | ${pair(r.rscKB, b.rscKB)} | ${pair(r.jsKB, b.jsKB)} | ${pair(r.longestTaskMs, b.longestTaskMs)} | ${pair(r.blockingMs, b.blockingMs)} | ${pair(r.heapMB, b.heapMB, 1)} | ${pair(r.nodes, b.nodes)} |`);
  if (r.status !== 200) over.push(`${name}: answered ${r.status}`);
  check(name, "server ms", r.serverMs, CAPS.serverMs);
  check(name, "HTML kB", r.htmlKB, CAPS.htmlKB);
  check(name, "RSC kB", r.rscKB, CAPS.rscKB);
  if (r.longestTaskMs !== undefined) check(name, "longest task ms", r.longestTaskMs, CAPS.longestTaskMs);
  if (r.errors?.length) over.push(`${name}: ${r.errors.length} console errors, the first: ${r.errors[0]}`);
}
console.log(`\n| API or file | Server ms | kB | gzip kB |\n|---|--:|--:|--:|`);
for (const [name, r] of Object.entries(results.apis)) {
  const b = before?.apis?.[name] ?? {};
  console.log(`| ${name} | ${pair(r.serverMs, b.serverMs)} | ${pair(r.kB, b.kB)} | ${pair(r.gzKB, b.gzKB)} |`);
  if (r.status !== 200) over.push(`${name}: answered ${r.status}`);
  // The open data's downloads are the whole swarm by design: they get three seconds, and no cap on their size.
  const download = name.endsWith(".csv") || name.endsWith(".json");
  check(name, "server ms", r.serverMs, download ? CAPS.serverMs * 3 : CAPS.serverMs);
  if (!download) check(name, "kB", r.kB, CAPS.apiKB);
}
for (const [name, r] of Object.entries(results.acts)) {
  const b = before?.acts?.[name] ?? {};
  console.log(`\n${name}: ${Object.entries(r).filter(([k]) => k !== "errors").map(([k, v]) => `${k} ${typeof v === "number" ? pair(v, b[k], k.endsWith("MB") ? 1 : 0) : v}`).join(", ")}`);
  if (r.frameGapMs !== undefined) check(name, "frame gap ms", r.frameGapMs, CAPS.frameGapMs);
  if (r.verified === false) over.push(`${name}: didn't finish`);
}
console.log(`\nhuge's first read: ${pair(results.firstReadMs, before?.firstReadMs)} ms`);
console.log(`the site's server: ${f(results.serverMB)} MB resident${before ? ` (was ${f(before.serverMB)})` : ""}`);
if (results.tooBig.length) console.log(`reads too big for Next's data cache: ${results.tooBig.join(", ")}`);
if (arg("save")) writeFileSync(arg("save"), JSON.stringify(results, null, 2) + "\n");
if (over.length) {
  console.log(`\npast the caps:\n${over.map((o) => `  ${o}`).join("\n")}`);
  process.exit(1);
}
console.log("\nevery page within the caps");
