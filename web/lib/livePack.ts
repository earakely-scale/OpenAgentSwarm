import type { LiveTask } from "./live";

/** An accepted task's row: its id, title ("" when left out), worker and reviewer (indexes into the names, -1 for none)
 * and when it was accepted, in seconds after t0 (-1 for not known). */
type Accepted = [string, string, number, number, number];

/**
 * A live page's tasks as the server sends them: the work still in hand as it is, and the accepted work, most of what a
 * big swarm's page holds, as rows of what its orbit and the offline page read of it, in the order given. A swarm's
 * pages do it so the overview's document reaches a phone a round trip sooner: the rows cost a quarter less than their
 * objects would. `titles: false` leaves the accepted work's titles out, four fifths of what is left, for a page that
 * reads them once it has loaded (LiveSwarm's `titlesUrl`): only the orbit's cards and the offline page show them.
 */
export type PackedTasks = { held: LiveTask[]; t0: number; names: string[]; accepted: Accepted[] };

export function packTasks(tasks: LiveTask[], { titles = true } = {}): PackedTasks {
  const names: string[] = [];
  const index = new Map<string, number>();
  const name = (n?: string) => {
    if (n === undefined) return -1;
    if (!index.has(n)) index.set(n, names.push(n) - 1);
    return index.get(n)!;
  };
  const secs = (t: LiveTask) => Math.floor(Date.parse(t.accepted_at ?? "") / 1000);
  const accepted = tasks.filter((t) => t.status === "accepted");
  const t0 = Math.min(...accepted.map(secs).filter(Number.isFinite));
  return {
    held: tasks.filter((t) => t.status !== "accepted"),
    t0: Number.isFinite(t0) ? t0 : 0,
    names,
    accepted: accepted.map((t) => {
      const at = secs(t);
      return [t.id, titles ? t.title : "", name(t.worker), name(t.reviewer), Number.isFinite(at) ? at - t0 : -1];
    }),
  };
}

/** The tasks packTasks was given, the work in hand first, accepted times to the second. */
export function unpackTasks({ held, t0, names, accepted }: PackedTasks): LiveTask[] {
  const name = (i: number) => (i >= 0 ? names[i] : undefined);
  return [
    ...held,
    ...accepted.map(([id, title, worker, reviewer, at]) => {
      const t: LiveTask = { id, title, status: "accepted" };
      if (worker >= 0) t.worker = name(worker);
      if (reviewer >= 0) t.reviewer = name(reviewer);
      if (at >= 0) t.accepted_at = new Date((t0 + at) * 1000).toISOString().replace(".000Z", "Z");
      return t;
    }),
  ];
}
