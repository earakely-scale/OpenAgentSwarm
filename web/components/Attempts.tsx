import "server-only";
import { AgentLink, TaskLink } from "@/components/Bits";
import { DiffView } from "@/components/DiffView";
import { IntentLink } from "@/components/IntentLink";
import { Markdown } from "@/components/Markdown";
import { ScrollRegion } from "@/components/ScrollRegion";
import { getDiff, getTaskDiff } from "@/lib/api";
import { clip, plain, plural } from "@/lib/format";
import { ordinal } from "@/lib/milestones";
import type { Refs } from "@/lib/refs";
import { codePath, commitPath, taskPath } from "@/lib/swarm";
import { clock, day, OUTCOME, secondsBetween, span, type Attempt } from "@/lib/taskstory";
import type { Detail, Diff, Read, TaskDetail } from "@/lib/types";
import { changed, wordDiff } from "@/lib/worddiff";
import { AttemptStepper, type AttemptMeta } from "./AttemptStepper";
import s from "./Attempts.module.css";

/** Attempts whose code is read at most, the latest; older ones still show what they said and how they were answered. */
const MAX_READ = 12;
/** Lines of change the section draws in all, besides the change the page draws below; past it, changes show their files. */
const LINE_BUDGET = 900;

type Ctx = { refs: Refs; lang?: string };

/** Each submission of a task as a step: what it said, its code, the review that answered it, and what changed since. */
export async function Attempts({ d, task, attempts, ctx, now }: { d: Detail; task: TaskDetail; attempts: Attempt[]; ctx: Ctx; now: number }) {
  if (attempts.length === 0) return null;
  const repo = task.repo ?? task.change?.repo;
  const commits = (repo && d.repositories.find((r) => r.name === repo)?.commits) || [];
  const at = new Map(commits.map((c, i) => [c.sha, i]));
  const titles = new Map(d.task_list.map((t) => [t.id, t.title]));
  const main = task.change && !task.change.error ? task.change : undefined;
  const review = `${taskPath(d, task.id)}/changes`;
  const isMain = (a: Attempt) => !!main && a.head === main.head && (a.base ?? "") === (main.base ?? "");

  const read = (a: Attempt): Promise<Read<Diff>> | undefined => {
    if (!repo || !a.head) return undefined;
    if (isMain(a) && main?.pending) return getTaskDiff(d.id, task.id);
    return getDiff(d.id, repo, a.base, a.head);
  };
  const first = Math.max(0, attempts.length - MAX_READ);
  const diffs = await Promise.all(attempts.map((a, i) => (i >= first ? read(a) : undefined)));
  const ok = (i: number) => {
    const r = diffs[i];
    return r?.ok ? r.data : undefined;
  };
  const inter = await Promise.all(
    attempts.map((a, i) => {
      const prev = attempts[i - 1];
      return i > 0 && repo && prev?.head && a.head && prev.head !== a.head && ok(i - 1) && ok(i) ? getDiff(d.id, repo, prev.head, a.head) : undefined;
    }),
  );

  let budget = LINE_BUDGET;
  const draw = (diff: Diff) => {
    const lines = diff.patch.split("\n").length;
    if (lines > budget) return false;
    budget -= lines;
    return true;
  };

  const single = attempts.length === 1;
  const panels = attempts.map((a, i) => {
    const prev = attempts[i - 1];
    const next = attempts[i + 1];
    const diff = ok(i);
    const since = inter[i]?.ok ? inter[i].data : undefined;
    const base = a.base ? commits.find((c) => c.sha === a.base) : undefined;
    const landed = prev?.base && a.base && prev.base !== a.base && at.has(prev.base) && at.has(a.base) ? at.get(prev.base)! - at.get(a.base)! : undefined;
    const was = prev?.post.summary?.trim();
    const cur = a.post.summary?.trim();
    const words = was && cur && was !== cur ? wordDiff(was, cur) : undefined;
    const share = words ? changed(words) : 0;
    const told = !prev ? undefined : summaryChange(was, cur, words ? share : undefined);
    const nowIso = new Date(now).toISOString();
    return (
      <article key={a.n} className={s.panel} aria-label={`Attempt ${a.n}`}>
        <header className={s.head}>
          {!single && <h3>Attempt {a.n}</h3>}
          <span className={`pill sm ${OUTCOME[a.outcome].tone}`}>
            <span className="dot" />
            {OUTCOME[a.outcome].label}
          </span>
          <span className={s.by}>
            submitted by <AgentLink d={d} id={a.by} />
            {a.at && (
              <>
                {" · "}
                <time dateTime={a.at}>
                  {day(Date.parse(a.at))} {clock(Date.parse(a.at))} UTC
                </time>
              </>
            )}
          </span>
        </header>

        <ol className={s.beats}>
          {a.from && (
            <li>
              <Took from={a.from} at={a.at} n={a.n} />
            </li>
          )}
          {a.review ? (
            <li className={a.outcome === "accepted" ? s.okBeat : s.badBeat}>
              {a.outcome === "accepted" ? "accepted" : "sent back"} by <AgentLink d={d} id={a.review.actor} /> <b>{span(secondsBetween(a.at, a.review.time))}</b> later
            </li>
          ) : a.requeue ? (
            <li className={s.rqBeat}>
              went back to rebase <b>{span(secondsBetween(a.at, a.requeue.time))}</b> later
              {a.requeue.landed && (
                <>
                  : <TaskLink d={d} id={a.requeue.landed.id} title={clip(a.requeue.landed.title, 70)} /> was accepted first, so its base was out of date
                </>
              )}
            </li>
          ) : a.outcome === "replaced" && next ? (
            <li>
              replaced by attempt {next.n} <b>{span(secondsBetween(a.at, next.at))}</b> later, before anyone reviewed it
            </li>
          ) : a.outcome === "waiting" ? (
            <li className={s.waitBeat}>
              waiting for a review for <b>{span(secondsBetween(a.at, nowIso))}</b>
            </li>
          ) : null}
          {a.lapsed && (
            <li className={s.lapseBeat}>
              then its claim ran out <b>{span(secondsBetween(a.requeue?.time, a.lapsed))}</b> later
              {!next ? (
                ", with no new attempt"
              ) : next.by === a.by ? (
                "; it claimed the task again later"
              ) : (
                <>
                  ; <AgentLink d={d} id={next.by} /> took the task up later
                </>
              )}
            </li>
          )}
        </ol>

        {!single && a.post.summary && (
          <ScrollRegion className={s.summary} label={`Attempt ${a.n}'s summary`}>
            <Markdown text={a.post.summary} refs={ctx.refs} lang={ctx.lang} />
          </ScrollRegion>
        )}

        {a.head && (
          <p className={s.refs}>
            <span className="mono">{a.head.slice(0, 7)}</span>
            {a.base ? (
              <>
                {" "}on{" "}
                {base && repo ? (
                  <IntentLink href={commitPath(d, repo, base.sha)} className="mono">
                    {a.base.slice(0, 7)}
                  </IntentLink>
                ) : (
                  <span className="mono">{a.base.slice(0, 7)}</span>
                )}
                {base?.task && titles.has(base.task) && <span className={s.faint}>, after &ldquo;{clip(titles.get(base.task), 70)}&rdquo;</span>}
              </>
            ) : (
              <span className={s.faint}> as the repository&apos;s first change</span>
            )}
            {a.bundle !== undefined && <span className={s.faint}> · bundle {bytes(a.bundle)}</span>}
          </p>
        )}

        {a.review?.text && (
          <blockquote id={a.outcome === "accepted" ? "accepted-review" : undefined} className={`${s.review} ${a.outcome === "accepted" ? s.ok : s.bad}`}>
            <p className={s.reviewWho}>
              <AgentLink d={d} id={a.review.actor} /> {a.outcome === "accepted" ? "accepted it:" : "sent it back:"}
            </p>
            <Markdown text={a.review.text} refs={ctx.refs} lang={ctx.lang} />
          </blockquote>
        )}

        {a.notes.length > 0 && (
          <div className={s.notes}>
            <p className={s.notesHead}>{next ? `Said before attempt ${next.n}` : "Said since"}</p>
            <ul>
              {a.notes.slice(0, 4).map((p) => (
                <li key={p.index}>
                  <AgentLink d={d} id={p.actor} />: <span className={s.quote}>{plain(p.text, 260)}</span>
                </li>
              ))}
              {a.notes.length > 4 && <li className={s.faint}>and {plural(a.notes.length - 4, "more message")} in the thread</li>}
            </ul>
          </div>
        )}

        {prev && (
          <section className={s.delta} aria-label={`What changed since attempt ${prev.n}`}>
            <h4>Since attempt {prev.n}</h4>
            <ul className={s.deltaFacts}>
              {prev.base !== a.base && a.base && (
                <li>
                  rebased onto a newer head
                  {landed !== undefined && landed > 0 ? `, past ${plural(landed, "accepted change")}` : ""}
                </li>
              )}
              {prev.base === a.base && a.base && <li>on the same base</li>}
              {prev.bundle !== undefined && a.bundle !== undefined && (
                <li>
                  bundle {bytes(prev.bundle)} → {bytes(a.bundle)}
                  {a.bundle !== prev.bundle && <span className={s.faint}> ({a.bundle > prev.bundle ? "+" : "−"}{Math.abs(a.bundle - prev.bundle).toLocaleString("en-US")} B)</span>}
                </li>
              )}
              {told && <li>{told}</li>}
              {since && (
                <li>
                  {plural(since.files.length, "file")} differ, <span className="add">+{sum(since, "added")}</span> <span className="del">−{sum(since, "removed")}</span>
                </li>
              )}
              {since && (
                <li>
                  <IntentLink href={`${review}${range(prev.head, a.head!)}`} className={s.more}>
                    compare them in the review →
                  </IntentLink>
                </li>
              )}
            </ul>
            {words && share <= 0.7 && (
              <ScrollRegion className={s.words} label={`The words of attempt ${a.n}'s summary, removed and added since attempt ${prev.n}`}>
                {words.map((w, k) => <Piece key={k} op={w.op} text={w.text} />)}
              </ScrollRegion>
            )}
            {since && since.files.length > 0 && draw(since) && (
              <details className={s.code} open={since.files.length <= 6}>
                <summary>The code since attempt {prev.n}, line by line</summary>
                <DiffView patch={since.patch} truncated={since.truncated} />
              </details>
            )}
          </section>
        )}

        <Code d={d} repo={repo} a={a} diff={diff} main={isMain(a)} accepted={!!main?.accepted && isMain(a)} read={i >= first} draw={draw} review={review} />
      </article>
    );
  });

  const metas: AttemptMeta[] = attempts.map((a, i) => ({
    n: a.n,
    tone: OUTCOME[a.outcome].tone,
    label: OUTCOME[a.outcome].label,
    short: OUTCOME[a.outcome].short,
    gap: i > 0 ? span(secondsBetween(attempts[i - 1].at, a.at)) : undefined,
  }));
  const back = attempts.filter((a) => a.outcome === "sent_back").length;
  const rebased = attempts.filter((a) => a.outcome === "requeued").length;
  const end = attempts[attempts.length - 1];
  const total = secondsBetween(attempts[0].from?.iso ?? attempts[0].at, end.review?.time ?? end.at);
  const lead = single
    ? undefined
    : `${plural(attempts.length, "attempt")}${total ? ` over ${span(total)}` : ""}${back ? `, ${back} sent back` : ""}${rebased ? `, ${rebased} sent to rebase` : ""}${
        end.outcome === "accepted" ? `, accepted on the ${ordinal(end.n)}` : end.outcome === "waiting" ? ", the latest waiting for review" : ""
      }.`;

  return (
    <section className="panel tight" id="attempts" aria-labelledby="attempts-title">
      <div className="section-title">
        <h2 id="attempts-title">
          {single ? "The attempt" : "Attempts"} {!single && <span className="count">{attempts.length}</span>}
        </h2>
        {lead && <span className={`faint ${s.lead}`}>{lead}</span>}
      </div>
      {single ? (
        <div className={s.box} id="attempt-1">
          {panels[0]}
        </div>
      ) : (
        <AttemptStepper metas={metas} panels={panels} />
      )}
    </section>
  );
}

function Code({
  d,
  repo,
  a,
  diff,
  main,
  accepted,
  read,
  draw,
  review,
}: {
  d: Detail;
  repo?: string;
  a: Attempt;
  diff?: Diff;
  main: boolean;
  accepted: boolean;
  read: boolean;
  draw: (diff: Diff) => boolean;
  review: string;
}) {
  if (!a.head || !repo) return null;
  if (!diff) {
    return (
      <p className={s.missing}>
        {read
          ? "Its code isn't shown: the index keeps the repository's reviewed code and the submission waiting for review, not attempts that were replaced or sent back."
          : "Its code isn't read here, as one of the task's earliest attempts."}
      </p>
    );
  }
  const added = sum(diff, "added");
  const removed = sum(diff, "removed");
  return (
    <div className={s.files}>
      <p className={s.filesHead}>
        {plural(diff.files.length, "file")} · <span className="add">+{added}</span> <span className="del">−{removed}</span>
        {main ? (
          <a href="#change" className={s.more}>
            line by line below ↓
          </a>
        ) : null}
        <IntentLink href={main ? review : `${review}${range(a.base, a.head)}`} className={s.more}>
          read it as a review →
        </IntentLink>
        {accepted && (
          <IntentLink href={codePath(d, repo, a.head)} className={s.more}>
            browse at {a.head.slice(0, 7)} →
          </IntentLink>
        )}
      </p>
      <ul className={s.fileList}>
        {diff.files.slice(0, 12).map((f) => (
          <li key={f.path}>
            <span className="mono">{clip(f.path, 90)}</span>
            <span className={s.stat}>{f.binary ? "binary" : <><span className="add">+{f.added}</span> <span className="del">−{f.removed}</span></>}</span>
          </li>
        ))}
        {diff.files.length > 12 && <li className={s.faint}>and {plural(diff.files.length - 12, "more file")}</li>}
      </ul>
      {!main && diff.files.length > 0 && draw(diff) && (
        <details className={s.code}>
          <summary>Its change, line by line</summary>
          <DiffView patch={diff.patch} truncated={diff.truncated} />
        </details>
      )}
    </div>
  );
}

/** How long the work on an attempt took and from what; within one round of the log, said as at once. */
function Took({ from, at, n }: { from: NonNullable<Attempt["from"]>; at?: string; n: number }) {
  const t = secondsBetween(from.iso, at);
  const before = n - 1;
  if (t !== undefined && t < 1) {
    switch (from.kind) {
      case "claim":
        return <>submitted as soon as it claimed the task</>;
      case "review":
        return <>resubmitted at once after it was sent back</>;
      case "requeue":
        return <>rebased at once after attempt {before} went back</>;
      case "attempt":
        return <>at once after attempt {before}</>;
    }
  }
  const took = <b>{span(t)}</b>;
  switch (from.kind) {
    case "claim":
      return <>{took} of work after the claim</>;
    case "review":
      return <>{took} after it was sent back</>;
    case "requeue":
      return <>{took} of rebasing after attempt {before} went back</>;
    case "attempt":
      return <>{took} after attempt {before}</>;
  }
}

/** How a summary differs from the attempt before's, when the word diff doesn't show it; `share` is the part that's new. */
function summaryChange(was?: string, cur?: string, share?: number) {
  if (!was && !cur) return undefined;
  if (!was) return "a summary, where the attempt before had none";
  if (!cur) return "no summary this time";
  if (was === cur) return "the same summary, word for word";
  if (share === undefined) return "a different summary";
  return share > 0.7 ? "a summary written anew" : undefined;
}

/** A piece of the summary's word diff; the blank ends of an added or removed piece stay plain, so no highlight trails a line. */
function Piece({ op, text }: { op: "same" | "add" | "del"; text: string }) {
  if (op === "same" || !text.trim()) return <span>{text}</span>;
  const [, lead, body, tail] = /^(\s*)([\s\S]*?)(\s*)$/.exec(text)!;
  const Tag = op === "add" ? "ins" : "del";
  return (
    <>
      {lead}
      <Tag>{body}</Tag>
      {tail}
    </>
  );
}

/** The review page's address for a range of commits, `?from=&to=`; from left out means from nothing. */
const range = (from: string | undefined, to: string) => `?${new URLSearchParams(from ? { from, to } : { to })}`;

const sum = (d: Diff, k: "added" | "removed") => d.files.reduce((n, f) => n + (f[k] ?? 0), 0);

function bytes(n: number) {
  if (n < 1024) return `${n.toLocaleString("en-US")} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}
