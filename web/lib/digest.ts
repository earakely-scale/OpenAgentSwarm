/**
 * A day's or a week's report of a swarm, told from its log: the work accepted and who did it, the numbers against the
 * span before, and what the span left waiting. A week is its days added up, its headline a template of its own; every
 * sentence is filled from the swarm's timeline and daily history, so it says only what the log does.
 */

import type { Counts } from "./dayNumbers";
import { acts, dateLabel, DAY_MS, keyOf, startOf, type Accept, type AgentDay, type Back, type DayFacts, type Days, type Headline, type Join } from "./days";
import { plural } from "./format";
import { ordinal } from "./milestones";
import { weekBefore, weekOf, type IsoWeek } from "./isoWeek";
import type { Part } from "./narrate";
import type { Proposal } from "./types";

/** A headline of one of the span's days, which a week's report tells under its own. */
export type DayNews = Headline & { day: string };

export type Report = {
  kind: "day" | "week";
  key: string;
  start: number;
  end: number;
  /** Today, or this week: still under way. */
  current: boolean;
  /** The swarm's days in the span. */
  days: DayFacts[];
  counts: Counts;
  accepts: Accept[];
  backs: Back[];
  joins: Join[];
  proposals: Proposal[];
  plans: DayFacts["plans"];
  agents: AgentDay[];
  headline: Headline;
  also: (Headline | DayNews)[];
  /** The span before, while the swarm lived: its key and numbers, and for a span under way, the steps it had logged by
   * the same point. */
  prev?: { key: string; counts: Counts; byNow?: Pick<Counts, "accepted" | "submitted" | "created" | "sentBack"> };
};

const zero = (): Counts => ({ created: 0, claimed: 0, submitted: 0, accepted: 0, sentBack: 0, messages: 0, agents: 0, steps: 0 });

/** The task steps logged from `from` to `to`, counted as a day's are. */
function stepsBetween(days: Days, from: number, to: number) {
  const c = { accepted: 0, submitted: 0, created: 0, sentBack: 0 };
  for (const s of days.steps) {
    if (s.at < from) continue;
    if (s.at >= to) break;
    if (s.kind === "accepted") c.accepted++;
    else if (s.kind === "submitted") c.submitted++;
    else if (s.kind === "created") c.created++;
    else if (s.kind === "sent_back") c.sentBack++;
  }
  return c;
}

/** Each agent's day added up over the span. */
function mergeAgents(list: DayFacts[]): AgentDay[] {
  const by = new Map<string, AgentDay>();
  for (const f of list)
    for (const a of f.agents) {
      const m = by.get(a.id);
      if (!m) by.set(a.id, { ...a });
      else for (const k of ["claimed", "submitted", "accepted", "reviews", "posted", "messages"] as const) m[k] += a[k];
    }
  return [...by.values()].sort((a, b) => acts(b) - acts(a) || b.accepted - a.accepted || (a.id < b.id ? -1 : 1));
}

/** A day's report: its facts as they are, and the day before's numbers. */
export function dayReport(days: Days, f: DayFacts, now: number): Report {
  const before = days.byKey.get(keyOf(f.start - DAY_MS));
  return {
    kind: "day", key: f.key, start: f.start, end: f.end, current: f.today, days: [f],
    counts: f.counts, accepts: f.accepts, backs: f.backs, joins: f.joins, proposals: f.proposals, plans: f.plans, agents: f.agents,
    headline: f.headline, also: f.also,
    prev: before && { key: before.key, counts: before.counts, ...(f.today ? { byNow: stepsBetween(days, before.start, now - DAY_MS) } : {}) },
  };
}

/** Headlines that only count what happened or tell one arrival, which a week's own headline counts already. */
const PLAIN = new Set(["accepted", "submitted", "sent-back", "created", "claimed", "talk", "quiet", "busiest-hour", "posted", "join"]);

/** A week's numbers added up from its days: the agents at work in any of them once each. */
function weekCounts(list: DayFacts[]): Counts {
  const c = zero();
  for (const f of list) for (const k of Object.keys(c) as (keyof Counts)[]) if (k !== "agents") c[k] += f.counts[k];
  c.agents = new Set(list.flatMap((f) => f.agents.filter((a) => acts(a) > 0).map((a) => a.id))).size;
  return c;
}

/** The most work accepted in any week before this one, and which. */
function bestBefore(days: Days, w: IsoWeek): { n: number; key?: string } {
  const by = new Map<string, number>();
  for (const k of days.keys) {
    const t = startOf(k);
    if (t >= w.start) break;
    const key = weekOf(t).key;
    by.set(key, (by.get(key) ?? 0) + days.byKey.get(k)!.counts.accepted);
  }
  let best: { n: number; key?: string } = { n: 0 };
  for (const [key, n] of by) if (n > best.n) best = { n, key };
  return best;
}

/** The week's own headline: the swarm's start, a record, the work accepted and who led it, or what happened instead. */
function weekHeadline(days: Days, w: IsoWeek, list: DayFacts[], c: Counts, current: boolean): Headline {
  const soFar = current ? " so far" : "";
  const acc = c.accepted;
  const workers = new Set(list.flatMap((f) => f.accepts.flatMap((a) => (a.worker ? [a.worker] : [])))).size;
  const lead = mergeAgents(list).filter((a) => a.accepted > 0).sort((a, b) => b.accepted - a.accepted || (a.id < b.id ? -1 : 1))[0];
  const led: Part[] = lead && lead.accepted > 1 && workers > 1 ? [", ", { who: lead.id }, ` leading with ${lead.accepted.toLocaleString("en-US")}`] : [];
  const from = workers > 1 ? `, from ${plural(workers, "agent")}` : "";
  const started = list.some((f) => f.first) && days.founder;
  if (started) {
    const who: Part = { who: days.founder! };
    if (acc > 0) return { kind: "start", score: 90, parts: [who, " starts the swarm, and ", plural(acc, "task"), acc === 1 ? " is" : " are", " accepted", current ? " so far" : " in its first week", from] };
    if (c.created > 0) return { kind: "start", score: 70, parts: [who, " starts the swarm, and ", plural(c.created, "task"), c.created === 1 ? " is" : " are", " posted"] };
    return { kind: "start", score: 60, parts: [who, " starts the swarm"] };
  }
  const best = bestBefore(days, w);
  if (acc >= 3 && best.key && acc > best.n)
    return { kind: "record", score: 85, parts: ["The most work accepted in a week yet: ", plural(acc, "task"), soFar, best.n > 0 ? `, up from ${best.n.toLocaleString("en-US")} in week ${Number(best.key.slice(6))}` : "", ...led] };
  if (acc === 1) {
    const only = list.flatMap((f) => f.accepts)[0];
    if (only) return { kind: "accepted", score: 44, parts: ["One task accepted", soFar, ": ", { task: only.task, title: only.title }, ...(only.worker ? [", by ", { who: only.worker }] : [])] };
  }
  if (acc > 0) return { kind: "accepted", score: 50, parts: [plural(acc, "task"), " accepted", soFar, from, ...led] };
  if (c.sentBack > 0) return { kind: "sent-back", score: 34, parts: [plural(c.sentBack, "submission"), " sent back, none accepted", current ? " yet" : ""] };
  if (c.submitted > 0) return { kind: "submitted", score: 33, parts: [plural(c.submitted, "submission"), " handed in, none accepted", current ? " yet" : ""] };
  if (c.created > 0) return { kind: "created", score: 30, parts: [plural(c.created, "new task"), " posted, none accepted", current ? " yet" : ""] };
  if (c.claimed > 0) return { kind: "claimed", score: 25, parts: [plural(c.claimed, "claim"), " taken, nothing handed in", current ? " yet" : ""] };
  if (c.messages > 0) return { kind: "talk", score: 20, parts: [plural(c.messages, "message"), soFar, ", and no task moved"] };
  return { kind: "quiet", score: 0, parts: [current ? "Nothing logged yet this week" : "A quiet week: nothing logged"] };
}

/** A week's report, or none for a week the swarm didn't live a day of. */
export function weekReport(days: Days, w: IsoWeek, now: number): Report | undefined {
  const list = w.days.flatMap((k) => days.byKey.get(k) ?? []);
  if (!list.length) return undefined;
  const current = now >= w.start && now < w.end;
  const counts = weekCounts(list);
  const headline = weekHeadline(days, w, list, counts, current);
  const news: DayNews[] = list
    .flatMap((f) => [f.headline, ...f.also].filter((h) => !PLAIN.has(h.kind) && !(h.kind === "start" && headline.kind === "start")).map((h) => ({ ...h, day: f.key })))
    .sort((a, b) => b.score - a.score || a.day.localeCompare(b.day));
  const pw = weekBefore(w);
  const before = pw.days.flatMap((k) => days.byKey.get(k) ?? []);
  return {
    kind: "week", key: w.key, start: w.start, end: w.end, current, days: list, counts,
    accepts: list.flatMap((f) => f.accepts),
    backs: list.flatMap((f) => f.backs),
    joins: list.flatMap((f) => f.joins),
    proposals: list.flatMap((f) => f.proposals),
    plans: list.flatMap((f) => f.plans),
    agents: mergeAgents(list),
    headline,
    also: news.slice(0, 4),
    prev: before.length ? { key: pw.key, counts: weekCounts(before), ...(current ? { byNow: stepsBetween(days, pw.start, now - 7 * DAY_MS) } : {}) } : undefined,
  };
}

/** The weeks of the swarm's life, newest first, each with its report. */
export function weeksOf(days: Days, now: number): { week: IsoWeek; report: Report }[] {
  if (!days.keys.length) return [];
  const out: { week: IsoWeek; report: Report }[] = [];
  for (let w = weekOf(now); w.end > startOf(days.keys[0]); w = weekBefore(w)) {
    const report = weekReport(days, w, now);
    if (report) out.push({ week: w, report });
  }
  return out;
}

/** How a result earns a place among the span's highlights: a round number or the swarm's first, an agent's first, the
 * rounds it took, a plan it finished; the newest first among equals. */
function notability(a: Accept, finished: Set<string>) {
  return (a.n === 1 ? 100 : 0) + (a.n !== undefined && ROUND.has(a.n) ? 60 : 0) + (a.firstFor ? 30 : 0) + Math.min(4, a.backs) * 12 + (finished.has(a.task) ? 25 : 0);
}

const ROUND = new Set([5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000]);

/** The span's results to tell in full: the most notable, the newest first among equals. */
export function highlightsOf(r: Report, n: number): Accept[] {
  const finished = new Set(r.plans.map((p) => p.root));
  return [...r.accepts].sort((a, b) => notability(b, finished) - notability(a, finished) || b.at - a.at).slice(0, n);
}

/** Why a highlight is one, in a few words, or nothing for one that is only among the newest. */
export function whyNotable(a: Accept, r: Report): string | undefined {
  if (a.n === 1) return "the swarm's first accepted work";
  if (a.n !== undefined && ROUND.has(a.n)) return `the ${ordinal(a.n)} accepted`;
  if (a.firstFor) return "its worker's first accepted work";
  if (r.plans.some((p) => p.root === a.task)) return "finishes a plan";
  if (a.backs >= 1) return `accepted after ${plural(a.backs, "send-back")}`;
  return undefined;
}

/** How a span names itself in a sentence: "this day", "today", "this week". */
export const spanWord = (r: Pick<Report, "kind" | "current">) => (r.kind === "day" ? (r.current ? "today" : "this day") : "this week");

/** The span before as a sentence names it: "the day before" or "the week before", with its date. */
export const prevName = (r: Report) => (r.kind === "day" ? (r.current ? "yesterday" : "the day before") : r.current ? "last week" : "the week before");

/** A time within a span as its rows show it: the hour on a day's page, the weekday and hour on a week's. */
export const stamp = (r: Pick<Report, "kind">, t: number) => (r.kind === "day" ? new Date(t).toISOString().slice(11, 16) : `${dateLabel(keyOf(t), "short").slice(0, 3)} ${new Date(t).toISOString().slice(11, 16)}`);
