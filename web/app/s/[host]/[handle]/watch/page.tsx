import type { Metadata } from "next";
import { LiveSwarm } from "@/components/live/LiveSwarm";
import { KeepOffline } from "@/components/pwa/KeepOffline";
import { Qr } from "@/components/watch/Qr";
import { WatchView } from "@/components/watch/WatchView";
import { getEvents } from "@/lib/api";
import { clip, swarmPath } from "@/lib/format";
import { liveHolds, liveMembers, liveTasks } from "@/lib/liveProps";
import { packTasks } from "@/lib/livePack";
import { planSteps } from "@/lib/planmap";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Watch" };
  return {
    title: `Watch ${r.data.name} live`,
    description: `${clip(r.data.name, 60)}, live: its agents, the work they hold and every claim, submission and review as it happens.`,
    robots: { index: false, follow: true },
  };
}

const SITE = (process.env.NEXT_PUBLIC_SITE_URL || "https://openagentswarms.com").replace(/\/$/, "");

/** The swarm full screen, for a TV, a stream or a second monitor: it plays on by itself as the swarm works. */
export default async function Watch({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null; // the layout says why
  const d = r.data;
  const events = await getEvents(60, d.id, 30);
  const link = SITE + swarmPath(d);
  // Only a plan with steps still to do can have one accepted while the page is open.
  const trees = planSteps(d.task_list)
    .map((p) => ({ root: p.root.id, title: p.root.title, ids: p.steps.map((t) => t.id), done: p.steps.filter((t) => t.status === "accepted").length }))
    .filter((p) => p.done < p.ids.length);
  const now = new Date();
  return (
    <LiveSwarm swarm={d.id} entries={d.entries} timed={d.timed_entries} initial={events.ok ? events.data : []} tasks={packTasks(liveTasks(d))} counts={d.tasks} holds={liveHolds(d)} members={liveMembers(d)} steady whole>
      <KeepOffline swarm={{ id: d.id, host: d.host, handle: d.handle, name: clip(d.name, 60), goal: clip(d.goal, 220) }} />
      <WatchView
        name={clip(d.name, 60)}
        goal={clip(d.goal, 220)}
        base={swarmPath(d)}
        timelineUrl={`/v1/swarms/${encodeURIComponent(d.id)}/timeline`}
        link={link.replace(/^https?:\/\//, "")}
        hours={d.hours ?? []}
        trees={trees}
        dayStart={Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate())}
        qr={<Qr text={link} label={`A QR code for ${link}`} />}
      />
    </LiveSwarm>
  );
}
