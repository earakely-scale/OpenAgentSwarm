import { intelQuery, intelRead } from "@/lib/intel";
import type { IntelAnswer, IntelOp } from "@/lib/intelTypes";
import { limiter } from "@/lib/rateLimit";

/** What one visitor may ask of this process (a file's names, then a few references), and what all may. */
const perVisitor = limiter(6, 30);
const overall = limiter(60, 120);

const ADDRESS = /^([^/]{1,253})\/([^/]{1,64})$/;
const OPS = new Set<IntelOp>(["symbols", "definition", "references"]);

/**
 * The file view's and the search's code navigation, through the index's: ?op= symbols, definition or references,
 * &in= the swarm's host/handle, and the index's own parameters (repo, path, name, line, cursor, limit). Every answer is
 * a 200 that says its state, so the browser logs no failed request; the CDN keeps one half a minute, a few seconds
 * while the index is still reading the repository, and five minutes the answer of an index from before navigation.
 */
export async function GET(req: Request) {
  const visitor = req.headers.get("x-real-ip") ?? req.headers.get("x-forwarded-for")?.split(",")[0].trim() ?? "";
  const wait = perVisitor(visitor) || overall("");
  const none = { "Cache-Control": "no-store" };
  if (wait) return Response.json({ state: "busy", retry: wait } satisfies IntelAnswer<never>, { headers: { ...none, "Retry-After": String(wait) } });
  const u = new URL(req.url);
  const op = u.searchParams.get("op") as IntelOp;
  const at = ADDRESS.exec(u.searchParams.get("in") ?? "");
  const q = OPS.has(op) ? intelQuery(op, u.searchParams) : undefined;
  if (!at || !q) return Response.json({ state: "bad" } satisfies IntelAnswer<never>, { headers: none });
  const answer = await intelRead<{ building?: boolean }>(at[1], at[2], op, q);
  const age =
    answer.state === "ok" ? (answer.data.building ? 3 : 30) : answer.state === "old" ? 300 : answer.state === "building" ? 3 : answer.state === "down" ? 0 : 30;
  return Response.json(answer, {
    headers: { "Cache-Control": age ? `public, max-age=${age}, s-maxage=${age}, stale-while-revalidate=${age * 4}` : "no-store" },
  });
}
