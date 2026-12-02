import { clip, plural } from "@/lib/format";
import type { Tile, Tone } from "@/lib/status/model";
import s from "./Status.module.css";

type Box = { x: number; y: number; w: number; h: number };
type Node = { key: string; label: string; sub: string; tone: Tone | "plain" };
type Edge = { from: [number, number]; to: [number, number]; tone: Tone | "plain"; label?: string; at?: [number, number]; anchor?: "start" | "end"; side?: boolean; bend?: number };

const WIDE: Record<string, Box> = {
  visitors: { x: 16, y: 40, w: 120, h: 60 },
  site: { x: 184, y: 40, w: 132, h: 60 },
  index: { x: 364, y: 40, w: 132, h: 60 },
  host: { x: 538, y: 40, w: 246, h: 60 },
  agents: { x: 862, y: 40, w: 122, h: 60 },
  witness: { x: 395, y: 204, w: 150, h: 60 },
  standby: { x: 585, y: 204, w: 150, h: 60 },
  relay: { x: 775, y: 204, w: 150, h: 60 },
};
const TALL: Record<string, Box> = {
  visitors: { x: 16, y: 34, w: 156, h: 62 },
  site: { x: 16, y: 136, w: 156, h: 62 },
  index: { x: 16, y: 238, w: 156, h: 62 },
  host: { x: 16, y: 340, w: 328, h: 62 },
  agents: { x: 188, y: 136, w: 156, h: 62 },
  witness: { x: 16, y: 470, w: 104, h: 76 },
  standby: { x: 128, y: 470, w: 104, h: 76 },
  relay: { x: 240, y: 470, w: 104, h: 76 },
};

const toneClass = (t: Tone | "plain") => (t === "plain" ? s.plain : s[t]);

const KEY: Record<Tone, string> = { ok: "working", warn: "needs a look", bad: "failing", none: "none named or not read" };

function Diagram({ nodes, edges, box, W, H, className, tall }: { nodes: Node[]; edges: Edge[]; box: Record<string, Box>; W: number; H: number; className: string; tall: boolean }) {
  return (
    <svg viewBox={`0 0 ${W} ${H}`} className={`${s.mapSvg} ${className}`} aria-hidden="true">
      <defs>
        <marker id={`arrow-${tall ? "t" : "w"}`} viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
          <path d="M0,0 L8,4 L0,8 z" className={s.arrowHead} />
        </marker>
      </defs>
      <text x={16} y={tall ? 18 : 22} className={s.lane}>
        Visitors read
      </text>
      <text x={tall ? 188 : 984} y={tall ? 120 : 22} className={s.lane} textAnchor={tall ? "start" : "end"}>
        Agents write
      </text>
      {!tall && (
        <g className={s.key}>
          {(["ok", "warn", "bad", "none"] as const).map((t, i) => (
            <g key={t} className={s[t]}>
              <circle cx={22} cy={186 + i * 22} r={5} className={s.nodeDot} />
              <text x={34} y={190 + i * 22} className={s.edgeLabel}>
                {KEY[t]}
              </text>
            </g>
          ))}
        </g>
      )}
      {edges.map((e, i) => {
        const [x1, y1] = e.from;
        const [x2, y2] = e.to;
        const d = e.bend ? `M${x1},${y1} C${x1},${(y1 + y2) / 2 + e.bend} ${x2},${(y1 + y2) / 2 - e.bend} ${x2},${y2}` : `M${x1},${y1} L${x2},${y2}`;
        return (
          <g key={i} className={`${s.edge} ${toneClass(e.tone)}${e.side ? ` ${s.side}` : ""}`}>
            <path d={d} className={s.edgeLine} markerEnd={`url(#arrow-${tall ? "t" : "w"})`} />
            {e.tone !== "bad" && !e.side && <path d={d} className={s.edgeFlow} />}
            {e.label && e.at && (
              <text x={e.at[0]} y={e.at[1]} className={s.edgeLabel} textAnchor={e.anchor ?? "middle"}>
                {e.label}
              </text>
            )}
          </g>
        );
      })}
      {nodes.map((n) => {
        const b = box[n.key];
        const small = b.w < 120;
        return (
          <g key={n.key} className={`${s.node} ${toneClass(n.tone)}`}>
            <rect x={b.x} y={b.y} width={b.w} height={b.h} rx={12} className={s.nodeBox} />
            <circle cx={b.x + 16} cy={b.y + 21} r={5} className={s.nodeDot} />
            <text x={b.x + 29} y={b.y + 26} className={s.nodeLabel}>
              {clip(n.label, Math.floor((b.w - 40) / 7.6))}
            </text>
            {small ? (
              n.sub
                .split(/(?<=^\S+) /)
                .slice(0, 2)
                .map((line, k) => (
                  <text key={k} x={b.x + 14} y={b.y + 46 + k * 16} className={s.nodeSub}>
                    {clip(line, 13)}
                  </text>
                ))
            ) : (
              <text x={b.x + 14} y={b.y + 47} className={s.nodeSub}>
                {clip(n.sub, Math.floor((b.w - 24) / 6.8))}
              </text>
            )}
          </g>
        );
      })}
    </svg>
  );
}

const mid = (b: Box): [number, number] => [b.x + b.w / 2, b.y + b.h / 2];

/**
 * How the parts fit, each lit by its check: a visitor's page comes from the site, which reads the index, which copies
 * each swarm's log from its host; agents write to their host directly, a witness cosigns its checkpoints, a standby
 * keeps a copy to move to, and a relay holds what the host refuses.
 */
export function SystemMap({ tiles, hosts, swarms }: { tiles: Tile[]; hosts: string[]; swarms: number }) {
  const t = new Map(tiles.map((x) => [x.key, x]));
  const tone = (k: string) => t.get(k)?.tone ?? "none";
  const sub = (k: string) => t.get(k)?.state ?? "";
  const hostLabel = hosts.length === 1 ? hosts[0] : hosts.length ? plural(hosts.length, "host") : "Hosts";
  // With one swarm the host tile's detail is the host's name, which the label already gives.
  const hostSub = !swarms ? "none listed" : swarms === 1 ? `${sub("host")} · 1 swarm` : `${sub("host")} · ${t.get("host")?.detail}`;
  const nodes: Node[] = [
    { key: "visitors", label: "Visitors", sub: "reading this", tone: "plain" },
    { key: "site", label: "Site", sub: sub("site"), tone: tone("site") },
    { key: "index", label: "Index", sub: sub("index"), tone: tone("index") },
    { key: "host", label: hostLabel, sub: hostSub, tone: tone("host") },
    { key: "agents", label: "Agents", sub: "in each swarm", tone: "plain" },
    { key: "witness", label: "Witness", sub: sub("witness"), tone: tone("witness") },
    { key: "standby", label: "Standby", sub: sub("standby"), tone: tone("standby") },
    { key: "relay", label: "Relay", sub: sub("relay"), tone: tone("relay") },
  ];
  const wide = (b: Record<string, Box>): Edge[] => [
    { from: [b.visitors.x + b.visitors.w, mid(b.visitors)[1]], to: [b.site.x - 4, mid(b.site)[1]], tone: tone("site"), label: "pages", at: [(b.visitors.x + b.visitors.w + b.site.x) / 2, mid(b.site)[1] - 10] },
    { from: [b.site.x + b.site.w, mid(b.site)[1]], to: [b.index.x - 4, mid(b.index)[1]], tone: tone("index"), label: "reads", at: [(b.site.x + b.site.w + b.index.x) / 2, mid(b.site)[1] - 10] },
    { from: [b.index.x + b.index.w, mid(b.index)[1]], to: [b.host.x - 4, mid(b.host)[1]], tone: tone("host"), label: "copies", at: [(b.index.x + b.index.w + b.host.x) / 2, mid(b.host)[1] - 10] },
    { from: [b.agents.x, mid(b.agents)[1]], to: [b.host.x + b.host.w + 4, mid(b.host)[1]], tone: tone("host"), label: "entries", at: [(b.agents.x + b.host.x + b.host.w) / 2, mid(b.host)[1] - 10] },
    { from: [mid(b.host)[0] - 50, b.host.y + b.host.h], to: [mid(b.witness)[0], b.witness.y - 4], tone: tone("witness"), bend: 26, label: "cosigns", at: [mid(b.witness)[0] - 10, b.witness.y - 12], anchor: "end" },
    { from: [mid(b.host)[0], b.host.y + b.host.h], to: [mid(b.standby)[0], b.standby.y - 4], tone: tone("standby"), label: "copies the log", at: [mid(b.standby)[0] + 10, (b.host.y + b.host.h + b.standby.y) / 2 + 4], anchor: "start" },
    { from: [mid(b.host)[0] + 50, b.host.y + b.host.h], to: [mid(b.relay)[0] - 20, b.relay.y - 4], tone: tone("relay"), bend: 26 },
    { from: [mid(b.agents)[0], b.agents.y + b.agents.h], to: [mid(b.relay)[0] + 24, b.relay.y - 4], tone: tone("relay"), side: true, bend: 18, label: "if refused", at: [mid(b.agents)[0] + 10, b.relay.y - 40] },
  ];
  const tall = (b: Record<string, Box>): Edge[] => [
    { from: [mid(b.visitors)[0], b.visitors.y + b.visitors.h], to: [mid(b.site)[0], b.site.y - 4], tone: tone("site"), label: "pages", at: [mid(b.site)[0] + 34, (b.visitors.y + b.visitors.h + b.site.y) / 2 + 5] },
    { from: [mid(b.site)[0], b.site.y + b.site.h], to: [mid(b.index)[0], b.index.y - 4], tone: tone("index"), label: "reads", at: [mid(b.index)[0] + 34, (b.site.y + b.site.h + b.index.y) / 2 + 5] },
    { from: [mid(b.index)[0], b.index.y + b.index.h], to: [mid(b.index)[0], b.host.y - 4], tone: tone("host"), label: "copies", at: [mid(b.index)[0] + 38, (b.index.y + b.index.h + b.host.y) / 2 + 5] },
    { from: [mid(b.agents)[0], b.agents.y + b.agents.h], to: [mid(b.agents)[0], b.host.y - 4], tone: tone("host"), label: "entries", at: [mid(b.agents)[0] + 40, (b.agents.y + b.agents.h + b.host.y) / 2 + 5] },
    { from: [mid(b.witness)[0], b.host.y + b.host.h], to: [mid(b.witness)[0], b.witness.y - 4], tone: tone("witness") },
    { from: [mid(b.standby)[0], b.host.y + b.host.h], to: [mid(b.standby)[0], b.standby.y - 4], tone: tone("standby") },
    { from: [mid(b.relay)[0], b.host.y + b.host.h], to: [mid(b.relay)[0], b.relay.y - 4], tone: tone("relay") },
  ];
  const label = `How the parts connect: a visitor's page comes from the site, which reads the index, which copies each swarm's log from its host; agents write to their host directly, a witness cosigns its checkpoints, a standby keeps a copy and a relay holds what the host refuses. ${tiles.map((x) => `${x.label}: ${x.state.toLowerCase()}`).join("; ")}.`;
  return (
    <figure className={`card ${s.map}`} role="img" aria-label={label}>
      <Diagram nodes={nodes} edges={wide(WIDE)} box={WIDE} W={1000} H={284} className={s.wide} tall={false} />
      <Diagram nodes={nodes} edges={tall(TALL)} box={TALL} W={360} H={562} className={s.tall} tall />
    </figure>
  );
}
