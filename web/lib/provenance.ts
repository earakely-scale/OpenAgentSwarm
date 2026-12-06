import "server-only";
import { SAMPLE } from "./api";
import type { Blame, BriefBlame, ProvAnswer, ProvOp } from "./provenanceTypes";
import { listedSwarm } from "./swarmEntry";

const INDEX = (process.env.OAS_INDEX_URL || "http://localhost:8094").replace(/\/$/, "");
const TIMEOUT_MS = 16_000;
const REF = /^[0-9a-f]{7,64}$/;

/**
 * The index's question for an operation, or none when one of its parameters is out of bounds; `brief` for a blame
 * answered as BriefBlame.
 */
export function provQuery(op: ProvOp, q: URLSearchParams): { repo: string; query: URLSearchParams; brief: boolean } | undefined {
  const repo = q.get("repo") ?? "";
  if (!repo || repo.length > 200 || repo.includes("\0")) return undefined;
  const out = new URLSearchParams();
  if (op === "blame") {
    const path = q.get("path") ?? "";
    const ref = q.get("ref") ?? "";
    if (!path || path.length > 1024 || path.includes("\0") || (ref && !REF.test(ref))) return undefined;
    out.set("path", path);
    if (ref) out.set("ref", ref);
  }
  return { repo, query: out, brief: op === "blame" && q.get("brief") === "1" };
}

/** A blame as a file's life reads it: what the index answered, the commits' messages and times left out. */
export const briefBlame = (b: Blame): BriefBlame => ({
  repo: b.repo,
  path: b.path,
  ref: b.ref,
  head: b.head,
  lines: b.lines,
  blamed: b.blamed,
  skipped: b.skipped,
  ranges: b.ranges,
  commits: b.commits.map(({ sha, path, change }) => ({ sha, path, change })),
  changes: b.changes.map(({ task, title, author, harness, reviewer, reviewer_harness, accepted }) => ({ task, title, author, harness, reviewer, reviewer_harness, accepted })),
});

/**
 * A swarm's line provenance from the index, by its host and handle. An index from before it answers its mux's own
 * not-found, which says so; one rebuilding the repository, or out of time with the swarm's other files, answers 503
 * with when to try again. It isn't kept in Next's data cache: /api/provenance's own Cache-Control has the CDN keep each
 * answer as long as it should.
 */
export async function provRead<T>(host: string, handle: string, op: ProvOp, repo: string, q: URLSearchParams): Promise<ProvAnswer<T>> {
  if (SAMPLE) return { state: "old" };
  const r = await listedSwarm(host, handle);
  if (!r.ok) return r.error === "not found" ? { state: "missing" } : { state: "down" };
  if (!r.data.followed || !r.data.repositories.some((x) => x.name === repo)) return { state: "missing" };
  try {
    const url = `${INDEX}/v1/swarms/${encodeURIComponent(r.data.id)}/repos/${encodeURIComponent(repo)}/${op}?${q}`;
    const res = await fetch(url, { cache: "no-store", signal: AbortSignal.timeout(TIMEOUT_MS) });
    if (res.status === 404) return (await res.text()).startsWith("404 page not found") ? { state: "old" } : { state: "missing" };
    if (res.status === 400) return { state: "bad" };
    if (res.status === 503) {
      const wait = Number(res.headers.get("retry-after"));
      return { state: "busy", retry: wait > 0 ? Math.min(wait, 30) : 5 };
    }
    if (!res.ok) return { state: "down" };
    return { state: "ok", data: (await res.json()) as T };
  } catch {
    return { state: "down" };
  }
}
