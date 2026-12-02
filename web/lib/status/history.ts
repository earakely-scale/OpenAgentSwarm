import "server-only";
import { coalesce } from "../coalesce";
import { REPO } from "../format";
import type { Incident, MonitorDay, MonitorHistory, RunDot } from "./historyModel";
import type { MonitorLatest } from "./model";

/** GitHub's public API, or where OAS_GITHUB_API points it: the e2e suite's fake index stands in for it. */
const API = (process.env.OAS_GITHUB_API || "https://api.github.com").replace(/\/$/, "");
const SLUG = REPO.replace(/^https:\/\/github\.com\//, "");
const WORKFLOW = "monitor.yml";
/** The issue the monitor opens while the site fails, by its exact title and author, as the workflow finds its own. */
const TITLE = "Production monitor: openagentswarms.com is failing";
const BOT = "github-actions[bot]";

export const HISTORY_DAYS = 30;
const DAY = 86_400_000;
/** The record's newest part is read again at most every five minutes; a day that has ended never changes. */
const RECENT_S = 300;
const ENDED_S = 7 * 86_400;
/** Days whose run count one read may ask for, past the newest hundred runs; the next read asks for the next ones. */
const DAY_READS = 12;
/** The run that opens an incident starts before its issue does: by up to its job's limit. */
const OPENER_MS = 10 * 60_000;

type GH<T> = { ok: true; data: T } | { ok: false; error: string };

/** Until when GitHub turned this process away: no call goes out before then. */
let blockedUntil = 0;
/** The run counts of days that have ended, as GitHub gave them: each is asked for once by this process. */
const endedDays = new Map<string, number>();

const headers = { Accept: "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28", "User-Agent": "openagentswarms-site" };

const limited = () =>
  `GitHub's API turned this site away for its limit on reads without an account; it reads the record again after ${new Date(blockedUntil).toISOString().slice(11, 16)} UTC`;

/**
 * One GET of the repository's API, kept in the data cache `revalidate` seconds; a cached answer is served while the
 * next is read, and a failed read never replaces it. Turned away for the rate limit, this process asks nothing more
 * until GitHub says the limit resets.
 */
async function gh<T>(path: string, revalidate: number): Promise<GH<T>> {
  if (Date.now() < blockedUntil) return { ok: false, error: limited() };
  try {
    const res = await fetch(`${API}/repos/${SLUG}${path}`, { next: { revalidate }, headers, signal: AbortSignal.timeout(6000) });
    if (res.status === 403 || res.status === 429) {
      const after = Number(res.headers.get("retry-after")) || 0;
      const reset = Number(res.headers.get("x-ratelimit-reset")) * 1000 || 0;
      if (after || res.headers.get("x-ratelimit-remaining") === "0") {
        blockedUntil = after ? Date.now() + after * 1000 : Math.max(reset, Date.now() + 60_000);
        return { ok: false, error: limited() };
      }
    }
    if (!res.ok) return { ok: false, error: `GitHub answered ${res.status}` };
    return { ok: true, data: (await res.json()) as T };
  } catch {
    return { ok: false, error: "GitHub isn't answering" };
  }
}

/** A run as the record counts it. `ran` is a finished run that checked the site: GitHub also finishes runs it skipped
 * (a deployment that isn't live yet) or cancelled (a newer run took its place). */
type Run = { id: number; event: string; done: boolean; ran: boolean; passed: boolean; failed: boolean; at: string };

const isObj = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
const iso = (v: unknown) => (typeof v === "string" && !Number.isNaN(Date.parse(v)) ? new Date(v).toISOString().replace(/\.000Z$/, "Z") : undefined);
const dayOf = (t: string | number) => new Date(t).toISOString().slice(0, 10);

function runOf(v: unknown): Run | undefined {
  if (!isObj(v) || !Number.isSafeInteger(v.id) || typeof v.event !== "string") return undefined;
  const at = iso(v.run_started_at) ?? iso(v.created_at);
  if (!at) return undefined;
  const done = v.status === "completed";
  const ran = done && v.conclusion !== "skipped" && v.conclusion !== "cancelled";
  return { id: v.id as number, event: v.event, done, ran, passed: done && v.conclusion === "success", failed: done && v.conclusion === "failure", at };
}

/** A page of runs: how many the query matches in all, and the ones on the page. */
function runsOf(p: GH<unknown>): { total: number; runs: Run[] } | undefined {
  if (!p.ok || !isObj(p.data) || !Array.isArray(p.data.workflow_runs)) return undefined;
  const runs = p.data.workflow_runs.map(runOf).filter((r): r is Run => !!r);
  return { total: Number.isSafeInteger(p.data.total_count) ? (p.data.total_count as number) : runs.length, runs };
}

/** What started a run: a deploy (CI finishing on main, or the host saying a deployment is live), the schedule, or a person. */
function eventOf(e: string): RunDot["event"] {
  if (e === "workflow_run" || e === "deployment_status" || e === "repository_dispatch") return "deploy";
  if (e === "schedule") return "schedule";
  if (e === "workflow_dispatch") return "hand";
  return "other";
}

const runUrl = (id: number) => `${REPO}/actions/runs/${id}`;

/** The monitor's report as its issue holds the last one: how many checks failed, which, and why. */
function readReport(body: string): Pick<Incident, "checks" | "failed" | "more" | "note"> {
  const text = body.slice(0, 40_000);
  const head = /^\*\*(\d{1,4}) of (\d{1,4}) checks fail\*\*/m.exec(text);
  const failed: Incident["failed"] = [];
  for (const m of text.matchAll(/^\| `([^`\n]{1,300})` \| ((?:\\\||[^|\n]){1,400}) \| \d{1,7} ms \| \d{1,3} \|$/gm)) {
    const why = m[2].replaceAll("\\|", "|").trim();
    if (why !== "ok") failed.push({ what: m[1].slice(0, 120), why: why.slice(0, 160) });
  }
  return {
    checks: head ? { failed: Number(head[1]), total: Number(head[2]) } : undefined,
    failed: failed.slice(0, 6),
    more: Math.max(0, failed.length - 6),
    note: /^The sitemap lists no swarm, so no swarm page was checked\.$/m.test(text) ? "The sitemap listed no swarm, so the monitor checked no swarm's pages." : undefined,
  };
}

function incidentOf(v: unknown, now: number): Omit<Incident, "runs"> | undefined {
  if (!isObj(v) || "pull_request" in v || v.title !== TITLE || !isObj(v.user) || v.user.login !== BOT || !Number.isSafeInteger(v.number)) return undefined;
  const opened = iso(v.created_at);
  if (!opened) return undefined;
  const closed = v.state === "closed" ? iso(v.closed_at) : undefined;
  const minutes = Math.max(0, ((closed ? Date.parse(closed) : now) - Date.parse(opened)) / 60_000);
  return { number: v.number as number, url: `${REPO}/issues/${v.number}`, opened, closed, minutes, ...readReport(typeof v.body === "string" ? v.body : "") };
}

/** Minutes of [a, b) that fall in the UTC day starting at `start`. */
const overlap = (a: number, b: number, start: number) => Math.max(0, Math.min(b, start + DAY) - Math.max(a, start)) / 60_000;

function dayTone(d: Omit<MonitorDay, "tone">): MonitorDay["tone"] {
  if (d.failingMin >= 60) return "bad";
  if (d.failingMin > 0 || d.failed > 0) return "warn";
  if (d.runs === undefined) return "unread";
  return d.runs > 0 ? "ok" : "none";
}

/**
 * The production monitor's last 30 days, from its runs and the issues it opens: a bar per UTC day, every incident with
 * what failed, and the newest runs. The newest hundred runs come in one read; when the window holds more, the days
 * past them are counted one read each, a few per read of the record and each ended day once, so every read of the
 * record counts the next days until all are.
 */
async function read(now: number): Promise<MonitorHistory> {
  const first = Date.parse(dayOf(now - (HISTORY_DAYS - 1) * DAY));
  const since = dayOf(first);
  const runsPath = (q: string, n = 100) => `/actions/workflows/${WORKFLOW}/runs?per_page=${n}&exclude_pull_requests=true&${q}`;
  const window = `created=${encodeURIComponent(`>=${since}`)}`;
  const [page, issues] = await Promise.all([
    gh<unknown>(runsPath(window), RECENT_S),
    gh<unknown>(`/issues?state=all&creator=${encodeURIComponent(BOT)}&per_page=100&since=${since}T00:00:00Z`, RECENT_S),
  ]);
  const got = runsOf(page);
  if (!got) return { ok: false, error: page.ok ? "GitHub's answer isn't a list of runs" : page.error };
  const { runs } = got;
  const missing: string[] = [];
  let failures = runs.filter((r) => r.failed);
  /** Runs counted by day, for the days the newest hundred don't cover in full. */
  const counted = new Map<string, number>();
  const complete = got.total <= runs.length;
  if (!complete) {
    const today = dayOf(now);
    for (const d of endedDays.keys()) if (d < since) endedDays.delete(d);
    const days: string[] = [];
    for (let t = Date.parse(dayOf(runs.at(-1)?.at ?? now)); t >= first; t -= DAY) days.push(dayOf(t));
    const asked = days.filter((d) => d === today || !endedDays.has(d)).slice(0, DAY_READS);
    const [failedPage, counts] = await Promise.all([
      gh<unknown>(runsPath(`status=failure&${window}`), RECENT_S),
      Promise.all(asked.map((d) => gh<unknown>(runsPath(`created=${d}`, 1), d < today ? ENDED_S : RECENT_S))),
    ]);
    const f = runsOf(failedPage);
    if (f) failures = [...new Map([...failures, ...f.runs].map((r) => [r.id, r])).values()];
    else missing.push("the failed runs past the newest hundred");
    asked.forEach((d, i) => {
      const c = runsOf(counts[i]);
      if (!c) return;
      counted.set(d, c.total);
      if (d < today) endedDays.set(d, c.total);
    });
    for (const d of days) if (!counted.has(d) && endedDays.has(d)) counted.set(d, endedDays.get(d)!);
    const unread = days.length - counted.size;
    if (unread > 0) missing.push(`how many runs ${unread === 1 ? "one earlier day" : `${unread} earlier days`} had`);
  }

  const raw = issues.ok && Array.isArray(issues.data) ? issues.data : [];
  if (!issues.ok) missing.push("the incidents");
  const incidents: Incident[] = raw
    .map((v) => incidentOf(v, now))
    .filter((i): i is Omit<Incident, "runs"> => !!i && (!i.closed || Date.parse(i.closed) >= first))
    .sort((a, b) => Date.parse(b.opened) - Date.parse(a.opened))
    .map((i) => ({ ...i, runs: failures.filter((r) => Date.parse(r.at) >= Date.parse(i.opened) - OPENER_MS && (!i.closed || r.at <= i.closed)).length }));

  const oldest = runs.at(-1)?.at;
  const days: MonitorDay[] = [];
  for (let t = first; t <= now; t += DAY) {
    const key = dayOf(t);
    const inFull = complete || (oldest !== undefined && key > dayOf(oldest));
    const spans = incidents.map((i) => overlap(Date.parse(i.opened), i.closed ? Date.parse(i.closed) : now, t));
    const d = {
      day: key,
      runs: inFull ? runs.filter((r) => r.ran && dayOf(r.at) === key).length : counted.get(key),
      failed: failures.filter((r) => dayOf(r.at) === key).length,
      failingMin: Math.round(spans.reduce((a, b) => a + b, 0)),
      incidents: incidents.filter((_, k) => spans[k] > 0).map((i) => i.number),
    };
    days.push({ ...d, tone: dayTone(d) });
  }

  const ran = runs.filter((r) => r.ran);
  const byEvent: Record<RunDot["event"], number> = { deploy: 0, schedule: 0, hand: 0, other: 0 };
  for (const r of runs) byEvent[eventOf(r.event)]++;
  const open = incidents.find((i) => !i.closed);
  const last = ran[0];
  const monitor: MonitorLatest = {
    run: last ? { at: last.at, passed: last.passed, event: eventOf(last.event), url: runUrl(last.id) } : undefined,
    open: open ? { number: open.number, url: open.url, since: open.opened } : undefined,
    last: incidents[0] && { number: incidents[0].number, opened: incidents[0].opened, closed: incidents[0].closed, minutes: incidents[0].minutes },
  };
  return {
    ok: true,
    at: new Date(now).toISOString(),
    since,
    days,
    incidents,
    latest: ran
      .slice(0, 60)
      .reverse()
      .map((r) => ({ at: r.at, passed: r.passed, event: eventOf(r.event), url: runUrl(r.id) })),
    total: got.total,
    failed: failures.length,
    read: runs.length,
    byEvent,
    first: complete ? oldest : undefined,
    partial: missing.length ? `Still to come from GitHub: ${missing.join("; ")}.` : undefined,
    monitor,
  };
}

let lastGood: Extract<MonitorHistory, { ok: true }> | undefined;

/** Whether a record still lacks some days' counts, which the next read asks for. */
export const unreadDays = (h: MonitorHistory) => h.ok && h.days.some((d) => d.tone === "unread");

/**
 * The record, shared by every caller in this process for a minute, 15 s while some days' counts are still to come and
 * half a minute after a failure. While GitHub doesn't answer, or turns this site away, the last record this process
 * read stands, saying why and from when.
 */
export function readHistory(): Promise<MonitorHistory> {
  return coalesce("status history", (h: MonitorHistory) => (!h.ok || h.stale ? 30_000 : unreadDays(h) ? 15_000 : 60_000), async () => {
    const h = await read(Date.now());
    if (h.ok) lastGood = h;
    return h.ok || !lastGood ? h : { ...lastGood, stale: h.error };
  });
}

/** The record as this process last read it whole, for a reader that can't wait on GitHub. */
export const lastHistory = () => lastGood;
