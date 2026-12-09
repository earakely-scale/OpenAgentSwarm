import type { LiveEvent } from "@/lib/live";
import { sentBack } from "@/lib/liveEvent";

/** The step a task's event is in the timeline's words. */
export function stepOf(e: LiveEvent): string | undefined {
  switch (e.kind) {
    case "task.create":
      return "created";
    case "task.claim":
      return "claimed";
    case "task.submit":
      return "submitted";
    case "task.review":
      return sentBack(e) ? "sent_back" : "accepted";
    case "task.reopen":
      return "reopened";
    default:
      return undefined;
  }
}
