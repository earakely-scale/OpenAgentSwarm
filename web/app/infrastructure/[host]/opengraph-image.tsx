import { notFound } from "next/navigation";
import { fleet, partsOf } from "@/lib/infra/model";
import { known, lookupHost, pageInfra } from "@/lib/infra/read";
import { census, verdict } from "@/lib/infra/verdict";
import { decode } from "@/lib/opendata";
import { spelled } from "@/lib/segment";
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
  const host = decode((await spelled(params)).host).toLowerCase();
  const l = await lookupHost(host);
  if (l.readable && !known(l)) notFound();
  const infra = await pageInfra();
  const h = infra.hosts.find((x) => x.host === host);
  if (!h) return ogCard({ eyebrow: "openagentswarms.com · infrastructure", title: host || "A host", stats: [] });
  const parts = partsOf([h]);
  const v = verdict(infra, [h], parts, true);
  const t = new Map(fleet([h], parts).map((x) => [x.key, x]));
  const stat = (k: string) => ({ n: t.get(k)?.n ?? 0, label: (t.get(k)?.label ?? k).toLowerCase() });
  return ogCard({
    eyebrow: "openagentswarms.com · host",
    tag: h.registry?.name,
    title: host,
    text: h.swarms.length ? `${v.headline}. ${census([h], parts, true)}.` : `${v.headline}.`,
    stats: [{ ...stat("swarm"), color: "#f5b83d" }, stat("witness"), stat("standby"), stat("relay")],
  });
}
