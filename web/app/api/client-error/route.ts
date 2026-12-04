import { textUpTo } from "@/lib/body";
import { limiter, visitorOf } from "@/lib/rateLimit";

export const dynamic = "force-dynamic";

const MAX_BYTES = 8192;
/** What one browser may report (a page sends at most five), and what this instance logs from every browser at once:
 * past the first one client is turned away without spending the rest's share, and past the second a broken page under
 * heavy traffic can't flood the log. */
const perVisitor = limiter(0.2, 10);
const overall = limiter(2, 120);

const str = (v: unknown, n: number) => (typeof v === "string" ? v.slice(0, n) : "");
const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? Math.trunc(v) : 0);
const busy = (wait: number) => new Response(null, { status: 429, headers: { "Retry-After": String(wait) } });

/**
 * An error a visitor's browser met on this site, written to the site's log with the deployment it ran. A browser says
 * when another site's page sends one (Sec-Fetch-Site), which is turned away; any other client can claim anything, so
 * what it sends is bounded by its own limit.
 */
export async function POST(req: Request) {
  const site = req.headers.get("sec-fetch-site");
  if (site && site !== "same-origin") return new Response(null, { status: 403 });
  const visitor = visitorOf(req);
  const wait = perVisitor(visitor);
  if (wait) return busy(wait);
  if (Number(req.headers.get("content-length")) > MAX_BYTES) return new Response(null, { status: 413 });
  const text = await textUpTo(req, MAX_BYTES);
  if (text === undefined) return new Response(null, { status: 413 });
  let r: Record<string, unknown>;
  try {
    const v: unknown = JSON.parse(text);
    if (!v || typeof v !== "object" || Array.isArray(v)) return new Response(null, { status: 400 });
    r = v as Record<string, unknown>;
  } catch {
    return new Response(null, { status: 400 });
  }
  const full = overall("");
  if (full) return busy(full);
  const report = {
    kind: r.kind === "rejection" ? "rejection" : "error",
    message: str(r.message, 500),
    stack: str(r.stack, 2000),
    source: str(r.source, 200),
    line: num(r.line),
    col: num(r.col),
    path: str(r.path, 300),
    commit: process.env.VERCEL_GIT_COMMIT_SHA?.slice(0, 12) ?? "",
  };
  console.error(`client-error ${JSON.stringify(report)}`);
  return new Response(null, { status: 204, headers: { "Cache-Control": "no-store" } });
}
