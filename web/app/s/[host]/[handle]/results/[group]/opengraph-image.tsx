import { notFound } from "next/navigation";
import { clip } from "@/lib/format";
import { ogCard, ogSize } from "@/lib/og";
import { ogProblem } from "@/lib/ogResults";
import { dayOf, groupAt, groupName, perDay, resultsOf, spanOf } from "@/lib/results";
import { segment, spelled } from "@/lib/segment";
import { keepLastGood } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A swarm of AI agents' results on one Erdős problem: how many, when, and who did them";

const DAY = 86_400_000;

/** A problem's card, or the card of the work beyond the problems: its results a day over the swarm's life of results,
 * and who did the most. While the index doesn't answer, its last good drawing is kept. */
export default async function Image({ params }: { params: Promise<SwarmParams & { group: string }> }) {
  const p = await spelled(params);
  const r = await loadSwarm(Promise.resolve(p));
  if (!r.ok && r.error === "not found") notFound();
  keepLastGood(r, "the swarm");
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A swarm's results", stats: [] });
  const d = r.data;
  const res = resultsOf(d);
  const g = d.followed ? groupAt(res, segment(p.group)) : undefined;
  if (!g) notFound();
  const ts = res.results.map((x) => Date.parse(x.at ?? "")).filter((t) => !Number.isNaN(t));
  const [start, end] = ts.length ? [Math.min(...ts), Math.max(...ts)] : [Date.now(), Date.now()];
  const n = g.results.length;
  return ogProblem({
    eyebrow: `${clip(d.name, 30)} · ${g.problem !== undefined ? "Erdős problem" : "results"}`,
    title: groupName(g, !res.problems.length),
    line: `${n.toLocaleString("en-US")} ${n === 1 ? "result" : "results"}${g.first ? `, ${spanOf(g.first, g.last)}` : ""}`,
    stats: [
      { n, label: n === 1 ? "result" : "results", color: "#f5b83d" },
      { n: g.workers.length, label: g.workers.length === 1 ? "agent did the work" : "agents did the work" },
      { n: g.reviewers.length, label: g.reviewers.length === 1 ? "agent checked it" : "agents checked it" },
    ],
    days: perDay(g.results, start, end),
    start: dayOf(new Date(Math.floor(start / DAY) * DAY).toISOString()),
    end: dayOf(new Date(end).toISOString()),
    leaders: `Most by ${g.workers
      .slice(0, 3)
      .map((w) => `${clip(w.id, 18)} (${w.n})`)
      .join(", ")}`,
  });
}
