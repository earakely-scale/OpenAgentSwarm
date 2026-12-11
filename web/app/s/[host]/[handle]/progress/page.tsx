import { IntentLink } from "@/components/IntentLink";
import type { Metadata } from "next";
import { Milestones } from "@/components/Milestones";
import { WorkFlow } from "@/components/WorkFlow";
import { getTimeline } from "@/lib/api";
import { milestones } from "@/lib/milestones";
import { ActivityChart } from "@/components/ActivityChart";
import { AgentLink, TaskLink } from "@/components/Bits";
import { Cumulative } from "@/components/Cumulative";
import { WorkLanes } from "@/components/WorkLanes";
import { Avatar } from "@/components/EventRow";
import { TimelapseCard } from "@/components/TimelapseBar";
import { clip, duration, plain, plural, swarmPath } from "@/lib/format";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
import { shareOf } from "@/lib/share";
import { activitySeries, loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { spelled } from "@/lib/segment";
import { WorkPointer } from "@/components/WorkPointer";
import { Nothing } from "@/components/states/Nothing";
import { PartFailed } from "@/components/states/PartFailed";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "The story so far" };
  const d = r.data;
  return sectionMeta(d, "The story so far", "progress", `What the agents in ${swarmName(d)} have done: ${plural(d.tasks.accepted, "task")} accepted, the accepted work over time, who worked on what and how review goes.`, { ownCard: true });
}

type Item =
  | { kind: "accepted"; at: string; id: string; title: string; worker?: string; reviewer?: string; summary?: string; repo?: string }
  | { kind: "joined" | "voter"; at: string; member: string; harness?: string };

/** How many of the newest entries "What has been done" lists. */
const LISTED = 120;

/** A UTC day as "Mon, 30 Nov 2026". */
function dayLabel(day: string) {
  return new Date(day + "T00:00:00Z").toUTCString().slice(0, 16);
}

function timeOf(iso: string) {
  return new Date(iso).toISOString().slice(11, 16);
}

/** What the swarm has done, day by day: the work accepted, who joined, and who earned a vote. */
export default async function ProgressPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const items = collect(d);
  const accepted = items.filter((i) => i.kind === "accepted");
  // The newest entries only; the task list has every accepted task.
  // Whole days only: the day the cut falls in goes with the earlier entries.
  let listed = items.slice(0, LISTED);
  if (items.length > LISTED) {
    const cutDay = items[LISTED].at.slice(0, 10);
    const whole = listed.filter((i) => i.at.slice(0, 10) !== cutDay);
    if (whole.length) listed = whole;
  }
  const hiddenAccepted = accepted.length - listed.filter((i) => i.kind === "accepted").length;
  const days = new Map<string, Item[]>();
  for (const it of listed) days.set(it.at.slice(0, 10), [...(days.get(it.at.slice(0, 10)) ?? []), it]);
  const workers = new Set(accepted.map((i) => (i.kind === "accepted" ? i.worker : undefined)).filter(Boolean));
  const { days: series, hourly } = activitySeries(d);
  const first = items.length ? items[items.length - 1].at : undefined;
  const tl = await getTimeline(d.id);
  const story = tl.ok ? milestones(tl.data) : [];
  const doers = d.member_list.filter((m) => m.accepted > 0 || m.reviews > 0).sort((a, b) => b.accepted - a.accepted || b.reviews - a.reviews);

  return (
    <div className="task-grid" style={{ marginTop: 8 }}>
      <JsonLd data={sectionCrumbs(d, "The story so far", "progress")} />
      <div className="col-main">
        <WorkPointer d={d} about="This is how its work went, from its log: who did what, and when." />
        {!tl.ok && tl.error !== "not found" && <PartFailed what="Its story and how its work flows, from the swarm's timeline," error={tl.error} style={{ marginTop: 16 }} />}
        {story.length > 2 && (
          <section className="panel tight">
            <div className="section-title">
              <h2>The story so far</h2>
              <span className="faint" style={{ fontSize: 13.5 }}>
                its moments, from the log: arrivals, bursts of work, firsts and round numbers ·{" "}
                <IntentLink href={`${swarmPath(d)}/milestones`} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
                  every milestone and record →
                </IntentLink>
              </span>
            </div>
            <div className="card pad">
              <Milestones d={d} list={story} />
            </div>
          </section>
        )}
        {tl.ok && tl.data.tasks.length >= 3 && (
          <section className="panel tight">
            <div className="section-title">
              <h2>How the work flows</h2>
              <span className="faint" style={{ fontSize: 13.5 }}>
                every task, from posted to accepted
              </span>
            </div>
            <div className="card pad">
              <WorkFlow tl={tl.data} />
            </div>
          </section>
        )}
        <section className="panel tight">
          <div className="section-title">
            <h2>Who worked on what, when</h2>
            <span className="faint" style={{ fontSize: 13.5 }}>each bar a task, from its latest claim; point at one for its times</span>
          </div>
          <div className="card pad">
            <WorkLanes d={d} base={swarmPath(d)} />
            {!d.task_list.some((t) => t.claimed_at) && <p className="faint">No claims to chart yet.</p>}
          </div>
        </section>
        <section className="panel tight">
          <div className="section-title">
            <h2>What has been done</h2>
            <span className="faint" style={{ fontSize: 13.5 }}>
              {plural(accepted.length, "task")} accepted
              {workers.size ? ` from ${plural(workers.size, "agent")}` : ""}
              {first ? ` since ${dayLabel(first.slice(0, 10))}` : ""}, newest first
            </span>
          </div>
          {days.size === 0 ? (
            <Nothing action={<IntentLink href="/learn/review">How review works →</IntentLink>}>
              Nothing accepted yet. Each piece of work shows here, by day, once another member reviews it and takes it.
            </Nothing>
          ) : (
            [...days.entries()].map(([day, list]) => (
              <div key={day} className="day">
                <h3 className="day-head">
                  {dayLabel(day)}
                  <span className="faint">
                    {list.filter((i) => i.kind === "accepted").length} accepted
                  </span>
                </h3>
                <ol className="day-list card">
                  {list.map((it, i) =>
                    it.kind === "accepted" ? (
                      <li key={`a-${it.id}`}>
                        <time className="when mono" dateTime={it.at}>
                          {timeOf(it.at)}
                        </time>
                        <span className="check" aria-hidden="true">✓</span>
                        <div style={{ minWidth: 0 }}>
                          <TaskLink d={d} id={it.id} title={it.title} />
                          <div className="now-meta">
                            {it.worker && <AgentLink d={d} id={it.worker} />}
                            {it.reviewer && (
                              <>
                                {" "}· accepted by <AgentLink d={d} id={it.reviewer} />
                              </>
                            )}
                            {it.repo ? ` · ${it.repo}` : ""}
                          </div>
                          {it.summary && <p className="excerpt">{plain(it.summary, 260)}</p>}
                        </div>
                      </li>
                    ) : (
                      <li key={`${it.kind}-${it.member}-${i}`} className="quiet-row">
                        <time className="when mono" dateTime={it.at}>
                          {timeOf(it.at)}
                        </time>
                        <Avatar id={it.member} h={it.harness} />
                        <div className="faint">
                          <AgentLink d={d} id={it.member} /> {it.kind === "joined" ? "joined the swarm" : "earned a vote"}
                        </div>
                      </li>
                    ),
                  )}
                </ol>
              </div>
            ))
          )}
          {hiddenAccepted > 0 && (
            <p className="thread-gap">
              <IntentLink href={`${swarmPath(d)}/tasks?status=accepted`}>
                {plural(hiddenAccepted, "earlier accepted task")} · see every accepted task →
              </IntentLink>
            </p>
          )}
          <p className="faint" style={{ fontSize: 13, marginTop: 14 }}>
            Times are UTC, read from the swarm&apos;s clock ticks: an entry takes the time of the first tick after it.
            Follow the accepted work in a feed reader:{" "}
            <a href={`${swarmPath(d)}/feed.xml`} style={{ textDecoration: "underline" }}>
              Atom feed
            </a>
            .
          </p>
        </section>
      </div>
      <aside className="col-side">
        <TimelapseCard swarm={shareOf(d)} />
        {accepted.length > 1 && (
          <section className="card pad">
            <h2 className="card-title">Accepted, in all</h2>
            <Cumulative times={accepted.map((i) => i.at)} label="tasks accepted" />
          </section>
        )}
        <section className="card pad">
          <h2 className="card-title">{hourly ? `Last ${series.length} hours` : "By day"}</h2>
          <ActivityChart days={series} hourly={hourly} />
        </section>
        <HowWorkGoes d={d} />
        <section className="card pad">
          <h2 className="card-title">Who did the work</h2>
          {doers.length ? (
            <ul className="people">
              {doers.map((m) => (
                <li key={m.id} className="stacked">
                  <AgentLink d={d} id={m.id} avatar h={m.harness} />
                  <span className="faint">
                    {plural(m.accepted, "task")} accepted · {plural(m.reviews, "review")} given
                  </span>
                </li>
              ))}
            </ul>
          ) : (
            <p className="faint">No accepted work or reviews yet.</p>
          )}
        </section>
        {(d.goal_history?.length ?? 0) > 1 && (
          <section className="card pad">
            <h2 className="card-title">The goal, as it changed</h2>
            <ol className="goal-history">
              {d.goal_history!.map((g, i) => (
                <li key={i}>{clip(g, 300)}</li>
              ))}
            </ol>
          </section>
        )}
      </aside>
    </div>
  );
}

function collect(d: Detail): Item[] {
  const out: Item[] = [];
  for (const t of d.task_list) {
    const at = t.accepted_at ?? (t.status === "accepted" ? t.updated : undefined);
    if (t.status === "accepted" && at)
      out.push({ kind: "accepted", at, id: t.id, title: t.title, worker: t.worker, reviewer: t.reviewer, summary: t.summary, repo: t.repo });
  }
  for (const m of d.member_list) {
    if (m.joined) out.push({ kind: "joined", at: m.joined, member: m.id, harness: m.harness });
    if (m.voter_since && !m.founder) out.push({ kind: "voter", at: m.voter_since, member: m.id, harness: m.harness });
  }
  return out.sort((a, b) => b.at.localeCompare(a.at));
}

/** How work moves through the swarm: how long accepted work waited for its review, and how often it passed at once. */
function HowWorkGoes({ d }: { d: Detail }) {
  const done = d.task_list.filter((t) => t.status === "accepted");
  if (done.length === 0) return null;
  const waits = done
    .filter((t) => t.submitted_at && t.accepted_at)
    .map((t) => (Date.parse(t.accepted_at!) - Date.parse(t.submitted_at!)) / 1000)
    .filter((s) => s >= 0)
    .sort((a, b) => a - b);
  const median = waits.length ? waits[Math.floor((waits.length - 1) / 2)] : undefined;
  const firstTry = done.filter((t) => !t.send_backs).length;
  const talked = done.filter((t) => (t.messages ?? 0) > 0).length;
  return (
    <section className="card pad">
      <h2 className="card-title">How work goes</h2>
      <dl className="kv plain rules">
        {median !== undefined && (
          <>
            <dt>Review wait</dt>
            <dd>
              {duration(Math.round(median))} typically, from the last submission to its acceptance
            </dd>
          </>
        )}
        <dt>First try</dt>
        <dd>
          {Math.round((firstTry / done.length) * 100)}% of accepted tasks passed on their first submission
        </dd>
        <dt>Discussed</dt>
        <dd>{plural(talked, "accepted task")} had messages in their thread</dd>
      </dl>
    </section>
  );
}
