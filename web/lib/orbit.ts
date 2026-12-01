/** The orbit's geometry, shared by the live component and the link preview drawn on the server. */

export type OrbitMember = { id: string; harness?: string; voter?: boolean; accepted?: number };
export type OrbitTask = { id: string; title: string; status: string; claimant?: string; worker?: string; reviewer?: string };

export type OrbitState = "none" | "open" | "claimed" | "submitted" | "accepted" | "human";
export type Snap = { tasks: Map<string, { s: OrbitState; who?: string; order?: number }>; members: Set<string> };

export const W = 1000;
export const H = 560;
export const CX = 500;
export const CY = 280;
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
export function layout(members: OrbitMember[], snap: Snap, phase: number, big = 1) {
  const shown = members.slice(0, MAX_MEMBERS);
  const agent = new Map<string, { x: number; y: number; r: number; a: number }>();
  shown.forEach((m, i) => {
    const a = -Math.PI / 2 + (2 * Math.PI * i) / Math.max(1, shown.length);
    agent.set(m.id, { x: CX + 300 * Math.cos(a), y: CY + 160 * Math.sin(a), r: (24 + Math.min(14, Math.sqrt(m.accepted ?? 0) * 3)) * big, a });
  });
  const acceptedN = [...snap.tasks.values()].filter((t) => t.s === "accepted").length;
  const coreR = Math.max(46, 7.4 * Math.sqrt(Math.min(acceptedN, MAX_ACCEPTED)) + 16);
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
      const r = Math.min(coreR - 8, 7.4 * Math.sqrt(k + 0.6));
      const th = k * 2.39996 + phase * 0.05;
      pos.set(id, { x: CX + r * Math.cos(th), y: CY + r * Math.sin(th) });
    }
  }
  open.sort();
  open.slice(0, MAX_OPEN).forEach((id, j) => {
    const a = (2 * Math.PI * j) / Math.max(1, Math.min(open.length, MAX_OPEN)) + phase * 0.045;
    pos.set(id, { x: CX + 455 * Math.cos(a), y: CY + 246 * Math.sin(a) });
  });
  for (const [who, ids] of held) {
    const g = agent.get(who) ?? { x: CX, y: CY, r: 30, a: 0 };
    ids.forEach((id, k) => {
      const a = (2 * Math.PI * k) / ids.length + phase * 0.9;
      pos.set(id, { x: g.x + (g.r + 16) * Math.cos(a), y: g.y + (g.r + 16) * Math.sin(a) });
    });
  }
  for (const [who, ids] of waiting) {
    const g = agent.get(who) ?? { x: CX + 120, y: CY, r: 30, a: 0 };
    const dx = CX - g.x;
    const dy = CY - g.y;
    const len = Math.hypot(dx, dy) || 1;
    ids.forEach((id, k) => {
      const f = 0.5 + 0.06 * Math.floor(k / 3);
      const off = ((k % 3) - 1) * 16;
      pos.set(id, { x: g.x + dx * f + (-dy / len) * off, y: g.y + dy * f + (dx / len) * off });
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

