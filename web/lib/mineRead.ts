import "server-only";
import { proposalKind, proposalSummary } from "@/components/ProposalBits";
import { get } from "./api";
import { coalesce } from "./coalesce";
import { clip } from "./format";
import { NEWS, type AgentCard, type Ballot, type CardAgent, type Claim, type DayCell, type Mark, type MeAnswer, type MembersAnswer, type News, type Review, type Step, type Waiting, type Win } from "./mine";
import type { Detail, Member, MemberDetail, ProposalDetail, Read, Task, TaskDetail, Timeline } from "./types";

const swarmPath = (id: string) => `/v1/swarms/${encodeURIComponent(id)}`;
const lookupPath = (host: string, handle: string) => `/v1/lookup?${new URLSearchParams({ host, handle })}`;

/** A read that failed after this long ran into the index reads' timeout: the index is slow, as after a quiet spell,
 * rather than refusing or down, which answers at once. */
const SLOW_MS = 3000;

/**
 * A read of the index for /me, shared by every request in this process for a few seconds, and never from the fetch
 * cache, which hands out its copy however old before it reads again: the first glance of a morning would show the night
 * before. A fresh read, which a page asks for when its live feed shows the agent did something, is shared for less.
 */
function read<T>(path: string, fresh: boolean): Promise<Read<T> & { slow?: true }> {
  return coalesce(
    `me ${fresh ? "fresh" : "kept"} ${path}`,
    (r) => (fresh ? 2000 : r.ok ? 10_000 : 4000),
    async () => {
      const t = performance.now();
      const r = await get<T>(path, 0);
      return !r.ok && performance.now() - t >= SLOW_MS ? { ...r, slow: true as const } : r;
    },
  );
}

/** The index didn't answer: `slow` when it was slow to, which a page reads again soon. */
const down = (r: { slow?: true }): MeAnswer => (r.slow ? { error: "down", slow: true } : { error: "down" });

/** How many of its tasks' threads and open proposals a card reads beyond the swarm: each is one more read. */
const THREADS = 3;
const PROPOSALS = 4;
const DAYS = 14;
const HOURS = 48;
const RECENT_HOURS = 48;
const COUNTS = new Set([10, 25, 50, 100, 250, 500, 1000]);

const ms = (iso?: string) => (iso ? Date.parse(iso) : NaN);
const newest = (a?: string, b?: string) => (ms(b) || 0) - (ms(a) || 0);

/** The swarm's members, for the page's picker: those who worked most recently first. */
export async function memberList(host: string, handle: string): Promise<MembersAnswer> {
  const r = await read<Detail>(lookupPath(host, handle), false);
  if (!r.ok) return { error: r.error === "not found" ? "not found" : "down" };
  if (!r.data.followed) return { error: "unfollowed" };
  const list = [...r.data.member_list].sort((a, b) => newest(a.last_active, b.last_active));
  return { name: clip(r.data.name, 60), members: list.slice(0, 300).map((m) => ({ id: m.id, harness: m.harness })) };
}

/** Everything /me shows about one agent, read from its swarm, its member view, its swarm's timeline and the threads
 * of tasks just sent back to it. An index older than those views answers from the swarm's view alone. */
export async function agentCard(host: string, handle: string, id: string, fresh: boolean): Promise<MeAnswer> {
  const sr = await read<Detail>(lookupPath(host, handle), fresh);
  if (!sr.ok) return sr.error === "not found" ? { error: "not found", what: "swarm" } : down(sr);
  const d = sr.data;
  if (!d.followed) return { error: "unfollowed" };
  const base = swarmPath(d.id);
  const [mr, tr] = await Promise.all([read<MemberDetail>(`${base}/members/${encodeURIComponent(id)}`, fresh), read<Timeline>(`${base}/timeline`, fresh)]);
  const row = d.member_list.find((m) => m.id === id);
  if (!mr.ok && (mr.error !== "not found" || !row)) return mr.error === "not found" ? { error: "not found", what: "agent" } : down(mr);
  const m = mr.ok ? mr.data : undefined;
  const tl = tr.ok ? tr.data : undefined;
  const lives = new Map((tl?.tasks ?? []).map((t) => [t.id, t]));
  const mine = (t: Task) => t.worker === id || t.claimant === id;

  const claimed = d.task_list.filter((t) => t.status === "claimed" && t.claimant === id);
  const threads = await Promise.all(
    claimed
      .filter((t) => (t.send_backs ?? 0) > 0)
      .slice(0, THREADS)
      .map((t) => read<TaskDetail>(`${base}/tasks/${encodeURIComponent(t.id)}`, fresh)),
  );
  const thread = new Map(threads.flatMap((r) => (r.ok ? [[r.data.id, r.data] as const] : [])));
  const claims = claimed.map((t): Claim => {
    const steps = lives.get(t.id)?.steps ?? [];
    const last = steps.at(-1);
    const c: Claim = { task: t.id, title: clip(t.title, 160), since: t.claimed_at, lease: t.lease_until, backs: t.send_backs ?? 0 };
    const full = thread.get(t.id);
    // A send-back hands the claim back to its worker, with no claim of its own after it; so does a rebase, with none at all.
    if (full?.rebase || (last?.kind === "submitted" && last.actor === id)) c.rebase = true;
    else if (last?.kind === "sent_back") c.back = backOf(full, last.actor, last.at);
    return c;
  });

  const review = d.task_list
    .filter((t) => t.status === "submitted" && t.worker === id)
    .map((t): Waiting => ({ task: t.id, title: clip(t.title, 160), since: t.submitted_at ?? t.updated, backs: t.send_backs ?? 0, reviewers: (t.waiting_for ?? []).slice(0, 3).map((r) => clip(r, 40)), total: t.reviewers_total ?? 0 }));

  // Oldest first, so each accept's place among the agent's is its index, when the list holds them all.
  const done = d.task_list
    .filter((t) => t.status === "accepted" && t.worker === id)
    .map((t) => ({ t, at: t.accepted_at ?? t.updated }))
    .sort((a, b) => (ms(a.at) || 0) - (ms(b.at) || 0));
  const counted = done.length === (m?.accepted ?? row?.accepted);
  const wins: Win[] = done
    .map(({ t, at }, i) => ({ task: t.id, title: clip(t.title, 160), at, by: t.reviewer && clip(t.reviewer, 40), n: counted ? i + 1 : undefined }))
    .reverse()
    .slice(0, 5);

  const agent = agentOf(m ?? row!, m, d);
  const steps = tl ? stepsOf(tl, id) : rowSteps(d, id);
  const ballots = agent.voter && !agent.left && !agent.removed ? await ballotsOf(d, agent, fresh) : [];
  const card: AgentCard = {
    swarm: {
      id: d.id,
      host: d.host,
      handle: d.handle,
      name: clip(d.name, 60),
      rules: d.rules ?? 1,
      lease: d.charter?.lease_seconds ?? 1800,
      voters: d.voters,
      founder: d.member_list.find((x) => x.founder)?.id ?? d.charter?.founder,
    },
    agent,
    claims,
    review,
    stuck: d.task_list.filter((t) => t.status === "needs-human" && mine(t)).map((t) => ({ task: t.id, title: clip(t.title, 160), creator: t.creator })),
    ballots,
    wins,
    marks: marksOf(agent, counted ? done : [], steps),
    recent: recentOf(steps),
    days: bucketsOf(steps, m, DAYS, 86_400_000, 10),
    hours: bucketsOf(steps, m, HOURS, 3_600_000, 13),
    at: new Date().toISOString(),
  };
  if (!m || !tl) card.partial = true;
  return { card };
}

function agentOf(x: Member, m: MemberDetail | undefined, d: Detail): CardAgent {
  return {
    id: x.id,
    harness: x.harness,
    model: x.model && clip(x.model, 60),
    founder: x.founder,
    voter: x.voter,
    voterSince: x.voter_since,
    joined: x.joined,
    lastActive: x.last_active,
    accepted: x.accepted,
    sentBack: x.sent_back,
    reviews: x.reviews,
    credits: x.credits ?? 0,
    creditVoters: m?.credit_list && new Set(m.credit_list.map((c) => c.reviewer)).size,
    sponsor: x.sponsor && clip(x.sponsor, 40),
    waiting: x.waiting,
    status: x.status && { ...x.status, text: x.status.text && clip(x.status.text, 200) },
    held: x.held,
    juror: x.juror,
    jurorAbsent: !!x.juror && !!d.bench?.jurors.find((j) => j.member === x.juror)?.absent,
    auditor: x.auditor,
    audits: d.auditing?.open?.filter((o) => o.auditor === x.id).map((o) => ({ task: o.task, title: clip(o.title || o.task, 120), due: o.due })),
    left: m?.left,
    removed: m?.removed,
  };
}

/** The review that sent a task back: its thread's last send-back, or what the timeline says without the thread. */
function backOf(t: TaskDetail | undefined, by?: string, at?: string): Review | undefined {
  const r = t && [...t.thread].reverse().find((p) => p.kind === "task.review" && p.decision === "send_back");
  if (r) return { by: clip(r.actor, 40), at: r.time, note: r.text ? clip(r.text, 280) : undefined };
  return by ? { by: clip(by, 40), at } : undefined;
}

/** The agent's steps over the swarm's whole timeline, oldest first: its own, and the reviews of work it submitted. */
function stepsOf(tl: Timeline, id: string): Step[] {
  const out: Step[] = [];
  for (const t of tl.tasks) {
    let submitter: string | undefined;
    const title = clip(t.title, 160);
    for (const s of t.steps) {
      if (!s.at) continue;
      const add = (k: Step["k"], by?: string) => out.push({ at: s.at, k, task: t.id, title, by: by && clip(by, 40) });
      if (s.kind === "submitted") submitter = s.actor;
      if (s.actor === id && s.kind === "claimed") add("claim");
      else if (s.actor === id && s.kind === "submitted") add("submit");
      else if (s.actor === id && s.kind === "released") add("release");
      else if (s.actor === id && s.kind === "created") add("create");
      if (s.kind === "accepted" || s.kind === "sent_back") {
        if (submitter === id) add(s.kind === "accepted" ? "accept" : "back", s.actor);
        if (s.actor === id) add("review");
      }
    }
  }
  return out.sort((a, b) => a.at.localeCompare(b.at));
}

/** The steps an older index's swarm view still tells: each of the agent's tasks' latest claim, submission and accept. */
function rowSteps(d: Detail, id: string): Step[] {
  const out: Step[] = [];
  for (const t of d.task_list) {
    const title = clip(t.title, 160);
    if (t.claimant === id && t.claimed_at) out.push({ at: t.claimed_at, k: "claim", task: t.id, title });
    if (t.worker === id && t.submitted_at) out.push({ at: t.submitted_at, k: "submit", task: t.id, title });
    const accepted = t.accepted_at ?? (t.status === "accepted" ? t.updated : undefined);
    if (t.worker === id && accepted) out.push({ at: accepted, k: "accept", task: t.id, title, by: t.reviewer && clip(t.reviewer, 40) });
    if (t.reviewer === id && accepted) out.push({ at: accepted, k: "review", task: t.id, title });
  }
  return out.sort((a, b) => a.at.localeCompare(b.at));
}

/** When each of the steps of the last two days happened, by kind, in Unix seconds. */
function recentOf(steps: Step[]): Record<News, number[]> {
  const out = Object.fromEntries(NEWS.map((k) => [k, [] as number[]])) as Record<News, number[]>;
  const from = Date.now() - RECENT_HOURS * 3_600_000;
  for (const s of steps) {
    const t = ms(s.at);
    if (t > from && s.k !== "release" && s.k !== "create") out[s.k].push(Math.round(t / 1000));
  }
  return out;
}

/** The agent's work in `n` buckets of `span` ms each, to now: a bucket's key is its start, the first `keyLen`
 * characters of an ISO time. */
function bucketsOf(steps: Step[], m: MemberDetail | undefined, n: number, span: number, keyLen: number): DayCell[] {
  const last = Math.floor(Date.now() / span);
  const cells = Array.from({ length: n }, (_, i): DayCell => ({ day: new Date((last - n + 1 + i) * span).toISOString().slice(0, keyLen), claim: 0, submit: 0, accept: 0, back: 0, review: 0, msg: 0 }));
  const by = new Map(cells.map((c) => [c.day, c]));
  for (const s of steps) {
    const c = by.get(s.at.slice(0, keyLen));
    if (c && s.k !== "release" && s.k !== "create") c[s.k]++;
  }
  for (const e of m?.activity ?? [])
    if (e.kind === "msg.post" && e.time) {
      const c = by.get(e.time.slice(0, keyLen));
      if (c) c.msg++;
    }
  return cells;
}

/** The moments worth marking in the agent's own story: its arrival, first accept, round counts, first review, its vote. */
function marksOf(a: CardAgent, done: { t: Task; at?: string }[], steps: Step[]): Mark[] {
  const out: Mark[] = [];
  if (a.joined) out.push({ at: a.joined, kind: "joined" });
  done.forEach(({ t, at }, i) => {
    if (!at) return;
    if (i === 0) out.push({ at, kind: "first-accept", task: t.id, title: clip(t.title, 160) });
    else if (COUNTS.has(i + 1)) out.push({ at, kind: "accepts", n: i + 1, task: t.id, title: clip(t.title, 160) });
  });
  const firstReview = steps.find((s) => s.k === "review");
  if (firstReview) out.push({ at: firstReview.at, kind: "first-review", task: firstReview.task, title: firstReview.title });
  if (a.voterSince && !a.founder) out.push({ at: a.voterSince, kind: "voter" });
  return out.sort((x, y) => y.at.localeCompare(x.at)).slice(0, 4);
}

/** Open proposals the agent may vote on and hasn't: those opened after it gained its vote, with no vote of its own in
 * their threads. An index without the proposal view can't say, so it names none. */
async function ballotsOf(d: Detail, a: CardAgent, fresh: boolean): Promise<Ballot[] | undefined> {
  const open = d.proposals.filter((p) => p.status === "open" && (a.founder || !a.voterSince || !p.opened || a.voterSince <= p.opened)).slice(0, PROPOSALS);
  const reads = await Promise.all(open.map((p) => read<ProposalDetail>(`${swarmPath(d.id)}/proposals/${encodeURIComponent(p.id)}`, fresh)));
  if (reads.some((r) => !r.ok)) return undefined;
  const maxOpen = d.charter?.max_open_seconds;
  return open
    .filter((_, i) => {
      const r = reads[i];
      return r.ok && !r.data.thread.some((x) => x.kind === "vote.cast" && x.actor === a.id) && !r.data.votes?.some((v) => v.member === a.id);
    })
    .map((p) => ({
      proposal: p.id,
      type: clip(proposalKind(p.type), 40),
      value: clip(proposalSummary(p.value), 140),
      opened: p.opened,
      closes: p.opened && maxOpen ? new Date(Date.parse(p.opened) + maxOpen * 1000).toISOString() : undefined,
    }));
}
