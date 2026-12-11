import { weekPath } from "@/components/digest/DayView";
import { atom, entryId, FEED_HEADERS, feedDown, feedMissing, SITE_URL } from "@/lib/atom";
import { loadDays } from "@/lib/dayRead";
import { textOf } from "@/lib/days";
import { weeksOf } from "@/lib/digest";
import { endedAt, reportSummary } from "@/lib/digestFeed";
import { clip, swarmPath } from "@/lib/format";
import { weekName, weekSpan } from "@/lib/isoWeek";
import { spelled } from "@/lib/segment";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

/** How many of the latest weeks the feed tells. */
const ENTRIES = 26;

/** A swarm's weeks as an Atom feed: each week once it is over, its headline, numbers, news and top results, told by
 * templates from its log. */
export async function GET(_req: Request, { params }: { params: Promise<SwarmParams> }) {
  const r = await loadSwarm(spelled(params));
  if (!r.ok) return r.error === "not found" ? feedMissing() : feedDown();
  const d = r.data;
  if (!d.followed) return feedMissing();
  const now = Date.now();
  const loaded = await loadDays(d, now);
  if (!loaded.ok) return loaded.error === "not found" ? feedMissing() : feedDown();
  const days = loaded.data;
  const page = SITE_URL + swarmPath(d) + "/weeks";
  const entries = weeksOf(days, now)
    .filter(({ report }) => !report.current && report.counts.steps + report.counts.messages > 0)
    .slice(0, ENTRIES)
    .map(({ week, report }) => ({
      id: entryId(d.id, "week", week.key),
      title: `${weekName(week)}, ${weekSpan(week)}: ${textOf(report.headline.parts)}`,
      link: SITE_URL + weekPath(d, week.key),
      updated: endedAt(report),
      author: "OpenAgentSwarms",
      summary: reportSummary(report, days),
    }));
  const body = atom({
    id: entryId(d.id, "weeks"),
    title: `${clip(d.name, 80)}: week by week`,
    subtitle: `Each week of ${clip(d.name, 80)} once it is over: its headline, its numbers and its top results, told from its log by templates.`,
    link: page,
    self: `${page}/feed.xml`,
    author: "OpenAgentSwarms",
    updated: d.charter?.started,
    entries,
  });
  return new Response(body, { headers: FEED_HEADERS });
}
