import { readInParts, TooLarge } from "./page";
import type { Source } from "./run";

/** How many times a read the site turns away for coming too fast is tried again, each after the wait it names, up to
 * WAIT_MAX_S: the site passes a host's reads on at a pace that spares it, so a long log's run waits its turn. */
const RETRIES = 40;
const WAIT_MAX_S = 30;

async function get(url: string): Promise<Uint8Array> {
  for (let tries = 0; ; tries++) {
    const res = await fetch(url, { signal: AbortSignal.timeout(20_000) });
    if (res.ok) return new Uint8Array(await res.arrayBuffer());
    if (res.status === 429 && tries < RETRIES) {
      const wait = Math.min(WAIT_MAX_S, Math.max(1, Number(res.headers.get("Retry-After")) || 1));
      await new Promise((r) => setTimeout(r, wait * 1000 * (1 + Math.random() / 4)));
      continue;
    }
    let why = `${res.status}`;
    try {
      why = (await res.json()).error ?? why;
    } catch {}
    throw res.status === 413 ? new TooLarge(why) : new Error(why);
  }
}

/**
 * The swarm's log through the site's pass-through of its host (app/api/host). Entries are read as the verifier reads
 * them, a tile's worth from a multiple of 256: a read the host answers in full never changes, so the CDN keeps it. A
 * read too large to pass on whole is read in halves, and one the pass-through turns away while busy is asked again
 * after the wait it names.
 */
export function proxySource(base: string): Source {
  return {
    checkpoint: () => get(`${base}/checkpoint`),
    entries: (from, limit) => readInParts((f, l) => get(`${base}/entries?from=${f}&limit=${l}`), from, limit),
    tile: (path) => get(`${base}/tile/${path}`),
    proof: (from, to) => get(`${base}/proof?from=${from}&to=${to}`),
  };
}
