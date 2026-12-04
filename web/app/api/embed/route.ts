import { embedData } from "@/lib/embed";
import { busy, upstreamGate } from "@/lib/rateLimit";
import { listedSwarm } from "@/lib/swarmEntry";

/** A page of a few embeds refreshes each every 15 seconds; every frame together, the overall bucket. */
const gate = upstreamGate({ rate: 5, burst: 60 }, { rate: 60, burst: 240 });

/**
 * What an embed draws of a swarm (?host= and &handle=), for an embed framed in a sandbox, which can't refresh through
 * the router: any origin may read it, and the CDN keeps it 15 seconds, so every frame of a swarm costs one read. Only
 * a swarm the directory lists is read; anything else is a 404 at no cost to the index.
 */
export async function GET(req: Request) {
  const q = new URL(req.url).searchParams;
  const cors = { "Access-Control-Allow-Origin": "*" };
  const fail = (status: number, error: string) => Response.json({ error }, { status, headers: { ...cors, "Cache-Control": "no-store" } });
  const wait = gate(req);
  if (wait) return busy(wait, undefined, cors);
  const r = await listedSwarm(q.get("host") ?? "", q.get("handle") ?? "");
  if (!r.ok || !r.data.followed) {
    const missing = !r.ok && r.error === "not found";
    return fail(missing || r.ok ? 404 : 503, missing || r.ok ? "no such swarm" : "the index isn't answering");
  }
  return Response.json(embedData(r.data), { headers: { ...cors, "Cache-Control": "public, max-age=0, s-maxage=15, stale-while-revalidate=30" } });
}
