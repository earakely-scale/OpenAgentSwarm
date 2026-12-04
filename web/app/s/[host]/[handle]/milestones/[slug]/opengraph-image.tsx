import { notFound } from "next/navigation";
import { dateLabel, hhmm, keyOf } from "@/lib/days";
import { clip } from "@/lib/format";
import { ageOf, decodedParam, spanOf } from "@/lib/marks";
import { storyOf } from "@/lib/marksRead";
import { ogCard, ogSize } from "@/lib/og";
import { beatsSvg, ogMark, TONE_HEX } from "@/lib/ogMarks";
import { spelled } from "@/lib/segment";
import { keepLastGood } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A milestone of a swarm of AI agents: what happened, when, and where it fell in the swarm's life";

/**
 * A milestone's card. While the index doesn't answer, or a read behind the story fails and the milestone isn't in what
 * it tells, the card's last good drawing is kept, as the page keeps its last good render; the swarm's plain card is for
 * a name that is no milestone of its (and for a build or the dev server).
 */
export default async function Image(props: { params: Promise<SwarmParams & { slug: string }> }) {
  const params = spelled(props.params);
  const slug = decodedParam((await params).slug);
  const r = await loadSwarm(params);
  if (!r.ok && r.error === "not found") notFound();
  keepLastGood(r, "the swarm");
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A swarm's milestone", stats: [] });
  const d = r.data;
  const told = d.followed ? await storyOf(d).catch((e: unknown) => (keepLastGood({ ok: false, error: String(e) }, "the swarm's story"), undefined)) : undefined;
  const m = slug === undefined ? undefined : told?.story.pages.get(slug);
  if (!m && told?.missed.length) keepLastGood({ ok: false, error: `no answer for its ${told.missed.join(" and ")}` }, "a milestone");
  if (!told || !m) return ogCard({ eyebrow: `${d.host} · milestones`, title: d.name, text: d.goal, stats: [{ n: d.tasks.accepted, label: "accepted", color: "#f5b83d" }] });
  const story = told.story;
  const k = keyOf(m.at);
  const ofSwarm = story.start !== undefined ? ` · day ${ageOf(story, m.at)} of the swarm` : "";
  const month = m.span === "month" ? story.months.find((x) => x.mark === m) : undefined;
  return ogMark({
    eyebrow: `${clip(d.name, 36)} · milestone`,
    label: m.label,
    value: m.value,
    measure: m.measure,
    parts: m.parts,
    more: m.more,
    date: month
      ? `${month.label}${month.soFar ? ", so far" : ""} · ${month.total.toLocaleString("en-US")} accepted in all`
      : m.span === "day"
        ? `${dateLabel(k, "long")}${ofSwarm}`
        : `${dateLabel(k, "long")}, ${hhmm(m.at)} UTC${ofSwarm}`,
    color: TONE_HEX[m.tone],
    chart: beatsSvg(story.beats, { w: 1072, h: 84, color: TONE_HEX[m.tone], ...(m.span ? { span: spanOf(m) } : { at: m.at }) }),
  });
}
