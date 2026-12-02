import type { Source } from "./run";

/** How many times a read the site turns away for coming too fast is tried again, each after the wait it names. */
const RETRIES = 40;

async function get(url: string): Promise<Uint8Array> {
  let res = await fetch(url, { signal: AbortSignal.timeout(20_000) });
  // The site passes a host's reads on at a pace that spares it: a long log's run waits its turn rather than stopping.
  for (let k = 0; res.status === 429 && k < RETRIES; k++) {
    const wait = Math.min(30, Math.max(1, Number(res.headers.get("Retry-After")) || 1));
    await new Promise((r) => setTimeout(r, wait * 1000 * (1 + Math.random() / 4)));
    res = await fetch(url, { signal: AbortSignal.timeout(20_000) });
  }
  if (!res.ok) {
    let why = `${res.status}`;
    try {
      why = (await res.json()).error ?? why;
    } catch {}
    throw new Error(why);
  }
  return new Uint8Array(await res.arrayBuffer());
}

/**
 * The swarm's log through the site's pass-through of its host (app/api/host). Entries are read as the verifier reads
 * them, a tile's worth from a multiple of 256: a read the host answers in full never changes, so the CDN keeps it.
 */
export function proxySource(base: string): Source {
  return {
    checkpoint: () => get(`${base}/checkpoint`),
    entries: (from, limit) => get(`${base}/entries?from=${from}&limit=${limit}`),
    tile: (path) => get(`${base}/tile/${path}`),
    proof: (from, to) => get(`${base}/proof?from=${from}&to=${to}`),
  };
}
