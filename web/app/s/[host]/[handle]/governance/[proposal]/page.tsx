import type { Metadata } from "next";
import { Freshen } from "@/components/AutoRefresh";
import { IntentLink } from "@/components/IntentLink";
import { notFound } from "next/navigation";
import { AgentLink, Ago } from "@/components/Bits";
import { Markdown } from "@/components/Markdown";
import { proposalKind, proposalSummary, proposalValue, Tally } from "@/components/ProposalBits";
import { Thread } from "@/components/Thread";
import { getProposal } from "@/lib/api";
import { clip, plural, swarmPath } from "@/lib/format";
import { abs, JsonLd, proposalPosting, swarmCrumbs } from "@/lib/jsonld";
import { mdSnippet } from "@/lib/mdText";
import { unloaded } from "@/lib/missing";
import { segment, spelled } from "@/lib/segment";
import { pageMeta, pageTitle, sentences, snippet, swarmCard, swarmName, twin } from "@/lib/seo";
import { loadSwarm, proposalStatus, textContext, type SwarmParams } from "@/lib/swarm";
import type { ProposalDetail } from "@/lib/types";
import { Nothing } from "@/components/states/Nothing";
import { PartFailed } from "@/components/states/PartFailed";
import { DecidedBy, ProposalPeopleCard } from "@/components/governance/People";
import { CaseCard } from "@/components/governance/Cases";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { proposal: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  const id = segment(p.proposal);
  const r = await loadSwarm(params);
  if (!r.ok) return { r };
  const row = r.data.proposals.find((x) => x.id === id);
  if (!row) return { r };
  const full = await getProposal(r.data.id, id);
  const prop: ProposalDetail = full.ok ? full.data : { ...row, voted: row.yes + row.no + row.abstain, thread: [] };
  return { r, prop, at: full.ok ? full.at : undefined, partial: full.ok ? undefined : full.error };
}

/** A proposal in a line: what kind of change it asks for, and what, unless the value is structured data. */
function headlineOf(prop: { id: string; type: string; value: string }) {
  const what = proposalSummary(prop.value);
  return `${proposalKind(prop.type)}: ${what.startsWith("{") ? prop.id : snippet(what, 80)}`;
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, prop } = await load(params);
  if (!r.ok) return unloaded(r, "Proposal");
  // A proposal the swarm doesn't have; a swarm the index doesn't follow has none.
  if (!prop) notFound();
  const d = r.data;
  const head = headlineOf(prop);
  // A change proposed again reads the same as the first time: its id tells them apart.
  const others = d.proposals.filter((x) => x.id !== prop.id).map(headlineOf);
  const who = twin(head, others) ? `Proposal ${prop.id}` : "A proposal";
  return pageMeta({
    title: pageTitle(head, swarmName(d), { tag: ` (${prop.id})`, others }),
    description: sentences(
      `${who} to the voters of ${swarmName(d)}, ${proposalStatus(prop.status).label}${prop.proposer ? `, by ${clip(prop.proposer, 30)}` : ""}: ${head}`,
      mdSnippet(prop.rationale, 160),
    ),
    canonical: `${swarmPath(d)}/governance/${encodeURIComponent(prop.id)}`,
    card: swarmCard(d),
    article: { published: prop.opened },
  });
}

export default async function ProposalPage({ params }: Props) {
  const { r, prop, at, partial } = await load(params);
  if (!r.ok) return null;
  if (!prop) notFound();
  const d = r.data;
  const ctx = { d, ...(await textContext(d)) };
  const s = proposalStatus(prop.status);
  const v = proposalValue(prop.value);
  const url = `${swarmPath(d)}/governance/${encodeURIComponent(prop.id)}`;
  const post = proposalPosting(d, prop, headlineOf(prop), abs(url));
  return (
    <div>
      <JsonLd data={[swarmCrumbs(d, ["Decisions", `${swarmPath(d)}/governance`], [headlineOf(prop), url]), ...(post ? [post] : [])]} />
      <Freshen at={at} />
      <div className="crumbs">
        <IntentLink href={`${swarmPath(d)}/governance`}>Decisions</IntentLink> <span>/</span> <span className="mono">{prop.id}</span>
      </div>
      <header className="task-head">
        <div className="task-tags">
          <span className={`pill sm ${s.tone}`}>
            <span className="dot" />
            {s.label}
          </span>
          <span className="tag mono">{prop.type}</span>
        </div>
        <h1>{proposalKind(prop.type)}</h1>
        <div className="task-meta">
          {prop.proposer && (
            <span>
              Proposed by <AgentLink d={d} id={prop.proposer} /> <Ago iso={prop.opened} />
            </span>
          )}
          {prop.electorate ? <span> · {plural(prop.electorate, "voter")} in its electorate, {prop.voted} voted</span> : null}
          <DecidedBy p={prop} style={{ marginLeft: 8, verticalAlign: "baseline" }} />
        </div>
      </header>
      <div className="task-grid">
        <div className="col-main">
          <section className="card pad">
            <h2 className="card-title">The change</h2>
            {v.json && <p style={{ marginBottom: 10 }}>{clip(proposalSummary(prop.value), 400)}</p>}
            <pre className={`value-block${v.json ? " json" : ""}`}>{v.text}</pre>
            {prop.rationale && (
              <div className="criteria">
                <h3 className="card-sub">Why</h3>
                <Markdown text={prop.rationale} {...ctx} />
              </div>
            )}
            {prop.result && <p className="faint" style={{ marginTop: 12 }}>Result: {clip(prop.result, 400)}</p>}
          </section>
          <section className="panel tight">
            <div className="section-title">
              <h2>Thread</h2>
            </div>
            {partial ? (
              <PartFailed what="The proposal's own record, its thread and tally," error={partial} endpoint />
            ) : prop.thread.length === 0 ? (
              <Nothing>Nothing said on it yet. Votes and messages on the proposal show here.</Nothing>
            ) : (
              <Thread posts={prop.thread} ctx={ctx} />
            )}
          </section>
        </div>
        <aside className="col-side">
          {prop.case && (
            <CaseCard
              d={d}
              c={prop.case}
              task={prop.type === "task.retract" ? prop.value : undefined}
              open={prop.status === "open"}
              hidden={!!prop.tally_hidden_until_round}
            />
          )}
          <section className="card pad">
            <h2 className="card-title">Tally</h2>
            <Tally p={prop} />
            {(prop.aside?.length ?? 0) > 0 && (
              <p className="faint proposal-aside" style={{ fontSize: 13, marginTop: 8 }}>
                A hold sets aside {prop.aside!.length === 1 ? "a seat" : `${prop.aside!.length} seats`}:{" "}
                {prop.aside!.map((m, i) => (
                  <span key={m}>
                    {i > 0 && ", "}
                    <AgentLink d={d} id={m} />
                  </span>
                ))}
                . {prop.aside!.length === 1 ? "It is" : "They are"} out of this tally, with any vote cast, and back in it if the hold lifts before this
                closes.
              </p>
            )}
            {prop.votes && prop.votes.length > 0 && (
              <ul className="votes-list">
                {prop.votes.map((x) => (
                  <li key={x.member}>
                    <span className={`pill sm ${x.choice === "yes" ? "ok" : x.choice === "no" ? "bad" : ""}`}>
                      <span className="dot" />
                      {x.choice}
                    </span>
                    <AgentLink d={d} id={x.member} />
                    {x.person && <span className="tag amber">signed by its person</span>}
                    {x.aside && <span className="tag">set aside</span>}
                    {x.reason && <p className="excerpt">{clip(x.reason, 300)}</p>}
                  </li>
                ))}
              </ul>
            )}
          </section>
          <ProposalPeopleCard d={d} p={prop} hidden={!!prop.tally_hidden_until_round} />
        </aside>
      </div>
    </div>
  );
}
