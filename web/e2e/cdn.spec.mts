import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { get } from "node:http";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { expect, test, type APIRequestContext } from "@playwright/test";
import ts from "typescript";
import { HOST, UNREAD } from "./fake-index.mjs";
import { SWARMS } from "./pages.mts";

/**
 * The site's /v1 pass-through under a crowd: every read has one address, which the CDN keys its copy by, so addresses
 * made up to miss it (parameters the index ignores, repeated, empty or out of order, a limit past its bound, a name or
 * a parameter spelled with escapes, a host in capitals, a path between slashes) are redirected there by the proxy,
 * which sees the address as it was sent, without asking the index; the index is asked with nothing of the
 * visitor's; what a browser and the CDN keep follows the read's class, and a 503 or an error is kept nowhere; and what
 * goes on is the index's answer byte for byte, gzipped by the index or not. The fake index says what it was asked
 * (/_count?urls=1) and gzips a path on request (/_gzip).
 */
const FAKE = `http://127.0.0.1:${process.env.FAKE_INDEX_PORT ?? 8100}`;
const WEB = join(dirname(fileURLToPath(import.meta.url)), "..");
const big = SWARMS.find((s) => s.handle === "big")!;
const newborn = SWARMS.find((s) => s.handle === "newborn")!;
const enc = encodeURIComponent;

test.describe.configure({ mode: "serial" });
test.beforeEach(({}, info) => test.skip(info.project.name !== "desktop", "what the server answers is the same whoever asks"));

type Asked = { url: string; headers: Record<string, string | undefined> };
async function asked(reset = false): Promise<Asked[]> {
  return ((await (await fetch(`${FAKE}/_count?urls=1${reset ? "&reset=1" : ""}`)).json()) as { urls: Asked[] }).urls;
}

/** The address a read redirects to, without following it: its path and query, at the host that was asked. */
async function sentTo(request: APIRequestContext, path: string, headers?: Record<string, string>) {
  const res = await request.get(path, { maxRedirects: 0, headers });
  const to = res.headers()["location"] && new URL(res.headers()["location"], res.url());
  if (to) expect(to.origin, "the one address is at the host that was asked").toBe(new URL(res.url()).origin);
  return { status: res.status(), location: to && to.pathname + to.search, cache: res.headers()["cache-control"], cdn: res.headers()["vercel-cdn-cache-control"] };
}

/** lib/v1Query.ts as Node can load it here, as scripts/verify-check.mjs loads the verifier. */
async function v1Query(): Promise<typeof import("../lib/v1Query.ts")> {
  const out = join(WEB, "node_modules", ".cache", "v1-query-check");
  mkdirSync(out, { recursive: true });
  const js = ts.transpileModule(readFileSync(join(WEB, "lib", "v1Query.ts"), "utf8"), { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } }).outputText;
  const file = join(out, `v1Query-${process.pid}.mjs`);
  writeFileSync(file, js);
  return import(pathToFileURL(file).href);
}

const activity = `/v1/swarms/${big.id}/activity`;
const VARIANTS: [string, string][] = [
  [`${activity}?limit=7`, `${activity}?limit=7`],
  [`${activity}?limit=7&utm_source=hn`, `${activity}?limit=7`],
  [`${activity}?cb=${Date.now()}&limit=7`, `${activity}?limit=7`],
  [`${activity}?limit=7&limit=9`, `${activity}?limit=7`],
  [`${activity}?limit=%2B07`, `${activity}?limit=7`],
  [`${activity}?limit=7&limit=`, `${activity}?limit=7`],
  [`/v1/swarms/${big.id.replace("o", "%6F")}/activity?limit=7`, `${activity}?limit=7`],
  // Spellings Next rebuilds before a route sees them, which only the proxy sees as they were sent.
  [`${activity}?limit=7&`, `${activity}?limit=7`],
  [`${activity}?&limit=7`, `${activity}?limit=7`],
  [`${activity}?limit=7&&&&`, `${activity}?limit=7`],
  [`${activity}?%6Cimit=7`, `${activity}?limit=7`],
  [`${activity}?limit=%37`, `${activity}?limit=7`],
];

test("addresses that ask the same read are sent to its one address, and the index is asked that one alone", async ({ request }) => {
  const canonical = `${activity}?limit=7`;
  for (const [path, to] of VARIANTS) {
    const r = await sentTo(request, path);
    if (path === to) expect(r.status, `${path} is the one address`).toBe(200);
    else {
      expect(r.status, `${path} is sent on`).toBe(308);
      expect(r.location, `${path} is sent to its one address`).toBe(to);
      expect(r.cdn, "the redirect is the same for everyone, kept a day").toBe("max-age=86400");
    }
  }
  await asked(true);
  const bodies = new Set<string>();
  for (const [path] of VARIANTS) bodies.add(await (await request.get(path)).text());
  expect(bodies.size, "every spelling answers the same bytes").toBe(1);
  // The fake index's log is every worker's, and the site's own pages read this activity at other limits meanwhile.
  const theirs = (u: string) => /^\?limit=\d+$/.test(u.slice(activity.length)) && u !== canonical;
  const urls = new Set((await asked()).map((a) => a.url).filter((u) => u.startsWith(activity) && !theirs(u)));
  expect([...urls], "the index was asked one address: the CDN keeps one copy for them all").toEqual([canonical]);
});

test("a limit past its bound is the bound, an unreadable one the index's default, and order is by name", async ({ request }) => {
  expect((await sentTo(request, `${activity}?limit=5000`)).location).toBe(`${activity}?limit=300`);
  expect((await sentTo(request, `${activity}?limit=99999999999999999999`)).location, "past 64 bits the index reads its default").toBe(activity);
  expect((await sentTo(request, `${activity}?limit=-3`)).location).toBe(activity);
  const talk = `/v1/swarms/${big.id}/discussion`;
  expect((await sentTo(request, `${talk}?limit=20&all=1&before=900`)).location).toBe(`${talk}?all=1&before=900&limit=20`);
  expect((await sentTo(request, `${talk}?all=yes&before=0`)).location, "a flag is 1 or nothing, before 0 is no bound").toBe(talk);
  const search = `/v1/swarms/${newborn.id}/search`;
  expect((await sentTo(request, `${search}?q=readme&limit=500&x=1`)).location).toBe(`${search}?limit=50&q=readme`);
  expect((await sentTo(request, `${search}?q=readme&limit=abc`)).location, "what the index refuses is the one value it refuses").toBe(`${search}?limit=0&q=readme`);
  const refused = await request.get(`${search}?limit=0&q=readme`);
  expect(refused.status(), "and the index says why").toBe(400);
  expect((await sentTo(request, `/v1/lookup?host=${HOST}&handle=big`)).location).toBe(`/v1/lookup?handle=big&host=${enc(HOST)}`);
  expect((await sentTo(request, `${search}?q=a%20b`)).location, "a space as the one spelling writes it").toBe(`${search}?q=a+b`);
  // A client that sends an empty query as written: Playwright's leaves its ? out.
  const site = new URL(test.info().project.use.baseURL!);
  const bare = await new Promise<{ status?: number; location?: string }>((done, fail) =>
    get({ host: site.hostname, port: site.port, path: "/v1/swarms?" }, (res) => {
      res.resume();
      done({ status: res.statusCode, location: res.headers.location });
    }).on("error", fail),
  );
  expect(bare.status, "an empty query is none").toBe(308);
  expect(new URL(bare.location!, "http://site").pathname + new URL(bare.location!, "http://site").search).toBe("/v1/swarms");
});

test("values the index reads the same are given one spelling: a host's case, a path's slashes, a filter it ignores", async ({ request }) => {
  const lookup = `/v1/lookup?handle=big&host=${enc(HOST)}`;
  expect((await sentTo(request, `/v1/lookup?handle=big&host=${HOST.toUpperCase()}`)).location, "the index reads a host in any case").toBe(lookup);
  expect((await sentTo(request, `/v1/lookup?handle=big&host=${HOST.replace("host", "HoSt")}`)).location).toBe(lookup);
  const files = `/v1/swarms/${newborn.id}/repos/${enc(newborn.repo!)}/files`;
  const slashes = ["%2FREADME.md", "%2F%2FREADME.md%2F", "README.md%2F", "/README.md", "README.md//"];
  for (const p of slashes) expect((await sentTo(request, `${files}?path=${p}`)).location, `path=${p}: the index trims a path's slashes`).toBe(`${files}?path=README.md`);
  expect((await sentTo(request, `${files}?path=%2F`)).location, "nothing but slashes is the root").toBe(files);
  const search = `/v1/swarms/${newborn.id}/search`;
  expect((await sentTo(request, `${search}?q=readme&path=%2F%2Fdocs%2F`)).location, "a search's path is the start of one: trimmed from the left").toBe(`${search}?path=docs%2F&q=readme`);
  expect((await sentTo(request, `${search}?q=readme&holder=anyone-${Date.now()}&decl_kind=theorem`)).location, "a holder narrows declarations alone").toBe(`${search}?q=readme`);
  expect((await sentTo(request, `${search}?kind=code&q=readme&holder=x`)).location).toBe(`${search}?kind=code&q=readme`);
  const decls = await sentTo(request, `${search}?decl_kind=theorem&holder=cc-x&kind=decls&q=readme`);
  expect(decls.location, "a search of declarations keeps them: the index answers it as asked").toBeUndefined();
  expect(decls.status).not.toBe(308);

  await asked(true);
  for (const p of slashes) expect((await request.get(`${files}?path=${p}`)).status(), p).toBe(200);
  expect((await request.get(`/v1/lookup?handle=big&host=${HOST.toUpperCase()}`)).status()).toBe(200);
  // The other workers' pages read the index meanwhile, newborn's files and swarms by host and handle in the site's own
  // spellings: these reads' other spellings would reach it as a file's name between slashes or a host in capitals.
  const urls = [...new Set((await asked()).map((a) => a.url))];
  const param = (u: string, name: string) => new URL(u, "http://index").searchParams.get(name) ?? "";
  expect(urls, "five spellings of a file: the CDN keeps one copy for them all").toContain(`${files}?path=README.md`);
  expect(urls.filter((u) => u.startsWith(files) && param(u, "path").includes("README") && param(u, "path") !== "README.md")).toEqual([]);
  expect(urls, "a host in capitals asks the index the one address").toContain(lookup);
  expect(urls.filter((u) => u.startsWith("/v1/lookup") && /[A-Z]/.test(param(u, "host")))).toEqual([]);
});

test("the index is asked with nothing of the visitor's", async ({ request }) => {
  // An address no page of the site asks, so what the index logs of it is this read's alone.
  const path = `${activity}?limit=13`;
  await asked(true);
  const res = await request.get(path, { headers: { Authorization: "Bearer visitor-key", Cookie: "who=visitor", "Accept-Language": "fr-CA", "X-Forwarded-For": "198.51.100.7", "User-Agent": "visitor-agent/1.0" } });
  expect(res.status()).toBe(200);
  const sent = (await asked()).filter((a) => a.url === path);
  expect(sent.length).toBeGreaterThan(0);
  for (const a of sent) {
    expect(a.headers.authorization).toBeUndefined();
    expect(a.headers.cookie).toBeUndefined();
    expect(a.headers["accept-language"]).not.toBe("fr-CA");
    expect(a.headers["x-forwarded-for"]).toBeUndefined();
    expect(a.headers["user-agent"]).not.toBe("visitor-agent/1.0");
  }
});

test("a read that sends Next's router headers is refused without asking the index", async ({ request }) => {
  const path = `${activity}?limit=11`;
  await asked(true);
  for (const h of ["next-router-state-tree", "next-router-prefetch", "next-router-segment-prefetch"]) {
    const res = await request.get(path, { headers: { [h]: `x${Math.random()}` }, maxRedirects: 0 });
    expect(res.status(), h).toBe(400);
    expect(res.headers()["cache-control"]).toBe("no-store");
  }
  expect((await asked()).filter((a) => a.url === path), "nothing reached the index").toEqual([]);
});

test("what a browser and the CDN keep follows the read's class; a 503 and an error are kept nowhere", async ({ request }) => {
  const headers = async (path: string) => {
    const res = await request.get(path, { maxRedirects: 0 });
    return { status: res.status(), cache: res.headers()["cache-control"], cdn: res.headers()["vercel-cdn-cache-control"] };
  };
  expect(await headers("/v1/swarms"), "a read from memory").toEqual({ status: 200, cache: "public, max-age=5, s-maxage=5, stale-while-revalidate=30", cdn: "max-age=5, stale-while-revalidate=30" });
  expect(await headers(`/v1/swarms/${newborn.id}/repos/${enc(newborn.repo!)}/paths`), "a repository's read").toEqual({
    status: 200,
    cache: "public, max-age=5, s-maxage=30, stale-while-revalidate=300",
    cdn: "max-age=30, stale-while-revalidate=300",
  });
  expect(await headers(`/v1/swarms/${big.id}/tasks/t-0000000000`), "nothing there, briefly").toEqual({ status: 404, cache: "public, max-age=5, s-maxage=5", cdn: "max-age=5" });
  const loading = await headers(`/v1/swarms/${big.id}/tasks/${UNREAD.task}`);
  expect(loading, "an index too loaded to answer: kept nowhere").toEqual({ status: 503, cache: "no-store", cdn: undefined });
  expect(await headers("/v1/no-such-read"), "not a read").toMatchObject({ status: 404, cache: "no-store" });
});

test("every class keeps what its rule says", async () => {
  const { keeping } = await v1Query();
  expect(keeping(200, "public, max-age=3600", true), "named by a commit, never changing").toEqual({ cacheControl: "public, max-age=3600, s-maxage=3600, stale-while-revalidate=86400", cdn: "max-age=3600, stale-while-revalidate=86400" });
  expect(keeping(200, "public, max-age=1", true), "a search still counting, kept as briefly as the index says").toEqual({ cacheControl: "public, max-age=1, s-maxage=1", cdn: "max-age=1" });
  expect(keeping(200, "public, max-age=0", false), "the index's readiness, never kept").toEqual({ cacheControl: "public, max-age=0, s-maxage=0", cdn: "max-age=0" });
  for (const status of [429, 500, 502, 503, 504]) expect(keeping(status, "public, max-age=5", false), `${status}`).toEqual({ cacheControl: "no-store" });
});

test("what goes on is the index's answer byte for byte, gzipped by the index or not", async ({ request }) => {
  const reads = [`${activity}?limit=7`, "/v1/swarms", `/v1/lookup?handle=newborn&host=${enc(HOST)}`];
  try {
    for (const path of reads) {
      const plain = Buffer.from(await (await fetch(`${FAKE}${path}`, { headers: { "Accept-Encoding": "identity" } })).arrayBuffer());
      await fetch(`${FAKE}/_gzip?path=${enc(path.split("?")[0])}`);
      const zipped = await fetch(`${FAKE}${path}`, { headers: { "Accept-Encoding": "gzip" } });
      expect(zipped.headers.get("content-encoding"), "the index gzips it now").toBe("gzip");
      const res = await request.get(path, { headers: { "Accept-Encoding": "identity" } });
      expect(res.status(), path).toBe(200);
      expect(res.headers()["content-encoding"], "nothing says gzip of bytes that aren't").toBeUndefined();
      expect(Buffer.compare(await res.body(), plain), `${path} goes on as the index wrote it`).toBe(0);
    }
  } finally {
    await fetch(`${FAKE}/_gzip`);
  }
});

test("the site's own reads, and the API docs' examples, ask in the one spelling", async ({ page }) => {
  const sent: string[] = [];
  page.on("response", (r) => {
    if (new URL(r.url()).pathname.startsWith("/v1/") && r.status() === 308) sent.push(r.url());
  });
  for (const path of [`${big.base}/history`, `${big.base}/talk`, "/join"]) {
    await page.goto(path, { waitUntil: "load" });
    await page.waitForTimeout(2500);
  }
  await page.goto("/api-docs", { waitUntil: "load" });
  const curls = (await page.locator("pre").filter({ hasText: /^\$?\s*curl -s/ }).allInnerTexts()).filter((c) => !c.includes("/stream"));
  expect(curls.length, "the docs have their curl lines").toBeGreaterThan(20);
  const { canonicalQuery, readOps } = await v1Query();
  const ops = readOps(JSON.parse(readFileSync(join(WEB, "lib", "openapi.json"), "utf8")));
  for (const c of curls) {
    const u = new URL(/'([^']+)'/.exec(c)![1]);
    if (u.search.includes("%7B") || u.search.includes("{")) continue;
    const op = ops.find((o) => o.re.test(u.pathname));
    expect(op, u.pathname).toBeTruthy();
    expect(canonicalQuery(op!, u.searchParams), `${c} is in the one spelling`).toBe(u.search.slice(1));
  }
  expect(sent, "no read of the site's own was redirected").toEqual([]);
});

test("no page carries a notice while none is set", async ({ request }) => {
  for (const path of ["/", "/join", `${big.base}`]) expect(await (await request.get(path)).text(), path).not.toContain("site-banner");
});
