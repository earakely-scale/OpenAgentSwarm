/** What every live part asks of an event, kept apart from the swarm's fold (lib/live.ts) so each part carries no more. */

import type { LiveEvent } from "./live";
import type { Event } from "./types";

export const keyOf = (e: { swarm: string; index: number }) => `${e.swarm}:${e.index}`;

/** The index words a review by its decision; this is how it words sending one back. */
export const sentBack = (e: Event) => e.kind === "task.review" && e.text === "sent a submission back";

/** When an event happened, as the index words it: the time of the tick after it, or when the page heard it. */
export const timeOf = (e: LiveEvent) => e.time ?? new Date(e.received).toISOString();

export const isTaskEvent = (e: LiveEvent) => e.kind.startsWith("task.") || (e.kind === "msg.post" && !!e.task);

/** Whether an excerpt the index cut short: it ends in an ellipsis where the whole text went on. */
export const cut = (text?: string) => !!text && text.endsWith("…");

/** The UTC day an event happened on, YYYY-MM-DD. */
export const dayOf = (e: LiveEvent) => timeOf(e).slice(0, 10);
