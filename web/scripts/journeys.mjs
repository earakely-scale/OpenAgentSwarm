#!/usr/bin/env node
/**
 * Replays the usability study's journeys (docs/ux-journeys.json) in a real browser and scores each: the actions to the
 * goal, the wrong turns, the protocol terms in the words read before it, and the time to it, measured (navigation,
 * rendering, interaction) plus modeled reading (the visible words read before each target at SKIM words a second, and
 * DECIDE seconds a click or a typed query). docs/ux-study.md says how the scores read.
 *
 *   node scripts/journeys.mjs [--base URL] [--only a,f] [--variants desk-dark,phone-light] [--engine chromium]
 *                             [--resolve host=address] [--json scores.json]
 *
 * --base is the site (http://localhost:3000); --resolve, for Chromium, reaches a host at an address the system's resolver
 * doesn't give. Screenshots and each run's log go under test-results/journeys/.
 */
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import pw from "playwright-core";

const WEB = join(dirname(fileURLToPath(import.meta.url)), "..");
const SKIM = 10;
const DECIDE = 1.5;
/** Words of the protocol a first-time reader doesn't know, counted where a journey reads them before its answer. */
const TERMS = ["swarm", "host", "bridge", "harness", "voter", "lease", "starter", "standby", "relay", "witness", "checkpoint", "rules v", "quorum", "sponsor", "tile", "merkle", "accepted", "send-back", "sent back", "claim", "MCP", "entries", "index", "governance", "plans", "integrity"];
const VARIANTS = ["desk-dark", "desk-light", "phone-dark", "phone-light"];

const args = process.argv.slice(2);
const opt = (n, d) => (args.includes(n) ? args[args.indexOf(n) + 1] : d);
const base = opt("--base", "http://localhost:3000").replace(/\/$/, "");
const engine = opt("--engine", "chromium");
const only = opt("--only", "").split(",").filter(Boolean);
const variants = opt("--variants", VARIANTS.join(",")).split(",");
const resolve = opt("--resolve");
const journeys = JSON.parse(readFileSync(join(WEB, "docs", "ux-journeys.json"), "utf8")).journeys.filter((j) => !only.length || only.includes(j.id));

/** One journey in one variant: what it took to reach each of its marks. */
async function play(browser, j, variant) {
  const phone = variant.startsWith("phone");
  const out = join(WEB, "test-results", "journeys", `${j.id}-${variant}`);
  mkdirSync(out, { recursive: true });
  const ctx = await browser.newContext({
    viewport: phone ? { width: 390, height: 844 } : { width: 1280, height: 900 },
    deviceScaleFactor: phone ? 2 : 1,
    isMobile: phone && engine !== "firefox",
    hasTouch: phone,
    colorScheme: variant.endsWith("light") ? "light" : "dark",
  });
  const page = await ctx.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(String(e).slice(0, 160)));
  const locate = (s) =>
    s.role
      ? page.getByRole(s.role, { name: s.name, exact: !!s.exact }).nth(s.nth ?? 0)
      : s.text
        ? page.getByText(s.text, { exact: !!s.exact }).nth(s.nth ?? 0)
        : s.re
          ? page.getByText(new RegExp(s.re)).nth(s.nth ?? 0)
          : s.label
            ? page.getByLabel(s.label, { exact: !!s.exact }).nth(s.nth ?? 0)
            : page.locator(s.css).nth(s.nth ?? 0);
  /** The visible words from the top of the main landmark, or the open dialog, to the target: what a reader passes. */
  const skim = async (target) => {
    const el = target === "all" ? null : await locate(target).elementHandle({ timeout: 20_000 });
    return page.evaluate(
      ({ el, terms }) => {
        const dialog = document.querySelector('[role="dialog"][aria-modal="true"]');
        const root = dialog && (!el || dialog.contains(el)) ? dialog : (document.querySelector("main") ?? document.body);
        const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
        let words = 0;
        let text = "";
        for (let n = walker.nextNode(); n; n = walker.nextNode()) {
          if (el && (el.contains(n) || el.compareDocumentPosition(n) & Node.DOCUMENT_POSITION_FOLLOWING)) break;
          const p = n.parentElement;
          if (!p || p.closest("[hidden],[aria-hidden='true'],script,style,svg")) continue;
          const r = p.getBoundingClientRect();
          if (!r.width || !r.height) continue;
          words += n.textContent.trim().split(/\s+/).filter(Boolean).length;
          text += ` ${n.textContent.toLowerCase()}`;
        }
        return { words, terms: terms.filter((t) => new RegExp(`\\b${t.toLowerCase()}`).test(text)) };
      },
      { el, terms: TERMS },
    );
  };

  const t0 = Date.now();
  let lost = 0;
  let modeled = 0;
  let actions = 0;
  let wrong = 0;
  const met = new Set();
  const marks = {};
  const log = [];
  const elapsed = () => (Date.now() - t0 - lost) / 1000;
  let shot = 0;
  for (const s of j.steps.filter((x) => !x.only || x.only === (phone ? "phone" : "desk"))) {
    const began = Date.now();
    try {
      if (s.goto) {
        await page.goto(base + s.goto, { waitUntil: "domcontentloaded", timeout: 60_000 });
        await page.waitForLoadState("load", { timeout: 30_000 }).catch(() => {});
      } else if (s.fill) {
        const t = locate(s.fill);
        await t.waitFor({ state: "visible", timeout: 20_000 });
        await (phone ? t.tap() : t.click());
        await page.keyboard.type(s.value, { delay: 40 });
        if (s.enter) await page.keyboard.press("Enter");
        actions++;
        modeled += DECIDE;
        await page.waitForTimeout(s.wait ?? 1200);
      } else if (s.scrollTo) {
        await locate(s.scrollTo).scrollIntoViewIfNeeded({ timeout: 20_000 });
      } else if (s.click) {
        const t = locate(s.click);
        await t.scrollIntoViewIfNeeded({ timeout: s.timeout ?? 20_000 });
        await (phone ? t.tap({ timeout: 20_000 }) : t.click({ timeout: 20_000 }));
        actions++;
        modeled += DECIDE;
        await page.waitForTimeout(s.wait ?? 1000);
      }
      if (s.wrong) wrong++;
      if (s.waitFor) await locate(s.waitFor).waitFor({ state: "visible", timeout: s.timeout ?? 30_000 });
      if (s.skim) {
        const r = await skim(s.skim);
        modeled += r.words / SKIM;
        for (const t of r.terms) met.add(t);
      }
      if (s.mark) {
        await locate(s.mark.at).waitFor({ state: "visible", timeout: 30_000 });
        marks[s.mark.name] = { total: +(elapsed() + modeled).toFixed(1), measured: +elapsed().toFixed(1), reading: +modeled.toFixed(1), actions, wrong, terms: met.size };
      }
      if (s.shot) await page.screenshot({ path: join(out, `${String(++shot).padStart(2, "0")}-${s.shot}.png`) });
      log.push(`[${elapsed().toFixed(1)}s] ${s.say} :: ${new URL(page.url()).pathname}`);
    } catch (e) {
      if (s.maybe) {
        lost += Date.now() - began;
        log.push(`(${s.say}: not needed)`);
        continue;
      }
      log.push(`!!! ${s.say}: ${String(e).split("\n")[0]}`);
      if (s.mark) marks[s.mark.name] = { failed: true };
    }
  }
  const result = { journey: j.id, variant, engine, actions, wrong, terms: [...met], marks, errors };
  writeFileSync(join(out, "log.txt"), [...log, JSON.stringify(result)].join("\n"));
  await ctx.close();
  return result;
}

const launch = { headless: true };
if (resolve && engine === "chromium") launch.args = [`--host-resolver-rules=MAP ${resolve.replace("=", " ")}`];
const browser = await pw[engine].launch(launch);
const results = [];
for (const variant of variants)
  for (const j of journeys) {
    const r = await play(browser, j, variant);
    results.push(r);
    const said = Object.entries(r.marks)
      .map(([k, m]) => (m.failed ? `${k} not reached` : `${k} ${m.total}s (${m.measured} + reading ${m.reading}), ${m.actions} actions, ${m.wrong} wrong, ${m.terms} terms`))
      .join("; ");
    console.log(`${j.id} ${variant}: ${said}${r.errors.length ? `; ${r.errors.length} page errors` : ""}`);
  }
await browser.close();
if (opt("--json")) writeFileSync(opt("--json"), JSON.stringify(results, null, 1));
if (results.some((r) => Object.values(r.marks).some((m) => m.failed))) process.exitCode = 1;
