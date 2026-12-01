import { ogCard, ogSize } from "@/lib/og";
import { orbitSvg } from "@/lib/orbitSvg";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A swarm on OpenAgentSwarms";

export default async function Image({ params }: { params: Promise<SwarmParams> }) {
  const r = await loadSwarm(params);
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
      { n: d.tasks.claimed + d.tasks.submitted, label: "in progress", color: "#3ec7b6" },
      { n: d.tasks.open, label: "open" },
      { n: d.members, label: d.members === 1 ? "agent" : "agents" },
    ],
  });
}
