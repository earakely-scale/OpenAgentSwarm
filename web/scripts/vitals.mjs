#!/usr/bin/env node
/**
 * Real visitors' Core Web Vitals by page, from what /api/vitals wrote to the site's log: its `web-vital {...}` lines,
 * read from a log export in whatever form it comes (Vercel's JSON or CSV download, `vercel logs` output, a drain's
 * JSON lines, or the lines themselves). Each path is grouped under the route it is, from app/'s folders, and each
 * metric summarised as Chrome's field data is: its 75th percentile and the share of loads rated good. Then, per route,
 * what the slow ones had in common: the element that painted last, the one that was slow to answer, the one that moved.
 *
 *   node scripts/vitals.mjs <export ...> [--day YYYY-MM-DD] [--by route|path] [--min N]     (- reads stdin)
 *
 * --day keeps one UTC day (default: everything in the export), --by path groups by the path itself, --min leaves out a
 * page with fewer loads than N (1).
 */
import { readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

const MARK = "web-vital ";
const NAMES = ["LCP", "INP", "CLS", "FCP", "TTFB"];
const CAUSE = { LCP: ["renderDelay", "loadDelay", "loadTime", "ttfb"], INP: ["inputDelay", "processing", "presentation", "scriptTime"], CLS: ["at"] };

const { values: opt, positionals } = parseArgs({
  allowPositionals: true,
  options: { day: { type: "string" }, by: { type: "string", default: "route" }, min: { type: "string", default: "1" } },
});
if (!positionals.length) {
  console.error("vitals: name a log export to read, or - for stdin");
  process.exit(2);
}

/** Every route the app serves a page at, most specific first, as a pattern over paths. */
function routes() {
  const app = join(dirname(fileURLToPath(import.meta.url)), "..", "app");
  const out = [];
  const walk = (dir, segs) => {
    for (const e of readdirSync(dir)) {
      const p = join(dir, e);
      if (statSync(p).isDirectory()) walk(p, /^\(.*\)$/.test(e) ? segs : [...segs, e]);
      else if (e === "page.tsx") out.push(segs);
    }
  };
  walk(app, []);
  const part = (s) => (/^\[\[\.\.\..+\]\]$/.test(s) ? "(?:/.*)?" : /^\[\.\.\..+\]$/.test(s) ? "/.+" : /^\[.+\]$/.test(s) ? "/[^/]+" : `/${s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`);
  return out
    .map((segs) => ({ name: `/${segs.join("/")}`, re: new RegExp(`^${segs.map(part).join("") || "/"}/?$`), fixed: segs.filter((s) => !s.startsWith("[")).length }))
    .sort((a, b) => b.fixed - a.fixed);
}

/** The JSON object that starts at text[i], by its braces, outside its strings. */
function objectAt(text, i) {
  let depth = 0;
  let str = false;
  for (let j = i; j < text.length; j++) {
    const c = text[j];
    if (str) {
      if (c === "\\") j++;
      else if (c === '"') str = false;
    } else if (c === '"') str = true;
    else if (c === "{") depth++;
    else if (c === "}" && --depth === 0) return text.slice(i, j + 1);
  }
  return undefined;
}

/** The reports in one piece of text: a log line, a CSV row (its quotes doubled) or a string inside a JSON record. */
function* reportsIn(text) {
  for (let at = text.indexOf(MARK); at >= 0; at = text.indexOf(MARK, at + MARK.length)) {
    let rest = text.slice(at + MARK.length);
    if (rest.startsWith('{""')) rest = rest.replaceAll('""', '"');
    const obj = rest.startsWith("{") ? objectAt(rest, 0) : undefined;
    if (!obj) continue;
    try {
      const r = JSON.parse(obj);
      if (r && NAMES.includes(r.name) && typeof r.value === "number" && typeof r.path === "string") yield r;
    } catch {}
  }
}

function* strings(v) {
  if (typeof v === "string") yield v;
  else if (Array.isArray(v)) for (const x of v) yield* strings(x);
  else if (v && typeof v === "object") for (const x of Object.values(v)) yield* strings(x);
}

/** The reports in one record of an export, each once however many of its fields repeat the line. */
function inRecord(record) {
  const seen = new Map();
  for (const s of strings(record)) for (const r of reportsIn(s)) seen.set(JSON.stringify(r), r);
  return [...seen.values()];
}

/** Every report in an export: a JSON array of records, or a record or a log line a line. */
function read(text) {
  const trimmed = text.trim();
  if (trimmed.startsWith("[")) {
    try {
      return JSON.parse(trimmed).flatMap(inRecord);
    } catch {}
  }
  const out = [];
  for (const line of text.split("\n")) {
    if (!line.includes(MARK)) continue;
    let parsed;
    if (line.trimStart().startsWith("{")) {
      try {
        parsed = JSON.parse(line);
      } catch {}
    }
    out.push(...inRecord(parsed ?? line));
  }
  return out;
}

const p75 = (xs) => {
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.max(0, Math.ceil(s.length * 0.75) - 1)];
};
const median = (xs) => {
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.floor((s.length - 1) / 2)];
};
const show = (name, v) => (name === "CLS" ? v.toFixed(2) : v >= 1000 ? `${(v / 1000).toFixed(1)} s` : `${Math.round(v)} ms`);
const pct = (n, of) => `${Math.round((100 * n) / of)}%`;

const text = positionals.map((f) => readFileSync(f === "-" ? 0 : f, "utf8")).join("\n");
const all = read(text).filter((r) => !opt.day || String(r.at ?? "").startsWith(opt.day));
if (!all.length) {
  console.log(`No web-vital lines${opt.day ? ` on ${opt.day}` : ""} in ${positionals.join(", ")}.`);
  process.exit(0);
}
const table = routes();
const pageOf = (path) => (opt.by === "path" ? path : (table.find((r) => r.re.test(path))?.name ?? "(another path)"));

const pages = new Map();
for (const r of all) {
  const key = pageOf(r.path);
  if (!pages.has(key)) pages.set(key, new Map(NAMES.map((n) => [n, []])));
  pages.get(key).get(r.name).push(r);
}
const loads = (m) => Math.max(...NAMES.map((n) => m.get(n).length));
const rows = [...pages].filter(([, m]) => loads(m) >= Number(opt.min)).sort((a, b) => loads(b[1]) - loads(a[1]));
const days = [...new Set(all.map((r) => String(r.at ?? "").slice(0, 10)).filter(Boolean))].sort();

console.log(`# Core Web Vitals of real visitors${opt.day ? ` on ${opt.day}` : days.length ? `, ${days[0]}${days.length > 1 ? ` to ${days.at(-1)}` : ""}` : ""}`);
console.log(`\n${all.length} measurements from about ${[...pages.values()].reduce((n, m) => n + loads(m), 0)} page loads. Each cell is the 75th percentile, then the share rated good and how many measured it.\n`);
console.log(`| ${opt.by === "path" ? "path" : "page"} | loads | ${NAMES.join(" | ")} |`);
console.log(`|---|---:|${NAMES.map(() => "---").join("|")}|`);
for (const [page, m] of rows) {
  const cells = NAMES.map((n) => {
    const xs = m.get(n);
    if (!xs.length) return "";
    const good = xs.filter((r) => r.rating === "good").length;
    return `${show(n, p75(xs.map((r) => r.value)))}, ${pct(good, xs.length)} good (${xs.length})`;
  });
  console.log(`| ${page.replaceAll("|", "\\|")} | ${loads(m)} | ${cells.join(" | ")} |`);
}

const notes = [];
for (const [page, m] of rows) {
  for (const n of ["LCP", "INP", "CLS"]) {
    const slow = m.get(n).filter((r) => r.rating !== "good");
    if (!slow.length) continue;
    const by = new Map();
    for (const r of slow) {
      const t = r.why?.target ?? "(no element named)";
      if (!by.has(t)) by.set(t, []);
      by.get(t).push(r);
    }
    const top = [...by].sort((a, b) => b[1].length - a[1].length).slice(0, 3);
    const parts = top.map(([t, rs]) => {
      const spent = CAUSE[n]
        .map((k) => [k, rs.map((r) => r.why?.[k]).filter((v) => typeof v === "number")])
        .filter(([, vs]) => vs.length)
        .map(([k, vs]) => `${k} ${show("LCP", median(vs))}`);
      return `\`${t}\` ×${rs.length}${spent.length ? ` (median ${spent.join(", ")})` : ""}`;
    });
    const scripts = new Map();
    for (const r of slow) if (r.why?.script) scripts.set(r.why.script, (scripts.get(r.why.script) ?? 0) + 1);
    const busiest = [...scripts].sort((a, b) => b[1] - a[1]).slice(0, 2).map(([sc, k]) => `\`${sc}\` ×${k}`);
    notes.push(`- ${page}, ${n} not good in ${slow.length} of ${m.get(n).length}: ${parts.join("; ")}${busiest.length ? `; the longest script: ${busiest.join(", ")}` : ""}`);
  }
}
if (notes.length) console.log(`\n## What the slow ones had in common\n\n${notes.join("\n")}`);
