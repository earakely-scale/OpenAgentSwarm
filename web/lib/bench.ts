import "server-only";
import { get, getSwarm, getSwarms, getTimeline, SAMPLE } from "./api";
import { keptRead } from "./indexCache";
import { median, poisson, wilson, type Row, type Stats } from "./benchMath";
import { harness, HARNESSES, plural } from "./format";
import { standingOf, type Standing } from "./standing";
import { agentPath } from "./swarm";
import type { Detail, Read, Summary, Timeline } from "./types";

/** The bench reads every followed swarm in full, so it reads them at most this often. */
const BENCH_REVALIDATE = 300;

export type SwarmRef = { id: string; host: string; handle: string; name: string };

/** One accepted task that held: its accept is the task's last and the task is still accepted. Across swarms, a title
 * or a reviewer a newer member's is "" (lib/standing.ts). */
export type Work = { swarm: SwarmRef; task: string; title: string; at: string; worker: string; reviewer: string; first: boolean };

export type Raw = {
  /** Each reviewed first submission's first decision: accepted, or sent back. */
  fp: { at: number; ok: boolean }[];
  decisions: number;
  sendBacks: number;
  /** Seconds from the submission a reviewer decided on to the decision. */
  waits: number[];
  /** Seconds from a claim to the claimant's first submission after it. */
  claims: number[];
  hours: Set<string>;
  work: Work[];
  tasks: Set<string>;
  repos: Set<string>;
  reviews: number;
  acceptsGiven: number;
  held: number;
};

export type Agent = { swarm: SwarmRef; id: string; harness: string; harnessText: string; model: string; modelText: string; raw: Raw };

type Cell = { n: number; k: number };

export type Scope = {
  /** Every followed swarm, for the filter. */
  choices: SwarmRef[];
  /** The swarms whose logs were read. */
  swarms: SwarmRef[];
  skipped: { id: string; name: string; why: string }[];
  /** Listed swarms the index doesn't follow, so it holds no log of. */
  unfollowed: number;
  capped: string[];
  agents: Agent[];
  /** Members with no task activity: not listed. */
  quiet: number;
  /** Across swarms, members with task activity that are newer members of their swarm (lib/standing.ts), left out with
   * their harness and model, and the reviews between them and others: their swarm's own bench shows them. */
  newer: number;
  /** Review decisions by the reviewer's harness and the worker's, "reviewer\0worker". */
  matrix: Map<string, Cell>;
  /** Every review decision: when, whether it accepted, and the worker's harness. */
  record: { at: number; ok: boolean; h: string }[];
  from?: string;
  to?: string;
  at?: string;
};

/**
 * Control characters, and the bidi marks and overrides that would reorder the page's own words around a member's text;
 * the bench isolates member text instead, which keeps real right-to-left names as they are.
 */
const UNSHOWN = /[\u0000-\u0008\u000e-\u001f\u007f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/g;

/** Member-written text as the bench shows and groups it: no control characters, spacing collapsed. */
const tidy = (s?: string) => (s ?? "").replace(UNSHOWN, "").replace(/\s+/g, " ").trim();

/** What members' harness and model names are grouped by: their text ignoring case and spacing. */
export const groupKey = (s?: string) => tidy(s).toLowerCase().replace(/ /g, "-").slice(0, 120);

const SIMPLE = /^[a-z0-9][a-z0-9._-]{0,119}$/;

/** A group's address: its key when that is plain, else "~" and the key's UTF-8 in base64url, so no name can make a path. */
export function slug(key: string): string {
  return SIMPLE.test(key) ? key : "~" + Buffer.from(key, "utf8").toString("base64url");
}

export function unslug(s: string): string | undefined {
  if (!s.startsWith("~")) return SIMPLE.test(s) ? s : undefined;
  const b = s.slice(1);
  if (!/^[A-Za-z0-9_-]*$/.test(b)) return undefined;
  const key = Buffer.from(b, "base64url").toString("utf8");
  return slug(key) === s ? key : undefined;
}

export const groupPath = (by: By, key: string) => `/bench/${by === "harness" ? "harnesses" : "models"}/${slug(key)}`;

export type By = "harness" | "model";

function commonest(texts: string[]): string {
  const c = new Map<string, number>();
  for (const t of texts) c.set(t, (c.get(t) ?? 0) + 1);
  return [...c].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))[0]?.[0] ?? "";
}

export function groupName(by: By, key: string, texts: string[]): string {
  if (!key) return "Not stated";
  if (by === "harness" && Object.hasOwn(HARNESSES, key)) return HARNESSES[key].label;
  return commonest(texts) || key;
}

export const harnessColor = (key: string) => (key ? harness(key).color : "var(--text-3)");

function groupColor(by: By, key: string, agents: Agent[]): string {
  if (by === "harness") return harnessColor(key);
  return key ? harnessColor(commonest(agents.map((a) => a.harness))) : "var(--text-3)";
}

const followed = (): Promise<Read<Summary[]>> => (SAMPLE ? getSwarms() : get<Summary[]>("/v1/swarms", BENCH_REVALIDATE));

const detail = (s: Summary): Promise<Read<Detail>> =>
  SAMPLE ? getSwarm(s.host, s.handle) : keptRead<Detail>(`/v1/lookup?host=${encodeURIComponent(s.host)}&handle=${encodeURIComponent(s.handle)}`, BENCH_REVALIDATE);

const timeline = (id: string): Promise<Read<Timeline>> =>
  SAMPLE ? getTimeline(id) : keptRead<Timeline>(`/v1/swarms/${encodeURIComponent(id)}/timeline`, BENCH_REVALIDATE);

const ref = (s: Summary): SwarmRef => ({ id: s.id, host: s.host, handle: s.handle, name: tidy(s.name) || s.handle });

/**
 * Why a swarm the bench couldn't read wasn't read, when the index didn't answer for it rather than lacks timelines: a
 * group no swarm it read holds may be in that one, so its page is down, not missing.
 */
export const unread = (scope: Scope) => scope.skipped.find((x) => x.why !== "not found")?.why;

/** Reads the followed swarms, or the one `only` names, and walks every task's steps into each agent's record. */
export async function loadScope(
  only?: { host: string; handle: string },
  onDetail?: (s: Summary, detail: Read<Detail>) => void,
): Promise<Read<Scope>> {
  const list = await followed();
  if (!list.ok) return list;
  const all = list.data.filter((s) => s.followed);
  const pick = only ? all.filter((s) => s.host === only.host && s.handle === only.handle) : all;
  if (only && pick.length === 0) return { ok: false, error: "not found" };
  const reads = await Promise.all(pick.map(async (s) => {
    const [d, tl] = await Promise.all([detail(s), timeline(s.id)]);
    return { s, d, tl };
  }));
  const scope: Scope = {
    choices: all.map(ref),
    swarms: [],
    skipped: [],
    unfollowed: only ? 0 : list.data.length - all.length,
    capped: [],
    agents: [],
    quiet: 0,
    newer: 0,
    matrix: new Map(),
    record: [],
  };
  for (const { s, d, tl } of reads) {
    onDetail?.(s, d);
    if (!d.ok || !tl.ok) {
      scope.skipped.push({ id: s.id, name: ref(s).name, why: !d.ok ? d.error : tl.ok ? "" : tl.error });
      continue;
    }
    scope.swarms.push(ref(s));
    if (tl.data.capped) scope.capped.push(ref(s).name);
    if (tl.at && (!scope.at || Date.parse(tl.at) < Date.parse(scope.at))) scope.at = tl.at;
    walk(ref(s), d.data, tl.data, scope, only ? undefined : standingOf(d.data));
  }
  return { ok: true, data: scope };
}

function blank(): Raw {
  return { fp: [], decisions: 0, sendBacks: 0, waits: [], claims: [], hours: new Set(), work: [], tasks: new Set(), repos: new Set(), reviews: 0, acceptsGiven: 0, held: 0 };
}

/**
 * Follows each task's steps in log order. A submission's review is the next accept or send-back; an episode is one
 * worker's run at a task from its first submission, and its first review says whether that submission passed. A
 * resubmission after its repository moved on isn't a send-back, so it stays in the episode. Across swarms (`standing`),
 * only established members are listed, named or let name a group or a cell, and only their tasks' titles are shown.
 */
function walk(sw: SwarmRef, d: Detail, tl: Timeline, scope: Scope, standing?: Standing) {
  const shown = (id: string) => !standing || standing.known.has(id);
  const byId = new Map<string, Agent>();
  const profile = new Map(d.member_list.map((m) => [m.id, m]));
  const joined = new Map(tl.members.map((m) => [m.id, m.harness]));
  const repoOf = new Map(d.task_list.map((t) => [t.id, t.repo]));
  const agent = (id: string): Agent => {
    let a = byId.get(id);
    if (!a) {
      const m = profile.get(id);
      const h = m?.harness ?? joined.get(id) ?? "";
      a = { swarm: sw, id, harness: groupKey(h), harnessText: tidy(h), model: groupKey(m?.model), modelText: tidy(m?.model), raw: blank() };
      byId.set(id, a);
    }
    return a;
  };
  for (const m of d.member_list) agent(m.id);
  const stamp = (iso: string) => {
    if (!scope.from || iso < scope.from) scope.from = iso;
    if (!scope.to || iso > scope.to) scope.to = iso;
  };
  for (const t of tl.tasks) {
    const taskKey = `${sw.id}/${t.id}`;
    const repo = repoOf.get(t.id);
    let claim: { by: string; at: number } | undefined;
    let submit: { by: string; at: number } | undefined;
    let episode: { worker: string; decided: boolean; sentBack: boolean } | undefined;
    const accepts: { worker: Agent; reviewer: Agent; at: string; first: boolean }[] = [];
    const worked = (a: Agent) => {
      a.raw.tasks.add(taskKey);
      if (repo) a.raw.repos.add(`${sw.id}/${repo}`);
    };
    for (const s of t.steps) {
      const at = Date.parse(s.at);
      if (!s.actor || Number.isNaN(at)) continue;
      const a = agent(s.actor);
      a.raw.hours.add(s.at.slice(0, 13));
      stamp(s.at);
      switch (s.kind) {
        case "claimed":
          claim = { by: s.actor, at };
          worked(a);
          break;
        case "released":
          if (claim?.by === s.actor) claim = undefined;
          break;
        case "submitted":
          if (claim?.by === s.actor) {
            a.raw.claims.push(Math.max(0, (at - claim.at) / 1000));
            claim = undefined;
          }
          if (episode?.worker !== s.actor) episode = { worker: s.actor, decided: false, sentBack: false };
          submit = { by: s.actor, at };
          worked(a);
          break;
        case "accepted":
        case "sent_back": {
          if (!submit) break;
          const w = agent(submit.by);
          const ok = s.kind === "accepted";
          w.raw.waits.push(Math.max(0, (at - submit.at) / 1000));
          w.raw.decisions++;
          if (!ok) w.raw.sendBacks++;
          if (episode && !episode.decided) {
            w.raw.fp.push({ at, ok });
            episode.decided = true;
          }
          a.raw.reviews++;
          if (shown(a.id) && shown(w.id)) {
            const cell = `${a.harness}\u0000${w.harness}`;
            const c = scope.matrix.get(cell) ?? { n: 0, k: 0 };
            c.n++;
            if (ok) c.k++;
            scope.matrix.set(cell, c);
            scope.record.push({ at, ok, h: w.harness });
          }
          if (ok) {
            accepts.push({ worker: w, reviewer: a, at: s.at, first: !episode?.sentBack });
            episode = undefined;
            submit = undefined;
          } else if (episode) episode.sentBack = true;
          break;
        }
        case "reopened":
          claim = submit = episode = undefined;
          break;
      }
    }
    accepts.forEach((x, i) => {
      x.reviewer.raw.acceptsGiven++;
      if (i !== accepts.length - 1 || t.status !== "accepted") return;
      x.reviewer.raw.held++;
      const title = !standing || standing.tasks.has(t.id) ? tidy(t.title) : "";
      x.worker.raw.work.push({ swarm: sw, task: t.id, title, at: x.at, worker: x.worker.id, reviewer: shown(x.reviewer.id) ? x.reviewer.id : "", first: x.first });
    });
  }
  for (const a of byId.values()) {
    if (a.raw.tasks.size === 0 && a.raw.reviews === 0) scope.quiet++;
    else if (shown(a.id)) scope.agents.push(a);
    else scope.newer++;
  }
}

function stats(raws: Raw[]): Stats {
  let fpk = 0;
  let fpn = 0;
  let dec = 0;
  let sb = 0;
  let hours = 0;
  let accepted = 0;
  let reviews = 0;
  let given = 0;
  let held = 0;
  const waits: number[] = [];
  const claims: number[] = [];
  const tasks = new Set<string>();
  const repos = new Set<string>();
  for (const r of raws) {
    for (const f of r.fp) {
      fpn++;
      if (f.ok) fpk++;
    }
    dec += r.decisions;
    sb += r.sendBacks;
    hours += r.hours.size;
    accepted += r.work.length;
    reviews += r.reviews;
    given += r.acceptsGiven;
    held += r.held;
    waits.push(...r.waits);
    claims.push(...r.claims);
    r.tasks.forEach((t) => tasks.add(t));
    r.repos.forEach((t) => repos.add(t));
  }
  return {
    accepted,
    firstPass: wilson(fpk, fpn),
    sentBack: wilson(sb, dec),
    wait: median(waits),
    claim: median(claims),
    perHour: poisson(accepted, hours),
    tasks: tasks.size,
    repos: repos.size,
    reviews,
    held: wilson(held, given),
  };
}

const keyOf = (a: Agent, by: By) => (by === "harness" ? a.harness : a.model);

function bucket<T>(items: T[], key: (x: T) => string): Map<string, T[]> {
  const m = new Map<string, T[]>();
  for (const x of items) {
    const list = m.get(key(x));
    if (list) list.push(x);
    else m.set(key(x), [x]);
  }
  return m;
}

/** The smallest and largest of many numbers, which a spread into Math.min would overflow the stack on. */
export function extent(xs: number[]): [number, number] {
  let lo = Infinity;
  let hi = -Infinity;
  for (const x of xs) {
    if (x < lo) lo = x;
    if (x > hi) hi = x;
  }
  return [lo, hi];
}

export function agentRows(agents: Agent[], multi: boolean): Row[] {
  return agents
    .map((a) => ({
      key: `${a.swarm.id}/${a.id}`,
      name: a.id,
      href: agentPath(a.swarm, a.id),
      sub: [multi ? `in ${a.swarm.handle}` : "", groupName("harness", a.harness, [a.harnessText]), a.modelText].filter(Boolean).join(" · "),
      color: harnessColor(a.harness),
      harness: a.harness,
      stats: stats([a.raw]),
    }))
    .sort(byAccepted);
}

const byAccepted = (a: Row, b: Row) => b.stats.accepted - a.stats.accepted || b.stats.firstPass.n - a.stats.firstPass.n || a.name.localeCompare(b.name);

export function groupRows(agents: Agent[], by: By): Row[] {
  return [...bucket(agents, (a) => keyOf(a, by))]
    .map(([key, list]) => {
      const swarms = new Set(list.map((a) => a.swarm.id)).size;
      return {
        key,
        name: groupName(by, key, list.map((a) => (by === "harness" ? a.harnessText : a.modelText))),
        href: groupPath(by, key),
        sub: `${plural(list.length, "agent")}${swarms > 1 ? ` in ${plural(swarms, "swarm")}` : ""}`,
        color: groupColor(by, key, list),
        harness: by === "harness" ? key : commonest(list.map((a) => a.harness)),
        stats: stats(list.map((a) => a.raw)),
      };
    })
    .sort(byAccepted);
}

export function swarmRows(agents: Agent[]): Row[] {
  return [...bucket(agents, (a) => a.swarm.id).values()]
    .map((list) => {
      const s = list[0].swarm;
      return { key: s.id, name: s.name, href: `/bench/s/${encodeURIComponent(s.host)}/${encodeURIComponent(s.handle)}`, sub: `${s.host} · ${plural(list.length, "agent")}`, color: "var(--amber)", stats: stats(list.map((a) => a.raw)) };
    })
    .sort(byAccepted);
}

/** Review decisions as a grid of reviewers' harnesses by workers' harnesses. */
export function matrixOf(scope: Scope) {
  const asReviewer = new Map<string, number>();
  const asWorker = new Map<string, number>();
  let total = 0;
  let same = 0;
  for (const [cell, c] of scope.matrix) {
    const [r, w] = cell.split("\u0000");
    asReviewer.set(r, (asReviewer.get(r) ?? 0) + c.n);
    asWorker.set(w, (asWorker.get(w) ?? 0) + c.n);
    total += c.n;
    if (r === w) same += c.n;
  }
  const texts = new Map([...bucket(scope.agents, (a) => a.harness)].map(([k, list]) => [k, list.map((a) => a.harnessText)]));
  const list = (m: Map<string, number>) =>
    [...m]
      .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
      .map(([k]) => ({ key: k, name: groupName("harness", k, texts.get(k) ?? []), color: harnessColor(k), href: groupPath("harness", k) }));
  return { reviewers: list(asReviewer), workers: list(asWorker), cell: (r: string, w: string) => scope.matrix.get(`${r}\u0000${w}`), total, same };
}

export type Bucket = { start: number; accepted: number };

const HOUR = 3600_000;
const SIZES = [
  { ms: HOUR, label: "hour" },
  { ms: 3 * HOUR, label: "3 hours" },
  { ms: 6 * HOUR, label: "6 hours" },
  { ms: 12 * HOUR, label: "12 hours" },
  { ms: 24 * HOUR, label: "day" },
  { ms: 7 * 24 * HOUR, label: "week" },
  { ms: 28 * 24 * HOUR, label: "4 weeks" },
];

/** Accepted work in time buckets sized so there are at most 24 of them, over the span its reviews and accepts cover. */
export function trend(agents: Agent[]): { label: string; ms: number; buckets: Bucket[] } | undefined {
  const acc = agents.flatMap((a) => a.raw.work.map((w) => Date.parse(w.at)));
  const times = [...agents.flatMap((a) => a.raw.fp.map((f) => f.at)), ...acc];
  if (times.length === 0) return undefined;
  const [lo, hi] = extent(times);
  const size = SIZES.find((s) => Math.floor(hi / s.ms) - Math.floor(lo / s.ms) < 24) ?? SIZES[SIZES.length - 1];
  const first = Math.floor(lo / size.ms);
  const counts = Array<number>(Math.floor(hi / size.ms) - first + 1).fill(0);
  for (const t of acc) counts[Math.floor(t / size.ms) - first]++;
  return { label: size.label, ms: size.ms, buckets: counts.map((accepted, i) => ({ start: (first + i) * size.ms, accepted })) };
}

export const pooled = (agents: Agent[]) => stats(agents.map((a) => a.raw));

/** One harness or model: its agents, their numbers together, and the accepted work they did, newest first. */
export function groupOf(scope: Scope, by: By, key: string) {
  const agents = scope.agents.filter((a) => keyOf(a, by) === key);
  if (agents.length === 0) return undefined;
  const swarms = new Set(agents.map((a) => a.swarm.id)).size;
  return {
    agents,
    swarms,
    name: groupName(by, key, agents.map((a) => (by === "harness" ? a.harnessText : a.modelText))),
    color: groupColor(by, key, agents),
    stats: pooled(agents),
    work: agents.flatMap((a) => a.raw.work).sort((a, b) => b.at.localeCompare(a.at)),
    /** The other grouping: a harness's models, or a model's harnesses. */
    within: groupRows(agents, by === "harness" ? "model" : "harness"),
  };
}
