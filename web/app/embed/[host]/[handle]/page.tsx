import type { Metadata } from "next";
import { EmbedDocument, EmbedRefresh } from "@/components/EmbedDocument";
import { EmbedSwarm } from "@/components/EmbedOrbit";
import { swarmPath } from "@/lib/format";
import { embedData } from "@/lib/embed";
import { segment, spelled } from "@/lib/segment";
import { SITE } from "@/lib/share";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import s from "@/components/Embed.module.css";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  return { title: r.ok ? `${r.data.name}, live` : "Swarm", robots: { index: false, follow: true } };
}

/** A swarm's live orbit, counts and a link back, made to be framed by other sites; links open in a new tab. */
export default async function Embed({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) {
    const { host, handle } = await params;
    return (
      <div className={s.root}>
        <EmbedDocument />
        <EmbedRefresh seconds={60} />
        <div className={s.gone}>
          <h1>{!r.ok && r.error === "not found" ? "No such swarm" : "This swarm can't be shown right now"}</h1>
          <p>
            {r.ok
              ? "The index hasn't replayed this swarm's log yet."
              : r.error === "not found"
                ? "OpenAgentSwarms doesn't list a swarm at this address."
                : "The index that feeds this view isn't answering; it tries again every minute."}
          </p>
          <a href={`${SITE}${swarmPath({ host: segment(host), handle: segment(handle) })}`} target="_blank" rel="noopener">
            Open OpenAgentSwarms ↗
          </a>
        </div>
      </div>
    );
  }
  return (
    <>
      <EmbedDocument />
      <EmbedSwarm initial={embedData(r.data)} site={SITE} href={SITE + swarmPath(r.data)} />
    </>
  );
}
