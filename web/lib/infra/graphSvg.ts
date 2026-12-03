import type { Tone } from "../status/model";
import { wideGraph } from "./graph";
import type { InfraHost, Part } from "./model";

const TONE: Record<Tone, string> = { ok: "#4fd18b", warn: "#ffb547", bad: "#ff6b6b", none: "#7a8698" };

/** The graph as a still SVG with literal colours and no text, for a link preview drawn on the server: each node a box
 * lit by its tone, each tie a curve. A graph taller than the card is drawn smaller to fit it. */
export function graphSvg(hosts: InfraHost[], parts: Part[]): string {
  const g = wideGraph(hosts, parts);
  const H = Math.max(g.H, 560);
  const by = new Map(g.nodes.map((n) => [n.key, n]));
  const out = [`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 ${(g.H - H) / 2} ${g.W} ${H}" width="1000" height="560">`];
  for (const e of g.edges) {
    const a = by.get(e.from);
    const b = by.get(e.to);
    if (!a || !b) continue;
    const [x1, y1, x2, y2] = [a.x + a.w, a.y + a.h / 2, b.x, b.y + b.h / 2];
    const dx = (x2 - x1) / 2;
    out.push(
      `<path d="M${x1},${y1} C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}" fill="none" stroke="${TONE[e.tone]}" stroke-opacity="${e.tone === "none" ? 0.35 : 0.55}" stroke-width="3"${e.tone === "bad" ? ' stroke-dasharray="8 8"' : ""}/>`,
    );
  }
  for (const n of g.nodes) {
    const c = TONE[n.tone];
    out.push(`<rect x="${n.x}" y="${n.y}" width="${n.w}" height="${n.h}" rx="11" fill="#121720" stroke="${c}" stroke-opacity="${n.tone === "none" ? 0.4 : 0.75}" stroke-width="2.5"/>`);
    out.push(`<rect x="${n.x + 14}" y="${n.y + 13}" width="${Math.round(n.w * 0.5)}" height="8" rx="4" fill="#e8edf4" fill-opacity="0.55"/>`);
    out.push(`<rect x="${n.x + 14}" y="${n.y + 28}" width="${Math.round(n.w * 0.32)}" height="6" rx="3" fill="${c}" fill-opacity="0.8"/>`);
  }
  out.push("</svg>");
  return out.join("");
}
