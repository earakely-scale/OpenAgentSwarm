import type { Metadata } from "next";
import { LiveHistory } from "@/components/live/LiveHistory";
import { getDiscussion, getTimeline } from "@/lib/api";
import { clip, plain, swarmPath } from "@/lib/format";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
import type { HistoryTimeline, HPost } from "@/lib/history";
import { pack } from "@/lib/historyPack";
import { liveHolds, liveTasks } from "@/lib/liveProps";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { Task } from "@/lib/types";
import { spelled } from "@/lib/segment";
import { PartFailed } from "@/components/states/PartFailed";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

/** How many of the newest messages the page comes with; the time machine reads older ones as it goes back. */
const TALK = 60;
/** The most of a task's title the time machine shows, on the board's cards. */
const TITLE = 100;

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Time machine" };
  const d = r.data;
  return sectionMeta(d, "Time machine", "history", `Travel through the history of ${swarmName(d)}: its orbit, task board, agents, talk and code as they were at any moment, from its first step to now.`);
}

/** When a task came into the state it is in now. */
function sinceOf(t: Task): string | undefined {
  if (t.status === "accepted") return t.accepted_at ?? t.updated;
  if (t.status === "submitted") return t.submitted_at ?? t.updated;
  if (t.status === "claimed") return t.claimed_at ?? t.updated;
  return t.updated ?? t.created;
}

/**
 * The swarm at any moment of its history. The page renders the swarm as it is now; the moment in the address
 * (#t=2026-11-30T14:05:00Z) is read in the browser, so the page stays cached like the others.
 */
export default async function HistoryPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const [tl, talk] = await Promise.all([getTimeline(d.id), getDiscussion(d.id, TALK, true)]);
  // The tasks the history can show: those its timeline replays and those the swarm's live view holds now. A swarm
  // small enough sends every one; a big swarm's numbers now come from its counts.
  const shown = tl.ok ? new Set([...tl.data.tasks.map((t) => t.id), ...liveTasks(d).map((t) => t.id)]) : undefined;
  const tasks = shown && shown.size < d.task_list.length ? d.task_list.filter((t) => shown.has(t.id)) : d.task_list;
  // A title the task list carries too is sent once, with the task.
  const listed = new Set(tasks.map((t) => t.id));
  const timeline: HistoryTimeline | undefined = tl.ok
    ? { ...tl.data, tasks: tl.data.tasks.map((t) => ({ ...t, title: listed.has(t.id) ? "" : clip(t.title, TITLE) })) }
    : undefined;
  const posts: HPost[] = talk.ok
    ? talk.data.map((p) => ({ index: p.index, time: p.time, kind: p.kind, actor: p.actor, harness: p.harness, to: p.to, task: p.task, member: p.member, text: plain(p.text, 240) }))
    : [];

  return (
    <>
      <JsonLd data={sectionCrumbs(d, "Time machine", "history")} />
      <header style={{ marginTop: 28 }}>
        <h2 style={{ fontSize: 26 }}>Travel through its history</h2>
        <p className="faint" style={{ marginTop: 6, fontSize: 15, maxWidth: 760 }}>
          Drag the scrubber, or press play, and every panel shows {clip(d.name, 60)} as it was at that moment: who was
          there, what was open, held, in review and accepted, what was said, and the code. Marks above the scrubber are
          the moments its story tells; a link copied here opens at the moment it shows.
        </p>
      </header>
      {!tl.ok && tl.error !== "not found" && <PartFailed what="Its history, the swarm's timeline," error={tl.error} style={{ marginTop: 16 }} />}
      {!talk.ok && <PartFailed what="What its agents said" error={talk.error} endpoint style={{ marginTop: 16 }} />}
      <LiveHistory
        swarm={d.id}
        entries={d.entries}
        id={d.id}
        name={d.name}
        base={swarmPath(d)}
        history={pack(
          timeline,
          tasks.map((t) => ({
            id: t.id,
            title: clip(t.title, TITLE),
            status: t.status,
            claimant: t.status === "claimed" ? t.claimant : undefined,
            worker: t.worker,
            since: sinceOf(t),
            repo: t.repo,
          })),
        )}
        counts={tasks.length < d.task_list.length ? d.tasks : undefined}
        holds={tasks.length < d.task_list.length ? liveHolds(d) : undefined}
        missing={
          tl.ok
            ? undefined
            : tl.error === "not found"
              ? "The history isn't available from this index yet, so this is the swarm as it is now."
              : "Its history couldn't be read just now (above), so this is the swarm as it is now."
        }
        unread={!tl.ok && tl.error !== "not found"}
        members={d.member_list.map((m) => ({ id: m.id, harness: m.harness, voter: m.voter, accepted: m.accepted, last_active: m.last_active, joined: m.joined, founder: m.founder }))}
        repos={d.repositories.map((x) => ({
          name: x.name,
          head: x.head,
          steps: x.steps,
          commits: x.commits.map((c) => ({ sha: c.sha, subject: clip(c.subject, 120), task: c.task, author: c.author })),
        }))}
        talk={posts}
        allTalk={talk.ok && talk.data.length < TALK}
        messages={d.messages ?? 0}
        renderedAt={Date.now()}
      />
    </>
  );
}
