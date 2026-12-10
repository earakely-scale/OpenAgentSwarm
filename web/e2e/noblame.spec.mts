import { expect, test, type Page } from "@playwright/test";
import { check } from "./checks.mts";
import { HOST } from "./fake-index.mjs";
import { code, navigated, SWARMS, tab } from "./pages.mts";

/**
 * The file view on a current index that credits no lines yet, from before provenance (run.mjs's noblame mode), as
 * production's can be until its index is rolled: no "Who wrote this", and no room held for it over the code, from the
 * server's first byte on, so none is given back from under a reader's finger once the site has asked and been told the
 * index has none; the code stays where it was drawn.
 */
const swarm = (handle: string) => SWARMS.find((s) => s.handle === handle)!;
const FILES = [
  { name: "a Lean file whose names are linked", s: swarm("big"), file: "Swarm/Nav/Use.lean", landmark: navigated, body: "pre[data-intel]" },
  { name: "a Markdown file", s: swarm("newborn"), file: "README.md", landmark: tab("Code"), body: ".prose-card" },
];

/** Counts the elements that hold who wrote the file as they're added, from the document's first parse on. */
function watchRoom() {
  const w = window as { __room?: number };
  let held = 0;
  w.__room = 0;
  new MutationObserver((records) => {
    for (const r of records)
      for (const n of r.addedNodes) if (n instanceof Element && (n.matches("[data-who-wrote]") || n.querySelector("[data-who-wrote]"))) w.__room = ++held;
  }).observe(document, { childList: true, subtree: true });
}

for (const f of FILES) {
  test(`${f.name} holds no room for who wrote it (${f.s.handle})`, async ({ page, request }) => {
    const path = code(f.s, f.file);
    expect(await (await request.get(path)).text(), "the server's page holds no room for who wrote the file").not.toContain("data-who-wrote");
    const asked: string[] = [];
    page.on("request", (r) => r.url().includes("/api/provenance?op=blame") && asked.push(r.url()));
    await page.addInitScript(watchRoom);
    await check(page, path, {
      name: `File on an index before provenance, ${f.s.handle}`,
      landmark: f.landmark,
      axeSkips: "[data-intel-code] pre",
      act: async (p: Page) => {
        const top = () => p.locator(`section.file ${f.body}`).first().evaluate((el) => el.getBoundingClientRect().top + scrollY);
        const drawn = await top();
        // The page once asked in its first idle moment; asked as it asked, the site says the index credits no lines, and
        // the frames after that answer are where a room held for it would have been given back.
        await p.evaluate(() => new Promise((r) => requestIdleCallback(r)));
        expect(asked, "who wrote the file isn't asked for").toEqual([]);
        const said = await p.evaluate(async (q) => (await (await fetch(`/api/provenance?${new URLSearchParams(q)}`)).json()).state, {
          op: "blame",
          in: `${HOST}/${f.s.handle}`,
          repo: f.s.repo!,
          path: f.file,
          ref: f.s.commit!,
        });
        expect(said, "the site is told the index credits no lines").toBe("old");
        await p.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
        expect(await top(), "the code stays where it was drawn").toBe(drawn);
        await expect(p.getByRole("button", { name: "Who wrote this" }), "no Who wrote this").toHaveCount(0);
        expect(await p.evaluate(() => (window as { __room?: number }).__room), "no room for it was ever held").toBe(0);
      },
    });
  });
}
