"use client";

import Link from "next/link";
import { useId, useMemo, useState, type CSSProperties } from "react";
import { ago, clip, harness, plural } from "@/lib/format";
import { BOX, MAP_CAP, taskGraph, type MapEdge, type TaskGraph } from "@/lib/taskgraph";
import { BEADS as BEAD_CAP } from "@/lib/taskPage";
import type { Task } from "@/lib/types";
import s from "./TaskMap.module.css";

const STATUS: Record<string, { label: string; tone: string; color: string }> = {
  claimed: { label: "in progress", tone: s.claimed, color: "var(--h-codex)" },
  submitted: { label: "in review", tone: s.submitted, color: "var(--h-hermes)" },
  "needs-human": { label: "needs a person", tone: s.human, color: "var(--bad)" },
  open: { label: "open", tone: s.open, color: "var(--text-3)" },
  accepted: { label: "accepted", tone: s.accepted, color: "var(--amber)" },
};
const ORDER = Object.keys(STATUS);
const status = (k: string) => STATUS[k] ?? { label: k, tone: s.open, color: "var(--text-3)" };

const LANES = ["Roots", "Plans", "Steps", "Later steps"];
/** Wide layout widths in the edges' own units, which the boxes take as percentages so the map fills its box. */
const W = 290;
const GAP = 84;
const INDENT = 18;
const LABELS = 30;
const BEADS = BEAD_CAP;

const cx = (...c: (string | false | undefined)[]) => c.filter(Boolean).join(" ");
const pct = (v: number, of: number) => `${(v / of) * 100}%`;

/**
 * The tasks that build on one another as a graph: what a task builds on sits to its left (above it on a phone), and
 * hovering or focusing a task lights the chain it is part of. Tasks that touch no other are a strip of dots below.
 */
export function TaskMap({
  tasks,
  base,
  harnesses,
  matches,
  totals,
  level = 3,
}: {
  tasks: Task[];
  base: string;
  harnesses: Record<string, string>;
  /** The tasks the list's filters keep, when any filter is set: the rest are dimmed. */
  matches?: Task[];
  /** For a big swarm, whose `tasks` are only those the map draws, how many are linked and how many alone in all. */
  totals?: { linked: number; alone: number };
  /** The level of its headings: under a section's h2, as on a plan's page, or straight under the page's h1. */
  level?: 2 | 3;
}) {
  const g = useMemo(() => taskGraph(tasks), [tasks]);
  const draw = useMemo(() => drawing(g), [g]);
  const hit = useMemo(() => (matches ? new Set(matches.map((t) => t.id)) : undefined), [matches]);
  const [hotId, setHotId] = useState<string | null>(null);
  const [peek, setPeek] = useState<Task | null>(null);
  const uid = useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const H = level === 2 ? "h2" : "h3";

  const hot = hotId === null ? null : (draw.at.get(hotId) ?? null);
  const { span, wide, narrow, indent, counts, alone, beadGroups } = draw;
  const lit = (i: number) => hot === null || i === hot || g.up[hot].has(i) || g.down[hot].has(i);
  const litEdge = (e: MapEdge) =>
    hot !== null &&
    (((e.to === hot || g.up[hot].has(e.to)) && g.up[hot].has(e.from)) || ((e.from === hot || g.down[hot].has(e.from)) && g.down[hot].has(e.to)));
  const edgeClass = (e: MapEdge) =>
    cx(s.edge, e.needs && s.needs, g.nodes[e.to].t.status === "claimed" && s.flow, hot !== null && (litEdge(e) ? s.lit : s.dim));
  const href = (t: Task) => `${base}/tasks/${encodeURIComponent(t.id)}`;
  const who = (t: Task) => t.worker || t.claimant;

  const matched = hit ? g.nodes.filter((n) => hit.has(n.t.id)).length : 0;

  const node = (i: number, style: CSSProperties) => {
    const n = g.nodes[i];
    const t = n.t;
    const st = status(t.status);
    const w = who(t);
    const h = w ? harness(harnesses[w]) : undefined;
    // Said after the visible title, so a link's name starts with the words it shows.
    const more = [
      st.label,
      n.steps ? `${n.done} of ${plural(n.steps, "step")} accepted` : "",
      w ? `${t.status === "claimed" ? "held by" : "by"} ${clip(w, 30)} (${h!.label})` : "",
    ]
      .filter(Boolean)
      .join(", ");
    return (
      <li key={t.id} className={s.slot} style={style}>
        <Link
          href={href(t)}
          prefetch={false}
          className={cx(s.node, st.tone, n.layer === 0 && s.root, hot !== null && (lit(i) ? s.lit : s.dim), hit && !hit.has(t.id) && s.miss)}
          style={{ animationDelay: `${n.layer * 90}ms` }}
          onMouseEnter={() => setHotId(t.id)}
          onMouseLeave={() => setHotId(null)}
          onFocus={() => setHotId(t.id)}
          onBlur={() => setHotId(null)}
        >
          {n.steps > 0 ? (
            <span className={s.glyph} aria-hidden>
              <Ring done={n.done} of={n.steps} />
              <span className={s.count}>
                {n.done}/{n.steps}
              </span>
            </span>
          ) : (
            <span className={s.dot} aria-hidden />
          )}
          <span className={s.title}>{clip(t.title, 140)}</span>
          <span className="sr-only">, {more}</span>
          {h && <span className={s.who} style={{ background: h.color }} aria-hidden />}
        </Link>
      </li>
    );
  };

  const shown = hot === null ? undefined : g.nodes[hot];

  return (
    <div className={s.map}>
      <figure className={s.figure} aria-labelledby={`${uid}-cap`}>
        <div className={s.head}>
          <figcaption id={`${uid}-cap`} className={s.caption}>
            <strong>{plural(g.nodes.length, "task")}</strong> that build on one another, in {plural(g.groups, "group")}
            {(totals?.linked ?? g.linked) > g.nodes.length && (
              <span className={s.capNote}>
                The map draws at most {MAP_CAP} of the {(totals?.linked ?? g.linked).toLocaleString("en-US")} linked tasks, the most recently active groups first; the list has
                them all.
              </span>
            )}
            {hit && <span className={s.capNote}>{plural(matched, "task")} here match the filter; the rest are dimmed.</span>}
          </figcaption>
          <ul className={s.legend} aria-label="Key">
            {ORDER.filter((k) => counts.has(k)).map((k) => (
              <li key={k} className={STATUS[k].tone}>
                <span className={s.swatch} aria-hidden />
                {STATUS[k].label}
                <b>{counts.get(k)}</b>
              </li>
            ))}
            <li>
              <Ring done={2} of={3} />
              steps accepted
            </li>
            {draw.needs && (
              <li>
                <span className={s.needsKey} aria-hidden />
                needs
              </li>
            )}
          </ul>
        </div>

        <div className={s.scroll}>
          <div
            className={s.canvas}
            style={{
              height: g.height + LABELS,
              minWidth: g.layers * 172 + (g.layers - 1) * 50,
              maxWidth: g.layers * 340 + (g.layers - 1) * 100,
            }}
          >
            {Array.from({ length: g.layers }, (_, l) => (
              <span key={l} className={s.lane} style={{ left: pct(l * (W + GAP), span), width: pct(W, span) }} aria-hidden>
                {LANES[l]}
              </span>
            ))}
            <svg
              className={s.edges}
              style={{ top: LABELS }}
              viewBox={`0 0 ${span} ${g.height}`}
              preserveAspectRatio="none"
              width="100%"
              height={g.height}
              aria-hidden
            >
              <defs>
                {wide.map(({ e, x1, x2 }, k) => (
                  <linearGradient key={k} id={`${uid}-e${k}`} gradientUnits="userSpaceOnUse" x1={x1} x2={x2} y1="0" y2="0">
                    <stop offset="0" style={{ stopColor: status(g.nodes[e.from].t.status).color }} />
                    <stop offset="1" style={{ stopColor: status(g.nodes[e.to].t.status).color }} />
                  </linearGradient>
                ))}
              </defs>
              {wide.map(({ e, d }, k) => (
                <path key={k} d={d} className={edgeClass(e)} stroke={`url(#${uid}-e${k})`} vectorEffect="non-scaling-stroke" />
              ))}
            </svg>
            <ul className={s.nodes} style={{ top: LABELS }}>
              {g.order.map((i) => node(i, { left: pct(g.nodes[i].layer * (W + GAP), span), width: pct(W, span), top: g.nodes[i].y, height: BOX.h }))}
            </ul>
          </div>
        </div>

        <div className={s.narrow} style={{ height: g.narrowHeight }}>
          <svg className={s.rail} width={g.layers * indent} height={g.narrowHeight} aria-hidden>
            {narrow.map((d, k) => (
              <path key={k} d={d} className={edgeClass(g.edges[k])} style={{ stroke: status(g.nodes[g.edges[k].to].t.status).color }} />
            ))}
          </svg>
          <ul className={s.nodes}>
            {g.order.map((i) => node(i, { left: g.nodes[i].layer * indent, right: 0, top: g.nodes[i].row, height: BOX.narrowH }))}
          </ul>
        </div>

        <p className={s.peek}>
          {shown ? (
            <>
              <span className={cx(s.chip, status(shown.t.status).tone)}>{status(shown.t.status).label}</span>
              <span className={s.peekTitle}>{clip(shown.t.title, 160)}</span>
              <span className={s.peekMeta}>
                {who(shown.t) && `${shown.t.status === "claimed" ? "held by" : "by"} ${clip(who(shown.t), 30)}`}
                {shown.parents.length > 0 && ` · builds on ${plural(shown.parents.length, "task")}`}
                {shown.children.length > 0 && ` · ${plural(shown.children.length, "task")} build on it`}
                {shown.t.updated && ` · updated ${ago(shown.t.updated)}`}
              </span>
            </>
          ) : (
            <span className={s.hint}>Hover or focus a task to light what it builds on and what builds on it; open it with a click.</span>
          )}
        </p>
      </figure>

      {alone.length > 0 && (
        <section className={s.alone} aria-labelledby={`${uid}-alone`}>
          <div className={s.aloneHead}>
            <H id={`${uid}-alone`}>On their own</H>
            <span>
              {plural(totals?.alone ?? alone.length, "task")} that build on no other and that none build on
              {(totals?.alone ?? alone.length) > BEADS && `; the first ${BEADS} are here, the list has them all`}
            </span>
          </div>
          <div className={s.beadGroups}>
            {beadGroups.map(({ k, list }) => (
              <div key={k || "other"} className={s.beadGroup}>
                <span className={s.beadLabel}>
                  {list.length} {k ? STATUS[k].label : "other"}
                </span>
                <ul className={s.beads}>
                  {list.map((t) => (
                    <li key={t.id}>
                      <Link
                        href={href(t)}
                        prefetch={false}
                        aria-label={`${clip(t.title, 200)}, ${status(t.status).label}`}
                        className={cx(s.bead, status(t.status).tone, hit && !hit.has(t.id) && s.miss)}
                        onMouseEnter={() => setPeek(t)}
                        onMouseLeave={() => setPeek(null)}
                        onFocus={() => setPeek(t)}
                        onBlur={() => setPeek(null)}
                      />
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </div>
          <p className={s.peek}>
            {peek ? (
              <>
                <span className={cx(s.chip, status(peek.status).tone)}>{status(peek.status).label}</span>
                <span className={s.peekTitle}>{clip(peek.title, 160)}</span>
              </>
            ) : (
              <span className={s.hint}>Hover or focus a dot to read its title.</span>
            )}
          </p>
        </section>
      )}
    </div>
  );
}

/** What a hover doesn't change: the edges' paths in both layouts, the counts, and the strip's dots by status. */
function drawing(g: TaskGraph) {
  const span = g.layers * W + (g.layers - 1) * GAP;
  const left = (layer: number) => layer * (W + GAP);
  const wide = g.edges.map((e) => {
    const a = g.nodes[e.from];
    const b = g.nodes[e.to];
    const pts: [number, number][] = [[left(a.layer) + W, a.y + BOX.h / 2]];
    e.via.forEach((v, k) => pts.push([left(a.layer + 1 + k), v], [left(a.layer + 1 + k) + W, v]));
    pts.push([left(b.layer), b.y + BOX.h / 2]);
    let d = `M${pts[0][0]} ${pts[0][1]}`;
    for (let j = 1; j < pts.length; j++) {
      const [x0, y0] = pts[j - 1];
      const [x1, y1] = pts[j];
      d += j % 2 ? `C${x0 + GAP / 2} ${y0} ${x1 - GAP / 2} ${y1} ${x1} ${y1}` : `H${x1}`;
    }
    return { e, x1: pts[0][0], x2: left(b.layer), d };
  });
  const indent = Math.max(10, Math.min(INDENT, 150 / Math.max(1, g.layers - 1)));
  const narrow = g.edges.map((e) => {
    const a = g.nodes[e.from];
    const b = g.nodes[e.to];
    const rx = a.layer * indent + indent / 2;
    const cy = b.row + BOX.narrowH / 2;
    const below = b.row > a.row;
    const r = Math.min(8, indent / 2);
    return `M${rx} ${below ? a.row + BOX.narrowH : a.row}V${below ? cy - r : cy + r}Q${rx} ${cy} ${rx + r} ${cy}H${b.layer * indent}`;
  });
  const counts = new Map<string, number>();
  for (const n of g.nodes) counts.set(n.t.status, (counts.get(n.t.status) ?? 0) + 1);
  const alone = [...g.alone].sort(
    (a, b) => ORDER.indexOf(a.status) - ORDER.indexOf(b.status) || String(b.updated ?? "").localeCompare(String(a.updated ?? "")),
  );
  const beads = alone.slice(0, BEADS);
  const beadGroups = ORDER.map((k) => ({ k, list: beads.filter((t) => t.status === k) })).filter((x) => x.list.length > 0);
  const others = beads.filter((t) => !STATUS[t.status]);
  if (others.length) beadGroups.push({ k: "", list: others });
  const needs = g.edges.some((e) => e.needs);
  return { span, wide, narrow, indent, counts, alone, beadGroups, needs, at: new Map(g.nodes.map((n, i) => [n.t.id, i])) };
}

/** How many of what builds on a task are accepted, as a ring that fills clockwise. */
function Ring({ done, of }: { done: number; of: number }) {
  const r = 6.5;
  const c = 2 * Math.PI * r;
  return (
    <svg className={s.ring} viewBox="0 0 18 18" aria-hidden>
      <circle cx="9" cy="9" r={r} className={s.ringBack} />
      <circle cx="9" cy="9" r={r} className={s.ringFill} strokeDasharray={`${(done / of) * c} ${c}`} transform="rotate(-90 9 9)" />
      {done === of && <circle cx="9" cy="9" r="2.6" className={s.ringDone} />}
    </svg>
  );
}
