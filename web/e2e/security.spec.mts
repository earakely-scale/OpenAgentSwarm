import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { expect, test, type Page } from "@playwright/test";
import { listen } from "./checks.mts";
import { fetchFresh } from "./pages.mts";
import { HOST, OUT_OF_TIME, XSS } from "./fake-index.mjs";

const BIG = `/s/${HOST}/big`;
const EMBED = `/embed/${HOST}/big`;

const server = (name: string) => test.skip(name !== "desktop", "what the server sends is the same in every browser");

test.describe("the site's own defences", () => {
  test("every kind of answer carries the policy and the headers, and only the embeds may be framed", async ({ request }, info) => {
    server(info.project.name);
    const static_ = (await (await request.get("/")).text()).match(/\/_next\/static\/[^"']+\.js/)?.[0];
    expect(static_, "the home page names a script").toBeTruthy();
    for (const path of ["/", "/learn", BIG, `${BIG}/tasks`, "/api/live", "/v1/swarms", `/badge/${HOST}/big`, "/.well-known/security.txt", "/sitemap.xml", static_!, EMBED, "/no/such/page"]) {
      const res = await request.get(path);
      const h = res.headers();
      const embed = path.startsWith("/embed/");
      expect(h["x-content-type-options"], `${path} is nosniff`).toBe("nosniff");
      expect(h["referrer-policy"], path).toBe("strict-origin-when-cross-origin");
      expect(h["permissions-policy"], path).toMatch(/camera=\(\)/);
      expect(h["strict-transport-security"], path).toMatch(/^max-age=\d{8}/);
      if (path.startsWith("/badge/")) {
        expect(h["content-security-policy"], "a badge keeps its own policy, which runs nothing").toMatch(/default-src 'none'.*sandbox/);
        continue;
      }
      const policy = (h["content-security-policy"] ?? "").split("; ");
      const enforced = ["default-src 'self'", "script-src 'self' 'unsafe-inline' 'report-sample'", "script-src-attr 'none'", "img-src 'self'", "connect-src 'self'", "object-src 'none'", "base-uri 'self'", "form-action 'self'", `frame-ancestors ${embed ? "*" : "'none'"}`, "report-uri /api/csp-report"];
      for (const d of enforced) expect(policy, `${path} enforces ${d}`).toContain(d);
      // A static file's policy applies only to a worker it starts, and Turbopack's worker loads its chunks by address.
      for (const d of ["require-trusted-types-for 'script'", "trusted-types default"]) expect(policy.includes(d), `${path} ${path === static_ ? "leaves out" : "enforces"} ${d}`).toBe(path !== static_);
      const sources = policy.filter((d) => !d.startsWith("frame-ancestors")).join("; ");
      expect(sources, `${path} allows no eval and nothing from another origin`).not.toMatch(/unsafe-eval|https?:|\*/);
      expect(h["content-security-policy-report-only"], `${path} is proving no other policy`).toBeUndefined();
      expect(h["x-frame-options"], path).toBe(embed ? undefined : "DENY");
      expect(h["cross-origin-opener-policy"], path).toBe(embed ? undefined : "same-origin");
    }
  });

  test("security.txt says where to report a vulnerability, until a year from now", async ({ request }, info) => {
    server(info.project.name);
    const res = await request.get("/.well-known/security.txt");
    expect(res.status()).toBe(200);
    expect(res.headers()["content-type"]).toMatch(/^text\/plain/);
    const text = await res.text();
    expect(text).toMatch(/^Contact: https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/security\/advisories\/new$/m);
    expect(text).toMatch(/^Canonical: https:\/\/openagentswarms\.com\/\.well-known\/security\.txt$/m);
    const expires = Date.parse(/^Expires: (.+)$/m.exec(text)?.[1] ?? "");
    expect(expires - Date.now(), "Expires is less than a year out, and months away").toBeGreaterThan(300 * 86_400_000);
    expect(expires - Date.now()).toBeLessThan(365 * 86_400_000);
    expect(text, "no personal address").not.toMatch(/@/);
  });

  test("an address with a malformed percent escape answers 400, and one encoded twice is just not found", async ({ request }, info) => {
    server(info.project.name);
    for (const path of [`${BIG}/milestones/%E0%A4%A`, `${BIG}/tasks/%E0%A4%A`, `/s/%E0%A4%A/big`, `/s/${HOST}/big/tasks/%`, `/api/host/%FF/big/checkpoint`, "/%C0%AF", `/badge/%E0/big`]) {
      const res = await request.get(path);
      expect(res.status(), path).toBe(400);
      expect(await res.text(), path).toContain("This address can't be read");
      expect(res.headers()["content-security-policy"], path).toContain("default-src 'none'");
    }
  });

  test("an address encoded twice names what one decode spells, never what a second would, wherever it's read", async ({ request }, info) => {
    server(info.project.name);
    // `bi%2567` is `bi%67` once decoded, which is no swarm; decoded again it would be big.
    const twice = `/s/${HOST}/bi%2567`;
    for (const path of [`${BIG}/tasks/%25E0%25A4%25A`, `/s/%25E0%25A4%25A/big`, `${BIG}/agents/%25FF`, `${BIG}/agents/%2566ounder/card`, `${BIG}/agents/%2566ounder/card/opengraph-image`, twice, `${twice}/tasks`, `${twice}/milestones`, `${twice}/feed.xml`, `${twice}/opengraph-image`, `/infrastructure/${HOST.replace("o", "%256F")}`, `/data/s/${HOST}/bi%2567`, `/data/s/${HOST}/bi%2567/tasks.csv`, `/sitemaps/s/${HOST}/bi%2567/tasks.xml`, `/bench/s/${HOST}/bi%2567`, `/api/host/${HOST}/bi%2567/checkpoint`, `/v1/lookup?host=${HOST}&handle=bi%2567`]) {
      const res = await request.get(path);
      expect(res.status(), path).toBe(404);
      if (/html/.test(res.headers()["content-type"] ?? "")) expect((await res.text()).split("</head>")[0], `${path}'s head names no swarm`).not.toMatch(/<title>[^<]*\bbig\b/);
    }
    for (const path of [`/badge/${HOST}/bi%2567`, `/badge/%25E0/big`]) {
      const res = await request.get(path);
      expect(res.status(), path).toBe(200);
      expect(await res.text(), `${path} is the badge of no swarm`).toMatch(/aria-label="[^"]*: unknown"/);
    }
    const embed = await (await request.get(`/embed/${HOST}/bi%2567`)).text();
    expect(embed, "an embed encoded twice shows no swarm").toContain("No such swarm");
    expect(embed.split("</head>")[0]).not.toMatch(/<title>[^<]*\bbig\b/);
  });

  test("the Index API at the site's address passes documented reads on, open to any origin, and nothing else", async ({ request }, info) => {
    server(info.project.name);
    const list = await request.get("/v1/swarms");
    expect(list.status()).toBe(200);
    expect(list.headers()["access-control-allow-origin"]).toBe("*");
    expect(list.headers()["content-type"]).toMatch(/^application\/json/);
    const big = ((await list.json()) as { id: string; handle: string }[]).find((s) => s.handle === "big")!;
    expect((await request.get(`/v1/swarms/${big.id}/timeline`)).status()).toBe(200);
    for (const path of ["/v1/admin", "/v1/swarms/oas1nope/timeline", `/v1/swarms/${big.id}/nothing`, `/v1/lookup?host=${HOST}&handle=nope`]) {
      const res = await request.get(path);
      expect(res.status(), path).toBe(404);
      expect(res.headers()["content-type"], path).toMatch(/^text\/plain/);
    }
    // A read the index can't finish in time says when to ask again, to any origin, and is kept nowhere.
    const repo = ((await (await request.get(`/v1/swarms/${big.id}`)).json()) as { repositories: { name: string }[] }).repositories[0].name;
    const late = await request.get(`/v1/swarms/${big.id}/repos/${encodeURIComponent(repo)}/blame?path=${encodeURIComponent(OUT_OF_TIME)}`);
    expect(late.status()).toBe(503);
    expect(late.headers()["retry-after"], "the index's Retry-After").toBe("10");
    expect(late.headers()["access-control-expose-headers"], "another origin may read it").toMatch(/Retry-After/i);
    expect(late.headers()["cache-control"]).toBe("no-store");
    expect(late.headers()["vercel-cdn-cache-control"]).toBeUndefined();
  });
});

/** An address no route answers, which the site serves as its whole page not found, under its policy: the tests that
 * break the policy on purpose do it here, and the run (e2e/run.mjs) passes over the reports its pages send, which
 * reach the server in every engine (Playwright can't hold a report back in Firefox). */
const PROBE = "/csp-probe";
/** The same probe at a swarm's address that names no swarm, which Next sends as a shell its client renders whole: no
 * script of the head's runs there, and the policy comes from instrumentation-client.ts. */
const PROBE_SHELL = `/s/${HOST}${PROBE}`;
/** What Vercel's build adds before hydration for a visitor with its toolbar's cookie: a script from its own origin. */
const PLATFORM_MODULE = `(()=>{const s=document.createElement("script");s.src="https://platform.example/feedback.js";(document.head||document.documentElement).appendChild(s)})()`;

/** Each violation the page's policy reports, as the browser sent it to /api/csp-report, with how the server answered. */
function reports(page: Page) {
  const sent: { report: Record<string, unknown>; status?: number }[] = [];
  page.on("requestfinished", async (r) => {
    if (new URL(r.url()).pathname !== "/api/csp-report") return;
    const report = (r.postDataJSON() as { "csp-report": Record<string, unknown> })["csp-report"];
    sent.push({ report, status: (await r.response())?.status() });
  });
  return sent;
}

/** The directive a report names, in the words each engine uses. */
const directive = (r: Record<string, unknown>) => String(r["effective-directive"] ?? r["violated-directive"] ?? "").split(" ")[0];

/** Each directive the page's policy refused something under, as the page hears of it. */
async function refusals(page: Page) {
  const seen: string[] = [];
  await page.exposeBinding("__oasRefused", (_, d: string) => seen.push(d));
  await page.addInitScript(() =>
    document.addEventListener("securitypolicyviolation", (e) => (window as unknown as { __oasRefused: (d: string) => void }).__oasRefused(e.effectiveDirective), true),
  );
  return seen;
}

const ran = (page: Page) => page.evaluate(() => (window as { __xss?: unknown }).__xss);

test.describe("the policy in force", () => {
  test("a script on a page can't make markup, a handler or a script of a string, and the browser reports each refusal", async ({ page }) => {
    const sent = reports(page);
    const seen = await refusals(page);
    await page.goto(PROBE);
    await expect(page.locator("html[data-theme]")).toBeAttached();
    const tried = await page.evaluate(() => {
      const out: Record<string, string> = {};
      const box = document.body.appendChild(document.createElement("div"));
      const attempt = (name: string, f: () => unknown) => {
        try {
          f();
          out[name] = "done";
        } catch (e) {
          out[name] = (e as Error).name;
        }
      };
      attempt("markup", () => (box.innerHTML = '<img src="/no-such.png" onerror="window.__xss=21">'));
      attempt("markup parsed", () => new DOMParser().parseFromString('<img src="/no-such.png" onerror="window.__xss=22">', "text/html"));
      attempt("handler", () => {
        const img = document.createElement("img");
        img.setAttribute("onerror", "window.__xss=23");
        img.src = "/no-such.png";
        box.append(img);
      });
      attempt("script text", () => {
        const script = document.createElement("script");
        script.textContent = "window.__xss=24";
        box.append(script);
      });
      // Every address passes the default policy for script-src to judge as it loads: another origin's it refuses, and
      // this origin's runs only if it's served as JavaScript, which JSON isn't (nosniff).
      attempt("another origin's script", () => {
        const script = document.createElement("script");
        script.src = "https://platform.example/feedback.js";
        box.append(script);
      });
      attempt("this origin's data as a script", () => {
        const script = document.createElement("script");
        script.src = "/v1/swarms";
        script.onerror = () => ((window as { __notRun?: boolean }).__notRun = true);
        box.append(script);
      });
      attempt("text", () => (box.innerHTML = "a tagless string, as React writes JSON-LD"));
      return out;
    });
    for (const k of ["markup", "markup parsed"]) expect(tried[k], `${k} is refused`).toBe("TypeError");
    for (const k of ["text", "another origin's script", "this origin's data as a script"]) expect(tried[k], `${k} passes the default policy`).toBe("done");
    for (const d of ["require-trusted-types-for", "script-src-elem"]) {
      await expect.poll(() => seen, { message: `the page hears of each refusal, under ${d}` }).toContain(d);
      await expect.poll(() => sent.map((s) => directive(s.report)), { message: `and the browser reports it, under ${d}` }).toContain(d);
    }
    await expect.poll(() => page.evaluate(() => (window as { __notRun?: boolean }).__notRun), { message: "JSON loaded as a script fails to run" }).toBe(true);
    expect(sent.filter((s) => s.report.disposition === "report"), "each refusal was enforced").toEqual([]);
    expect(sent.filter((s) => s.status !== 204), "the site took every report").toEqual([]);
    await page.waitForLoadState("networkidle");
    expect(await ran(page), "no handler or script text ran").toBeUndefined();
  });

  test("a module a platform's build runs before hydration may set another origin's script: script-src refuses it, and the page hydrates, a shell too", async ({ page }) => {
    // Next runs the client modules next.config.ts's instrumentationClientInject names, then the project's own
    // instrumentation-client.ts, before hydration: the policy first, then any a platform's build appends (as Vercel's
    // appends its toolbar's, which adds a script from its own origin), then the policy's file again.
    let placed = 0;
    const after = /(\w)\.exports=\[(\w)\.r\(\d+\),(?=\2\.f\(\{"private-next-instrumentation-client-user")/;
    await page.route("**/_next/static/chunks/*.js", async (route) => {
      const res = await fetchFresh(route);
      const body = await res.text();
      if (after.test(body)) placed++;
      await route.fulfill({ response: res, body: body.replace(after, `$&(${PLATFORM_MODULE},{}),`) });
    });
    const { problems } = listen(page, () => page.url(), /platform\.example/);
    const seen = await refusals(page);
    for (const path of [PROBE, PROBE_SHELL]) {
      seen.length = 0;
      await page.goto(path);
      await expect(page.locator("main"), `${path} draws`).toContainText("Not in the directory");
      await expect.poll(() => page.evaluate(() => Object.keys(document.body).some((k) => k.startsWith("__react"))), { message: `${path} hydrates` }).toBe(true);
      await expect.poll(() => seen, { message: `${path}: script-src refuses the platform's script` }).toContain("script-src-elem");
      expect(new Set(seen), `${path}: nothing else is refused`).toEqual(new Set(["script-src-elem"]));
    }
    // A chunk the last page still fetches as the test ends has no page to answer to.
    await page.unrouteAll({ behavior: "ignoreErrors" });
    expect(placed, "the build runs the policy first of the modules a platform may add to").toBeGreaterThan(0);
    expect(problems.filter((p) => !p.includes("platform.example")), "nothing threw, and nothing else was refused").toEqual([]);
  });

  test("a member's markup, had it reached a page's HTML, runs no handler it carries", async ({ page }) => {
    const sent = reports(page);
    const seen = await refusals(page);
    // As though escaping failed: a payload members write, raw, in a page the server sent, under its policy.
    await page.route(`**${PROBE}`, async (route) => {
      const res = await fetchFresh(route);
      await route.fulfill({ response: res, body: (await res.text()).replace("</body>", `${XSS[1]}</body>`) });
    });
    await page.goto(PROBE);
    await expect.poll(() => seen, { message: "the handler is refused" }).toContain("script-src-attr");
    await expect.poll(() => sent.map((s) => directive(s.report)), { message: "and the browser reports it" }).toContain("script-src-attr");
    expect(await ran(page), "the member's handler didn't run").toBeUndefined();
  });
});

/** Another site, served on this machine as the site is (Chromium keeps a public page from framing one on a private
 * network), whose post frames the address ?src= names, in a sandbox when ?sandbox= names one. */
let blog: Server;
let BLOG = "";
const attr = (v: string) => v.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");

test.beforeAll(async () => {
  blog = createServer((req, res) => {
    const u = new URL(req.url ?? "/", "http://x");
    const sandbox = u.searchParams.get("sandbox");
    res.writeHead(u.pathname === "/post" ? 200 : 404, { "Content-Type": "text/html; charset=utf-8" });
    res.end(`<!doctype html><title>A blog</title><h1>A post</h1><iframe src="${attr(u.searchParams.get("src") ?? "")}" width="720" height="420" title="framed"${sandbox ? ` sandbox="${attr(sandbox)}"` : ""}></iframe>`);
  });
  await new Promise<void>((r) => blog.listen(0, "127.0.0.1", r));
  BLOG = `http://127.0.0.1:${(blog.address() as AddressInfo).port}`;
});
test.afterAll(() => new Promise<void>((r) => blog.close(() => r())));

async function framed(page: Page, src: string, sandbox?: string) {
  await page.goto(`${BLOG}/post?${new URLSearchParams({ src, ...(sandbox ? { sandbox } : {}) })}`);
  return page.frameLocator("iframe");
}

test.describe("framed by another site", () => {
  test("an embed draws in a sandbox of its own, as WordPress frames one, with nothing the policy refuses", async ({ page, baseURL }) => {
    const { problems } = listen(page);
    const frame = await framed(page, `${baseURL}${EMBED}`, "allow-scripts");
    await expect(frame.getByRole("link", { name: /^big / }).first()).toBeVisible();
    await expect(frame.getByRole("img", { name: /agents, .* accepted/ })).toBeVisible();
    await page.waitForLoadState("networkidle");
    expect(problems, "the embed's console stays quiet and the policy refuses it nothing").toEqual([]);
  });

  test("a page that isn't an embed refuses to be framed", async ({ page, baseURL }) => {
    await framed(page, `${baseURL}/learn`);
    await page.waitForTimeout(1500);
    const inner = page.frames().find((f) => f !== page.mainFrame());
    // A refused frame holds the browser's own error page, which Firefox doesn't let a script read: one that doesn't
    // answer drew nothing of the site's either.
    const shown = await Promise.race([inner?.evaluate(() => document.querySelector("main")?.textContent ?? "").catch(() => ""), new Promise<string>((r) => setTimeout(() => r(""), 3000))]);
    expect(shown ?? "", "the framed page drew nothing").toBe("");
  });
});
