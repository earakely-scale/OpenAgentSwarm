import { notFound } from "next/navigation";
import { dateLabel, keyOf } from "@/lib/days";
import { clip } from "@/lib/format";
import { ageOf, summaryLine } from "@/lib/marks";
import { storyOf } from "@/lib/marksRead";
import { ogCard, ogSize } from "@/lib/og";
import { beatsSvg, ogMilestones, TONE_HEX } from "@/lib/ogMarks";
import { spelled } from "@/lib/segment";
import { keepLastGood } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A swarm of AI agents' milestones: its firsts, its records and its life";

/** A swarm's milestones card. While the index or its timeline doesn't answer, its last good drawing is kept. */
export default async function Image({ params }: { params: Promise<SwarmParams> }) {
  const r = await loadSwarm(spelled(params));
  if (!r.ok && r.error === "not found") notFound();
  keepLastGood(r, "the swarm");
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A swarm's milestones", stats: [] });
  const d = r.data;
  const now = Date.now();
  const told = d.followed ? await storyOf(d).catch((e: unknown) => (keepLastGood({ ok: false, error: String(e) }, "the swarm's story"), undefined)) : undefined;
  if (told?.missed.includes("timeline")) keepLastGood({ ok: false, error: "no answer for its timeline" }, "the swarm's milestones");
  if (!told) return ogCard({ eyebrow: `${d.host} · milestones`, title: d.name, text: d.goal, stats: [{ n: d.tasks.accepted, label: "accepted", color: "#f5b83d" }] });
  const { story } = told;
  const pick = ["fastest-claim-to-accept", "most-in-a-day", "longest-streak", "busiest-hour", "longest-road", "hardest-won"];
  const recs = pick.map((s) => story.records.find((m) => m.slug === s)).filter((m) => !!m);
  const rows: { label: string; value: string; color: string; or?: string }[] = [
    { label: "accepted", value: story.accepted.toLocaleString("en-US"), color: TONE_HEX.accept },
    ...recs.slice(0, 3).map((m) => ({ label: m.measure ?? m.label, value: m.value ?? "", color: TONE_HEX.record })),
  ];
  if (rows.length < 4 && story.months[0]) rows.push({ label: `top agent, ${story.months[0].label}`, value: clip(story.months[0].leaders[0].id, 12), color: TONE_HEX.join, or: "an agent" });
  const pins = story.marks.filter((m) => !m.minor && m.tone !== "record").map((m) => ({ at: m.at, color: TONE_HEX[m.tone] }));
  return ogMilestones({
    eyebrow: `${clip(d.name, 30)} · milestones`,
    title: story.accepted ? `${clip(d.name, 30)}, so far` : `${clip(d.name, 30)}: its story starts`,
    line: summaryLine(d, story, now).replace(/^[^:]*: /, ""),
    rows,
    chart: beatsSvg(story.beats, { w: 1072, h: 110, pins }),
    start: story.start === undefined ? "" : dateLabel(keyOf(story.start), "medium"),
    end: `day ${ageOf(story, now)}, today`,
  });
}
