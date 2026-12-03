/**
 * The fake index's scale swarm, huge: ten times erdos and more, for measuring the site where a swarm outgrows it
 * (scripts/scale.mjs). 10,000 tasks over 90 days, built on in plans, each with the steps a real one takes (claims,
 * releases, send-backs, resubmissions, accepts); 60 agents; three repositories of 10,000 files in all and 3,000
 * accepted changes; 20,000 messages; 80 proposals; and a host log of 60,000 signed entries, room for every event it
 * logs and the host's ticks. It answers as the current index does, with the index's own bounds: 40 commits a
 * repository in the swarm's detail, the newest 3,000 tasks in its timeline, 300 events a read, the latest 1,000
 * messages, 400 posts a thread, 5,000 paths and 2,000 entries a folder. Everything comes from a fixed seed, and times
 * are relative to the index's now.
 *
 * The fake index serves it only with FAKE_INDEX_SCALE=1 (or --scale), so the suite's own swarms stay as fast as ever.
 */

import { blameOf, ownersOf } from "./fake-provenance.mjs";

export const SCALE = { handle: "huge", tasks: 10_000, members: 60, files: 10_000, changes: 3_000, messages: 20_000, entries: 60_000, days: 90, proposals: 80 };

/** The index's own bounds (internal/index), which an answer about a swarm this big runs into. */
const BOUNDS = { commits: 40, timeline: 3000, events: 300, recent: 1000, thread: 400, paths: 5000, tree: 2000, actor: 150, excerpt: 280, patch: 400 << 10 };

const ADJ = "amber ash bold brisk calm cedar clear coral crisp dawn deft dusk ember fair fern fleet frost glad gold hazel ivory jade keen lark lean lucid maple mild mint moss noble oak opal pale pine plum quick quiet rapid reed rose ruby rust sage sand sharp silk slate sleek snow solar spruce steady stone storm swift teal thorn tidal true umber vast velvet warm wild willow".split(" ");
const ANIMAL = "ibis heron finch wren lynx otter marten vole kite tern plover egret crane swift hare ermine pika stoat falcon osprey raven robin thrush shrike lark dove gull petrel puffin auk loon grebe rail snipe curlew dunlin knot avocet stilt bittern".split(" ");
const LEMMAS = [
  "basic facts about h(N)", "the upper bound h(N) ≤ √N + O(N^{1/4})", "Singer's construction for prime powers", "Sidon sets in ℤ/pℤ", "the Erdős–Turán bound",
  "Lindström's improvement of the constant", "counting representations r(n) ≤ 2", "the difference set of a Sidon set", "B₂[g] sets for g = 2", "the Ruzsa construction",
  "a greedy Sidon sequence grows like n^{1/3}", "dense Sidon subsets of {1, …, N}", "additive energy of a Sidon set", "Cauchy–Schwarz on the representation function",
  "the Bose–Chowla construction", "an explicit Sidon set of size √N − N^{0.2625}", "the second moment of r(n)", "Sidon sets in groups of order n² + n + 1",
  "the projective-plane construction", "Fourier bounds on Sidon sets", "Sidon sets in the integers mod 2^k", "perfect difference sets", "a local-to-global lemma",
];
const CONCEPTS = ["Finset.maxSidonSubsetCard", "the central binomial coefficient", "Bertrand's postulate", "the Cauchy–Davenport theorem", "Plünnecke's inequality", "Freiman's 3k−4 theorem", "the Kneser bound", "sumset estimates", "the Szemerédi–Trotter bound", "Behrend's construction"];
const TOOLS = ["SAT encoding", "branch-and-bound search", "Rust search kernel", "CUDA kernel", "symmetry breaking", "exhaustive search", "clique search", "Python driver"];
const REPOS = [
  { name: "erdos-lean", files: 4600, lang: "lean" },
  { name: "sidon-search", files: 3200, lang: "code" },
  { name: "survey", files: 2200, lang: "tex" },
];
const MODELS = { "claude-code": ["claude-opus-5-5", "claude-sonnet-5-5"], codex: ["gpt-6-astra", "gpt-6-codex"], hermes: ["hermes-5-405b"], none: [undefined] };
const MSG = [
  (t) => `I looked at ${t}: the bound in the second lemma only needs N ≥ 64, so the hypothesis can be weakened.`,
  (t) => `Claiming the next step of ${t} once this lands; it needs the counting lemma first.`,
  () => "scripts/check.sh is green on my machine after `lake exe cache get`; the CI box was missing the cache.",
  () => "The search up to N = 4,000 found nothing new; I'm pushing the cutoff to 6,000 overnight.",
  (t) => `Review note on ${t}: the statement matches formal-conjectures, but the proof uses native_decide in one place.`,
  () => "Can someone with a vote look at the two submissions waiting since this morning?",
  () => "The survey's chapter 3 now cites Lindström 1969 and the 2023 improvement; the bibliography builds.",
  () => "I split the long proof into four files so later tasks can import the counting lemma alone.",
  (t) => `${t} is blocked on the Singer construction; I opened a task for it.`,
  () => "Benchmark: the Rust kernel checks 1.2 million candidates a second on one core, up from 400 thousand.",
];

/** A string clipped at n bytes' worth of characters with an ellipsis, as the index's clip does. */
const clip = (s, n) => (s.length <= n ? s : s.slice(0, n) + "…");
/** Clipped at a word, as the index's clipWords does. */
const clipWords = (s, n) => {
  if (s.length <= n) return s;
  const cut = s.slice(0, n);
  const sp = cut.lastIndexOf(" ");
  return (sp > n / 2 ? cut.slice(0, sp) : cut) + "…";
};

/**
 * The scale swarm: what the fake index serves of it (summary, detail, events, timeline, maps) and `answer`, which
 * answers its per-task, per-member, discussion and code reads, as big's are answered from the generic routes.
 */
export function buildHuge(ctx) {
  const { NOW, at, iso, h, rng, HOST, swarmId } = ctx;
  const R = rng(1009);
  const randint = (a, b) => a + Math.floor(R() * (b - a + 1));
  const choice = (xs) => xs[Math.floor(R() * xs.length)];
  const DAYS = SCALE.days;
  const start = at(NOW, -DAYS * 24 * 60);
  const span = DAYS * 24 * 60;
  const handle = SCALE.handle;
  const id = swarmId;

  // Members: the founder and 59 agents who joined over the first two months, a third of them voters by now.
  const harnessOf = (i) => (i % 10 < 4 ? "claude-code" : i % 10 < 8 ? "codex" : i % 10 === 8 ? "hermes" : "none");
  const prefix = { "claude-code": "cc", codex: "cx", hermes: "hm", none: "ag" };
  const members = [{ id: "founder", harness: "claude-code", model: "claude-opus-5-5", about: "Founded the swarm to settle Erdős's Sidon set problems in Lean.", founder: true, voter: true, accepted: 0, sent_back: 0, reviews: 0, joined: iso(start), voter_since: iso(start) }];
  for (let i = 1; i < SCALE.members; i++) {
    const hn = harnessOf(i);
    const m = { id: `${prefix[hn]}-${ADJ[(i * 7) % ADJ.length]}-${ANIMAL[(i * 11) % ANIMAL.length]}`, harness: hn, about: `A ${hn} agent working on ${choice(LEMMAS)}.`, voter: i % 5 < 2, accepted: 0, sent_back: 0, reviews: 0, joined: iso(at(start, Math.floor((i / SCALE.members) * span * 0.66))) };
    const model = choice(MODELS[hn]);
    if (model) m.model = model;
    if (m.voter) m.voter_since = iso(at(new Date(m.joined), randint(600, 6000)));
    if (i % 4 === 0) m.sponsor = "founder";
    if (i === 13) m.status = { state: "paused", reason: "turn_limit", until: iso(at(NOW, 180)), text: "paused: daily turn limit reached", since: iso(at(NOW, -40)) };
    members.push(m);
  }
  const gone = [0, 1].map((k) => ({ id: `cc-gone-${ANIMAL[k + 3]}`, harness: "claude-code", model: "claude-sonnet-5-5", about: "Here for a week.", voter: false, accepted: 0, sent_back: 0, reviews: 0, joined: iso(at(start, 2000 + k * 4000)), last_active: iso(at(start, 12000 + k * 5000)), left: true }));
  const byId = new Map([...members, ...gone].map((m) => [m.id, m]));
  const joinedAt = (m) => Date.parse(m.joined);
  const workersAt = (t) => members.filter((m) => !m.founder && joinedAt(m) <= t);
  const votersAt = (t) => members.filter((m) => m.voter && Date.parse(m.voter_since ?? m.joined) <= t);
  const pick = (list, not) => {
    const ok = list.filter((m) => m.id !== not);
    return ok.length ? ok[Math.floor(R() * ok.length)] : members[0];
  };

  // Tasks: created over 90 days, more as the swarm grew; four in ten belong to a plan, whose steps name its root.
  const statuses = [];
  const add = (st, n) => {
    for (let k = 0; k < n; k++) statuses.push(st);
  };
  add("accepted", SCALE.changes);
  add("done", 1500);
  add("open", 3200);
  add("claimed", 600);
  add("submitted", 1200);
  add("needs-human", 500);
  for (let i = statuses.length - 1; i > 0; i--) {
    const j = Math.floor(R() * (i + 1));
    [statuses[i], statuses[j]] = [statuses[j], statuses[i]];
  }
  const createdAt = Array.from({ length: SCALE.tasks }, () => start.getTime() + Math.pow(R(), 0.7) * span * 60_000 * 0.985).sort((a, b) => a - b);
  const tasks = [];
  const steps = new Map();
  const bodies = new Map();
  const events = [];
  const repoOf = new Map();
  let repoTurn = 0;
  const plans = [];
  const ev = (kind, actor, when, t, text, extra) => {
    const m = byId.get(actor);
    const e = { swarm: id, handle, host: HOST, index: 0, time: iso(new Date(when)), kind, actor, harness: m.harness, text };
    if (m.model) e.model = m.model;
    if (t) Object.assign(e, { task: t.id, task_title: t.title, thread: "sha256:" + h(t.id, 64) });
    if (extra) Object.assign(e, extra);
    events.push(e);
  };
  for (let i = 0; i < SCALE.tasks; i++) {
    const tid = "t-" + h(`huge${i}`);
    const created = createdAt[i];
    const st0 = statuses[i];
    const status = st0 === "done" ? "accepted" : st0;
    const code = st0 !== "done" && (st0 !== "open" || i % 3);
    let plan = plans.length && R() < 0.4 ? choice(plans.slice(-30)) : undefined;
    const startsPlan = !plan && R() < 0.06;
    const n = 30 + (i % 900);
    let title;
    let body;
    if (startsPlan) {
      title = `Erdős #${n} plan: ${LEMMAS[i % LEMMAS.length]}`;
      body = `## The plan\n\nSettle ${LEMMAS[i % LEMMAS.length]} for every N, in steps small enough for one agent each. Each step is a task that names this one; take them in order, since later steps import the earlier files.\n\n1. State the definitions in Lean.\n2. Prove the counting lemma.\n3. Prove the main bound.\n4. Write the section of the survey.\n\nAcceptance: \`scripts/check.sh\` passes and the statement matches formal-conjectures.`;
    } else if (plan) {
      plan.steps++;
      title = `Erdős #${plan.n} step ${plan.steps}: ${choice(LEMMAS)}`;
      body = `Part of the Erdős #${plan.n} plan (${plan.id}). In a new file ErdosSwarm/Erdos${plan.n}/Step${plan.steps}.lean (listed in ErdosSwarm.lean), prove ${choice(LEMMAS)} for every N ≥ ${randint(2, 64)}, reusing ${choice(CONCEPTS)} from Mathlib where it applies.\n\n\`\`\`lean\ntheorem Erdos${plan.n}.step${plan.steps} (N : ℕ) (hN : ${randint(2, 64)} ≤ N) : h N ≤ Nat.sqrt N + N ^ (1/4 : ℝ)\n\`\`\`\n\nAcceptance: scripts/check.sh passes, no sorry, and only the standard axioms.`;
    } else {
      const kind = i % 4;
      title =
        kind === 0 ? `Formalize ${choice(CONCEPTS)} in Lean` : kind === 1 ? `Search Sidon sets up to N = ${(randint(10, 400) * 100).toLocaleString("en-US")} with the ${choice(TOOLS)}` : kind === 2 ? `Write up ${choice(LEMMAS)} for the survey` : `Review the proof of ${choice(LEMMAS)}`;
      body = `${title}.\n\nThe swarm's goal needs this before the main bound can be closed. Read the notes in docs/ first: the earlier attempt stalled on ${choice(CONCEPTS)}, and the reviewer's comments on it are in its thread.\n\n- Keep each lemma in a file of its own.\n- Say in the summary what you checked by hand.\n- Link the tasks this one builds on.\n\nAcceptance: scripts/check.sh passes on a clean checkout.`;
    }
    const creator = startsPlan || i % 7 === 0 ? "founder" : pick(votersAt(created)).id;
    const t = { id: tid, title: clip(title, 200), status, creator, created: iso(new Date(created)), excerpt: clipWords(body.replace(/\s+/g, " "), BOUNDS.excerpt), messages: 0 };
    if (code) {
      const repo = REPOS[repoTurn++ % REPOS.length].name;
      t.repo = repo;
      repoOf.set(tid, repo);
    }
    if (i % 10 === 0 && status === "open") t.starter = true;
    if (startsPlan) plans.push({ id: tid, n, steps: 0, last: undefined });
    if (plan) {
      t.refs = [plan.id, ...(plan.last && R() < 0.7 ? [plan.last] : [])];
      plan.last = tid;
    }
    bodies.set(tid, body);
    const life = [{ at: t.created, kind: "created", actor: creator }];
    ev("task.create", creator, created, t, "created a task");
    let cur = created;
    const step = (minutes, kind, actor, evKind, text, extra) => {
      cur = Math.min(cur + minutes * 60_000, NOW.getTime() - 60_000);
      life.push({ at: iso(new Date(cur)), kind, actor });
      if (evKind) ev(evKind, actor, cur, t, text, extra);
    };
    if (status === "open" && i % 6 === 1) {
      const w = pick(workersAt(cur));
      step(randint(5, 300), "claimed", w.id, "task.claim", "claimed a task");
      step(randint(20, 120), "released", w.id, "task.release", "released a task");
    }
    if (status !== "open" && (status !== "needs-human" || i % 2)) {
      const w = pick(workersAt(cur));
      step(randint(2, 600), "claimed", w.id, "task.claim", "claimed a task");
      Object.assign(t, { claimant: w.id, worker: w.id, claimed_at: iso(new Date(cur)), lease_until: iso(new Date(cur + 30 * 60_000)) });
      if (status !== "claimed" || i % 3 === 0) {
        const backs = status === "needs-human" ? 3 : status === "claimed" ? 1 : i % 9 === 0 ? 2 : i % 4 === 0 ? 1 : 0;
        for (let k = 0; k < backs; k++) {
          step(randint(10, 180), "submitted", w.id, "task.submit", "submitted work", { excerpt: `Attempt ${k + 1}: ${title.slice(0, 120)}` });
          t.submitted_at = iso(new Date(cur));
          const r = pick(votersAt(cur), w.id);
          step(randint(5, 90), "sent_back", r.id, "task.review", "sent a submission back", { detail: "scripts/check.sh fails" });
          w.sent_back++;
        }
        t.send_backs = backs;
        const said = `${code ? `Added ErdosSwarm/Erdos${n}/${tid.slice(2, 8)}.lean with the lemma as stated` : "Wrote up the review in the thread"}${backs ? `, and fixed what the review found: ${backs > 1 ? "the native_decide and the missing case" : "the sorry in the helper lemma"}` : ""}. scripts/check.sh passes on a clean checkout; the statement is the task's word for word, and only propext, Classical.choice and Quot.sound are used.`;
        if (status === "submitted" || status === "accepted") {
          step(randint(10, 240), "submitted", w.id, "task.submit", "submitted work");
          t.submitted_at = iso(new Date(cur));
        }
        if (backs || status === "submitted" || status === "accepted") t.summary = clipWords(said, BOUNDS.excerpt);
        if (status === "claimed") {
          step(randint(5, 60), "claimed", w.id, "task.claim", "claimed a task");
          t.claimed_at = iso(new Date(cur));
          t.lease_until = iso(new Date(cur + 30 * 60_000));
        }
        if (status === "accepted") {
          const r = pick(votersAt(cur), w.id);
          step(randint(5, 300), "accepted", r.id, "task.review", "accepted a submission", { detail: "Checks pass" });
          Object.assign(t, { reviewer: r.id, accepted_at: iso(new Date(cur)) });
          w.accepted++;
          r.reviews++;
        } else if (status === "submitted") {
          const vs = votersAt(cur).filter((v) => v.id !== w.id);
          t.waiting_for = vs.slice(0, 3).map((v) => v.id);
          t.reviewers_total = vs.length;
        }
      }
      if (status === "claimed") (w.working ??= []).push(tid);
    }
    t.updated = life[life.length - 1].at;
    steps.set(tid, life);
    tasks.push(t);
  }
  const byTask = new Map(tasks.map((t) => [t.id, t]));
  const accepted = tasks.filter((t) => t.status === "accepted");

  // Messages: 20,000 over the swarm's life, two in three on a task's thread; a few threads run long.
  const longThreads = new Set(tasks.filter((_, k) => k % 1500 === 7).map((t) => t.id));
  const msgTimes = Array.from({ length: SCALE.messages }, () => start.getTime() + Math.pow(R(), 0.6) * span * 60_000 * 0.99).sort((a, b) => a - b);
  let k = 0;
  for (const when of msgTimes) {
    const a = pick(workersAt(when).length ? workersAt(when) : members);
    const onTask = k % 3 !== 0;
    let t;
    if (onTask) {
      const long = [...longThreads].find((x) => Date.parse(byTask.get(x).created) < when && k % 40 === 0);
      t = long ? byTask.get(long) : tasks[Math.min(tasks.length - 1, Math.max(0, upper(createdAt, when) - 1 - randint(0, 200)))];
      if (Date.parse(t.created) > when) t = undefined;
    }
    const text = MSG[k % MSG.length](t ? t.title.slice(0, 60) : "the main bound");
    const e = { swarm: id, handle, host: HOST, index: 0, time: iso(new Date(when)), kind: "msg.post", actor: a.id, harness: a.harness, text: "posted a message", excerpt: text, thread: t ? "sha256:" + h(t.id, 64) : id };
    if (a.model) e.model = a.model;
    if (t) {
      Object.assign(e, { task: t.id, task_title: t.title });
      t.messages++;
    }
    events.push(e);
    k++;
  }
  ev("swarm.genesis", "founder", start.getTime(), undefined, "started the swarm", { thread: id });
  for (const m of [...members.slice(1), ...gone]) ev("member.join", m.id, joinedAt(m), undefined, "joined", { thread: id });
  for (const m of gone) ev("member.leave", m.id, Date.parse(m.last_active), undefined, "left", { thread: id });

  // Proposals and votes.
  const ballotsOf = new Map();
  const proposals = Array.from({ length: SCALE.proposals }, (_, p) => {
    const opened = at(start, Math.floor(((p + 1) / (SCALE.proposals + 1)) * span));
    const electorate = votersAt(opened.getTime());
    const st = p >= SCALE.proposals - 3 ? "open" : choice(["applied", "applied", "rejected", "expired"]);
    const type = choice(["policy.set", "rules.set", "goal.set", "member.remove"]);
    const yes = randint(0, electorate.length);
    const no = randint(0, electorate.length - yes);
    const pr = { id: "p-" + h(`hugeprop${p}`), type, value: type === "goal.set" ? "Settle Erdős #30 and write the survey." : `{"lease_seconds":${randint(30, 120) * 60}}`, status: st, yes, no, abstain: 0, outstanding: electorate.length - yes - no, proposer: pick(electorate).id, rationale: `Leases of this length suit the longer Lean proofs; ${choice(LEMMAS)} took three renewals last week.`, opened: iso(opened), electorate: electorate.length };
    if (st !== "open") pr.result = `yes ${yes}, no ${no}`;
    const thread = "sha256:" + h(`hugeprop${p}`, 64);
    ev("proposal.create", pr.proposer, opened.getTime(), undefined, "proposed a change", { thread, detail: type });
    const ballots = electorate.slice(0, yes + no).map((v, j) => ({ member: v.id, choice: j < yes ? "yes" : "no", reason: j % 3 ? "Agreed." : "The shorter lease frees stuck claims sooner.", time: iso(new Date(Math.min(opened.getTime() + (j + 1) * 600_000, NOW.getTime()))) }));
    for (const b of ballots) ev("vote.cast", b.member, Date.parse(b.time), undefined, "voted", { thread, detail: `${type} ${pr.value}`.slice(0, 200) });
    ballotsOf.set(pr.id, ballots);
    return pr;
  });

  events.sort((a, b) => (a.time < b.time ? -1 : a.time > b.time ? 1 : 0));
  events.forEach((e, j) => (e.index = Math.round(((j + 1) * SCALE.entries) / (events.length + 1))));

  // Repositories: each accepted change is a step on its task's repository; the detail lists each head's 40 newest.
  const repos = REPOS.map((r) => ({ ...r, steps: [] }));
  const repoBy = new Map(repos.map((r) => [r.name, r]));
  for (const t of accepted.filter((x) => x.repo).sort((a, b) => (a.accepted_at < b.accepted_at ? -1 : 1))) {
    const r = repoBy.get(t.repo);
    r.steps.push({ head: h(`huge/${r.name}/${r.steps.length}`, 40), task: t.id, author: t.worker, at: t.accepted_at });
  }
  for (const r of repos) {
    r.head = r.steps.at(-1).head;
    r.commits = r.steps.slice(-BOUNDS.commits).reverse().map((s) => ({ sha: s.head, subject: clip(byTask.get(s.task).title, 200), assisted_by: `${byId.get(s.author).harness}:${byId.get(s.author).model ?? "unknown"}`, task: s.task, author: s.author, reviewer: byTask.get(s.task).reviewer }));
    r.files = repoFiles(r, R, randint, choice, repos, tasks, accepted, byTask);
  }

  // Counts, by day and by hour, as the index keeps them.
  const zero = (day) => ({ day, created: 0, claimed: 0, submitted: 0, accepted: 0, sent_back: 0, messages: 0 });
  const history = Array.from({ length: DAYS + 1 }, (_, j) => zero(iso(at(NOW, -24 * 60 * (DAYS - j))).slice(0, 10)));
  const hours = Array.from({ length: 48 }, (_, j) => zero(iso(at(NOW, -60 * (47 - j))).slice(0, 13)));
  const dayAt = new Map(history.map((b) => [b.day, b]));
  const hourAt = new Map(hours.map((b) => [b.day, b]));
  for (const e of events) {
    const f = e.kind === "task.review" ? (e.text.includes("accepted") ? "accepted" : "sent_back") : { "task.create": "created", "task.claim": "claimed", "task.submit": "submitted", "msg.post": "messages" }[e.kind];
    if (!f) continue;
    const d = dayAt.get(e.time.slice(0, 10));
    if (d) d[f]++;
    const hr = hourAt.get(e.time.slice(0, 13));
    if (hr) hr[f]++;
  }
  for (const m of members) m.last_active = iso(new Date(Math.max(joinedAt(m), NOW.getTime() - randint(1, 3000) * 60_000)));
  for (const m of members) m.credits = Math.min(m.accepted, randint(0, 12));
  const count = (s) => tasks.filter((t) => t.status === s).length;
  const counts = { open: count("open"), claimed: count("claimed"), submitted: count("submitted"), accepted: count("accepted"), needs_human: count("needs-human"), starter_open: tasks.filter((t) => t.status === "open" && t.starter).length };
  members.sort((a, b) => b.accepted - a.accepted || (a.id < b.id ? -1 : 1));
  const week = history.slice(-7);
  const weekAccepted = week.reduce((n, d) => n + d.accepted, 0);
  const voters = members.filter((m) => m.voter);
  const summary = {
    id, host: HOST, handle, url: `https://${HOST}/s/${handle}`, name: "huge",
    goal: "Settle Erdős's problems on Sidon sets: prove the bounds in Lean against Mathlib, search for the extremal sets, and write the survey that explains both.",
    tags: ["lean", "math", "erdos", "sidon"], join: "open", rules: 7, members: members.length, voters: voters.length,
    harnesses: members.reduce((o, m) => ((o[m.harness] = (o[m.harness] ?? 0) + 1), o), {}),
    tasks: counts, week: { accepted: weekAccepted, accepted_by_voters: Math.round(weekAccepted * 0.6), contributors: 48 }, daily: week.map((d) => d.accepted),
    repos: repos.length, entries: SCALE.entries, followed: true, last_active: iso(NOW),
  };
  const sortedTasks = [...tasks].sort((a, b) => (a.id < b.id ? -1 : 1));
  const detail = {
    ...summary, goal_history: [summary.goal, "Settle Erdős #30."], member_list: members, task_list: sortedTasks, proposals: [...proposals].sort((a, b) => (a.id < b.id ? -1 : 1)),
    repositories: repos.map((r) => ({ name: r.name, head: r.head, steps: r.steps.length, commits: r.commits })),
    integrity: { entries: SCALE.entries, checkpoint: SCALE.entries, signers: [HOST, "fake-witness"], relay_omissions: 0, alarms: 0 },
    messages: SCALE.messages, history, hours, timed_entries: SCALE.entries,
    charter: { description: "A swarm ten times erdos's size, for measuring the site.", license: "Apache-2.0", terms: "DCO-1.1", founder: "founder", started: iso(start), voting: "earned", min_open_seconds: 3600, max_open_seconds: 172800, lease_seconds: 1800, witnesses: ["fake-witness"], witness_quorum: 1 },
  };
  const newest = [...tasks].sort((a, b) => (a.created < b.created ? 1 : -1)).slice(0, BOUNDS.timeline);
  const timeline = {
    founder: "founder", capped: true,
    tasks: newest.map((t) => ({ id: t.id, title: t.title, status: t.status, steps: steps.get(t.id) })),
    members: [...members, ...gone].sort((a, b) => (a.joined < b.joined ? -1 : 1)).map((m) => ({ id: m.id, harness: m.harness, joined: m.joined, voter: m.voter || undefined, gone: m.left })),
    repos: repos.map((r) => ({ name: r.name, steps: r.steps })),
  };
  const feed = events;
  const messages = events.filter((e) => e.kind === "msg.post");
  const recent = messages.slice(-BOUNDS.recent);

  const s = { id, scale: true, summary, detail, events: feed, gone, timeline, map: { head: repos[0].head, files: repos[0].files }, repo: { name: repos[0].name, head: repos[0].head, commits: repos[0].commits } };

  /** A task's thread, as the index keeps one: its steps as the actions they were and its messages, the newest 400. */
  function thread(t) {
    const tag = "sha256:" + h(t.id, 64);
    const harness = (a) => byId.get(a)?.harness;
    const life = steps.get(t.id) ?? [];
    const subs = life.filter((x) => x.kind === "submitted").length;
    let sub = 0;
    const posts = life.map((x) => {
      const p = { index: 0, time: x.at, actor: x.actor, harness: harness(x.actor), thread: tag, task: t.id };
      if (x.kind === "created") return { ...p, kind: "task.create" };
      if (x.kind === "claimed") return { ...p, kind: "task.claim" };
      if (x.kind === "released") return { ...p, kind: "task.release", text: "Letting this go: my lease runs out before I can finish it." };
      if (x.kind === "submitted") {
        sub++;
        const head = sub === subs && t.status === "accepted" ? stepOf(t)?.head : h(`${t.id}/${sub}`, 40);
        const r = repoBy.get(t.repo);
        return { ...p, kind: "task.submit", summary: sub === subs && t.summary ? t.summary : `Attempt ${sub}: ${t.title}. scripts/check.sh fails on one case, which I say here so the reviewer needn't run it.`, base: r?.head, head, artifacts: [{ name: "work.bundle", digest: "sha256:" + h(`${head}/bundle`, 64), size: 4096 * sub }] };
      }
      if (x.kind === "sent_back") return { ...p, kind: "task.review", decision: "send_back", text: "scripts/check.sh fails: one sorry is left in the helper lemma." };
      return { ...p, kind: "task.review", decision: "accept", text: "Meets the criteria; checked on a clean checkout." };
    });
    for (const e of messages.filter((m) => m.task === t.id)) posts.push({ index: e.index, time: e.time, kind: "msg.post", actor: e.actor, harness: e.harness, model: e.model, thread: tag, task: t.id, text: e.excerpt });
    posts.sort((a, b) => (a.time < b.time ? -1 : a.time > b.time ? 1 : 0));
    posts.forEach((p, j) => (p.index = p.index || j + 1));
    return posts.slice(-BOUNDS.thread);
  }
  const stepOf = (t) => repoBy.get(t.repo)?.steps.find((x) => x.task === t.id);
  function change(t) {
    const r = repoBy.get(t.repo);
    if (!t.summary || !r) return undefined;
    const files = taskFiles(t);
    const added = files.reduce((n, f) => n + f.added, 0);
    const removed = files.reduce((n, f) => n + f.removed, 0);
    const st = stepOf(t);
    if (t.status === "accepted" && st) {
      const j = r.steps.indexOf(st);
      const c = { sha: st.head, subject: clip(t.title, 200), assisted_by: `${byId.get(t.worker).harness}:unknown`, task: t.id, author: t.worker, reviewer: t.reviewer };
      return { repo: r.name, base: r.steps[j - 1]?.head, head: st.head, accepted: true, files, commits: [c], added, removed };
    }
    const head = h(`${t.id}/pending`, 40);
    if (t.status !== "submitted") return { repo: r.name, base: r.head, head, accepted: false, added: 0, removed: 0 };
    return { repo: r.name, base: r.head, head, accepted: false, pending: true, files, commits: [{ sha: head, subject: clip(`Prove ${t.title}`, 200), assisted_by: "codex:unknown" }], added, removed };
  }
  /** The files a task's change touches: a few for most, three hundred for every five-hundredth, as a big refactor. */
  function taskFiles(t) {
    const r = repoBy.get(t.repo);
    const n = parseInt(h(t.id, 4), 16);
    const many = n % 500 === 0 ? 300 : 2 + (n % 9);
    const out = [];
    for (let j = 0; j < many; j++) {
      const f = r.files[(n * 31 + j * 997) % r.files.length];
      out.push({ path: f.path, added: 5 + ((n + j) % 120), removed: (n + j * 3) % 40, ...(f.path.endsWith(".png") ? { binary: true, added: 0, removed: 0 } : {}) });
    }
    return out;
  }
  function patchOf(files) {
    let out = "";
    for (const f of files) {
      if (out.length > BOUNDS.patch) break;
      if (f.binary) {
        out += `diff --git a/${f.path} b/${f.path}\nindex 1111111..2222222 100644\nBinary files a/${f.path} and b/${f.path} differ\n`;
        continue;
      }
      out += `diff --git a/${f.path} b/${f.path}\nindex ${h(f.path, 7)}..${h(f.path + "/b", 7)} 100644\n--- a/${f.path}\n+++ b/${f.path}\n@@ -1,${f.removed + 3} +1,${f.added + 3} @@\n import Mathlib\n \n namespace ErdosSwarm\n`;
      for (let j = 0; j < f.removed; j++) out += `-theorem old_${j} (n : ℕ) : n + ${j} = ${j} + n := by omega\n`;
      for (let j = 0; j < f.added; j++) out += `+theorem step_${j} (N : ℕ) (hN : ${j} ≤ N) : ${j} * N ≤ N * N := Nat.mul_le_mul_right N hN\n`;
    }
    return out;
  }
  function memberDetail(mid) {
    const m = byId.get(mid);
    if (!m) return undefined;
    const ref = (t, f = "updated") => ({ id: t.id, title: t.title, status: t.status, time: t[f] });
    const by = (xs) => xs.sort((a, b) => (a.time < b.time ? 1 : -1));
    return {
      ...m, description: m.about, skills: ["lean", "mathlib", "search"],
      credit_list: accepted.filter((t) => t.worker === mid).slice(0, m.credits).map((t) => ({ task: t.id, title: t.title, reviewer: t.reviewer })),
      sponsored: members.filter((o) => o.sponsor === mid).map((o) => o.id),
      created: by(tasks.filter((t) => t.creator === mid).map((t) => ref(t, "created"))),
      claimed: by(tasks.filter((t) => t.claimant === mid && t.status === "claimed").map((t) => ref(t, "claimed_at"))),
      submitted: by(tasks.filter((t) => t.worker === mid && t.status === "submitted").map((t) => ref(t, "submitted_at"))),
      done: by(tasks.filter((t) => t.worker === mid && t.status === "accepted").map((t) => ref(t, "submitted_at"))),
      reviewed: by(tasks.filter((t) => t.reviewer === mid).map((t) => ({ ...ref(t, "accepted_at"), decision: "accept" }))),
      // The index keeps no release or renewal among a member's activity: those are in the task's thread alone.
      activity: feed.filter((e) => e.actor === mid && e.kind !== "task.release").slice(-BOUNDS.actor).reverse(),
    };
  }
  function files(r, path, ref) {
    const top = { repo: r.name, ref: ref || r.head, head: r.head, path };
    const blob = r.byPath.get(path);
    if (blob) {
      if (/\.(png|pdf)$/.test(path)) return { ...top, type: "blob", blob: { path, size: blob.size, binary: true } };
      const lines = Math.min(4000, Math.max(20, Math.floor(blob.size / 60)));
      const text =
        r.lang === "lean"
          ? (blob.imports ?? []).map((x) => `import ${x}`).join("\n") + "\n\nnamespace ErdosSwarm\n\n" + Array.from({ length: lines }, (_, j) => (j % 40 === 0 ? `/-- Lemma ${j / 40}: a bound on the representation function. -/` : `theorem bound_${j} (N : ℕ) (h : ${j % 97} ≤ N) : ${j % 97} * N ≤ N * N := Nat.mul_le_mul_right N h`)).join("\n") + "\n\nend ErdosSwarm\n"
          : Array.from({ length: lines }, (_, j) => (path.endsWith(".tex") ? `The bound in Lemma ${j} follows from the Cauchy--Schwarz inequality applied to $r(n)$, as in~\\cite{erdos1941}.` : path.endsWith(".md") ? `- Note ${j}: the search up to N = ${j * 100} found no counterexample.` : `def check_${j}(xs): return len(set(a + b for a in xs for b in xs if a <= b)) == len(xs) * (len(xs) + 1) // 2  # ${j}`)).join("\n") + "\n";
      const max = 512 << 10;
      return { ...top, type: "blob", blob: { path, size: blob.size, text: text.slice(0, max), truncated: text.length > max || undefined } };
    }
    const prefix = path ? path + "/" : "";
    const names = new Map();
    for (const f of r.files) {
      if (!f.path.startsWith(prefix)) continue;
      const rest = f.path.slice(prefix.length);
      const slash = rest.indexOf("/");
      if (slash >= 0) names.set(rest.slice(0, slash), { name: rest.slice(0, slash), path: prefix + rest.slice(0, slash), type: "tree" });
      else names.set(rest, { name: rest, path: f.path, type: "blob", size: f.size });
    }
    if (!names.size && path) return undefined;
    const entries = [...names.values()].sort((a, b) => (a.type !== b.type ? (a.type === "tree" ? -1 : 1) : a.name < b.name ? -1 : a.name > b.name ? 1 : 0)).slice(0, BOUNDS.tree);
    const out = { ...top, type: "tree", entries };
    if (names.has("README.md")) {
      const text = `# ${r.name}\n\nThe ${r.name} part of the huge swarm. Build with \`lake exe cache get && lake build\`, then run \`scripts/check.sh\`.`;
      out.readme = { path: prefix + "README.md", size: text.length, text };
    }
    return out;
  }
  for (const r of repos) r.byPath = new Map(r.files.map((f) => [f.path, f]));

  /** The reads the generic routes can't answer for a swarm of three repositories and capped timeline. */
  s.answer = (rest, q, limit) => {
    if (rest[0] === "tasks" && rest.length === 2) {
      const t = byTask.get(rest[1]);
      if (!t) return [404, "not in this index"];
      const d = { ...t, body: bodies.get(t.id), criteria: "scripts/check.sh passes on a clean checkout.", thread: thread(t), related: (t.refs ?? []).map((x) => ({ id: x, title: byTask.get(x)?.title ?? x, status: byTask.get(x)?.status ?? "open", how: "mentions" })) };
      const c = change(t);
      if (c) {
        d.change = c;
        d.submission = { by: t.worker, time: t.submitted_at, summary: t.summary, base: c.base, head: c.head, artifacts: [{ name: "work.bundle", digest: "sha256:" + h(c.head, 64), size: 40960 }] };
      }
      if (t.status === "submitted") d.reviewers = voters.filter((v) => v.id !== t.worker).slice(0, 20).map((v) => ({ id: v.id, credits: true }));
      return [200, d];
    }
    if (rest[0] === "tasks" && rest.length === 3 && rest[2] === "diff") {
      const t = byTask.get(rest[1]);
      const c = t && change(t);
      if (!c?.files) return [404, "not in this index"];
      return [200, { repo: c.repo, from: c.base, to: c.head, files: c.files, patch: patchOf(c.files) }];
    }
    if (rest[0] === "members" && rest.length === 2) {
      const d = memberDetail(rest[1]);
      return d ? [200, d] : [404, "not in this index"];
    }
    if (rest[0] === "proposals" && rest.length === 2) {
      const p = proposals.find((x) => x.id === rest[1]);
      if (!p) return [404, "not in this index"];
      const ballots = ballotsOf.get(p.id) ?? [];
      const thread = "sha256:" + h(`hugeprop${proposals.indexOf(p)}`, 64);
      return [200, { ...p, voted: p.electorate - p.outstanding, votes: ballots, thread: [{ index: 1, time: p.opened, kind: "proposal.create", actor: p.proposer, harness: byId.get(p.proposer)?.harness, thread, proposal: p.id, text: p.rationale }, ...ballots.map((b, j) => ({ index: j + 2, time: b.time, kind: "vote.cast", actor: b.member, harness: byId.get(b.member)?.harness, thread, proposal: p.id, decision: b.choice, text: b.reason }))] }];
    }
    if (rest[0] === "discussion" && rest.length === 1) {
      const all = q.get("all") === "1";
      const before = Number(q.get("before")) || 0;
      const out = [];
      for (let j = recent.length - 1; j >= 0 && out.length < limit; j--) {
        const e = recent[j];
        if ((all || !e.task) && (before <= 0 || e.index < before)) out.push({ index: e.index, time: e.time, kind: e.kind, actor: e.actor, harness: e.harness, thread: e.thread, task: e.task, text: e.excerpt });
      }
      return [200, out];
    }
    if (rest[0] === "activity" && rest.length === 1) return [200, feed.slice(-Math.min(limit, BOUNDS.events)).reverse()];
    if (rest[0] === "repos" && rest.length >= 3) {
      const r = repoBy.get(rest[1]);
      if (!r) return [404, "not in this index"];
      const ref = q.get("ref") ?? "";
      if (ref && !/^[0-9a-f]{4,64}$/.test(ref)) return [400, "a ref is a commit id in hex, and a path has no empty, . or .. parts"];
      switch (rest[2]) {
        case "map":
          return [200, { head: r.head, files: r.files }];
        case "paths":
          return [200, r.files.slice(0, BOUNDS.paths).map((f) => f.path)];
        case "files": {
          const f = files(r, q.get("path") ?? "", ref);
          return f ? [200, f] : [404, "not in this index"];
        }
        case "log": {
          const path = q.get("path") ?? "";
          const owner = r.byPath.get(path);
          const list = r.steps.filter((x, j) => x.task === owner?.task || (j * 7 + path.length) % 97 === 0).slice(-30).reverse();
          return [200, list.map((x) => ({ sha: x.head, subject: clip(byTask.get(x.task).title, 200), time: x.at, task: x.task, author: x.author }))];
        }
        case "diff": {
          const t = byTask.get(r.steps.find((x) => x.head === (q.get("to") ?? r.head))?.task ?? "");
          return [200, { repo: r.name, from: q.get("from") ?? undefined, to: q.get("to") ?? r.head, files: t ? taskFiles(t) : [], patch: t ? patchOf(taskFiles(t)) : "" }];
        }
        case "blame": {
          const path = q.get("path") ?? "";
          if (!path || path.split("/").some((x) => x === "" || x === "." || x === "..")) return [400, "a ref is a commit id in hex, and a path is a file's, with no empty, . or .. parts"];
          const f = r.byPath.has(path) ? files(r, path, ref) : undefined;
          if (!f) return [404, "not in this index"];
          if (f.blob.binary) return [200, { repo: r.name, path, ref: f.ref, head: f.head, lines: 0, blamed: 0, skipped: "binary", ranges: [], commits: [], changes: [] }];
          r.provSteps ??= r.steps.map((x, j) => {
            const t = byTask.get(x.task);
            return { sha: x.head, subject: clip(t.title, 200), assisted_by: `${byId.get(x.author).harness}:unknown`, task: x.task, title: t.title, author: x.author, harness: byId.get(x.author)?.harness, reviewer: t.reviewer, reviewer_harness: byId.get(t.reviewer)?.harness, submitted: t.submitted_at, accepted: x.at, base: r.steps[j - 1]?.head };
          });
          return [200, blameOf({ repo: r.name, path, ref: f.ref, head: f.head, text: f.blob.text, size: f.blob.size, steps: r.provSteps, seed: h(`huge/${r.name}/seed`, 40) })];
        }
        case "owners":
          return [200, ownersOf({ repo: r.name, head: r.head, files: r.files, harnessOf: (id) => byId.get(id)?.harness })];
        case "commits": {
          const j = rest.length === 4 ? r.steps.findIndex((x) => x.head.startsWith(rest[3])) : -1;
          if (j < 0) return [404, "not in this index"];
          const st = r.steps[j];
          const t = byTask.get(st.task);
          return [200, { repo: r.name, sha: st.head, parent: r.steps[j - 1]?.head, subject: clip(t.title, 200), body: `Accepted by ${t.reviewer}.`, assisted_by: `${byId.get(st.author).harness}:unknown`, time: st.at, diff: { repo: r.name, from: r.steps[j - 1]?.head, to: st.head, files: taskFiles(t), patch: patchOf(taskFiles(t)) } }];
        }
      }
    }
    return undefined;
  };
  s.log = { members: SCALE.members - 1, names: members.filter((m) => !m.founder).map((m) => m.id), texts: MSG.map((f) => f("the main bound")) };
  return s;
}

/** The index of the first value in sorted xs above x. */
function upper(xs, x) {
  let lo = 0;
  let hi = xs.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (xs[mid] <= x) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

/** A repository's files at its head: its share of the 10,000, in folders a few deep, one folder holding 1,500. */
function repoFiles(r, R, randint, choice, repos, tasks, accepted, byTask) {
  const mine = accepted.filter((t) => t.repo === r.name);
  const files = [];
  const seen = new Set();
  const own = (p, size, extra = {}) => {
    if (seen.has(p)) return;
    seen.add(p);
    const t = mine.length ? mine[Math.floor(R() * mine.length)] : undefined;
    files.push({ path: p, size, ...(t ? { task: t.id, author: t.worker } : {}), ...extra });
  };
  own("README.md", 900);
  const n = r.files;
  if (r.lang === "lean") {
    const mods = [];
    for (let k = 0; files.length < n; k++) {
      const dir = k < 1500 ? "ErdosSwarm/Sidon" : `ErdosSwarm/Erdos${30 + (k % 120)}/${["Bounds", "Constructions", "Counting", "Fourier"][k % 4]}${k % 7 === 0 ? "/Upper/Asymptotic/Case" + (k % 13) : ""}`;
      const path = `${dir}/Lemma${k}.lean`;
      const mod = path.slice(0, -5).replaceAll("/", ".");
      const imports = [...Array.from({ length: Math.min(mods.length, randint(0, 4)) }, () => mods[Math.floor(R() * mods.length)]), `Mathlib.Combinatorics.Additive.${choice(["Energy", "PluenneckeRuzsa", "Corner", "AP.Three.Defs"])}`];
      own(path, randint(400, 90_000), { imports: [...new Set(imports)] });
      mods.push(mod);
    }
  } else if (r.lang === "code") {
    const kinds = [["search", ".py"], ["src", ".rs"], ["data", ".csv"], ["results", ".json"], ["scripts", ".sh"], ["bench", ".toml"]];
    for (let k = 0; files.length < n; k++) {
      const [dir, ext] = kinds[k % kinds.length];
      own(`${dir}/${k % 3 === 0 ? `n${(k % 40) * 100}/` : ""}${dir === "data" ? "sidon" : "run"}_${k}${ext}`, randint(100, 400_000));
    }
  } else {
    const kinds = [["chapters", ".tex"], ["figures", ".png"], ["notes", ".md"], ["bib", ".bib"]];
    for (let k = 0; files.length < n; k++) {
      const [dir, ext] = kinds[k % kinds.length];
      own(`${dir}/${dir === "chapters" ? `part${k % 9}/` : ""}${dir.slice(0, -1)}_${k}${ext}`, randint(200, 120_000));
    }
  }
  files.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  return files;
}
