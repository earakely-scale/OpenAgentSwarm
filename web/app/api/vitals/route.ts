import { limiter } from "@/lib/rateLimit";
import { rating, VITALS, VITALS_MAX, type VitalName } from "@/lib/vitalsShape";

export const dynamic = "force-dynamic";

const MAX_BYTES = 8192;
/** A page sends a report each time it's hidden, so a visitor sends a few a page; past those, one every ten seconds. */
const perVisitor = limiter(0.1, 8);
const overall = limiter(5, 300);

/** Automated browsers (crawlers, Lighthouse, the monitor's and tests' headless Chrome) aren't visitors. A crawler's
 * name ends in "bot" before a slash, a hyphen, a semicolon or a bracket, where a phone's (a CUBOT X30) doesn't. */
const ROBOT = /bot(?:[/;)-]|$)|crawl|spider|slurp|lighthouse|headless|pagespeed/i;
const NAV = new Set(["navigate", "reload", "back-forward", "back-forward-cache", "prerender", "restore", "soft-navigation"]);
const NET = new Set(["slow-2g", "2g", "3g", "4g"]);
const WORDS = new Map([
  ["type", new Set(["pointer", "keyboard"])],
  ["state", new Set(["loading", "dom-interactive", "dom-content-loaded", "complete"])],
]);
const TIMES = ["ttfb", "loadDelay", "loadTime", "renderDelay", "inputDelay", "processing", "presentation", "scriptTime", "at", "waiting", "cache", "connect"];
const CEILING: Record<VitalName, number> = { CLS: 100, FCP: 600_000, INP: 600_000, LCP: 600_000, TTFB: 600_000 };

const own = (o: object, k: string): unknown => (Object.hasOwn(o, k) ? (o as Record<string, unknown>)[k] : undefined);
const isObject = (v: unknown): v is object => !!v && typeof v === "object" && !Array.isArray(v);
const time = (v: unknown) => (typeof v === "number" && Number.isFinite(v) && v >= 0 && v <= 600_000 ? Math.round(v) : undefined);
/** A path as the site serves it, from its first slash and without its query or fragment, which aren't kept. */
const pathOnly = (v: unknown) => {
  const p = typeof v === "string" ? v.split(/[?#]/)[0] : "";
  return p.startsWith("/") && !p.startsWith("//") ? p.slice(0, 300) : undefined;
};

/** What a page said explains one metric, kept only in the shapes lib/vitals.ts sends. */
function why(v: unknown) {
  if (!isObject(v)) return undefined;
  const out: Record<string, string | number> = {};
  for (const k of ["target", "script"]) {
    const t = own(v, k);
    if (typeof t === "string" && t) out[k] = t.slice(0, 120);
  }
  for (const [k, allowed] of WORDS) {
    const w = own(v, k);
    if (typeof w === "string" && allowed.has(w)) out[k] = w;
  }
  for (const k of TIMES) {
    const t = time(own(v, k));
    if (t !== undefined) out[k] = t;
  }
  return Object.keys(out).length ? out : undefined;
}

const busy = (wait: number) => new Response(null, { status: 429, headers: { "Retry-After": String(wait) } });
const done = () => new Response(null, { status: 204, headers: { "Cache-Control": "no-store" } });

/**
 * The Core Web Vitals a visitor's browser measured on this site's pages (lib/vitals.ts), written to the site's log a
 * line a metric, `web-vital {...}`, for scripts/vitals.mjs to summarise. Like /api/client-error, it takes reports from
 * the site's own pages only and bounds what any one client can make it write.
 */
export async function POST(req: Request) {
  const site = req.headers.get("sec-fetch-site");
  if (site && site !== "same-origin") return new Response(null, { status: 403 });
  if (ROBOT.test(req.headers.get("user-agent") ?? "")) return done();
  const visitor = req.headers.get("x-real-ip") ?? req.headers.get("x-forwarded-for")?.split(",")[0].trim() ?? "";
  const wait = perVisitor(visitor);
  if (wait) return busy(wait);
  if (Number(req.headers.get("content-length")) > MAX_BYTES) return new Response(null, { status: 413 });
  const text = await req.text();
  if (text.length > MAX_BYTES) return new Response(null, { status: 413 });
  let body: unknown;
  try {
    body = JSON.parse(text);
  } catch {
    return new Response(null, { status: 400 });
  }
  const list = isObject(body) ? own(body, "m") : undefined;
  if (!Array.isArray(list) || list.length === 0 || list.length > VITALS_MAX) return new Response(null, { status: 400 });
  const full = overall("");
  if (full) return busy(full);

  const width = own(body as object, "width");
  const net = own(body as object, "net");
  const at = new Date().toISOString();
  const commit = process.env.VERCEL_GIT_COMMIT_SHA?.slice(0, 12) ?? "";
  const device = {
    width: typeof width === "number" && Number.isFinite(width) && width > 0 && width < 100_000 ? Math.round(width) : undefined,
    net: typeof net === "string" && NET.has(net) ? net : undefined,
  };
  for (const m of list) {
    if (!isObject(m)) continue;
    const name = own(m, "name");
    const value = own(m, "value");
    const path = pathOnly(own(m, "path"));
    const nav = own(m, "nav");
    if (typeof name !== "string" || !(VITALS as readonly string[]).includes(name) || !path) continue;
    const n = name as VitalName;
    if (typeof value !== "number" || !Number.isFinite(value) || value < 0 || value > CEILING[n]) continue;
    const v = n === "CLS" ? Math.round(value * 1000) / 1000 : Math.round(value);
    const line = { at, commit, path, name: n, value: v, rating: rating(n, v), nav: typeof nav === "string" && NAV.has(nav) ? nav : undefined, ...device, why: why(own(m, "why")) };
    console.log(`web-vital ${JSON.stringify(line)}`);
  }
  return done();
}
