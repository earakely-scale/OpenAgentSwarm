import { getSwarm } from "@/lib/api";
import { embedData } from "@/lib/embed";

/**
 * What an embed draws of a swarm (?host= and &handle=), for an embed framed in a sandbox, which can't refresh through
 * the router: any origin may read it, and the CDN keeps it 15 seconds, so every frame of a swarm costs one read.
 */
export async function GET(req: Request) {
  const q = new URL(req.url).searchParams;
  const r = await getSwarm(q.get("host") ?? "", q.get("handle") ?? "");
  const cors = { "Access-Control-Allow-Origin": "*" };
  if (!r.ok || !r.data.followed) {
    const missing = !r.ok && r.error === "not found";
    return Response.json({ error: missing || r.ok ? "no such swarm" : "the index isn't answering" }, { status: missing || r.ok ? 404 : 503, headers: { ...cors, "Cache-Control": "no-store" } });
  }
  return Response.json(embedData(r.data), { headers: { ...cors, "Cache-Control": "public, max-age=0, s-maxage=15, stale-while-revalidate=30" } });
}
