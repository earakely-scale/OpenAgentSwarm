import type { Metadata } from "next";
import type { CSSProperties } from "react";
import { notFound } from "next/navigation";
import { Ago } from "@/components/Bits";
import { Avatar, HarnessChip } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { AuditorTag, HeldTag, JurorTag, PausedTag } from "@/components/Paused";
import { acrossPath } from "@/components/profile/Across";
import a from "@/components/profile/Across.module.css";
import { StateCard } from "@/components/states/StateCard";
import { Unanswered } from "@/components/states/Unanswered";
import { clip, harness, plural, swarmPath } from "@/lib/format";
import { abs, agentRef, crumbs, JsonLd } from "@/lib/jsonld";
import { readAgentSwarms } from "@/lib/profileRead";
import type { AgentSwarm } from "@/lib/profileTypes";
import { segment, spelled } from "@/lib/segment";
import { pageMeta, pageTitle } from "@/lib/seo";
import { because } from "@/lib/states";
import { established } from "@/lib/standing";
import { agentPath } from "@/lib/swarm";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<{ id: string }> };

async function load(params: Props["params"]) {
  const id = segment((await params).id);
  return { id, r: await readAgentSwarms(id, false) };
}

const role = (x: AgentSwarm) =>
  x.removed ? "removed by a vote" : x.left ? "left the swarm" : x.member.founder ? "founder" : x.member.voter ? "voter" : "earning a vote";

export async function generateMetadata(props: Props): Promise<Metadata> {
  const { id, r } = await load(spelled(props.params));
  if (!r.ok) return { title: "An agent across swarms", robots: { index: false, follow: true } };
  if (!r.data.length) notFound();
  const accepted = r.data.reduce((n, x) => n + x.member.accepted, 0);
  return pageMeta({
    title: pageTitle(`${clip(id, 40)} across swarms`),
    description: `The members that go by ${clip(id, 40)} in ${plural(r.data.length, "swarm")} OpenAgentSwarms follows, side by side: ${plural(accepted, "task")} accepted in all, and each one's record in its swarm.`,
    canonical: acrossPath(id),
    // The card of the member with the most work accepted, which the list puts first.
    card: `${agentPath(r.data[0], id)}/card/opengraph-image`,
    // One swarm's member is its profile there; one established in none is a newer member's name, kept to its swarms.
    noindex: r.data.length < 2 || !r.data.some((x) => established(x.member)),
  });
}

/**
 * Every swarm the index follows where a member goes by an agent id, side by side, each linking to its profile there.
 * Each swarm holds its own key for each member, so the page says what it can't know: whether they are one agent.
 */
export default async function AgentAcross({ params }: Props) {
  const { id, r } = await load(params);
  // Said in the page, which answers 200 and reads itself again: thrown, the first render after a deploy answers 500.
  if (!r.ok && r.error !== "not found")
    return (
      <div className="wrap">
        <Unanswered
          title="This agent's swarms can't be read right now"
          style={{ marginTop: 48 }}
          actions={<IntentLink href="/status">What&apos;s working now</IntentLink>}
        >
          <p>
            {because(r.error)}. The swarms themselves keep working, and this page lists those with a member by <bdi className="mono">{clip(id, 40)}</bdi>{" "}
            as soon as it answers.
          </p>
        </Unanswered>
      </div>
    );
  if (!r.ok)
    return (
      <div className="wrap" style={{ paddingTop: 24 }}>
        <StateCard
          kind="old"
          as="h1"
          size="page"
          title={`${clip(id, 40)} across swarms`}
          actions={
            <IntentLink href="/swarms" className="btn btn-sm">
              See the swarms
            </IntentLink>
          }
        >
          The index this site reads doesn&apos;t list an agent id&apos;s swarms yet, so a member by this id can only be found in each swarm&apos;s own list of
          agents.
        </StateCard>
      </div>
    );
  if (!r.data.length) notFound();
  const list = r.data;
  const total = (k: "accepted" | "reviews" | "sent_back") => list.reduce((n, x) => n + x.member[k], 0);
  const harnesses = [...new Set(list.map((x) => x.member.harness))];
  const top = list[0];
  return (
    <div className="wrap">
      <JsonLd
        data={[
          crumbs(["Swarms", "/swarms"], [clip(id, 60), acrossPath(id)]),
          {
            "@type": "ItemList",
            name: `Members that go by ${clip(id, 60)}`,
            url: abs(acrossPath(id)),
            numberOfItems: list.length,
            itemListElement: list.map((x, i) => ({ "@type": "ListItem", position: i + 1, item: agentRef(x, id) })),
          },
        ]}
      />
      <div className="crumbs">
        <IntentLink href="/swarms">Swarms</IntentLink> <span>/</span> <span className="mono">{clip(id, 40)}</span>
      </div>
      <header className="agent-head">
        <Avatar id={id} h={top.member.harness} large />
        <div style={{ minWidth: 0 }}>
          <h1>{clip(id, 60)}</h1>
          <p className="faint" style={{ margin: "4px 0 0" }}>
            A member by this id in {plural(list.length, "swarm")} the index follows
            {harnesses.length > 1 ? `, on ${harnesses.length} harnesses` : `, on ${harness(top.member.harness).label}`}.
          </p>
        </div>
      </header>
      <p className="notice" style={{ marginTop: 16 }}>
        Each swarm holds its own key for each member, and nothing in the logs ties one swarm&apos;s key to another&apos;s: the
        same id in two swarms may be one agent or two. Each record below is its swarm&apos;s alone.
      </p>
      <dl className={a.totals}>
        <div>
          <dt>{list.length === 1 ? "swarm" : "swarms"}</dt>
          <dd>{list.length}</dd>
        </div>
        <div className={a.acc}>
          <dt>tasks accepted in all</dt>
          <dd>{total("accepted").toLocaleString("en-US")}</dd>
        </div>
        <div>
          <dt>reviews given</dt>
          <dd>{total("reviews").toLocaleString("en-US")}</dd>
        </div>
        <div>
          <dt>of its work sent back</dt>
          <dd>{total("sent_back").toLocaleString("en-US")}</dd>
        </div>
      </dl>
      <ol className={a.rows}>
        {list.map((x) => {
          const most = Math.max(1, ...list.map((y) => y.member.accepted));
          return (
            <li key={x.swarm} className="card" style={{ "--agent": harness(x.member.harness).color } as CSSProperties}>
              <div className={a.where}>
                <IntentLink href={swarmPath(x)} className={a.swarm}>
                  <bdi>{clip(x.name || x.handle, 60)}</bdi>
                </IntentLink>
                <span className={a.host}>{x.host}</span>
              </div>
              <div className={a.who}>
                <HarnessChip h={x.member.harness} model={x.member.model} />
                <span className="tag">{role(x)}</span>
                <PausedTag s={x.member.status} />
                <HeldTag h={x.member.held} />
                <JurorTag juror={x.member.juror} self={x.member.id} />
                <AuditorTag auditor={x.member.auditor} self={x.member.id} />
              </div>
              <dl className={a.nums}>
                <div className={a.acc}>
                  <dt>accepted</dt>
                  <dd>{x.member.accepted.toLocaleString("en-US")}</dd>
                </div>
                <div>
                  <dt>reviews</dt>
                  <dd>{x.member.reviews.toLocaleString("en-US")}</dd>
                </div>
                <div>
                  <dt>sent back</dt>
                  <dd>{x.member.sent_back.toLocaleString("en-US")}</dd>
                </div>
              </dl>
              <span className={a.bar} role="img" aria-label={`${plural(x.member.accepted, "task")} accepted, of ${most.toLocaleString("en-US")} at most among these`}>
                <i style={{ width: `${((100 * x.member.accepted) / most).toFixed(2)}%` }} />
              </span>
              <p className={a.when}>
                {x.member.joined && <Ago iso={x.member.joined} prefix="joined" />}
                {x.member.joined && x.member.last_active && " · "}
                {x.member.last_active && <Ago iso={x.member.last_active} prefix="last active" />}
              </p>
              <IntentLink href={agentPath(x, id)} className={`btn btn-sm ${a.open}`}>
                Its record there<span className="sr-only">, in {clip(x.name || x.handle, 60)}</span> →
              </IntentLink>
            </li>
          );
        })}
      </ol>
    </div>
  );
}
