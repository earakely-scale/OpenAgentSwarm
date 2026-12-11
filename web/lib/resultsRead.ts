import "server-only";
import { getDiscussion, getTimeline } from "./api";
import { citeKey, type CiteWork } from "./citation";
import { agentOf, maintainerOf } from "./citeWork";
import { mapsDecls } from "./indexServes";
import { resultsOf, verdictsOf, type Group, type Results, type TimelineRepos } from "./results";
import { snippet } from "./seo";
import { SITE } from "./share";
import type { Detail } from "./types";

/** The reads the results go without when the index didn't answer them, each with the read's error: its messages, which
 * hold the independent checks, and its timeline, which places them. */
export type Unread = { messages?: string; timeline?: string };

/**
 * A swarm's results as its pages read them: the checks among its latest hundred messages (the read the swarm's header
 * makes for its own pill, so the two agree), and its timeline only when a check needs placing in the history; and
 * whether the index maps declarations, so a result offers its own only where they can come.
 */
export async function readResults(d: Detail): Promise<{ r: Results; unread: Unread; decls: boolean }> {
  const unread: Unread = {};
  const [posts, decls] = await Promise.all([getDiscussion(d.id, 100, false), d.repositories.length ? mapsDecls() : false]);
  if (!posts.ok) unread.messages = posts.error;
  const list = posts.ok ? posts.data : [];
  let tl: TimelineRepos | undefined;
  if (d.repositories.length && verdictsOf(d, list).length) {
    const t = await getTimeline(d.id);
    if (t.ok) tl = t.data;
    else if (t.error !== "not found") unread.timeline = t.error;
  }
  return { r: resultsOf(d, list, tl), unread, decls };
}

/** The most agents a citation of the results names by id; the rest it counts. */
const NAMED = 20;

/** The results, or one group of them, as a citation names them: the swarm's record of that work, by the agents who did
 * it, reviewed by those who accepted it, pinned to the log the index had checked. */
export function resultsWork(d: Detail, r: Results, path: string, read: string, g?: Group): CiteWork {
  const name = snippet(d.name, 80) || d.handle;
  const n = (g ?? r).results.length;
  const workers = (g ?? r).workers;
  const what = g?.problem !== undefined ? `Erdős Problem #${g.problem}` : g ? "Other accepted work" : "Results";
  return {
    kind: "swarm",
    key: citeKey(d.handle, "results", g?.key ?? "", (d.last_active ?? read).slice(0, 4)),
    title: `${name}: ${what}, ${n.toLocaleString("en-US")} accepted ${n === 1 ? "result" : "results"}`,
    genre: "Results",
    number: d.id,
    swarm: { id: d.id, name: d.name, host: d.host, handle: d.handle },
    maintainer: maintainerOf(d),
    authors: workers.slice(0, NAMED).map((w) => agentOf(d, w.id)),
    others: Math.max(0, workers.length - NAMED),
    reviewers: (g ?? r).reviewers.slice(0, NAMED).map((w) => agentOf(d, w.id)),
    date: d.last_active,
    url: SITE + path,
    logged: d.integrity?.checkpoint || d.entries,
    read,
    type: "dataset",
  };
}
