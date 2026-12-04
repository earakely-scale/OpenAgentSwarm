import { killSource, workerSource } from "@/lib/pwa/worker";
import { workerOff } from "@/lib/pwa/switch";

/** Written once per build: each build's worker differs from the last, which is how browsers find a new one. */
export const dynamic = "force-static";

export function GET() {
  const body = workerOff() ? killSource() : workerSource(process.env.OAS_BUILD ?? "dev");
  return new Response(body, {
    headers: {
      "Content-Type": "text/javascript; charset=utf-8",
      // Browsers check for a new worker on each visit; nothing on the way may answer for the site.
      "Cache-Control": "no-cache",
    },
  });
}
