import { getDiff, getTaskDiff } from "@/lib/api";
import { SWARM_ID } from "@/lib/liveFeed";
import { busy, upstreamGate } from "@/lib/rateLimit";
import { prepareChange } from "@/lib/review";
import { swarmById } from "@/lib/swarmEntry";

const HEX = /^[0-9a-f]{7,64}$/;
const PINNED = /^[0-9a-f]{40,64}$/;
const CONTROL = /[\u0000-\u001f\u007f]/;

/** A review reads one change, then another as its reader picks a range; every reader together, the overall bucket. */
const gate = upstreamGate({ rate: 4, burst: 30 }, { rate: 40, burst: 120 });

/**
 * A change ready for the review page: ?swarm=&repo=&from=&to= between two commits (from left out: from nothing), or
 * ?swarm=&task= a task's waiting submission. What goes wrong is said in `error`, still a 200, so the browser logs no
 * failed request for a range the index keeps no copy of; past the gate's limits it is a 429. A swarm the directory
 * doesn't follow is never asked of the index.
 */
export async function GET(req: Request) {
  const q = new URL(req.url).searchParams;
  const swarm = q.get("swarm") ?? "";
  const task = q.get("task");
  const repo = q.get("repo") ?? "";
  const to = q.get("to") ?? "";
  const from = q.get("from") || undefined;
  const fail = (error: string) => Response.json({ error }, { headers: { "Cache-Control": "no-store" } });
  if (!SWARM_ID.test(swarm)) return fail("bad request");
  if (task !== null) {
    if (!task || task.length > 200 || CONTROL.test(task)) return fail("bad request");
  } else if (!repo || repo.length > 200 || CONTROL.test(repo) || !HEX.test(to) || (from && !HEX.test(from))) return fail("bad request");
  const wait = gate(req);
  if (wait) return busy(wait);
  const listed = await swarmById(swarm);
  if (!listed.ok || !listed.data.followed) return fail(listed.ok ? "not found" : listed.error);
  const r = task !== null ? await getTaskDiff(swarm, task) : await getDiff(swarm, repo, from, to);
  if (!r.ok) return fail(r.error);
  const pinned = task === null && PINNED.test(to) && (!from || PINNED.test(from));
  return Response.json(await prepareChange(r.data, Infinity), {
    headers: { "Cache-Control": pinned ? "public, max-age=3600, s-maxage=86400" : "public, max-age=15, s-maxage=30, stale-while-revalidate=60" },
  });
}
