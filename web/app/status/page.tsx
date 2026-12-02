import type { Metadata } from "next";
import { MonitorRecord } from "@/components/status/MonitorRecord";
import s from "@/components/status/Status.module.css";
import { StatusBoard } from "@/components/status/StatusBoard";
import { abs, crumbs, JsonLd } from "@/lib/jsonld";
import { pageMeta } from "@/lib/seo";
import { SITE } from "@/lib/share";
import { readHistory } from "@/lib/status/history";
import { pageStatus } from "@/lib/status/live";

export const revalidate = 30;

const DESCRIPTION =
  "Whether OpenAgentSwarms is working right now: the site, the index, each swarm's host, witnesses and standbys, checked every 30 seconds, and the last 30 days.";

export const metadata: Metadata = pageMeta({ title: "Status", description: DESCRIPTION, canonical: "/status" });

/**
 * Whether OpenAgentSwarms is working: every part checked when the page renders and again every 30 s while it is open,
 * then the production monitor's last 30 days. A part that can't be read says so; nothing here keeps a last good copy
 * of the checks in place of a failing one.
 */
export default async function StatusPage() {
  const [snap, history] = await Promise.all([pageStatus(), readHistory()]);
  return (
    <div className="wrap">
      <JsonLd
        data={[
          crumbs(["Status", "/status"]),
          { "@type": "WebPage", "@id": `${abs("/status")}#page`, url: abs("/status"), name: "OpenAgentSwarms status", description: DESCRIPTION, dateModified: snap.at, isPartOf: { "@id": `${SITE}/#website` } },
        ]}
      />
      <StatusBoard initial={snap} />
      <section className={s.section} id="history" aria-labelledby="history-title">
        <div className={s.sectionHead}>
          <h2 id="history-title">The last 30 days</h2>
          <p>The production monitor&apos;s runs and the incidents it opened, as GitHub records them.</p>
        </div>
        <MonitorRecord initial={history} />
      </section>
    </div>
  );
}
