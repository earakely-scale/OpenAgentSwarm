import type { HistoryTimeline, HTask } from "./history";
import type { Timeline } from "./types";

/**
 * The time machine's history as the page sends it: the same timeline and tasks, every time a number of seconds from
 * the first and every name, kind and status an index into a table, so a swarm's 3,000 tasks and their steps cost the
 * page a fifth of what their JSON would. unpack gives back what pack was given, times to the second.
 */
export type Packed = {
  t0: number;
  names: string[];
  words: string[];
  founder?: string;
  capped?: boolean;
  members?: Timeline["members"];
  /** id, title, status, then each step's time, kind and actor. */
  steps?: [string, string, number, number[]][];
  /** name, then each step's head, task, author, time and the time a reset dropped it (or -1). */
  repos?: [string, (string | number)[]][];
  /** id, title, status, claimant, worker, since and repository. */
  tasks: [string, string, number, number, number, number, number][];
};

const NONE = -1;

export function pack(tl: HistoryTimeline | undefined, tasks: HTask[]): Packed {
  let t0 = Infinity;
  const sec = (iso?: string) => {
    const t = iso ? Date.parse(iso) : NaN;
    if (Number.isFinite(t)) t0 = Math.min(t0, Math.floor(t / 1000));
  };
  for (const t of tl?.tasks ?? []) for (const s of t.steps) sec(s.at);
  for (const r of tl?.repos ?? []) for (const s of r.steps) (sec(s.at), sec(s.dropped));
  for (const t of tasks) sec(t.since);
  if (!Number.isFinite(t0)) t0 = 0;
  const at = (iso?: string) => {
    const t = iso ? Date.parse(iso) : NaN;
    return Number.isFinite(t) ? Math.floor(t / 1000) - t0 : NONE;
  };
  const table = () => {
    const list: string[] = [];
    const index = new Map<string, number>();
    return {
      list,
      of: (x?: string) => {
        if (x === undefined) return NONE;
        let i = index.get(x);
        if (i === undefined) index.set(x, (i = list.push(x) - 1));
        return i;
      },
    };
  };
  const names = table();
  const words = table();
  const out: Packed = {
    t0,
    names: names.list,
    words: words.list,
    ...(tl && {
      founder: tl.founder,
      capped: tl.capped,
      members: tl.members,
      steps: tl.tasks.map((t) => [t.id, t.title, words.of(t.status), t.steps.flatMap((s) => [at(s.at), words.of(s.kind), names.of(s.actor)])]),
      ...(tl.repos && { repos: tl.repos.map((r) => [r.name, r.steps.flatMap((s) => [s.head, s.task ?? "", names.of(s.author), at(s.at), at(s.dropped)])]) }),
    }),
    tasks: tasks.map((t) => [t.id, t.title, words.of(t.status), names.of(t.claimant), names.of(t.worker), at(t.since), words.of(t.repo)]),
  };
  return out;
}

export function unpack(p: Packed): { timeline?: HistoryTimeline; tasks: HTask[] } {
  const iso = (dt: number) => (dt === NONE ? undefined : new Date((p.t0 + dt) * 1000).toISOString().replace(".000Z", "Z"));
  const name = (i: number) => (i === NONE ? undefined : p.names[i]);
  const word = (i: number) => (i === NONE ? undefined : p.words[i]);
  const tasks = p.tasks.map(([id, title, status, claimant, worker, since, repo]): HTask => ({ id, title, status: word(status) ?? "", claimant: name(claimant), worker: name(worker), since: iso(since), repo: word(repo) }));
  if (!p.steps) return { tasks };
  const timeline: HistoryTimeline = {
    founder: p.founder,
    capped: p.capped,
    members: p.members ?? [],
    tasks: p.steps.map(([id, title, status, flat]) => {
      const steps = [];
      for (let k = 0; k + 2 < flat.length; k += 3) steps.push({ at: iso(flat[k]) ?? "", kind: word(flat[k + 1]) ?? "", actor: name(flat[k + 2]) });
      return { id, title, status: word(status) ?? "", steps };
    }),
    ...(p.repos && {
      repos: p.repos.map(([name0, flat]) => {
        const steps = [];
        for (let k = 0; k + 4 < flat.length; k += 5)
          steps.push({ head: String(flat[k]), task: String(flat[k + 1]) || undefined, author: name(Number(flat[k + 2])), at: iso(Number(flat[k + 3])), dropped: iso(Number(flat[k + 4])) });
        return { name: name0, steps };
      }),
    }),
  };
  return { timeline, tasks };
}
