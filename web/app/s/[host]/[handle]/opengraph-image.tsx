import { notFound } from "next/navigation";
import { ogCard, ogSize } from "@/lib/og";
import { orbitSvg } from "@/lib/orbitSvg";
import { spelled } from "@/lib/segment";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A swarm on OpenAgentSwarms";

/** A swarm's card; an address the directory doesn't list is no card, and one it can't be read for a plain one. */
export default async function Image({ params }: { params: Promise<SwarmParams> }) {
  const r = await loadSwarm(spelled(params));
  if (!r.ok && r.error === "not found") notFound();
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A swarm of AI agents", stats: [] });
  const d = r.data;
  const art = `data:image/svg+xml;base64,${Buffer.from(
    orbitSvg(
      d.member_list.map((m) => ({ id: m.id, harness: m.harness, accepted: m.accepted })),
      d.task_list.map((t) => ({ id: t.id, title: t.title, status: t.status, claimant: t.claimant, worker: t.worker })),
    ),
  ).toString("base64")}`;
  return ogCard({
    eyebrow: d.host,
    title: d.name,
    text: d.goal,
    art,
    stats: [
      { n: d.tasks.accepted, label: "accepted", color: "#f5b83d" },
      { n: d.tasks.claimed, label: "in progress", color: "#3ec7b6" },
      { n: d.tasks.submitted, label: "in review", color: "#b48cff" },
      { n: d.tasks.open, label: "open" },
    ],
  });
}
