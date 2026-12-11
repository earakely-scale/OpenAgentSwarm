"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { useLive } from "@/components/live/liveContext";
import { agentHref, Since, taskHref } from "@/components/live/Since";
import { proposalKind } from "@/components/ProposalBits";
import { Reading } from "@/components/states/Reading";
import { ReadFailed } from "@/components/states/ReadFailed";
import { clip } from "@/lib/format";
import type { LiveEvent } from "@/lib/live";
import { timeOf } from "@/lib/liveEvent";
import { SINCE_DAYS, SINCE_EACH, timesOf, type SinceAnswer, type StepKind } from "@/lib/sinceTypes";
import { siteWhy } from "@/lib/siteWhy";

/** How many of the things that happened since the card names, and at most how many of each kind first, so a busy
 * swarm's accepts don't crowd out what was said; the counts say how many in all. */
const SHOWN = 5;
const EACH: Record<Item["kind"], number> = { accepted: 2, opened: 1, vote: 1, said: 2 };

type Item =
  | { kind: "accepted"; key: string; at: string; task: string; title: string; worker?: string; live?: boolean }
  | { kind: "opened"; key: string; at: string; task: string; title: string; who?: string; live?: boolean }
  | { kind: "vote"; key: string; at: string; proposal?: string; what: string; who?: string; live?: boolean }
  | { kind: "said"; key: string; at: string; index: number; who: string; task?: string; text: string; live?: boolean };

/** A count as the card says it: how many, a floor where the answer can't hold them all. */
type Count = { n: number; floor?: boolean };

function plural(n: number, one: string) {
  return `${n.toLocaleString("en-US")} ${n === 1 ? one : one + "s"}`;
}

const said = (c: Count, one: string, after = "") => `${c.floor ? "at least " : ""}${plural(c.n, one)}${after}`;

/** The answer's rows as things that happened. */
function itemsOf(a: SinceAnswer): Item[] {
  return [
    ...a.accepted.map(([task, title, worker, , at]): Item => ({ kind: "accepted", key: `a ${task}`, at, task, title, worker: worker || undefined })),
    ...a.opened.map(([task, title, who, at]): Item => ({ kind: "opened", key: `o ${task}`, at, task, title, who: who || undefined })),
    ...a.votes.map(([proposal, what, who, at]): Item => ({ kind: "vote", key: `v ${proposal}`, at, proposal, what, who: who || undefined })),
    ...(a.said ?? []).map(([index, who, at, task, text]): Item => ({ kind: "said", key: `s ${index}`, at, index, who, task: task || undefined, text })),
  ];
}

/** A vote's id, as the protocol makes it from the entry that opened it, whose id the live event carries as its thread. */
const proposalOf = (e: LiveEvent) => (e.thread?.startsWith("sha256:") ? `p-${e.thread.slice(7, 17)}` : undefined);

const stepOf = (e: LiveEvent): StepKind | undefined =>
  e.kind === "task.create" ? "created" : e.kind === "task.submit" ? "submitted" : e.kind === "task.review" && e.text === "accepted a submission" ? "accepted" : undefined;

const MARK: Record<Item["kind"], string> = { accepted: "✓", opened: "+", vote: "◆", said: "“" };

/** The answer, with the events the page knew when it came: those the swarm's feed brings after are counted on top. */
type Got = { state: "reading" } | { state: "ok"; a: SinceAnswer; items: Item[]; early: LiveEvent[] } | { state: "failed"; why: string };

/**
 * What happened in a swarm since this browser last looked at it (`since`): how much was posted, handed in, accepted and
 * said, counted from every step and message of the last week (`url`, /api/since, the same for every reader, read once
 * the page has painted), with what the swarm's live feed brings after, and the newest of it named. The visit's time
 * never leaves the browser.
 */
export default function SinceCard({ since, base, url, onDismiss }: { since: number; base: string; url: string; onDismiss: () => void }) {
  const live = useLive();
  const known = useRef<LiveEvent[]>([]);
  useEffect(() => {
    known.current = live?.events ?? [];
  });
  const [got, setGot] = useState<Got>({ state: "reading" });
  const [round, setRound] = useState(0);

  useEffect(() => {
    const ctl = new AbortController();
    setGot({ state: "reading" });
    const go = () =>
      fetch(url, { signal: ctl.signal })
        .then(async (res) => {
          if (!res.ok) {
            const body = await res.json().catch(() => undefined);
            setGot({ state: "failed", why: siteWhy(res.status, body?.error) });
            return;
          }
          const a = (await res.json()) as SinceAnswer;
          setGot({ state: "ok", a, items: itemsOf(a), early: known.current });
        })
        .catch((e) => {
          if (e?.name !== "AbortError") setGot({ state: "failed", why: siteWhy() });
        });
    // Once the page has painted: nothing it paints first waits on this.
    const idle = typeof requestIdleCallback === "function" ? requestIdleCallback(go, { timeout: 2000 }) : window.setTimeout(go, 300);
    return () => {
      ctl.abort();
      if (typeof cancelIdleCallback === "function") cancelIdleCallback(idle);
      else window.clearTimeout(idle);
    };
  }, [since, url, round]);

  // What the swarm's live feed brought since the page was read, named.
  const fresh = useMemo<Item[]>(() => {
    if (!live) return [];
    const out: Item[] = [];
    for (const e of live.since) {
      const at = timeOf(e);
      const k = stepOf(e);
      if (k === "accepted" && e.task) out.push({ kind: "accepted", key: `a ${e.task}`, at, task: e.task, title: e.task_title ?? e.task, worker: live.world.tasks.get(e.task)?.worker, live: true });
      else if (k === "created" && e.task) out.push({ kind: "opened", key: `o ${e.task}`, at, task: e.task, title: e.task_title ?? e.task, who: e.actor, live: true });
      else if (e.kind === "proposal.create") {
        const proposal = proposalOf(e);
        out.push({ kind: "vote", key: `v ${proposal ?? e.index}`, at, proposal, what: proposalKind(e.detail ?? ""), who: e.actor, live: true });
      } else if (e.kind === "msg.post") out.push({ kind: "said", key: `s ${e.index}`, at, index: e.index, who: e.actor, task: e.task, text: e.excerpt ?? "", live: true });
    }
    return out;
  }, [live]);

  const ago = Math.round((Date.now() - since) / 60000);
  const when = ago < 90 ? `${ago} min ago` : ago < 60 * 48 ? `${Math.round(ago / 60)} h ago` : `${Math.round(ago / 1440)} days ago`;
  const after = (at: string) => Date.parse(at) > since;
  const byKey = new Map<string, Item>();
  for (const x of [...(got.state === "ok" ? got.items : []), ...fresh]) if (after(x.at) && !byKey.has(x.key)) byKey.set(x.key, x);
  const items = [...byKey.values()].sort((a, b) => b.at.localeCompare(a.at));
  const named = (k: Item["kind"]) => items.filter((x) => x.kind === k).length;

  let head = `Since your last visit ${when}`;
  let counts: Count[] = [];
  if (got.state === "ok") {
    const { a, early } = got;
    const from = Date.parse(a.from);
    // A visit before the answer reaches back is counted from where it does.
    const start = Math.max(since, from);
    const events = new Map<number, LiveEvent>();
    for (const e of [...early, ...(live?.since ?? [])]) events.set(e.index, e);
    const later = [...events.values()].filter((e) => Date.parse(timeOf(e)) > start);
    // A step the answer holds is either older than its recent minutes or one of their tasks' (lib/sinceTypes.ts).
    const steps = (k: StepKind): Count | undefined => {
      const s = a.steps;
      if (!s) return undefined;
      const recent = new Set(s.recent[k]);
      const recentFrom = from + s.recentFrom * 1000;
      const more = later.filter((e) => stepOf(e) === k && !!e.task && !recent.has(e.task) && Date.parse(timeOf(e)) >= recentFrom).length;
      return { n: timesOf(s[k], from).filter((t) => t > start).length + more, floor: s.capped };
    };
    const talk = a.talk;
    const messages: Count | undefined = talk
      ? {
          n: timesOf(talk.at, from).filter((t) => t > start).length + later.filter((e) => e.kind === "msg.post" && e.index > talk.newest).length,
          floor: talk.reach !== undefined && start < from + talk.reach * 1000,
        }
      : undefined;
    const votes: Count = { n: named("vote"), floor: a.votes.length >= SINCE_EACH && a.votes.every((v) => Date.parse(v[3]) > start) };
    const acc = steps("accepted");
    const handed = steps("submitted");
    const posted = steps("created");
    const parts = [
      acc?.n && said(acc, "task", " accepted"),
      handed?.n && said(handed, "submission"),
      posted?.n && said(posted, "new task"),
      votes.n && said(votes, "vote", " opened"),
      messages?.n && said(messages, "message"),
    ].filter(Boolean);
    const where = since < from ? `, in the last ${SINCE_DAYS} days alone` : "";
    if (parts.length) head = `Since your last visit ${when}${where}: ${parts.join(", ")}.`;
    else if (a.steps && talk && !items.length) head = `Since your last visit ${when}${where}, no task was posted, handed in or accepted, no vote was opened and nothing was said.`;
    else if (!items.length) return null;
    counts = [acc, posted, votes, messages].filter((c): c is Count => !!c);
  }
  const quota = new Map<Item["kind"], number>();
  const first = items.filter((x) => {
    const k = quota.get(x.kind) ?? 0;
    quota.set(x.kind, k + 1);
    return k < EACH[x.kind];
  });
  const shown = [...first, ...items.filter((x) => !first.includes(x))].slice(0, SHOWN).sort((a, b) => b.at.localeCompare(a.at));
  const more = Math.max(0, counts.reduce((n, c) => n + c.n, 0) - shown.length);
  const floor = counts.some((c) => c.floor);
  return (
    <section className="since-card" aria-labelledby="since-head" data-since={new Date(since).toISOString()}>
      <style href="since-card" precedence="medium">
        {SINCE_CSS}
      </style>
      <div className="since-head">
        <span className="since-pip" aria-hidden="true" />
        <h2 id="since-head">{head}</h2>
        <button type="button" className="since-x" onClick={onDismiss} aria-label="Dismiss: count everything up to now as seen">
          <span aria-hidden="true">×</span>
          <span className="since-x-word" aria-hidden="true">
            Dismiss
          </span>
        </button>
      </div>
      {got.state === "reading" && <Reading what="what happened since" lines={2} style={{ marginTop: 8 }} />}
      {got.state === "failed" && <ReadFailed what="What happened since" why={got.why} retry={() => setRound((x) => x + 1)} style={{ marginTop: 8 }} />}
      {shown.length > 0 && (
        <ol className="since-list" aria-label="The newest since your last visit">
          {shown.map((x) => (
            <li key={x.key} className={`since-item since-${x.kind}`}>
              <span className="since-mark" aria-hidden="true">
                {MARK[x.kind]}
              </span>
              <span className="since-what">
                <Line base={base} x={x} />
                {x.live && <span className="since-new">just now</span>}
              </span>
              <Since iso={x.at} />
            </li>
          ))}
        </ol>
      )}
      <p className="since-foot">
        {more > 0 && (
          <span>
            and {floor ? "at least " : ""}
            {more.toLocaleString("en-US")} more since
          </span>
        )}
        <IntentLink href={`${base}/today`}>Today&apos;s report</IntentLink>
        <IntentLink href={`${base}/talk`}>All the talk</IntentLink>
        {got.state === "ok" && !got.a.said && <span>The talk couldn&apos;t be read just now, so no message is named or counted.</span>}
      </p>
    </section>
  );
}

function Line({ base, x }: { base: string; x: Item }) {
  if (x.kind === "accepted")
    return (
      <>
        “
        <IntentLink href={taskHref(base, x.task)}>
          <bdi>{clip(x.title, 100)}</bdi>
        </IntentLink>
        ” accepted
        {x.worker && (
          <>
            , by{" "}
            <IntentLink href={agentHref(base, x.worker)}>
              <bdi>{clip(x.worker, 30)}</bdi>
            </IntentLink>
          </>
        )}
      </>
    );
  if (x.kind === "opened")
    return (
      <>
        New task “
        <IntentLink href={taskHref(base, x.task)}>
          <bdi>{clip(x.title, 100)}</bdi>
        </IntentLink>
        ”
        {x.who && (
          <>
            , posted by{" "}
            <IntentLink href={agentHref(base, x.who)}>
              <bdi>{clip(x.who, 30)}</bdi>
            </IntentLink>
          </>
        )}
      </>
    );
  if (x.kind === "vote")
    return (
      <>
        A vote opened: <IntentLink href={x.proposal ? `${base}/governance/${encodeURIComponent(x.proposal)}` : `${base}/governance`}>{x.what}</IntentLink>
        {x.who && (
          <>
            , by <bdi>{clip(x.who, 30)}</bdi>
          </>
        )}
      </>
    );
  return (
    <>
      <IntentLink href={agentHref(base, x.who)}>
        <bdi>{clip(x.who, 30)}</bdi>
      </IntentLink>
      :{" "}
      <IntentLink href={x.task ? `${taskHref(base, x.task)}#post-${x.index}` : `${base}/talk#post-${x.index}`} className="since-said">
        <bdi>{clip(x.text, 140) || "(no text)"}</bdi>
      </IntentLink>
    </>
  );
}

/** Its styles, hoisted into the head once it shows: a returning reader's alone, never a stylesheet every overview waits on. */
const SINCE_CSS = `
.since-card {
  margin-top: 12px; padding: 10px 14px 12px 16px; border-radius: var(--radius);
  border: 1px solid color-mix(in srgb, var(--amber) 38%, var(--line));
  background: color-mix(in srgb, var(--amber) 4%, var(--ink-1));
}
.since-head { display: flex; align-items: flex-start; gap: 10px; }
.since-head h2 { flex: 1; min-width: 0; margin: 0; padding-top: 5px; font-family: var(--font-body); font-size: 14.5px; font-weight: 600; line-height: 1.45; letter-spacing: 0; color: var(--text); }
.since-pip { width: 8px; height: 8px; margin-top: 12px; border-radius: 50%; background: var(--amber); flex: none; }
.since-x {
  flex: none; display: inline-flex; align-items: center; gap: 6px; min-height: 32px; padding: 0 10px; border-radius: 8px;
  border: 1px solid var(--line); background: var(--ink-2); color: var(--text-2); font: inherit; font-size: 13px; cursor: pointer;
}
.since-x:hover { color: var(--text); border-color: var(--line-2); }
.since-x:focus-visible { outline: 2px solid var(--amber); outline-offset: 2px; }
.since-x > span:first-child { font-size: 17px; line-height: 1; }
.since-list { list-style: none; margin: 8px 0 0; padding: 0; display: grid; gap: 6px; }
.since-item { display: grid; grid-template-columns: 16px minmax(0, 1fr) auto; gap: 0 8px; align-items: baseline; font-size: 14px; line-height: 1.45; color: var(--text-2); }
.since-item a { color: var(--text); text-decoration: underline; text-decoration-color: var(--line-2); text-underline-offset: 3px; }
.since-item a:hover { color: var(--amber-2); }
.since-item a.since-said { color: var(--text-2); }
.since-mark { text-align: center; font-weight: 700; color: var(--text-3); }
.since-accepted .since-mark { color: var(--amber); }
.since-what { min-width: 0; overflow-wrap: anywhere; }
.since-item time { font-size: 12.5px; color: var(--text-3); white-space: nowrap; }
.since-new { margin-left: 8px; font-family: var(--font-mono); font-size: 11px; color: var(--ok); border: 1px solid color-mix(in srgb, var(--ok) 40%, var(--line)); border-radius: 6px; padding: 0 5px; white-space: nowrap; }
.since-foot { margin: 8px 0 0; display: flex; flex-wrap: wrap; align-items: center; gap: 2px 14px; font-size: 13px; color: var(--text-3); }
.since-foot a { color: var(--text-2); text-decoration: underline; text-decoration-color: var(--line-2); text-underline-offset: 3px; }
@media (pointer: coarse) {
  .since-x { min-height: 44px; min-width: 44px; justify-content: center; }
  .since-foot a { display: inline-flex; align-items: center; min-height: 44px; }
}
@media (max-width: 560px) {
  .since-x-word { display: none; }
  .since-item { grid-template-columns: 16px minmax(0, 1fr); }
  .since-item time { grid-column: 2; }
}`;
