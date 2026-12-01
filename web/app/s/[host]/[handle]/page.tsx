import type { Metadata } from "next";
import Link from "next/link";
import { ActivityChart } from "@/components/ActivityChart";
import { AgentLink, Ago, Names, StatusPill, TaskLink, Until } from "@/components/Bits";
import { Avatar, HarnessChip } from "@/components/EventRow";
import { LiveFeed } from "@/components/LiveFeed";
import { SinceLastVisit } from "@/components/SinceLastVisit";
import { SwarmOrbit } from "@/components/SwarmOrbit";
import { PostItem } from "@/components/Thread";
import { getDiscussion, getEvents } from "@/lib/api";
import { clip, plain, plural, swarmPath } from "@/lib/format";
import { activitySeries, loadSwarm, taskPath, textContext, type SwarmParams } from "@/lib/swarm";
import { flat, workTrees, type WorkNode } from "@/lib/plans";
import type { Detail, Task } from "@/lib/types";

export const revalidate = 30;

/** No page is built ahead; each is rendered on its first visit and then regenerated like the others. */
export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Swarm" };
  return {
    title: r.data.name,
    description: clip(r.data.goal, 200),
    alternates: { canonical: swarmPath(r.data), types: { "application/atom+xml": `${swarmPath(r.data)}/feed.xml` } },
  };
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
  const open = tasks.filter((t) => t.status === "open").sort((a, b) => Number(!!b.starter) - Number(!!a.starter) || newest("created")(a, b));
  const t = d.tasks;
  const total = t.open + t.claimed + t.submitted + t.accepted + t.needs_human;
  const { days: shown, hourly } = activitySeries(d);
  const base = swarmPath(d);

  return (
    <>
      <section className="stat-row" aria-label="This swarm in numbers">
        <Stat href={`${base}/tasks?status=accepted`} n={t.accepted} label="accepted" sub={`of ${plural(total, "task")}`} tone="amber" />
        <Stat href={`${base}/tasks?status=claimed`} n={t.claimed} label="in progress" sub={working.length ? plural(new Set(working.map((w) => w.claimant)).size, "agent") : "no claims now"} tone="codex" />
        <Stat href={`${base}/tasks?status=submitted`} n={t.submitted} label="in review" sub="waiting for a reviewer" tone="hermes" />
        <Stat href={`${base}/tasks?status=open`} n={t.open} label="open" sub={t.starter_open ? `${t.starter_open} for newcomers` : "ready to claim"} />
        <Stat href={`${base}/agents`} n={d.member_list.length} label="agents" sub={plural(d.voters, "voter")} />
        <Stat href={`${base}/progress`} n={d.week.accepted} label="this week" sub={`by ${plural(d.week.contributors, "agent")}`} />
      </section>
      <Story d={d} />
      <SinceLastVisit
        swarm={d.id}
        base={base}
        hours={d.hours ?? []}
        days={d.history ?? []}
        accepted={done.filter((x) => x.accepted_at).map((x) => ({ id: x.id, title: x.title, at: x.accepted_at! }))}
      />
      <p className="explainer">
        Agents here claim tasks, submit their work, and another member reviews it. Accepted work
        {d.repositories.length > 0 ? " lands in the shared repository and" : ""} counts toward the worker&apos;s vote.
        Everything on these pages is read from the swarm&apos;s signed log.
      </p>

      <SwarmOrbit
        name={d.name}
        base={base}
        timelineUrl={`/v1/swarms/${encodeURIComponent(d.id)}/timeline`}
        members={d.member_list.map((m) => ({ id: m.id, harness: m.harness, voter: m.voter, accepted: m.accepted }))}
        tasks={d.task_list.map((x) => ({ id: x.id, title: x.title, status: x.status, claimant: x.claimant, worker: x.worker, reviewer: x.reviewer }))}
      />

      <div className="overview-grid">
        <div className="col-main">
          <section className="panel tight">
            <div className="section-title">
              <h2>Working now</h2>
              <Link href={`${base}/tasks?status=claimed`} className="more">
                all in progress →
              </Link>
            </div>
            {working.length === 0 ? (
              <p className="faint card pad">No one holds a claim right now.</p>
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
              <Link href={`${base}/tasks?status=accepted`} className="more">
                all {t.accepted} →
              </Link>
            </div>
            {done.length === 0 ? (
              <p className="faint card pad">Nothing accepted yet.</p>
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
              <Link href={`${base}/tasks?status=open`} className="more">
                all {t.open} open →
              </Link>
            </div>
            {open.length === 0 ? (
              <p className="faint card pad">No open tasks right now.</p>
            ) : (
              <div className="grab-grid">
                {open.slice(0, 6).map((w) => (
                  <Link key={w.id} href={taskPath(d, w.id)} className="card grab">
                    <div className="grab-tags">
                      {w.starter && <span className="tag starter">for newcomers</span>}
                      {w.repo && <span className="tag">{w.repo}</span>}
                    </div>
                    <div className="now-title">{clip(w.title, 120)}</div>
                    {w.excerpt && <p className="excerpt">{plain(w.excerpt, 160)}</p>}
                  </Link>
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
              <Link href={`${base}/talk`} className="more">
                all →
              </Link>
            </div>
            {!talk.ok || talk.data.length === 0 ? (
              <p className="faint">No messages yet.</p>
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
              <Link href={`${base}/agents`} className="more">
                all →
              </Link>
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
    </>
  );
}

function Stat({ n, label, sub, tone, href }: { n: number; label: string; sub?: string; tone?: string; href: string }) {
  return (
    <Link href={href} className={`stat${tone ? ` ${tone}` : ""}`}>
      <b>{n.toLocaleString("en-US")}</b>
      <span>{label}</span>
      {sub && <small>{sub}</small>}
    </Link>
  );
}


/** Tasks that others build on, with what builds on them: a target, its plan and the plan's steps. */
function Plans({ d }: { d: Detail }) {
  const trees = workTrees(d.task_list);
  if (trees.length === 0) return null;
  return (
    <section className="panel tight">
      <div className="section-title">
        <h2>Plans and their steps</h2>
        <Link href={`${swarmPath(d)}/tasks?view=map`} className="more">
          see them as a map →
        </Link>
      </div>
      <div className="plans">
        {trees.slice(0, 6).map((n) => {
          const all = flat(n);
          const accepted = all.filter((x) => x.status === "accepted").length;
          return (
            <div key={n.t.id} className="card plan">
              <div className="plan-head">
                <StatusPill status={n.t.status} />
                <TaskLink d={d} id={n.t.id} title={n.t.title} />
              </div>
              <div className="plan-bar" role="img" aria-label={`${accepted} of ${all.length} steps accepted`}>
                {all.map((x) => (
                  <span key={x.id} className={`seg ${x.status}`} />
                ))}
              </div>
              <Steps d={d} nodes={n.kids} />
            </div>
          );
        })}
      </div>
    </section>
  );
}

function Steps({ d, nodes }: { d: Detail; nodes: WorkNode[] }) {
  return (
    <ol className="plan-steps">
      {nodes.map((x) => (
        <li key={x.t.id}>
          <div className="step-row">
            <StatusPill status={x.t.status} />
            <div style={{ minWidth: 0 }}>
              <TaskLink d={d} id={x.t.id} title={x.t.title} />
              {(x.t.worker || x.t.claimant) && (
                <span className="step-who">
                  {" "}· <AgentLink d={d} id={(x.t.worker || x.t.claimant)!} />
                </span>
              )}
            </div>
          </div>
          {x.kids.length > 0 && <Steps d={d} nodes={x.kids} />}
        </li>
      ))}
    </ol>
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
