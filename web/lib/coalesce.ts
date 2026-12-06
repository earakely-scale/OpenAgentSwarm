import "server-only";

type Entry = { until: number; value?: unknown; pending?: Promise<unknown> };

const entries = new Map<string, Entry>();
/** Past this many keys, the expired ones are dropped: a key is a swarm id that may never be asked for again. */
const MAX_KEYS = 2000;

/** Whether a caller of `key` would be answered now without a read of its own: one is in flight, or still fresh. */
export function shared(key: string): boolean {
  const e = entries.get(key);
  return !!e && (!!e.pending || performance.now() < e.until);
}

/**
 * One read for every caller in this process: those who ask while a read runs share it, and those who ask within
 * `ttl(result)` ms of its end get its result. Unlike the fetch cache, a result is never served past its time, so the
 * CDN in front of a route adds the only other wait; and a failed read is kept too, so a down index sees one attempt
 * per `ttl` however many viewers ask. Its times are the monotonic clock's, as the rate limiter's are: a clock set back
 * (or stopped, as the visual mode's is) never keeps a result past its time.
 */
export function coalesce<T>(key: string, ttl: (v: T) => number, read: () => Promise<T>): Promise<T> {
  const now = performance.now();
  const e = entries.get(key);
  if (e?.pending) return e.pending as Promise<T>;
  if (e && now < e.until) return Promise.resolve(e.value as T);
  if (entries.size >= MAX_KEYS) for (const [k, x] of entries) if (!x.pending && x.until <= now) entries.delete(k);
  const pending = read().then(
    (value) => {
      entries.set(key, { until: performance.now() + ttl(value), value });
      return value;
    },
    (err: unknown) => {
      entries.delete(key);
      throw err;
    },
  );
  entries.set(key, { until: 0, pending });
  return pending;
}
