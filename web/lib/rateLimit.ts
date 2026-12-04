import "server-only";

type Bucket = { tokens: number; at: number };

/** Past this many keys, the buckets that have filled up again are dropped (their keys start full anyway), then the
 * least recently used down to KEEP: the map never outgrows it, however many visitors ask. */
const MAX_KEYS = 10_000;
const KEEP = 9_000;

/**
 * A token bucket per key, in this process: `rate` a second, up to `burst` at once. take(key, cost) spends `cost` (one
 * unless said) and answers 0, or, when the key has fewer left, how many seconds until it has them. It refills on the
 * monotonic clock, which a step of the wall clock (or the visual tests' stopped one) can't hold back or run ahead.
 */
export function limiter(rate: number, burst: number) {
  const buckets = new Map<string, Bucket>();
  return function take(key: string, cost = 1): number {
    const now = performance.now();
    if (buckets.size >= MAX_KEYS && !buckets.has(key)) {
      for (const [k, b] of buckets) if (b.tokens + ((now - b.at) / 1000) * rate >= burst) buckets.delete(k);
      for (const k of buckets.keys()) {
        if (buckets.size <= KEEP) break;
        buckets.delete(k);
      }
    }
    const b = buckets.get(key) ?? { tokens: burst, at: now };
    b.tokens = Math.min(burst, b.tokens + ((now - b.at) / 1000) * rate);
    b.at = now;
    buckets.delete(key);
    buckets.set(key, b);
    if (b.tokens >= cost) {
      b.tokens -= cost;
      return 0;
    }
    return Math.ceil((cost - b.tokens) / rate);
  };
}

/**
 * Who a request is from, as the platform says: Vercel sets x-real-ip and x-forwarded-for itself, so a visitor can't
 * name another there. Elsewhere a client can, which buys it nothing past the overall bucket.
 */
export const visitorOf = (req: Request) => req.headers.get("x-real-ip") ?? req.headers.get("x-forwarded-for")?.split(",")[0].trim() ?? "";

type Rate = { rate: number; burst: number };

/**
 * What a route may read upstream (the index, a host) for its visitors: each visitor spends its own bucket first, then
 * everyone's, so no one reader can turn the rest away. take(req, cost) answers 0, or the seconds to wait, for a request
 * that reads `cost` times upstream (once unless said).
 */
export function upstreamGate(perVisitor: Rate, overall: Rate) {
  const mine = limiter(perVisitor.rate, perVisitor.burst);
  const all = limiter(overall.rate, overall.burst);
  return (req: Request, cost = 1) => mine(visitorOf(req), cost) || all("", cost);
}

/** A 429 that says when to come back, which no cache keeps. */
export const busy = (wait: number, body: object = { error: "busy", retry: wait }, headers: Record<string, string> = {}) =>
  Response.json(body, { status: 429, headers: { ...headers, "Retry-After": String(wait), "Cache-Control": "no-store" } });
