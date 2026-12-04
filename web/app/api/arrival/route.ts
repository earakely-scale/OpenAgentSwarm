import { getArrival } from "@/lib/arrival";
import { coalesce, shared } from "@/lib/coalesce";
import { agentProblem } from "@/lib/join";
import { LIVE_CACHE, SWARM_ID } from "@/lib/liveFeed";
import type { Arrival } from "@/lib/onboard";
import { busy, upstreamGate } from "@/lib/rateLimit";
import { swarmById } from "@/lib/swarmEntry";

export const dynamic = "force-dynamic";

/** How long one answer serves everyone in this process who asks after the same name. */
const TTL_MS = 2000;

/** The reads of the index a waiting page may start: a few names polled at once, and every waiting page together. */
const gate = upstreamGate({ rate: 4, burst: 40 }, { rate: 40, burst: 120 });

/** The answer for a name, read only for a swarm the directory lists: a made-up id or a name no agent may take costs the
 * index nothing. */
async function arrival(swarm: string, agent: string): Promise<Arrival> {
  const listed = await swarmById(swarm);
  if (!listed.ok) return { state: listed.error === "not found" ? "unknown" : "down" };
  return getArrival(swarm, agent);
}

/**
 * Whether a swarm has a member of a name, and how far it has come: what the guided join polls while it waits for a
 * visitor's agent and follows its first task. It answers 200 naming the state, or past the gate's limits 429 naming it
 * down, which the page shows as it shows an index that isn't answering.
 * The answer is the same for everyone who asks, so it is kept as briefly as a live answer is (LIVE_CACHE): a name costs
 * the index one read of the member, and of the tasks it is on, every two seconds however many pages watch it, and a
 * down index one attempt.
 */
export async function GET(req: Request) {
  const q = new URL(req.url).searchParams;
  const swarm = q.get("swarm") ?? "";
  const agent = q.get("agent") ?? "";
  if (!SWARM_ID.test(swarm) || agentProblem(agent)) return Response.json({ state: "invalid" } satisfies Arrival, { headers: { "Cache-Control": "no-store" } });
  const key = `arrival ${swarm} ${agent}`;
  const wait = shared(key) ? 0 : gate(req);
  if (wait) return busy(wait, { state: "down" } satisfies Arrival);
  const body = await coalesce(key, () => TTL_MS, () => arrival(swarm, agent));
  return Response.json(body, { headers: LIVE_CACHE });
}
