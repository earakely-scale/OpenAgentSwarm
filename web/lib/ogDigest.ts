import { textOf, type Days } from "./days";
import { highlightsOf, type Report } from "./digest";
import { clip } from "./format";

/** The line under a card's headline: the span's top result, unless the headline names it already, else its next news. */
export function topLine(r: Report, days: Days): string | undefined {
  const top = highlightsOf(r, 1)[0];
  const named = new Set(r.headline.parts.flatMap((p) => (typeof p !== "string" && "task" in p ? [p.task] : [])));
  if (top && !named.has(top.task)) return `Top result: “${clip(days.titleOf.get(top.task) ?? top.title, 90)}”${top.worker ? `, by ${clip(top.worker, 30)}` : ""}`;
  const also = r.also[0];
  return also ? `Also: ${textOf(also.parts)}` : undefined;
}

/** Bars of numbers only, nothing a member wrote: work accepted in amber under every other step, as an SVG's data URI. */
export function barsSvg(steps: number[], accepted: number[], w = 480, h = 112) {
  const max = Math.max(1, ...steps);
  const bw = w / steps.length;
  const gap = steps.length > 12 ? 3 : 10;
  const bars = steps
    .map((n, i) => {
      const a = accepted[i];
      const ho = ((n - a) / max) * (h - 4);
      const ha = (a / max) * (h - 4);
      const x = (i * bw + gap / 2).toFixed(1);
      const width = (bw - gap).toFixed(1);
      return `<rect x="${x}" y="${(h - 2 - ha - ho).toFixed(1)}" width="${width}" height="${ho.toFixed(1)}" rx="2" fill="#5b6576"/><rect x="${x}" y="${(h - 2 - ha).toFixed(1)}" width="${width}" height="${ha.toFixed(1)}" rx="2" fill="#f5b83d"/>`;
    })
    .join("");
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}"><rect x="0" y="${h - 2}" width="${w}" height="2" fill="#222b38"/>${bars}</svg>`;
  return `data:image/svg+xml;base64,${Buffer.from(svg).toString("base64")}`;
}
