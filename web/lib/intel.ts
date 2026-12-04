import "server-only";
import { SAMPLE } from "./api";
import type { IntelAnswer, IntelOp } from "./intelTypes";
import { listedSwarm } from "./swarmEntry";

const INDEX = (process.env.OAS_INDEX_URL || "http://localhost:8094").replace(/\/$/, "");
const TIMEOUT_MS = 6000;

/** The parameters each operation passes to the index, as /api/intel takes them. */
const PARAMS: Record<IntelOp, string[]> = {
  symbols: ["repo", "path"],
  definition: ["repo", "name", "path", "line"],
  references: ["repo", "name", "path", "cursor", "limit"],
};

/** An address's parameters as the index takes them, or none when one is out of bounds. */
export function intelQuery(op: IntelOp, q: URLSearchParams): URLSearchParams | undefined {
  const out = new URLSearchParams();
  for (const k of PARAMS[op]) {
    const v = q.get(k);
    if (v === null || v === "") continue;
    if (v.length > 1024 || v.includes("\0")) return undefined;
    out.set(k, v);
  }
  return out.get("repo") ? out : undefined;
}

/**
 * The index's code navigation of one swarm, by its host and handle. An index from before it answers its mux's own
 * not-found, which says so; one still reading the repository answers 503 with when to try again. It isn't kept in
 * Next's data cache: /api/intel's own Cache-Control has the CDN keep each answer as long as it should.
 */
export async function intelRead<T>(host: string, handle: string, op: IntelOp, q: URLSearchParams): Promise<IntelAnswer<T>> {
  if (SAMPLE) return { state: "old" };
  const r = await listedSwarm(host, handle);
  if (!r.ok) return r.error === "not found" ? { state: "missing" } : { state: "down" };
  if (!r.data.followed) return { state: "missing" };
  try {
    const res = await fetch(`${INDEX}/v1/swarms/${encodeURIComponent(r.data.id)}/${op}?${q}`, { cache: "no-store", signal: AbortSignal.timeout(TIMEOUT_MS) });
    if (res.status === 404) return (await res.text()).startsWith("404 page not found") ? { state: "old" } : { state: "missing" };
    if (res.status === 400) return { state: "bad" };
    if (res.status === 503) {
      const wait = Number(res.headers.get("retry-after"));
      return (await res.text()).includes("still reading") ? { state: "building", retry: wait > 0 ? Math.min(wait, 30) : 5 } : { state: "down" };
    }
    if (!res.ok) return { state: "down" };
    return { state: "ok", data: (await res.json()) as T };
  } catch {
    return { state: "down" };
  }
}
