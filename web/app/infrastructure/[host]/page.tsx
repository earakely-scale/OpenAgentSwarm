import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { HostBoard } from "@/components/infra/HostBoard";
import { hostPath, partsOf } from "@/lib/infra/model";
import { known, lookupHost, pageInfra } from "@/lib/infra/read";
import { census } from "@/lib/infra/verdict";
import { abs, crumbs, JsonLd } from "@/lib/jsonld";
import { decode } from "@/lib/opendata";
import { pageMeta, pageTitle, snippet } from "@/lib/seo";
import { SITE } from "@/lib/share";
import { spelled } from "@/lib/segment";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<{ host: string }> };

const hostOf = async (params: Props["params"]) => decode((await params).host).toLowerCase();

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const host = await hostOf(params);
  const l = await lookupHost(host);
  if (l.readable && !known(l)) notFound();
  const name = l.readable ? snippet(l.entry?.name, 60) : "";
  return pageMeta({
    title: pageTitle(host, "Infrastructure"),
    description: `${host}${name ? `, ${name},` : ""} and what its swarms run on: its catalog, checkpoints, witnesses, standbys and relays, and what lags, checked every 30 seconds.`,
    canonical: hostPath(host),
  });
}

/** One host the swarms run on, in detail. A host neither the index's list of hosts nor of swarms names answers 404;
 * while the index can't be read, the page says so. */
export default async function HostPage({ params }: Props) {
  const host = await hostOf(params);
  const l = await lookupHost(host);
  if (l.readable && !known(l)) notFound();
  const infra = await pageInfra();
  const h = infra.hosts.find((x) => x.host === host);
  const path = hostPath(host);
  return (
    <div className="wrap">
      <JsonLd
        data={[
          crumbs(["Infrastructure", "/infrastructure"], [host, path]),
          {
            "@type": "WebPage",
            "@id": `${abs(path)}#page`,
            url: abs(path),
            name: `${host} infrastructure`,
            dateModified: infra.at,
            isPartOf: { "@id": `${SITE}/#website` },
            ...(h && {
              description: `${census([h], partsOf([h]), true)}.`,
              about: {
                "@type": "Service",
                name: h.registry?.name ? snippet(h.registry.name, 80) : host,
                serviceType: "Agent swarm host",
                ...(h.url?.startsWith("https://") ? { sameAs: h.url } : {}),
              },
            }),
          },
        ]}
      />
      <HostBoard initial={infra} host={host} />
    </div>
  );
}
