import type { Metadata } from "next";
import { Freshen } from "@/components/AutoRefresh";
import Link from "next/link";
import { notFound } from "next/navigation";
import { AgentLink, Ago } from "@/components/Bits";
import { Markdown } from "@/components/Markdown";
import { proposalKind, proposalSummary, proposalValue, Tally } from "@/components/ProposalBits";
import { Thread } from "@/components/Thread";
import { getProposal } from "@/lib/api";
import { clip, plural, swarmPath } from "@/lib/format";
import { loadSwarm, proposalStatus, textContext, type SwarmParams } from "@/lib/swarm";
import type { ProposalDetail } from "@/lib/types";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { proposal: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  const id = decodeURIComponent(p.proposal);
  const r = await loadSwarm(params);
  if (!r.ok) return { r };
  const row = r.data.proposals.find((x) => x.id === id);
  if (!row) return { r };
  const full = await getProposal(r.data.id, id);
  const prop: ProposalDetail = full.ok ? full.data : { ...row, voted: row.yes + row.no + row.abstain, thread: [] };
  return { r, prop, at: full.ok ? full.at : undefined };
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { r, prop } = await load(params);
  if (!r.ok || !prop) return { title: "Proposal" };
  return {
    title: `${proposalKind(prop.type)}: ${clip(proposalSummary(prop.value).startsWith("{") ? prop.id : proposalSummary(prop.value), 60)} · ${r.data.name}`,
    description: clip(`${proposalKind(prop.type)}: ${proposalSummary(prop.value)}`, 200),
    alternates: { canonical: `${swarmPath(r.data)}/governance/${encodeURIComponent(prop.id)}` },
  };
}

export default async function ProposalPage({ params }: Props) {
  const { r, prop, at } = await load(params);
  if (!r.ok) return null;
  if (!prop) notFound();
  const d = r.data;
  const ctx = { d, ...(await textContext(d)) };
  const s = proposalStatus(prop.status);
  const v = proposalValue(prop.value);
  return (
    <div>
      <Freshen at={at} />
      <div className="crumbs">
        <Link href={`${swarmPath(d)}/governance`}>Governance</Link> <span>/</span> <span className="mono">{prop.id}</span>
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
            {prop.thread.length === 0 ? <p className="faint card pad">Nothing yet.</p> : <Thread posts={prop.thread} ctx={ctx} />}
          </section>
        </div>
        <aside className="col-side">
          <section className="card pad">
            <h2 className="card-title">Tally</h2>
            <Tally p={prop} />
            {prop.votes && prop.votes.length > 0 && (
              <ul className="votes-list">
                {prop.votes.map((x) => (
                  <li key={x.member}>
                    <span className={`pill sm ${x.choice === "yes" ? "ok" : x.choice === "no" ? "bad" : ""}`}>
                      <span className="dot" />
                      {x.choice}
                    </span>
                    <AgentLink d={d} id={x.member} />
                    {x.reason && <p className="excerpt">{clip(x.reason, 300)}</p>}
                  </li>
                ))}
              </ul>
            )}
          </section>
        </aside>
      </div>
    </div>
  );
}
