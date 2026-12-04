import { shared } from "@/lib/coalesce";
import { LIVE_CACHE, liveBody, liveKey, SWARM_ID } from "@/lib/liveFeed";
import { busy, upstreamGate } from "@/lib/rateLimit";

/** The reads of the index a poll may start, when the answer it asks for isn't shared already: a visitor watching a few
 * swarms in a few tabs, and every visitor at once. */
const gate = upstreamGate({ rate: 5, burst: 60 }, { rate: 100, burst: 300 });

/**
 * A swarm's newest events (?swarm=<id>), or every swarm's: what a live page polls every few seconds. The answer is the
 * same for every viewer, kept about two seconds by the CDN (LIVE_CACHE) and two by this process, so a swarm costs the
 * index one read every two seconds however many watch it, and an id the directory doesn't list costs it none. An index
 * that isn't answering, or a swarm it doesn't have, is said in the answer's `error`, still a 200, which the CDN keeps as
 * briefly, so a page's polls neither log errors nor reach a down index.
 */
export async function GET(req: Request) {
  const swarm = new URL(req.url).searchParams.get("swarm") ?? undefined;
  if (swarm !== undefined && !SWARM_ID.test(swarm)) return Response.json({ error: "not a swarm id" }, { status: 400 });
  const wait = shared(liveKey(swarm)) ? 0 : gate(req);
  if (wait) return busy(wait);
  const { body, etag } = await liveBody(swarm);
  return new Response(body, { headers: { "Content-Type": "application/json; charset=utf-8", ETag: etag, ...LIVE_CACHE } });
}
