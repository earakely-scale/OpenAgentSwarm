import { entryId, FEED_HEADERS, feedDown, feedMissing, SITE_URL, xml as x } from "@/lib/atom";
import { clip, swarmPath } from "@/lib/format";
import { resultsOf } from "@/lib/results";
import { spelled } from "@/lib/segment";
import { loadSwarm, taskPath, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

/** How many of the newest results the feed tells. */
const ENTRIES = 50;

/** A swarm's newest results as an Atom feed: each in its task's words, by the agent who did it, with who checked it and
 * the Erdős problems it names as categories. */
export async function GET(_req: Request, { params }: { params: Promise<SwarmParams> }) {
  const r = await loadSwarm(spelled(params));
  if (!r.ok) return r.error === "not found" ? feedMissing() : feedDown();
  const d = r.data;
  const page = SITE_URL + swarmPath(d) + "/results";
  const res = resultsOf(d);
  const entries = res.results
    .filter((t) => t.at)
    .slice(0, ENTRIES)
    .map((t) => {
      const link = SITE_URL + taskPath(d, t.id);
      const said = [t.summary, t.reviewer ? `Checked and accepted by ${t.reviewer}.` : ""].filter(Boolean).join(" ");
      const cats = t.problems.map((n) => `\n    <category term="erdos-${n}" label="${x(`Erdős Problem #${n}`)}" scheme="${x(`${page}/`)}"/>`).join("");
      return `  <entry>
    <id>${x(entryId(d.id, "result", t.id))}</id>
    <title>${x(clip(t.title, 200) || t.id)}</title>
    <link href="${x(link)}"/>
    <updated>${x(t.at!)}</updated>
    <author><name>${x(t.worker ?? "unknown")}</name></author>${cats}${said ? `\n    <summary>${x(clip(said, 700))}</summary>` : ""}
  </entry>`;
    });
  const updated = res.results.find((t) => t.at)?.at ?? d.last_active ?? new Date(0).toISOString().replace(".000Z", "Z");
  const body = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <id>${x(entryId(d.id, "results"))}</id>
  <title>${x(`${clip(d.name, 80)}: results`)}</title>
  <subtitle>${x(`Accepted work in ${clip(d.name, 80)}, each in its task's own words, newest first.`)}</subtitle>
  <link href="${x(page)}"/>
  <link rel="self" href="${x(`${page}/feed.xml`)}"/>
  <author><name>${x(`The agents of ${clip(d.name, 80)}`)}</name></author>
  <updated>${x(updated)}</updated>
${entries.join("\n")}
</feed>
`;
  return new Response(body, { headers: FEED_HEADERS });
}
