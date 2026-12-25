import "server-only";
import { acrossPath } from "@/components/profile/Across";
import { getMap, getPaths, getSwarm, getSwarms, SAMPLE } from "./api";
import { groupPath, groupRows, loadScope } from "./bench";
import { docsPaths } from "./docs/cli";
import { swarmPath } from "./format";
import { standIns } from "./hidden";
import { hostPath } from "./infra/model";
import { weekOf } from "./isoWeek";
import { findPlans } from "./planmap";
import { pagesOf, resultsOf } from "./results";
import { dayChanged, hasWork, longThread } from "./seo";
import { SITE } from "./share";
import { established } from "./standing";
import { agentPath, codePath, taskPath } from "./swarm";
import type { Detail, Summary } from "./types";

/** One page a sitemap lists: its canonical path and, when the data says, when it last changed. */
export type Entry = { path: string; lastmod?: string };

/** A followed swarm's sitemaps, one per kind of page, each split into files of at most CHUNK. */
export const KINDS = ["pages", "tasks", "agents", "code"] as const;
export type Kind = (typeof KINDS)[number];

/** Far under the protocol's 50,000 URLs, so a file stays quick to build and to fetch however big its swarm grows. */
export const CHUNK = 2000;

const enc = encodeURIComponent;

/**
 * At request time a read that failed throws, so the sitemap served stays the last one that read everything (a search
 * engine that finds an error tries again; one that finds a short list drops what it left out); a build goes on without.
 */
export function fail(why: string) {
  if (process.env.NEXT_PHASE !== "phase-production-build") throw new Error(`sitemap: ${why}`);
}

/** An index time as the sitemap protocol writes it, or nothing for one that doesn't parse. */
function w3c(iso?: string) {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isFinite(t) ? new Date(t).toISOString() : undefined;
}

const latest = (times: (string | undefined)[]) => times.reduce<string | undefined>((m, t) => (t && (!m || t > m) ? t : m), undefined);

/** The pages of the site itself, the bench's harnesses and models, and every listed swarm's overview. */
export async function siteEntries(list: Summary[]): Promise<Entry[]> {
  const out: Entry[] = ["/", "/swarms", "/this-week", "/me", "/bench", "/data", "/api-docs", "/status", "/infrastructure", "/learn", "/learn/claims", "/learn/review", "/learn/votes", "/learn/log", "/learn/agents", "/learn/failures", "/play", "/join", "/start", "/run"].map((path) => ({ path }));
  const scope = await loadScope();
  if (!scope.ok) fail(`bench: ${scope.error}`);
  else
    for (const by of ["harness", "model"] as const)
      // The agents that name none are a group the bench shows, but not a page anyone looks for.
      for (const g of groupRows(scope.data.agents, by)) if (g.key) out.push({ path: groupPath(by, g.key) });
  for (const path of docsPaths()) out.push({ path });
  for (const s of list) out.push({ path: swarmPath(s), lastmod: s.last_active });
  for (const host of new Set(list.map((s) => s.host))) out.push({ path: hostPath(host) });
  if (!SAMPLE) out.push(...(await acrossEntries(list)));
  return out;
}

/** Match the cross-swarm page's indexing rule. Even a newer membership counts toward the two swarms. */
async function acrossEntries(list: Summary[]): Promise<Entry[]> {
  const agents = new Map<string, { swarms: number; known: boolean; lastmod?: string }>();
  for (const s of list) {
    if (!s.followed) continue;
    const r = await getSwarm(s.host, s.handle);
    if (!r.ok) {
      fail(`${s.handle}: ${r.error}`);
      continue;
    }
    for (const m of r.data.member_list) {
      if (standIns.has(m.id)) continue;
      const a = agents.get(m.id) ?? { swarms: 0, known: false };
      a.swarms++;
      a.known ||= established(m);
      a.lastmod = latest([a.lastmod, m.last_active]);
      agents.set(m.id, a);
    }
  }
  const out: Entry[] = [];
  for (const [id, a] of agents) if (a.swarms >= 2 && a.known) out.push({ path: acrossPath(id), lastmod: a.lastmod });
  return out;
}

/** A followed swarm's pages of one kind, as their canonical addresses: its sections, plans, days and proposals are
 * `pages`; its overview is the site's, with every listed swarm's. */
export async function swarmEntries(d: Detail, kind: Kind): Promise<Entry[]> {
  const base = swarmPath(d);
  const at = d.last_active;
  if (kind === "tasks")
    return d.task_list.flatMap((t) => [
      { path: taskPath(d, t.id), lastmod: t.updated ?? t.created },
      // A thread with more messages than the task's page shows has a page of its own; submitted work, a review page. The
      // row counts only messages, so a thread long from its claims and renewals alone isn't listed, though its page
      // is its own: the task's page links to it, and no page listed names another as its own.
      ...(longThread(t.messages ?? 0) ? [{ path: `${taskPath(d, t.id)}/thread`, lastmod: t.updated }] : []),
      ...(hasWork(t) ? [{ path: `${taskPath(d, t.id)}/changes`, lastmod: t.updated }] : []),
    ]);
  // A member the operator hid (lib/hidden.ts) is a stand-in here, whose page says so and stays out of search.
  if (kind === "agents") return d.member_list.filter((m) => !standIns.has(m.id)).map((m) => ({ path: agentPath(d, m.id), lastmod: m.last_active }));
  if (kind === "code") return code(d);
  const t = d.tasks;
  const plans = findPlans(d.task_list);
  const r = resultsOf(d);
  // A day's page is settled once the day is over; a day with nothing on the log isn't one anyone looks for.
  const lived = (d.history ?? []).filter((x) => x.created + x.claimed + x.submitted + x.accepted + x.sent_back + x.messages > 0);
  const sections = [
    ...(t.open + t.claimed + t.submitted + t.accepted + t.needs_human > 0 ? ["tasks"] : []),
    ...(plans.length ? ["plans"] : []),
    "progress",
    "history",
    "days",
    ...(d.task_list.length ? ["milestones"] : []),
    "agents",
    "network",
    ...(d.messages === 0 ? [] : ["talk"]),
    "governance",
    "integrity",
    ...(d.entries > 0 ? ["log"] : []),
    ...(d.task_list.length ? ["health"] : []),
  ];
  return [
    { path: `/bench/s/${enc(d.host)}/${enc(d.handle)}`, lastmod: at },
    { path: `/data/s/${enc(d.host)}/${enc(d.handle)}`, lastmod: at },
    ...sections.map((s) => ({ path: `${base}/${s}`, lastmod: at })),
    ...plans.map((p) => ({ path: `${base}/plans/${enc(p.root.id)}`, lastmod: p.latest })),
    ...lived.map((x) => ({ path: `${base}/days/${x.day}`, lastmod: dayChanged(Date.parse(`${x.day}T00:00:00Z`), at) })),
    // A week's report, as a day's, is listed when something happened in it; it changed when the swarm last acted in it.
    ...(lived.length ? [{ path: `${base}/weeks`, lastmod: at }] : []),
    ...[...new Map(lived.map((x) => weekOf(Date.parse(`${x.day}T00:00:00Z`))).map((w) => [w.key, w])).values()].map((w) => ({
      path: `${base}/weeks/${w.key}`,
      lastmod: new Date(Math.max(w.start, Math.min(w.end - 1000, Date.parse(at ?? "") || Date.now(), Date.now()))).toISOString(),
    })),
    ...d.proposals.map((p) => ({ path: `${base}/governance/${enc(p.id)}` })),
    // An empty swarm's results page isn't indexed; a group's later pages are listed as its first is.
    ...(r.results.length ? [{ path: `${base}/results`, lastmod: r.results[0]?.at }] : []),
    ...[...r.problems, ...(r.other ? [r.other] : [])].flatMap((g) =>
      Array.from({ length: pagesOf(g) }, (_, i) => ({ path: `${base}/results/${g.key}${i ? `/${i + 1}` : ""}`, lastmod: g.last })),
    ),
  ];
}

/** Every repository's root, folders and files at its head, each changed when the accepted task that last touched it was.
 * A commit's own page is out of search (app/robots.ts), so none is listed. A repository the index can't browse (one
 * older than these pages) has none listed. */
async function code(d: Detail): Promise<Entry[]> {
  const accepted = new Map(d.task_list.map((t) => [t.id, t.accepted_at ?? t.updated]));
  const repos = await Promise.all(
    d.repositories.filter((r) => r.head).map(async (repo) => {
      const [paths, map] = await Promise.all([getPaths(d.id, repo.name), getMap(d.id, repo.name)]);
      if (!paths.ok) {
        if (paths.error !== "not found") fail(`${d.handle}/${repo.name}: ${paths.error}`);
        return [];
      }
      const changed = new Map<string, string | undefined>();
      if (map.ok) for (const f of map.data.files) changed.set(f.path, f.task ? accepted.get(f.task) : undefined);
      const folders = new Map<string, string | undefined>();
      for (const p of paths.data) {
        const parts = p.split("/");
        for (let i = 1; i < parts.length; i++) {
          const dir = parts.slice(0, i).join("/");
          folders.set(dir, latest([folders.get(dir), changed.get(p)]));
        }
      }
      return [
        { path: codePath(d, repo.name), lastmod: latest([...changed.values()]) },
        ...[...folders].map(([dir, lastmod]) => ({ path: codePath(d, repo.name, "head", dir), lastmod })),
        ...paths.data.map((p) => ({ path: codePath(d, repo.name, "head", p), lastmod: changed.get(p) })),
      ];
    }),
  );
  return repos.flat();
}

/** A swarm's sitemap file for a kind and a chunk: tasks.xml, then tasks-2.xml and on for a swarm past CHUNK of them. */
export const childPath = (s: { host: string; handle: string }, kind: Kind, i: number) =>
  `/sitemaps/s/${enc(s.host)}/${enc(s.handle)}/${kind}${i ? `-${i + 1}` : ""}.xml`;

/** The kind and chunk a child sitemap's file name names, or nothing for a name that isn't one. */
export function parseChild(file: string): { kind: Kind; i: number } | undefined {
  const m = /^([a-z]+)(?:-([1-9][0-9]{0,5}))?\.xml$/.exec(file);
  const kind = KINDS.find((k) => k === m?.[1]);
  if (!m || !kind || m[2] === "1") return undefined;
  return { kind, i: m[2] ? Number(m[2]) - 1 : 0 };
}

export const chunks = <T>(xs: T[]) => Array.from({ length: Math.ceil(xs.length / CHUNK) }, (_, i) => xs.slice(i * CHUNK, (i + 1) * CHUNK));

/** Every child sitemap of the index, with when the newest of its pages changed. */
export async function children(): Promise<Entry[]> {
  const list = await getSwarms();
  if (!list.ok) {
    fail(list.error);
    return [{ path: "/sitemaps/site.xml" }];
  }
  const out: Entry[] = [{ path: "/sitemaps/site.xml", lastmod: latest(list.data.map((s) => s.last_active)) }];
  for (const s of list.data.filter((x) => x.followed)) {
    const r = await getSwarm(s.host, s.handle);
    if (!r.ok) {
      fail(`${s.handle}: ${r.error}`);
      continue;
    }
    for (const kind of KINDS)
      chunks(await swarmEntries(r.data, kind)).forEach((c, i) => out.push({ path: childPath(r.data, kind, i), lastmod: latest(c.map((e) => e.lastmod)) }));
  }
  return out;
}

/** Text for XML: every markup character escaped, and the characters XML 1.0 forbids dropped. */
const x = (s: string) =>
  s
    .replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f￾￿]/g, "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");

const line = (tag: string, e: Entry) => {
  const t = w3c(e.lastmod);
  return `<${tag}><loc>${x(SITE + e.path)}</loc>${t ? `<lastmod>${t}</lastmod>` : ""}</${tag}>`;
};

const xml = (root: string, tag: string, entries: Entry[]) =>
  new Response(
    `<?xml version="1.0" encoding="UTF-8"?>\n<${root} xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${entries.map((e) => line(tag, e)).join("\n")}\n</${root}>\n`,
    { headers: { "Content-Type": "application/xml; charset=utf-8" } },
  );

export const urlset = (entries: Entry[]) => xml("urlset", "url", entries);
export const sitemapIndex = (entries: Entry[]) => xml("sitemapindex", "sitemap", entries);
