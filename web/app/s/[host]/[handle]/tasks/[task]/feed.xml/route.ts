import { atom, entryId, feedDown, feedMissing, FEED_HEADERS, SITE_URL, type Entry } from "@/lib/atom";
import { getTask } from "@/lib/api";
import { clip, namesText, plain } from "@/lib/format";
import { segment, spelled } from "@/lib/segment";
import { loadSwarm, taskPath, type SwarmParams } from "@/lib/swarm";
import type { Post, Task } from "@/lib/types";

export const revalidate = 300;

/** How many of the thread's latest entries the feed holds. */
const ENTRIES = 60;

/** What a post of a task's thread did, as an entry's title. */
function said(p: Post): string {
  const who = clip(p.actor, 40);
  switch (p.kind) {
    case "task.create":
      return `${who} created the task`;
    case "task.claim":
      return `${who} claimed it`;
    case "task.release":
      return `${who} let its claim go`;
    case "task.submit":
      return `${who} submitted work`;
    case "task.review":
      return p.decision === "accept" ? `${who} accepted the submission` : `${who} sent the submission back`;
    case "task.reopen":
      return `${who} reopened it`;
    case "msg.post":
      return p.to?.length ? `${who} wrote to ${namesText(p.to.slice(0, 3), p.to.length)}` : `${who} posted a message`;
    default:
      return `${who} wrote on it`;
  }
}

/** The steps an older index's swarm view keeps of a task, which has no thread view. */
function rowPosts(t: Task): Post[] {
  const out: Post[] = [];
  const add = (time: string | undefined, kind: string, actor: string | undefined, decision?: string) => time && actor && out.push({ index: out.length, time, kind, actor, decision });
  add(t.created, "task.create", t.creator);
  add(t.claimed_at, "task.claim", t.claimant);
  add(t.submitted_at, "task.submit", t.worker);
  add(t.accepted_at ?? (t.status === "accepted" ? t.updated : undefined), "task.review", t.reviewer, "accept");
  return out;
}

/** Whether the task page gives a post an anchor: those with something written, which it shows as a card. */
const anchored = (p: Post) => !!(p.kind === "task.submit" ? p.summary : p.text) || !!p.hidden;

/**
 * A task's thread as an Atom feed, newest first: its claims, submissions with their summaries, reviews with their
 * notes and messages, but not the renewals of a claim, which are no news. An index without the task view gives the
 * steps the swarm's view keeps.
 */
export async function GET(_req: Request, { params }: { params: Promise<SwarmParams & { task: string }> }) {
  const p = spelled(params);
  const id = segment((await p).task);
  const r = await loadSwarm(p);
  if (!r.ok) return r.error === "not found" ? feedMissing() : feedDown();
  const d = r.data;
  const row = d.task_list.find((t) => t.id === id);
  if (!row) return feedMissing();
  const full = await getTask(d.id, id);
  if (!full.ok && full.error !== "not found") return feedDown();
  const page = SITE_URL + taskPath(d, id);
  const posts = full.ok ? full.data.thread : rowPosts(row);
  const entries = posts
    .filter((p) => p.time && p.kind !== "task.renew")
    .slice(-ENTRIES)
    .map(
      (p): Entry => ({
        id: full.ok ? entryId(d.id, p.index) : entryId(d.id, id, p.kind, p.time!),
        title: said(p),
        link: full.ok && anchored(p) ? `${page}#post-${p.index}` : page,
        updated: p.time!,
        author: p.actor,
        summary: plain(p.kind === "task.submit" ? p.summary : p.text, 600) || undefined,
      }),
    );
  const body = atom({
    id: page,
    title: `“${clip(row.title, 120)}” in ${clip(d.name, 60)}`,
    subtitle: `Every claim, submission, review and message on ${id}, as its thread in ${clip(d.name, 60)} has them.`,
    link: page,
    self: `${page}/feed.xml`,
    author: row.creator ?? d.charter?.founder ?? d.name,
    updated: row.updated,
    entries,
  });
  return new Response(body, { headers: FEED_HEADERS });
}
