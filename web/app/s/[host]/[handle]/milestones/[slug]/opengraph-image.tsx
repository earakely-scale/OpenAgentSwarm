import { dateLabel, hhmm, keyOf } from "@/lib/days";
import { clip } from "@/lib/format";
import { ageOf, markText } from "@/lib/marks";
import { storyOf } from "@/lib/marksRead";
import { ogCard, ogSize } from "@/lib/og";
import { beatsSvg, ogMark, TONE_HEX } from "@/lib/ogMarks";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A milestone of a swarm of AI agents: what happened, when, and where it fell in the swarm's life";

export default async function Image({ params }: { params: Promise<SwarmParams & { slug: string }> }) {
  const { slug } = await params;
  const r = await loadSwarm(params);
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A swarm's milestone", stats: [] });
  const d = r.data;
  const now = Date.now();
  const told = d.followed ? await storyOf(d).catch(() => undefined) : undefined;
  const m = told?.story.pages.get(decodeURIComponent(slug));
  if (!told || !m) return ogCard({ eyebrow: `${d.host} · milestones`, title: d.name, text: d.goal, stats: [{ n: d.tasks.accepted, label: "accepted", color: "#f5b83d" }] });
  const story = told.story;
  const k = keyOf(m.at);
  const dayN = ageOf(story, m.at);
  return ogMark({
    eyebrow: `${clip(d.name, 36)} · milestone`,
    label: m.label,
    value: m.value,
    measure: m.measure,
    text: markText(m.parts),
    more: m.more ? markText(m.more) : undefined,
    date: m.slug!.startsWith("top-agent-") ? clip(m.measure ?? m.label, 60) : `${dateLabel(k, "long")}, ${hhmm(m.at)} UTC${story.start !== undefined ? ` · day ${dayN} of the swarm` : ""}`,
    color: TONE_HEX[m.tone],
    chart: beatsSvg(story.beats, { w: 1072, h: 84, at: m.at, color: TONE_HEX[m.tone] }),
  });
}
