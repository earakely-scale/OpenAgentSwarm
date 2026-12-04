/** The orbit drawn on a canvas, for the time-lapse video and the embed: the same rings, dots and agents as the page's. */

import { layout, MAX_MEMBERS, MAX_NAMED, type Geo, type OrbitMember, type OrbitState, type Snap } from "./orbit";

/** The site's dark tokens, which the time-lapse video is drawn in whatever the page's scheme, and the orbit's own: its
 * core, the core's edge, and the initials on an agent. */
export const INK = {
  ink0: "#07090c",
  ink1: "#0c0f14",
  ink2: "#121720",
  ink3: "#1a212c",
  line: "#222b38",
  line2: "#2e3a4b",
  text: "#e8edf4",
  text2: "#a9b4c3",
  text3: "#7a8698",
  amber: "#f5b83d",
  amber2: "#ffd27a",
  bad: "#ff6b6b",
  codex: "#3ec7b6",
  hermes: "#b48cff",
  claude: "#f08a5d",
  none: "#8d99ab",
  other: "#6aa8ff",
  core: "#1c1910",
  coreEdge: "rgba(245,184,61,0.55)",
  initials: "#0b0e12",
};
export type Ink = typeof INK;

/** The light tokens (app/globals.css), for an embed on a light page. */
export const INK_LIGHT: Ink = {
  ink0: "#f5f6f8",
  ink1: "#ffffff",
  ink2: "#eff2f5",
  ink3: "#e4e8ee",
  line: "#dde2e9",
  line2: "#c6ced8",
  text: "#0f1620",
  text2: "#3a4554",
  text3: "#566173",
  amber: "#8c5b00",
  amber2: "#774d00",
  bad: "#c22a2e",
  codex: "#077266",
  hermes: "#7344cf",
  claude: "#b0461b",
  none: "#5d6979",
  other: "#2361c4",
  core: "#fbf2de",
  coreEdge: "rgba(140,91,0,0.5)",
  initials: "#ffffff",
};

export function harnessColor(h?: string, ink: Ink = INK) {
  return h === "claude-code" ? ink.claude : h === "codex" ? ink.codex : h === "hermes" ? ink.hermes : h === "none" ? ink.none : ink.other;
}

const dotOf = (ink: Ink): Record<OrbitState, string> => ({
  none: "transparent",
  open: ink.text3,
  claimed: ink.codex,
  submitted: ink.hermes,
  accepted: ink.amber,
  human: ink.bad,
});

export type Fonts = { head: string; body: string; mono: string };

/** The page's own fonts, by the families next/font gave them, so the canvas sets text as the site does. */
export function pageFonts(): Fonts {
  const s = getComputedStyle(document.documentElement);
  const v = (k: string, fallback: string) => s.getPropertyValue(k).trim() || fallback;
  return {
    head: v("--font-head", "system-ui, sans-serif"),
    body: v("--font-body", "system-ui, sans-serif"),
    mono: v("--font-mono", "ui-monospace, Menlo, monospace"),
  };
}

export async function loadFonts(f: Fonts) {
  await Promise.all(
    [`800 64px ${f.head}`, `700 64px ${f.head}`, `400 32px ${f.body}`, `600 32px ${f.body}`, `500 32px ${f.mono}`, `700 32px ${f.mono}`].map((x) =>
      document.fonts.load(x).catch(() => []),
    ),
  );
}

export type Spark = { task: string; from: string; color: string; at: number };
export type View = ReturnType<typeof layout>;

const POP_S = 0.32;
const SPARK_S = 1.6;

/** Where everything is between frames: each dot glides toward where the latest snapshot puts it, as the page's do. */
export class OrbitMotion {
  readonly at = new Map<string, { x: number; y: number }>();
  readonly born = new Map<string, number>();
  readonly joined = new Map<string, number>();
  constructor(
    public order: OrbitMember[],
    public geo: Geo,
    public big: number,
  ) {}

  /** The layout for `snap`, with every dot moved `dt` seconds toward it; `jump` puts them in place. */
  step(snap: Snap, phase: number, dt: number, t: number, jump = false): View {
    const view = layout(this.order, snap, phase, this.big, this.geo);
    const k = jump ? 1 : 1 - Math.pow(0.0015, Math.min(dt, 0.064));
    for (const [id, target] of view.pos) {
      const cur = this.at.get(id);
      if (!cur) {
        this.at.set(id, { x: target.x, y: target.y });
        this.born.set(id, jump ? -Infinity : t);
        continue;
      }
      cur.x += (target.x - cur.x) * k;
      cur.y += (target.y - cur.y) * k;
    }
    for (const m of this.order.slice(0, MAX_MEMBERS))
      if (snap.members.has(m.id) && !this.joined.has(m.id)) this.joined.set(m.id, jump ? -Infinity : t);
    return view;
  }

  reset() {
    this.at.clear();
    this.born.clear();
    this.joined.clear();
  }
}

const sprites = new Map<string, CanvasImageSource>();

/** A soft glow in one colour, drawn once and stamped behind each piece of work that's moving. */
function glow(color: string): CanvasImageSource {
  let s = sprites.get(color);
  if (s) return s;
  const n = 96;
  const c = typeof OffscreenCanvas !== "undefined" ? new OffscreenCanvas(n, n) : Object.assign(document.createElement("canvas"), { width: n, height: n });
  const g = c.getContext("2d") as CanvasRenderingContext2D;
  const grad = g.createRadialGradient(n / 2, n / 2, 0, n / 2, n / 2, n / 2);
  grad.addColorStop(0, color + "88");
  grad.addColorStop(0.45, color + "30");
  grad.addColorStop(1, color + "00");
  g.fillStyle = grad;
  g.fillRect(0, 0, n, n);
  s = c;
  sprites.set(color, s);
  return s;
}

const ease = (x: number) => 1 - Math.pow(1 - Math.min(1, Math.max(0, x)), 3);
const back = (x: number) => {
  const c = 1.9;
  const v = Math.min(1, Math.max(0, x)) - 1;
  return 1 + (c + 1) * v * v * v + c * v * v;
};

/** Text cut with an ellipsis to fit `max` at the context's current font. */
export function fit(ctx: CanvasRenderingContext2D, s: string, max: number): string {
  if (max <= 0) return "";
  if (ctx.measureText(s).width <= max) return s;
  const chars = [...s];
  let lo = 0;
  let hi = chars.length;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (ctx.measureText(chars.slice(0, mid).join("").trimEnd() + "…").width <= max) lo = mid;
    else hi = mid - 1;
  }
  return lo > 0 ? chars.slice(0, lo).join("").trimEnd() + "…" : "";
}

export type Paint = {
  view: View;
  motion: OrbitMotion;
  snap: Snap;
  marks: Map<string, string>;
  /** Seconds on the scene's clock, for pulses, pops and sparks. */
  t: number;
  sparks: Spark[];
  fonts: Fonts;
  /** Still pulses and halo, for a viewer who asked for less motion. */
  still?: boolean;
  /** The core's count beside it, as the page shows it. */
  coreLabel?: boolean;
  /** That count when the snap holds only some of the accepted work, as a big swarm's live orbit does. */
  accepted?: number;
  /** How much of the scene shows, for fading it in and out. */
  alpha?: number;
  /** Screen pixels per unit of the geometry, where it is drawn small: text too small to read is left out. */
  px?: number;
  /** How much of the agents' names and the core's count shows, for fading them out under a card. */
  text?: number;
  /** The colours, the dark ones (INK) unless given. */
  ink?: Ink;
};

/** Draws the orbit in the geometry's own units; the caller's transform puts it on the canvas. */
export function paintOrbit(ctx: CanvasRenderingContext2D, p: Paint) {
  const { view, motion, snap, t, fonts } = p;
  const ink = p.ink ?? INK;
  const dot = dotOf(ink);
  const g = motion.geo;
  const big = motion.big;
  const { cx: CX, cy: CY } = g;
  ctx.save();
  ctx.globalAlpha = p.alpha ?? 1;
  const base = ctx.globalAlpha;

  ctx.lineCap = "butt";
  ctx.strokeStyle = ink.line;
  ctx.lineWidth = 1.4;
  ctx.setLineDash([2, 9]);
  ctx.beginPath();
  ctx.ellipse(CX, CY, g.orx, g.ory, 0, 0, Math.PI * 2);
  ctx.stroke();
  ctx.strokeStyle = ink.line2;
  ctx.globalAlpha = base * 0.7;
  ctx.setLineDash([1, 6]);
  ctx.beginPath();
  ctx.ellipse(CX, CY, g.arx, g.ary, 0, 0, Math.PI * 2);
  ctx.stroke();

  const shown = view.shown.filter((m) => snap.members.has(m.id));
  const leftOut = motion.order.slice(MAX_MEMBERS).filter((m) => snap.members.has(m.id)).length;
  const more = view.more && leftOut > 0 ? view.more : undefined;
  const grow = (id: string) => back((t - (motion.joined.get(id) ?? -Infinity)) / 0.5);

  ctx.globalAlpha = base * 0.55;
  ctx.lineWidth = 1.2;
  ctx.setLineDash([3, 7]);
  ctx.beginPath();
  for (const m of shown) {
    const a = view.agent.get(m.id)!;
    ctx.moveTo(a.x, a.y);
    ctx.lineTo(CX, CY);
  }
  if (more) {
    ctx.moveTo(more.x, more.y);
    ctx.lineTo(CX, CY);
  }
  ctx.stroke();
  ctx.setLineDash([]);

  const breathe = p.still ? 1 : 1 + 0.03 * (1 - Math.cos((t * 2 * Math.PI) / 6));
  const hr = view.coreR * 1.9 * breathe;
  const halo = ctx.createRadialGradient(CX, CY, 0, CX, CY, hr);
  halo.addColorStop(0, "rgba(245,184,61,0.34)");
  halo.addColorStop(0.6, "rgba(245,184,61,0.1)");
  halo.addColorStop(1, "rgba(245,184,61,0)");
  ctx.globalAlpha = base * (p.still ? 0.92 : 0.85 + 0.15 * (1 - Math.cos((t * 2 * Math.PI) / 6)) * 0.5);
  ctx.fillStyle = halo;
  ctx.beginPath();
  ctx.arc(CX, CY, hr, 0, Math.PI * 2);
  ctx.fill();
  ctx.globalAlpha = base;
  ctx.fillStyle = ink.core;
  ctx.strokeStyle = ink.coreEdge;
  ctx.lineWidth = 1.6;
  ctx.beginPath();
  ctx.arc(CX, CY, view.coreR, 0, Math.PI * 2);
  ctx.fill();
  ctx.stroke();

  ctx.lineCap = "round";
  ctx.lineWidth = 2.4;
  for (const s of p.sparks) {
    const age = (t - s.at) / SPARK_S;
    if (age < 0 || age >= 1) continue;
    const from = view.agent.get(s.from) ?? more;
    const to = motion.at.get(s.task) ?? view.pos.get(s.task) ?? { x: CX, y: CY };
    if (!from) continue;
    const mx = (from.x + to.x) / 2 + (CY - (from.y + to.y) / 2) * 0.25;
    const my = (from.y + to.y) / 2 - (CX - (from.x + to.x) / 2) * 0.25;
    const drawn = Math.min(1, age / 0.4);
    ctx.globalAlpha = base * (age < 0.4 ? 1 : 1 - (age - 0.4) / 0.6);
    ctx.strokeStyle = s.color;
    ctx.beginPath();
    ctx.moveTo(from.x, from.y);
    for (let i = 1; i <= 24; i++) {
      const u = (i / 24) * drawn;
      ctx.lineTo((1 - u) * (1 - u) * from.x + 2 * (1 - u) * u * mx + u * u * to.x, (1 - u) * (1 - u) * from.y + 2 * (1 - u) * u * my + u * u * to.y);
    }
    ctx.stroke();
  }

  const scale = big > 1 ? 1.35 : 1;
  const pulse = p.still ? 1 : 0.725 + 0.275 * Math.cos((t * 2 * Math.PI) / 1.8);
  for (const [id, task] of snap.tasks) {
    if (task.s === "none") continue;
    const pos = motion.at.get(id) ?? view.pos.get(id);
    if (!pos) continue;
    const r = (task.s === "accepted" ? 4.6 : task.s === "open" ? 4.4 : 6.6) * scale * ease((t - (motion.born.get(id) ?? -Infinity)) / POP_S);
    if (r <= 0.1) continue;
    const color = dot[task.s];
    if (task.s === "claimed" || task.s === "submitted") {
      ctx.globalAlpha = base;
      ctx.drawImage(glow(color), pos.x - r * 2.8, pos.y - r * 2.8, r * 5.6, r * 5.6);
    }
    ctx.globalAlpha = base * (task.s === "open" ? 0.75 : task.s === "submitted" ? pulse : 1);
    ctx.fillStyle = color;
    ctx.beginPath();
    ctx.arc(pos.x, pos.y, r, 0, Math.PI * 2);
    ctx.fill();
  }

  const fs = big > 1 ? 30 : 21;
  const px = p.px ?? 1;
  const text = p.text ?? 1;
  const labels = text > 0 && shown.length <= MAX_NAMED && view.shown.length <= MAX_NAMED && fs * px >= 9 ? nameSpots(shown.map((m) => ({ id: m.id, ...view.agent.get(m.id)! })), g, fs) : undefined;
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  for (const m of shown) {
    const a = view.agent.get(m.id)!;
    const k = grow(m.id);
    const color = harnessColor(m.harness, ink);
    const since = t - (motion.joined.get(m.id) ?? -Infinity);
    if (since < 0.9) {
      ctx.globalAlpha = base * 0.8 * (1 - since / 0.9);
      ctx.strokeStyle = color;
      ctx.lineWidth = 2;
      ctx.beginPath();
      ctx.arc(a.x, a.y, a.r + 7 + since * 46, 0, Math.PI * 2);
      ctx.stroke();
    }
    ctx.globalAlpha = base * 0.45;
    ctx.strokeStyle = color;
    ctx.lineWidth = 1.6;
    ctx.beginPath();
    ctx.arc(a.x, a.y, Math.max(0, (a.r + 7) * k), 0, Math.PI * 2);
    ctx.stroke();
    ctx.globalAlpha = base;
    ctx.fillStyle = color;
    ctx.beginPath();
    ctx.arc(a.x, a.y, Math.max(0, a.r * k), 0, Math.PI * 2);
    ctx.fill();
    const mark = p.marks.get(m.id) ?? "?";
    const s = Math.min(1, a.r / (24 * big)) * ([...mark].length > 2 ? 0.78 : 1);
    ctx.fillStyle = ink.initials;
    ctx.font = `700 ${(big > 1 ? 26 : 20) * s * k}px ${fonts.mono}`;
    if (k > 0.3 && 20 * s * px >= 5) ctx.fillText(mark, a.x, a.y + 1);
    const spot = labels?.get(m.id);
    if (spot && k > 0.6) {
      ctx.globalAlpha = base * text * Math.min(1, (k - 0.6) / 0.4);
      ctx.fillStyle = ink.text2;
      ctx.font = `500 ${fs}px ${fonts.body}`;
      ctx.textAlign = spot.anchor;
      ctx.fillText(fit(ctx, m.id, spot.room), spot.x, spot.y);
      ctx.textAlign = "center";
    }
  }
  if (more) {
    ctx.globalAlpha = base;
    ctx.fillStyle = ink.ink1;
    ctx.strokeStyle = ink.line2;
    ctx.lineWidth = 1.6;
    ctx.setLineDash([3, 4]);
    ctx.beginPath();
    ctx.arc(more.x, more.y, more.r, 0, Math.PI * 2);
    ctx.fill();
    ctx.stroke();
    ctx.setLineDash([]);
    const n = `+${leftOut}`;
    ctx.fillStyle = ink.text2;
    ctx.font = `600 ${(big > 1 ? 26 : 21) * Math.min(1, more.r / (24 * big)) * (n.length > 2 ? 0.78 : 1)}px ${fonts.mono}`;
    ctx.fillText(n, more.x, more.y + 1);
  }

  if (p.coreLabel && text > 0 && (big > 1 ? 30 : 22) * px >= 9) {
    let accepted = p.accepted ?? 0;
    if (p.accepted === undefined) for (const x of snap.tasks.values()) if (x.s === "accepted") accepted++;
    const says = `${accepted.toLocaleString("en-US")} accepted`;
    const pt = big > 1 ? 30 : 22;
    ctx.font = `600 ${pt}px ${fonts.body}`;
    const w = ctx.measureText(says).width;
    const blocks = [...view.agent.values(), ...(more ? [more] : [])];
    const clear = (x0: number, x1: number, y0: number, y1: number) => blocks.every((a) => a.x + a.r + 8 < x0 || a.x - a.r - 8 > x1 || a.y + a.r + 8 < y0 || a.y - a.r - 8 > y1);
    const right = CX + view.coreR + 14;
    const left = CX - view.coreR - 14;
    // Beside the core where no agent is; where both sides are taken, the counts elsewhere say it.
    const spot: [number, CanvasTextAlign] | undefined = clear(right, right + w, CY - 22, CY + 14)
      ? [right, "left"]
      : clear(left - w, left, CY - 22, CY + 14)
        ? [left, "right"]
        : undefined;
    if (spot) {
      ctx.globalAlpha = base * text;
      ctx.fillStyle = ink.amber;
      ctx.textAlign = spot[1];
      ctx.fillText(says, spot[0], CY);
    }
  }
  ctx.restore();
}

type Spot = { x: number; y: number; anchor: CanvasTextAlign; room: number };

/**
 * Where each agent's name goes: beside it on the ring's sides, above or below it at the top and bottom, given the width
 * left between its neighbours there.
 */
function nameSpots(list: { id: string; x: number; y: number; r: number }[], g: Geo, fs: number): Map<string, Spot> {
  const out = new Map<string, Spot>();
  const level: { id: string; x: number; y: number }[] = [];
  for (const p of list) {
    const ux = (p.x - g.cx) / (g.arx * g.arx);
    const uy = (p.y - g.cy) / (g.ary * g.ary);
    const ox = ux / (Math.hypot(ux, uy) || 1);
    if (list.length > 6 && Math.abs(ox) >= 0.6) {
      const x = p.x + Math.sign(ox) * (p.r + 11);
      out.set(p.id, { x, y: p.y, anchor: ox > 0 ? "left" : "right", room: ox > 0 ? g.w - x - 6 : x - 6 });
    } else {
      const y = p.y >= g.cy ? p.y + p.r + 22 : p.y - p.r - 18;
      out.set(p.id, { x: p.x, y, anchor: "center", room: 0 });
      level.push({ id: p.id, x: p.x, y });
    }
  }
  for (const p of level) {
    let half = Math.min(p.x, g.w - p.x) - 8;
    for (const q of level) if (q !== p && Math.abs(q.y - p.y) < fs * 1.6) half = Math.min(half, Math.abs(q.x - p.x) / 2 - 6);
    for (const a of list) if (a.id !== p.id && Math.abs(a.y - p.y) < a.r + fs) half = Math.min(half, Math.abs(a.x - p.x) - a.r - 10);
    out.get(p.id)!.room = Math.max(0, 2 * half);
  }
  return out;
}
