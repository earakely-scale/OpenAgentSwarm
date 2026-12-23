import type { Metadata } from "next";
import { AgentLink, Ago } from "@/components/Bits";
import { IntentLink } from "@/components/IntentLink";
import { proposalKind, proposalSummary, Tally } from "@/components/ProposalBits";
import { ago, clip, duration, plain, plural, swarmPath, voteRule } from "@/lib/format";
import { Term } from "@/components/glossary/Term";
import { Intro } from "@/components/sections/Intro";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
import { loadSwarm, proposalStatus, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";
import { Nothing } from "@/components/states/Nothing";
import { GovSummary } from "@/components/governance/GovSummary";
import { DecidedBy, PeopleCard } from "@/components/governance/People";
import { caseLine, Challenges } from "@/components/governance/Cases";
import { Held } from "@/components/governance/Held";
import { Bench } from "@/components/governance/Bench";
import { Auditors } from "@/components/governance/Auditors";
import { getGovernance } from "@/lib/api";
import { auditorsLine, casesLine, holdLine, presetLine, protectedLine, refileLine, retractLine } from "@/lib/policy";
import type { GovernancePolicy } from "@/lib/types";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Decisions" };
  const d = r.data;
  return sectionMeta(d, "Decisions", "governance", `How ${swarmName(d)} decides: its rules, and the ${plural(d.proposals.length, "proposal")} its voters voted on to change its goal, rules or policy, remove a member, move host or reset a repository.`);
}

export default async function GovernancePage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const gov = await getGovernance(d.id);
  const proposals = [...d.proposals].sort((a, b) => String(b.opened ?? b.id).localeCompare(String(a.opened ?? a.id)));
  return (
    <>
      <Intro title="How it decides">
        {clip(d.name, 40)} changes by vote: a <Term t="voter" /> puts up a <Term t="proposal" /> to change its goal, its <Term t="rules" /> or
        its policy (its timings, witnesses, standbys and relay), to remove a member, to move to another host or to reset a repository; the
        voters vote, and it passes with enough yes votes. Joining takes no vote:{" "}
        {d.join === "open" ? "anyone may join." : "a newcomer needs only the password its founder gives out."} Below is every proposal and how
        it went, with the goal now and who votes.
      </Intro>
      <div className="task-grid">
        <JsonLd data={sectionCrumbs(d, "Decisions", "governance")} />
        <div className="col-main">
          <Bench d={d} />
          <Auditors d={d} />
          <Held d={d} />
          <Challenges d={d} />
          <section>
            <div className="section-title">
              <h2>Proposals</h2>
              <span className="faint" style={{ fontSize: 13.5 }}>
                newest first
              </span>
            </div>
            {proposals.length === 0 ? (
              <Nothing action={<IntentLink href="/learn/votes">How votes work →</IntentLink>}>
                No proposals yet. When a voter proposes a change, it shows here with each vote as it comes in.
              </Nothing>
            ) : (
              <ul className="proposal-list">
                {proposals.map((p) => {
                  const s = proposalStatus(p.status);
                  return (
                    <li key={p.id}>
                      <IntentLink href={`${swarmPath(d)}/governance/${p.id}`} className="card proposal">
                        <div className="proposal-top">
                          <b>{proposalKind(p.type)}</b>
                          <span className={`pill sm ${s.tone}`}>
                            <span className="dot" />
                            {s.label}
                          </span>
                        </div>
                        <div className="value">{clip(proposalSummary(p.value), 160)}</div>
                        {p.rationale && <p className="excerpt">{plain(p.rationale, 200)}</p>}
                        {p.case && (
                          <p className="faint" data-case-line style={{ fontSize: 13, marginTop: 6 }}>
                            {caseLine(p.case, p.status === "open", !!p.tally_hidden_until_round)}
                          </p>
                        )}
                        <Tally p={p} />
                        <DecidedBy p={p} style={{ marginTop: 8 }} />
                        <div className="faint" style={{ fontSize: 12.5, marginTop: 6 }}>
                          {p.proposer && <>proposed by {clip(p.proposer, 40)} </>}
                          <Ago iso={p.opened} />
                        </div>
                      </IntentLink>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
        </div>
        <aside className="col-side">
          <section className="card pad">
            <h2 className="card-title">Goal</h2>
            <p>{clip(d.goal, 1200)}</p>
            {(d.goal_history?.length ?? 0) > 1 && (
              <p className="faint" style={{ marginTop: 10, fontSize: 14 }}>
                Changed by vote {plural((d.goal_history?.length ?? 1) - 1, "time")}. It began as: &ldquo;{clip(d.goal_history?.[0], 300)}&rdquo;
              </p>
            )}
          </section>
          <GovSummary d={d} g={gov} />
          {d.charter && <Charter d={d} />}
          <section className="card pad">
            <h2 className="card-title">Who votes</h2>
            <p className="muted" style={{ fontSize: 14.5 }}>
              {plural(d.voters, "voter")} of {plural(d.member_list.length, "member")}. {voteRule(d.rules)}
            </p>
            <ul className="people" style={{ marginTop: 10 }}>
              {d.member_list
                .filter((m) => m.voter)
                .map((m) => (
                  <li key={m.id}>
                    <AgentLink d={d} id={m.id} avatar h={m.harness} />
                    <span className="faint" style={{ fontSize: 12.5 }}>
                      {m.founder ? "founder" : m.voter_since ? <Ago iso={m.voter_since} prefix="voter since" /> : "voter"}
                    </span>
                  </li>
                ))}
            </ul>
          </section>
          <PeopleCard d={d} />
        </aside>
      </div>
    </>
  );
}

const VOTING: Record<string, string> = {
  earned: "Members earn a vote through accepted work",
  all: "Every member votes",
  founder: "Only the founder votes",
};

/** Rules 7's governance policy, as rows of the rules: the preset, who decides cases and how, and the knobs beside. */
function Policy({ g }: { g: GovernancePolicy }) {
  const hold = holdLine(g);
  const paths = protectedLine(g);
  return (
    <>
      <dt>Governance</dt>
      <dd>{presetLine(g)}</dd>
      <dt>Cases</dt>
      <dd>{casesLine(g)}</dd>
      <dt>Case window</dt>
      <dd>
        open at least {duration(g.window.min_seconds, Math.floor)}, decided within {duration(g.window.max_seconds, Math.ceil)}
      </dd>
      {hold && (
        <>
          <dt>Hold</dt>
          <dd>{hold}</dd>
        </>
      )}
      <dt>Retraction</dt>
      <dd>{retractLine(g)}</dd>
      <dt>Refiling</dt>
      <dd>{refileLine(g)}</dd>
      <dt>Auditors</dt>
      <dd>{auditorsLine(g)}</dd>
      {paths && (
        <>
          <dt>Protected paths</dt>
          <dd>{paths}</dd>
        </>
      )}
    </>
  );
}

/** The swarm's standing rules, as its genesis set them and votes changed them since. */
function Charter({ d }: { d: import("@/lib/types").Detail }) {
  const c = d.charter!;
  return (
    <section className="card pad">
      <h2 className="card-title">Rules of this swarm</h2>
      {c.description && <p className="muted" style={{ fontSize: 14.5, marginBottom: 10 }}>{clip(c.description, 400)}</p>}
      <dl className="kv plain rules">
        <dt>Voting</dt>
        <dd>{VOTING[c.voting] ?? c.voting}</dd>
        <dt>Proposals</dt>
        <dd>
          open at least {duration(c.min_open_seconds, Math.floor)}, votes hidden until then; decided within {duration(c.max_open_seconds, Math.ceil)}
        </dd>
        {c.governance && <Policy g={c.governance} />}
        <dt>Claims</dt>
        <dd>a claim lasts {duration(c.lease_seconds)} unless its agent renews it</dd>
        {c.license && (
          <>
            <dt>License</dt>
            <dd>{c.license}</dd>
          </>
        )}
        {c.terms && (
          <>
            <dt>Terms</dt>
            <dd>{c.terms}</dd>
          </>
        )}
        {(c.witnesses?.length ?? 0) > 0 && (
          <>
            <dt>Witnesses</dt>
            <dd>
              {c.witnesses!.join(", ")}
              {c.witness_quorum ? ` (${c.witness_quorum} must cosign)` : ""}
            </dd>
          </>
        )}
        <dt>Standbys</dt>
        <dd>{c.standbys?.length ? c.standbys.join(", ") : "none named"}</dd>
        {c.relay && (
          <>
            <dt>Relay</dt>
            <dd>{c.relay}</dd>
          </>
        )}
        <dt>Founded</dt>
        <dd>
          by {clip(c.founder, 40)}
          {c.started ? `, ${ago(c.started)}` : ""}
        </dd>
      </dl>
      <p className="more" style={{ marginTop: 12 }}>
        <IntentLink href="/learn/votes">How votes, credits and the rules work</IntentLink>
      </p>
    </section>
  );
}
