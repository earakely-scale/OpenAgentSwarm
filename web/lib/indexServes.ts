import "server-only";
import { SAMPLE } from "./api";
import { keptRead } from "./indexCache";

const BLAME = "/v1/swarms/{id}/repos/{repo}/blame";
const SYMBOLS = "/v1/swarms/{id}/symbols";

/** Whether the index's own description of what it serves (GET /v1/openapi.json, kept five minutes) lists a read: one
 * from before the description, which came first, serves none of the reads asked of it here. */
async function serves(path: string): Promise<boolean> {
  if (SAMPLE) return false;
  const r = await keptRead<{ paths?: Record<string, unknown> }>("/v1/openapi.json", 300);
  return r.ok && !!r.data.paths && Object.hasOwn(r.data.paths, path);
}

/**
 * Whether the index credits a file's lines to the tasks that wrote them: an index from before provenance lists no
 * blame. A page holds room for who wrote a file only where it will come.
 */
export const creditsLines = () => serves(BLAME);

/** Whether the index maps the code's declarations, so a result can offer the ones its change added: an index from
 * before code navigation could only answer that it doesn't. */
export const mapsDecls = () => serves(SYMBOLS);
