import "server-only";
import type { Days } from "@/lib/days";
import { highlightsOf, type Report } from "@/lib/digest";
import { HIGHLIGHTS, reportReads, type ReportReads } from "@/lib/digestRead";
import type { HistoryTimeline } from "@/lib/history";
import type { Mark } from "@/lib/marks";
import { storyOf } from "@/lib/marksRead";
import { resultsOf, type Group, type Result } from "@/lib/results";
import type { Detail } from "@/lib/types";
import type { Accept } from "@/lib/days";

/** The most firsts and records a report names; the milestones page has every one. */
const FIRSTS = 10;

/** Everything a day's or a week's report shows beyond its facts: what it read, its results by problem, its highlights
 * and the swarm's firsts and records in it. */
export type Told = {
  reads: ReportReads;
  groups: Group[];
  /** How many results each group holds in all, for its link to the results page. */
  totals: Map<string, number>;
  /** Accepted in the span, but not accepted now: a reset or a reopening took them back. */
  gone: Accept[];
  results: Map<string, Result>;
  highlights: Accept[];
  marks: Mark[];
  moreMarks: number;
};

/** Reads and groups what a report shows, from the swarm's detail, its timeline and its days. */
export async function tell(d: Detail, tl: HistoryTimeline, r: Report, days: Days, now: number): Promise<Told> {
  const [reads, story] = await Promise.all([reportReads(d, tl, r, days, now), storyOf(d)]);
  const ids = new Set(r.accepts.map((a) => a.task));
  const all = resultsOf(d);
  const totals = new Map([...all.problems, ...(all.other ? [all.other] : [])].map((g) => [g.key, g.results.length]));
  const mine = resultsOf({ ...d, task_list: d.task_list.filter((t) => ids.has(t.id)) });
  const groups = [...mine.problems, ...(mine.other ? [mine.other] : [])];
  const results = new Map(mine.results.map((x) => [x.id, x]));
  const counted = new Set<string>();
  const gone = r.accepts.filter((a) => !results.has(a.task) && !counted.has(a.task) && counted.add(a.task));
  const inSpan = (m: Mark) => m.at >= r.start && m.at < r.end;
  const seen = new Set<string>();
  const marks = [...story.story.marks.filter((m) => inSpan(m) && m.minor !== "join"), ...story.story.records.filter(inSpan)]
    .filter((m) => {
      const k = `${m.label}\n${m.at}`;
      if (seen.has(k)) return false;
      seen.add(k);
      return true;
    })
    .sort((a, b) => Number(!!a.minor) - Number(!!b.minor) || a.at - b.at);
  return {
    reads,
    groups,
    totals,
    gone,
    results,
    highlights: highlightsOf(r, HIGHLIGHTS),
    marks: marks.slice(0, FIRSTS),
    moreMarks: Math.max(0, marks.length - FIRSTS),
  };
}
