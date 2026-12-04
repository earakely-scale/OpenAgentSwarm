import { upstreamGate } from "@/lib/rateLimit";
import { search } from "@/lib/search";

/** What one visitor may ask of this process (a fast typist's pace, with room for a burst), and what all may at once. */
const gate = upstreamGate({ rate: 3, burst: 10 }, { rate: 30, burst: 60 });

/**
 * The palette's search: ?q= the words (the first 100 characters count), &in= the host/handle of the swarm the reader is
 * in, which ranks first. The CDN keeps an answer for a minute, so the same query costs one search however many ask it;
 * past either limit a request is turned away with 429 and when to try again. An index that can't be read is said in the
 * answer's `error`, still a 200, so the browser logs no failed request for it.
 */
export async function GET(req: Request) {
  const wait = gate(req);
  if (wait) return Response.json({ error: "busy", retry: wait }, { status: 429, headers: { "Retry-After": String(wait), "Cache-Control": "no-store" } });
  const url = new URL(req.url);
  const r = await search((url.searchParams.get("q") ?? "").slice(0, 200), url.searchParams.get("in")?.slice(0, 200));
  return Response.json(r, {
    headers: {
      "Cache-Control": r.error ? "no-store" : r.partial ? "public, max-age=2, s-maxage=2" : "public, max-age=60, s-maxage=60, stale-while-revalidate=300",
    },
  });
}
