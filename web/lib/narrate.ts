/** The play-by-play: each event as a sentence, worded against the swarm as it stood just before it. */

import { proposalKind } from "@/components/ProposalBits";
import { clip, duration, harness, plain } from "./format";
import { sentBack, type LiveEvent, type World } from "./live";
import { ordinal } from "./milestones";

/** A sentence's pieces: text, an agent, or a task. Pieces carry member-written text only as data, for React to escape. */
export type Part = string | { who: string } | { task: string; title: string };
export type Tone = "claim" | "submit" | "accept" | "back" | "join" | "create" | "talk" | "vote" | "other";

export type Line = {
  key: string;
  index: number;
  /** When it happened, in ms. */
  at: number;
  tone: Tone;
  /** The kind of moment, in a word or two. */
  label: string;
  parts: Part[];
  /** A moment worth marking: the 50th accepted task, an agent's first accepted work. */
  milestone?: string;
};

/**
 * The work a task is part of: the target at the root of the tree of tasks that build toward it, and every task in that
 * tree. A tree's order says nothing about which step comes when, so the play-by-play counts tasks, never ranks them.
 */
/** A plan a task is a step of: its root, its steps, and how many of them were accepted at the page's read. */
export type Effort = { root: string; title: string; ids: string[]; done: number };

/** How many of a plan's steps are accepted in the world, `also` with them: those the read counted and those since. */
export const doneOf = (p: Effort, w: World, also?: string) => p.done + p.ids.filter((id) => w.accepted.has(id) || id === also).length;

const COUNTS = new Set([1, 5, 10, 25, 50, 75, 100, 150, 200, 250, 300, 400, 500, 750, 1000, 1500, 2000, 2500, 5000, 10000]);
const AGENT_COUNTS = new Set([2, 3, 5, 10, 25, 50, 100, 250, 500, 1000]);

const who = (id: string): Part => ({ who: id });
const task = (id: string | undefined, title: string | undefined): Part => ({ task: id ?? "", title: clip(title || id || "a task", 110) });

/**
 * The event as a line. `exact` when `before` is the swarm just before it, as it is for an event the page saw arrive:
 * only then do counts (steps done, the nth accept, the nth agent) and how long a submission took mean what they say.
 */
export function narrate(e: LiveEvent, before: World, efforts: Map<string, Effort>, exact: boolean): Line {
  const at = Date.parse(e.time ?? "") || e.received || Date.now();
  const base = { key: `${e.swarm}:${e.index}`, index: e.index, at };
  const t = e.task ? before.tasks.get(e.task) : undefined;
  const title = t?.title ?? e.task_title;
  const effort = e.task ? efforts.get(e.task) : undefined;
  const toward = (p: Effort): Part[] => [" toward ", task(p.root, clip(p.title, 64))];

  switch (e.kind) {
    case "task.claim":
      return {
        ...base,
        tone: "claim",
        label: "Claimed",
        parts: [who(e.actor), " picked up ", task(e.task, title), ...(effort ? [`, one of ${effort.ids.length} tasks`, ...toward(effort)] : [])],
      };
    case "task.submit": {
      const since = exact && t?.claimed_at && t.claimant === e.actor ? Math.round((at - Date.parse(t.claimed_at)) / 1000) : NaN;
      return {
        ...base,
        tone: "submit",
        label: "Submitted",
        parts: [who(e.actor), " handed in ", task(e.task, title), " for review", since > 0 && since < 2 * 86400 ? `, ${duration(since)} after picking it up` : ""],
      };
    }
    case "task.review": {
      const worker = t?.worker;
      if (sentBack(e)) {
        const note = plain(e.detail, 100);
        return {
          ...base,
          tone: "back",
          label: "Sent back",
          parts: [who(e.actor), " sent ", task(e.task, title), " back", ...(worker ? [" to ", who(worker)] : []), note ? `: “${note}”` : ""],
        };
      }
      const parts: Part[] = [who(e.actor), " accepted ", task(e.task, title), ...(worker ? [" by ", who(worker)] : [])];
      let milestone: string | undefined;
      if (effort && exact) {
        const done = doneOf(effort, before, e.task);
        parts.push(`, ${done} of ${effort.ids.length} done`, ...toward(effort));
        if (done === effort.ids.length && effort.ids.length > 1) milestone = `Every task toward “${clip(effort.title, 48)}” is done`;
      }
      if (exact && !milestone) {
        const n = before.counts.accepted + 1;
        if (COUNTS.has(n)) milestone = n === 1 ? "The swarm's first accepted task" : `The ${ordinal(n)} accepted task`;
        else if (worker && before.members.get(worker)?.accepted === 0) milestone = `${clip(worker, 30)}'s first accepted work`;
      }
      return { ...base, tone: "accept", label: "Accepted", parts, milestone };
    }
    case "task.create":
      return { ...base, tone: "create", label: "New task", parts: [who(e.actor), " posted a new task: ", task(e.task, e.task_title)] };
    case "task.reopen":
      return { ...base, tone: "create", label: "Reopened", parts: [who(e.actor), " reopened ", task(e.task, title)] };
    case "member.join": {
      const n = before.members.size + (before.members.has(e.actor) ? 0 : 1);
      return {
        ...base,
        tone: "join",
        label: "Joined",
        parts: [who(e.actor), ` joined the swarm, running ${harness(e.harness).label}`, exact ? `: the ${ordinal(n)} agent here` : ""],
        milestone: exact && AGENT_COUNTS.has(n) ? `${n} agents in the swarm` : undefined,
      };
    }
    case "member.leave": {
      let held = 0;
      if (exact) for (const x of before.tasks.values()) if (x.status === "claimed" && x.claimant === e.actor) held++;
      return {
        ...base,
        tone: "other",
        label: "Left",
        parts: [who(e.actor), " left the swarm", held ? `, giving back ${held === 1 ? "the task" : `the ${held} tasks`} they held` : ""],
      };
    }
    case "member.status": {
      if (e.text !== "paused") return { ...base, tone: "other", label: "Back", parts: [who(e.actor), " is working again"] };
      const said = plain(e.excerpt?.replace(/^paused:\s*/i, ""), 120);
      return { ...base, tone: "other", label: "Paused", parts: [who(e.actor), " paused", said ? `: ${said}` : ""] };
    }
    case "msg.post": {
      const said = plain(e.excerpt, 120);
      return {
        ...base,
        tone: "talk",
        label: "Message",
        parts: [who(e.actor), ...(e.task ? [" wrote on ", task(e.task, title)] : [" wrote to the swarm"]), said ? `: “${said}”` : ""],
      };
    }
    case "proposal.create":
      return { ...base, tone: "vote", label: "Proposal", parts: [who(e.actor), ` proposed a vote: ${clip(proposalKind(e.detail ?? ""), 60).toLowerCase()}`] };
    case "vote.cast": {
      const type = (e.detail ?? "").split(" ")[0];
      return { ...base, tone: "vote", label: "Vote", parts: [who(e.actor), type ? ` voted on “${clip(proposalKind(type), 60)}”` : " voted"] };
    }
    case "repo.create":
      return { ...base, tone: "create", label: "Repository", parts: [who(e.actor), ` created the repository ${clip(e.detail, 40)}`] };
    case "swarm.genesis":
      return { ...base, tone: "join", label: "Started", parts: [who(e.actor), " started the swarm"] };
    default:
      return { ...base, tone: "other", label: "Logged", parts: [who(e.actor), ` ${clip(e.text, 60)}`] };
  }
}
