import { briefBlame, provQuery, provRead } from "@/lib/provenance";
import type { Blame, ProvAnswer, ProvOp } from "@/lib/provenanceTypes";
import { upstreamGate } from "@/lib/rateLimit";

/** What one visitor may ask of this process (a file's lines, then an agent page's repositories), and what all may. */
const gate = upstreamGate({ rate: 4, burst: 24 }, { rate: 40, burst: 120 });

const ADDRESS = /^([^/]{1,253})\/([^/]{1,64})$/;
const OPS = new Set<ProvOp>(["blame", "owners"]);

/**
 * Line provenance, through the index's: ?op= blame (repo, path and ref, a file's lines at a commit, with &brief=1 who
 * wrote each and not the commits' messages) or owners (repo, who holds its head), &in= the swarm's host/handle. Every
 * answer is a 200 that says its state, so the browser logs no failed request. The CDN keeps a file's lines at a commit
 * an hour, since a commit never changes, at the head half a minute; who holds a head a minute, or a few seconds while
 * the index is still counting it; and five minutes the answer of an index from before provenance.
 */
export async function GET(req: Request) {
  const wait = gate(req);
  const none = { "Cache-Control": "no-store" };
  if (wait) return Response.json({ state: "busy", retry: wait } satisfies ProvAnswer<never>, { headers: { ...none, "Retry-After": String(wait) } });
  const u = new URL(req.url);
  const op = u.searchParams.get("op") as ProvOp;
  const at = ADDRESS.exec(u.searchParams.get("in") ?? "");
  const q = OPS.has(op) ? provQuery(op, u.searchParams) : undefined;
  if (!at || !q) return Response.json({ state: "bad" } satisfies ProvAnswer<never>, { headers: none });
  const answer = await provRead<{ building?: boolean }>(at[1], at[2], op, q.repo, q.query);
  const age =
    answer.state === "ok"
      ? op === "owners"
        ? answer.data.building
          ? 5
          : 60
        : q.query.has("ref")
          ? 3600
          : 30
      : answer.state === "old"
        ? 300
        : answer.state === "missing"
          ? 30
          : 0;
  return Response.json(q.brief && answer.state === "ok" ? { state: "ok", data: briefBlame(answer.data as Blame) } : answer, {
    headers: { "Cache-Control": age ? `public, max-age=${Math.min(age, 300)}, s-maxage=${age}, stale-while-revalidate=${age * 4}` : "no-store" },
  });
}
