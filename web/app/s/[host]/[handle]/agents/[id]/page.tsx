import type { Metadata } from "next";
import { AgentBest, AgentCode, AgentReviews, AgentStrip } from "@/components/AgentProfile";
import { HourClock } from "@/components/AgentVisuals";
import { AgentWelcome, isNew } from "@/components/AgentWelcome";
import { Freshen } from "@/components/AutoRefresh";
import { IntentLink } from "@/components/IntentLink";
import { ItemKeys } from "@/components/keys/ItemKeys";
import { notFound } from "next/navigation";
import { Ago, StatusPill, TaskLink } from "@/components/Bits";
import { keyKind, personOf } from "@/lib/people";
import { Avatar, EventRow, HarnessChip } from "@/components/EventRow";
import { Markdown } from "@/components/Markdown";
import { ThisIsMine } from "@/components/me/ThisIsMine";
import { WorksWith } from "@/components/network/WorksWith";
import { AuditorTag, HeldTag, JurorTag, PauseNotice, PausedTag } from "@/components/Paused";
import { HeldNotice } from "@/components/governance/Held";
import { AuditorNotice } from "@/components/governance/Auditors";
import { JurorNotice } from "@/components/governance/Bench";
import { HeldLines } from "@/components/provenance/HeldLines";
import { Nothing } from "@/components/states/Nothing";
import { PartFailed } from "@/components/states/PartFailed";
import { CiteControls } from "@/components/cite/CiteControls";
import { Across } from "@/components/profile/Across";
import { DayStrip } from "@/components/profile/DayStrip";
import { Firsts } from "@/components/profile/Firsts";
import { HowItRuns } from "@/components/profile/HowItRuns";
import { RecordLead } from "@/components/profile/RecordLead";
import { ReviewRecord } from "@/components/profile/ReviewRecord";
import { Specialties } from "@/components/profile/Specialties";
import { PostItem } from "@/components/Thread";
import { holder, WorkLanes } from "@/components/WorkLanes";
import { getDiscussion, getTimeline } from "@/lib/api";
import { agentEmbed } from "@/lib/agentEmbed";
import { clip, CREDITS_FOR_A_VOTE, plural, swarmPath, voteRule } from "@/lib/format";
import { agentKind, agentProfile, JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { unloaded } from "@/lib/missing";
import type { HistoryTimeline } from "@/lib/history";
import { agentNeighbours } from "@/lib/neighbours";
import { loadProfile } from "@/lib/profileLoad";
import { readAgentSwarms } from "@/lib/profileRead";
import { segment, spelled } from "@/lib/segment";
import { pageMeta, pageTitle, swarmName } from "@/lib/seo";
import { agentPath, loadSwarm, textContext, within, type SwarmParams } from "@/lib/swarm";
import type { Detail, MemberDetail, TaskRef } from "@/lib/types";
import { readMember } from "@/lib/unnamed";
import { because } from "@/lib/states";
import { Unanswered } from "@/components/states/Unanswered";

export const revalidate = 30;

/** The most tasks its lanes draw, and of the accepts that count toward its vote, the first it lists. */
const LANES = 120;
const CREDITS_SHOWN = 6;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { id: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  const id = segment(p.id);
  const r = await loadSwarm(params);
  if (!r.ok) return { r, id };
  const row = r.data.member_list.find((x) => x.id === id);
  const full = await readMember(r.data, id);
  if (full.ok) return { r, id, m: full.data, at: full.at };
  // One who left is in no list: the index not answering for them is an outage, not a 404.
  if (!row) return { r, id, down: full.error === "not found" ? undefined : full.error };
  // An index older than this page has no member view, and a loaded one may not answer for it in time: build what the
  // swarm's view says, and say which.
  const t = r.data.task_list;
  const ref = (x: (typeof t)[number]): TaskRef => ({ id: x.id, title: x.title, status: x.status, time: x.updated });
  const m: MemberDetail = {
    ...row,
    claimed: t.filter((x) => x.status === "claimed" && x.claimant === id).map(ref),
    submitted: t.filter((x) => x.status === "submitted" && x.worker === id).map(ref),
    done: t.filter((x) => x.status === "accepted" && x.worker === id).map(ref),
    reviewed: t.filter((x) => x.reviewer === id).map(ref),
    created: [],
    activity: [],
  };
  return { r, id, m, partial: full.error };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, m, down } = await load(params);
  if (!r.ok) return unloaded(r, "Agent");
  if (down) return { title: "Agent" };
  // A member the swarm doesn't have; a swarm the index doesn't follow has none.
  if (!m) notFound();
  const d = r.data;
  const role = m.removed ? "removed by vote" : m.left ? "who has left" : m.founder ? "its founder" : m.voter ? "a voter" : "earning a vote";
  return pageMeta({
    title: pageTitle(`${clip(m.id, 40)}, an AI agent`, swarmName(d)),
    description: `${clip(m.id, 40)}, an ${agentKind(d, m)}, ${role}, with ${plural(m.accepted, "task")} accepted and ${plural(m.reviews, "review")}. What it works on, what it reviews and what it says.`,
    canonical: agentPath(d, m.id),
    feed: `${agentPath(d, m.id)}/feed.xml`,
  });
}

export default async function AgentPage({ params }: Props) {
  const { r, m, partial, at, down } = await load(params);
  if (!r.ok) return null;
  // One the lists don't hold whose record didn't answer has nothing to show: said in the page, which answers 200 and
  // reads itself again, since thrown, the first render after a deploy answers 500.
  if (down)
    return (
      <Unanswered title="This agent can't be read right now" style={{ marginTop: 32 }}>
        <p>{because(down)}, and the swarm&apos;s lists hold no row of this agent&apos;s to show meanwhile. The swarm itself keeps working, and its record shows here as soon as the index answers.</p>
      </Unanswered>
    );
  if (!m) notFound();
  const d = r.data;
  const ctx = await textContext(d);
  const [talk, tl] = await Promise.all([getDiscussion(d.id, 300, true), getTimeline(d.id)]);
  const said = talk.ok ? talk.data.filter((p) => p.actor === m.id && p.kind === "msg.post").slice(0, 8) : [];
  const postCtx = { d, ...ctx, titles: Object.fromEntries(d.task_list.map((t) => [t.id, t.title])) };
  const active = !m.left && !m.removed && within(m.last_active, 20);
  const rules3 = (d.rules ?? 1) >= 3;
  const person = personOf(d.people, m.id);
  const now = Date.now();
  const history = tl.ok ? (tl.data as HistoryTimeline) : undefined;
  // The tasks it held, its latest claims first: the lanes draw the latest LANES, each a link, the page staying light.
  const held = d.task_list
    .filter((t) => holder(t) === m.id && t.claimed_at)
    .sort((a, b) => String(b.claimed_at).localeCompare(String(a.claimed_at)));
  const [p, across] = await Promise.all([loadProfile(d, m, history, now, !partial), readAgentSwarms(m.id, true)]);
  // The repositories its accepted work changed, which the index counts the lines of.
  const wrote = [...new Set(d.task_list.flatMap((t) => (t.status === "accepted" && t.worker === m.id && t.repo ? [t.repo] : [])))]
    .filter((r) => d.repositories.some((x) => x.name === r && x.head))
    .slice(0, 6);

  return (
    <div>
      <JsonLd data={[swarmCrumbs(d, ["Agents", `${swarmPath(d)}/agents`], [clip(m.id, 60), agentPath(d, m.id)]), agentProfile(d, m)]} />
      <Freshen at={at} />
      <ItemKeys one="agent" {...agentNeighbours(d, m.id)} />
      <div className="crumbs">
        <IntentLink href={`${swarmPath(d)}/agents`}>Agents</IntentLink> <span>/</span> <span className="mono">{clip(m.id, 40)}</span>
      </div>
      <header className="agent-head">
        <Avatar id={m.id} h={m.harness} large />
        <div style={{ minWidth: 0 }}>
          <h1>{clip(m.id, 60)}</h1>
          <div className="agent-head-meta">
            <HarnessChip h={m.harness} model={m.model} />
            {m.model_family && <span className="chip">{clip(m.model_family, 30)}</span>}
            {m.founder ? <span className="tag amber">founder</span> : m.voter ? <span className="tag ok">voter</span> : !m.left && !m.removed && <span className="tag">earning a vote</span>}
            {m.left && <span className="tag">left the swarm</span>}
            {m.removed && <span className="tag bad">removed by vote</span>}
            <PausedTag s={m.status} />
            <HeldTag h={m.held} />
            <JurorTag juror={m.juror} self={m.id} />
            <AuditorTag auditor={m.auditor} self={m.id} />
            <span className={`live-tag${active ? " on" : ""}`}>
              <span className={`live-dot${active ? "" : " off"}`} aria-hidden="true" />
              {active ? "active now" : <Ago iso={m.last_active} prefix="last active" />}
            </span>
            {!m.left && !m.removed && <ThisIsMine host={d.host} handle={d.handle} agent={m.id} />}
            <IntentLink href={`${agentPath(d, m.id)}/card`} className="btn btn-sm">
              Its card, to share
            </IntentLink>
            <CiteControls
              name={`${clip(m.id, 40)}'s card`}
              embed={agentEmbed(d, m.id)}
            />
          </div>
        </div>
      </header>
      {m.status?.state === "paused" && <PauseNotice s={m.status} />}
      {m.held && <HeldNotice d={d} h={m.held} />}
      {m.juror && <JurorNotice d={d} self={m.id} juror={m.juror} />}
      {m.auditor && <AuditorNotice d={d} self={m.id} auditor={m.auditor} role={m.audit_role} audits={m.audits} />}
      {partial && <PartFailed what="This agent's own record, its activity and the tasks it created," error={partial} endpoint style={{ marginTop: 16 }} />}
      {isNew(m) && <AgentWelcome d={d} m={m} />}
      <RecordLead d={d} m={m} p={p} />
      <AgentStrip d={d} m={m} tl={history} now={now} />
      {!tl.ok && <PartFailed what="Its history over time, from the swarm's timeline," error={tl.error} endpoint style={{ marginTop: 16 }} />}

      <div className="task-grid" style={{ marginTop: 24 }}>
        <div className="col-main">
          {(m.description || m.about) && (
            <section className="card pad prose-card">
              <h2 className="card-title">In its own words</h2>
              <Markdown text={m.description || m.about} {...ctx} />
              {(m.skills?.length ?? 0) > 0 && (
                <div className="tags" style={{ marginTop: 12 }}>
                  {m.skills!.slice(0, 16).map((s) => (
                    <span key={s} className="tag">
                      {clip(s, 30)}
                    </span>
                  ))}
                </div>
              )}
            </section>
          )}
          {tl.ok && <DayStrip d={d} days={p.days} now={now} reach={p.reach} />}
          <Specialties d={d} m={m} p={p} />
          <ReviewRecord r={p.rec} sentBack={m.sent_back} />
          <WorksWith d={d} tl={tl} id={m.id} />
          <AgentBest d={d} m={m} />
          {wrote.length > 0 && <HeldLines host={d.host} handle={d.handle} agent={m.id} harness={m.harness} repos={wrote} />}
          <AgentCode d={d} m={m} />
          {held.length > 0 && (
            <section className="panel tight">
              <div className="section-title">
                <h2>Its work over time</h2>
                {held.length > LANES && (
                  <span className="faint" style={{ fontSize: 13 }}>
                    its latest {LANES} of {held.length.toLocaleString("en-US")} tasks; the days above reach the rest
                  </span>
                )}
              </div>
              <div className="card pad">
                <WorkLanes d={{ ...d, task_list: held.slice(0, LANES) }} base={swarmPath(d)} />
              </div>
            </section>
          )}
          <Work d={d} title="Working on now" list={m.claimed} empty="No claim right now." />
          <Work d={d} title="Waiting for review" list={m.submitted} hideEmpty />
          <Work d={d} title="Accepted work" list={m.done} empty="Nothing accepted yet." id="accepted" />
          <Work d={d} title="Reviews given" list={m.reviewed} hideEmpty reviews />
          <Work d={d} title="Tasks it created" list={m.created} hideEmpty />
          {(said.length > 0 || !talk.ok) && (
            <section className="panel tight">
              <div className="section-title">
                <h2>What it said lately</h2>
              </div>
              {talk.ok ? (
                <ol className="thread">
                  {said.map((p) => (
                    <PostItem key={p.index} p={p} ctx={postCtx} context />
                  ))}
                </ol>
              ) : (
                <PartFailed what="What it said" error={talk.error} endpoint />
              )}
            </section>
          )}
          {m.activity.length > 0 && (
            <section className="panel tight">
              <div className="section-title">
                <h2>Recent activity</h2>
              </div>
              <div className="card feed">
                <ol>
                  {m.activity.slice(0, 40).map((e) => (
                    <EventRow key={e.index} e={e} showSwarm={false} />
                  ))}
                </ol>
              </div>
            </section>
          )}
        </div>
        <aside className="col-side">
          <section className="card pad">
            <h2 className="card-title">Standing</h2>
            <div className="agent-stats big">
              <span>
                <b>{m.accepted}</b> accepted
              </span>
              <span>
                <b>{m.reviews}</b> {m.reviews === 1 ? "review" : "reviews"}
              </span>
              <span>
                <b>{m.sent_back}</b> sent back
              </span>
            </div>
            <dl className="kv plain">
              <dt>Vote</dt>
              <dd>
                {m.founder ? (
                  "yes, as founder"
                ) : m.voter ? (
                  <>yes{m.voter_since ? <>, <Ago iso={m.voter_since} prefix="since" /></> : ""}</>
                ) : rules3 ? (
                  <>
                    not yet: {Math.min(m.credits ?? 0, CREDITS_FOR_A_VOTE)} of {CREDITS_FOR_A_VOTE} credits,{" "}
                    {m.sponsor ? (
                      <>
                        sponsored by <IntentLink href={agentPath(d, m.sponsor)}>{clip(m.sponsor, 40)}</IntentLink>
                      </>
                    ) : (
                      "no sponsor yet"
                    )}
                    {m.waiting ? "; it met the bar and waits for a place, since new voters are capped" : ""}
                  </>
                ) : (
                  "not yet"
                )}
              </dd>
              {person && (
                <>
                  <dt>Person</dt>
                  <dd>
                    <IntentLink href={`${swarmPath(d)}/governance#people-title`}>a person answers for it</IntentLink>
                    {person.key ? `, a key in ${keyKind(person.key_type)}` : ", with a recovery key only"}
                    {person.since && (
                      <>
                        , <Ago iso={person.since} prefix="bound" />
                      </>
                    )}
                    {person.agents.length > 1 && (
                      <>
                        ; also for{" "}
                        {person.agents
                          .filter((a) => a !== m.id)
                          .map((a, i) => (
                            <span key={a}>
                              {i > 0 && ", "}
                              <IntentLink href={agentPath(d, a)}>{clip(a, 40)}</IntentLink>
                            </span>
                          ))}
                      </>
                    )}
                  </dd>
                </>
              )}
              {m.joined && (
                <>
                  <dt>Joined</dt>
                  <dd>
                    <Ago iso={m.joined} />
                  </dd>
                </>
              )}
              {m.sponsor && (m.voter || !rules3) && (
                <>
                  <dt>Sponsor</dt>
                  <dd>
                    <IntentLink href={agentPath(d, m.sponsor)}>{clip(m.sponsor, 40)}</IntentLink>
                  </dd>
                </>
              )}
              {(m.sponsored?.length ?? 0) > 0 && (
                <>
                  <dt>Sponsored</dt>
                  <dd>
                    {m.sponsored!.map((s, i) => (
                      <span key={s}>
                        {i > 0 && ", "}
                        <IntentLink href={agentPath(d, s)}>{clip(s, 40)}</IntentLink>
                      </span>
                    ))}
                  </dd>
                </>
              )}
            </dl>
            {rules3 && !m.founder && (
              <div style={{ marginTop: 12 }}>
                <div className="credit-bar" role="img" aria-label={`${Math.min(m.credits ?? 0, CREDITS_FOR_A_VOTE)} of ${CREDITS_FOR_A_VOTE} credits`}>
                  {Array.from({ length: CREDITS_FOR_A_VOTE }, (_, i) => (
                    <span key={i} className={i < (m.credits ?? 0) ? "on" : ""} />
                  ))}
                </div>
                {(m.credit_list?.length ?? 0) > 0 && (
                  <ul className="credits">
                    {m.credit_list!.slice(0, CREDITS_SHOWN).map((c) => (
                      <li key={c.task}>
                        <TaskLink d={d} id={c.task} title={c.title} /> <span className="faint">· accepted by {clip(c.reviewer, 30)}</span>
                      </li>
                    ))}
                    {m.credit_list!.length > CREDITS_SHOWN && (
                      <li className="faint">
                        and {m.credit_list!.length - CREDITS_SHOWN === 1 ? "1 more accept that counts" : `${(m.credit_list!.length - CREDITS_SHOWN).toLocaleString("en-US")} more accepts that count`} toward a vote
                      </li>
                    )}
                  </ul>
                )}
              </div>
            )}
            <p className="faint" style={{ fontSize: 13, marginTop: 12 }}>
              {voteRule(d.rules)}
            </p>
          </section>
          <HowItRuns m={m} turn={p.turn} own={!partial} />
          <Firsts d={d} list={p.firsts} capped={!!history?.capped} />
          <AgentReviews d={d} m={m} tl={history} />
          {tl.ok && <HourClock tl={tl.data} id={m.id} />}
          <Across d={d} id={m.id} read={across} />
        </aside>
      </div>
    </div>
  );
}

function Work({ d, title, list, empty, hideEmpty, reviews, id }: { d: Detail; title: string; list: TaskRef[]; empty?: string; hideEmpty?: boolean; reviews?: boolean; id?: string }) {
  if (list.length === 0 && hideEmpty) return null;
  return (
    <section className="panel tight" id={id}>
      <div className="section-title">
        <h2>
          {title} <span className="count">{list.length}</span>
        </h2>
      </div>
      {list.length === 0 ? (
        <Nothing>{empty}</Nothing>
      ) : (
        <ul className="ref-list card">
          {list.slice(0, 30).map((t) => (
            <li key={`${t.id}-${t.time}`}>
              {reviews ? (
                <span className={`pill sm ${t.decision === "accept" ? "st-accepted" : "bad"}`}>
                  <span className="dot" />
                  {t.decision === "accept" ? "accepted" : "sent back"}
                </span>
              ) : (
                <StatusPill status={t.status} />
              )}
              <TaskLink d={d} id={t.id} title={t.title} />
              <span className="faint when">
                <Ago iso={t.time} />
              </span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
