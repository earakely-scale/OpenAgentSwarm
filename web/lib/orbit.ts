/** The orbit's geometry, shared by the live component and the link preview drawn on the server. */

import { initials } from "./format";
import { withRebases } from "./rebases";
import type { Timeline } from "./types";

export type OrbitMember = { id: string; harness?: string; voter?: boolean; accepted?: number; last_active?: string };
export type OrbitTask = { id: string; title: string; status: string; claimant?: string; worker?: string; reviewer?: string };

export type OrbitState = "none" | "open" | "claimed" | "submitted" | "accepted" | "human";
export type Snap = { tasks: Map<string, { s: OrbitState; who?: string; order?: number }>; members: Set<string> };

/** Where the orbit's rings sit in its view box: wide for most screens, tall for a phone held upright. */
export type Geo = { w: number; h: number; cx: number; cy: number; orx: number; ory: number; arx: number; ary: number };
export const WIDE: Geo = { w: 1000, h: 560, cx: 500, cy: 280, orx: 455, ory: 246, arx: 300, ary: 160 };
export const TALL: Geo = { w: 1000, h: 980, cx: 500, cy: 490, orx: 440, ory: 440, arx: 300, ary: 300 };
export const W = WIDE.w;
export const H = WIDE.h;
export const CX = WIDE.cx;
export const CY = WIDE.cy;
export const MAX_MEMBERS = 24;
/** Past this many agents on the ring their names show only on hover or focus. */
export const MAX_NAMED = 16;
export const MAX_OPEN = 120;
export const MAX_ACCEPTED = 500;
/** The work an agent holds, and waits on review for, that the orbit draws around it: two rings, and four rows at the gate. */
export const MAX_HELD = 24;
export const MAX_WAITING = 12;

export const TONE: Record<OrbitState, string> = {
  none: "transparent",
  open: "var(--text-3)",
  claimed: "var(--h-codex)",
  submitted: "var(--h-hermes)",
  accepted: "var(--amber)",
  human: "var(--bad)",
};

export function stateOf(status: string): OrbitState {
  if (status === "claimed") return "claimed";
  if (status === "submitted") return "submitted";
  if (status === "accepted") return "accepted";
  if (status === "needs-human") return "human";
  return "open";
}

/** Server and client differ in the last digits of trigonometry, so every coordinate a page renders is rounded. */
const round = (v: number) => Math.round(v * 100) / 100;

/** The members by what they do now: work held (claimed or in review), then accepted work, then the latest active. */
export function rankMembers(members: OrbitMember[], tasks: OrbitTask[]): OrbitMember[] {
  const held = new Map<string, number>();
  for (const t of tasks) {
    const who = t.status === "claimed" ? t.claimant : t.status === "submitted" ? t.worker : undefined;
    if (who) held.set(who, (held.get(who) ?? 0) + 1);
  }
  const seen = new Set<string>();
  const list = members.filter((m) => !seen.has(m.id) && !!seen.add(m.id));
  const active = (m: OrbitMember) => Date.parse(m.last_active ?? "") || 0;
  return list.sort((a, b) => (held.get(b.id) ?? 0) - (held.get(a.id) ?? 0) || (b.accepted ?? 0) - (a.accepted ?? 0) || active(b) - active(a));
}

/** The ranked members with the ring's agents kept in the slots they had, so a refresh moves as few of them as it can. */
export function ringOrder(ranked: OrbitMember[], prev?: string[], cap = MAX_MEMBERS): OrbitMember[] {
  if (!prev?.length) return ranked;
  const top = ranked.slice(0, cap);
  const byId = new Map(top.map((m) => [m.id, m]));
  const fresh = top.filter((m) => !prev.includes(m.id));
  const ring: OrbitMember[] = [];
  for (const id of prev.slice(0, cap)) {
    const m = byId.get(id) ?? fresh.shift();
    if (m) ring.push(m);
  }
  ring.push(...fresh);
  const on = new Set(ring.map((m) => m.id));
  return [...ring, ...ranked.filter((m) => !on.has(m.id))];
}

/** Two or three characters per agent that tell the ring's agents apart: an id's number when it ends in one. */
export function ringInitials(ids: string[]): Map<string, string> {
  const choices = (id: string) => {
    const w = id.split(/[-_.\s]+/).filter(Boolean);
    const last = w[w.length - 1] ?? id;
    const first = w[0] ?? id;
    const d = last.match(/\d+$/)?.[0];
    const c = d ? [d.length > 1 ? d.slice(-3) : first[0] + d] : [];
    c.push(initials(id), first[0] + last.slice(-2), last.slice(0, 3), first.slice(0, 1) + last.slice(0, 2), id.slice(0, 3), id.slice(-3));
    return [...new Set(c.map((x) => [...x].slice(0, 3).join("").toUpperCase()).filter(Boolean))];
  };
  const opts = new Map(ids.map((id) => [id, choices(id)]));
  const out = new Map<string, string>();
  const taken = new Set<string>();
  for (let level = 0; out.size < ids.length && level < 8; level++) {
    const want = new Map<string, string[]>();
    for (const id of ids) {
      if (out.has(id)) continue;
      const o = opts.get(id)!;
      const pick = o[Math.min(level, o.length - 1)];
      want.set(pick, [...(want.get(pick) ?? []), id]);
    }
    for (const [pick, who] of want)
      if (who.length === 1 && !taken.has(pick)) {
        out.set(who[0], pick);
        taken.add(pick);
      }
  }
  let n = 1;
  for (const id of ids) if (!out.has(id)) out.set(id, (opts.get(id)![0].slice(0, 2) + n++).slice(0, 3));
  return out;
}

const arcs = new Map<string, Float64Array>();
const SAMPLES = 720;

/** Parametric angles that space n points evenly along the ellipse's length, the first at the top. */
function slots(n: number, rx: number, ry: number): number[] {
  const key = `${rx},${ry}`;
  let cum = arcs.get(key);
  if (!cum) {
    cum = new Float64Array(SAMPLES + 1);
    let px = 0;
    let py = -ry;
    for (let i = 1; i <= SAMPLES; i++) {
      const t = -Math.PI / 2 + (2 * Math.PI * i) / SAMPLES;
      const x = rx * Math.cos(t);
      const y = ry * Math.sin(t);
      cum[i] = cum[i - 1] + Math.hypot(x - px, y - py);
      px = x;
      py = y;
    }
    arcs.set(key, cum);
  }
  const out: number[] = [];
  let j = 0;
  for (let k = 0; k < n; k++) {
    const want = (cum[SAMPLES] * k) / n;
    while (j < SAMPLES - 1 && cum[j + 1] < want) j++;
    const f = (want - cum[j]) / (cum[j + 1] - cum[j] || 1);
    out.push(-Math.PI / 2 + (2 * Math.PI * (j + f)) / SAMPLES);
  }
  return out;
}

type Spot = { x: number; y: number; r: number; a: number };

/**
 * Where everything sits: agents on a ring, open work on an outer orbit, accepted work in the core's spiral. The first
 * MAX_MEMBERS members take the ring; past them one more slot stands for the rest and gathers their work.
 */
export function layout(members: OrbitMember[], snap: Snap, phase: number, big = 1, g: Geo = WIDE) {
  const { cx: CX, cy: CY } = g;
  const shown = members.slice(0, MAX_MEMBERS);
  const left = members.length - shown.length;
  const n = shown.length + (left > 0 ? 1 : 0);
  const spots = slots(n, g.arx, g.ary).map((a) => ({ x: CX + g.arx * Math.cos(a), y: CY + g.ary * Math.sin(a), a }));
  // An agent's outer ring (7 past its circle) stops short of its neighbour's, however many share the ring.
  let gap = Infinity;
  if (n > 1) for (let i = 0; i < n; i++) gap = Math.min(gap, Math.hypot(spots[i].x - spots[(i + 1) % n].x, spots[i].y - spots[(i + 1) % n].y));
  const rMax = gap / 2 - 10;
  const spot = (i: number, r: number): Spot => ({ x: round(spots[i].x), y: round(spots[i].y), r: round(Math.min(r, rMax)), a: spots[i].a });
  const agent = new Map<string, Spot>();
  shown.forEach((m, i) => agent.set(m.id, spot(i, (24 + Math.min(14, Math.sqrt(m.accepted ?? 0) * 3)) * big)));
  const more = left > 0 ? { ...spot(n - 1, 20 * big), n: left } : undefined;
  const acceptedN = Math.min(MAX_ACCEPTED, [...snap.tasks.values()].filter((t) => t.s === "accepted").length);
  // The core grows with accepted work but stops short of the nearest agent; past that its spiral packs tighter.
  let room = Infinity;
  for (const a of [...agent.values(), ...(more ? [more] : [])]) room = Math.min(room, Math.hypot(a.x - CX, a.y - CY) - a.r - 34 * big);
  const coreR = round(Math.max(46, Math.min(7.4 * Math.sqrt(acceptedN) + 16, room)));
  const step = Math.min(7.4, (coreR - 8) / Math.sqrt(acceptedN + 0.6));
  // Work of an agent the ring leaves out gathers at the slot for the rest; with no such slot (it left), low on the orbit.
  const elsewhere = more ?? { x: CX, y: CY + g.ory * 0.8, r: 14 * big, a: Math.PI / 2 };
  const pos = new Map<string, { x: number; y: number }>();
  const at = (id: string, x: number, y: number) => pos.set(id, { x: round(x), y: round(y) });
  const open: string[] = [];
  const held = new Map<string, string[]>();
  const waiting = new Map<string, string[]>();
  const add = (m: Map<string, string[]>, who: string | undefined, id: string) => {
    const k = who && agent.has(who) ? who : "";
    const l = m.get(k);
    if (l) l.push(id);
    else m.set(k, [id]);
  };
  const human: string[] = [];
  const core: [string, number][] = [];
  for (const [id, t] of snap.tasks) {
    if (t.s === "human") human.push(id);
    else if (t.s === "open") open.push(id);
    else if (t.s === "claimed") add(held, t.who, id);
    else if (t.s === "submitted") add(waiting, t.who, id);
    else if (t.s === "accepted") core.push([id, t.order ?? 0]);
  }
  // Past MAX_ACCEPTED the core draws the newest: each keeps its angle, and its distance counts from the oldest drawn.
  const drawn = core.length > MAX_ACCEPTED ? core.sort((a, b) => b[1] - a[1]).slice(0, MAX_ACCEPTED) : core;
  const from = core.length > MAX_ACCEPTED ? drawn[drawn.length - 1][1] : 0;
  for (const [id, k] of drawn) {
    const r = Math.min(coreR - 8, step * Math.sqrt(k - from + 0.6));
    const th = k * 2.39996 + phase * 0.05;
    at(id, CX + r * Math.cos(th), CY + r * Math.sin(th));
  }
  // The outer ring: work waiting for a person first, so a crowded ring leaves out open work before it.
  const ring = [...human.sort(), ...open.sort()];
  ring.slice(0, MAX_OPEN).forEach((id, j) => {
    const a = (2 * Math.PI * j) / Math.max(1, Math.min(ring.length, MAX_OPEN)) + phase * 0.045;
    at(id, CX + g.orx * Math.cos(a), CY + g.ory * Math.sin(a));
  });
  // Held work circles its agent, a second ring taking what the first can't; `reach` is how far the slot's work goes.
  const dot = 6.6 * Math.min(big, 1.35);
  let reach = elsewhere.r + 16 + dot;
  for (const [who, all] of held) {
    const ids = all.slice(0, MAX_HELD);
    const o = agent.get(who) ?? elsewhere;
    let k = 0;
    for (let ring = 0; k < ids.length; ring++) {
      const R = o.r + 16 + ring * 2.2 * dot;
      const fit = ring > 0 ? ids.length - k : Math.min(ids.length, Math.max(6, Math.floor((2 * Math.PI * R) / (2.3 * dot))));
      for (let j = 0; j < fit; j++, k++) {
        const a = (2 * Math.PI * j) / fit + phase * 0.9 + ring * 0.5;
        at(ids[k], o.x + R * Math.cos(a), o.y + R * Math.sin(a));
      }
      if (o === elsewhere) reach = R + dot;
    }
  }
  for (const [who, all] of waiting) {
    const ids = all.slice(0, MAX_WAITING);
    const o = agent.get(who) ?? elsewhere;
    const dx = o.x - CX;
    const dy = o.y - CY;
    const len = Math.hypot(dx, dy) || 1;
    const far = len - o.r - 20 * big;
    // The gate: just outside the core on the agent's spoke, rows of three fanned across it, never past the agent.
    ids.forEach((id, k) => {
      const d = Math.min(far, coreR + 20 * big + 16 * big * Math.floor(k / 3));
      const off = ((k % 3) - 1) * 21 * big;
      at(id, CX + (dx / len) * d + (-dy / len) * off, CY + (dy / len) * d + (dx / len) * off);
    });
  }
  return { agent, more: more && { ...more, reach: round(reach) }, shown, pos, coreR, openOverflow: Math.max(0, ring.length - MAX_OPEN - Math.max(0, human.length - MAX_OPEN)), humanOverflow: Math.max(0, human.length - MAX_OPEN) };
}

/** The swarm now; `accepted` gives accepted work the places a replay gave it in the core, so its last frame is this one. */
export function nowSnap(tasks: OrbitTask[], members: OrbitMember[], accepted?: Map<string, number>): Snap {
  const m = new Map<string, { s: OrbitState; who?: string; order?: number }>();
  let order = 0;
  if (accepted) for (const k of accepted.values()) order = Math.max(order, k + 1);
  for (const t of tasks) {
    const s = stateOf(t.status);
    m.set(t.id, { s, who: s === "claimed" ? t.claimant : t.worker, order: s === "accepted" ? (accepted?.get(t.id) ?? order++) : undefined });
  }
  return { tasks: m, members: new Set(members.map((x) => x.id)) };
}

/** A replay event at real time `at` and virtual time `v`; a task's last one carries `end`, its state now. */
export type Ev = { at: number; v: number; kind: string; task?: string; actor?: string; member?: string; end?: { s: OrbitState; who?: string } };

const IDLE_CAP_MS = 8 * 60_000;

/** A tick's joins come before its steps, so an agent is on the ring for its first claim. */
const tie = (kind: string) => (kind === "joined" ? -1 : 0);

/**
 * The replay's events, each with a virtual time in which long idle stretches are cut short. Each task's last event also
 * sets its status now, for what its steps can't say (a lapsed lease, a person's call), with its holder as `now` has it.
 * Given each task's repository, submissions an accept sent back to rebase go back when it did.
 */
export function eventsOf(tl: Timeline, now?: Snap, repoOf?: Map<string, string>): Ev[] {
  const joins: Omit<Ev, "v">[] = [];
  for (const m of tl.members) {
    const at = m.joined ? Date.parse(m.joined) : NaN;
    if (Number.isFinite(at)) joins.push({ at, kind: "joined", member: m.id, actor: m.id });
  }
  const lines = tl.tasks.map((t) => ({
    id: t.id,
    status: t.status,
    repo: repoOf?.get(t.id),
    steps: t.steps.map((s) => ({ at: Date.parse(s.at), kind: s.kind, task: t.id, actor: s.actor })).filter((s) => Number.isFinite(s.at)),
  }));
  const raw: Omit<Ev, "v">[] = [...joins, ...withRebases(lines)];
  raw.sort((a, b) => a.at - b.at || tie(a.kind) - tie(b.kind));
  let v = 0;
  const events: Ev[] = raw.map((e, i) => {
    if (i > 0) v += Math.min(e.at - raw[i - 1].at, IDLE_CAP_MS);
    return { ...e, v };
  });
  const last = new Map<string, number>();
  events.forEach((e, i) => e.task && last.set(e.task, i));
  for (const t of tl.tasks) {
    const i = last.get(t.id);
    if (i === undefined) continue;
    const s = stateOf(t.status);
    const cur = now?.tasks.get(t.id);
    events[i].end = { s, who: cur?.s === s ? cur.who : undefined };
  }
  return events;
}

/** A replay in progress: the swarm after its first `upto` events. */
export type Replay = { snap: Snap; upto: number; backs: Map<string, number>; order: number };

export const replayStart = (): Replay => ({ snap: { tasks: new Map(), members: new Set() }, upto: 0, backs: new Map(), order: 0 });

/** The replay after `upto` events: played on from where it is, or from the start again when it goes back. */
export function replayTo(r: Replay, events: Ev[], upto: number): Replay {
  if (upto < r.upto) r = replayStart();
  for (; r.upto < Math.min(upto, events.length); r.upto++) play(r, events[r.upto]);
  return r;
}

function play(r: Replay, e: Ev) {
  const { tasks, members } = r.snap;
  if (e.kind === "joined" && e.member) members.add(e.member);
  if (!e.task) return;
  const cur = tasks.get(e.task);
  switch (e.kind) {
    case "created":
    case "reopened":
    case "released":
      tasks.set(e.task, { s: "open" });
      break;
    case "claimed":
      tasks.set(e.task, { s: "claimed", who: e.actor });
      break;
    case "submitted":
      tasks.set(e.task, { s: "submitted", who: e.actor });
      break;
    case "rebased":
      if (cur?.s === "submitted") tasks.set(e.task, { s: "claimed", who: cur.who });
      break;
    case "accepted":
      tasks.set(e.task, { s: "accepted", who: cur?.who, order: r.order++ });
      break;
    case "sent_back": {
      // A task sent back three times waits for a person, as the swarm's rules have it.
      const backs = (r.backs.get(e.task) ?? 0) + 1;
      r.backs.set(e.task, backs);
      tasks.set(e.task, backs >= 3 ? { s: "human" } : { s: "claimed", who: cur?.who });
      break;
    }
  }
  if (e.kind === "reopened") r.backs.delete(e.task);
  const end = e.end;
  const got = tasks.get(e.task);
  if (!end || (got?.s === end.s && (!end.who || got.who === end.who))) return;
  const holds = end.s === "claimed" || end.s === "submitted";
  tasks.set(e.task, {
    s: end.s,
    who: holds ? (end.who ?? got?.who ?? e.actor) : end.who,
    order: end.s === "accepted" ? (got?.s === "accepted" ? got.order : r.order++) : undefined,
  });
}
