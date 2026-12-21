import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { AgentLink, Ago, TaskLink } from "@/components/Bits";
import { Freshen } from "@/components/AutoRefresh";
import { Term } from "@/components/glossary/Term";
import s from "@/components/health/Health.module.css";
import { IntentLink } from "@/components/IntentLink";
import { PartFailed } from "@/components/states/PartFailed";
import { getGovernance } from "@/lib/api";
import { dateLabel } from "@/lib/days";
import { clip, duration, plural, swarmPath } from "@/lib/format";
import { medianOf, outcome, removed, stood, undone } from "@/lib/govHealth";
import { JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { unloaded } from "@/lib/missing";
import { spelled } from "@/lib/segment";
import { pageMeta, pageTitle, swarmCard, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { BlockLine, Detail, EscalationDay, Governance } from "@/lib/types";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

/** Days listed in each part, the newest first. */
const DAYS = 14;
/** Voter pairs the agreement table lists, those that shared the most votes first. */
const PAIRS = 20;

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return unloaded(r, "Governance health");
  const d = r.data;
  if (!d.followed) notFound();
  const g = await getGovernance(d.id);
  return pageMeta({
    title: pageTitle("Governance health", swarmName(d)),
    description: `What votes undid and removed in ${swarmName(d)}, what waited for a person, what members reported and how long reviews took, read from its log.`,
    canonical: `${swarmPath(d)}/governance/health`,
    card: swarmCard(d),
    noindex: !g.ok,
  });
}

/** One part of the page: its heading, a line on what it counts, and what it holds. */
function Area({ id, title, sub, wide, children }: { id: string; title: string; sub?: React.ReactNode; wide?: boolean; children: React.ReactNode }) {
  return (
    <section id={id} className={`card ${s.area}${wide ? ` ${s.wide}` : ""}`} aria-labelledby={`${id}-h`}>
      <div className={s.areaHead}>
        <h3 id={`${id}-h`}>{title}</h3>
        {sub && <span className={s.sub}>{sub}</span>}
      </div>
      {children}
    </section>
  );
}

/** A group of parts under a heading, as the swarm's health page groups its areas. */
function Group({ id, title, note, children }: { id: string; title: string; note?: string; children: React.ReactNode }) {
  return (
    <section className={s.section} aria-labelledby={id}>
      <div className={s.sectionHead}>
        <h2 id={id}>{title}</h2>
        {note && <p>{note}</p>}
      </div>
      <div className={s.areas}>{children}</div>
    </section>
  );
}

const day = (key: string) => dateLabel(key, "short");
/** A day's row: its date in a column of its own beside what it counts, until the card is too narrow for both. */
const DAY = { flex: "0 0 6.5em" };
const COUNTS = { flex: "1 1 12em" };
const newest = <T extends { day: string }>(xs: T[]) => [...xs].sort((a, b) => (a.day < b.day ? 1 : -1));

/** A day's reports by kind, the most first: "3 spam, 2 injection". */
function kinds(r: EscalationDay["reports"]) {
  return Object.entries(r ?? {})
    .sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))
    .map(([k, n]) => `${n} ${clip(k, 20)}`)
    .join(", ");
}

const reportCount = (x: EscalationDay) => Object.values(x.reports ?? {}).reduce((n, k) => n + k, 0);

function Undone({ d, g }: { d: Detail; g: Governance }) {
  const titles = new Map(d.task_list.map((t) => [t.id, t.title]));
  const has = new Set(d.proposals.map((p) => p.id));
  const n = undone(g);
  return (
    <Area id="reversals" title="Reversals" wide sub={g.reversals.length ? `${plural(g.reversals.length, "reset")}, ${plural(n, "accept")} undone` : undefined}>
      {g.reversals.length ? (
        [...g.reversals].reverse().map((r, i) => (
          <div key={`${r.proposal}-${r.repo}-${i}`} style={{ marginTop: i ? 16 : 0 }}>
            <p className={s.facts}>
              <span>
                <b>{clip(r.repo, 60)}</b> reset to {r.kept ? `its first ${plural(r.kept, "step")}` : "no step"}
                {r.to ? <span className="mono"> ({r.to.slice(0, 12)})</span> : null}
              </span>
              <span>
                by proposal{" "}
                {has.has(r.proposal) ? <IntentLink href={`${swarmPath(d)}/governance/${encodeURIComponent(r.proposal)}`}>{r.proposal}</IntentLink> : <span className="mono">{clip(r.proposal, 24)}</span>}
              </span>
              {r.at && (
                <span>
                  <Ago iso={r.at} />
                </span>
              )}
            </p>
            {r.dropped.length ? (
              <ul className={s.list}>
                {r.dropped.map((x) => {
                  const t = stood(r, x.task, x.accepted_at);
                  const back = r.reopened.some((o) => o.task === x.task);
                  return (
                    <li key={`${x.task}-${x.head}`}>
                      <span className={s.main}>
                        <TaskLink d={d} id={x.task} title={titles.get(x.task)} />
                      </span>
                      <span className={s.meta}>{t !== undefined ? `its accept stood ${duration(t)}` : "accepted at a time the log doesn't give"}</span>
                      <span className={s.tag}>{back ? "reopened" : "not reopened"}</span>
                    </li>
                  );
                })}
              </ul>
            ) : (
              <p className={s.none}>It dropped no accepted step.</p>
            )}
          </div>
        ))
      ) : (
        <p className={s.none}>No accepted work has been undone.</p>
      )}
      <p className={s.aside}>
        A passed repo.reset is the only way a swarm undoes work it accepted: a send-back, a reopened task or an accept that didn&apos;t apply because the head moved
        isn&apos;t one. Each accept it undid is listed with how long it stood.
      </p>
    </Area>
  );
}

function Removals({ d, g }: { d: Detail; g: Governance }) {
  const out = g.removals.filter(removed).length;
  return (
    <Area id="removals" title="Removals" wide sub={g.removals.length ? `${plural(g.removals.length, "vote")} closed: ${out} removed, ${g.removals.length - out} kept` : undefined}>
      {g.removals.length ? (
        <ul className={s.list}>
          {[...g.removals].reverse().map((r) => (
            <li key={r.proposal}>
              <span className={s.main}>
                Remove <AgentLink d={d} id={r.member} />, <IntentLink href={`${swarmPath(d)}/governance/${encodeURIComponent(r.proposal)}`}>{r.proposal}</IntentLink>
              </span>
              <span className={s.tag}>{outcome(r.outcome)}</span>
              <span className={s.meta}>
                {r.yes} yes · {r.no} no · {r.abstain} abstain of {plural(r.electorate, "voter")}
                {r.outstanding ? `, ${r.outstanding} didn't vote` : ""}
              </span>
              <span className={s.meta}>
                {r.cited === "retraction" && r.from_cited_seconds !== undefined
                  ? `closed ${duration(r.from_cited_seconds)} after the offense it cites, challenge ${clip(r.cited_challenge, 16)}`
                  : r.cited === "retraction"
                    ? `cites challenge ${clip(r.cited_challenge, 16)}`
                    : "not cited"}
              </span>
            </li>
          ))}
        </ul>
      ) : (
        <p className={s.none}>No vote to remove a member has closed.</p>
      )}
      <p className={s.aside}>
        A removal cites an offense when it is proposed in a retraction&apos;s words, naming a challenge the log holds; any other rationale is its proposer&apos;s own,
        and isn&apos;t read here.
      </p>
    </Area>
  );
}

function Escalations({ g }: { g: Governance }) {
  const days = newest(g.escalations.filter((x) => x.needs_human || x.reopened)).slice(0, DAYS);
  const came = g.escalations.reduce((n, x) => n + x.needs_human, 0);
  const back = g.escalations.reduce((n, x) => n + x.reopened, 0);
  const all = medianOf(g.escalations.flatMap((x) => x.resolution_seconds ?? []));
  return (
    <Area id="escalations" title="Escalations" sub={`${plural(g.needs_human, "task")} now`}>
      <p className={s.facts}>
        <span>
          came to need one <b>{came}</b>
        </span>
        <span>
          reopened by one <b>{back}</b>
        </span>
        {all !== undefined && (
          <span>
            median wait <b>{duration(all)}</b>
          </span>
        )}
      </p>
      {days.length ? (
        <ul className={s.list}>
          {days.map((x) => {
            const m = medianOf(x.resolution_seconds);
            return (
              <li key={x.day}>
                <span className={s.main} style={DAY}>{day(x.day)}</span>
                <span className={s.meta} style={COUNTS}>
                  {x.needs_human} came to need a person · {x.reopened} reopened
                  {m !== undefined ? `, median ${duration(m)} to reopen` : ""}
                </span>
              </li>
            );
          })}
        </ul>
      ) : (
        <p className={s.none}>No task has come to need a person.</p>
      )}
      <p className={s.aside}>
        A task <Term t="needs-a-person">needs a person</Term> once it is sent back three times; its creator or the founder reopens it. Each day counts the tasks
        that came to need one and those reopened, with how long they waited.
      </p>
    </Area>
  );
}

function Reports({ g }: { g: Governance }) {
  const days = newest(g.escalations.filter((x) => reportCount(x) || x.surge || x.reports_capped || x.reports_ignored)).slice(0, DAYS);
  const total = g.escalations.reduce((n, x) => n + reportCount(x), 0);
  const surges = g.escalations.filter((x) => x.surge).length;
  return (
    <Area id="reports" title="Member reports" sub={surges ? `${plural(surges, "day")} with a surge` : undefined}>
      <p className={s.why} style={{ marginBottom: 10 }}>
        A report is a member flagging entries of the log for the founder and voters to look at. It decides nothing, and no one reported is named here: these are
        counts.
      </p>
      <p className={s.facts}>
        <span>
          reports counted <b>{total}</b>
        </span>
        <span>
          days with a surge <b>{surges}</b>
        </span>
      </p>
      {days.length ? (
        <ul className={s.list}>
          {days.map((x) => {
            const n = reportCount(x);
            return (
              <li key={x.day} className={x.surge ? s.warn : undefined}>
                <span className={s.main}>
                  {day(x.day)}
                  {x.surge && (
                    <>
                      {" "}
                      <span className={`${s.tag} ${s.hot}`}>surge</span>
                    </>
                  )}
                </span>
                <span className={s.meta}>
                  {n ? `${plural(n, "report")} (${kinds(x.reports)})` : "no report counted"} · {x.reporters} reporting · {x.subjects} reported, of {x.active} active
                  {x.reports_capped ? ` · ${x.reports_capped} more from the same reporter about the same member` : ""}
                  {x.reports_ignored ? ` · ${x.reports_ignored} that don't count` : ""}
                </span>
              </li>
            );
          })}
        </ul>
      ) : (
        <p className={s.none}>No member has been reported.</p>
      )}
      <p className={s.aside}>
        Counted as members&apos; bridges count them: one a day per reporter and member reported, with evidence logged before it. A surge marks a day on which,
        within 24 hours, more members were reported than 3 or a tenth of the active members, whichever is more: the rule that raises the REPORTS alarm on the
        founder&apos;s and voters&apos; bridges.
      </p>
    </Area>
  );
}

function Latency({ g, wide }: { g: Governance; wide?: boolean }) {
  const days = newest(g.review_latency).slice(0, DAYS);
  const last = days[0];
  return (
    <Area id="latency" title="Review latency" wide={wide} sub={last ? `latest ${day(last.day)}` : undefined}>
      {last && (
        <p className={s.facts}>
          <span>
            median <b>{duration(last.median_seconds)}</b>
          </span>
          <span>
            p90 <b>{duration(last.p90_seconds)}</b>
          </span>
          <span>
            reviews <b>{last.reviews}</b>
          </span>
        </p>
      )}
      {days.length ? (
        <ul className={s.list}>
          {days.map((x) => (
            <li key={x.day}>
              <span className={s.main} style={DAY}>{day(x.day)}</span>
              <span className={s.meta} style={COUNTS}>
                {plural(x.reviews, "review")} · median {duration(x.median_seconds)} · p90 {duration(x.p90_seconds)}
              </span>
            </li>
          ))}
        </ul>
      ) : (
        <p className={s.none}>No code submission has been decided yet.</p>
      )}
      <p className={s.aside}>
        From a code submission&apos;s entry to each review of it, over the submissions accepted or sent back that day; p90 is the time nine in ten reviews came
        within. It isn&apos;t how long a repository&apos;s check took, which the log doesn&apos;t hold.
      </p>
    </Area>
  );
}

function Disagreement({ g }: { g: Governance }) {
  const x = g.reviewer_disagreement;
  if (!x) return null;
  return (
    <Area id="disagreement" title="Reviewer disagreement" sub="rules 5">
      <p className={s.facts}>
        <span>
          verdicts scored <b>{x.scored}</b>
        </span>
        <span>
          overturned <b>{x.overturned}</b>
        </span>
        <span>
          rate <b>{(x.rate_permille / 10).toFixed(1)}%</b>
        </span>
      </p>
      <p className={s.aside}>
        How often an audit overturned a reviewer&apos;s revealed verdict. It is reviewers disagreeing: it undoes no accepted work, and no reviewer is named.
      </p>
    </Area>
  );
}

/** The largest bloc against the seats that stop a removal, in the electorate of the latest vote decided by two thirds:
 * every seat voting, the dormant seats silent, and under vouching the vouched seats alone, which are a removal's. */
function BlockedRemoval({ d, l, blocs }: { d: Detail; l: BlockLine; blocs: number }) {
  const listed = d.proposals.some((p) => p.id === l.proposal);
  const vote = listed ? <IntentLink href={`${swarmPath(d)}/governance/${encodeURIComponent(l.proposal)}`}>{l.proposal}</IntentLink> : <span className="mono">{clip(l.proposal, 24)}</span>;
  const awake = l.dormant && l.awake_blocks !== undefined ? { seats: l.dormant, blocks: l.awake_blocks } : undefined;
  const vouched = l.vouched && l.vouched_blocks !== undefined ? { seats: l.vouched, blocks: l.vouched_blocks } : undefined;
  const route =
    blocs === 0
      ? undefined
      : l.largest >= l.blocks
        ? "on its own"
        : awake && (l.largest_awake ?? 0) >= awake.blocks
          ? "while the dormant seats stay silent"
          : vouched && (l.largest_vouched ?? 0) >= vouched.blocks
            ? "among the vouched seats a removal has"
            : undefined;
  const stop = (n: number) => `${plural(n, "seat")} voting no ${n === 1 ? "stops" : "stop"}`;
  return (
    <p>
      <strong className={route ? s.warn : undefined}>{blocs === 0 ? "No bloc" : `The largest bloc holds ${l.largest}`}</strong> {blocs === 0 ? "among" : "of"} the{" "}
      {plural(l.electorate, "seat")} of {vote}, the latest vote decided by two thirds{l.opened && (
        <>
          , <Ago iso={l.opened} prefix="opened" />
        </>
      )}; a removal&apos;s are these less the
      accused&apos;s. {stop(l.blocks)} a removal every other seat backs
      {awake && `, or ${awake.blocks} of the rest with its ${plural(awake.seats, "dormant seat")} silent`}
      {vouched && `; a removal seats only the vouched, and ${vouched.blocks} of its ${vouched.seats} vouched seats voting no stop one`}
      {route ? `, so this bloc can stop any removal ${route}.` : "."}
    </p>
  );
}

function Agreement({ d, g }: { d: Detail; g: Governance }) {
  const v = g.votes;
  if (!v) return null;
  const chance = v.pairs.some((x) => x.chance_permille !== undefined);
  return (
    <Group id="voting" title="How voters voted" note={`over ${plural(v.proposals, "closed proposal")}`}>
      <Area id="agreement" title="Vote agreement" wide sub={v.capped ? "the pairs that shared the most votes" : undefined}>
        {v.pairs.length ? (
          <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 14, tableLayout: "fixed" }}>
            <thead>
              <tr className="faint" style={{ textAlign: "left" }}>
                <th scope="col" style={{ padding: "4px 8px 4px 0", fontWeight: 550 }}>
                  Voter
                </th>
                <th scope="col" style={{ padding: "4px 8px", fontWeight: 550 }}>
                  With
                </th>
                <th scope="col" style={{ padding: "4px 8px", fontWeight: 550, width: "5.5em", textAlign: "right" }}>
                  Agreed
                </th>
                {chance && (
                  <th scope="col" style={{ padding: "4px 0 4px 8px", fontWeight: 550, width: "5em", textAlign: "right" }}>
                    By chance
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {v.pairs.slice(0, PAIRS).map((x) => (
                <tr key={`${x.member} ${x.with}`} style={{ borderTop: "1px solid var(--line)" }}>
                  <td style={{ padding: "6px 8px 6px 0", overflowWrap: "anywhere" }}>
                    <AgentLink d={d} id={x.member} />
                  </td>
                  <td style={{ padding: "6px 8px", overflowWrap: "anywhere" }}>
                    <AgentLink d={d} id={x.with} />
                  </td>
                  <td style={{ padding: "6px 8px", textAlign: "right", fontVariantNumeric: "tabular-nums" }}>
                    {x.agreed} of {x.shared}
                  </td>
                  {chance && (
                    <td style={{ padding: "6px 0 6px 8px", textAlign: "right", fontVariantNumeric: "tabular-nums" }}>
                      {x.chance_permille === undefined ? "" : `${Math.round(x.chance_permille / 10)}%`}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <p className={s.none}>No two voters voted yes or no on the same closed proposal.</p>
        )}
        {v.blocs.length > 0 && (
          <>
            <h4 className={s.subhead}>Blocs</h4>
            <ul className={s.list}>
              {v.blocs.map((b) => (
                <li key={b.voters.join(" ")}>
                  <span className={s.main}>{b.voters.map((id) => clip(id, 32)).join(", ")}</span>
                </li>
              ))}
            </ul>
          </>
        )}
        {v.removal && <BlockedRemoval d={d} l={v.removal} blocs={v.blocs.length} />}
        <p className={s.aside}>
          Each pair&apos;s yes and no votes on the closed proposals they both voted on, abstentions left out.
          {chance && " By chance is how often two voters would agree who voted yes as often as these two each did on those votes, but independently."} A bloc
          is voters joined by pairs that agreed on nine in ten of at least three shared votes
          {chance ? ", and beyond chance by more than half of what chance left them to agree on: voters who vote yes on everything agree by chance alone." : "."}
        </p>
      </Area>
    </Group>
  );
}

/**
 * A swarm's governance health, read by the index from its log entry by entry: what votes undid and removed, what waited
 * for a person, what members reported and how long reviews took. Counts and times, each with what it counts; no score
 * and no verdict on anyone. An index from before it says it needs a newer one.
 */
export default async function GovernanceHealthPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok) return null;
  const d = r.data;
  if (!d.followed) notFound();
  const g = await getGovernance(d.id);
  const base = swarmPath(d);
  return (
    <div>
      <JsonLd data={swarmCrumbs(d, ["Decisions", `${base}/governance`], ["Governance health", `${base}/governance/health`])} />
      <Freshen at={g.ok ? g.at : undefined} />
      <div className="crumbs">
        <IntentLink href={`${base}/governance`}>Decisions</IntentLink> <span>/</span> <span>Governance health</span>
      </div>
      <header className="task-head">
        <h1>Governance health</h1>
        <p style={{ marginTop: 10, color: "var(--text-2)", fontSize: 16, lineHeight: 1.55, maxWidth: "50em" }}>
          What votes undid and removed, what waited for a person, what members reported and how long reviews took, read by this index from the swarm&apos;s log.
          Counts and times only: nothing here scores a member.{" "}
          <IntentLink href={`${base}/governance/enforcement`}>Enforcement, as one timeline →</IntentLink>
        </p>
      </header>
      {!g.ok ? (
        <div style={{ marginTop: 24 }}>
          <PartFailed what="The swarm's governance health" error={g.error} endpoint />
        </div>
      ) : (
        <div className={s.page} style={{ marginTop: 0 }}>
          {g.data.reading && (
            <p className={`card pad ${s.none}`} style={{ marginTop: 24 }}>
              The index is still reading the swarm&apos;s log: everything here is as of its first {g.data.entries.toLocaleString("en-US")} entries, and it reads on
              each time it is asked.
            </p>
          )}
          <Group id="undone" title="What votes undid and removed">
            <Undone d={d} g={g.data} />
            <Removals d={d} g={g.data} />
          </Group>
          <Group id="escalated" title="What waited for a person" note="by UTC day, newest first">
            <Escalations g={g.data} />
            <Reports g={g.data} />
          </Group>
          <Group id="reviews" title="How long reviews took">
            <Latency g={g.data} wide={!g.data.reviewer_disagreement} />
            <Disagreement g={g.data} />
          </Group>
          <Agreement d={d} g={g.data} />
          <div className={s.method}>
            <p>
              Read by this index from the swarm&apos;s log, entry by entry as its state stood at each, from {plural(g.data.entries, "entry", "entries")}. Times are
              those of the rounds the log was at. The index&apos;s own answer is{" "}
              <a href={`/v1/swarms/${encodeURIComponent(d.id)}/governance`} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
                here as JSON
              </a>
              .
            </p>
          </div>
        </div>
      )}
    </div>
  );
}
