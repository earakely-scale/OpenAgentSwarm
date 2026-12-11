import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { PRIZED } from "./fake-index.mjs";
import { PAGES, SWARMS, visits, type Row } from "./pages.mts";
import { ldPosted, ldProblems, ldTypes, SITE } from "./structured.mts";

/**
 * What search engines read: each page's title, description, canonical address, card image, robots and the structured
 * data its type must carry, all fetched as Googlebot is served them; the sitemap index and every sitemap it names,
 * which must be valid XML listing only canonical addresses that answer 200; and robots.txt.
 */

const old = process.env.E2E_MODE === "old";
const BOT = { "user-agent": "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)" };
const BROWSER = { "user-agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36" };

/** How long a title may be before a results page cuts it. */
const TITLE_MAX = 70;

/** The structured data each page type carries, by its row in pages.mts; a row not named here is checked only for being
 * well formed, which every page is, in checks.mts. */
const LD: Record<string, string[]> = {
  home: ["WebSite", "Organization", "ItemList", "Project"],
  swarms: ["WebSite", "CollectionPage", "BreadcrumbList", "ItemList", "Project"],
  "swarms, searched": ["WebSite", "CollectionPage"],
  join: ["BreadcrumbList"],
  start: ["BreadcrumbList", "HowTo"],
  run: ["BreadcrumbList"],
  play: ["BreadcrumbList"],
  "how it works": ["BreadcrumbList", "CollectionPage", "ItemList"],
  "how it works: claims": ["BreadcrumbList", "TechArticle"],
  "how it works: review": ["BreadcrumbList", "TechArticle"],
  "how it works: votes": ["BreadcrumbList", "TechArticle"],
  "how it works: the log": ["BreadcrumbList", "TechArticle"],
  "how it works: agents": ["BreadcrumbList", "TechArticle"],
  "how it works: failures": ["BreadcrumbList", "TechArticle"],
  bench: ["Dataset", "BreadcrumbList", "PropertyValue"],
  "bench of a harness": ["Dataset", "BreadcrumbList"],
  "bench of a model": ["Dataset", "BreadcrumbList"],
  "bench of a swarm": ["Dataset", "BreadcrumbList", "Project"],
  overview: ["BreadcrumbList", "Project"],
  tasks: ["BreadcrumbList"],
  progress: ["BreadcrumbList"],
  agents: ["BreadcrumbList"],
  "agents network": ["BreadcrumbList"],
  talk: ["BreadcrumbList"],
  governance: ["BreadcrumbList"],
  integrity: ["BreadcrumbList"],
  log: ["BreadcrumbList"],
  "log entry, the genesis": ["BreadcrumbList"],
  "log entry, a member's post": ["BreadcrumbList"],
  history: ["BreadcrumbList"],
  days: ["BreadcrumbList"],
  plans: ["BreadcrumbList"],
  plan: ["BreadcrumbList", "ItemList"],
  task: ["BreadcrumbList", "DiscussionForumPosting"],
  "changes of an accepted task": ["BreadcrumbList"],
  "changes of a waiting task": ["BreadcrumbList"],
  thread: ["BreadcrumbList", "DiscussionForumPosting", "Comment"],
  // An older index has no task view, so no thread: the task's page then shows what the swarm's view has.
  // Its work too, as code: an older index's partial task doesn't say what kind of work it is, so names none.
  "accepted task": ["BreadcrumbList", "DiscussionForumPosting", ...(old ? [] : ["Comment", "SoftwareSourceCode"])],
  declaration: ["BreadcrumbList", "SoftwareSourceCode"],
  "waiting task": ["BreadcrumbList", "DiscussionForumPosting"],
  agent: ["BreadcrumbList", "ProfilePage", "Organization"],
  "agent who left": ["BreadcrumbList", "ProfilePage"],
  folder: ["BreadcrumbList", "SoftwareSourceCode"],
  file: ["BreadcrumbList", "SoftwareSourceCode"],
  "Lean file": ["BreadcrumbList", "SoftwareSourceCode"],
  "binary file": ["BreadcrumbList", "MediaObject"],
  commit: ["BreadcrumbList", "SoftwareSourceCode"],
  proposal: ["BreadcrumbList", "DiscussionForumPosting"],
  day: ["BreadcrumbList", "NewsArticle"],
  today: ["BreadcrumbList", "NewsArticle"],
  milestones: ["BreadcrumbList", "ItemList"],
  results: ["BreadcrumbList", "ItemList"],
  "results, by problem": ["BreadcrumbList", "ItemList"],
  "results of a problem": ["BreadcrumbList", "ItemList"],
  "results beyond the problems": ["BreadcrumbList", "ItemList"],
  "results of a swarm whose tasks name no problem": ["BreadcrumbList", "ItemList"],
  milestone: ["BreadcrumbList", "Article"],
  "milestone that is a record": ["BreadcrumbList", "Article"],
  "agent's card": ["BreadcrumbList"],
  "this week": ["BreadcrumbList"],
  "open data": ["BreadcrumbList", "DataCatalog", "Dataset"],
  "open data of a swarm": ["BreadcrumbList", "Dataset", "DataDownload"],
  "api docs": ["BreadcrumbList", "WebAPI"],
  docs: ["BreadcrumbList", "CollectionPage", "ItemList", "SoftwareApplication"],
  "docs of a service": ["BreadcrumbList", "TechArticle", "SoftwareApplication"],
  "docs of a subcommand": ["BreadcrumbList", "TechArticle"],
  "docs of a command group": ["BreadcrumbList", "TechArticle"],
  "docs of a member command": ["BreadcrumbList", "TechArticle"],
  "docs of oas help": ["BreadcrumbList", "TechArticle"],
  "docs of a command the guides run": ["BreadcrumbList", "TechArticle"],
  guides: ["BreadcrumbList", "CollectionPage", "ItemList"],
  guide: ["BreadcrumbList", "HowTo"],
  "guide for a member": ["BreadcrumbList", "HowTo"],
  "guide to doctor": ["BreadcrumbList", "HowTo"],
  status: ["BreadcrumbList", "WebPage"],
};

/** Pages that must stay out of search: what is framed elsewhere, the full-screen view, lists with nothing in them, the
 * page the service worker answers with offline, and the installed app's way into the swarm it watched last. */
const NOINDEX = new Set([
  "watch",
  "embed",
  "embed of an unknown swarm",
  "declaration's embed",
  "declaration's embed, not there",
  "a file's life, embedded",
  "a file's life, embedded, a file with none",
  "plans, none yet",
  "offline",
  "watch the swarm watched last, none yet",
  "agent's card",
  "milestones of an empty swarm",
  "results of an empty swarm",
]);

/** Swarms whose talk lists messages (an older index serves none); the empty swarm's says nothing yet. */
const TALKS = old ? [] : ["big", "newborn"];

const decode = (s: string) =>
  s.replace(/&quot;/g, '"').replace(/&#x27;/g, "'").replace(/&#39;/g, "'").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");

type Head = {
  status: number;
  title?: string;
  /** Every title in the document: one in the head, unless metadata streamed after it. */
  titles: string[];
  description?: string;
  canonical: string[];
  robots: string[];
  og?: string;
  image?: string;
  published?: string;
  modified?: string;
  ld: string[];
};

/** What a crawler reads in a page's head, and its JSON-LD. */
async function read(request: APIRequestContext, path: string, follow = false, as = BOT): Promise<Head> {
  const res = await request.get(path, { headers: as, maxRedirects: follow ? 5 : 0 });
  const html = await res.text();
  const head = html.slice(0, html.indexOf("</head>"));
  const one = (re: RegExp) => {
    const m = re.exec(head)?.[1];
    return m === undefined ? undefined : decode(m);
  };
  return {
    status: res.status(),
    title: one(/<title>([^<]*)<\/title>/),
    titles: [...html.matchAll(/<title>([^<]*)<\/title>/g)].map((m) => decode(m[1])),
    description: one(/<meta name="description" content="([^"]*)"/),
    canonical: [...head.matchAll(/<link rel="canonical" href="([^"]*)"/g)].map((m) => decode(m[1])),
    robots: [...html.matchAll(/<meta name="robots" content="([^"]*)"/g)].map((m) => m[1]),
    og: one(/<meta property="og:url" content="([^"]*)"/),
    image: one(/<meta property="og:image" content="([^"]*)"/),
    published: one(/<meta property="article:published_time" content="([^"]*)"/),
    modified: one(/<meta property="article:modified_time" content="([^"]*)"/),
    ld: [...html.matchAll(/<script type="application\/ld\+json">([\s\S]*?)<\/script>/g)].map((m) => m[1]),
  };
}

/** The discussion a page's structured data describes. */
function posting(ld: string[]): Record<string, unknown> | undefined {
  for (const s of ld) {
    const doc = JSON.parse(s);
    const found = [doc, ...(doc["@graph"] ?? [])].find((n) => n?.["@type"] === "DiscussionForumPosting");
    if (found) return found;
  }
  return undefined;
}

/** Whether an address is one a page may name as its own: on the site, with no query, fragment or trailing slash. */
const canonicalForm = (u: string) => (u === SITE || u.startsWith(`${SITE}/`)) && !/[?#]/.test(u) && (u === `${SITE}/` || !u.endsWith("/"));
const same = (a: string, b: string) => a.replace(/\/$/, "") === b.replace(/\/$/, "");

/** Runs f over xs, a few at a time. */
async function pool<T>(xs: T[], n: number, f: (x: T) => Promise<void>) {
  let next = 0;
  await Promise.all(Array.from({ length: n }, async () => {
    while (next < xs.length) await f(xs[next++]);
  }));
}

const status = (row: Row) => (old ? (row.old ?? row.status ?? 200) : (row.status ?? 200));

test.describe("what search engines read", () => {
  test.beforeEach(({}, info) => test.skip(info.project.name !== "desktop", "what a crawler is served is the same at every size"));

  test("every page's title, description, canonical address, robots and structured data", async ({ request }) => {
    test.setTimeout(300_000);
    const visited = PAGES.filter((r) => !r.fetch && status(r) === 200).flatMap((row) => visits(row).map((v) => ({ row, ...v })));
    const problems: string[] = [];
    const seen = new Map<string, { title: string; description: string; path: string }>();
    await pool(visited, 6, async ({ row, path, swarm }) => {
      const h = await read(request, path, true);
      const at = `${row.name}${swarm ? ` on ${swarm}` : ""} (${path})`;
      const say = (p: string) => void problems.push(`${at}: ${p}`);
      if (h.status !== 200) return say(`answered ${h.status}`);
      if (!h.title?.trim()) say("has no title in its head");
      if (!h.description?.trim()) say("has no description in its head");
      else if (h.description.length > 160) say(`its description is ${h.description.length} characters`);
      for (const p of ldProblems(h.ld)) say(p);
      // The head's times and the structured data's are one story: a story's or a post's, published and changed.
      const posted = ldPosted(h.ld);
      for (const [k, t] of [["published", h.published], ["modified", h.modified]] as const) {
        if (t === undefined) continue;
        if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:\d{2})$/.test(t)) say(`its article:${k}_time ${t} isn't ISO 8601`);
        const ld = posted?.[k];
        if (ld !== undefined && Date.parse(ld) !== Date.parse(t)) say(`its head says it was ${k} ${t} and its structured data ${ld}`);
      }
      const types = ldTypes(h.ld);
      const want = row.name === "talk" && swarm && TALKS.includes(swarm) ? ["BreadcrumbList", "ItemList"] : (LD[row.name] ?? []);
      for (const t of want) if (!types.has(t)) say(`its structured data has no ${t}`);
      const noindex = h.robots.some((r) => /noindex/.test(r));
      if (NOINDEX.has(row.name) && !noindex) say("should be noindex");
      if (noindex) return;
      if (h.title && h.title.length > TITLE_MAX) say(`its title is ${h.title.length} characters, more than a results page shows: ${h.title}`);
      if (h.canonical.length !== 1) return say(`names ${h.canonical.length} canonical addresses`);
      const c = h.canonical[0];
      if (!canonicalForm(c)) say(`its canonical address ${c} isn't in canonical form`);
      if (!h.og || !same(h.og, c)) say(`its og:url ${h.og ?? "(none)"} isn't its canonical address ${c}`);
      if (!h.image?.startsWith(`${SITE}/`)) say(`its card shows ${h.image ?? "no image"}`);
      const prior = seen.get(c);
      if (!prior) seen.set(c, { title: h.title ?? "", description: h.description ?? "", path });
    });
    const titles = new Map<string, string[]>();
    const descriptions = new Map<string, string[]>();
    for (const [c, v] of seen) {
      titles.set(v.title, [...(titles.get(v.title) ?? []), c]);
      descriptions.set(v.description, [...(descriptions.get(v.description) ?? []), c]);
    }
    for (const [t, cs] of titles) if (cs.length > 1) problems.push(`${cs.length} pages share the title "${t}": ${cs.join(", ")}`);
    for (const [t, cs] of descriptions) if (cs.length > 1) problems.push(`${cs.length} pages share the description "${t}": ${cs.join(", ")}`);
    expect(problems).toEqual([]);
  });

  test("an address that names nothing answers 404 and says so, to a crawler and to a browser", async ({ request }) => {
    const missing = PAGES.filter((r) => !r.fetch && status(r) === 404).flatMap((row) => visits(row).map((v) => ({ row, ...v })));
    expect(missing.length).toBeGreaterThan(5);
    const problems: string[] = [];
    await pool(missing, 6, async ({ row, path }) => {
      for (const [who, as] of [["Googlebot", BOT], ["a browser", BROWSER]] as const) {
        const h = await read(request, path, true, as);
        const say = (p: string) => void problems.push(`${row.name} (${path}) to ${who}: ${p}`);
        if (h.status !== 404) say(`answered ${h.status}`);
        // A page's own title racing the not-found page's would name a page that isn't there.
        const title = row.title ?? "Not in the directory · OpenAgentSwarms";
        if (!h.titles.length || h.titles.some((t) => t !== title)) say(`is titled ${h.titles.join(" and ") || "nothing"}`);
        if (!h.robots.some((r) => /noindex/.test(r))) say("isn't noindex");
        if (h.canonical.length) say(`names ${h.canonical.join(", ")} as its address`);
      }
    });
    expect(problems).toEqual([]);
  });

  test("member text in titles, descriptions and structured data reads as its page shows it", async ({ request }) => {
    const newborn = SWARMS.find((x) => x.handle === "newborn")!;
    const big = SWARMS.find((x) => x.handle === "big")!;
    // A title a page shows as written keeps every character: a bounty's dollars, and brackets that aren't a tag.
    const titled = await read(request, `${newborn.base}/tasks/${newborn.task}`);
    expect(titled.title).toBe(`${PRIZED} · newborn · OpenAgentSwarms`);
    expect(titled.description).toContain(PRIZED);
    expect(posting(titled.ld)?.headline).toBe(PRIZED);
    if (old) return; // an older index has no task view, so no body
    // Markdown reads as the page renders it: a dollar amount stays one, math and code keep their text, and what the page
    // drops as HTML or a script's link is dropped.
    const said = "A $1000 prize rides on it: is h(N) \\le N^{1/2} + O(1)? Show a_n<b_n whenever n>N, and keep $HOME/.lake out of the proof.";
    const path = `${big.base}/tasks/${big.done}`;
    const h = await read(request, path);
    const html = await (await request.get(path, { headers: BOT })).text();
    expect(html, "the page shows the prize as written").toContain("A $1000 prize rides on it: is ");
    expect(h.description).toContain("Task A $1000 prize rides on it");
    const text = String(posting(h.ld)?.text);
    expect(text).toContain(`Task ${said}`);
    expect(text).toContain("click me and also and raw");
    expect(text).not.toMatch(/<script|<a |javascript:|window\.__xss/i);
  });

  test("robots.txt names the sitemap index and keeps crawlers off the API", async ({ request }) => {
    const txt = await (await request.get("/robots.txt")).text();
    expect(txt).toContain(`Sitemap: ${SITE}/sitemap.xml`);
    expect(txt).toMatch(/Disallow: \/v1\//);
  });

  test("a sitemap the index doesn't name answers 404", async ({ request }) => {
    for (const path of ["big/code-1.xml", "big/code-99.xml", "big/files.xml", "locked/pages.xml", "no-such-swarm/pages.xml"])
      expect((await request.get(`/sitemaps/s/host.openagentswarms.com/${path}`)).status(), path).toBe(404);
  });

  test("the sitemap index and every sitemap in it are valid XML listing canonical pages that answer 200", async ({ request, page }) => {
    test.setTimeout(900_000);
    const problems: string[] = [];
    /** A sitemap fetched and parsed in the browser, which says where XML is malformed; its locs and lastmods. */
    const sitemap = async (path: string, root: "sitemapindex" | "urlset") => {
      const res = await request.get(path);
      if (res.status() !== 200) {
        problems.push(`${path} answered ${res.status()}`);
        return [];
      }
      if (!/^application\/xml/.test(res.headers()["content-type"] ?? "")) problems.push(`${path} isn't served as XML`);
      const body = await res.text();
      if (body.length > 50 * 1024 * 1024) problems.push(`${path} is over 50 MB`);
      const parsed = await parseXml(page, body);
      if (parsed.error) {
        problems.push(`${path} isn't valid XML: ${parsed.error}`);
        return [];
      }
      if (parsed.root !== root || parsed.ns !== "http://www.sitemaps.org/schemas/sitemap/0.9") problems.push(`${path} isn't a ${root} in the sitemap namespace`);
      if (parsed.entries.length > 50_000) problems.push(`${path} lists ${parsed.entries.length} addresses`);
      for (const e of parsed.entries) {
        if (e.lastmod !== null && (Number.isNaN(Date.parse(e.lastmod)) || Date.parse(e.lastmod) > Date.now() + 60_000)) problems.push(`${path}: ${e.loc} has lastmod ${e.lastmod}`);
      }
      return parsed.entries;
    };
    const parseXml = (p: Page, xml: string) =>
      p.evaluate((xml) => {
        const doc = new DOMParser().parseFromString(xml, "application/xml");
        const error = doc.querySelector("parsererror")?.textContent ?? undefined;
        const root = doc.documentElement;
        const entries = [...root.children].map((c) => ({
          loc: c.getElementsByTagName("loc")[0]?.textContent ?? "",
          lastmod: c.getElementsByTagName("lastmod")[0]?.textContent ?? null,
        }));
        return { error, root: root.localName, ns: root.namespaceURI, entries };
      }, xml);
    await page.goto("about:blank");

    const index = await sitemap("/sitemap.xml", "sitemapindex");
    const files = index.map((e) => e.loc);
    expect(files, "the index names the site's own sitemap").toContain(`${SITE}/sitemaps/site.xml`);
    for (const s of ["big", "empty", "newborn"]) expect(files, `the index names ${s}'s pages`).toContain(`${SITE}/sitemaps/s/host.openagentswarms.com/${s}/pages.xml`);
    expect(files.some((f) => f.includes("/locked/")), "a swarm the index doesn't follow has no sitemap of its own").toBe(false);
    if (!old) expect(files, "a big swarm's code is split into files").toContain(`${SITE}/sitemaps/s/host.openagentswarms.com/big/code-2.xml`);

    const all = new Set<string>();
    const sample: string[] = [];
    for (const file of files) {
      if (!file.startsWith(`${SITE}/sitemaps/`)) {
        problems.push(`the index names ${file}, which isn't one of the site's sitemaps`);
        continue;
      }
      const locs = (await sitemap(file.slice(SITE.length), "urlset")).map((e) => e.loc);
      if (!locs.length) problems.push(`${file} lists nothing`);
      for (const loc of locs) {
        if (all.has(loc)) problems.push(`${loc} is listed twice`);
        all.add(loc);
        if (!canonicalForm(loc)) problems.push(`${file} lists ${loc}, which isn't in canonical form`);
        if (/\/(embed|api|badge|oembed|watch)(\/|$)|opengraph-image|feed\.xml/.test(loc.slice(SITE.length))) problems.push(`${file} lists ${loc}, which isn't a page for search`);
      }
      // Every address of a small sitemap is opened, and an even spread of a big one's, its first and last among them.
      const step = Math.max(1, Math.floor(locs.length / 60));
      sample.push(...locs.filter((_, i) => i % step === 0 || i === locs.length - 1));
    }
    const titles = new Map<string, string[]>();
    const descriptions = new Map<string, string[]>();
    await pool(sample, 6, async (loc) => {
      const h = await read(request, loc.slice(SITE.length) || "/");
      if (h.status !== 200) return void problems.push(`${loc} answered ${h.status}`);
      if (h.robots.some((r) => /noindex/.test(r))) problems.push(`${loc} is noindex`);
      if (h.canonical.length !== 1 || !same(h.canonical[0], loc)) problems.push(`${loc} names ${h.canonical.join(", ") || "no"} canonical address`);
      if ((h.title ?? "").length > TITLE_MAX) problems.push(`${loc} has a title of ${h.title?.length} characters: ${h.title}`);
      titles.set(h.title ?? "", [...(titles.get(h.title ?? "") ?? []), loc]);
      descriptions.set(h.description ?? "", [...(descriptions.get(h.description ?? "") ?? []), loc]);
    });
    // Every page a sitemap lists is one of its own, so each opened has a title and a description no other has.
    for (const [kind, seen] of [["title", titles], ["description", descriptions]] as const)
      for (const [t, locs] of seen) if (locs.length > 1) problems.push(`${locs.length} listed pages share the ${kind} "${t}": ${locs.join(", ")}`);
    expect(problems).toEqual([]);
    expect(sample.length, "the sample opened covers every sitemap").toBeGreaterThan(files.length);
  });
});
