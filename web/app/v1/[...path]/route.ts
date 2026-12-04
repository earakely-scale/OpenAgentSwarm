import doc from "@/lib/openapi.json";
import { busy, upstreamGate } from "@/lib/rateLimit";
import { segment } from "@/lib/segment";
import { swarmById, swarmEntry } from "@/lib/swarmEntry";

const INDEX = (process.env.OAS_INDEX_URL || "http://localhost:8094").replace(/\/$/, "");

/** One segment of an address as it was sent: RFC 3986's path characters, and never a dot segment however spelled. */
const SEGMENT = "(?!(?:\\.|%2[eE]){1,2}(?:/|$))[A-Za-z0-9._~!$&'()*+,;=:@%-]+";

type PathItem = { get: { responses: Record<string, unknown> } };

/**
 * Every read the Index API documents but its event stream (a rewrite in next.config.ts passes that on as it comes, and
 * the index bounds streams itself): its template as a pattern over the address as sent, and whether it reads a
 * repository or the search index, which is what documents a 500 or a 503 and costs the index far more than a read it
 * answers from memory. The document is the site's copy of the index's own, so a new endpoint passes once it's copied.
 */
const OPS = Object.entries((doc as unknown as { paths: Record<string, PathItem> }).paths)
  .filter(([path]) => !path.endsWith("/stream"))
  .map(([path, item]) => ({
    re: new RegExp(`^${path.replace(/\./g, "\\.").replace(/\{[^}]+\}/g, SEGMENT)}$`),
    heavy: "500" in item.get.responses || "503" in item.get.responses,
  }));

/** What one visitor may ask of the index through this process past the CDN, and what everyone may. A code page's
 * growth reads up to 40 maps at once, which the heavy burst holds. */
const MEMORY = upstreamGate({ rate: 10, burst: 60 }, { rate: 100, burst: 400 });
const HEAVY = upstreamGate({ rate: 5, burst: 60 }, { rate: 40, burst: 200 });

const MAX_ADDRESS = 4096;
const FIRST_BYTE_MS = 10_000;
const WHOLE_MS = 30_000;
/** Ten times erdos's detail is 8 MB. */
const MAX_BYTES = 16 << 20;

const CORS = { "Access-Control-Allow-Origin": "*", "Access-Control-Expose-Headers": "Retry-After" };
const plain = (status: number, text: string) =>
  new Response(`${text}\n`, { status, headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store", ...CORS } });

/** Whether the swarm an address names is one the directory lists, so a made-up one costs the index no read; when the
 * directory can't be read, as it would be without it. */
async function listed(path: string, q: URLSearchParams): Promise<boolean> {
  const id = /^\/v1\/swarms\/([^/]+)/.exec(path)?.[1];
  const r = id ? await swarmById(segment(id)) : path === "/v1/lookup" ? await swarmEntry(q.get("host") ?? "", q.get("handle") ?? "") : undefined;
  return !r || r.ok || r.error !== "not found";
}

/** Passes the body on as it comes, up to `max` bytes, past which the answer is cut off; `done` when it ends. */
function capped(max: number, done: () => void) {
  let n = 0;
  return new TransformStream<Uint8Array, Uint8Array>({
    transform(chunk, ctl) {
      n += chunk.byteLength;
      if (n > max) return ctl.error(new Error("the index's answer is too large to pass on"));
      ctl.enqueue(chunk);
    },
    flush: done,
  });
}

/**
 * The public Index API at this site's address, as /api-docs documents it: GET, no key, CORS open. Each answer passes
 * through as the index gave it, its status (a 5xx but 503 as 502), type, Cache-Control and body; Vercel's CDN keeps
 * an answer five seconds (one named by a commit an hour) and serves it while it fetches the next. What reaches this
 * process past the CDN, a new address or a query made up to miss it, spends a visitor's bucket and everyone's, and
 * an address no read documents, or one naming a swarm the directory doesn't list, never reaches the index.
 */
export async function GET(req: Request) {
  const url = new URL(req.url);
  const path = url.pathname;
  if (path.length + url.search.length > MAX_ADDRESS) return plain(414, "an Index API address is at most 4 KiB");
  const op = OPS.find((o) => o.re.test(path));
  if (!op) return plain(404, "not a read of the Index API");
  if (!(await listed(path, url.searchParams))) return plain(404, "no such swarm in this index");
  const wait = (op.heavy ? HEAVY : MEMORY)(req);
  if (wait) return busy(wait, { error: "busy", retry: wait }, CORS);

  const ac = new AbortController();
  const first = setTimeout(() => ac.abort(), FIRST_BYTE_MS);
  const whole = setTimeout(() => ac.abort(), WHOLE_MS);
  let res: Response;
  try {
    res = await fetch(INDEX + path + url.search, { cache: "no-store", redirect: "manual", signal: ac.signal, headers: { Accept: "application/json" } });
  } catch {
    clearTimeout(whole);
    return ac.signal.aborted ? plain(504, "the index didn't answer in time") : plain(502, "the index isn't reachable");
  } finally {
    clearTimeout(first);
  }
  const length = Number(res.headers.get("content-length") ?? 0);
  if ((res.status >= 300 && res.status < 400) || (res.status >= 500 && res.status !== 503) || length > MAX_BYTES) {
    clearTimeout(whole);
    await res.body?.cancel();
    return plain(502, length > MAX_BYTES ? "the index's answer is too large to pass on" : "the index couldn't answer this read");
  }
  // A 503 (the index still reading a repository, or out of time) is kept nowhere, and says when to ask again as the
  // index did; an answer that will stand a while is kept as the index says, five seconds when it says nothing.
  const lasting = [200, 400, 404].includes(res.status);
  const kept = res.headers.get("cache-control");
  const cdn = lasting ? (res.status === 200 && kept === "public, max-age=3600" ? "max-age=3600" : "max-age=5, stale-while-revalidate=30") : undefined;
  const retry = res.headers.get("retry-after");
  return new Response(res.body?.pipeThrough(capped(MAX_BYTES, () => clearTimeout(whole))) ?? null, {
    status: res.status,
    headers: {
      "Content-Type": res.headers.get("content-type") ?? "text/plain; charset=utf-8",
      "Cache-Control": lasting ? (kept ?? "public, max-age=5") : "no-store",
      ...(retry && /^\d{1,6}$/.test(retry) ? { "Retry-After": retry } : {}),
      ...CORS,
      ...(cdn ? { "Vercel-CDN-Cache-Control": cdn } : {}),
    },
  });
}
