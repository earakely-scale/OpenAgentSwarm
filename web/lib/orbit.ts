/** The orbit's geometry, shared by the live component and the link preview drawn on the server. */

export type OrbitMember = { id: string; harness?: string; voter?: boolean; accepted?: number };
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
export const MAX_OPEN = 120;
export const MAX_ACCEPTED = 500;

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

/** Where everything sits: agents on a ring, open work on an outer orbit, accepted work in the core's spiral. */
export function layout(members: OrbitMember[], snap: Snap, phase: number, big = 1, g: Geo = WIDE) {
  const { cx: CX, cy: CY } = g;
  const shown = members.slice(0, MAX_MEMBERS);
  const agent = new Map<string, { x: number; y: number; r: number; a: number }>();
  shown.forEach((m, i) => {
    const a = -Math.PI / 2 + (2 * Math.PI * i) / Math.max(1, shown.length);
    agent.set(m.id, { x: CX + g.arx * Math.cos(a), y: CY + g.ary * Math.sin(a), r: (24 + Math.min(14, Math.sqrt(m.accepted ?? 0) * 3)) * big, a });
  });
  const acceptedN = Math.min(MAX_ACCEPTED, [...snap.tasks.values()].filter((t) => t.s === "accepted").length);
  // The core grows with accepted work but stops short of the nearest agent; past that its spiral packs tighter.
  let room = Infinity;
  for (const a of agent.values()) room = Math.min(room, Math.hypot(a.x - CX, a.y - CY) - a.r - 34 * big);
  const coreR = Math.max(46, Math.min(7.4 * Math.sqrt(acceptedN) + 16, room));
  const step = Math.min(7.4, (coreR - 8) / Math.sqrt(acceptedN + 0.6));
  // Work of an agent the ring leaves out (past the cap, or gone from the swarm) gathers low on the outer orbit.
  const elsewhere = { x: CX, y: CY + g.ory * 0.8, r: 14 * big, a: Math.PI / 2 };
  const pos = new Map<string, { x: number; y: number }>();
  const open: string[] = [];
  const held = new Map<string, string[]>();
  const waiting = new Map<string, string[]>();
  for (const [id, t] of snap.tasks) {
    if (t.s === "open" || t.s === "human") open.push(id);
    else if (t.s === "claimed") held.set(t.who ?? "", [...(held.get(t.who ?? "") ?? []), id]);
    else if (t.s === "submitted") waiting.set(t.who ?? "", [...(waiting.get(t.who ?? "") ?? []), id]);
    else if (t.s === "accepted") {
      const k = t.order ?? 0;
      const r = Math.min(coreR - 8, step * Math.sqrt(k + 0.6));
      const th = k * 2.39996 + phase * 0.05;
      pos.set(id, { x: CX + r * Math.cos(th), y: CY + r * Math.sin(th) });
    }
  }
  open.sort();
  open.slice(0, MAX_OPEN).forEach((id, j) => {
    const a = (2 * Math.PI * j) / Math.max(1, Math.min(open.length, MAX_OPEN)) + phase * 0.045;
    pos.set(id, { x: CX + g.orx * Math.cos(a), y: CY + g.ory * Math.sin(a) });
  });
  for (const [who, ids] of held) {
    const g = agent.get(who) ?? elsewhere;
    ids.forEach((id, k) => {
      const a = (2 * Math.PI * k) / ids.length + phase * 0.9;
      pos.set(id, { x: g.x + (g.r + 16) * Math.cos(a), y: g.y + (g.r + 16) * Math.sin(a) });
    });
  }
  for (const [who, ids] of waiting) {
    const g = agent.get(who) ?? elsewhere;
    const dx = g.x - CX;
    const dy = g.y - CY;
    const len = Math.hypot(dx, dy) || 1;
    const far = len - g.r - 20 * big;
    // The gate: just outside the core on the agent's spoke, rows of three fanned across it, never past the agent.
    ids.forEach((id, k) => {
      const d = Math.min(far, coreR + 20 * big + 16 * big * Math.floor(k / 3));
      const off = ((k % 3) - 1) * 21 * big;
      pos.set(id, { x: CX + (dx / len) * d + (-dy / len) * off, y: CY + (dy / len) * d + (dx / len) * off });
    });
  }
  return { agent, pos, coreR, openOverflow: Math.max(0, open.length - MAX_OPEN) };
}

export function nowSnap(tasks: OrbitTask[], members: OrbitMember[]): Snap {
  const m = new Map<string, { s: OrbitState; who?: string; order?: number }>();
  let order = 0;
  for (const t of tasks) {
    const s = stateOf(t.status);
    m.set(t.id, { s, who: s === "claimed" ? t.claimant : t.worker, order: s === "accepted" ? order++ : undefined });
  }
  return { tasks: m, members: new Set(members.map((x) => x.id)) };
}

