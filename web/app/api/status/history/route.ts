import { readHistory, unreadDays } from "@/lib/status/history";

/**
 * The production monitor's last 30 days from its GitHub Actions runs and issues (lib/status/history.ts), read by this
 * site's server, never the browser, from GitHub's public API without an account. The CDN keeps it five minutes, or one
 * while GitHub isn't giving a newer one or some days' counts are still to come, so GitHub is asked at most a few times
 * an hour once the record is whole.
 */
export async function GET() {
  const h = await readHistory();
  const keep = h.ok && !h.stale && !unreadDays(h) ? 300 : 60;
  return Response.json(h, {
    headers: { "Cache-Control": "public, max-age=0, must-revalidate", "CDN-Cache-Control": `public, max-age=${keep}, stale-while-revalidate=300` },
  });
}
