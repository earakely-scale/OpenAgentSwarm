"use client";

import { Fragment, memo, useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties } from "react";
import { clip, harness, plural } from "@/lib/format";
import { layout, MAX_MEMBERS, MAX_NAMED, MAX_OPEN, nowSnap, rankMembers, ringInitials, ringOrder, TALL, TONE, WIDE, type Ev, type Geo, type OrbitMember, type OrbitState, type OrbitTask, type Snap } from "@/lib/orbit";
import type { Replay } from "@/lib/orbitReplay";
import type { Counts } from "@/lib/live";
import type { Timeline } from "@/lib/types";

export type { OrbitMember, OrbitTask };

/**
 * The swarm as of a moment another component chose, as the History page's scrubber does, with the events just played;
 * with `jump`, the dots leap there rather than ease, as while the reader drags.
 */
export type OrbitMoment = { snap: Snap; played?: Ev[]; jump?: boolean };

const unchanging = () => () => {};

type Flash = { key: number; task: string; from: string; color: string };
type NameSpot = { x: number; y: number; anchor: "start" | "middle" | "end"; chars: number };

/** The replay's engine, loaded when a reader first asks for a replay: most visits never do. */
type Engine = typeof import("@/lib/orbitReplay");
const loadEngine = () => import("@/lib/orbitReplay");

const REPLAY_SECONDS = 60;
/** How often a playing replay redraws its dots; the animation loop moves them every frame in between. */
const PAINT_MS = 100;

const VERB: Record<string, string> = {
  created: "created",
  claimed: "claimed",
  submitted: "submitted",
  accepted: "accepted",
  sent_back: "sent back",
  reopened: "reopened",
  released: "let go of",
};

/** How many events are at or before virtual time v, counted from a nearby answer. */
function cursorAt(events: Ev[], v: number, from = 0): number {
  let c = Math.max(0, Math.min(from, events.length));
  while (c > 0 && events[c - 1].v > v) c--;
  while (c < events.length && events[c].v <= v) c++;
  return c;
}

const hhmm = (ms: number) => new Date(ms).toISOString().slice(11, 16);
const round = (v: number) => Math.round(v * 100) / 100;

/**
 * Where each agent's name goes: above or below it, or beside it on the ring's sides once more than six share the ring,
 * in two rows where neighbours crowd, cut to the room it has.
 */
function nameSpots(list: { id: string; x: number; y: number; r: number }[], g: Geo, fs: number): Map<string, NameSpot> {
  const out = new Map<string, NameSpot>();
  const cw = fs * 0.52;
  const fit = (w: number) => Math.max(4, Math.min(18, Math.floor(w / cw)));
  const rows = { top: [] as typeof list, bottom: [] as typeof list };
  for (const p of list) {
    const ux = (p.x - g.cx) / (g.arx * g.arx);
    const uy = (p.y - g.cy) / (g.ary * g.ary);
    const ox = ux / (Math.hypot(ux, uy) || 1);
    if (list.length > 6 && Math.abs(ox) >= 0.6) {
      const x = p.x + Math.sign(ox) * (p.r + 11);
      out.set(p.id, { x: round(x), y: round(p.y + fs * 0.35), anchor: ox > 0 ? "start" : "end", chars: fit(ox > 0 ? g.w - x - 4 : x - 4) });
    } else rows[p.y >= g.cy ? "bottom" : "top"].push(p);
  }
  const placed: { x: number; y: number }[] = [];
  for (const side of ["top", "bottom"] as const) {
    const row = rows[side].sort((a, b) => a.x - b.x);
    const down = side === "bottom" ? 1 : -1;
    const inner = row.map((p) => (down > 0 ? p.y + p.r + 34 : p.y - p.r - 18));
    const stagger = row.some((p, i) => i > 0 && p.x - row[i - 1].x < 13 * cw);
    row.forEach((p, i) => {
      const near = [inner[i], inner[i - 1] ?? inner[i], inner[i + 1] ?? inner[i]];
      const y = stagger && i % 2 === 1 ? (down > 0 ? Math.max(...near) : Math.min(...near)) + down * (fs + 6) : inner[i];
      placed.push({ x: p.x, y });
      out.set(p.id, { x: p.x, y: round(y), anchor: "middle", chars: 0 });
    });
  }
  // Each name above or below takes the width left between the agents and the other names level with it.
  for (const p of list) {
    const spot = out.get(p.id)!;
    if (spot.anchor !== "middle") continue;
    const top = spot.y - fs * 0.8;
    const bottom = spot.y + fs * 0.25;
    let half = Math.min(p.x, g.w - p.x) - 8;
    for (const a of list)
      if (a !== p && a.y - a.r - 7 < bottom && a.y + a.r + 7 > top) half = Math.min(half, Math.abs(a.x - p.x) - a.r - 11);
    for (const q of placed)
      if (q.x !== p.x && Math.abs(q.y - spot.y) < fs * 1.05) half = Math.min(half, Math.abs(q.x - p.x) / 2 - 6);
    spot.chars = fit(2 * half);
  }
  return out;
}

type DotProps = {
  id: string;
  s: OrbitState;
  r: number;
  x: number;
  y: number;
  mine: boolean;
  href: string;
  track: (id: string, el: SVGGElement | null) => void;
  hover: (id: string | null) => void;
};

/** One piece of work. It renders again only when its state changes: the animation loop moves it through its transform. */
const Dot = memo(
  function Dot({ id, s, r, x, y, mine, href, track, hover }: DotProps) {
    return (
      <g
        ref={(el) => track(id, el)}
        transform={`translate(${x.toFixed(1)} ${y.toFixed(1)})`}
        className={`orbit-dot s-${s}${mine ? " mine" : ""}`}
        onMouseEnter={() => hover(id)}
        onMouseLeave={() => hover(null)}
      >
        <a href={href} tabIndex={-1} aria-hidden="true">
          <circle r={r + 6} fill="transparent" />
          <circle r={r} fill={TONE[s]} filter={s === "submitted" || s === "claimed" ? "url(#orbit-glow)" : undefined} />
        </a>
      </g>
    );
  },
  (a, b) => a.id === b.id && a.s === b.s && a.r === b.r && a.mine === b.mine && a.href === b.href && a.track === b.track && a.hover === b.hover,
);

/**
 * The swarm as a small solar system: its agents around the core, the work they hold circling them, submissions waiting
 * at the gate, and accepted work gathered in the core. Replay plays the whole history from the index's timeline.
 */
export function SwarmOrbit({
  name,
  base,
  timelineUrl,
  members,
  tasks,
  counts: all,
  compact,
  moment,
}: {
  name: string;
  base: string;
  timelineUrl: string;
  members: OrbitMember[];
  tasks: OrbitTask[];
  /** The counts of all the swarm's tasks, when `tasks` is the part of a big swarm a live page holds. */
  counts?: Counts;
  /** A smaller orbit with the swarm's name as a link, as the home page shows its busiest swarm. */
  compact?: boolean;
  /**
   * Draw this moment, without the orbit's own replay and controls. Its work's dots are drawn in the browser alone,
   * where the moment is chosen (the History page's comes from its address): the server's would be the wrong moment's
   * as often as not, and at a big swarm's size they'd be most of the page.
   */
  moment?: OrbitMoment;
}) {
  const inBrowser = useSyncExternalStore(unchanging, () => true, () => false);
  const [placed, setPlaced] = useState<Map<string, number>>();
  const live = useMemo(() => nowSnap(tasks, members, placed), [tasks, members, placed]);
  const titles = useMemo(() => new Map(tasks.map((t) => [t.id, t.title])), [tasks]);
  const [mode, setMode] = useState<"live" | "loading" | "replay" | "error">("live");
  const [events, setEvents] = useState<Ev[]>([]);
  const [cursor, setCursor] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [speed, setSpeed] = useState(1);
  const [flashes, setFlashes] = useState<Flash[]>([]);
  const [hover, setHover] = useState<{ id: string; x: number; y: number } | null>(null);
  const [focus, setFocus] = useState<string | null>(null);
  const [replayTitles, setReplayTitles] = useState<Map<string, string>>(new Map());

  // The replay is played on in place as its cursor moves; React draws it at most every PAINT_MS while it plays.
  const engine = useRef<Engine>(undefined);
  const replayRef = useRef<Replay>(undefined);
  // The last frame is the swarm as it is now: some changes (a lapsed lease, a rebase, a member leaving) write no post.
  const snap = moment ? moment.snap : mode === "replay" && cursor < events.length && replayRef.current ? replayRef.current.snap : live;

  // The ring's agents keep their slots across refreshes; only those that drop out of the busiest give theirs up.
  const ringRef = useRef<string[] | undefined>(undefined);
  const order = useMemo(() => ringOrder(rankMembers(members, tasks), ringRef.current), [members, tasks]);
  useEffect(() => {
    ringRef.current = order.slice(0, MAX_MEMBERS).map((m) => m.id);
  }, [order]);
  const marks = useMemo(() => ringInitials(order.slice(0, MAX_MEMBERS).map((m) => m.id)), [order]);

  const svgRef = useRef<SVGSVGElement>(null);
  const dots = useRef(new Map<string, SVGGElement>());
  const at = useRef(new Map<string, { x: number; y: number }>());
  const vt = useRef(0);
  const cursorRef = useRef(0);
  const visible = useRef(true);
  const reduce = useRef(false);
  const kick = useRef<(jump?: boolean) => void>(() => {});
  const [offscreen, setOffscreen] = useState(false);
  const primaryRef = useRef<HTMLButtonElement>(null);
  const flashKey = useRef(0);
  const pending = useRef<Flash[]>([]);
  const scrubRef = useRef<HTMLInputElement>(null);
  const clockRef = useRef<HTMLSpanElement>(null);

  const total = events.length ? events[events.length - 1].v : 0;
  const allTitles = mode === "replay" ? replayTitles : titles;

  // Layout depends on the snapshot; the animation loop reads it through a ref so it never restarts on a state change.
  const snapRef = useRef(snap);
  snapRef.current = snap;
  const liveRef = useRef(live);
  liveRef.current = live;

  // Live: work that changed since the last refresh draws its arc, an accept from its reviewer, a new claim or a sent-back
  // one from its agent, a submission from its worker.
  const prevStatus = useRef<Map<string, string> | null>(null);
  useEffect(() => {
    const prev = prevStatus.current;
    prevStatus.current = new Map(tasks.map((t) => [t.id, t.status]));
    if (!prev || mode !== "live" || moment) return;
    const fresh: Flash[] = [];
    for (const t of tasks) {
      const was = prev.get(t.id);
      if (was === t.status) continue;
      if (t.status === "accepted" && t.reviewer) fresh.push({ key: ++flashKey.current, task: t.id, from: t.reviewer, color: "var(--amber)" });
      else if (t.status === "claimed" && was === "submitted" && t.claimant) fresh.push({ key: ++flashKey.current, task: t.id, from: t.claimant, color: "var(--bad)" });
      else if (t.status === "claimed" && t.claimant) fresh.push({ key: ++flashKey.current, task: t.id, from: t.claimant, color: "var(--h-codex)" });
      else if (t.status === "submitted" && t.worker) fresh.push({ key: ++flashKey.current, task: t.id, from: t.worker, color: "var(--h-hermes)" });
    }
    if (fresh.length) setFlashes((f) => [...f, ...fresh].slice(-8));
  }, [tasks, mode]);
  const played = moment?.played;
  useEffect(() => {
    const fresh: Flash[] = [];
    for (const e of played ?? [])
      if ((e.kind === "accepted" || e.kind === "sent_back") && e.task && e.actor)
        fresh.push({ key: ++flashKey.current, task: e.task, from: e.actor, color: e.kind === "accepted" ? "var(--amber)" : "var(--bad)" });
    if (fresh.length) setFlashes((f) => [...f, ...fresh].slice(-8));
  }, [played]);
  const orderRef = useRef(order);
  orderRef.current = order;
  // A phone held upright gets the tall rings; the server renders the wide ones, and the first measure may switch.
  const [narrow, setNarrow] = useState(false);
  const big = compact || narrow ? 1.4 : 1;
  const bigRef = useRef(big);
  bigRef.current = big;
  const geo: Geo = narrow ? TALL : WIDE;
  const geoRef = useRef(geo);
  geoRef.current = geo;
  const stageRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = stageRef.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setNarrow(e.contentRect.width < 560));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useEffect(() => {
    const mq = window.matchMedia("(prefers-reduced-motion: reduce)");
    const onMotion = () => {
      reduce.current = mq.matches;
      kick.current();
    };
    onMotion();
    mq.addEventListener("change", onMotion);
    const el = svgRef.current;
    const io = el
      ? new IntersectionObserver(([e]) => {
          visible.current = e.isIntersecting;
          setOffscreen(!e.isIntersecting);
          if (e.isIntersecting) kick.current(true);
        })
      : undefined;
    if (el) io!.observe(el);
    return () => {
      mq.removeEventListener("change", onMotion);
      io?.disconnect();
    };
  }, []);

  // The one animation loop: moves every dot toward where the current snapshot puts it. It runs only while the orbit is
  // on screen in a visible tab, drifts at 30 frames a second when nothing is moving, and under reduced motion stops once
  // the dots have reached their places.
  useEffect(() => {
    let raf = 0;
    let last = 0;
    let moving = true;
    let jump = false;
    const written = new WeakMap<SVGGElement, string>();
    const frame = (now: number) => {
      raf = 0;
      if (!visible.current || document.visibilityState !== "visible") return;
      if (!moving && !reduce.current && now - last < 33) {
        raf = requestAnimationFrame(frame);
        return;
      }
      const dt = last ? Math.min(64, now - last) : 16;
      last = now;
      const phase = reduce.current ? 0 : now / 1000;
      const { pos } = layout(orderRef.current, snapRef.current, phase, bigRef.current, geoRef.current);
      const k = reduce.current || jump ? 1 : 1 - Math.pow(0.0015, dt / 1000);
      jump = false;
      let far = 0;
      for (const [id, g] of dots.current) {
        const target = pos.get(id);
        if (!target) continue;
        const cur = at.current.get(id) ?? target;
        const nx = cur.x + (target.x - cur.x) * k;
        const ny = cur.y + (target.y - cur.y) * k;
        far = Math.max(far, Math.abs(target.x - nx), Math.abs(target.y - ny));
        at.current.set(id, { x: nx, y: ny });
        const t = `translate(${nx.toFixed(1)} ${ny.toFixed(1)})`;
        if (written.get(g) !== t) {
          written.set(g, t);
          g.setAttribute("transform", t);
        }
      }
      moving = far > 1.5;
      if (reduce.current && !moving) return;
      raf = requestAnimationFrame(frame);
    };
    // After a pause, or when the rings change shape, the dots take their places at once rather than fly there.
    const start = (leap = false) => {
      moving = true;
      if (leap) jump = true;
      if (!raf && visible.current && document.visibilityState === "visible") {
        last = 0;
        raf = requestAnimationFrame(frame);
      }
    };
    kick.current = start;
    start();
    const onVisible = () => start(true);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      cancelAnimationFrame(raf);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, []);

  // A new snapshot (a refresh, a replay step) sets the dots moving; new rings put them in place.
  useEffect(() => kick.current(moment?.jump), [snap, cursor, moment]);
  useEffect(() => kick.current(true), [geo, big]);

  // The replay's clock: advances virtual time, plays each event it passes, and lets React redraw a few times a second.
  useEffect(() => {
    if (mode !== "replay" || !playing || !events.length) return;
    let raf = 0;
    let last = performance.now();
    let painted = 0;
    let dirty = false;
    const rate = (total / (REPLAY_SECONDS * 1000)) * speed;
    const paint = () => {
      dirty = false;
      setCursor(cursorRef.current);
      const fresh = pending.current.splice(0);
      if (fresh.length) setFlashes((f) => [...f, ...fresh].slice(-8));
    };
    const tick = (now: number) => {
      raf = requestAnimationFrame(tick);
      const dt = Math.min(64, now - last);
      last = now;
      vt.current = Math.min(total, vt.current + dt * rate);
      const from = cursorRef.current;
      const c = cursorAt(events, vt.current, from);
      if (scrubRef.current) scrubRef.current.value = String(Math.round(vt.current));
      if (clockRef.current) clockRef.current.textContent = clockAt(events, vt.current, c - 1);
      if (c !== from) {
        for (let i = from; i < c; i++) {
          const e = events[i];
          if ((e.kind === "accepted" || e.kind === "sent_back") && e.task && e.actor)
            pending.current.push({ key: ++flashKey.current, task: e.task, from: e.actor, color: e.kind === "accepted" ? "var(--amber)" : "var(--bad)" });
        }
        pending.current = pending.current.slice(-8);
        cursorRef.current = c;
        replayRef.current = engine.current!.replayTo(replayRef.current!, events, c);
        snapRef.current = c < events.length ? replayRef.current.snap : liveRef.current;
        kick.current();
        dirty = true;
      }
      const done = vt.current >= total;
      if (dirty && (done || now - painted >= PAINT_MS)) {
        painted = now;
        paint();
      }
      if (done) setPlaying(false);
    };
    raf = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(raf);
      if (dirty) paint();
    };
  }, [mode, playing, events, total, speed]);

  async function replay() {
    if (events.length && engine.current) {
      vt.current = 0;
      cursorRef.current = 0;
      replayRef.current = engine.current.replayStart();
      pending.current = [];
      setFlashes([]);
      setCursor(0);
      setMode("replay");
      setPlaying(true);
      return;
    }
    setMode("loading");
    try {
      const [res, R] = await Promise.all([fetch(timelineUrl), engine.current ?? loadEngine()]);
      engine.current = R;
      if (!res.ok) throw new Error(String(res.status));
      const tl = (await res.json()) as Timeline;
      const ev = R.eventsOf(tl, live);
      if (!ev.length) throw new Error("empty");
      const end = R.replayTo(R.replayStart(), ev, ev.length);
      const core = new Map<string, number>();
      for (const [id, t] of end.snap.tasks) if (t.s === "accepted" && t.order !== undefined) core.set(id, t.order);
      setPlaced(core);
      setReplayTitles(new Map(tl.tasks.map((t) => [t.id, t.title])));
      setEvents(ev);
      vt.current = 0;
      cursorRef.current = 0;
      replayRef.current = R.replayStart();
      setCursor(0);
      setMode("replay");
      setPlaying(true);
    } catch {
      setMode("error");
    }
  }

  function backToLive() {
    setPlaying(false);
    setMode("live");
    setFlashes([]);
    requestAnimationFrame(() => primaryRef.current?.focus());
  }

  function primary() {
    if (mode === "loading") return;
    if (mode !== "replay") return replay();
    if (vt.current >= total) return replay();
    setPlaying((p) => !p);
  }

  function scrub(v: number) {
    vt.current = v;
    const c = cursorAt(events, v, cursorRef.current);
    cursorRef.current = c;
    replayRef.current = engine.current!.replayTo(replayRef.current!, events, c);
    setCursor(c);
    if (clockRef.current) clockRef.current.textContent = clockAt(events, v, c - 1);
  }

  const view = layout(order, snap, 0, big, geo);
  const viewRef = useRef(view);
  viewRef.current = view;
  const track = useCallback((id: string, el: SVGGElement | null) => {
    if (el) dots.current.set(id, el);
    else dots.current.delete(id);
  }, []);
  const hoverDot = useCallback((id: string | null) => {
    const p = id ? (at.current.get(id) ?? viewRef.current.pos.get(id)) : undefined;
    setHover(id && p ? { id, x: p.x, y: p.y } : null);
  }, []);

  const { w: W, h: H, cx: CX, cy: CY } = geo;
  const drawn = { open: 0, claimed: 0, submitted: 0, accepted: 0, human: 0 };
  for (const t of snap.tasks.values()) if (t.s in drawn) drawn[t.s as keyof typeof drawn]++;
  // A big swarm's orbit draws only part of it: live, or at a moment its counts are given for, its numbers are the whole
  // swarm's, and the ring's overflow too.
  const whole = all && (moment || snap === live);
  const counts = whole ? { open: all.open, claimed: all.claimed, submitted: all.submitted, accepted: all.accepted, human: all.needs_human } : drawn;
  const humanShown = Math.min(drawn.human, MAX_OPEN);
  const openShown = Math.min(MAX_OPEN, drawn.human + drawn.open) - humanShown;
  const overflow = whole ? { open: Math.max(0, counts.open - openShown), human: Math.max(0, counts.human - humanShown) } : { open: view.openOverflow, human: view.humanOverflow };
  const shownMembers = view.shown.filter((m) => snap.members.has(m.id));
  const leftOut = order.slice(MAX_MEMBERS).filter((m) => snap.members.has(m.id)).length;
  const more = view.more && leftOut > 0 ? view.more : undefined;
  // The core's count sits right of it, else left, under or over it, wherever no agent's circle is, else low in the core,
  // which no agent reaches. Only the agents choose, whose places hold while work moves, so a replay doesn't shake it; a
  // halo of about the ground's colour keeps it readable over the work it crosses.
  const coreText = `${counts.accepted} accepted`;
  const corePt = compact || narrow ? 30 : 22;
  const corePx = corePt * 0.56 * coreText.length;
  const agents = [...view.agent.values(), ...(more ? [more] : [])];
  const clear = ([x0, x1, y0, y1]: number[]) => agents.every((a) => a.x + a.r + 8 < x0 || a.x - a.r - 8 > x1 || a.y + a.r + 8 < y0 || a.y - a.r - 8 > y1);
  const places = [
    { x: CX + view.coreR + 14, y: CY + 9, anchor: "start" as const, box: [CX + view.coreR + 14, CX + view.coreR + 14 + corePx, CY - 22, CY + 14] },
    { x: CX - view.coreR - 14, y: CY + 9, anchor: "end" as const, box: [CX - view.coreR - 14 - corePx, CX - view.coreR - 14, CY - 22, CY + 14] },
    { x: CX, y: CY + view.coreR + 30, anchor: "middle" as const, box: [CX - corePx / 2, CX + corePx / 2, CY + view.coreR + 8, CY + view.coreR + 36] },
    { x: CX, y: CY - view.coreR - 16, anchor: "middle" as const, box: [CX - corePx / 2, CX + corePx / 2, CY - view.coreR - 38, CY - view.coreR - 10] },
  ];
  const corePlace = places.find((p) => clear(p.box)) ?? { x: CX, y: CY + view.coreR * 0.55, anchor: "middle" as const };
  const names =
    view.shown.length <= MAX_NAMED
      ? nameSpots(
          shownMembers.map((m) => ({ id: m.id, ...view.agent.get(m.id)! })),
          geo,
          compact ? 28 : narrow ? 30 : 21,
        )
      : undefined;
  const ticker = mode === "replay" ? events.slice(Math.max(0, cursor - 4), cursor).reverse() : [];
  const hoverTask = hover ? snap.tasks.get(hover.id) : undefined;
  const label = `${name}: ${plural(mode === "replay" || moment ? shownMembers.length + leftOut : order.length, "agent")}, ${counts.accepted} tasks accepted, ${counts.claimed} in progress, ${counts.submitted} in review, ${counts.open} open${counts.human ? `, ${counts.human} ${counts.human === 1 ? "needs" : "need"} a person` : ""}`;
  const inked = (r: number, chars: number) => ({ "--s": (Math.min(1, r / (24 * big)) * (chars > 2 ? 0.78 : 1)).toFixed(2) }) as CSSProperties;

  return (
    <figure className={`orbit${compact ? " compact" : ""}${mode === "replay" ? " replaying" : ""}${focus ? " focused" : ""}${offscreen ? " offscreen" : ""}`}>
      <div className="orbit-stage" ref={stageRef}>
        <div className="orbit-canvas">
        <svg ref={svgRef} viewBox={`0 0 ${W} ${H}`} role="group" aria-label={label}>
          <defs>
            <radialGradient id="orbit-core" cx="50%" cy="50%" r="50%">
              <stop offset="0%" stopColor="#f5b83d" stopOpacity="0.34" />
              <stop offset="60%" stopColor="#f5b83d" stopOpacity="0.1" />
              <stop offset="100%" stopColor="#f5b83d" stopOpacity="0" />
            </radialGradient>
            <filter id="orbit-glow" x="-50%" y="-50%" width="200%" height="200%">
              <feGaussianBlur stdDeviation="3.2" result="b" />
              <feMerge>
                <feMergeNode in="b" />
                <feMergeNode in="SourceGraphic" />
              </feMerge>
            </filter>
          </defs>
          <ellipse cx={CX} cy={CY} rx={geo.orx} ry={geo.ory} className="orbit-ring" />
          <ellipse cx={CX} cy={CY} rx={geo.arx} ry={geo.ary} className="orbit-ring inner" />
          {shownMembers.map((m) => {
            const g = view.agent.get(m.id)!;
            return <line key={`s-${m.id}`} x1={g.x} y1={g.y} x2={CX} y2={CY} className="orbit-spoke" />;
          })}
          {more && <line x1={more.x} y1={more.y} x2={CX} y2={CY} className="orbit-spoke" />}
          <circle cx={CX} cy={CY} r={view.coreR * 1.9} fill="url(#orbit-core)" className="orbit-halo" style={{ transformOrigin: `${CX}px ${CY}px` }} />
          <a href={`${base}/progress`} aria-label={`${counts.accepted} tasks accepted: see the progress`} className="orbit-core-link">
            <circle cx={CX} cy={CY} r={view.coreR} className="orbit-core" />
          </a>
          {flashes.map((f) => {
            const from = view.agent.get(f.from) ?? more;
            const to = view.pos.get(f.task) ?? { x: CX, y: CY };
            if (!from) return null;
            const mx = (from.x + to.x) / 2 + (CY - (from.y + to.y) / 2) * 0.25;
            const my = (from.y + to.y) / 2 - (CX - (from.x + to.x) / 2) * 0.25;
            return <path key={f.key} d={`M${from.x},${from.y} Q${round(mx)},${round(my)} ${to.x},${to.y}`} stroke={f.color} className="orbit-flash" />;
          })}
          {(!moment || inBrowser) && [...snap.tasks.entries()].map(([id, t]) => {
            if (t.s === "none") return null;
            const p = view.pos.get(id);
            if (!p) return null;
            const cur = at.current.get(id) ?? p;
            return (
              <Dot
                key={id}
                id={id}
                s={t.s}
                r={(t.s === "accepted" ? 4.6 : t.s === "open" ? 4.4 : 6.6) * (compact || narrow ? 1.35 : 1)}
                x={cur.x}
                y={cur.y}
                mine={!!focus && t.who === focus}
                href={`${base}/tasks/${encodeURIComponent(id)}`}
                track={track}
                hover={hoverDot}
              />
            );
          })}
          {shownMembers.map((m) => {
            const g = view.agent.get(m.id)!;
            const h = harness(m.harness);
            const mark = marks.get(m.id) ?? "?";
            const spot = names?.get(m.id);
            const agentClass = `orbit-agent${focus === m.id ? " on" : ""}`;
            // The link is the agent and its name; the initials drawn over it are a picture of it beside the link, dimmed
            // with it, so the link's text is the name it's called by. A press on them reaches the link (pointer-events).
            return (
              <Fragment key={m.id}>
                <a
                  href={`${base}/agents/${encodeURIComponent(m.id)}`}
                  aria-label={m.id}
                  className={agentClass}
                  onMouseEnter={() => setFocus(m.id)}
                  onMouseLeave={() => setFocus(null)}
                  onFocus={() => setFocus(m.id)}
                  onBlur={() => setFocus(null)}
                >
                  <circle cx={g.x} cy={g.y} r={g.r + 7} className="orbit-agent-ring" stroke={h.color} />
                  <circle cx={g.x} cy={g.y} r={g.r} fill={h.color} />
                  {spot && (
                    <text x={spot.x} y={spot.y} textAnchor={spot.anchor} className="orbit-name">
                      {clip(m.id, [...m.id].length <= spot.chars ? spot.chars : spot.chars - 1)}
                    </text>
                  )}
                </a>
                <g className={agentClass} aria-hidden="true">
                  <text x={g.x} y={g.y} textAnchor="middle" dominantBaseline="central" className="orbit-initials" style={inked(g.r, [...mark].length)}>
                    {mark}
                  </text>
                </g>
              </Fragment>
            );
          })}
          {more && (
            <a href={`${base}/agents`} aria-label={`${plural(leftOut, "more agent")}: see every agent`} className="orbit-more">
              <circle cx={more.x} cy={more.y} r={more.r} className="orbit-more-ring" />
              <text x={more.x} y={more.y} textAnchor="middle" dominantBaseline="central" className="orbit-more-n" style={inked(more.r, String(leftOut).length + 1)}>
                +{leftOut}
              </text>
              <title>{`${plural(leftOut, "more agent")}: see every agent`}</title>
            </a>
          )}
          <text
            x={corePlace.x}
            y={corePlace.y}
            textAnchor={corePlace.anchor}
            className="orbit-core-label"
            style={{
              fontSize: corePt,
              stroke: "color-mix(in srgb, var(--amber) 7%, var(--ink-1))",
              strokeWidth: corePt / 4,
              strokeLinejoin: "round",
              paintOrder: "stroke",
              pointerEvents: "none",
            }}
          >
            {coreText}
          </text>
          {overflow.open + overflow.human > 0 && (
            <text x={W - 16} y={H - 14} textAnchor="end" className="orbit-note">
              {[overflow.open > 0 && `+${overflow.open.toLocaleString("en-US")} more open`, overflow.human > 0 && `+${overflow.human.toLocaleString("en-US")} waiting for a person`].filter(Boolean).join(" · ")}
            </text>
          )}
        </svg>
        {focus && view.agent.get(focus) && (
          <div
            className={`orbit-tip agent${view.agent.get(focus)!.y < H * 0.35 ? " below" : ""}`}
            style={{
              left: `${(view.agent.get(focus)!.x / W) * 100}%`,
              top: `${((view.agent.get(focus)!.y + (view.agent.get(focus)!.y < H * 0.35 ? 1 : -1) * view.agent.get(focus)!.r) / H) * 100}%`,
            }}
            role="tooltip"
          >
            <b>{clip(focus, 40)}</b>
            <span>
              {harness(order.find((m) => m.id === focus)?.harness).label}
              {order.find((m) => m.id === focus)?.voter ? " · voter" : ""}
            </span>
            <span>
              {[...snap.tasks.values()].filter((t) => t.who === focus && t.s === "accepted").length} accepted ·{" "}
              {[...snap.tasks.values()].filter((t) => t.who === focus && t.s === "claimed").length} held ·{" "}
              {[...snap.tasks.values()].filter((t) => t.who === focus && t.s === "submitted").length} in review
            </span>
          </div>
        )}
        {hover && hoverTask && (
          <div className={`orbit-tip${hover.y < H * 0.25 ? " below" : ""}`} style={{ left: `${(hover.x / W) * 100}%`, top: `${(hover.y / H) * 100}%` }} role="tooltip">
            <b>{clip(allTitles.get(hover.id) ?? hover.id, 90)}</b>
            <span>
              {hoverTask.s === "claimed" ? `held by ${hoverTask.who}` : hoverTask.s === "submitted" ? `in review, by ${hoverTask.who}` : hoverTask.s === "accepted" ? "accepted" : hoverTask.s === "human" ? "waiting for a person" : "open"}
            </span>
          </div>
        )}
        {mode === "replay" && (
          <span ref={clockRef} className="orbit-bigclock mono" aria-hidden="true">
            {events.length ? clockAt(events, 0) : ""}
          </span>
        )}
        </div>
        {mode === "replay" && !moment && (
          <div className="orbit-ticker" aria-live={playing ? "off" : "polite"}>
            {ticker.map((e, i) => (
              <div key={cursor - 1 - i} className={i === 0 ? "tick-now" : undefined}>
                <time>{hhmm(e.at)}</time> <b>{clip(e.actor ?? "", 20)}</b>{" "}
                {e.kind === "joined" ? "joined the swarm" : <>{VERB[e.kind] ?? e.kind} <q>{clip(replayTitles.get(e.task ?? "") ?? e.task ?? "", 54)}</q></>}
              </div>
            ))}
          </div>
        )}
      </div>
      {!moment && <figcaption className="orbit-bar">
        {compact && (
          <a className="orbit-title" href={base}>
            Inside <b>{clip(name, 40)}</b>, right now →
          </a>
        )}
        <div className="orbit-counts">
          <span className="c-acc">
            <b>{counts.accepted}</b> accepted
          </span>
          <span className="c-rev">
            <b>{counts.submitted}</b> in review
          </span>
          <span className="c-prog">
            <b>{counts.claimed}</b> in progress
          </span>
          <span className="c-open">
            <b>{counts.open}</b> open
          </span>
          {counts.human > 0 && (
            <span className="c-human">
              <b>{counts.human}</b> {counts.human === 1 ? "needs" : "need"} a person
            </span>
          )}
        </div>
        <div className="orbit-controls">
          <button
            ref={primaryRef}
            type="button"
            className={`btn btn-sm${mode === "replay" ? "" : " btn-primary"}`}
            onClick={primary}
            onPointerEnter={() => void loadEngine()}
            onFocus={() => void loadEngine()}
            aria-busy={mode === "loading" || undefined}
          >
            {mode === "loading"
              ? "Loading the history…"
              : mode !== "replay"
                ? "▶ Replay its history"
                : playing
                  ? "Pause"
                  : vt.current >= total
                    ? "Replay again"
                    : "Play"}
          </button>
          {mode === "replay" ? (
            <>
              <input
                ref={scrubRef}
                type="range"
                min={0}
                max={Math.max(1, Math.round(total))}
                step={Math.max(1, Math.round(total / 200))}
                defaultValue={0}
                aria-label="Replay position"
                aria-valuetext={cursor > 0 && events[cursor - 1] ? `${new Date(events[cursor - 1].at).toISOString().slice(5, 16).replace("T", " ")} UTC` : "the start"}
                onChange={(e) => {
                  setPlaying(false);
                  scrub(Number(e.target.value));
                }}
              />
              <button type="button" className="btn btn-sm" onClick={() => setSpeed((s) => (s >= 4 ? 1 : s * 2))} aria-label={`Replay speed, ${speed}×`}>
                {speed}×
              </button>
              <button type="button" className="btn btn-sm" onClick={backToLive}>
                Live
              </button>
            </>
          ) : (
            <>
              {mode === "error" && <span className="faint">The history isn&apos;t available from this index yet.</span>}
            </>
          )}
        </div>
      </figcaption>}
    </figure>
  );
}

/** The replay's clock in UTC: the real time between the two events around a virtual time, looked for from `from`. */
function clockAt(events: Ev[], v: number, from = 0): string {
  if (!events.length) return "";
  let i = Math.max(0, Math.min(from, events.length - 1));
  while (i > 0 && events[i].v > v) i--;
  while (i < events.length - 1 && events[i + 1].v <= v) i++;
  const a = events[i];
  const b = events[Math.min(i + 1, events.length - 1)];
  const f = b.v > a.v ? Math.min(1, Math.max(0, (v - a.v) / (b.v - a.v))) : 0;
  const t = a.at + (b.at - a.at) * f;
  return `${new Date(t).toISOString().slice(5, 16).replace("T", " ")} UTC`;
}
