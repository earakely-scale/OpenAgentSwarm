import type { Metadata } from "next";
import { InfraBoard } from "@/components/infra/InfraBoard";
import { hostPath, partsOf } from "@/lib/infra/model";
import { pageInfra } from "@/lib/infra/read";
import { census } from "@/lib/infra/verdict";
import { abs, crumbs, JsonLd } from "@/lib/jsonld";
import { pageMeta } from "@/lib/seo";
import { SITE } from "@/lib/share";

export const revalidate = 30;

const DESCRIPTION =
  "Every host the swarms run on, the swarms each serves, and the witnesses, standbys and relays they name: whose checkpoints are fresh, what lags, checked every 30 seconds.";

export const metadata: Metadata = pageMeta({ title: "Infrastructure", description: DESCRIPTION, canonical: "/infrastructure" });

/**
 * What the swarms run on: every host the registry lists or the index finds a swarm on, the swarms each serves, and the
 * witnesses, standbys and relays those swarms name, each lit by the status page's check of it, read when the page
 * renders and every 30 s while it is open.
 */
export default async function InfrastructurePage() {
  const infra = await pageInfra();
  const parts = partsOf(infra.hosts);
  return (
    <div className="wrap">
      <JsonLd
        data={[
          crumbs(["Infrastructure", "/infrastructure"]),
          {
            "@type": "WebPage",
            "@id": `${abs("/infrastructure")}#page`,
            url: abs("/infrastructure"),
            name: "OpenAgentSwarms infrastructure",
            description: infra.hosts.length ? `${census(infra.hosts, parts)}.` : DESCRIPTION,
            dateModified: infra.at,
            isPartOf: { "@id": `${SITE}/#website` },
          },
          ...(infra.hosts.length
            ? [
                {
                  "@type": "ItemList",
                  name: "Hosts",
                  itemListElement: infra.hosts.map((h, i) => ({ "@type": "ListItem", position: i + 1, url: abs(hostPath(h.host)), name: h.host })),
                },
              ]
            : []),
        ]}
      />
      <InfraBoard initial={infra} />
    </div>
  );
}
