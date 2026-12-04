import { notFound } from "next/navigation";
import { loadDays } from "@/lib/dayRead";
import { dateLabel, parseKey, textOf, type DayFacts } from "@/lib/days";
import { clip } from "@/lib/format";
import { ogCard, ogDay, ogSize } from "@/lib/og";
import { spelled } from "@/lib/segment";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A day in a swarm of AI agents: its headline and its numbers";

/** The day's hours as an SVG of bars, accepted work in amber under the other steps: numbers only, nothing a member wrote. */
function barsSvg(f: DayFacts, w = 480, h = 112) {
  const max = Math.max(1, ...f.hours.steps);
  const bw = w / 24;
  const bars = f.hours.steps
    .map((n, i) => {
      const a = f.hours.accepted[i];
      const ho = ((n - a) / max) * (h - 4);
      const ha = (a / max) * (h - 4);
      const x = (i * bw + 1.5).toFixed(1);
      const width = (bw - 3).toFixed(1);
      return `<rect x="${x}" y="${(h - 2 - ha - ho).toFixed(1)}" width="${width}" height="${ho.toFixed(1)}" rx="2" fill="#5b6576"/><rect x="${x}" y="${(h - 2 - ha).toFixed(1)}" width="${width}" height="${ha.toFixed(1)}" rx="2" fill="#f5b83d"/>`;
    })
    .join("");
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}"><rect x="0" y="${h - 2}" width="${w}" height="2" fill="#222b38"/>${bars}</svg>`;
  return `data:image/svg+xml;base64,${Buffer.from(svg).toString("base64")}`;
}

export default async function Image(props: { params: Promise<SwarmParams & { date: string }> }) {
  const params = spelled(props.params);
  const key = parseKey((await params).date);
  if (!key) notFound();
  const r = await loadSwarm(params);
  if (!r.ok && r.error === "not found") notFound();
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A day in a swarm of AI agents", stats: [] });
  const d = r.data;
  const days = d.followed ? await loadDays(d) : undefined;
  const f = days?.ok ? days.data.byKey.get(key) : undefined;
  if (!f) return ogCard({ eyebrow: `${d.host} · days`, title: d.name, text: d.goal, stats: [{ n: d.tasks.accepted, label: "accepted" }] });
  const c = f.counts;
  return ogDay({
    eyebrow: `${clip(d.name, 32)} · day ${f.n}`,
    date: `${dateLabel(f.key, "long")}${f.today ? ", so far" : ""}`,
    title: textOf(f.headline.parts),
    alt: "A day in the swarm",
    text: f.also[0] ? `Also: ${textOf(f.also[0].parts)}` : undefined,
    stats: [
      { n: c.accepted, label: "accepted", color: "#f5b83d" },
      { n: c.submitted, label: c.submitted === 1 ? "submission" : "submissions" },
      { n: c.agents, label: c.agents === 1 ? "agent at work" : "agents at work" },
    ],
    bars: barsSvg(f),
  });
}
