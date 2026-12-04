import "server-only";

/**
 * A request's body as text, read no further than `max` bytes, whatever its Content-Length says or leaves out (a
 * chunked body names none): undefined past it, so a client can't make the route hold more than that.
 */
export async function textUpTo(req: Request, max: number): Promise<string | undefined> {
  const reader = req.body?.getReader();
  if (!reader) return "";
  const parts: Uint8Array[] = [];
  let n = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    n += value.byteLength;
    if (n > max) {
      await reader.cancel();
      return undefined;
    }
    parts.push(value);
  }
  const all = new Uint8Array(n);
  let at = 0;
  for (const p of parts) {
    all.set(p, at);
    at += p.byteLength;
  }
  return new TextDecoder().decode(all);
}
