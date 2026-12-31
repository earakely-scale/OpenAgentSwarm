#!/usr/bin/env node
/**
 * The end-to-end suite: the fake index, a production build of the site for each way the index can be (current, older,
 * answering 503), since a deploy prerenders some pages from the index it finds, then each mode in turn against a
 * production server of its own: the current index in Chromium at desktop and phone sizes, then in WebKit as an iPhone
 * and in Firefox (webkit, firefox), then in the light scheme (light, and light-engines for WebKit and Firefox), one
 * from before line provenance (noblame), an older one, 503 and none. Each server runs from a fresh copy of its build,
 * so what one mode renders and caches never reaches another; down is the outage build reading a closed port, from the
 * server and from the browser alike.
 * Each server's output goes to test-results/<mode>-server.log, and its end is printed when its mode fails. A mode fails
 * too when a browser reported a violation of the site's policy to the server, as the log says.
 *
 * The partial mode serves the current build on an index too loaded to answer every read (some answer 503) and a host
 * that doesn't answer, so each page's partly read states show (e2e/partial.spec.mts). The restart mode serves it on an
 * index that starts again and loads the swarms it follows, answering 503 meanwhile, or an empty directory and 404 as an
 * older one did (e2e/restart.spec.mts). The launch mode builds and serves the site with a hide list, on an index with
 * newcomers and what that list hides (e2e/launch.spec.mts), and with the operator's notice on (e2e/banner.spec.mts).
 *
 * The visual mode runs alone and only when named: key pages' screenshots against their baselines (e2e/visual.spec.mts),
 * from a build and a server whose clock is VISUAL_NOW (e2e/fixed-clock.mjs) on a fake index pinned and stopped there,
 * so that a run draws the same pixels as the last.
 *
 *   node e2e/run.mjs [current|webkit|firefox|light|light-engines|noblame|partial|old|503|down|restart|launch ...] [-- playwright args]
 *   node e2e/run.mjs visual [-- --project=desktop --update-snapshots=missing ...]
 *
 * A --project after -- runs that project in place of the mode's. A --shard=<i>/<n> after -- runs the i-th of n shards of
 * each mode's tests, dealt by how long each test takes (e2e/shards.mjs) rather than cut by count as Playwright would, and
 * builds only what the modes with tests in it need.
 *
 * E2E_PORT (3100) is the site's port and FAKE_INDEX_PORT (8100) the fake index's; E2E_SKIP_BUILD=1 reuses the builds
 * in .e2e/ from an earlier run.
 */
import { spawn } from "node:child_process";
import { cpSync, createWriteStream, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { connect, createServer } from "node:net";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { HOST, OTHER_HOSTS, serve } from "./fake-index.mjs";
import { BANNER, LAUNCH } from "./fake-launch.mjs";
import { deal, durations, listed } from "./shards.mjs";

const WEB = join(dirname(fileURLToPath(import.meta.url)), "..");
const OUT = join(WEB, ".e2e");
const RESULTS = join(WEB, "test-results");
const NEXT = join(WEB, "node_modules", ".bin", "next");
const PLAYWRIGHT = join(WEB, "node_modules", ".bin", "playwright");
const SITE = Number(process.env.E2E_PORT ?? 3100);
const FAKE = Number(process.env.FAKE_INDEX_PORT ?? 8100);
const INDEX = `http://127.0.0.1:${FAKE}`;
/** The fake index's swarms are on HOST, whose logs the fake index serves too (e2e/fake-host.mjs), as it does the part
 * of GitHub's API the status page reads (e2e/fake-github.mjs). */
const HOSTS = [`${HOST}=${INDEX}/_host`, ...Object.values(OTHER_HOSTS).map((h) => `${h}=${INDEX}/_other/${h}`)].join(",");
const GITHUB = `${INDEX}/_github`;
/** The operator's hide list and notice the launch mode's site is built and runs with (e2e/fake-launch.mjs). */
const HIDE = { OAS_HIDE: JSON.stringify(LAUNCH.hide(HOST)), OAS_BANNER: JSON.stringify(BANNER) };
/** The moment the visual mode's site, browser and fake index all take to be now. */
const VISUAL_NOW = "2026-12-02T12:00:00Z";
/** What a process of the visual mode's site runs with: its clock stopped at VISUAL_NOW, in UTC. */
const STOPPED = {
  TZ: "UTC",
  OAS_FIXED_NOW: VISUAL_NOW,
  NODE_OPTIONS: [process.env.NODE_OPTIONS, `--import=${pathToFileURL(join(WEB, "e2e", "fixed-clock.mjs")).href}`].filter(Boolean).join(" "),
};

const args = process.argv.slice(2);
const split = args.indexOf("--");
const asked = split < 0 ? args : args.slice(0, split);
const extra = split < 0 ? [] : args.slice(split + 1);

/** The --shard after --, taken out of what goes to Playwright: run.mjs deals the shards itself. */
function takeShard() {
  const at = extra.findIndex((a) => a === "--shard" || a.startsWith("--shard="));
  if (at < 0) return undefined;
  const [flag, value = flag.slice("--shard=".length)] = extra.splice(at, extra[at] === "--shard" ? 2 : 1);
  const [i, of] = value.split("/").map(Number);
  if (!(Number.isInteger(i) && Number.isInteger(of) && i >= 1 && i <= of)) throw new Error(`--shard takes <i>/<n>, as 2/4, not ${value}`);
  return { i, of, name: `${i}-of-${of}` };
}
const shard = takeShard();

/** A port nothing listens on: the system hands out a free one, and it is closed again at once. */
const closedPort = () =>
  new Promise((resolve, reject) => {
    const s = createServer();
    s.on("error", reject);
    s.listen(0, "127.0.0.1", () => {
      const { port } = s.address();
      s.close(() => resolve(port));
    });
  });

/** Fails when something already answers on port, which the suite would otherwise test in place of its own server. */
const vacant = (port) =>
  new Promise((resolve, reject) => {
    const c = connect(port, "127.0.0.1");
    c.once("connect", () => {
      c.destroy();
      reject(new Error(`something already listens on 127.0.0.1:${port}; stop it, or set E2E_PORT`));
    });
    c.once("error", () => resolve());
  });

const MODES = new Map([
  ["current", { build: "current", index: () => INDEX, spec: ["memory.spec.mts", "pages.spec.mts", "seo.spec.mts", "feeds.spec.mts", "pwa.spec.mts", "vitals.spec.mts", "status.spec.mts", "security.spec.mts", "theme.spec.mts", "verdict.spec.ts", "results.spec.ts", "profile.spec.ts", "cite.spec.mts", "instant.spec.mts", "a11y.spec.mts", "cdn.spec.mts", "crawl.spec.mts", "lean.spec.mts"], projects: ["desktop", "phone"] }],
  // The other engines open what the browser runs: the pages and the app. What a crawler, a feed reader, the vitals
  // endpoint or the status record is served is the server's, the same whoever asks; the vitals spec's page report
  // expects CLS, which only Chromium measures.
  ["webkit", { build: "current", index: () => INDEX, spec: ["pages.spec.mts", "pwa.spec.mts", "security.spec.mts", "theme.spec.mts", "cite.spec.mts", "instant.spec.mts", "a11y.spec.mts"], projects: ["iphone"] }],
  ["firefox", { build: "current", index: () => INDEX, spec: ["pages.spec.mts", "pwa.spec.mts", "security.spec.mts", "theme.spec.mts", "cite.spec.mts", "instant.spec.mts", "a11y.spec.mts"], projects: ["firefox"] }],
  // The light scheme: every page again at both sizes, its contrast and layout as axe and the overflow check read them,
  // and the accessibility spec's checks in light.
  ["light", { build: "current", index: () => INDEX, spec: ["pages.spec.mts", "a11y.spec.mts"], projects: ["desktop-light", "phone-light"] }],
  // WebKit and Firefox in the light scheme too, so every engine is held to both schemes.
  ["light-engines", { build: "current", index: () => INDEX, spec: ["pages.spec.mts", "a11y.spec.mts"], projects: ["iphone-light", "firefox-light"] }],
  // A current index that credits no lines yet, from before provenance, as production's can be for a while: the file view
  // it serves, on the current build, since no page it changes is prerendered.
  ["noblame", { build: "current", index: () => `${INDEX}/noblame`, spec: "noblame.spec.mts", projects: ["desktop", "phone"] }],
  // What an older index lacks shows in what a page holds, not in how it's laid out: desktop is enough.
  ["old", { build: "old", index: () => `${INDEX}/old`, spec: ["pages.spec.mts", "seo.spec.mts", "feeds.spec.mts"], projects: ["desktop"] }],
  // An index too loaded to answer every read (the fake index's /partial), its swarms' host not answering: each page shows
  // what it read and says, part by part, what it couldn't. The current build, its stream and its host repointed there.
  ["partial", { build: "current", index: () => `${INDEX}/partial`, repoint: INDEX, env: { OAS_HOST_URLS: HOSTS.replace(`${INDEX}/_host`, `${INDEX}/partial/_host`) }, spec: "partial.spec.mts", projects: ["desktop", "phone"] }],
  ["503", { build: "outage", index: () => `${INDEX}/503`, spec: "outage.spec.mts", projects: ["desktop", "phone"] }],
  // The current index restarting under the current build (the fake index's /restart): its pages while it loads the swarms
  // it follows, and once it has. Desktop only: what's checked is what the server answers and keeps.
  ["restart", { build: "current", index: () => `${INDEX}/restart`, repoint: INDEX, spec: "restart.spec.mts", projects: ["desktop"] }],
  // Launch day (the fake index's /launch): newcomers on newborn, and the operator's hide list hiding a member, an entry and
  // a swarm (e2e/fake-launch.mjs), on a build made with that list, as a deploy carrying one is.
  ["launch", { build: "launch", index: () => `${INDEX}/launch`, env: HIDE, spec: ["launch.spec.mts", "banner.spec.mts"], projects: ["desktop", "phone"] }],
  ["down", { build: "outage", index: async () => `http://127.0.0.1:${await closedPort()}`, spec: "outage.spec.mts", repoint: `${INDEX}/503`, projects: ["desktop", "phone"] }],
  ["visual", { build: "visual", index: () => INDEX, spec: "visual.spec.mts", config: "e2e/visual.config.mts", env: STOPPED, projects: ["desktop", "phone", "iphone", "firefox"] }],
]);

const children = new Set();
function run(cmd, argv, env, quiet = false) {
  return new Promise((resolve) => {
    const c = spawn(cmd, argv, { cwd: WEB, env: { ...process.env, ...env }, stdio: quiet ? ["ignore", "pipe", "pipe"] : "inherit" });
    children.add(c);
    let log = "";
    c.stdout?.on("data", (b) => (log += b));
    c.stderr?.on("data", (b) => (log += b));
    c.on("exit", (code, signal) => {
      children.delete(c);
      resolve({ code: code ?? (signal ? 1 : 0), log });
    });
  });
}

for (const sig of ["SIGINT", "SIGTERM"]) {
  process.on(sig, () => {
    for (const c of children) c.kill("SIGTERM");
    process.exit(130);
  });
}

/** A build of the site against the index at url, kept under .e2e/build-<name> without its compiler cache. One with its
 * own env (the visual mode's stopped clock) reads no fetch cache an earlier build left and leaves none for a later one. */
async function build(name, url, env) {
  const t = Date.now();
  const fetched = join(WEB, ".next", "cache", "fetch-cache");
  if (env) rmSync(fetched, { recursive: true, force: true });
  const { code, log } = await run(NEXT, ["build"], { OAS_INDEX_URL: url, OAS_HOST_URLS: HOSTS, OAS_GITHUB_API: GITHUB, NEXT_TELEMETRY_DISABLED: "1", ...env }, true);
  if (env) rmSync(fetched, { recursive: true, force: true });
  if (code !== 0) {
    process.stderr.write(log);
    throw new Error(`the ${name} build failed`);
  }
  const dest = join(OUT, `build-${name}`);
  rmSync(dest, { recursive: true, force: true });
  cpSync(join(WEB, ".next"), join(dest, ".next"), { recursive: true, filter: (src) => src !== join(WEB, ".next", "cache") });
  console.log(`built ${name} (index at ${url}) in ${((Date.now() - t) / 1000).toFixed(1)}s`);
}

/** Points a copied build's rewrite of the browser's /v1 reads, which next build fixes, from the index it was built
 * against to another, so that the browser's reads find what the server's do. */
function repoint(next, from, to) {
  const manifest = join(next, "routes-manifest.json");
  if (!readFileSync(manifest, "utf8").includes(from)) throw new Error(`${manifest} doesn't send /v1 to ${from}: the rewrite in next.config.ts changed, and down mode no longer tests what the browser reads`);
  for (const f of ["routes-manifest.json", "required-server-files.json", "required-server-files.js"].map((f) => join(next, f)).filter(existsSync)) {
    writeFileSync(f, readFileSync(f, "utf8").replaceAll(from, to));
  }
}

/** What Playwright runs for a mode: its config, specs and projects, and what was passed after --. Projects named after --
 * take the place of the mode's, as CI's visual runners each take one engine's. */
function tests(m) {
  const projects = extra.some((a) => a.startsWith("--project")) ? [] : m.projects.map((p) => `--project=${p}`);
  return ["test", "-c", m.config ?? "e2e/playwright.config.mts", ...[m.spec].flat(), ...projects, ...extra];
}

/** This shard's part of a mode's tests, as a --test-list file, with the deal's plan for CI's check that the shards
 * together ran each test once (e2e/shards.mjs). */
async function plan(name) {
  const m = MODES.get(name);
  mkdirSync(join(RESULTS, "plans"), { recursive: true });
  const report = join(RESULTS, `${name}-list.json`);
  const { code, log } = await run(PLAYWRIGHT, [...tests(m), "--list", "--reporter=json"], { E2E_MODE: name, PLAYWRIGHT_JSON_OUTPUT_FILE: report }, true);
  if (code !== 0) {
    process.stderr.write(log);
    throw new Error(`couldn't list the ${name} mode's tests`);
  }
  const lines = listed(JSON.parse(readFileSync(report, "utf8")));
  const { shards, loads, unknown, fingerprint } = deal(lines, durations(name), shard.of);
  const mine = shards[shard.i - 1];
  const list = join(RESULTS, `${name}-shard-${shard.name}.txt`);
  writeFileSync(list, mine.map((l) => `${l}\n`).join(""));
  writeFileSync(join(RESULTS, "plans", `${name}-${shard.name}.json`), `${JSON.stringify({ mode: name, shard: shard.i, of: shard.of, total: lines.length, tests: mine.length, fingerprint })}\n`);
  const minutes = (s) => (s / 60).toFixed(1);
  const guessed = unknown ? `, ${unknown} of them not in e2e/durations.json yet` : "";
  console.log(`${name}: shard ${shard.i}/${shard.of} runs ${mine.length} of ${lines.length} tests${guessed}, about ${minutes(loads[shard.i - 1])} of the mode's ${minutes(loads.reduce((a, b) => a + b, 0))} test-minutes (deal ${fingerprint})`);
  return { list, count: mine.length };
}

/** The violations of the site's policy browsers reported to the server (app/api/csp-report), from any page, frame or
 * worker, whatever a test watched: a mode fails on any but those the security spec makes on purpose, on its probe pages
 * (`/csp-probe`, and `/s/<host>/csp-probe`, a shell) and by framing a page that refuses it, which is the framing site's
 * doing. */
const policyReports = (file) =>
  readFileSync(file, "utf8")
    .split("\n")
    .filter((l) => l.startsWith("csp-violation ") && !/"page":"(\/s\/[^/"]+)?\/csp-probe"/.test(l) && !l.includes('"directive":"frame-ancestors"'));

/** The last lines a server wrote, for a mode that failed. */
const tail = (file, n = 40) => readFileSync(file, "utf8").trimEnd().split("\n").slice(-n).join("\n");

async function up(url, ms, server) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    if (server.exitCode !== null) throw new Error(`the site's server exited (${server.exitCode}) before it answered`);
    try {
      await fetch(url, { signal: AbortSignal.timeout(5000) });
      return;
    } catch {
      await new Promise((r) => setTimeout(r, 250));
    }
  }
  throw new Error(`the site didn't answer at ${url}`);
}

async function mode(name, part) {
  const m = MODES.get(name);
  const dir = join(OUT, name);
  rmSync(dir, { recursive: true, force: true });
  cpSync(join(OUT, `build-${m.build}`), dir, { recursive: true });
  for (const f of ["next.config.ts", "package.json"]) cpSync(join(WEB, f), join(dir, f));
  const index = await m.index();
  if (m.repoint) repoint(join(dir, ".next"), m.repoint, index);
  await vacant(SITE);
  mkdirSync(RESULTS, { recursive: true });
  const logFile = join(RESULTS, `${name}-server.log`);
  const log = createWriteStream(logFile);
  const server = spawn(NEXT, ["start", dir, "-p", String(SITE), "-H", "127.0.0.1"], {
    cwd: WEB,
    env: { ...process.env, OAS_INDEX_URL: index, OAS_HOST_URLS: HOSTS, OAS_GITHUB_API: GITHUB, NEXT_TELEMETRY_DISABLED: "1", ...m.env },
    stdio: ["ignore", "pipe", "pipe"],
  });
  server.stdout.pipe(log, { end: false });
  server.stderr.pipe(log, { end: false });
  children.add(server);
  let code = 1;
  try {
    await up(`http://127.0.0.1:${SITE}/robots.txt`, 60_000, server);
    console.log(`\n${name}: the site on :${SITE} reads the index at ${index}; its log is ${logFile}`);
    const env = { E2E_MODE: name, E2E_PORT: String(SITE), ...(part && { E2E_SHARD: `${shard.i}/${shard.of}` }) };
    ({ code } = await run(PLAYWRIGHT, [...tests(m), ...(part ? ["--test-list", part.list] : [])], env));
    if (part && code === 0 && !extra.includes("--list")) {
      const ran = Object.keys(JSON.parse(readFileSync(join(RESULTS, "durations", `${name}-${shard.name}.json`), "utf8")).tests).length;
      if (ran !== part.count) {
        console.log(`\n${name}: this shard was dealt ${part.count} tests and ran ${ran}: --test-list named tests the run didn't find, or more than it meant`);
        code = 1;
      }
    }
  } finally {
    server.kill("SIGTERM");
    await new Promise((r) => (server.exitCode !== null ? r() : server.once("exit", r)));
    children.delete(server);
    await new Promise((r) => log.end(r));
    const reported = policyReports(logFile);
    if (reported.length) {
      console.log(`\n${name}: browsers reported ${reported.length} violations of the site's policy to /api/csp-report:\n${reported.slice(0, 20).join("\n")}`);
      code = 1;
    }
    if (code !== 0) console.log(`\n${name} failed; the end of its server's log (${logFile}):\n${tail(logFile)}\n`);
  }
  return code;
}

const modes = asked.length ? asked : [...MODES.keys()].filter((m) => m !== "visual");
for (const m of modes) if (!MODES.has(m)) throw new Error(`no mode ${m}: one of ${[...MODES.keys()].join(", ")}`);
const visual = modes.includes("visual");
if (visual && modes.length > 1) throw new Error("the visual mode runs alone: it stops the fake index's clock, which the other modes need running");
if (visual && shard) throw new Error("the visual mode isn't sharded: CI runs it a runner per engine");

// The tests build the fake index's data from the moment it does, so a time one names is the index's.
if (visual) process.env.FAKE_INDEX_NOW = VISUAL_NOW;
process.env.FAKE_INDEX_NOW ??= new Date().toISOString();
const { server: fake } = await serve(FAKE, undefined, undefined, { stopped: visual });
const failed = [];
try {
  const parts = new Map();
  if (shard) for (const m of modes) parts.set(m, await plan(m));
  const running = modes.filter((m) => !shard || parts.get(m).count > 0);
  const builds = [...new Set(running.map((m) => MODES.get(m).build))];
  if (process.env.E2E_SKIP_BUILD !== "1" || builds.some((b) => !existsSync(join(OUT, `build-${b}`)))) {
    // The current build goes last, so .next is the current build at the end, for the budgets.
    if (builds.includes("outage")) await build("outage", `${INDEX}/503`);
    if (builds.includes("old")) await build("old", `${INDEX}/old`);
    if (builds.includes("visual")) await build("visual", INDEX, STOPPED);
    if (builds.includes("launch")) await build("launch", `${INDEX}/launch`, HIDE);
    if (builds.includes("current")) await build("current", INDEX);
  }
  for (const m of running) if ((await mode(m, parts.get(m))) !== 0) failed.push(m);
} finally {
  fake.close();
  fake.closeAllConnections();
}
console.log(failed.length ? `\nfailed: ${failed.join(", ")}` : `\npassed: ${modes.join(", ")}${shard ? ` (shard ${shard.i}/${shard.of})` : ""}`);
process.exit(failed.length ? 1 : 0);
