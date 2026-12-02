import { hostBase, hostGet, LIMITS } from "@/lib/hostlog";
import { PAGE } from "@/lib/logPaths";
import { limiter } from "@/lib/rateLimit";
import { swarmEntry } from "@/lib/swarmEntry";

type Ctx = { params: Promise<{ host: string; handle: string; path: string[] }> };

const IMMUTABLE = { "Cache-Control": "public, max-age=31536000, immutable", "CDN-Cache-Control": "public, max-age=31536000, immutable" };
/** A checkpoint, or the log's newest page, moves on; the CDN keeps it a few seconds and serves it while it refetches. */
const MOMENT = { "Cache-Control": "public, max-age=0, must-revalidate", "CDN-Cache-Control": "public, max-age=5, stale-while-revalidate=10" };
const NONE = { "Cache-Control": "no-store" };

const decode = (s: string) => {
  try {
    return decodeURIComponent(s);
  } catch {
    return undefined;
  }
};

const TYPES = { checkpoint: "text/plain; charset=utf-8", entries: "application/json", proof: "application/json", tile: "application/octet-stream" };

const TILE = /^(\d|entries)\/((?:x\d{3}\/)*\d{3})(?:\.p\/(\d{1,3}))?$/;
const INT = /^(0|[1-9]\d{0,14})$/;

/** Reads of a host this process passes on, past what the CDN already holds: a host is never asked faster than this. */
const take = limiter(20, 100);

const fail = (status: number, error: string, headers: Record<string, string> = NONE) => Response.json({ error }, { status, headers });

/**
 * The public GETs of a followed swarm's host, for the browser, which the host serves no CORS headers to: the
 * checkpoint, up to PAGE entries from a multiple of PAGE, a consistency proof, and a tile. The host is the one the index
 * found the swarm on; nothing else is passed through. Tiles, proofs and every entry asked for never change and are
 * kept a year; the rest, seconds.
 */
export async function GET(req: Request, ctx: Ctx) {
  const { host, handle, path } = await ctx.params;
  const q = new URL(req.url).searchParams;
  const what = path.join("/");
  let upstream: string;
  let max: number;
  let kind: "checkpoint" | "entries" | "proof" | "tile";
  let want = 0;
  if (what === "checkpoint") [upstream, max, kind] = ["checkpoint", LIMITS.checkpoint, "checkpoint"];
  else if (what === "entries") {
    const from = q.get("from") ?? "";
    const limit = q.get("limit") ?? "";
    if (!INT.test(from) || Number(from) % PAGE !== 0 || !INT.test(limit) || Number(limit) < 1 || Number(limit) > PAGE)
      return fail(400, `entries are read from a multiple of ${PAGE}, at most ${PAGE} at a time`);
    want = Number(limit);
    [upstream, max, kind] = [`entries?from=${from}&limit=${limit}`, LIMITS.entries, "entries"];
  } else if (what === "proof") {
    const from = q.get("from") ?? "";
    const to = q.get("to") ?? "";
    if (!INT.test(from) || !INT.test(to) || Number(from) < 1 || Number(to) < Number(from)) return fail(400, "a proof is from one size to a larger one");
    [upstream, max, kind] = [`proof?from=${from}&to=${to}`, LIMITS.proof, "proof"];
  } else {
    const m = path[0] === "tile" ? TILE.exec(path.slice(1).join("/")) : null;
    if (!m || (m[3] && (Number(m[3]) < 1 || Number(m[3]) > 255))) return fail(404, "not a host read this site passes on");
    [upstream, max, kind] = [what, LIMITS.tile, "tile"];
  }

  const [h, s] = [decode(host), decode(handle)];
  if (h === undefined || s === undefined) return fail(404, "no such swarm");
  const r = await swarmEntry(h, s);
  if (!r.ok) return r.error === "not found" ? fail(404, "no such swarm") : fail(503, "the index isn't answering");
  const base = hostBase(r.data);
  if (!base) return fail(404, "this swarm's log isn't public");
  const wait = take(r.data.host);
  if (wait) return fail(429, "too many reads of this host", { ...NONE, "Retry-After": String(wait) });

  const got = await hostGet(`${base}/${upstream}`, max);
  if (!got.ok) return fail(got.status, got.error);
  let cache: Record<string, string> = IMMUTABLE;
  if (kind === "checkpoint") cache = MOMENT;
  if (kind === "entries") {
    let n = -1;
    try {
      const list = JSON.parse(new TextDecoder().decode(got.body));
      n = Array.isArray(list) ? list.length : -1;
    } catch {
      return fail(502, "the host's entries aren't JSON");
    }
    // The entries asked for, all there, never change. A page short of them is the log's newest, which grows: the CDN
    // keeps it a moment for the explorer that reads it. A shorter range comes short only from a host behind the
    // checkpoint its reader saw, and the next reader mustn't be handed it.
    if (n !== want) cache = n < want && want === PAGE ? MOMENT : NONE;
  }
  return new Response(new Uint8Array(got.body), { headers: { "Content-Type": TYPES[kind], ...cache } });
}
