import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { expect, test, type Page } from "@playwright/test";
import { listen } from "./checks.mts";
import { HOST } from "./fake-index.mjs";

const BIG = `/s/${HOST}/big`;
const EMBED = `/embed/${HOST}/big`;

const server = (name: string) => test.skip(name !== "desktop", "what the server sends is the same in every browser");

test.describe("the site's own defences", () => {
  test("every kind of answer carries the policy and the headers, and only the embeds may be framed", async ({ request }, info) => {
    server(info.project.name);
    const static_ = (await (await request.get("/")).text()).match(/\/_next\/static\/[^"']+\.js/)?.[0];
    expect(static_, "the home page names a script").toBeTruthy();
    for (const path of ["/", "/learn", BIG, `${BIG}/tasks`, "/api/live", `/badge/${HOST}/big`, "/.well-known/security.txt", "/sitemap.xml", static_!, EMBED, "/no/such/page"]) {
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
      const policy = h["content-security-policy"] ?? "";
      for (const d of ["default-src 'self'", "script-src 'self' 'unsafe-inline'", "connect-src 'self'", "object-src 'none'", "base-uri 'self'", "form-action 'self'", `frame-ancestors ${embed ? "*" : "'none'"}`])
        expect(policy.split("; "), `${path} enforces ${d}`).toContain(d);
      expect(policy, `${path} allows no eval and nothing from another origin`).not.toMatch(/unsafe-eval|https?:|\*(?!$)/);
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
    for (const path of [`${BIG}/tasks/%25E0%25A4%25A`, `/s/%25E0%25A4%25A/big`, `${BIG}/agents/%25FF`, `/badge/%25E0/big`]) {
      const res = await request.get(path);
      expect([200, 404], `${path} answered ${res.status()}`).toContain(res.status());
    }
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
