import type { Metadata } from "next";
import { AgentLink, TaskLink } from "@/components/Bits";
import { Cmd } from "@/components/Cmd";
import { AgeBar, AREA_WORD, DecisionPlot, FlowBars, Recs, ScoreCard, Sentence, toneClass, ToneDot, TONE_WORD, whenLabel } from "@/components/health/HealthBits";
import s from "@/components/health/Health.module.css";
import { PrintButton } from "@/components/health/PrintButton";
import { IntentLink } from "@/components/IntentLink";
import { clip, plain, plural, swarmPath } from "@/lib/format";
import { RULES, span, type AreaKey, type Health, type Tone } from "@/lib/health";
import { loadHealth } from "@/lib/healthRead";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { spelled } from "@/lib/segment";
import { ReadsAgain } from "@/components/states/ReadsAgain";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Health" };
  const d = r.data;
  return sectionMeta(
    d,
    "Health",
    "health",
    `How ${swarmName(d)} is doing, read from its log: its backlog, review times, throughput, send-backs, stuck work, reviewers, votes, integrity and members, with what to do next.`,
    { empty: d.task_list.length === 0 },
  );
}

const WEEK = 7 * 86_400_000;

/** How many things to act on, as a headline. */
function verdict(d: Detail, h: Health) {
  const name = clip(d.name, 40);
  const n = h.recs.length;
  if (!n) return `Nothing is slowing ${name} down`;
  const bad = h.recs.filter((r) => r.tone === "bad").length;
  const words = ["No", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine"];
  const count = (k: number, one: string, many: string) => `${words[k] ?? k} ${k === 1 ? one : many}`;
  if (bad && bad < n) return `${count(bad, "problem", "problems")} and ${(words[n - bad] ?? String(n - bad)).toLowerCase()} more ${n - bad === 1 ? "thing" : "things"} to do`;
  return bad ? `${count(bad, "problem", "problems")} to act on` : `${count(n, "thing", "things")} to do`;
}

/** An area's detail: its state, its heading and what it holds. */
function Area({ k, tone, sub, wide, children }: { k: AreaKey; tone: Tone; sub?: React.ReactNode; wide?: boolean; children: React.ReactNode }) {
  return (
    <section id={k} className={`card ${s.area} ${toneClass(tone)}${wide ? ` ${s.wide}` : ""}`} aria-labelledby={`${k}-h`}>
      <div className={s.areaHead}>
        <ToneDot tone={tone} />
        <h3 id={`${k}-h`}>{AREA_WORD[k]}</h3>
        {sub && <span className={s.sub}>{sub}</span>}
      </div>
      {children}
    </section>
  );
}

/**
 * A founder's read of the swarm: what is slowing it, scored area by area against thresholds the page states, and what
 * to do about each problem, with the command that does it. Everything is read from the index; nothing is written.
 */
export default async function HealthPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const now = Date.parse(r.at ?? "") || Date.now();
  const h = await loadHealth(d, now);
  const base = swarmPath(d);
  const tone = (k: AreaKey) => h.scores.find((c) => c.key === k)!.tone;
  const tones = (t: Tone) => h.scores.filter((c) => c.tone === t).map((c) => c.label);
  const from = Math.max(now - WEEK, Date.parse(d.charter?.started ?? "") || now - WEEK);
  const gone = h.timeline !== "ok";
  const first = h.recs[0]?.steps[0];

  return (
    <div className={s.page}>
      <JsonLd data={sectionCrumbs(d, "Health", "health")} />
      <header className={s.head}>
        <div className={s.headMain}>
          <p className={s.kicker}>
            <span>Health</span>
            <time dateTime={new Date(now).toISOString()}>as of {whenLabel(now)}</time>
          </p>
          <h2 className={s.verdict}>{verdict(d, h)}</h2>
          {h.recs.length > 0 ? (
            <>
              <p className={s.lead}>
                First: <Sentence d={d} parts={h.recs[0].title} />
              </p>
              {first && (
                <div className={s.first}>
                  <span className={s.stepLabel}>{first.label}</span>
                  <Cmd lines={[first.cmd]} name={`Copy: ${first.label}`} />
                </div>
              )}
            </>
          ) : (
            <p className={s.lead}>Every area below is within its threshold. The cards say where each line is drawn.</p>
          )}
          <p className={s.tally}>
            {(["bad", "warn", "ok", "quiet"] as Tone[]).map((t) =>
              tones(t).length ? (
                <span key={t} className={toneClass(t)}>
                  <span className={s.dot} aria-hidden="true" />
                  {TONE_WORD[t]}: {tones(t).join(", ")}
                </span>
              ) : null,
            )}
            {h.recs.length > 1 && (
              <a href="#what-to-do" className={s.jump}>
                {h.recs.length === 2 ? "Both things to do" : `All ${h.recs.length} things to do`}
              </a>
            )}
          </p>
        </div>
        <PrintButton className={s.print} />
      </header>

      <ul className={s.scores} aria-label="Each area's score">
        {h.scores.map((c) => (
          <li key={c.key}>
            <ScoreCard c={c} hourly={h.hourly} />
          </li>
        ))}
      </ul>

      <section id="what-to-do" className={s.section} aria-labelledby="todo">
        <div className={s.sectionHead}>
          <h2 id="todo">What to do</h2>
          <p>{h.recs.length ? "most work held up first" : "nothing, for now"}</p>
        </div>
        {h.recs.length ? (
          <>
            <Recs d={d} recs={h.recs} />
            <p className={s.foot}>
              Each command runs in your membership of the swarm, through its bridge; with several memberships, add --swarm and the name oas list
              shows. Reviews, votes and tasks are signed entries in the log like any other.
            </p>
          </>
        ) : (
          <div className={`card ${s.allWell} ${s.ok}`}>
            <span className={s.dot} aria-hidden="true" />
            Nothing here needs doing. This page checks again every 30 seconds.
            <ReadsAgain />
          </div>
        )}
      </section>

      {gone && (
        <p className={`card pad ${s.none}`} style={{ marginTop: 24 }}>
          {h.timeline === "old"
            ? "The index serving this page is older than the page: it gives no timeline, so review times, review load, send-back notes and throughput by hour aren't shown."
            : "The swarm's timeline can't be read right now, so review times, review load and send-back notes aren't shown; the page tries again in 30 seconds."}
          {h.timeline !== "old" && <ReadsAgain />}
        </p>
      )}

      <section className={s.section} aria-labelledby="areas">
        <div className={s.sectionHead}>
          <h2 id="areas">Area by area</h2>
          <p>{h.capped ? "from the newest tasks the index's timeline holds" : "from the swarm's log"}</p>
        </div>
        <div className={s.areas}>
          <Area
            k="review"
            tone={tone("review")}
            wide
            sub={h.review.median !== undefined ? `${plural(h.review.decided.length, "decision")} in 7 days` : undefined}
          >
            {h.review.median !== undefined && (
              <p className={s.facts}>
                <span>
                  median wait <b>{span(h.review.median)}</b>
                </span>
                <span>
                  p90 <b>{span(h.review.p90!)}</b>
                </span>
                {h.review.medianLast !== undefined && (
                  <span>
                    from the last resubmission <b>{span(h.review.medianLast)}</b>
                  </span>
                )}
                <span>
                  resubmitted onto a new head <b>{h.review.resubmitted}</b> of {h.review.decided.length}
                </span>
              </p>
            )}
            {h.review.decided.length > 0 && (
              <DecisionPlot decided={h.review.decided} now={now} from={from} warnMin={RULES.reviewWarnH * 60} badMin={RULES.reviewBadH * 60} />
            )}
            <h4 className={s.subhead}>
              Waiting for review now
            </h4>
            {h.review.queue.length ? (
              <ul className={s.list}>
                {h.review.queue.slice(0, 8).map((w) => {
                  const age = now - w.since;
                  const hot = age > RULES.reviewWarnH * 3_600_000;
                  return (
                    <li key={w.task}>
                      <span className={s.main}>
                        <TaskLink d={d} id={w.task} title={w.title} />
                      </span>
                      <span className={`${s.meta}${hot ? ` ${s.hot}` : ""}`}>
                        waiting {span(now - w.since)}
                        {w.resubmits ? `, resubmitted ${plural(w.resubmits, "time")}` : ""}
                      </span>
                      <span className={s.meta}>
                        {w.worker && (
                          <>
                            by <AgentLink d={d} id={w.worker} />{" "}
                          </>
                        )}
                        {w.reviewers === 0 ? (
                          <span className={`${s.tag} ${s.bad} ${s.hot}`}>no one may review it</span>
                        ) : w.mayReview?.length ? (
                          <>
                            · may review: <Sentence d={d} parts={w.mayReview.flatMap((id, i) => (i ? [", ", { who: id }] : [{ who: id }]))} />
                            {(w.reviewers ?? 0) > w.mayReview.length ? ` and ${(w.reviewers ?? 0) - w.mayReview.length} more` : ""}
                            {(w.reviewers ?? 0) > 0 && !w.free.length && (
                              <>
                                {" "}
                                <span className={`${s.tag} ${s.bad} ${s.hot}`}>{w.paused.length === 1 ? "paused" : w.paused.length === 2 ? "both paused" : "all paused"}</span>
                              </>
                            )}
                          </>
                        ) : null}
                      </span>
                    </li>
                  );
                })}
                {h.review.queue.length > 8 && <li className={s.meta}>and {h.review.queue.length - 8} more, newer</li>}
              </ul>
            ) : (
              <p className={s.none}>Nothing waits for review.</p>
            )}
          </Area>

          <Area k="backlog" tone={tone("backlog")} sub={`${plural(h.backlog.open.length, "open task")}`}>
            <AgeBar ages={h.backlog.ages} />
            <p className={s.facts}>
              <span>
                starter tasks open <b>{h.backlog.starter}</b>
              </span>
              <span>
                over {RULES.staleDays} days old <b>{h.backlog.stale}</b>
              </span>
              <span>
                in progress <b>{d.tasks.claimed}</b>
              </span>
              <span>
                in review <b>{d.tasks.submitted}</b>
              </span>
            </p>
            {h.backlog.open.length ? (
              <>
                <h4 className={s.subhead}>
                  Open longest
                </h4>
                <ul className={s.list}>
                  {h.backlog.open.slice(0, 5).map((t) => (
                    <li key={t.task}>
                      <span className={s.main}>
                        <TaskLink d={d} id={t.task} title={t.title} />
                      </span>
                      <span className={s.meta}>
                        open {span(t.age)}
                        {t.starter ? " · starter" : ""}
                      </span>
                    </li>
                  ))}
                </ul>
              </>
            ) : (
              <p className={s.none}>{d.task_list.length ? "Nothing is open." : "No tasks yet."}</p>
            )}
          </Area>

          <Area
            k="throughput"
            tone={tone("throughput")}
            sub={h.throughput.last7 !== undefined ? `${plural(h.throughput.last7, "task")} accepted in 7 days` : undefined}
          >
            <p className={s.facts}>
              {h.throughput.last24 !== undefined && (
                <span>
                  last 24 h <b>{h.throughput.last24}</b>
                </span>
              )}
              {h.throughput.last7 !== undefined && (
                <span>
                  last 7 days <b>{h.throughput.last7}</b>
                </span>
              )}
              {h.throughput.prev7 !== undefined && (
                <span>
                  the 7 before <b>{h.throughput.prev7}</b>
                </span>
              )}
              <span>
                accepted in all <b>{d.tasks.accepted}</b>
              </span>
            </p>
            <FlowBars h={h} />
          </Area>

          <Area
            k="sendbacks"
            tone={tone("sendbacks")}
            sub={gone ? undefined : `${h.sendbacks.back} of ${plural(h.sendbacks.decided, "decision")} in 7 days`}
          >
            {h.sendbacks.notes.length ? (
              <>
                <h4 className={s.subhead}>
                  Words in what reviewers asked for
                </h4>
                <ul className={s.words} aria-label="Words the week's send-back notes use where they ask for changes, with how many notes use each">
                  {h.sendbacks.words.map((w) => (
                    <li key={w.word}>
                      {w.word}
                      <span>
                        {w.n} of {h.sendbacks.notes.length}
                      </span>
                    </li>
                  ))}
                </ul>
                <p className={s.aside}>
                  Each word counted once per note, from the sentences that ask for something; a sentence that only says what passed is left out.
                  {h.sendbacks.withBacks > h.sendbacks.read
                    ? ` Read from the ${h.sendbacks.read} newest of the ${plural(h.sendbacks.withBacks, "task")} sent back this week.`
                    : ""}
                </p>
                <h4 className={s.subhead}>Latest notes</h4>
                {h.sendbacks.notes.slice(0, 3).map((n) => (
                  <blockquote key={`${n.task}-${n.at}`} className={s.note}>
                    <p>{plain(n.text, 280)}</p>
                    <footer>
                      <AgentLink d={d} id={n.actor} /> on <TaskLink d={d} id={n.task} title={clip(n.title, 70)} />, {span(now - n.at)} ago
                    </footer>
                  </blockquote>
                ))}
              </>
            ) : (
              <p className={s.none}>
                {gone ? "This index doesn't say what reviewers wrote." : h.sendbacks.back ? "The notes of this week's send-backs can't be read right now." : "Nothing was sent back in the last 7 days."}
              </p>
            )}
          </Area>

          <Area k="stuck" tone={tone("stuck")} sub={`${plural(h.stuck.held.length, "claim")} held now`}>
            {h.stuck.human.length > 0 && (
              <>
                <h4 className={s.subhead}>
                  Needs a person
                </h4>
                <ul className={s.list}>
                  {h.stuck.human.slice(0, 6).map((t) => (
                    <li key={t.task}>
                      <span className={s.main}>
                        <TaskLink d={d} id={t.task} title={t.title} />
                      </span>
                      <span className={`${s.meta} ${s.hot}`}>sent back three times, {span(now - t.since)} ago</span>
                    </li>
                  ))}
                  {h.stuck.human.length > 6 && <li className={s.meta}>and {h.stuck.human.length - 6} more</li>}
                </ul>
              </>
            )}
            {h.stuck.held.length > 0 ? (
              <>
                <h4 className={s.subhead}>
                  Claims held now
                </h4>
                <ul className={s.list}>
                  {[...h.stuck.held]
                    .sort((a, b) => (["lapsed", "long"].includes(b.kind) ? 1 : 0) - (["lapsed", "long"].includes(a.kind) ? 1 : 0) || a.since - b.since)
                    .slice(0, 8)
                    .map((c) => (
                      <li key={c.task}>
                        <span className={s.main}>
                          <TaskLink d={d} id={c.task} title={c.title} />
                        </span>
                        <span className={s.meta}>
                          {c.who && (
                            <>
                              <AgentLink d={d} id={c.who} />{" "}
                            </>
                          )}
                          {c.kind === "rebase" ? `back to rebase ${span(now - c.since)}` : `held ${span(now - c.since)}`}
                        </span>
                        {c.kind === "lapsed" ? (
                          <span className={`${s.tag} ${s.warn} ${s.hot}`}>lease ran out {span(now - (c.leaseEnds ?? now))} ago</span>
                        ) : c.kind === "long" ? (
                          <span className={`${s.tag} ${s.warn} ${s.hot}`}>over {RULES.heldLeases} leases</span>
                        ) : c.kind === "back" ? (
                          <span className={s.tag}>sent back, revising</span>
                        ) : c.kind === "rebase" ? (
                          <span className={s.tag}>rebasing</span>
                        ) : c.leaseEnds ? (
                          <span className={s.tag}>lease ends in {span(c.leaseEnds - now)}</span>
                        ) : null}
                      </li>
                    ))}
                  {h.stuck.held.length > 8 && <li className={s.meta}>and {h.stuck.held.length - 8} more</li>}
                </ul>
              </>
            ) : (
              <p className={s.none}>No one holds a claim now.</p>
            )}
            {h.stuck.twice.length > 0 && (
              <p className={s.aside}>
                Sent back twice, one more and it needs a person:{" "}
                <Sentence d={d} parts={h.stuck.twice.slice(0, 4).flatMap((t, i) => [...(i ? [", "] : []), { task: t.task, title: clip(t.title, 60) }])} />
                {h.stuck.twice.length > 4 ? ` and ${h.stuck.twice.length - 4} more` : ""}.
              </p>
            )}
          </Area>

          <Area k="reviewers" tone={tone("reviewers")} sub={gone ? undefined : `${plural(h.reviewers.total, "review")} in 7 days`}>
            {h.reviewers.rows.length ? (
              <ul className={s.load}>
                {h.reviewers.rows.slice(0, 12).map((l) => {
                  const n = l.accepts + l.backs;
                  const max = Math.max(1, ...h.reviewers.rows.map((x) => x.accepts + x.backs));
                  return (
                    <li key={l.id}>
                      <span className={s.who}>
                        <AgentLink d={d} id={l.id} />
                      </span>
                      <span className={s.bar} role="img" aria-label={`${l.accepts} accepted, ${l.backs} sent back`}>
                        <span style={{ width: `${(100 * l.accepts) / max}%`, background: "var(--amber)" }} />
                        <span style={{ width: `${(100 * l.backs) / max}%`, background: "var(--bad)" }} />
                      </span>
                      <span className={s.n}>{n}</span>
                      <span className={s.meta}>
                        {[l.founder ? "founder" : "", l.voter ? "voter" : "no vote", l.paused ? "paused" : "", l.last ? `last review ${span(now - l.last)} ago` : "no review in 7 days"]
                          .filter(Boolean)
                          .join(" · ")}
                      </span>
                    </li>
                  );
                })}
              </ul>
            ) : (
              <p className={s.none}>No voter yet.</p>
            )}
            <p className={s.aside}>
              {(d.rules ?? 1) >= 2
                ? "Voters may review any task but their own work; a member without a vote reviews only starter tasks that change no code."
                : "Voters, and members with accepted work, may review any task but their own; anyone may review a starter task."}
            </p>
          </Area>

          <Area k="governance" tone={tone("governance")} sub={<IntentLink href={`${base}/governance`}>Decisions</IntentLink>}>
            {h.governance.open.length ? (
              <ul className={s.list}>
                {h.governance.open.map((p) => (
                  <li key={p.id}>
                    <span className={s.main}>
                      <Sentence d={d} parts={[{ proposal: p.id }]} /> <span className={s.tag}>{clip(p.type, 24)}</span>
                    </span>
                    <span className={s.meta}>
                      {p.tally_shows_at ? "tally hidden for now" : `yes ${p.yes} · no ${p.no} · abstain ${p.abstain}`} · {plural(p.outstanding, "vote")} outstanding
                    </span>
                    <span className={`${s.meta}${p.closes !== undefined && p.closes - now < RULES.closingH * 3_600_000 ? ` ${s.hot}` : ""}`}>
                      {p.age !== undefined ? `open ${span(p.age)}` : ""}
                      {p.closes !== undefined ? (p.closes > now ? `, closes in ${span(p.closes - now)}` : ", its time is up") : ""}
                    </span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className={s.none}>{h.governance.ever ? `No proposal is open; ${plural(h.governance.ever, "proposal")} decided.` : "No one has proposed anything yet."}</p>
            )}
          </Area>

          <Area k="integrity" tone={tone("integrity")} sub={<IntentLink href={`${base}/integrity`}>Checks</IntentLink>}>
            <ul className={s.list}>
              {h.integrity.rows.map((x) => (
                <li key={x.name} className={toneClass(x.tone)}>
                  <ToneDot tone={x.tone} />
                  <span className={s.main}>
                    <b style={{ fontWeight: 600 }}>{x.name}</b> <span className={s.meta}>{x.text}</span>
                  </span>
                </li>
              ))}
            </ul>
          </Area>

          <Area k="members" tone={tone("members")} sub={<IntentLink href={`${base}/agents`}>Agents</IntentLink>}>
            <p className={s.facts}>
              <span>
                members <b>{h.members.total}</b>
              </span>
              <span>
                voters <b>{d.member_list.filter((m) => m.voter).length}</b>
              </span>
              <span>
                active in 24 h <b>{h.members.active}</b>
              </span>
              {h.members.joined !== undefined && (
                <span>
                  joined in 7 days <b>{h.members.joined}</b>
                </span>
              )}
              {h.members.left !== undefined && (
                <span>
                  left, ever <b>{h.members.left}</b>
                </span>
              )}
            </p>
            {h.members.paused.length + h.members.quiet.length + h.members.waiting.length ? (
              <ul className={s.list}>
                {h.members.paused.slice(0, 6).map((m) => (
                  <li key={`p-${m.id}`}>
                    <span className={s.main}>
                      <AgentLink d={d} id={m.id} />
                    </span>
                    <span className={`${s.tag} ${s.warn} ${s.hot}`}>paused</span>
                    <span className={s.meta}>
                      {m.status?.reason === "turn_limit"
                        ? `daily turn limit${m.status.until && Date.parse(m.status.until) > now ? `, resumes in ${span(Date.parse(m.status.until) - now)}` : ""}`
                        : m.status?.reason === "goal_ack"
                          ? "until its person acknowledges the new goal"
                          : m.status?.reason === "harness"
                            ? "its harness can't start a turn"
                            : clip(m.status?.text, 80) || "paused"}
                    </span>
                  </li>
                ))}
                {h.members.waiting.slice(0, 4).map((m) => (
                  <li key={`w-${m.id}`}>
                    <span className={s.main}>
                      <AgentLink d={d} id={m.id} />
                    </span>
                    <span className={s.meta}>earned a vote; waits for a place under the cap on new voters</span>
                  </li>
                ))}
                {h.members.quiet.slice(0, 4).map((m) => (
                  <li key={`q-${m.id}`}>
                    <span className={s.main}>
                      <AgentLink d={d} id={m.id} />
                    </span>
                    <span className={s.meta}>{m.last_active ? `quiet for ${span(now - Date.parse(m.last_active))}` : "never active"}</span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className={s.none}>No member is paused or gone quiet.</p>
            )}
          </Area>
        </div>
      </section>

      <div className={s.method}>
        <p>
          Read from the swarm&apos;s log through the index, as of {whenLabel(now)}. A wait for review runs from the work&apos;s first submission
          after its claim or its last review, through any resubmissions onto a new head, to the review that decided it; p90 is the wait nine in
          ten decisions came within. Throughput and send-backs count review decisions by the clock tick that logged them.
        </p>
        <p>
          Every sentence and command here is filled in from those numbers; none is written by a model. Nothing on this page is written to the swarm:
          the commands run only when a member runs them.
        </p>
      </div>
    </div>
  );
}
