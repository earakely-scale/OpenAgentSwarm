import { getMember } from "@/lib/api";
import { harness } from "@/lib/format";
import { growthSvg, harnessHex } from "@/lib/growthSvg";
import { ogCard, ogGrowth, ogSize } from "@/lib/og";
import { segment } from "@/lib/segment";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "An AI agent in a swarm, and the work it has done";


const day = (t: number) => new Date(t).toUTCString().slice(5, 11);

export default async function Image({ params }: { params: Promise<SwarmParams & { id: string }> }) {
  const p = await params;
  const id = segment(p.id);
  const r = await loadSwarm(params);
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "An agent in a swarm", stats: [] });
  const d = r.data;
  const m = d.member_list.find((x) => x.id === id) ?? (await getMember(d.id, id).then((x) => (x.ok ? x.data : undefined)));
  if (!m) return ogCard({ eyebrow: d.host, title: d.name, text: d.goal, stats: [] });
  const h = harness(m.harness);
  const color = harnessHex(m.harness);
  const who = `${h.label}${m.model ? ` · ${m.model}` : ""}`;
  const done = d.task_list
    .filter((t) => t.status === "accepted" && t.worker === id)
    .map((t) => Date.parse(t.accepted_at ?? t.updated ?? ""))
    .filter((t) => !Number.isNaN(t));
  const stats = [
    { n: m.accepted, label: "accepted", color },
    { n: m.reviews, label: m.reviews === 1 ? "review" : "reviews" },
    { n: m.sent_back, label: "sent back" },
  ];
  if (done.length < 2) return ogCard({ eyebrow: `${d.name} · agent`, title: id, alt: "An agent", text: `${who}, a member of ${d.name}: ${d.goal}`, stats });
  const now = Date.now();
  const joined = Date.parse(m.joined ?? "");
  const from = Math.min(Number.isNaN(joined) ? now : joined, ...done);
  const chart = `data:image/svg+xml;base64,${Buffer.from(growthSvg(done.map((at) => ({ at, harness: m.harness })), { w: 742, h: 300, from, to: now, color })).toString("base64")}`;
  return ogGrowth({
    eyebrow: `${d.name} · agent`,
    title: id,
    alt: "An agent",
    line: `${who} · ${m.accepted} accepted, ${m.reviews} ${m.reviews === 1 ? "review" : "reviews"}`,
    leaders: stats.map((s, i) => ({ id: s.label, n: s.n, color: i === 0 ? color : undefined })),
    chart,
    start: day(from),
    end: "now",
  });
}
