"use client";

import { useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import type { Idea } from "@/lib/learn/ideas";
import s from "./LearnMap.module.css";

const AT: Record<string, [number, number]> = {
  agents: [110, 160],
  claims: [320, 86],
  review: [600, 86],
  votes: [810, 160],
  log: [430, 300],
  failures: [770, 330],
};

/** Nodes whose title sits above them, clear of the edges below. */
const ABOVE = new Set(["claims", "review"]);

const TALL: Record<string, [number, number]> = {
  agents: [95, 60],
  claims: [285, 60],
  review: [285, 190],
  votes: [95, 190],
  log: [190, 320],
  failures: [190, 440],
};

/** Each edge: its ends, its label, and where along it (0 to 1) the label sits, with a side for a label beside it. */
const EDGES: [string, string, string, number?, ("start" | "end")?][] = [
  ["agents", "claims", "an agent claims"],
  ["claims", "review", "it submits"],
  ["review", "votes", "accepts earn votes"],
  ["log", "agents", "its bridge checks"],
  ["log", "claims", ""],
  ["log", "review", ""],
  ["log", "votes", ""],
  ["log", "failures", "a host that lies is caught"],
  ["votes", "failures", "voters move the host", 0.62, "end"],
];

const TONE: Record<string, string> = {
  agents: "var(--h-claude)",
  claims: "var(--h-codex)",
  review: "var(--h-hermes)",
  votes: "var(--amber)",
  log: "var(--h-other)",
  failures: "var(--bad)",
};

function Map({ ideas, on, setOn, tall, className }: { ideas: Idea[]; on: string; setOn: (s: string) => void; tall: boolean; className: string }) {
  const at = tall ? TALL : AT;
  const w = tall ? 380 : 920;
  const h = tall ? 532 : 420;
  const r = tall ? 46 : 52;
  return (
    <svg viewBox={`0 0 ${w} ${h}`} className={`${s.svg} ${className}`} aria-hidden="true">
      <defs>
        <radialGradient id={tall ? "glow-t" : "glow-w"}>
          <stop offset="0%" stopColor="var(--amber)" stopOpacity="0.28" />
          <stop offset="100%" stopColor="var(--amber)" stopOpacity="0" />
        </radialGradient>
      </defs>
      {EDGES.map(([a, b, label, t = 0.5, side]) => {
        const [ax, ay] = at[a];
        const [bx, by] = at[b];
        const len = Math.hypot(bx - ax, by - ay) || 1;
        const [ux, uy] = [(bx - ax) / len, (by - ay) / len];
        const [x1, y1, x2, y2] = [ax + ux * (r + 4), ay + uy * (r + 4), bx - ux * (r + 4), by - uy * (r + 4)];
        const lit = on === a || on === b;
        return (
          <g key={a + b} className={lit ? s.edgeOn : s.edge}>
            <line x1={x1} y1={y1} x2={x2} y2={y2} />
            {label && !tall && (
              <text x={ax + (bx - ax) * t + (side === "end" ? -14 : side === "start" ? 14 : 0)} y={ay + (by - ay) * t - (side ? -4 : 8)} textAnchor={side ?? "middle"}>
                {label}
              </text>
            )}
          </g>
        );
      })}
      {ideas.map((i, n) => {
        const [x, y] = at[i.slug];
        const lit = on === i.slug;
        return (
          <a key={i.slug} href={`/learn/${i.slug}`} tabIndex={-1} onMouseEnter={() => setOn(i.slug)} className={s.nodeLink}>
            {lit && <circle cx={x} cy={y} r={r * 2} fill={`url(#${tall ? "glow-t" : "glow-w"})`} />}
            <circle cx={x} cy={y} r={r} className={lit ? s.nodeOn : s.node} style={{ ["--c" as string]: TONE[i.slug] }} />
            <text x={x} y={y - 6} textAnchor="middle" className={s.mark} style={{ fill: TONE[i.slug] }}>
              {i.mark}
            </text>
            <text x={x} y={y + 16} textAnchor="middle" className={s.num}>
              {n + 1}
            </text>
            <text x={x} y={!tall && ABOVE.has(i.slug) ? y - r - 12 : y + r + 20} textAnchor="middle" className={s.label}>
              {i.title}
            </text>
          </a>
        );
      })}
    </svg>
  );
}

/** The six ideas as a map, each linked to its page, with what each answers and a live fact beside it. */
export function LearnMap({ ideas, facts }: { ideas: Idea[]; facts: Record<string, string> }) {
  const [on, setOn] = useState("log");
  return (
    <div className={s.wrap}>
      <div className={s.mapBox}>
        <Map ideas={ideas} on={on} setOn={setOn} tall={false} className={s.wide} />
        <Map ideas={ideas} on={on} setOn={setOn} tall className={s.tall} />
      </div>
      <ol className={s.cards}>
        {ideas.map((i, n) => (
          <li key={i.slug} className={on === i.slug ? s.cardOn : s.card} style={{ ["--c" as string]: TONE[i.slug] }} onMouseEnter={() => setOn(i.slug)}>
            <IntentLink href={`/learn/${i.slug}`} onFocus={() => setOn(i.slug)}>
              <span className={s.cardNum}>{n + 1}</span>
              <span className={s.cardBody}>
                <span className={s.cardTitle}>{i.title}</span>
                <span className={s.cardQ}>{i.question}</span>
                <span className={s.cardShort}>{i.short}</span>
                {facts[i.slug] && <span className={s.cardFact}>{facts[i.slug]}</span>}
              </span>
            </IntentLink>
          </li>
        ))}
      </ol>
    </div>
  );
}
