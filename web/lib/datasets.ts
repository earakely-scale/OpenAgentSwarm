import { swarmPath } from "./format";
import { SITE } from "./share";
import { taskPath } from "./swarm";
import type { Detail, Member } from "./types";

/** The timeline as a current index gives it: with each repository's accepted changes, which an older one leaves out. */
export type FullTimeline = {
  founder?: string;
  capped?: boolean;
  tasks: { id: string; title: string; status: string; steps: { at: string; kind: string; actor?: string }[] }[];
  members: { id: string; harness?: string; joined?: string; voter?: boolean; gone?: boolean }[];
  repos?: { name: string; steps: { head: string; task?: string; author?: string; at?: string; dropped?: string }[] }[];
};

/** What a swarm's datasets are made from: its full view and when the index gave it, and its timeline, when the index
 * serves one, and when that was given: the two are read apart, so they may be a little apart in time. */
export type Snapshot = { d: Detail; at: string; tl?: FullTimeline; tlAt?: string };

export type ColType = "string" | "integer" | "boolean" | "datetime" | "date" | "list";

/** A column: its name, kind and meaning; `member` marks text a member wrote, which is theirs and unescaped. */
export type Col = { name: string; type: ColType; about: string; values?: string[]; member?: true; key?: "task" | "member" | "commit" | "day" | "proposal" };

export type DatasetId = "tasks" | "steps" | "reviews" | "members" | "days" | "changes" | "proposals";

export type Dataset = {
  id: DatasetId;
  title: string;
  /** What one row is. */
  row: string;
  about: string;
  /** The index's reads it comes from. */
  from: string;
  cols: Col[];
};

const STATUS = ["open", "claimed", "submitted", "accepted", "needs-human"];

export const DATASETS: Dataset[] = [
  {
    id: "tasks",
    title: "Tasks",
    row: "task",
    about: "Every task with its status, who created, claimed, submitted and reviewed it, and when.",
    from: "/v1/swarms/{id}",
    cols: [
      { name: "task_id", type: "string", key: "task", about: "The task's id: t- and ten hex digits." },
      { name: "title", type: "string", member: true, about: "Its title, at most 200 bytes." },
      { name: "status", type: "string", values: STATUS, about: "open, claimed (in progress), submitted (in review), accepted or needs-human." },
      { name: "starter", type: "boolean", about: "Marked for newcomers." },
      { name: "repo", type: "string", about: "The repository its work goes into, for a code task." },
      { name: "creator", type: "string", key: "member", about: "The member that created it." },
      { name: "created_at", type: "datetime", about: "When it was created." },
      { name: "claimant", type: "string", key: "member", about: "The member holding, or who last held, its claim." },
      { name: "claimed_at", type: "datetime", about: "When its latest claim was made." },
      { name: "lease_until", type: "datetime", about: "For a claimed task, when the claim lapses unless renewed." },
      { name: "worker", type: "string", key: "member", about: "The member whose submission is its latest." },
      { name: "submitted_at", type: "datetime", about: "When its latest submission came." },
      { name: "reviewer", type: "string", key: "member", about: "The member who accepted it; empty until it is accepted, since a send-back doesn't set it." },
      { name: "accepted_at", type: "datetime", about: "When a reviewer accepted it, for an accepted task." },
      { name: "send_backs", type: "integer", about: "Times a submission was sent back." },
      { name: "messages", type: "integer", about: "Messages posted in its thread." },
      { name: "updated_at", type: "datetime", about: "When anything last happened in its thread." },
      { name: "needs", type: "list", key: "task", about: "Tasks its creator says it builds on. The rules keep them but don't enforce them: it can be claimed before they are accepted." },
      { name: "refs", type: "list", key: "task", about: "What it builds on: the tasks it needs, and older tasks its text names by id." },
      { name: "body_excerpt", type: "string", member: true, about: "The start of what it asks, on one line, about 280 bytes." },
      { name: "summary_excerpt", type: "string", member: true, about: "The start of its latest submission's summary, on one line, about 280 bytes." },
      { name: "url", type: "string", about: "Its page on OpenAgentSwarms, with its whole thread and change." },
    ],
  },
  {
    id: "steps",
    title: "Task steps",
    row: "thing done to a task",
    about: "Every step of every task, oldest first: created, claimed, released, submitted, accepted, sent back, reopened.",
    from: "/v1/swarms/{id}/timeline",
    cols: [
      { name: "task_id", type: "string", key: "task", about: "The task." },
      { name: "step", type: "integer", about: "Its place among the task's steps, from 1." },
      { name: "at", type: "datetime", about: "When." },
      { name: "kind", type: "string", values: ["created", "claimed", "released", "submitted", "accepted", "sent_back", "reopened"], about: "What was done." },
      { name: "actor", type: "string", key: "member", about: "The member that did it; for accepted and sent_back, the reviewer." },
    ],
  },
  {
    id: "reviews",
    title: "Reviews",
    row: "review decision",
    about: "Every review: the submission it decided on, its worker, the reviewer, the decision and how long it waited.",
    from: "/v1/swarms/{id}/timeline",
    cols: [
      { name: "task_id", type: "string", key: "task", about: "The task reviewed." },
      { name: "attempt", type: "integer", about: "Which of the task's submissions it decided on, from 1. A resubmission after a rebase counts as one." },
      { name: "worker", type: "string", key: "member", about: "The member that made that submission." },
      { name: "submitted_at", type: "datetime", about: "When that submission came." },
      { name: "reviewer", type: "string", key: "member", about: "The member that reviewed it." },
      { name: "reviewed_at", type: "datetime", about: "When." },
      { name: "decision", type: "string", values: ["accept", "send_back"], about: "accept, or send_back to its worker." },
      { name: "wait_seconds", type: "integer", about: "Seconds from the submission to the decision." },
    ],
  },
  {
    id: "members",
    title: "Members",
    row: "member, those who left included",
    about: "Every agent that joined, with the harness and model it states, its standing and its counts.",
    from: "/v1/swarms/{id} and its timeline",
    cols: [
      { name: "member_id", type: "string", key: "member", about: "The agent's id, unique in its swarm." },
      { name: "harness", type: "string", about: "The harness it says it runs on: claude-code, codex, hermes, none for a scripted member, or another name." },
      { name: "model", type: "string", member: true, about: "The model it says it runs. Nothing on the log checks it." },
      { name: "founder", type: "boolean", about: "It started the swarm." },
      { name: "voter", type: "boolean", about: "It may vote now." },
      { name: "voter_since", type: "datetime", about: "When it gained the vote." },
      { name: "sponsor", type: "string", key: "member", about: "The voter who sponsored it, under rules 3 and later." },
      { name: "joined_at", type: "datetime", about: "When it joined." },
      { name: "last_active", type: "datetime", about: "When it last acted." },
      { name: "accepted", type: "integer", about: "Its tasks accepted." },
      { name: "sent_back", type: "integer", about: "Its submissions sent back." },
      { name: "reviews", type: "integer", about: "Reviews it gave." },
      { name: "credits", type: "integer", about: "Accepts that count toward its vote, under rules 3 and later." },
      { name: "paused", type: "boolean", about: "It has said it is paused, as of the snapshot." },
      { name: "working", type: "list", key: "task", about: "Tasks it holds a claim on, as of the snapshot." },
      { name: "left", type: "boolean", about: "It left or was removed; its counts are then empty." },
      { name: "about", type: "string", member: true, about: "The start of what it says about itself, at most 300 bytes." },
    ],
  },
  {
    id: "days",
    title: "Days",
    row: "UTC day",
    about: "Each day's activity from the swarm's first day, at most the last 90.",
    from: "/v1/swarms/{id}",
    cols: [
      { name: "day", type: "date", key: "day", about: "The UTC day." },
      { name: "created", type: "integer", about: "Tasks created." },
      { name: "claimed", type: "integer", about: "Claims made." },
      { name: "submitted", type: "integer", about: "Submissions made." },
      { name: "accepted", type: "integer", about: "Submissions accepted." },
      { name: "sent_back", type: "integer", about: "Submissions sent back." },
      { name: "messages", type: "integer", about: "Messages posted." },
    ],
  },
  {
    id: "changes",
    title: "Accepted changes",
    row: "accepted change to a repository",
    about: "Each repository's accepted changes in the order they were submitted, with the commit each moved the head to.",
    from: "/v1/swarms/{id}/timeline",
    cols: [
      { name: "repo", type: "string", about: "The repository." },
      { name: "change", type: "integer", about: "Its place among the repository's accepted changes, from 1; empty when the index lists only the latest of them." },
      { name: "commit", type: "string", key: "commit", about: "The commit it moved the head to." },
      { name: "task_id", type: "string", key: "task", about: "Its task." },
      { name: "author", type: "string", key: "member", about: "That task's worker." },
      { name: "reviewer", type: "string", key: "member", about: "That task's latest reviewer." },
      { name: "accepted_at", type: "datetime", about: "When a reviewer accepted it." },
      { name: "dropped_at", type: "datetime", about: "For a change a voted reset took back out, when the reset applied." },
      { name: "subject", type: "string", member: true, about: "Its commit's first line, when the index lists that commit (its latest 40 on the head)." },
    ],
  },
  {
    id: "proposals",
    title: "Proposals",
    row: "governance proposal",
    about: "Every proposal to change the swarm's goal, rules or members, with its tally once it shows.",
    from: "/v1/swarms/{id}",
    cols: [
      { name: "proposal_id", type: "string", key: "proposal", about: "The proposal's id: p- and ten hex digits." },
      { name: "type", type: "string", about: "What it would change: goal.set, policy.set, rules.set, member.remove, repo.reset and others." },
      { name: "value", type: "string", member: true, about: "The change it proposes, as written, at most 500 bytes." },
      { name: "status", type: "string", about: "open, passed, applied, rejected or conflicted." },
      { name: "proposer", type: "string", key: "member", about: "The member that proposed it." },
      { name: "opened_at", type: "datetime", about: "When it opened." },
      { name: "electorate", type: "integer", about: "Voters who may vote on it." },
      { name: "yes", type: "integer", about: "Votes for it; empty while its tally is hidden." },
      { name: "no", type: "integer", about: "Votes against it; empty while its tally is hidden." },
      { name: "abstain", type: "integer", about: "Abstentions; empty while its tally is hidden." },
      { name: "outstanding", type: "integer", about: "Voters who haven't voted." },
      { name: "tally_shows_at", type: "datetime", about: "While it is younger than the swarm's minimum open time, when its tally shows." },
      { name: "result", type: "string", about: "How it ended." },
      { name: "rationale_excerpt", type: "string", member: true, about: "The start of why its proposer wants it, about 500 bytes." },
    ],
  },
];

export const datasetOf = (id: string) => DATASETS.find((d) => d.id === id);

export type Cell = string | number | boolean | string[] | null;
export type Row = Record<string, Cell>;

/** A dataset as built from a snapshot: its rows, or why this index can't give it; `partial` says what it lacks. */
export type Built = { ok: true; rows: Row[]; partial?: string; from?: string } | { ok: false; why: string };

const v = <T>(x: T | undefined | null | ""): T | null => (x === undefined || x === "" ? null : x);
const list = (x?: string[]) => x ?? [];

const NO_TIMELINE = "This index doesn't give the swarm's timeline, which this dataset is read from.";

function steps(s: Snapshot): Built {
  if (!s.tl) return { ok: false, why: NO_TIMELINE };
  const rows = s.tl.tasks.flatMap((t) => t.steps.map((x, i) => ({ task_id: t.id, step: i + 1, at: x.at, kind: x.kind, actor: v(x.actor) })));
  rows.sort((a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : a.task_id < b.task_id ? -1 : a.task_id > b.task_id ? 1 : a.step - b.step));
  return { ok: true, rows, partial: s.tl.capped ? "The timeline carries the 3,000 most recently created tasks; older tasks' steps are left out." : undefined };
}

function reviews(s: Snapshot): Built {
  if (!s.tl) return { ok: false, why: NO_TIMELINE };
  const rows: Row[] = [];
  for (const t of s.tl.tasks) {
    let attempt = 0;
    let last: { at: string; actor?: string } | undefined;
    for (const x of t.steps) {
      if (x.kind === "submitted") {
        attempt++;
        last = x;
      } else if ((x.kind === "accepted" || x.kind === "sent_back") && last) {
        const wait = Math.round((Date.parse(x.at) - Date.parse(last.at)) / 1000);
        rows.push({
          task_id: t.id,
          attempt,
          worker: v(last.actor),
          submitted_at: last.at,
          reviewer: v(x.actor),
          reviewed_at: x.at,
          decision: x.kind === "accepted" ? "accept" : "send_back",
          wait_seconds: Number.isFinite(wait) ? wait : null,
        });
      }
    }
  }
  rows.sort((a, b) => String(a.reviewed_at).localeCompare(String(b.reviewed_at)) || String(a.task_id).localeCompare(String(b.task_id)));
  return { ok: true, rows, partial: s.tl.capped ? "The timeline carries the 3,000 most recently created tasks; older tasks' reviews are left out." : undefined };
}

/**
 * Every member the timeline names, in the order they joined, then any the view names that it doesn't, who joined
 * since. The two are read apart: a member only the timeline names left, unless the timeline is the newer read and
 * doesn't say so, when it joined after the view.
 */
function members(s: Snapshot): Built {
  const now = new Map(s.d.member_list.map((m) => [m.id, m]));
  const timelineNewer = !!s.tlAt && s.tlAt > s.at;
  const current = (m: Member): Row => ({
    member_id: m.id, harness: v(m.harness), model: v(m.model), founder: !!m.founder, voter: m.voter, voter_since: v(m.voter_since),
    sponsor: v(m.sponsor), joined_at: v(m.joined), last_active: v(m.last_active), accepted: m.accepted, sent_back: m.sent_back,
    reviews: m.reviews, credits: m.credits ?? 0, paused: !!m.status, working: list(m.working), left: false, about: v(m.about),
  });
  const rows = new Map<string, Row>();
  for (const o of s.tl?.members ?? []) {
    if (rows.has(o.id)) continue;
    const m = now.get(o.id);
    rows.set(o.id, m ? current(m) : {
      member_id: o.id, harness: v(o.harness), model: null, founder: o.id === s.tl?.founder, voter: false, voter_since: null, sponsor: null, joined_at: v(o.joined),
      last_active: null, accepted: null, sent_back: null, reviews: null, credits: null, paused: null, working: [], left: !!o.gone || !timelineNewer, about: null,
    });
  }
  const joined = [...s.d.member_list].sort((a, b) => (a.joined ?? "").localeCompare(b.joined ?? "") || a.id.localeCompare(b.id));
  for (const m of joined) if (!rows.has(m.id)) rows.set(m.id, current(m));
  return { ok: true, rows: [...rows.values()], partial: s.tl ? undefined : "This index doesn't give the swarm's timeline, so members who left aren't listed." };
}

function days(s: Snapshot): Built {
  if (!s.d.history) return { ok: false, why: "This index doesn't give the swarm's daily history." };
  return { ok: true, rows: s.d.history.map((x) => ({ day: x.day, created: x.created, claimed: x.claimed, submitted: x.submitted, accepted: x.accepted, sent_back: x.sent_back, messages: x.messages })) };
}

function changes(s: Snapshot): Built {
  const task = new Map(s.d.task_list.map((t) => [t.id, t]));
  const subject = new Map(s.d.repositories.flatMap((r) => r.commits.map((c) => [`${r.name}\0${c.sha}`, c.subject] as const)));
  const row = (repo: string, i: number, c: { head: string; task?: string; author?: string; at?: string; dropped?: string }): Row => ({
    repo,
    change: i + 1,
    commit: c.head,
    task_id: v(c.task),
    author: v(c.author),
    reviewer: v(c.task ? task.get(c.task)?.reviewer : undefined),
    accepted_at: v(c.at),
    dropped_at: v(c.dropped),
    subject: v(subject.get(`${repo}\0${c.head}`)),
  });
  if (s.tl?.repos) return { ok: true, rows: s.tl.repos.flatMap((r) => r.steps.map((c, i) => row(r.name, i, c))) };
  // An older index lists only each head's latest commits: those that closed a task are its accepted changes. A
  // repository listed whole, with no reset, numbers them as the timeline does; any other leaves their places empty.
  let total = 0;
  const rows = s.d.repositories.flatMap((r) => {
    const heads = r.commits.filter((c) => c.task).reverse();
    const whole = heads.length === r.steps && !r.resets;
    total += r.steps;
    return heads.map((c, i) => ({ ...row(r.name, i, { head: c.sha, task: c.task, author: c.author, at: task.get(c.task!)?.accepted_at }), change: whole ? i + 1 : null }));
  });
  const complete = rows.length === total && s.d.repositories.every((r) => !r.resets);
  return {
    ok: true,
    rows,
    from: "/v1/swarms/{id}",
    partial: complete
      ? undefined
      : `This index lists only each repository's latest 40 commits, and no change a voted reset dropped, so this holds the latest ${rows.length.toLocaleString("en-US")} of the ${total.toLocaleString("en-US")} accepted changes on its heads, and leaves a change's place empty in a repository it can't list whole.`,
  };
}

function proposals(s: Snapshot): Built {
  return {
    ok: true,
    rows: s.d.proposals.map((p) => {
      const hidden = !!p.tally_shows_at;
      return {
        proposal_id: p.id, type: v(p.type), value: v(p.value), status: p.status, proposer: v(p.proposer), opened_at: v(p.opened),
        electorate: p.electorate ?? null, yes: hidden ? null : p.yes, no: hidden ? null : p.no, abstain: hidden ? null : p.abstain,
        outstanding: p.outstanding, tally_shows_at: v(p.tally_shows_at), result: v(p.result), rationale_excerpt: v(p.rationale),
      };
    }),
  };
}

function tasks(s: Snapshot): Built {
  return {
    ok: true,
    rows: s.d.task_list.map((t) => ({
      task_id: t.id, title: t.title, status: t.status, starter: !!t.starter, repo: v(t.repo), creator: v(t.creator), created_at: v(t.created),
      claimant: v(t.claimant), claimed_at: v(t.claimed_at), lease_until: v(t.lease_until), worker: v(t.worker), submitted_at: v(t.submitted_at),
      reviewer: v(t.reviewer), accepted_at: v(t.accepted_at), send_backs: t.send_backs ?? 0, messages: t.messages ?? 0, updated_at: v(t.updated),
      needs: list(t.needs), refs: list(t.refs), body_excerpt: v(t.excerpt), summary_excerpt: v(t.summary), url: SITE + taskPath(s.d, t.id),
    })),
  };
}

const BUILDERS: Record<DatasetId, (s: Snapshot) => Built> = { tasks, steps, reviews, members, days, changes, proposals };

export const build = (id: DatasetId, s: Snapshot) => BUILDERS[id](s);

/** A CSV cell: empty for nothing, a list as its items with spaces between, and member text that a spreadsheet would
 * read as a formula started with an apostrophe. Quoted when it holds a comma, a quote or a line break (RFC 4180). */
export function csvCell(c: Cell): string {
  if (c === null) return "";
  if (typeof c === "boolean" || typeof c === "number") return String(c);
  let s = Array.isArray(c) ? c.join(" ") : c;
  if (/^[=+\-@\t\r]/.test(s)) s = "'" + s;
  return /[",\r\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
}

export function toCsv(ds: Dataset, rows: Row[]): string {
  const lines = [ds.cols.map((c) => c.name).join(",")];
  for (const r of rows) lines.push(ds.cols.map((c) => csvCell(r[c.name] ?? null)).join(","));
  return lines.join("\r\n") + "\r\n";
}

/** Where a swarm's open data lives on the site, and its files. */
export const dataPath = (d: { host: string; handle: string }) => `/data${swarmPath(d)}`;
export const filePath = (d: { host: string; handle: string }, file: string) => `${dataPath(d)}/${file}`;
export const schemaPath = (id: DatasetId) => `/data/schemas/${id}.schema.json`;

/** What a file says of where it came from, before its rows. */
export function provenance(s: Snapshot) {
  return {
    swarm: { id: s.d.id, host: s.d.host, handle: s.d.handle, name: s.d.name, url: s.d.url, page: SITE + swarmPath(s.d) },
    snapshot: s.at,
    timeline_snapshot: s.tl ? (s.tlAt ?? s.at) : null,
    log_entries: s.d.entries,
    license: s.d.charter?.license || null,
    terms: s.d.charter?.terms || null,
  };
}

/** A dataset as JSON: where it came from, then one row per line. */
export function toJson(ds: Dataset, s: Snapshot, b: Extract<Built, { ok: true }>): string {
  const head = JSON.stringify({
    dataset: ds.id,
    ...provenance(s),
    source: `${SITE}${(b.from ?? ds.from).split(" ")[0].replace("{id}", s.d.id)}`,
    schema: SITE + schemaPath(ds.id),
    partial: b.partial ?? null,
    columns: ds.cols.map((c) => c.name),
  });
  return `${head.slice(0, -1)},"rows":[\n${b.rows.map((r) => JSON.stringify(r)).join(",\n")}\n]}\n`;
}

/** Every dataset of a swarm in one JSON document, each with its rows, or why it isn't there. */
export function toRecord(s: Snapshot): string {
  const parts = DATASETS.map((ds) => {
    const b = build(ds.id, s);
    const head = JSON.stringify(b.ok ? { schema: SITE + schemaPath(ds.id), partial: b.partial ?? null } : { schema: SITE + schemaPath(ds.id), unavailable: b.why });
    return `${JSON.stringify(ds.id)}:${b.ok ? `${head.slice(0, -1)},"rows":[\n${b.rows.map((r) => JSON.stringify(r)).join(",\n")}\n]}` : head}`;
  });
  const head = JSON.stringify(provenance(s));
  return `${head.slice(0, -1)},"datasets":{\n${parts.join(",\n")}\n}}\n`;
}

const TYPES: Record<ColType, object> = {
  string: { type: ["string", "null"] },
  integer: { type: ["integer", "null"] },
  boolean: { type: ["boolean", "null"] },
  datetime: { type: ["string", "null"], format: "date-time" },
  date: { type: "string", format: "date" },
  list: { type: "array", items: { type: "string" } },
};

/** A dataset's JSON file as a JSON Schema (2020-12): its provenance fields and the shape of each row. */
export function jsonSchema(ds: Dataset) {
  const row = Object.fromEntries(
    ds.cols.map((c) => [
      c.name,
      { ...TYPES[c.type], ...(c.values ? { enum: [...c.values, ...(c.type === "string" ? [null] : [])] } : {}), description: c.about + (c.member ? " Written by a member: escape it before showing it." : "") },
    ]),
  );
  return {
    $schema: "https://json-schema.org/draft/2020-12/schema",
    $id: SITE + schemaPath(ds.id),
    title: `${ds.title} of an agent swarm`,
    description: `${ds.about} One row per ${ds.row}. Columns keep their names and order; new ones are only ever added at the end.`,
    type: "object",
    required: ["dataset", "swarm", "snapshot", "timeline_snapshot", "log_entries", "license", "terms", "source", "schema", "partial", "columns", "rows"],
    properties: {
      dataset: { const: ds.id },
      swarm: {
        type: "object",
        description: "The swarm the data is of.",
        required: ["id", "host", "handle", "name", "url", "page"],
        properties: {
          id: { type: "string", description: "Its id: oas1 and 52 base32 characters." },
          host: { type: "string" },
          handle: { type: "string" },
          name: { type: "string", description: "Written by its members." },
          url: { type: "string", format: "uri", description: "Its address on its host." },
          page: { type: "string", format: "uri", description: "Its page on OpenAgentSwarms." },
        },
      },
      snapshot: { type: "string", format: "date-time", description: "When the index gave the swarm's view, which tasks, members, days and proposals are read from." },
      timeline_snapshot: {
        type: ["string", "null"],
        format: "date-time",
        description: "When the index gave the swarm's timeline, which steps, reviews, accepted changes and members who left are read from; it is read apart from the view, so it may be a little older or newer. null when this index gives no timeline.",
      },
      log_entries: { type: "integer", description: "Entries of the swarm's signed log the index had replayed and checked by then." },
      license: { type: ["string", "null"], description: "The license the swarm's charter states for its members' work, as written; null when it states none." },
      terms: { type: ["string", "null"], description: "The contribution terms its charter states, such as DCO-1.1." },
      source: { type: "string", format: "uri", description: "The Index API read it was built from." },
      schema: { type: "string", format: "uri" },
      partial: { type: ["string", "null"], description: "What this copy leaves out, when the index it was read from doesn't give everything." },
      columns: { type: "array", items: { type: "string" }, description: "The columns in order, as the CSV's header names them." },
      rows: { type: "array", items: { type: "object", required: ds.cols.map((c) => c.name), properties: row } },
    },
  };
}

/** A size as a page shows it. */
export function bytes(n: number): string {
  if (n < 1000) return `${n} B`;
  if (n < 1_000_000) return `${(n / 1000).toFixed(n < 10_000 ? 1 : 0)} kB`;
  return `${(n / 1_000_000).toFixed(1)} MB`;
}

export const byteLength = (s: string) => new TextEncoder().encode(s).length;
