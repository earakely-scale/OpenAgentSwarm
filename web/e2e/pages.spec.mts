import { test } from "@playwright/test";
import { check, MISSING_ENDPOINT, resource } from "./checks.mts";
import { notFound, PAGES, visits } from "./pages.mts";

const old = process.env.E2E_MODE === "old";

for (const row of PAGES) {
  for (const { path, swarm } of visits(row)) {
    const title = `${row.name}${swarm ? ` on ${swarm}` : ""} (${path})`;
    if (row.fetch) {
      test(title, async ({ request }, info) => {
        test.skip(info.project.name !== "desktop", "what's fetched is the same at every size and in every browser");
        await resource(request, path, row.fetch!, old ? (row.old ?? row.status ?? 200) : (row.status ?? 200));
      });
    } else {
      // A page that reads the public Index API from the browser finds the endpoints an older index lacks missing.
      const expected = old ? { ...row, allow: row.allow ? new RegExp(`${MISSING_ENDPOINT.source}|${row.allow.source}`) : MISSING_ENDPOINT } : row;
      const changed = old && row.old !== undefined;
      test(title, async ({ page, browserName }) => {
        if (row.slow) test.slow();
        if (row.redirects && browserName === "webkit") await page.request.get(path, { maxRedirects: 0 });
        await check(page, path, changed ? { ...expected, status: row.old, landmark: row.old === 404 ? notFound : row.landmark } : expected);
      });
    }
  }
}
