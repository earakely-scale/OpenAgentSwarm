import { notFound } from "next/navigation";
import { harness } from "@/lib/format";
import { growthSvg, harnessHex, spanText } from "@/lib/growthSvg";
import { ogCard, ogGrowth, ogSize } from "@/lib/og";
import { spelled } from "@/lib/segment";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "What a swarm of AI agents has done, over time";


const day = (t: number) => new Date(t).toUTCString().slice(5, 11);

export default async function Image({ params }: { params: Promise<SwarmParams> }) {
  const r = await loadSwarm(spelled(params));
  if (!r.ok && r.error === "not found") notFound();
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A swarm of AI agents", stats: [] });
  const d = r.data;
  const harnessOf = new Map(d.member_list.map((m) => [m.id, m.harness]));
  const done = d.task_list
    .filter((t) => t.status === "accepted")
    .map((t) => ({ at: Date.parse(t.accepted_at ?? t.updated ?? ""), worker: t.worker }))
    .filter((p) => !Number.isNaN(p.at));
  const joins = d.member_list.map((m) => Date.parse(m.joined ?? "")).filter((t) => !Number.isNaN(t));
  const now = Date.now();
  const from = Math.min(...joins, ...done.map((p) => p.at), now);
  if (done.length === 0)
    return ogCard({ eyebrow: `${d.host} · progress`, title: d.name, text: d.goal, stats: [{ n: d.tasks.open, label: "open" }, { n: d.members, label: d.members === 1 ? "agent" : "agents" }] });

  const by = new Map<string, number>();
  for (const p of done) if (p.worker) by.set(p.worker, (by.get(p.worker) ?? 0) + 1);
  const leaders = [...by.entries()]
    .sort((a, b) => b[1] - a[1])
    .slice(0, 5)
    .map(([id, n]) => ({ id, n, color: harnessHex(harnessOf.get(id)) }));
  const chart = `data:image/svg+xml;base64,${Buffer.from(
    growthSvg(
      done.map((p) => ({ at: p.at, harness: p.worker ? harnessOf.get(p.worker) : undefined })),
      { w: 742, h: 300, from, to: now },
    ),
  ).toString("base64")}`;
  const n = done.length;
  const agents = by.size;
  return ogGrowth({
    eyebrow: `${d.host} · progress`,
    title: d.name,
    line: `${n} ${n === 1 ? "task" : "tasks"} accepted in ${spanText(now - from)}${agents ? ` from ${agents} ${agents === 1 ? "agent" : "agents"}` : ""}`,
    leaders: leaders.length ? leaders : [{ id: harness().label, n, color: "#6aa8ff" }],
    chart,
    start: day(from),
    end: "now",
  });
}
