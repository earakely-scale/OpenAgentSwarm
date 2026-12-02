import { getSwarm } from "@/lib/api";
import { limiter } from "@/lib/rateLimit";
import { listPage, mapPage, PAGE, plansPage, type Filter } from "@/lib/taskPage";

/** What one visitor may ask of this process (a reader filtering as they type, with room for a burst), and all at once. */
const perVisitor = limiter(6, 20);
const overall = limiter(60, 120);

const INT = /^(0|[1-9]\d{0,6})$/;
const MAX_ROWS = 500;

/**
 * A big swarm's tasks page, a part at a time (lib/taskPage.ts): ?host= and &handle= name the swarm, &status=, &starter=1
 * and &q= (its first 200 characters) filter, and &view= asks for the list (&limit= rows from &offset=, at most 500), the
 * plan view or the map. The CDN keeps an answer 15 seconds, the swarm's pages' own pace, so a filter costs one read
 * however many readers ask it.
 */
export async function GET(req: Request) {
  const visitor = req.headers.get("x-real-ip") ?? req.headers.get("x-forwarded-for")?.split(",")[0].trim() ?? "";
  const wait = perVisitor(visitor) || overall("");
  if (wait) return Response.json({ error: "busy", retry: wait }, { status: 429, headers: { "Retry-After": String(wait), "Cache-Control": "no-store" } });
  const q = new URL(req.url).searchParams;
  const offset = q.get("offset") ?? "0";
  const limit = q.get("limit") ?? String(PAGE);
  const view = q.get("view") ?? "list";
  if (!INT.test(offset) || !INT.test(limit) || Number(limit) < 1 || Number(limit) > MAX_ROWS || !["list", "plans", "map"].includes(view))
    return Response.json({ error: "bad request" }, { status: 400 });
  const r = await getSwarm(q.get("host") ?? "", q.get("handle") ?? "");
  if (!r.ok || !r.data.followed) {
    const missing = !r.ok && r.error === "not found";
    return Response.json({ error: missing || r.ok ? "no such swarm" : "the index isn't answering" }, { status: missing || r.ok ? 404 : 503, headers: { "Cache-Control": "no-store" } });
  }
  const f: Filter = { status: q.get("status") ?? "", starters: q.get("starter") === "1", q: (q.get("q") ?? "").slice(0, 200) };
  const tasks = r.data.task_list;
  const body = view === "plans" ? plansPage(tasks) : view === "map" ? mapPage(tasks, f) : listPage(tasks, f, Number(offset), Number(limit));
  return Response.json(body, { headers: { "Cache-Control": "public, max-age=0, s-maxage=15, stale-while-revalidate=30" } });
}
