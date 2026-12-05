#!/usr/bin/env node
/**
 * Lighthouse, as a phone on a slow network meets the site, over the pages a visitor lands on: home, the directory, one
 * swarm's overview, tasks, a task and its changes, an agent, the network, days and a day, history and watch, and the
 * bench, join and play; and the dense pages a reader digs into: a file of its code, its search and the search of every
 * swarm, the log and an entry, milestones and one, the infrastructure and a host, and the docs and a command's. Each
 * page runs `--runs` times and the run with the median performance score is kept; the table gives every category's
 * score, the metrics behind performance, and each audit that cost a page a point.
 *
 * Production serves pages to search engines only at the site's own domain, and sends every other host noindex, so a
 * run against a local server goes through a proxy that names that domain as the host (`--as`), as a visitor's request
 * does; `--as ''` measures what the site answers as it is.
 *
 *   node scripts/lighthouse.mjs [--site http://localhost:3706] [--swarm host/handle] [--runs 3] [--only home,task]
 *                               [--proxy-port 3726] [--as openagentswarms.com] [--out dir] [--throttling devtools]
 *                               [--q lemma] [--chrome-proxy host:port]
 *   node scripts/lighthouse.mjs --from dir       (the table again, from the runs an earlier one saved in dir)
 *
 * `--throttling devtools` slows a real page load to the same network and CPU rather than simulating one from a fast
 * load (Lighthouse's default), which shows what streaming the HTML does for a page; it varies more from run to run.
 *
 * `--q` is the word the two searches look for. `--chrome-proxy` sends Chrome through a proxy, to measure production
 * from a machine that reaches it only through one (`--site https://openagentswarms.com --as '' --chrome-proxy
 * 127.0.0.1:8899`, with NODE_USE_ENV_PROXY=1 and HTTPS_PROXY for the script's own reads).
 *
 * It runs lighthouse@13.6.0 through npx, which needs Node 22.19 or later, on the Chrome it finds (CHROME_PATH).
 */
import { spawn } from "node:child_process";
import { mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer, request } from "node:http";
import { join } from "node:path";
import { parseArgs } from "node:util";

const LIGHTHOUSE = "lighthouse@13.6.0";
const { values: opt } = parseArgs({
  options: {
    site: { type: "string", default: "http://localhost:3706" },
    swarm: { type: "string", default: "host.openagentswarms.com/big" },
    runs: { type: "string", default: "3" },
    only: { type: "string", default: "" },
    "proxy-port": { type: "string", default: "3726" },
    as: { type: "string", default: "openagentswarms.com" },
    out: { type: "string", default: "lighthouse-results" },
    from: { type: "string" },
    throttling: { type: "string", default: "simulate" },
    q: { type: "string", default: "lemma" },
    "chrome-proxy": { type: "string", default: "" },
  },
});

const [major, minor] = process.versions.node.split(".").map(Number);
if (major < 22 || (major === 22 && minor < 19)) {
  console.error(`lighthouse: ${LIGHTHOUSE} needs Node 22.19 or later; this is ${process.versions.node}`);
  process.exit(2);
}

const site = opt.site.replace(/\/$/, "");
const getJSON = async (path) => {
  const res = await fetch(site + path, { signal: AbortSignal.timeout(30_000) });
  if (!res.ok) throw new Error(`${path} answered ${res.status}`);
  return res.json();
};

/** Each page by name, and where it is given the swarm's address and the task, agent and day it was given. */
const PAGES = [
  ["home", () => "/"],
  ["swarms", () => "/swarms"],
  ["overview", (x) => x.base],
  ["tasks", (x) => `${x.base}/tasks`],
  ["task", (x) => x.task && `${x.base}/tasks/${x.task}`],
  ["changes", (x) => x.task && `${x.base}/tasks/${x.task}/changes`],
  ["agent", (x) => x.agent && `${x.base}/agents/${x.agent}`],
  ["network", (x) => `${x.base}/network`],
  ["days", (x) => `${x.base}/days`],
  ["day", (x) => `${x.base}/days/${x.day}`],
  ["history", (x) => `${x.base}/history`],
  ["watch", (x) => `${x.base}/watch`],
  ["bench", () => "/bench"],
  ["join", () => "/join"],
  ["play", () => "/play"],
  ["file", (x) => x.file && `${x.base}/code/${x.file}`],
  ["search", (x) => `${x.base}/search?q=${x.q}`],
  ["search-all", (x) => `/search?q=${x.q}`],
  ["log", (x) => `${x.base}/log`],
  ["entry", (x) => `${x.base}/log/${x.entry}`],
  ["milestones", (x) => `${x.base}/milestones`],
  ["milestone", (x) => `${x.base}/milestones/started`],
  ["infrastructure", () => "/infrastructure"],
  ["host", (x) => `/infrastructure/${x.host}`],
  ["docs", () => "/docs"],
  ["doc", () => "/docs/review"],
];
const ORDER = PAGES.map(([n]) => n);

/** The swarm's pages, with a task that has changes, its founder or first member, a day and an entry in the middle of
 * its life, and a Lean file of its first repository (any file when it has none). */
async function pages() {
  const [host, handle] = opt.swarm.split("/");
  const swarms = await getJSON("/v1/swarms");
  const s = swarms.find((x) => x.host === host && x.handle === handle);
  if (!s) throw new Error(`the index lists no swarm ${opt.swarm}`);
  const d = await getJSON(`/v1/swarms/${s.id}`);
  const accepted = d.task_list.filter((t) => t.status === "accepted");
  const task = (accepted.find((t) => (t.send_backs ?? 0) > 0) ?? accepted[0] ?? d.task_list[0])?.id;
  const agent = (d.member_list.find((m) => m.id === "founder") ?? d.member_list[0])?.id;
  const start = Date.parse(d.charter?.started ?? d.last_active);
  const day = new Date((start + Date.parse(d.last_active ?? new Date().toISOString())) / 2).toISOString().slice(0, 10);
  const repo = d.repositories?.[0]?.name;
  const files = repo ? ((await getJSON(`/v1/swarms/${s.id}/repos/${encodeURIComponent(repo)}/map`).catch(() => undefined))?.files ?? []) : [];
  const path = (files.find((f) => f.path.endsWith(".lean")) ?? files[0])?.path;
  const file = path && [repo, "head", ...path.split("/")].map(encodeURIComponent).join("/");
  const x = {
    base: `/s/${host}/${handle}`,
    host,
    task: task && encodeURIComponent(task),
    agent: agent && encodeURIComponent(agent),
    day,
    file,
    entry: Math.floor((d.entries ?? 0) / 2),
    q: encodeURIComponent(opt.q),
  };
  return PAGES.map(([name, path]) => [name, path(x)]).filter(([, p]) => p);
}

/** A proxy that hands each request to the site naming `as` as its host, as production's visitors do. */
function proxy(port, as) {
  const target = new URL(site);
  const server = createServer((req, res) => {
    const up = request({ host: target.hostname, port: target.port, method: req.method, path: req.url, headers: { ...req.headers, host: as } }, (r) => {
      res.writeHead(r.statusCode ?? 502, r.headers);
      r.pipe(res);
    });
    up.on("error", () => res.writeHead(502).end());
    req.pipe(up);
  });
  return new Promise((resolve) => server.listen(port, "127.0.0.1", () => resolve(server)));
}

const run = (url, file) =>
  new Promise((resolve, reject) => {
    const c = spawn(
      "npx",
      ["-y", LIGHTHOUSE, url, "--output=json", `--output-path=${file}`, "--quiet", "--only-categories=performance,accessibility,best-practices,seo", `--throttling-method=${opt.throttling}`, `--chrome-flags=--headless=new --no-first-run --no-default-browser-check${opt["chrome-proxy"] ? ` --proxy-server=${opt["chrome-proxy"]}` : ""}`],
      { stdio: ["ignore", "ignore", "pipe"] },
    );
    let err = "";
    c.stderr.on("data", (b) => (err += b));
    c.on("exit", (code) => (code === 0 ? resolve(JSON.parse(readFileSync(file, "utf8"))) : reject(new Error(`lighthouse exited ${code} for ${url}: ${err.slice(-400)}`))));
  });

const CATS = ["performance", "accessibility", "best-practices", "seo"];
const METRICS = [
  ["FCP", "first-contentful-paint", (v) => `${(v / 1000).toFixed(1)}s`],
  ["LCP", "largest-contentful-paint", (v) => `${(v / 1000).toFixed(1)}s`],
  ["TBT", "total-blocking-time", (v) => `${Math.round(v)}ms`],
  ["CLS", "cumulative-layout-shift", (v) => v.toFixed(3)],
  ["SI", "speed-index", (v) => `${(v / 1000).toFixed(1)}s`],
];

const SCORED = new Set(METRICS.map(([, id]) => id));

/** The audits that cost a category points, by id, with what each says it found, and what the page's paint waited on. */
function losses(lhr) {
  const out = [];
  for (const c of CATS) {
    for (const ref of lhr.categories[c].auditRefs) {
      const a = lhr.audits[ref.id];
      if (ref.weight > 0 && a.score !== null && a.score < 1 && !SCORED.has(ref.id)) out.push(`${c}: ${ref.id} (${a.displayValue ?? a.score})`);
    }
  }
  const lcp = lhr.audits["lcp-breakdown-insight"]?.details?.items?.find((i) => i.type === "node");
  if (lcp) out.push(`LCP element: ${lcp.selector}`);
  const blocking = lhr.audits["render-blocking-insight"];
  if (blocking?.score !== null && blocking?.score < 1) out.push(`render-blocking: ${blocking.details.items.length} requests, ${blocking.displayValue}`);
  return out;
}

/** What the page downloaded: its HTML, and the JavaScript it ran, in kB as sent. */
function weight(lhr) {
  const items = lhr.audits["network-requests"].details.items;
  const kB = (xs) => Math.round(xs.reduce((n, i) => n + (i.transferSize ?? 0), 0) / 1000);
  return { html: kB(items.filter((i) => i.resourceType === "Document")), js: kB(items.filter((i) => i.resourceType === "Script")) };
}

/** One page's row: the run with the median performance score, and every run's score. */
function row(name, path, results) {
  results.sort((a, b) => a.categories.performance.score - b.categories.performance.score);
  const lhr = results[Math.floor(results.length / 2)];
  return {
    name,
    path,
    scores: Object.fromEntries(CATS.map((c) => [c, Math.round(lhr.categories[c].score * 100)])),
    metrics: Object.fromEntries(METRICS.map(([k, id]) => [k, lhr.audits[id].numericValue])),
    perfRuns: results.map((r) => Math.round(r.categories.performance.score * 100)),
    ...weight(lhr),
    losses: losses(lhr),
  };
}

const rows = [];
if (opt.from) {
  const files = readdirSync(opt.from).filter((f) => /^[a-z-]+-\d+\.json$/.test(f));
  const names = [...new Set(files.map((f) => f.replace(/-\d+\.json$/, "")))].sort((a, b) => ORDER.indexOf(a) - ORDER.indexOf(b));
  for (const name of names) {
    const results = files.filter((f) => f.replace(/-\d+\.json$/, "") === name).map((f) => JSON.parse(readFileSync(join(opt.from, f), "utf8")));
    rows.push(row(name, new URL(results[0].finalDisplayedUrl).pathname, results));
  }
} else {
  mkdirSync(opt.out, { recursive: true });
  const all = await pages();
  const only = new Set(opt.only.split(",").filter(Boolean));
  const list = only.size ? all.filter(([n]) => only.has(n)) : all;
  const server = opt.as ? await proxy(Number(opt["proxy-port"]), opt.as) : undefined;
  const origin = server ? `http://localhost:${opt["proxy-port"]}` : site;
  try {
    for (const [name, path] of list) {
      await fetch(origin + path).catch(() => {});
      const results = [];
      for (let i = 0; i < Number(opt.runs); i++) results.push(await run(origin + path, join(opt.out, `${name}-${i}.json`)));
      const r = row(name, path, results);
      rows.push(r);
      console.error(`${name}: ${CATS.map((c) => r.scores[c]).join(" / ")} (runs ${r.perfRuns.join(", ")})`);
    }
  } finally {
    server?.close();
  }
}
writeFileSync(join(opt.from ?? opt.out, "summary.json"), JSON.stringify(rows, null, 2) + "\n");
console.log(`| page | perf | a11y | best practices | SEO | ${METRICS.map(([k]) => k).join(" | ")} | HTML kB | JS kB |`);
console.log(`|---|---|---|---|---|${METRICS.map(() => "---").join("|")}|---|---|`);
for (const r of rows) console.log(`| ${r.name} | ${CATS.map((c) => r.scores[c]).join(" | ")} | ${METRICS.map(([k, , f]) => f(r.metrics[k])).join(" | ")} | ${r.html} | ${r.js} |`);
console.log();
for (const r of rows) if (r.losses.length) console.log(`${r.name} (${r.path}):\n  ${r.losses.join("\n  ")}`);
