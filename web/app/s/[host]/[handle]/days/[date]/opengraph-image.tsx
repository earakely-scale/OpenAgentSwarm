import { notFound } from "next/navigation";
import { loadDays } from "@/lib/dayRead";
import { dateLabel, parseKey, textOf } from "@/lib/days";
import { dayReport } from "@/lib/digest";
import { clip } from "@/lib/format";
import { ogCard, ogDay, ogSize } from "@/lib/og";
import { barsSvg, topLine } from "@/lib/ogDigest";
import { segment, spelled } from "@/lib/segment";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A day in a swarm of AI agents: its headline, its numbers and its top result";

export default async function Image(props: { params: Promise<SwarmParams & { date: string }> }) {
  const params = spelled(props.params);
  const key = parseKey(segment((await params).date));
  if (!key) notFound();
  const r = await loadSwarm(params);
  if (!r.ok && r.error === "not found") notFound();
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A day in a swarm of AI agents", stats: [] });
  const d = r.data;
  const now = Date.now();
  const days = d.followed ? await loadDays(d, now) : undefined;
  const f = days?.ok ? days.data.byKey.get(key) : undefined;
  if (!f || !days?.ok) return ogCard({ eyebrow: `${d.host} · days`, title: d.name, text: d.goal, stats: [{ n: d.tasks.accepted, label: "accepted" }] });
  const c = f.counts;
  return ogDay({
    eyebrow: `${clip(d.name, 32)} · day ${f.n}`,
    date: `${dateLabel(f.key, "long")}${f.today ? ", so far" : ""}`,
    title: textOf(f.headline.parts),
    alt: "A day in the swarm",
    text: topLine(dayReport(days.data, f, now), days.data),
    stats: [
      { n: c.accepted, label: "accepted", color: "#f5b83d" },
      { n: c.submitted, label: c.submitted === 1 ? "submission" : "submissions" },
      { n: c.agents, label: c.agents === 1 ? "agent at work" : "agents at work" },
    ],
    bars: barsSvg(f.hours.steps, f.hours.accepted),
  });
}
