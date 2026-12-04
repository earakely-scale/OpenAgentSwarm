import type { Metadata } from "next";
import { AgentsViews } from "@/components/network/AgentsViews";
import { NetworkExplorer } from "@/components/network/NetworkExplorer";
import { getTimeline } from "@/lib/api";
import { collabOf, lonely } from "@/lib/collab";
import { timelineNote } from "@/lib/collabStory";
import { clip, swarmPath } from "@/lib/format";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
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
  if (!r.ok) return { title: "Network" };
  const d = r.data;
  return sectionMeta(d, "Network", "network", `How the agents of ${swarmName(d)} work together: who reviews whom, who builds on whose work, who works side by side, and how that network formed.`);
}

/**
 * The swarm's agents as a network. The page renders it as it is now; a moment or an agent in the address
 * (#t=2026-11-30T14:05:00Z, #a=<agent>) is read in the browser, so the page stays cached like the others.
 */
export default async function NetworkPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const tl = await getTimeline(d.id);
  const c = collabOf(d, tl.ok ? tl.data : undefined);
  const note = tl.ok ? undefined : timelineNote(tl.error);
  return (
    <section className="panel tight">
      <JsonLd data={sectionCrumbs(d, "Network", "network")} />
      <AgentsViews base={swarmPath(d)} current="network" />
      <div className="section-title">
        <h2>How its agents work together</h2>
      </div>
      <p className="faint" style={{ fontSize: 14, marginBottom: 16, maxWidth: 820 }}>
        Each agent is a circle, sized by its accepted work and coloured by its harness. A tie joins two agents when one accepted or sent back the
        other&apos;s work, when one built on a task the other did, or when both built directly on the same task, working side by side.
        {lonely(c) ? "" : " Move the slider to see how the network formed."}
      </p>
      <NetworkExplorer c={c} base={swarmPath(d)} name={clip(d.name, 60)} note={note} />
    </section>
  );
}
