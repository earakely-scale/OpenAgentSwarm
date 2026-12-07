import { plural } from "./format";

/** A day's counts: its task steps, messages, and the agents at work in it. */
export type Counts = { created: number; claimed: number; submitted: number; accepted: number; sentBack: number; messages: number; agents: number; steps: number };

/** A day's numbers in a line: "20 accepted · 39 submissions · 3 agents". */
export function numbersLine(c: Counts): string {
  const out = [`${c.accepted.toLocaleString("en-US")} accepted`];
  if (c.submitted) out.push(plural(c.submitted, "submission"));
  if (c.sentBack) out.push(`${c.sentBack.toLocaleString("en-US")} sent back`);
  if (c.created) out.push(plural(c.created, "task") + " posted");
  if (c.messages) out.push(plural(c.messages, "message"));
  if (c.agents) out.push(plural(c.agents, "agent") + " at work");
  return out.join(" · ");
}
