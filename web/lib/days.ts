/**
 * A swarm's days, told from its log: each UTC day's facts, the moments that made it news and a headline chosen by
 * template from the biggest of them. Every count and name comes from the timeline and the swarm's daily history, so a
 * headline says only what the log does.
 */

import { proposalKind } from "@/components/ProposalBits";
import { clip, duration, harness, plural } from "./format";
import { milestones, ordinal } from "./milestones";
import type { Part } from "./narrate";
import { findPlans } from "./planmap";
import { withRebases } from "./rebases";
import type { Day, Member, Proposal, Task, Timeline } from "./types";

export const DAY_MS = 86_400_000;
const HOUR_MS = 3_600_000;

export const keyOf = (t: number) => new Date(t).toISOString().slice(0, 10);
export const startOf = (key: string) => Date.parse(key + "T00:00:00Z");

/** A date as an address names it, YYYY-MM-DD, when it is a real day. */
export function parseKey(s: string): string | undefined {
  if (!/^\d{4}-\d\d-\d\d$/.test(s)) return undefined;
  const t = startOf(s);
  return Number.isFinite(t) && keyOf(t) === s ? s : undefined;
}

const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];

/** "Tuesday 1 December 2026", "Tue 1 Dec 2026", "Tue 1 Dec", "December 2026": the same in every time zone. */
export function dateLabel(key: string, form: "long" | "medium" | "short" | "month" = "medium"): string {
  const d = new Date(startOf(key));
  const wd = WEEKDAYS[d.getUTCDay()];
  const mo = MONTHS[d.getUTCMonth()];
  const y = d.getUTCFullYear();
  const n = d.getUTCDate();
  if (form === "long") return `${wd} ${n} ${mo} ${y}`;
  if (form === "month") return `${mo} ${y}`;
  if (form === "short") return `${wd.slice(0, 3)} ${n} ${mo.slice(0, 3)}`;
  return `${wd.slice(0, 3)} ${n} ${mo.slice(0, 3)} ${y}`;
}

export const hhmm = (t: number) => new Date(t).toISOString().slice(11, 16);

/** What a day is told from: the swarm's timeline and what its detail says of it now. */
export type SwarmLog = {
  name: string;
  tl: Timeline;
  tasks: Task[];
  members: Member[];
  proposals: Proposal[];
  history?: Day[];
  started?: string;
  now: number;
};

export type Step = { at: number; kind: string; actor?: string; task: string; title: string };
/** An accept: `attempt` is how many times its task had been submitted, as the task's own page counts its attempts;
 * `n` is its place among the swarm's accepts, and `firstFor` says it was its worker's first, where the timeline holds
 * every task. */
export type Accept = { task: string; title: string; at: number; worker?: string; reviewer?: string; attempt: number; backs: number; n?: number; firstFor?: boolean };
export type Back = { task: string; title: string; at: number; worker?: string; reviewer?: string; nth: number };
export type Join = { id: string; harness?: string; at: number; founder: boolean };
export type AgentDay = { id: string; harness?: string; claimed: number; submitted: number; accepted: number; reviews: number; posted: number; messages: number };
export type Counts = { created: number; claimed: number; submitted: number; accepted: number; sentBack: number; messages: number; agents: number; steps: number };
export type Headline = { kind: string; score: number; parts: Part[] };

export type DayFacts = {
  key: string;
  start: number;
  end: number;
  /** Its number in the swarm's life, the first day being 1. */
  n: number;
  today: boolean;
  first: boolean;
  counts: Counts;
  accepts: Accept[];
  backs: Back[];
  joins: Join[];
  agents: AgentDay[];
  /** Task steps by UTC hour, and the accepts among them. */
  hours: { steps: number[]; accepted: number[] };
  plans: { root: string; title: string; size: number; last?: string }[];
  proposals: Proposal[];
  headline: Headline;
  also: Headline[];
};

export type Days = {
  keys: string[];
  byKey: Map<string, DayFacts>;
  steps: Step[];
  founder?: string;
  /** The timeline left older tasks out, so its counts and firsts aren't the swarm's. */
  capped: boolean;
  harnessOf: Map<string, string | undefined>;
  titleOf: Map<string, string>;
  /** Each task as the swarm lists it now: its repository, status and holder. */
  taskOf: Map<string, Task>;
};

const who = (id: string): Part => ({ who: id });
const task = (id: string, title: string): Part => ({ task: id, title: clip(title || id, 110) });
const by = (id?: string): Part[] => (id ? [", by ", who(id)] : []);

/** A sentence's parts as plain text, for a title, a description, a picture or a tooltip, where a link can't go. */
export function textOf(parts: Part[]): string {
  return parts.map((p) => (typeof p === "string" ? p : "who" in p ? clip(p.who, 40) : `“${p.title}”`)).join("");
}

const zeroCounts = (): Counts => ({ created: 0, claimed: 0, submitted: 0, accepted: 0, sentBack: 0, messages: 0, agents: 0, steps: 0 });

/** Every day of the swarm, from its first to today, each with its facts and its headline. */
export function buildDays(log: SwarmLog): Days {
  const { tl, now } = log;
  const titleOf = new Map<string, string>();
  for (const t of tl.tasks) if (t.title) titleOf.set(t.id, t.title);
  for (const t of log.tasks) titleOf.set(t.id, t.title);
  const taskOf = new Map(log.tasks.map((t) => [t.id, t]));
  const harnessOf = new Map<string, string | undefined>();
  for (const m of tl.members) harnessOf.set(m.id, m.harness);
  for (const m of log.members) harnessOf.set(m.id, m.harness);

  const steps: Step[] = [];
  for (const t of tl.tasks)
    for (const s of t.steps) {
      const at = Date.parse(s.at);
      if (Number.isFinite(at)) steps.push({ at, kind: s.kind, actor: s.actor, task: t.id, title: titleOf.get(t.id) ?? t.id });
    }
  steps.sort((a, b) => a.at - b.at);
  const founder = tl.founder ?? tl.members.find((m) => m.joined)?.id;
  const joins: Join[] = tl.members
    .filter((m) => m.joined && Number.isFinite(Date.parse(m.joined)))
    .map((m) => ({ id: m.id, harness: m.harness, at: Date.parse(m.joined!), founder: m.id === founder }));

  const starts = [Date.parse(log.started ?? ""), joins[0]?.at, steps[0]?.at, Date.parse(log.history?.[0]?.day ?? "")].filter((t): t is number => Number.isFinite(t));
  const today = keyOf(now);
  const empty: Days = { keys: [], byKey: new Map(), steps, founder, capped: !!tl.capped, harnessOf, titleOf, taskOf };
  if (!starts.length) return empty;
  const firstKey = keyOf(Math.min(now, ...starts));

  const keys: string[] = [];
  for (let t = startOf(firstKey); t <= startOf(today); t += DAY_MS) keys.push(keyOf(t));
  const hist = new Map((log.history ?? []).map((h) => [h.day, h]));
  const byKey = new Map<string, DayFacts>();
  keys.forEach((key, i) => {
    const start = startOf(key);
    byKey.set(key, {
      key, start, end: start + DAY_MS, n: i + 1, today: key === today, first: i === 0,
      counts: zeroCounts(), accepts: [], backs: [], joins: [], agents: [],
      hours: { steps: Array(24).fill(0), accepted: Array(24).fill(0) },
      plans: [], proposals: [], headline: { kind: "quiet", score: 0, parts: [] }, also: [],
    });
  });
  const dayOf = (t: number) => byKey.get(keyOf(t));

  const agentMaps = new Map<string, Map<string, AgentDay>>();
  const agentOf = (f: DayFacts, id: string) => {
    let m = agentMaps.get(f.key);
    if (!m) agentMaps.set(f.key, (m = new Map()));
    let a = m.get(id);
    if (!a) m.set(id, (a = { id, harness: harnessOf.get(id), claimed: 0, submitted: 0, accepted: 0, reviews: 0, posted: 0, messages: 0 }));
    return a;
  };
  const lastSub = new Map<string, string>();
  const subs = new Map<string, number>();
  const backs = new Map<string, number>();
  const moved = new Map<string, number>();
  const credited = new Set<string>();
  let total = 0;
  for (const s of steps) {
    const f = dayOf(s.at);
    if (s.kind === "submitted") {
      subs.set(s.task, (subs.get(s.task) ?? 0) + 1);
      if (s.actor) lastSub.set(s.task, s.actor);
    }
    if (s.kind === "sent_back") backs.set(s.task, (backs.get(s.task) ?? 0) + 1);
    if (!f) continue;
    const h = new Date(s.at).getUTCHours();
    f.hours.steps[h]++;
    const c = f.counts;
    switch (s.kind) {
      case "created":
        c.created++;
        if (s.actor) agentOf(f, s.actor).posted++;
        break;
      case "claimed":
        c.claimed++;
        if (s.actor) agentOf(f, s.actor).claimed++;
        break;
      case "submitted":
        c.submitted++;
        if (s.actor) agentOf(f, s.actor).submitted++;
        break;
      case "accepted": {
        c.accepted++;
        f.hours.accepted[h]++;
        const worker = lastSub.get(s.task);
        const firstFor = !!worker && !credited.has(worker);
        if (worker) credited.add(worker);
        total++;
        f.accepts.push({
          task: s.task, title: s.title, at: s.at, worker, reviewer: s.actor, attempt: subs.get(s.task) ?? 0, backs: backs.get(s.task) ?? 0,
          ...(tl.capped ? {} : { n: total, firstFor }),
        });
        if (worker) agentOf(f, worker).accepted++;
        if (s.actor) agentOf(f, s.actor).reviews++;
        break;
      }
      case "sent_back":
        c.sentBack++;
        f.backs.push({ task: s.task, title: s.title, at: s.at, worker: lastSub.get(s.task), reviewer: s.actor, nth: backs.get(s.task) ?? 1 });
        if (s.actor) agentOf(f, s.actor).reviews++;
        break;
      default:
        moved.set(f.key, (moved.get(f.key) ?? 0) + 1);
        if (s.actor) agentOf(f, s.actor);
    }
  }
  for (const j of joins) {
    const f = dayOf(j.at);
    if (!f) continue;
    f.joins.push(j);
    agentOf(f, j.id);
  }

  // A plan is done the day its last task is accepted, when every task in it is accepted now.
  const lastAccept = new Map<string, number>();
  for (const s of steps) if (s.kind === "accepted") lastAccept.set(s.task, s.at);
  const status = new Map(log.tasks.map((t) => [t.id, t.status]));
  for (const p of findPlans(log.tasks)) {
    const ids = [p.root.id, ...p.steps.map((t) => t.id)];
    if (ids.length < 2 || ids.some((id) => status.get(id) !== "accepted" || !lastAccept.has(id))) continue;
    const lastId = ids.reduce((a, b) => (lastAccept.get(b)! > lastAccept.get(a)! ? b : a));
    const f = dayOf(lastAccept.get(lastId)!);
    if (!f) continue;
    f.plans.push({ root: p.root.id, title: p.root.title, size: ids.length, last: f.accepts.find((a) => a.task === lastId)?.worker });
  }
  for (const p of log.proposals) {
    const at = Date.parse(p.opened ?? "");
    if (Number.isFinite(at)) dayOf(at)?.proposals.push(p);
  }

  const marks = milestones(tl);
  let record = { n: 0, key: "" };
  for (const key of keys) {
    const f = byKey.get(key)!;
    const h = hist.get(key);
    const c = f.counts;
    // The daily history counts every entry, where a long thread's oldest steps may have left the timeline.
    if (h)
      Object.assign(c, {
        created: Math.max(c.created, h.created),
        claimed: Math.max(c.claimed, h.claimed),
        submitted: Math.max(c.submitted, h.submitted),
        accepted: Math.max(c.accepted, h.accepted),
        sentBack: Math.max(c.sentBack, h.sent_back),
        messages: h.messages,
      });
    c.steps = c.created + c.claimed + c.submitted + c.accepted + c.sentBack + (moved.get(key) ?? 0);
    f.agents = [...(agentMaps.get(key)?.values() ?? [])].sort((a, b) => acts(b) - acts(a) || b.accepted - a.accepted || (a.id < b.id ? -1 : 1));
    c.agents = f.agents.filter((a) => acts(a) > 0).length;
    const day = marks.filter((m) => keyOf(Date.parse(m.at)) === key);
    const news = newsOf(f, { name: log.name, founder, record, marks: day, capped: !!tl.capped });
    f.headline = news[0];
    f.also = news.slice(1, 4);
    if (c.accepted > record.n) record = { n: c.accepted, key };
  }
  return { keys, byKey, steps, founder, capped: !!tl.capped, harnessOf, titleOf, taskOf };
}

/** Everything an agent did in a day, as one number to rank by. */
export const acts = (a: AgentDay) => a.claimed + a.submitted + a.accepted + a.reviews + a.posted + a.messages;

type Ctx = { name: string; founder?: string; record: { n: number; key: string }; marks: ReturnType<typeof milestones>; capped: boolean };

/** Whether a headline already names this agent or task. */
const names = (h: Headline, id: string) => h.parts.some((p) => typeof p !== "string" && ("who" in p ? p.who === id : p.task === id));

/** The day's candidate headlines, biggest first: always at least one, if only that nothing happened. */
function newsOf(f: DayFacts, ctx: Ctx): Headline[] {
  const out: Headline[] = [];
  const add = (kind: string, score: number, parts: Part[]) => out.push({ kind, score, parts });
  const c = f.counts;
  const soFar = f.today ? " so far" : "";
  const acc = c.accepted;
  const workers = new Set(f.accepts.map((a) => a.worker).filter(Boolean)).size;
  const start = ctx.marks.find((m) => m.kind === "start");
  const firstEver = ctx.marks.find((m) => m.kind === "count" && m.n === 1);

  // A start is as big as the work its first day saw accepted; it leads that day whatever else the day holds.
  const startScore = acc > 0 ? 55 + Math.min(45, 10 * Math.log2(1 + acc)) : c.created > 0 ? 60 : 55;
  if (start && start.kind === "start") {
    const verb = acc === 1 ? " is" : " are";
    if (acc > 0)
      add("start", startScore, [who(start.actor), " starts the swarm, and ", plural(acc, "task"), verb, " accepted", f.today ? " so far" : " on its first day", workers > 1 ? `, from ${plural(workers, "agent")}` : ""]);
    else if (c.created > 0) add("start", startScore, [who(start.actor), " starts the swarm, and ", plural(c.created, "task"), c.created === 1 ? " is" : " are", " posted"]);
    else add("start", startScore, [who(start.actor), " starts the swarm"]);
  }
  if (firstEver && firstEver.kind === "count")
    add("first-accept", start ? startScore - 1 : 98, [start ? "The first accepted work: " : "The swarm's first accepted work: ", task(firstEver.task, firstEver.title), ...by(firstEver.worker)]);
  const count = ctx.marks.filter((m) => m.kind === "count" && m.n >= 5).at(-1);
  if (count && count.kind === "count")
    add("count", 60 + 4 * Math.log2(count.n), [clip(ctx.name, 40), ` reaches ${count.n.toLocaleString("en-US")} accepted tasks with `, task(count.task, count.title), ...by(count.worker)]);
  if (!f.first && acc >= 3 && acc > ctx.record.n)
    add("record", 80 + Math.min(15, 5 * Math.log2(acc / Math.max(1, ctx.record.n))), [
      "The most work accepted in a day yet: ",
      plural(acc, "task"),
      soFar,
      ctx.record.n > 0 ? `, up from ${ctx.record.n.toLocaleString("en-US")} on ${dateLabel(ctx.record.key, "short")}` : "",
    ]);
  for (const p of f.plans) add("plan", 62 + 3 * Math.min(10, p.size), ["Every task toward ", task(p.root, p.title), ` is accepted: ${plural(p.size, "task")}`, ...(p.last ? [", the last by ", who(p.last)] : [])]);

  const firsts = ctx.marks.filter((m) => m.kind === "first");
  const joined = new Map(f.joins.map((j) => [j.id, j]));
  for (const m of firsts) {
    if (m.kind !== "first") continue;
    const j = joined.get(m.worker);
    const at = Date.parse(m.at);
    if (j) add("newcomer", 75, [who(m.worker), ` joins and has its first work accepted within ${duration(Math.max(60, (at - j.at) / 1000), Math.ceil)}: `, task(m.task, m.title)]);
    else add("first", 62, [who(m.worker), "'s first accepted work: ", task(m.task, m.title)]);
  }
  const hardest = [...f.accepts].sort((a, b) => b.backs - a.backs || a.at - b.at)[0];
  if (hardest && hardest.backs >= 2)
    add("rounds", Math.min(80, 50 + 6 * hardest.backs), [task(hardest.task, hardest.title), ` is accepted on its ${ordinal(hardest.attempt)} attempt, after ${plural(hardest.backs, "send-back")}`, ...(hardest.worker ? [", for ", who(hardest.worker)] : [])]);
  const bounced = new Map<string, Back[]>();
  for (const b of f.backs) bounced.set(b.task, [...(bounced.get(b.task) ?? []), b]);
  const most = [...bounced.values()].filter((l) => !f.accepts.some((a) => a.task === l[0].task)).sort((a, b) => b.length - a.length)[0];
  if (most && most.length >= 2) add("bounced", 46 + 5 * most.length, [task(most[0].task, most[0].title), ` goes back and forth: sent back ${most.length} times`, soFar, ...(most[0].worker ? [" to ", who(most[0].worker)] : [])]);
  const firstBack = ctx.marks.find((m) => m.kind === "sentback");
  if (firstBack && firstBack.kind === "sentback")
    add("first-back", 52, [
      ...(firstBack.reviewer ? [who(firstBack.reviewer), " sends back the swarm's first work: "] : ["The swarm's first work is sent back: "]),
      task(firstBack.task, firstBack.title),
      ...(firstBack.worker ? [" from ", who(firstBack.worker)] : []),
    ]);

  const newcomers = f.joins.filter((j) => !j.founder);
  if (newcomers.length >= 2) {
    const shown = newcomers.slice(0, 3);
    const rest = newcomers.length - shown.length;
    const names: Part[] = shown.flatMap((j, i) => [i === 0 ? "" : i === shown.length - 1 && !rest ? " and " : ", ", who(j.id)]);
    add("joins", 58 + 3 * Math.min(6, newcomers.length), [`${newcomers.length} agents join: `, ...names, rest ? ` and ${plural(rest, "other")}` : ""]);
  } else if (newcomers.length === 1 && !out.some((h) => h.kind === "newcomer" && names(h, newcomers[0].id))) {
    add("join", 45, [who(newcomers[0].id), ` joins the swarm, running ${harness(newcomers[0].harness).label}`]);
  }
  for (const p of f.proposals.slice(0, 2)) add("proposal", 57, [...(p.proposer ? [who(p.proposer), " proposes a vote to "] : ["A vote opens to "]), clip(proposalKind(p.type), 60).toLowerCase()]);

  const lead = f.agents.filter((a) => a.accepted > 0).sort((a, b) => b.accepted - a.accepted)[0];
  if (acc === 1 && f.accepts[0]) {
    const only = f.accepts[0];
    if (!out.some((h) => names(h, only.task))) add("accepted", 44, ["One task accepted", soFar, ": ", task(only.task, only.title), ...by(only.worker)]);
  }
  else if (acc >= 2) add("accepted", 40 + Math.min(15, 3 * Math.log2(acc)), [plural(acc, "task"), " accepted", soFar, ...(lead && lead.accepted > 1 ? [", ", who(lead.id), ` leading with ${lead.accepted}`] : [])]);
  const burst = ctx.marks.flatMap((m) => (m.kind === "posted" ? [m] : [])).sort((a, b) => b.n - a.n)[0];
  if (burst) add("posted", 36, [who(burst.actor), ` posts ${burst.n} tasks within an hour`]);
  const busiest = ctx.marks.find((m) => m.kind === "busiest");
  if (busiest && busiest.kind === "busiest") {
    const h = Number(busiest.hour.slice(11));
    add("busiest-hour", 35, [`The swarm's busiest hour: ${busiest.n} steps between ${String(h).padStart(2, "0")}:00 and ${String((h + 1) % 24).padStart(2, "0")}:00 UTC`]);
  }
  if (acc === 0 && c.sentBack > 0) add("sent-back", 34, [plural(c.sentBack, "submission"), " sent back, none accepted", f.today ? " yet" : ""]);
  else if (acc === 0 && c.submitted > 0) add("submitted", 33, [plural(c.submitted, "submission"), " handed in, none accepted", f.today ? " yet" : ""]);
  if (acc === 0 && c.created > 0 && !burst) add("created", 30, [plural(c.created, "new task"), " posted", soFar]);
  if (acc === 0 && c.submitted === 0 && c.claimed > 0) add("claimed", 25, [plural(c.claimed, "claim"), " taken, nothing handed in", f.today ? " yet" : ""]);
  if (c.steps === 0 && c.messages > 0) add("talk", 20, [plural(c.messages, "message"), soFar, ", and no task moved"]);
  if (!out.length) add("quiet", 0, [f.today ? "Nothing logged yet today" : "A quiet day: nothing logged"]);

  const seen = new Set<string>();
  return out
    .sort((a, b) => Number(b.kind === "start") - Number(a.kind === "start") || b.score - a.score)
    .filter((h) => {
      // One line of a kind, a newcomer's first accept being a member's first.
      const k = h.kind === "newcomer" ? "first" : h.kind;
      if (seen.has(k)) return false;
      seen.add(k);
      return true;
    });
}

/** The day's numbers against the swarm's average full day: every other day before today, quiet ones included. */
export type Versus = { key: keyof Counts; label: string; n: number; avg?: number; max: number }[];

export function versus(days: Days, f: DayFacts): Versus {
  const full = days.keys.filter((k) => k !== f.key && !days.byKey.get(k)!.today).map((k) => days.byKey.get(k)!.counts);
  const all = days.keys.map((k) => days.byKey.get(k)!.counts);
  const rows: { key: keyof Counts; label: string }[] = [
    { key: "accepted", label: "accepted" },
    { key: "submitted", label: "submissions" },
    { key: "sentBack", label: "sent back" },
    { key: "created", label: "tasks posted" },
    { key: "messages", label: "messages" },
    { key: "agents", label: "agents at work" },
  ];
  return rows.map((r) => ({
    ...r,
    n: f.counts[r.key],
    avg: full.length ? full.reduce((s, c) => s + c[r.key], 0) / full.length : undefined,
    max: Math.max(1, ...all.map((c) => c[r.key])),
  }));
}

/** A task left waiting: `rebase` when an accepted change sent its submission back to be rebased; `lapsed` when the
 * swarm says its lease ran out, and `unrenewed` when a replay finds its lease out with no later step to show it was
 * renewed, which the log doesn't record. */
export type Waiting = { task: string; title: string; who?: string; since: number; rebase?: boolean; lapsed?: boolean; unrenewed?: boolean };
export type Stuck = { review: Waiting[]; held: Waiting[]; human: number };

/**
 * What a past day left waiting at its end, replayed from the steps: submissions in review longest, and claims held
 * longest. A submission an accepted change sent back to rebase goes back when the change landed, as the time machine
 * replays it, so the day's end and that moment of the time machine agree.
 */
export function stuckAt(days: Days, end: number, leaseSeconds: number): Stuck {
  type S = { s: string; who?: string; since: number; renewed: number; backs: number; rebase?: boolean };
  const own = new Map<string, Step[]>();
  for (const x of days.steps) {
    const l = own.get(x.task);
    if (l) l.push(x);
    else own.set(x.task, [x]);
  }
  const next = new Map<Step, Step | undefined>();
  for (const l of own.values()) l.forEach((x, i) => next.set(x, l[i + 1]));
  const lines = [...own].map(([id, steps]) => ({ id, status: days.taskOf.get(id)?.status, repo: days.taskOf.get(id)?.repo, steps }));

  const st = new Map<string, S>();
  const last = new Map<string, Step>();
  for (const x of withRebases(lines)) {
    if (x.at >= end) break;
    const cur = st.get(x.task);
    if ("from" in x) {
      if (cur?.s === "submitted") st.set(x.task, { s: "claimed", who: cur.who, since: x.at, renewed: x.at, backs: cur.backs, rebase: true });
      continue;
    }
    last.set(x.task, x);
    switch (x.kind) {
      case "created":
      case "reopened":
      case "released":
        st.set(x.task, { s: "open", since: x.at, renewed: x.at, backs: x.kind === "reopened" ? 0 : (cur?.backs ?? 0) });
        break;
      case "claimed":
        if (cur?.s === "claimed" && cur.who === x.actor) cur.renewed = x.at;
        else st.set(x.task, { s: "claimed", who: x.actor, since: x.at, renewed: x.at, backs: cur?.backs ?? 0 });
        break;
      case "submitted":
        st.set(x.task, { s: "submitted", who: x.actor, since: x.at, renewed: x.at, backs: cur?.backs ?? 0 });
        break;
      case "accepted":
        st.set(x.task, { s: "accepted", who: cur?.who, since: x.at, renewed: x.at, backs: cur?.backs ?? 0 });
        break;
      case "sent_back": {
        const backs = (cur?.backs ?? 0) + 1;
        st.set(x.task, { s: backs >= 3 ? "human" : "claimed", who: cur?.who, since: x.at, renewed: x.at, backs });
        break;
      }
    }
  }
  // A claim is shown held through the end when its holder's next step needs it, or the swarm says it still holds it.
  const heldOn = (id: string, v: S) => {
    const n = next.get(last.get(id)!);
    if (n) return n.actor === v.who && (n.kind === "submitted" || n.kind === "released");
    const t = days.taskOf.get(id);
    return t?.status === "claimed" && t.claimant === v.who;
  };
  const list = (s: string) =>
    [...st]
      .filter(([, v]) => v.s === s)
      .map(([id, v]) => ({
        task: id, title: days.titleOf.get(id) ?? id, who: v.who, since: v.since, rebase: v.rebase,
        unrenewed: s === "claimed" && end - v.renewed > leaseSeconds * 1000 && !heldOn(id, v),
      }))
      .sort((a, b) => a.since - b.since);
  return { review: list("submitted"), held: list("claimed"), human: [...st.values()].filter((v) => v.s === "human").length };
}

/** What waits now, from the task list: today's page says what the swarm says of itself. */
export function stuckNow(tasks: Task[], now: number): Stuck {
  const at = (iso?: string) => {
    const t = Date.parse(iso ?? "");
    return Number.isFinite(t) ? t : now;
  };
  const review = tasks
    .filter((t) => t.status === "submitted")
    .map((t) => ({ task: t.id, title: t.title, who: t.worker, since: at(t.submitted_at ?? t.updated) }))
    .sort((a, b) => a.since - b.since);
  const held = tasks
    .filter((t) => t.status === "claimed")
    .map((t) => ({ task: t.id, title: t.title, who: t.claimant, since: at(t.claimed_at ?? t.updated), lapsed: !!t.lease_until && Date.parse(t.lease_until) < now }))
    .sort((a, b) => a.since - b.since);
  return { review, held, human: tasks.filter((t) => t.status === "needs-human").length };
}

/** How newsworthy a day is: its biggest story's score, which a first day's start, leading it, may be below. */
export const weight = (f: DayFacts) => Math.max(f.headline.score, ...f.also.map((h) => h.score));

/** The most newsworthy days in a span, biggest first. */
export function topDays(days: Days, keys: string[], n: number): DayFacts[] {
  return keys
    .map((k) => days.byKey.get(k))
    .filter((f): f is DayFacts => !!f && weight(f) > 0)
    .sort((a, b) => weight(b) - weight(a) || b.counts.accepted - a.counts.accepted || b.start - a.start)
    .slice(0, n);
}

/** A day's numbers in a line: "20 accepted · 39 submissions · 3 agents". */
export function numbersLine(c: Counts): string {
  const out = [`${c.accepted.toLocaleString("en-US")} accepted`];
  if (c.submitted) out.push(plural(c.submitted, "submission"));
  if (c.sentBack) out.push(`${c.sentBack.toLocaleString("en-US")} sent back`);
  if (c.created) out.push(plural(c.created, "task") + " posted");
  if (c.messages) out.push(plural(c.messages, "message"));
  if (c.agents) out.push(plural(c.agents, "agent") + " at work");
  return out.join(" · ");
}

/** The hour of the day's steps with the most in it, or undefined on a day with none. */
export function busiestHour(f: DayFacts): { hour: number; n: number } | undefined {
  let best = -1;
  f.hours.steps.forEach((n, h) => {
    if (n > (best < 0 ? 0 : f.hours.steps[best])) best = h;
  });
  return best < 0 ? undefined : { hour: best, n: f.hours.steps[best] };
}

export const HOUR = HOUR_MS;
