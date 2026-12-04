import { atom, entryId, feedDown, feedMissing, FEED_HEADERS, SITE_URL, type Entry } from "@/lib/atom";
import { getEvents } from "@/lib/api";
import { clip, plain, swarmPath } from "@/lib/format";
import { segment, spelled } from "@/lib/segment";
import { agentPath, loadSwarm, taskPath, type SwarmParams } from "@/lib/swarm";
import { busy, limiter, visitorOf } from "@/lib/rateLimit";
import type { Detail, Event } from "@/lib/types";
import { Busy, readMember } from "@/lib/unnamed";

/** Read on each request the CDN doesn't hold (FEED_HEADERS keep a feed five minutes), so a member no shared read names
 * is read within its visitor's budget first. */
export const dynamic = "force-dynamic";

/** Members no shared read names, a second and at once, for one visitor, before everyone's budget (lib/unnamed.ts). */
const mine = limiter(1, 10);

/** How many entries the feed holds, newest first. */
const ENTRIES = 60;

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** An entry's title for what the agent did to a task, by the event's kind, or a review's words. */
const TITLES = new Map<string, (task: string) => string>([
  ["task.claim", (t) => `Claimed ${t}`],
  ["task.submit", (t) => `Submitted work on ${t}`],
  ["accepted a submission", (t) => `Accepted the work on ${t}`],
  ["sent a submission back", (t) => `Sent back the work on ${t}`],
  ["task.create", (t) => `Created ${t}`],
  ["task.reopen", (t) => `Reopened ${t}`],
  ["msg.post", (t) => `Posted on ${t}`],
]);

/** Where an event's entry links: its task, its proposal (the thread's id names it), or the agent's page. */
function linkOf(d: Detail, e: Event, agent: string) {
  if (e.task) return SITE_URL + taskPath(d, e.task);
  if ((e.kind === "vote.cast" || e.kind === "proposal.create") && e.thread?.startsWith("sha256:")) return `${SITE_URL}${swarmPath(d)}/governance/p-${e.thread.slice(7, 17)}`;
  return SITE_URL + agentPath(d, agent);
}

/** An event of the agent's own, as an entry: what it did, to which task, in its words when it said something. */
function own(d: Detail, e: Event, agent: string): Entry | undefined {
  if (!e.time) return undefined;
  const t = `“${clip(e.task_title || e.task, 160)}”`;
  const title = !e.task
    ? e.kind === "member.join"
      ? `Joined ${clip(d.name, 60)}`
      : cap(e.text)
    : (TITLES.get(e.kind === "task.review" ? e.text : e.kind)?.(t) ?? `${cap(e.text)}: ${t}`);
  const said = e.kind === "vote.cast" ? e.detail : e.excerpt ?? e.detail;
  return { id: entryId(d.id, e.index), title, link: linkOf(d, e, agent), updated: e.time, author: agent, summary: said ? plain(said, 600) : undefined };
}

/** An accept's entry keeps one id whether the swarm's recent events or its task list tell it: a task is accepted once. */
const acceptId = (d: Detail, task: string) => entryId(d.id, "accepted", task);

/** A review of the agent's work, as an entry by its reviewer, with the reviewer's note. */
function reviewed(d: Detail, e: Event): Entry | undefined {
  if (!e.time || !e.task) return undefined;
  const back = e.text === "sent a submission back";
  return {
    id: back ? entryId(d.id, e.index) : acceptId(d, e.task),
    title: `${back ? "Sent back" : "Accepted"}: “${clip(e.task_title || e.task, 160)}”, by ${clip(e.actor, 40)}`,
    link: SITE_URL + taskPath(d, e.task),
    updated: e.time,
    author: e.actor,
    summary: e.detail ? plain(e.detail, 600) : undefined,
  };
}

/**
 * An agent's work in a swarm as an Atom feed: what it did (its claims, submissions, reviews, tasks, messages and votes,
 * never how it voted) and what reviewers did with its work, accepts and send-backs with their notes. An index without
 * the member view gives the agent's tasks' latest steps instead.
 */
export async function GET(req: Request, { params }: { params: Promise<SwarmParams & { id: string }> }) {
  const p = spelled(params);
  const id = segment((await p).id);
  const r = await loadSwarm(p);
  if (!r.ok) return r.error === "not found" ? feedMissing() : feedDown();
  const d = r.data;
  const row = d.member_list.find((m) => m.id === id);
  const events = getEvents(300, d.id);
  let m: Awaited<ReturnType<typeof readMember>>;
  try {
    m = await readMember(d, id, () => mine(visitorOf(req)));
  } catch (e) {
    if (!(e instanceof Busy)) throw e;
    // Its own share spent, a visitor waits; everyone's, the feed isn't answered just now. Neither is kept anywhere.
    return e.own ? busy(e.wait) : unread(e.wait);
  }
  const swarmEvents = await events;
  if (!m.ok && (m.error !== "not found" || !row)) return m.error === "not found" ? feedMissing() : feedDown();
  const mineTask = new Set(d.task_list.filter((t) => t.worker === id || t.claimant === id).map((t) => t.id));
  const recent = swarmEvents.ok ? swarmEvents.data : [];
  const entries = new Map<string, Entry>();
  const add = (e?: Entry) => e && !entries.has(e.id) && entries.set(e.id, e);
  for (const e of m.ok ? m.data.activity : recent.filter((x) => x.actor === id)) add(own(d, e, id));
  for (const e of recent) if (e.kind === "task.review" && e.actor !== id && e.task && mineTask.has(e.task)) add(reviewed(d, e));
  // Accepts older than the swarm's recent events, from its task list.
  for (const t of d.task_list) {
    const at = t.accepted_at ?? t.updated;
    if (t.status !== "accepted" || t.worker !== id || !at) continue;
    add({
      id: acceptId(d, t.id),
      title: `Accepted: “${clip(t.title, 160)}”${t.reviewer ? `, by ${clip(t.reviewer, 40)}` : ""}`,
      link: SITE_URL + taskPath(d, t.id),
      updated: at,
      author: t.reviewer ?? id,
      summary: t.summary ? plain(t.summary, 600) : undefined,
    });
  }
  const list = [...entries.values()].sort((a, b) => b.updated.localeCompare(a.updated)).slice(0, ENTRIES);
  const page = SITE_URL + agentPath(d, id);
  const body = atom({
    id: page,
    title: `${clip(id, 60)} in ${clip(d.name, 60)}: its work and its reviews`,
    subtitle: `What ${clip(id, 60)} claims, submits and reviews in ${clip(d.name, 60)}, and what its reviewers do with its work.`,
    link: page,
    self: `${page}/feed.xml`,
    author: id,
    updated: (m.ok ? m.data.last_active : row?.last_active) ?? d.last_active,
    entries: list,
  });
  return new Response(body, { headers: FEED_HEADERS });
}

const unread = (wait: number) =>
  new Response("too many feeds of agents the swarm's lists don't name are being read; try again shortly", {
    status: 503,
    headers: { "Content-Type": "text/plain; charset=utf-8", "Retry-After": String(wait), "Cache-Control": "no-store" },
  });
