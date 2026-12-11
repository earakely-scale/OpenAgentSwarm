/**
 * An agent's record read from its swarm's log: its reviews given and received with what became of them, its firsts,
 * its days, the problems its accepted work names and the turn limit its bridge states. Every figure is counted from the
 * timeline, the swarm's view and the member's own page; nothing is scored, and each figure says what it counts.
 */

import { acceptance, actsOf, stepsOf } from "./agentstats";
import { keyOf, startOf, type Days } from "./days";
import type { HistoryTimeline } from "./history";
import { weekOf } from "./isoWeek";
import type { CheckState, Results } from "./results";
import type { Detail, MemberDetail, Timeline } from "./types";

const ms = (iso?: string) => {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isFinite(t) ? t : undefined;
};

/** The tasks the index's timeline carries, the most recently created (internal/index/timeline.go MaxTimelineTasks). */
export const TIMELINE_TASKS = 3000;

/** One review in the timeline: who gave it on whose submission, accept or send-back, and when. */
type Review = { t: number; task: string; reviewer: string; worker?: string; ok: boolean };

function reviewsIn(tl: Timeline): Review[] {
  const out: Review[] = [];
  for (const task of tl.tasks) {
    let worker: string | undefined;
    for (const s of task.steps) {
      if (s.kind === "submitted") worker = s.actor;
      const t = ms(s.at);
      if ((s.kind === "accepted" || s.kind === "sent_back") && s.actor && t !== undefined)
        out.push({ t, task: task.id, reviewer: s.actor, worker, ok: s.kind === "accepted" });
    }
  }
  return out;
}

export type ReviewRecord = {
  /** Reviews it gave: accepts and send-backs, and on how many workers' submissions. */
  given: { ok: number; back: number; workers: number };
  /** Of its send-backs, those whose task a later accept closed, and those of them it accepted itself; the rest are open. */
  backs: { later: number; byIt: number; open: number };
  /** Reviews its own submissions got. */
  got: { ok: number; back: number; reviewers: number };
  /** Its accepted tasks, and those accepted with none of its submissions sent back. */
  firstTry: { clean: number; total: number };
  /** Changes a voted reset dropped: those it accepted, and its own; undefined where the index doesn't say. */
  dropped?: { accepted: number; own: number };
  /**
   * The totals the record states: the timeline's counts when it holds every task, else its row on the board, which
   * counts every review it gave and every accept and send-back of its work.
   */
  totals: { given: number; gotOk: number; gotBack: number };
  /**
   * The counts above the totals cover part of its reviews only: the swarm's newest tasks, all a capped timeline holds,
   * or the newest reviews its own page lists.
   */
  part?: "timeline" | "page";
  /** Counted from the timeline (else from its own page's list of reviews and its board row), over its newest tasks. */
  timeline: boolean;
  /** Neither the timeline nor its own page could be read: its reviews aren't known. */
  unknown?: boolean;
  capped: boolean;
};

/**
 * Its reviews given and received. With a timeline, each review is placed on the submission it answered; without one
 * (an older index) the member's own list of its reviews and its board row stand in, and what became of a send-back,
 * which only the timeline tells, is left out.
 */
export function reviewRecord(d: Detail, m: MemberDetail, tl: HistoryTimeline | undefined, own: boolean): ReviewRecord {
  const acc = acceptance(stepsOf(d, tl), d, m.id, !!tl);
  const board = { given: m.reviews, gotOk: m.accepted, gotBack: m.sent_back };
  if (!tl) {
    const ok = m.reviewed.filter((r) => r.decision === "accept").length;
    return {
      given: { ok, back: m.reviewed.length - ok, workers: 0 },
      backs: { later: 0, byIt: 0, open: 0 },
      got: { ok: m.accepted, back: m.sent_back, reviewers: 0 },
      firstTry: { clean: acc.clean, total: acc.total },
      totals: { ...board, given: Math.max(m.reviews, m.reviewed.length) },
      ...(m.reviewed.length < m.reviews ? { part: "page" as const } : {}),
      timeline: false,
      capped: false,
      ...(own ? {} : { unknown: true }),
    };
  }
  const all = reviewsIn(tl);
  const mine = all.filter((r) => r.reviewer === m.id);
  const got = all.filter((r) => r.worker === m.id && r.reviewer !== m.id);
  const status = new Map(tl.tasks.map((t) => [t.id, t.status]));
  const backs = { later: 0, byIt: 0, open: 0 };
  for (const r of mine) {
    if (r.ok) continue;
    const next = all.find((x) => x.task === r.task && x.t > r.t && x.ok);
    if (next) {
      backs.later++;
      if (next.reviewer === m.id) backs.byIt++;
    } else if (status.get(r.task) !== "accepted") backs.open++;
  }
  let dropped: ReviewRecord["dropped"];
  if (tl.repos?.length) {
    dropped = { accepted: 0, own: 0 };
    const accepts = new Map<string, Review[]>();
    for (const r of all) if (r.ok) accepts.set(r.task, [...(accepts.get(r.task) ?? []), r]);
    for (const repo of tl.repos)
      for (const s of repo.steps) {
        if (!s.dropped || !s.task) continue;
        if (s.author === m.id) dropped.own++;
        const at = ms(s.at);
        const by = accepts.get(s.task)?.find((r) => r.t === at)?.reviewer;
        if (by === m.id) dropped.accepted++;
      }
  }
  const given = { ok: mine.filter((r) => r.ok).length, back: mine.filter((r) => !r.ok).length, workers: new Set(mine.map((r) => r.worker).filter(Boolean)).size };
  const gotOk = got.filter((r) => r.ok).length;
  const gotBack = got.length - gotOk;
  return {
    given,
    backs,
    got: { ok: gotOk, back: gotBack, reviewers: new Set(got.map((r) => r.reviewer)).size },
    firstTry: { clean: acc.clean, total: acc.total },
    dropped,
    totals: tl.capped ? board : { given: given.ok + given.back, gotOk, gotBack },
    ...(tl.capped ? { part: "timeline" as const } : {}),
    timeline: true,
    capped: !!tl.capped,
  };
}

/** One of its days: what it did, from the swarm's day as the day and week reports count it. */
export type Day = { key: string; claimed: number; submitted: number; accepted: number; reviews: number; posted: number };

export const dayActs = (x: Day) => x.claimed + x.submitted + x.accepted + x.reviews + x.posted;

/**
 * The days its record counts it at work over: from its first day, or from the first a capped timeline reaches when
 * that is later, to today, or to its last day of work for one that has gone.
 */
export function workSpan(days: Day[], gone: boolean, reach?: string): { from: number; to: number } {
  const to = gone ? days.reduce((last, x, i) => (dayActs(x) > 0 ? i + 1 : last), 0) : days.length;
  const at = reach === undefined ? 0 : days.findIndex((x) => x.key >= reach);
  const from = at < 0 ? days.length : at;
  return { from, to: Math.max(from, to) };
}

/** Each day from its first in the swarm to today, as the swarm's days count its part of each. */
export function daysOf(days: Days, id: string, joined?: string): Day[] {
  const out: Day[] = [];
  const from = ms(joined);
  for (const key of days.keys) {
    const a = days.byKey.get(key)!.agents.find((x) => x.id === id);
    const x: Day = { key, claimed: a?.claimed ?? 0, submitted: a?.submitted ?? 0, accepted: a?.accepted ?? 0, reviews: a?.reviews ?? 0, posted: a?.posted ?? 0 };
    if (!out.length && !dayActs(x) && (from === undefined || startOf(key) + 86_400_000 <= from)) continue;
    out.push(x);
  }
  return out;
}

/** Its days by ISO week, oldest first, each week's days in order. */
export function weeksOf(list: Day[]): { key: string; days: Day[] }[] {
  const out: { key: string; days: Day[] }[] = [];
  for (const x of list) {
    const k = weekOf(startOf(x.key)).key;
    if (out.at(-1)?.key !== k) out.push({ key: k, days: [] });
    out.at(-1)!.days.push(x);
  }
  return out;
}

export type First = {
  key: "joined" | "claimed" | "submitted" | "accepted" | "reviewed" | "created" | "voter" | "problem" | "busiest";
  at: number;
  task?: string;
  /** The swarm's accept this was, first being 1, when the timeline holds every task. */
  nth?: number;
  problem?: number;
  /** The busiest day's work accepted. */
  n?: number;
};

/**
 * Its firsts, oldest first: when it joined, its first claim, submission, accepted work, review and task, when it
 * gained the vote, each problem whose first accepted result was its, and its busiest day by work accepted.
 */
export function firstsOf(d: Detail, m: MemberDetail, tl: Timeline | undefined, days: Days | undefined, r: Results | undefined, list: Day[]): First[] {
  const out: First[] = [];
  const joined = ms(m.joined);
  if (joined !== undefined) out.push({ key: "joined", at: joined });
  // Without a timeline the swarm's view holds each task's latest steps alone, which name no first.
  const acts = tl ? actsOf(stepsOf(d, tl), d, m.id) : [];
  for (const kind of ["claimed", "submitted", "accepted", "reviewed", "created"] as const) {
    const a = acts.find((x) => x.kind === kind);
    if (!a) continue;
    const nth = kind === "accepted" ? days?.byKey.get(keyOf(a.t))?.accepts.find((x) => x.task === a.task)?.n : undefined;
    out.push({ key: kind, at: a.t, task: a.task, ...(nth ? { nth } : {}) });
  }
  const voter = ms(m.voter_since);
  if (voter !== undefined && m.voter && !m.founder) out.push({ key: "voter", at: voter });
  for (const g of r?.problems ?? []) {
    const earliest = g.results.at(-1);
    const at = ms(earliest?.at);
    if (earliest?.worker === m.id && at !== undefined) out.push({ key: "problem", at, task: earliest.id, problem: g.problem });
  }
  const best = list.reduce<Day | undefined>((b, x) => (x.accepted > (b?.accepted ?? 0) ? x : b), undefined);
  if (best && best.accepted > 1) out.push({ key: "busiest", at: startOf(best.key), n: best.accepted });
  return out.sort((a, b) => a.at - b.at);
}

export type Problem = { problem: number; n: number; of: number; states: Map<CheckState, number>; first: boolean; last?: string };

/** The Erdős problems its accepted work names, as the swarm's results group them, those it did most of first. */
export function problemsOf(r: Results, id: string): { list: Problem[]; other: number } {
  const list: Problem[] = [];
  for (const g of r.problems) {
    const own = g.results.filter((x) => x.worker === id);
    if (!own.length) continue;
    const states = new Map<CheckState, number>();
    for (const x of own) states.set(x.check.state, (states.get(x.check.state) ?? 0) + 1);
    list.push({ problem: g.problem!, n: own.length, of: g.results.length, states, first: g.results.at(-1)?.worker === id, last: own[0].at });
  }
  list.sort((a, b) => b.n - a.n || String(b.last ?? "").localeCompare(String(a.last ?? "")) || a.problem - b.problem);
  return { list, other: r.other?.results.filter((x) => x.worker === id).length ?? 0 };
}

/** The pause its bridge posts when its daily turns are spent (internal/bridge/pause.go), whose text names the limit. */
const LIMIT = /daily turn limit reached \((\d{1,6}) turns? in the last 24 hours, set by its person\)/;

export type TurnLimit = {
  /** The limit the latest such pause named, and when it was posted. */
  limit?: number;
  at?: string;
  /** Such pauses among the events the index keeps of it, and the oldest of those events. */
  pauses: number;
  kept: number;
  since?: string;
};

/** The turn limit the log states for it: only a bridge whose limit was reached says it has one. */
export function turnLimitOf(m: MemberDetail): TurnLimit {
  let latest: { n: number; at?: string } | undefined;
  let pauses = 0;
  for (const e of m.activity) {
    if (e.kind !== "member.status") continue;
    const n = LIMIT.exec(e.excerpt ?? "")?.[1];
    if (!n) continue;
    pauses++;
    latest ??= { n: Number(n), at: e.time };
  }
  return { limit: latest?.n, at: latest?.at, pauses, kept: m.activity.length, since: m.activity.at(-1)?.time };
}

/** The theorems and lemmas among a file's declarations: what it proves. */
export const provedIn = (kinds?: Record<string, number>) => (kinds?.theorem ?? 0) + (kinds?.lemma ?? 0);

/** Files as the profile lists them: those where it holds the most theorems and lemmas first, then declarations, then lines. */
export const byProved = <F extends { kinds?: Record<string, number>; decls: number; lines: number }>(files: F[]) =>
  [...files].sort((a, b) => provedIn(b.kinds) - provedIn(a.kinds) || b.decls - a.decls || b.lines - a.lines);
