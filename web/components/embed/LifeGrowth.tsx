"use client";

import { useEffect, useId, useRef, useState } from "react";
import { harness } from "@/lib/format";
import s from "./Life.module.css";

/** One change to the file, as the embed draws it: its lines after it, unread for a step whose text the index didn't give. */
export type GrowthStep = { sha: string; subject: string; author?: string; harness?: string; task?: string; when?: string; lines?: number };

const W = 600;
const H = 180;
const PAD = { x: 10, top: 14, bottom: 8 };
const STEP_MS = 700;

const day = (iso?: string) => {
  const t = Date.parse(iso ?? "");
  return Number.isNaN(t) ? "" : new Date(t).toUTCString().slice(5, 11).replace(/^0/, "");
};

/**
 * A file's lines after each of its changes, as bars in their workers' colours joined at their tops, with a button that
 * plays them in order, a change at a time, and a slider to pick one: what each changed, who made it and its task, said
 * beneath. Played, it starts from the first change; left alone, it shows them all and the latest.
 */
export function LifeGrowth({ steps, taskBase, agentBase }: { steps: GrowthStep[]; taskBase: string; agentBase: string }) {
  const n = steps.length;
  const [at, setAt] = useState(n - 1);
  const [playing, setPlaying] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const id = useId();
  const top = Math.max(1, ...steps.map((x) => x.lines ?? 0));
  const slot = (W - 2 * PAD.x) / Math.max(1, n);
  const bw = Math.max(3, Math.min(34, slot * 0.66));
  const x = (i: number) => PAD.x + slot * (i + 0.5);
  const y = (k: number) => H - PAD.bottom - (k / top) * (H - PAD.top - PAD.bottom);

  useEffect(() => {
    if (!playing) return;
    if (at >= n - 1) {
      setPlaying(false);
      return;
    }
    timer.current = setTimeout(() => setAt((a) => a + 1), STEP_MS);
    return () => clearTimeout(timer.current);
  }, [playing, at, n]);

  const play = () => {
    if (playing) return setPlaying(false);
    if (at >= n - 1) setAt(0);
    setPlaying(true);
  };

  const cur = steps[at];
  const prev = at > 0 ? steps[at - 1]?.lines : 0;
  const delta = cur?.lines !== undefined && prev !== undefined ? cur.lines - prev : undefined;
  const line = steps
    .slice(0, at + 1)
    .map((st, i) => (st.lines === undefined ? "" : `${x(i).toFixed(1)},${y(st.lines).toFixed(1)}`))
    .filter(Boolean)
    .join(" ");
  const first = steps.find((st) => st.lines !== undefined)?.lines;
  const last = [...steps].reverse().find((st) => st.lines !== undefined)?.lines;

  return (
    <div className={s.growth}>
      <svg
        className={s.chart}
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={`Its lines after each of its ${n} changes${first !== undefined && last !== undefined ? `, from ${first.toLocaleString("en-US")} to ${last.toLocaleString("en-US")}` : ""}`}
      >
        {[1, 2, 3].map((g) => (
          <line key={g} x1={PAD.x} x2={W - PAD.x} y1={PAD.top + ((H - PAD.top - PAD.bottom) * g) / 4} y2={PAD.top + ((H - PAD.top - PAD.bottom) * g) / 4} className={s.grid} />
        ))}
        {steps.map((st, i) => {
          const shown = i <= at;
          const yy = st.lines === undefined ? H - PAD.bottom - 3 : y(st.lines);
          return (
            <rect
              key={st.sha}
              x={x(i) - bw / 2}
              y={shown ? yy : H - PAD.bottom}
              width={bw}
              height={shown ? Math.max(2, H - PAD.bottom - yy) : 0}
              rx={Math.min(3, bw / 3)}
              className={`${s.bar}${i === at ? ` ${s.now}` : ""}${st.lines === undefined ? ` ${s.stub}` : ""}`}
              style={{ fill: st.lines === undefined ? "var(--line-2)" : harness(st.harness).color }}
            />
          );
        })}
        {line && <polyline points={line} className={s.line} />}
        <line x1={PAD.x} x2={W - PAD.x} y1={H - PAD.bottom} y2={H - PAD.bottom} className={s.base} />
      </svg>
      <div className={s.controls}>
        <button type="button" className={s.play} onClick={play} aria-pressed={playing} aria-label={playing ? "Pause its life" : "Play its life"}>
          {playing ? (
            <svg width="14" height="14" viewBox="0 0 14 14" aria-hidden="true">
              <rect x="3" y="2" width="3" height="10" rx="1" fill="currentColor" />
              <rect x="8" y="2" width="3" height="10" rx="1" fill="currentColor" />
            </svg>
          ) : (
            <svg width="14" height="14" viewBox="0 0 14 14" aria-hidden="true">
              <path d="M4 2.2v9.6a.6.6 0 0 0 .9.5l7.6-4.8a.6.6 0 0 0 0-1L4.9 1.7a.6.6 0 0 0-.9.5Z" fill="currentColor" />
            </svg>
          )}
          <span>{playing ? "Pause" : at >= n - 1 && n > 1 ? "Play its life" : "Play on"}</span>
        </button>
        <label className={s.scrub} htmlFor={id}>
          <span className={s.sr}>Change</span>
          <input
            id={id}
            type="range"
            min={0}
            max={Math.max(0, n - 1)}
            value={at}
            onChange={(e) => {
              setPlaying(false);
              setAt(Number(e.target.value));
            }}
            aria-valuetext={`Change ${at + 1} of ${n}${cur?.subject ? `: ${cur.subject}` : ""}`}
          />
        </label>
        <span className={s.count}>
          {at + 1}/{n}
        </span>
      </div>
      {cur && (
        <p className={s.caption} aria-live={playing ? "off" : "polite"}>
          <span className={s.when}>{day(cur.when)}</span>
          {cur.lines !== undefined && (
            <span className={s.lines}>
              {cur.lines.toLocaleString("en-US")} lines
              {delta !== undefined && delta !== 0 && <span className={delta > 0 ? s.add : s.del}> {delta > 0 ? `+${delta}` : `−${-delta}`}</span>}
            </span>
          )}
          {cur.task ? (
            <a href={taskBase + encodeURIComponent(cur.task)} target="_blank" rel="noopener" className={s.subject}>
              {cur.subject}
            </a>
          ) : (
            <span className={s.subject}>{cur.subject}</span>
          )}
          {cur.author && (
            <a href={agentBase + encodeURIComponent(cur.author)} target="_blank" rel="noopener" className={s.by}>
              <i style={{ background: harness(cur.harness).color }} aria-hidden="true" />
              <bdi>{cur.author}</bdi>
            </a>
          )}
        </p>
      )}
    </div>
  );
}
