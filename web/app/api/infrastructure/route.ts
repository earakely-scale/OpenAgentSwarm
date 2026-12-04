import { freshInfra } from "@/lib/infra/read";

/**
 * Every host the registry and the index know, the swarms each serves and the witnesses, standbys and relays those
 * swarms name, each with the check the status route makes of it now (lib/infra/read.ts). The infrastructure pages poll
 * it every 30 s. As the status route does, the CDN keeps an answer 30 s and this process shares one for 15.
 */
export async function GET() {
  return Response.json(await freshInfra(), {
    headers: { "Cache-Control": "public, max-age=0, must-revalidate", "CDN-Cache-Control": "public, max-age=30, stale-while-revalidate=30" },
  });
}
