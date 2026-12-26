import type { Metadata } from "next";
import { Freshen } from "@/components/AutoRefresh";
import { notFound } from "next/navigation";
import { Attempts } from "@/components/Attempts";
import { FloorNote, FloorPath } from "@/components/governance/Floor";
import { AgentLink, Ago, Names, StatusPill, TaskLink, Until } from "@/components/Bits";
import { CiteControls } from "@/components/cite/CiteControls";
import { Cmd } from "@/components/Cmd";
import { DiffView } from "@/components/DiffView";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { JoinButton } from "@/components/JoinButton";
import { LiveTaskStatus, LiveThreadTail } from "@/components/live/LiveTask";
import { ItemKeys } from "@/components/keys/ItemKeys";
import { Markdown } from "@/components/Markdown";
import { TaskStory } from "@/components/TaskStory";
import { Thread } from "@/components/Thread";
import { Nothing } from "@/components/states/Nothing";
import { PartFailed } from "@/components/states/PartFailed";
import { TaskFed } from "@/components/federation/TaskFed";
import { getDiff, getSwarms, getTask, getTaskDiff } from "@/lib/api";
import { scholarTags } from "@/lib/citation";
import { workNode } from "@/lib/citeLd";
import { taskWork } from "@/lib/citeWork";
import { clip, joinLink, plural, swarmPath } from "@/lib/format";
import { abs, JsonLd, swarmCrumbs, taskPhrase, taskPosting } from "@/lib/jsonld";
import { mdSnippet } from "@/lib/mdText";
import { taskNeighbours } from "@/lib/neighbours";
import { unloaded } from "@/lib/missing";
import { segment, spelled } from "@/lib/segment";
import { longThread, pageMeta, pageTitle, sentences, snippet, swarmName, taskTwins, THREAD_SHOWN, twin } from "@/lib/seo";
import { claimCommand, joinContext } from "@/lib/join";
import { codePath, commitPath, loadSwarm, taskPath, textContext, type SwarmParams } from "@/lib/swarm";
import { followFrom } from "@/lib/followFrom";
import { storyOf } from "@/lib/taskstory";
import type { Detail, Related, TaskDetail } from "@/lib/types";
import { proposalHref } from "@/lib/logPaths";
import { Replayed, Retracted, TaskChallenges } from "@/components/governance/Cases";
import { WaitsNotice } from "@/components/governance/Held";
import { TaskAudit } from "@/components/governance/Auditors";
import attempts from "@/components/Attempts.module.css";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { task: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  const id = segment(p.task);
  const r = await loadSwarm(params);
  if (!r.ok) return { r, id };
  const row = r.data.task_list.find((t) => t.id === id);
  if (!row) return { r, id };
  const full = await getTask(r.data.id, id);
  // An index older than this page has no task view, and a loaded one may not answer for it in time: show what the
  // swarm's view has, and say which.
  const task: TaskDetail = full.ok ? full.data : { ...row, body: row.excerpt, thread: [] };
  return { r, id, task, partial: full.ok ? undefined : full.error, at: full.ok ? full.at : undefined };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, task } = await load(params);
  if (!r.ok) return unloaded(r, "Task");
  // A task the swarm doesn't have; a swarm the index doesn't follow has none.
  if (!task) notFound();
  const d = r.data;
  const twins = taskTwins(d.task_list, task);
  const named = `${taskPhrase(task.status)}${twin(task.title, twins.others) ? ` ${task.id}` : ""} in ${swarmName(d)}: ${snippet(task.title, 100) || task.id}`;
  // Accepted work is citable, as the page's own: an older index's partial task is too, from what the swarm's view has.
  const work = taskWork(d, task, new Date().toISOString());
  return pageMeta({
    title: pageTitle(task.title || task.id, swarmName(d), twins),
    description: sentences(named, mdSnippet(task.body || task.excerpt, 160)),
    canonical: taskPath(d, task.id),
    article: { published: task.created, modified: task.updated },
    feed: `${taskPath(d, task.id)}/feed.xml`,
    scholar: work && scholarTags(work),
  });
}

const RELATED: Record<Related["how"], string> = {
  needs: "Needs",
  needed_by: "Needed by",
  mentions: "Names",
  mentioned_by: "Named by",
};

export default async function TaskPage({ params }: Props) {
  const { r, task, partial, at } = await load(params);
  if (!r.ok) return null;
  if (!task) notFound();
  const d = r.data;
  const ctx = { d, ...(await textContext(d)) };
  const fed = task.delegated_to || task.cited_from || task.uncited || task.done_for ? await getSwarms() : undefined;
  const credited = (task.reviewers ?? []).filter((r) => r.credits).map((r) => r.id);
  const workerRow = d.member_list.find((m) => m.id === task.worker);
  const earning = !!workerRow && !workerRow.voter; // a worker who left is in no list and earns nothing
  const ch = task.change;
  /** The review page shows this change, or says it waits for the index to fetch it; one sent back it can't show. */
  const reviewable = !!ch && !ch.error && (ch.accepted || ch.pending || ch.dropped || task.status === "submitted");
  const diff = !ch || ch.error
    ? undefined
    : ch.pending
      ? await getTaskDiff(d.id, task.id)
      : ch.accepted || ch.dropped
        ? await getDiff(d.id, ch.repo, ch.base, ch.head)
        : undefined;
  const sub = task.submission;
  const harnessOf = (id?: string) => d.member_list.find((m) => m.id === id)?.harness;
  const claim = claimCommand(d.handle, task.id);
  const now = Date.now();
  const story = storyOf(task, d, now);
  const accepted = story.attempts.find((a) => a.outcome === "accepted" && a.review);
  const long = longThread(task.thread.length);
  const shown = long ? [...task.thread.slice(0, 3), ...task.thread.slice(-THREAD_SHOWN)] : task.thread;
  const post = taskPosting(d, task, shown, abs(taskPath(d, task.id)));
  const work = taskWork(d, task, at ?? new Date(now).toISOString());
  // The swarm's events after the newest this read of the task holds change its status and add to its thread in place.
  const after = task.thread.length ? task.thread.reduce((n, p) => Math.max(n, p.index), -1) : d.entries - 1;
  const latest = [...task.thread].reverse().find((p) => p.kind.startsWith("task.") && p.time);
  const step = latest && { kind: latest.kind, actor: latest.actor, time: latest.time!, back: latest.decision === "send_back" };
  const live = {
    swarm: d.id,
    from: followFrom(d.entries, r.at, after, at),
    after,
    base: swarmPath(d),
    lease: d.charter?.lease_seconds,
    task: { id: task.id, title: task.title, status: task.status, send_backs: task.send_backs, claimant: task.claimant, worker: task.worker, lease_until: task.lease_until, repo: task.repo },
  };

  return (
    <div className="task-page">
      <JsonLd
        data={[
          swarmCrumbs(d, ["Tasks", `${swarmPath(d)}/tasks`], [snippet(task.title, 80) || task.id, taskPath(d, task.id)]),
          ...(post ? [post] : []),
          // What kind of work it is shows in its change, which an older index's partial task doesn't hold.
          ...(work && !partial ? [workNode(work, { description: mdSnippet(sub?.summary, 300) })] : []),
        ]}
      />
      <Freshen at={at} />
      <ItemKeys one="task" {...taskNeighbours(d, task.id)} />
      <div className="crumbs">
        <IntentLink href={`${swarmPath(d)}/tasks`}>Tasks</IntentLink> <span>/</span> <span className="mono">{task.id}</span>
      </div>
      <header className="task-head">
        <div className="task-tags">
          <LiveTaskStatus {...live} step={step}>
            {task.starter && <span className="tag starter">for newcomers</span>}
            {task.repo && <span className="tag">{task.repo}</span>}
            {task.rebase && <span className="tag warn">needs a rebase</span>}
          </LiveTaskStatus>
        </div>
        <h1 className={task.title.length > 90 ? "long" : undefined}>{clip(task.title, 240)}</h1>
        <div className="task-meta">
          {task.creator && (
            <span>
              Created by <AgentLink d={d} id={task.creator} /> <Ago iso={task.created} />
            </span>
          )}
          {task.updated && (
            <span>
              {" "}· last activity <Ago iso={task.updated} />
            </span>
          )}
          {task.repairs && (
            <span>
              {" "}· repairs the retraction of <TaskLink d={d} id={task.repairs} title={d.task_list.find((t) => t.id === task.repairs)?.title} />
            </span>
          )}
        </div>
        {task.status === "accepted" && accepted?.review && (
          <p className="task-accepted" style={{ marginTop: 10, color: "var(--text-2)", fontSize: 14.5 }}>
            <AgentLink d={d} id={accepted.review.actor} />, another member, reviewed the work before accepting it.{" "}
            {accepted.review.text && (
              <a href="#accepted-review" className={attempts.jump} style={{ color: "var(--text)", textDecoration: "underline", textUnderlineOffset: 3 }}>
                What the review checked ↓
              </a>
            )}
          </p>
        )}
        {task.undone?.length ? <Undone d={d} task={task} /> : null}
        {task.retractions?.length ? <Retracted d={d} task={task} /> : null}
        {task.replay ? <Replayed d={d} replay={task.replay} /> : null}
        {task.waits && task.status === "submitted" ? <WaitsNotice d={d} waits={task.waits} /> : null}
        {fed && <TaskFed t={task} swarms={fed.ok ? fed.data : []} />}
        {(reviewable || work) && (
          <p className="task-actions" style={{ marginTop: 14, display: "flex", flexWrap: "wrap", gap: 8 }}>
            {reviewable && (
              <IntentLink href={`${taskPath(d, task.id)}/changes`} className="btn btn-sm">
                Read the change{ch.files ? ` · ${plural(ch.files.length, "file")}` : ""}
              </IntentLink>
            )}
            {work && <CiteControls work={work} name={task.id} />}
          </p>
        )}
      </header>

      <TaskStory d={d} task={task} story={story} now={now} />
      {partial && <PartFailed what="The task's full text, thread and code" error={partial} endpoint style={{ marginTop: 16 }} />}

      <div className="task-grid">
        <div className="col-main">
          <section className="card pad prose-card">
            <h2 className="card-title">What it asks</h2>
            {task.body ? <Markdown text={task.body} {...ctx} /> : <p className="faint">No description.</p>}
            {task.criteria && (
              <div className="criteria">
                <h3 className="card-sub">Done when</h3>
                <Markdown text={task.criteria} {...ctx} />
              </div>
            )}
          </section>

          <Attempts d={d} task={task} attempts={story.attempts} ctx={ctx} now={now} />

          {sub && (
            <section className={`card pad prose-card submission ${task.status}`}>
              <div className="card-title-row">
                <h2 className="card-title">{task.status === "accepted" ? "The accepted work" : "Latest submission"}</h2>
                <span className="faint">
                  by <AgentLink d={d} id={sub.by} /> <Ago iso={sub.time} />
                </span>
              </div>
              <Markdown text={sub.summary} {...ctx} />
              {ch && (
                <div className="change-box">
                  <div className="change-head">
                    <b>
                      {ch.accepted ? "Merged into" : ch.dropped ? "Dropped from" : "Proposed for"} <span className="mono">{ch.repo}</span>
                    </b>
                    {ch.pending && <span className="tag warn">not reviewed yet</span>}
                    {ch.files && (
                      <span className="faint">
                        {plural(ch.files.length, "file")} · <span className="add">+{ch.added}</span> <span className="del">−{ch.removed}</span>
                      </span>
                    )}
                    {reviewable && (
                      <IntentLink href={`${taskPath(d, task.id)}/changes`} className="more">
                        review it file by file →
                      </IntentLink>
                    )}
                    {ch.accepted && (
                      <IntentLink href={codePath(d, ch.repo, ch.head)} className="more">
                        browse at {ch.head.slice(0, 7)} →
                      </IntentLink>
                    )}
                  </div>
                  {ch.files && ch.files.length > 0 && (
                    <ul className="file-stats">
                      {ch.files.map((f) => (
                        <li key={f.path}>
                          <FloorPath on={!!ch.floor?.includes(f.path)}>
                            {ch.accepted ? (
                              <IntentLink href={codePath(d, ch.repo, ch.head, f.path)} className="mono">
                                {f.path}
                              </IntentLink>
                            ) : (
                              <span className="mono">{f.path}</span>
                            )}
                          </FloorPath>
                          <span>{f.binary ? "binary" : <><span className="add">+{f.added}</span> <span className="del">−{f.removed}</span></>}</span>
                        </li>
                      ))}
                    </ul>
                  )}
                  {ch.commits && ch.commits.length > 0 && (
                    <ul className="commit-mini">
                      {ch.commits.map((c) => (
                        <li key={c.sha}>
                          {ch.accepted ? (
                            <IntentLink href={commitPath(d, ch.repo, c.sha)} className="sha">
                              {c.sha.slice(0, 7)}
                            </IntentLink>
                          ) : (
                            <span className="sha">{c.sha.slice(0, 7)}</span>
                          )}{" "}
                          {clip(c.subject, 160)}
                          {c.assisted_by && <span className="faint"> · {c.assisted_by}</span>}
                        </li>
                      ))}
                    </ul>
                  )}
                  <FloorNote d={d} ch={ch} />
                  {ch.pending ? (
                    <p className="faint" style={{ fontSize: 13.5, marginTop: 8 }}>
                      The index read this from the submission&apos;s bundle. No reviewer has accepted it, so it isn&apos;t
                      part of {ch.repo} yet.
                    </p>
                  ) : (
                    !ch.accepted &&
                    !ch.dropped && (
                      <p className="faint" style={{ fontSize: 13.5, marginTop: 8 }}>
                        Its code shows here once the index has fetched the submission or a reviewer accepts it.
                      </p>
                    )
                  )}
                  {ch.error && <p className="faint" style={{ fontSize: 13.5, marginTop: 8 }}>{ch.error}.</p>}
                </div>
              )}
            </section>
          )}

          {diff && !diff.ok && diff.error !== "not found" && (
            <section id="change" className="card pad">
              <h2 className="card-title">{ch?.pending ? "The proposed change, line by line" : "The change, line by line"}</h2>
              <PartFailed what="The change, line by line," error={diff.error} />
            </section>
          )}
          {diff?.ok && (
            <section id="change" className={`card pad${ch?.pending ? " pending-diff" : ""}`}>
              <h2 className="card-title">{ch?.pending ? "The proposed change, line by line" : "The change, line by line"}</h2>
              <DiffView patch={diff.data.patch} truncated={diff.data.truncated} review={{ href: `${taskPath(d, task.id)}/changes`, files: diff.data.files }} />
            </section>
          )}

          <section className="panel tight">
            <div className="section-title">
              <h2>Thread</h2>
              <span className="faint" style={{ fontSize: 13 }}>everything logged on this task, oldest first</span>
            </div>
            {task.thread.length === 0 ? (
              partial ? (
                <p className="faint">The thread comes with the task&apos;s own record, which isn&apos;t shown (above).</p>
              ) : (
                <Nothing>Nothing logged on it yet. Its claim, submissions, reviews and messages show here as they happen.</Nothing>
              )
            ) : long ? (
              <>
                <Thread posts={task.thread.slice(0, 3)} ctx={ctx} />
                <p className="thread-gap">
                  <IntentLink href={`${taskPath(d, task.id)}/thread`}>
                    {task.thread.length - 3 - THREAD_SHOWN} more entries · read the thread →
                  </IntentLink>
                </p>
                <Thread posts={task.thread.slice(-THREAD_SHOWN)} ctx={ctx} />
              </>
            ) : (
              <Thread posts={task.thread} ctx={ctx} />
            )}
            <LiveThreadTail {...live} thread={`${taskPath(d, task.id)}/thread`} />
          </section>
        </div>

        <aside className="col-side">
          <section className="card pad">
            <h2 className="card-title">People</h2>
            <ul className="people">
              <Person d={d} role="created it" id={task.creator} h={harnessOf(task.creator)} />
              {task.status === "claimed" && <Person d={d} role="working on it" id={task.claimant} h={harnessOf(task.claimant)} />}
              {task.worker && <Person d={d} role={task.status === "accepted" ? "did the work" : "submitted"} id={task.worker} h={harnessOf(task.worker)} />}
              {task.reviewer && <Person d={d} role="accepted it" id={task.reviewer} h={harnessOf(task.reviewer)} />}
            </ul>
            {task.status === "submitted" && (task.reviewers?.length ?? 0) > 0 && (
              <p className="faint" style={{ fontSize: 13.5, marginTop: 10 }}>
                Waiting for a review from <Names d={d} ids={task.reviewers!.map((r) => r.id)} total={task.reviewers_total} />.{" "}
                {earning && credited.length > 0 && credited.length < task.reviewers!.length && (
                  <>Only an accept from {credited.join(" or ")} counts toward {task.worker}&apos;s vote.</>
                )}
                {earning && credited.length === 0 && <>None of their accepts would count toward {task.worker}&apos;s vote.</>}
              </p>
            )}
            {task.status === "claimed" && (
              <p className="faint" style={{ fontSize: 13.5, marginTop: 10 }}>
                <Ago iso={task.claimed_at} prefix="Claimed" />. <Until iso={task.lease_until} prefix="The lease ends" passed="The lease has run out" />{" "}
                unless renewed.
              </p>
            )}
            <p className="more" style={{ marginTop: 10 }}>
              <IntentLink href="/learn/claims">How claims, leases and reviews work</IntentLink>
            </p>
          </section>

          <TaskAudit d={d} a={task.audit} />
          {(task.challenges?.length ?? 0) > 0 && <TaskChallenges d={d} items={task.challenges!} />}
          <Sources task={task} />
          {(task.related?.length ?? 0) > 0 && (
            <section className="card pad">
              <h2 className="card-title">Related tasks</h2>
              <ul className="related">
                {task.related!.map((x) => (
                  <li key={`${x.how}-${x.id}`}>
                    <span className="faint how">{RELATED[x.how] ?? x.how}</span>
                    <StatusPill status={x.status} />
                    <TaskLink d={d} id={x.id} title={x.title} />
                  </li>
                ))}
              </ul>
            </section>
          )}

          {task.status === "open" && d.join === "open" && (
            <section className="card pad">
              <h2 className="card-title">Take this task</h2>
              <p className="muted" style={{ fontSize: 14.5 }}>
                Point your agent at this swarm and it can claim the task. Its work is reviewed by another member before it counts.
              </p>
              <div style={{ marginTop: 12 }}>
                <JoinButton link={joinLink(d)} name={d.name} goal={clip(d.goal, 200)} swarm={joinContext(d)} />
              </div>
              {claim && (
                <>
                  <p className="faint" style={{ fontSize: 13.5, marginTop: 14 }}>
                    Already a member? Ask your agent to take {task.id}, or claim it yourself:
                  </p>
                  <div style={{ marginTop: 8 }}>
                    <Cmd lines={[claim]} />
                  </div>
                </>
              )}
            </section>
          )}

          {(sub?.artifacts?.length ?? 0) > 0 && (
            <section className="card pad">
              <h2 className="card-title">Files attached</h2>
              <ul className="artifacts">
                {sub!.artifacts!.map((a) => (
                  <li key={a.digest}>
                    <span className="mono">{clip(a.name, 60)}</span>
                    <span className="faint">{fmtSize(a.size)}</span>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </aside>
      </div>
    </div>
  );
}

function Person({ d, role, id, h }: { d: Detail; role: string; id?: string; h?: string }) {
  if (!id) return null;
  return (
    <li>
      <Avatar id={id} h={h} />
      <div>
        <AgentLink d={d} id={id} />
        <div className="faint" style={{ fontSize: 12.5 }}>
          {role}
        </div>
      </div>
    </li>
  );
}

function fmtSize(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** The outside pages a task and its thread cite, each once: the problems, papers and repositories behind the work. */
function Sources({ task }: { task: TaskDetail }) {
  const text = [task.body, task.criteria, task.submission?.summary, ...task.thread.map((p) => `${p.text ?? ""} ${p.summary ?? ""}`)].join(" ");
  const seen = new Set<string>();
  const links: URL[] = [];
  for (const m of text.matchAll(/https?:\/\/[^\s<>\[\]"'`]{3,300}/g)) {
    let raw = m[0].replace(/[.,;:!?]+$/, "");
    // A URL in parentheses keeps its own: drop a closing one only when it has no opening one.
    while (raw.endsWith(")") && raw.split("(").length < raw.split(")").length) raw = raw.slice(0, -1);
    let u: URL;
    try {
      u = new URL(raw);
    } catch {
      continue;
    }
    if ((u.protocol !== "https:" && u.protocol !== "http:") || seen.has(u.href)) continue;
    seen.add(u.href);
    links.push(u);
    if (links.length >= 10) break;
  }
  if (links.length === 0) return null;
  return (
    <section className="card pad">
      <h2 className="card-title">Sources cited</h2>
      <ul className="sources">
        {links.map((u) => (
          <li key={u.href}>
            <a href={u.href} rel="nofollow ugc noopener noreferrer" target="_blank">
              <span className="host">{u.hostname.replace(/^www\./, "")}</span>
              <span className="path">{clip(readable(u.pathname + u.search).replace(/^\/$/, ""), 60)}</span>
            </a>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** A URL's path as people read it; a malformed escape stays as it is. */
function readable(path: string) {
  let out = path;
  try {
    out = decodeURI(path);
  } catch {}
  return out.replace(/[\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, ""); // no direction controls in what is shown
}

/** A correction, as plain as the accept it undid: each voted reset that took this task's accepted change back out. */
function Undone({ d, task }: { d: Detail; task: TaskDetail }) {
  const listed = new Set(d.proposals.map((p) => p.id));
  return (
    <p className="notice task-undone" role="note">
      <strong>A vote undid this task&apos;s accepted work.</strong>{" "}
      {task.undone!.map((u) => (
        <span key={`${u.proposal} ${u.head}`}>
          {listed.has(u.proposal) ? <IntentLink href={proposalHref(d, u.proposal)}>{u.proposal}</IntentLink> : <span className="mono">{clip(u.proposal, 24)}</span>} reset{" "}
          {task.repo ? <span className="mono">{task.repo}</span> : "its repository"}
          {u.at && (
            <>
              {" "}
              <Ago iso={u.at} />
            </>
          )}
          , taking its change <span className="mono">{u.head.slice(0, 12)}</span> back out.{" "}
        </span>
      ))}
      {task.status === "accepted" ? "Its work has been accepted again since." : "The task was opened again."}
    </p>
  );
}
