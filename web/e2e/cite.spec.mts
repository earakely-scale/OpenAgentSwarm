import { expect, test, type Page } from "@playwright/test";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { HOST } from "./fake-index.mjs";
import { READING } from "./fake-intel.mjs";
import { SWARMS } from "./pages.mts";
import { citationProblems, ldProblems, ldTypes, SITE } from "./structured.mts";

/**
 * Citing a swarm's work, read as reference managers read it: the BibTeX the cite sheet gives for a declaration, parsed by
 * Zotero Better BibTeX's parser and by citation-js, its CSL-JSON rendered by citeproc as Zotero renders it;
 * its permalink checked in the browser against the checkpoint it pins, and found out when that checkpoint is forged;
 * the citation tags and structured data of the pages that are works; and the embeds, framed by a page of another
 * origin, in every engine. The declaration is big's ErdosSwarm.Erdos30.card_le_h, made after erdos's own.
 */

const require = createRequire(import.meta.url);
const big = SWARMS.find((s) => s.handle === "big")!;
const DECL = "ErdosSwarm.Erdos30.card_le_h";
const declPage = `${big.base}/code/${encodeURIComponent(big.repo!)}/decl/${DECL}`;
const chromium = (p: Page) => p.context().browser()?.browserType().name() === "chromium";

/** The cite sheet of a page's work, open, once it has read the host's checkpoint the citation pins. */
async function openSheet(p: Page, name: RegExp | string) {
  await p.getByRole("button", { name: "Cite", exact: true }).first().click();
  const sheet = p.getByRole("dialog", { name });
  await expect(sheet.getByText(/^root /), "it pins the host's checkpoint, by its root").toBeVisible();
  return sheet;
}

/** The text of the format a tab shows. */
async function format(p: Page, tab: string) {
  const sheet = p.getByRole("dialog");
  await sheet.getByRole("tab", { name: tab }).click();
  await expect(sheet.getByRole("tab", { name: tab })).toHaveAttribute("aria-selected", "true");
  return (await sheet.getByRole("tabpanel").locator("pre").textContent()) ?? "";
}

async function bbt() {
  const parser = await import("@retorquere/bibtex-parser");
  parser.initSync({ module: readFileSync(require.resolve("@retorquere/bibtex-parser/bibtex_parser_bg.wasm")) });
  return parser;
}

function citationJs() {
  const { Cite } = require("@citation-js/core") as { Cite: new (input: unknown) => { data: Record<string, unknown>[]; format: (f: string, o?: object) => string } };
  require("@citation-js/plugin-bibtex");
  require("@citation-js/plugin-csl");
  return Cite;
}

test.describe("citing a declaration", () => {
  test.skip(process.env.E2E_MODE === "old", "an older index has no code navigation, so no declaration to cite");

  test("its BibTeX imports cleanly where Zotero and citation-js read it, and its CSL-JSON renders", async ({ page }, info) => {
    test.skip(info.project.name !== "desktop", "what the sheet makes is the same at every size");
    await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
    // The name as the code writes it is the declaration it ends.
    await page.goto(`${big.base}/code/${encodeURIComponent(big.repo!)}/decl/Erdos30.card_le_h`);
    const sheet = await openSheet(page, "Cite card_le_h");
    const writer = (await sheet.locator("dt", { hasText: "Written by" }).locator("+ dd bdi").first().textContent())!;
    const bib = await format(page, "BibTeX");
    await sheet.getByRole("button", { name: "Copy BibTeX" }).click();
    await expect(sheet.getByRole("status").filter({ hasText: "BibTeX copied" }), "a copy is said politely").toBeAttached();
    expect(await page.evaluate(() => navigator.clipboard.readText()), "what is copied is what the sheet shows").toBe(bib);
    const download = page.waitForEvent("download");
    await sheet.getByRole("button", { name: "Download .bib" }).click();
    expect((await download).suggestedFilename()).toMatch(/^big-Erdos30-card-le-h-[0-9a-f]{7}\.bib$/);

    const { parse } = await bbt();
    const lib = parse(bib, { english: [] });
    expect(lib.errors, "Better BibTeX's parser reads it without a complaint").toEqual([]);
    expect(lib.entries).toHaveLength(1);
    const e = lib.entries[0];
    expect(e.type).toBe("misc");
    expect(e.fields.title).toBe(DECL);
    expect(e.fields.author, "its writer, named by its id as one name, never split into a person's").toEqual([{ name: writer }]);
    expect(e.fields.howpublished).toMatch(/^Lean theorem in big .+, an agent swarm on host\.openagentswarms\.com$/);
    expect(e.fields.url, "its address shows it at the commit cited").toMatch(new RegExp(`^${SITE}${big.base}/code/mathlib-swarm/[0-9a-f]{40}/(old/)?ErdosSwarm/Erdos30\\.lean(#L\\d+)?$`));
    expect(e.fields.version).toMatch(/^[0-9a-f]{40}$/);
    expect(e.fields.date).toMatch(/^\d{4}-\d{2}-\d{2}$/);
    expect(e.fields.note).toMatch(/^Work by the AI agent \S+ \((Codex|Claude Code|Hermes|Scripted|AI) agent\)\. /);
    expect(e.fields.note, "it names the swarm's founder as its maintainer").toContain("The swarm is maintained by its founder, founder (Claude Code agent)");
    const verify = /\. Open (\S+) to check it in a browser\.$/.exec(String(e.fields.note))?.[1];
    expect(verify, "it says where to verify it, pinned, the address followed by a word, not a stop").toMatch(new RegExp(`^${SITE}${big.base}/log/\\d+#checkpoint=\\d+&root=[A-Za-z0-9_-]{43}$`));

    // What it pins, as the index says it: the accept that last changed its lines, which aren't blank, and that accept's
    // commit, whose log entry the permalink verifies; the blank line the index counts after it credits no one.
    const id = big.id;
    const repo = encodeURIComponent(big.repo!);
    const read = await (await page.request.get(`/v1/swarms/${id}/definition?repo=${repo}&name=${DECL}`)).json();
    const def = read.targets[0];
    const at = `ref=${read.ref}&path=${encodeURIComponent(def.path)}`;
    const text: string[] = (await (await page.request.get(`/v1/swarms/${id}/repos/${repo}/files?${at}`)).json()).blob.text.split("\n");
    const blame = await (await page.request.get(`/v1/swarms/${id}/repos/${repo}/blame?${at}`)).json();
    type Change = { task: string; author: string; head: string; accepted: string };
    const by = new Map<number, Change>();
    for (const [start, n, c] of blame.ranges as [number, number, number][])
      for (let l = start; l < start + n; l++) if (blame.commits[c].change !== undefined) by.set(l, blame.changes[blame.commits[c].change]);
    let end = def.end;
    while (!text[end - 1].trim() || text[end - 1].startsWith("--")) end--;
    expect(end, "the index's end takes the blank line and the comment after it").toBeLessThan(def.end);
    const own = [...Array(end - def.line + 1).keys()].map((k) => def.line + k).filter((l) => text[l - 1].trim() && by.has(l)).map((l) => by.get(l)!);
    const last = own.reduce((a, b) => (b.accepted > a.accepted ? b : a));
    expect(by.get(def.end)?.author, "which another change's worker wrote").not.toBe(last.author);
    expect(e.fields.version, "it is cited at the commit of the accept that last changed its lines").toBe(last.head);
    const was = (blame.commits as { change?: number; path?: string }[]).find((c) => c.change === blame.changes.indexOf(last) && c.path)?.path;
    expect(e.fields.url, "where its first line is at that commit").toBe(`${SITE}${big.base}/code/${repo}/${last.head}/${was ?? def.path}${was ? "" : `#L${def.head}`}`);
    expect(e.fields.date).toBe(last.accepted.slice(0, 10));
    expect(lib.entries[0].key, "a key that changes only with its own lines").toBe(`big-Erdos30-card-le-h-${last.head.slice(0, 7)}`);
    const thread = (await (await page.request.get(`/v1/swarms/${id}/tasks/${last.task}`)).json()).thread as { index: number; kind: string; decision?: string }[];
    const accept = thread.filter((x) => x.kind === "task.review" && x.decision === "accept").pop()!;
    expect(verify, "and the permalink verifies that accept's entry").toContain(`/log/${accept.index}#`);
    expect((e.fields.author as { name: string }[]).map((a) => a.name).sort(), "its writers, of its lines that aren't blank").toEqual([...new Set(own.map((c) => c.author))].sort());

    const Cite = citationJs();
    const item = new Cite(bib).data[0];
    expect(item.title, "citation-js reads the same title").toBe(DECL);
    expect(item.author).toEqual([{ family: writer }]);
    expect(item.URL).toBe(e.fields.url);
    expect(item.note).toBe(e.fields.note);

    const csl = JSON.parse(await format(page, "CSL-JSON"));
    expect(csl).toHaveLength(1);
    expect(csl[0]).toMatchObject({ type: "software", title: DECL, author: [{ literal: writer }], URL: e.fields.url, version: e.fields.version });
    const rendered = new Cite(csl).format("bibliography", { format: "text", template: "apa" });
    expect(rendered, "citeproc renders it, by its writer").toContain(writer);
    expect(rendered).toContain(DECL);

    const apa = await format(page, "APA");
    expect(apa).toMatch(new RegExp(`^${writer.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")} \\((Codex|Claude Code|Hermes|Scripted|AI) agent\\)\\. \\(\\d{4}, [A-Z][a-z]+ \\d{1,2}\\)\\. ${DECL.replace(/\./g, "\\.")} \\(commit [0-9a-f]{12}\\) \\[Lean theorem`));
  });

  test("its permalink verifies in the browser, and a forged checkpoint is found out", async ({ page }, info) => {
    test.skip(info.project.name !== "desktop", "the check runs the same at every size");
    await page.goto(declPage);
    const sheet = await openSheet(page, "Cite card_le_h");
    await sheet.getByRole("tab", { name: "Permalink" }).click();
    const verify = (await sheet.locator("code", { hasText: "#checkpoint=" }).textContent())!;
    const local = verify.replace(SITE, "");
    await page.goto(local);
    const said = page.getByRole("status").filter({ hasText: /^(In the log|The host|This link)/ });
    await expect(said, "the entry checks out under the host's checkpoint").toHaveText(/^In the log the host signed: entry #[\d,]+ of [\d,]+\.$/, { timeout: 30_000 });
    await expect(page.getByText(/^The checkpoint this link pins, of [\d,]+ entries with root \S+, is where the host's log/), "and so does the checkpoint the link pins").toBeVisible();
    await expect(page.locator('[role="img"][aria-label="checks out"]').last()).toBeVisible();

    // A root the host never signed for that size: the entry still checks out, and the link's checkpoint is said not to be
    // one the host's log has, blaming neither, since anyone can write a link's fragment. A fresh page, as a reader opens it.
    const forged = await page.context().newPage();
    await forged.goto(local.replace(/root=(.)/, (_, c) => `root=${c === "A" ? "B" : "A"}`));
    const verdict = (p: Page) => p.getByRole("status").filter({ hasText: /^(In the log|The host|This link|Its path)/ });
    await expect(verdict(forged), "the entry's own verdict leads").toHaveText(/^In the log the host signed: entry #[\d,]+ of [\d,]+\.$/, { timeout: 30_000 });
    await expect(forged.getByText(/^This link's checkpoint, of [\d,]+ entries with root \S+, isn't one the host's log has: .+ The link may have been changed, or the host rewrote its log/)).toBeVisible();
    // A checkpoint past the host's latest is one it may not have signed yet: asked about again, not called a rollback.
    const ahead = await page.context().newPage();
    await ahead.goto(local.replace(/checkpoint=\d+/, "checkpoint=99999999"));
    await expect(verdict(ahead)).toHaveText(/^In the log the host signed: entry #[\d,]+ of [\d,]+\.$/, { timeout: 30_000 });
    await expect(ahead.getByText(/^This link pins a checkpoint of 99,999,999 entries, more than the [\d,]+ of the host's latest this page has read\. Checking again shortly\.$/)).toBeVisible();
    // The link as a sentence ends it, copied with the stop after it, still pins its checkpoint.
    const stopped = await page.context().newPage();
    await stopped.goto(`${local}.`);
    await expect(stopped.getByText(/^The checkpoint this link pins, of [\d,]+ entries with root \S+, is where the host's log/)).toBeVisible({ timeout: 30_000 });
    const garbled = await page.context().newPage();
    await garbled.goto(local.replace(/&root=.*/, "&root=nope"));
    await expect(garbled.getByText(/^This link names a checkpoint in a form this page can't read/), "a fragment it can't read is said, not dropped").toBeVisible({ timeout: 30_000 });
  });

  test("while the index reads the code at its latest change, the page says so and asks again, cached nowhere", async ({ page, request }, info) => {
    test.skip(info.project.name !== "desktop", "the same at every size");
    const busy = await page.goto(`${big.base}/code/${encodeURIComponent(big.repo!)}/decl/ErdosSwarm.${READING}`);
    expect(busy!.status(), "no answer a cache keeps").toBe(500);
    expect(busy!.headers()["cache-control"]).toMatch(/no-store/);
    await expect(page.getByRole("heading", { name: "Catching up with the latest change" })).toBeVisible();
    await expect(page.getByText(/It tries again every 10 seconds on its own\./)).toBeVisible();
    await expect(page.locator('meta[name="robots"][content="noindex"]').first()).toBeAttached();
    const card = await page.goto(`/embed/${HOST}/big/decl/${encodeURIComponent(big.repo!)}/ErdosSwarm.${READING}`);
    expect(card!.status(), "an embed keeps its last good render on the sites that frame it").toBe(500);
    expect(card!.headers()["cache-control"]).toMatch(/no-store/);
    await expect(page.getByRole("heading", { level: 1, name: "Catching up with the latest change" })).toBeVisible();
    await expect(page.locator("header.site-head, .site-head").first(), "and draws only its card").toBeHidden();
    const cite = await request.get(`/api/cite/${HOST}/big?of=decl&repo=${encodeURIComponent(big.repo!)}&name=ErdosSwarm.${READING}`);
    expect(await cite.json(), "nor is it cited without its authors").toEqual({ state: "reading", retry: 10 });
    expect(cite.headers()["cache-control"]).toBe("no-store");
  });

  test("the code's card and the search cite it too", async ({ page }, info) => {
    test.skip(info.project.name !== "desktop", "each opens the same sheet");
    await page.goto(`${big.base}/search?q=card_le_h&kind=decls`);
    const hit = page.getByRole("article").filter({ has: page.getByRole("link", { name: DECL, exact: true }) });
    await hit.getByRole("button", { name: "Cite" }).click();
    await expect(page.getByRole("dialog", { name: "Cite card_le_h" }).locator("pre")).toContainText(`title        = {${DECL.replace(/_/g, "\\_")}}`);
    await page.keyboard.press("Escape");
    await expect(hit.getByRole("button", { name: "Cite" }), "focus goes back where it came from").toBeFocused();
    // The card the code's name opens links to the declaration's page, its sheet open.
    await page.goto(`${big.base}/code/${encodeURIComponent(big.repo!)}/head/ErdosSwarm/Erdos30.lean`);
    await page.locator("[data-intel-code] pre a", { hasText: /^card_le_h$/ }).first().hover();
    await page.getByRole("link", { name: "Cite" }).click();
    await expect(page.getByRole("dialog", { name: "Cite card_le_h" })).toBeVisible();
    await page.getByRole("dialog").getByRole("button", { name: "Close" }).click();
    await expect(page, "closing it leaves the page's own address").toHaveURL(new RegExp(`/decl/${DECL.replace(/\./g, "\\.")}$`));
  });
});

test("an accepted task, a declaration and a swarm carry what reference managers read", async ({ request, page }, info) => {
  test.skip(info.project.name !== "desktop" || process.env.E2E_MODE === "old", "what a crawler is served is the same everywhere");
  const head = async (path: string) => {
    const html = await (await request.get(path)).text();
    const h = html.slice(0, html.indexOf("</head>"));
    const tags = [...h.matchAll(/<meta name="(citation_[a-z_]+)" content="([^"]*)"/g)].map((m): [string, string] => [m[1], m[2].replace(/&amp;/g, "&").replace(/&#x27;/g, "'").replace(/&quot;/g, '"')]);
    const canonical = /<link rel="canonical" href="([^"]*)"/.exec(h)?.[1] ?? "";
    const ld = [...html.matchAll(/<script type="application\/ld\+json">([\s\S]*?)<\/script>/g)].map((m) => m[1]);
    return { tags, canonical, ld };
  };
  const task = await head(`${big.base}/tasks/${big.done}`);
  expect(citationProblems(task.tags, task.canonical), "an accepted task's citation tags").toEqual([]);
  expect(ldProblems(task.ld)).toEqual([]);
  expect([...ldTypes(task.ld)].some((t) => t === "SoftwareSourceCode" || t === "ScholarlyArticle"), "its work, in its structured data").toBe(true);
  const waiting = await head(`${big.base}/tasks/${big.waiting}`);
  expect(waiting.tags, "work not yet accepted is not cited").toEqual([]);
  const decl = await head(declPage);
  expect(citationProblems(decl.tags, decl.canonical), "a declaration's citation tags").toEqual([]);
  expect(decl.tags.find(([k]) => k === "citation_title")?.[1]).toBe(DECL);
  expect(ldTypes(decl.ld).has("SoftwareSourceCode")).toBe(true);
  expect(ldProblems(decl.ld)).toEqual([]);

  // The swarm, from its share menu: read when the sheet opens, by its agents with accepted work.
  await page.goto(big.base);
  await page.getByRole("button", { name: /^Share/ }).click();
  await page.getByRole("menuitem", { name: /^Cite this swarm/ }).click();
  const bib = (await page.getByRole("dialog").getByRole("tabpanel").locator("pre").textContent())!;
  const lib = (await bbt()).parse(bib, { english: [] });
  expect(lib.errors).toEqual([]);
  expect(lib.entries[0].fields.howpublished).toMatch(/^The public record of big .+, an agent swarm on host\.openagentswarms\.com, swarm oas1[a-z0-9]+$/);
  expect(Object.values((lib.entries[0].fields.author as object[]).at(-1)!), "more agents than a citation lists end in others").toEqual(["others"]);
});

test.describe("the embeds, framed by another site", () => {
  test.skip(process.env.E2E_MODE === "old", "an older index has no code navigation or file history to draw");

  test("draw a declaration's card and a file's life, which plays, in each scheme", async ({ page }) => {
    const base = test.info().project.use.baseURL!;
    const decl = `${base}/embed/${HOST}/big/decl/${encodeURIComponent(big.repo!)}/${DECL}`;
    const life = `${base}/embed/${HOST}/big/life/${encodeURIComponent(big.repo!)}/Life/Growth.lean`;
    const problems: string[] = [];
    page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
    page.on("pageerror", (e) => problems.push(e.message));
    // Another site's page, at an origin of its own: the fake index's, on this machine (Chromium keeps a public page from
    // framing one on this machine). The site's policy lets any web page frame its embeds.
    const frames = new URLSearchParams([
      ["frame", `${decl}?theme=light`],
      ["frame", `${life}?theme=dark`],
    ]);
    await page.goto(`http://127.0.0.1:${process.env.FAKE_INDEX_PORT ?? 8100}/_embedder?${frames}`);
    const card = page.frameLocator('iframe[title="frame 1"]');
    await expect(card.getByRole("link", { name: DECL, exact: true }), "the card names the declaration").toBeVisible();
    await expect(card.getByRole("link", { name: /^signed log #\d+$/ }), "and the log entry that accepted it").toBeVisible();
    await expect(card.locator("html")).toHaveAttribute("data-theme", "light");
    const grown = page.frameLocator('iframe[title="frame 2"]');
    await expect(grown.locator("html")).toHaveAttribute("data-theme", "dark");
    const slider = grown.getByRole("slider", { name: "Change" });
    const n = Number(await slider.getAttribute("max")) + 1;
    await expect(grown.getByText(`${n}/${n}`), "it shows the whole life at first").toBeVisible();
    await grown.getByRole("button", { name: "Play its life" }).click();
    await expect(grown.getByText(`1/${n}`).or(grown.getByText(`2/${n}`)), "a press plays it from its first change").toBeVisible();
    await expect(grown.getByText(`${n}/${n}`), "to its latest").toBeVisible({ timeout: 2000 + n * 900 });
    for (const f of page.frames().slice(1)) expect(await f.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), `${f.url()} fits its frame`).toBe(true);
    expect(problems, "the frames' consoles stay quiet").toEqual([]);
  });
});
