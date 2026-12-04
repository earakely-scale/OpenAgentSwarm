import { clip, swarmPath } from "@/lib/format";
import { upstreamGate } from "@/lib/rateLimit";
import { EMBED, oembedHTML, SITE } from "@/lib/share";
import { listedSwarm } from "@/lib/swarmEntry";

/** A CMS asks once for a pasted link, and the CDN keeps each answer five minutes. */
const gate = upstreamGate({ rate: 5, burst: 30 }, { rate: 30, burst: 120 });

const headers = { "Cache-Control": "public, max-age=300, s-maxage=300, stale-while-revalidate=600", "Access-Control-Allow-Origin": "*" };
const fail = (status: number, error: string) =>
  Response.json({ error }, { status, headers: { ...headers, "Cache-Control": status >= 500 ? "no-store" : headers["Cache-Control"] } });

/** The swarm a page's address names, on this site or the one it serves: /s/<host>/<handle>, or any page under it. */
function swarmOf(raw: string, req: Request): { host: string; handle: string } | undefined {
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    return undefined;
  }
  const ours = [new URL(SITE).host, new URL(req.url).host];
  if (!/^https?:$/.test(u.protocol) || !ours.includes(u.host)) return undefined;
  const m = u.pathname.match(/^\/(?:s|embed)\/([^/]+)\/([^/]+)(?:\/|$)/);
  if (!m) return undefined;
  try {
    return { host: decodeURIComponent(m[1]), handle: decodeURIComponent(m[2]) };
  } catch {
    return undefined;
  }
}

const dimension = (v: string | null) => {
  const n = Math.floor(Number(v));
  return Number.isFinite(n) && n > 0 ? n : undefined;
};

/** oEmbed for swarm pages: a rich embed of the swarm's live orbit, as blogs and CMSs ask for it from a pasted link. Only
 * a swarm the directory lists is read. */
export async function GET(req: Request) {
  const q = new URL(req.url).searchParams;
  const format = q.get("format") ?? "json";
  if (format !== "json") return fail(501, "only format=json is served");
  const at = swarmOf(q.get("url") ?? "", req);
  if (!at) return fail(404, "not a swarm page on this site");
  const wait = gate(req);
  if (wait) return Response.json({ error: "busy" }, { status: 429, headers: { ...headers, "Cache-Control": "no-store", "Retry-After": String(wait) } });
  const r = await listedSwarm(at.host, at.handle);
  if (!r.ok) return fail(r.error === "not found" ? 404 : 503, r.error);
  const d = r.data;
  const maxW = dimension(q.get("maxwidth"));
  const maxH = dimension(q.get("maxheight"));
  let width = Math.min(EMBED.width, maxW ?? EMBED.width);
  let height = Math.round((width * EMBED.height) / EMBED.width);
  if (maxH && height > maxH) {
    height = maxH;
    width = Math.min(width, Math.round((height * EMBED.width) / EMBED.height));
  }
  return Response.json(
    {
      version: "1.0",
      type: "rich",
      provider_name: "OpenAgentSwarms",
      provider_url: SITE,
      title: clip(d.name, 120),
      author_name: d.host,
      author_url: SITE + swarmPath(d),
      html: oembedHTML(d, width, height),
      width,
      height,
      thumbnail_url: `${SITE}${swarmPath(d)}/opengraph-image`,
      thumbnail_width: 1200,
      thumbnail_height: 630,
      cache_age: 300,
    },
    { headers },
  );
}
