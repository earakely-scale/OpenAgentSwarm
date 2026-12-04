"use client";

import { useEffect, useMemo, useState } from "react";
import { clock } from "@/lib/learn/when";
import s from "./Learn.module.css";

const MIN = 60_000;

type Props = { actor: string; claimed: string; renewals: string[]; ended: string; leaseMin: number };

/** The lease left at each minute: a full lease from the claim and from each renewal, until the work is submitted. */
function series(p: Props, renew: boolean) {
  const c = Date.parse(p.claimed);
  const rs = renew ? p.renewals.map((r) => Date.parse(r)) : [];
  const end = renew ? Date.parse(p.ended) : c + p.leaseMin * MIN;
  const t0 = c - 2 * MIN;
  const t1 = end + 5 * MIN;
  const pts: { t: number; left: number; open: boolean }[] = [];
  for (let t = t0; t <= t1; t += MIN / 2) {
    if (t < c) {
      pts.push({ t, left: 0, open: true });
      continue;
    }
    const last = Math.max(c, ...rs.filter((r) => r <= t));
    const left = last + p.leaseMin * MIN - t;
    pts.push({ t, left: renew && t > end ? 0 : Math.max(0, left), open: !renew && left < 0 });
  }
  return { pts, t0, t1, c, end, rs };
}

function Chart({ p, renew, at, w, h, className }: { p: Props; renew: boolean; at: number; w: number; h: number; className: string }) {
  const { pts, t0, t1, c, end, rs } = series(p, renew);
  const L = p.leaseMin * MIN;
  const pad = { l: 44, r: 16, t: 40, b: 46 };
  const X = (t: number) => pad.l + ((t - t0) / (t1 - t0)) * (w - pad.l - pad.r);
  const Y = (left: number) => pad.t + (1 - left / L) * (h - pad.t - pad.b);
  const area = `M${X(c)},${Y(0)} ` + pts.filter((q) => q.t >= c && (renew ? q.t <= end : q.left > 0 || q.t <= c + L)).map((q) => `L${X(q.t)},${Y(q.left)}`).join(" ") + ` L${X(renew ? end : c + L)},${Y(0)} Z`;
  const cur = pts.reduce((a, q) => (Math.abs(q.t - at) < Math.abs(a.t - at) ? q : a), pts[0]);
  const hours: number[] = [];
  const step = (t1 - t0) / MIN > 120 ? 30 * MIN : 15 * MIN;
  for (let t = Math.ceil(t0 / step) * step; t <= t1; t += step) hours.push(t);
  return (
    <svg viewBox={`0 0 ${w} ${h}`} className={`${s.svg} ${className}`} aria-hidden="true">
      <text x={pad.l} y={14} className={s.cap}>
        lease left
      </text>
      {[0, 0.5, 1].map((f) => (
        <g key={f}>
          <line x1={pad.l} x2={w - pad.r} y1={Y(L * f)} y2={Y(L * f)} stroke="var(--line)" strokeDasharray={f === 0.5 ? "4 4" : undefined} />
          <text x={pad.l - 8} y={Y(L * f) + 4} textAnchor="end" className={s.mono}>
            {Math.round(p.leaseMin * f)}m
          </text>
        </g>
      ))}
      <text x={w - pad.r} y={14} textAnchor="end" className={s.mono} fill="var(--text-3)">
        - - - half the lease: the bridge renews below it
      </text>
      <path d={area} fill="color-mix(in srgb, var(--h-codex) 22%, transparent)" stroke="var(--h-codex)" strokeWidth={1.8} strokeLinejoin="round" />
      {rs.map((r) => (
        <path key={r} d={`M${X(r)},${Y(0) + 6} l-5,8 h10 z`} fill="var(--h-codex)" />
      ))}
      <line x1={X(c)} x2={X(c)} y1={pad.t - 6} y2={Y(0) + 4} stroke="var(--text-3)" />
      <text x={X(c)} y={pad.t - 10} textAnchor="middle" className={s.mono}>
        claim
      </text>
      {renew ? (
        <g>
          <line x1={X(end)} x2={X(end)} y1={pad.t - 6} y2={Y(0) + 4} stroke="var(--h-hermes)" strokeWidth={2} />
          <text x={X(end)} y={pad.t - 10} textAnchor="end" className={s.mono} fill="var(--h-hermes)">
            submitted
          </text>
        </g>
      ) : (
        <g>
          <circle cx={X(c + L)} cy={Y(0)} r={6} fill="var(--bad)" />
          <text x={X(c + L) + 9} y={Y(0) - 10} className={s.mono} fill="var(--bad)">
            ran out: the next tick reopens it
          </text>
        </g>
      )}
      {hours.map((t) => (
        <text key={t} x={X(t)} y={h - 22} textAnchor="middle" className={s.mono}>
          {clock(new Date(t).toISOString()).replace(" UTC", "")}
        </text>
      ))}
      <text x={w - pad.r} y={h - 6} textAnchor="end" className={s.cap}>
        time, UTC
      </text>
      <line x1={X(cur.t)} x2={X(cur.t)} y1={pad.t - 8} y2={Y(0)} stroke="var(--amber)" strokeWidth={1.5} />
      <circle cx={X(cur.t)} cy={Y(cur.left)} r={5} fill="var(--amber)" />
    </svg>
  );
}

/** A real claim's lease, minute by minute: drained, renewed by its bridge, until the work was submitted. */
export function LeaseGauge(p: Props) {
  const [renew, setRenew] = useState(true);
  const { t0, t1, c, end } = useMemo(() => series(p, renew), [p, renew]);
  const [at, setAt] = useState(c + 20 * MIN);
  const [playing, setPlaying] = useState(false);
  const [wasPlaying, setWasPlaying] = useState(false);
  const [wasRenew, setWasRenew] = useState(true);
  const [said, setSaid] = useState("");
  const total = Math.round((t1 - t0) / MIN);
  const v = Math.max(0, Math.min(total, Math.round((at - t0) / MIN)));
  useEffect(() => {
    if (!playing) return;
    if (v >= total) {
      setPlaying(false);
      return;
    }
    const id = setTimeout(() => setAt(t0 + (v + 1) * MIN), 70);
    return () => clearTimeout(id);
  }, [playing, v, total, t0]);
  const { pts } = series(p, renew);
  const cur = pts.reduce((a, q) => (Math.abs(q.t - at) < Math.abs(a.t - at) ? q : a), pts[0]);
  const renewedBy = p.renewals.filter((r) => Date.parse(r) <= cur.t).length;
  const state =
    cur.t < c
      ? "open: nobody holds it yet"
      : renew && cur.t > end
        ? `submitted: ${p.actor}'s work waits for a review, and the lease no longer matters`
        : cur.open
          ? `open again: ${p.actor}'s lease ran out, and any member may claim it`
          : `claimed by ${p.actor}: ${Math.round(cur.left / MIN)} min of lease left${renew && renewedBy ? `, renewed ${renewedBy} time${renewedBy === 1 ? "" : "s"} so far` : ""}`;
  const line = `${clock(new Date(cur.t).toISOString())} · ${state}`;
  // Playing moves the caption every 70 ms: a screen reader hears where it stopped, not every minute on the way.
  if (wasPlaying !== playing || wasRenew !== renew) {
    setWasPlaying(playing);
    setWasRenew(renew);
    setSaid(playing ? "" : line);
  }
  return (
    <div>
      <div className={s.controls}>
        <button type="button" className={`${s.btn} ${s.btnBad}`} aria-pressed={!renew} onClick={() => setRenew(!renew)}>
          {renew ? "Stop the renewals" : "Renewals stopped"}
        </button>
        <button
          type="button"
          className={s.btn}
          aria-pressed={playing}
          onClick={() => {
            if (v >= total) setAt(t0);
            setPlaying(!playing);
          }}
        >
          {playing ? "Pause" : "Play"}
        </button>
      </div>
      <div style={{ marginTop: 8 }}>
        <Chart p={p} renew={renew} at={at} w={900} h={250} className={s.wide} />
        <Chart p={p} renew={renew} at={at} w={380} h={240} className={s.tall} />
      </div>
      <label className={s.srOnly} htmlFor="lease-scrub">
        Time
      </label>
      <input
        id="lease-scrub"
        className={s.range}
        type="range"
        min={0}
        max={total}
        value={v}
        aria-valuetext={`${clock(new Date(cur.t).toISOString())}: ${state}`}
        onChange={(e) => {
          setPlaying(false);
          setAt(t0 + Number(e.target.value) * MIN);
        }}
      />
      <p className={s.caption}>
        <b>{clock(new Date(cur.t).toISOString())}</b> · {state}
      </p>
      <p className={s.srOnly} role="status">
        {said}
      </p>
    </div>
  );
}
