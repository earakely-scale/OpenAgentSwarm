import { segment } from "@/lib/segment";
import { chunks, parseChild, swarmEntries, urlset } from "@/lib/sitemaps";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

/** As often as the pages it lists, whose reads of the index it shares. */
export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

const missing = () => new Response("not found", { status: 404 });

/** One of a followed swarm's sitemaps: its pages of one kind, one chunk of them. */
export async function GET(_req: Request, { params }: { params: Promise<SwarmParams & { file: string }> }) {
  const which = parseChild(segment((await params).file));
  if (!which) return missing();
  const r = await loadSwarm(params);
  if (!r.ok) {
    if (r.error === "not found") return missing();
    // Thrown, so the copy served stays the last one that read the swarm.
    throw new Error(`sitemap: the index isn't answering: ${r.error}`);
  }
  if (!r.data.followed) return missing();
  const part = chunks(await swarmEntries(r.data, which.kind))[which.i];
  return part ? urlset(part) : missing();
}
