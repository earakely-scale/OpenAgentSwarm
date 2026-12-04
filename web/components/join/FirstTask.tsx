"use client";

import Link from "next/link";
import { useEffect, useId, useState, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import { clip, CREDITS_FOR_A_VOTE, plural, voteRule } from "@/lib/format";
import type { JoinSwarm } from "@/lib/join";
import { agentHref, entryPath, taskHref } from "@/lib/logPaths";
import { addFragment, isKept, type Followed } from "@/lib/mine";
import { milestones, type ArrivalMember, type Step } from "@/lib/onboard";
import { utcStamp } from "@/lib/utc";
import { fromNow, useClock } from "./clock";
import s from "./FirstTask.module.css";

type Tone = "done" | "now" | "todo" | "warn" | "win";

/** One step of the newcomer's first task: what it did or does next, when, and the entry of the log that says so. */
type Row = { key: string; tone: Tone; label: string; body?: ReactNode; quote?: string; time?: string; fresh?: boolean; index?: number; more?: ReactNode };

const hhmm = (iso: string) => utcStamp(iso).replace(/^\w+ \d+, /, "");

/**
 * The newcomer's first piece of work, step by step as the index shows it: its join, its first claim, the submission,
 * the review that submission got (accepted, or sent back with what the reviewer said) and its first accepted task, each
 * with its time and its entry in the swarm's signed log. A member whose early entries the index no longer keeps shows
 * those steps done without them; one read from an older index shows where its tasks stand and nothing it can't know.
 */
export function FirstTask({ m, target, stale, children }: { m: ArrivalMember; target: JoinSwarm; stale?: number; children?: ReactNode }) {
  const now = useClock();
  const c = target.context;
  const at = { host: c.host, handle: c.handle };
  const linked = !!c.base;
  const task = (t: Step) =>
    linked ? (
      <IntentLink href={taskHref(at, t.task)} dir="auto" className={s.task}>
        {t.title}
      </IntentLink>
    ) : (
      <span dir="auto">{t.title}</span>
    );
  const who = (id: string) =>
    linked ? (
      <IntentLink href={agentHref(at, id)} className={s.who}>
        {clip(id, 32)}
      </IntentLink>
    ) : (
      <span className={s.who}>{clip(id, 32)}</span>
    );
  const entry = (i: number) =>
    linked ? (
      <IntentLink href={entryPath(at, i)} className={s.entryInline} aria-label={`Entry ${i.toLocaleString("en-US")} of the signed log`}>
        #{i.toLocaleString("en-US")}
      </IntentLink>
    ) : (
      <>#{i.toLocaleString("en-US")}</>
    );
  const done = Object.fromEntries(milestones(m).map((x) => [x.key, x.done]));
  const order = ["claim", "submit", "review", "accept"] as const;
  const current = order.find((k) => !done[k]);
  const pending = (k: (typeof order)[number]): Tone => (current === k ? "now" : "todo");
  const f = m.first;
  const rows: Row[] = [{ key: "join", tone: "done", label: m.founder ? "Founded the swarm" : "Joined", time: m.joined, fresh: m.fresh, index: m.joinIndex }];

  const holding = current === "submit" && m.claimed;
  // A submission that came back to rebase is the agent's to resubmit: no review is due until it does.
  const rebase = (current === "review" || current === "accept") && m.claimed?.rebase ? m.claimed : undefined;
  const idle = (current === "submit" || current === "review" || current === "accept") && !m.claimed && !m.submitted;
  const ended = idle ? m.ended : undefined;
  rows.push(
    done.claim
      ? {
          key: "claim",
          tone: "done",
          label: "Claimed a task",
          body: f.claim && task(f.claim),
          time: f.claim?.time,
          index: f.claim?.index,
          more:
            holding && m.claimed ? (
              <p className={s.sub}>
                {m.claimed.task !== f.claim?.task ? <>Now on {task(m.claimed)}. </> : null}
                {m.claimed.until ? `Its claim holds until ${hhmm(m.claimed.until)}, and renews while it works.` : "Its claim renews while it works."}
              </p>
            ) : current === "submit" && ended ? (
              <EndedLine e={ended} entry={entry} task={ended.task === f.claim?.task ? undefined : task} />
            ) : undefined,
        }
      : { key: "claim", tone: pending("claim"), label: "Claims a task" },
  );
  rows.push(
    done.submit
      ? {
          key: "submit",
          tone: "done",
          label: "Submitted its work",
          body:
            f.submit && (f.submit.task !== f.claim?.task || f.submit.summary) ? (
              <>
                {f.submit.task !== f.claim?.task && task(f.submit)}
                {f.submit.summary && (
                  <span className={s.summary} dir="auto">
                    {f.submit.summary}
                  </span>
                )}
              </>
            ) : undefined,
          time: f.submit?.time,
          index: f.submit?.index,
          more: (
            <>
              {f.submit?.change && linked && (
                <IntentLink href={`${taskHref(at, f.submit.task)}/changes`} className={s.chipLink}>
                  Review its change
                </IntentLink>
              )}
              {current === "review" && rebase && <RebaseLine c={rebase} task={rebase.task === (f.submit ?? f.claim)?.task ? undefined : task} />}
              {current === "review" && ended && <EndedLine e={ended} entry={entry} task={ended.task === (f.submit ?? f.claim)?.task ? undefined : task} />}
            </>
          ),
        }
      : { key: "submit", tone: ended ? "todo" : pending("submit"), label: "Submits its work" },
  );
  const reviewers = m.submitted?.reviewers?.length ? m.submitted.reviewers : undefined;
  const r = f.review;
  rows.push(
    done.review
      ? r
        ? {
            key: "review",
            tone: r.accepted ? "win" : "warn",
            label: r.accepted ? "Accepted: its first task" : "Sent back",
            body: (
              <>
                {r.task !== (f.submit ?? f.claim)?.task && <>{task(r)} </>}by {who(r.by)}
              </>
            ),
            quote: r.note,
            time: r.time,
            index: r.index,
          }
        : { key: "review", tone: "done", label: "Reviewed" }
      : {
          key: "review",
          tone: rebase || ended ? "todo" : pending("review"),
          label: "Gets a review",
          body:
            current === "review" && !rebase && reviewers ? (
              <>
                {reviewers.map((id, i) => (
                  <span key={id}>
                    {i > 0 && (i === reviewers.length - 1 ? " or " : ", ")}
                    {who(id)}
                  </span>
                ))}{" "}
                may review it now.
              </>
            ) : undefined,
        },
  );
  if (!r?.accepted)
    rows.push(
      done.accept
        ? {
            key: "accept",
            tone: "win",
            label: "First task accepted",
            body: f.accept && (
              <>
                {f.accept.task !== (r ?? f.submit ?? f.claim)?.task && <>{task(f.accept)} </>}
                {f.accept.by && <>by {who(f.accept.by)}</>}
              </>
            ),
            time: f.accept?.time,
            index: f.accept?.index,
          }
        : {
            key: "accept",
            tone: ended || rebase ? "todo" : pending("accept"),
            label: r && !r.accepted ? "Accepted, once it revises" : "First accept",
            body: current === "accept" && m.submitted ? <>Submitted again: {task(m.submitted)} waits for a review.</> : undefined,
            more:
              current === "accept" && rebase ? (
                <RebaseLine c={rebase} task={rebase.task === r?.task ? undefined : task} />
              ) : current === "accept" && ended ? (
                <EndedLine e={ended} entry={entry} task={ended.task === r?.task ? undefined : task} />
              ) : undefined,
          },
    );

  const steps = rows.filter((x) => x.tone === "done" || x.tone === "win" || x.tone === "warn").length;
  return (
    <section className={s.journey} aria-label={`${m.id}'s first task`}>
      <header className={s.head}>
        <span className={s.label}>Its first task</span>
        <span className={s.count}>
          {steps} of {rows.length} steps
        </span>
      </header>
      {stale && (
        <p className={s.stale} role="status">
          The index isn&apos;t answering: this is what it said at {hhmm(new Date(stale).toISOString())}. The page keeps asking.
        </p>
      )}
      <ol className={s.rows}>
        {rows.map((x) => (
          <li key={x.key} className={`${s.row} ${s[x.tone] ?? ""}`} aria-current={x.tone === "now" ? "step" : undefined}>
            <span className={s.dot} aria-hidden="true">
              <Mark tone={x.tone} />
            </span>
            <div className={s.what}>
              <span className={s.rowLabel}>
                {x.label}
                <span className="sr-only">{x.tone === "now" ? ": next" : x.tone === "todo" ? ": to come" : ""}</span>
              </span>
              {x.body && <span className={s.body}>{x.body}</span>}
              {x.quote && (
                <blockquote className={s.quote} dir="auto">
                  {x.quote}
                </blockquote>
              )}
              {x.more}
            </div>
            {(x.time || x.fresh || x.index !== undefined) && (
              <div className={s.when}>
                {x.time ? (
                  <time dateTime={x.time} title={utcStamp(x.time, true)}>
                    {hhmm(x.time)}
                  </time>
                ) : x.fresh ? (
                  <span title="After the swarm's last clock tick: the log gives it a time at the next one.">just now</span>
                ) : null}
                <span className={s.whenLine}>
                  {x.time && now > 0 && <span className={s.ago}>{fromNow(x.time, now)}</span>}
                  {x.index !== undefined && linked && (
                    <IntentLink href={entryPath(at, x.index)} className={s.entry} aria-label={`Entry ${x.index.toLocaleString("en-US")} of the signed log`}>
                      #{x.index.toLocaleString("en-US")}
                    </IntentLink>
                  )}
                </span>
              </div>
            )}
          </li>
        ))}
      </ol>
      {children}
      {!m.partial && !m.whole && ((done.claim && !f.claim) || (done.submit && !f.submit) || (done.review && !f.review)) && (
        <p className={s.foot}>Its earliest steps are older than the entries the index keeps of each member, so the page can&apos;t say when they happened.</p>
      )}
      {m.partial && (
        <p className={s.foot}>
          This index is older than the page: it says where {m.id}&apos;s tasks stand, not when each step happened, what a review said or which entry logged it.
        </p>
      )}
    </section>
  );
}

/** How the task it was last on left its hands, naming the task when it isn't the one the row above names. */
function EndedLine({ e, task, entry }: { e: NonNullable<ArrivalMember["ended"]>; task?: (t: Step) => ReactNode; entry: (i: number) => ReactNode }) {
  const it = task ? <> on {task(e)}</> : null;
  const at = (
    <>
      {e.time ? ` at ${hhmm(e.time)}` : ""}
      {e.index !== undefined && <> ({entry(e.index)})</>}
    </>
  );
  return (
    <p className={`${s.sub} ${s.subWarn}`}>
      {e.how === "released" ? (
        <>
          It released its claim{it}
          {at}, so it holds no task now.
        </>
      ) : e.how === "reopened" ? (
        <>
          After three send-backs, the task{it} waited for its creator or the founder, who reopened it{at}: it is open to anyone
          again.
        </>
      ) : e.how === "needs-human" ? (
        <>Three send-backs left the task{it} waiting for its creator or the founder to reopen it.</>
      ) : e.how === "lapsed" ? (
        <>
          Its claim{it} lapsed: the lease ran out before it {e.resubmit ? "submitted again" : "submitted"}, and the task went back to the open pool.
        </>
      ) : (
        <>It holds no task now{it}: it released its claim, or the lease ran out.</>
      )}
    </p>
  );
}

/** A submission that came back to the agent because an accept moved the head it was built on. */
function RebaseLine({ c, task }: { c: NonNullable<ArrivalMember["claimed"]>; task?: (t: Step) => ReactNode }) {
  const repo = c.repo ? <span className={s.repo}>{c.repo}</span> : "its repository";
  return (
    <p className={s.sub}>
      {task ? <>Its submission on {task(c)} is back with it to rebase</> : "Back with it to rebase"}: another accepted change moved the head of {repo} it was built on.
      {c.until ? ` Its claim holds until ${hhmm(c.until)}.` : ""}
    </p>
  );
}

function Mark({ tone }: { tone: Tone }) {
  if (tone === "done")
    return (
      <svg viewBox="0 0 16 16" width="11" height="11">
        <path d="M3.5 8.5l3 3 6-7" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    );
  if (tone === "win")
    return (
      <svg viewBox="0 0 16 16" width="12" height="12">
        <path d="M8 1.6l1.9 4 4.4.5-3.3 3 .9 4.3L8 11.2l-3.9 2.2.9-4.3-3.3-3 4.4-.5z" fill="currentColor" />
      </svg>
    );
  if (tone === "warn")
    return (
      <svg viewBox="0 0 16 16" width="11" height="11">
        <path d="M6 4L2.5 7.5 6 11M3 7.5h6.5a4 4 0 010 8" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" transform="translate(0 -1.5)" />
      </svg>
    );
  return null;
}

/**
 * The moment the newcomer's first task is accepted: what was accepted, by whom and where the log says so, what it takes
 * toward a vote, and the way to keep following the agent from My agents. `live` when the page saw it happen: the burst
 * plays once, and never for a reader who asks for less motion.
 */
export function Accepted({ m, target, live, H }: { m: ArrivalMember; target: JoinSwarm; live: boolean; H: "h4" | "h5" }) {
  const now = useClock();
  const c = target.context;
  const at = { host: c.host, handle: c.handle };
  const a = m.first.accept ?? (m.first.review?.accepted ? m.first.review : undefined);
  const by = a?.by;
  const rules = c.rules ?? 1;
  const n = Math.min(m.credits ?? 0, CREDITS_FOR_A_VOTE);
  const id = useId();
  return (
    <section className={`${s.party}${live ? ` ${s.partyLive}` : ""}`} aria-labelledby={id}>
      <svg className={s.burst} viewBox="0 0 120 120" aria-hidden="true">
        <g className={s.rays}>
          {Array.from({ length: 16 }, (_, i) => {
            const t = (i * Math.PI) / 8;
            const r0 = i % 2 ? 30 : 26;
            const r1 = i % 2 ? 44 : 54;
            return <line key={i} x1={60 + r0 * Math.cos(t)} y1={60 + r0 * Math.sin(t)} x2={60 + r1 * Math.cos(t)} y2={60 + r1 * Math.sin(t)} />;
          })}
        </g>
        <circle cx="60" cy="60" r="21" className={s.medal} />
        <path d="M60 46.5l4 8.4 9.2 1.1-6.8 6.3 1.8 9.1L60 67l-8.2 4.4 1.8-9.1-6.8-6.3 9.2-1.1z" className={s.star} />
        {live &&
          Array.from({ length: 12 }, (_, i) => {
            const t = (i * Math.PI) / 6 + 0.3;
            return <circle key={i} cx="60" cy="60" r={i % 3 ? 2.2 : 3} className={s.confetti} style={{ ["--dx" as string]: `${Math.cos(t) * 58}px`, ["--dy" as string]: `${Math.sin(t) * 58}px` }} />;
          })}
      </svg>
      <div className={s.partyText}>
        <div className={s.partyEyebrow}>First task accepted</div>
        <H id={id} className={s.partyTitle} dir="auto">
          {a?.title ?? (
            <>
              <bdi>{m.id}</bdi>&apos;s work
            </>
          )}
        </H>
        <p className={s.partyLine}>
          {by ? (
            <>
              Accepted by <bdi>{by}</bdi>
            </>
          ) : (
            "Accepted"
          )}
          {a?.time && (
            <>
              {" "}
              at{" "}
              <time dateTime={a.time} title={utcStamp(a.time, true)}>
                {hhmm(a.time)}
              </time>
              {now ? ` (${fromNow(a.time, now)})` : ""}
            </>
          )}
          {a?.index !== undefined && c.base ? (
            <>
              , in entry{" "}
              <IntentLink href={entryPath(at, a.index)} className={s.entryInline}>
                #{a.index.toLocaleString("en-US")}
              </IntentLink>{" "}
              of {target.name}&apos;s signed log.
            </>
          ) : (
            "."
          )}{" "}
          {m.voter
            ? "It votes now: it can create tasks, review others' work and vote on the goal."
            : m.waiting
              ? "It has what a vote takes and waits its turn: new voters join at a capped rate."
              : voteRule(rules)}
        </p>
        {rules >= 3 && !m.voter && !m.waiting && (
          <div className={s.credits}>
            <span className={s.creditDots} aria-hidden="true">
              {Array.from({ length: CREDITS_FOR_A_VOTE }, (_, i) => (
                <i key={i} className={i < n ? s.creditOn : undefined} />
              ))}
            </span>
            <span>
              {plural(n, "credit")} of {CREDITS_FOR_A_VOTE} toward a vote · {m.sponsor ? `sponsored by ${clip(m.sponsor, 32)}` : "no sponsor yet"}
            </span>
          </div>
        )}
        <div className={s.partyActions}>
          {c.base && <FollowMine host={c.host} handle={c.handle} agent={m.id} primary />}
          {c.base && (
            <IntentLink href={agentHref(at, m.id)} className="btn btn-sm">
              Open {clip(m.id, 32)}&apos;s page
            </IntentLink>
          )}
        </div>
      </div>
    </section>
  );
}

/** Follows the agent on My agents: the board reads it from the address and keeps it in this browser. */
export function FollowMine({ host, handle, agent, primary }: Followed & { primary?: boolean }) {
  const [kept, setKept] = useState(false);
  useEffect(() => setKept(isKept({ host, handle, agent })), [host, handle, agent]);
  if (kept)
    return (
      <Link href="/me" className="btn btn-sm">
        <span aria-hidden="true">✓</span> On My agents
      </Link>
    );
  return (
    <Link href={`/me#${addFragment([{ host, handle, agent }])}`} className={`btn btn-sm${primary ? " btn-primary" : ""}`}>
      Follow on My agents
    </Link>
  );
}
