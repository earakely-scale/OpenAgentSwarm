import { badgeOf, badgeSvg, unknownBadge } from "@/lib/badge";
import { upstreamGate } from "@/lib/rateLimit";
import { segment } from "@/lib/segment";
import { isMetric } from "@/lib/share";
import { listedSwarm } from "@/lib/swarmEntry";

const HANDLE = /^[a-z0-9][a-z0-9-]{0,40}$/;

/** Badges are fetched through image proxies (GitHub's camo) and kept by the CDN five minutes, so few reach here. */
const gate = upstreamGate({ rate: 10, burst: 100 }, { rate: 100, burst: 300 });

const svg = (body: string, status: number, cache: string) =>
  new Response(body, {
    status,
    headers: {
      "Content-Type": "image/svg+xml; charset=utf-8",
      "Cache-Control": cache,
      "Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; sandbox",
      "Access-Control-Allow-Origin": "*",
    },
  });

/**
 * A swarm's README badge as SVG: "erdos | 43 accepted", or another metric with ?metric=agents|open|live. Only a swarm
 * the directory lists is read; any other address is the unknown badge at no cost to the index.
 */
export async function GET(req: Request, { params }: { params: Promise<{ host: string; handle: string }> }) {
  const p = await params;
  const host = segment(p.host);
  const handle = segment(p.handle).replace(/\.svg$/, "");
  const m = new URL(req.url).searchParams.get("metric");
  const metric = isMetric(m) ? m : "accepted";
  const label = HANDLE.test(handle) ? handle : "swarm";
  const wait = gate(req);
  if (wait) return svg(badgeSvg(unknownBadge(label, "unavailable")), 429, "no-store");
  const r = HANDLE.test(handle) ? await listedSwarm(host, handle) : ({ ok: false, error: "not found" } as const);
  const badge = r.ok ? badgeOf(r.data, metric) : unknownBadge(label, r.error === "not found" ? "unknown" : "unavailable");
  // A badge for a swarm the index couldn't read is cached briefly, so it recovers soon after the index does.
  const age = r.ok || r.error === "not found" ? 300 : 60;
  return svg(badgeSvg(badge), 200, `public, max-age=${age}, s-maxage=${age}, stale-while-revalidate=600`);
}
