"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useCallback, useEffect, useMemo, useRef, useState, type PointerEvent } from "react";
import { clip, harness } from "@/lib/format";
import {
  authorsOf,
  bisectOrder,
  bytes,
  FILE_BUDGET,
  frameAt,
  frameBudget,
  layoutOf,
  palette,
  placeFrame,
  sampleSteps,
  TOP,
  unionOf,
  type Frame,
  type GFile,
  type Layout,
} from "@/lib/growth";
import { headAt, whenLabel, type HMember, type Step } from "@/lib/history";
import type { Scheme } from "@/lib/theme";
import type { RepoMap } from "@/lib/types";
import { useScheme } from "@/lib/useScheme";
import s from "./CodeGrowth.module.css";
import { isStill } from "@/lib/still";
import { useEscape } from "./a11y/useEscape";
import { PlayMark } from "@/components/a11y/PlayMark";

type Props = {
  swarm: string;
  repo: string;
  base: string;
  /** The repository's accepted changes by the time each was accepted. */
  steps: Step[];
  head: string;
  members: HMember[];
  titles?: Map<string, string>;
  /** The moment to show, driven by another scrubber; undefined is now. Ignored when standalone. */
  at?: number;
  /** Play the growth on its own, with its own controls, as the code page does. */
  standalone?: boolean;
  /** Called once a standalone player is up, its play button focused. */
  onShown?: () => void;
};

const TWEEN_MS = 650;
const PARALLEL = 4;
const STEP_MS = 900;
/** Maps read for single moments in one visit, and the file entries they may hold between them. */
const EXACT_MAPS = 60;
const EXACT_FILES = FILE_BUDGET;
/** A map that couldn't be read is tried again this many times, a little later each time. */
const RETRIES = 2;

type RGB = [number, number, number];
type Tile = { x: number; y: number; w: number; h: number; c: RGB; a: number };
type FileTile = Tile & { name: string; f: GFile };
type DirTile = Tile & { name: string };
type Drawn = { files: Map<string, FileTile>; dirs: Map<string, DirTile> };

const ease = (t: number) => 1 - Math.pow(1 - t, 3);
const lerp = (a: number, b: number, t: number) => a + (b - a) * t;
const rgbOf = (c: string): RGB => {
  const m = /rgb\((\d+), (\d+), (\d+)\)/.exec(c);
  return m ? [+m[1], +m[2], +m[3]] : [122, 134, 152];
};
const NONE: RGB = [85, 96, 111];
const DIR: RGB = [46, 58, 75];
const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** The harness colours as the stylesheet sets them, for a canvas that can't read CSS variables. */
function tokenColor(h?: string): string {
  const v = harness(h).color.match(/var\((--[\w-]+)\)/)?.[1];
  return (v && getComputedStyle(document.documentElement).getPropertyValue(v).trim()) || "#6aa8ff";
}

/** What the canvas draws around and over the tiles, in the page's scheme: the folders' ground, edge and names, each
 * file's edge, and how much of its agent's colour a file shows: in light, whose harness colours are deep, a lighter
 * tone of it, as the code map shows it, that the names read on. */
type Ink = { dirFill: string; dirStroke: string; dirText: string; edge: string; fileAlpha: number };
function inkOf(scheme: Scheme): Ink {
  const css = getComputedStyle(document.documentElement);
  const v = (name: string) => css.getPropertyValue(name).trim();
  return {
    dirFill: scheme === "light" ? "rgba(15,22,32,0.03)" : "rgba(255,255,255,0.025)",
    dirStroke: v("--line-2"),
    dirText: v("--text-2"),
    edge: v("--ink-1"),
    fileAlpha: scheme === "light" ? 0.6 : 0.86,
  };
}

/** A frame's tiles with their colours, for drawing and for tweening from. */
function tilesOf(layout: Layout, colours: Map<string, RGB>): Drawn {
  const files = new Map<string, FileTile>();
  const dirs = new Map<string, DirTile>();
  for (const [p, b] of layout.files) files.set(p, { x: b.x, y: b.y, w: b.w, h: b.h, a: 1, c: b.f.author ? (colours.get(b.f.author) ?? NONE) : NONE, name: b.name, f: b.f });
  for (const [p, b] of layout.dirs) dirs.set(p, { x: b.x, y: b.y, w: b.w, h: b.h, a: 1, c: DIR, name: b.name });
  return { files, dirs };
}

/** Tiles part of the way from a to b: a new file grows from its place's corner, a new folder fades in; gone ones go back. */
function between<T extends Tile>(a: Map<string, T>, b: Map<string, T>, t: number, unborn: (r: T) => T): Map<string, T> {
  const out = new Map<string, T>();
  const mixed = (from: T, to: T): T => ({
    ...to,
    x: lerp(from.x, to.x, t),
    y: lerp(from.y, to.y, t),
    w: lerp(from.w, to.w, t),
    h: lerp(from.h, to.h, t),
    a: lerp(from.a, to.a, t),
    c: [0, 1, 2].map((i) => Math.round(lerp(from.c[i], to.c[i], t))) as RGB,
  });
  for (const [k, to] of b) out.set(k, mixed(a.get(k) ?? unborn(to), to));
  if (t < 1) for (const [k, from] of a) if (!b.has(k)) out.set(k, mixed(from, unborn(from)));
  return out;
}
const unbornFile = (r: FileTile): FileTile => ({ ...r, w: 0, h: 0 });
const unbornDir = (r: DirTile): DirTile => ({ ...r, a: 0 });

/**
 * The code growing: the repository's treemap at a sample of its accepted changes, coloured by the agent whose change
 * last touched each file. Every file keeps one place, so the map fills up as changes land. It reads the maps only once
 * it is on screen, the head first, and draws on a canvas, so thousands of files move smoothly.
 */
export function CodeGrowth({ swarm, repo, base, steps, head, members, titles, at, standalone, onShown }: Props) {
  const router = useRouter();
  const box = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const playBtn = useRef<HTMLButtonElement>(null);
  const [seen, setSeen] = useState(false);
  const [frames, setFrames] = useState<Map<string, Frame>>(new Map());
  const [plan, setPlan] = useState<{ planned: number; settled: number; failed: string[] }>({ planned: 0, settled: 0, failed: [] });
  const [problem, setProblem] = useState<"" | "old" | "error">("");
  const [size, setSize] = useState({ w: 0, h: 0 });
  const [tip, setTip] = useState<{ x: number; y: number; f: GFile; below: boolean } | null>(null);
  useEscape(!!tip, useCallback(() => setTip(null), []));
  const [k, setK] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [retry, setRetry] = useState(0);
  const [attempt, setAttempt] = useState(0);
  const reduce = useRef(false);
  const framesRef = useRef(frames);
  framesRef.current = frames;
  const loading = useRef(new Set<string>());
  const failures = useRef(new Map<string, number>());
  const exactUse = useRef({ maps: 0, files: 0 });

  const mapUrl = (ref: string) => `/v1/swarms/${encodeURIComponent(swarm)}/repos/${encodeURIComponent(repo)}/map?slim=1&ref=${encodeURIComponent(ref)}`;
  const headStep = useMemo<Step>(() => steps.find((x) => x.head === head) ?? { head, at: Infinity }, [steps, head]);

  /** The map at a change's head, or why not: an index that answers another head can't read past commits. */
  const readMap = async (step: Step, signal?: AbortSignal): Promise<RepoMap> => {
    loading.current.add(step.head);
    try {
      const res = await fetch(mapUrl(step.head), { signal });
      if (!res.ok) throw new Error(String(res.status));
      const m = (await res.json()) as RepoMap;
      if (m.head !== step.head) throw new Error("old");
      return m;
    } finally {
      loading.current.delete(step.head);
    }
  };
  const keep = (step: Step, m: RepoMap, exact?: boolean) => setFrames((f) => new Map(f).set(step.head, { step, files: m.files, exact }));
  const failed = (head: string) => {
    const n = (failures.current.get(head) ?? 0) + 1;
    failures.current.set(head, n);
    setTimeout(() => setRetry((x) => x + 1), n <= RETRIES ? 2000 * n * n : 0);
  };

  useEffect(() => {
    reduce.current = isStill();
    const el = box.current;
    if (!el) return;
    const io = new IntersectionObserver(([e]) => e.isIntersecting && setSeen(true), { rootMargin: "300px" });
    io.observe(el);
    const ro = new ResizeObserver(([e]) => {
      const w = Math.round(e.contentRect.width);
      setSize({ w, h: Math.round(w < 620 ? w * 1.05 : w * 0.46) });
    });
    ro.observe(el);
    if (standalone) {
      playBtn.current?.focus();
      onShown?.();
    }
    return () => {
      io.disconnect();
      ro.disconnect();
    };
  }, []);

  // The head first, which says how big the repository is; then a sample of its changes, spread over its history, planned
  // once per visit (a later head is read as an exact moment). A sample that can't be read is left out, the rest still come.
  useEffect(() => {
    if (!seen) return;
    const ac = new AbortController();
    (async () => {
      const had = framesRef.current.get(headStep.head);
      let first: RepoMap | undefined = had && { head: headStep.head, files: had.files };
      for (let tries = 0; !first; tries++) {
        try {
          first = await readMap(headStep, ac.signal);
        } catch (e) {
          if (ac.signal.aborted) return;
          if ((e as Error).message === "old") return setProblem("old");
          if (tries >= RETRIES) return setProblem("error");
          await wait(1500 * (tries + 1));
        }
      }
      keep(headStep, first);
      const todo = bisectOrder(sampleSteps(steps, frameBudget(first.files.length, steps.length))).filter((x) => x.head !== headStep.head);
      setPlan({ planned: todo.length + 1, settled: 1, failed: [] });
      let i = 0;
      await Promise.all(
        Array.from({ length: PARALLEL }, async () => {
          while (i < todo.length && !ac.signal.aborted) {
            const step = todo[i++];
            if (framesRef.current.has(step.head)) {
              setPlan((p) => ({ ...p, settled: p.settled + 1 }));
              continue;
            }
            try {
              keep(step, await readMap(step, ac.signal));
              setPlan((p) => ({ ...p, settled: p.settled + 1 }));
            } catch (e) {
              if (ac.signal.aborted) return;
              if ((e as Error).message === "old") {
                ac.abort();
                return setProblem("old");
              }
              setPlan((p) => ({ ...p, settled: p.settled + 1, failed: [...p.failed, step.head] }));
            }
          }
        }),
      );
    })();
    return () => ac.abort();
  }, [seen, swarm, repo, attempt]);

  // A head that couldn't be read is tried again when a refresh names another.
  const problemRef = useRef(problem);
  problemRef.current = problem;
  useEffect(() => {
    if (problemRef.current !== "error") return;
    setProblem("");
    setAttempt((x) => x + 1);
  }, [head]);

  // The map at exactly the change the moment shows, read once the moment rests (at once for now, as after a refresh
  // that brings a new head), so this agrees with the commit named beside it.
  const exact = standalone ? undefined : at === undefined ? headStep : headAt(steps, at).step;
  const budgetLeft = exactUse.current.maps < EXACT_MAPS && exactUse.current.files < EXACT_FILES;
  const given = !!exact && (failures.current.get(exact.head) ?? 0) > RETRIES;
  useEffect(() => {
    if (!seen || problem || !exact || plan.planned === 0) return;
    if (framesRef.current.has(exact.head) || loading.current.has(exact.head) || !budgetLeft || given) return;
    const t = setTimeout(async () => {
      exactUse.current.maps++;
      try {
        const m = await readMap(exact);
        exactUse.current.files += m.files.length;
        keep(exact, m, true);
      } catch (e) {
        if ((e as Error).message === "old") setProblem("old");
        else failed(exact.head);
      }
    }, at === undefined ? 0 : 400);
    return () => clearTimeout(t);
  }, [exact, seen, problem, plan.planned, retry, budgetLeft, given, at]);

  const list = useMemo(() => [...frames.values()].sort((a, b) => a.step.at - b.step.at), [frames]);
  const shown = useMemo(() => list.filter((f) => !f.exact), [list]);
  const scheme = useScheme();
  const colours = useMemo(() => {
    const harnessOf = new Map(members.map((m) => [m.id, m.harness]));
    const latest = frames.get(head) ?? list[list.length - 1];
    const ranked = latest ? authorsOf(latest.files).map((a) => a.id) : [];
    const known = new Set(ranked);
    for (const f of list)
      for (const a of authorsOf(f.files))
        if (!known.has(a.id)) {
          known.add(a.id);
          ranked.push(a.id);
        }
    const quiet = ranked.length ? getComputedStyle(document.documentElement).getPropertyValue("--quiet").trim() : "";
    const p = palette(ranked.map((id) => ({ id, harness: harnessOf.get(id) })), tokenColor, quiet || undefined);
    return new Map([...p].map(([id, c]) => [id, rgbOf(c)]));
    // tokenColor reads the scheme's harness colours.
  }, [frames, list, head, members, scheme]);

  // Standalone, it steps through the sampled frames; driven, it shows the frame at the moment.
  useEffect(() => {
    if (!standalone || !playing) return;
    if (k >= shown.length - 1) {
      setPlaying(false);
      return;
    }
    const t = setTimeout(() => setK((x) => Math.min(shown.length - 1, x + 1)), reduce.current ? STEP_MS * 1.5 : STEP_MS);
    return () => clearTimeout(t);
  }, [standalone, playing, k, shown.length]);
  const loaded = plan.planned > 0 && plan.settled >= plan.planned;
  useEffect(() => {
    if (standalone && loaded && !reduce.current) {
      setK(0);
      setPlaying(true);
    }
  }, [standalone, loaded]);

  const frame = standalone
    ? shown[Math.min(k, shown.length - 1)]
    : exact && frames.has(exact.head)
      ? frames.get(exact.head)
      : at === undefined
        ? list[list.length - 1]
        : frameAt(list, at);
  const union = useMemo(() => unionOf(list), [list]);
  const map = useMemo(() => (size.w ? layoutOf(union, { x: 0, y: 0, w: size.w, h: size.h }) : undefined), [union, size]);
  const target = useMemo(() => (map ? tilesOf(placeFrame(frame, map), colours) : undefined), [frame, map, colours]);

  // The tween: from whatever is drawn now to the target, eased, on the canvas; at once under reduced motion, and when
  // the targets come faster than a tween, as while the reader drags.
  const drawn = useRef<Drawn>({ files: new Map(), dirs: new Map() });
  const lastTarget = useRef(0);
  const mono = useRef("");
  useEffect(() => {
    const cv = canvas.current;
    if (!cv || !target) return;
    const dpr = Math.min(2, window.devicePixelRatio || 1);
    if (cv.width !== size.w * dpr || cv.height !== size.h * dpr) {
      cv.width = size.w * dpr;
      cv.height = size.h * dpr;
    }
    const ctx = cv.getContext("2d");
    if (!ctx) return;
    mono.current ||= getComputedStyle(document.documentElement).getPropertyValue("--font-mono").trim() || "ui-monospace, monospace";
    const font = mono.current;
    const ink = inkOf(scheme);
    const from = drawn.current;
    const t0 = performance.now();
    const rushed = t0 - lastTarget.current < TWEEN_MS;
    lastTarget.current = t0;
    const dur = reduce.current || rushed || (from.files.size === 0 && from.dirs.size === 0) ? 0 : TWEEN_MS;
    let raf = 0;
    const frameFn = (now: number) => {
      const t = dur ? Math.min(1, (now - t0) / dur) : 1;
      const e = ease(t);
      const cur: Drawn = t >= 1 ? target : { files: between(from.files, target.files, e, unbornFile), dirs: between(from.dirs, target.dirs, e, unbornDir) };
      drawn.current = cur;
      paint(ctx, cur, size.w, size.h, dpr, font, ink);
      if (t < 1) raf = requestAnimationFrame(frameFn);
    };
    raf = requestAnimationFrame(frameFn);
    return () => cancelAnimationFrame(raf);
  }, [target, size, scheme]);

  const hit = (e: PointerEvent<HTMLCanvasElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const x = e.clientX - r.left;
    const y = e.clientY - r.top;
    for (const t of drawn.current.files.values()) if (x >= t.x && x < t.x + t.w && y >= t.y && y < t.y + t.h) return { t, x, y };
    return undefined;
  };
  const onMove = (e: PointerEvent<HTMLCanvasElement>) => {
    const h = hit(e);
    e.currentTarget.style.cursor = h ? "pointer" : "default";
    if (!h) return setTip(null);
    setTip({ x: Math.min(Math.max(h.x, 120), size.w - 120), y: h.y < 90 ? h.t.y + h.t.h : h.t.y, f: h.t.f, below: h.y < 90 });
  };
  const onClick = (e: PointerEvent<HTMLCanvasElement>) => {
    const h = hit(e);
    if (h && frame) router.push(`${base}/code/${encodeURIComponent(repo)}/${encodeURIComponent(frame.step.head)}/${h.t.f.path.split("/").map(encodeURIComponent).join("/")}`);
  };

  const files = frame?.files ?? [];
  const totalBytes = files.reduce((n, f) => n + f.size, 0);
  const authors = authorsOf(files);
  const idx = frame ? steps.findIndex((x) => x.head === frame.step.head) : -1;
  const when = frame && Number.isFinite(frame.step.at) ? whenLabel(frame.step.at) : undefined;
  const near = !standalone && !!exact && !!frame && frame.step.head !== exact.head;
  const reading = near && budgetLeft && !given;
  const label = frame
    ? `Treemap of ${repo} at commit ${frame.step.head.slice(0, 7)}: ${files.length} files, ${bytes(totalBytes)}, each file in the place it has once the repository is grown, filled by its bytes then and coloured by the agent whose accepted change last touched it`
    : exact
      ? `Treemap of ${repo}: the map at this change isn't read`
      : `Treemap of ${repo}: no change accepted yet`;
  const canPlay = shown.length > 1;
  const unread = plan.failed.filter((h) => !frames.has(h)).length;

  return (
    <div className={`${s.growth}${standalone ? ` card ${s.alone}` : ""}`}>
      <div className={s.head}>
        <div>
          <h3 className={s.title}>
            Watch the code grow
            {standalone && (
              <Link prefetch={false} href={`${base}/history`} className={s.travel}>
                travel through the whole history →
              </Link>
            )}
          </h3>
          <p className={s.sum}>
            {problem === "old"
              ? "The index serving this page can't read the code at past commits yet."
              : problem === "error"
                ? "The index couldn't read this repository's map just now."
                : frame
                  ? `${files.length.toLocaleString("en-US")} ${files.length === 1 ? "file" : "files"} · ${bytes(totalBytes)} · ${authors.length} ${authors.length === 1 ? "agent" : "agents"}${idx >= 0 ? ` · change ${idx + 1} of ${steps.length}` : ""}${when ? ` · ${when.day} ${when.time} UTC` : ""}`
                  : seen && plan.planned === 0
                    ? "Reading the maps…"
                    : exact && seen
                      ? given
                        ? "The index couldn't read the map at this change."
                        : "Reading the map at this change…"
                      : at !== undefined && list.length > 0
                        ? "Nothing accepted yet at this moment."
                        : " "}
            {near && !problem && <span className={s.near}>{reading ? " · the nearest snapshot, reading this moment's…" : " · the nearest snapshot"}</span>}
            {unread > 0 && !problem && <span className={s.near}> · {unread === 1 ? "one past map" : `${unread} past maps`} couldn&apos;t be read</span>}
            {problem === "error" && (
              <button
                type="button"
                className={s.again}
                onClick={() => {
                  setProblem("");
                  setAttempt((x) => x + 1);
                }}
              >
                Try again
              </button>
            )}
          </p>
        </div>
        {standalone && (
          <div className={s.player}>
            <button
              ref={playBtn}
              type="button"
              className={`btn btn-sm btn-primary ${s.play}`}
              aria-disabled={!canPlay || undefined}
              onClick={() => {
                if (!canPlay) return;
                if (k >= shown.length - 1) {
                  setK(0);
                  setPlaying(true);
                } else setPlaying((p) => !p);
              }}
            >
              {!canPlay ? (problem ? <PlayMark>Play</PlayMark> : "Reading…") : playing ? "Pause" : k >= shown.length - 1 ? <PlayMark>Again</PlayMark> : <PlayMark>Play</PlayMark>}
            </button>
            {canPlay && (
              <input
                type="range"
                min={0}
                max={shown.length - 1}
                value={Math.min(k, shown.length - 1)}
                onChange={(e) => {
                  setPlaying(false);
                  setK(Number(e.target.value));
                }}
                aria-label="Which accepted change the map shows"
                aria-valuetext={frame && when ? `change ${idx + 1} of ${steps.length}, ${when.day} ${when.time} UTC` : undefined}
              />
            )}
          </div>
        )}
      </div>
      <div ref={box} className={s.canvasBox} onPointerLeave={() => setTip(null)}>
        <canvas ref={canvas} className={s.canvas} style={size.w ? { width: size.w, height: size.h } : undefined} role="img" aria-label={label} onPointerMove={onMove} onClick={onClick} />
        {plan.planned > 0 && plan.settled < plan.planned && !problem && (
          <div className={s.progress} aria-hidden="true">
            <i style={{ width: `${(100 * plan.settled) / plan.planned}%` }} />
          </div>
        )}
        {tip && (
          <div className={`orbit-tip map-tip${tip.below ? " below" : ""}`} style={{ left: tip.x, top: tip.y }}>
            <b className="mono">{clip(tip.f.path, 70)}</b>
            <span>{bytes(tip.f.size)}</span>
            {tip.f.author ? (
              <span>
                last changed by <b style={{ color: `rgb(${(colours.get(tip.f.author) ?? NONE).join(",")})` }}>{tip.f.author}</b>
                {tip.f.task && titles?.get(tip.f.task) ? `: ${clip(titles.get(tip.f.task), 70)}` : ""}
              </span>
            ) : (
              <span>no accepted change found for it</span>
            )}
          </div>
        )}
      </div>
      {authors.length > 0 && (
        <ul className={s.legend} aria-label="Agents by the bytes they last changed at this commit">
          {authors.slice(0, TOP).map((a) => (
            <li key={a.id}>
              <i style={{ background: `rgb(${(colours.get(a.id) ?? NONE).join(",")})` }} aria-hidden="true" />
              {clip(a.id, 28)}
              <span>{Math.round((100 * a.size) / Math.max(totalBytes, 1))}%</span>
            </li>
          ))}
          {authors.length > TOP && <li className={s.rest}>and {authors.length - TOP} more</li>}
        </ul>
      )}
    </div>
  );
}

/** Draws the tiles, those of one colour in one path, so thousands of files cost a few fills. */
function paint(ctx: CanvasRenderingContext2D, d: Drawn, w: number, h: number, dpr: number, mono: string, ink: Ink) {
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, w, h);
  ctx.lineWidth = 1;
  ctx.font = `600 11px ${mono}`;
  for (const t of d.dirs.values()) {
    if (t.w < 1 || t.h < 1 || t.a <= 0.01) continue;
    ctx.globalAlpha = t.a;
    ctx.fillStyle = ink.dirFill;
    ctx.strokeStyle = ink.dirStroke;
    ctx.beginPath();
    ctx.roundRect(t.x + 0.5, t.y + 0.5, Math.max(t.w - 1, 0), Math.max(t.h - 1, 0), 3);
    ctx.fill();
    ctx.stroke();
    const chars = Math.floor((t.w - 12) / 6.6);
    if (t.h > 34 && t.w > 50 && chars > 2) {
      ctx.fillStyle = ink.dirText;
      ctx.fillText(clip(t.name + "/", chars), t.x + 6, t.y + 13);
    }
  }
  ctx.globalAlpha = 1;
  const byColour = new Map<string, FileTile[]>();
  for (const t of d.files.values()) {
    if (t.w < 0.5 || t.h < 0.5) continue;
    const k = `rgba(${t.c[0]},${t.c[1]},${t.c[2]},${ink.fileAlpha})`;
    const list = byColour.get(k);
    if (list) list.push(t);
    else byColour.set(k, [t]);
  }
  ctx.strokeStyle = ink.edge;
  for (const [colour, list] of byColour) {
    ctx.fillStyle = colour;
    ctx.beginPath();
    for (const t of list) ctx.roundRect(t.x + 1, t.y + 1, Math.max(t.w - 2, 0.5), Math.max(t.h - 2, 0.5), 2);
    ctx.fill();
    ctx.stroke();
  }
  ctx.fillStyle = "#0b0f14";
  for (const t of d.files.values()) {
    const chars = Math.floor((t.w - 10) / 6.6);
    if (t.w <= 40 || t.h <= 20 || chars <= 3) continue;
    ctx.fillText(clip(t.name, chars), t.x + 5, t.y + 15);
    const sz = bytes(t.f.size);
    if (t.h > 36 && t.w >= sz.length * 6.6 + 10) {
      ctx.font = `500 11px ${mono}`;
      ctx.fillText(sz, t.x + 5, t.y + 29);
      ctx.font = `600 11px ${mono}`;
    }
  }
}
