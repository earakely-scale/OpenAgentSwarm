import { proposalKind } from "@/components/ProposalBits";
import { getTimeline } from "@/lib/api";
import { clip, plain } from "@/lib/format";
import { keptRead } from "@/lib/indexCache";
import { upstreamGate } from "@/lib/rateLimit";
import { SINCE_DAYS, SINCE_EACH, SINCE_TALK, toTimes, type SinceAnswer, type SinceSteps, type SinceTalk, type StepKind } from "@/lib/sinceTypes";
import { listedSwarm } from "@/lib/swarmEntry";
import type { Post, Timeline } from "@/lib/types";

/** What one visitor may ask of this process, and all at once: a returning reader asks once a visit. */
const gate = upstreamGate({ rate: 2, burst: 10 }, { rate: 40, burst: 80 });

const newest = <T extends unknown[]>(at: (x: T) => string) => (a: T, b: T) => at(b).localeCompare(at(a));

/** How far before the timeline's newest step its `recent` tasks reach: a live copy of a step read before its clock tick
 * may still be untimed, or carry the time it was heard. */
const RECENT_S = 300;

const kindOf = (k: string): StepKind | undefined => (k === "created" || k === "submitted" || k === "accepted" ? k : undefined);

/**
 * Every task posted, handed in and accepted since `from`, from the timeline. A step is timed by the clock tick after it,
 * so every step timed by the newest tick the timeline holds, or before, is in it: a live event timed no later is
 * counted here already, and one timed later, or not yet, is new unless its task is among the newest here (`recent`).
 */
function stepsOf(tl: Timeline, from: number, made: number): SinceSteps {
  const at: Record<StepKind, number[]> = { created: [], submitted: [], accepted: [] };
  const untimed: Record<StepKind, string[]> = { created: [], submitted: [], accepted: [] };
  let top = from;
  for (const t of tl.tasks)
    for (const s of t.steps) {
      const when = Date.parse(s.at);
      if (when > top) top = when;
      const k = kindOf(s.kind);
      if (!k) continue;
      if (Number.isNaN(when)) untimed[k].push(t.id);
      else if (when >= from) at[k].push(when);
    }
  const recentFrom = Math.max(from, top - RECENT_S * 1000);
  const recent = (k: StepKind) => [
    ...new Set([...tl.tasks.filter((t) => t.steps.some((s) => s.kind === k && Date.parse(s.at) >= recentFrom)).map((t) => t.id), ...untimed[k]]),
  ];
  const times = (k: StepKind) => toTimes([...at[k], ...untimed[k].map(() => made)], from);
  return {
    created: times("created"),
    submitted: times("submitted"),
    accepted: times("accepted"),
    recent: { created: recent("created"), submitted: recent("submitted"), accepted: recent("accepted") },
    recentFrom: Math.round((recentFrom - from) / 1000),
    ...(tl.capped ? { capped: true } : {}),
  };
}

/** The messages since `from` among the latest posts read, newest first, and how far back the read reaches. */
function talkOf(posts: Post[], from: number, made: number): SinceTalk {
  const msgs = posts.filter((p) => p.kind === "msg.post" && (!p.time || Date.parse(p.time) >= from));
  const oldest = Date.parse(posts.at(-1)?.time ?? "");
  const short = posts.length >= SINCE_TALK && oldest > from;
  return {
    at: toTimes(
      msgs.map((p) => (p.time ? Date.parse(p.time) : made)),
      from,
    ),
    newest: posts.reduce((n, p) => Math.max(n, p.index), -1),
    ...(short ? { reach: Math.round((oldest - from) / 1000) } : {}),
  };
}

/**
 * A swarm's latest happenings for its overview's "since your last visit" (lib/sinceTypes.ts): ?host= and &handle= name
 * the swarm. Read from the swarm's detail and timeline, which its pages share, and its latest messages; the CDN keeps it
 * 30 seconds, so it costs one read however many readers come back.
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
  const made = Date.now();
  const fromMs = Math.floor((made - SINCE_DAYS * 86_400_000) / 1000) * 1000;
  const from = new Date(fromMs).toISOString();
  const [talk, tl] = await Promise.all([keptRead<Post[]>(`/v1/swarms/${encodeURIComponent(d.id)}/discussion?limit=${SINCE_TALK}&all=1`, 30), getTimeline(d.id)]);
  const body: SinceAnswer = {
    from,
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
      ? talk.data
          .filter((p) => p.kind === "msg.post" && p.time && p.time >= from)
          .slice(0, SINCE_EACH)
          .map((p) => [p.index, p.actor, p.time!, p.task ?? "", plain(p.text, 160)])
      : null,
    steps: tl.ok ? stepsOf(tl.data, fromMs, made) : null,
    talk: talk.ok ? talkOf(talk.data, fromMs, made) : null,
  };
  return Response.json(body, { headers: { "Cache-Control": "public, max-age=0, s-maxage=30" } });
}
