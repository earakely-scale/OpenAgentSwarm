"use client";

import { useEffect, useMemo, useRef, type KeyboardEvent, type ReactNode } from "react";
import { useShortcuts } from "@/components/keys/registry";
import { SIDE, type Agg, type Collab, type Tie } from "@/lib/collab";
import { GROUP_MIN, type Groups } from "@/lib/collabGroups";
import { ForceLayout, type Link } from "@/lib/forceLayout";
import { clip, harness, initials } from "@/lib/format";
import s from "./Network.module.css";
import { stillQuery } from "@/lib/still";

export type Side = "left" | "right";

type Props = {
  c: Collab;
  agg: Agg;
  /** The ties drawn. */
  ties: Tie[];
  groups: Groups | null;
  bridges: Set<number>;
  selected: number | null;
  /** True while the replay moves, so the layout eases rather than jumps. */
  scrubbing: boolean;
  label: string;
  /** What a screen reader hears for each agent, or null for one not in the network at the moment shown. */
  describe: (i: number) => string | null;
  onHover: (i: number | null, side: Side) => void;
  onPick: (i: number | null, how: "mouse" | "touch" | "key", side: Side) => void;
  onOpen: (i: number) => void;
  /** Ids for the options, unique on the page. */
  idPrefix: string;
  /** What sits over the stage: the card of the agent in focus, or else this hint, which names keep clear of. */
  children?: ReactNode;
  hint: string;
};

type Colors = { kind: string[]; text: string; text2: string; text3: string; ink0: string; ink2: string; line: string; line2: string; amber: string; harness: (h?: string) => string };

/** Curvature of each kind's edge, as a share of its length to the right of its direction: a pair's ties of every kind
 * and both directions lie apart. */
const BEND = [0.08, 0.16, 0.24, 0];
const NODE_MAX = 34;

function readColors(el: HTMLElement): Colors {
  const css = getComputedStyle(el);
  const v = (name: string) => css.getPropertyValue(name).trim();
  const resolve = (x: string) => {
    const m = /^var\((--[\w-]+)\)$/.exec(x.trim());
    return m ? v(m[1]) : x;
  };
  return {
    kind: ["--k-accept", "--k-sendback", "--k-build", "--k-side"].map(v),
    text: v("--text"),
    text2: v("--text-2"),
    text3: v("--text-3"),
    ink0: v("--ink-0"),
    ink2: v("--ink-2"),
    line: v("--line"),
    line2: v("--line-2"),
    amber: v("--amber"),
    harness: (h) => resolve(harness(h).color),
  };
}

const radiusOf = (accepted: number, crowd: number) => Math.min(NODE_MAX, (5 + 3.1 * Math.sqrt(accepted)) * crowd);

/** A convex hull, Andrew's monotone chain. */
function hull(pts: [number, number][]): [number, number][] {
  const p = [...pts].sort((a, b) => a[0] - b[0] || a[1] - b[1]);
  if (p.length < 3) return p;
  const cross = (o: number[], a: number[], b: number[]) => (a[0] - o[0]) * (b[1] - o[1]) - (a[1] - o[1]) * (b[0] - o[0]);
  const lower: [number, number][] = [];
  for (const q of p) {
    while (lower.length >= 2 && cross(lower[lower.length - 2], lower[lower.length - 1], q) <= 0) lower.pop();
    lower.push(q);
  }
  const upper: [number, number][] = [];
  for (let i = p.length - 1; i >= 0; i--) {
    while (upper.length >= 2 && cross(upper[upper.length - 2], upper[upper.length - 1], p[i]) <= 0) upper.pop();
    upper.push(p[i]);
  }
  return [...lower.slice(0, -1), ...upper.slice(0, -1)];
}

/** One deterministic number in [0, 1) per pair of integers. */
const jitter = (i: number, k: number) => {
  let h = (i * 2654435761 + k * 40503) >>> 0;
  h = Math.imul(h ^ (h >>> 15), 2246822507) >>> 0;
  return ((h ^ (h >>> 13)) >>> 0) / 4294967296;
};

/** The map's own keys, which answer while it has focus (Engine.key), listed in the help. */
const ON_MAP = "In the network, with the map focused";
const MAP_KEYS = [
  { keys: ["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"], does: "The nearest agent that way", where: ON_MAP },
  { keys: ["Home"], does: "The agent drawn biggest", where: ON_MAP },
  { keys: ["Enter", " "], does: "Open the agent picked", where: ON_MAP },
  { keys: ["+", "-"], does: "Zoom in or out", where: ON_MAP },
  { keys: ["0"], does: "Fit the whole network", where: ON_MAP },
  { keys: ["Escape"], does: "Pick no one", where: ON_MAP },
];

/**
 * The network on a canvas: agents laid out by a force simulation that runs only while it settles, is on screen and the
 * tab is visible; drawn at once, without motion, for a reader who asked for less. Keyboard: arrows move between agents
 * by where they are, Enter opens one, Escape lets go, + and - zoom, 0 fits.
 */
export default function NetworkCanvas(props: Props) {
  const stage = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const live = useRef(props);
  live.current = props;
  const engine = useRef<Engine | null>(null);
  const carried = useRef<Carry | undefined>(undefined);

  // A refresh brings the swarm's data anew: the engine starts again from where every agent it knew was.
  useEffect(() => {
    const el = canvas.current!;
    const box = stage.current!;
    const ctx = el.getContext("2d");
    if (!ctx) return;
    const e = new Engine(el, box, ctx, live, carried.current);
    engine.current = e;
    return () => {
      carried.current = e.carry();
      e.stop();
      engine.current = null;
    };
  }, [props.c]);

  useEffect(() => {
    engine.current?.update();
  }, [props.agg, props.ties, props.groups, props.bridges, props.selected]);

  const key = (ev: KeyboardEvent<HTMLDivElement>) => engine.current?.key(ev);
  useShortcuts(MAP_KEYS);
  const { selected, idPrefix, describe, c } = props;
  const options = useMemo(
    () =>
      c.nodes.map((_, i) => {
        const text = describe(i);
        return text === null ? null : (
          <div key={i} id={`${idPrefix}-${i}`} role="option" aria-selected={i === selected} className="sr-only">
            {text}
          </div>
        );
      }),
    [c, describe, selected, idPrefix],
  );

  return (
    <div className={s.stageWrap}>
      <div className={s.stageBox}>
        <div
          ref={stage}
          className={s.stage}
          role="listbox"
          tabIndex={0}
          aria-label={props.label}
          aria-activedescendant={selected !== null && describe(selected) !== null ? `${idPrefix}-${selected}` : undefined}
          onKeyDown={key}
        >
          <canvas ref={canvas} className={s.canvas} aria-hidden="true" />
          {options}
        </div>
        <div className={s.zoom}>
          <button type="button" onClick={() => engine.current?.zoomBy(1.35)} aria-label="Zoom in">
            <span aria-hidden="true">+</span>
          </button>
          <button type="button" onClick={() => engine.current?.zoomBy(1 / 1.35)} aria-label="Zoom out">
            <span aria-hidden="true">−</span>
          </button>
          <button type="button" onClick={() => engine.current?.refit()} aria-label="Fit the whole network">
            <span aria-hidden="true">⤢</span>
          </button>
        </div>
      </div>
      {props.children ?? <p className={s.hint}>{props.hint}</p>}
    </div>
  );
}

type View = { k: number; x: number; y: number };
/** What a new engine takes over from the one before it: each agent's place by id, and the view. */
type Carry = { at: Map<string, [number, number, number]>; view: View; userView: boolean; alpha: number; links: string; groups: string };

class Engine {
  lay: ForceLayout;
  colors: Colors;
  w = 0;
  h = 0;
  dpr = 1;
  view: View = { k: 1, x: 0, y: 0 };
  goal: View = { k: 1, x: 0, y: 0 };
  userView = false;
  rd: Float64Array;
  hover: number | null = null;
  raf = 0;
  timer = 0;
  seen = true;
  placed: Uint8Array;
  fonts = { body: "system-ui, sans-serif" };
  drag: { id: number; node: number | null; x0: number; y0: number; moved: boolean; type: string } | null = null;
  touches = new Map<number, { x: number; y: number }>();
  pinch: { d: number; k: number } | null = null;
  linksKey = "";
  groupsKey = "";
  /** The signatures the engine before this one had: a refresh that changes nothing doesn't stir the layout. */
  was: { links: string; groups: string } | null = null;
  cleanup: (() => void)[] = [];
  buckets = new Map<number, number[]>();
  first = true;
  /** Agents in the network at the moment shown, and those of them with no tie shown, which wait in a row. */
  shown: Uint8Array;
  parked: Uint8Array;
  /** The dock: where each waiting agent sits on screen, its circles' radius, and the top of its band. */
  dockX: Float64Array;
  dockY: Float64Array;
  dockR = 5;
  dockTop = 0;
  docked = 0;
  /** The reader asked for less motion: the layout settles off screen and is drawn once. */
  reduced = false;
  /** A phone-sized stage: fewer names, a tighter margin. */
  compact = false;
  /** The page shows the hint over the stage's top left while no agent is in focus. */
  hinted = false;

  constructor(
    readonly el: HTMLCanvasElement,
    readonly box: HTMLDivElement,
    readonly ctx: CanvasRenderingContext2D,
    readonly live: { current: Props },
    carry?: Carry,
  ) {
    const n = live.current.c.nodes.length;
    this.lay = new ForceLayout(n);
    this.rd = new Float64Array(n);
    this.placed = new Uint8Array(n);
    if (carry) {
      live.current.c.nodes.forEach((node, i) => {
        const was = carry.at.get(node.id);
        if (!was) return;
        [this.lay.x[i], this.lay.y[i], this.rd[i]] = was;
        this.placed[i] = 1;
      });
      this.view = { ...carry.view };
      this.goal = { ...carry.view };
      this.userView = carry.userView;
      this.lay.alpha = carry.alpha;
      this.was = { links: carry.links, groups: carry.groups };
      this.first = false;
    }
    this.shown = new Uint8Array(n);
    this.parked = new Uint8Array(n);
    this.dockX = new Float64Array(n);
    this.dockY = new Float64Array(n);
    this.colors = readColors(box);
    const scheme = new MutationObserver(() => {
      this.colors = readColors(box);
      this.kick();
    });
    scheme.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    this.cleanup.push(() => scheme.disconnect());
    const motion = stillQuery();
    this.reduced = motion.matches;
    const onMotion = () => {
      this.reduced = motion.matches;
      this.kick();
    };
    motion.addEventListener("change", onMotion);
    this.cleanup.push(() => motion.removeEventListener("change", onMotion));
    const css = getComputedStyle(document.documentElement);
    this.fonts = { body: css.getPropertyValue("--font-body").trim() || this.fonts.body };

    const ro = new ResizeObserver(() => this.resize());
    ro.observe(box);
    const io = new IntersectionObserver(([en]) => {
      this.seen = en.isIntersecting;
      if (this.seen) this.kick();
    });
    io.observe(box);
    const vis = () => !document.hidden && this.kick();
    document.addEventListener("visibilitychange", vis);
    const wheel = (ev: WheelEvent) => {
      if (!ev.ctrlKey && !ev.metaKey) return;
      ev.preventDefault();
      const r = this.el.getBoundingClientRect();
      this.zoomAt(Math.exp(-ev.deltaY * 0.0022), ev.clientX - r.left, ev.clientY - r.top);
    };
    el.addEventListener("wheel", wheel, { passive: false });
    const down = (ev: PointerEvent) => this.down(ev);
    const move = (ev: PointerEvent) => this.move(ev);
    const up = (ev: PointerEvent) => this.up(ev);
    const leave = () => this.setHover(null);
    // A double click brings the spot it lands on to the middle, nearer: panning and zooming without a drag (WCAG 2.5.7).
    const dbl = (ev: MouseEvent) => {
      const r = this.el.getBoundingClientRect();
      this.centerAt(ev.clientX - r.left, ev.clientY - r.top, 1.6);
    };
    el.addEventListener("dblclick", dbl);
    el.addEventListener("pointerdown", down);
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerup", up);
    el.addEventListener("pointercancel", up);
    el.addEventListener("pointerleave", leave);
    this.cleanup.push(
      () => ro.disconnect(),
      () => io.disconnect(),
      () => document.removeEventListener("visibilitychange", vis),
      () => el.removeEventListener("wheel", wheel),
      () => el.removeEventListener("pointerdown", down),
      () => el.removeEventListener("pointermove", move),
      () => el.removeEventListener("pointerup", up),
      () => el.removeEventListener("pointercancel", up),
      () => el.removeEventListener("pointerleave", leave),
      () => el.removeEventListener("dblclick", dbl),
    );
    this.resize();
    this.update();
  }

  get p() {
    return this.live.current;
  }

  carry(): Carry {
    const at = new Map<string, [number, number, number]>();
    this.p.c.nodes.forEach((node, i) => this.placed[i] && at.set(node.id, [this.lay.x[i], this.lay.y[i], this.rd[i]]));
    return { at, view: this.view, userView: this.userView, alpha: this.lay.alpha, links: this.linksKey, groups: this.groupsKey };
  }

  stop() {
    cancelAnimationFrame(this.raf);
    clearTimeout(this.timer);
    for (const f of this.cleanup) f();
  }

  resize() {
    const r = this.box.getBoundingClientRect();
    this.dpr = Math.min(2, window.devicePixelRatio || 1);
    this.w = Math.max(1, r.width);
    this.h = Math.max(1, r.height);
    this.compact = this.w < 560;
    this.hinted = !matchMedia("(max-width: 640px)").matches;
    this.lay.aspect = Math.max(0.6, Math.min(2.4, this.w / this.h));
    this.el.width = Math.round(this.w * this.dpr);
    this.el.height = Math.round(this.h * this.dpr);
    if (!this.userView) this.fit(true);
    this.draw();
  }

  /** What the props say now goes into the layout: who is in, how big, and the springs between them. */
  update() {
    const { agg, ties, groups } = this.p;
    const reduced = this.reduced;
    const lay = this.lay;
    const n = lay.n;
    let count = 0;
    for (let i = 0; i < n; i++) count += agg.active[i];
    const crowd = count > 400 ? 0.62 : count > 120 ? 0.78 : 1;
    lay.spacing = count > 400 ? 0.7 : count > 120 ? 0.85 : count > 40 ? 1 : count > 12 ? 1.35 : 2;
    const pair = new Map<number, number>();
    for (const t of ties) {
      const [a, b] = t.a < t.b ? [t.a, t.b] : [t.b, t.a];
      pair.set(a * n + b, (pair.get(a * n + b) ?? 0) + t.n);
    }
    const links: Link[] = [...pair].map(([key, w]) => ({ a: Math.floor(key / n), b: key % n, w }));
    for (let i = 0; i < n; i++) lay.r[i] = radiusOf(agg.accepted[i], crowd);
    if (this.first) {
      // The best-tied agents start in the middle, the rest around them.
      const weight = new Float64Array(n);
      for (const l of links) {
        weight[l.a] += l.w;
        weight[l.b] += l.w;
      }
      lay.seed([...Array(n).keys()].sort((a, b) => weight[b] - weight[a] || a - b));
    }
    // Someone who arrives later starts beside those it's tied to, or at the rim; one seen before comes back where it was.
    let rim = 0;
    for (let i = 0; i < n; i++) if (lay.on[i]) rim = Math.max(rim, Math.hypot(lay.x[i], lay.y[i]));
    const near: number[][] = Array.from({ length: n }, () => []);
    for (const l of links) {
      near[l.a].push(l.b);
      near[l.b].push(l.a);
    }
    // An agent with no tie shown waits in the dock rather than drifting at the network's edge.
    for (let i = 0; i < n; i++) {
      const was = this.shown[i];
      this.shown[i] = agg.active[i];
      const docked = agg.active[i] && !near[i].length ? 1 : 0;
      if (this.parked[i] && !docked && was) {
        lay.x[i] = (this.dockX[i] - this.view.x) / this.view.k;
        lay.y[i] = (this.dockY[i] - this.view.y) / this.view.k;
        lay.vx[i] = lay.vy[i] = 0;
      }
      this.parked[i] = docked;
      lay.on[i] = this.shown[i] && !this.parked[i] ? 1 : 0;
      if (!this.shown[i] || was) continue;
      if (!this.placed[i] && !this.first && !this.parked[i]) {
        const friends = near[i].filter((j) => lay.on[j] && this.placed[j]);
        if (friends.length) {
          lay.x[i] = friends.reduce((m, j) => m + lay.x[j], 0) / friends.length + (jitter(i, 1) - 0.5) * 40;
          lay.y[i] = friends.reduce((m, j) => m + lay.y[j], 0) / friends.length + (jitter(i, 2) - 0.5) * 40;
        } else {
          const a = jitter(i, 3) * Math.PI * 2;
          lay.x[i] = Math.cos(a) * (rim + 40);
          lay.y[i] = Math.sin(a) * (rim + 40);
        }
      }
      if (!this.placed[i]) this.rd[i] = reduced || this.first ? lay.r[i] : 0;
      this.placed[i] = 1;
      lay.vx[i] = lay.vy[i] = 0;
    }
    let grouped = 0;
    for (let i = 0; i < n; i++) {
      const g = groups && groups.of[i] >= 0 && groups.members[groups.of[i]].length >= GROUP_MIN ? groups.of[i] : -1;
      if (g !== lay.group[i]) grouped++;
      lay.group[i] = g;
    }
    const sig = `${count}:${links.length}:${links.reduce((m, l) => m + l.w * ((l.a * 31 + l.b) % 97), 0)}`;
    const gsig = grouped ? lay.group.join(",") : this.groupsKey;
    const stir = this.p.scrubbing ? 0.12 : 0.3;
    if (grouped && !this.first && gsig !== this.was?.groups) lay.reheat(stir);
    if (sig !== this.linksKey || grouped) {
      lay.setLinks(links);
      if (sig !== this.linksKey && sig !== this.was?.links) lay.reheat(this.first ? 1 : stir);
      this.linksKey = sig;
    }
    this.groupsKey = gsig;
    this.was = null;
    if (this.first) {
      // Settle most of the way before the first frame, so the page opens on a layout rather than a burst.
      const warm = count > 600 ? 40 : count > 200 ? 90 : 160;
      for (let t = 0; t < warm && lay.hot; t++) lay.tick();
      this.first = false;
      this.fit(true);
    }
    this.kick();
  }

  /** The dock along the stage's foot for agents with no tie shown, biggest first, at a size that doesn't change with the
   * zoom, so the network is fitted above it. Rows past the fourth shrink the circles; what still doesn't fit is counted. */
  dock() {
    const lay = this.lay;
    const list: number[] = [];
    for (let i = 0; i < lay.n; i++) if (this.parked[i]) list.push(i);
    this.docked = list.length;
    if (!list.length) {
      this.dockTop = this.h;
      return;
    }
    list.sort((a, b) => lay.r[b] - lay.r[a] || a - b);
    const width = this.w - 24 - (this.compact ? 150 : 170);
    let r = 6;
    let cell = 2 * r + 6;
    let cols = Math.max(1, Math.floor(width / cell));
    while (Math.ceil(list.length / cols) > 4 && r > 2.5) {
      r -= 0.5;
      cell = 2 * r + 5;
      cols = Math.max(1, Math.floor(width / cell));
    }
    const rows = Math.min(4, Math.ceil(list.length / cols));
    const used = Math.min(cols, list.length);
    this.dockR = r;
    this.dockTop = this.h - 12 - rows * cell - 16;
    const left = 12 + (width - used * cell) / 2 + cell / 2;
    list.forEach((i, k) => {
      const row = Math.floor(k / cols);
      this.dockX[i] = row < rows ? left + (k % cols) * cell : -100;
      this.dockY[i] = this.dockTop + 16 + row * cell + cell / 2;
    });
  }

  /** Runs the loop while there's motion to show; under reduced motion, settles in chunks off the frame clock. */
  kick() {
    if (!this.seen || document.hidden) return;
    if (this.reduced) {
      clearTimeout(this.timer);
      const chunk = () => {
        for (let t = 0; t < 60 && this.lay.hot; t++) this.lay.tick();
        if (!this.userView) this.fit(true);
        this.rd.set(this.lay.r);
        this.draw();
        if (this.lay.hot) this.timer = window.setTimeout(chunk, 0);
      };
      chunk();
      return;
    }
    if (this.raf) return;
    const frame = () => {
      this.raf = 0;
      if (!this.seen || document.hidden) return;
      const lay = this.lay;
      const busy = lay.n > 600 ? 1 : 2;
      for (let t = 0; t < busy && lay.hot; t++) lay.tick();
      let moving = lay.hot;
      for (let i = 0; i < lay.n; i++) {
        const d = lay.r[i] - this.rd[i];
        if (Math.abs(d) > 0.05) {
          this.rd[i] += d * 0.2;
          moving = true;
        } else this.rd[i] = lay.r[i];
      }
      if (!this.userView) this.fit(false);
      const v = this.view;
      const g = this.goal;
      const dk = g.k - v.k;
      if (Math.abs(dk) > 1e-4 || Math.abs(g.x - v.x) > 0.3 || Math.abs(g.y - v.y) > 0.3) {
        v.k += dk * 0.14;
        v.x += (g.x - v.x) * 0.14;
        v.y += (g.y - v.y) * 0.14;
        moving = true;
      } else Object.assign(v, g);
      this.draw();
      if (moving || this.drag) this.raf = requestAnimationFrame(frame);
    };
    this.raf = requestAnimationFrame(frame);
  }

  /** Aims the view at every agent; `now` puts it there at once. */
  fit(now: boolean) {
    const lay = this.lay;
    let x0 = Infinity;
    let y0 = Infinity;
    let x1 = -Infinity;
    let y1 = -Infinity;
    for (let i = 0; i < lay.n; i++) {
      if (!lay.on[i]) continue;
      x0 = Math.min(x0, lay.x[i] - lay.r[i]);
      y0 = Math.min(y0, lay.y[i] - lay.r[i]);
      x1 = Math.max(x1, lay.x[i] + lay.r[i]);
      y1 = Math.max(y1, lay.y[i] + lay.r[i]);
    }
    if (x0 === Infinity) {
      x0 = y0 = -50;
      x1 = y1 = 50;
    }
    this.dock();
    const pad = this.compact ? 34 : 56;
    // The groups' names above the network keep clear of the hint.
    const top = Math.max(0, (this.hintBox()?.[3] ?? 0) - 14);
    const room = Math.min(this.h, this.dockTop + (this.docked ? 18 : 0));
    const k = Math.max(0.06, Math.min(2.2, (this.w - 2 * pad) / Math.max(1, x1 - x0), (room - top - 2 * pad - 14) / Math.max(1, y1 - y0)));
    this.goal = { k, x: this.w / 2 - ((x0 + x1) / 2) * k, y: top + (room - top) / 2 - ((y0 + y1) / 2) * k - 4 };
    if (now || this.reduced) this.view = { ...this.goal };
  }

  /** Where the hint sits over the stage, as its CSS sets it: 14px in, 12px down, 12.5px text in lines of about 17px, at
   * most the stage less 190px wide. */
  hintBox(): [number, number, number, number] | null {
    if (!this.hinted) return null;
    this.ctx.font = `12.5px ${this.fonts.body}`;
    const tw = this.ctx.measureText(this.p.hint).width;
    const room = Math.max(1, this.w - 190);
    return [0, 0, 14 + Math.min(tw, room) + 8, 12 + Math.ceil(tw / room) * 17 + 6];
  }

  /** Back to the whole network, and following it again as it settles. */
  refit() {
    this.userView = false;
    this.fit(false);
    this.kick();
    this.draw();
  }

  zoomBy(f: number) {
    this.zoomAt(f, this.w / 2, this.h / 2);
  }

  /** The spot at (sx, sy) on screen moved to the middle, zoomed by f. */
  centerAt(sx: number, sy: number, f: number) {
    const v = this.view;
    const k = Math.max(0.04, Math.min(6, v.k * f));
    const wx = (sx - v.x) / v.k;
    const wy = (sy - v.y) / v.k;
    this.goal = { k, x: this.w / 2 - wx * k, y: this.h / 2 - wy * k };
    this.userView = true;
    if (this.reduced) this.view = { ...this.goal };
    this.kick();
    this.draw();
  }

  zoomAt(f: number, sx: number, sy: number) {
    const v = this.view;
    const k = Math.max(0.04, Math.min(6, v.k * f));
    const wx = (sx - v.x) / v.k;
    const wy = (sy - v.y) / v.k;
    this.view = { k, x: sx - wx * k, y: sy - wy * k };
    this.goal = { ...this.view };
    this.userView = true;
    this.draw();
  }

  /** Brings a node into view, unless it is already well inside. */
  reveal(i: number) {
    const [x, y] = this.screen(i);
    const m = 60;
    if (x > m && x < this.w - m && y > m && y < this.h - m) return;
    this.goal = { k: this.view.k, x: this.view.x + this.w / 2 - x, y: this.view.y + this.h / 2 - y };
    this.userView = true;
    if (this.reduced) this.view = { ...this.goal };
    this.kick();
    this.draw();
  }

  screen(i: number): [number, number] {
    if (this.parked[i]) return [this.dockX[i], this.dockY[i]];
    const v = this.view;
    return [this.lay.x[i] * v.k + v.x, this.lay.y[i] * v.k + v.y];
  }

  scale() {
    return this.scaleAt(this.view.k);
  }

  /** How much a node's circle grows or shrinks with the zoom: less than the zoom, so a far view keeps them visible. */
  scaleAt(k: number) {
    return Math.max(0.42, Math.min(1.5, Math.pow(k, 0.55)));
  }

  sideOf(i: number | null): Side {
    if (i === null) return "right";
    return this.screen(i)[0] > this.w / 2 ? "left" : "right";
  }

  hit(sx: number, sy: number): number | null {
    const lay = this.lay;
    const sc = this.scale();
    let best: number | null = null;
    let bd = Infinity;
    for (let i = 0; i < lay.n; i++) {
      if (!this.shown[i]) continue;
      const [x, y] = this.screen(i);
      const d = Math.hypot(x - sx, y - sy);
      const reach = this.parked[i] ? this.dockR + 3 : Math.max(this.rd[i] * sc + 5, 11);
      if (d <= reach && d < bd) {
        bd = d;
        best = i;
      }
    }
    return best;
  }

  setHover(i: number | null) {
    if (i === this.hover) return;
    this.hover = i;
    this.el.style.cursor = i === null ? "" : "pointer";
    this.p.onHover(i, this.sideOf(i));
    this.draw();
  }

  pos(ev: PointerEvent) {
    const r = this.el.getBoundingClientRect();
    return { x: ev.clientX - r.left, y: ev.clientY - r.top };
  }

  down(ev: PointerEvent) {
    if (ev.button !== 0) return;
    const p = this.pos(ev);
    if (ev.pointerType === "touch") {
      this.touches.set(ev.pointerId, p);
      if (this.touches.size === 2) {
        const [a, b] = [...this.touches.values()];
        this.pinch = { d: Math.hypot(a.x - b.x, a.y - b.y), k: this.view.k };
        this.drag = null;
        return;
      }
    }
    this.el.setPointerCapture(ev.pointerId);
    const node = this.hit(p.x, p.y);
    this.drag = { id: ev.pointerId, node, x0: p.x, y0: p.y, moved: false, type: ev.pointerType };
  }

  move(ev: PointerEvent) {
    const p = this.pos(ev);
    if (ev.pointerType === "touch" && this.touches.has(ev.pointerId)) {
      this.touches.set(ev.pointerId, p);
      if (this.pinch && this.touches.size === 2) {
        const [a, b] = [...this.touches.values()];
        const d = Math.hypot(a.x - b.x, a.y - b.y);
        const f = (this.pinch.k * (d / Math.max(1, this.pinch.d))) / this.view.k;
        this.zoomAt(f, (a.x + b.x) / 2, (a.y + b.y) / 2);
        return;
      }
    }
    const g = this.drag;
    if (!g || g.id !== ev.pointerId) {
      if (ev.pointerType === "mouse") this.setHover(this.hit(p.x, p.y));
      return;
    }
    const dx = p.x - g.x0;
    const dy = p.y - g.y0;
    if (!g.moved && Math.hypot(dx, dy) < 5) return;
    g.moved = true;
    if (g.node !== null && g.type !== "touch") {
      const v = this.view;
      const lay = this.lay;
      lay.pinned[g.node] = 1;
      lay.x[g.node] = (p.x - v.x) / v.k;
      lay.y[g.node] = (p.y - v.y) / v.k;
      lay.alphaTarget = 0.12;
      lay.reheat(0.12);
      this.userView = true;
      this.kick();
    } else {
      this.view = { ...this.view, x: this.view.x + (p.x - g.x0), y: this.view.y + (p.y - g.y0) };
      this.goal = { ...this.view };
      g.x0 = p.x;
      g.y0 = p.y;
      this.userView = true;
      this.draw();
    }
  }

  up(ev: PointerEvent) {
    this.touches.delete(ev.pointerId);
    if (this.pinch) {
      if (this.touches.size < 2) this.pinch = null;
      this.drag = null;
      return;
    }
    const g = this.drag;
    if (!g || g.id !== ev.pointerId) return;
    this.drag = null;
    if (this.el.hasPointerCapture(ev.pointerId)) this.el.releasePointerCapture(ev.pointerId);
    if (g.node !== null) this.lay.pinned[g.node] = 0;
    this.lay.alphaTarget = 0;
    if (ev.type === "pointercancel" || g.moved) return;
    const how = g.type === "touch" ? "touch" : "mouse";
    this.p.onPick(g.node, how, this.sideOf(g.node));
  }

  key(ev: KeyboardEvent<HTMLDivElement>) {
    const { agg, selected } = this.p;
    const lay = this.lay;
    const dirs: Record<string, [number, number]> = { ArrowRight: [1, 0], ArrowLeft: [-1, 0], ArrowDown: [0, 1], ArrowUp: [0, -1] };
    const biggest = () => {
      let best: number | null = null;
      for (let i = 0; i < lay.n; i++) if (agg.active[i] && (best === null || lay.r[i] > lay.r[best])) best = i;
      return best;
    };
    let to: number | null | undefined;
    if (Object.hasOwn(dirs, ev.key)) {
      const [ux, uy] = dirs[ev.key];
      if (selected === null || !agg.active[selected]) to = biggest();
      else {
        const [sx, sy] = this.screen(selected);
        let bestScore = Infinity;
        to = selected;
        for (let i = 0; i < lay.n; i++) {
          if (!agg.active[i] || i === selected) continue;
          const [x, y] = this.screen(i);
          const along = (x - sx) * ux + (y - sy) * uy;
          if (along <= 0.5) continue;
          const across = Math.abs((x - sx) * uy - (y - sy) * ux);
          if (across > along * 2.2) continue;
          const score = along + across * 2.4;
          if (score < bestScore) {
            bestScore = score;
            to = i;
          }
        }
      }
    } else if (ev.key === "Home") to = biggest();
    else if (ev.key === "Enter" || ev.key === " ") {
      if (selected !== null) {
        ev.preventDefault();
        this.p.onOpen(selected);
      }
      return;
    } else if (ev.key === "Escape") to = null;
    else if (ev.key === "+" || ev.key === "=") return void this.zoomBy(1.35);
    else if (ev.key === "-" || ev.key === "_") return void this.zoomBy(1 / 1.35);
    else if (ev.key === "0") return void this.refit();
    if (to === undefined) return;
    ev.preventDefault();
    if (to !== null) this.reveal(to);
    this.p.onPick(to, "key", this.sideOf(to));
  }

  draw() {
    const { ctx, lay, colors: C } = this;
    const { agg, ties, groups, bridges, selected, c } = this.p;
    const compact = this.compact;
    const n = lay.n;
    const W = this.w;
    const H = this.h;
    ctx.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    ctx.clearRect(0, 0, W, H);
    const v = this.view;
    const sc = this.scale();
    this.dock();
    const SX = (i: number) => (this.parked[i] ? this.dockX[i] : lay.x[i] * v.k + v.x);
    const SY = (i: number) => (this.parked[i] ? this.dockY[i] : lay.y[i] * v.k + v.y);
    const R = (i: number) => (this.parked[i] ? this.dockR : Math.max(2.5, this.rd[i] * sc));
    const focus = this.hover ?? selected;
    const near = new Set<number>();
    if (focus !== null) {
      near.add(focus);
      for (const t of ties) {
        if (t.a === focus) near.add(t.b);
        else if (t.b === focus) near.add(t.a);
      }
    }

    // Groups: a soft blob under each, named for its biggest member above it.
    const groupLabels: { text: string; x: number; y: number }[] = [];
    if (groups) {
      const drawn = groups.members.map((m) => m.filter((i) => lay.on[i])).filter((m) => m.length >= GROUP_MIN);
      if (drawn.length >= 2) {
        ctx.lineJoin = "round";
        ctx.lineCap = "round";
        const shapes = drawn.map((m) => {
          const avg = m.reduce((a, i) => a + R(i), 0) / m.length;
          return { m, pad: 16 + avg, pts: hull(m.map((i) => [SX(i), SY(i)] as [number, number])) };
        });
        for (const pass of [0, 1])
          for (const { pts, pad } of shapes) {
            ctx.beginPath();
            pts.forEach(([x, y], k) => (k ? ctx.lineTo(x, y) : ctx.moveTo(x, y)));
            ctx.closePath();
            ctx.lineWidth = pad * 2 + (pass ? 0 : 2);
            ctx.strokeStyle = ctx.fillStyle = pass ? C.ink2 : C.line;
            ctx.globalAlpha = focus === null ? 0.9 : 0.5;
            ctx.stroke();
            ctx.fill();
          }
        for (const { m, pad, pts } of shapes) {
          const top = pts.reduce((a, p) => (p[1] < a[1] ? p : a), pts[0]);
          const cx = pts.reduce((a, p) => a + p[0], 0) / pts.length;
          groupLabels.push({ text: `GROUP OF ${m.length} · ${clip(c.nodes[m[0]].id, 18)}`, x: cx, y: top[1] - pad - 4 });
        }
      }
    }

    // Edges, batched by kind, width and brightness: brighter for a tie renewed lately, wider for a stronger one.
    let nmax = 1;
    for (const t of ties) nmax = Math.max(nmax, t.n);
    const span = Math.max(3600, agg.upto - (c.t[0] ?? 0));
    const tau = Math.max(1800, span / 4);
    const curved = ties.length <= 2500;
    const arrows = ties.length <= 600 && v.k > 0.25;
    const edgeScale = Math.max(0.55, Math.min(1.25, Math.pow(v.k, 0.4)));
    for (const b of this.buckets.values()) b.length = 0;
    const heads: [number, number, number, number, number, number, number][] = [];
    const strokeOf = (t: Tie) => {
      const f = Math.sqrt(t.n / nmax);
      const recent = 0.3 + 0.6 * Math.exp(-(agg.upto - t.last) / tau);
      const on = focus === null ? 1 : t.a === focus || t.b === focus ? 2 : 0;
      const alpha = on === 2 ? 0.95 : on === 1 ? recent : recent * 0.1;
      return { f, alpha, on };
    };
    const order = focus === null ? ties : [...ties.filter((t) => t.a !== focus && t.b !== focus), ...ties.filter((t) => t.a === focus || t.b === focus)];
    for (const t of order) {
      if (!lay.on[t.a] || !lay.on[t.b]) continue;
      const { f, alpha } = strokeOf(t);
      const wb = Math.round(f * 4);
      const ab = Math.round(alpha * 6);
      const key = (t.kind * 5 + wb) * 7 + ab + (focus !== null && (t.a === focus || t.b === focus) ? 1000 : 0);
      let list = this.buckets.get(key);
      if (!list) this.buckets.set(key, (list = []));
      const x1 = SX(t.a);
      const y1 = SY(t.a);
      let x2 = SX(t.b);
      let y2 = SY(t.b);
      const dx = x2 - x1;
      const dy = y2 - y1;
      const len = Math.hypot(dx, dy) || 1;
      const bend = curved ? BEND[t.kind] : 0;
      const cx = (x1 + x2) / 2 + dy * bend;
      const cy = (y1 + y2) / 2 - dx * bend;
      if (t.kind !== SIDE) {
        // Stop at the target's rim so the arrowhead shows.
        const tx = x2 - cx;
        const ty = y2 - cy;
        const tl = Math.hypot(tx, ty) || 1;
        const back = R(t.b) + 2.5;
        if (len > back * 2) {
          x2 -= (tx / tl) * back;
          y2 -= (ty / tl) * back;
        }
        if (arrows && len > 34) heads.push([x2, y2, tx / tl, ty / tl, t.kind, alpha, (0.7 + 2.6 * f) * edgeScale]);
      }
      list.push(x1, y1, cx, cy, x2, y2);
    }
    ctx.lineCap = "round";
    const keys = [...this.buckets.keys()].sort((a, b) => a - b);
    for (const key of keys) {
      const list = this.buckets.get(key)!;
      if (!list.length) continue;
      const hi = key >= 1000;
      const k0 = key % 1000;
      const kind = Math.floor(k0 / 35);
      const wb = Math.floor((k0 % 35) / 7);
      const ab = k0 % 7;
      ctx.strokeStyle = C.kind[kind];
      ctx.globalAlpha = ab / 6;
      ctx.lineWidth = (0.7 + 2.6 * (wb / 4)) * edgeScale * (hi ? 1.15 : 1);
      if (kind === SIDE) ctx.setLineDash([2, 4]);
      ctx.beginPath();
      for (let k = 0; k < list.length; k += 6) {
        ctx.moveTo(list[k], list[k + 1]);
        if (curved && kind !== SIDE) ctx.quadraticCurveTo(list[k + 2], list[k + 3], list[k + 4], list[k + 5]);
        else ctx.lineTo(list[k + 4], list[k + 5]);
      }
      ctx.stroke();
      if (kind === SIDE) ctx.setLineDash([]);
    }
    for (const [x, y, ux, uy, kind, alpha, wd] of heads) {
      const size = 4 + wd * 1.3;
      ctx.globalAlpha = alpha;
      ctx.fillStyle = C.kind[kind];
      ctx.beginPath();
      ctx.moveTo(x, y);
      ctx.lineTo(x - ux * size - uy * size * 0.55, y - uy * size + ux * size * 0.55);
      ctx.lineTo(x - ux * size + uy * size * 0.55, y - uy * size - ux * size * 0.55);
      ctx.closePath();
      ctx.fill();
    }
    ctx.globalAlpha = 1;

    // Nodes: discs in their harness's colour, the founder ringed in amber, a bridge in a dashed ring, one who left
    // hollow.
    const byColor = new Map<string, number[]>();
    for (let i = 0; i < n; i++) {
      if (!this.shown[i]) continue;
      const col = C.harness(c.nodes[i].h);
      let l = byColor.get(col);
      if (!l) byColor.set(col, (l = []));
      l.push(i);
    }
    const dim = (i: number) => focus !== null && !near.has(i);
    for (const pass of [0, 1])
      for (const [col, list] of byColor) {
        ctx.fillStyle = col;
        ctx.beginPath();
        let any = false;
        for (const i of list) {
          if ((pass === 0) !== dim(i)) continue;
          if (c.nodes[i].gone) continue;
          any = true;
          ctx.moveTo(SX(i) + R(i), SY(i));
          ctx.arc(SX(i), SY(i), R(i), 0, Math.PI * 2);
        }
        if (!any) continue;
        ctx.globalAlpha = pass === 0 ? 0.22 : 1;
        ctx.fill();
      }
    ctx.globalAlpha = 1;
    for (let i = 0; i < n; i++) {
      if (!this.shown[i]) continue;
      const x = SX(i);
      const y = SY(i);
      const r = R(i);
      ctx.globalAlpha = dim(i) ? 0.3 : 1;
      if (c.nodes[i].gone) {
        ctx.setLineDash([3, 3]);
        ctx.strokeStyle = C.harness(c.nodes[i].h);
        ctx.lineWidth = 1.5;
        ctx.beginPath();
        ctx.arc(x, y, r, 0, Math.PI * 2);
        ctx.stroke();
        ctx.setLineDash([]);
      }
      if (c.nodes[i].founder) {
        ctx.strokeStyle = C.amber;
        ctx.lineWidth = 2;
        ctx.beginPath();
        ctx.arc(x, y, r + 3.5, 0, Math.PI * 2);
        ctx.stroke();
      }
      if (bridges.has(i)) {
        ctx.strokeStyle = C.text;
        ctx.lineWidth = 1.4;
        ctx.setLineDash([2.5, 3]);
        ctx.beginPath();
        ctx.arc(x, y, r + (c.nodes[i].founder ? 7.5 : 4.5), 0, Math.PI * 2);
        ctx.stroke();
        ctx.setLineDash([]);
      }
      if (i === focus || i === selected) {
        ctx.strokeStyle = i === selected ? C.amber : C.text;
        ctx.lineWidth = 2.5;
        ctx.beginPath();
        ctx.arc(x, y, r + 2, 0, Math.PI * 2);
        ctx.stroke();
      }
      if (r >= 13 && !c.nodes[i].gone) {
        ctx.fillStyle = C.ink0;
        ctx.font = `700 ${Math.round(Math.min(15, r * 0.72))}px ${this.fonts.body}`;
        ctx.textAlign = "center";
        ctx.textBaseline = "middle";
        ctx.fillText(initials(c.nodes[i].id), x, y + 0.5);
      }
    }
    ctx.globalAlpha = 1;

    // Names: everyone's in a small network, else the biggest and whoever is in focus with its ties, none overlapping.
    let active = 0;
    for (let i = 0; i < n; i++) active += this.shown[i];
    const want: number[] = [];
    if (focus !== null) want.push(focus, ...[...near].filter((i) => i !== focus).sort((a, b) => lay.r[b] - lay.r[a]).slice(0, 14));
    const rest: number[] = [];
    for (let i = 0; i < n; i++) if (lay.on[i] && !near.has(i)) rest.push(i);
    rest.sort((a, b) => lay.r[b] - lay.r[a] || a - b);
    const many = compact ? 7 : 16;
    want.push(...(active <= (compact ? 14 : 28) ? rest : rest.slice(0, focus === null ? many : 4)));
    // The groups' and the waiting row's names go first, the eight biggest that don't overlap; agents' names fit around.
    if (this.docked) {
      const over = this.docked - [...this.dockX].filter((x, i) => this.parked[i] && x >= 0).length;
      groupLabels.unshift({ text: `NO TIE SHOWN · ${this.docked}${over > 0 ? ` (${over} not drawn)` : ""}`, x: (W - (compact ? 150 : 170) + 24) / 2, y: this.dockTop + 12 });
    }
    const taken: [number, number, number, number][] = [];
    const overlaps = (box: number[]) => taken.some((b) => b[0] < box[2] && b[2] > box[0] && b[1] < box[3] && b[3] > box[1]);
    const hint = focus === null || !agg.active[focus] ? this.hintBox() : null;
    if (hint) taken.push(hint);
    ctx.font = `700 10.5px ${this.fonts.body}`;
    const titles: { text: string; x: number; y: number }[] = [];
    for (const g of groupLabels) {
      if (titles.length >= 9) break;
      const tw = ctx.measureText(g.text).width;
      const x = Math.max(tw / 2 + 6, Math.min(W - tw / 2 - 6, g.x));
      const box: [number, number, number, number] = [x - tw / 2 - 4, g.y - 14, x + tw / 2 + 4, g.y + 1];
      if (g.y < 14 || g.y > H || overlaps(box)) continue;
      taken.push(box);
      titles.push({ text: g.text, x, y: g.y });
    }
    ctx.font = `600 12px ${this.fonts.body}`;
    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    ctx.lineJoin = "round";
    for (const i of want) {
      const text = clip(c.nodes[i].id, compact ? 16 : 24);
      const tw = ctx.measureText(text).width;
      const x = Math.max(tw / 2 + 4, Math.min(W - tw / 2 - 4, SX(i)));
      const y = SY(i) + R(i) + (c.nodes[i].founder || bridges.has(i) ? 9 : 5);
      if (y < 0 || y > H - 4) continue;
      const box: [number, number, number, number] = [x - tw / 2 - 3, y - 1, x + tw / 2 + 3, y + 15];
      if (i !== focus && overlaps(box)) continue;
      taken.push(box);
      ctx.globalAlpha = dim(i) ? 0.35 : 1;
      ctx.lineWidth = 3.5;
      ctx.strokeStyle = C.ink0;
      ctx.strokeText(text, x, y);
      ctx.fillStyle = i === focus ? C.text : C.text2;
      ctx.fillText(text, x, y);
    }
    ctx.font = `700 10.5px ${this.fonts.body}`;
    ctx.textBaseline = "bottom";
    ctx.globalAlpha = focus === null ? 1 : 0.5;
    for (const g of titles) {
      ctx.lineWidth = 4;
      ctx.strokeStyle = C.ink0;
      ctx.strokeText(g.text, g.x, g.y);
      ctx.fillStyle = C.text3;
      ctx.fillText(g.text, g.x, g.y);
    }
    ctx.globalAlpha = 1;
  }
}

