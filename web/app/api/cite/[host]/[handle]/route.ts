import type { CiteWork } from "@/lib/citation";
import { swarmWork } from "@/lib/citeWork";
import { declWork, readDecl } from "@/lib/declRead";
import { upstreamGate } from "@/lib/rateLimit";
import { spelled } from "@/lib/segment";
import { listedSwarm } from "@/lib/swarmEntry";
import { Busy } from "@/lib/unnamed";

type Ctx = { params: Promise<{ host: string; handle: string }> };
/** `busy` is this site's budget spent, `reading` the index still reading the code at its latest change, `uncredited` a
 * declaration whose lines the index doesn't credit, which names no authors to cite. */
type Answer = { state: "ok"; work: CiteWork } | { state: "old" | "missing" | "down" | "busy" | "reading" | "uncredited" | "bad"; retry?: number };

/** A declaration's citation reads the index up to six times, most of them kept; a swarm's, its view, which pages share.
 * A visitor cites four declarations at once, then one every six seconds. */
const gate = upstreamGate({ rate: 1, burst: 24 }, { rate: 8, burst: 48 });

const decode = (s: string) => {
  try {
    return decodeURIComponent(s);
  } catch {
    return undefined;
  }
};

const answer = (a: Answer, age: number) =>
  Response.json(a, { headers: { "Cache-Control": age ? `public, max-age=${age}, s-maxage=${age}, stale-while-revalidate=${age * 4}` : "no-store" } });

/**
 * What the cite sheet cites where a page has no work of its own to hand it: a swarm (?of=swarm), from its share menu,
 * or a declaration (?of=decl&repo=&name=, and &path= among files that declare the same name), from the code views and
 * the declarations search. Every answer is a 200 that says its state, as /api/intel's are.
 */
export async function GET(req: Request, ctx: Ctx) {
  const { host, handle } = await spelled(ctx.params);
  const [h, s] = [decode(host), decode(handle)];
  const q = new URL(req.url).searchParams;
  const of = q.get("of");
  if (h === undefined || s === undefined || (of !== "swarm" && of !== "decl")) return answer({ state: "bad" }, 0);
  const wait = gate(req, of === "decl" ? 6 : 1);
  if (wait) return answer({ state: "busy", retry: wait }, 0);
  const r = await listedSwarm(h, s);
  if (!r.ok) return answer({ state: r.error === "not found" ? "missing" : "down" }, r.error === "not found" ? 60 : 0);
  if (!r.data.followed) return answer({ state: "missing" }, 60);
  const read = r.at ? new Date(r.at).toISOString() : new Date().toISOString();
  if (of === "swarm") return answer({ state: "ok", work: swarmWork(r.data, read) }, 30);
  try {
    const x = await readDecl(r.data, q.get("repo") ?? "", q.get("name") ?? "", { path: q.get("path") ?? undefined });
    if (!x.ok) return x.error === "busy" ? answer({ state: "reading", retry: 10 }, 0) : answer({ state: x.error }, x.error === "down" ? 0 : x.error === "old" ? 300 : 30);
    if (!x.view.credited) return answer({ state: "uncredited" }, 30);
    return answer({ state: "ok", work: declWork(r.data, x.view, read) }, 30);
  } catch (e) {
    if (e instanceof Busy) return answer({ state: "busy", retry: e.wait }, 0);
    throw e;
  }
}
