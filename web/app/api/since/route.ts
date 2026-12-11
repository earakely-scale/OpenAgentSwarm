import { proposalKind } from "@/components/ProposalBits";
import { getDiscussion } from "@/lib/api";
import { clip, plain } from "@/lib/format";
import { upstreamGate } from "@/lib/rateLimit";
import { SINCE_DAYS, SINCE_EACH, type SinceAnswer } from "@/lib/sinceTypes";
import { listedSwarm } from "@/lib/swarmEntry";

/** What one visitor may ask of this process, and all at once: a returning reader asks once a visit. */
const gate = upstreamGate({ rate: 2, burst: 10 }, { rate: 40, burst: 80 });

const newest = <T extends unknown[]>(at: (x: T) => string) => (a: T, b: T) => at(b).localeCompare(at(a));

/**
 * A swarm's latest happenings for its overview's "since your last visit" (lib/sinceTypes.ts): ?host= and &handle= name
 * the swarm. Read from the swarm's detail, which its pages share, and its latest messages; the CDN keeps it 30 seconds,
 * so it costs one read however many readers come back.
 */
export async function GET(req: Request) {
  const wait = gate(req);
  if (wait) return Response.json({ error: "busy", retry: wait }, { status: 429, headers: { "Retry-After": String(wait), "Cache-Control": "no-store" } });
  const q = new URL(req.url).searchParams;
  const r = await listedSwarm(q.get("host") ?? "", q.get("handle") ?? "");
  if (!r.ok || !r.data.followed) {
    const missing = !r.ok && r.error === "not found";
    return Response.json({ error: missing || r.ok ? "no such swarm" : "the index isn't answering" }, { status: missing || r.ok ? 404 : 503, headers: { "Cache-Control": "no-store" } });
  }
  const d = r.data;
  const from = new Date(Date.now() - SINCE_DAYS * 86_400_000).toISOString();
  const talk = await getDiscussion(d.id, SINCE_EACH, true);
  const body: SinceAnswer = {
    accepted: d.task_list
      .filter((t) => t.status === "accepted" && t.accepted_at && t.accepted_at >= from)
      .map((t): SinceAnswer["accepted"][number] => [t.id, clip(t.title, 120), t.worker ?? "", t.reviewer ?? "", t.accepted_at!])
      .sort(newest((x) => x[4]))
      .slice(0, SINCE_EACH),
    opened: d.task_list
      .filter((t) => t.created && t.created >= from)
      .map((t): SinceAnswer["opened"][number] => [t.id, clip(t.title, 120), t.creator ?? "", t.created!])
      .sort(newest((x) => x[3]))
      .slice(0, SINCE_EACH),
    votes: d.proposals
      .filter((p) => p.opened && p.opened >= from)
      .map((p): SinceAnswer["votes"][number] => [p.id, clip(proposalKind(p.type), 60), p.proposer ?? "", p.opened!])
      .sort(newest((x) => x[3]))
      .slice(0, SINCE_EACH),
    said: talk.ok
      ? talk.data.filter((p) => p.kind === "msg.post" && p.time && p.time >= from).map((p) => [p.index, p.actor, p.time!, p.task ?? "", plain(p.text, 160)])
      : null,
  };
  return Response.json(body, { headers: { "Cache-Control": "public, max-age=0, s-maxage=30, stale-while-revalidate=60" } });
}
