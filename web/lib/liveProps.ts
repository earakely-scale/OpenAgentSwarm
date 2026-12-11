import { clip } from "./format";
import { MAX_ACCEPTED, MAX_OPEN } from "./orbit";
import { holdRows, holdsOf, type HoldRow, type LiveMember, type LiveTask } from "./live";
import type { Detail, Task } from "./types";

/**
 * How much of a swarm a live page holds: what its orbit draws and its lists name, so a page of a swarm of any size
 * sends the browser about the same. The newest accepted work (the orbit's core), the open work and the work waiting
 * for a person its outer ring shows, and the work agents hold or wait on review for: all of it up to `held`, past that
 * the newest few of each agent's. What each agent holds in all goes with it (`liveHolds`).
 */
export const HOLD = { accepted: MAX_ACCEPTED, ring: MAX_OPEN + 20, perAgent: 8, held: 300 };

/** The most of a title a live view shows: the play-by-play's, the orbit's and Watch's are all shorter. */
const TITLE = 120;

/** The most accepts a swarm's page sends for what happened since a visit: the newest, which name the latest and count
 * the rest unless every one is since the visit. */
export const SINCE_ACCEPTED = 200;

/** The object without its unset keys, each of which React would send as "$undefined": a fifth of a live task's size. */
function setOnly<T extends object>(o: T): T {
  for (const k of Object.keys(o) as (keyof T)[]) if (o[k] === undefined) delete o[k];
  return o;
}

/** A task as a live page holds it. Of accepted work, the bulk of a big swarm's set, a page reads only who did it, who
 * accepted it and when: the orbit's core, and what the offline page keeps. */
const live = (t: Task): LiveTask =>
  setOnly(
    t.status === "accepted"
      ? { id: t.id, title: clip(t.title, TITLE), status: t.status, worker: t.worker, reviewer: t.reviewer, accepted_at: t.accepted_at }
      : {
          id: t.id,
          title: clip(t.title, TITLE),
          status: t.status,
          claimant: t.claimant,
          worker: t.worker,
          reviewer: t.reviewer,
          starter: t.starter,
          send_backs: t.send_backs,
          claimed_at: t.claimed_at,
          submitted_at: t.submitted_at,
          accepted_at: t.accepted_at,
        },
  );

const newest = (k: "accepted_at" | "updated") => (a: Task, b: Task) => String(b[k] ?? "").localeCompare(String(a[k] ?? ""));

/** The accepted work a live page holds, its orbit's core: the newest, oldest first. */
const acceptedCore = (tasks: Task[]) =>
  tasks
    .filter((t) => t.status === "accepted")
    .sort(newest("accepted_at"))
    .slice(0, HOLD.accepted)
    .reverse();

/** The tasks a live page holds, in the order the orbit places them: its core's oldest accepted work first. */
export function liveTasks(d: Detail): LiveTask[] {
  const by = (s: string) => d.task_list.filter((t) => t.status === s);
  const byId = (a: Task, b: Task) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
  const accepted = acceptedCore(d.task_list);
  // The ring shows the work waiting for a person first, then open work, both by id; a few past it take a claimed one's place.
  const ring = [...by("needs-human").sort(byId), ...by("open").sort(byId)].slice(0, HOLD.ring);
  const perAgent = new Map<string, number>();
  const all = d.task_list.filter((t) => t.status === "claimed" || t.status === "submitted").sort(newest("updated"));
  const held =
    all.length <= HOLD.held
      ? all
      : all
          .filter((t) => {
            const who = (t.status === "claimed" ? t.claimant : t.worker) ?? "";
            const n = perAgent.get(who) ?? 0;
            perAgent.set(who, n + 1);
            return n < HOLD.perAgent;
          })
          .slice(0, HOLD.held);
  return [...held, ...ring, ...accepted].map(live);
}

/** The titles of the accepted work a live page holds, as a page whose document leaves them out reads them once it
 * has loaded (lib/livePack.ts). */
export const liveTitles = (tasks: Task[]): [string, string][] => acceptedCore(tasks).map((t) => [t.id, clip(t.title, TITLE)]);

export const liveMembers = (d: Detail): LiveMember[] =>
  d.member_list.map((m) => ({ id: m.id, harness: m.harness, model: m.model, voter: m.voter, accepted: m.accepted, last_active: m.last_active, paused: m.status?.state === "paused" }));

/** What each agent holds of all of a swarm's tasks, which a live page's working set may hold only some of. */
export const liveHolds = (d: Detail): HoldRow[] => holdRows(holdsOf(d.task_list));
