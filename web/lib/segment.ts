/**
 * A dynamic segment of the address, as a page or layout reads it: Next 16 hands those their segments as the address
 * spelled them, percent-encoded, so this decodes one once. A segment that isn't valid percent-encoding (the proxy turns
 * such an address away, so only a literal `%` gets here) is read as it is, which names nothing that isn't there.
 */
export function segment(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

type Params = Record<string, string | string[] | undefined>;

/**
 * A route's params spelled as a page's are. generateMetadata, route handlers and image routes are handed the same
 * segments already decoded once, so a loader that decodes with segment() would turn an address encoded twice
 * (`erdo%2573`) into another one (`erdos`): spelled back first, every segment is decoded exactly once wherever it's read.
 */
export async function spelled<P extends Params>(params: Promise<P>): Promise<P> {
  const p = await params;
  const out: Params = {};
  for (const [k, v] of Object.entries(p)) out[k] = Array.isArray(v) ? v.map(encodeURIComponent) : v === undefined ? v : encodeURIComponent(v);
  return out as P;
}
