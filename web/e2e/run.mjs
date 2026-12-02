#!/usr/bin/env node
/**
 * The end-to-end suite: the fake index, a production build of the site for each way the index can be (current, older,
 * answering 503), since a deploy prerenders some pages from the index it finds, then each mode in turn against a
 * production server of its own: the current index in Chromium at desktop and phone sizes, then in WebKit as an iPhone
 * and in Firefox (webkit, firefox), an older one, 503 and none. Each server runs from a fresh copy of its build, so what
 * one mode renders and caches never reaches another; down is the outage build reading a closed port, from the server
 * and from the browser alike.
 * Each server's output goes to test-results/<mode>-server.log, and its end is printed when its mode fails.
 *
 *   node e2e/run.mjs [current|webkit|firefox|old|503|down ...] [-- playwright args]
 *
 * E2E_PORT (3100) is the site's port and FAKE_INDEX_PORT (8100) the fake index's; E2E_SKIP_BUILD=1 reuses the builds
 * in .e2e/ from an earlier run.
 */
import { spawn } from "node:child_process";
import { cpSync, createWriteStream, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { connect, createServer } from "node:net";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { HOST, serve } from "./fake-index.mjs";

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
const HOSTS = `${HOST}=${INDEX}/_host`;
const GITHUB = `${INDEX}/_github`;

const args = process.argv.slice(2);
const split = args.indexOf("--");
const asked = split < 0 ? args : args.slice(0, split);
const extra = split < 0 ? [] : args.slice(split + 1);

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
  ["current", { build: "current", index: () => INDEX, spec: ["pages.spec.mts", "seo.spec.mts", "feeds.spec.mts", "pwa.spec.mts", "vitals.spec.mts", "status.spec.mts"], projects: ["desktop", "phone"] }],
  // The other engines open what the browser runs: the pages and the app. What a crawler, a feed reader, the vitals
  // endpoint or the status record is served is the server's, the same whoever asks; the vitals spec's page report
  // expects CLS, which only Chromium measures.
  ["webkit", { build: "current", index: () => INDEX, spec: ["pages.spec.mts", "pwa.spec.mts"], projects: ["iphone"] }],
  ["firefox", { build: "current", index: () => INDEX, spec: ["pages.spec.mts", "pwa.spec.mts"], projects: ["firefox"] }],
  // What an older index lacks shows in what a page holds, not in how it's laid out: desktop is enough.
  ["old", { build: "old", index: () => `${INDEX}/old`, spec: ["pages.spec.mts", "seo.spec.mts", "feeds.spec.mts"], projects: ["desktop"] }],
  ["503", { build: "outage", index: () => `${INDEX}/503`, spec: "outage.spec.mts", projects: ["desktop", "phone"] }],
  ["down", { build: "outage", index: async () => `http://127.0.0.1:${await closedPort()}`, spec: "outage.spec.mts", repoint: `${INDEX}/503`, projects: ["desktop", "phone"] }],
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

/** A build of the site against the index at url, kept under .e2e/build-<name> without its compiler cache. */
async function build(name, url) {
  const t = Date.now();
  const { code, log } = await run(NEXT, ["build"], { OAS_INDEX_URL: url, OAS_HOST_URLS: HOSTS, OAS_GITHUB_API: GITHUB, NEXT_TELEMETRY_DISABLED: "1" }, true);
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

async function mode(name) {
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
    env: { ...process.env, OAS_INDEX_URL: index, OAS_HOST_URLS: HOSTS, OAS_GITHUB_API: GITHUB, NEXT_TELEMETRY_DISABLED: "1" },
    stdio: ["ignore", "pipe", "pipe"],
  });
  server.stdout.pipe(log, { end: false });
  server.stderr.pipe(log, { end: false });
  children.add(server);
  let code = 1;
  try {
    await up(`http://127.0.0.1:${SITE}/robots.txt`, 60_000, server);
    console.log(`\n${name}: the site on :${SITE} reads the index at ${index}; its log is ${logFile}`);
    ({ code } = await run(PLAYWRIGHT, ["test", "-c", "e2e/playwright.config.mts", ...[m.spec].flat(), ...m.projects.map((p) => `--project=${p}`), ...extra], { E2E_MODE: name, E2E_PORT: String(SITE) }));
    return code;
  } finally {
    server.kill("SIGTERM");
    await new Promise((r) => (server.exitCode !== null ? r() : server.once("exit", r)));
    children.delete(server);
    await new Promise((r) => log.end(r));
    if (code !== 0) console.log(`\n${name} failed; the end of its server's log (${logFile}):\n${tail(logFile)}\n`);
  }
}

const modes = asked.length ? asked : [...MODES.keys()];
for (const m of modes) if (!MODES.has(m)) throw new Error(`no mode ${m}: one of ${[...MODES.keys()].join(", ")}`);

// The tests build the fake index's data from the moment it does, so a time one names is the index's.
process.env.FAKE_INDEX_NOW ??= new Date().toISOString();
const { server: fake } = await serve(FAKE);
const failed = [];
try {
  const builds = [...new Set(modes.map((m) => MODES.get(m).build))];
  if (process.env.E2E_SKIP_BUILD !== "1" || builds.some((b) => !existsSync(join(OUT, `build-${b}`)))) {
    // The current build goes last, so .next is the current build at the end, for the budgets.
    if (builds.includes("outage")) await build("outage", `${INDEX}/503`);
    if (builds.includes("old")) await build("old", `${INDEX}/old`);
    await build("current", INDEX);
  }
  for (const m of modes) if ((await mode(m)) !== 0) failed.push(m);
} finally {
  fake.close();
  fake.closeAllConnections();
}
console.log(failed.length ? `\nfailed: ${failed.join(", ")}` : `\npassed: ${modes.join(", ")}`);
process.exit(failed.length ? 1 : 0);
