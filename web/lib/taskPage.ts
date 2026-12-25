import { clip, plain } from "./format";
import { planTotals } from "./planmap";
import { workTrees, type WorkNode } from "./plans";
import { MAP_CAP, taskGraph } from "./taskgraph";
import type { Task } from "./types";

/** Past this many tasks a swarm's tasks page holds a page of them, and its filters, plans and map ask the server. */
export const WHOLE = 500;
/** Rows shown at first, and each time the reader asks for more; a big swarm's list shows at most LIST_MAX. */
export const PAGE = 50;
export const LIST_MAX = 500;
/** The plans the plan view shows, and the tasks that build on none the map strings below it as beads. */
export const PLANS = 40;
export const BEADS = 240;

export type Filter = { status: string; starters: boolean; q: string };

export const FILTERS = [
  { key: "", label: "All", match: () => true },
  { key: "open", label: "Open", match: (t: Task) => t.status === "open" },
  { key: "claimed", label: "In progress", match: (t: Task) => t.status === "claimed" },
  { key: "submitted", label: "In review", match: (t: Task) => t.status === "submitted" },
  { key: "accepted", label: "Accepted", match: (t: Task) => t.status === "accepted" },
  { key: "needs-human", label: "Needs a person", match: (t: Task) => t.status === "needs-human" },
  { key: "delegated", label: "Delegated", match: (t: Task) => t.status === "delegated" },
] as const;

/** The tasks a filter keeps, most recently updated first: by status, for newcomers, and by every word typed. */
export function filtered(tasks: Task[], f: Filter): Task[] {
  const status = FILTERS.find((x) => x.key === f.status) ?? FILTERS[0];
  const words = f.q.toLowerCase().split(/\s+/).filter(Boolean);
  return tasks
    .filter((t) => status.match(t) && (!f.starters || t.starter))
    .filter((t) => {
      if (words.length === 0) return true;
      const hay = `${t.id} ${t.title} ${t.excerpt ?? ""} ${t.summary ?? ""} ${t.claimant ?? ""} ${t.worker ?? ""} ${t.creator ?? ""}`.toLowerCase();
      return words.every((w) => hay.includes(w));
    })
    .sort((a, b) => String(b.updated ?? "").localeCompare(String(a.updated ?? "")));
}

/** A task as a row of the list shows it, its long text already cut to what the row prints. */
export function row(t: Task): Task {
  const text = plain(t.status === "open" ? t.excerpt : t.summary || t.excerpt, 220);
  return {
    id: t.id,
    title: clip(t.title, 160),
    status: t.status,
    starter: t.starter,
    repo: t.repo,
    claimant: t.claimant,
    worker: t.worker,
    reviewer: t.reviewer,
    waiting_for: t.waiting_for,
    reviewers_total: t.reviewers_total,
    send_backs: t.send_backs,
    messages: t.messages,
    updated: t.updated,
    ...(text && (t.status === "open" ? { excerpt: text } : { summary: text })),
  };
}

/** A task as the plan view and the map draw it. */
const slim = (t: Task): Task => ({ id: t.id, title: clip(t.title, 160), status: t.status, claimant: t.claimant, worker: t.worker, created: t.created, updated: t.updated, refs: t.refs, needs: t.needs });

/** One page of a big swarm's list: the rows from `offset` and how many the filter keeps in all. */
export type ListPage = { total: number; rows: Task[] };
/** The plan view: its first trees with every plan's totals, and how many plans there are. */
export type PlansPage = { trees: WorkNode[]; totals: [string, { steps: number; accepted: number }][]; count: number };
/** The map: the tasks it draws and strings as beads, and how many it leaves to the list. */
export type MapPage = { tasks: Task[]; linked: number; alone: number; matches?: string[] };

export function listPage(tasks: Task[], f: Filter, offset: number, limit = PAGE): ListPage {
  const all = filtered(tasks, f);
  return { total: all.length, rows: all.slice(offset, offset + limit).map(row) };
}

export function plansPage(tasks: Task[]): PlansPage {
  const trees = workTrees(tasks);
  const shown = trees.slice(0, PLANS);
  const totals = planTotals(tasks);
  const prune = (n: WorkNode): WorkNode => ({ t: slim(n.t), kids: n.kids.map(prune) });
  return { trees: shown.map(prune), totals: shown.flatMap((n) => (totals.has(n.t.id) ? [[n.t.id, totals.get(n.t.id)!] as [string, { steps: number; accepted: number }]] : [])), count: trees.length };
}

/** The order the map strings its beads in, as components/TaskMap.tsx groups them. */
const BEAD_ORDER = ["claimed", "submitted", "needs-human", "open", "accepted"];

/** What the map draws of every task: its graph's tasks and the first beads, which it lays out again on its own. */
export function mapPage(tasks: Task[], f?: Filter): MapPage {
  const g = taskGraph(tasks, MAP_CAP);
  const rank = (s: string) => (BEAD_ORDER.includes(s) ? BEAD_ORDER.indexOf(s) : BEAD_ORDER.length);
  const beads = [...g.alone].sort((a, b) => rank(a.status) - rank(b.status) || String(b.updated ?? "").localeCompare(String(a.updated ?? ""))).slice(0, BEADS);
  const drawn = [...g.nodes.map((n) => n.t), ...beads];
  const keep = f && (f.status || f.starters || f.q.trim()) ? new Set(filtered(drawn, f).map((t) => t.id)) : undefined;
  return { tasks: drawn.map(slim), linked: g.linked, alone: g.alone.length, ...(keep && { matches: [...keep] }) };
}

/** The number of plans a list has, for the view tabs, without drawing them. */
export const planCountOf = (tasks: Task[]) => workTrees(tasks).length;
