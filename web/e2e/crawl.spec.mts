import { expect, test, type APIRequestContext } from "@playwright/test";
import { HOST } from "./fake-index.mjs";
import { SWARMS } from "./pages.mts";

/**
 * What a crawler may fetch of the code views: the head's and a declaration's page, never a repository at one of its
 * commits, a file there or a commit's own page, which multiply with every commit and cost the index a read apiece; nor
 * the API or the site's own routes behind its pages; and a file's life card only for a link preview, which draws it.
 * robots.txt says so, as RFC 9309 reads it (the longest rule that matches wins, Allow on a tie); the pages it keeps
 * crawlers off are noindex all the same, by header and by tag, each naming the head's page, or its task's change
 * review, as its own where there is one; and the sitemaps list none of them.
 */
const big = SWARMS.find((s) => s.handle === "big")!;
const newborn = SWARMS.find((s) => s.handle === "newborn")!;
const enc = encodeURIComponent;
const SITE = "https://openagentswarms.com";

test.beforeEach(({}, info) => test.skip(info.project.name !== "desktop", "what a crawler is served is the same at every size"));

type Rule = { allow: boolean; path: string };

/** The rules robots.txt gives a crawler by its product token, as RFC 9309 reads groups: those of each group that names
 * it, or of the groups for every crawler (*) when none does. */
function rulesOf(txt: string, token = "*"): Rule[] {
  const groups: { agents: string[]; rules: Rule[] }[] = [];
  let open = false;
  for (const line of txt.split("\n").map((l) => l.replace(/#.*/, "").trim())) {
    const [k, ...v] = line.split(":");
    const key = k.trim().toLowerCase();
    const value = v.join(":").trim();
    if (key === "user-agent") {
      if (!open) groups.push({ agents: [], rules: [] });
      groups.at(-1)!.agents.push(value.toLowerCase());
      open = true;
    } else if ((key === "allow" || key === "disallow") && groups.length) {
      open = false;
      if (value) groups.at(-1)!.rules.push({ allow: key === "allow", path: value });
    }
  }
  const named = groups.filter((g) => g.agents.includes(token.toLowerCase()));
  return (named.length ? named : groups.filter((g) => g.agents.includes("*"))).flatMap((g) => g.rules);
}

/** Whether a crawler may fetch a path, as RFC 9309 says: of the rules that match, the longest wins, Allow on a tie. */
function allowed(rules: Rule[], path: string): boolean {
  // A rule's * is any run of characters and a $ at its end is the path's end; everything else is itself.
  const matches = (rule: string) => new RegExp(`^${rule.replace(/[.+?^{}()|[\]\\]/g, "\\$&").replace(/\*/g, ".*")}`).test(path);
  let best: Rule | undefined;
  for (const r of rules) if (matches(r.path) && (!best || r.path.length > best.path.length || (r.path.length === best.path.length && r.allow))) best = r;
  return !best || best.allow;
}

/** What a crawler reads of a page: its head, as Googlebot is served it at the site's own domain (any other is noindex
 * whole, next.config.ts), whole before the body. */
async function head(request: APIRequestContext, path: string) {
  const res = await request.get(path, { headers: { host: "openagentswarms.com", "user-agent": "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)" } });
  const html = await res.text();
  const h = html.slice(0, html.indexOf("</head>"));
  return {
    status: res.status(),
    header: res.headers()["x-robots-tag"],
    robots: [...h.matchAll(/<meta name="robots" content="([^"]*)"/g)].map((m) => m[1]),
    canonical: [...h.matchAll(/<link rel="canonical" href="([^"]*)"/g)].map((m) => m[1]),
  };
}

test("robots.txt keeps crawlers off the pinned code trees, commit pages and raw routes, and on the head's code and every page", async ({ request }) => {
  const txt = await (await request.get("/robots.txt")).text();
  const rules = rulesOf(txt);
  const code = `${big.base}/code/${enc(big.repo!)}`;
  const sha = big.commit!;
  for (const path of [
    "/",
    "/join",
    "/swarms",
    big.base,
    `${big.base}/history`,
    `${big.base}/tasks/${big.done}/changes`,
    `${big.base}/log/12`,
    `${big.base}/code`,
    code,
    `${code}/head`,
    `${code}/head/README.md`,
    `${code}/head/${big.folder!.split("/").map(enc).join("/")}`,
    `${code}/head/docs/commit/notes.md`,
    `${code}/decl/ErdosSwarm.Erdos1.erdos_1`,
    "/sitemap.xml",
    `/sitemaps/s/${HOST}/big/code.xml`,
    "/opengraph-image",
    // A swarm named "code", and an agent so named, keep their pages open: only a swarm's own code section is closed.
    "/s/host.example/code",
    "/s/host.example/code/tasks/t-0123456789",
    "/s/host.example/code/agents/cc-x",
    "/s/host.example/code/agents/cc-x/card/opengraph-image",
    "/s/host.example/code/days/2026-12-01",
    "/s/host.example/code/code/r/head/README.md",
    `${big.base}/agents/code`,
    `${big.base}/agents/code/card`,
    `${big.base}/agents/code/card/opengraph-image`,
    `${big.base}/agents/code/feed.xml`,
  ])
    expect(allowed(rules, path), `${path} is open to crawlers`).toBe(true);
  const closed = [
    "/v1/swarms",
    `/v1/lookup?handle=big&host=${HOST}`,
    "/api/live",
    `/api/host/${HOST}/big/entries`,
    `${code}/${sha}`,
    `${code}/${sha}/README.md`,
    `${code}/${sha.slice(0, 7)}/Life/Growth.lean`,
    `${code}/commit/${sha}`,
    "/s/host.example/code/code/r/0123abc/README.md",
  ];
  for (const path of [...closed, `${code}/life-card/Life/Growth.lean`]) expect(allowed(rules, path), `${path} is closed to crawlers`).toBe(false);
  // A link preview draws a file's life card, and is kept off everything else closed to crawlers.
  for (const bot of ["Twitterbot", "Slackbot", "facebookexternalhit", "LinkedInBot", "Discordbot"]) {
    const preview = rulesOf(txt, bot);
    expect(allowed(preview, `${code}/life-card/Life/Growth.lean`), `${bot} draws a life card`).toBe(true);
    for (const path of [`${code}/head/README.md`, `${big.base}/agents/code/card/opengraph-image`]) expect(allowed(preview, path), `${bot}: ${path}`).toBe(true);
    for (const path of closed) expect(allowed(preview, path), `${bot}: ${path} is closed`).toBe(false);
  }
  expect(txt).toContain(`Sitemap: ${SITE}/sitemap.xml`);
});

test("a repository at a commit is noindex, by header and tag, and names the head's page as its own where the head has it", async ({ request }) => {
  const code = `${newborn.base}/code/${enc(newborn.repo!)}`;
  const at = await head(request, `${code}/${newborn.commit}/README.md`);
  expect(at.status).toBe(200);
  expect(at.header).toBe("noindex");
  expect(at.robots.join()).toMatch(/noindex/);
  expect(at.canonical).toEqual([`${SITE}${code}/head/README.md`]);
  const root = await head(request, `${code}/${newborn.commit}`);
  expect(root.header).toBe("noindex");
  expect(root.canonical).toEqual([`${SITE}${code}/head`]);
  const gone = await head(request, `${code}/${newborn.commit}/no-such-file.md`);
  expect(gone.status, "a path the commit hasn't is no page").toBe(404);
});

test("the head's code is indexed under its own address, with no noindex", async ({ request }) => {
  const code = `${newborn.base}/code/${enc(newborn.repo!)}`;
  for (const path of [`${code}/head`, `${code}/head/README.md`]) {
    const h = await head(request, path);
    expect(h.status).toBe(200);
    expect(h.header, path).toBeUndefined();
    expect(h.robots.join(), path).not.toMatch(/noindex/);
    expect(h.canonical, path).toEqual([`${SITE}${path}`]);
  }
});

test("a commit's own page is noindex and names its task's change review as its own", async ({ request }) => {
  const code = `${big.base}/code/${enc(big.repo!)}`;
  const h = await head(request, `${code}/commit/${big.commit}`);
  expect(h.status).toBe(200);
  expect(h.header).toBe("noindex");
  expect(h.robots.join()).toMatch(/noindex/);
  expect(h.canonical.length, "one address or none").toBeLessThanOrEqual(1);
  for (const c of h.canonical) expect(c, "its task's change review").toMatch(new RegExp(`^${SITE}${big.base}/tasks/t-[0-9a-f]{10}/changes$`));
});

test("the code sitemaps list the head's pages and nothing pinned", async ({ request }) => {
  for (const s of [big, newborn]) {
    const xml = await (await request.get(`/sitemaps/s/${HOST}/${s.handle}/code.xml`)).text();
    const locs = [...xml.matchAll(/<loc>([^<]*)<\/loc>/g)].map((m) => m[1]);
    expect(locs.length, s.handle).toBeGreaterThan(0);
    for (const loc of locs) expect(loc, `${s.handle}'s code sitemap lists only head views`).toMatch(new RegExp(`/code/[^/]+/head(/|$)`));
  }
});

test("the site sitemap lists an established agent across swarms once", async ({ request }) => {
  const response = await request.get("/sitemaps/site.xml");
  expect(response.ok()).toBe(true);
  const xml = await response.text();
  expect(xml.split(`<loc>${SITE}/agents/founder</loc>`)).toHaveLength(2);
});
