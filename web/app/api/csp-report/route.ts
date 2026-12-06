import { textUpTo } from "@/lib/body";
import { limiter, visitorOf } from "@/lib/rateLimit";

export const dynamic = "force-dynamic";

const MAX_BYTES = 8192;
/** A page reports each thing the policy refuses it, so a broken one sends a burst; past that, one every two seconds a
 * visitor, and past everyone's share a page broken under heavy traffic can't flood the log. */
const perVisitor = limiter(0.5, 20);
const overall = limiter(5, 100);

const own = (o: object, k: string): unknown => (Object.hasOwn(o, k) ? (o as Record<string, unknown>)[k] : undefined);
const isObject = (v: unknown): v is object => !!v && typeof v === "object" && !Array.isArray(v);
const num = (v: unknown) => (typeof v === "number" && Number.isInteger(v) && v >= 0 && v <= 1e9 ? v : 0);
const word = (v: unknown) => (typeof v === "string" && /^[a-z-]{1,40}$/.test(v) ? v : "");
const answer = (status: number) => new Response(null, { status, headers: { "Cache-Control": "no-store" } });

/** An address as the log keeps it, without the query or fragment, which may hold what a visitor typed: a path on the
 * site's own host, an origin and path on another, a scheme alone for one with no host (a blob, an extension's script),
 * and a browser's keyword (inline, eval, trusted-types-sink) as it is. */
function place(v: unknown, site: string) {
  if (typeof v !== "string" || !v) return "";
  if (/^[a-z-]{1,40}$/.test(v)) return v;
  if (!URL.canParse(v)) return "";
  const u = new URL(v);
  if (u.protocol !== "http:" && u.protocol !== "https:") return u.protocol;
  return `${u.host === site ? "" : u.origin}${u.pathname}`.slice(0, 300);
}

/**
 * A violation of the site's Content-Security-Policy (lib/csp.ts) a visitor's browser met, written to the site's log
 * with the deployment it ran: none should ever arrive, as the e2e suite fails on any. Browsers send each as
 * application/csp-report, which another site's page can't send without a preflight this route never answers, so what
 * arrives is a browser's report or a client's own claim, bounded by its limit. Another site may name this route its
 * own report-uri, so its browsers report here too: only addresses on the host the report was sent to (the Host a
 * browser names, which on Vercel is the domain it asked) read as paths, and the rest keep their origin. Next's own
 * address for the request names the host it listens on, not that one. Nothing is kept but the line.
 */
export async function POST(req: Request) {
  if (!/^application\/csp-report\b/i.test(req.headers.get("content-type") ?? "")) return answer(415);
  const wait = perVisitor(visitorOf(req));
  if (wait) return new Response(null, { status: 429, headers: { "Retry-After": String(wait) } });
  if (Number(req.headers.get("content-length")) > MAX_BYTES) return answer(413);
  const text = await textUpTo(req, MAX_BYTES);
  if (text === undefined) return answer(413);
  let r: unknown;
  try {
    const body: unknown = JSON.parse(text);
    r = isObject(body) ? own(body, "csp-report") : undefined;
  } catch {
    return answer(400);
  }
  if (!isObject(r)) return answer(400);
  const full = overall("");
  if (full) return new Response(null, { status: 429, headers: { "Retry-After": String(full) } });
  const site = req.headers.get("host") ?? "";
  const sample = own(r, "script-sample");
  const report = {
    directive: word(own(r, "effective-directive")) || word(own(r, "violated-directive")),
    disposition: own(r, "disposition") === "report" ? "report" : "enforce",
    page: place(own(r, "document-uri"), site),
    blocked: place(own(r, "blocked-uri"), site),
    source: place(own(r, "source-file"), site),
    line: num(own(r, "line-number")),
    column: num(own(r, "column-number")),
    sample: typeof sample === "string" ? sample.replace(/[\u0000-\u001f\u007f-\u009f]/g, " ").slice(0, 80) : "",
    commit: process.env.VERCEL_GIT_COMMIT_SHA?.slice(0, 12) ?? "",
  };
  console.warn(`csp-violation ${JSON.stringify(report)}`);
  return answer(204);
}
