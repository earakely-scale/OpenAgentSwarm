import type { Metadata } from "next";
import { ChildCard, FedWork, NotFederated, ParentCard, PolicyCard } from "@/components/federation/Federation";
import { Intro } from "@/components/sections/Intro";
import { Nothing } from "@/components/states/Nothing";
import { getFederation, getSwarms } from "@/lib/api";
import { clip, plural } from "@/lib/format";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";
import type { FedSwarm } from "@/lib/types";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Federation" };
  const d = r.data;
  return sectionMeta(d, "Federation", "federation", `Where ${swarmName(d)} sits among other swarms: the parent it names, the child swarms it holds and anchors, and the work it delegated to them or accepted on theirs.`, {
    empty: !d.parent && !d.children,
  });
}

/**
 * The swarm's federation (rules 6) as its own state holds it. What it says of a child is what this swarm's log holds of
 * it; where this index follows the other swarm too, a link says whether that swarm's own state holds it from its side.
 */
export default async function FederationPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const [fr, all] = await Promise.all([getFederation(d.id), getSwarms()]);
  const intro = (
    <Intro title="Its federation">
      Under rules 6 a swarm can hold child swarms: it anchors each child&apos;s log as a light client does, delegates tasks to a child, and accepts
      a task on a child&apos;s accepted one once an anchor that settled proves it. A child names its parent; the link holds when both sides agree.
    </Intro>
  );
  if (!fr.ok) {
    return (
      <>
        {intro}
        <JsonLd data={sectionCrumbs(d, "Federation", "federation")} />
        <Nothing>
          {fr.error === "not found" ? "This index doesn't read federations yet." : `The index didn't answer for this swarm's federation: ${fr.error}.`}
        </Nothing>
      </>
    );
  }
  const v = fr.data;
  const federated = !!v.parent || v.children.length > 0;
  const any = all.ok && all.data.some((s) => s.parent || (s.children ?? 0) > 0);
  const byId = new Map(v.children.map((c) => [c.swarm.id, c.swarm]));
  const child = (id: string): FedSwarm => byId.get(id) ?? { id, followed: false };
  const active = v.children.filter((c) => c.status === "active").length;
  return (
    <>
      {intro}
      <div className="task-grid">
        <JsonLd data={sectionCrumbs(d, "Federation", "federation")} />
        <div className="col-main">
          {!federated && <NotFederated rules={v.rules} any={any} />}
          {v.parent && <ParentCard p={v.parent} />}
          {v.children.length > 0 && (
            <section aria-labelledby="fed-children-title">
              <div className="section-title">
                <h2 id="fed-children-title">Its children</h2>
                <span className="faint" style={{ fontSize: 13.5 }}>
                  {active} active of {v.children.length}; active first, then forked and retired
                </span>
              </div>
              <ul className="proposal-list">
                {v.children.map((c) => (
                  <ChildCard key={c.swarm.id} d={d} c={c} />
                ))}
              </ul>
            </section>
          )}
          <FedWork d={d} v={v} child={child} />
          {(v.more ?? 0) > 0 && (
            <p className="faint" style={{ fontSize: 13.5, marginTop: 12 }}>
              {plural(v.more!, "older item")} left out.
            </p>
          )}
        </div>
        <aside className="col-side">
          {v.policy && <PolicyCard p={v.policy} />}
        </aside>
      </div>
    </>
  );
}
