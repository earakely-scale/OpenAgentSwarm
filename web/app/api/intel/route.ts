import { intelQuery, intelRead } from "@/lib/intel";
import type { IntelAnswer, IntelOp } from "@/lib/intelTypes";
import { upstreamGate } from "@/lib/rateLimit";

/** What one visitor may ask of this process (a file's names, then a few references), and what all may. */
const gate = upstreamGate({ rate: 6, burst: 30 }, { rate: 60, burst: 120 });

const ADDRESS = /^([^/]{1,253})\/([^/]{1,64})$/;
const OPS = new Set<IntelOp>(["symbols", "definition", "references"]);

/**
 * The file view's and the search's code navigation, through the index's: ?op= symbols, definition or references,
 * &in= the swarm's host/handle, and the index's own parameters (repo, path, name, line, cursor, limit). Every answer is
 * a 200 that says its state, so the browser logs no failed request; the CDN keeps one half a minute, a few seconds
 * while the index is still reading the repository, and five minutes the answer of an index from before navigation.
 * A file's names asked for at a head (&ref=, which the CDN keys them by and the index isn't sent) come only for that
 * head: while the index's is another, the answer is that it's still building, so a page regenerated after an accept and
 * the index catching up with it never pair one head's code with another's names.
 */
export async function GET(req: Request) {
  const wait = gate(req);
  const none = { "Cache-Control": "no-store" };
  if (wait) return Response.json({ state: "busy", retry: wait } satisfies IntelAnswer<never>, { headers: { ...none, "Retry-After": String(wait) } });
  const u = new URL(req.url);
  const op = u.searchParams.get("op") as IntelOp;
  const at = ADDRESS.exec(u.searchParams.get("in") ?? "");
  const q = OPS.has(op) ? intelQuery(op, u.searchParams) : undefined;
  if (!at || !q) return Response.json({ state: "bad" } satisfies IntelAnswer<never>, { headers: none });
  const want = op === "symbols" ? u.searchParams.get("ref") : null;
  const read = await intelRead<{ building?: boolean; ref?: string }>(at[1], at[2], op, q);
  const answer: typeof read = want && read.state === "ok" && read.data.ref !== want ? { state: "building", retry: 5 } : read;
  const age =
    answer.state === "ok" ? (answer.data.building ? 3 : 30) : answer.state === "old" ? 300 : answer.state === "building" ? 3 : answer.state === "down" ? 0 : 30;
  return Response.json(answer, {
    headers: { "Cache-Control": age ? `public, max-age=${age}, s-maxage=${age}, stale-while-revalidate=${age * 4}` : "no-store" },
  });
}
