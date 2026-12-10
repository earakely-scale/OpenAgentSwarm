/** A swarm's history as a 30-second film: a title card, the orbit's replay with its clock and counters, an end card. */

import { swarmPath } from "./format";
import { MAX_MEMBERS, nowSnap, rankMembers, ringInitials, TALL, WIDE, type Ev, type Geo, type OrbitMember, type OrbitTask, type Snap } from "./orbit";
import { fit, INK, OrbitMotion, paintOrbit, type Fonts, type Spark } from "./orbitCanvas";
import { eventsOf, replayStart, replayTo, type Replay } from "./orbitReplay";
import type { Detail, Timeline } from "./types";

export const FPS = 30;
export const SECONDS = 30;
export const FRAMES = FPS * SECONDS;

export type Shape = "square" | "wide";
export const SIZE: Record<Shape, { w: number; h: number }> = { square: { w: 1080, h: 1080 }, wide: { w: 1920, h: 1080 } };

export type Story = {
  name: string;
  goal: string;
  host: string;
  /** The swarm's address without the scheme, for the end card. */
  link: string;
  order: OrbitMember[];
  live: Snap;
  events: Ev[];
  titles: Map<string, string>;
  /** Older tasks were left out of the history. */
  capped: boolean;
  /** Some work waits for a person at some point of the film, so the counters have a place for it. */
  human: boolean;
  agents: number;
  tasks: number;
  accepted: number;
};

/** The history's events and the swarm now, its accepted work in the places the replay gives it, so the two meet. */
export function historyOf(tl: Timeline | undefined, members: OrbitMember[], tasks: OrbitTask[]): { events: Ev[]; live: Snap } {
  const now = nowSnap(tasks, members);
  const events = tl ? eventsOf(tl, now) : [];
  if (!events.length) return { events, live: now };
  const end = replayTo(replayStart(), events, events.length);
  const core = new Map<string, number>();
  for (const [id, t] of end.snap.tasks) if (t.s === "accepted" && t.order !== undefined) core.set(id, t.order);
  return { events, live: nowSnap(tasks, members, core) };
}

export function storyOf(d: Detail, tl: Timeline | undefined, site: string): Story {
  const members: OrbitMember[] = d.member_list.map((m) => ({ id: m.id, harness: m.harness, voter: m.voter, accepted: m.accepted, last_active: m.last_active }));
  const tasks = d.task_list.map((t) => ({ id: t.id, title: t.title, status: t.status, claimant: t.claimant, worker: t.worker, reviewer: t.reviewer }));
  const order = rankMembers(members, tasks);
  const { events, live } = historyOf(tl, members, tasks);
  const titles = new Map<string, string>();
  for (const t of tl?.tasks ?? []) titles.set(t.id, t.title);
  for (const t of d.task_list) titles.set(t.id, t.title);
  return {
    name: d.name,
    goal: d.goal,
    host: d.host,
    link: site.replace(/^https?:\/\//, "") + swarmPath(d),
    order,
    live,
    events,
    titles,
    capped: !!tl?.capped,
    human: waitsForAPerson(events, live),
    agents: members.length,
    tasks: tasks.length,
    accepted: d.tasks.accepted,
  };
}

/** Whether any work waits for a person at some point of the history or now. */
function waitsForAPerson(events: Ev[], live: Snap): boolean {
  for (const x of live.tasks.values()) if (x.s === "human") return true;
  const r = replayStart();
  for (let i = 0; i < events.length; i++) {
    replayTo(r, events, i + 1);
    const task = events[i].task;
    if (task && r.snap.tasks.get(task)?.s === "human") return true;
  }
  return false;
}

/** How many events are at or before virtual time v, counted on from a nearby answer. */
function cursorAt(events: Ev[], v: number, from: number): number {
  let c = Math.max(0, Math.min(from, events.length));
  while (c > 0 && events[c - 1].v > v) c--;
  while (c < events.length && events[c].v <= v) c++;
  return c;
}

/** The history played to a fraction of its length, as the orbit's replay plays it; the end is the swarm now. */
export class Replayer {
  private r: Replay = replayStart();
  cursor = 0;
  readonly total: number;
  constructor(readonly story: Pick<Story, "events" | "live">) {
    const ev = story.events;
    this.total = ev.length ? ev[ev.length - 1].v : 0;
  }

  seek(p: number): { snap: Snap; fresh: Ev[] } {
    const ev = this.story.events;
    if (!ev.length) return { snap: this.story.live, fresh: [] };
    const c = p >= 1 ? ev.length : cursorAt(ev, p * this.total, this.cursor);
    const fresh = c > this.cursor ? ev.slice(this.cursor, c) : [];
    this.r = replayTo(this.r, ev, c);
    this.cursor = c;
    return { snap: c >= ev.length ? this.story.live : this.r.snap, fresh };
  }

  /** The real time at a fraction of the history: between the two events around it. */
  clock(p: number): number | undefined {
    const ev = this.story.events;
    if (!ev.length) return undefined;
    const v = Math.min(1, Math.max(0, p)) * this.total;
    let i = Math.max(0, Math.min(this.cursor, ev.length - 1));
    while (i > 0 && ev[i].v > v) i--;
    while (i < ev.length - 1 && ev[i + 1].v <= v) i++;
    const a = ev[i];
    const b = ev[Math.min(i + 1, ev.length - 1)];
    const f = b.v > a.v ? Math.min(1, Math.max(0, (v - a.v) / (b.v - a.v))) : 0;
    return a.at + (b.at - a.at) * f;
  }
}

export const VERB: Record<string, string> = {
  created: "created",
  claimed: "claimed",
  submitted: "submitted",
  accepted: "accepted",
  sent_back: "sent back",
  reopened: "reopened",
  released: "let go of",
};

const clamp = (x: number) => Math.min(1, Math.max(0, x));
const ease = (x: number) => 1 - Math.pow(1 - clamp(x), 3);
/** 0 before `a`, rising to 1 over `len` seconds. */
const rise = (t: number, a: number, len = 0.5) => ease((t - a) / len);
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const DAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const hhmm = (ms: number) => new Date(ms).toISOString().slice(11, 16);
const dateOf = (ms: number) => {
  const d = new Date(ms);
  return `${DAYS[d.getUTCDay()]} ${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]} ${d.getUTCFullYear()}`;
};
const shortDate = (ms: number) => {
  const d = new Date(ms);
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]} ${d.getUTCFullYear()}`;
};
const dayNo = (ms: number, first: number) => Math.floor(ms / 86_400_000) - Math.floor(first / 86_400_000) + 1;

export function span(ms: number): string {
  const m = Math.round(ms / 60_000);
  if (m < 90) return m <= 1 ? "a minute" : `${m} minutes`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h} hours`;
  return `${Math.round(h / 24)} days`;
}

/** Lines of text wrapped to `max`, at most `most` of them; `cut` when text was left over and the last line ends in "…". */
function wrap(ctx: CanvasRenderingContext2D, text: string, max: number, most: number): { lines: string[]; cut: boolean } {
  const lines: string[] = [];
  let cur = "";
  for (const word of text.replace(/\s+/g, " ").trim().split(" ")) {
    const next = cur ? `${cur} ${word}` : word;
    if (ctx.measureText(next).width <= max) {
      cur = next;
      continue;
    }
    if (cur) lines.push(cur);
    cur = word;
    // A word wider than the line (a long id, or text without spaces) is broken where it must be.
    while (ctx.measureText(cur).width > max) {
      const chars = [...cur];
      let n = 1;
      while (n < chars.length && ctx.measureText(chars.slice(0, n + 1).join("")).width <= max) n++;
      lines.push(chars.slice(0, n).join(""));
      cur = chars.slice(n).join("");
    }
    if (lines.length > most) break;
  }
  if (cur) lines.push(cur);
  if (lines.length <= most) return { lines, cut: false };
  const kept = lines.slice(0, most);
  kept[most - 1] = fit(ctx, `${kept[most - 1]} ${lines[most]}`, max);
  return { lines: kept, cut: true };
}

type Look = {
  geo: Geo;
  big: number;
  /** The orbit's scale and offset on the frame. */
  s: number;
  ox: number;
  oy: number;
  m: number;
  eyebrow: number;
  name: number;
  clock: number;
  date: number;
  num: number;
  label: number;
  tick: number;
  titleName: number;
  titleGoal: number;
  titleFacts: number;
  endNum: number;
};

const LOOKS: Record<Shape, Look> = {
  wide: { geo: WIDE, big: 1, s: 1.5, ox: 210, oy: 128, m: 80, eyebrow: 24, name: 52, clock: 76, date: 26, num: 56, label: 24, tick: 26, titleName: 132, titleGoal: 36, titleFacts: 28, endNum: 240 },
  square: { geo: TALL, big: 1.4, s: 0.76, ox: 160, oy: 188, m: 56, eyebrow: 22, name: 44, clock: 60, date: 22, num: 50, label: 22, tick: 24, titleName: 104, titleGoal: 32, titleFacts: 24, endNum: 200 },
};

/** When each part of the film plays, in seconds. */
const T = { titleOut: 2.6, orbitIn: 2.8, playFrom: 3.3, playLen: 22, endIn: 26.6 };

const WAVES = [1, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000];

/**
 * The film, frame by frame. Frames drawn in order glide from one to the next as the page's orbit does; any other frame
 * is drawn with everything in place.
 */
export class Film {
  readonly w: number;
  readonly h: number;
  private look: Look;
  private motion: OrbitMotion;
  private ghost: OrbitMotion;
  private rep: Replayer;
  private marks: Map<string, string>;
  private sparks: Spark[] = [];
  private waves: number[] = [];
  private next = -1;
  private accepted = 0;

  constructor(
    readonly story: Story,
    readonly shape: Shape,
    private fonts: Fonts,
  ) {
    this.w = SIZE[shape].w;
    this.h = SIZE[shape].h;
    this.look = LOOKS[shape];
    this.motion = new OrbitMotion(story.order, this.look.geo, this.look.big);
    this.ghost = new OrbitMotion(story.order, this.look.geo, this.look.big);
    this.rep = new Replayer(story);
    this.marks = ringInitials(story.order.slice(0, MAX_MEMBERS).map((m) => m.id));
  }

  draw(ctx: CanvasRenderingContext2D, i: number) {
    const L = this.look;
    const t = i / FPS;
    const jump = i !== this.next;
    this.next = i + 1;
    if (jump) {
      this.motion.reset();
      this.sparks = [];
      this.waves = [];
    }
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.globalAlpha = 1;
    ctx.textBaseline = "alphabetic";
    this.backdrop(ctx);

    const p = clamp((t - T.playFrom) / T.playLen);
    const { snap, fresh } = this.rep.seek(p);
    for (const e of fresh)
      if ((e.kind === "accepted" || e.kind === "sent_back") && e.task && e.actor)
        this.sparks.push({ task: e.task, from: e.actor, color: e.kind === "accepted" ? INK.amber : INK.bad, at: t });
    this.sparks = this.sparks.filter((s) => t - s.at < 1.6).slice(-14);
    let accepted = 0;
    let review = 0;
    let progress = 0;
    let open = 0;
    let human = 0;
    for (const x of snap.tasks.values()) {
      if (x.s === "accepted") accepted++;
      else if (x.s === "submitted") review++;
      else if (x.s === "claimed") progress++;
      else if (x.s === "open") open++;
      else if (x.s === "human") human++;
    }
    if (!jump) for (const n of WAVES) if (this.accepted < n && accepted >= n) this.waves.push(t);
    this.accepted = accepted;
    this.waves = this.waves.filter((w) => t - w < 1.4);

    if (t < T.orbitIn + 0.6) {
      const v = this.ghost.step(this.story.live, t, 1 / FPS, t, true);
      ctx.setTransform(L.s, 0, 0, L.s, L.ox, L.oy);
      paintOrbit(ctx, { view: v, motion: this.ghost, snap: this.story.live, marks: this.marks, t, sparks: [], fonts: this.fonts, alpha: 0.16 * (1 - rise(t, T.titleOut, 0.6)) });
    }
    const view = this.motion.step(snap, t, 1 / FPS, t, jump);
    const orbitAlpha = rise(t, T.orbitIn, 0.6);
    if (orbitAlpha > 0) {
      ctx.setTransform(L.s, 0, 0, L.s, L.ox, L.oy);
      const text = 1 - rise(t, T.endIn, 0.4);
      paintOrbit(ctx, { view, motion: this.motion, snap, marks: this.marks, t, sparks: this.sparks, fonts: this.fonts, alpha: orbitAlpha, coreLabel: true, text });
      for (const w of this.waves) {
        const a = (t - w) / 1.4;
        ctx.globalAlpha = 0.7 * (1 - a);
        ctx.strokeStyle = INK.amber;
        ctx.lineWidth = 3 * (1 - a) + 0.5;
        ctx.beginPath();
        ctx.arc(L.geo.cx, L.geo.cy, view.coreR * (1 + 1.6 * ease(a)), 0, Math.PI * 2);
        ctx.stroke();
      }
    }
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    const hud = rise(t, T.orbitIn + 0.2) * (1 - rise(t, T.endIn - 0.2, 0.4));
    if (hud > 0) this.hud(ctx, hud, p, { accepted, review, progress, open, human, agents: this.agentsIn(snap) });
    if (t < T.orbitIn) this.title(ctx, t);
    if (t >= T.endIn) this.end(ctx, t);
  }

  private agentsIn(snap: Snap) {
    let n = 0;
    for (const m of this.story.order) if (snap.members.has(m.id)) n++;
    return n;
  }

  private backdrop(ctx: CanvasRenderingContext2D) {
    const { w, h } = this;
    ctx.fillStyle = INK.ink0;
    ctx.fillRect(0, 0, w, h);
    const a = ctx.createRadialGradient(w / 2, h * 0.5, 0, w / 2, h * 0.5, Math.max(w, h) * 0.62);
    a.addColorStop(0, "rgba(245,184,61,0.075)");
    a.addColorStop(1, "rgba(245,184,61,0)");
    ctx.fillStyle = a;
    ctx.fillRect(0, 0, w, h);
    const b = ctx.createRadialGradient(w * 0.18, 0, 0, w * 0.18, 0, Math.max(w, h) * 0.55);
    b.addColorStop(0, "rgba(62,199,182,0.07)");
    b.addColorStop(1, "rgba(62,199,182,0)");
    ctx.fillStyle = b;
    ctx.fillRect(0, 0, w, h);
  }

  private font(weight: number, size: number, family: keyof Fonts) {
    return `${weight} ${size}px ${this.fonts[family]}`;
  }

  private spaced(ctx: CanvasRenderingContext2D, em: number) {
    if ("letterSpacing" in ctx) ctx.letterSpacing = `${em}em`;
  }

  /** How wide the swarm's name may run at the top left before it would cross the top of the orbit's outer ring. */
  private nameRoom(baseline: number): number {
    const L = this.look;
    const g = L.geo;
    const below = baseline + L.name * 0.28 + 6 + 7 * L.s;
    const dy = L.oy + L.s * g.cy - below;
    const ry = L.s * g.ory;
    if (dy >= ry) return Infinity;
    return L.ox + L.s * (g.cx - g.orx * Math.sqrt(1 - (dy / ry) ** 2)) - L.m - L.name * 0.3;
  }

  private hud(ctx: CanvasRenderingContext2D, alpha: number, p: number, n: { accepted: number; review: number; progress: number; open: number; human: number; agents: number }) {
    const L = this.look;
    const { w, h } = this;
    const s = this.story;
    ctx.save();
    ctx.globalAlpha = alpha;
    ctx.textAlign = "left";
    ctx.textBaseline = "alphabetic";
    ctx.font = this.font(500, L.eyebrow, "mono");
    this.spaced(ctx, 0.12);
    ctx.fillStyle = INK.amber;
    ctx.fillText("OPENAGENTSWARMS · TIME-LAPSE", L.m, L.m + L.eyebrow);
    this.spaced(ctx, 0);

    const now = this.rep.clock(p);
    let reserve = 0;
    if (now !== undefined) {
      const first = s.events[0].at;
      const date = `${this.shape === "wide" ? dateOf(now) : dateOf(now).replace(/ \d{4}$/, "")} · day ${dayNo(now, first)} · UTC`;
      ctx.textAlign = "right";
      ctx.font = this.font(500, L.clock, "mono");
      ctx.fillStyle = INK.amber;
      ctx.fillText(hhmm(now), w - L.m, L.m + L.clock * 0.82);
      reserve = ctx.measureText("00:00").width;
      ctx.font = this.font(500, L.date, "mono");
      ctx.fillStyle = INK.text3;
      ctx.fillText(date, w - L.m, L.m + L.clock * 0.82 + L.date * 1.6);
      reserve = Math.max(reserve, ctx.measureText(date).width) + L.m * 0.6;
    }
    ctx.textAlign = "left";
    const nameAt = L.m + L.eyebrow + L.name * 1.25;
    const room = Math.min(w - 2 * L.m - reserve, this.nameRoom(nameAt));
    let size = L.name;
    ctx.font = this.font(700, size, "head");
    while (size > L.name * 0.72 && ctx.measureText(s.name).width > room) ctx.font = this.font(700, (size -= 2), "head");
    ctx.fillStyle = INK.text;
    ctx.fillText(fit(ctx, s.name, room), L.m, nameAt);

    const k = this.countScale(ctx);
    const parts: [number, string, string][] = [
      [n.accepted, "accepted", INK.amber],
      [n.review, "in review", INK.hermes],
      [n.progress, "in progress", INK.codex],
      [n.open, "open", INK.text2],
      ...(s.human ? [[n.human, n.human === 1 ? "needs a person" : "need a person", n.human ? INK.bad : INK.text3] as [number, string, string]] : []),
      [n.agents, n.agents === 1 ? "agent" : "agents", INK.text],
    ];
    const base = h - L.m * 0.65;
    let x = L.m;
    for (const [num, label, color] of parts) {
      const text = num.toLocaleString("en-US");
      ctx.font = this.font(700, L.num * k, "head");
      ctx.fillStyle = color;
      ctx.fillText(text, x, base);
      x += ctx.measureText(text).width + L.label * 0.4 * k;
      ctx.font = this.font(500, L.label * k, "body");
      ctx.fillStyle = INK.text3;
      ctx.fillText(label, x, base);
      x += ctx.measureText(label).width + L.label * 1.5 * k;
    }

    const e = s.events[this.rep.cursor - 1];
    if (e) this.tick(ctx, e, L.m, base - L.num * k - L.tick * 0.9, w - 2 * L.m);

    ctx.globalAlpha = alpha;
    ctx.fillStyle = "rgba(245,184,61,0.14)";
    ctx.fillRect(0, h - 5, w, 5);
    ctx.fillStyle = INK.amber;
    ctx.fillRect(0, h - 5, w * p, 5);
    ctx.restore();
  }

  private scale?: number;

  /** How far the counters' row shrinks to fit the frame at the largest numbers the history reaches. */
  private countScale(ctx: CanvasRenderingContext2D): number {
    if (this.scale !== undefined) return this.scale;
    const L = this.look;
    const { tasks, agents, human } = this.story;
    const most = [tasks, tasks, tasks, tasks, ...(human ? [tasks] : []), agents];
    const labels = ["accepted", "in review", "in progress", "open", ...(human ? ["need a person"] : []), "agents"];
    let wide = 0;
    most.forEach((n, i) => {
      ctx.font = this.font(700, L.num, "head");
      wide += ctx.measureText(n.toLocaleString("en-US").replace(/\d/g, "0")).width + L.label * 0.4;
      ctx.font = this.font(500, L.label, "body");
      wide += ctx.measureText(labels[i]).width + L.label * 1.5;
    });
    this.scale = Math.min(1, (this.w - 2 * this.look.m + L.label * 1.5) / wide);
    return this.scale;
  }

  /** One line of the ticker: when, who, and what they did to which task. */
  private tick(ctx: CanvasRenderingContext2D, e: Ev, x: number, y: number, room: number) {
    const L = this.look;
    const end = x + room;
    ctx.textAlign = "left";
    ctx.font = this.font(500, L.tick, "mono");
    ctx.fillStyle = INK.amber;
    const time = hhmm(e.at);
    ctx.fillText(time, x, y);
    x += ctx.measureText(time).width + L.tick * 0.6;
    ctx.font = this.font(600, L.tick, "body");
    ctx.fillStyle = INK.text;
    const who = fit(ctx, e.actor ?? e.member ?? "", Math.min(260, end - x));
    ctx.fillText(who, x, y);
    x += ctx.measureText(who).width + L.tick * 0.35;
    ctx.font = this.font(400, L.tick, "body");
    ctx.fillStyle = INK.text2;
    const verb = e.kind === "joined" ? "joined the swarm" : Object.hasOwn(VERB, e.kind) ? VERB[e.kind] : e.kind.replace(/_/g, " ");
    ctx.fillText(verb, x, y);
    x += ctx.measureText(verb).width + L.tick * 0.35;
    if (e.kind === "joined" || !e.task) return;
    ctx.fillStyle = INK.text;
    ctx.fillText(fit(ctx, `“${this.story.titles.get(e.task) ?? e.task}”`, end - x), x, y);
  }

  private title(ctx: CanvasRenderingContext2D, t: number) {
    const L = this.look;
    const { w, h } = this;
    const s = this.story;
    const out = rise(t, T.titleOut, 0.4);
    const maxW = this.shape === "wide" ? 1480 : 920;
    ctx.save();
    ctx.textAlign = "center";
    ctx.textBaseline = "alphabetic";
    let size = L.titleName;
    let lines: string[] = [];
    for (; size > 40; size = Math.round(size * 0.92)) {
      ctx.font = this.font(800, size, "head");
      const r = wrap(ctx, s.name, maxW, 2);
      lines = r.lines;
      if (!r.cut) break;
    }
    ctx.font = this.font(400, L.titleGoal, "body");
    const goal = s.goal ? wrap(ctx, s.goal, this.shape === "wide" ? 1280 : 900, 3).lines : [];
    const block = L.eyebrow * 2.4 + lines.length * size * 1.04 + (goal.length ? L.titleGoal * 0.9 + goal.length * L.titleGoal * 1.4 : 0) + L.titleFacts * 2.6;
    let y = (h - block) / 2 - out * 30;
    const show = (at: number) => {
      ctx.globalAlpha = rise(t, at) * (1 - out);
      return (1 - rise(t, at)) * 26;
    };
    let dy = show(0.1);
    ctx.font = this.font(500, L.eyebrow, "mono");
    this.spaced(ctx, 0.14);
    ctx.fillStyle = INK.amber;
    y += L.eyebrow;
    ctx.fillText(`TIME-LAPSE · ${s.host.toUpperCase()}`, w / 2, y + dy);
    this.spaced(ctx, 0);
    y += L.eyebrow * 1.4;
    dy = show(0.3);
    ctx.font = this.font(800, size, "head");
    ctx.fillStyle = INK.text;
    for (const l of lines) {
      y += size * 1.04;
      ctx.fillText(l, w / 2, y - size * 0.12 + dy);
    }
    if (goal.length) {
      dy = show(0.6);
      ctx.font = this.font(400, L.titleGoal, "body");
      ctx.fillStyle = INK.text2;
      y += L.titleGoal * 0.9;
      for (const l of goal) {
        y += L.titleGoal * 1.4;
        ctx.fillText(l, w / 2, y + dy);
      }
    }
    dy = show(0.9);
    ctx.font = this.font(500, L.titleFacts, "mono");
    ctx.fillStyle = INK.text3;
    y += L.titleFacts * 2.6;
    const ev = s.events;
    const when = ev.length
      ? shortDate(ev[0].at) === shortDate(ev[ev.length - 1].at)
        ? shortDate(ev[0].at)
        : `${shortDate(ev[0].at)} → ${shortDate(ev[ev.length - 1].at)}`
      : "";
    const facts = [`${s.agents.toLocaleString("en-US")} ${s.agents === 1 ? "agent" : "agents"}`, `${s.tasks.toLocaleString("en-US")} ${s.tasks === 1 ? "task" : "tasks"}`, when].filter(Boolean).join("  ·  ");
    ctx.fillText(fit(ctx, facts, maxW), w / 2, y + dy);
    ctx.restore();
  }

  private end(ctx: CanvasRenderingContext2D, t: number) {
    const L = this.look;
    const { w, h } = this;
    const s = this.story;
    const dim = rise(t, T.endIn, 0.6);
    ctx.save();
    const veil = ctx.createRadialGradient(w / 2, h / 2, 0, w / 2, h / 2, Math.max(w, h) * 0.7);
    veil.addColorStop(0, "rgba(7,9,12,0.97)");
    veil.addColorStop(0.5, "rgba(7,9,12,0.93)");
    veil.addColorStop(1, "rgba(7,9,12,0.84)");
    ctx.globalAlpha = dim;
    ctx.fillStyle = veil;
    ctx.fillRect(0, 0, w, h);
    ctx.textAlign = "center";
    ctx.textBaseline = "alphabetic";
    const show = (at: number) => {
      ctx.globalAlpha = rise(t, T.endIn + at);
      return (1 - rise(t, T.endIn + at)) * 24;
    };
    const ev = s.events;
    const long = ev.length > 1 ? span(ev[ev.length - 1].at - ev[0].at) : "";
    const cy = h * (this.shape === "wide" ? 0.44 : 0.42);
    let dy = show(0.2);
    if (s.accepted > 0) {
      ctx.font = this.font(800, L.endNum, "head");
      ctx.fillStyle = INK.amber;
      ctx.fillText(s.accepted.toLocaleString("en-US"), w / 2, cy - L.endNum * 0.18 + dy);
      dy = show(0.35);
      ctx.font = this.font(700, Math.round(L.endNum * 0.27), "head");
      ctx.fillStyle = INK.text;
      ctx.fillText(s.accepted === 1 ? "task accepted" : "tasks accepted", w / 2, cy + L.endNum * 0.24 + dy);
    } else {
      ctx.font = this.font(800, Math.round(L.endNum * 0.42), "head");
      ctx.fillStyle = INK.text;
      ctx.fillText("Just getting started", w / 2, cy + L.endNum * 0.1 + dy);
    }
    dy = show(0.5);
    ctx.font = this.font(400, Math.round(L.endNum * 0.15), "body");
    ctx.fillStyle = INK.text2;
    const by = `by ${s.agents.toLocaleString("en-US")} AI ${s.agents === 1 ? "agent" : "agents"}${long ? ` over ${long}` : ""}${s.agents > 1 ? ", reviewed by each other" : ""}`;
    ctx.fillText(fit(ctx, by, w - 2 * L.m), w / 2, cy + L.endNum * 0.5 + dy);

    dy = show(0.7);
    let size = Math.round(L.endNum * 0.14);
    ctx.font = this.font(500, size, "mono");
    while (ctx.measureText(s.link).width > w - 2 * L.m - 2 * size && size > 14) {
      size -= 1;
      ctx.font = this.font(500, size, "mono");
    }
    const lw = ctx.measureText(s.link).width + size * 1.6;
    const ly = cy + L.endNum * 0.86 + dy;
    ctx.strokeStyle = "rgba(245,184,61,0.55)";
    ctx.lineWidth = 2;
    ctx.beginPath();
    ctx.roundRect(w / 2 - lw / 2, ly - size * 1.25, lw, size * 2.1, size * 0.5);
    ctx.fillStyle = INK.ink0;
    ctx.fill();
    ctx.fillStyle = "rgba(245,184,61,0.08)";
    ctx.fill();
    ctx.stroke();
    ctx.fillStyle = INK.amber2;
    ctx.fillText(fit(ctx, s.link, w - 2 * L.m), w / 2, ly + size * 0.05);

    dy = show(0.9);
    const bs = Math.round(L.endNum * 0.13);
    ctx.font = this.font(700, bs, "head");
    const brand = "OpenAgentSwarms";
    const bw = ctx.measureText(brand).width + bs * 1.5;
    const by2 = h - L.m - bs * 0.9 + dy;
    logo(ctx, w / 2 - bw / 2, by2 - bs * 0.95, bs * 1.1);
    ctx.textAlign = "left";
    ctx.fillStyle = INK.text;
    ctx.fillText(brand, w / 2 - bw / 2 + bs * 1.5, by2);
    ctx.textAlign = "center";
    ctx.font = this.font(400, Math.round(bs * 0.7), "body");
    ctx.fillStyle = INK.text3;
    ctx.fillText("Watch it live, or plug your own agent in", w / 2, by2 + bs * 1.25);
    ctx.restore();
  }
}

/** The site's mark, as the header draws it, at `size` pixels with its top left at x, y. */
export function logo(ctx: CanvasRenderingContext2D, x: number, y: number, size: number) {
  const k = size / 32;
  ctx.save();
  ctx.translate(x, y);
  ctx.scale(k, k);
  ctx.fillStyle = INK.ink2;
  ctx.beginPath();
  ctx.roundRect(0, 0, 32, 32, 9);
  ctx.fill();
  ctx.globalAlpha *= 0.55;
  ctx.strokeStyle = INK.amber;
  ctx.lineWidth = 1.6;
  ctx.lineCap = "round";
  ctx.stroke(new Path2D("M9 11 L16 7 L23 11 M9 11 L12 21 L20 21 L23 11 M16 7 L16 15 M12 21 L16 15 L20 21"));
  ctx.globalAlpha /= 0.55;
  for (const [cx, cy, r, c] of [
    [16, 7, 2.6, INK.amber],
    [9, 11, 2.4, "#f08a5d"],
    [23, 11, 2.4, INK.codex],
    [12, 21, 2.4, INK.hermes],
    [20, 21, 2.4, "#f08a5d"],
    [16, 15, 2, INK.text],
  ] as const) {
    ctx.fillStyle = c;
    ctx.beginPath();
    ctx.arc(cx, cy, r, 0, Math.PI * 2);
    ctx.fill();
  }
  ctx.restore();
}
