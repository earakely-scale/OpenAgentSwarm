import { clip } from "./format";
import { agentPath, taskPath } from "./swarm";
import { filtered } from "./taskPage";
import type { Detail, Member } from "./types";

/** An item either side of the one a page shows, as its [ and ] keys go to. */
export type Neighbour = { href: string; title: string };
export type Neighbours = { prev?: Neighbour; next?: Neighbour };

/** The swarm's agents in the order its Agents page shows them: those at work first, then the most recently active. */
export const agentOrder = (ms: Member[]) =>
  [...ms].sort((a, b) => Number(!!b.working?.length) - Number(!!a.working?.length) || String(b.last_active ?? "").localeCompare(String(a.last_active ?? "")));

function around<T>(list: T[], i: number, of: (x: T) => Neighbour): Neighbours {
  if (i < 0) return {};
  return { prev: i > 0 ? of(list[i - 1]) : undefined, next: i + 1 < list.length ? of(list[i + 1]) : undefined };
}

/** The tasks either side of one, in the order its swarm's Tasks page lists them unfiltered. */
export function taskNeighbours(d: Detail, id: string): Neighbours {
  const list = filtered(d.task_list, { status: "", starters: false, q: "" });
  return around(list, list.findIndex((t) => t.id === id), (t) => ({ href: taskPath(d, t.id), title: clip(t.title, 80) }));
}

/** The agents either side of one, in the order its swarm's Agents page shows them; none for one who left. */
export function agentNeighbours(d: Detail, id: string): Neighbours {
  const list = agentOrder(d.member_list);
  return around(list, list.findIndex((m) => m.id === id), (m) => ({ href: agentPath(d, m.id), title: clip(m.id, 40) }));
}
