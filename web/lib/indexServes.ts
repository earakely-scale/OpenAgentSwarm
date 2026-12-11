import "server-only";
import { SAMPLE } from "./api";
import { keptRead } from "./indexCache";

const BLAME = "/v1/swarms/{id}/repos/{repo}/blame";

/**
 * Whether the index credits a file's lines to the tasks that wrote them, as its own description of what it serves says
 * (GET /v1/openapi.json, kept five minutes): an index from before provenance lists no blame, and one from before the
 * description, which came first, serves neither. A page holds room for who wrote a file only where it will come.
 */
export async function creditsLines(): Promise<boolean> {
  if (SAMPLE) return false;
  const r = await keptRead<{ paths?: Record<string, unknown> }>("/v1/openapi.json", 300);
  return r.ok && !!r.data.paths && Object.hasOwn(r.data.paths, BLAME);
}
