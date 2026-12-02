#!/usr/bin/env node
/**
 * Checks the live site the way a visitor meets it: the main pages, one swarm's tabs, one of its days, a task with its
 * changes and an agent found from the sitemap, and the JSON the pages poll. A page fails when it doesn't answer 200
 * after redirects, isn't what it should be (HTML, XML, JSON), or shows the swarm outage message. Each page gets three
 * tries, 15 s apart, so a single slow answer isn't an alarm.
 *
 *   node scripts/monitor.mjs [base]        (https://openagentswarms.com, or MONITOR_BASE)
 *
 * Prints a Markdown report, writes it to MONITOR_REPORT when set, and exits 1 when anything fails.
 */
import { writeFileSync } from "node:fs";

const BASE = (process.argv[2] ?? process.env.MONITOR_BASE ?? "https://openagentswarms.com").replace(/\/$/, "");
const TRIES = Number(process.env.MONITOR_TRIES ?? 3);
const GAP_MS = Number(process.env.MONITOR_GAP_MS ?? 15_000);
const TIMEOUT_MS = 20_000;
const OUTAGE = "can&#x27;t be read right now";

const html = (body) => (body.includes("</html>") ? (body.includes(OUTAGE) ? "shows the outage message" : "") : "isn't a whole page");
const xml = (body) => (/^\s*<\?xml|^\s*<(urlset|sitemapindex|rss|feed)\b/.test(body) ? "" : "isn't XML");
const json = (body) => {
  try {
    const v = JSON.parse(body);
    return v && typeof v === "object" && !Array.isArray(v) && "error" in v ? `answers an error: ${String(v.error).slice(0, 120)}` : "";
  } catch {
    return "isn't JSON";
  }
};
const image = (_body, type) => (/^image\//.test(type) ? "" : `isn't an image (${type || "no type"})`);

/** One page: its status after redirects and what its body says, or why it couldn't be read. */
async function probe(path, check) {
  const started = Date.now();
  try {
    const res = await fetch(BASE + path, { redirect: "follow", signal: AbortSignal.timeout(TIMEOUT_MS), headers: { "User-Agent": "oas-site-monitor" } });
    const type = res.headers.get("content-type") ?? "";
    const body = check === image ? "" : await res.text();
    const ms = Date.now() - started;
    if (res.status !== 200) return { ok: false, ms, why: `answered ${res.status}` };
    const why = check(body, type);
    return { ok: !why, ms, why };
  } catch (e) {
    return { ok: false, ms: Date.now() - started, why: e instanceof Error ? e.message : String(e) };
  }
}

async function settle(path, check) {
  let last;
  for (let i = 0; i < TRIES; i++) {
    last = await probe(path, check);
    if (last.ok) return { path, ...last, tries: i + 1 };
    if (i + 1 < TRIES) await new Promise((r) => setTimeout(r, GAP_MS));
  }
  return { path, ...last, tries: TRIES };
}

/** The addresses a sitemap lists, following a sitemap index into its first few sitemaps. */
async function listed(url, depth = 0) {
  const res = await fetch(url, { signal: AbortSignal.timeout(TIMEOUT_MS) });
  const text = await res.text();
  const locs = [...text.matchAll(/<loc>([^<]+)<\/loc>/g)].map((m) => m[1]);
  if (depth > 0 || !/<sitemapindex\b/.test(text)) return locs.map((l) => new URL(l).pathname);
  const pages = await Promise.all(locs.slice(0, 6).map((l) => listed(l, depth + 1).catch(() => [])));
  return pages.flat();
}

/** A swarm, one of its days, tasks and agents, as the sitemap lists them, so the check follows whatever is live. */
async function discover() {
  const out = { swarm: undefined, day: undefined, task: undefined, agent: undefined };
  try {
    const locs = await listed(`${BASE}/sitemap.xml`);
    out.swarm = locs.find((p) => /^\/s\/[^/]+\/[^/]+$/.test(p));
    if (out.swarm) {
      out.day = locs.find((p) => p.startsWith(`${out.swarm}/days/`) && p.split("/").length === 6);
      out.task = locs.find((p) => p.startsWith(`${out.swarm}/tasks/`) && p.split("/").length === 6);
      out.agent = locs.find((p) => p.startsWith(`${out.swarm}/agents/`) && p.split("/").length === 6);
    }
  } catch {}
  return out;
}

const found = await discover();
const pages = [
  ["/", html],
  ["/swarms", html],
  ["/join", html],
  ["/play", html],
  ["/bench", html],
  ["/this-week", html],
  ["/sitemap.xml", xml],
  ["/robots.txt", (b) => (b.includes("Sitemap") ? "" : "has no Sitemap line")],
  ["/sw.js", (b) => (b.includes("service worker") ? "" : "isn't the service worker")],
  ["/app.webmanifest", json],
  ["/watch-last", html],
  ["/status", html],
  ["/api/status", json],
  ["/api/galaxy", json],
  ["/api/live", json],
  ["/opengraph-image", image],
];
if (found.swarm) {
  for (const tab of ["", "/tasks", "/agents", "/network", "/code", "/plans", "/history", "/days", "/progress", "/talk", "/governance", "/integrity", "/watch"]) pages.push([found.swarm + tab, html]);
  pages.push([`${found.swarm}/feed.xml`, xml], [`${found.swarm}/opengraph-image`, image]);
  if (found.day) pages.push([found.day, html]);
  if (found.task) pages.push([found.task, html], [`${found.task}/changes`, html]);
  if (found.agent) pages.push([found.agent, html]);
}

const results = await Promise.all(pages.map(([p, c]) => settle(p, c)));
const failed = results.filter((r) => !r.ok);
const at = new Date().toISOString().replace(/\.\d+Z$/, "Z");
const lines = [
  failed.length ? `**${failed.length} of ${results.length} checks fail** on ${BASE} at ${at}.` : `All ${results.length} checks pass on ${BASE} at ${at}.`,
  "",
  ...(found.swarm ? [] : ["The sitemap lists no swarm, so no swarm page was checked.", ""]),
  "| Page | Result | Time | Tries |",
  "|---|---|---|---|",
  ...[...failed, ...results.filter((r) => r.ok)].map((r) => `| \`${r.path}\` | ${r.ok ? "ok" : r.why.replaceAll("|", "\\|")} | ${r.ms} ms | ${r.tries} |`),
];
const report = lines.join("\n");
console.log(report);
if (process.env.MONITOR_REPORT) writeFileSync(process.env.MONITOR_REPORT, report + "\n");
process.exit(failed.length || !found.swarm ? 1 : 0);
