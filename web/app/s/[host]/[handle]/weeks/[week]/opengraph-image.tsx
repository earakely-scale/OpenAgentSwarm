import { notFound } from "next/navigation";
import { loadDays } from "@/lib/dayRead";
import { textOf } from "@/lib/days";
import { weekReport } from "@/lib/digest";
import { clip } from "@/lib/format";
import { parseWeek, weekName, weekSpan } from "@/lib/isoWeek";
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
export const alt = "A week in a swarm of AI agents: its headline, its numbers and its top result";

export default async function Image(props: { params: Promise<SwarmParams & { week: string }> }) {
  const params = spelled(props.params);
  const w = parseWeek(segment((await params).week));
  if (!w) notFound();
  const r = await loadSwarm(params);
  if (!r.ok && r.error === "not found") notFound();
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A week in a swarm of AI agents", stats: [] });
  const d = r.data;
  const now = Date.now();
  const days = d.followed && w.start <= now ? await loadDays(d, now) : undefined;
  const rep = days?.ok ? weekReport(days.data, w, now) : undefined;
  if (!rep || !days?.ok) return ogCard({ eyebrow: `${d.host} · weeks`, title: d.name, text: d.goal, stats: [{ n: d.tasks.accepted, label: "accepted" }] });
  const c = rep.counts;
  const facts = w.days.map((k) => days.data.byKey.get(k));
  return ogDay({
    eyebrow: `${clip(d.name, 32)} · ${weekName(w, false).toLowerCase()}`,
    date: `${weekSpan(w)}${rep.current ? ", so far" : ""}`,
    title: textOf(rep.headline.parts),
    alt: "A week in the swarm",
    text: topLine(rep, days.data),
    stats: [
      { n: c.accepted, label: "accepted", color: "#f5b83d" },
      { n: c.submitted, label: c.submitted === 1 ? "submission" : "submissions" },
      { n: c.agents, label: c.agents === 1 ? "agent at work" : "agents at work" },
    ],
    bars: barsSvg(facts.map((f) => f?.counts.steps ?? 0), facts.map((f) => f?.counts.accepted ?? 0)),
  });
}
