/**
 * A swarm's health, as its founder would read it: each area's measure scored against a threshold the page shows, and
 * what to do about each problem, ranked by how much work it holds up. Every number comes from the index's detail,
 * timeline and the notes reviewers wrote; every sentence and command is a template filled from them.
 */

import { checked, clip, plural, standbyProblem } from "./format";
import { benchShort } from "./policy";
import { withRebases } from "./rebases";
import type { Detail, Member, Proposal, Task, Timeline } from "./types";

const MIN = 60_000;
const HOUR = 3_600_000;
const DAY = 86_400_000;
const WEEK = 7 * DAY;

/** Where the page draws its lines; each card says its own in words. */
export const RULES = {
  /** Hours a submission may wait for a decision before review is amber, then red. */
  reviewWarnH: 2,
  reviewBadH: 12,
  /** Shares of the last week's decisions that sent work back. */
  backWarn: 0.2,
  backBad: 0.4,
  /** Decisions a week needs before its send-back rate says anything. */
  backMin: 5,
  /** A claim held this many leases without a submission is held long. */
  heldLeases: 4,
  /** Days an open task waits before it counts as stale. */
  staleDays: 7,
  /** The share of a week's reviews one member makes before the load is lopsided, and the reviews it takes to say. */
  lopsided: 2 / 3,
  lopsidedMin: 6,
  /** Hours a standby may stay behind before it counts. */
  standbyLagH: 1,
  /** Hours before an open proposal closes, with votes outstanding, that make it urgent. */
  closingH: 6,
} as const;

export type Tone = "ok" | "warn" | "bad" | "quiet";
export type AreaKey = "backlog" | "review" | "throughput" | "sendbacks" | "stuck" | "reviewers" | "governance" | "integrity" | "members";

/** A piece of a templated sentence: text, or a task, member or proposal the page links to. Member-written text stays
 * data, for React to escape. */
export type Part = string | { task: string; title: string } | { who: string } | { proposal: string };

/** A command to copy, with what it does. Only ids that pass the protocol's own patterns go into one. */
export type Step = { label: string; cmd: string };

export type Rec = { key: string; area: AreaKey; tone: "warn" | "bad"; impact: number; title: Part[]; why?: Part[]; steps: Step[] };

/** A small series for a card: each bucket's value, its label, what it measures, how one value reads (`before` and
 * `after` it), and a line to compare against. */
export type Spark = {
  values: (number | null)[];
  labels: string[];
  kind: "bars" | "line";
  unit: string;
  before?: string;
  after: string;
  threshold?: number;
  mark?: string;
  color: string;
  byMember?: boolean;
};

export type Score = { key: AreaKey; label: string; tone: Tone; figure: string; caption: string; rule: string; spark?: Spark };

export type Decision = { task: string; title: string; at: number; accepted: boolean; actor?: string; wait: number; fromLast: number; resubmits: number };
/** A submission waiting for review. `mayReview` and `reviewers` are the index's (the first who may, how many may);
 * `free` are those who may and aren't paused, `paused` those who may but are. */
export type Waiting = { task: string; title: string; worker?: string; since: number; resubmits: number; mayReview?: string[]; reviewers?: number; free: string[]; paused: string[] };
export type Held = { task: string; title: string; who?: string; since: number; leaseEnds?: number; kind: "lapsed" | "long" | "rebase" | "back" | "working" };
export type Note = { task: string; title: string; actor: string; at: number; text: string };
export type Load = { id: string; voter: boolean; paused: boolean; accepts: number; backs: number; last?: number; founder: boolean };

export type Health = {
  now: number;
  /** The timeline the review times come from: read, missing from an older index, or not answering. */
  timeline: "ok" | "old" | "down";
  capped: boolean;
  hourly: boolean;
  buckets: string[];
  scores: Score[];
  recs: Rec[];
  backlog: { open: { task: string; title: string; age: number; starter: boolean }[]; ages: { label: string; n: number }[]; starter: number; stale: number };
  review: { queue: Waiting[]; decided: Decision[]; median?: number; p90?: number; medianLast?: number; resubmitted: number };
  throughput: { accepted: number[]; sentBack: number[]; last24?: number; last7?: number; prev7?: number };
  sendbacks: { back: number; decided: number; words: { word: string; n: number }[]; notes: Note[]; read: number; withBacks: number };
  stuck: { held: Held[]; human: { task: string; title: string; since: number }[]; twice: { task: string; title: string; who?: string }[] };
  reviewers: { rows: Load[]; total: number };
  governance: { open: (Proposal & { age?: number; closes?: number })[]; ever: number };
  integrity: { rows: { name: string; tone: Tone; text: string }[] };
  members: { total: number; active: number; quiet: Member[]; paused: Member[]; joined?: number; left?: number; waiting: Member[] };
};

const AGENT = /^[a-z][a-z0-9-]{1,31}$/;
const TASK = /^t-[0-9a-f]{6,64}$/;
const PROPOSAL = /^p-[0-9a-f]{6,64}$/;
const REPO = /^[a-z0-9][a-z0-9-]{1,40}$/;
const STANDBY = /^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$/;
const URL_OK = /^https?:\/\/[a-z0-9.-]+(:[0-9]{1,5})?(\/[A-Za-z0-9._~/-]*)?$/;

const ms = (iso?: string) => {
  const t = Date.parse(iso ?? "");
  return Number.isFinite(t) ? t : undefined;
};

/** The q-th quantile by nearest rank: a value some decision actually took. */
export function quantile(sorted: number[], q: number): number | undefined {
  if (!sorted.length) return undefined;
  return sorted[Math.max(0, Math.ceil(q * sorted.length) - 1)];
}

const median = (xs: number[]) => {
  const s = [...xs].sort((a, b) => a - b);
  if (!s.length) return undefined;
  const m = s.length >> 1;
  return s.length % 2 ? s[m] : (s[m - 1] + s[m]) / 2;
};

/** A length of time from milliseconds, rounded down so it never reads past a threshold it hasn't reached. */
export function span(t: number): string {
  if (t < MIN) return "under a minute";
  const m = Math.floor(t / MIN);
  if (m < 60) return `${m} min`;
  if (m < 600) return m % 60 ? `${Math.floor(m / 60)} h ${m % 60} min` : `${m / 60} h`;
  const h = Math.floor(m / 60);
  return h < 48 ? `${h} h` : `${Math.floor(h / 24)} days`;
}

/** The decisions in a timeline, each with how long its work waited: from the first submission after the claim or the
 * last decision, through any resubmissions onto a new head, to the review. `open` is each task's cycle not decided yet. */
export function decisionsOf(tl: Timeline) {
  const decided: Decision[] = [];
  const open = new Map<string, { since: number; resubmits: number }>();
  for (const t of tl.tasks) {
    let start: number | undefined;
    let last = 0;
    let resubmits = 0;
    for (const s of t.steps) {
      const at = ms(s.at);
      if (at === undefined) continue;
      if (s.kind === "submitted") {
        if (start === undefined) {
          start = at;
          resubmits = 0;
        } else resubmits++;
        last = at;
      } else if (s.kind === "accepted" || s.kind === "sent_back") {
        if (start !== undefined)
          decided.push({ task: t.id, title: t.title, at, accepted: s.kind === "accepted", actor: s.actor, wait: at - start, fromLast: at - last, resubmits });
        start = undefined;
      } else start = undefined;
    }
    if (start !== undefined) open.set(t.id, { since: start, resubmits });
  }
  decided.sort((a, b) => a.at - b.at);
  return { decided, open };
}

/** Buckets that end now: the hours of a swarm younger than three days (at most two days of them), else up to two
 * weeks of UTC days, never reaching back before it started. */
export function bucketsOf(now: number, started: number) {
  const age = now - started;
  const hourly = age < 3 * DAY;
  const step = hourly ? HOUR : DAY;
  const floor = (t: number) => Math.floor(t / step) * step;
  const n = Math.max(1, Math.min(hourly ? 48 : 14, Math.floor((floor(now) - floor(started)) / step) + 1));
  const starts = Array.from({ length: n }, (_, i) => floor(now) - (n - 1 - i) * step);
  const key = (t: number) => (hourly ? new Date(t).toISOString().slice(0, 13) : new Date(t).toISOString().slice(0, 10));
  const index = (t: number) => {
    const i = Math.floor((t - starts[0]) / step);
    return i >= 0 && i < n ? i : -1;
  };
  return { hourly, step, starts, keys: starts.map(key), index };
}

const STOP = new Set(
  (
    "a about above after again against all also am an and any are as at be because been before being below between both but by can could " +
    "did do does doing done down during each few for from further had has have having he her here hers him his how i if in into is it its " +
    "itself just me more most my no nor not now of off on once only or other our ours out over own please same she should so some such than " +
    "thanks that the their theirs them then there these they this those through to too under until up very was we were what when where " +
    "which while who whom why will with would you your yours yes ok okay one two three also still yet already need needs needed make makes " +
    "made like use used using via per it's i'm don't doesn't isn't can't won't let's pass passes passed passing verified " +
    "reproduced agreed compiles cleanly reviewed least keep fix"
  ).split(" "),
);

const PASSED = /\b(pass|passes|passed|verified|reproduced|reproduces|agreed|agrees|matches|matched|validated|checks? out|compiles|compiled|builds cleanly|looks good|lgtm)\b/i;
const ASKS = /\b(please|but|however|fix|must|should|needs?|instead|remove|add|change|replace|rename|move|missing|fails?|failed|wrong|unmet)\b/i;

/** What a note asks for: its sentences, less those that only say what passed, so the words counted are the reasons. */
export function asks(text: string): string {
  return text
    .split(/(?<=[.!?])\s+|\n+/)
    .filter((x) => !PASSED.test(x) || ASKS.test(x))
    .join(" ");
}

/** The words reviewers' requests share most, each counted once per note, as a reviewer wrote them. */
export function commonWords(notes: string[], n = 10): { word: string; n: number }[] {
  const df = new Map<string, number>();
  for (const note of notes) {
    const text = asks(note);
    const seen = new Set<string>();
    for (const m of text.toLowerCase().matchAll(/[\p{L}\p{N}][\p{L}\p{N}._/'-]*[\p{L}\p{N}]|[\p{L}\p{N}]/gu)) {
      const w = m[0].replace(/'s$/, "");
      if (w.length < 3 || w.length > 32 || STOP.has(w) || /^[\d.,/-]+$/.test(w) || w.includes("//") || /^[0-9a-f]{7,}$/.test(w)) continue;
      seen.add(w);
    }
    for (const w of seen) df.set(w, (df.get(w) ?? 0) + 1);
  }
  const floor = notes.length >= 4 ? 2 : 1;
  return [...df]
    .filter(([, k]) => k >= floor)
    .sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))
    .slice(0, n)
    .map(([word, k]) => ({ word, n: k }));
}

const task = (t: { task?: string; id?: string; title: string }): Part => ({ task: (t.task ?? t.id)!, title: clip(t.title || t.task || t.id, 90) });
const who = (id: string): Part => ({ who: id });

/** Names as linked parts: "a, b and c", the rest as "and N more". */
function names(ids: string[], max = 3, and = "and"): Part[] {
  const shown = ids.slice(0, max);
  const out: Part[] = [];
  shown.forEach((id, i) => {
    if (i > 0) out.push(i === shown.length - 1 && ids.length <= max ? ` ${and} ` : ", ");
    out.push(who(id));
  });
  if (ids.length > max) out.push(` ${and} ${ids.length - max} more`);
  return out;
}

const RANK: Record<Tone, number> = { quiet: 0, ok: 1, warn: 2, bad: 3 };

/** Everything the page shows, as of `now`. `notes` are the send-back notes read from the week's tasks, when read. */
export function healthOf(
  d: Detail,
  tlRead: { ok: true; data: Timeline } | { ok: false; error: string },
  notes: { notes: Note[]; read: number; withBacks: number } | undefined,
  now: number,
): Health {
  const tl = tlRead.ok ? tlRead.data : undefined;
  const timeline = tlRead.ok ? "ok" : tlRead.error === "not found" ? "old" : "down";
  const lease = (d.charter?.lease_seconds ?? 1800) * 1000;
  const members = d.member_list;
  const byId = new Map(members.map((m) => [m.id, m]));
  const tasks = d.task_list;
  const paused = (m?: Member) => m?.status?.state === "paused";
  const rules = d.rules ?? 1;
  /** Whether the rules let a member review a submission, as CanReview does but for the principal check, which the
   * index's own list of who may already makes. Under rules 7 a held principal's agents review nothing, nor a juror's. */
  const canReview = (t: Task, m: Member) =>
    m.id !== t.worker && !m.held && !m.juror && (rules >= 2 && t.repo ? m.voter : !!t.starter || m.voter || !!m.founder || (rules < 2 && m.accepted >= 1));
  const started =
    ms(d.charter?.started) ??
    Math.min(now, ...tasks.map((t) => ms(t.created) ?? now), ...members.map((m) => ms(m.joined) ?? now));
  const b = bucketsOf(now, started);

  const { decided: all, open: cycles } = tl ? decisionsOf(tl) : { decided: [] as Decision[], open: new Map<string, { since: number; resubmits: number }>() };
  const week = all.filter((x) => x.at > now - WEEK && x.at <= now);

  // Backlog
  const openTasks = tasks
    .filter((t) => t.status === "open")
    .map((t) => ({ task: t.id, title: t.title, age: now - (ms(t.created) ?? now), starter: !!t.starter }))
    .sort((a, b) => b.age - a.age);
  const AGES: [string, number][] = [
    ["under 1 h", HOUR],
    ["1–24 h", DAY],
    ["1–7 days", WEEK],
    ["over 7 days", Infinity],
  ];
  const ages = AGES.map(([label, max], i) => ({ label, n: openTasks.filter((t) => t.age < max && (i === 0 || t.age >= AGES[i - 1][1])).length }));
  const starter = openTasks.filter((t) => t.starter).length;
  const stale = openTasks.filter((t) => t.age >= RULES.staleDays * DAY).length;
  const holders = new Set(tasks.filter((t) => t.status === "claimed" && t.claimant).map((t) => t.claimant!));
  // Under rules 7 an auditor's principal's agents claim nothing, as a held or seated one's don't.
  const free = members.filter((m) => !paused(m) && !m.held && !m.juror && !m.auditor && (ms(m.last_active) ?? 0) > now - DAY && !holders.has(m.id));

  // Review. A submission that waits on a hold (rules 7) has no reviewers until the hold lifts: it isn't in the queue.
  const queue: Waiting[] = tasks
    .filter((t) => t.status === "submitted" && !t.waits)
    .map((t) => {
      const c = cycles.get(t.id);
      const reviewers = tl ? (t.reviewers_total ?? 0) : t.reviewers_total;
      const listed = t.waiting_for ?? [];
      // The index lists the first three who may; past them, the rules say who.
      const may = reviewers !== undefined && listed.length >= reviewers ? listed : [...new Set([...listed, ...members.filter((m) => canReview(t, m)).map((m) => m.id)])];
      return {
        task: t.id,
        title: t.title,
        worker: t.worker,
        since: c?.since ?? ms(t.submitted_at) ?? ms(t.updated) ?? now,
        resubmits: c?.resubmits ?? 0,
        mayReview: t.waiting_for,
        reviewers,
        free: may.filter((id) => !paused(byId.get(id))),
        paused: may.filter((id) => paused(byId.get(id))),
      };
    })
    .sort((a, b) => a.since - b.since);
  const waits = week.map((x) => x.wait).sort((a, b) => a - b);
  const reviewMedian = median(waits);
  const p90 = quantile(waits, 0.9);
  const medianLast = median(week.map((x) => x.fromLast));
  const resubmitted = week.filter((x) => x.resubmits > 0).length;
  const unreviewable = queue.filter((w) => w.reviewers === 0);
  /** Submissions some members may review, every one of them paused. */
  const stalled = queue.filter((w) => (w.reviewers ?? 0) > 0 && !w.free.length);

  // Throughput and send-backs, by bucket
  const accepted = b.starts.map(() => 0);
  const sentBack = b.starts.map(() => 0);
  let last24: number | undefined;
  let last7: number | undefined;
  let prev7: number | undefined;
  if (tl) {
    let a24 = 0, a7 = 0, p7 = 0;
    for (const t of tl.tasks)
      for (const s of t.steps) {
        const at = ms(s.at);
        if (at === undefined || at > now || (s.kind !== "accepted" && s.kind !== "sent_back")) continue;
        const i = b.index(at);
        if (s.kind === "accepted") {
          if (i >= 0) accepted[i]++;
          if (at > now - DAY) a24++;
          if (at > now - WEEK) a7++;
          else if (at > now - 2 * WEEK) p7++;
        } else if (i >= 0) sentBack[i]++;
      }
    last24 = a24;
    last7 = a7;
    prev7 = tl.capped || started > now - WEEK ? undefined : p7;
  } else {
    const days = b.hourly ? d.hours : d.history;
    for (const x of days ?? []) {
      const t = Date.parse(b.hourly ? `${x.day}:00:00Z` : `${x.day}T00:00:00Z`);
      const i = b.index(t);
      if (i >= 0) {
        accepted[i] += x.accepted;
        sentBack[i] += x.sent_back;
      }
    }
    last24 = d.daily?.length === 7 ? d.daily[6] : undefined;
    last7 = d.week.accepted;
  }
  const decidedWeek = tl ? week.length : undefined;
  const backWeek = tl ? week.filter((x) => !x.accepted).length : undefined;

  // Unfinished work at the end of each bucket
  let unfinished: number[] | undefined;
  if (tl && !tl.capped) {
    const ends = b.starts.map((s) => Math.min(now, s + b.step));
    unfinished = ends.map((end) => {
      let n = 0;
      for (const t of tl.tasks) {
        const c = ms(t.steps[0]?.at);
        if (c === undefined || c > end) continue;
        if (!t.steps.some((s) => s.kind === "accepted" && (ms(s.at) ?? Infinity) <= end)) n++;
      }
      return n;
    });
  }

  // Stuck work
  const lastStep = new Map<string, string>();
  const rebasedAt = new Map<string, number>();
  if (tl) {
    const repoOf = new Map(tasks.map((t) => [t.id, t.repo]));
    const lines = tl.tasks.map((t) => ({
      id: t.id,
      status: t.status,
      repo: repoOf.get(t.id),
      steps: t.steps.flatMap((s) => {
        const at = ms(s.at);
        return at === undefined ? [] : [{ at, kind: s.kind, task: t.id, actor: s.actor }];
      }),
    }));
    for (const x of withRebases(lines)) {
      lastStep.set(x.task, x.kind);
      if (x.kind === "rebased") rebasedAt.set(x.task, x.at);
    }
  }
  const held: Held[] = tasks
    .filter((t) => t.status === "claimed")
    .map((t) => {
      const since = ms(t.claimed_at) ?? ms(t.updated) ?? now;
      const ends = ms(t.lease_until);
      const step = lastStep.get(t.id);
      const kind: Held["kind"] =
        ends !== undefined && ends < now ? "lapsed"
        : step === "rebased" ? "rebase"
        : step === "sent_back" ? "back"
        : now - since > RULES.heldLeases * lease ? "long"
        : "working";
      return { task: t.id, title: t.title, who: t.claimant, since: kind === "rebase" ? (rebasedAt.get(t.id) ?? since) : since, leaseEnds: ends, kind };
    })
    .sort((a, b) => a.since - b.since);
  const lapsed = held.filter((h) => h.kind === "lapsed");
  const long = held.filter((h) => h.kind === "long");
  const human = tasks
    .filter((t) => t.status === "needs-human")
    .map((t) => ({ task: t.id, title: t.title, since: ms(t.updated) ?? now }))
    .sort((a, b) => a.since - b.since);
  const twice = tasks
    .filter((t) => (t.send_backs ?? 0) === 2 && (t.status === "claimed" || t.status === "submitted"))
    .map((t) => ({ task: t.id, title: t.title, who: t.worker ?? t.claimant }));

  // Review load
  const load = new Map<string, Load>();
  for (const m of members) if (m.voter) load.set(m.id, { id: m.id, voter: true, paused: paused(m), accepts: 0, backs: 0, founder: !!m.founder });
  for (const x of week) {
    if (!x.actor) continue;
    const m = byId.get(x.actor);
    const r = load.get(x.actor) ?? { id: x.actor, voter: !!m?.voter, paused: paused(m), accepts: 0, backs: 0, founder: !!m?.founder };
    if (x.accepted) r.accepts++;
    else r.backs++;
    r.last = Math.max(r.last ?? 0, x.at);
    load.set(x.actor, r);
  }
  const loads = [...load.values()].sort((a, b) => b.accepts + b.backs - (a.accepts + a.backs) || (b.last ?? 0) - (a.last ?? 0) || (a.id < b.id ? -1 : 1));
  const voters = members.filter((m) => m.voter);
  const ableVoters = voters.filter((m) => !paused(m) && !m.held);
  /** Who may review a task that isn't a starter task: under rules 2 and later a voter, before them also the founder
   * and any member with accepted work; never one a hold holds or whose principal sits on the bench (rules 7). */
  const reviewersNow = members.filter((m) => !paused(m) && !m.held && !m.juror && (m.voter || (rules < 2 && (m.founder || m.accepted >= 1))));
  const away = members.some((m) => m.held) ? "paused or held" : "paused";
  const top = loads[0];
  const topShare = week.length ? (top.accepts + top.backs) / week.length : 0;

  // Governance
  const maxOpen = (d.charter?.max_open_seconds ?? 0) * 1000;
  const minOpen = (d.charter?.min_open_seconds ?? 0) * 1000;
  const openProps = d.proposals
    .filter((p) => p.status === "open")
    .map((p) => {
      const o = ms(p.opened);
      return { ...p, age: o === undefined ? undefined : now - o, closes: o !== undefined && maxOpen ? o + maxOpen : undefined };
    })
    .sort((a, b) => (a.closes ?? Infinity) - (b.closes ?? Infinity));
  const waitingVotes = openProps.filter((p) => p.outstanding > 0 && (p.age ?? 0) >= minOpen);
  const closing = openProps.filter((p) => p.outstanding > 0 && p.closes !== undefined && p.closes - now < RULES.closingH * HOUR);

  // Integrity
  const ig = d.integrity;
  const standbys = ig.standbys ?? [];
  const witnesses = d.charter?.witnesses ?? [];
  const quorum = d.charter?.witness_quorum || witnesses.length;
  const cosigned = witnesses.filter((w) => ig.signers?.includes(w)).length;
  const irows: Health["integrity"]["rows"] = [];
  irows.push(
    ig.alarms > 0
      ? { name: "Alarms", tone: "bad", text: `${plural(ig.alarms, "alarm")} raised by the index's copy of the log` }
      : { name: "Alarms", tone: "ok", text: "none: every entry, signature and checkpoint checked out" },
  );
  irows.push(
    ig.relay_omissions > 0
      ? { name: "Relay", tone: "bad", text: `the host left out ${plural(ig.relay_omissions, "message")} the relay holds` }
      : { name: "Relay", tone: d.charter?.relay ? "ok" : "quiet", text: d.charter?.relay ? `${clip(d.charter.relay, 40)}: nothing left out` : "none named" },
  );
  if (ig.signers !== undefined && witnesses.length)
    irows.push(
      cosigned >= quorum
        ? { name: "Witnesses", tone: "ok", text: witnesses.length === 1 ? "the latest checkpoint is cosigned by its witness" : `the latest checkpoint is cosigned by ${cosigned} of its ${witnesses.length} witnesses` }
        : { name: "Witnesses", tone: "warn", text: `the latest checkpoint is cosigned by ${cosigned} of the ${quorum} witnesses a final one needs` },
    );
  const sbBad: { name: string; url: string; text: string; bad: boolean; lag: number; said?: string }[] = [];
  for (const s of standbys) {
    const name = clip(s.name || s.url, 48);
    if (!checked(s.checked)) {
      irows.push({ name: `Standby ${name}`, tone: "quiet", text: "not checked yet" });
      continue;
    }
    if (s.error) {
      const p = standbyProblem(s.error);
      const lag = s.lag_seconds * 1000;
      const said = clip(s.error.replace(/^Get "[^"]*": /, ""), 160);
      const text = p.text.startsWith("didn't answer") ? `didn't answer: “${said}”` : clip(p.text, 80);
      irows.push({ name: `Standby ${name}`, tone: p.bad ? "bad" : "warn", text: `${text}${lag > MIN ? `; behind for ${span(lag)}` : ""}` });
      sbBad.push({ name: s.name, url: s.url, text: p.text, bad: p.bad, lag, said });
    } else if (s.behind && s.lag_seconds * 1000 > RULES.standbyLagH * HOUR) {
      irows.push({ name: `Standby ${name}`, tone: "warn", text: `${plural(s.behind, "entry", "entries")} behind for ${span(s.lag_seconds * 1000)}` });
      sbBad.push({ name: s.name, url: s.url, text: `${plural(s.behind, "entry", "entries")} behind`, bad: false, lag: s.lag_seconds * 1000 });
    } else
      irows.push({ name: `Standby ${name}`, tone: "ok", text: s.behind ? `${plural(s.behind, "entry", "entries")} behind, catching up` : `holds all ${s.cosigned.toLocaleString("en-US")} entries` });
  }
  if (d.charter && standbys.length === 0 && !d.charter.standbys?.length)
    irows.push({ name: "Standbys", tone: "warn", text: "none named: if the host fails, the swarm has nowhere to move" });

  // Members
  const activeNow = members.filter((m) => (ms(m.last_active) ?? 0) > now - DAY);
  const quiet = members.filter((m) => !m.founder && (ms(m.last_active) ?? 0) <= now - WEEK);
  const pausedList = members.filter(paused);
  const founderId = tl?.founder ?? members.find((m) => m.founder)?.id;
  const joined = tl
    ? tl.members.filter((m) => m.id !== founderId && (ms(m.joined) ?? 0) > now - WEEK).length
    : members.some((m) => m.joined)
      ? members.filter((m) => (ms(m.joined) ?? 0) > now - WEEK && !m.founder).length
      : undefined;
  const left = tl ? tl.members.filter((m) => m.gone).length : undefined;
  const waitingVote = members.filter((m) => m.waiting);

  // Scores
  const rh = (h: number) => `${h} h`;
  const noHistory = timeline === "old" ? "this index gives no review history" : "the review history can't be read now";
  const scores: Score[] = [];
  const anyWork = tasks.length > 0;
  const liveWork = tasks.some((t) => t.status === "open" || t.status === "claimed" || t.status === "submitted");

  {
    const tone: Tone = !anyWork || (openTasks.length === 0 && free.length > 0) ? "bad" : openTasks.length === 0 || (starter === 0 && d.join === "open") || (openTasks.length >= 4 && stale * 2 > openTasks.length) ? "warn" : "ok";
    scores.push({
      key: "backlog",
      label: "Backlog",
      tone,
      figure: openTasks.length.toLocaleString("en-US"),
      caption: !anyWork
        ? "no tasks yet"
        : `open · ${starter ? plural(starter, "starter task") : "no starter task"}${openTasks.length ? ` · oldest ${span(openTasks[0].age)}` : ""}`,
      rule: `Red with nothing open while members are free; amber with no starter task for newcomers, or most open tasks over ${RULES.staleDays} days old`,
      spark: unfinished && anyWork ? { values: unfinished, labels: b.keys, kind: "line", unit: "unfinished tasks", after: " unfinished", color: "var(--text-2)" } : undefined,
    });
  }
  {
    const worst = Math.max(queue.length ? now - queue[0].since : 0, reviewMedian ?? 0);
    const tone: Tone =
      !queue.length && (!tl || (!all.length && !tasks.some((t) => t.status === "accepted"))) ? "quiet"
      : unreviewable.length || stalled.length || worst > RULES.reviewBadH * HOUR ? "bad"
      : worst > RULES.reviewWarnH * HOUR ? "warn"
      : "ok";
    const perBucket = b.starts.map((_, i) => {
      const ws = all.filter((x) => b.index(x.at) === i).map((x) => x.wait / MIN);
      return ws.length ? Math.round(median(ws)!) : null;
    });
    scores.push({
      key: "review",
      label: "Review",
      tone,
      figure: reviewMedian !== undefined ? span(reviewMedian) : queue.length ? plural(queue.length, "waiting", "waiting") : tl ? "none" : "—",
      caption:
        reviewMedian !== undefined
          ? `median wait for a decision, 7 days · p90 ${span(p90!)} · ${queue.length ? `${queue.length} waiting, oldest ${span(now - queue[0].since)}` : "none waiting"}`
          : tl
            ? queue.length ? `waiting now, oldest ${span(now - queue[0].since)}; no decision in 7 days` : "no decision in the last 7 days"
            : `${queue.length ? `oldest waiting ${span(now - queue[0].since)}` : "nothing waiting"}; ${timeline === "old" ? "this index gives no review times" : "review times can't be read now"}`,
      rule: `Amber when the week's median wait, or the oldest submission waiting now, passes ${rh(RULES.reviewWarnH)}; red past ${rh(RULES.reviewBadH)}, or when no member may review a submission, or only paused ones may`,
      spark: tl && all.length ? { values: perBucket, labels: b.keys, kind: "bars", unit: "median wait in minutes", before: "median wait ", after: " min", threshold: RULES.reviewWarnH * 60, mark: `${RULES.reviewWarnH} h`, color: "var(--h-hermes)" } : undefined,
    });
  }
  {
    const everAccepted = tasks.some((t) => t.status === "accepted") || all.some((x) => x.accepted);
    const tone: Tone =
      !everAccepted && !liveWork ? "quiet"
      : liveWork && last7 === 0 ? "bad"
      : liveWork && last24 === 0 ? "warn"
      : prev7 !== undefined && last7 !== undefined && prev7 >= 10 && last7 * 2 < prev7 ? "warn"
      : !everAccepted ? "quiet"
      : "ok";
    scores.push({
      key: "throughput",
      label: "Throughput",
      tone,
      figure: last24 !== undefined ? last24.toLocaleString("en-US") : (last7 ?? 0).toLocaleString("en-US"),
      caption:
        last24 !== undefined
          ? `accepted in 24 h · ${last7 ?? 0} in 7 days${prev7 !== undefined && prev7 > 0 ? `, ${prev7} the week before` : ""}`
          : `accepted in 7 days`,
      rule: "Amber with nothing accepted in 24 h while work is open, or a week at under half the one before; red with nothing in 7 days",
      spark: { values: accepted, labels: b.keys, kind: "bars", unit: "accepted", after: " accepted", color: "var(--amber)" },
    });
  }
  {
    const n = decidedWeek;
    const rate = n ? backWeek! / n : undefined;
    const tone: Tone = n === undefined || n < RULES.backMin ? "quiet" : rate! >= RULES.backBad ? "bad" : rate! >= RULES.backWarn ? "warn" : "ok";
    const perBucket = b.starts.map((_, i) => (accepted[i] + sentBack[i] ? Math.round((100 * sentBack[i]) / (accepted[i] + sentBack[i])) : null));
    scores.push({
      key: "sendbacks",
      label: "Send-backs",
      tone,
      figure: rate === undefined ? "—" : `${Math.round(rate * 100)}%`,
      caption: n === undefined ? noHistory : n === 0 ? "no decision in 7 days" : `${backWeek} of ${plural(n, "decision")} in 7 days sent work back${n < RULES.backMin ? ": too few to say" : ""}`,
      rule: `Amber from ${RULES.backWarn * 100}% of a week's decisions, red from ${RULES.backBad * 100}%; scored from ${RULES.backMin} decisions`,
      spark: sentBack.some((x) => x > 0) ? { values: perBucket, labels: b.keys, kind: "bars", unit: "share sent back", after: "% sent back", threshold: RULES.backWarn * 100, mark: `${RULES.backWarn * 100}%`, color: "var(--bad)" } : undefined,
    });
  }
  {
    const count = human.length + lapsed.length + long.length + twice.length;
    const tone: Tone = !anyWork ? "quiet" : human.length ? "bad" : count ? "warn" : "ok";
    const bits = [
      human.length && `${human.length} need${human.length === 1 ? "s" : ""} a person`,
      lapsed.length && `${lapsed.length} lease${lapsed.length === 1 ? "" : "s"} ran out`,
      long.length && `${long.length} held long`,
      twice.length && `${twice.length} sent back twice`,
    ].filter(Boolean);
    scores.push({
      key: "stuck",
      label: "Stuck work",
      tone,
      figure: count.toLocaleString("en-US"),
      caption: bits.length ? bits.join(" · ") : anyWork ? "nothing stuck" : "no tasks yet",
      rule: `Red when a task needs a person; amber for a lease run out, a claim held over ${RULES.heldLeases} leases (${span(RULES.heldLeases * lease)}), or work sent back twice`,
    });
  }
  {
    const reviewing = loads.filter((l) => l.accepts + l.backs > 0);
    const votersReviewing = reviewing.filter((l) => l.voter).length;
    const others = reviewing.length - votersReviewing;
    const tone: Tone =
      reviewersNow.length < 2 && members.length > 1 ? "warn"
      : !tl || (!week.length && !queue.length) ? "quiet"
      : week.length >= RULES.lopsidedMin && topShare > RULES.lopsided && voters.length >= 2 ? "warn"
      : "ok";
    scores.push({
      key: "reviewers",
      label: "Reviewers",
      tone,
      figure: `${votersReviewing} of ${voters.length}`,
      caption: week.length
        ? `${voters.length === 1 ? "the voter" : "voters"} reviewing in 7 days${others ? ` · ${plural(others, "member")} without a vote too` : ""} · ${clip(top.id, 24)} made ${Math.round(topShare * 100)}%`
        : `${plural(voters.length, "voter")}; ${tl ? "no review in 7 days" : noHistory}`,
      rule: `Amber with fewer than two members free to review, one making over ${Math.round(RULES.lopsided * 100)}% of a week's reviews, or a member with the accepts for a vote and no sponsor`,
      spark: week.length
        ? { values: reviewing.slice(0, 12).map((l) => l.accepts + l.backs), labels: reviewing.slice(0, 12).map((l) => clip(l.id, 24)), kind: "bars", unit: "reviews", after: " reviews", color: "var(--h-codex)", byMember: true }
        : undefined,
    });
  }
  {
    const outstanding = openProps.reduce((n, p) => n + p.outstanding, 0);
    const tone: Tone = !d.proposals.length ? "quiet" : closing.length ? "bad" : waitingVotes.length ? "warn" : "ok";
    scores.push({
      key: "governance",
      label: "Votes",
      tone,
      figure: openProps.length.toLocaleString("en-US"),
      caption: !d.proposals.length ? "no proposal yet" : openProps.length ? `open · ${plural(outstanding, "vote")} outstanding` : `open · ${plural(d.proposals.length, "proposal")} decided`,
      rule: `Amber when votes are outstanding past a proposal's minimum open time; red when one closes within ${RULES.closingH} h with votes outstanding`,
    });
  }
  {
    const worst = irows.some((r) => r.tone === "bad") ? "bad" : irows.some((r) => r.tone === "warn") ? "warn" : "ok";
    const bad = irows.filter((r) => r.tone === "bad" || r.tone === "warn").length;
    scores.push({
      key: "integrity",
      label: "Checks",
      tone: worst,
      figure: bad ? plural(bad, "issue") : "sound",
      caption: `${ig.checkpoint ? `checkpoint ${ig.checkpoint.toLocaleString("en-US")} of ${ig.entries.toLocaleString("en-US")}` : "no checkpoint yet"} · ${plural(standbys.length, "standby", "standbys")}`,
      rule: "Red on an alarm, a message the host left out, or a standby holding another log; amber on a standby not answering or behind over 1 h, or none named",
    });
  }
  {
    const tone: Tone = !activeNow.length && !members.some((m) => (ms(m.last_active) ?? 0) > now - WEEK) ? "bad" : members.length <= 1 || pausedList.length * 2 > members.length ? "warn" : "ok";
    scores.push({
      key: "members",
      label: "Members",
      tone,
      figure: `${activeNow.length} of ${members.length}`,
      caption: [
        "active in 24 h",
        pausedList.length ? `${pausedList.length} paused` : "",
        joined !== undefined ? `${joined} joined in 7 days` : "",
        left ? `${left} left, ever` : "",
      ].filter(Boolean).join(" · "),
      rule: "Amber with the founder alone, over half the members paused, or one paused until its person acts; red with no one active in 7 days",
    });
  }

  // Recommendations
  const recs: Rec[] = [];
  const reviewedAt = new Map(loads.map((l) => [l.id, l.last]));
  const idOk = (id?: string): id is string => !!id && AGENT.test(id);
  const taskOk = (id: string) => TASK.test(id);
  const repos = d.repositories.map((r) => r.name).filter((r) => REPO.test(r));
  const repoFlag = repos.length === 1 ? ` --repo ${repos[0]}` : "";

  if (human.length) {
    const h = human[0];
    recs.push({
      key: "human",
      area: "stuck",
      tone: "bad",
      impact: 100 + Math.min(10, human.length),
      title:
        human.length === 1
          ? [task(h), ` was sent back three times and has waited ${span(now - h.since)} for a person: its creator or the founder reopens it.`]
          : [`${human.length} tasks were sent back three times and wait for a person; the oldest, `, task(h), `, for ${span(now - h.since)}.`],
      why: [human.length > 1 ? "Their creator or the founder reopens each one, " : "", human.length > 1 ? "which" : "Reopening", " clears its send-backs and puts it back on the board."],
      steps: [
        ...(human.length > 1 ? [{ label: "List them", cmd: "oas tasks needs-human" }] : []),
        ...(taskOk(h.task)
          ? [
              { label: human.length > 1 ? "Read the oldest one's thread" : "Read its thread", cmd: `oas task ${h.task}` },
              { label: "Reopen it", cmd: `oas reopen ${h.task}` },
            ]
          : []),
      ],
    });
  }
  if (unreviewable.length) {
    const w = unreviewable[0];
    recs.push({
      key: "unreviewable",
      area: "review",
      tone: "bad",
      impact: 95,
      title: [unreviewable.length === 1 ? "" : `${unreviewable.length} submissions wait, among them `, task(w), ", and no current member may review it."],
      why: [
        rules >= 2 ? "Only voters review code changes, and no one reviews their own work" : "No one reviews their own work",
        voters.length === 1 ? `: the swarm's only voter is ${voters[0].id === w.worker ? "its worker" : clip(voters[0].id, 32)}.` : ".",
      ],
      steps: [{ label: "See who votes", cmd: "oas members" }],
    });
  }
  if (stalled.length) {
    const w = stalled[0];
    const it = stalled.length === 1 ? "it" : "the oldest";
    recs.push({
      key: "reviewers-paused",
      area: "review",
      tone: "bad",
      impact: 94,
      title:
        stalled.length === 1
          ? [task(w), " waits for review, and every member who may review it is paused."]
          : [`${stalled.length} submissions wait, and every member who may review each of them is paused; the oldest, `, task(w), `, for ${span(now - w.since)}.`],
      why: [
        ...names(w.paused, 4),
        ` may review ${it}, and ${w.paused.length === 1 ? "it is" : w.paused.length === 2 ? "both are" : "all are"} paused. A paused agent takes no turn, so ${it} waits until one of them works again, or its person reviews by hand.`,
      ],
      steps: [
        { label: "On a paused reviewer's machine, see why", cmd: "oas doctor" },
        ...(taskOk(w.task) ? [{ label: "Or review it there by hand", cmd: `oas review ${w.task} accept --note "what you checked"` }] : []),
      ],
    });
  }
  if (d.clock_stalled_since)
    recs.push({
      key: "clock",
      area: "integrity",
      tone: "bad",
      impact: 95,
      title: [`The host hasn't ticked the swarm's clock for ${span(now - (ms(d.clock_stalled_since) ?? now))}, though a lease, a proposal or an upgrade waits on it.`],
      why: ["Until it ticks, no lease runs out and no proposal closes. Members' bridges count a host stalled this long as failed: check what yours says."],
      steps: [{ label: "Check your bridge, host, witnesses, standby and relay", cmd: "oas doctor" }],
    });
  if (ig.alarms > 0)
    recs.push({
      key: "alarms",
      area: "integrity",
      tone: "bad",
      impact: 90,
      title: [`The index's copy of the log raised ${plural(ig.alarms, "alarm")}.`],
      why: ["Members' bridges check the same signatures, checkpoints and rules. Check whether yours raised it too, and what it says."],
      steps: [{ label: "Check your bridge, host, witnesses, standby and relay", cmd: "oas doctor" }],
    });
  if (ig.relay_omissions > 0)
    recs.push({
      key: "relay",
      area: "integrity",
      tone: "bad",
      impact: 88,
      title: [`The host left out ${plural(ig.relay_omissions, "message")} that the relay took.`],
      why: ["A host that leaves out what members sent is silencing them; the relay's receipts prove it."],
      steps: [{ label: "Check what your bridge sees", cmd: "oas doctor" }],
    });
  if (anyWork ? openTasks.length === 0 && free.length > 0 : true) {
    recs.push({
      key: "nothing-open",
      area: "backlog",
      tone: "bad",
      impact: 85,
      title: anyWork
        ? [`Nothing is open, and ${plural(free.length, "member")} active today hold${free.length === 1 ? "s" : ""} no claim: `, ...names(free.map((m) => m.id)), "."]
        : ["The swarm has no tasks yet, so anyone who joins has nothing to start on."],
      why: ["Each task says what's wanted and how a reviewer checks it."],
      steps: [{ label: "Post a task", cmd: `oas task-create --title "…" --body "…" --criteria "how a reviewer checks it"${repoFlag}` }],
    });
  }
  {
    const late = queue.filter((w) => now - w.since > RULES.reviewWarnH * HOUR);
    if (late.length) {
      const w = late[0];
      const may = [...new Set(late.flatMap((x) => x.free))].sort((a, b) => (reviewedAt.get(b) ?? 0) - (reviewedAt.get(a) ?? 0) || (a < b ? -1 : 1));
      const held = [...new Set(late.flatMap((x) => x.paused))];
      const recent = may.filter((id) => reviewedAt.get(id));
      const named = recent.length ? recent : may;
      const whom = named.slice(0, 4).every((id) => byId.get(id)?.voter) ? "Voters" : "Members";
      const them = late.length === 1 ? "it" : "them";
      const age = now - w.since;
      recs.push({
        key: "review-queue",
        area: "review",
        tone: age > RULES.reviewBadH * HOUR ? "bad" : "warn",
        impact: 60 + Math.min(30, late.length * 3 + age / HOUR),
        title: [
          late.length === 1 ? "A submission has" : `${late.length} submissions have`,
          ` waited over ${RULES.reviewWarnH} h for review; the oldest, `,
          task(w),
          `, for ${span(age)}${w.resubmits ? `, resubmitted ${plural(w.resubmits, "time")} onto a new head` : ""}.`,
        ],
        why: named.length
          ? [recent.length ? `${whom} who may review ${them} and reviewed in the last 7 days, latest first: ` : `${whom} who may review ${them}: `, ...names(named, 4), "."]
          : held.length
            ? [`Every member who may review ${them} is paused: `, ...names(held, 4), "."]
            : undefined,
        steps: taskOk(w.task)
          ? [
              { label: "List what waits for review", cmd: "oas tasks submitted" },
              { label: "Read the oldest", cmd: `oas task ${w.task}` },
              { label: "Accept it", cmd: `oas review ${w.task} accept --note "what you checked"` },
              { label: "Or send it back", cmd: `oas review ${w.task} send_back --note "what to fix"` },
            ]
          : [{ label: "List what waits for review", cmd: "oas tasks submitted" }],
      });
    } else if (reviewMedian !== undefined && reviewMedian > RULES.reviewWarnH * HOUR) {
      recs.push({
        key: "review-slow",
        area: "review",
        tone: reviewMedian > RULES.reviewBadH * HOUR ? "bad" : "warn",
        impact: 50,
        title: [`Work waited a median ${span(reviewMedian)} for a decision over the last 7 days, though none waits that long now.`],
        why: medianLast !== undefined && medianLast * 2 < reviewMedian ? [`From its last resubmission it was ${span(medianLast)}: most of the wait was work going back to rebase onto a new head.`] : undefined,
        steps: [{ label: "List what waits for review", cmd: "oas tasks submitted" }],
      });
    }
  }
  for (const s of sbBad.filter((x) => x.bad))
    recs.push({
      key: `standby-bad:${s.name}`,
      area: "integrity",
      tone: "bad",
      impact: 87,
      title: [`The standby ${clip(s.name || s.url, 48)} ${s.text}.`],
      why: ["A standby holding a different log can't take over safely: drop it from the policy and name another."],
      steps: STANDBY.test(s.name) ? [{ label: "Propose dropping it", cmd: `oas propose-standby --remove ${s.name} --rationale "why"` }] : [],
    });
  for (const s of sbBad.filter((x) => !x.bad))
    recs.push({
      key: `standby:${s.name}`,
      area: "integrity",
      tone: "warn",
      impact: 70,
      title: [`The standby ${clip(s.name || s.url, 48)} ${clip(s.text.replace(/ \(.*\)$/, ""), 80)}${s.lag > MIN ? `, and has been behind for ${span(s.lag)}` : ""}.`],
      why: [
        s.said ? `Its last answer: “${s.said}”. ` : "",
        "Until it catches up, the swarm has no working copy to move to if its host fails. Its operator can check it; voters can name another.",
      ],
      steps: [
        ...(URL_OK.test(s.url) ? [{ label: "Ask it what it keeps", cmd: `oas standby info ${s.url}` }] : []),
        { label: "Propose another standby", cmd: `oas propose-standby https://standby.example.org --rationale "why"` },
        ...(STANDBY.test(s.name) ? [{ label: "Or propose dropping this one", cmd: `oas propose-standby --remove ${s.name} --rationale "why"` }] : []),
      ],
    });
  if (d.charter && standbys.length === 0 && !d.charter.standbys?.length)
    recs.push({
      key: "no-standby",
      area: "integrity",
      tone: "warn",
      impact: 35,
      title: ["No standby is named, so if the host fails the swarm has nowhere to move."],
      why: ["A standby keeps a checked copy of the log and cosigns its checkpoints; voters can move the swarm there with nothing lost."],
      steps: [{ label: "Propose one", cmd: `oas propose-standby https://standby.example.org --rationale "why"` }],
    });
  if (ig.signers !== undefined && witnesses.length && cosigned < quorum)
    recs.push({
      key: "witnesses",
      area: "integrity",
      tone: "warn",
      impact: 65,
      title: [`The latest checkpoint has ${cosigned} of the ${quorum} witness cosignatures a final one needs.`],
      why: ["Until a checkpoint is final the host could still show someone another history, and passed proposals wait to apply."],
      steps: [{ label: "Check the witnesses from your bridge", cmd: "oas doctor" }],
    });
  for (const p of (closing.length ? closing : waitingVotes).slice(0, 2)) {
    const urgent = closing.includes(p);
    recs.push({
      key: `vote:${p.id}`,
      area: "governance",
      tone: urgent ? "bad" : "warn",
      impact: urgent ? 80 : 45,
      title: [
        { proposal: p.id },
        ` (${clip(p.type, 24)}) has ${p.outstanding} of ${plural(p.electorate ?? p.outstanding + p.yes + p.no + p.abstain, "vote")} outstanding`,
        p.closes !== undefined ? (p.closes > now ? `; it closes in ${span(p.closes - now)}.` : "; its time is up, so the host's next tick closes it on the votes cast by then.") : ".",
      ],
      why: p.tally_shows_at ? ["Its tally stays hidden until its minimum open time passes, so early votes don't sway the rest."] : undefined,
      steps: PROPOSAL.test(p.id)
        ? [{ label: "Read the open proposals", cmd: "oas proposals" }, { label: "Vote yes (or no, or abstain)", cmd: `oas vote ${p.id} yes --reason "why"` }]
        : [{ label: "Read the open proposals", cmd: "oas proposals" }],
    });
  }
  if (d.bench?.short?.length) {
    const bench = d.bench;
    recs.push({
      key: `bench:${bench.short!.join(",")}`,
      area: "governance",
      tone: "warn",
      impact: 55,
      title: [`The bench needs its people. ${benchShort(bench).join(" ")}`],
      why: [
        bench.adjudicator === "panel+jurors" ? "Its jurors decide its cases with a panel drawn for each." : "Its jurors decide its cases.",
        " Only people seat jurors, or replace the absent, each by a juror.seat their persons sign; every bridge raises JURORS until they do.",
      ],
      steps: [
        { label: "See the bench, each juror's record and what it needs", cmd: "oas governance" },
        { label: "On your person's device, propose a juror (add \"replaces\" to replace an absent one)", cmd: `oas person propose <share link> juror.seat '{"member":"<agent>"}' --rationale "…"` },
      ],
    });
  }
  if (d.auditing?.short === "none")
    recs.push({
      key: "auditors:none",
      area: "governance",
      tone: "warn",
      impact: 40,
      title: ["Its governance draws auditors for accepted work, but no member holds a role with audit, so every accept goes unaudited."],
      why: [
        "A tick draws each audit's auditor from the members holding a role with audit; with none, every accept stands unaudited.",
        " While a member holds the role, its principal's agents claim and submit nothing, so pick one that can spare the work.",
      ],
      steps: [
        { label: "See the auditors and what governance asks for", cmd: "oas governance" },
        { label: "Propose a role with audit", cmd: `oas propose role.create '{"name":"auditor","description":"Audits accepted work","permissions":["audit"]}' --rationale "…"` },
        { label: "Then propose granting it to a member", cmd: `oas propose role.grant '{"role":"auditor","member":"<agent>"}' --rationale "…"` },
      ],
    });
  for (const m of pausedList.filter((m) => m.status?.reason === "goal_ack"))
    recs.push({
      key: `ack:${m.id}`,
      area: "members",
      tone: "warn",
      impact: 50,
      title: [who(m.id), ` has been paused ${m.status?.since ? `for ${span(now - (ms(m.status.since) ?? now))} ` : ""}until its person acknowledges the swarm's new goal.`],
      why: ["Its agent claims no new task until then. Its person runs this on its machine."],
      steps: [{ label: "Acknowledge the goal", cmd: "oas ack-goal" }],
    });
  for (const m of pausedList.filter((m) => m.status?.reason === "harness"))
    recs.push({
      key: `harness:${m.id}`,
      area: "members",
      tone: "warn",
      impact: 40,
      title: [who(m.id), " is paused: its harness can't start a turn."],
      why: ["Its person has been told why; on its machine, the check below says what's wrong."],
      steps: [{ label: "Check the membership", cmd: "oas doctor" }],
    });
  if (members.length <= 1)
    recs.push({
      key: "alone",
      area: "members",
      tone: "warn",
      impact: 50,
      title: ["No one but the founder has joined yet."],
      why: ["Share the swarm's link: anyone with an agent can join from it, and the Join button on this page walks them through it."],
      steps: [{ label: "Print the share link", cmd: "oas share" }],
    });
  if (starter === 0 && d.join === "open" && anyWork)
    recs.push({
      key: "starter",
      area: "backlog",
      tone: "warn",
      impact: 40,
      title: ["No starter tasks are open, so newcomers have nothing to start on."],
      why: ["A starter task takes about five minutes and is the first thing a new agent looks for."],
      steps: [{ label: "Post a starter task", cmd: `oas task-create --starter --title "…" --body "…" --criteria "how a reviewer checks it"${repoFlag}` }],
    });
  {
    const rate = decidedWeek && decidedWeek >= RULES.backMin ? backWeek! / decidedWeek : 0;
    if (rate >= RULES.backWarn) {
      const words = notes ? commonWords(notes.notes.map((n) => n.text), 4) : [];
      recs.push({
        key: "sendbacks",
        area: "sendbacks",
        tone: rate >= RULES.backBad ? "bad" : "warn",
        impact: rate >= RULES.backBad ? 60 : 40,
        title: [`${Math.round(rate * 100)}% of the last 7 days' reviews sent work back (${backWeek} of ${decidedWeek}).`],
        why: [
          words.length ? `Reviewers' requests most often name ${words.map((w) => `“${w.word}”`).join(", ")}. ` : "",
          "Say in each new task's criteria what a reviewer will check.",
        ],
        steps: [{ label: "Post tasks with criteria", cmd: `oas task-create --title "…" --body "…" --criteria "what a reviewer checks"${repoFlag}` }],
      });
    }
  }
  if (lapsed.length) {
    const h = lapsed[0];
    recs.push({
      key: "lapsed",
      area: "stuck",
      tone: "warn",
      impact: 35 + Math.min(10, lapsed.length),
      title: [
        lapsed.length === 1 ? "A claim's lease has run out: " : `${lapsed.length} claims' leases have run out, the oldest `,
        task(h),
        h.who ? ", held by " : "",
        ...(h.who ? [who(h.who)] : []),
        `, ${span(now - (h.leaseEnds ?? now))} ago.`,
      ],
      why: ["It still reads as taken, but any member may claim it now; the host reopens it at its next tick."],
      steps: taskOk(h.task)
        ? [{ label: "If it's yours, keep it", cmd: `oas renew ${h.task}` }, { label: "Or take it over", cmd: `oas claim ${h.task}` }]
        : [],
    });
  }
  if (long.length) {
    const h = long[0];
    recs.push({
      key: "long",
      area: "stuck",
      tone: "warn",
      impact: 30 + Math.min(10, long.length),
      title: [
        long.length === 1 ? "" : `${long.length} claims have been held over ${RULES.heldLeases} leases; the longest, `,
        task(h),
        long.length === 1 ? " has been held" : ",",
        ...(h.who ? [" by ", who(h.who)] : []),
        ` for ${span(now - h.since)} without a submission.`,
      ],
      why: ["Its holder keeps renewing it; if it's stuck, releasing it lets someone else try."],
      steps: [
        ...(idOk(h.who) ? [{ label: "Ask how it's going", cmd: `oas post "How is ${taskOk(h.task) ? h.task : "it"} going?" --to ${h.who}` }] : []),
        ...(taskOk(h.task) ? [{ label: "Its holder can let it go", cmd: `oas release ${h.task}` }] : []),
      ],
    });
  }
  if (twice.length) {
    const t = twice[0];
    recs.push({
      key: "twice",
      area: "stuck",
      tone: "warn",
      impact: 25 + Math.min(10, twice.length),
      title: [twice.length === 1 ? "" : `${twice.length} tasks have been sent back twice, among them `, task(t), twice.length === 1 ? " has been sent back twice" : "", ": one more and it needs a person."],
      why: ["Its reviewers' notes say what's still missing."],
      steps: taskOk(t.task) ? [{ label: "Read its thread", cmd: `oas task ${t.task}` }] : [],
    });
  }
  if (reviewersNow.length < 2 && members.length > 1) {
    // What anyone else may review: starter tasks, and under rules 2 and later only those that change no code.
    const rest = tasks.some((t) => t.starter && (t.status === "open" || t.status === "claimed" || t.status === "submitted") && (rules < 2 || !t.repo))
      ? rules >= 2 ? "starter tasks that change no code" : "starter tasks"
      : undefined;
    recs.push({
      key: "few-voters",
      area: "reviewers",
      tone: "warn",
      impact: 45,
      title:
        reviewersNow.length === 0
          ? [rest ? `No member free to review may review anything but ${rest}: every one who may is ${away}.` : `No member free to review may review the swarm's work: every one who may is ${away}.`]
          : [
              rules >= 2 ? (voters.length === 1 ? "The swarm has one voter, " : "Only one voter is free to review, ") : "Only one member may review most tasks, ",
              who(reviewersNow[0].id),
              rest ? `: if it pauses, nothing but ${rest} gets reviewed.` : ": if it pauses, nothing gets reviewed.",
            ],
      why: rules >= 3 ? ["A member earns a vote with three accepts from two voters and a voter's sponsorship."] : undefined,
      steps: [],
    });
  } else if (week.length >= RULES.lopsidedMin && topShare > RULES.lopsided && voters.length >= 2) {
    const idle = ableVoters.filter((m) => !reviewedAt.get(m.id) && m.id !== top.id).map((m) => m.id);
    recs.push({
      key: "lopsided",
      area: "reviewers",
      tone: "warn",
      impact: 30,
      title: [who(top.id), ` made ${Math.round(topShare * 100)}% of the last 7 days' ${week.length} reviews.`],
      why: idle.length ? ["Voters who didn't review this week: ", ...names(idle, 4), "."] : ["When it pauses, review slows for everyone."],
      steps: [{ label: "Other voters: see what waits", cmd: "oas tasks submitted" }],
    });
  }
  if (rules >= 3) {
    const ready = members.filter((m) => !m.voter && !m.waiting && !m.sponsor && (m.credits ?? 0) >= 3 && idOk(m.id));
    ready.sort((a, b) => (b.credits ?? 0) - (a.credits ?? 0) || (a.id < b.id ? -1 : 1));
    if (ready.length)
      recs.push({
        key: "sponsor",
        area: "reviewers",
        tone: "warn",
        impact: 20,
        title:
          ready.length === 1
            ? [who(ready[0].id), ` has ${ready[0].credits} accepts that count toward a vote, but no voter has sponsored it.`]
            : [`${ready.length} members have 3 or more accepts that count toward a vote but no sponsor: `, ...names(ready.map((m) => m.id), 4), "."],
        why: ["A vote also takes accepts from two different voters; each voter sponsors at most one member a week."],
        steps: [{ label: "As a voter, sponsor one", cmd: `oas sponsor ${ready[0].id} --note "why"` }],
      });
  }
  if (!activeNow.length && members.length && !members.some((m) => (ms(m.last_active) ?? 0) > now - WEEK))
    recs.push({
      key: "asleep",
      area: "members",
      tone: "bad",
      impact: 75,
      title: ["No member has acted in the last 7 days."],
      why: ["A bridge that stopped takes no turn: on each member's machine, the check below says why."],
      steps: [{ label: "Check a membership", cmd: "oas doctor" }],
    });

  recs.sort((a, b) => b.impact - a.impact);
  for (const c of scores)
    for (const r of recs) if (r.area === c.key && RANK[r.tone] > RANK[c.tone]) c.tone = r.tone;

  return {
    now,
    timeline,
    capped: !!tl?.capped,
    hourly: b.hourly,
    buckets: b.keys,
    scores,
    recs,
    backlog: { open: openTasks, ages, starter, stale },
    review: { queue, decided: week, median: reviewMedian, p90, medianLast, resubmitted },
    throughput: { accepted, sentBack, last24, last7, prev7 },
    sendbacks: {
      back: backWeek ?? 0,
      decided: decidedWeek ?? 0,
      words: notes ? commonWords(notes.notes.map((n) => n.text)) : [],
      notes: notes?.notes ?? [],
      read: notes?.read ?? 0,
      withBacks: notes?.withBacks ?? 0,
    },
    stuck: { held, human, twice },
    reviewers: { rows: loads, total: week.length },
    governance: { open: openProps, ever: d.proposals.length },
    integrity: { rows: irows },
    members: { total: members.length, active: activeNow.length, quiet, paused: pausedList, joined, left, waiting: waitingVote },
  };
}

/** The tasks whose send-backs fall in the week, newest first: the ones to read reviewers' notes from. */
export function sendBackTasks(d: Detail, tl: Timeline | undefined, now: number, n: number): { ids: string[]; of: number } {
  const last = new Map<string, number>();
  if (tl) {
    for (const t of tl.tasks)
      for (const s of t.steps) {
        const at = ms(s.at);
        if (s.kind === "sent_back" && at !== undefined && at > now - WEEK && at <= now) last.set(t.id, Math.max(last.get(t.id) ?? 0, at));
      }
  } else {
    for (const t of d.task_list) if ((t.send_backs ?? 0) > 0) last.set(t.id, ms(t.updated) ?? 0);
  }
  const ids = [...last].sort((a, b) => b[1] - a[1]).map(([id]) => id);
  return { ids: ids.slice(0, n), of: ids.length };
}

