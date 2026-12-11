import type { Detail, MemberDetail, RepoMap, Task, Timeline } from "./types";

/** One member's record read from the swarm's history: what it did when, who reviewed whom, what built on its work. */

type Step = { t: number; kind: string; actor?: string; task: string };

const ms = (iso?: string) => {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isFinite(t) ? t : undefined;
};

/** Every task's steps in time order: the timeline's, or, from an index without one, the latest of each the task list names. */
export function stepsOf(d: Detail, tl?: Timeline): Step[] {
  const out: Step[] = [];
  if (tl) {
    for (const t of tl.tasks)
      for (const s of t.steps) {
        const at = ms(s.at);
        if (at !== undefined) out.push({ t: at, kind: s.kind, actor: s.actor, task: t.id });
      }
  } else {
    for (const t of d.task_list) {
      const add = (iso: string | undefined, kind: string, actor?: string) => {
        const at = ms(iso);
        if (at !== undefined && actor) out.push({ t: at, kind, actor, task: t.id });
      };
      add(t.created, "created", t.creator);
      add(t.claimed_at, "claimed", t.claimant ?? t.worker);
      add(t.submitted_at, "submitted", t.worker);
      if (t.status === "accepted") add(t.accepted_at, "accepted", t.reviewer);
    }
  }
  return out.sort((a, b) => a.t - b.t);
}

const KINDS = ["claimed", "submitted", "accepted", "reviewed", "created"] as const;
type Kind = (typeof KINDS)[number];
type Act = { t: number; kind: Kind; task: string };

/** Who submitted the work each review answered: the task's latest submitter before it. */
function reviews(steps: Step[], d: Detail) {
  const worker = new Map(d.task_list.map((t) => [t.id, t.worker]));
  const last = new Map<string, string>();
  const out: { t: number; task: string; reviewer: string; worker?: string; ok: boolean }[] = [];
  for (const s of steps) {
    if (s.kind === "submitted" && s.actor) last.set(s.task, s.actor);
    if ((s.kind === "accepted" || s.kind === "sent_back") && s.actor)
      out.push({ t: s.t, task: s.task, reviewer: s.actor, worker: last.get(s.task) ?? worker.get(s.task), ok: s.kind === "accepted" });
  }
  return out;
}

/** What a member did, in time order: its claims, submissions and new tasks, the reviews it gave, and the accepts of its work. */
export function actsOf(steps: Step[], d: Detail, id: string): Act[] {
  const out: Act[] = [];
  for (const s of steps) {
    if (s.actor !== id) continue;
    if (s.kind === "claimed" || s.kind === "submitted" || s.kind === "created") out.push({ t: s.t, kind: s.kind, task: s.task });
  }
  for (const r of reviews(steps, d)) {
    if (r.reviewer === id) out.push({ t: r.t, kind: "reviewed", task: r.task });
    if (r.ok && r.worker === id) out.push({ t: r.t, kind: "accepted", task: r.task });
  }
  return out.sort((a, b) => a.t - b.t);
}

export type Tally = { ok: number; back: number };

/** Who reviewed the member's work and whose it reviewed, each with how many it accepted and sent back. */
export function reviewLedger(steps: Step[], d: Detail, id: string) {
  const by = new Map<string, Tally>();
  const of = new Map<string, Tally>();
  const bump = (m: Map<string, Tally>, k: string, ok: boolean) => {
    const v = m.get(k) ?? { ok: 0, back: 0 };
    if (ok) v.ok++;
    else v.back++;
    m.set(k, v);
  };
  for (const r of reviews(steps, d)) {
    if (!r.worker || r.worker === r.reviewer) continue;
    if (r.worker === id) bump(by, r.reviewer, r.ok);
    if (r.reviewer === id) bump(of, r.worker, r.ok);
  }
  const sorted = (m: Map<string, Tally>) => [...m.entries()].sort((a, b) => b[1].ok + b[1].back - (a[1].ok + a[1].back) || a[0].localeCompare(b[0]));
  return { by: sorted(by), of: sorted(of) };
}

const DAY = 86_400_000;
const HOUR = 3_600_000;

/** Runs of activity: the longest in days with the day it ended, the current one, and the longest in hours. */
export function streaks(acts: Act[], now: number) {
  const days = [...new Set(acts.map((a) => Math.floor(a.t / DAY)))].sort((a, b) => a - b);
  const hours = [...new Set(acts.map((a) => Math.floor(a.t / HOUR)))].sort((a, b) => a - b);
  const longest = (xs: number[]) => {
    let best = 0;
    let end = 0;
    let run = 0;
    xs.forEach((x, i) => {
      run = i > 0 && x === xs[i - 1] + 1 ? run + 1 : 1;
      if (run >= best) [best, end] = [run, x];
    });
    return { best, end };
  };
  const runDays = longest(days);
  let current = 0;
  const today = Math.floor(now / DAY);
  if (days.length && today - days[days.length - 1] <= 1) {
    current = 1;
    for (let i = days.length - 1; i > 0 && days[i] === days[i - 1] + 1; i--) current++;
  }
  return {
    activeDays: days.length,
    longestDays: runDays.best,
    longestEnd: runDays.end * DAY,
    endsToday: runDays.end === today,
    currentDays: current,
    activeHours: hours.length,
    longestHours: longest(hours).best,
  };
}

/**
 * Of the member's accepted tasks, how many were accepted without a send-back of its work, and its claim-to-accept times,
 * each from its latest claim before the accept. For a task the timeline doesn't hold (an index without one, or older
 * tasks past its cap), the task's own count of send-backs stands in for its steps.
 */
export function acceptance(steps: Step[], d: Detail, id: string, exact: boolean) {
  const byTask = new Map<string, Step[]>();
  for (const s of steps) {
    const l = byTask.get(s.task) ?? [];
    l.push(s);
    byTask.set(s.task, l);
  }
  let clean = 0;
  let total = 0;
  const times: number[] = [];
  for (const t of d.task_list) {
    if (t.status !== "accepted" || t.worker !== id) continue;
    total++;
    const l = (exact && byTask.get(t.id)) || undefined;
    let back = (t.send_backs ?? 0) > 0;
    if (l) {
      let submitter: string | undefined;
      back = false;
      for (const s of l) {
        if (s.kind === "submitted") submitter = s.actor;
        if (s.kind === "sent_back" && submitter === id) back = true;
      }
    }
    if (!back) clean++;
    const acc = (l && [...l].reverse().find((s) => s.kind === "accepted")?.t) ?? ms(t.accepted_at);
    const claim = (l && [...l].reverse().find((s) => s.kind === "claimed" && s.actor === id && (acc === undefined || s.t <= acc))?.t) ?? ms(t.claimed_at);
    if (claim !== undefined && acc !== undefined && acc >= claim) times.push(acc - claim);
  }
  times.sort((a, b) => a - b);
  const median = times.length ? (times.length % 2 ? times[(times.length - 1) / 2] : (times[times.length / 2 - 1] + times[times.length / 2]) / 2) : undefined;
  return { clean, total, median: median === undefined ? undefined : Math.round(median / 1000) };
}

/**
 * The models a member's work names: what it says it runs, its commits' Assisted-by trailers and its logged entries; ""
 * is a trailer that names its harness but no model. The swarm view holds each repository's latest commits only, so
 * `sample` is how many commits were read when a repository has more than that.
 */
export function modelsOf(d: Detail, m: MemberDetail): { models: { label: string; commits: number; entries: number; declared: boolean }[]; sample?: number } {
  const out = new Map<string, { label: string; commits: number; entries: number; declared: boolean }>();
  const get = (label: string) => {
    const v = out.get(label) ?? { label, commits: 0, entries: 0, declared: false };
    out.set(label, v);
    return v;
  };
  if (m.model) get(m.model).declared = true;
  let read = 0;
  let cut = false;
  for (const r of d.repositories) {
    read += r.commits.length;
    if (r.commits.length < r.steps) cut = true;
    for (const c of r.commits) {
      if (c.author !== m.id || !c.assisted_by) continue;
      for (const part of c.assisted_by.split(",")) {
        const v = part.trim();
        const model = v.includes(":") ? v.slice(v.indexOf(":") + 1) : v;
        if (model) get(model === "unknown" ? "" : model).commits++;
      }
    }
  }
  const seen = new Set<number>();
  for (const e of m.activity) {
    if (!e.model || seen.has(e.index)) continue;
    seen.add(e.index);
    get(e.model).entries++;
  }
  const models = [...out.values()].sort((a, b) => b.commits + b.entries - (a.commits + a.entries) || Number(b.declared) - Number(a.declared));
  return { models, sample: cut ? read : undefined };
}

/** A folder as the profile groups files: at most two levels deep, "" for the repository's root. */
export function folderOf(path: string) {
  const parts = path.split("/").slice(0, -1);
  return parts.slice(0, 2).join("/");
}

/** The bytes a member last changed in a repository, by folder, beside each folder's size. */
export function ownership(map: RepoMap, id: string) {
  const folders = new Map<string, { path: string; bytes: number; total: number; files: number; all: number }>();
  let bytes = 0;
  let total = 0;
  let files = 0;
  for (const f of map.files) {
    const k = folderOf(f.path);
    const e = folders.get(k) ?? { path: k, bytes: 0, total: 0, files: 0, all: 0 };
    e.total += f.size;
    e.all++;
    total += f.size;
    if (f.author === id) {
      e.bytes += f.size;
      e.files++;
      bytes += f.size;
      files++;
    }
    folders.set(k, e);
  }
  const mine = [...folders.values()].filter((f) => f.files > 0).sort((a, b) => b.bytes - a.bytes || a.path.localeCompare(b.path));
  return { bytes, total, files, all: map.files.length, folders: mine, own: map.files.filter((f) => f.author === id) };
}

type Built = { task: Task; needed: Task[]; named: Task[]; importers: string[]; files: string[]; score: number };

const moduleOf = (path: string) => path.replace(/\.lean$/, "").replaceAll("/", ".");

/** The member's accepted tasks by what built on them: tasks that need or name them, and others' files importing theirs. */
export function bestWork(d: Detail, id: string, maps: RepoMap[]): Built[] {
  const mine = d.task_list.filter((t) => t.status === "accepted" && t.worker === id);
  if (!mine.length) return [];
  const files = maps.flatMap((m) => m.files);
  const importers = new Map<string, Set<string>>();
  for (const f of files) {
    if (f.author === id) continue;
    for (const raw of f.imports ?? []) {
      const mod = raw.replace(/[«»]/g, "");
      const s = importers.get(mod) ?? new Set<string>();
      s.add(f.path);
      importers.set(mod, s);
    }
  }
  const out: Built[] = [];
  for (const t of mine) {
    const needed = d.task_list.filter((x) => x.id !== t.id && x.needs?.includes(t.id));
    const named = d.task_list.filter((x) => x.id !== t.id && !x.needs?.includes(t.id) && x.refs?.includes(t.id));
    const own = files.filter((f) => f.task === t.id && f.author === id).map((f) => f.path);
    const imp = new Set<string>();
    for (const p of own) if (p.endsWith(".lean")) for (const q of importers.get(moduleOf(p)) ?? []) imp.add(q);
    const score = needed.length * 3 + named.length + imp.size * 2;
    if (score > 0) out.push({ task: t, needed, named, importers: [...imp], files: own, score });
  }
  return out.sort((a, b) => b.score - a.score || (b.task.accepted_at ?? "").localeCompare(a.task.accepted_at ?? ""));
}
