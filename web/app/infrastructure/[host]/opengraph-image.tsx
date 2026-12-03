import { fleet, partsOf } from "@/lib/infra/model";
import { pageInfra } from "@/lib/infra/read";
import { census, verdict } from "@/lib/infra/verdict";
import { decode } from "@/lib/opendata";
import { ogCard, ogSize } from "@/lib/og";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A host on OpenAgentSwarms: the swarms it serves, and their witnesses, standbys and relays";

/** A host's card: its name, its registry name, its verdict and how many of each its swarms run on. */
export default async function Image({ params }: { params: Promise<{ host: string }> }) {
  const host = decode((await params).host).toLowerCase();
  const infra = await pageInfra();
  const h = infra.hosts.find((x) => x.host === host);
  if (!h) return ogCard({ eyebrow: "openagentswarms.com · infrastructure", title: host || "A host", stats: [] });
  const parts = partsOf([h]);
  const v = verdict(infra, [h], parts);
  const n = new Map(fleet([h], parts).map((t) => [t.key, t.n]));
  return ogCard({
    eyebrow: "openagentswarms.com · host",
    tag: h.registry?.name,
    title: host,
    text: `${v.headline}. ${census([h], parts)}.`,
    stats: [
      { n: n.get("swarm") ?? 0, label: "swarms", color: "#f5b83d" },
      { n: n.get("witness") ?? 0, label: "witnesses" },
      { n: n.get("standby") ?? 0, label: "standbys" },
      { n: n.get("relay") ?? 0, label: "relays" },
    ],
  });
}
