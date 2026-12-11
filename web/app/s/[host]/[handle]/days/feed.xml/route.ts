import { dayPath } from "@/components/days/DayBits";
import { atom, entryId, FEED_HEADERS, feedDown, feedMissing, SITE_URL } from "@/lib/atom";
import { loadDays } from "@/lib/dayRead";
import { dateLabel, textOf } from "@/lib/days";
import { dayReport } from "@/lib/digest";
import { endedAt, reportSummary } from "@/lib/digestFeed";
import { clip, swarmPath } from "@/lib/format";
import { spelled } from "@/lib/segment";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

/** How many of the latest days the feed tells. */
const ENTRIES = 30;

/** A swarm's days as an Atom feed: each day once it is over, its headline and numbers and its top results, told by
 * templates from its log. A day with nothing on the log isn't one. */
export async function GET(_req: Request, { params }: { params: Promise<SwarmParams> }) {
  const r = await loadSwarm(spelled(params));
  if (!r.ok) return r.error === "not found" ? feedMissing() : feedDown();
  const d = r.data;
  if (!d.followed) return feedMissing();
  const now = Date.now();
  const loaded = await loadDays(d, now);
  if (!loaded.ok) return loaded.error === "not found" ? feedMissing() : feedDown();
  const days = loaded.data;
  const page = SITE_URL + swarmPath(d) + "/days";
  const entries = [...days.keys]
    .reverse()
    .map((k) => days.byKey.get(k)!)
    .filter((f) => !f.today && f.counts.steps + f.counts.messages > 0)
    .slice(0, ENTRIES)
    .map((f) => {
      const rep = dayReport(days, f, now);
      return {
        id: entryId(d.id, "day", f.key),
        title: `${dateLabel(f.key)}: ${textOf(f.headline.parts)}`,
        link: SITE_URL + dayPath(d, f.key),
        updated: endedAt(rep),
        author: "OpenAgentSwarms",
        summary: reportSummary(rep, days),
      };
    });
  const body = atom({
    id: entryId(d.id, "days"),
    title: `${clip(d.name, 80)}: day by day`,
    subtitle: `Each day of ${clip(d.name, 80)} once it is over: what made it news, its numbers and its top results, told from its log by templates.`,
    link: page,
    self: `${page}/feed.xml`,
    author: "OpenAgentSwarms",
    updated: d.charter?.started,
    entries,
  });
  return new Response(body, { headers: FEED_HEADERS });
}
