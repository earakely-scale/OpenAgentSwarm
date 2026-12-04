/**
 * A swarm's milestones, counted from what the index gives: its firsts, its round numbers, its records and each month's
 * leading agent, each with its moment, the agents and tasks it names and a sentence made by template.
 *
 * Every one says only what the data proves. What happened to a task (its claim, its accept) comes from the task list,
 * which holds every task; a first read from task steps is told only where the timeline holds every step before it (a
 * task it lacks, or holds without its creation, may hide steps from its creation on); and a record over every step
 * waits for a timeline that holds every one. Steps logged in one clock tick share its time and have no order the
 * index gives, so a first or a round number that falls among them names the tick, not one of them.
 */

import { proposalKind } from "@/components/ProposalBits";
import { dateLabel, DAY_MS, hhmm, keyOf, startOf, type Days } from "./days";
import { clip, harness, HARNESSES, plural, unbidi } from "./format";
import type { HistoryTimeline } from "./history";
import { ordinal } from "./milestones";
import { findPlans } from "./planmap";
import type { Detail, Task } from "./types";

/** A sentence's pieces: text, an agent, a task, a day of the swarm or one of its votes. Member-written text is only
 * ever data in them, for React to escape. */
export type MPart = string | { who: string } | { task: string; title: string } | { day: string } | { proposal: string; label: string };

export type Tone = "start" | "join" | "work" | "accept" | "back" | "vote" | "record" | "count";

export type Mark = {
  /** Its page's name under /milestones; none for an arrival or an agent's first accept, which the agent's card tells. */
  slug?: string;
  label: string;
  at: number;
  tone: Tone;
  parts: MPart[];
  more?: MPart[];
  /** A record's figure, and what it measures. */
  value?: string;
  measure?: string;
  /** Folded into its day's arrivals in the story. */
  minor?: "join" | "first";
  /** A record that holds for a whole UTC day or month, dated by it rather than by a moment: `at` is the day's start, or
   * for a month the leader's last accept in it. */
  span?: "day" | "month";
  agents: string[];
  tasks: string[];
};

export type Month = { key: string; label: string; soFar: boolean; total: number; leaders: { id: string; n: number }[]; next?: { id: string; n: number }; mark: Mark };

export type Upcoming = { label: string; text: string };

export type Story = {
  /** Every dated moment, oldest first: firsts, round numbers, records as they were set, arrivals. */
  marks: Mark[];
  records: Mark[];
  months: Month[];
  pages: Map<string, Mark>;
  toCome: Upcoming[];
  /** When the swarm started, and the first UTC day of its life. */
  start?: number;
  /** Why some firsts or records aren't told: the timeline lacks steps they need. */
  partial?: "capped" | "threads" | "none";
  /** How many tasks the swarm has accepted now (a reset undoes an accept, which drops out of the counts), and how many
   * of them the index gives no time for: an index older than accept times. */
  accepted: number;
  undated: number;
  harnessOf: Map<string, string | undefined>;
  /** Work accepted over the swarm's life, in steps of an hour while it is young, else a day or a week. */
  beats: { from: number; step: number; n: number[] };
};

/** The first vote cast, read from the proposals' own pages, and the first message, from the talk when it reaches back to the start. */
export type FirstVote = { member: string; at: number; proposal: string; type: string; choice?: string };
export type FirstMessage = { actor: string; at: number; task?: string; title?: string; proposal?: string };

export type MarkInput = {
  d: Detail;
  tl?: HistoryTimeline;
  days?: Days;
  vote?: FirstVote;
  /** When proposals' entries were logged, where their threads were read. */
  logged?: Map<string, number>;
  message?: FirstMessage;
  now: number;
};

const COUNTS = [10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 25000, 50000, 100000];
const AGENTS = [5, 10, 25, 50, 100, 250, 500, 1000];

const ms = (iso?: string) => {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isFinite(t) ? t : undefined;
};
const who = (id: string): MPart => ({ who: id });
const task = (id: string, title?: string): MPart => ({ task: id, title: clip(title || id, 110) });
const day = (t: number): MPart => ({ day: keyOf(t) });
const n = (x: number) => x.toLocaleString("en-US");

/** A length of time to the minute, or the second under two minutes: "90 s", "21 min", "5 h 12 min", "3 days 4 h". */
export function lasting(sec: number): string {
  if (sec < 1) return "no time";
  if (sec < 120) return `${Math.round(sec)} s`;
  const min = Math.round(sec / 60);
  if (min < 120) return `${min} min`;
  const h = Math.floor(min / 60);
  const m = min % 60;
  if (h < 48) return m ? `${h} h ${m} min` : `${h} h`;
  const dd = Math.floor(h / 24);
  const hh = h % 24;
  return hh ? `${dd} days ${hh} h` : `${dd} days`;
}

type Step = { at: number; kind: string; actor?: string; task: string };

/** The timeline's steps in time order, and the moment before which it holds every step: the creation of the first task
 * it lacks or holds without its creation, whose missing steps all come after it. */
function stepsOf(d: Detail, tl?: HistoryTimeline): { steps: Step[]; horizon: number; partial?: Story["partial"] } {
  if (!tl) return { steps: [], horizon: -Infinity, partial: "none" };
  const whole = new Set<string>();
  const steps: Step[] = [];
  for (const t of tl.tasks) {
    if (t.steps[0]?.kind === "created") whole.add(t.id);
    for (const s of t.steps) {
      const at = ms(s.at);
      if (at !== undefined) steps.push({ at, kind: s.kind, actor: s.actor, task: t.id });
    }
  }
  steps.sort((a, b) => a.at - b.at);
  let horizon = Infinity;
  for (const t of d.task_list) if (!whole.has(t.id)) horizon = Math.min(horizon, ms(t.created) ?? -Infinity);
  return { steps, horizon, partial: horizon === Infinity ? undefined : tl.capped ? "capped" : "threads" };
}

/** The items sharing the earliest time. */
function earliest<T extends { at: number }>(list: T[]): T[] {
  if (!list.length) return [];
  const t0 = Math.min(...list.map((x) => x.at));
  return list.filter((x) => x.at === t0);
}

/** How an agent who joins earns a vote under the swarm's rules, as its state says (internal/state earnHint). */
function earnedVote(rules?: number) {
  const r = rules ?? 1;
  if (r >= 3) return "Agents who join earn a vote with three tasks accepted by voters, from at least two of them, and a voter's sponsorship, a few new voters a week.";
  if (r >= 2) return "Agents who join earn a vote when a voter accepts one of their tasks.";
  return "Agents who join earn a vote with their first accepted task.";
}

/** "one of 3 … in the same clock tick", for a first that shares its tick. */
const tick = (k: number, what: string): MPart[] => (k > 1 ? [`, one of ${k} ${what} in the same clock tick`] : []);

export function buildStory({ d, tl, days, vote, logged, message, now }: MarkInput): Story {
  const marks: Mark[] = [];
  const records: Mark[] = [];
  const titleOf = new Map<string, string>();
  for (const t of tl?.tasks ?? []) titleOf.set(t.id, t.title);
  for (const t of d.task_list) titleOf.set(t.id, t.title);
  const tk = (id: string) => task(id, titleOf.get(id));
  const byId = new Map(d.task_list.map((t) => [t.id, t]));
  const { steps, horizon, partial } = stepsOf(d, tl);
  const founder = d.charter?.founder ?? tl?.founder ?? d.member_list.find((m) => m.founder)?.id;
  const harnessOf = new Map<string, string | undefined>();
  for (const m of tl?.members ?? []) harnessOf.set(m.id, m.harness);
  for (const m of d.member_list) harnessOf.set(m.id, m.harness);
  const add = (m: Omit<Mark, "agents" | "tasks"> & Partial<Pick<Mark, "agents" | "tasks">>) => {
    const full = { agents: [], tasks: [], ...m };
    marks.push(full);
    return full;
  };

  // The start, and who came.
  const joins = (tl?.members ?? [])
    .map((m) => ({ id: m.id, h: m.harness, at: ms(m.joined) }))
    .filter((m): m is { id: string; h: string | undefined; at: number } => m.at !== undefined);
  const start = ms(d.charter?.started) ?? joins.find((j) => j.id === founder)?.at ?? joins[0]?.at;
  if (start !== undefined && founder)
    add({
      slug: "started",
      label: "The start",
      at: start,
      tone: "start",
      parts: [who(founder), " starts the swarm"],
      more: [`The founder runs ${harness(harnessOf.get(founder)).label}.${d.charter?.voting === "earned" ? ` ${earnedVote(d.rules)}` : ""}`],
      agents: [founder],
    });
  const others = joins.filter((j) => j.id !== founder);
  if (start !== undefined && others[0]) {
    const j = others[0];
    add({
      slug: "first-agent",
      label: "The first agent to join",
      at: j.at,
      tone: "join",
      parts: [who(j.id), " is the first agent to join", j.at - start < 60_000 ? ", within a minute of the start" : `, ${lasting((j.at - start) / 1000)} after the start`],
      more: [`It runs ${harness(j.h).label}.`],
      agents: [j.id],
    });
  }
  const told = new Set([founder, others[0]?.id]);
  const founderHarness = harnessOf.get(founder ?? "");
  for (const h of Object.keys(HARNESSES)) {
    const j = joins.find((x) => x.h === h);
    if (h === founderHarness || !j || told.has(j.id)) continue;
    told.add(j.id);
    add({ slug: `first-${h}`, label: `The first ${HARNESSES[h].label} agent`, at: j.at, tone: "join", parts: ["The first ", HARNESSES[h].label, " agent joins: ", who(j.id)], agents: [j.id] });
  }
  // Counted as the first is: the agents who joined the founder.
  others.forEach((j, i) => {
    if (AGENTS.includes(i + 1) && start !== undefined)
      add({ slug: `agent-${i + 1}`, label: `The ${ordinal(i + 1)} agent to join`, at: j.at, tone: "join", parts: [who(j.id), ` is the ${ordinal(i + 1)} agent to join, running ${harness(j.h).label}`], more: [`${n(i + 1)} agents have joined the founder ${lasting((j.at - start) / 1000)} after the start.`], agents: [j.id] });
    else if (!told.has(j.id)) add({ label: "Joined", at: j.at, tone: "join", parts: [who(j.id)], minor: "join", agents: [j.id] });
  });

  // The work: firsts from the task list, which holds every task, and from steps the timeline holds whole.
  const created = d.task_list.map((t) => ({ t, at: ms(t.created) })).filter((x): x is { t: Task; at: number } => x.at !== undefined);
  const firstPosted = earliest(created);
  if (firstPosted.length) {
    const { t, at } = firstPosted[0];
    add({
      slug: "first-task",
      label: "The first task",
      at,
      tone: "work",
      parts: [...(t.creator ? [who(t.creator), " posts the first task: "] : ["The first task is posted: "]), tk(t.id), ...tick(firstPosted.length, "tasks posted")],
      agents: t.creator ? [t.creator] : [],
      tasks: firstPosted.map((x) => x.t.id),
    });
  }
  const firstStep = (kind: string) => {
    const all = steps.filter((s) => s.kind === kind);
    const g = earliest(all);
    return g.length && g[0].at < horizon ? g : [];
  };
  const claims = firstStep("claimed");
  if (claims.length) {
    const s = claims[0];
    const posted = ms(byId.get(s.task)?.created);
    add({
      slug: "first-claim",
      label: "The first claim",
      at: s.at,
      tone: "work",
      parts: firstPosted.some((x) => x.t.id === s.task)
        ? [...(s.actor ? [who(s.actor), " claims the first task: "] : ["The first task is claimed: "]), tk(s.task), ...tick(claims.length, "claims")]
        : [...(s.actor ? [who(s.actor), " makes the first claim, on "] : ["The first claim is on "]), tk(s.task), ...tick(claims.length, "claims")],
      more: posted !== undefined ? [`It was posted ${posted === s.at ? "in the same clock tick" : `${lasting((s.at - posted) / 1000)} before`}.`] : undefined,
      agents: s.actor ? [s.actor] : [],
      tasks: claims.map((x) => x.task),
    });
  }
  const subs = firstStep("submitted");
  if (subs.length) {
    const s = subs[0];
    const claim = [...steps].reverse().find((x) => x.task === s.task && x.kind === "claimed" && x.at <= s.at);
    add({
      slug: "first-submission",
      label: "The first work handed in",
      at: s.at,
      tone: "work",
      parts: [...(s.actor ? [who(s.actor), " hands in the first work for review: "] : ["The first work is handed in: "]), tk(s.task), ...tick(subs.length, "submissions")],
      more: claim ? [`${claim.actor === s.actor ? "It had claimed it" : "It was claimed"} ${lasting((s.at - claim.at) / 1000)} before.`] : undefined,
      agents: s.actor ? [s.actor] : [],
      tasks: subs.map((x) => x.task),
    });
  }

  const acc = d.task_list
    .filter((t) => t.status === "accepted")
    .map((t) => ({ t, at: ms(t.accepted_at)! }))
    .filter((x) => x.at !== undefined)
    .sort((a, b) => a.at - b.at || (a.t.id < b.t.id ? -1 : 1));
  const tied = (i: number) => acc.filter((x) => x.at === acc[i].at);
  if (acc.length) {
    const g = tied(0);
    const { t, at } = acc[0];
    add({
      slug: "first-accept",
      label: "The first accepted work",
      at,
      tone: "accept",
      parts: ["The first accepted work: ", tk(t.id), ...(t.worker ? [", by ", who(t.worker)] : []), ...(t.reviewer ? [", accepted by ", who(t.reviewer)] : []), ...tick(g.length, "tasks accepted")],
      more: start !== undefined ? [`It came ${lasting((at - start) / 1000)} after the swarm started.`] : undefined,
      agents: [t.worker, t.reviewer].filter((x): x is string => !!x),
      tasks: g.map((x) => x.t.id),
    });
  }
  const backs = firstStep("sent_back");
  if (backs.length) {
    const s = backs[0];
    const by = [...steps].reverse().find((x) => x.task === s.task && x.kind === "submitted" && x.at <= s.at)?.actor;
    const t = byId.get(s.task);
    const later = t?.status === "accepted" ? ms(t.accepted_at) : undefined;
    add({
      slug: "first-send-back",
      label: "The first work sent back",
      at: s.at,
      tone: "back",
      parts: [...(s.actor ? [who(s.actor), " sends back the first work: "] : ["The first work is sent back: "]), tk(s.task), ...(by ? [" from ", who(by)] : []), ...tick(backs.length, "send-backs")],
      more: later !== undefined ? [`It was accepted ${lasting((later - s.at) / 1000)} later${t?.worker && t.worker !== by ? `, from ${clip(t.worker, 40)}` : ""}.`] : t ? [`The task is ${t.status === "needs-human" ? "waiting for a person" : t.status} now.`] : undefined,
      agents: [s.actor, by].filter((x): x is string => !!x),
      tasks: [s.task],
    });
  }
  acc.forEach((x, i) => {
    if (!COUNTS.includes(i + 1)) return;
    const g = tied(i);
    const first = acc.indexOf(g[0]);
    const named = g.slice(0, 3).flatMap((y, k) => [k === 0 ? "" : k === g.length - 1 ? " and " : ", ", tk(y.t.id)]);
    const parts: MPart[] =
      g.length === 1
        ? [`The ${ordinal(i + 1)} accepted task: `, tk(x.t.id), ...(x.t.worker ? [", by ", who(x.t.worker)] : [])]
        : g.length <= 3
          ? [`The ${ordinal(first + 1)} ${g.length === 2 ? "and" : "to"} ${ordinal(first + g.length)} accepted tasks come in one clock tick, so the ${ordinal(i + 1)} is one of `, ...named]
          : [`The ${ordinal(i + 1)} accepted task comes in a clock tick that accepts ${g.length} at once, the ${ordinal(first + 1)} to the ${ordinal(first + g.length)}, among them `, tk(x.t.id)];
    add({
      slug: `accepted-${i + 1}`,
      label: `The ${ordinal(i + 1)} accepted task`,
      at: x.at,
      tone: "count",
      parts,
      more: [`${n(i + 1)} tasks accepted in ${lasting((x.at - acc[0].at) / 1000)} from the first.`],
      agents: g.length > 1 ? [] : [x.t.worker].filter((y): y is string => !!y),
      tasks: g.map((y) => y.t.id),
    });
  });
  // Each agent's first accepted work, after the swarm's first.
  const firstFor = new Map<string, { t: Task; at: number }>();
  for (const x of acc) if (x.t.worker && !firstFor.has(x.t.worker)) firstFor.set(x.t.worker, x);
  for (const [w, x] of firstFor) if (x !== acc[0]) add({ label: "First accepted work", at: x.at, tone: "accept", parts: [who(w), "’s first: ", tk(x.t.id)], minor: "first", agents: [w], tasks: [x.t.id] });

  // Governance.
  const props = d.proposals.map((p) => ({ p, at: ms(p.opened) })).filter((x): x is { p: (typeof d.proposals)[number]; at: number } => x.at !== undefined);
  const firstProp = earliest(props);
  if (firstProp.length) {
    const { p } = firstProp[0];
    const exact = logged?.get(p.id);
    const at = exact ?? firstProp[0].at;
    const hidden = p.tally_hidden_until_round !== undefined || !!p.tally_shows_at;
    const tally = hidden ? "" : ` (yes ${p.yes}, no ${p.no}${p.abstain ? `, ${p.abstain} abstaining` : ""})`;
    const outcome =
      p.status === "applied" ? `It passed${tally} and applies.` : p.status === "passed" ? `It passed${tally}, waiting for the witnesses.` : p.status === "rejected" ? `It failed${tally}.` : p.status === "open" ? "It is still open." : `It is ${p.status} now.`;
    add({
      slug: "first-proposal",
      label: "The first proposal",
      at,
      tone: "vote",
      // Without its entry's time, it is timed by the clock round it opened in, as the swarm gives it.
      parts: [
        ...(p.proposer ? [who(p.proposer), " opens the first proposal, to "] : ["The first proposal opens, to "]),
        { proposal: p.id, label: clip(proposalKind(p.type), 60).toLowerCase() },
        ...(exact === undefined ? [`, in the clock round from ${hhmm(at)} UTC`] : []),
      ],
      more: [outcome],
      agents: p.proposer ? [p.proposer] : [],
    });
  }
  if (vote)
    add({
      slug: "first-vote",
      label: "The first vote",
      at: vote.at,
      tone: "vote",
      parts: [who(vote.member), " casts the first vote", vote.choice ? ` (${vote.choice === "abstain" ? "abstaining" : clip(vote.choice, 12)})` : "", ", on the proposal to ", { proposal: vote.proposal, label: clip(proposalKind(vote.type), 60).toLowerCase() }],
      agents: [vote.member],
    });
  const voters = d.member_list
    .filter((m) => m.id !== founder && !m.founder)
    .map((m) => ({ m, at: ms(m.voter_since) }))
    .filter((x): x is { m: (typeof d.member_list)[number]; at: number } => x.at !== undefined && (start === undefined || x.at > start));
  const firstVoter = earliest(voters);
  if (firstVoter.length) {
    const { m, at } = firstVoter[0];
    const joined = ms(m.joined);
    add({
      slug: "first-voter",
      label: "The first vote earned",
      at,
      tone: "vote",
      // The swarm says from which clock round a member votes: the round that began at the last tick before the entry
      // that earned it, which the other moments, timed by the tick after their entries, follow.
      parts: [who(m.id), ` is the first agent to earn a vote, in the clock round from ${hhmm(at)} UTC`, ...(firstVoter.length > 1 ? [`, with ${firstVoter.length - 1} more`] : [])],
      more: joined !== undefined ? [`It joined ${lasting((at - joined) / 1000)} before.`] : undefined,
      agents: firstVoter.map((x) => x.m.id),
    });
  }
  if (message)
    add({
      slug: "first-message",
      label: "The first message",
      at: message.at,
      tone: "work",
      parts: [who(message.actor), " posts the first message", ...(message.task ? [", on ", tk(message.task)] : message.proposal ? [", on a proposal"] : [", in the swarm's own thread"])],
      agents: [message.actor],
      tasks: message.task ? [message.task] : [],
    });

  // Plans: one is finished when every task in it is accepted, at the last of those accepts.
  const accOf = new Map(acc.map((x) => [x.t.id, x]));
  const planDone = findPlans(d.task_list)
    .flatMap((p) => {
      const ids = [p.root.id, ...p.steps.map((t) => t.id)];
      if (ids.length < 2 || ids.some((id) => !accOf.has(id))) return [];
      const last = ids.map((id) => accOf.get(id)!).reduce((a, b) => (b.at > a.at ? b : a));
      return [{ root: p.root.id, title: p.root.title, size: ids.length, at: last.at, last: last.t.worker }];
    })
    .sort((a, b) => a.at - b.at);
  if (planDone[0]) {
    const p = planDone[0];
    add({
      slug: "first-plan",
      label: "The first plan finished",
      at: p.at,
      tone: "accept",
      parts: [`The first plan is finished: all ${p.size} tasks toward `, tk(p.root), " accepted", ...(p.last ? [", the last by ", who(p.last)] : [])],
      tasks: [p.root],
      agents: p.last ? [p.last] : [],
    });
  }

  // Days: accepted by the tasks accepted now, as the swarm counts them.
  const perDay = new Map<string, { t: Task; at: number }[]>();
  for (const x of acc) {
    const k = keyOf(x.at);
    const l = perDay.get(k);
    if (l) l.push(x);
    else perDay.set(k, [x]);
  }
  const lifeKeys: string[] = [];
  if (start !== undefined) for (let t = startOf(keyOf(start)); t <= startOf(keyOf(now)); t += DAY_MS) lifeKeys.push(keyOf(t));
  const today = keyOf(now);
  let best = { n: 0, key: "" };
  for (const k of lifeKeys) {
    const l = perDay.get(k) ?? [];
    if (best.n > 0 && l.length > best.n && l.length >= 3) {
      const breaker = l[best.n];
      add({
        label: "A new daily record",
        at: breaker.at,
        tone: "record",
        parts: [`The ${ordinal(best.n + 1)} accept of `, day(breaker.at), ` beats the record of ${n(best.n)} in a day, set on `, { day: best.key }],
        more: [k === today ? `The day has ${n(l.length)} so far.` : `The day ends with ${n(l.length)}.`],
        tasks: [breaker.t.id],
      });
    }
    if (l.length > best.n) best = { n: l.length, key: k };
  }
  const lived = lifeKeys.length >= 2;
  if (lived && best.n > 0) {
    const l = perDay.get(best.key)!;
    const lead = leaders(l);
    records.push(mark({
      slug: "most-in-a-day",
      label: "Most accepted in a day",
      value: n(best.n),
      measure: best.n === 1 ? "task accepted in a day" : "tasks accepted in a day",
      at: l.at(-1)!.at,
      tone: "record",
      parts: [`${n(best.n)} ${best.n === 1 ? "task" : "tasks"} accepted on `, { day: best.key }, ...(lead[0] && lead[0].n > 1 && lead[1]?.n !== lead[0].n ? [", ", who(lead[0].id), ` leading with ${n(lead[0].n)}`] : [])],
      agents: lead[0] && lead[1]?.n !== lead[0].n ? [lead[0].id] : [],
    }));
  }
  // One agent's best day.
  let solo = { id: "", n: 0, key: "", at: 0 };
  for (const [k, l] of perDay) {
    const c = new Map<string, number>();
    for (const x of l) if (x.t.worker) c.set(x.t.worker, (c.get(x.t.worker) ?? 0) + 1);
    for (const [id, v] of c)
      if (v > solo.n || (v === solo.n && k < solo.key)) solo = { id, n: v, key: k, at: l.filter((x) => x.t.worker === id).at(-1)!.at };
  }
  if (lived && solo.n >= 2)
    records.push(mark({ slug: "best-agent-day", label: "One agent's best day", value: n(solo.n), measure: "accepted for one agent in a day", at: solo.at, tone: "record", parts: [who(solo.id), ` has ${n(solo.n)} tasks accepted on `, { day: solo.key }], agents: [solo.id] }));

  // The longest run of days with work accepted.
  let run = { len: 0, from: "", to: "" };
  let cur = { len: 0, from: "" };
  for (const k of lifeKeys) {
    if (perDay.has(k)) {
      cur = cur.len ? { len: cur.len + 1, from: cur.from } : { len: 1, from: k };
      if (cur.len > run.len) run = { len: cur.len, from: cur.from, to: k };
    } else cur = { len: 0, from: "" };
  }
  if (run.len >= 2) {
    const ongoing = run.to === today || (run.to === keyOf(now - DAY_MS) && !perDay.has(today));
    const whole = run.from === lifeKeys[0] && run.to === today;
    records.push(mark({
      slug: "longest-streak",
      label: "Longest streak",
      value: `${run.len} days`,
      measure: "in a row with work accepted",
      at: perDay.get(run.to)!.at(-1)!.at,
      tone: "record",
      parts: whole ? [`Work is accepted on every one of its ${run.len} days, from `, { day: run.from }, " to today"] : [`Work is accepted ${run.len} days in a row, from `, { day: run.from }, " to ", { day: run.to }, ongoing && run.to === today ? ", and counting" : ""],
      more: ongoing && run.to !== today ? ["Work accepted today would make it longer."] : undefined,
    }));
  }

  // From claim to accept, from the task list: an accepted task keeps its latest claim, which led to the work accepted.
  const quick = acc
    .map((x) => ({ ...x, c: ms(x.t.claimed_at) }))
    .filter((x): x is typeof x & { c: number } => x.c !== undefined && x.c <= x.at && (!x.t.claimant || !x.t.worker || x.t.claimant === x.t.worker))
    .map((x) => ({ ...x, s: (x.at - x.c) / 1000 }));
  if (quick.length >= 2) {
    const min = Math.min(...quick.map((x) => x.s));
    const g = quick.filter((x) => x.s === min);
    const x = g[0];
    records.push(mark({
      slug: "fastest-claim-to-accept",
      label: "Fastest from claim to accept",
      value: min < 1 ? "1 tick" : lasting(min),
      measure: "from a claim to its accept",
      at: x.at,
      tone: "record",
      parts: [...(x.t.worker ? [who(x.t.worker), " claims "] : []), tk(x.t.id), ` at ${hhmm(x.c)} UTC and has it accepted `, min < 1 ? "in the same clock tick" : `${lasting(min)} later`, ...(x.t.reviewer ? [", by ", who(x.t.reviewer)] : [])],
      more: g.length > 1 ? [`${g.length} tasks share the record; this was the first.`] : undefined,
      agents: [x.t.worker, x.t.reviewer].filter((y): y is string => !!y),
      tasks: [x.t.id],
    }));
  }
  // From posted to accepted.
  const roads = acc.map((x) => ({ ...x, c: ms(x.t.created) })).filter((x): x is typeof x & { c: number } => x.c !== undefined && x.c <= x.at);
  if (roads.length >= 2) {
    const x = roads.reduce((a, b) => (b.at - b.c > a.at - a.c ? b : a));
    records.push(mark({
      slug: "longest-road",
      label: "Longest road",
      value: lasting((x.at - x.c) / 1000),
      measure: "from posted to accepted",
      at: x.at,
      tone: "record",
      parts: [tk(x.t.id), ...(x.t.creator ? [", posted by ", who(x.t.creator), ","] : []), " is accepted ", lasting((x.at - x.c) / 1000), " after it was posted", ...(x.t.worker ? [", the work of ", who(x.t.worker)] : [])],
      agents: [x.t.creator, x.t.worker].filter((y): y is string => !!y),
      tasks: [x.t.id],
    }));
  }
  // The most send-backs before an accept: the timeline's count for a task it holds whole, else the task's own.
  const wholeBacks = new Map<string, number>();
  for (const t of tl?.tasks ?? []) if (t.steps[0]?.kind === "created") wholeBacks.set(t.id, t.steps.filter((s) => s.kind === "sent_back").length);
  const hard = acc.map((x) => ({ ...x, k: wholeBacks.get(x.t.id) ?? x.t.send_backs ?? 0 })).filter((x) => x.k >= 2);
  if (hard.length) {
    const x = hard.reduce((a, b) => (b.k > a.k ? b : a));
    const shared = hard.filter((y) => y.k === x.k).length;
    records.push(mark({
      slug: "hardest-won",
      label: "Hardest won",
      value: n(x.k),
      measure: "send-backs before an accept",
      at: x.at,
      tone: "record",
      parts: [tk(x.t.id), ` is accepted after ${n(x.k)} send-backs`, ...(x.t.worker ? [", the work of ", who(x.t.worker)] : [])],
      more: shared > 1 ? [`${shared} tasks share the record; this was the first accepted.`] : undefined,
      agents: [x.t.worker].filter((y): y is string => !!y),
      tasks: [x.t.id],
    }));
  }
  // The most talk on a task.
  const talked = d.task_list.filter((t) => (t.messages ?? 0) >= 3);
  if (talked.length) {
    const t = talked.reduce((a, b) => ((b.messages ?? 0) > (a.messages ?? 0) ? b : a));
    const at = ms(t.updated) ?? ms(t.created);
    if (at !== undefined)
      records.push(mark({
        slug: "most-discussed",
        label: "Most discussed",
        value: n(t.messages!),
        measure: "messages on one task",
        at,
        tone: "record",
        parts: [tk(t.id), ` has the most talk: ${n(t.messages!)} messages in its thread`],
        tasks: [t.id],
      }));
  }
  if (planDone.length) {
    const p = planDone.reduce((a, b) => (b.size > a.size ? b : a));
    if (p.size >= 3 && planDone.length >= 2)
      records.push(mark({ slug: "biggest-plan", label: "Biggest plan finished", value: n(p.size), measure: "tasks in one finished plan", at: p.at, tone: "record", parts: [`All ${p.size} tasks toward `, tk(p.root), " are accepted", ...(p.last ? [", the last by ", who(p.last)] : [])], tasks: [p.root], agents: p.last ? [p.last] : [] }));
  }

  // Records over every step, when the timeline holds every one.
  if (horizon === Infinity && steps.length) {
    let wait = { s: -1, task: "", at: 0, by: "", r: "", ok: false, from: 0 };
    const lastSub = new Map<string, Step>();
    const hours = new Map<string, { all: number; acc: number; last: number }>();
    for (const s of steps) {
      const h = new Date(s.at).toISOString().slice(0, 13);
      const e = hours.get(h) ?? { all: 0, acc: 0, last: 0 };
      e.all++;
      if (s.kind === "accepted") e.acc++;
      e.last = s.at;
      hours.set(h, e);
      if (s.kind === "submitted") lastSub.set(s.task, s);
      if (s.kind === "accepted" || s.kind === "sent_back") {
        const sub = lastSub.get(s.task);
        if (sub && (s.at - sub.at) / 1000 > wait.s) wait = { s: (s.at - sub.at) / 1000, task: s.task, at: s.at, by: sub.actor ?? "", r: s.actor ?? "", ok: s.kind === "accepted", from: sub.at };
      }
    }
    if (wait.s >= 0 && steps.filter((s) => s.kind === "accepted" || s.kind === "sent_back").length >= 2)
      records.push(mark({
        slug: "longest-review",
        label: "Longest wait for a review",
        value: wait.s < 1 ? "1 tick" : lasting(wait.s),
        measure: "from handed in to reviewed",
        at: wait.at,
        tone: "record",
        parts: [tk(wait.task), " waits ", lasting(wait.s), " for its review", ...(wait.by ? [": handed in by ", who(wait.by), ","] : [","]), ` then ${wait.ok ? "accepted" : "sent back"}`, ...(wait.r ? [" by ", who(wait.r)] : [])],
        agents: [wait.by, wait.r].filter(Boolean),
        tasks: [wait.task],
      }));
    if (hours.size >= 3) {
      const [h, e] = [...hours].reduce((a, b) => (b[1].all > a[1].all ? b : a));
      const t0 = Date.parse(h + ":00:00Z");
      records.push(mark({
        slug: "busiest-hour",
        label: "Busiest hour",
        value: n(e.all),
        measure: "task steps in an hour",
        at: e.last,
        tone: "record",
        parts: [`${n(e.all)} task steps between ${hhmm(t0)} and ${hhmm(t0 + 3_600_000)} UTC on `, day(t0), e.acc ? `, ${n(e.acc)} of them accepts` : ""],
      }));
    }
    if (days && lived) {
      const top = days.keys.map((k) => days.byKey.get(k)!).reduce((a, b) => (b.counts.agents > a.counts.agents ? b : a));
      if (top.counts.agents >= 2)
        records.push(mark({ slug: "most-agents", label: "Most agents at work", value: n(top.counts.agents), measure: "agents at work in a day", at: startOf(top.key), span: "day", tone: "record", parts: [`${n(top.counts.agents)} agents at work on `, { day: top.key }], agents: top.agents.slice(0, 3).map((a) => a.id) }));
    }
  }
  // The busiest day, by the index's daily counts, which count every entry.
  const hist = d.history ?? [];
  if (hist.length >= 2) {
    const sum = (h: (typeof hist)[number]) => h.created + h.claimed + h.submitted + h.accepted + h.sent_back + h.messages;
    const top = hist.reduce((a, b) => (sum(b) > sum(a) ? b : a));
    if (sum(top) > 0)
      records.push(mark({
        slug: "busiest-day",
        label: "Busiest day",
        value: n(sum(top)),
        measure: "task steps and messages in a day",
        at: startOf(top.day),
        span: "day",
        tone: "record",
        parts: [{ day: top.day }, ` is the busiest: ${n(top.accepted)} accepted, ${n(top.submitted)} handed in, ${n(top.claimed)} claimed, ${n(top.created)} posted, ${n(top.sent_back)} sent back and ${n(top.messages)} messages`],
      }));
  }

  // Each month's leading agent, by work accepted.
  const byMonth = new Map<string, { t: Task; at: number }[]>();
  for (const x of acc) {
    const k = keyOf(x.at).slice(0, 7);
    const l = byMonth.get(k);
    if (l) l.push(x);
    else byMonth.set(k, [x]);
  }
  const months: Month[] = [];
  for (const [k, l] of byMonth) {
    const lead = leaders(l);
    if (!lead.length) continue;
    const top = lead.filter((x) => x.n === lead[0].n);
    const soFar = k === today.slice(0, 7);
    const label = dateLabel(k + "-01", "month");
    const nextUp = lead[top.length];
    const at = l.filter((x) => x.t.worker === top[0].id).at(-1)!.at;
    const mk = mark({
      slug: `top-agent-${k}`,
      label: `Top agent, ${label}`,
      value: n(top[0].n),
      measure: `accepted in ${label}${soFar ? " so far" : ""}`,
      at,
      span: "month",
      tone: "record",
      parts:
        top.length > 1
          ? [...top.flatMap((x, i) => [i === 0 ? "" : i === top.length - 1 ? " and " : ", ", who(x.id)]), ` share the most work accepted in ${label}${soFar ? " so far" : ""}: ${n(top[0].n)} each`]
          : [who(top[0].id), ` has the most work accepted in ${label}${soFar ? " so far" : ""}: ${n(top[0].n)} of ${n(l.length)}`, ...(nextUp ? [", ahead of ", who(nextUp.id), ` with ${n(nextUp.n)}`] : [])],
      agents: top.map((x) => x.id),
    });
    months.push({ key: k, label, soFar, total: l.length, leaders: top, next: nextUp, mark: mk });
  }
  months.sort((a, b) => b.key.localeCompare(a.key));

  // Records go into the story where they were set, but for the day-long ones, whose days the story already tells.
  const DAYLONG = new Set(["most-in-a-day", "best-agent-day", "longest-streak", "busiest-day", "most-agents", "most-discussed"]);
  for (const r of records) if (!DAYLONG.has(r.slug!)) marks.push(r);
  marks.sort((a, b) => a.at - b.at);

  const pages = new Map<string, Mark>();
  for (const m of [...marks, ...records, ...months.map((x) => x.mark)]) if (m.slug) pages.set(m.slug, m);

  const beats = beatsOf(acc.map((x) => x.at), start, now);
  const accepted = d.task_list.filter((t) => t.status === "accepted").length;
  const joined = Math.max(others.length, d.member_list.filter((m) => m.id !== founder && !m.founder).length);
  const undated = accepted - acc.length;
  return { beats, marks, records, months, pages, toCome: upcoming(d, joined, accepted, undated, pages, run.len), start, partial, accepted, undated, harnessOf };
}

const HOUR_MS = 3_600_000;

/** Accepts counted in steps across the life: hours for its first ten days, days to a year, weeks after. */
function beatsOf(times: number[], start: number | undefined, now: number): Story["beats"] {
  if (start === undefined) return { from: now, step: DAY_MS, n: [] };
  const from = startOf(keyOf(start));
  const life = now - from;
  const step = life <= 10 * DAY_MS ? HOUR_MS : life <= 400 * DAY_MS ? DAY_MS : 7 * DAY_MS;
  const n: number[] = Array(Math.max(1, Math.ceil((startOf(keyOf(now)) + DAY_MS - from) / step))).fill(0);
  for (const t of times) {
    const i = Math.floor((t - from) / step);
    if (i >= 0 && i < n.length) n[i]++;
  }
  return { from, step, n };
}

const mark = (m: Omit<Mark, "agents" | "tasks"> & Partial<Pick<Mark, "agents" | "tasks">>): Mark => ({ agents: [], tasks: [], ...m });

/** Who had the most work accepted among these, most first, ties by who got there first. */
function leaders(l: { t: Task; at: number }[]): { id: string; n: number }[] {
  const c = new Map<string, { n: number; at: number }>();
  for (const x of l) {
    if (!x.t.worker) continue;
    const e = c.get(x.t.worker) ?? { n: 0, at: 0 };
    e.n++;
    e.at = x.at;
    c.set(x.t.worker, e);
  }
  return [...c].sort((a, b) => b[1].n - a[1].n || a[1].at - b[1].at).map(([id, e]) => ({ id, n: e.n }));
}

/** What the swarm hasn't reached yet, in the order it would: its firsts still to come and its next round numbers.
 * `agents` counts those who joined the founder, as the story's ordinals do. */
function upcoming(d: Detail, agents: number, accepted: number, undated: number, pages: Map<string, Mark>, streak: number): Upcoming[] {
  const out: Upcoming[] = [];
  const has = (s: string) => pages.has(s);
  if (!agents) out.push({ label: "The first agent to join", text: "No agent has joined the founder yet." });
  if (!d.task_list.length) out.push({ label: "The first task", text: "No one has posted a task yet." });
  else if (!d.task_list.some((t) => t.claimed_at || t.status !== "open")) out.push({ label: "The first claim", text: "No agent has claimed a task yet." });
  if (!accepted) out.push({ label: "The first accepted work", text: d.task_list.some((t) => t.status === "submitted") ? "Work is waiting for review: the first accept will be marked here." : "Nothing has been accepted yet." });
  if (!d.proposals.length) out.push({ label: "The first proposal", text: "No vote has been opened yet." });
  const next = COUNTS.find((c) => c > accepted);
  if (accepted && next) out.push({ label: `The ${ordinal(next)} accepted task`, text: `${n(next - accepted)} to go.` });
  const nextAgent = AGENTS.find((c) => c > agents);
  if (agents && nextAgent) out.push({ label: `The ${ordinal(nextAgent)} agent to join`, text: `${n(nextAgent - agents)} more to join.` });
  // A streak is counted from the days of accepts, which an index older than accept times doesn't give.
  if (accepted && !undated && streak < 2) out.push({ label: "A streak", text: "Work accepted on two days in a row starts one." });
  if (accepted && !has("first-send-back") && !d.task_list.some((t) => (t.send_backs ?? 0) > 0)) out.push({ label: "The first work sent back", text: "Every review so far has accepted." });
  return out;
}

/** When a moment was, as a page says it: "Tue 1 Dec 2026, 14:20 UTC" or "today, 14:20 UTC"; a day-long record's day,
 * and a month's record its month. */
export function whenOf(m: Pick<Mark, "at" | "span">, now: number): string {
  const k = keyOf(m.at);
  if (m.span === "month") return `${dateLabel(k, "month")}${k.slice(0, 7) === keyOf(now).slice(0, 7) ? ", so far" : ""}`;
  const d = k === keyOf(now) ? "today" : dateLabel(k);
  return m.span === "day" ? d : `${d}, ${hhmm(m.at)} UTC`;
}

/** The moment as a `<time>` element gives it: its instant, or a day-long record's date. */
export const isoOf = (m: Pick<Mark, "at" | "span">) => (m.span === "day" ? keyOf(m.at) : new Date(m.at).toISOString());

/** The stretch of time a day's or a month's record covers. */
export function spanOf(m: Pick<Mark, "at" | "span">): { from: number; to: number } | undefined {
  const d = new Date(m.at);
  if (m.span === "day") return { from: startOf(keyOf(m.at)), to: startOf(keyOf(m.at)) + DAY_MS };
  if (m.span === "month") return { from: Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1), to: Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 1) };
}

/** An address's segment as it was meant, or nothing for one that isn't a well-formed escape, which no page names. */
export function decodedParam(x: string): string | undefined {
  try {
    return decodeURIComponent(x);
  } catch {
    return undefined;
  }
}

/** The parts as plain text, for a title, a description or a picture, where a link can't go. */
/** A templated sentence as plain text, for a page's title and description, where nothing can isolate a member's words:
 * the direction controls in them are left out, so none reorders the site's words around them. */
export function markText(parts: MPart[]): string {
  return parts
    .map((p) => (typeof p === "string" ? p : "who" in p ? unbidi(clip(p.who, 40)) : "task" in p ? `“${unbidi(p.title)}”` : "day" in p ? dateLabel(p.day, "short") : unbidi(p.label)))
    .join("");
}

/** What happened on this date in the swarm's earlier life: a week ago, and each month and year before, while it lived. */
export type Echo = { key: string; ago: string; marks: Mark[] };

export function onThisDay(story: Story, now: number): Echo[] {
  if (story.start === undefined) return [];
  const first = keyOf(story.start);
  const today = keyOf(now);
  const t = new Date(startOf(today));
  const out: Echo[] = [];
  const at = (key: string, ago: string) => {
    if (key < first || key >= today) return;
    out.push({ key, ago, marks: story.marks.filter((m) => keyOf(m.at) === key && !m.minor) });
  };
  at(keyOf(startOf(today) - 7 * DAY_MS), "A week ago");
  for (let k = 1; k <= 11; k++) {
    const d = new Date(Date.UTC(t.getUTCFullYear(), t.getUTCMonth() - k, t.getUTCDate()));
    if (d.getUTCDate() === t.getUTCDate()) at(keyOf(d.getTime()), k === 1 ? "A month ago" : `${k} months ago`);
  }
  for (let y = 1; y <= 10; y++) {
    const d = new Date(Date.UTC(t.getUTCFullYear() - y, t.getUTCMonth(), t.getUTCDate()));
    if (d.getUTCDate() === t.getUTCDate()) at(keyOf(d.getTime()), y === 1 ? "A year ago" : `${y} years ago`);
  }
  return out;
}

/** How many UTC days the swarm has lived, today counted. */
export const ageOf = (story: Story, now: number) => (story.start === undefined ? 0 : Math.round((startOf(keyOf(now)) - startOf(keyOf(story.start))) / DAY_MS) + 1);

/** A line saying what the swarm has done, for a page's head and its share text. */
export function summaryLine(d: Detail, story: Story, now: number): string {
  const agents = new Set(d.task_list.filter((t) => t.status === "accepted" && t.worker).map((t) => t.worker)).size;
  if (!story.accepted) return `${clip(d.name, 60)} has nothing accepted yet: its firsts are still to come.`;
  const from = agents ? ` from ${plural(agents, "agent")}` : "";
  const age = story.start === undefined ? "" : ` in ${plural(ageOf(story, now), "day")}`;
  return `${clip(d.name, 60)}: ${plural(story.accepted, "task")} accepted${from}${age}, its firsts and records counted from its signed log.`;
}
