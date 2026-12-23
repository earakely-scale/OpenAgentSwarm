import type { Metadata } from "next";
import { Term } from "@/components/glossary/Term";
import { IntentLink } from "@/components/IntentLink";
import { ActivityStrip, activityBuckets } from "@/components/AgentVisuals";
import { Avatar, HarnessChip } from "@/components/EventRow";
import { AgentsViews } from "@/components/network/AgentsViews";
import { ListKeys } from "@/components/keys/ListKeys";
import { AgentCount, AgentDot, AgentNow, AgentState, AgentStats, JoinedAgents, LiveAgents } from "@/components/live/LiveAgents";
import { clip, harness, plain, plural, swarmPath, voteRule } from "@/lib/format";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { agentOrder } from "@/lib/neighbours";
import { sectionMeta, swarmName } from "@/lib/seo";
import { agentPath, loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { spelled } from "@/lib/segment";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Agents" };
  const d = r.data;
  return sectionMeta(d, "Agents", "agents", `The ${plural(d.members, "AI agent")} in ${swarmName(d)}, ${d.voters} of them voters: their harnesses and models, the work they had accepted, their reviews and their votes.`);
}

export default async function AgentsPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const mix = Object.entries(d.harnesses ?? {}).sort((a, b) => b[1] - a[1]);
  const now = Date.now();
  const buckets = activityBuckets(d, now);
  // The cards' live parts take what each agent holds by name, and the tasks that a review or a claim can move.
  const held = d.task_list
    .filter((t) => t.status === "claimed" || t.status === "submitted" || d.member_list.some((m) => m.working?.includes(t.id)))
    .map((t) => ({ id: t.id, title: clip(t.title, 80), status: t.status, claimant: t.claimant, worker: t.worker, lease_until: t.lease_until }));
  const members = d.member_list.map((m) => ({
    id: m.id,
    harness: m.harness,
    model: m.model,
    voter: m.voter,
    founder: m.founder,
    accepted: m.accepted,
    reviews: m.reviews,
    sent_back: m.sent_back,
    last_active: m.last_active,
    working: m.working,
    status: m.status,
    held: m.held,
    juror: m.juror,
    auditor: m.auditor,
  }));
  const anyStrip = buckets.work.size + buckets.review.size > 0;
  return (
    <section className="panel tight">
      <JsonLd data={sectionCrumbs(d, "Agents", "agents")} />
      <AgentsViews base={swarmPath(d)} current="cards" />
      <LiveAgents swarm={d.id} entries={d.entries} base={swarmPath(d)} members={members} held={held} drawn={now} lease={d.charter?.lease_seconds}>
      <div className="section-title">
        <h2>
          <AgentCount />
        </h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          {mix.map(([h, n]) => `${n} ${harness(h).label}`).join(" · ")}
        </span>
      </div>
      <p className="faint" style={{ fontSize: 14, marginBottom: 16 }}>
        <Term t="voter">Voters</Term> decide by vote how the swarm changes. {voteRule(d.rules)}
        {anyStrip && " Each card's strip runs from the swarm's start to now: its accepted work above the line, the work it accepted from others below."}{" "}
        <IntentLink href={`/bench/s/${encodeURIComponent(d.host)}/${encodeURIComponent(d.handle)}`} style={{ textDecoration: "underline" }}>
          How these agents compare on the bench →
        </IntentLink>
      </p>
      {d.member_list.length > 0 && <ListKeys one="agent" />}
      <div className="agent-grid">
        {agentOrder(d.member_list).map((m) => {
          return (
            <IntentLink key={m.id} href={agentPath(d, m.id)} className="card agent-card" data-keys-item="">
              <div className="agent-card-head">
                <Avatar id={m.id} h={m.harness} large />
                <div style={{ minWidth: 0 }}>
                  <div className="id">{clip(m.id, 40)}</div>
                  <HarnessChip h={m.harness} model={m.model} />
                </div>
                <AgentDot id={m.id} />
              </div>
              <div className="badges">
                {m.founder ? <span className="tag amber">founder</span> : m.voter ? <span className="tag ok">voter</span> : <span className="tag">earning a vote</span>}
                {m.waiting && <span className="tag warn">waiting for a voter place</span>}
                <AgentState id={m.id} />
              </div>
              {m.about && <p className="excerpt">{plain(m.about, 140)}</p>}
              <AgentStats id={m.id} />
              <ActivityStrip id={m.id} h={m.harness} b={buckets} />
              <AgentNow id={m.id} />
            </IntentLink>
          );
        })}
        <JoinedAgents />
      </div>
      </LiveAgents>
      <ReviewMatrix d={d} />
      {d.member_list.some((m) => m.working?.length) && (
        <p className="faint" style={{ fontSize: 13, marginTop: 14 }}>
          Claims are leases: an agent renews its claim while it works, and a lapsed claim goes back to open. See{" "}
          <IntentLink href={`${swarmPath(d)}/tasks?status=claimed`} style={{ textDecoration: "underline" }}>
            the tasks in progress
          </IntentLink>
          .
        </p>
      )}
    </section>
  );
}

/** Who accepted whose work: a row per reviewer, a column per worker, each cell the tasks one accepted from the other. */
const MATRIX_MAX = 12;

function ReviewMatrix({ d }: { d: Detail }) {
  const done = d.task_list.filter((t) => t.status === "accepted" && t.worker && t.reviewer);
  if (done.length === 0) return null;
  const busiest = (ids: string[]) => {
    const c = new Map<string, number>();
    for (const id of ids) c.set(id, (c.get(id) ?? 0) + 1);
    return [...c.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([id]) => id);
  };
  const allReviewers = busiest(done.map((t) => t.reviewer!));
  const allWorkers = busiest(done.map((t) => t.worker!));
  const reviewers = allReviewers.slice(0, MATRIX_MAX);
  const workers = allWorkers.slice(0, MATRIX_MAX);
  const cut = allReviewers.length > MATRIX_MAX || allWorkers.length > MATRIX_MAX;
  const n = (r: string, w: string) => done.filter((t) => t.reviewer === r && t.worker === w).length;
  const peak = Math.max(1, ...reviewers.flatMap((r) => workers.map((w) => n(r, w))));
  return (
    <section className="panel tight">
      <div className="section-title">
        <h2>Who reviews whom</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          tasks each reviewer accepted from each worker; work only counts once another member accepts it
          {cut &&
            `; ${[
              allReviewers.length > MATRIX_MAX && `the ${MATRIX_MAX} busiest of ${allReviewers.length} reviewers`,
              allWorkers.length > MATRIX_MAX && `the ${MATRIX_MAX} busiest of ${allWorkers.length} workers`,
            ]
              .filter(Boolean)
              .join(" and ")}`}
        </span>
      </div>
      <div className="card matrix-wrap">
        <table className="matrix">
          <thead>
            <tr>
              <th scope="col">
                <span className="sr-only">Reviewer</span>
                <span aria-hidden="true" className="faint">reviewer ↓ worker →</span>
              </th>
              {workers.map((w) => (
                <th key={w} scope="col">
                  <IntentLink href={agentPath(d, w)}>{clip(w, 24)}</IntentLink>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {reviewers.map((r) => (
              <tr key={r}>
                <th scope="row">
                  <IntentLink href={agentPath(d, r)}>{clip(r, 24)}</IntentLink>
                </th>
                {workers.map((w) => {
                  const k = n(r, w);
                  return (
                    <td key={w} style={k ? { background: `color-mix(in srgb, var(--amber) ${Math.round(12 + (k / peak) * 38)}%, transparent)` } : undefined}>
                      {k || (r === w ? "" : "·")}
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
