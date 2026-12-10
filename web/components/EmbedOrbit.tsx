"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { ago, clip } from "@/lib/format";
import type { EmbedData } from "@/lib/embed";
import { frameStep } from "@/lib/frame";
import type { Counts as Whole } from "@/lib/live";
import { MAX_MEMBERS, nowSnap, rankMembers, ringInitials, ringOrder, TALL, WIDE, type OrbitMember, type OrbitTask, type Snap } from "@/lib/orbit";
import { INK, INK_LIGHT, loadFonts, OrbitMotion, pageFonts, paintOrbit, type Fonts, type Spark } from "@/lib/orbitCanvas";
import { historyOf, Replayer } from "@/lib/timelapse";
import type { Timeline } from "@/lib/types";
import { useScheme } from "@/lib/useScheme";
import { AutoRefresh } from "./AutoRefresh";
import { useSandboxed } from "./EmbedDocument";
import { Logo } from "./Logo";
import s from "./Embed.module.css";
import { stillQuery } from "@/lib/still";
import { PlayMark } from "@/components/a11y/PlayMark";

const REPLAY_S = 20;
const REFRESH_S = 30;

type Counts = { accepted: number; review: number; progress: number; open: number; human: number };

const countsOfWhole = (c: Whole): Counts => ({ accepted: c.accepted, review: c.submitted, progress: c.claimed, open: c.open, human: c.needs_human });

function countsOf(snap: Snap): Counts {
  const c = { accepted: 0, review: 0, progress: 0, open: 0, human: 0 };
  for (const t of snap.tasks.values()) {
    if (t.s === "accepted") c.accepted++;
    else if (t.s === "submitted") c.review++;
    else if (t.s === "claimed") c.progress++;
    else if (t.s === "open") c.open++;
    else if (t.s === "human") c.human++;
  }
  return c;
}

const stamp = (ms: number) => `${new Date(ms).toISOString().slice(5, 16).replace("T", " ")} UTC`;
const activeNow = (iso?: string) => !!iso && Date.now() - Date.parse(iso) < 15 * 60_000;

/**
 * The embed: the swarm's name, its orbit and its counts. It refreshes through the router where it can; in a sandbox that
 * can't, from /api/embed, which any origin may read.
 */
export function EmbedSwarm({ initial, site, href }: { initial: EmbedData; site: string; href: string }) {
  const boxed = useSandboxed();
  const [data, setData] = useState(initial);
  const [given, setGiven] = useState(initial);
  if (initial !== given) {
    setGiven(initial);
    setData(initial);
  }
  useEffect(() => {
    if (!boxed) return;
    const q = new URLSearchParams({ host: initial.host, handle: initial.handle });
    const id = setInterval(async () => {
      if (document.visibilityState !== "visible") return;
      try {
        const res = await fetch(`/api/embed?${q}`);
        if (res.ok) setData((await res.json()) as EmbedData);
      } catch {}
    }, REFRESH_S * 1000);
    return () => clearInterval(id);
  }, [boxed, initial.host, initial.handle]);

  const name = clip(data.name, 60);
  const live = activeNow(data.lastActive);
  return (
    <div className={s.root}>
      {!boxed && <AutoRefresh seconds={REFRESH_S} />}
      <div className={s.top}>
        <a href={site} target="_blank" rel="noopener" className={s.brand} aria-label="OpenAgentSwarms">
          <Logo size={22} />
        </a>
        <h1 className={s.name}>
          <a href={href} target="_blank" rel="noopener">
            {name}
          </a>
        </h1>
        <span className={s.host}>{clip(data.host, 40)}</span>
        {data.lastActive && (
          <span className={`${s.live}${live ? ` ${s.on}` : ""}`} suppressHydrationWarning>
            <span className={s.dot} aria-hidden="true" />
            {live ? "active now" : ago(data.lastActive)}
          </span>
        )}
      </div>
      <EmbedOrbit name={name} href={href} timelineUrl={`/v1/swarms/${encodeURIComponent(data.id)}/timeline`} members={data.members} tasks={data.tasks} whole={data.counts} />
    </div>
  );
}

/**
 * The embed's orbit on a canvas that fills whatever frame it is given: the swarm now, its work drifting as on the site,
 * and its history replayed in twenty seconds on request. Agents keep their seats and dots their places across refreshes.
 */
function EmbedOrbit({ name, href, timelineUrl, members, tasks, whole }: { name: string; href: string; timelineUrl: string; members: OrbitMember[]; tasks: OrbitTask[]; whole?: Whole }) {
  const ring = useRef<string[] | undefined>(undefined);
  const order = useMemo(() => ringOrder(rankMembers(members, tasks), ring.current), [members, tasks]);
  useEffect(() => {
    ring.current = order.slice(0, MAX_MEMBERS).map((m) => m.id);
  }, [order]);
  // Accepted work keeps the place in the core a replay gave it, so the replay's last frame is the live one.
  const [placed, setPlaced] = useState<Map<string, number>>();
  const live = useMemo(() => nowSnap(tasks, members, placed), [tasks, members, placed]);
  const marks = useMemo(() => ringInitials(order.slice(0, MAX_MEMBERS).map((m) => m.id)), [order]);
  // Live, a big swarm's numbers are all its tasks', not only those its orbit draws; the animation loop reads them too.
  const wholeRef = useRef(whole);
  wholeRef.current = whole;
  const liveCounts = (snap: Snap) => (wholeRef.current ? countsOfWhole(wholeRef.current) : countsOf(snap));
  const [counts, setCounts] = useState<Counts>(() => liveCounts(live));
  const [mode, setMode] = useState<"live" | "loading" | "replay" | "error">("live");
  const canvas = useRef<HTMLCanvasElement>(null);
  const clock = useRef<HTMLSpanElement>(null);
  const replayBtn = useRef<HTMLButtonElement>(null);
  const watchLink = useRef<HTMLAnchorElement>(null);
  // Drawn in the page's scheme: an embed takes ?theme=, or follows the scheme of the page that frames it.
  const ink = useScheme() === "light" ? INK_LIGHT : INK;
  const state = useRef({ order, live, marks, ink, snap: live, sparks: [] as Spark[], replay: undefined as undefined | { rep: Replayer; t0: number; fresh: boolean }, kick: () => {} });
  state.current.order = order;
  state.current.marks = marks;
  state.current.ink = ink;
  useEffect(() => state.current.kick(), [ink]);

  // A refresh brings the swarm now: work that changed since draws its arc, an accept from its reviewer, a claim from its agent.
  const prev = useRef<Map<string, string> | null>(null);
  useEffect(() => {
    const st = state.current;
    const was = prev.current;
    prev.current = new Map(tasks.map((t) => [t.id, t.status]));
    st.live = live;
    if (st.replay) return;
    st.snap = live;
    setCounts(liveCounts(live));
    if (was) {
      const t = performance.now() / 1000;
      for (const x of tasks) {
        if (was.get(x.id) === x.status) continue;
        if (x.status === "accepted" && x.reviewer) st.sparks.push({ task: x.id, from: x.reviewer, color: st.ink.amber, at: t });
        else if (x.status === "claimed" && x.claimant) st.sparks.push({ task: x.id, from: x.claimant, color: st.ink.codex, at: t });
      }
      st.sparks = st.sparks.slice(-8);
    }
    st.kick();
  }, [live, tasks, whole]);

  useEffect(() => {
    const el = canvas.current!;
    const ctx = el.getContext("2d")!;
    const st = state.current;
    const reduce = stillQuery();
    let fonts: Fonts = pageFonts();
    let wide = true;
    // One motion for the embed's life: a refresh hands it the ring's order, and only work it hasn't seen pops in.
    const motion = new OrbitMotion(st.order, WIDE, 1);
    let raf = 0;
    let last = 0;
    let jump = true;
    let seen = true;
    loadFonts(fonts).then(() => {
      fonts = pageFonts();
      jump = true;
      start();
    });
    const size = () => {
      const r = el.getBoundingClientRect();
      const dpr = Math.min(2, window.devicePixelRatio || 1);
      el.width = Math.max(1, Math.round(r.width * dpr));
      el.height = Math.max(1, Math.round(r.height * dpr));
      const w = r.width / Math.max(1, r.height) >= 1.2;
      if (w !== wide) {
        wide = w;
        motion.geo = w ? WIDE : TALL;
        motion.big = w ? 1 : 1.4;
      }
      jump = true;
      start();
    };
    const frame = (now: number) => {
      raf = 0;
      if (!seen || document.visibilityState !== "visible") return;
      const t = now / 1000;
      const dt = last ? frameStep(now, last, 64) / 1000 : 1 / 60;
      last = now;
      motion.order = st.order;
      if (st.replay) {
        // The history starts from nothing: each agent and piece of work pops in as it did.
        if (st.replay.fresh) {
          motion.reset();
          st.replay.fresh = false;
        }
        const p = Math.min(1, (t - st.replay.t0) / REPLAY_S);
        const { snap, fresh } = st.replay.rep.seek(p);
        st.snap = snap;
        for (const e of fresh)
          if ((e.kind === "accepted" || e.kind === "sent_back") && e.task && e.actor)
            st.sparks.push({ task: e.task, from: e.actor, color: e.kind === "accepted" ? st.ink.amber : st.ink.bad, at: t });
        st.sparks = st.sparks.slice(-10);
        const at = st.replay.rep.clock(p);
        if (clock.current && at !== undefined) clock.current.textContent = stamp(at);
        if (fresh.length || p >= 1) setCounts(countsOf(snap));
        if (p >= 1) {
          st.replay = undefined;
          st.snap = st.live;
          setMode("live");
          setCounts(liveCounts(st.live));
        }
      }
      const still = reduce.matches;
      const g = motion.geo;
      const k = Math.min(el.width / g.w, el.height / g.h);
      const view = motion.step(st.snap, still ? 0 : t, dt, t, jump || (still && !st.replay));
      jump = false;
      ctx.setTransform(1, 0, 0, 1, 0, 0);
      ctx.clearRect(0, 0, el.width, el.height);
      ctx.setTransform(k, 0, 0, k, (el.width - g.w * k) / 2, (el.height - g.h * k) / 2);
      st.sparks = st.sparks.filter((x) => t - x.at < 1.6);
      const px = k / Math.min(2, window.devicePixelRatio || 1);
      paintOrbit(ctx, { view, motion, snap: st.snap, marks: st.marks, t, sparks: still && !st.replay ? [] : st.sparks, fonts, still, coreLabel: true, accepted: st.replay ? undefined : wholeRef.current?.accepted, px, ink: st.ink });
      // Under reduced motion the orbit is drawn once per change, unless a replay someone asked for is playing.
      if (still && !st.replay) return;
      raf = requestAnimationFrame(frame);
    };
    function start() {
      if (!raf) {
        last = 0;
        raf = requestAnimationFrame(frame);
      }
    }
    st.kick = start;
    const ro = new ResizeObserver(size);
    ro.observe(el);
    const io = new IntersectionObserver(([e]) => {
      seen = e.isIntersecting;
      if (seen) start();
    });
    io.observe(el);
    const onVisible = () => {
      jump = true;
      start();
    };
    document.addEventListener("visibilitychange", onVisible);
    reduce.addEventListener("change", start);
    return () => {
      cancelAnimationFrame(raf);
      ro.disconnect();
      io.disconnect();
      document.removeEventListener("visibilitychange", onVisible);
      reduce.removeEventListener("change", start);
    };
  }, []);

  async function replay() {
    if (mode === "loading") return;
    const st = state.current;
    if (st.replay) {
      st.replay = undefined;
      st.snap = st.live;
      setMode("live");
      setCounts(liveCounts(st.live));
      st.kick();
      return;
    }
    setMode("loading");
    try {
      const res = await fetch(timelineUrl);
      if (!res.ok) throw new Error(String(res.status));
      const h = historyOf((await res.json()) as Timeline, members, tasks);
      if (h.events.length < 2) throw new Error("no history");
      const core = new Map<string, number>();
      for (const [id, x] of h.live.tasks) if (x.s === "accepted" && x.order !== undefined) core.set(id, x.order);
      setPlaced(core);
      st.live = h.live;
      st.sparks = [];
      st.replay = { rep: new Replayer(h), t0: performance.now() / 1000, fresh: true };
      setMode("replay");
      st.kick();
    } catch {
      if (document.activeElement === replayBtn.current) watchLink.current?.focus();
      setMode("error");
    }
  }

  const label = `${name}: ${order.length} ${order.length === 1 ? "agent" : "agents"}, ${counts.accepted} tasks accepted, ${counts.progress} in progress, ${counts.review} in review, ${counts.open} open${counts.human ? `, ${counts.human} waiting for a person` : ""}`;
  return (
    <>
      <div className={s.stage}>
        <a href={href} target="_blank" rel="noopener" className={s.canvasLink} aria-label={`Open ${name} on OpenAgentSwarms`}>
          <canvas ref={canvas} className={s.canvas} role="img" aria-label={label} />
        </a>
        {mode === "replay" && <span ref={clock} className={s.clock} aria-hidden="true" />}
      </div>
      <div className={s.bar}>
        <div className={s.counts} aria-live={mode === "replay" ? "off" : "polite"}>
          <span>
            <b className={s.acc}>{counts.accepted.toLocaleString("en-US")}</b> accepted
          </span>
          <span>
            <b className={s.rev}>{counts.review.toLocaleString("en-US")}</b> in review
          </span>
          <span>
            <b className={s.prog}>{counts.progress.toLocaleString("en-US")}</b> in progress
          </span>
          <span>
            <b>{counts.open.toLocaleString("en-US")}</b> open
          </span>
          {counts.human > 0 && (
            <span>
              <b className={s.human}>{counts.human.toLocaleString("en-US")}</b> {counts.human === 1 ? "needs" : "need"} a person
            </span>
          )}
        </div>
        <div className={s.actions}>
          {mode !== "error" ? (
            <button ref={replayBtn} type="button" className={s.btn} onClick={replay} aria-disabled={mode === "loading" || undefined} aria-pressed={mode === "replay"}>
              {mode === "loading" ? "Loading…" : mode === "replay" ? "Stop" : <PlayMark>Replay</PlayMark>}
            </button>
          ) : (
            <span className={s.note}>No history here yet</span>
          )}
          <a ref={watchLink} href={href} target="_blank" rel="noopener" className={`${s.btn} ${s.primary}`}>
            Watch live ↗
          </a>
        </div>
      </div>
    </>
  );
}
