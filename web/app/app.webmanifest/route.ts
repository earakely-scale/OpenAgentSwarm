import { manifest } from "@/lib/pwa/manifest";

/** Written once per build: the manifest is the same for every visitor, which is what browsers check an installed app by. */
export const dynamic = "force-static";

export function GET() {
  return new Response(JSON.stringify(manifest()), {
    headers: {
      "Content-Type": "application/manifest+json; charset=utf-8",
      "Cache-Control": "public, max-age=3600, s-maxage=300, stale-while-revalidate=3600",
    },
  });
}
