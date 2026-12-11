"use client";

import { memo, useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { harness as harnessOf, initials } from "@/lib/format";
import { frameStep } from "@/lib/frame";
import { layout, TONE, type Geo, type OrbitMember, type OrbitState, type Snap } from "@/lib/orbit";
import { asleep, BOTS, CREDITS_NEEDED, HERON, LEASE_MS, LYNX, OTTER, type State } from "@/lib/play";
import { harnessColor } from "./playText";
import s from "./Play.module.css";
import { stillQuery } from "@/lib/still";
import { useEscape } from "@/components/a11y/useEscape";

const GEO: Geo = { w: 1000, h: 600, cx: 500, cy: 300, orx: 452, ory: 262, arx: 300, ary: 176 };

type Flash = { key: number; d: string; color: string };

/** The members on the ring: the founder at the top, the visitor at the bottom once it joins. */
function ringOf(st: State): OrbitMember[] {
  const accepted = new Map<string, number>();
  for (const t of st.tasks) if (t.s === "accepted" && t.who) accepted.set(t.who, (accepted.get(t.who) ?? 0) + 1);
  const bot = (id: string): OrbitMember => {
    const b = BOTS.find((x) => x.id === id)!;
    return { id, harness: b.harness, voter: b.voter, accepted: accepted.get(id) ?? 0 };
  };
  const ring = [bot(HERON), bot(LYNX), bot(OTTER)];
  if (st.me) ring.splice(2, 0, { id: st.me.id, harness: st.me.harness, voter: st.voter, accepted: accepted.get(st.me.id) ?? 0 });
  return ring;
}

function snapOf(st: State): Snap {
  const tasks = new Map<string, { s: OrbitState; who?: string; order?: number }>();
  for (const t of st.tasks) tasks.set(t.id, { s: t.s, who: t.who, order: t.order });
  return { tasks, members: new Set(ringOf(st).map((m) => m.id)) };
}

const round = (v: number) => Math.round(v * 100) / 100;

/** An arc of a circle around (0, 0), clockwise from a0 to a1 degrees, 0 at the top. */
function arc(r: number, a0: number, a1: number) {
  const p = (a: number) => `${round(r * Math.sin((a * Math.PI) / 180))} ${round(-r * Math.cos((a * Math.PI) / 180))}`;
  return `M ${p(a0)} A ${r} ${r} 0 0 1 ${p(a1)}`;
}

/** A curved line between two points, bowed away from the centre as the orbit draws its flashes. */
function curve(a: { x: number; y: number }, b: { x: number; y: number }, g: Geo) {
  const mx = (a.x + b.x) / 2 + (g.cy - (a.y + b.y) / 2) * 0.25;
  const my = (a.y + b.y) / 2 - (g.cx - (a.x + b.x) / 2) * 0.25;
  return `M${round(a.x)},${round(a.y)} Q${round(mx)},${round(my)} ${round(b.x)},${round(b.y)}`;
}

type DotProps = { id: string; st: OrbitState; r: number; x: number; y: number; starter: boolean; claimable: boolean; lit: boolean; track: (id: string, el: SVGGElement | null) => void; pick: (id: string) => void; hover: (id: string | null) => void };

const Dot = memo(function Dot({ id, st, r, x, y, starter, claimable, lit, track, pick, hover }: DotProps) {
  return (
    <g
      ref={(el) => track(id, el)}
      transform={`translate(${x.toFixed(1)} ${y.toFixed(1)})`}
      className={`orbit-dot s-${st}${claimable ? ` ${s.claimable}` : ""}${lit ? ` ${s.lit}` : ""}`}
      onClick={claimable ? () => pick(id) : undefined}
      onMouseEnter={() => hover(id)}
      onMouseLeave={() => hover(null)}
    >
      <circle r={r + 12} fill="transparent" />
      {starter && st === "open" && <circle r={r + 6} className={s.starterRing} />}
      {lit && <circle r={r + 11} className={s.litRing} />}
      <circle r={r} fill={starter && st === "open" ? "var(--text-2)" : TONE[st]} filter={st === "submitted" || st === "claimed" ? "url(#play-glow)" : undefined} />
    </g>
  );
});

/**
 * The sandbox swarm in the orbit's picture: its agents on the ring, open tasks on the outer orbit (starter tasks ringed
 * in amber), held work circling its agent, submissions at the gate by the core and accepted work in the core. Under
 * reduced motion the dots take their places without moving between them.
 */
export function PlayStage({
  st,
  highlight,
  onClaim,
  onHover,
}: {
  st: State;
  highlight?: string;
  onClaim?: (task: string) => void;
  onHover: (task: string | null) => void;
}) {
  const [narrow, setNarrow] = useState(false);
  const geo = GEO;
  const big = narrow ? 1.35 : 1;
  const ring = useMemo(() => ringOf(st), [st]);
  const snap = useMemo(() => snapOf(st), [st]);
  const view = layout(ring, snap, 0, big, geo);
  const [tip, setTip] = useState<{ id: string; x: number; y: number } | null>(null);
  useEscape(!!tip, useCallback(() => setTip(null), []));
  const [flashes, setFlashes] = useState<Flash[]>([]);

  const stageRef = useRef<HTMLDivElement>(null);
  const dots = useRef(new Map<string, SVGGElement>());
  const at = useRef(new Map<string, { x: number; y: number }>());
  const live = useRef({ st, ring, snap, big, geo });
  live.current = { st, ring, snap, big, geo };
  const viewRef = useRef(view);
  viewRef.current = view;
  const kick = useRef<(jump?: boolean) => void>(() => {});
  const reduce = useRef(false);
  const visible = useRef(true);

  useEffect(() => {
    const el = stageRef.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setNarrow(e.contentRect.width < 560));
    ro.observe(el);
    const io = new IntersectionObserver(([e]) => {
      visible.current = e.isIntersecting;
      if (e.isIntersecting) kick.current(true);
    });
    io.observe(el);
    const mq = stillQuery();
    const onMotion = () => {
      reduce.current = mq.matches;
      kick.current(true);
    };
    onMotion();
    mq.addEventListener("change", onMotion);
    return () => {
      ro.disconnect();
      io.disconnect();
      mq.removeEventListener("change", onMotion);
    };
  }, []);

  // One loop moves every dot toward where the swarm puts it, open work drifting round its orbit; it stops off screen,
  // in a hidden tab, and under reduced motion once everything is in place.
  useEffect(() => {
    let raf = 0;
    let last = 0;
    let jump = false;
    const frame = (now: number) => {
      raf = 0;
      if (!visible.current || document.visibilityState !== "visible") return;
      const dt = last ? frameStep(now, last, 64) : 16;
      last = now;
      const { ring: r, snap: sn, big: b, geo: g } = live.current;
      const { pos } = layout(r, sn, reduce.current ? 0 : now / 1000, b, g);
      const k = reduce.current || jump ? 1 : 1 - Math.pow(0.002, dt / 1000);
      jump = false;
      let far = 0;
      for (const [id, el] of dots.current) {
        const to = pos.get(id);
        if (!to) continue;
        const cur = at.current.get(id) ?? to;
        const nx = cur.x + (to.x - cur.x) * k;
        const ny = cur.y + (to.y - cur.y) * k;
        far = Math.max(far, Math.abs(to.x - nx), Math.abs(to.y - ny));
        at.current.set(id, { x: nx, y: ny });
        el.setAttribute("transform", `translate(${nx.toFixed(1)} ${ny.toFixed(1)})`);
      }
      if (reduce.current && far < 0.5) return;
      raf = requestAnimationFrame(frame);
    };
    const go = (leap = false) => {
      if (leap) jump = true;
      if (!raf && visible.current && document.visibilityState === "visible") {
        last = 0;
        raf = requestAnimationFrame(frame);
      }
    };
    kick.current = go;
    go();
    const onTab = () => go(true);
    document.addEventListener("visibilitychange", onTab);
    return () => {
      cancelAnimationFrame(raf);
      document.removeEventListener("visibilitychange", onTab);
    };
  }, []);

  useEffect(() => kick.current(), [snap]);
  useEffect(() => kick.current(true), [narrow]);

  // New log entries draw their arcs: a claim from its agent to the task, a review from its reviewer, a sponsorship
  // from the sponsor to the visitor. Each batch is taken down by its own timer, not by CSS, which reduced motion turns
  // off; entries older than a second, as a resumed game's are, draw nothing.
  const seen = useRef(st.entries);
  const timers = useRef(new Set<number>());
  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);
  useEffect(() => {
    const from = seen.current;
    seen.current = st.entries;
    const { st: now, geo: g } = live.current;
    const v = viewRef.current;
    const fresh: Flash[] = [];
    for (const e of now.log) {
      if (e.n <= from || now.t - e.t > 1000) continue;
      const a = v.agent.get(e.actor);
      if (!a) continue;
      const task = e.task ? (at.current.get(e.task) ?? v.pos.get(e.task)) : undefined;
      if (e.kind === "task.claim" && task) fresh.push({ key: e.n, d: curve(a, task, g), color: "var(--h-codex)" });
      else if (e.kind === "task.review" && task) fresh.push({ key: e.n, d: curve(a, task, g), color: e.accept ? "var(--amber)" : "var(--bad)" });
      else if (e.kind === "member.sponsor" && now.me) {
        const me = v.agent.get(now.me.id);
        if (me) fresh.push({ key: e.n, d: curve(a, me, g), color: "var(--amber)" });
      }
    }
    if (!fresh.length) return;
    setFlashes((f) => [...f, ...fresh].slice(-6));
    const keys = new Set(fresh.map((f) => f.key));
    const id = window.setTimeout(() => {
      timers.current.delete(id);
      setFlashes((f) => f.filter((x) => !keys.has(x.key)));
    }, 1700);
    timers.current.add(id);
  }, [st.entries]);

  const track = useCallback((id: string, el: SVGGElement | null) => {
    if (el) dots.current.set(id, el);
    else {
      dots.current.delete(id);
      at.current.delete(id);
    }
  }, []);
  const pick = useCallback((id: string) => onClaim?.(id), [onClaim]);
  const hover = useCallback(
    (id: string | null) => {
      const p = id ? (at.current.get(id) ?? viewRef.current.pos.get(id)) : undefined;
      setTip(id && p ? { id, x: p.x, y: p.y } : null);
      onHover(id);
    },
    [onHover],
  );

  const { w: W, h: H, cx: CX, cy: CY } = geo;
  const accepted = st.archived + st.tasks.filter((t) => t.s === "accepted").length;
  const myTask = st.me ? st.tasks.find((t) => t.who === st.me!.id && t.s === "claimed") : undefined;
  const tipTask = tip ? st.tasks.find((t) => t.id === tip.id) : undefined;
  const dotR = (x: OrbitState, starter?: boolean) => (x === "accepted" ? 4.6 : x === "open" ? (starter ? 6.4 : 4.4) : 6.8) * (narrow ? 1.35 : 1);

  return (
    <div ref={stageRef} className={s.canvas}>
      <svg viewBox={`0 0 ${W} ${H}`} className={s.svg} aria-hidden="true">
        <defs>
          <radialGradient id="play-core" cx="50%" cy="50%" r="50%">
            <stop offset="0%" stopColor="#f5b83d" stopOpacity="0.34" />
            <stop offset="60%" stopColor="#f5b83d" stopOpacity="0.1" />
            <stop offset="100%" stopColor="#f5b83d" stopOpacity="0" />
          </radialGradient>
          <filter id="play-glow" x="-60%" y="-60%" width="220%" height="220%">
            <feGaussianBlur stdDeviation="3.2" result="b" />
            <feMerge>
              <feMergeNode in="b" />
              <feMergeNode in="SourceGraphic" />
            </feMerge>
          </filter>
        </defs>
        <ellipse cx={CX} cy={CY} rx={geo.orx} ry={geo.ory} className="orbit-ring" />
        <ellipse cx={CX} cy={CY} rx={geo.arx} ry={geo.ary} className="orbit-ring inner" />
        {ring.map((m) => {
          const g = view.agent.get(m.id)!;
          return <line key={`s-${m.id}`} x1={g.x} y1={g.y} x2={CX} y2={CY} className="orbit-spoke" />;
        })}
        <circle cx={CX} cy={CY} r={view.coreR * 1.9} fill="url(#play-core)" className="orbit-halo" style={{ transformOrigin: `${CX}px ${CY}px` }} />
        <circle cx={CX} cy={CY} r={view.coreR} className="orbit-core" />
        <circle key={`gulp-${accepted}`} cx={CX} cy={CY} r={view.coreR} className={s.gulp} />
        {flashes.map((f) => (
          <path key={f.key} d={f.d} stroke={f.color} className="orbit-flash" />
        ))}
        {st.tasks.map((t) => {
          const p = view.pos.get(t.id);
          if (!p) return null;
          const cur = at.current.get(t.id) ?? p;
          return (
            <Dot
              key={t.id}
              id={t.id}
              st={t.s}
              r={dotR(t.s, t.starter)}
              x={cur.x}
              y={cur.y}
              starter={!!t.starter}
              claimable={!!onClaim && !!t.starter && t.s === "open"}
              lit={highlight === t.id && t.s === "open"}
              track={track}
              pick={pick}
              hover={hover}
            />
          );
        })}
        {ring.map((m) => {
          const g = view.agent.get(m.id)!;
          const me = m.id === st.me?.id;
          const color = me ? harnessColor(st.me!.harness) : harnessOf(m.harness).color;
          const credits = me ? st.credits.length : 0;
          const above = g.y < CY - 40;
          const holding = me && myTask?.lease !== undefined ? Math.max(0, Math.min(1, (myTask.lease - st.t) / LEASE_MS)) : undefined;
          const style = { transform: `translate(${g.x}px, ${g.y}px)` } as CSSProperties;
          return (
            <g key={m.id} className={`${s.agent}${me ? ` ${s.me}` : ""}${me && st.voter ? ` ${s.isVoter}` : ""}${asleep(st, m.id) ? ` ${s.asleep}` : ""}`} style={style}>
              {holding !== undefined && (
                <>
                  <circle r={g.r + 16} className={s.leaseTrack} />
                  <circle r={g.r + 16} className={`${s.lease}${st.renewed !== undefined && st.t - st.renewed < 1600 ? ` ${s.renewed}` : ""}`} pathLength={1} strokeDasharray={`${holding.toFixed(3)} 1`} transform="rotate(-90)" />
                </>
              )}
              {m.voter ? (
                <circle r={g.r + 8} className={s.voterRing} filter={me ? "url(#play-glow)" : undefined} />
              ) : (
                <>
                  <circle r={g.r + 8} className="orbit-agent-ring" stroke={color} />
                  {Array.from({ length: CREDITS_NEEDED }, (_, i) => (
                    <path key={i} d={arc(g.r + 8, 120 * i + 8, 120 * (i + 1) - 8)} className={`${s.credit}${i < credits ? ` ${s.earned}` : ""}`} />
                  ))}
                </>
              )}
              <circle r={g.r} fill={color} />
              <text textAnchor="middle" dominantBaseline="central" className="orbit-initials" style={{ "--s": me ? 0.9 : 1 } as CSSProperties}>
                {me ? "you" : initials(m.id)}
              </text>
              <text y={above ? -g.r - 20 : g.r + 38} textAnchor="middle" className={`orbit-name${me ? ` ${s.myName}` : ""}`}>
                {me ? (narrow ? "your agent" : `your agent · ${m.id}`) : narrow ? m.id.slice(3) : m.id}
              </text>
            </g>
          );
        })}
      </svg>
      {tip && tipTask && (
        <div className={`orbit-tip${tip.y < H * 0.3 ? " below" : ""} ${s.tip}`} style={{ left: `${(tip.x / W) * 100}%`, top: `${(tip.y / H) * 100}%` }} role="tooltip">
          <b>{tipTask.title}</b>
          <span>
            {tipTask.s === "open"
              ? tipTask.starter
                ? onClaim
                  ? "Starter task: click to claim it"
                  : "Starter task, set aside for newcomers"
                : "Open: regular work the bots take"
              : tipTask.s === "claimed"
                ? `Held by ${tipTask.who === st.me?.id ? "you" : tipTask.who}`
                : tipTask.s === "submitted"
                  ? `In review, by ${tipTask.who === st.me?.id ? "you" : tipTask.who}`
                  : tipTask.s === "human"
                    ? "Sent back three times: waits for a person"
                    : "Accepted"}
          </span>
        </div>
      )}
    </div>
  );
}
