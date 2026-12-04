/**
 * A fake of the part of GitHub's public API the status page reads: the production monitor workflow's runs and the
 * issues the monitor opens, over the 30 days before `now`, as the fake index serves them under /_github/. The monitor
 * starts 24 days back; it runs after deploys three times a day, on its schedule every four hours for a few days and
 * every ten minutes for the last day, and not at all on one day. Three incidents each have their issue: one of 40
 * minutes, one of 100 that crosses midnight and names a page with a member's script in its report, and one of 12 whose
 * report says the sitemap listed no swarm. Beside them are issues the page must leave out: one with the monitor's title
 * by someone else, still open, a pull request by the monitor's account, and another title. A run is going on at `now`,
 * and the newest finished ones checked nothing: GitHub skipped one and cancelled another. The last day alone holds more
 * runs than one page of a hundred, so the page counts every earlier day a read each, a few per read of the record.
 *
 *   fakeGithub(now) -> { runs, issues };  githubAnswer(gh, path, query) -> [status, body, headers]
 */

export const SLUG = "earakely-scale/OpenAgentSwarm";
export const MONITOR_TITLE = "Production monitor: openagentswarms.com is failing";
const BOT = "github-actions[bot]";
const DAY = 86_400_000;
const H = 3_600_000;
const M = 60_000;

const iso = (t) => new Date(t).toISOString().replace(/\.\d{3}Z$/, "Z");

const report = (when, rows, extra = "") => {
  const failed = rows.filter((r) => r[1] !== "ok").length;
  const head = failed ? `**${failed} of ${rows.length} checks fail** on https://openagentswarms.com at ${when}.` : `All ${rows.length} checks pass on https://openagentswarms.com at ${when}.`;
  return [head, "", ...(extra ? [extra, ""] : []), "| Page | Result | Time | Tries |", "|---|---|---|---|", ...rows.map(([p, why, ms, n]) => `| \`${p}\` | ${why.replaceAll("|", "\\|")} | ${ms} ms | ${n} |`), "", `[Run](https://github.com/${SLUG}/actions/runs/1). This issue closes by itself when the site recovers.`].join("\n");
};

export function fakeGithub(now) {
  const end = now.getTime();
  const day0 = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
  const at = (daysAgo, h, m = 0) => day0 - daysAgo * DAY + h * H + m * M;
  const list = [];
  const run = (t, event, conclusion = "success") => {
    if (t <= end - 2 * M) list.push({ t, event, status: "completed", conclusion });
  };
  for (let d = 24; d >= 0; d--) {
    if (d === 12) continue;
    for (const h of [3, 11, 19]) run(at(d, h, 7), "workflow_run");
    if (d <= 18 && d >= 15) for (let h = 1; h < 24; h += 4) run(at(d, h, 30), "schedule");
  }
  run(at(9, 14, 0), "workflow_run", "failure");
  run(at(9, 14, 10), "workflow_run", "failure");
  run(at(9, 14, 25), "workflow_dispatch", "failure");
  run(at(9, 14, 40), "workflow_dispatch");
  run(at(5, 23, 30), "workflow_run", "failure");
  run(at(4, 0, 15), "workflow_run", "failure");
  run(at(4, 0, 50), "repository_dispatch", "failure");
  run(at(4, 1, 10), "workflow_run");
  run(at(2, 9, 10), "deployment_status", "failure");
  run(at(2, 9, 22), "workflow_dispatch");
  for (let t = end - DAY + 3 * M; t < end - 30 * M; t += 10 * M) run(t, "schedule");
  run(end - 25 * M, "workflow_run", "cancelled");
  run(end - 5 * M, "deployment_status", "skipped");
  list.push({ t: end - M, event: "workflow_run", status: "in_progress", conclusion: null });
  list.sort((a, b) => a.t - b.t);
  const runs = list
    .map((r, i) => ({
      id: 46_000_000_000 + i,
      run_number: i + 1,
      name: "monitor",
      event: r.event,
      status: r.status,
      conclusion: r.conclusion,
      created_at: iso(r.t),
      run_started_at: iso(r.t),
      updated_at: iso(r.t + 20_000),
      html_url: `https://github.com/${SLUG}/actions/runs/${46_000_000_000 + i}`,
      head_sha: (i * 2654435761).toString(16).padStart(8, "0").repeat(5).slice(0, 40),
    }))
    .reverse();

  const issue = (number, title, login, opened, closed, body, more = {}) => ({
    number,
    title,
    state: closed ? "closed" : "open",
    user: { login },
    created_at: iso(opened),
    updated_at: iso(closed ?? opened),
    closed_at: closed ? iso(closed) : null,
    html_url: `https://github.com/${SLUG}/issues/${number}`,
    body,
    ...more,
  });
  const issues = [
    issue(31, MONITOR_TITLE, BOT, at(9, 14, 1), at(9, 14, 41), report(iso(at(9, 14, 25)), [
      ["/s/host.openagentswarms.com/big", "answered 500", 2045, 3],
      ["/api/live", "answers an error: the index isn't reachable", 118, 3],
      ["/", "ok", 140, 1],
      ["/swarms", "ok", 168, 1],
    ])),
    issue(33, MONITOR_TITLE, "mallory", at(7, 10), undefined, "Not the monitor's: the page must leave this out."),
    issue(35, MONITOR_TITLE, BOT, at(6, 8), at(6, 9), "A pull request, which the issues list returns too.", { pull_request: { url: `https://api.github.com/repos/${SLUG}/pulls/35` } }),
    issue(37, MONITOR_TITLE, BOT, at(5, 23, 31), at(4, 1, 11), report(iso(at(4, 0, 50)), [
      ["/swarms", `isn't a whole page <img src=x onerror="window.__xss=9"> | with a pipe`, 99, 3],
      ["/s/host.openagentswarms.com/big/tasks", "The operation was aborted due to timeout", 20002, 3],
      ["/this-week", "shows the outage message", 310, 3],
      ["/sitemap.xml", "ok", 176, 1],
    ])),
    issue(39, "Weekly dependency report", BOT, at(3, 6), undefined, "Another of the account's issues."),
    issue(41, MONITOR_TITLE, BOT, at(2, 9, 11), at(2, 9, 23), report(iso(at(2, 9, 10)), [["/", "ok", 140, 1], ["/swarms", "ok", 168, 1]], "The sitemap lists no swarm, so no swarm page was checked.")),
  ].sort((a, b) => (a.created_at < b.created_at ? 1 : -1));
  return { runs, issues };
}

/** The answer to one GET under /_github: [status, JSON text, headers], with the rate-limit headers GitHub sends. */
export function githubAnswer(gh, path, q, now = Date.now()) {
  const headers = {
    "Content-Type": "application/json; charset=utf-8",
    "X-RateLimit-Limit": "60",
    "X-RateLimit-Remaining": "59",
    "X-RateLimit-Reset": String(Math.floor(now / 1000) + 3600),
  };
  const per = Math.min(100, Math.max(1, Number(q.get("per_page")) || 30));
  const page = Math.max(1, Number(q.get("page")) || 1);
  if (path === `/repos/${SLUG}/actions/workflows/monitor.yml/runs`) {
    const created = q.get("created") ?? "";
    const day = (t) => t.slice(0, 10);
    let runs = gh.runs;
    if (created.startsWith(">=")) runs = runs.filter((r) => day(r.created_at) >= created.slice(2));
    else if (created) runs = runs.filter((r) => day(r.created_at) === created);
    const status = q.get("status");
    if (status) runs = runs.filter((r) => r.status === status || r.conclusion === status);
    return [200, JSON.stringify({ total_count: runs.length, workflow_runs: runs.slice((page - 1) * per, page * per) }), headers];
  }
  if (path === `/repos/${SLUG}/issues`) {
    let issues = gh.issues;
    const creator = q.get("creator");
    if (creator) issues = issues.filter((i) => i.user.login === creator);
    const since = q.get("since");
    if (since) issues = issues.filter((i) => i.updated_at >= since);
    if (q.get("state") !== "all") issues = issues.filter((i) => i.state === (q.get("state") ?? "open"));
    return [200, JSON.stringify(issues.slice((page - 1) * per, page * per)), headers];
  }
  return [404, JSON.stringify({ message: "Not Found" }), headers];
}
