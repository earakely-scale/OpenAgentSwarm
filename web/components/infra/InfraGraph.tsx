"use client";

import { useId, useState } from "react";
import { around, refOf, tallGraph, wideGraph, type GNode, type Graph, type NodeKind } from "@/lib/infra/graph";
import type { InfraHost, Part } from "@/lib/infra/model";
import s from "./Infra.module.css";

/** The shape that tells a node's kind at a glance, beside its tone's colour. */
export function Glyph({ kind, x, y }: { kind: NodeKind; x: number; y: number }) {
  if (kind === "host") return <rect x={x - 5} y={y - 5} width={10} height={10} rx={2.5} className={s.glyph} />;
  if (kind === "witness") return <path d={`M${x},${y - 6} L${x + 6},${y} L${x},${y + 6} L${x - 6},${y} z`} className={s.glyph} />;
  if (kind === "standby")
    return (
      <g className={s.glyph}>
        <rect x={x - 6} y={y - 6} width={8} height={8} rx={1.5} />
        <rect x={x - 2} y={y - 2} width={8} height={8} rx={1.5} />
      </g>
    );
  if (kind === "relay") return <path d={`M${x - 5},${y - 5} L${x + 6},${y} L${x - 5},${y + 5} z`} className={s.glyph} />;
  if (kind === "more") return <circle cx={x} cy={y} r={4.5} className={`${s.glyph} ${s.hollow}`} />;
  return <circle cx={x} cy={y} r={5} className={s.glyph} />;
}

function path(from: GNode, to: GNode, tall: boolean) {
  if (tall) {
    const [x1, y1, x2, y2] = [from.x + from.w / 2, from.y + from.h, to.x + to.w / 2, to.y];
    const dy = Math.max(18, (y2 - y1) / 2);
    return `M${x1},${y1} C${x1},${y1 + dy} ${x2},${y2 - dy} ${x2},${y2}`;
  }
  const [x1, y1, x2, y2] = [from.x + from.w, from.y + from.h / 2, to.x, to.y + to.h / 2];
  const dx = (x2 - x1) / 2;
  return `M${x1},${y1} C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}`;
}

const KIND_WORD: Record<NodeKind, string> = { host: "Host", swarm: "Swarm", more: "More swarms", witness: "Witness", standby: "Standby", relay: "Relay" };

/** A node's link named by its kind and the words it shows, whole. */
const nameOf = (n: GNode) => `${KIND_WORD[n.kind]} ${n.label}, ${n.sub}`;

/** Width over which a node's words fade out at its right edge when they run that far. */
const FADE = 22;

/**
 * One layout of the graph. A node holds its label and words whole, so its link's name says what it shows, and a mask
 * fades out what runs past its box rather than cutting it off.
 */
function Diagram({ g, tall, hot, setHot, lit, className, uid }: { g: Graph; tall: boolean; hot?: string; setHot: (k?: string) => void; lit?: Set<string>; className: string; uid: string }) {
  const by = new Map(g.nodes.map((n) => [n.key, n]));
  const near = hot ? around(g, hot) : undefined;
  const dim = (x: { key: string; ref?: string }) => (near ? !near.has(x.key) : lit ? !lit.has(refOf(x)) : false);
  return (
    <svg viewBox={`0 0 ${g.W} ${g.H}`} className={`${s.graphSvg} ${className}`} style={{ aspectRatio: `${g.W} / ${g.H}` }} role="group" aria-label={tall ? "The graph, tier by tier" : "The graph, column by column"}>
      <defs>
        <linearGradient id={`${uid}-fade`}>
          <stop offset="0" stopColor="#fff" />
          <stop offset="1" stopColor="#000" />
        </linearGradient>
        {g.nodes.map((n, i) => (
          <mask key={n.key} id={`${uid}-${i}`} maskUnits="userSpaceOnUse" x={n.x} y={n.y} width={n.w} height={n.h}>
            <rect x={n.x} y={n.y} width={n.w - FADE - 10} height={n.h} fill="#fff" />
            <rect x={n.x + n.w - FADE - 10} y={n.y} width={FADE} height={n.h} fill={`url(#${uid}-fade)`} />
          </mask>
        ))}
      </defs>
      {g.lanes.map((l) => (
        <text key={`${l.label} ${l.y}`} x={l.x} y={l.y} className={s.lane} aria-hidden="true">
          {l.label}
        </text>
      ))}
      <g aria-hidden="true">
        {g.edges.map((e) => {
          const a = by.get(e.from);
          const b = by.get(e.to);
          if (!a || !b) return null;
          const d = path(a, b, tall);
          return (
            <g key={e.key} className={`${s.edge} ${s[e.tone]}${dim(e) ? ` ${s.dim}` : ""}${near?.has(e.key) ? ` ${s.hot}` : ""}`}>
              <path d={d} className={s.edgeLine} />
              {(e.tone === "ok" || e.tone === "warn") && <path d={d} className={s.edgeFlow} />}
            </g>
          );
        })}
      </g>
      {g.nodes.map((n, i) => (
        <a
          key={n.key}
          href={n.href}
          aria-label={nameOf(n)}
          className={`${s.node} ${s[n.tone]}${n.kind === "host" || n.kind === "more" ? ` ${s[n.kind]}` : ""}${dim(n) ? ` ${s.dim}` : ""}`}
          onMouseEnter={() => setHot(n.key)}
          onMouseLeave={() => setHot(undefined)}
          onFocus={() => setHot(n.key)}
          onBlur={() => setHot(undefined)}
        >
          <rect x={n.x} y={n.y} width={n.w} height={n.h} rx={11} className={s.nodeBox} />
          <rect x={n.x} y={n.y + 10} width={3} height={n.h - 20} rx={1.5} className={s.nodeBar} />
          <Glyph kind={n.kind} x={n.x + 17} y={n.y + n.h / 2 - 7} />
          <g mask={`url(#${uid}-${i})`}>
            <text x={n.x + 30} y={n.y + n.h / 2 - 3} className={s.nodeLabel}>
              {`${n.label} `}
            </text>
            <text x={n.x + 14} y={n.y + n.h / 2 + 14} className={s.nodeSub}>
              {n.sub}
            </text>
          </g>
        </a>
      ))}
    </svg>
  );
}

/**
 * The graph, wide on a desktop and in tiers on a phone: each node a link to where it's told in full, and a node under
 * the pointer or the keyboard lights what it's tied to. A filter dims what it doesn't name.
 */
export function InfraGraph({ hosts, parts, lit, words }: { hosts: InfraHost[]; parts: Part[]; lit?: Set<string>; words: string }) {
  const [hot, setHot] = useState<string>();
  const id = useId();
  const uid = id.replace(/[^\w-]/g, "");
  const wide = wideGraph(hosts, parts);
  const tall = tallGraph(hosts, parts);
  return (
    <figure className={`card ${s.graph}`} aria-labelledby={id}>
      <Diagram g={wide} tall={false} hot={hot} setHot={setHot} lit={lit} className={s.wide} uid={`${uid}w`} />
      <Diagram g={tall} tall hot={hot} setHot={setHot} lit={lit} className={s.tall} uid={`${uid}t`} />
      <figcaption id={id} className={s.graphCaption}>
        <span>{words}</span> <span className={s.faintText}>Each one links to where it&apos;s told in full; the tables below list every tie.</span>
      </figcaption>
      <ul className={s.legend} aria-label="Key">
        {(
          [
            ["ok", "working"],
            ["warn", "needs a look"],
            ["bad", "failing"],
            ["none", "not checked or none named"],
          ] as const
        ).map(([t, w]) => (
          <li key={t} className={s[t]}>
            <i className={s.keyTone} aria-hidden="true" />
            {w}
          </li>
        ))}
        {(
          [
            ["host", "host"],
            ["swarm", "swarm"],
            ["witness", "witness"],
            ["standby", "standby"],
            ["relay", "relay"],
          ] as const
        ).map(([k, w]) => (
          <li key={k} className={s.plain}>
            <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
              <Glyph kind={k} x={8} y={8} />
            </svg>
            {w}
          </li>
        ))}
      </ul>
    </figure>
  );
}
