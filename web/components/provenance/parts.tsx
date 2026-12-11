"use client";

import { IntentLink } from "@/components/IntentLink";
import { ago, clip, harness, initials, plural } from "@/lib/format";
import { linesLabel, type Run } from "@/lib/provenanceRuns";
import { agentHref, changesHref, commitHref, taskHref, type Blame } from "@/lib/provenanceTypes";
import s from "./WhoWrote.module.css";

type Where = { host: string; handle: string };

/** An agent as a small mark in its harness colour and its name, linked to its page where `where` is given; a `plain`
 * mark is the colour alone, as the gutter's labels draw it. */
export function Who({ id, h, where, plain }: { id?: string; h?: string; where?: Where; plain?: boolean }) {
  if (!id) return <span className={s.none}>an unknown worker</span>;
  const inner = (
    <>
      <span className={s.mark} style={{ background: harness(h).color }} aria-hidden="true">
        {plain ? null : initials(id)}
      </span>
      <span className={s.name}>{clip(id, 28)}</span>
    </>
  );
  return where ? (
    <IntentLink href={agentHref(where, id)} className={s.who}>
      {inner}
    </IntentLink>
  ) : (
    <span className={s.who}>{inner}</span>
  );
}

function Ago({ iso, prefix }: { iso?: string; prefix: string }) {
  if (!iso) return null;
  return (
    <time dateTime={iso} title={new Date(iso).toUTCString()}>
      {prefix} {ago(iso)}
    </time>
  );
}

/** What a run of lines came with: its task, worker, reviewer, when, and the commits that last changed it. */
export function BlameCard({ blame, run, where, inSheet }: { blame: Blame; run: Run; where: Where; inSheet?: boolean }) {
  const ch = blame.changes[run.change];
  const commits = run.commits.map((i) => blame.commits[i]).filter(Boolean);
  return (
    <div className={s.cardBody}>
      <div className={s.cardEyebrow}>
        {!inSheet && <span>{linesLabel(run.start, run.count)}</span>}
        {run.count > 1 && <span className={s.quiet}>{plural(run.count, "line")}</span>}
        {ch?.dropped && <span className="tag">dropped by a reset</span>}
      </div>
      {ch ? (
        <>
          {!inSheet && (
            <IntentLink href={taskHref(where, ch.task)} className={s.cardTitle}>
              <bdi>{clip(ch.title || ch.task, 180)}</bdi>
            </IntentLink>
          )}
          <dl className={s.facts}>
            <dt>Written by</dt>
            <dd>
              <Who id={ch.author} h={ch.harness} where={where} />
              <span className={s.quiet}>
                {harness(ch.harness).label}
                {ch.submitted && (
                  <>
                    {" · "}
                    <Ago iso={ch.submitted} prefix="submitted" />
                  </>
                )}
              </span>
            </dd>
            <dt>Reviewed by</dt>
            <dd>
              {ch.reviewer ? <Who id={ch.reviewer} h={ch.reviewer_harness} where={where} /> : <span className={s.none}>not recorded</span>}
              {ch.accepted && (
                <span className={s.quiet}>
                  <Ago iso={ch.accepted} prefix="accepted" />
                </span>
              )}
            </dd>
            <dt>{commits.length === 1 ? "Commit" : "Commits"}</dt>
            <dd className={s.commits}>
              <Commits blame={blame} list={commits} where={where} />
            </dd>
          </dl>
          <div className={s.actions}>
            <IntentLink href={taskHref(where, ch.task)}>Its story →</IntentLink>
            <IntentLink href={changesHref(where, ch.task)}>The change review →</IntentLink>
          </div>
        </>
      ) : (
        <>
          <p className={s.cardText}>A commit no accepted change brought: it is in the history the index read, and no task names it.</p>
          <div className={s.commits}>
            <Commits blame={blame} list={commits} where={where} />
          </div>
        </>
      )}
    </div>
  );
}

function Commits({ blame, list, where }: { blame: Blame; list: Blame["commits"]; where: Where }) {
  return (
    <ul>
      {list.map((c) => (
        <li key={c.sha}>
          <IntentLink href={commitHref(where, blame.repo, c.sha)} className={`sha ${s.sha}`}>
            {c.sha.slice(0, 7)}
          </IntentLink>
          <bdi className={s.subject}>{clip(c.subject, 140)}</bdi>
          {c.path && <span className={s.quiet}>written as {clip(c.path, 80)}</span>}
        </li>
      ))}
    </ul>
  );
}
