import { swarmPath } from "./format";
import { harnessHex } from "./growthSvg";

/** The address of a file's life card: its lines after each change, drawn for its link preview. */
export const lifeCardPath = (d: { host: string; handle: string }, repo: string, path: string) =>
  `${swarmPath(d)}/code/${encodeURIComponent(repo)}/life-card/${path.split("/").map(encodeURIComponent).join("/")}`;

export type LifeBar = { lines?: number; harness?: string };

/**
 * A file's lines after each of its changes as a still SVG with literal colours and no text, for a card drawn on the
 * server: a bar a change in its worker's harness colour, joined at their tops, the last one marked. A change whose
 * text wasn't read is a stub.
 */
export function lifeSvg(bars: LifeBar[], { w, h }: { w: number; h: number }): string {
  const pad = 16;
  const n = Math.max(1, bars.length);
  const top = Math.max(1, ...bars.map((b) => b.lines ?? 0));
  const slot = (w - 2 * pad) / n;
  const bw = Math.max(3, Math.min(56, slot * 0.68));
  const x = (i: number) => pad + slot * (i + 0.5);
  const y = (k: number) => h - pad - (k / top) * (h - 2 * pad - 10);
  const out = [`<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}">`];
  for (let g = 1; g <= 3; g++) {
    const gy = (pad + ((h - 2 * pad) * g) / 4).toFixed(1);
    out.push(`<line x1="${pad}" y1="${gy}" x2="${w - pad}" y2="${gy}" stroke="#1f2733" stroke-width="1.5" stroke-dasharray="2 8"/>`);
  }
  let line = "";
  bars.forEach((b, i) => {
    const k = b.lines ?? 0;
    const yy = b.lines === undefined ? h - pad - 4 : y(k);
    const hh = h - pad - yy;
    const fill = b.lines === undefined ? "#2e3a4b" : harnessHex(b.harness);
    out.push(`<rect x="${(x(i) - bw / 2).toFixed(1)}" y="${yy.toFixed(1)}" width="${bw.toFixed(1)}" height="${Math.max(2, hh).toFixed(1)}" rx="${Math.min(4, bw / 3).toFixed(1)}" fill="${fill}" fill-opacity="${i === bars.length - 1 ? 1 : 0.78}"/>`);
    if (b.lines !== undefined) line += `${line ? " L" : "M"}${x(i).toFixed(1)},${yy.toFixed(1)}`;
  });
  if (line) out.push(`<path d="${line}" fill="none" stroke="#f5b83d" stroke-width="3" stroke-linejoin="round" stroke-linecap="round" stroke-opacity="0.85"/>`);
  out.push(`<line x1="${pad}" y1="${h - pad}" x2="${w - pad}" y2="${h - pad}" stroke="#2e3a4b" stroke-width="2"/>`);
  const last = bars[bars.length - 1];
  if (last?.lines !== undefined) {
    const lx = x(bars.length - 1);
    const ly = y(last.lines);
    out.push(`<circle cx="${lx.toFixed(1)}" cy="${ly.toFixed(1)}" r="12" fill="#f5b83d" fill-opacity="0.2"/>`);
    out.push(`<circle cx="${lx.toFixed(1)}" cy="${ly.toFixed(1)}" r="6" fill="#f5b83d"/>`);
  }
  out.push("</svg>");
  return out.join("");
}
