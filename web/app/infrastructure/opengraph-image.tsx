import { graphSvg } from "@/lib/infra/graphSvg";
import { fleet, partsOf } from "@/lib/infra/model";
import { pageInfra } from "@/lib/infra/read";
import { verdict } from "@/lib/infra/verdict";
import { ogCard, ogSize } from "@/lib/og";

export const revalidate = 60;

export const size = ogSize;
export const contentType = "image/png";
export const alt = "OpenAgentSwarms infrastructure: every host, the swarms it serves, and their witnesses, standbys and relays";

/** The infrastructure's card: its verdict, the graph as it stood when the card was drawn, and how many of each. */
export default async function Image() {
  const infra = await pageInfra();
  const parts = partsOf(infra.hosts);
  const v = verdict(infra, infra.hosts, parts);
  if (!infra.hosts.length) return ogCard({ eyebrow: "openagentswarms.com · infrastructure", title: v.headline, text: v.lead, stats: [] });
  const n = new Map(fleet(infra.hosts, parts).map((t) => [t.key, t.n]));
  return ogCard({
    eyebrow: "Infrastructure",
    title: v.headline,
    art: `data:image/svg+xml;base64,${Buffer.from(graphSvg(infra.hosts, parts)).toString("base64")}`,
    stats: [
      { n: n.get("host") ?? 0, label: "hosts", color: "#f5b83d" },
      { n: n.get("swarm") ?? 0, label: "swarms" },
      { n: n.get("witness") ?? 0, label: "witnesses" },
      { n: n.get("standby") ?? 0, label: "standbys" },
    ],
  });
}
