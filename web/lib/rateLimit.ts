import "server-only";

type Bucket = { tokens: number; at: number };

/** Past this many keys, the buckets that have filled up again are dropped: their keys start full anyway. */
const MAX_KEYS = 10_000;

/**
 * A token bucket per key, in this process: `rate` a second, up to `burst` at once. take(key) spends one and answers 0,
 * or, when the key has none left, how many seconds until it has one. It refills on the monotonic clock, which a step of
 * the wall clock (or the visual tests' stopped one) can't hold back or run ahead.
 */
export function limiter(rate: number, burst: number) {
  const buckets = new Map<string, Bucket>();
  return function take(key: string): number {
    const now = performance.now();
    if (buckets.size >= MAX_KEYS) for (const [k, b] of buckets) if (b.tokens + ((now - b.at) / 1000) * rate >= burst) buckets.delete(k);
    const b = buckets.get(key) ?? { tokens: burst, at: now };
    b.tokens = Math.min(burst, b.tokens + ((now - b.at) / 1000) * rate);
    b.at = now;
    buckets.set(key, b);
    if (b.tokens >= 1) {
      b.tokens -= 1;
      return 0;
    }
    return Math.ceil((1 - b.tokens) / rate);
  };
}
