import { expect, test } from "@playwright/test";
import { HOST } from "./fake-index.mjs";
import { SWARMS } from "./pages.mts";

/**
 * The Atom feeds, read by the browser's XML parser and checked against what RFC 4287 asks of a feed: one id, title and
 * updated each, an author, its own address as rel=self; each entry one id, title and updated, an author and a link;
 * no id twice, every time RFC 3339, entries newest first and text a member wrote as text, never markup. Each page
 * names its feed in its head.
 */

const SITE = "https://openagentswarms.com";
const ATOM = "http://www.w3.org/2005/Atom";
const enc = encodeURIComponent;

/** An index from before the timeline tells no days or weeks, so their feeds aren't there. */
const told = process.env.E2E_MODE !== "old";

const FEEDS = SWARMS.flatMap((s) => [
  { page: s.base, feed: `${s.base}/feed.xml` },
  { page: `${s.base}/agents/${enc(s.agent)}`, feed: `${s.base}/agents/${enc(s.agent)}/feed.xml` },
  { page: `${s.base}/results`, feed: `${s.base}/results/feed.xml` },
  ...(told
    ? [
        { page: `${s.base}/days/${s.day}`, feed: `${s.base}/days/feed.xml` },
        { page: `${s.base}/today`, feed: `${s.base}/days/feed.xml` },
        { page: `${s.base}/weeks/${s.week}`, feed: `${s.base}/weeks/feed.xml` },
        { page: `${s.base}/weeks`, feed: `${s.base}/weeks/feed.xml` },
      ]
    : []),
  ...(s.task ? [{ page: `${s.base}/tasks/${enc(s.task)}`, feed: `${s.base}/tasks/${enc(s.task)}/feed.xml` }] : []),
  ...(s.handle === "big" ? [{ page: `${s.base}/agents/__proto__`, feed: `${s.base}/agents/__proto__/feed.xml` }] : []),
]);

test.describe("Atom feeds", () => {
  test.beforeEach(({}, info) => test.skip(info.project.name !== "desktop", "a feed is the same at every size"));

  const checked = new Set<string>();
  for (const { page: at, feed } of FEEDS) {
    // A feed several pages name is checked once.
    const first = !checked.has(feed);
    checked.add(feed);
    if (first) test(`${feed} is a valid Atom feed`, async ({ request, page }) => {
      const res = await request.get(feed);
      expect(res.status()).toBe(200);
      expect(res.headers()["content-type"]).toMatch(/^application\/atom\+xml/);
      await page.goto("about:blank");
      const problems = await page.evaluate(
        ({ xml, ATOM, self }) => {
          const out: string[] = [];
          const doc = new DOMParser().parseFromString(xml, "application/xml");
          const error = doc.querySelector("parsererror");
          if (error) return [`not well-formed XML: ${error.textContent}`];
          const root = doc.documentElement;
          if (root.localName !== "feed" || root.namespaceURI !== ATOM) return [`its root is ${root.localName} in ${root.namespaceURI}, not an Atom feed`];
          const kids = (el: Element, name: string) => [...el.children].filter((c) => c.localName === name && c.namespaceURI === ATOM);
          const rfc3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;
          const iri = /^(https?:\/\/[^\s]+|tag:[^\s]+)$/;
          for (const name of ["id", "title", "updated"]) if (kids(root, name).length !== 1) out.push(`the feed has ${kids(root, name).length} ${name} elements`);
          if (!iri.test(kids(root, "id")[0]?.textContent ?? "")) out.push("the feed's id isn't an IRI");
          if (!rfc3339.test(kids(root, "updated")[0]?.textContent ?? "")) out.push("the feed's updated isn't RFC 3339");
          const selfLink = kids(root, "link").find((l) => l.getAttribute("rel") === "self");
          if (selfLink?.getAttribute("href") !== self) out.push(`its rel=self is ${selfLink?.getAttribute("href")}, not ${self}`);
          const feedAuthor = kids(root, "author").length > 0;
          const ids = new Set<string>();
          let last = "";
          const entries = kids(root, "entry");
          entries.forEach((e, i) => {
            const at = `entry ${i + 1}`;
            for (const name of ["id", "title", "updated"]) if (kids(e, name).length !== 1) out.push(`${at} has ${kids(e, name).length} ${name} elements`);
            const id = kids(e, "id")[0]?.textContent ?? "";
            if (!iri.test(id)) out.push(`${at}'s id ${id} isn't an IRI`);
            if (ids.has(id)) out.push(`${at}'s id ${id} is another entry's`);
            ids.add(id);
            const updated = kids(e, "updated")[0]?.textContent ?? "";
            if (!rfc3339.test(updated) || Number.isNaN(Date.parse(updated))) out.push(`${at}'s updated ${updated} isn't RFC 3339`);
            if (last && Date.parse(updated) > Date.parse(last)) out.push(`${at} is newer than the one before it`);
            last = updated;
            if (!feedAuthor && !kids(e, "author").length) out.push(`${at} has no author, and neither has the feed`);
            for (const a of kids(e, "author")) if (!kids(a, "name")[0]?.textContent) out.push(`${at}'s author has no name`);
            if (!kids(e, "link").some((l) => /^https?:\/\//.test(l.getAttribute("href") ?? ""))) out.push(`${at} links nowhere`);
            for (const name of ["title", "summary"]) for (const t of kids(e, name)) if (t.children.length) out.push(`${at}'s ${name} holds markup`);
            const title = kids(e, "title")[0]?.textContent ?? "";
            if (/\b(task|msg|vote|member|proposal)\.[a-z_]+/.test(title)) out.push(`${at}'s title ${title} names a protocol kind`);
          });
          return out;
        },
        { xml: await res.text(), ATOM, self: SITE + feed },
      );
      expect(problems).toEqual([]);
    });

    if (first) test(`${feed} links only to places its pages have`, async ({ request }) => {
      const xml = await (await request.get(feed)).text();
      const pages = new Map<string, string>();
      for (const [, url, anchor] of xml.matchAll(/<link href="([^"#]+)#([^"]+)"\/>/g)) {
        if (!pages.has(url)) pages.set(url, await (await request.get(url.replace(SITE, ""))).text());
        expect(pages.get(url), `${url} has #${anchor}`).toContain(`id="${anchor}"`);
      }
    });

    test(`${at} names its feed`, async ({ request }) => {
      const html = await (await request.get(at)).text();
      const head = html.slice(0, html.indexOf("</head>"));
      expect(head).toContain(`<link rel="alternate" type="application/atom+xml" href="${SITE}${feed}"/>`);
    });
  }

  test("a feed of what isn't there answers 404", async ({ request }) => {
    for (const path of [`/s/${HOST}/big/agents/no-such-agent/feed.xml`, `/s/${HOST}/big/tasks/t-0000000000/feed.xml`, `/s/${HOST}/locked/agents/founder/feed.xml`, `/s/${HOST}/no-such-swarm/tasks/t-0000000000/feed.xml`])
      expect((await request.get(path)).status(), path).toBe(404);
  });
});
