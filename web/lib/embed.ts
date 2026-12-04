import type { Counts } from "./live";
import { liveTasks } from "./liveProps";
import type { OrbitMember, OrbitTask } from "./orbit";
import type { Detail } from "./types";

/** What the embed draws of a swarm, read on the server for its first paint and again in the frame where it refreshes itself. */
export type EmbedData = {
  id: string;
  host: string;
  handle: string;
  name: string;
  lastActive?: string;
  members: OrbitMember[];
  /** The tasks its orbit draws (lib/liveProps.ts), and the counts of all of them. */
  tasks: OrbitTask[];
  counts: Counts;
};

export function embedData(d: Detail): EmbedData {
  return {
    id: d.id,
    host: d.host,
    handle: d.handle,
    name: d.name,
    lastActive: d.last_active,
    members: d.member_list.map((m) => ({ id: m.id, harness: m.harness, voter: m.voter, accepted: m.accepted, last_active: m.last_active })),
    tasks: liveTasks(d).map((x) => ({ id: x.id, title: "", status: x.status, claimant: x.claimant, worker: x.worker, reviewer: x.reviewer })),
    counts: { open: d.tasks.open, claimed: d.tasks.claimed, submitted: d.tasks.submitted, accepted: d.tasks.accepted, needs_human: d.tasks.needs_human },
  };
}
