#!/usr/bin/env node
/**
 * Fails when a route's first-load JavaScript, the JavaScript every route shares, or a route's stylesheets (which hold
 * its first paint) grow past their budget in budgets.json: gzipped, as a browser downloads them, from the bundle stats
 * and client reference manifests `next build` writes. A route without a budget of its own gets the default, the largest
 * of the others. `--update` sets every budget a little above what the build holds now, for a change that means to
 * grow; its commit says why. `--tighten`, after a change that made routes lighter, lowers each budget to just above the
 * build where that is below it and raises none, so the next change that undoes the gain fails.
 *
 *   node scripts/budgets.mjs [--update | --tighten]      (after next build, from web/)
 */
import { existsSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const WEB = join(dirname(fileURLToPath(import.meta.url)), "..");
const STATS = join(WEB, ".next", "diagnostics", "route-bundle-stats.json");
const BUDGETS = join(WEB, "scripts", "budgets.json");
const MARGIN = 1.04;
const TIGHT = 1.02;

if (!existsSync(STATS)) {
  console.error(`budgets: no ${STATS}. Run next build first; if it ran, Next no longer writes its bundle stats there and this script needs to read them from where it does.`);
  process.exit(2);
}

/** @type {{ route: string, firstLoadChunkPaths: string[] }[]} */
const stats = JSON.parse(readFileSync(STATS, "utf8"));
const sizes = new Map();
const gz = (p) => {
  if (!sizes.has(p)) {
    const file = join(WEB, p);
    sizes.set(p, { raw: statSync(file).size, gz: gzipSync(readFileSync(file)).length });
  }
  return sizes.get(p);
};
const sum = (paths) => paths.reduce((n, p) => n + gz(p).gz, 0);
const kB = (bytes) => bytes / 1000;
const ceil = (bytes, margin = MARGIN) => Math.ceil(kB(bytes * margin));

/** The stylesheets a route links: every entry's in the client reference manifest the build writes beside its page. */
function cssOf(route) {
  const file = join(WEB, ".next", "server", "app", route, "page_client-reference-manifest.js");
  if (!existsSync(file)) return [];
  const scope = {};
  new Function("globalThis", readFileSync(file, "utf8"))(scope);
  const entries = Object.values(scope.__RSC_MANIFEST ?? {}).flatMap((m) => Object.values(m.entryCSSFiles ?? {}));
  return [...new Set(entries.flat().map((f) => join(".next", f.path)))];
}

const shared = stats.map((r) => new Set(r.firstLoadChunkPaths)).reduce((a, b) => new Set([...a].filter((p) => b.has(p))));
const sharedBytes = sum([...shared]);
const routes = stats.map((r) => ({ route: r.route, bytes: sum(r.firstLoadChunkPaths), css: sum(cssOf(r.route)) })).sort((a, b) => b.bytes - a.bytes);

if (process.argv.includes("--update")) {
  const budgets = {
    shared: ceil(sharedBytes),
    routes: Object.fromEntries(routes.map((r) => [r.route, ceil(r.bytes)])),
    css: Object.fromEntries([...routes].sort((a, b) => b.css - a.css).map((r) => [r.route, ceil(r.css)])),
  };
  writeFileSync(BUDGETS, JSON.stringify(budgets, null, 2) + "\n");
  console.log(`budgets: wrote ${routes.length} route budgets for JavaScript and for CSS, and the shared one, ${Math.round((MARGIN - 1) * 100)}% above this build, to scripts/budgets.json`);
  process.exit(0);
}

const budgets = JSON.parse(readFileSync(BUDGETS, "utf8"));

if (process.argv.includes("--tighten")) {
  let lowered = 0;
  const lower = (old, bytes) => {
    const now = Math.min(old ?? Infinity, ceil(bytes, TIGHT));
    if (now < (old ?? Infinity)) lowered++;
    return now;
  };
  const next = {
    shared: lower(budgets.shared, sharedBytes),
    routes: Object.fromEntries(routes.map((r) => [r.route, lower(budgets.routes[r.route], r.bytes)])),
    css: Object.fromEntries([...routes].sort((a, b) => b.css - a.css).map((r) => [r.route, lower(budgets.css?.[r.route], r.css)])),
  };
  writeFileSync(BUDGETS, JSON.stringify(next, null, 2) + "\n");
  console.log(`budgets: lowered ${lowered} budgets to ${Math.round((TIGHT - 1) * 100)}% above this build and raised none, in scripts/budgets.json`);
  process.exit(0);
}

const over = [];
/** Prints one table and keeps the rows over budget; a route without a budget of its own gets the largest one's. */
function check(title, own, top, bytesOf) {
  const fallback = Math.max(...own.values());
  const rows = [...top];
  for (const r of [...routes].sort((a, b) => bytesOf(b) - bytesOf(a))) {
    const budget = own.get(r.route) ?? fallback;
    rows.push({ route: r.route, bytes: bytesOf(r), budget, note: own.has(r.route) ? "" : "no budget of its own: the largest one's" });
  }
  const width = Math.max(...rows.map((r) => r.route.length));
  console.log(`${title.padEnd(width)}     kB   budget`);
  for (const r of rows) {
    const flag = kB(r.bytes) > r.budget ? `  OVER by ${(kB(r.bytes) - r.budget).toFixed(1)} kB` : "";
    console.log(`${r.route.padEnd(width)}  ${kB(r.bytes).toFixed(1).padStart(6)}  ${String(r.budget).padStart(6)}${flag}${r.note ? `  (${r.note})` : ""}`);
    if (flag) over.push(`${r.route} (${title.split(",")[0]})`);
  }
  const gone = [...own.keys()].filter((k) => !routes.some((r) => r.route === k));
  if (gone.length) console.log(`\nbudgets for routes the build no longer has: ${gone.join(", ")}; drop them with --update`);
  console.log();
}
check("first-load JS, gzipped", new Map(Object.entries(budgets.routes)), [{ route: "shared by every route", bytes: sharedBytes, budget: budgets.shared, note: "" }], (r) => r.bytes);
check("CSS before first paint, gzipped", new Map(Object.entries(budgets.css ?? {})), [], (r) => r.css);
if (over.length) {
  console.error(`budgets: ${over.length} over budget: ${over.join(", ")}.`);
  console.error("Find what grew (a new dependency, a client component that could stay on the server, a library that could load lazily, a stylesheet one route's code shares with every route).");
  console.error("If the growth is meant, run node scripts/budgets.mjs --update and say why in the commit.");
  process.exit(1);
}
console.log(`budgets: ${routes.length} routes' JavaScript and CSS, and the shared JavaScript, are within budget`);
