/** How a task's status reads, its tone, and what it means. */
export function taskStatus(s: string): { label: string; tone: string; means: string } {
  switch (s) {
    case "open":
      return { label: "open", tone: "", means: "No one holds a claim: any member may take it" };
    case "claimed":
      return { label: "in progress", tone: "busy", means: "A member holds a claim and works on it; the claim lapses unless renewed" };
    case "submitted":
      return { label: "in review", tone: "st-submitted", means: "Submitted, and waiting for another member to accept it or send it back" };
    case "accepted":
      return { label: "accepted", tone: "st-accepted", means: "Another member reviewed and accepted the work" };
    case "needs-human":
      return { label: "needs a person", tone: "bad", means: "Waiting for a person to decide or act" };
    case "delegated":
      return { label: "delegated", tone: "busy", means: "Handed to a child swarm, whose members work on it there" };
    default:
      return { label: s, tone: "", means: s };
  }
}
