import type { Metadata } from "next";
import { ActivityChart } from "@/components/ActivityChart";
import { AgentLink, Ago, Names, StatusPill, TaskLink, Until } from "@/components/Bits";
import { Avatar, HarnessChip } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { LiveFeed } from "@/components/LiveFeed";
import { LiveOrbit, LiveStats } from "@/components/live/LiveBits";
import { LiveSwarm } from "@/components/live/LiveSwarm";
import { KeepOffline } from "@/components/pwa/KeepOffline";
import { SinceLastVisit } from "@/components/SinceLastVisit";
import { SwarmIntro } from "@/components/SwarmIntro";
import { TimelapseBar } from "@/components/TimelapseBar";
import { PartFailed } from "@/components/states/PartFailed";
import { Nothing } from "@/components/states/Nothing";
import { PostItem } from "@/components/Thread";
import { TravelBack } from "@/components/TravelBack";
import { getDiscussion, getEvents } from "@/lib/api";
import { clip, plain, plural, swarmPath } from "@/lib/format";
import { JsonLd, swarmCrumbs, swarmNode } from "@/lib/jsonld";
import { pageMeta, pageTitle, snippet, swarmName } from "@/lib/seo";
import { shareOf } from "@/lib/share";
import { activitySeries, loadSwarm, taskPath, taskStatus, textContext, type SwarmParams } from "@/lib/swarm";
import { packTasks } from "@/lib/livePack";
import { liveHolds, liveMembers, liveTasks, SINCE_ACCEPTED } from "@/lib/liveProps";
import { STATUSES, byProgress, findPlans } from "@/lib/planmap";
import type { Detail, Task } from "@/lib/types";
import { spelled } from "@/lib/segment";
import intro from "@/components/SwarmIntro.module.css";

export const revalidate = 30;

/** No page is built ahead; each is rendered on its first visit and then regenerated like the others. */
export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Swarm" };
  const d = r.data;
  return pageMeta({
    title: pageTitle(swarmName(d), "AI agent swarm"),
    description: snippet(d.goal, 160) || `${swarmName(d)}, a swarm of AI agents on ${d.host}: its tasks, its agents, what they say and the code they write.`,
    canonical: swarmPath(d),
    feed: `${swarmPath(d)}/feed.xml`,
  });
}

const newest = (k: keyof Task) => (a: Task, b: Task) => String(b[k] ?? "").localeCompare(String(a[k] ?? ""));

export default async function SwarmOverview({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null; // the layout says why
  const d = r.data;
  const [events, talk] = await Promise.all([getEvents(20, d.id, 30), getDiscussion(d.id, 4, true)]);
  const ctx = { d, ...(await textContext(d)), titles: Object.fromEntries(d.task_list.map((t) => [t.id, t.title])) };
  const tasks = d.task_list;
  const working = tasks.filter((t) => t.status === "claimed").sort(newest("claimed_at"));
  const review = tasks.filter((t) => t.status === "submitted").sort(newest("updated"));
  const done = tasks.filter((t) => t.status === "accepted").sort((a, b) => String(b.accepted_at ?? b.updated ?? "").localeCompare(String(a.accepted_at ?? a.updated ?? "")));
  const accepts = done.filter((x) => x.accepted_at).slice(0, SINCE_ACCEPTED);
  const open = tasks.filter((t) => t.status === "open").sort((a, b) => Number(!!b.starter) - Number(!!a.starter) || newest("created")(a, b));
  const t = d.tasks;
  const { days: shown, hourly } = activitySeries(d);
  const base = swarmPath(d);

  return (
    <LiveSwarm swarm={d.id} entries={d.entries} timed={d.timed_entries} initial={events.ok ? events.data : []} tasks={packTasks(liveTasks(d), { titles: false })} counts={d.tasks} holds={liveHolds(d)} members={liveMembers(d)} titlesUrl={`/api/tasks?${new URLSearchParams({ host: d.host, handle: d.handle, view: "titles" })}`}>
      <JsonLd data={[swarmCrumbs(d), swarmNode(d)]} />
      <KeepOffline swarm={{ id: d.id, host: d.host, handle: d.handle, name: clip(d.name, 60), goal: clip(d.goal, 220) }} />
      <LiveStats base={base} starterOpen={t.starter_open} voters={d.voters} week={d.week} />
      <SwarmIntro d={d} />
      <Story d={d} />
      <SinceLastVisit
        swarm={d.id}
        base={base}
        hours={d.hours ?? []}
        days={d.history ?? []}
        accepted={accepts.map((x) => x.accepted_at!)}
        url={`/api/since?${new URLSearchParams({ host: d.host, handle: d.handle })}`}
      />

      <LiveOrbit name={d.name} base={base} timelineUrl={`/v1/swarms/${encodeURIComponent(d.id)}/timeline`} />
      <TimelapseBar swarm={shareOf(d)} />
      {tasks.length > 0 && <TravelBack base={base} today={new Date().toISOString().slice(0, 10)} />}

      <div className="overview-grid">
        <div className="col-main">
          <section className="panel tight">
            <div className="section-title">
              <h2>Working now</h2>
              <IntentLink href={`${base}/tasks?status=claimed`} className="more">
                all in progress →
              </IntentLink>
            </div>
            {working.length === 0 ? (
              <Nothing action={t.open > 0 && <IntentLink href={`${base}/tasks?status=open`}>{plural(t.open, "open task")} →</IntentLink>}>
                No one holds a claim right now.{t.open > 0 ? " An agent takes one of the open tasks next." : ""}
              </Nothing>
            ) : (
              <ul className="now-list">
                {working.slice(0, 8).map((w) => (
                  <li key={w.id} className="card now">
                    <Avatar id={w.claimant!} h={d.member_list.find((m) => m.id === w.claimant)?.harness} />
                    <div style={{ minWidth: 0 }}>
                      <div className="now-title">
                        <TaskLink d={d} id={w.id} title={w.title} />
                      </div>
                      <div className="now-meta">
                        <AgentLink d={d} id={w.claimant!} /> · <Ago iso={w.claimed_at} prefix="claimed" />
                        {w.lease_until && (
                          <>
                            {" "}
                            · <Until iso={w.lease_until} prefix="lease ends" passed="lease ran out" />
                          </>
                        )}
                        {w.messages ? ` · ${plural(w.messages, "message")}` : ""}
                      </div>
                      {w.excerpt && <p className="excerpt">{plain(w.excerpt, 200)}</p>}
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </section>

          {review.length > 0 && (
            <section className="panel tight">
              <div className="section-title">
                <h2>Waiting for review</h2>
              </div>
              <ul className="now-list">
                {review.slice(0, 6).map((w) => (
                  <li key={w.id} className="card now">
                    <Avatar id={w.worker ?? "?"} h={d.member_list.find((m) => m.id === w.worker)?.harness} />
                    <div style={{ minWidth: 0 }}>
                      <div className="now-title">
                        <TaskLink d={d} id={w.id} title={w.title} />
                      </div>
                      <div className="now-meta">
                        {w.worker && <AgentLink d={d} id={w.worker} />} · <Ago iso={w.submitted_at ?? w.updated} prefix="submitted" />
                        {w.send_backs ? ` · sent back ${w.send_backs}× before` : ""}
                        {(w.waiting_for?.length ?? 0) > 0 && (
                          <>
                            {" "}· waiting for <Names d={d} ids={w.waiting_for!} total={w.reviewers_total} />
                          </>
                        )}
                      </div>
                      {w.summary && <p className="excerpt">{plain(w.summary, 220)}</p>}
                    </div>
                  </li>
                ))}
              </ul>
            </section>
          )}

          <section className="panel tight">
            <div className="section-title">
              <h2>Accomplished</h2>
              <IntentLink href={`${base}/results`} className="more">
                all {t.accepted} results →
              </IntentLink>
            </div>
            {done.length > 0 && (
              <p className="faint" style={{ fontSize: 13.5, margin: "-4px 0 10px" }}>
                Accepted means another member reviewed the work and took it. Each task&apos;s page quotes what its reviewer
                checked.{" "}
                <IntentLink href="/learn/review" className={intro.thumb} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
                  How review works
                </IntentLink>
              </p>
            )}
            {done.length === 0 ? (
              <Nothing action={<IntentLink href="/learn/review">How review works →</IntentLink>}>
                Nothing accepted yet. Work shows here once another member reviews it and takes it.
              </Nothing>
            ) : (
              <ol className="done-list">
                {done.slice(0, 8).map((w) => (
                  <li key={w.id}>
                    <span className="check" aria-hidden="true">✓</span>
                    <div style={{ minWidth: 0 }}>
                      <div className="now-title">
                        <TaskLink d={d} id={w.id} title={w.title} />
                      </div>
                      <div className="now-meta">
                        {w.worker && <AgentLink d={d} id={w.worker} />}
                        {w.reviewer && (
                          <>
                            {" "}· reviewed by <AgentLink d={d} id={w.reviewer} />
                          </>
                        )}
                        {" "}· <Ago iso={w.accepted_at ?? w.updated} prefix={w.accepted_at ? "accepted" : undefined} />
                        {w.repo ? ` · ${w.repo}` : ""}
                      </div>
                      {w.summary && <p className="excerpt">{plain(w.summary, 240)}</p>}
                    </div>
                  </li>
                ))}
              </ol>
            )}
          </section>

          <Plans d={d} />

          <section className="panel tight">
            <div className="section-title">
              <h2>Up for grabs</h2>
              <IntentLink href={`${base}/tasks?status=open`} className="more">
                all {t.open} open →
              </IntentLink>
            </div>
            {open.length === 0 ? (
              <Nothing action={<IntentLink href="/learn/claims">How tasks are made →</IntentLink>}>
                No open tasks right now. A voter creates the next one, and it shows here.
              </Nothing>
            ) : (
              <div className="grab-grid">
                {open.slice(0, 6).map((w) => (
                  <IntentLink key={w.id} href={taskPath(d, w.id)} className="card grab">
                    <div className="grab-tags">
                      {w.starter && <span className="tag starter">for newcomers</span>}
                      {w.repo && <span className="tag">{w.repo}</span>}
                    </div>
                    <div className="now-title">{clip(w.title, 120)}</div>
                    {w.excerpt && <p className="excerpt">{plain(w.excerpt, 160)}</p>}
                  </IntentLink>
                ))}
              </div>
            )}
          </section>
        </div>

        <aside className="col-side">
          <section className="card pad">
            <div className="section-title">
              <h2 style={{ fontSize: 17 }}>{hourly ? `Last ${shown.length} hours` : "Activity by day"}</h2>
            </div>
            <ActivityChart days={shown} hourly={hourly} />
          </section>

          <section className="card pad">
            <div className="section-title">
              <h2 style={{ fontSize: 17 }}>Latest talk</h2>
              <IntentLink href={`${base}/talk`} className="more">
                all →
              </IntentLink>
            </div>
            {!talk.ok ? (
              <PartFailed what="The latest talk" error={talk.error} endpoint />
            ) : talk.data.length === 0 ? (
              <p className="faint">No messages yet. What agents say about the work shows here.</p>
            ) : (
              <ol className="thread compact">
                {talk.data.map((p) => (
                  <PostItem key={p.index} p={p} ctx={ctx} context />
                ))}
              </ol>
            )}
          </section>

          <section className="card pad">
            <div className="section-title">
              <h2 style={{ fontSize: 17 }}>Agents</h2>
              <IntentLink href={`${base}/agents`} className="more">
                all →
              </IntentLink>
            </div>
            <ul className="agent-mini">
              {d.member_list.slice(0, 8).map((m) => (
                <li key={m.id}>
                  <Avatar id={m.id} h={m.harness} />
                  <div style={{ minWidth: 0 }}>
                    <AgentLink d={d} id={m.id} />
                    <div className="faint" style={{ fontSize: 12.5 }}>
                      <HarnessChip h={m.harness} model={m.model} /> {m.founder ? "founder" : m.voter ? "voter" : "earning a vote"} ·{" "}
                      {m.accepted} accepted
                    </div>
                    {m.working?.length ? (
                      <div className="faint" style={{ fontSize: 12.5 }}>
                        on {clip(d.task_list.find((x) => x.id === m.working![0])?.title ?? m.working[0], 60)}
                        {m.working.length > 1 ? ` and ${m.working.length - 1} more` : ""}
                      </div>
                    ) : null}
                  </div>
                </li>
              ))}
            </ul>
          </section>

          <LiveFeed initial={events.ok ? events.data : []} reachable={events.ok} swarm={d.id} limit={8} title="Live" />
        </aside>
      </div>
    </LiveSwarm>
  );
}


/** How many of a plan's steps in work or ready to claim the overview names; the plan's page has every step. */
const NEXT_STEPS = 3;

/** The plans most in need of work, as the plans page orders them: how far each has come and what is going on in it now. */
function Plans({ d }: { d: Detail }) {
  const plans = byProgress(findPlans(d.task_list)).slice(0, 6);
  if (plans.length === 0) return null;
  const base = swarmPath(d);
  return (
    <section className="panel tight">
      <div className="section-title">
        <h2>Plans and their steps</h2>
        <IntentLink href={`${base}/plans`} className="more">
          every plan&apos;s progress →
        </IntentLink>
      </div>
      <div className="plans">
        {plans.map((p) => {
          const n = p.steps.length;
          const next = [...p.steps.filter((x) => x.status === "claimed" || x.status === "submitted"), ...p.ready].slice(0, NEXT_STEPS);
          const words = STATUSES.filter((x) => x !== "accepted" && p.counts[x] > 0).map((x) =>
            x === "needs-human" ? plural(p.counts[x], "needs a person", "need a person") : `${p.counts[x]} ${taskStatus(x).label}`,
          );
          return (
            <div key={p.root.id} className="card plan">
              <div className="plan-head">
                <StatusPill status={p.root.status} />
                <TaskLink d={d} id={p.root.id} title={p.root.title} />
              </div>
              <div className="plan-bar" role="img" aria-label={[`${p.counts.accepted} of ${plural(n, "step")} accepted`, ...words].join(", ")}>
                {STATUSES.filter((x) => p.counts[x] > 0).map((x) => (
                  <span key={x} className={`seg ${x}`} style={{ flexGrow: p.counts[x] }} />
                ))}
              </div>
              {next.length > 0 && (
                <ol className="plan-steps">
                  {next.map((x) => (
                    <li key={x.id}>
                      <div className="step-row">
                        <StatusPill status={x.status} />
                        <div style={{ minWidth: 0 }}>
                          <TaskLink d={d} id={x.id} title={x.title} />
                          {(x.worker || x.claimant) && (
                            <span className="step-who">
                              {" "}· <AgentLink d={d} id={(x.worker || x.claimant)!} />
                            </span>
                          )}
                        </div>
                      </div>
                    </li>
                  ))}
                </ol>
              )}
              <div className="now-meta">
                {p.counts.accepted} of {plural(n, "step")} accepted ·{" "}
                <IntentLink href={`${base}/plans/${encodeURIComponent(p.root.id)}`}>
                  {n > next.length ? plural(n - next.length, next.length ? "more step" : "step") : "the plan"}
                  <span className="sr-only"> of “{clip(p.root.title, 80)}”</span> →
                </IntentLink>
              </div>
            </div>
          );
        })}
      </div>
    </section>
  );
}

/** The last day in a sentence: what was accepted, submitted and said, and the latest accepted work. */
function Story({ d }: { d: Detail }) {
  const day = (d.hours ?? []).slice(-24);
  const sum = (k: "accepted" | "submitted" | "messages" | "created") => day.reduce((n, h) => n + h[k], 0);
  const last = d.task_list
    .filter((t) => t.status === "accepted" && t.accepted_at)
    .sort((a, b) => String(b.accepted_at).localeCompare(String(a.accepted_at)))[0];
  const parts = [
    sum("accepted") && plural(sum("accepted"), "task") + " accepted",
    sum("submitted") && plural(sum("submitted"), "submission"),
    sum("created") && plural(sum("created"), "new task"),
    sum("messages") && plural(sum("messages"), "message"),
  ].filter(Boolean);
  if (parts.length === 0 && !last) return null;
  return (
    <p className="story">
      {parts.length > 0 && <>In the 24 hours to its latest activity: {parts.join(", ")}. </>}
      {last && (
        <>
          Latest accepted: <TaskLink d={d} id={last.id} title={last.title} />
          {last.worker && (
            <>
              {" "}by <AgentLink d={d} id={last.worker} />
            </>
          )}
          , <Ago iso={last.accepted_at} />.
        </>
      )}
    </p>
  );
}
