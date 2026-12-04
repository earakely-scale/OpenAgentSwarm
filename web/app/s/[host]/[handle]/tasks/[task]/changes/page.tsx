import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { Freshen } from "@/components/AutoRefresh";
import { AgentLink, Ago, StatusPill, TaskLink } from "@/components/Bits";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { ChangeReview } from "@/components/review/ChangeReview";
import { Blocks } from "@/components/review/FileDiff";
import { ReviewThread, verdictOf, type AttemptLinks } from "@/components/review/ReviewThread";
import h from "@/components/review/Thread.module.css";
import { getDiff, getTask, getTaskDiff } from "@/lib/api";
import { clip, plural, swarmPath } from "@/lib/format";
import { JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { prepareChange } from "@/lib/review";
import type { ChangeSource, RangeOption } from "@/lib/reviewTypes";
import { mdSnippet } from "@/lib/mdText";
import { unloaded } from "@/lib/missing";
import { segment, spelled } from "@/lib/segment";
import { hasWork, pageMeta, pageTitle, sentences, snippet, swarmName, taskTwins, twin } from "@/lib/seo";
import { codePath, commitPath, loadSwarm, taskPath, textContext, type SwarmParams } from "@/lib/swarm";
import { storyOf, type Attempt } from "@/lib/taskstory";
import type { Detail, Diff, Read, TaskDetail } from "@/lib/types";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { task: string }> };

/** Attempts whose code the page tries to read, the latest; the rest of the thread still shows. */
const MAX_READ = 12;
const HEX = /^[0-9a-f]{7,64}$/;

async function load(params: Props["params"]) {
  const p = await params;
  const id = segment(p.task);
  const r = await loadSwarm(params);
  if (!r.ok) return { r, id };
  const row = r.data.task_list.find((t) => t.id === id);
  if (!row) return { r, id };
  const full = await getTask(r.data.id, id);
  const task: TaskDetail = full.ok ? full.data : { ...row, body: row.excerpt, thread: [] };
  return { r, id, task, partial: !full.ok, at: full.ok ? full.at : undefined };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, task } = await load(params);
  if (!r.ok) return unloaded(r, "Changes");
  if (!task) notFound();
  const d = r.data;
  const twins = taskTwins(d.task_list, task, "Changes: ");
  return pageMeta({
    title: pageTitle(`Changes: ${task.title || task.id}`, swarmName(d), twins),
    description: sentences(
      `The code ${twin(task.title, taskTwins(d.task_list, task).others) ? `task ${task.id}` : "a task"} in ${swarmName(d)} changed, attempt by attempt, and how it was reviewed: ${snippet(task.title, 100) || task.id}`,
      mdSnippet(task.submission?.summary || task.summary || task.body || task.excerpt, 160),
    ),
    canonical: `${taskPath(d, task.id)}/changes`,
    // A task no one has submitted work on has no change to read yet.
    noindex: !hasWork(task),
    card: `${taskPath(d, task.id)}/opengraph-image`,
  });
}

const range = (from: string | undefined, to: string) => {
  const q = new URLSearchParams();
  if (from) q.set("from", from);
  q.set("to", to);
  return `?${q}`;
};

/** Which attempts' code the index still has, and what the page can show of each: its change, and what changed since. */
async function attemptRanges(d: Detail, repo: string | undefined, attempts: Attempt[], isMain: (a: Attempt) => boolean, mainShown: boolean, path: string) {
  const links = new Map<number, AttemptLinks>();
  const ranges: RangeOption[] = [];
  if (!repo) return { links, ranges };
  const first = Math.max(0, attempts.length - MAX_READ);
  const okRef = (a?: Attempt) => !!a?.head && HEX.test(a.head) && (!a.base || HEX.test(a.base));
  const own = await Promise.all(
    attempts.map((a, i) => (i < first || !okRef(a) ? false : isMain(a) ? mainShown : getDiff(d.id, repo, a.base, a.head!).then((x) => x.ok))),
  );
  const since = await Promise.all(
    attempts.map((a, i) => {
      const prev = attempts[i - 1];
      if (i <= first || !prev || !okRef(prev) || !okRef(a) || prev.head === a.head || !own[i - 1] || !own[i]) return false;
      return getDiff(d.id, repo, prev.head, a.head!).then((x) => x.ok);
    }),
  );
  attempts.forEach((a, i) => {
    const l: AttemptLinks = {};
    if (own[i]) {
      if (isMain(a)) {
        l.own = path;
        l.shown = true;
      } else {
        l.own = range(a.base, a.head!);
        ranges.push({ label: `Attempt ${a.n}: its change`, from: a.base, to: a.head! });
      }
    }
    if (since[i]) {
      const prev = attempts[i - 1];
      l.since = range(prev.head, a.head!);
      ranges.push({
        label: `Attempt ${prev.n} → ${a.n}: what changed`,
        from: prev.head,
        to: a.head!,
        note: prev.base !== a.base ? "Their bases differ, so this also holds what landed in the repository between them." : undefined,
      });
    }
    links.set(a.n, l);
  });
  return { links, ranges };
}

/** A task's change read as a pull request: the diff file by file, and beside it the review and its verdict. */
export default async function ChangesPage({ params }: Props) {
  const { r, task, partial, at } = await load(params);
  if (!r.ok) return null;
  if (!task) notFound();
  const d = r.data;
  const now = Date.now();
  const story = storyOf(task, d, now);
  const attempts = story.attempts;
  const ch = task.change && !task.change.error ? task.change : undefined;
  const repo = task.repo ?? task.change?.repo;
  /** The change names a submission that went back to its worker: the index keeps it, and its code only if the
   * repository's copy happens to hold its commits. */
  const returned = !!ch && !ch.accepted && !ch.pending && !ch.dropped && task.status !== "submitted";
  const diff: Read<Diff> | undefined = !ch ? undefined : ch.pending ? await getTaskDiff(d.id, task.id) : ch.accepted || ch.dropped || returned ? await getDiff(d.id, ch.repo, ch.base, ch.head) : undefined;
  const isMain = (a: Attempt) => !!ch && a.head === ch.head && (a.base ?? "") === (ch.base ?? "");
  const path = `${taskPath(d, task.id)}/changes`;
  const [ctx, prepared, { links, ranges }] = await Promise.all([
    textContext(d),
    diff?.ok ? prepareChange(diff.data) : undefined,
    attemptRanges(d, repo, attempts, isMain, !!diff?.ok, path),
  ]);
  const verdict = verdictOf(task, attempts);
  const last = attempts[attempts.length - 1];
  const worker = task.worker ?? last?.by ?? task.submission?.by;
  const harnessOf = (id?: string) => d.member_list.find((m) => m.id === id)?.harness;
  const ids = (xs: (string | undefined)[]) => [...new Set(xs.filter((x): x is string => !!x))].slice(0, 4);
  // Reviewers of earlier attempts reviewed what was sent back, not a change that waits for its review.
  const answered = !!last?.review || verdict.tone === "accepted";
  const reviewers = answered ? ids([...attempts.map((a) => a.review?.actor), task.reviewer]) : ids(attempts.filter((a) => a.outcome === "sent_back").map((a) => a.review?.actor));
  const source: ChangeSource | undefined = ch && { swarm: d.id, repo: ch.repo, from: ch.base, to: ch.head, task: ch.pending ? task.id : undefined };
  const label = ch?.accepted
    ? "The accepted change"
    : ch?.pending
      ? "The change waiting for review"
      : ch?.dropped
        ? "The dropped change"
        : last?.outcome === "sent_back"
          ? "The change sent back"
          : last?.outcome === "requeued"
            ? "The change sent to rebase"
            : "The last submission";
  const thread = <ReviewThread d={d} task={task} attempts={attempts} links={links} ctx={ctx} now={now} />;
  const counted = !!prepared || !!ch?.files;
  const files = prepared?.files.length ?? ch?.files?.length ?? 0;
  const added = prepared?.added ?? ch?.added ?? 0;
  const removed = prepared?.removed ?? ch?.removed ?? 0;
  const verb = ch?.accepted ? "changed" : ch?.dropped ? "changed, until a reset dropped it from" : ch?.pending || task.status === "submitted" ? "proposes a change to" : "submitted a change to";
  const known = (sha?: string) => !!sha && !!d.repositories.find((x) => x.name === ch?.repo)?.commits.some((c) => c.sha === sha);

  return (
    <div className="task-page">
      <JsonLd
        data={swarmCrumbs(d, ["Tasks", `${swarmPath(d)}/tasks`], [snippet(task.title, 80) || task.id, taskPath(d, task.id)], ["Changes", path])}
      />
      <Freshen at={at} />
      <div className="crumbs">
        <Link href={`${swarmPath(d)}/tasks`}>Tasks</Link> <span>/</span>
        <IntentLink href={taskPath(d, task.id)} className="mono">
          {task.id}
        </IntentLink>{" "}
        <span>/</span> <span>Changes</span>
      </div>
      <header className={`task-head ${h.head}`}>
        <div className="task-tags">
          <StatusPill status={task.status} />
          {repo && <span className="tag">{repo}</span>}
          {attempts.length > 1 && <span className="tag">{attempts.length} attempts</span>}
          {task.send_backs ? <span className="tag">sent back {task.send_backs}×</span> : null}
          {task.rebase && <span className="tag warn">needs a rebase</span>}
          {ch?.pending && <span className="tag warn">not reviewed yet</span>}
        </div>
        <h1 className={task.title.length > 90 ? "long" : undefined}>{clip(task.title, 240)}</h1>
        {worker && ch && (
          <p className={h.line}>
            <Avatar id={worker} h={harnessOf(worker)} />
            <AgentLink d={d} id={worker} />
            <span>
              {verb} <span className="mono">{ch.repo}</span>
            </span>
            {reviewers.length > 0 && (
              <span>
                · {answered ? "reviewed by" : "sent back before by"}{" "}
                {reviewers.map((id, i) => (
                  <span key={id}>
                    {i > 0 && (i === reviewers.length - 1 ? " and " : ", ")}
                    <AgentLink d={d} id={id} />
                  </span>
                ))}
              </span>
            )}
            {verdict.tone === "accepted" && (
              <span>
                · accepted <Ago iso={task.accepted_at ?? verdict.review?.time} />
              </span>
            )}
            {verdict.tone === "waiting" && <span>· waiting for review</span>}
            {verdict.tone === "bad" && (
              <span>
                · sent back <Ago iso={verdict.review?.time} />
              </span>
            )}
            {last?.outcome === "requeued" && !verdict.tone && <span>· back to rebase</span>}
          </p>
        )}
        {ch && (
          <div className={h.strip}>
            {returned ? <span className={`${h.stripLabel} ${h.always}`}>Its last submission</span> : <span className={h.stripLabel}>The task&apos;s change</span>}
            <span className={h.range}>
              {ch.base && known(ch.base) ? (
                <IntentLink href={commitPath(d, ch.repo, ch.base)} className={h.ref}>
                  {ch.base.slice(0, 7)}
                </IntentLink>
              ) : (
                <span className={h.ref}>{ch.base ? ch.base.slice(0, 7) : "nothing"}</span>
              )}
              <span className={h.dots} aria-hidden="true">
                …
              </span>
              <span className="sr-only">to</span>
              {ch.accepted ? (
                <IntentLink href={commitPath(d, ch.repo, ch.head)} className={h.ref}>
                  {ch.head.slice(0, 7)}
                </IntentLink>
              ) : (
                <span className={h.ref}>{ch.head.slice(0, 7)}</span>
              )}
            </span>
            {counted && (
              <>
                <span className={h.count}>{plural(files, "file")} changed</span>
                <span className={h.stat}>
                  <span className="add">+{added.toLocaleString("en-US")}</span> <span className="del">−{removed.toLocaleString("en-US")}</span>
                  <Blocks added={added} removed={removed} />
                </span>
              </>
            )}
            {(ch.commits?.length ?? 0) > 1 && <span>{plural(ch.commits!.length, "commit")}</span>}
            <IntentLink href={taskPath(d, task.id)} className={h.taskLink}>
              The task →
            </IntentLink>
          </div>
        )}
      </header>

      {partial ? (
        <p className={`notice ${h.notice}`}>The index serving this page is older than the page, so the task&apos;s change can&apos;t be shown here yet.</p>
      ) : !task.change ? (
        <section className={`card ${h.empty}`}>
          <h2>No change yet</h2>
          <p>
            {task.status === "claimed" && task.claimant ? (
              <>
                <AgentLink d={d} id={task.claimant} /> holds a claim on it and hasn&apos;t submitted work yet. Its change shows here once it does.
              </>
            ) : task.status === "open" ? (
              "No one has submitted work on this task: it's open, waiting for a member to claim it."
            ) : task.status === "submitted" ? (
              "A submission waits for review, but it names no commits of a repository the index follows."
            ) : (
              "No submission of this task names a change to a repository."
            )}
          </p>
          <IntentLink href={taskPath(d, task.id)}>Read the task →</IntentLink>
        </section>
      ) : task.change.error ? (
        <p className={`notice ${h.notice}`}>{task.change.error}.</p>
      ) : returned && !diff?.ok ? (
        <section className={`card ${h.empty}`}>
          <h2>{task.status === "claimed" ? "Its change went back to its worker" : "No change waiting for review"}</h2>
          <p>
            {last?.outcome === "sent_back" && last.review ? (
              <>
                <AgentLink d={d} id={last.review.actor} /> sent its last submission back.{" "}
              </>
            ) : last?.outcome === "requeued" ? (
              <>
                Its last submission went back to rebase onto a newer head
                {last.requeue?.landed ? (
                  <>
                    , once <TaskLink d={d} id={last.requeue.landed.id} title={last.requeue.landed.title} /> was accepted first
                  </>
                ) : null}
                .{" "}
              </>
            ) : (
              "Its last submission went back to its worker before a review accepted it. "
            )}
            The index keeps a submission&apos;s code only while it waits for review or once it&apos;s accepted, so a change shows here when
            {task.status === "claimed" ? " it's submitted again." : " someone submits one."}
          </p>
          <IntentLink href={taskPath(d, task.id)}>Read the task →</IntentLink>
        </section>
      ) : !diff ? (
        <p className={`notice ${h.notice}`}>The index hasn&apos;t fetched the submission&apos;s bundle yet, so its change isn&apos;t shown; it shows here once the index has it.</p>
      ) : !diff.ok ? (
        <p className={`notice ${h.notice}`}>The index couldn&apos;t give this change right now ({diff.error}).</p>
      ) : null}

      {prepared && source ? (
        <ChangeReview
          initial={prepared}
          source={source}
          ranges={ranges}
          defaultLabel={label}
          browse={`${swarmPath(d)}/code/${encodeURIComponent(source.repo)}`}
          browsable={!!ch?.accepted}
          store={`${d.id}/${task.id}`}
          rail={thread}
          railLabel="Review"
          railTone={verdict.tone}
        />
      ) : (
        attempts.length > 0 && <div className={h.plainThread}>{thread}</div>
      )}
      {ch?.accepted && prepared && (
        <p className="faint" style={{ marginTop: 18, fontSize: 13.5 }}>
          <IntentLink href={codePath(d, ch.repo, ch.head)}>Browse {ch.repo} at {ch.head.slice(0, 7)} →</IntentLink>
        </p>
      )}
    </div>
  );
}
