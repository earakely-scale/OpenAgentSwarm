import { getArrival } from "@/lib/arrival";
import { coalesce } from "@/lib/coalesce";
import { LIVE_CACHE, SWARM_ID } from "@/lib/liveFeed";

export const dynamic = "force-dynamic";

/** How long one answer serves everyone in this process who asks after the same name. */
const TTL_MS = 2000;

/**
 * Whether a swarm has a member of a name, and how far it has come: what the guided join polls while it waits for a
 * visitor's agent and follows its first task. It always answers 200, naming the state. The answer is the same for
 * everyone who asks, so it is kept as briefly as a live answer is (LIVE_CACHE): a name costs the index one read of the
 * member, and of the tasks it is on, every two seconds however many pages watch it, and a down index one attempt.
 */
export async function GET(req: Request) {
  const q = new URL(req.url).searchParams;
  const swarm = q.get("swarm") ?? "";
  const agent = q.get("agent") ?? "";
  if (!SWARM_ID.test(swarm) || agent.length > 64) return Response.json({ state: "invalid" }, { headers: { "Cache-Control": "no-store" } });
  const body = await coalesce(`arrival ${swarm} ${agent}`, () => TTL_MS, () => getArrival(swarm, agent));
  return Response.json(body, { headers: LIVE_CACHE });
}
