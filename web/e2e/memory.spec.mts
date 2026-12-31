import { test, expect } from "@playwright/test";
import { readFileSync } from "node:fs";

const demo = JSON.parse(readFileSync("app/research/memory/demo.json", "utf8"));
const file = (rows: unknown) => ({
  name: "drafts.json",
  mimeType: "application/json",
  buffer: Buffer.from(JSON.stringify(rows)),
});

test("follow premises and counterexamples from Open data", async ({ page }) => {
  await page.goto("/data");
  await page.getByRole("link", { name: /Explore research memory/ }).click();
  await expect(page.getByRole("heading", {name:"Research memory", exact:true})).toBeVisible();
  const detail = page.locator("main article");
  await expect(detail).toContainText("Any three consecutive");
  await detail.getByRole("button", { name: /first three positive/ }).click();
  await expect(detail).toContainText("Used by");
  await detail.getByRole("button", { name: /Any three/ }).click();
  await detail.getByRole("button", { name: /next three/ }).click();
  await expect(detail).toContainText("Challenges");
  await page.getByRole("searchbox", { name: "Search findings" }).fill("missing query");
  await page.getByRole("button", { name: "Clear search" }).click();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test("read CLI drafts locally and hide holdouts and matching claims", async ({ page }) => {
  await page.goto("/research/memory");
  const main = page.locator("main");
  const requests: string[] = [];
  page.on("request", r => requests.push(r.url() + r.postData()));
  const rows = [
    { ...demo[0], claim: "local-only-claim", source: { author: "private-author" }, review_note: "private-note" },
    { ...demo[1], split: "holdout" },
    { ...demo[2], claim: demo[1].claim.toUpperCase() },
    { ...demo[0], id: "1".repeat(64), claim: "Updated bound", supersedes: demo[0].id, depends_on: ["2".repeat(64)] },
  ];
  await main.locator('input[type=file]').setInputFiles(file(rows));
  await expect(main).toContainText("Local file · 2 visible · 2 hidden");
  await expect(main).not.toContainText(/private-|first three positive/i);
  await expect(main).toContainText("Hidden holdout reference");
  await expect(main).toContainText("oas memory verify " + demo[0].id);
  await main.locator("article").getByRole("button", { name: /Updated bound/ }).click();
  await expect(main).toContainText("Missing record 2222222222");
  await expect(main).toContainText("Supersedes");
  await page.getByRole("searchbox", { name: "Search findings" }).fill("local-only-claim");
  await expect(main.locator("article")).toContainText("local-only-claim");
  expect(requests.join(" ")).not.toContain("local-only-claim");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await main.getByText("Restore examples").click();
  await expect(main).toContainText("Example catalog");
});

test("invalid files preserve the current catalog", async ({ page }) => {
  await page.goto("/research/memory");
  const main = page.locator("main");
  const input = main.locator('input[type=file]');
  for (const data of [{}, demo.concat(demo), [{...demo[0], evidence: ["../private"]}],
      [{...demo[0], evidence: ["finding.json"]}], [{...demo[0], evidence: ["same", "same"]}],
      [{...demo[0], depends_on: Array(33).fill(demo[1].id)}],
      [{...demo[0], contradicts: "bad"}], Array(5001).fill(demo[0])]) {
    await input.setInputFiles(file(data));
    await expect(main.getByRole("alert")).toBeVisible();
    await expect(main).toContainText("Example catalog");
    await input.setInputFiles(file([]));
    await expect(main).toContainText("No visible records");
    await main.getByRole("button", { name: "Restore examples" }).click();
  }
});
