"use client";

import { IntentLink } from "./IntentLink";
import { useEffect, useMemo, useRef, useState } from "react";
import { importGraph, tree, treemap, type MapFile, type Tile } from "@/lib/codemap";
import { clip, harness } from "@/lib/format";

type Props = {
  repo: string;
  /** The code page of the repository's head; a file's page is this and its path. */
  base: string;
  agentBase: string;
  files: MapFile[];
  members: { id: string; harness?: string }[];
  titles: Record<string, string>;
  truncated?: boolean;
  /** For a folder with more files than the map draws: how many it has in all, and their bytes. */
  whole?: { files: number; bytes: number };
  /** Draw the Lean import graph too: at the repository's root, where every module's file is in the map. */
  imports?: boolean;
};

const KINDS: [RegExp, string, string][] = [
  [/\.lean$/, "Lean", "#f5b83d"],
  [/\.(md|markdown|txt|rst)$/i, "Docs", "#8fb8ff"],
  [/\.(py|ipynb)$/, "Python", "#4fd18b"],
  [/\.(ts|tsx|js|jsx|mjs|cjs)$/, "TypeScript, JavaScript", "#3ec7b6"],
  [/\.(go|rs|c|h|cc|cpp|hpp|java|kt|swift)$/, "Go, Rust, C", "#b48cff"],
  [/\.(json|toml|ya?ml|lock|ini|cfg)$|(^|\/)lakefile|lean-toolchain$/, "Config", "#ff9f7a"],
];
const OTHER = "#7a8698";
const NONE = "#55606f";

function kindOf(path: string) {
  for (const [re, label, color] of KINDS) if (re.test(path)) return { label, color };
  return { label: "Other", color: OTHER };
}

function bytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** A name cut in its middle, which keeps both ends of names that share a start. */
function middle(s: string, n: number) {
  if (s.length <= n) return s;
  const head = Math.ceil((n - 1) / 2);
  return `${s.slice(0, head)}…${s.slice(s.length - (n - 1 - head))}`;
}

const href = (base: string, path: string) => `${base}/${path.split("/").map(encodeURIComponent).join("/")}`;

/** Agents the legend names; the rest share a quieter shade of their harness's colour. */
const TOP = 8;
const OTHERS = "\u0000others";
const NONE_KEY = "\u0000none";

/** Each author a colour: their harness's, lighter or darker for each further member of it among the first TOP. */
function palette(authors: { id: string; harness?: string }[]) {
  const seen = new Map<string, number>();
  const out = new Map<string, string>();
  const shade = [0, 30, -28, 52, -46, 66];
  for (const a of authors) {
    const h = a.harness ?? "";
    const i = seen.get(h) ?? 0;
    seen.set(h, i + 1);
    const c = harness(a.harness).color;
    if (out.size >= TOP) {
      out.set(a.id, `color-mix(in srgb, ${c} 38%, var(--quiet))`);
      continue;
    }
    const s = shade[i % shade.length];
    out.set(a.id, s === 0 ? c : `color-mix(in srgb, ${c} ${100 - Math.abs(s)}%, ${s > 0 ? "#ffffff" : "#000000"})`);
  }
  return out;
}

export function CodeMap({ repo, base, agentBase, files, members, titles, truncated, whole, imports = true }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const [narrow, setNarrow] = useState(false);
  const [width, setWidth] = useState(1000);
  const [view, setView] = useState<"files" | "imports">("files");
  const [colour, setColour] = useState<"agent" | "kind">("agent");
  const [focus, setFocus] = useState<string | null>(null);
  const [tip, setTip] = useState<{ x: number; y: number; f: MapFile; below: boolean } | null>(null);
  const [hot, setHot] = useState<string | null>(null);

  useEffect(() => {
    if (!tip) return;
    const k = (e: KeyboardEvent) => e.key === "Escape" && setTip(null);
    document.addEventListener("keydown", k);
    return () => document.removeEventListener("keydown", k);
  }, [tip]);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => {
      setNarrow(e.contentRect.width < 620);
      setWidth(Math.max(300, Math.round(e.contentRect.width)));
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const total = useMemo(() => files.reduce((s, f) => s + f.size, 0), [files]);
  const authors = useMemo(() => {
    const by = new Map<string, number>();
    for (const f of files) if (f.author) by.set(f.author, (by.get(f.author) ?? 0) + f.size);
    const harnessOf = new Map(members.map((m) => [m.id, m.harness]));
    return [...by.entries()].sort((a, b) => b[1] - a[1]).map(([id, size]) => ({ id, size, harness: harnessOf.get(id) }));
  }, [files, members]);
  const colours = useMemo(() => palette(authors), [authors]);
  const kinds = useMemo(() => {
    const by = new Map<string, { label: string; color: string; size: number; n: number }>();
    for (const f of files) {
      const k = kindOf(f.path);
      const e = by.get(k.label) ?? { ...k, size: 0, n: 0 };
      e.size += f.size;
      e.n++;
      by.set(k.label, e);
    }
    return [...by.values()].sort((a, b) => b.size - a.size);
  }, [files]);
  const uncredited = useMemo(() => files.filter((f) => !f.author).reduce((s, f) => s + f.size, 0), [files]);

  // On a phone a unit is a pixel, so labels draw at their size; the stylesheet reserves these proportions before hydration.
  const W = narrow ? width : 1000;
  const H = narrow ? Math.round(W * (imports ? 1.27 : 0.93)) : imports ? 520 : 380;
  const tiles = useMemo(() => treemap(tree(files), { x: 0, y: 0, w: W, h: H }), [files, W, H]);
  const graph = useMemo(() => (imports ? importGraph(files) : { nodes: [], edges: [], layers: 0, total: 0 }), [files, imports]);
  const top = useMemo(() => new Set(authors.slice(0, TOP).map((a) => a.id)), [authors]);
  const rest = authors.slice(TOP);
  const restSize = rest.reduce((n, a) => n + a.size, 0);
  const hasGraph = graph.nodes.length > 0;

  const fill = (f: MapFile) => (colour === "kind" ? kindOf(f.path).color : f.author ? colours.get(f.author) ?? OTHER : NONE);
  const lit = (f: MapFile) => {
    if (!focus) return true;
    if (colour === "kind") return kindOf(f.path).label === focus;
    if (focus === OTHERS) return !!f.author && !top.has(f.author);
    if (focus === NONE_KEY) return !f.author;
    return f.author === focus;
  };

  const show = (e: React.PointerEvent | React.FocusEvent, f: MapFile) => {
    const host = box.current?.getBoundingClientRect();
    const r = (e.currentTarget as Element).getBoundingClientRect();
    if (!host) return;
    const x = Math.min(Math.max(r.left + r.width / 2 - host.left, 120), host.width - 120);
    const top = r.top - host.top;
    setTip({ x, y: top < 90 ? r.bottom - host.top : top, f, below: top < 90 });
  };

  const credited = files.length - files.filter((f) => !f.author).length;
  const libs = graph.nodes
    .filter((n) => n.library)
    .sort((a, b) => b.uses - a.uses)
    .map((n) => n.label);

  return (
    <section className="card code-map" aria-label={`Map of ${repo}`}>
      <div className="map-head">
        <div>
          <h2 className="card-title">Map of {repo}</h2>
          <p className="faint map-sum">
            {(whole?.files ?? files.length).toLocaleString("en-US")} {(whole?.files ?? files.length) === 1 ? "file" : "files"} · {bytes(whole?.bytes ?? total)}
            {authors.length > 0 && (
              <>
                {" "}· written by {authors.length} {authors.length === 1 ? "agent" : "agents"}
              </>
            )}
            {hasGraph && libs.length > 0 && (
              <>
                {" "}· builds on {libs.length > 2 ? `${libs.slice(0, 2).join(", ")} and ${libs.length - 2} more ${libs.length - 2 === 1 ? "library" : "libraries"}` : libs.join(" and ")}
              </>
            )}
            {truncated ? " · the largest repositories show only their first files" : ""}
            {whole ? ` · the map draws ${files.length.toLocaleString("en-US")} of them: the largest, and those its imports link` : ""}
          </p>
        </div>
        <div className="map-controls">
          {hasGraph && (
            <div className="seg-tabs" role="group" aria-label="Map view">
              <button aria-pressed={view === "files"} onClick={() => setView("files")}>
                Files
              </button>
              <button aria-pressed={view === "imports"} onClick={() => setView("imports")}>
                Imports
              </button>
            </div>
          )}
          {view === "files" && (
            <div className="seg-tabs" role="group" aria-label="Colour by">
              <button
                aria-pressed={colour === "agent"}
                onClick={() => {
                  setColour("agent");
                  setFocus(null);
                }}
              >
                By agent
              </button>
              <button
                aria-pressed={colour === "kind"}
                onClick={() => {
                  setColour("kind");
                  setFocus(null);
                }}
              >
                By kind
              </button>
            </div>
          )}
        </div>
      </div>

      <div
        className={`map-canvas${view === "imports" ? " wide" : imports ? " tree" : " tree folder"}`}
        ref={box}
        onPointerLeave={() => setTip(null)}
      >
        {view === "files" ? (
          <>
          <p className="sr-only">{`Treemap of ${repo}: each file a tile sized by its bytes, coloured by ${colour === "agent" ? "the agent whose accepted change last touched it" : "its kind"}`}</p>
          <svg viewBox={`0 0 ${W} ${H}`} className="map-svg" data-colour={colour} aria-hidden="true">
            {tiles.map((t, i) => (t.dir ? <DirTile key={`d${i}`} t={t} base={base} /> : null))}
            {tiles.map((t, i) =>
              t.file ? (
                <FileTile
                  key={`f${i}`}
                  i={i}
                  t={t}
                  base={base}
                  color={fill(t.file)}
                  dim={!lit(t.file)}
                  onShow={show}
                />
              ) : null,
            )}
          </svg>
          </>
        ) : (
          <Imports graph={graph} base={base} colours={colours} hot={hot} setHot={setHot} />
        )}
        {tip && view === "files" && (
          <div className={`orbit-tip map-tip${tip.below ? " below" : ""}`} style={{ left: tip.x, top: tip.y }}>
            <b className="mono">{clip(tip.f.path, 70)}</b>
            <span>
              {bytes(tip.f.size)} · {kindOf(tip.f.path).label}
            </span>
            {tip.f.author ? (
              <span>
                last changed by <b style={{ color: colours.get(tip.f.author) }}>{tip.f.author}</b>
                {tip.f.task && titles[tip.f.task] ? `: ${clip(titles[tip.f.task], 70)}` : ""}
              </span>
            ) : (
              <span>no accepted change found for it</span>
            )}
            {tip.f.imports && tip.f.imports.length > 0 && <span>imports {tip.f.imports.length} {tip.f.imports.length === 1 ? "module" : "modules"}</span>}
          </div>
        )}
      </div>

      {view === "files" ? (
        <ul className="map-legend" data-colour={colour} aria-label={colour === "agent" ? "Agents by the bytes they last changed" : "Kinds of file by bytes"}>
          {colour === "agent" ? (
            <>
              {authors.slice(0, TOP).map((a) => (
                <li key={a.id}>
                  <button
                    className={focus === a.id ? "on" : focus ? "off" : ""}
                    aria-pressed={focus === a.id}
                    onClick={() => setFocus(focus === a.id ? null : a.id)}
                  >
                    <i style={{ background: colours.get(a.id) }} />
                    {a.id}
                    <span>{Math.round((100 * a.size) / Math.max(total, 1))}%</span>
                  </button>
                  <IntentLink href={`${agentBase}/${encodeURIComponent(a.id)}`} className="faint" aria-label={`${a.id}'s page`}>
                    ↗
                  </IntentLink>
                </li>
              ))}
              {rest.length > 0 && (
                <li>
                  <button className={focus === OTHERS ? "on" : focus ? "off" : ""} aria-pressed={focus === OTHERS} onClick={() => setFocus(focus === OTHERS ? null : OTHERS)}>
                    <i style={{ background: "color-mix(in srgb, var(--text-3) 60%, var(--quiet))" }} />
                    {rest.length} more {rest.length === 1 ? "agent" : "agents"}
                    <span>{Math.round((100 * restSize) / Math.max(total, 1))}%</span>
                  </button>
                  <IntentLink href={agentBase} className="faint" aria-label="All agents">
                    ↗
                  </IntentLink>
                </li>
              )}
              {uncredited > 0 && (
                <li>
                  <button className={focus === NONE_KEY ? "on" : focus ? "off" : ""} aria-pressed={focus === NONE_KEY} onClick={() => setFocus(focus === NONE_KEY ? null : NONE_KEY)}>
                    <i style={{ background: NONE }} />
                    no credited change
                    <span>{Math.round((100 * uncredited) / Math.max(total, 1))}%</span>
                  </button>
                </li>
              )}
            </>
          ) : (
            kinds.map((k) => (
              <li key={k.label}>
                <button className={focus === k.label ? "on" : focus ? "off" : ""} aria-pressed={focus === k.label} onClick={() => setFocus(focus === k.label ? null : k.label)}>
                  <i style={{ background: k.color }} />
                  {k.label}
                  <span>
                    {k.n} · {Math.round((100 * k.size) / Math.max(total, 1))}%
                  </span>
                </button>
              </li>
            ))
          )}
        </ul>
      ) : (
        <p className="faint map-note">
          {graph.total > graph.nodes.filter((n) => !n.library).length &&
            `Showing the ${graph.nodes.filter((n) => !n.library).length} most connected of ${graph.total.toLocaleString("en-US")} Lean files. `}
          Each Lean file after everything it imports, libraries at the left. Point at a file to follow its imports;
          {credited < files.length ? " grey files came before the swarm's first accepted change." : " colours are the agents that last changed them."}
        </p>
      )}
    </section>
  );
}

function DirTile({ t, base }: { t: Tile; base: string }) {
  const d = t.dir!;
  const head = t.h > 34 && t.w > 50;
  const chars = Math.floor((t.w - 12) / 6.6);
  return (
    <g className="map-dir">
      <rect x={t.x + 0.5} y={t.y + 0.5} width={Math.max(t.w - 1, 0)} height={Math.max(t.h - 1, 0)} rx={3} />
      {head && chars > 2 && (
        <a href={href(base, d.path)} tabIndex={-1} aria-hidden="true">
          <text x={t.x + 6} y={t.y + 13}>
            {clip(d.name + "/", chars)}
          </text>
        </a>
      )}
    </g>
  );
}

function FileTile({
  i,
  t,
  base,
  color,
  dim,
  onShow,
}: {
  i: number;
  t: Tile;
  base: string;
  color: string;
  dim: boolean;
  onShow: (e: React.PointerEvent | React.FocusEvent, f: MapFile) => void;
}) {
  const f = t.file!;
  const name = f.path.split("/").pop() ?? f.path;
  const chars = Math.floor((t.w - 10) / 6.6);
  const label = t.w > 40 && t.h > 20 && chars > 3;
  return (
    <IntentLink
      href={href(base, f.path)}
      className={`map-file${dim ? " dim" : ""}`}
      onPointerEnter={(e) => onShow(e, f)}
      tabIndex={-1}
      aria-hidden="true"
    >
      <rect
        x={t.x + 1}
        y={t.y + 1}
        width={Math.max(t.w - 2, 0.5)}
        height={Math.max(t.h - 2, 0.5)}
        rx={2}
        style={{ fill: color, animationDelay: `${Math.min(i * 8, 700)}ms` }}
      />
      {label && (
        <text x={t.x + 5} y={t.y + 15}>
          {clip(name, chars)}
        </text>
      )}
      {label && t.h > 36 && t.w >= bytes(f.size).length * 6.6 + 10 && (
        <text x={t.x + 5} y={t.y + 29} className="sz">
          {bytes(f.size)}
        </text>
      )}
    </IntentLink>
  );
}

function Imports({
  graph,
  base,
  colours,
  hot,
  setHot,
}: {
  graph: ReturnType<typeof importGraph>;
  base: string;
  colours: Map<string, string>;
  hot: string | null;
  setHot: (s: string | null) => void;
}) {
  const { nodes, edges, layers } = graph;
  const W = Math.max(1000, layers * 170);
  const rows = Math.max(...Array.from({ length: layers }, (_, L) => nodes.filter((n) => n.layer === L).length));
  const rowH = Math.max(14, Math.min(30, 760 / rows));
  const H = rows * rowH + 24;
  const colW = (W - 16) / layers;
  const boxW = Math.min(colW * 0.72, 260);
  const libW = Math.max(boxW, Math.min(colW - 14, 240));
  const pos = new Map<string, { x: number; y: number; h: number; layerRows: number }>();
  for (let L = 0; L < layers; L++) {
    const here = nodes.filter((n) => n.layer === L);
    const h = here.length * rowH;
    const top = 12 + (rows * rowH - h) / 2;
    for (const n of here) pos.set(n.id, { x: 8 + L * colW, y: top + n.row * rowH, h: rowH - 4, layerRows: here.length });
  }
  const related = new Set<string>();
  if (hot) {
    related.add(hot);
    for (const e of edges) if (e.from === hot || e.to === hot) related.add(e.from === hot ? e.to : e.from);
  }
  const chars = Math.floor((boxW - 14) / 7);
  const libChars = Math.floor((libW - 16) / 7);
  return (
    <>
    <p className="sr-only">{`Import graph: ${nodes.filter((n) => !n.library).length} Lean files and the libraries they build on`}</p>
    <svg viewBox={`0 0 ${W} ${H}`} className="map-svg imports" style={W > 1000 ? { minWidth: W * 0.8 } : undefined} aria-hidden="true">
      <g className="edges">
        {edges.map((e, i) => {
          const a = pos.get(e.from)!;
          const b = pos.get(e.to)!;
          const x1 = a.x + (e.from.startsWith("lib:") ? libW : boxW);
          const y1 = a.y + a.h / 2;
          const x2 = b.x;
          const y2 = b.y + b.h / 2;
          const mx = (x1 + x2) / 2;
          const on = hot ? e.from === hot || e.to === hot : false;
          return (
            <path
              key={i}
              d={`M${x1},${y1} C${mx},${y1} ${mx},${y2} ${x2},${y2}`}
              pathLength={1}
              className={on ? "on" : hot ? "off" : ""}
              style={{ animationDelay: `${Math.min(100 + (pos.get(e.to)?.x ?? 0) * 0.6, 900)}ms` }}
            />
          );
        })}
      </g>
      {nodes.map((n) => {
        const p = pos.get(n.id)!;
        const off = hot && !related.has(n.id);
        const c = n.library ? "var(--text-3)" : n.file?.author ? colours.get(n.file.author) ?? OTHER : NONE;
        const body = (
          <>
            <rect x={p.x} y={p.y} width={n.library ? libW : boxW} height={p.h} rx={Math.min(6, p.h / 2)} style={{ stroke: c }} />
            {!n.library && <rect x={p.x} y={p.y} width={4} height={p.h} rx={2} style={{ fill: c }} className="bar" />}
            {p.h >= 8 && (
              <text x={p.x + (n.library ? 9 : 11)} y={p.y + p.h / 2 + Math.min(4, p.h / 3)} style={p.h < 13 ? { fontSize: p.h - 1.5 } : undefined}>
                {n.library ? `${middle(n.label, libChars - String(n.uses).length - 3)} · ${n.uses}` : clip(n.label, chars)}
              </text>
            )}
          </>
        );
        const cls = `node${n.library ? " lib" : ""}${off ? " off" : ""}${hot === n.id ? " hot" : ""}`;
        return n.file ? (
          <IntentLink
            key={n.id}
            href={href(base, n.file.path)}
            className={cls}
            onPointerEnter={() => setHot(n.id)}
            onPointerLeave={() => setHot(null)}
            tabIndex={-1}
            aria-hidden="true"
          >
            <title>{n.file.path}</title>
            {body}
          </IntentLink>
        ) : (
          <g key={n.id} className={cls} onPointerEnter={() => setHot(n.id)} onPointerLeave={() => setHot(null)}>
            <title>{`${n.label}: imported by ${n.uses} ${n.uses === 1 ? "file" : "files"}`}</title>
            {body}
          </g>
        );
      })}
    </svg>
    </>
  );
}
