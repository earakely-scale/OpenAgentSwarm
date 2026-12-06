import { findEverywhere, findIn, readQuery } from "@/lib/find";
import type { FindAnswer } from "@/lib/findTypes";
import { upstreamGate } from "@/lib/rateLimit";

/** What one visitor may ask of this process (a typist's pace, debounced, with room for paging), and what all may. */
const gate = upstreamGate({ rate: 3, burst: 12 }, { rate: 30, burst: 60 });

const ADDRESS = /^([^/]{1,253})\/([^/]{1,64})$/;

/**
 * The search pages' search, through the index's: ?q= the words and phrases (100 characters count), &in= the
 * host/handle of one swarm (else every followed swarm), &kind= code, decls, tasks or talk, for one swarm's code and
 * declarations &repo=, &path= (the start of a path) and &lang=, for declarations &decl_kind= and &holder=, and
 * &cursor= for the next page. Code snippets and declarations' signatures come with their colours. The CDN keeps an
 * answer half a minute, or two seconds while the index is still reading a head or counting a page's uses. Every answer
 * is a 200 that says its state, so the browser logs no failed request: past either limit it is busy, with when to try
 * again in Retry-After, and an index that can't be read, one from before search, or one from before declarations, is
 * said the same way.
 */
export async function GET(req: Request) {
  const wait = gate(req);
  if (wait) return Response.json({ state: "busy", retry: wait } satisfies FindAnswer, { headers: { "Retry-After": String(wait), "Cache-Control": "no-store" } });
  const u = new URL(req.url);
  const f = readQuery(u);
  if (!f) return Response.json({ state: "bad" } satisfies FindAnswer, { headers: { "Cache-Control": "no-store" } });
  const at = ADDRESS.exec(u.searchParams.get("in") ?? "");
  const answer = at ? await findIn(at[1], at[2], f) : await findEverywhere({ q: f.q, kind: f.kind, lang: f.lang, declKind: f.declKind, holder: f.holder });
  const keep =
    answer.state === "down" ||
    (answer.state === "ok" && (answer.partial || !!answer.results.uses_left || answer.results.repos.some((r) => r.building || r.holders === "counting")));
  return Response.json(answer, {
    headers: { "Cache-Control": keep ? "public, max-age=2, s-maxage=2" : "public, max-age=30, s-maxage=30, stale-while-revalidate=120" },
  });
}
