/**
 * A swarm's history for the time machine: the replay's events, the moments its story tells, each repository's
 * accepted changes, and the swarm as of any moment. Every panel reads the same moment, so they agree at any time, and
 * the last moment is the swarm as it is now.
 */

import type { Hold } from "./live";
import { milestones, type Milestone } from "./milestones";
import { nowSnap, type Ev, type OrbitMember, type OrbitTask, type Snap } from "./orbit";
import { eventsOf, replayStart, replayTo, type Replay } from "./orbitReplay";
import type { Post, Timeline } from "./types";

export type StepLife = { head: string; task?: string; author?: string; at?: string; dropped?: string };
/** The timeline as a newer index gives it, with each repository's accepted changes. */
export type HistoryTimeline = Timeline & { repos?: { name: string; steps: StepLife[] }[] };

/** A task as the page keeps it; `since` is when it came into the state it is in now. */
export type HTask = OrbitTask & { since?: string; repo?: string };
export type HMember = OrbitMember & { joined?: string; founder?: boolean };
export type HRepo = { name: string; head: string; steps: number; commits: { sha: string; subject: string; task?: string; author?: string }[] };
/** A message as the page keeps it: its text already cut to an excerpt on the server. */
export type HPost = Pick<Post, "index" | "time" | "kind" | "actor" | "harness" | "to" | "task" | "member"> & { text?: string };

export type Step = { head: string; task?: string; author?: string; at: number; dropped?: number };
export type Mark = { v: number; m: Milestone };
export type Bin = { accepted: number; other: number };

export type Story = {
  events: Ev[];
  /** Virtual time of the last event: the scrubber's length. */
  total: number;
  marks: Mark[];
  titles: Map<string, string>;
  steps: Map<string, Step[]>;
  /** The changes come from the repositories' recent commits only: an index older than the time machine. */
  partialSteps: boolean;
  live: Snap;
  capped: boolean;
};

const ms = (iso?: string) => (iso ? Date.parse(iso) : NaN);

/** The story of a swarm from its timeline and what it is now. */
export function story(timeline: HistoryTimeline, tasks: HTask[], members: HMember[], repos: HRepo[]): Story {
  const named = new Map(tasks.map((t) => [t.id, t.title]));
  const tl = { ...timeline, tasks: timeline.tasks.map((t) => (t.title ? t : { ...t, title: named.get(t.id) ?? t.id })) };
  const live0 = nowSnap(tasks, members);
  const repoOf = new Map<string, string>();
  for (const t of tasks) if (t.repo) repoOf.set(t.id, t.repo);
  const events = eventsOf(tl, live0, repoOf);
  const end = replayTo(replayStart(), events, events.length);
  const placed = new Map<string, number>();
  for (const [id, t] of end.snap.tasks) if (t.s === "accepted" && t.order !== undefined) placed.set(id, t.order);
  const live = nowSnap(tasks, members, placed);
  const titles = new Map<string, string>();
  for (const t of tl.tasks) titles.set(t.id, t.title);
  for (const t of tasks) titles.set(t.id, t.title);
  const marks = milestones(tl)
    .map((m) => ({ v: vOf(events, ms(m.at)), m }))
    .filter((x) => Number.isFinite(x.v));
  const { steps, partial } = stepsOf(tl, repos);
  return { events, total: events.length ? events[events.length - 1].v : 0, marks, titles, steps, partialSteps: partial, live, capped: !!tl.capped };
}

/** Each repository's accepted changes by the time they were accepted: from the timeline, or, from an index that
 * doesn't give them, the recent commits that closed a task, timed by that task's accept. */
function stepsOf(tl: HistoryTimeline, repos: HRepo[]): { steps: Map<string, Step[]>; partial: boolean } {
  const out = new Map<string, Step[]>();
  if (tl.repos) {
    for (const r of tl.repos) {
      const list: Step[] = [];
      for (const s of r.steps) {
        const at = ms(s.at);
        if (Number.isFinite(at)) list.push({ head: s.head, task: s.task, author: s.author, at, dropped: Number.isFinite(ms(s.dropped)) ? ms(s.dropped) : undefined });
      }
      out.set(r.name, list.sort((a, b) => a.at - b.at));
    }
    return { steps: out, partial: false };
  }
  const acceptedAt = new Map<string, number>();
  for (const t of tl.tasks) for (const s of t.steps) if (s.kind === "accepted") acceptedAt.set(t.id, ms(s.at));
  for (const r of repos) {
    const list: Step[] = [];
    for (const c of r.commits) {
      const at = c.task ? acceptedAt.get(c.task) : undefined;
      if (at !== undefined && Number.isFinite(at)) list.push({ head: c.sha, task: c.task, author: c.author, at });
    }
    out.set(r.name, list.sort((a, b) => a.at - b.at));
  }
  return { steps: out, partial: true };
}

/** One repository's accepted changes from a timeline, or undefined from an index that doesn't give them. */
export function repoSteps(tl: HistoryTimeline, repo: string): Step[] | undefined {
  if (!tl.repos) return undefined;
  return stepsOf(tl, []).steps.get(repo) ?? [];
}

/** How many events are at or before virtual time v. */
export function cursorAt(events: Ev[], v: number): number {
  let lo = 0;
  let hi = events.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (events[mid].v <= v) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

/** The real time at virtual time v: between the events around it, in proportion. */
export function atOf(events: Ev[], v: number): number {
  if (!events.length) return NaN;
  const c = cursorAt(events, v);
  if (c === 0) return events[0].at;
  if (c >= events.length) return events[events.length - 1].at;
  const a = events[c - 1];
  const b = events[c];
  return b.v > a.v ? a.at + ((b.at - a.at) * (v - a.v)) / (b.v - a.v) : a.at;
}

/** The virtual time of a real time, the inverse of atOf; NaN for a time that isn't one. */
export function vOf(events: Ev[], at: number): number {
  if (!events.length || !Number.isFinite(at)) return NaN;
  if (at <= events[0].at) return 0;
  let lo = 0;
  let hi = events.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (events[mid].at <= at) lo = mid + 1;
    else hi = mid;
  }
  if (lo >= events.length) return events[events.length - 1].v;
  const a = events[lo - 1];
  const b = events[lo];
  return b.at > a.at ? a.v + ((b.v - a.v) * (at - a.at)) / (b.at - a.at) : a.v;
}

/** The swarm as of a moment. `live` is the end: the swarm as it is now, which the replay's last event leads to. */
export type Moment = {
  v: number;
  at: number;
  cursor: number;
  live: boolean;
  snap: Snap;
  /** When each task came into the state it is in. */
  since: Map<string, number>;
};

/**
 * Plays a story's replay to any moment, on from where it is or from the start again when it goes back, as the orbit
 * plays its own. Each moment it gives is a copy, so a panel drawing an older one isn't changed under it.
 */
export class Tracker {
  private r: Replay = replayStart();
  private since = new Map<string, number>();
  constructor(private s: Story) {}

  at(v: number): Moment {
    const { events, total, live } = this.s;
    const end = v >= total;
    const cursor = end ? events.length : cursorAt(events, v);
    if (cursor < this.r.upto) {
      this.r = replayStart();
      this.since = new Map();
    }
    for (let i = this.r.upto; i < cursor; i++) {
      const e = events[i];
      if (e.task) this.since.set(e.task, e.at);
    }
    this.r = replayTo(this.r, events, cursor);
    const at = end ? (events.length ? events[events.length - 1].at : NaN) : atOf(events, v);
    const snap = end ? live : { tasks: new Map(this.r.snap.tasks), members: new Set(this.r.snap.members) };
    return { v: Math.min(v, total), at, cursor, live: end, snap, since: new Map(this.since) };
  }
}

export type Counts = { open: number; human: number; claimed: number; submitted: number; accepted: number; agents: number };

export function countsOf(m: Moment): Counts {
  const c: Counts = { open: 0, human: 0, claimed: 0, submitted: 0, accepted: 0, agents: m.snap.members.size };
  for (const t of m.snap.tasks.values()) {
    if (t.s === "open") c.open++;
    else if (t.s === "human") c.human++;
    else if (t.s === "claimed") c.claimed++;
    else if (t.s === "submitted") c.submitted++;
    else if (t.s === "accepted") c.accepted++;
  }
  return c;
}

export type Card = { id: string; who?: string; since?: number; human?: boolean };
export type Column = { key: "open" | "claimed" | "submitted" | "accepted"; cards: Card[]; total: number; human: number };

/** The board as of a moment: each column's tasks, the latest to arrive first, `limit` of them. */
export function boardOf(m: Moment, tasks: Map<string, HTask>, limit: number): Column[] {
  const cols: Record<Column["key"], Card[]> = { open: [], claimed: [], submitted: [], accepted: [] };
  let human = 0;
  for (const [id, t] of m.snap.tasks) {
    const key = t.s === "human" ? "open" : t.s === "none" ? undefined : t.s;
    if (!key) continue;
    if (t.s === "human") human++;
    cols[key].push({ id, who: key === "open" ? undefined : t.who, since: m.since.get(id) ?? fallbackSince(tasks.get(id)), human: t.s === "human" });
  }
  return (Object.keys(cols) as Column["key"][]).map((key) => {
    const list = cols[key];
    list.sort((a, b) => (b.since ?? 0) - (a.since ?? 0) || (a.id < b.id ? -1 : 1));
    return { key, cards: list.slice(0, limit), total: list.length, human: key === "open" ? human : 0 };
  });
}

/** When a task the replay has no step for came into its state, from what the swarm says of it now. */
function fallbackSince(t?: HTask): number | undefined {
  const at = ms(t?.since);
  return Number.isFinite(at) ? at : undefined;
}

export type AgentThen = { id: string; harness?: string; voter?: boolean; joined?: number; accepted: number; held: number; review: number };

/**
 * The agents in the swarm at a moment, with the work credited to each then: busiest first. Given what each holds now,
 * as a big swarm's page sends it for all its tasks, the present counts each member's accepted work and holds from
 * those rather than from the tasks the page sent.
 */
export function agentsOf(m: Moment, members: HMember[], now?: ReadonlyMap<string, Hold>): AgentThen[] {
  const by = new Map<string, AgentThen>();
  const whole = m.live && now;
  for (const x of members)
    if (m.snap.members.has(x.id)) {
      const h = whole ? now.get(x.id) : undefined;
      by.set(x.id, { id: x.id, harness: x.harness, voter: x.voter, joined: ms(x.joined), accepted: whole ? (x.accepted ?? 0) : 0, held: h?.claimed ?? 0, review: h?.submitted ?? 0 });
    }
  if (!whole)
    for (const t of m.snap.tasks.values()) {
      const a = t.who ? by.get(t.who) : undefined;
      if (!a) continue;
      if (t.s === "accepted") a.accepted++;
      else if (t.s === "claimed") a.held++;
      else if (t.s === "submitted") a.review++;
    }
  return [...by.values()].sort((a, b) => b.accepted - a.accepted || b.held + b.review - (a.held + a.review) || (a.joined ?? 0) - (b.joined ?? 0) || (a.id < b.id ? -1 : 1));
}

/** The commit a repository's head was at a moment: the latest change accepted by then that no reset had dropped. */
export function headAt(steps: Step[], at: number): { step?: Step; n: number } {
  let i = steps.length - 1;
  while (i >= 0 && steps[i].at > at) i--;
  let n = 0;
  for (let k = 0; k <= i; k++) if (!(steps[k].dropped !== undefined && steps[k].dropped! <= at)) n++;
  while (i >= 0 && steps[i].dropped !== undefined && steps[i].dropped! <= at) i--;
  return { step: i >= 0 ? steps[i] : undefined, n };
}

/**
 * A repository at a moment: its head and how many changes had landed. From an index that gives every change, exactly;
 * from one that gives only the latest few, counted back from the total, and unknown before the oldest of them.
 */
export function codeAt(steps: Step[], at: number, partial: boolean, total: number): { step?: Step; n?: number } {
  const h = headAt(steps, at);
  if (!partial) return h;
  if (!steps.length || at < steps[0].at) return {};
  return { step: h.step, n: total - steps.filter((s) => s.at > at).length };
}

/** Messages by time, oldest first; those the index gave no time yet come last. */
export function byTime(posts: HPost[]): (HPost & { t: number })[] {
  return posts
    .map((p) => ({ ...p, t: Number.isFinite(ms(p.time)) ? ms(p.time) : Infinity }))
    .sort((a, b) => a.t - b.t || a.index - b.index);
}

/** How many of the time-ordered messages were posted at or before a moment. */
export function postsUpTo(posts: { t: number }[], at: number, live: boolean): number {
  if (live) return posts.length;
  let lo = 0;
  let hi = posts.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (posts[mid].t <= at) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

/** Activity along the scrubber: each bin's accepts and other steps, by virtual time. */
export function waveOf(events: Ev[], total: number, n: number): Bin[] {
  const bins: Bin[] = Array.from({ length: n }, () => ({ accepted: 0, other: 0 }));
  if (total <= 0) return bins;
  for (const e of events) {
    const b = bins[Math.min(n - 1, Math.floor((e.v / total) * n))];
    if (e.kind === "accepted") b.accepted++;
    else b.other++;
  }
  return bins;
}

/** A moment as the address names it, `#t=2026-11-30T14:05:00Z`: its time, or undefined. */
export function momentFromHash(hash: string): number | undefined {
  const m = /(?:^#|&)t=(\d{4}-\d\d-\d\dT\d\d:\d\d(?::\d\d)?(?:\.\d+)?Z)/.exec(hash);
  if (!m) return undefined;
  const t = Date.parse(m[1]);
  return Number.isFinite(t) ? t : undefined;
}

export const isoSeconds = (t: number) => new Date(Math.round(t / 1000) * 1000).toISOString().replace(".000Z", "Z");

/** A moment in UTC as the page shows it: "Mon 30 Nov, 14:05". */
export function whenLabel(t: number): { day: string; time: string } {
  if (!Number.isFinite(t)) return { day: "", time: "" };
  const d = new Date(t);
  return { day: d.toUTCString().slice(0, 11).replace(",", ""), time: d.toISOString().slice(11, 16) };
}

/** How long, in words, from one moment to another: "3 h", "12 min". */
export function span(from: number | undefined, to: number): string {
  if (from === undefined || !Number.isFinite(from) || !Number.isFinite(to)) return "";
  const s = Math.max(0, Math.round((to - from) / 1000));
  if (s < 60) return "under a minute";
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h} h`;
  return `${Math.round(h / 24)} d`;
}
