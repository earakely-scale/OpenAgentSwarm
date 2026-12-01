import type { Timeline } from "./types";

export type Milestone =
  | { at: string; kind: "start" | "join"; actor: string; harness?: string }
  | { at: string; kind: "posted"; actor: string; n: number }
  | { at: string; kind: "count"; n: number; task: string; title: string; worker?: string }
  | { at: string; kind: "first"; worker: string; task: string; title: string }
  | { at: string; kind: "sentback"; task: string; title: string; worker?: string; reviewer?: string }
  | { at: string; kind: "busiest"; n: number; hour: string };

const COUNTS = new Set([1, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000]);
const MAX_JOINS = 12;
const BURST = 5;

/** The moments worth telling in a swarm's history: who started it and came, bursts of new work, its first and round-numbered accepts, each agent's first accepted work, the first send-back and the busiest hour. */
export function milestones(tl: Timeline): Milestone[] {
  const out: Milestone[] = [];
  // The timeline lists members in the order they joined; the founder started the swarm.
  const members = tl.members.filter((m) => m.joined);
  const founder = tl.founder ?? members[0]?.id;
  members.slice(0, MAX_JOINS).forEach((m) => out.push({ at: m.joined!, kind: m.id === founder ? "start" : "join", actor: m.id, harness: m.harness }));

  const steps = tl.tasks
    .flatMap((t) => t.steps.map((s) => ({ ...s, task: t.id, title: t.title })))
    .sort((a, b) => a.at.localeCompare(b.at));

  const posted = new Map<string, { at: string; actor: string; n: number }>();
  const lastSub = new Map<string, string>();
  const firsts = new Set<string>();
  const byHour = new Map<string, number>();
  const lastIn = new Map<string, string>();
  let accepted = 0;
  let sentBack = false;
  for (const s of steps) {
    const hour = s.at.slice(0, 13);
    byHour.set(hour, (byHour.get(hour) ?? 0) + 1);
    lastIn.set(hour, s.at);
    if (s.kind === "created" && s.actor) {
      const k = `${s.actor} ${hour}`;
      const b = posted.get(k) ?? { at: s.at, actor: s.actor, n: 0 };
      b.n++;
      posted.set(k, b);
    }
    if (s.kind === "submitted" && s.actor) lastSub.set(s.task, s.actor);
    if (s.kind === "accepted") {
      accepted++;
      const worker = lastSub.get(s.task);
      // A capped timeline lacks the oldest tasks, so its counts and firsts would name the wrong work.
      if (!tl.capped && COUNTS.has(accepted)) out.push({ at: s.at, kind: "count", n: accepted, task: s.task, title: s.title, worker });
      if (!tl.capped && worker && !firsts.has(worker)) {
        firsts.add(worker);
        if (accepted !== 1) out.push({ at: s.at, kind: "first", worker, task: s.task, title: s.title });
      }
    }
    if (s.kind === "sent_back" && !sentBack) {
      sentBack = true;
      out.push({ at: s.at, kind: "sentback", task: s.task, title: s.title, worker: lastSub.get(s.task), reviewer: s.actor });
    }
  }
  for (const b of posted.values()) if (b.n >= BURST) out.push({ at: b.at, kind: "posted", actor: b.actor, n: b.n });
  const busiest = [...byHour].sort((a, b) => b[1] - a[1])[0];
  if (busiest && busiest[1] >= 6 && byHour.size > 2) out.push({ at: lastIn.get(busiest[0])!, kind: "busiest", n: busiest[1], hour: busiest[0] });
  return out.sort((a, b) => a.at.localeCompare(b.at));
}

export function ordinal(n: number): string {
  const s = n % 100 >= 11 && n % 100 <= 13 ? "th" : ({ 1: "st", 2: "nd", 3: "rd" } as Record<number, string>)[n % 10] ?? "th";
  return `${n.toLocaleString("en-US")}${s}`;
}
