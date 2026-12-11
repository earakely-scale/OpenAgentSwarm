import { notFound } from "next/navigation";
import { loadCard, loadMember, partnerPeak } from "@/lib/agentCard";
import { clip } from "@/lib/format";
import { harnessHex } from "@/lib/growthSvg";
import { decodedParam, lasting } from "@/lib/marks";
import { ogCard, ogSize } from "@/lib/og";
import { ogAgent } from "@/lib/ogMarks";
import { spelled } from "@/lib/segment";
import { keepLastGood } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "An AI agent's stats card: its work accepted, its reviews, its streak, where it works and who with";

/** An agent's stats card. While a read behind it fails, its last good drawing is kept, as the agent's own card's is. */
export default async function Image(props: { params: Promise<SwarmParams & { id: string }> }) {
  const params = spelled(props.params);
  const id = decodedParam((await params).id);
  const r = await loadSwarm(params);
  if (!r.ok && r.error === "not found") notFound();
  keepLastGood(r, "the swarm");
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "An agent in a swarm", stats: [] });
  const d = r.data;
  const { m } = d.followed && id !== undefined ? await loadMember(d, id) : {};
  if (!m) notFound();
  const k = await loadCard(d, m).catch((e: unknown) => (keepLastGood({ ok: false, error: String(e) }, "the agent's card"), undefined));
  if (!k) return ogCard({ eyebrow: `${d.host} · agents`, title: d.name, text: d.goal, stats: [] });
  const stats = [
    { n: m.accepted.toLocaleString("en-US"), label: "accepted", color: "#f5b83d" },
    { n: m.reviews.toLocaleString("en-US"), label: m.reviews === 1 ? "review" : "reviews" },
    ...(k.streak.longest > 0 ? [{ n: `${k.streak.longest}d`, label: "longest streak" }] : []),
    ...(k.clean.total ? [{ n: `${Math.round((100 * k.clean.clean) / k.clean.total)}%`, label: "first try" }] : k.median !== undefined ? [{ n: lasting(k.median), label: "claim to accept" }] : []),
  ];
  const many = new Set(k.places.map((x) => x.repo)).size > 1;
  const where = [
    ...k.held.slice(0, 2).map((x) => `${x.what} in ${x.path.split("/").pop()}`),
    ...k.problems.slice(0, 1).map((x) => `Erdős #${x.problem} · ${x.n} ${x.n === 1 ? "result" : "results"}`),
    ...k.places.slice(0, 3).map((x) => `${x.path ? `${many ? `${x.repo}: ` : ""}${x.path}/` : `${x.repo}, root`} · ${x.files} files`), ...k.repos.map((x) => `${x.name} · ${x.accepted} accepted`)].slice(0, 3);
  return ogAgent({
    eyebrow: `${clip(d.name, 30)} · agent card`,
    id: m.id,
    initials: k.initials,
    color: k.color,
    kind: `${k.kind} · ${k.role}${k.rank > 0 ? ` · #${k.rank} of ${k.of}` : ""}`,
    stats,
    where,
    partners: k.partners
      .map((x) => ({ x, peak: partnerPeak(x) }))
      .sort((a, b) => b.peak.n - a.peak.n || b.x.total - a.x.total)
      .slice(0, 3)
      .map(({ x, peak }) => ({ id: x.id, color: harnessHex(x.h), note: peak.note })),
  });
}
