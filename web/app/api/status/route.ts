import { freshStatus } from "@/lib/status/live";

/**
 * Whether OpenAgentSwarms works right now: the site, the index, and each followed swarm's host, index copy, witnesses,
 * standbys, relay and alarms, each read for this answer (lib/status/live.ts). The status page polls it every 30 s. The
 * CDN keeps an answer 30 s and this process shares one for 15, so the hosts and the index are asked about once a
 * region every 30 s however many watch; the answer's `at` says when it was read.
 */
export async function GET() {
  return Response.json(await freshStatus(), {
    headers: { "Cache-Control": "public, max-age=0, must-revalidate", "CDN-Cache-Control": "public, max-age=30, stale-while-revalidate=30" },
  });
}
