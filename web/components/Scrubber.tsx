"use client";

import { memo, useCallback, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent, type PointerEvent } from "react";
import type { Bin } from "@/lib/history";
import s from "./TimeMachine.module.css";
import { useEscape } from "./a11y/useEscape";

export type ScrubMark = { v: number; tone: string; text: string };
export type Tick = { v: number; label: string };

type Props = {
  total: number;
  v: number;
  /** The virtual time of every event, oldest first, which the arrow keys step through. */
  stops: number[];
  marks: ScrubMark[];
  ticks: Tick[];
  wave: Bin[];
  valueText: string;
  onScrub: (v: number, how: "drag" | "key" | "end") => void;
};

/** The next stop after v, or before it: a binary search of the sorted stops. */
function neighbour(stops: number[], v: number, dir: 1 | -1, fallback: number): number {
  let lo = 0;
  let hi = stops.length;
  if (dir > 0) {
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (stops[mid] <= v) lo = mid + 1;
      else hi = mid;
    }
    return lo < stops.length ? stops[lo] : fallback;
  }
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (stops[mid] < v) lo = mid + 1;
    else hi = mid;
  }
  return lo > 0 ? stops[lo - 1] : fallback;
}

/** A bar's height to a tenth of the wave's 100 units, under a pixel however tall it's drawn. */
const tenth = (n: number) => Math.round(n * 10) / 10;

const Wave = memo(function Wave({ wave }: { wave: Bin[] }) {
  const max = Math.max(1, ...wave.map((b) => b.accepted + b.other));
  const h = (n: number) => (n ? Math.max(6, Math.sqrt(n / max) * 100) : 0);
  return (
    <svg className={s.wave} viewBox={`0 0 ${wave.length} 100`} preserveAspectRatio="none" aria-hidden="true">
      {wave.map((b, i) => {
        const all = tenth(h(b.accepted + b.other));
        const acc = b.accepted ? tenth(Math.max(5, all * (b.accepted / (b.accepted + b.other)))) : 0;
        return (
          <g key={i}>
            {all > 0 && <rect className={s.waveOther} x={i + 0.14} width={0.72} y={tenth(100 - all)} height={tenth(all - acc)} />}
            {acc > 0 && <rect className={s.waveAcc} x={i + 0.14} width={0.72} y={tenth(100 - acc)} height={acc} />}
          </g>
        );
      })}
    </svg>
  );
});

/**
 * The time machine's slider: the swarm's activity along it, its story's moments marked above, the days below. Arrow
 * keys step from one event to the next, with Shift from one marked moment to the next; Page keys jump a tenth, Home
 * and End go to the start and to now. A press near a mark lands on it.
 */
export function Scrubber({ total, v, stops, marks, ticks, wave, valueText, onScrub }: Props) {
  const track = useRef<HTMLDivElement>(null);
  const dragging = useRef(false);
  const [tip, setTip] = useState<ScrubMark | null>(null);
  useEscape(!!tip, useCallback(() => setTip(null), []));
  const markStops = useMemo(() => [...new Set(marks.map((m) => m.v))].sort((a, b) => a - b), [marks]);
  const pct = total > 0 ? Math.min(100, Math.max(0, (v / total) * 100)) : 100;

  const fromX = (clientX: number) => {
    const r = track.current!.getBoundingClientRect();
    const f = Math.min(1, Math.max(0, (clientX - r.left) / Math.max(1, r.width)));
    return { v: f * total, px: f * r.width, width: r.width };
  };
  const nearMark = (px: number, width: number) => {
    let best: ScrubMark | null = null;
    let d = 8;
    for (const m of marks) {
      const dm = Math.abs((m.v / Math.max(total, 1)) * width - px);
      if (dm <= d) {
        d = dm;
        best = m;
      }
    }
    return best;
  };

  const down = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 || total <= 0) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    dragging.current = true;
    const p = fromX(e.clientX);
    const m = nearMark(p.px, p.width);
    onScrub(m ? m.v : p.v, "drag");
  };
  const move = (e: PointerEvent<HTMLDivElement>) => {
    const p = fromX(e.clientX);
    if (dragging.current) onScrub(p.v, "drag");
    else if (e.pointerType === "mouse") setTip(nearMark(p.px, p.width));
  };
  const up = (e: PointerEvent<HTMLDivElement>) => {
    if (!dragging.current) return;
    dragging.current = false;
    if (e.currentTarget.hasPointerCapture(e.pointerId)) e.currentTarget.releasePointerCapture(e.pointerId);
    onScrub(fromX(e.clientX).v, "end");
  };

  const key = (e: KeyboardEvent<HTMLDivElement>) => {
    let to: number | undefined;
    const fwd = e.key === "ArrowRight" || e.key === "ArrowUp";
    const back = e.key === "ArrowLeft" || e.key === "ArrowDown";
    if ((fwd || back) && e.shiftKey) to = neighbour(markStops, v, fwd ? 1 : -1, fwd ? total : 0);
    else if (fwd || back) to = neighbour(stops, v, fwd ? 1 : -1, fwd ? total : 0);
    else if (e.key === "PageUp") to = Math.min(total, v + total / 10);
    else if (e.key === "PageDown") to = Math.max(0, v - total / 10);
    else if (e.key === "Home") to = 0;
    else if (e.key === "End") to = total;
    if (to === undefined) return;
    e.preventDefault();
    onScrub(to, "key");
  };

  return (
    <div className={s.scrubber} style={{ "--p": `${pct}%` } as CSSProperties}>
      <div
        ref={track}
        className={s.track}
        role="slider"
        tabIndex={total > 0 ? 0 : -1}
        aria-label="Moment in the swarm's history"
        aria-valuemin={0}
        aria-valuemax={Math.round(total)}
        aria-valuenow={Math.round(v)}
        aria-valuetext={valueText}
        aria-disabled={total <= 0 || undefined}
        aria-keyshortcuts="ArrowLeft ArrowRight Shift+ArrowLeft Shift+ArrowRight Home End PageUp PageDown"
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onPointerCancel={up}
        onPointerLeave={() => setTip(null)}
        onKeyDown={key}
      >
        <div className={s.waveBox}>
          <Wave wave={wave} />
          <div className={s.wavePlayed} aria-hidden="true">
            <Wave wave={wave} />
          </div>
        </div>
        <div className={s.marks} aria-hidden="true">
          {marks.map((m, i) => (
            <i key={i} className={tip === m ? s.markOn : undefined} style={{ left: `${(m.v / Math.max(total, 1)) * 100}%`, background: m.tone }} />
          ))}
        </div>
        <div className={s.rail} aria-hidden="true">
          <div className={s.railFill} />
          <div className={s.thumb} />
        </div>
        {tip && (
          <div className={s.markTip} style={{ left: `${Math.min(88, Math.max(12, (tip.v / Math.max(total, 1)) * 100))}%` }} aria-hidden="true">
            {tip.text}
          </div>
        )}
      </div>
      <div className={s.ticks} aria-hidden="true">
        {ticks.map((t, i) => (
          <span key={i} className={t.v > total * 0.9 ? s.late : t.v < total * 0.06 ? s.early : undefined} style={{ left: `${(t.v / Math.max(total, 1)) * 100}%` }}>
            {t.label}
          </span>
        ))}
        <span className={s.nowTick}>now</span>
      </div>
    </div>
  );
}
