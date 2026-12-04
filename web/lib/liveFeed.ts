import "server-only";
import { createHash } from "node:crypto";
import { getEvents } from "./api";
import { coalesce } from "./coalesce";
import { LIVE_WINDOW, type LiveSnapshot } from "./live";
import { swarmById } from "./swarmEntry";
import type { Event, Read } from "./types";

/** A swarm id as the index gives one; anything else never reaches the index, so made-up ids can't bypass the caches. */
export const SWARM_ID = /^oas1[a-z2-7]{52}$/;

/** How long one read of the index answers every viewer in this process. */
export const LIVE_TTL_MS = 2000;

/**
 * How browsers and CDNs keep a live answer. Browsers ask again every time. A CDN keeps one answer per address for a
 * second and serves it a second more while one request fetches the next, so a crowd in a CDN region shares one request
 * to the site a second, and the index sees one read per LIVE_TTL_MS. A viewer alone in a region polls less often than
 * every two seconds, so its copy has always expired: it waits for a fresh answer rather than being handed the one its
 * own previous poll fetched. Vercel reads CDN-Cache-Control and forwards Cache-Control to the browser as it is.
 */
export const LIVE_CACHE = {
  "Cache-Control": "public, max-age=0, must-revalidate",
  "CDN-Cache-Control": "public, max-age=1, stale-while-revalidate=1",
};

/** The most events /api/events answers with; it reads that many and hands each asker its share, so a swarm is one key. */
export const EVENTS_MAX = 100;

export const eventsKey = (swarm?: string) => `events ${swarm ?? "*"}`;
export const liveKey = (swarm?: string) => `live ${swarm ?? "*"}`;

/** A swarm's newest events, or every swarm's: an id the directory doesn't list is never asked of the index. */
async function newest(limit: number, swarm?: string): Promise<Read<Event[]>> {
  if (swarm) {
    const s = await swarmById(swarm);
    if (!s.ok) return s;
  }
  return getEvents(limit, swarm, 0);
}

/** A read of a swarm's newest events (every swarm's without one), shared by every request in its time. */
export async function liveEvents(limit: number, swarm?: string): Promise<Read<Event[]>> {
  const r = await coalesce(eventsKey(swarm), () => LIVE_TTL_MS, () => newest(EVENTS_MAX, swarm));
  return r.ok ? { ...r, data: r.data.slice(0, limit) } : r;
}

/**
 * /api/live's answer as it goes out, written once per read rather than per request, with its tag. The site itself
 * always answers in full: were it to answer a browser's If-None-Match with a 304 that a CDN passed on for a miss, the
 * CDN would have nothing to keep, and while the answer stayed the same every poll would reach the site.
 */
export function liveBody(swarm?: string): Promise<{ body: string; etag: string }> {
  return coalesce(liveKey(swarm), () => LIVE_TTL_MS, async () => {
    const r = await newest(LIVE_WINDOW, swarm);
    const snap: LiveSnapshot = r.ok ? { events: r.data, window: LIVE_WINDOW } : { events: [], window: LIVE_WINDOW, error: r.error };
    const body = JSON.stringify(snap);
    return { body, etag: `"${createHash("sha256").update(body).digest("base64url").slice(0, 22)}"` };
  });
}
