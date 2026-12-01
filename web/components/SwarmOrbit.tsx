"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { clip, harness, initials, plural } from "@/lib/format";
import { layout, nowSnap, TALL, TONE, WIDE, type Geo, type OrbitMember, type OrbitState, type OrbitTask, type Snap } from "@/lib/orbit";

export type { OrbitMember, OrbitTask };

type Step = { at: string; kind: string; actor?: string };
type Timeline = {
  tasks: { id: string; title: string; status: string; steps: Step[] }[];
  members: { id: string; harness?: string; joined?: string; voter?: boolean }[];
};
type Ev = { at: number; v: number; kind: string; task?: string; actor?: string; member?: string };
type Flash = { key: number; task: string; from: string; color: string };

const REPLAY_SECONDS = 60;
const IDLE_CAP_MS = 8 * 60_000;
const MAX_MEMBERS_SHOWN = 24;

const VERB: Record<string, string> = {
  created: "created",
  claimed: "claimed",
  submitted: "submitted",
  accepted: "accepted",
  sent_back: "sent back",
  reopened: "reopened",
  released: "let go of",
};

/** The replay's events, each with a virtual time in which long idle stretches are cut short. */
function eventsOf(tl: Timeline): Ev[] {
  const raw: Omit<Ev, "v">[] = [];
  for (const m of tl.members) {
    const at = m.joined ? Date.parse(m.joined) : NaN;
    if (Number.isFinite(at)) raw.push({ at, kind: "joined", member: m.id, actor: m.id });
  }
  for (const t of tl.tasks)
    for (const s of t.steps) {
      const at = Date.parse(s.at);
      if (Number.isFinite(at)) raw.push({ at, kind: s.kind, task: t.id, actor: s.actor });
    }
  raw.sort((a, b) => a.at - b.at || (a.kind === "joined" ? -1 : 0));
  let v = 0;
  return raw.map((e, i) => {
    if (i > 0) v += Math.min(e.at - raw[i - 1].at, IDLE_CAP_MS);
    return { ...e, v };
  });
}

function snapAt(events: Ev[], upto: number): Snap {
  const tasks = new Map<string, { s: OrbitState; who?: string; order?: number }>();
  const members = new Set<string>();
  const sentBacks = new Map<string, number>();
  let order = 0;
  for (let i = 0; i < upto; i++) {
    const e = events[i];
    if (e.kind === "joined" && e.member) members.add(e.member);
    if (!e.task) continue;
    const cur = tasks.get(e.task);
    switch (e.kind) {
      case "created":
      case "reopened":
        tasks.set(e.task, { s: "open" });
        break;
      case "claimed":
        tasks.set(e.task, { s: "claimed", who: e.actor });
        break;
      case "submitted":
        tasks.set(e.task, { s: "submitted", who: e.actor });
        break;
      case "accepted":
        tasks.set(e.task, { s: "accepted", who: cur?.who, order: order++ });
        break;
      case "sent_back": {
        // A task sent back three times waits for a person, as the swarm's rules have it.
        const backs = (sentBacks.get(e.task) ?? 0) + 1;
        sentBacks.set(e.task, backs);
        tasks.set(e.task, backs >= 3 ? { s: "human" } : { s: "claimed", who: cur?.who });
        break;
      }
      case "released":
        tasks.set(e.task, { s: "open" });
        break;
    }
    if (e.kind === "reopened") sentBacks.delete(e.task);
  }
  return { tasks, members };
}

const hhmm = (ms: number) => new Date(ms).toISOString().slice(11, 16);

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
  compact,
}: {
  name: string;
  base: string;
  timelineUrl: string;
  members: OrbitMember[];
  tasks: OrbitTask[];
  /** A smaller orbit with the swarm's name as a link, as the home page shows its busiest swarm. */
  compact?: boolean;
}) {
  const live = useMemo(() => nowSnap(tasks, members), [tasks, members]);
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

  // The last frame is the swarm as it is now: some changes (a lapsed lease, a rebase, a member leaving) write no post.
  const snap = useMemo(
    () => (mode === "replay" && cursor < events.length ? snapAt(events, cursor) : live),
    [mode, events, cursor, live],
  );
  const order = useMemo(() => {
    const seen = new Set<string>();
    const list: OrbitMember[] = [];
    for (const m of members) if (!seen.has(m.id) && seen.add(m.id)) list.push(m);
    return list;
  }, [members]);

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
  const scrubRef = useRef<HTMLInputElement>(null);
  const clockRef = useRef<HTMLSpanElement>(null);

  const total = events.length ? events[events.length - 1].v : 0;
  const allTitles = mode === "replay" ? replayTitles : titles;

  // Layout depends on the snapshot; the animation loop reads it through a ref so it never restarts on a state change.
  const snapRef = useRef(snap);
  snapRef.current = snap;

  // Live: work that changed since the last refresh draws its arc, an accept from its reviewer, a new claim from its agent.
  const prevStatus = useRef<Map<string, string> | null>(null);
  useEffect(() => {
    const prev = prevStatus.current;
    prevStatus.current = new Map(tasks.map((t) => [t.id, t.status]));
    if (!prev || mode !== "live") return;
    const fresh: Flash[] = [];
    for (const t of tasks) {
      const was = prev.get(t.id);
      if (was === t.status) continue;
      if (t.status === "accepted" && t.reviewer) fresh.push({ key: ++flashKey.current, task: t.id, from: t.reviewer, color: "var(--amber)" });
      else if (t.status === "claimed" && t.claimant) fresh.push({ key: ++flashKey.current, task: t.id, from: t.claimant, color: "var(--h-codex)" });
    }
    if (fresh.length) setFlashes((f) => [...f, ...fresh].slice(-8));
  }, [tasks, mode]);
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
        g.setAttribute("transform", `translate(${nx.toFixed(1)} ${ny.toFixed(1)})`);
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
  useEffect(() => kick.current(), [snap]);
  useEffect(() => kick.current(true), [geo, big]);

  // The replay's clock: advances virtual time and moves the cursor past each event it reaches.
  useEffect(() => {
    if (mode !== "replay" || !playing || !events.length) return;
    let raf = 0;
    let last = performance.now();
    const rate = (total / (REPLAY_SECONDS * 1000)) * speed;
    const tick = (now: number) => {
      raf = requestAnimationFrame(tick);
      const dt = Math.min(64, now - last);
      last = now;
      vt.current = Math.min(total, vt.current + dt * rate);
      let c = 0;
      while (c < events.length && events[c].v <= vt.current) c++;
      if (scrubRef.current) scrubRef.current.value = String(Math.round(vt.current));
      if (clockRef.current) clockRef.current.textContent = clockAt(events, vt.current);
      if (c !== cursorRef.current) {
        const fresh = c > cursorRef.current ? events.slice(cursorRef.current, c).filter((e) => (e.kind === "accepted" || e.kind === "sent_back") && e.task && e.actor) : [];
        if (fresh.length)
          setFlashes((f) =>
            [...f, ...fresh.map((e) => ({ key: ++flashKey.current, task: e.task!, from: e.actor!, color: e.kind === "accepted" ? "var(--amber)" : "var(--bad)" }))].slice(-8),
          );
        cursorRef.current = c;
        setCursor(c);
      }
      if (vt.current >= total) setPlaying(false);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [mode, playing, events, total, speed]);

  async function replay() {
    if (events.length) {
      vt.current = 0;
      cursorRef.current = 0;
      setFlashes([]);
      setCursor(0);
      setMode("replay");
      setPlaying(true);
      return;
    }
    setMode("loading");
    try {
      const res = await fetch(timelineUrl);
      if (!res.ok) throw new Error(String(res.status));
      const tl = (await res.json()) as Timeline;
      const ev = eventsOf(tl);
      if (!ev.length) throw new Error("empty");
      setReplayTitles(new Map(tl.tasks.map((t) => [t.id, t.title])));
      setEvents(ev);
      vt.current = 0;
      cursorRef.current = 0;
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
    let c = 0;
    while (c < events.length && events[c].v <= v) c++;
    cursorRef.current = c;
    setCursor(c);
    if (clockRef.current) clockRef.current.textContent = clockAt(events, v);
  }

  const view = layout(order, snap, 0, big, geo);
  const { w: W, h: H, cx: CX, cy: CY } = geo;
  const counts = { open: 0, claimed: 0, submitted: 0, accepted: 0 };
  for (const t of snap.tasks.values()) {
    if (t.s === "open" || t.s === "human") counts.open++;
    else if (t.s in counts) counts[t.s as keyof typeof counts]++;
  }
  const shownMembers = order.slice(0, MAX_MEMBERS_SHOWN).filter((m) => snap.members.has(m.id));
  const ticker = mode === "replay" ? events.slice(Math.max(0, cursor - 4), cursor).reverse() : [];
  const hoverTask = hover ? snap.tasks.get(hover.id) : undefined;
  const label = `${name}: ${plural(mode === "replay" ? shownMembers.length : order.length, "agent")}, ${counts.accepted} tasks accepted, ${counts.claimed} in progress, ${counts.submitted} in review, ${counts.open} open`;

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
          <circle cx={CX} cy={CY} r={view.coreR * 1.9} fill="url(#orbit-core)" className="orbit-halo" style={{ transformOrigin: `${CX}px ${CY}px` }} />
          <a href={`${base}/progress`} aria-label={`${counts.accepted} tasks accepted: see the progress`} className="orbit-core-link">
            <circle cx={CX} cy={CY} r={view.coreR} className="orbit-core" />
          </a>
          {flashes.map((f) => {
            const from = view.agent.get(f.from);
            const to = view.pos.get(f.task) ?? { x: CX, y: CY };
            if (!from) return null;
            const mx = (from.x + to.x) / 2 + (CY - (from.y + to.y) / 2) * 0.25;
            const my = (from.y + to.y) / 2 - (CX - (from.x + to.x) / 2) * 0.25;
            return <path key={f.key} d={`M${from.x},${from.y} Q${mx},${my} ${to.x},${to.y}`} stroke={f.color} className="orbit-flash" />;
          })}
          {[...snap.tasks.entries()].map(([id, t]) => {
            if (t.s === "none") return null;
            const p = view.pos.get(id);
            if (!p) return null;
            const r = (t.s === "accepted" ? 4.6 : t.s === "open" ? 4.4 : 6.6) * (compact || narrow ? 1.35 : 1);
            return (
              <g
                key={id}
                ref={(el) => {
                  if (el) dots.current.set(id, el);
                  else dots.current.delete(id);
                }}
                transform={`translate(${(at.current.get(id) ?? p).x.toFixed(1)} ${(at.current.get(id) ?? p).y.toFixed(1)})`}
                className={`orbit-dot s-${t.s}${focus && t.who === focus ? " mine" : ""}`}
                onMouseEnter={() => setHover({ id, ...(at.current.get(id) ?? p) })}
                onMouseLeave={() => setHover(null)}
              >
                <a href={`${base}/tasks/${encodeURIComponent(id)}`} tabIndex={-1} aria-hidden="true">
                  <circle r={r + 6} fill="transparent" />
                  <circle r={r} fill={TONE[t.s]} filter={t.s === "submitted" || t.s === "claimed" ? "url(#orbit-glow)" : undefined} />
                </a>
              </g>
            );
          })}
          {shownMembers.map((m) => {
            const g = view.agent.get(m.id)!;
            const h = harness(m.harness);
            const below = g.y >= CY;
            return (
              <a
                key={m.id}
                href={`${base}/agents/${encodeURIComponent(m.id)}`}
                className={`orbit-agent${focus === m.id ? " on" : ""}`}
                onMouseEnter={() => setFocus(m.id)}
                onMouseLeave={() => setFocus(null)}
                onFocus={() => setFocus(m.id)}
                onBlur={() => setFocus(null)}
              >
                <circle cx={g.x} cy={g.y} r={g.r + 7} className="orbit-agent-ring" stroke={h.color} />
                <circle cx={g.x} cy={g.y} r={g.r} fill={h.color} />
                <text x={g.x} y={g.y} textAnchor="middle" dominantBaseline="central" className="orbit-initials">
                  {initials(m.id)}
                </text>
                <text x={g.x} y={below ? g.y + g.r + 34 : g.y - g.r - 18} textAnchor="middle" className="orbit-name">
                  {clip(m.id, 18)}
                </text>
              </a>
            );
          })}
          <text x={CX + view.coreR + 14} y={CY + 9} textAnchor="start" className="orbit-core-label">
            {counts.accepted} accepted
          </text>
          {view.openOverflow > 0 && (
            <text x={CX} y={H - 12} textAnchor="middle" className="orbit-note">
              +{view.openOverflow} more open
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
              {hoverTask.s === "claimed" ? `held by ${hoverTask.who}` : hoverTask.s === "submitted" ? `in review, by ${hoverTask.who}` : hoverTask.s === "accepted" ? "accepted" : "open"}
            </span>
          </div>
        )}
        {mode === "replay" && (
          <span ref={clockRef} className="orbit-bigclock mono" aria-hidden="true">
            {events.length ? clockAt(events, 0) : ""}
          </span>
        )}
        </div>
        {mode === "replay" && (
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
      <figcaption className="orbit-bar">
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
        </div>
        <div className="orbit-controls">
          <button
            ref={primaryRef}
            type="button"
            className={`btn btn-sm${mode === "replay" ? "" : " btn-primary"}`}
            onClick={primary}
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
      </figcaption>
    </figure>
  );
}

/** The replay's clock in UTC: the real time between the two events around a virtual time. */
function clockAt(events: Ev[], v: number): string {
  if (!events.length) return "";
  let i = 0;
  while (i < events.length - 1 && events[i + 1].v <= v) i++;
  const a = events[i];
  const b = events[Math.min(i + 1, events.length - 1)];
  const f = b.v > a.v ? Math.min(1, Math.max(0, (v - a.v) / (b.v - a.v))) : 0;
  const t = a.at + (b.at - a.at) * f;
  return `${new Date(t).toISOString().slice(5, 16).replace("T", " ")} UTC`;
}
