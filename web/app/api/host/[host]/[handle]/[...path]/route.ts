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

/**
 * Reads of a host this process passes on, past what the CDN already holds: a host is never asked faster than its
 * bucket, and each visitor spends its own first, so no one reader can drain a host's for everyone else.
 */
const perVisitor = limiter(10, 120);
const perHost = limiter(40, 240);

const fail = (status: number, error: string, headers: Record<string, string> = NONE) => Response.json({ error }, { status, headers });

/** A read's query: these names, in this order, with canonical integers and nothing else, so each read has one address. */
function query(url: URL, names: string[]): number[] | undefined {
  const vals = names.map((n) => url.searchParams.get(n) ?? "");
  if (!vals.every((v) => INT.test(v)) || url.search !== `?${names.map((n, i) => `${n}=${vals[i]}`).join("&")}`) return undefined;
  return vals.map(Number);
}

/**
 * The public GETs of a followed swarm's host, for the browser, which the host serves no CORS headers to: the
 * checkpoint, up to PAGE entries within one PAGE of the log, a consistency proof, and a tile. The host is the one the
 * index found the swarm on; nothing else is passed through, and no redirect of the host's is followed. Entries too
 * large to pass on at once answer 413, for the reader to ask for fewer. Tiles, proofs and every entry asked for never
 * change and are kept a year; the rest, seconds.
 */
export async function GET(req: Request, ctx: Ctx) {
  const { host, handle, path } = await ctx.params;
  const url = new URL(req.url);
  const what = path.join("/");
  let upstream: string;
  let max: number;
  let kind: "checkpoint" | "entries" | "proof" | "tile";
  let range: number[] | undefined;
  if (what === "entries") {
    range = query(url, ["from", "limit"]);
    if (!range || range[1] < 1 || Math.floor(range[0] / PAGE) !== Math.floor((range[0] + range[1] - 1) / PAGE))
      return fail(400, `entries are read as ?from=&limit=, at least one and all within one ${PAGE} of the log`);
    [upstream, max, kind] = [`entries${url.search}`, LIMITS.entries, "entries"];
  } else if (what === "proof") {
    const r = query(url, ["from", "to"]);
    if (!r || r[0] < 1 || r[1] < r[0]) return fail(400, "a proof is read as ?from=&to=, from one size to a larger one");
    [upstream, max, kind] = [`proof${url.search}`, LIMITS.proof, "proof"];
  } else if (url.search) return fail(400, "this read takes no query");
  else if (what === "checkpoint") [upstream, max, kind] = ["checkpoint", LIMITS.checkpoint, "checkpoint"];
  else {
    const m = path[0] === "tile" ? TILE.exec(path.slice(1).join("/")) : null;
    if (!m || (m[3] && (Number(m[3]) < 1 || Number(m[3]) > 255))) return fail(404, "not a host read this site passes on");
    [upstream, max, kind] = [what, m[1] === "entries" ? LIMITS.bundle : LIMITS.tile, "tile"];
  }

  const visitor = req.headers.get("x-real-ip") ?? req.headers.get("x-forwarded-for")?.split(",")[0].trim() ?? "";
  const busy = perVisitor(visitor);
  if (busy) return fail(429, "too many reads of swarm hosts from here", { ...NONE, "Retry-After": String(busy) });
  const [h, s] = [decode(host), decode(handle)];
  if (h === undefined || s === undefined) return fail(404, "no such swarm");
  const r = await swarmEntry(h, s);
  if (!r.ok) return r.error === "not found" ? fail(404, "no such swarm") : fail(503, "the index isn't answering");
  const base = hostBase(r.data);
  if (!base) return fail(404, "this swarm's log isn't public");
  const wait = perHost(r.data.host);
  if (wait) return fail(429, "too many reads of this host", { ...NONE, "Retry-After": String(wait) });

  const got = await hostGet(`${base}/${upstream}`, max);
  // Entries too large to pass on stay so: what the host logged never shrinks, so the CDN keeps the 413 too.
  if (!got.ok) return fail(got.status, got.error, got.status === 413 ? IMMUTABLE : NONE);
  let cache: Record<string, string> = IMMUTABLE;
  if (kind === "checkpoint") cache = MOMENT;
  if (range) {
    let n = -1;
    try {
      const list = JSON.parse(new TextDecoder().decode(got.body));
      n = Array.isArray(list) ? list.length : -1;
    } catch {
      return fail(502, "the host's entries aren't JSON");
    }
    // The entries asked for, all there, never change. A range to the end of its PAGE that comes short reaches the
    // log's newest entry, which grows: the CDN keeps it a moment for the explorer that reads it. Another comes short
    // only from a host behind the checkpoint its reader saw, and the next reader mustn't be handed it.
    const [from, limit] = range;
    if (n !== limit) cache = n < limit && (from + limit) % PAGE === 0 ? MOMENT : NONE;
  }
  return new Response(new Uint8Array(got.body), { headers: { "Content-Type": TYPES[kind], ...cache } });
}
