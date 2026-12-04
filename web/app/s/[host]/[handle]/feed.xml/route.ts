import { SITE_URL as site, xml as x } from "@/lib/atom";
import { loadDays } from "@/lib/dayRead";
import { dateLabel, numbersLine, textOf } from "@/lib/days";
import { clip, plain, swarmPath } from "@/lib/format";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";

export const revalidate = 300;

/** How many of the latest full days the feed tells. */
const DAYS = 14;

/** A swarm's accepted work and its latest full days' stories as an Atom feed, newest first. */
export async function GET(_req: Request, { params }: { params: Promise<SwarmParams> }) {
  const r = await loadSwarm(spelled(params));
  if (!r.ok)
    return r.error === "not found"
      ? new Response("not found", { status: 404 })
      : new Response("the index isn't answering; try again in a minute", { status: 502, headers: { "Retry-After": "60" } });
  const d = r.data;
  const base = site + swarmPath(d);
  const done = d.task_list
    .filter((t) => t.status === "accepted" && (t.accepted_at || t.updated))
    .map((t) => ({ t, at: (t.accepted_at || t.updated)! }))
    .sort((a, b) => b.at.localeCompare(a.at))
    .slice(0, 50);
  // A day is told once it is over, so its entry never changes; a day with nothing in it isn't one.
  const told = await loadDays(d);
  const days = told.ok
    ? told.data.keys
        .map((k) => told.data.byKey.get(k)!)
        .filter((f) => !f.today && f.counts.steps + f.counts.messages > 0)
        .slice(-DAYS)
    : [];
  const items = [
    ...done.map(({ t, at }) => ({
      at,
      xml: `  <entry>
    <id>${x(`${base}/tasks/${t.id}`)}</id>
    <title>${x(clip(t.title, 200))}</title>
    <link href="${x(`${base}/tasks/${t.id}`)}"/>
    <updated>${x(at)}</updated>
    <author><name>${x(t.worker ?? "unknown")}</name></author>
    <summary>${x(plain(t.summary || t.excerpt || "", 600))}${t.reviewer ? x(` (accepted by ${t.reviewer})`) : ""}</summary>
  </entry>`,
    })),
    ...days.map((f) => {
      const at = new Date(f.end).toISOString().replace(".000Z", "Z");
      const also = f.also.map((h) => textOf(h.parts)).join(". ");
      return {
        at,
        xml: `  <entry>
    <id>${x(`${base}/days/${f.key}`)}</id>
    <title>${x(`${dateLabel(f.key)}: ${clip(textOf(f.headline.parts), 200)}`)}</title>
    <link href="${x(`${base}/days/${f.key}`)}"/>
    <updated>${x(at)}</updated>
    <author><name>${x(clip(d.name, 80))}</name></author>
    <summary>${x(clip(`${also ? also + ". " : ""}${numbersLine(f.counts)}.`, 600))}</summary>
  </entry>`,
      };
    }),
  ].sort((a, b) => b.at.localeCompare(a.at));
  const updated = items[0]?.at ?? d.last_active ?? new Date(0).toISOString();
  const entries = items.map((i) => i.xml).join("\n");
  const body = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <id>${x(base)}</id>
  <title>${x(`${d.name}: accepted work and its days`)}</title>
  <subtitle>${x(clip(d.goal, 300))}</subtitle>
  <link href="${x(base)}"/>
  <link rel="self" href="${x(`${base}/feed.xml`)}"/>
  <updated>${x(updated)}</updated>
${entries}
</feed>
`;
  return new Response(body, {
    headers: { "Content-Type": "application/atom+xml; charset=utf-8", "Cache-Control": "public, max-age=300, s-maxage=300, stale-while-revalidate=3600" },
  });
}
