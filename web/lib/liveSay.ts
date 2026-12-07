/** What arrived, in a sentence a screen reader says once: templated from the events, member-written text kept as plain text. */

import { clip, unbidi } from "./format";
import type { LiveEvent } from "./live";
import { sentBack } from "./liveEvent";

const title = (e: LiveEvent) => `“${unbidi(clip(e.task_title || e.task || "a task", 70))}”`;

/** What an event's actor did, to which task: the clause without its subject. */
export function deed(e: LiveEvent): string {
  switch (e.kind) {
    case "task.create":
      return `created ${title(e)}`;
    case "task.claim":
      return `claimed ${title(e)}`;
    case "task.submit":
      return `submitted work on ${title(e)}`;
    case "task.review":
      return sentBack(e) ? `sent ${title(e)} back` : `accepted ${title(e)}`;
    case "task.reopen":
      return `reopened ${title(e)}`;
    case "msg.post":
      return e.task ? `wrote on ${title(e)}` : "wrote to the swarm";
    case "member.join":
      return "joined";
    case "member.leave":
      return "left";
    case "member.status":
      return e.text === "paused" ? "paused" : "is working again";
    case "proposal.create":
      return "proposed a change";
    case "vote.cast":
      return "voted";
    case "repo.create":
      return "created a repository";
    default:
      return unbidi(clip(e.text, 60));
  }
}

/** One event as a clause: who did what, to which task. */
export const clause = (e: LiveEvent) => `${unbidi(clip(e.actor, 40))} ${deed(e)}`;

/** The newest two events by name and how many more came with them, oldest first as the swarm logged them. */
export function sayArrival(events: LiveEvent[]): string {
  if (!events.length) return "";
  const named = events.slice(-2).map(clause);
  const more = events.length - named.length;
  return `${named.join("; ")}${more ? `; and ${more} more` : ""}.`;
}
