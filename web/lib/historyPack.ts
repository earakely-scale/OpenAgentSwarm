import type { HistoryTimeline, HTask } from "./history";
import type { Timeline } from "./types";

/** A timeline task: its row in the task list, or its id, title and status where no row says the same. */
type Ref = number | [string, string, number];

/**
 * The time machine's history as the page sends it: the same timeline and tasks with every time a number of seconds,
 * every name, kind and status an index into a table, a timeline task the task list holds named by its row there, and
 * a repository's commits and tasks each one string, so a swarm's 3,000 tasks and their steps cost the page a sixth of
 * what their JSON would. unpack gives back what pack was given, times to the second.
 */
export type Packed = {
  t0: number;
  names: string[];
  words: string[];
  founder?: string;
  capped?: boolean;
  members?: Timeline["members"];
  /** Each timeline task, then each of its steps' time, kind and actor, the time in seconds since the step before (the
   * first's since t0). */
  steps?: [Ref, number[]][];
  /** name, each step's head and its task (- for none) joined by spaces, then each step's author, time and the time a
   * reset dropped it (or -1). */
  repos?: [string, string, string, number[]][];
  /** id, title, status, claimant, worker, since and repository. */
  tasks: [string, string, number, number, number, number, number][];
};

const NONE = -1;
const NO_TASK = "-";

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
  const rows = tasks.map((t): Packed["tasks"][number] => [t.id, t.title, words.of(t.status), names.of(t.claimant), names.of(t.worker), at(t.since), words.of(t.repo)]);
  const rowOf = new Map(rows.map((r, i) => [r[0], i]));
  const ref = (t: Timeline["tasks"][number]): Ref => {
    const status = words.of(t.status);
    const row = rowOf.get(t.id);
    return row !== undefined && t.title === "" && rows[row][2] === status ? row : [t.id, t.title, status];
  };
  return {
    t0,
    names: names.list,
    words: words.list,
    ...(tl && {
      founder: tl.founder,
      capped: tl.capped,
      members: tl.members,
      steps: tl.tasks.map((t): [Ref, number[]] => {
        let prev = 0;
        const flat = t.steps.flatMap((s) => {
          const now = at(s.at);
          const dt = now - prev;
          prev = now;
          return [dt, words.of(s.kind), names.of(s.actor)];
        });
        return [ref(t), flat];
      }),
      ...(tl.repos && {
        repos: tl.repos.map((r): [string, string, string, number[]] => [
          r.name,
          r.steps.map((s) => s.head).join(" "),
          r.steps.map((s) => s.task || NO_TASK).join(" "),
          r.steps.flatMap((s) => [names.of(s.author), at(s.at), at(s.dropped)]),
        ]),
      }),
    }),
    tasks: rows,
  };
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
    tasks: p.steps.map(([ref, flat]) => {
      const [id, title, status] = typeof ref === "number" ? [p.tasks[ref][0], "", p.tasks[ref][2]] : ref;
      const steps = [];
      let t = 0;
      for (let k = 0; k + 2 < flat.length; k += 3) {
        t += flat[k];
        steps.push({ at: iso(t) ?? "", kind: word(flat[k + 1]) ?? "", actor: name(flat[k + 2]) });
      }
      return { id, title, status: word(status) ?? "", steps };
    }),
    ...(p.repos && {
      repos: p.repos.map(([repo, heads, ids, flat]) => {
        const task = ids.split(" ");
        return {
          name: repo,
          steps: (heads ? heads.split(" ") : []).map((head, k) => ({
            head,
            task: task[k] === NO_TASK ? undefined : task[k],
            author: name(flat[3 * k]),
            at: iso(flat[3 * k + 1]),
            dropped: iso(flat[3 * k + 2]),
          })),
        };
      }),
    }),
  };
  return { timeline, tasks };
}
