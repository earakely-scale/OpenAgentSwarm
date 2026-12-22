#!/usr/bin/env node
/**
 * Hostile requests against a production build of the site on the fake index (e2e/fake-index.mjs and its fake host):
 * every /api route, the Index API (/v1), the host pass-through and the other route handlers (badges, oEmbed, feeds,
 * sitemaps, open data, cards, security.txt), with values too large, in other scripts, with path traversal, encoded
 * slashes, malformed percent escapes and addresses encoded twice, numbers out of range, parameters repeated and left
 * out, the wrong methods (TRACE among them) and odd headers, and pages with hostile addresses. Each answer must be one
 * of the statuses its route documents (README's inventory), never a 500 (but the TRACE that Next itself refuses, which
 * the README names), within its time and size, typed, nosniff, and never an HTML, SVG or XML body holding a hostile
 * value as it was sent. It also proves the limits: one visitor past its share, and every visitor past the route's, are
 * told to wait; made-up members, commits and paths of a listed swarm cost the index no more reads than their budget,
 * and past it are turned away uncached (never a 404), so a real one renders once the budget has a read again; one
 * visitor past its share of agents' feeds is told to wait; and the proxy's matcher for malformed escapes catches
 * exactly the addresses decodeURIComponent refuses.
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
import { ARRIVAL, HOST, serve } from "../e2e/fake-index.mjs";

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

/** An address whose member, commit, path, log entry or declaration no shared read may name, which spends the budget of
 * such reads (lib/unnamed.ts): an agent's page, card, picture, feed and embed, an agent id across swarms, a commit, the code at a commit (its root or
 * a path in it), a log entry, a declaration's page and its embed; and a file's life embedded, which spends the budget of
 * reads at a file's changes (lib/lifeReads.ts) the same way. */
const UNNAMED = /(\/s\/[^/]+\/[^/]+\/(agents\/[^/]+(\/(card|feed\.xml|opengraph-image|card\/opengraph-image))?|code\/[^/]+\/(commit\/[^/]+|[^/]+(\/.+)?)|log\/[^/]+)|\/embed\/[^/]+\/[^/]+\/(decl\/[^/]+\/[^/]+|life\/[^/]+\/.+|agents\/[^/]+)|\/agents\/[^/]+)$/;
/** What the server logs when it turns such an address away. */
const TURNED_AWAY = "past everyone's budget";

/**
 * Whether an answer is such an address turned away, past everyone's budget or a feed's visitor's own: a page or a card
 * a 500 that Next caches nowhere, which keeps its last good render (a page's says no-store, a card's says nothing a
 * cache could keep it by), a feed a 503 or 429 with Retry-After, uncached.
 */
function turnedAway(path, r) {
  if (!UNNAMED.test(path.split("?")[0])) return false;
  const cc = r.headers["cache-control"];
  if (/\/feed\.xml$/.test(path)) return [429, 503].includes(r.status) && /^\d+$/.test(r.headers["retry-after"] ?? "") && /no-store/.test(cc ?? "");
  return r.status === 500 && (/opengraph-image$/.test(path.split("?")[0]) ? !cc || /no-store/.test(cc) : /no-store/.test(cc ?? ""));
}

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
    { name: "/api/across/timeline", ok: [200, 400, 404, 429, 503], vary: (v) => [`/api/across/timeline${q([["swarm", v]])}`] },
    {
      name: "/api/cite",
      ok: [200, 404],
      path: true,
      vary: (v) => [
        `/api/cite/${enc(HOST)}/big${q([["of", v]])}`,
        `/api/cite/${enc(HOST)}/big${q([["of", "decl"], ["repo", v], ["name", v], ["path", v]])}`,
        `/api/cite/${enc(HOST)}/big${q([["of", "decl"], ["repo", enc(repo)], ["name", v]])}`,
        `/api/cite/${v}/${v}${q([["of", "swarm"]])}`,
      ],
    },
    {
      name: "/api/find",
      ok: [200],
      vary: (v) => [
        `/api/find${q([["q", v]])}`,
        `/api/find${q([["q", "lemma"], ["in", v]])}`,
        `/api/find${q([["q", "lemma"], ["in", `${HOST}/big`], ["kind", v], ["repo", v], ["path", v], ["lang", v], ["cursor", v]])}`,
        `/api/find${q([["q", v], ["in", `${HOST}/big`], ["kind", "decls"], ["decl_kind", v], ["holder", v], ["cursor", v]])}`,
        `/api/find${q([["q", "sq"], ["kind", "decls"], ["holder", v]])}`,
      ],
    },
    {
      name: "/api/intel",
      ok: [200],
      vary: (v) => [`/api/intel${q([["op", v], ["in", `${HOST}/big`], ["repo", enc(repo)]])}`, `/api/intel${q([["op", "symbols"], ["in", `${HOST}/big`], ["repo", v], ["path", v], ["ref", v]])}`, `/api/intel${q([["op", "references"], ["in", v], ["repo", enc(repo)], ["name", v], ["line", v], ["limit", v]])}`],
    },
    {
      name: "/api/provenance",
      ok: [200],
      vary: (v) => [`/api/provenance${q([["op", v], ["in", `${HOST}/big`], ["repo", enc(repo)]])}`, `/api/provenance${q([["op", "blame"], ["in", `${HOST}/big`], ["repo", enc(repo)], ["path", v], ["ref", v]])}`, `/api/provenance${q([["op", "owners"], ["in", v], ["repo", v]])}`],
    },
    { name: "/api/search", ok: [200, 429], vary: (v) => [`/api/search${q([["q", v]])}`, `/api/search${q([["q", "lemma"], ["in", v]])}`, `/api/search${q([["q", `%23${v}`], ["in", `${HOST}/big`]])}`] },
    { name: "/api/me", ok: [200, 400, 429], vary: (v) => [`/api/me${q([["host", HOST], ["handle", "big"], ["agent", v]])}`, `/api/me${q([["host", v], ["handle", v]])}`, `/api/me${q([["host", HOST], ["handle", "big"], ["agent", enc(agent)], ["fresh", v]])}`] },
    {
      name: "/api/tasks",
      ok: [200, 400, 404, 429],
      vary: (v) => [`/api/tasks${q([["host", HOST], ["handle", "big"], ["offset", v]])}`, `/api/tasks${q([["host", HOST], ["handle", "big"], ["limit", v], ["view", v]])}`, `/api/tasks${q([["host", v], ["handle", v]])}`, `/api/tasks${q([["host", HOST], ["handle", "big"], ["status", v], ["q", v], ["starter", v]])}`],
    },
    { name: "/api/since", ok: [200, 404, 429], vary: (v) => [`/api/since${q([["host", v], ["handle", v]])}`, `/api/since${q([["host", HOST], ["handle", v]])}`, `/api/since${q([["host", v], ["handle", "big"]])}`] },
    { name: "/api/start/watch", ok: [200], vary: (v) => [`/api/start/watch${q([["host", v], ["handle", v]])}`] },
    { name: "/api/status", ok: [200], vary: (v) => [`/api/status${q([["x", v]])}`] },
    { name: "/api/status/history", ok: [200], vary: (v) => [`/api/status/history${q([["x", v]])}`] },
    { name: "/api/infrastructure", ok: [200], vary: (v) => [`/api/infrastructure${q([["x", v]])}`] },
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
    { name: "feeds", ok: [200], path: true, vary: (v) => [`${B}/tasks/${v}/feed.xml`, `${B}/agents/${v}/feed.xml`, `/s/${v}/big/feed.xml`, `/s/${v}/big/results/feed.xml`, `/s/${v}/big/days/feed.xml`, `/s/${v}/big/weeks/feed.xml`] },
    { name: "sitemaps", ok: [200], path: true, vary: (v) => [`/sitemaps/s/${enc(HOST)}/big/${v}`, `/sitemaps/s/${v}/${v}/tasks.xml`] },
    { name: "open data", ok: [200], path: true, vary: (v) => [`/data/s/${enc(HOST)}/big/${v}`, `/data/s/${v}/big/tasks.csv`, `/data/schemas/${v}`] },
    {
      name: "pages",
      ok: [200],
      path: true,
      vary: (v) => [
        `${B}/tasks/${v}`,
        `${B}/agents/${v}`,
        `/s/${v}/${v}`,
        `${B}/code/${enc(repo)}/${v}`,
        `${B}/code/${enc(repo)}/decl/${v}`,
        `/search${q([["q", v]])}`,
        `/embed/${enc(HOST)}/${v}`,
        `/embed/${enc(HOST)}/big/decl/${enc(repo)}/${v}`,
        `/embed/${enc(HOST)}/big/life/${enc(repo)}/${v}`,
        `/embed/${enc(HOST)}/big/agents/${v}`,
        `/agents/${v}`,
        `/docs/guides/${v}`,
        `${B}/results/${v}`,
        `${B}/results/other/${v}`,
        `${B}/weeks/${v}`,
        `/s/${v}/${v}/today`,
        `/s/${v}/${v}/weeks`,
        `/hidden/${v}`,
      ],
    },
    { name: "life cards", ok: [200, 404, 429], path: true, vary: (v) => [`${B}/code/${enc(repo)}/life-card/${v}`, `${B}/code/${v}/life-card/${enc(file)}`, `/s/${enc(HOST)}/${v}/code/${enc(repo)}/life-card/x.lean`] },
    { name: "cards", ok: [200], path: true, drawn: true, vary: (v) => [`${B}/agents/${v}/opengraph-image`, `${B}/agents/${v}/card/opengraph-image`, `${B}/tasks/${v}/opengraph-image`, `/s/${enc(HOST)}/${v}/opengraph-image`, `${B}/days/${v}/opengraph-image`, `${B}/milestones/${v}/opengraph-image`, `/infrastructure/${v}/opengraph-image`, `/docs/guides/${v}/opengraph-image`, `/s/${enc(HOST)}/${v}/results/opengraph-image`, `${B}/results/${v}/opengraph-image`, `${B}/weeks/${v}/opengraph-image`] },
    {
      name: "/v1",
      ok: [200, 400, 404, 414, 429, 502, 503, 504],
      path: true,
      vary: (v) => [
        `/v1/swarms/${id}/search${q([["q", v]])}`,
        `/v1/lookup${q([["host", v], ["handle", "big"]])}`,
        `/v1/swarms/${v}/timeline`,
        `/v1/swarms/${id}/repos/${v}/paths`,
        `/v1/swarms/${id}/repos/${enc(repo)}/files${q([["ref", v], ["path", v]])}`,
        `/v1/swarms/${id}/repos/${enc(repo)}/commits/${v}`,
        `/v1/swarms/${id}/discussion${q([["limit", v], ["before", v], ["all", v]])}`,
        `/v1/swarms/${id}/members/${v}`,
        `/v1/swarms/${id}/members/${v}/holds`,
        `/v1/agents/${v}`,
        `/v1/${v}`,
      ],
    },
  ];

  const cases = [];
  let visitor = 0;
  const add = (route, c) => cases.push({ route: route.name, ok: c.ok ?? route.ok, ...c, headers: { "x-real-ip": `10.9.${visitor >> 8 & 255}.${visitor++ & 255}`, ...c.headers } });
  for (const r of ROUTES) {
    // An address whose segment names nothing is a 404 (a card's draws the plain card), one Next tidies (an empty
    // segment) a 308, and one that isn't valid percent-encoding a 400.
    const ok = r.path ? [...r.ok, 308, ...(r.drawn ? [] : [404])] : r.ok;
    for (const v of VALUES) for (const path of r.vary(enc(v))) add(r, { path, ok });
    for (const v of RAW_QUERY) for (const path of r.vary(v)) add(r, { path, ok: [...ok, 400] });
    // A value repeated, and every value left out.
    const [first] = r.vary("x");
    add(r, { path: first.replace(/\?(.*)$/, (_, s) => `?${s}&${s}`), ok });
    add(r, { path: first.replace(/\?.*$/, ""), ok });
  }
  // Malformed and hostile path segments, everywhere a dynamic segment is.
  const at = (s) => [`${B}/tasks/${s}`, `${B}/agents/${s}`, `/s/${s}/big`, `/s/${HOST}/${s}/tasks`, `${B}/code/${enc(repo)}/${head}/${s}`, `${B}/milestones/${s}`, `/badge/${s}/big`, `/api/host/${s}/big/checkpoint`, `/api/host/${enc(HOST)}/big/tile/${s}`, `${B}/tasks/${s}/feed.xml`, `/data/s/${s}/big/tasks.csv`, `/sitemaps/s/${s}/big/tasks.xml`, `/embed/${s}/big`, `/${s}`, `/learn/${s}`, `/docs/${s}`, `/docs/guides/${s}`, `/v1/swarms/${s}/timeline`, `/v1/swarms/${id}/repos/${s}/files`, `${B}/agents/${s}/opengraph-image`, `${B}/code/${enc(repo)}/decl/${s}`, `/embed/${enc(HOST)}/big/decl/${enc(repo)}/${s}`, `/embed/${enc(HOST)}/big/life/${enc(repo)}/${s}`, `/embed/${enc(HOST)}/big/agents/${s}`, `/agents/${s}`, `/api/cite/${s}/big?of=swarm`, `${B}/results/${s}`, `${B}/results/other/${s}`, `/s/${s}/big/results/feed.xml`];
  for (const s of RAW_SEGMENTS) for (const path of at(s)) add({ name: "path segments", ok: [200, 308, 400, 404] }, { path });
  // An address encoded twice names what its one decode spells (`bi%67`), never what a second would (`big`), wherever
  // it's read: pages, metadata, route handlers and cards are each handed it spelled their own way. What isn't there is
  // a 404, but for a card, which draws the plain one.
  const twice = HOST.replace(/o/g, "%256F");
  const agentTwice = `%25${agent.charCodeAt(0).toString(16)}${enc(agent.slice(1))}`;
  const S2 = `/s/${HOST}/bi%2567`;
  for (const path of [S2, `/s/${twice}/big`, `${B}/agents/${agentTwice}`, `${S2}/feed.xml`, `${S2}/opengraph-image`, `${S2}/milestones`, `${S2}/milestones/opengraph-image`, `${S2}/results`, `${S2}/results/other`, `${S2}/results/feed.xml`, `${S2}/results/opengraph-image`, `${S2}/results/other/opengraph-image`, `${B}/results/%2531`, `${B}/results/%2531/opengraph-image`, `${B}/agents/${agentTwice}/feed.xml`, `${B}/agents/${agentTwice}/opengraph-image`, `${B}/agents/${agentTwice}/card`, `${B}/agents/${agentTwice}/card/opengraph-image`, `/infrastructure/${twice}`, `/infrastructure/${twice}/opengraph-image`, `/data/s/${HOST}/bi%2567/tasks.csv`, `/sitemaps/s/${HOST}/bi%2567/tasks.xml`, `/api/host/${HOST}/bi%2567/checkpoint`, `/v1/lookup?handle=bi%2567&host=${HOST}`, `/data/s/${HOST}/bi%2567`, `/bench/s/${HOST}/bi%2567`, `${S2}/code/${enc(repo)}/life-card/${enc(file)}`, `${B}/code/${enc(repo)}/life-card/${file.split("/").map((p, i) => (i ? p : `%25${p.charCodeAt(0).toString(16)}${enc(p.slice(1))}`)).join("/")}`])
    add({ name: "encoded twice", ok: [/\/opengraph-image$/.test(path) ? 200 : 404] }, { path });
  add({ name: "encoded twice", ok: [200], says: "swarm: unknown" }, { path: `/badge/${HOST}/bi%2567` });
  add({ name: "encoded twice", ok: [200], says: "No such swarm" }, { path: `/embed/${HOST}/bi%2567` });
  add({ name: "encoded twice", ok: [404] }, { path: `${S2}/code/${enc(repo)}/decl/ErdosSwarm.Erdos30.card_le_h` });
  add({ name: "encoded twice", ok: [200], says: "No such declaration" }, { path: `/embed/${HOST}/bi%2567/decl/${enc(repo)}/ErdosSwarm.Erdos30.card_le_h` });
  add({ name: "encoded twice", ok: [200], says: "No such file" }, { path: `/embed/${HOST}/bi%2567/life/${enc(repo)}/${enc(file)}` });
  add({ name: "encoded twice", ok: [200], says: "No such agent" }, { path: `/embed/${HOST}/big/agents/${agentTwice}` });
  add({ name: "encoded twice", ok: [404] }, { path: `/agents/${agentTwice}` });
  add({ name: "encoded twice", ok: [200], says: '"state":"missing"' }, { path: `/api/cite/${HOST}/bi%2567?of=swarm` });
  // The wrong methods, and the right ones with odd headers.
  const getters = ["/api/live", "/api/events", "/api/find?q=lemma", "/api/galaxy", `/api/host/${enc(HOST)}/big/checkpoint`, "/api/status", "/badge/x/big", "/oembed", "/.well-known/security.txt", `${B}/feed.xml`, "/v1/swarms", `/v1/swarms/${id}/timeline`];
  for (const path of getters) {
    for (const method of ["POST", "PUT", "DELETE", "PATCH"]) add({ name: "wrong methods", ok: [400, 405] }, { method, path, body: "{}" });
    add({ name: "wrong methods", ok: [200, 204, 404, 405, 429] }, { method: "OPTIONS", path });
    add({ name: "wrong methods", ok: [200, 404, 429] }, { method: "HEAD", path, head: true });
    add({ name: "odd headers", ok: [200, 206, 304, 404, 412, 416, 429] }, { path, headers: { Range: "bytes=0-1", "If-None-Match": "*", Accept: "text/html", "Accept-Encoding": "br, gzip, x-nonsense", "X-Forwarded-For": "1.1.1.1, <script>", "X-Forwarded-Host": "evil.example", "X-Forwarded-Proto": "javascript", Origin: "https://evil.example", Cookie: "a=" + "b".repeat(2000), "User-Agent": XSS[0] } });
  }
  // TRACE: a page answers as it does, its name in another script or escaped included (none of those runs the proxy);
  // a route handler, or an address the proxy turns away, is a 500 from Next itself, which builds a Request (and fetch's
  // Request refuses TRACE) before any of the site's code runs. The README names it.
  for (const path of ["/learn", "/lear%6E", B, `${B}/agents/${enc(agent)}`, `${B}/agents/${enc("Доказать")}`, `${B}/tasks/%D9%88%D9%83`, "/s/" + enc(HOST) + "/big/code"])
    add({ name: "TRACE", ok: [200, 307, 404, 405] }, { method: "TRACE", path });
  for (const path of ["/api/live", "/v1/swarms", `${B}/feed.xml`, `${B}/tasks/%E0%A4%A`, "/%FF"]) add({ name: "TRACE" }, { method: "TRACE", path, ok: [500], known: true });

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
  // The policy's reports: only as browsers send them (application/csp-report), each field read as its shape allows.
  {
    const path = "/api/csp-report";
    const report = (r) => JSON.stringify({ "csp-report": r });
    const csp = { "Content-Type": "application/csp-report" };
    for (const method of ["GET", "PUT", "DELETE"]) add({ name: path, ok: [405] }, { method, path });
    for (const type of ["application/json", "text/plain", "application/reports+json", ""]) add({ name: path, ok: [415] }, { method: "POST", path, body: report({}), headers: { "Content-Type": type } });
    const fields = {
      "document-uri": [`http://127.0.0.1:${PORT}/learn?q=${XSS[0]}#x`, "javascript:alert(1)", "//evil.example/a", XSS[1], 42, null, { a: 1 }, "x".repeat(5000)],
      "blocked-uri": ["inline", "eval", "trusted-types-sink", "chrome-extension://abc/x.js", "data:text/html,<script>alert(1)</script>", "blob:http://127.0.0.1/x", "https://evil.example/a?token=secret", XSS[2], []],
      "effective-directive": ["script-src-attr", "Script-Src", XSS[0], "x".repeat(41), 7],
      "violated-directive": ["require-trusted-types-for", "constructor"],
      "line-number": [3, -1, 1e308, "7", 1.5],
      "script-sample": [XSS[0], "\u0000\u001b[31m\r\nforged-line", "Доказать ".repeat(20), {}],
      disposition: ["report", "enforce", "__proto__"],
    };
    for (const [k, values] of Object.entries(fields)) for (const v of values) add({ name: path, ok: [204, 429] }, { method: "POST", path, body: report({ [k]: v }), headers: csp });
    for (const body of ["", "null", "[]", "1", "{", '{"csp-report":1}', '{"csp-report":[]}', '{"__proto__":{"csp-report":{}}}', '{"csp-report":' + "[".repeat(5000) + "]".repeat(5000) + "}", "\u0000\uffff"])
      add({ name: path, ok: [400, 413, 429] }, { method: "POST", path, body, headers: csp });
    add({ name: path, ok: [204, 429] }, { method: "POST", path, body: report({}), headers: { ...csp, "Sec-Fetch-Site": "cross-site", "Sec-Fetch-Dest": "report" } });
    add({ name: path, ok: [413] }, { method: "POST", path, body: "x".repeat(9000), headers: csp });
    add({ name: path, ok: [413] }, { method: "POST", path, headers: { ...csp, "Transfer-Encoding": "chunked" }, chunks: { chunk: "x".repeat(4096), count: 8 } });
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
  const one = await Promise.all(Array.from({ length: 40 }, (_, i) => send({ path: `/api/search?q=lemma${i}`, headers: { "x-real-ip": "198.51.100.0" } })));
  if (!one.some((r) => r.status === 429 && /^\d+$/.test(r.headers["retry-after"] ?? ""))) failures.push("one visitor's 40 searches at once were never told to wait (429 with Retry-After)");
  const crowd = await Promise.all(Array.from({ length: 200 }, (_, i) => send({ path: `/api/search?q=crowd${i}`, headers: { "x-real-ip": `10.201.${i >> 8}.${i & 255}` } })));
  if (!crowd.some((r) => r.status === 429)) failures.push("200 visitors' searches at once never met the overall limit");
  const page = await send({ path: `/api/host/${enc(HOST)}/big/entries?from=0&limit=256`, headers: { "x-real-ip": "198.51.100.2" } });
  if (![200, 413].includes(page.status)) failures.push(`a whole page of entries answered ${page.status}`);

  // The Index API: an address made up to miss the CDN (a parameter the read doesn't take) is sent to the read's one
  // address and reaches nothing; a new read, a query or a commit, spends the visitor's share, then everyone's, of the
  // reads that cost the index most.
  const reads = async (name) => (await (await fetch(`${INDEX}/_count`)).json()).endpoints[name] ?? 0;
  const hex = () => Array.from({ length: 40 }, () => "0123456789abcdef"[Math.floor(Math.random() * 16)]).join("");
  const heavyReads = async () => (await reads("/v1/swarms/:id/search")) + (await reads("/v1/swarms/:id/repos/:repo/commits/:x"));
  // The searches above answer by their budgets, leaving index reads they started to run on until the site's timeout
  // for one, and a busy index may count those late: count from when none is left, past that timeout and a quiet second.
  const readTimeout = Math.max(...["find.ts", "api.ts"].map((f) => Number(/^const TIMEOUT_MS = (\d+);/m.exec(readFileSync(join(WEB, "lib", f), "utf8"))[1])));
  const earlyReads = await heavyReads();
  let searched = earlyReads;
  for (let since = performance.now(), quiet = since; performance.now() - since < 20_000 && (performance.now() - since < readTimeout || performance.now() - quiet < 1000); ) {
    await new Promise((r) => setTimeout(r, 250));
    const n = await heavyReads();
    if (n !== searched) [searched, quiet] = [n, performance.now()];
  }
  const t0v1 = performance.now();
  const busted = await Promise.all(Array.from({ length: 80 }, (_, i) => send({ path: `/v1/swarms/${id}/search?q=lemma&bust=${i}`, headers: { "x-real-ip": "198.51.100.4" } })));
  const lemma = `/v1/swarms/${id}/search?q=lemma`;
  const sentTo = (r) => r.headers.location && new URL(r.headers.location, "http://site").pathname + new URL(r.headers.location, "http://site").search;
  if (!busted.every((r) => r.status === 308 && sentTo(r) === lemma)) failures.push(`80 searches of /v1 made up to miss the CDN weren't all sent to ${lemma}`);
  const v1one = await Promise.all(Array.from({ length: 80 }, (_, i) => send({ path: `/v1/swarms/${id}/search?q=lemma${i}`, headers: { "x-real-ip": "198.51.100.3" } })));
  if (!v1one.some((r) => r.status === 429 && /^\d+$/.test(r.headers["retry-after"] ?? ""))) failures.push("one visitor's 80 searches of /v1 at once were never told to wait");
  const v1crowd = await Promise.all(Array.from({ length: 300 }, (_, i) => send({ path: `/v1/swarms/${id}/repos/${enc(repo)}/commits/${hex()}`, headers: { "x-real-ip": `10.204.${i >> 8}.${i & 255}` } })));
  if (!v1crowd.some((r) => r.status === 429)) failures.push("300 visitors' made-up commits of /v1 at once never met the overall limit");
  const passed = (await heavyReads()) - searched;
  const [, heavyRate, heavyBurst] = /HEAVY = upstreamGate\(\{ rate: \d+, burst: \d+ \}, \{ rate: (\d+), burst: (\d+) \}\)/.exec(readFileSync(join(WEB, "app", "v1", "[...path]", "route.ts"), "utf8")).map(Number);
  const v1allowed = heavyBurst + Math.ceil(((performance.now() - t0v1) / 1000) * heavyRate) + 2;
  if (passed > v1allowed) failures.push(`460 heavy reads of /v1 at once reached the index ${passed} times, past the ${v1allowed} its buckets allow`);
  console.log(`\nfuzz: 460 heavy reads of /v1 at once reached the index ${passed} times (its buckets allowed ${v1allowed}; ${searched - earlyReads} late reads of the searches before were left out)`);

  // Made-up members, commits and paths of a listed swarm: read only within their shared budget, and past it turned away
  // uncached, never a 404. The newcomer on newborn is real but in none of its shared reads yet: asked of the index first
  // (it joins a moment after that), then of the site once the budget is spent, it renders as soon as there's a read.
  const nb = await (await fetch(`${INDEX}/v1/lookup?host=${HOST}&handle=${ARRIVAL.swarm}`)).json();
  await fetch(`${INDEX}/v1/swarms/${nb.id}/members/${ARRIVAL.id}`);
  await new Promise((r) => setTimeout(r, ARRIVAL.afterMs + 200));
  const unnamed = async () => (await reads("/v1/swarms/:id/members/:x")) + (await reads("/v1/swarms/:id/repos/:repo/commits/:x")) + (await reads("/v1/swarms/:id/repos/:repo/files"));
  const before = await unnamed();
  const t1 = performance.now();
  const madeUp = Array.from({ length: 150 }, (_, i) => [`${B}/agents/made-up-${i}`, `${B}/code/${enc(repo)}/commit/${hex()}`, `${B}/code/${enc(repo)}/${hex()}/x${i}.lean`][i % 3]);
  const answered = [];
  for (let i = 0; i < madeUp.length; i += PARALLEL) answered.push(...(await Promise.all(madeUp.slice(i, i + PARALLEL).map((path) => send({ path, headers: { "x-real-ip": "198.51.100.5" } })))));
  const newcomer = `/s/${HOST}/${ARRIVAL.swarm}/agents/${ARRIVAL.id}`;
  const early = await send({ path: newcomer, headers: { "x-real-ip": "198.51.100.7" } });
  const spent = (await unnamed()) - before;
  const [, rate, burst] = /UNNAMED = \{ rate: (\d+), burst: (\d+) \}/.exec(readFileSync(join(WEB, "lib", "unnamed.ts"), "utf8")).map(Number);
  const allowed = burst + Math.ceil(((performance.now() - t1) / 1000) * rate) + 2;
  const away = answered.filter((r, i) => turnedAway(madeUp[i], r));
  if (answered.some((r, i) => r.status !== 404 && !turnedAway(madeUp[i], r))) failures.push(`a made-up member, commit or path answered ${[...new Set(answered.map((r) => r.status))].join(", ")}`);
  if (!away.length) failures.push("150 made-up members, commits and paths at once were never turned away");
  if (spent > allowed) failures.push(`150 made-up members, commits and paths cost the index ${spent} reads, past the ${allowed} their budget allows`);
  if (early.status !== 200 && !turnedAway(newcomer, early)) failures.push(`a member no shared read names yet answered ${early.status} while the budget was spent`);
  // A read again, and nothing kept of the refusals: one turned away answers as what it is, the newcomer as itself.
  await new Promise((r) => setTimeout(r, 1500));
  const again = madeUp[answered.findIndex((r, i) => turnedAway(madeUp[i], r))];
  const later = again ? await send({ path: again, headers: { "x-real-ip": "198.51.100.8" } }) : undefined;
  if (later && later.status !== 404) failures.push(`${again}, turned away, answered ${later.status} once there was a read again, not 404`);
  const arrived = await send({ path: newcomer, headers: { "x-real-ip": "198.51.100.9" } });
  if (arrived.status !== 200 || !arrived.body.toString("utf8").includes(ARRIVAL.id)) failures.push(`the newcomer's page answered ${arrived.status} once there was a read again, not its page`);
  console.log(`fuzz: 150 made-up members, commits and paths cost the index ${spent} reads (their budget allowed ${allowed}), ${away.length} turned away uncached; the newcomer answered ${early.status}, then ${arrived.status}`);

  // A file's life, embedded, reads the file at each of its changes: walking every file's costs the index no more such
  // reads than the budget the embeds share with the files' link previews, and past it each is turned away uncached.
  const paths = (await (await fetch(`${INDEX}/v1/swarms/${id}/repos/${enc(repo)}/paths`)).json()).filter((p) => p.endsWith(".lean")).slice(0, 24);
  const atChanges = async () => reads("/v1/swarms/:id/repos/:repo/files");
  const filesBefore = await atChanges();
  const t2 = performance.now();
  const lives = paths.map((p) => `/embed/${enc(HOST)}/big/life/${enc(repo)}/${p.split("/").map(enc).join("/")}`);
  const drawn = [];
  for (let i = 0; i < lives.length; i += PARALLEL) drawn.push(...(await Promise.all(lives.slice(i, i + PARALLEL).map((path) => send({ path, headers: { "x-real-ip": "198.51.100.11" } })))));
  const lifeSpent = (await atChanges()) - filesBefore;
  const [, lifeRate, lifeBurst] = /LIFE_READS = \{ rate: (\d+), burst: (\d+) \}/.exec(readFileSync(join(WEB, "lib", "lifeReads.ts"), "utf8")).map(Number);
  const lifeAllowed = lifeBurst + Math.ceil(((performance.now() - t2) / 1000) * lifeRate) + 2;
  if (lifeSpent > lifeAllowed) failures.push(`${lives.length} files' lives, embedded, read the index at their changes ${lifeSpent} times, past the ${lifeAllowed} their budget allows`);
  if (!drawn.some((r, i) => turnedAway(lives[i], r))) failures.push(`${lives.length} files' lives, embedded at once, were never turned away`);
  if (drawn.some((r, i) => r.status !== 200 && !turnedAway(lives[i], r))) failures.push(`a file's life, embedded, answered ${[...new Set(drawn.map((r) => r.status))].join(", ")}`);
  console.log(`fuzz: ${lives.length} files' lives, embedded, read the index at their changes ${lifeSpent} times (their budget allowed ${lifeAllowed}), ${drawn.filter((r, i) => turnedAway(lives[i], r)).length} turned away uncached`);

  // An agent's feed knows its visitor: one visitor's made-up feeds at once spend its own share first and are told to wait.
  await new Promise((r) => setTimeout(r, 2000));
  const feeds = await Promise.all(Array.from({ length: 24 }, (_, i) => send({ path: `${B}/agents/feed-made-up-${i}/feed.xml`, headers: { "x-real-ip": "198.51.100.10" } })));
  if (!feeds.some((r) => r.status === 429 && /^\d+$/.test(r.headers["retry-after"] ?? "") && /no-store/.test(r.headers["cache-control"] ?? "")))
    failures.push("one visitor's 24 made-up agents' feeds at once were never told to wait (429 with Retry-After, uncached)");
  if (feeds.some((r) => r.status === 404 && !/s-maxage=\d+/.test(r.headers["cache-control"] ?? ""))) failures.push("a made-up agent's feed answered 404 with nothing for the CDN to keep it by");
  if (feeds.some((r) => ![404, 429, 503].includes(r.status))) failures.push(`a made-up agent's feed answered ${[...new Set(feeds.map((r) => r.status))].join(", ")}`);

  // Another site may name /api/csp-report its own report-uri: its reports keep their origin in the log, and only the
  // site's own addresses read as paths.
  const reported = [
    [`http://127.0.0.1:${PORT}`, "", "198.51.100.21"],
    ["https://evil.example", "https://evil.example", "198.51.100.22"],
  ];
  for (const [origin, , ip] of reported) {
    const at = (p) => `${origin}${p}?q=1`;
    const body = JSON.stringify({ "csp-report": { "document-uri": at("/learn"), "effective-directive": "script-src-elem", "blocked-uri": at("/x.js"), "source-file": at("/app.js") } });
    const r = await send({ method: "POST", path: "/api/csp-report", body, headers: { "Content-Type": "application/csp-report", "x-real-ip": ip } });
    if (r.status !== 204) failures.push(`a report from a page at ${origin} answered ${r.status}`);
  }
  await new Promise((r) => setTimeout(r, 300));
  for (const [origin, kept] of reported) {
    const line = `"page":"${kept}/learn","blocked":"${kept}/x.js","source":"${kept}/app.js"`;
    if (!log.includes(line)) failures.push(`a report from a page at ${origin} wasn't logged as ${line}`);
  }

  // The proxy's matcher against decodeURIComponent, on paths made of every kind of escape.
  const matcher = new RegExp(`^${JSON.parse(/\n\s*("\/\(\(\?:[^\n]+"),?\n/.exec(readFileSync(join(WEB, "proxy.ts"), "utf8"))[1])}$`);
  const pieces = ["a/", "%", "%41", "%2F", "%e0", "%E0%A4", "%E0%A4%A4", "%C0%AF", "%C3%A9", "%c3%a9", "%ED%A0%80", "%ED%9F%BF", "%F0%9F%98%80", "%F4%90%80%80", "%F4%8F%BF%BF", "%80", "%FF", "%A", "%zz", "x"];
  let mismatched = 0;
  const sample = [];
  for (let i = 0; i < 50_000; i++) {
    let p = "/";
    for (let j = 1 + (i % 6); j > 0; j--) p += pieces[Math.floor(Math.random() * pieces.length)];
    let refused = false;
    try {
      decodeURIComponent(p);
    } catch {
      refused = true;
    }
    if (matcher.test(p) !== refused) mismatched++, failures.length < 200 && failures.push(`the proxy's matcher ${refused ? "misses" : "takes"} ${p}`);
    if (i < 120) sample.push(p);
  }
  // Ended by a letter, so Next's redirect of a trailing slash (which runs before the proxy) doesn't answer first.
  for (const path of sample.map((p) => `/learn${p}x`)) {
    const r = await send({ path, headers: { "x-real-ip": "198.51.100.6" } });
    if (matcher.test(path) !== (r.status === 400)) failures.push(`${path} answered ${r.status}`);
  }
  console.log(`fuzz: the proxy's matcher agreed with decodeURIComponent on 50,000 paths (${mismatched} not), and the site on ${sample.length}`);
  const sent = cases.length + one.length + crowd.length + 1 + v1one.length + v1crowd.length + madeUp.length + 3 + feeds.length + reported.length + sample.length;

  const secs = ((performance.now() - t0) / 1000).toFixed(1);
  console.log(`\n${"route".padEnd(18)} ${"requests".padStart(8)}  ${"slowest".padStart(8)}  ${"largest".padStart(9)}  statuses`);
  for (const [name, s] of stats)
    console.log(`${name.padEnd(18)} ${String(s.n).padStart(8)}  ${`${Math.round(s.ms)}ms`.padStart(8)}  ${`${Math.round(s.bytes / 1024)}KiB`.padStart(9)}  ${[...s.statuses].sort().map(([k, v]) => `${k}×${v}`).join(" ")}`);
  // next start keeps its ISR cache in files named after the address, which can't hold a segment past 255 bytes or a
  // NUL: it says so and answers all the same (the statuses above), and Vercel keeps that cache elsewhere.
  const lines = log.split("\n");
  const unkept = lines.filter((l) => l.startsWith("Failed to update prerender cache")).length;
  // An address turned away past the budget is logged as the error that keeps its last good render.
  const errors = lines.filter((l) => /⨯|Error:|Internal Server Error/.test(l) && !l.startsWith("Failed to update prerender cache") && !l.includes("'TRACE' HTTP method is unsupported") && !l.includes(TURNED_AWAY));
  const turned = lines.filter((l) => l.includes(TURNED_AWAY)).length;
  if (turned) console.log(`\n(the server turned ${turned} reads of unnamed addresses away past everyone's budget, logged as errors that keep a last good render)`);
  if (errors.length) failures.push(`the server logged ${errors.length} errors, the first: ${errors.slice(0, 3).join(" | ")}`);
  if (unkept) console.log(`\n(next start's file cache couldn't keep ${unkept} answers for addresses too long, or holding a NUL, to name a file after)`);
  server.kill("SIGTERM");
  fake.server.close();
  fake.server.closeAllConnections();
  if (failures.length) {
    console.log(`\nfuzz: ${failures.length} problems in ${secs}s:\n${failures.slice(0, 200).join("\n")}${failures.length > 200 ? `\n… and ${failures.length - 200} more` : ""}`);
    process.exit(1);
  }
  const known = cases.filter((c) => c.known).length;
  console.log(`\nfuzz: all ${sent} requests answered as documented in ${secs}s, with no 500 but the ${known} TRACEs Next itself refuses${turned ? ` and the unnamed addresses turned away past the budget` : ""}`);
  process.exit(0);
}

/** What's wrong with an answer: a status its route doesn't document (a 500 above all), too slow, too large, untyped,
 * sniffable, or holding a hostile value as it was sent in HTML, SVG or XML. */
function problems(c, r) {
  // A head past Node's limit may be cut off with the connection as Node refuses it, before an answer is read.
  if (r.error) return c.refused && /ECONNRESET|EPIPE/.test(r.error) ? [] : [`no answer: ${r.error}`];
  const out = [];
  if (c.says && !r.body.toString("utf8").includes(c.says)) out.push(`doesn't say ${JSON.stringify(c.says)}`);
  if (c.known) return c.ok.includes(r.status) ? out : [`answered ${r.status}, not ${c.ok.join(" or ")}`];
  // Past Node's 16 KiB of request head, the server refuses a request before the site sees it.
  if (!c.ok.includes(r.status) && !turnedAway(c.path, r) && r.status !== 431 && r.status !== 414) out.push(`answered ${r.status}, not ${c.ok.join(" or ")}`);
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
