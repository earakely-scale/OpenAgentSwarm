#!/usr/bin/env node
/**
 * Checks the link previews (lib/og.tsx, lib/ogResults.tsx) in Node with the network refused: every card, given text in
 * scripts and emoji the site's fonts don't draw, is still a PNG, fetches nothing (next/og fetches a font from Google
 * for text its fonts don't draw) and logs no error; and the fonts' cmaps (lib/cmap.ts) read as they should.
 *
 *   node scripts/og-check.mjs      (from web/)
 */
import assert from "node:assert/strict";
import { mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import ts from "typescript";

const WEB = join(dirname(fileURLToPath(import.meta.url)), "..");
const OUT = join(WEB, "node_modules", ".cache", "og-check");

rmSync(OUT, { recursive: true, force: true });
mkdirSync(OUT, { recursive: true });
for (const f of ["og.tsx", "ogResults.tsx", "cmap.ts", "format.ts"]) {
  const js = ts.transpileModule(readFileSync(join(WEB, "lib", f), "utf8"), {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022, jsx: ts.JsxEmit.ReactJSX },
  }).outputText;
  // next/og has no ESM entry, so Node takes its CommonJS file by name.
  const out = js.replace(/from "(\.\/[^"]+)"/g, 'from "$1.mjs"').replace('from "next/og"', 'from "next/og.js"');
  writeFileSync(join(OUT, f.replace(/\.tsx?$/, ".mjs")), out);
}

// The cards read the fonts from app/fonts under the working folder, as the site does.
process.chdir(WEB);
const fetched = [];
const logged = [];
const realFetch = globalThis.fetch;
globalThis.fetch = async (input, init) => {
  const url = String(input instanceof Request ? input.url : input);
  if (url.startsWith("data:")) return realFetch(input, init);
  fetched.push(url);
  throw new Error(`og-check refuses the network: ${url}`);
};
const realError = console.error;
console.error = (...a) => logged.push(a.map(String).join(" "));

const { drawnBy } = await import(pathToFileURL(join(OUT, "cmap.mjs")).href);
const og = await import(pathToFileURL(join(OUT, "og.mjs")).href);
const results = await import(pathToFileURL(join(OUT, "ogResults.mjs")).href);

for (const [file, has, lacks] of [
  ["inter-400.ttf", "AzДжΩλếçñ", "素한🙂إש"],
  ["inter-800.ttf", "AzДжΩλếçñ", "素한🙂إש"],
  ["bricolage-grotesque-800.ttf", "Az", "素한🙂إש"],
]) {
  const drawn = drawnBy(readFileSync(join(WEB, "app", "fonts", file)));
  for (const c of has) assert.ok(drawn.has(c.codePointAt(0)), `${file} draws ${c}`);
  for (const c of lacks) assert.ok(!drawn.has(c.codePointAt(0)), `${file} doesn't draw ${c}`);
}

const TEXTS = [
  "素数の間隔に関するエルデシュ予想の証明 🧮🔢",
  "إثبات حدسية إردوس حول الأعداد الأولية",
  "Emoji 👩‍👩‍👧‍👦🏳️‍🌈 family flags ✨",
  "Доказательство Ελληνικά Tiếng Việt café naïve",
  "e\u0301 decomposed",
  "🙂🙂🙂",
  "한국어 제목",
  "שלום עולם",
  "tab\there\nnewline",
  "plain words",
];
const chart = `data:image/svg+xml;base64,${Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"/>').toString("base64")}`;
const cards = TEXTS.flatMap((t) => [
  [`ogCard ${t}`, () => og.ogCard({ eyebrow: `@big ${t}`, title: t, alt: "@big", text: t, tag: t, stats: [{ n: 3, label: t }] })],
  [`ogGrowth ${t}`, () => og.ogGrowth({ eyebrow: t, title: t, alt: "growth", line: t, leaders: [{ id: t, n: 2 }], chart, start: t, end: t })],
  [`ogDay ${t}`, () => og.ogDay({ eyebrow: t, date: t, title: t, alt: "a day", text: t, stats: [{ n: 1, label: t }], bars: chart })],
  [`ogResults ${t}`, () => results.ogResults({ eyebrow: t, title: t, note: t, stats: [{ n: 4, label: t }], bars: [{ label: t, n: 2 }], more: 1 })],
  [`ogProblem ${t}`, () => results.ogProblem({ eyebrow: t, title: t, line: t, stats: [{ n: 5, label: t }], days: [1, 2], start: t, end: t, leaders: t })],
]);
for (const [name, draw] of cards) {
  const res = await draw();
  const png = Buffer.from(await res.arrayBuffer());
  assert.equal(png.subarray(1, 4).toString(), "PNG", `${name}: a PNG`);
}
console.error = realError;
globalThis.fetch = realFetch;
assert.deepEqual(fetched, [], "the cards fetch nothing");
assert.deepEqual(logged, [], "the cards log no error");
console.log(`og-check: ${cards.length} cards drawn with the network refused, none fetched or logged anything`);
