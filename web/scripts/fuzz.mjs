#!/usr/bin/env node
/**
 * Hostile requests against a production build of the site on the fake index (e2e/fake-index.mjs and its fake host):
 * every /api route, the host pass-through and the other route handlers (badges, oEmbed, feeds, sitemaps, open data,
 * security.txt), with values too large, in other scripts, with path traversal, encoded slashes and malformed percent
 * escapes, numbers out of range, parameters repeated and left out, the wrong methods and odd headers, and some pages
 * with hostile addresses. Each answer must be one of the statuses its route documents (README's inventory), never a
 * 500, within its time and size, typed, nosniff, and never an HTML, SVG or XML body holding a hostile value as it was
 * sent. It also proves the limits: one visitor past its share, and every visitor past the route's, are told to wait.
 *
 *   node scripts/fuzz.mjs [--build]            (from web/; builds when there's no build against the fake index)
 *
 * FUZZ_PORT (3200) is the site's port and FAKE_INDEX_PORT (8200) the fake index's. Requests go out raw (node:http), so
 * a path reaches the site as written, `..` and all. Each case names its own visitor (x-real-ip, which a local server
 * takes as given), so one case's spending doesn't turn the next away, except where a case is about the limits.
 */
import { spawn } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { request } from "node:http";
import { connect } from "node:net";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { brotliDecompressSync, gunzipSync, inflateSync } from "node:zlib";
import { HOST, serve } from "../e2e/fake-index.mjs";

const WEB = join(dirname(fileURLToPath(import.meta.url)), "..");
const NEXT = join(WEB, "node_modules", ".bin", "next");
const PORT = Number(process.env.FUZZ_PORT ?? 3200);
const FAKE = Number(process.env.FAKE_INDEX_PORT ?? 8200);
const INDEX = `http://127.0.0.1:${FAKE}`;
const ENV = {
  OAS_INDEX_URL: INDEX,
  OAS_HOST_URLS: `${HOST}=${INDEX}/_host`,
  OAS_GITHUB_API: `${INDEX}/_github`,
  NEXT_TELEMETRY_DISABLED: "1",
};
/** The most one answer may take and hold. The host pass-through's largest is 4 MiB of entries. */
const MAX_MS = 10_000;
const MAX_BYTES = 6 << 20;
const PARALLEL = 8;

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
    c.once("connect", () => (c.destroy(), reject(new Error(`something already listens on 127.0.0.1:${port}; stop it, or set FUZZ_PORT`))));
    c.once("error", () => resolve());
  });

const UNZIP = { br: brotliDecompressSync, gzip: gunzipSync, deflate: inflateSync };

/** One raw request: the path as written, the headers as given, the body as given (a stream of `chunks` for a chunked
 * one). Resolves with the status, headers, body (decompressed) and time, or the error that ended it. */
function send({ method = "GET", path, headers = {}, body, chunks }) {
  return new Promise((resolve) => {
    const t = performance.now();
    const req = request({ host: "127.0.0.1", port: PORT, method, path, headers, timeout: MAX_MS + 2000 }, (res) => {
      const parts = [];
      let n = 0;
      res.on("data", (b) => {
        n += b.length;
        if (n <= MAX_BYTES) parts.push(b);
      });
      res.on("end", () => {
        const raw = Buffer.concat(parts);
        const unzip = UNZIP[res.headers["content-encoding"]];
        resolve({ status: res.statusCode, headers: res.headers, body: unzip && n <= MAX_BYTES ? unzip(raw) : raw, bytes: n, ms: performance.now() - t });
      });
      res.on("error", (e) => resolve({ error: String(e), ms: performance.now() - t }));
    });
    req.on("timeout", () => req.destroy(new Error("timed out")));
    req.on("error", (e) => resolve({ error: String(e), ms: performance.now() - t }));
    if (chunks) {
      let i = 0;
      const next = () => {
        if (i++ >= chunks.count || req.destroyed) return req.end();
        req.write(chunks.chunk, next);
      };
      next();
    } else req.end(body);
  });
}

const enc = encodeURIComponent;
/** Values a hostile client sends, as they go in a query (encoded once) or a path segment. */
const XSS = ['<script>alert(1)</script>', '"><svg onload=alert(1)>', "'><img src=x onerror=alert(1)>", "</title><script>alert(1)</script>", "javascript:alert(1)"];
const VALUES = [
  ...XSS,
  "a".repeat(5000),
  "Доказать гипотезу",
  "وكيل",
  "🙂🙂🙂",
  "\u202e\u2066evil\u2069",
  "\u0000",
  "\r\nSet-Cookie: x=1",
  "../../../../etc/passwd",
  "..%2f..%2fetc",
  "%2e%2e%2f",
  "\\..\\..\\windows",
  "a/b",
  "%",
  "{{7*7}}${7*7}",
  "constructor",
  "__proto__",
  "-1",
  "1e309",
  "99999999999999999999999",
  "NaN",
  "0x10",
  " 1",
  "",
];
/** Raw query values that aren't valid percent-encoding, sent as written. */
const RAW_QUERY = ["%E0%A4%A", "%FF", "%", "%%", "%u0041", "%C0%AF", "%ED%A0%80"];
/** Raw path segments a router must not choke on. */
const RAW_SEGMENTS = ["%E0%A4%A", "%FF", "%", "%25E0%25A4%25A", "%2F", "%252F", "%5C", "..", "%2e%2e", "..%2f..", "%00", "a%20b", "%C0%AF", "x".repeat(3000)];

/** A query string of these pairs, as written. */
const q = (pairs) => "?" + pairs.map(([k, v]) => `${k}=${v}`).join("&");

async function main() {
  const fake = await serve(FAKE);
  const big = await (await fetch(`${INDEX}/v1/lookup?host=${HOST}&handle=big`)).json();
  const id = big.id;
  const agent = big.member_list.find((m) => /^[a-z]/.test(m.id) && m.id !== "founder").id;
  const repo = big.repositories[0].name;
  const head = big.repositories[0].head;
  const file = (await (await fetch(`${INDEX}/v1/swarms/${id}/repos/${enc(repo)}/paths`)).json())[0];

  const manifest = join(WEB, ".next", "routes-manifest.json");
  const built = existsSync(manifest) && readFileSync(manifest, "utf8").includes(INDEX) && existsSync(join(WEB, ".next", "BUILD_ID"));
  if (process.argv.includes("--build") || !built) {
    console.log(`fuzz: building the site against the fake index at ${INDEX}`);
    const b = await run(NEXT, ["build"], ENV);
    if (b.code !== 0) throw new Error(`the build failed:\n${b.log.slice(-4000)}`);
  }
  await vacant(PORT);
  const server = spawn(NEXT, ["start", "-p", String(PORT), "-H", "127.0.0.1"], { cwd: WEB, env: { ...process.env, ...ENV }, stdio: ["ignore", "pipe", "pipe"] });
  children.add(server);
  let log = "";
  server.stdout.on("data", (b) => (log += b));
  server.stderr.on("data", (b) => (log += b));
  for (let i = 0; ; i++) {
    if (i > 240) throw new Error("the site didn't start");
    if ((await send({ path: "/robots.txt" })).status === 200) break;
    await new Promise((r) => setTimeout(r, 250));
  }

  const B = `/s/${HOST}/big`;
  /** Each route: its address with hostile values put in, and the statuses its inventory documents. */
  const ROUTES = [
    { name: "/api/live", ok: [200, 400, 429], vary: (v) => [`/api/live${q([["swarm", v]])}`] },
    { name: "/api/events", ok: [200, 400, 429], vary: (v) => [`/api/events${q([["swarm", v]])}`, `/api/events${q([["limit", v]])}`, `/api/events${q([["swarm", id], ["limit", v]])}`] },
    { name: "/api/arrival", ok: [200, 429], vary: (v) => [`/api/arrival${q([["swarm", id], ["agent", v]])}`, `/api/arrival${q([["swarm", v], ["agent", "cc-x"]])}`] },
    {
      name: "/api/blob",
      ok: [200, 429],
      vary: (v) => [`/api/blob${q([["swarm", id], ["repo", enc(repo)], ["ref", head], ["path", v]])}`, `/api/blob${q([["swarm", id], ["repo", v], ["ref", head], ["path", enc(file)]])}`, `/api/blob${q([["swarm", v], ["repo", enc(repo)], ["ref", v], ["path", enc(file)]])}`],
    },
    {
      name: "/api/diff",
      ok: [200, 429],
      vary: (v) => [`/api/diff${q([["swarm", id], ["task", v]])}`, `/api/diff${q([["swarm", id], ["repo", enc(repo)], ["to", v]])}`, `/api/diff${q([["swarm", id], ["repo", v], ["from", v], ["to", head]])}`],
    },
    { name: "/api/embed", ok: [200, 404, 429], vary: (v) => [`/api/embed${q([["host", v], ["handle", "big"]])}`, `/api/embed${q([["host", HOST], ["handle", v]])}`] },
    { name: "/api/galaxy", ok: [200], vary: (v) => [`/api/galaxy${q([["x", v]])}`] },
    {
      name: "/api/find",
      ok: [200],
      vary: (v) => [`/api/find${q([["q", v]])}`, `/api/find${q([["q", "lemma"], ["in", v]])}`, `/api/find${q([["q", "lemma"], ["in", `${HOST}/big`], ["kind", v], ["repo", v], ["path", v], ["lang", v], ["cursor", v]])}`],
    },
    {
      name: "/api/intel",
      ok: [200],
      vary: (v) => [`/api/intel${q([["op", v], ["in", `${HOST}/big`], ["repo", enc(repo)]])}`, `/api/intel${q([["op", "symbols"], ["in", `${HOST}/big`], ["repo", v], ["path", v]])}`, `/api/intel${q([["op", "references"], ["in", v], ["repo", enc(repo)], ["name", v], ["line", v], ["limit", v]])}`],
    },
    {
      name: "/api/provenance",
      ok: [200],
      vary: (v) => [`/api/provenance${q([["op", v], ["in", `${HOST}/big`], ["repo", enc(repo)]])}`, `/api/provenance${q([["op", "blame"], ["in", `${HOST}/big`], ["repo", enc(repo)], ["path", v], ["ref", v]])}`, `/api/provenance${q([["op", "owners"], ["in", v], ["repo", v]])}`],
    },
    { name: "/api/search", ok: [200, 429], vary: (v) => [`/api/search${q([["q", v]])}`, `/api/search${q([["q", "lemma"], ["in", v]])}`] },
    { name: "/api/me", ok: [200, 400, 429], vary: (v) => [`/api/me${q([["host", HOST], ["handle", "big"], ["agent", v]])}`, `/api/me${q([["host", v], ["handle", v]])}`, `/api/me${q([["host", HOST], ["handle", "big"], ["agent", enc(agent)], ["fresh", v]])}`] },
    {
      name: "/api/tasks",
      ok: [200, 400, 404, 429],
      vary: (v) => [`/api/tasks${q([["host", HOST], ["handle", "big"], ["offset", v]])}`, `/api/tasks${q([["host", HOST], ["handle", "big"], ["limit", v], ["view", v]])}`, `/api/tasks${q([["host", v], ["handle", v]])}`, `/api/tasks${q([["host", HOST], ["handle", "big"], ["status", v], ["q", v], ["starter", v]])}`],
    },
    { name: "/api/start/watch", ok: [200], vary: (v) => [`/api/start/watch${q([["host", v], ["handle", v]])}`] },
    { name: "/api/status", ok: [200], vary: (v) => [`/api/status${q([["x", v]])}`] },
    { name: "/api/status/history", ok: [200], vary: (v) => [`/api/status/history${q([["x", v]])}`] },
    {
      name: "/api/host",
      ok: [200, 400, 404, 413, 429],
      path: true,
      vary: (v) => [
        `/api/host/${enc(HOST)}/big/entries${q([["from", v], ["limit", "1"]])}`,
        `/api/host/${enc(HOST)}/big/entries${q([["from", "0"], ["limit", v]])}`,
        `/api/host/${enc(HOST)}/big/proof${q([["from", v], ["to", "2"]])}`,
        `/api/host/${enc(HOST)}/big/tile/${v}`,
        `/api/host/${v}/${v}/checkpoint`,
        `/api/host/${enc(HOST)}/big/checkpoint${q([["x", v]])}`,
      ],
    },
    { name: "/badge", ok: [200, 429], path: true, vary: (v) => [`/badge/${v}/big`, `/badge/${enc(HOST)}/${v}`, `/badge/${enc(HOST)}/big${q([["metric", v]])}`] },
    {
      name: "/oembed",
      ok: [200, 404, 429, 501],
      vary: (v) => [`/oembed${q([["url", v]])}`, `/oembed${q([["url", enc(`https://openagentswarms.com${B}`)], ["maxwidth", v], ["maxheight", v]])}`, `/oembed${q([["url", enc(`https://openagentswarms.com/s/${v}/${v}`)], ["format", v]])}`],
    },
    { name: "feeds", ok: [200], path: true, vary: (v) => [`${B}/tasks/${v}/feed.xml`, `${B}/agents/${v}/feed.xml`, `/s/${v}/big/feed.xml`] },
    { name: "sitemaps", ok: [200], path: true, vary: (v) => [`/sitemaps/s/${enc(HOST)}/big/${v}`, `/sitemaps/s/${v}/${v}/tasks.xml`] },
    { name: "open data", ok: [200], path: true, vary: (v) => [`/data/s/${enc(HOST)}/big/${v}`, `/data/s/${v}/big/tasks.csv`, `/data/schemas/${v}`] },
    { name: "pages", ok: [200], path: true, vary: (v) => [`${B}/tasks/${v}`, `${B}/agents/${v}`, `/s/${v}/${v}`, `${B}/code/${enc(repo)}/${v}`, `/search${q([["q", v]])}`, `/embed/${enc(HOST)}/${v}`] },
  ];

  const cases = [];
  let visitor = 0;
  const add = (route, c) => cases.push({ route: route.name, ok: c.ok ?? route.ok, ...c, headers: { "x-real-ip": `10.9.${visitor >> 8 & 255}.${visitor++ & 255}`, ...c.headers } });
  for (const r of ROUTES) {
    // An address whose segment names nothing is a 404, one Next tidies (an empty segment) a 308, and one that isn't
    // valid percent-encoding a 400.
    const ok = r.path ? [...r.ok, 308, 404] : r.ok;
    for (const v of VALUES) for (const path of r.vary(enc(v))) add(r, { path, ok });
    for (const v of RAW_QUERY) for (const path of r.vary(v)) add(r, { path, ok: [...ok, 400] });
    // A value repeated, and every value left out.
    const [first] = r.vary("x");
    add(r, { path: first.replace(/\?(.*)$/, (_, s) => `?${s}&${s}`), ok });
    add(r, { path: first.replace(/\?.*$/, ""), ok });
  }
  // Malformed and hostile path segments, everywhere a dynamic segment is.
  const at = (s) => [`${B}/tasks/${s}`, `${B}/agents/${s}`, `/s/${s}/big`, `/s/${HOST}/${s}/tasks`, `${B}/code/${enc(repo)}/${head}/${s}`, `${B}/milestones/${s}`, `/badge/${s}/big`, `/api/host/${s}/big/checkpoint`, `/api/host/${enc(HOST)}/big/tile/${s}`, `${B}/tasks/${s}/feed.xml`, `/data/s/${s}/big/tasks.csv`, `/sitemaps/s/${s}/big/tasks.xml`, `/embed/${s}/big`, `/${s}`, `/learn/${s}`];
  for (const s of RAW_SEGMENTS) for (const path of at(s)) add({ name: "path segments", ok: [200, 308, 400, 404] }, { path });
  // The wrong methods, and the right ones with odd headers.
  const getters = ["/api/live", "/api/events", "/api/find?q=lemma", "/api/galaxy", `/api/host/${enc(HOST)}/big/checkpoint`, "/api/status", "/badge/x/big", "/oembed", "/.well-known/security.txt", `${B}/feed.xml`];
  for (const path of getters) {
    for (const method of ["POST", "PUT", "DELETE", "PATCH"]) add({ name: "wrong methods", ok: [400, 405] }, { method, path, body: "{}" });
    add({ name: "wrong methods", ok: [200, 204, 404, 405, 429] }, { method: "OPTIONS", path });
    add({ name: "wrong methods", ok: [200, 404, 429] }, { method: "HEAD", path, head: true });
    add({ name: "odd headers", ok: [200, 206, 304, 404, 412, 416, 429] }, { path, headers: { Range: "bytes=0-1", "If-None-Match": "*", Accept: "text/html", "Accept-Encoding": "br, gzip, x-nonsense", "X-Forwarded-For": "1.1.1.1, <script>", "X-Forwarded-Host": "evil.example", "X-Forwarded-Proto": "javascript", Origin: "https://evil.example", Cookie: "a=" + "b".repeat(2000), "User-Agent": XSS[0] } });
  }
  for (const path of ["/api/client-error", "/api/vitals"]) {
    const ok = [204, 400, 403, 413, 429];
    for (const method of ["GET", "PUT", "DELETE"]) add({ name: path, ok: [405] }, { method, path });
    for (const body of ["", "null", "[]", "1", "{", '{"m":[]}', '{"m":' + "[".repeat(5000) + "]".repeat(5000) + "}", JSON.stringify({ message: XSS[0], m: [{ name: "LCP", value: 1e308, path: "//evil" }] }), "\u0000\uffff", "x".repeat(9000)])
      add({ name: path, ok }, { method: "POST", path, body, headers: { "Content-Type": "application/json" } });
    add({ name: path, ok: [403] }, { method: "POST", path, body: "{}", headers: { "Sec-Fetch-Site": "cross-site" } });
    add({ name: path, ok: [413] }, { method: "POST", path, body: "x".repeat(9000), headers: { "Content-Type": "application/json" } });
    // A chunked body names no length; the route stops reading past its limit.
    add({ name: path, ok: [413] }, { method: "POST", path, headers: { "Content-Type": "application/json", "Transfer-Encoding": "chunked" }, chunks: { chunk: "x".repeat(4096), count: 8 } });
  }
  for (const n of [12 * 1024, 64 * 1024]) add({ name: "huge requests", ok: [400] }, { path: `/api/live?swarm=${"a".repeat(n)}`, refused: true });
  add({ name: "huge requests", ok: [200] }, { path: "/api/live", headers: { "X-Big": "a".repeat(40 * 1024) }, refused: true });

  console.log(`fuzz: ${cases.length} requests against http://127.0.0.1:${PORT} (fake index ${INDEX})`);
  const t0 = performance.now();
  const failures = [];
  const stats = new Map();
  let next = 0;
  async function worker() {
    while (next < cases.length) {
      const c = cases[next++];
      const r = await send(c);
      const s = stats.get(c.route) ?? { n: 0, statuses: new Map(), ms: 0, bytes: 0 };
      s.n++;
      s.statuses.set(r.status ?? "error", (s.statuses.get(r.status ?? "error") ?? 0) + 1);
      s.ms = Math.max(s.ms, r.ms);
      s.bytes = Math.max(s.bytes, r.bytes ?? 0);
      stats.set(c.route, s);
      for (const p of problems(c, r)) failures.push(`${c.method ?? "GET"} ${c.path.slice(0, 160)}${c.path.length > 160 ? "…" : ""}: ${p}`);
    }
  }
  await Promise.all(Array.from({ length: PARALLEL }, worker));

  // The limits, proven: one visitor past its share of the search, then a crowd past everyone's.
  const one = await Promise.all(Array.from({ length: 40 }, (_, i) => send({ path: `/api/search?q=lemma${i}`, headers: { "x-real-ip": "10.200.0.1" } })));
  if (!one.some((r) => r.status === 429 && /^\d+$/.test(r.headers["retry-after"] ?? ""))) failures.push("one visitor's 40 searches at once were never told to wait (429 with Retry-After)");
  const crowd = await Promise.all(Array.from({ length: 200 }, (_, i) => send({ path: `/api/search?q=crowd${i}`, headers: { "x-real-ip": `10.201.${i >> 8}.${i & 255}` } })));
  if (!crowd.some((r) => r.status === 429)) failures.push("200 visitors' searches at once never met the overall limit");
  const page = await send({ path: `/api/host/${enc(HOST)}/big/entries?from=0&limit=256`, headers: { "x-real-ip": "10.202.0.1" } });
  if (![200, 413].includes(page.status)) failures.push(`a whole page of entries answered ${page.status}`);
  const sent = cases.length + one.length + crowd.length + 1;

  const secs = ((performance.now() - t0) / 1000).toFixed(1);
  console.log(`\n${"route".padEnd(18)} ${"requests".padStart(8)}  ${"slowest".padStart(8)}  ${"largest".padStart(9)}  statuses`);
  for (const [name, s] of stats)
    console.log(`${name.padEnd(18)} ${String(s.n).padStart(8)}  ${`${Math.round(s.ms)}ms`.padStart(8)}  ${`${Math.round(s.bytes / 1024)}KiB`.padStart(9)}  ${[...s.statuses].sort().map(([k, v]) => `${k}×${v}`).join(" ")}`);
  // next start keeps its ISR cache in files named after the address, which can't hold a segment past 255 bytes or a
  // NUL: it says so and answers all the same (the statuses above), and Vercel keeps that cache elsewhere.
  const lines = log.split("\n");
  const unkept = lines.filter((l) => l.startsWith("Failed to update prerender cache")).length;
  const errors = lines.filter((l) => /⨯|Error:|Internal Server Error/.test(l) && !l.startsWith("Failed to update prerender cache"));
  if (errors.length) failures.push(`the server logged ${errors.length} errors, the first: ${errors.slice(0, 3).join(" | ")}`);
  if (unkept) console.log(`\n(next start's file cache couldn't keep ${unkept} answers for addresses too long, or holding a NUL, to name a file after)`);
  server.kill("SIGTERM");
  fake.server.close();
  fake.server.closeAllConnections();
  if (failures.length) {
    console.log(`\nfuzz: ${failures.length} problems in ${secs}s:\n${failures.slice(0, 200).join("\n")}${failures.length > 200 ? `\n… and ${failures.length - 200} more` : ""}`);
    process.exit(1);
  }
  console.log(`\nfuzz: all ${sent} requests answered as documented in ${secs}s`);
  process.exit(0);
}

/** What's wrong with an answer: a status its route doesn't document (a 500 above all), too slow, too large, untyped,
 * sniffable, or holding a hostile value as it was sent in HTML, SVG or XML. */
function problems(c, r) {
  // A head past Node's limit may be cut off with the connection as Node refuses it, before an answer is read.
  if (r.error) return c.refused && /ECONNRESET|EPIPE/.test(r.error) ? [] : [`no answer: ${r.error}`];
  const out = [];
  // Past Node's 16 KiB of request head, the server refuses a request before the site sees it.
  if (!c.ok.includes(r.status) && r.status !== 431 && r.status !== 414) out.push(`answered ${r.status}, not ${c.ok.join(" or ")}`);
  if (r.ms > MAX_MS) out.push(`took ${Math.round(r.ms)}ms`);
  if (r.bytes > MAX_BYTES) out.push(`answered ${r.bytes} bytes`);
  // Node answers an oversized or malformed request itself, before the site, and Next a redirect it tidies an address
  // with, which a browser follows: neither carries the site's headers.
  if ([414, 431].includes(r.status) || (r.status === 400 && !r.headers["content-type"] && r.bytes === 0) || (r.status >= 300 && r.status < 400)) return out;
  const type = r.headers["content-type"] ?? "";
  if (r.status < 300 && r.bytes > 0 && !type && !c.head) out.push("an untyped body");
  if (r.headers["x-content-type-options"] !== "nosniff") out.push("no X-Content-Type-Options: nosniff");
  if (/html|svg|xml/.test(type)) {
    const text = r.body.toString("utf8");
    for (const x of XSS.filter((x) => x.startsWith("<") || x.startsWith('"') || x.startsWith("'")))
      if (text.includes(x)) out.push(`holds ${JSON.stringify(x)} as it was sent (${type})`);
  }
  if (/json/.test(type) && r.bytes > 0 && !c.head) {
    try {
      JSON.parse(r.body.toString("utf8"));
    } catch {
      out.push("says JSON but doesn't parse");
    }
  }
  return out;
}

main().catch((e) => {
  console.error(e);
  stop();
  process.exit(1);
});
