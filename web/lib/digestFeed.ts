import { textOf, type Days } from "./days";
import { highlightsOf, type Report } from "./digest";
import { clip, plural } from "./format";
import { numbersLine } from "./dayNumbers";

/** How many results an entry names. */
const TOP = 3;

/** A report as a feed entry's summary: its numbers, its other news and its top results, all templated from the log. */
export function reportSummary(r: Report, days: Days): string {
  const parts = [`${numbersLine(r.counts)}.`];
  for (const h of r.also.slice(0, 3)) parts.push(`${"day" in h ? `${h.day}: ` : ""}${textOf(h.parts)}.`);
  const top = highlightsOf(r, TOP);
  if (top.length) parts.push(`Top results: ${top.map((a) => `“${clip(days.titleOf.get(a.task) ?? a.title, 100)}”${a.worker ? `, by ${clip(a.worker, 40)}` : ""}`).join("; ")}.`);
  else if (r.counts.accepted === 0) parts.push(`Nothing was accepted${r.kind === "day" ? " this day" : " this week"}.`);
  if (r.accepts.length > TOP) parts.push(`And ${plural(r.accepts.length - TOP, "more result")}.`);
  return clip(parts.join(" "), 1200);
}

/** When a finished span's entry was last changed: its last second. */
export const endedAt = (r: Pick<Report, "end">) => new Date(r.end - 1000).toISOString().replace(".000Z", "Z");
