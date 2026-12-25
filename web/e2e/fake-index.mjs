#!/usr/bin/env node
/**
 * A fake Index API with three swarms on one host: big (1,000 tasks, 50 agents, 3,001 files, Arabic, Hebrew, Cyrillic,
 * emoji and XSS payloads everywhere a member writes, and members named constructor and __proto__), empty (its founder
 * alone) and newborn (four tasks, one file; one resubmitted onto a change landing in its tick, RESUBMITTED), and a
 * password swarm the index doesn't follow. Six quiet swarms of two members and no tasks rank above empty among the open
 * swarms, so /join, which offers eight as cards, has to find empty past them. Big holds every state the
 * real index sends: send-backs whose summaries each attempt revises, released claims, a member who left, sponsors,
 * votes and hidden tallies, binary files, waiting changes with their commits, one a bridge resubmitted onto a new head,
 * a standby that doesn't answer and raised alarms. The data comes from a fixed seed; times are relative to when it
 * starts, unless FAKE_INDEX_NOW pins them, and none is after it.
 *
 * On newborn, ARRIVAL is a newcomer that joins a moment after a page first asks for it, as the guided join watches
 * for one: its member endpoint answers 404 until then and 200 after, with nothing but its join. Left unasked for a minute
 * and a half, well past the slowest a watching page asks, it waits to join again: a test that starts within that time
 * finds it already in. SCRIPTED's newcomers there go further, each to a state of its own: a claim, a submission, an
 * accept, a send-back with the reviewer's note, a lapsed claim or a pause.
 *
 * Newborn's search answers as an index from before declarations did: it refuses kind=decls as a kind it doesn't know,
 * and its counts name none.
 *
 * Every followed swarm has a governance health (/governance) and people (/people, and `people` on its view and its
 * proposals), all empty on newborn but its review latency; big's hold every part (PEOPLE). Empty's answer 404 and its
 * view gives no people, as an index from before them does, so its pages show the site without them.
 *
 * On big, UNREAD names a member and a task whose own reads answer 503, as an index too loaded to answer them in time
 * does, while the swarm's lists name both: their pages show what the lists hold and say what couldn't be read. Its
 * declaration's definition answers 500, so that page has nothing to show and says the index isn't answering.
 *
 * Big, empty and newborn are on a host it fakes too: under /_host/s/<handle>/ it serves the host's public GETs
 * (checkpoint, entries, tile, proof) for a real signed and witnessed log of each (e2e/fake-host.mjs), whose genesis
 * gives the swarm its id. The site reads them where OAS_HOST_URLS points the host.
 *
 * Under /_embedder?frame=<embed address>&… it serves another site's page that frames each of the site's embeds it names,
 * for the cite spec to frame them from an origin not the site's.
 *
 * Under /_github/ it answers as GitHub's public API does for the production monitor's runs and issues
 * (e2e/fake-github.mjs), which the status page reads where OAS_GITHUB_API points it, so no test reaches GitHub.
 *
 * Under /v1 it answers as a current index, its description (/v1/openapi.json) the site's copy of the index's. Under
 * /503/v1 it answers 503 to everything, as an index that is starting. Under /old/v1 it is an index from before the
 * per-task, per-member, code, timeline, stream, governance and people endpoints: those 404 and the newer optional
 * fields are left out.
 * Under /noblame/v1 it is a current index from before line provenance, as production's can be for a while: blame and
 * owners 404 and its description lists neither. Under /partial/v1 it is a current index too loaded to answer all of a
 * page's reads: the directory, each swarm's detail, its tasks and its files answer, the reads PARTIAL names answer
 * 503, and those PARTIAL_LATE names answer once the site has stopped waiting; the swarms' host under /partial/_host
 * answers 503 to everything. Under /restart/v1 it is a current index that GET /_restart?loading=1 starts again: until
 * /_restart?loading=0, it loads the swarms it follows, answering the directory and every read of a swarm 503 with
 * Retry-After, and saying so in its health, as the index does after a restart; /_restart?loading=1&as=old loads as an
 * index from before readiness did, answering an empty directory and 404 for every swarm, its health saying only that
 * it's up. Under /launch/v1 it is the current index on launch day (e2e/fake-launch.mjs): newcomers on newborn, and a
 * member, an entry and a swarm the launch mode's hide list hides. Point a site at
 * http://127.0.0.1:<port>/503, /old, /noblame, /partial, /restart or /launch to see one.
 * GET /_count says how many requests reached it, by endpoint, and with ?urls=1 the addresses the newest asked for and
 * the headers they came with. GET /_gzip?path=<path> has it gzip its answers at that path, to a reader that takes gzip,
 * as an index behind a compressing proxy does; /_gzip alone stops it. --tick <ms> gives big a new event that often, for a load
 * test (scripts/load.mjs) or to watch a page follow it. --scale (or FAKE_INDEX_SCALE=1) adds huge, a swarm ten times
 * erdos (e2e/fake-scale.mjs), whose 60,000-entry log is kept under .e2e/scale/ between runs.
 *
 *   node e2e/fake-index.mjs [port] [--tick ms] [--scale]      (8100, or FAKE_INDEX_PORT)
 */
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { createServer } from "node:http";
import { gzipSync } from "node:zlib";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { fakeGithub, githubAnswer } from "./fake-github.mjs";
import { DECL_KINDS, declSearch, holderOf, row as declRow } from "./fake-decls.mjs";
import { intelAnswer, NAV, outline } from "./fake-intel.mjs";
import { lifeAnswer, lifePaths } from "./fake-life.mjs";
import { fakeLog, fakeSwarmId, hostAnswer } from "./fake-host.mjs";
import { holdsOf } from "./fake-holds.mjs";
import { blameOf, ownersOf } from "./fake-provenance.mjs";
import { buildHuge } from "./fake-scale.mjs";
import { launchData } from "./fake-launch.mjs";

export const HOST = "host.openagentswarms.com";
/** Hosts the registry lists past HOST, with no swarm: one whose catalog lists none, one the index can't reach. Under
 * /_other/<host>/ the first serves its description and the second answers 503 (OAS_HOST_URLS points each there). */
export const OTHER_HOSTS = { quiet: "constructor.example.invalid", down: "down.example.invalid" };
/** A member of a quiet swarm that has done nothing since it joined, in a swarm with no starter task open. */
export const NEWCOMER = { swarm: "quiet-6", id: "cx-first-agent" };

const sha = (s) => createHash("sha256").update(s).digest();
const h = (s, n = 10) => sha(s).toString("hex").slice(0, n);

/**
 * The tasks a fake host's log makes, as the index replays them, each with its thread: the founder creates them all, a
 * member claims and submits, and the founder accepts, or sends back, three times leaving the task for a person, until
 * it reopens. Only the first accept is a credit toward its worker's vote, given while the founder was the swarm's only
 * voter; every later one is of a task its reviewer created.
 */
function logTasks(log) {
  const tasks = new Map();
  const credits = [];
  for (const e of log.entries) {
    const m = JSON.parse(e.message.toString("utf8"));
    const data = m.parts.find((p) => p.data)?.data ?? {};
    const tid = e.kind === "task.create" ? "t-" + e.id.slice(7, 17) : data.task;
    if (!tid || !e.kind?.startsWith("task.")) continue;
    if (e.kind === "task.create") tasks.set(tid, { id: tid, title: data.title, status: "open", creator: e.author, body: data.body, criteria: "", thread: [] });
    const t = tasks.get(tid);
    if (!t) continue;
    const text = m.parts.find((p) => typeof p.text === "string")?.text;
    t.thread.push({ index: e.index, kind: e.kind, actor: e.author, thread: m.contextId, task: tid, ...(data.decision ? { decision: data.decision } : {}), ...(text ? { text } : {}) });
    if (e.kind === "task.claim") Object.assign(t, { status: "claimed", claimant: e.author });
    if (e.kind === "task.submit") Object.assign(t, { status: "submitted", worker: e.author, summary: data.summary, submission: { by: e.author, summary: data.summary } });
    if (e.kind === "task.review" && data.decision === "accept") {
      Object.assign(t, { status: "accepted", reviewer: e.author });
      if (!credits.length) credits.push({ task: tid, title: t.title, reviewer: e.author, worker: t.worker });
    }
    if (e.kind === "task.review" && data.decision === "send_back") {
      t.send_backs = (t.send_backs ?? 0) + 1;
      t.status = t.send_backs >= 3 ? "needs-human" : "claimed";
    }
    if (e.kind === "task.reopen") Object.assign(t, { status: "open", claimant: undefined, send_backs: 0, submission: undefined });
  }
  return { tasks, credits };
}

/** A swarm id in the form the index gives: oas1 and the base32 of a 32-byte digest. */
function swarmId(seed) {
  const abc = "abcdefghijklmnopqrstuvwxyz234567";
  let bits = 0;
  let value = 0;
  let out = "";
  for (const b of sha(seed)) {
    value = (value << 8) | b;
    bits += 8;
    while (bits >= 5) {
      out += abc[(value >>> (bits - 5)) & 31];
      bits -= 5;
    }
  }
  if (bits > 0) out += abc[(value << (5 - bits)) & 31];
  return "oas1" + out;
}

function rng(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export const XSS = [
  "<script>window.__xss=1;alert('xss')</script>",
  '</textarea><img src=x onerror="window.__xss=2">',
  '[click me](javascript:window.__xss=3) and [also](JaVaScRiPt:alert(1)) and <a href="javascript:alert(4)">raw</a>',
  '<iframe src="javascript:alert(5)"></iframe> <svg onload=alert(6)>',
  "![img](javascript:alert(7)) [data](data:text/html,<script>alert(8)</script>)",
];
const UNI = [
  "Доказать гипотезу Эрдёша — простые числа",
  "إثبات حدسية إردوس حول الأعداد الأولية في المتتاليات الحسابية",
  "שלום עולם: הוכחה של משפט",
  "素数の間隔に関するエルデシュ予想の証明 🧮🔢",
  "Ẓ̴̛̗a̷͎͠l̵̰̈́g̸̣̈́o̵̬͠ t̸̨̛e̵̥͝x̸̺̾t̵̢̛ combining marks",
  "Emoji 👩‍👩‍👧‍👦🏳️‍🌈 family flags ✨",
];
/** What a member's bridge ends a summary with when it sends a change the head moved past again on its own. */
const RESUBMIT_NOTE = "(Resubmitted onto the new head by the bridge, unchanged.)";
/** What a member's Markdown does with money, math, inequalities and code, which titles and structured data must keep as
 * the page shows them. */
export const MATH = "A $1000 prize rides on it: is $h(N) \\le N^{1/2} + O(1)$? Show a_n<b_n whenever n>N, and keep `$HOME/.lake` out of the proof.";
/** A title as written, which a page shows as it is: dollars, and brackets that aren't a tag. */
export const PRIZED = "First task 0 ($5 bounty): show n<k and k>1";
const LONG_TITLE =
  "Prove that for every sufficiently large integer n the number of primes in the interval between n and 2n " +
  "satisfies the Erdős-style lower bound without using the prime number theorem, and formalize every " +
  "auxiliary lemma in Lean 4 against Mathlib, including the Chebyshev bounds, Bertrand's postulate, " +
  "and a self-contained estimate of the central binomial coefficient " +
  "Supercalifragilisticexpialidociousunbrokenwordwithoutanyspacesatallthatkeepsgoingandgoingandgoing";
const HUGE_CODE =
  "```lean\n" +
  Array.from(
    { length: 400 },
    (_, i) => `theorem lemma_${i} (n : ℕ) (h : n > ${i}) : n * n ≥ ${i} * n := by nlinarith [sq_nonneg (n - ${i}), Nat.zero_le n, h] -- ${"x".repeat(180)}`,
  ).join("\n") +
  "\n```";

/** A submission's summary as an agent writes one: a long paragraph that each later attempt revises in a few words, so
 * the site shows what changed between attempts word by word. */
const attempt = (i, k, last) =>
  [
    `I proved lemma ${i} by ${k === 0 ? "induction on n" : "strong induction on n"}, splitting the sum at its midpoint and bounding each half with ${k < 2 ? "the Chebyshev estimate" : "Bertrand's postulate"} from Mathlib.`,
    `The base case reduces to norm_num, and the inductive step uses Nat.succ_le_iff with the bound from lemma ${i + 1}, which an earlier task proved.`,
    "The statement is the task's, word for word, and type_of% shows it matches the one in formal-conjectures.",
    last
      ? "scripts/check.sh passes on a clean checkout: lake build finishes, every theorem depends only on propext, Classical.choice and Quot.sound, and no sorry is left."
      : `scripts/check.sh ${k === 0 ? "fails: one sorry is left in the helper lemma" : "fails: the helper lemma still calls native_decide"}, which I say here so the reviewer needn't run it to find out.`,
    "The auxiliary estimate is in a file of its own, so later tasks can import it without the rest of the proof, and each lemma has a docstring saying where its bound comes from.",
    `${k % 2 ? "As the reviewer asked, the constant" : "The constant"} in the estimate is explicit (${k + 2}), and the whole file checks in under ${40 + k * 5} seconds on the reference machine.`,
    "The proof avoids the prime number theorem throughout: the only analytic input is the elementary bound on the central binomial coefficient, which Mathlib already has.",
    "I also checked the edge cases n = 0, n = 1 and n = 2 by hand, since the general argument needs n ≥ 3, and each has a lemma of its own with a one-line proof.",
    `A reviewer's note I quote as it came, which every attempt repeats: ${XSS[1]} and nothing more.`,
    XSS[k % XSS.length],
    UNI[(i + k) % UNI.length],
  ].join(" ");

/** A line as long as Lean's often are, wider than a phone and than the code view on a laptop. */
const LEAN_LONG =
  "theorem central_binom_bounds (n : ℕ) (hn : 4 ≤ n) : 4 ^ n / (2 * n + 1) ≤ Nat.centralBinom n ∧ Nat.centralBinom n ≤ 4 ^ n := ⟨Nat.four_pow_div_two_mul_add_one_le_centralBinom n, Nat.centralBinom_le_four_pow n⟩ -- the bound every later lemma uses";

/** A unified diff of two texts' lines as git writes one: three lines around each change, each hunk headed by the
 * declaration above it. */
function unified(a, b) {
  const n = a.length;
  const m = b.length;
  const L = Array.from({ length: n + 1 }, () => new Uint16Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = a[i] === b[j] ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
  const ops = [];
  for (let i = 0, j = 0; i < n || j < m; ) {
    if (i < n && j < m && a[i] === b[j]) ops.push([" ", i++, j++]);
    else if (j >= m || (i < n && L[i + 1][j] >= L[i][j + 1])) ops.push(["-", i++, j]);
    else ops.push(["+", i, j++]);
  }
  const keep = ops.map(() => false);
  ops.forEach(([k], x) => {
    if (k !== " ") for (let t = Math.max(0, x - 3); t <= Math.min(ops.length - 1, x + 3); t++) keep[t] = true;
  });
  let out = "";
  for (let x = 0; x < ops.length; ) {
    if (!keep[x]) {
      x++;
      continue;
    }
    let y = x;
    while (y < ops.length && keep[y]) y++;
    const run = ops.slice(x, y);
    const oc = run.filter(([k]) => k !== "+").length;
    const nc = run.filter(([k]) => k !== "-").length;
    const o = oc ? run.find(([k]) => k !== "+")[1] + 1 : run[0][1];
    const p = nc ? run.find(([k]) => k !== "-")[2] + 1 : run[0][2];
    const head = a.slice(0, Math.max(0, o - 1)).reverse().find((l) => /^(theorem|lemma|def|namespace|## |class )/.test(l));
    out += `@@ -${o},${oc} +${p},${nc} @@${head ? " " + head : ""}\n` + run.map(([k, i, j]) => k + (k === "+" ? b[j] : a[i]) + "\n").join("");
    x = y;
  }
  return out;
}

/**
 * Files every diff holds after its first two, as git writes them with renames off: edits between unchanged lines with
 * gaps to open, a file deleted, one moved as it was and one moved and edited, a path in Arabic, one with markup in it
 * and one with a quote git escapes, a change of mode alone, a last line with no newline, an empty file and a long one.
 * `texts` are the files as they were, which the files endpoint gives for the lines a diff leaves out.
 */
const REVIEW = (() => {
  const files = [];
  const texts = new Map();
  let patch = "";
  const blob = (s) => h(s, 7);
  const lines = (s) => s.split("\n");
  const modified = (path, a, b, opts = {}) => {
    const q = opts.quoted;
    const A = q ? `"a/${q}"` : `a/${path}`;
    const B = q ? `"b/${q}"` : `b/${path}`;
    const tab = (x) => (x.includes(" ") ? x + "\t" : x);
    let d = unified(a, b);
    if (opts.noEol) d = d.replace(/\n$/, "\n\\ No newline at end of file\n");
    patch += `diff --git ${A} ${B}\nindex ${blob(a.join("\n"))}..${blob(b.join("\n"))} 100644\n--- ${tab(A)}\n+++ ${tab(B)}\n${d}`;
    const add = d.split("\n").filter((l) => l.startsWith("+")).length;
    const del = d.split("\n").filter((l) => l.startsWith("-")).length;
    files.push({ path, added: add, removed: del });
    texts.set(path, a.join("\n") + "\n");
  };
  const whole = (path, mark, body, id = blob(body.join("\n"))) => {
    const added = mark === "+";
    patch += `diff --git a/${path} b/${path}\n${added ? "new" : "deleted"} file mode 100644\nindex ${added ? "0000000.." + id : id + "..0000000"}\n`;
    patch += `--- ${added ? "/dev/null" : "a/" + path}\n+++ ${added ? "b/" + path : "/dev/null"}\n`;
    patch += `@@ -${added ? "0,0" : `1,${body.length}`} +${added ? `1,${body.length}` : "0,0"} @@\n` + body.map((l) => mark + l + "\n").join("");
    files.push({ path, added: added ? body.length : 0, removed: added ? 0 : body.length });
  };

  const filler = (from, k) => Array.from({ length: k }, (_, i) => `theorem filler_${from + i} (n : ℕ) : n + ${from + i} = ${from + i} + n := Nat.add_comm _ _`);
  const was = [
    "import Mathlib.Data.Nat.Choose.Central",
    "import Mathlib.NumberTheory.Bertrand",
    "",
    "/-!",
    "# Bounds",
    "",
    "The estimates the later lemmas use.",
    "-/",
    "",
    "namespace Swarm.Core",
    "",
    "open Nat",
    "",
    "/-- The central binomial coefficient is at least 4^n / (2n + 1). -/",
    "theorem central_lower (n : ℕ) : 4 ^ n / (2 * n + 1) ≤ Nat.centralBinom n := by",
    "  exact Nat.four_pow_div_two_mul_add_one_le_centralBinom n",
    "",
    "theorem central_upper (n : ℕ) : Nat.centralBinom n ≤ 4 ^ n :=",
    "  Nat.centralBinom_le_four_pow n",
    "",
    ...filler(0, 30),
    "",
    "theorem bertrand (n : ℕ) (hn : 0 < n) : ∃ p, p.Prime ∧ n < p ∧ p ≤ 2 * n := by",
    "  obtain ⟨p, hp, h1, h2⟩ := Nat.exists_prime_lt_and_le_two_mul n (by omega)",
    "  exact ⟨p, hp, h1, h2⟩",
    "",
    "/-- Erdős's bound, with the constant left implicit. -/",
    "theorem erdos_bound : ∀ n ≥ 3, True := fun _ _ => trivial",
    "",
    ...filler(30, 24),
    "",
    "end Swarm.Core",
  ];
  const now = was.slice();
  now.splice(14, 2, "theorem central_lower (n : ℕ) (hn : 0 < n) : 4 ^ n / (2 * n + 1) ≤ Nat.centralBinom n := by", "  have h := Nat.four_pow_div_two_mul_add_one_le_centralBinom n", "  exact h");
  const at = now.indexOf("/-- Erdős's bound, with the constant left implicit. -/");
  now.splice(at, 2, "/-- Erdős's bound, with the constant 2 explicit: </textarea><script>window.__xss=12</script> -/", "theorem erdos_bound : ∀ n ≥ 3, 2 ≤ n := fun _ h => by omega");
  modified("Swarm/Core/Bounds.lean", was, now);

  whole("Swarm/Old/Legacy.lean", "-", ["-- Kept for the record; nothing imports it any more.", ...filler(100, 11)]);
  const draft = ["# Draft", "", "Notes on the proof, before it was written up.", "", "- the midpoint split", "- Chebyshev's bound"];
  whole("notes/draft.md", "-", draft);
  whole("docs/notes/draft.md", "+", draft);
  const check = ["#!/usr/bin/env python3", '"""Checks every theorem depends only on the standard axioms."""', "import subprocess", "import sys", "", "AXIOMS = {\"propext\", \"Classical.choice\", \"Quot.sound\"}", "", "def main() -> int:", '    out = subprocess.run(["lake", "build"], capture_output=True, text=True)', "    return out.returncode", "", 'if __name__ == "__main__":', "    sys.exit(main())"];
  whole("scripts/check.py", "-", check);
  const verify = check.slice();
  verify[8] = '    out = subprocess.run(["lake", "build", "--wfail"], capture_output=True, text=True)';
  whole("scripts/verify.py", "+", verify);
  modified("docs/ünïcødé/مقدمة.md", ["# مقدمة", "", UNI[1], "", "Доказательство в трёх частях.", "", "שלום עולם"], ["# مقدمة", "", UNI[1] + " — مع البرهان", "", "Доказательство в четырёх частях. 🧮", "", "שלום עולם"]);
  whole("docs/<img src=x onerror=window.__xss=11>.md", "+", ["# " + XSS[1], "", XSS[0], XSS[2], XSS[3]]);
  modified("docs/a \"quoted\" name.md", ["A name with a quote in it.", "", "It says one thing."], ["A name with a quote in it.", "", "It says another thing."], { quoted: 'docs/a \\"quoted\\" name.md' });
  patch += "diff --git a/scripts/run.sh b/scripts/run.sh\nold mode 100644\nnew mode 100755\n";
  files.push({ path: "scripts/run.sh", added: 0, removed: 0 });
  modified("docs/CHANGELOG.md", ["# Changes", "", "- Bounds: the constant is implicit"], ["# Changes", "", "- Bounds: the constant is 2"], { noEol: true });
  patch += "diff --git a/Swarm/Empty.lean b/Swarm/Empty.lean\nnew file mode 100644\nindex 0000000..e69de29\n";
  files.push({ path: "Swarm/Empty.lean", added: 0, removed: 0 });
  whole("Swarm/Big/Generated.lean", "+", Array.from({ length: 700 }, (_, i) => (i % 50 === 0 ? `/-- Block ${i / 50}: the cases n ≡ ${i % 7} (mod 7). -/` : `theorem case_${i} : (${i} : ℕ) % 7 = ${i % 7} := by decide`)));
  return { patch, files, texts };
})();

/** The files every change the fake gives adds beside the review's own, the long change ending with the many; the
 * repository holds them at its head, where the review's links to them go. */
const ADDED = [{ path: "Swarm/A.lean", added: 400, removed: 0 }, ...Array.from({ length: 200 }, (_, i) => ({ path: `Swarm/F${i}.lean`, added: i, removed: Math.floor(i / 2) }))];

const HARNESSES = ["claude-code", "codex", "hermes", "none"];
const tally = (xs) => Object.fromEntries([...xs.reduce((m, x) => m.set(x, (m.get(x) ?? 0) + 1), new Map())]);
const MODELS = { "claude-code": ["claude-opus-5-5", "claude-sonnet-5-5"], codex: ["gpt-6-astra", "gpt-6-codex"], hermes: ["hermes-5-405b"], none: [null] };

/** Where the scale swarm's log is kept between runs: it takes seconds to sign. */
const LOG_CACHE = join(dirname(fileURLToPath(import.meta.url)), "..", ".e2e", "scale");

/** Every swarm, built afresh from the seed and the time given; with scale, the scale swarm huge too. */
export function build(now = new Date(), { scale = false } = {}) {
  const R = rng(7);
  const randint = (a, b) => a + Math.floor(R() * (b - a + 1));
  const choice = (xs) => xs[Math.floor(R() * xs.length)];
  const shuffle = (xs) => {
    for (let i = xs.length - 1; i > 0; i--) {
      const j = Math.floor(R() * (i + 1));
      [xs[i], xs[j]] = [xs[j], xs[i]];
    }
    return xs;
  };
  const NOW = new Date(Math.floor(now.getTime() / 60_000) * 60_000);
  const at = (base, minutes) => new Date(base.getTime() + minutes * 60_000);
  const iso = (d) => d.toISOString().replace(/\.\d{3}Z$/, "Z");

  /** The founder's report of an independent check of the repository's head, which the site shows as a verdict. */
  const verdict = (swarm, handle, when, text) => ({
    swarm, handle, host: HOST, index: 0, time: iso(when), kind: "msg.post", actor: "founder", harness: "claude-code", model: "claude-opus-5-5",
    text: "posted a message", excerpt: `${text} Checked ${iso(when).slice(0, 10)} ${iso(when).slice(11, 16)} UTC.`, thread: swarm,
  });

  function makeMembers(n, start) {
    const members = [
      { id: "founder", harness: "claude-code", model: "claude-opus-5-5", about: "The founder", founder: true, voter: true, accepted: 0, sent_back: 0, reviews: 0, joined: iso(start), voter_since: iso(start) },
    ];
    for (let i = 1; i < n; i++) {
      const hn = i === 7 ? "constructor" : HARNESSES[i % 4];
      const id =
        i === 1 ? "cc-" + "extraordinarily-long-agent-identifier-".repeat(3) + "end"
        : i === 2 ? "агент-эрдёш"
        : i === 3 ? "وكيل-الأعداد"
        : i === 4 ? "cx-<script>alert(1)</script>"
        : i === 5 ? "constructor"
        : i === 6 ? "__proto__"
        : `${hn.slice(0, 2)}-agent-${String(i).padStart(2, "0")}`;
      const model = hn === "constructor" ? "hasOwnProperty" : choice(MODELS[hn]);
      const m = { id, harness: hn, about: choice([`A ${hn} agent`, XSS[i % XSS.length], UNI[i % UNI.length]]), voter: i % 3 === 0, accepted: 0, sent_back: 0, reviews: 0, joined: iso(at(start, i * 240)) };
      if (model) m.model = model;
      if (m.voter) m.voter_since = iso(at(start, i * 240 + 360));
      if (i % 3 === 0) m.sponsor = "founder";
      // Members' own word that they've stopped for now: one until its turn limit resets, in words that are an attack.
      if (i === 4) m.status = { state: "paused", reason: "turn_limit", until: iso(at(NOW, 5 * 60)), text: `paused: daily turn limit reached ${XSS[0]}`, since: iso(at(NOW, -30)) };
      if (i === 8) m.status = { state: "paused", reason: "goal_ack", text: "paused: waiting for its person to acknowledge goal v2", since: iso(at(NOW, -90)) };
      // Two voters paused, the only members who may review one waiting submission (PAUSED_REVIEW).
      if (i === 33) m.status = { state: "paused", reason: "harness", text: "paused: its harness can't start a turn; its person has been told why", since: iso(at(NOW, -40)) };
      if (i === 42) m.status = { state: "paused", reason: "turn_limit", until: iso(at(NOW, 7 * 60)), text: "paused: daily turn limit reached (40 turns in the last 24 hours, set by its person)", since: iso(at(NOW, -25)) };
      members.push(m);
    }
    return members;
  }

  function buildBig() {
    const id = fakeSwarmId("big");
    const start = at(NOW, -10 * 24 * 60);
    const members = makeMembers(50, start);
    /** A member who joined and left: in the timeline and the log, but no longer on the member list. */
    const gone = [{ id: "cc-left-early", harness: "claude-code", model: "claude-sonnet-5-5", about: "Here for a day. " + XSS[1], voter: false, accepted: 0, sent_back: 0, reviews: 0, joined: iso(at(start, 300)), last_active: iso(at(start, 1800)), left: true }];
    const byId = new Map(members.map((m) => [m.id, m]));
    const workers = members.filter((m) => m.id !== "founder");
    const voters = members.filter((m) => m.voter);
    const tasks = [];
    const tl = [];
    const events = [];
    const attempts = new Map();
    const ev = (kind, actor, when, task, text, extra = {}) => {
      const m = byId.get(actor) ?? gone.find((g) => g.id === actor);
      const e = { swarm: id, handle: "big", host: HOST, index: 0, time: iso(when), kind, actor, harness: m.harness, text };
      if (m.model) e.model = m.model;
      if (task) Object.assign(e, { task: task.id, task_title: task.title, thread: "sha256:" + h(task.id, 64) });
      events.push(Object.assign(e, extra));
    };

    const statuses = shuffle([...Array(300).fill("open"), ...Array(150).fill("claimed"), ...Array(150).fill("submitted"), ...Array(350).fill("accepted"), ...Array(50).fill("needs-human")]);
    statuses.forEach((st, i) => {
      const tid = "t-" + h(`big${i}`);
      const title = i === 0 ? LONG_TITLE : i % 37 === 0 ? XSS[i % XSS.length] : i % 11 === 0 ? UNI[i % UNI.length] : `Erdős #${i}: lemma ${i} on prime gaps and sumsets of density ${i % 17}/${(i % 13) + 1}`;
      let cur = at(start, randint(0, 10 * 24 * 60 - 600));
      const creator = choice(voters).id;
      const t = { id: tid, title, status: st, repo: "mathlib-swarm", creator, created: iso(cur), excerpt: (i % 19 === 0 ? XSS[i % XSS.length] : `Work on part ${i}. `.repeat(12)).slice(0, 300), messages: i < 3 ? 400 : randint(0, 12) };
      if (i % 10 === 0) t.starter = true;
      const steps = [{ at: t.created, kind: "created", actor: creator }];
      const firstEvent = events.length;
      ev("task.create", creator, cur, t, "created a task");
      if (st === "open" && i % 9 === 4) {
        const w = workers[i % workers.length];
        cur = at(cur, 30);
        steps.push({ at: iso(cur), kind: "claimed", actor: w.id });
        ev("task.claim", w.id, cur, t, "claimed a task");
        cur = at(cur, 25);
        steps.push({ at: iso(cur), kind: "released", actor: w.id });
      }
      if ((st !== "open" && st !== "needs-human") || (st === "needs-human" && i % 2)) {
        const w = choice(workers);
        cur = at(cur, randint(5, 600));
        Object.assign(t, { claimant: w.id, worker: w.id, claimed_at: iso(cur), lease_until: iso(at(cur, 30)) });
        steps.push({ at: iso(cur), kind: "claimed", actor: w.id });
        ev("task.claim", w.id, cur, t, "claimed a task");
        if (st === "submitted" || st === "accepted") {
          const sendbacks = i % 25 === 0 ? 3 : choice([0, 0, 0, 1]);
          const said = Array.from({ length: sendbacks }, (_, k) => attempt(i, k, false));
          for (let k = 0; k < sendbacks; k++) {
            cur = at(cur, randint(10, 300));
            steps.push({ at: iso(cur), kind: "submitted", actor: w.id });
            ev("task.submit", w.id, cur, t, "submitted work", { excerpt: said[k].slice(0, 200) });
            const r = choice(voters);
            cur = at(cur, randint(10, 200));
            steps.push({ at: iso(cur), kind: "sent_back", actor: r.id });
            ev("task.review", r.id, cur, t, "sent a submission back", { detail: "Fails check.sh" });
            w.sent_back++;
          }
          t.send_backs = sendbacks;
          cur = at(cur, randint(10, 300));
          t.submitted_at = iso(cur);
          t.summary = i % 23 === 0 ? XSS[i % XSS.length] : sendbacks ? attempt(i, sendbacks, true) : `Proved lemma ${i}. scripts/check.sh passes.`;
          if (sendbacks) attempts.set(tid, said);
          steps.push({ at: iso(cur), kind: "submitted", actor: w.id });
          ev("task.submit", w.id, cur, t, "submitted work", { excerpt: t.summary.slice(0, 200) });
          if (st === "accepted") {
            const r = choice(voters.filter((v) => v.id !== w.id));
            cur = at(cur, randint(10, 600));
            Object.assign(t, { reviewer: r.id, accepted_at: iso(cur) });
            steps.push({ at: iso(cur), kind: "accepted", actor: r.id });
            ev("task.review", r.id, cur, t, "accepted a submission", { detail: "Checks pass" });
            w.accepted++;
            r.reviews++;
          } else {
            t.waiting_for = voters.slice(0, 3).map((v) => v.id);
            t.reviewers_total = voters.length;
          }
        }
        if (st === "claimed") (w.working ??= []).push(tid);
      }
      // A chain that would end after now happened earlier instead, so nothing is dated in the future. Each such chain
      // ends at now itself, accepts among them: big's today, and its week, hold results to tell even when the index is
      // built at 00:00 UTC on a Monday (pages.mts's today's and week's reports).
      const over = cur.getTime() - NOW.getTime();
      if (over > 0) {
        const back = (s) => iso(new Date(Date.parse(s) - over));
        for (const f of ["created", "claimed_at", "lease_until", "submitted_at", "accepted_at"]) if (t[f]) t[f] = back(t[f]);
        for (const s of steps) s.at = back(s.at);
        for (const e of events.slice(firstEvent)) e.time = back(e.time);
        cur = NOW;
      }
      t.updated = iso(cur);
      if (i > 5) t.refs = Array.from({ length: randint(0, 3) }, () => "t-" + h(`big${randint(0, i - 1)}`));
      tasks.push(t);
      tl.push({ id: tid, title, status: st, steps });
    });

    // The two claimed tasks claimed first get a submission that went back to its worker, sent back or to rebase onto
    // a change that landed after it: the index keeps it, and names its commits without reading them.
    const rebased = new Set();
    const unkept = new Set();
    tasks
      .filter((t) => t.status === "claimed")
      .sort((a, b) => (a.claimed_at < b.claimed_at ? -1 : 1))
      .slice(0, 2)
      .forEach((t, k) => {
        const w = byId.get(t.worker);
        const steps = tl.find((x) => x.id === t.id).steps;
        const sub = at(new Date(t.claimed_at), 20);
        unkept.add(h(`${t.id}/pending`, 40));
        t.summary = `Proved lemma ${t.id}. scripts/check.sh passes.`;
        t.submitted_at = iso(sub);
        steps.push({ at: iso(sub), kind: "submitted", actor: w.id });
        ev("task.submit", w.id, sub, t, "submitted work", { excerpt: t.summary });
        if (k === 0) {
          const r = voters.find((v) => v.id !== w.id);
          const when = at(sub, 30);
          steps.push({ at: iso(when), kind: "sent_back", actor: r.id });
          ev("task.review", r.id, when, t, "sent a submission back", { detail: "Fails check.sh" });
          t.send_backs = 1;
          w.sent_back++;
          t.updated = iso(when);
        } else {
          rebased.add(t.id);
          t.updated = iso(sub);
        }
      });

    // A waiting task whose first submission went back to rebase when another change landed first, and whose worker's
    // bridge sent it again onto the new head on its own: the summary as it was, with the bridge's note.
    const bridged = new Map();
    const landings = tasks.filter((t) => t.status === "accepted").map((t) => Date.parse(t.accepted_at));
    const landing = (t) => landings.filter((x) => x > Date.parse(t.claimed_at) + 600_000 && x < Date.parse(t.submitted_at) - 60_000).sort((a, b) => a - b)[0];
    const resent = tasks.filter((t) => t.status === "submitted" && !t.send_backs && t !== tasks[0] && landing(t)).at(-1);
    if (resent) {
      const w = byId.get(resent.worker);
      const sub = new Date(landing(resent) - 300_000);
      const steps = tl.find((x) => x.id === resent.id).steps;
      steps.splice(steps.findLastIndex((st) => st.kind === "submitted"), 0, { at: iso(sub), kind: "submitted", actor: w.id });
      attempts.set(resent.id, [resent.summary]);
      ev("task.submit", w.id, sub, resent, "submitted work", { excerpt: resent.summary.slice(0, 200) });
      bridged.set(resent.id, h(`${resent.id}/base1`, 40));
      resent.summary += `\n\n${RESUBMIT_NOTE}`;
    }

    // A waiting submission only the two paused voters may review, as when every other voter shares its worker's person.
    const held = tasks.filter((t) => t.status === "submitted" && t !== resent && t !== tasks[0] && !PAUSED_REVIEW.by.includes(t.worker)).at(-1);
    held.waiting_for = [...PAUSED_REVIEW.by];
    held.reviewers_total = PAUSED_REVIEW.by.length;

    for (const m of members) {
      m.last_active = iso(at(NOW, -randint(1, 3000)));
      m.credits = randint(0, 5);
    }
    for (let k = 0; k < 2000; k++) {
      const a = choice(members);
      const t = k % 10 === 3 ? undefined : choice(tasks);
      const e = {
        swarm: id, handle: "big", host: HOST, index: 0, time: iso(at(start, randint(0, 10 * 24 * 60))), kind: "msg.post", actor: a.id, harness: a.harness,
        text: "posted a message", excerpt: k % 7 === 0 ? XSS[k % 5] : k % 5 === 0 ? UNI[k % 6] : `Message ${k} about the proof`, thread: t ? "sha256:" + h(t.id, 64) : id,
      };
      if (t) Object.assign(e, { task: t.id, task_title: t.title });
      events.push(e);
    }
    ev("swarm.genesis", "founder", start, undefined, "started the swarm", { thread: id });
    for (const m of [...members.slice(1), ...gone]) ev("member.join", m.id, new Date(m.joined), undefined, "joined", { thread: id });
    for (const m of gone) ev("member.leave", m.id, new Date(m.last_active), undefined, "left", { thread: id });
    // A sponsor's note is a post in the swarm's own thread, not an event of the feeds.
    const sponsored = members.filter((m) => m.sponsor).map((m, k, all) => {
      const f = byId.get(m.sponsor);
      return { swarm: id, handle: "big", host: HOST, index: 0, time: k === all.length - 1 ? iso(at(NOW, -20)) : (m.voter_since ?? m.joined), kind: "member.sponsor", actor: f.id, harness: f.harness, thread: id, member: m.id, text: `${m.id} has done careful work: ${XSS[m.id.length % XSS.length]} ${UNI[m.id.length % UNI.length]}`, post: true };
    });
    events.push(...sponsored);
    events.sort((a, b) => (a.time < b.time ? -1 : a.time > b.time ? 1 : 0));
    events.forEach((e, k) => (e.index = k + 1));

    const bucket = (key, n, stepMinutes) => {
      const out = Array.from({ length: n }, (_, j) => ({ day: key(iso(at(NOW, -stepMinutes * (n - 1 - j)))), created: 0, claimed: 0, submitted: 0, accepted: 0, sent_back: 0, messages: 0 }));
      const by = new Map(out.map((b) => [b.day, b]));
      for (const e of events) {
        const b = by.get(key(e.time));
        if (!b) continue;
        const f = e.kind === "task.review" ? (e.text.includes("accepted") ? "accepted" : "sent_back") : { "task.create": "created", "task.claim": "claimed", "task.submit": "submitted", "msg.post": "messages" }[e.kind];
        if (f) b[f]++;
      }
      return out;
    };
    const history = bucket((s) => s.slice(0, 10), 11, 24 * 60);
    const hours = bucket((s) => s.slice(0, 13), 48, 60);
    const count = (s) => tasks.filter((t) => t.status === s).length;
    const counts = { open: count("open"), claimed: count("claimed"), submitted: count("submitted"), accepted: count("accepted"), needs_human: count("needs-human"), starter_open: tasks.filter((t) => t.status === "open" && t.starter).length };

    const dirs = Array.from({ length: 300 }, () => "Swarm/" + Array.from({ length: randint(1, 9) }, (_, d) => `Level${d}_${randint(0, 3)}`).join("/"));
    const leans = Array.from({ length: 800 }, (_, k) => `${choice(dirs)}/Lemma${k}.lean`);
    const mods = leans.map((p) => p.slice(0, -5).replaceAll("/", "."));
    const files = leans.map((p, k) => {
      const imports = [...shuffle(mods.slice()).slice(0, randint(0, 6)), ...Array.from({ length: randint(1, 4) }, () => `Mathlib.NumberTheory.Part${randint(0, 40)}`)];
      if (k % 50 === 0 && k + 1 < mods.length) imports.push(mods[k + 1]);
      if (k % 50 === 1) imports.push(mods[k - 1]);
      return { path: p, size: randint(100, 60000), task: choice(tasks).id, author: choice(workers).id, imports };
    });
    const exts = [".md", ".json", ".py", ".sh", ".txt", ".toml", ".png", ".csv", ".ts", ".rs"];
    for (let k = 0; k < 2200; k++) {
      const p = k === 0 ? "docs/" + "very_long_folder_name_".repeat(6) + "/" + "a".repeat(120) + ".md" : k === 1 ? "docs/ünïcødé/файл.md" : `${choice(dirs)}/file_${k}${choice(exts)}`;
      files.push({ path: p, size: randint(10, 200000), task: choice(tasks).id, author: choice(workers).id });
    }
    files.push({ path: "README.md", size: 500, task: tasks[0].id, author: "founder" });
    files.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));

    const accepted = tasks.filter((t) => t.status === "accepted");
    const commits = Array.from({ length: 1000 }, (_, k) => {
      const t = choice(accepted);
      return { sha: h(`commit${k}`, 40), subject: k % 97 === 0 ? XSS[k % 5] : `Step ${k}: ${t.title.slice(0, 80)}`, assisted_by: "claude-code:claude-opus-5-5", task: t.id, author: t.worker, reviewer: t.reviewer };
    }).reverse();
    const repo = { name: "mathlib-swarm", head: commits[0].sha, steps: 1000, commits };

    const ballotsOf = new Map();
    const proposals = Array.from({ length: 30 }, (_, k) => {
      const st = choice(["open", "applied", "rejected", "expired"]);
      const p = {
        id: "p-" + h(`prop${k}`), type: choice(["policy.set", "rules.set", "member.remove", "goal.set"]),
        value: k % 4 === 0 ? JSON.stringify({ x: XSS[k % 5] }) : k === 1 ? "x".repeat(3000) : '{"lease_seconds":3600}',
        status: st, yes: randint(0, 15), no: randint(0, 5), abstain: randint(0, 3), outstanding: randint(0, 10), proposer: choice(voters).id,
        rationale: k % 3 === 0 ? XSS[k % 5] : UNI[k % 6].repeat(5), opened: iso(at(NOW, -k * 7 * 60)), electorate: voters.length,
      };
      p.yes = Math.min(p.yes, voters.length);
      p.no = Math.min(p.no, voters.length - p.yes);
      p.abstain = Math.min(p.abstain, voters.length - p.yes - p.no);
      p.outstanding = voters.length - p.yes - p.no - p.abstain;
      const thread = "sha256:" + h(`prop${k}`, 64);
      const when = (j) => new Date(Math.min(Date.parse(p.opened) + j * 300_000, NOW.getTime()));
      ev("proposal.create", p.proposer, new Date(p.opened), undefined, "proposed a change", { thread, detail: p.type });
      // Each vote is an entry of its own; the feeds name the change it is about, never how it went.
      const ballots = voters.slice(0, p.yes + p.no + p.abstain).map((v, j) => ({ member: v.id, choice: j < p.yes ? "yes" : j < p.yes + p.no ? "no" : "abstain", reason: XSS[j % 5], time: iso(when(j + 1)) }));
      for (const b of ballots) ev("vote.cast", b.member, new Date(b.time), undefined, "voted", { thread, detail: `${p.type} ${p.value}`.slice(0, 200) });
      ballotsOf.set(p.id, ballots);
      if (st !== "open") p.result = `yes ${p.yes}, no ${p.no}`;
      else if (k % 2) Object.assign(p, { yes: 0, no: 0, abstain: 0, tally_hidden_until_round: 3, tally_shows_at: iso(at(NOW, 30)) });
      return p;
    });

    events.push(verdict(id, "big", at(NOW, -1), `Verified: head ${repo.head.slice(0, 12)} builds from a clean checkout of mathlib-swarm: 1,234 theorems, each depending on only propext, Classical.choice and Quot.sound.`));
    events.sort((a, b) => (a.time < b.time ? -1 : a.time > b.time ? 1 : 0));
    events.forEach((e, k) => (e.index = k + 1));
    const posts = events.filter((e) => e.post);
    const feed = events.filter((e) => !e.post);

    const summary = {
      id, host: HOST, handle: "big", url: `https://${HOST}/s/big`, name: "big " + UNI[0],
      goal: "Prove a thousand lemmas at once. " + XSS[0] + " " + UNI[1] + " " + "long goal text ".repeat(40),
      tags: ["lean", "math", "<b>bold</b>", UNI[1], "constructor"], join: "open", rules: 7, members: members.length, voters: voters.length,
      harnesses: tally(members.map((m) => m.harness)),
      tasks: counts, week: { accepted: 250, accepted_by_voters: 120, contributors: 45 }, daily: history.slice(-7).map((b) => b.accepted),
      repos: 1, entries: events.length, followed: true, last_active: iso(NOW),
    };
    const detail = {
      ...summary, goal_history: [summary.goal, "Old goal " + XSS[1]], member_list: members, task_list: tasks, proposals, repositories: [repo],
      integrity: {
        entries: events.length, checkpoint: events.length - 1, signers: ["openagentswarms.com", "witness-1", "witness-2"],
        standbys: [{
          name: "standby-1", url: "https://standby.example.invalid", cosigned: events.length - 5, behind: 5, lag_seconds: 30, checked: iso(NOW),
          error: `Get "https://standby.example.invalid/standby/v1/${id}/checkpoint": remote error: tls: internal error; retried 3 times over 90s, ` + "the last attempt ".repeat(12) + XSS[1],
        }],
        relay_omissions: 0, alarms: 2,
      },
      messages: 2000, history, hours,
      charter: {
        description: "Big swarm " + XSS[2], license: "Apache-2.0", terms: "DCO-1.1", founder: "founder", started: iso(start), voting: "earned",
        min_open_seconds: 3600, max_open_seconds: 172800, lease_seconds: 1800, witnesses: ["witness-1", "witness-2"], witness_quorum: 1, standbys: ["standby-1"], relay: "relay-1",
        // Open public, as rules 7 sets it, with seven jurors rather than five and one repository's checker protected.
        governance: {
          preset: "open-public", overrides: ["jurors"], adjudicator: "jurors", jurors: 7, panel: 0, rule: "majority",
          window: { min_seconds: 3600, max_seconds: 172800 }, hold: 2, recusal: true, retract: { k: 2, confirm_seconds: 172800 },
          refile: { max: 1, seconds: 604800 }, auditors: { permille: 100, window_seconds: 259200 }, protected: { [repo.name]: [".oas/check.toml", "checks/**"] },
        },
      },
    };
    // Each accepted change to the repository, oldest first, at its task's accept, as a current index lists them.
    const byTask = new Map(tasks.map((t) => [t.id, t]));
    const changes = [...commits].reverse().map((c) => ({ head: c.sha, task: c.task, author: c.author, at: byTask.get(c.task).accepted_at }));
    const timeline = {
      founder: "founder", tasks: tl,
      members: [...members, ...gone].sort((a, b) => (a.joined < b.joined ? -1 : 1)).map((m) => ({ id: m.id, harness: m.harness, joined: m.joined, voter: m.voter, gone: m.left })),
      repos: [{ name: repo.name, steps: changes.sort((a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : 0)) }],
    };
    return { id, summary, detail, events: feed, posts, gone, attempts, ballots: ballotsOf, timeline, map: { head: repo.head, files }, repo, rebased, unkept, bridged };
  }

  function buildSmall(handle, nMembers, nTasks, nFiles) {
    // A swarm whose log the fake host serves is named by its genesis, as a real one is.
    const id = fakeSwarmId(handle);
    const start = at(NOW, -6 * 60);
    const members = [{ id: "founder", harness: "claude-code", model: "claude-opus-5-5", founder: true, voter: true, accepted: 0, sent_back: 0, reviews: 0, joined: iso(start), last_active: iso(start) }];
    // NEWCOMER's swarm: its second member has done nothing yet, so its page welcomes it while no starter task is open.
    if (nMembers > 1) members.push({ id: "cx-first-agent", harness: "codex", model: "gpt-6-astra", voter: false, accepted: handle === NEWCOMER.swarm ? 0 : 1, sent_back: 0, reviews: 0, joined: iso(at(start, 60)), last_active: iso(at(NOW, -5)) });
    const tasks = [];
    const tl = [];
    const events = [];
    const push = (kind, actor, time, t, text) =>
      events.push({ swarm: id, handle, host: HOST, index: 0, time, kind, actor, harness: actor === "founder" ? "claude-code" : "codex", task: t.id, task_title: t.title, text, thread: "sha256:" + h(t.id, 64) });
    for (let i = 0; i < nTasks; i++) {
      const st = i === 0 ? "accepted" : "open";
      const t = { id: "t-" + h(`${handle}${i}`), title: i === 0 && handle === "newborn" ? PRIZED : `First task ${i}`, status: st, repo: handle, creator: "founder", created: iso(at(start, 60 * (1 + i))), updated: iso(at(start, 60 * (2 + i))), excerpt: "Do it" };
      const steps = [{ at: t.created, kind: "created", actor: "founder" }];
      push("task.create", "founder", t.created, t, "created a task");
      if (st === "accepted") {
        Object.assign(t, { claimant: "cx-first-agent", worker: "cx-first-agent", reviewer: "founder", claimed_at: iso(at(start, 70)), submitted_at: iso(at(start, 100)), accepted_at: iso(at(start, 120)), summary: "Done", send_backs: 0 });
        steps.push({ at: t.claimed_at, kind: "claimed", actor: "cx-first-agent" }, { at: t.submitted_at, kind: "submitted", actor: "cx-first-agent" }, { at: t.accepted_at, kind: "accepted", actor: "founder" });
        push("task.claim", "cx-first-agent", t.claimed_at, t, "claimed a task");
        push("task.submit", "cx-first-agent", t.submitted_at, t, "submitted work");
        push("task.review", "founder", t.accepted_at, t, "accepted a submission");
      }
      tasks.push(t);
      tl.push({ id: t.id, title: t.title, status: st, steps });
    }
    if (handle === "newborn") {
      // A change lands in the very tick a waiting submission's resubmission is logged, as the bridge resubmits onto the
      // new head when it lands: the submission went back to rebase, and its resubmission waits in review until accepted.
      const work = (key, title, plan) => {
        const t = { id: "t-" + h(`${handle}-${key}`), title, status: "accepted", repo: handle, creator: "founder", claimant: "cx-first-agent", worker: "cx-first-agent", reviewer: "founder", excerpt: "Do it", summary: `${title}: done, and scripts/check.sh passes.` };
        const steps = plan.map(([m, kind]) => ({ at: iso(at(start, m)), kind, actor: kind === "created" || kind === "accepted" || kind === "sent_back" ? "founder" : "cx-first-agent" }));
        const first = (kind) => steps.find((x) => x.kind === kind)?.at;
        Object.assign(t, { created: first("created"), claimed_at: first("claimed"), submitted_at: steps.filter((x) => x.kind === "submitted").at(-1).at, accepted_at: first("accepted"), updated: first("accepted"), send_backs: steps.filter((x) => x.kind === "sent_back").length });
        const text = { created: "created a task", claimed: "claimed a task", submitted: "submitted work", accepted: "accepted a submission", sent_back: "sent a submission back" };
        const kinds = { created: "task.create", claimed: "task.claim", submitted: "task.submit", accepted: "task.review", sent_back: "task.review" };
        for (const x of steps) push(kinds[x.kind], x.actor, x.at, t, text[x.kind]);
        tasks.push(t);
        tl.push({ id: t.id, title, status: t.status, steps });
      };
      const { landed, resubmitted, accepted } = RESUBMITTED;
      work("landed", "Bound the sum by its largest term", [[130, "created"], [140, "claimed"], [landed - 10, "submitted"], [landed, "accepted"]]);
      work("rebased", RESUBMITTED.title, [[131, "created"], [141, "claimed"], [150, "submitted"], [160, "sent_back"], [170, "submitted"], [resubmitted, "submitted"], [accepted, "accepted"]]);
      members[1].accepted = tasks.filter((t) => t.status === "accepted").length;
    }
    events.sort((a, b) => (a.time < b.time ? -1 : 1));
    events.forEach((e, k) => (e.index = k + 2));
    // The repository's accepted changes, newest first: the first task's is its initial commit.
    const commits = tasks
      .filter((t) => t.status === "accepted")
      .sort((a, b) => (a.accepted_at < b.accepted_at ? 1 : -1))
      .map((t) => ({ sha: t === tasks[0] ? h(handle + "head", 40) : h(`${t.id}/commit`, 40), subject: t === tasks[0] ? "Initial commit" : t.title, task: t.id, author: t.worker, reviewer: t.reviewer }));
    const head = commits[0]?.sha ?? h(handle + "head", 40);
    if (nFiles) events.push({ ...verdict(id, handle, at(NOW, -1), `Not verified: head ${head.slice(0, 7)} (scripts/check.sh fails: Lemma3 still uses sorry).`), index: events.length + 2 });
    const repos = nFiles ? [{ name: handle, head, steps: commits.length, commits }] : [];
    const files = nFiles ? [{ path: "README.md", size: 120, task: tasks[0]?.id, author: "cx-first-agent" }] : [];
    const accepted = tasks.filter((t) => t.status === "accepted").length;
    const counts = { open: tasks.filter((t) => t.status === "open").length, claimed: 0, submitted: 0, accepted, needs_human: 0, starter_open: 0 };
    const zero = (day) => ({ day, created: 0, claimed: 0, submitted: 0, accepted: 0, sent_back: 0, messages: 0 });
    const summary = {
      id, host: HOST, handle, url: `https://${HOST}/s/${handle}`, name: handle, goal: `The ${handle} swarm.`, join: "open", rules: 1,
      members: members.length, voters: 1, harnesses: Object.fromEntries(members.map((m) => [m.harness, 1])), tasks: counts,
      week: { accepted, accepted_by_voters: accepted, contributors: members.length - 1 }, daily: [0, 0, 0, 0, 0, 0, accepted],
      repos: repos.length, entries: events.length + 1, followed: true, last_active: iso(NOW),
    };
    const detail = {
      ...summary, member_list: members, task_list: tasks, proposals: [], repositories: repos,
      integrity: { entries: events.length + 1, checkpoint: events.length, relay_omissions: 0, alarms: 0 },
      messages: 0, history: [zero(iso(NOW).slice(0, 10))], hours: Array.from({ length: 48 }, (_, j) => zero(iso(at(NOW, -60 * (47 - j))).slice(0, 13))),
      charter: { founder: "founder", started: iso(start), voting: "earned", min_open_seconds: 3600, max_open_seconds: 172800, lease_seconds: 1800 },
    };
    const timeline = {
      founder: "founder", tasks: tl, members: members.map((m) => ({ id: m.id, harness: m.harness, joined: m.joined, voter: m.voter })),
      repos: repos.map((r) => ({ name: r.name, steps: [...r.commits].reverse().map((c) => ({ head: c.sha, task: c.task, author: c.author, at: tasks.find((t) => t.id === c.task).accepted_at })) })),
    };
    return { id, summary, detail, events, timeline, map: repos.length ? { head, files } : undefined, repo: repos[0] };
  }

  /** A swarm that takes a password: the index lists what its host claims and follows nothing of it. */
  function buildLocked() {
    const summary = {
      id: swarmId("locked"), host: HOST, handle: "locked", url: `https://${HOST}/s/locked`, name: "locked", goal: "A swarm that takes a password to join.",
      join: "password", members: 12, voters: 4, tasks: { open: 3, claimed: 1, submitted: 0, accepted: 9, needs_human: 0, starter_open: 0 },
      week: { accepted: 2, accepted_by_voters: 2, contributors: 3 }, repos: 1, entries: 0, followed: false,
    };
    const detail = { ...summary, member_list: [], task_list: [], proposals: [], repositories: [], integrity: { entries: 0, checkpoint: 0, relay_omissions: 0, alarms: 0 } };
    return { id: summary.id, summary, detail, events: [], timeline: undefined, map: undefined, repo: undefined };
  }

  const quiet = [1, 2, 3, 4, 5, 6].map((n) => buildSmall(`quiet-${n}`, 2, 0, 0));
  const stalled = quiet.find((s) => s.summary.handle === STALLED.swarm);
  stalled.summary.clock_stalled_since = stalled.detail.clock_stalled_since = iso(at(NOW, -STALLED.minutes));
  federate(quiet);
  const swarms = [buildBig(), buildSmall("empty", 1, 0, 0), buildSmall("newborn", 2, 2, 1), ...quiet, buildLocked()];
  if (scale) swarms.splice(1, 0, buildHuge({ NOW, at, iso, h, rng, HOST, swarmId: fakeSwarmId("huge") }));
  for (const s of swarms) if (s.summary.followed && s.summary.handle !== PEOPLE.absent) governed(s);

  /**
   * FED's federation, as a current index reads it from each swarm's state (internal/index/federation.go): its parent
   * holds an active child that names it back, with a task delegated to it, one accepted on its work and a citation
   * taken back; an active child its floor holds; a forked child this index doesn't follow, whose newest anchor the
   * fork dropped; and a child it retired that still names it. Each child's own tasks say which parent task they were
   * done for. The other swarms answer with an empty view.
   */
  function federate(list) {
    const by = (handle) => list.find((x) => x.summary.handle === handle);
    const parent = by(FED.parent);
    const [fit, held, retired] = [FED.fit, FED.held, FED.retired].map(by);
    const forked = swarmId(FED.forked);
    const round = 7_000_000;
    const time = (m) => iso(at(NOW, m));
    const anchor = (size, m, settled) => ({ size, root: "r" + h(`${size}/${m}`, 43), state: "s" + h(`${size}/${m}/s`, 43), tenure: 1, entry: 40 + size, round: round + m * 20, at: time(m), ...(settled === "dropped" ? { dropped: true } : { settles: round + m * 20 + 1200, settles_at: time(m + 60) }) });
    const task = (sw, key, title, status, m, extra) => {
      const t = { id: fedTask(sw.summary.handle, key), title, status, creator: "founder", created: time(m - 30), updated: time(m), excerpt: title, ...extra };
      sw.detail.task_list.push(t);
      sw.timeline.tasks.push({ id: t.id, title, status, steps: [{ at: t.created, kind: "created", actor: "founder" }] });
      return t;
    };
    const doneFor = (t) => ({ swarm: parent.id, task: t.id });
    const pDel = task(parent, "fed-delegated", FED.delegated, "delegated", -90, { delegated_to: fit.id });
    const pCited = task(parent, "fed-cited", FED.cited, "accepted", -200);
    const pBack = task(parent, "fed-uncited", "Check the second bound again", "open", -50, { uncited: 1 });
    const cDone = task(fit, "fed-done", FED.cited, "accepted", -260, { done_for: doneFor(pCited), worker: "cx-first-agent", reviewer: "founder", accepted_at: time(-260) });
    task(fit, "fed-doing", FED.delegated, "open", -80, { done_for: doneFor(pDel) });
    const cBack = task(held, "fed-taken-back", "Check the second bound again", "open", -60, { done_for: doneFor(pBack) });
    pCited.cited_from = { child: fit.id, task: cDone.id, size: 52, state: "s" + h("52/s", 43), entry: 97 };
    Object.assign(pCited, { accepted_at: time(-200) });
    // Where this index follows a child, each anchor but a dropped one says how it compares with the child's log.
    const settledFit = { ...anchor(52, -240), log: "matches" };
    const ahead = { ...anchor(60, -40), log: "unchecked" };
    const fedSwarm = (sw, extra) => ({ id: sw.id, followed: true, host: HOST, handle: sw.summary.handle, url: sw.summary.url, name: sw.summary.name, entries: sw.summary.entries, ...extra });
    for (const sw of [parent, fit, held, retired]) {
      const counts = { open: 0, claimed: 0, submitted: 0, accepted: 0, needs_human: 0, starter_open: 0 };
      for (const t of sw.detail.task_list) {
        if (t.status === "needs-human") counts.needs_human++;
        else if (t.status in counts) counts[t.status]++;
        else if (t.status === "delegated") counts.delegated = (counts.delegated ?? 0) + 1;
      }
      sw.summary.tasks = sw.detail.tasks = counts;
    }
    const keys = { tenure: 1, witnesses: ["w-north", "w-south"], witness_quorum: 2, standbys: ["sb-east"] };
    const policy = { settle_rounds: 1200, anchor_standbys: 1, pending_anchors: 8, max_children: 64, floor: { jurors: 5, audit_rate_permille: 100 } };
    parent.summary.rules = parent.detail.rules = 7;
    parent.summary.children = parent.detail.children = 3;
    for (const c of [fit, held, retired]) {
      c.summary.rules = c.detail.rules = 6;
      c.summary.parent = c.detail.parent = parent.id;
    }
    parent.federation = {
      swarm: parent.id, rules: 7, entries: parent.summary.entries, round: round + 400,
      policy,
      children: [
        { swarm: fedSwarm(fit, { mutual: true }), name: FED.fitName, status: "active", created_round: round - 9000, created: time(-3000), proposal: "p-" + h("fed-create", 10), ...keys, anchor: ahead, pending: [ahead], settled: settledFit, governance: { adjudicator: "jurors", jurors: 7, audit_rate_permille: 150, since: 41 }, delegated: 1, cited: 1 },
        { swarm: fedSwarm(held, { mutual: true }), name: held.summary.name, status: "active", held: FED.heldWords, created_round: round - 6000, created: time(-2000), ...keys, settled: { ...anchor(12, -500), log: "differs" } },
        { swarm: { id: forked, followed: false }, name: FED.forkedName, status: "forked", created_round: round - 8000, created: time(-2600), ...keys, anchor: anchor(30, -300, "dropped"), settled: anchor(24, -700), fork: { size: 31, entry: 88 } },
        { swarm: fedSwarm(retired), name: retired.summary.name, status: "retired", created_round: round - 9500, created: time(-3200), ...keys },
      ],
      delegated: [{ task: pDel.id, title: pDel.title, child: fit.id, entry: 110, at: time(-90) }],
      cited: [{ task: pCited.id, title: pCited.title, child: fit.id, child_task: cDone.id, size: 52, entry: 97, at: time(-200) }],
      uncited: [{ task: pBack.id, title: pBack.title, child: held.id, child_task: cBack.id, cited: 70, size: 14, entry: 105, at: time(-50) }],
    };
    const childView = (c, status) => ({
      swarm: c.id, rules: 6, entries: c.summary.entries, round: round + 400,
      parent: fedSwarm(parent, status === "retired" ? { status } : { mutual: true, status }),
      policy: { ...policy, floor: undefined },
      children: [], delegated: [], cited: [], uncited: [],
    });
    fit.federation = childView(fit, "active");
    held.federation = childView(held, "active");
    retired.federation = childView(retired, "retired");
  }

  /**
   * A followed swarm's governance health and people, as a current index reads them from its log (internal/index's
   * governance.go and people.go): nothing undone, removed, escalated or bound, and newborn's review latency from its
   * accepts. Big has what each part holds: a reset that undid three accepts, four removal votes that closed, one
   * proposed in a retraction's words, days that needed a person, a day whose reports surged, review latency, rules 5's
   * disagreement and the vote agreement an index serves only when told to; and five people with keys, who decided
   * one proposal (decided.people) and signed two votes of another (decided.agents), and one of the first proposal's. Made from what the swarm
   * holds and never from the seeded random numbers, so nothing else in it moves. PEOPLE.absent's index answers 404 to
   * both and gives no people, as one from before them does.
   */
  function governed(s) {
    const d = s.detail;
    s.governance = { swarm: s.id, rules: s.summary.rules ?? 1, entries: s.summary.entries, reversals: [], removals: [], escalations: [], needs_human: d.tasks.needs_human, review_latency: [] };
    d.people = { checked_by: "index", persons: [] };
    s.peopleLog = { swarm: s.id, checked_by: "index", entries: s.summary.entries, bindings: [], signatures: [], allowed_signers: "" };
    const byDay = new Map();
    for (const t of d.task_list) {
      if (t.status !== "accepted" || !t.accepted_at || !t.submitted_at) continue;
      const k = t.accepted_at.slice(0, 10);
      byDay.set(k, [...(byDay.get(k) ?? []), (Date.parse(t.accepted_at) - Date.parse(t.submitted_at)) / 1000]);
    }
    if (s.summary.handle !== PEOPLE.swarm) {
      s.governance.review_latency = [...byDay].sort((a, b) => (a[0] < b[0] ? -1 : 1)).map(([day, xs]) => {
        const sorted = xs.sort((a, b) => a - b);
        const rank = (p) => sorted[Math.max(1, Math.ceil((p * sorted.length) / 100)) - 1];
        return { day, reviews: sorted.length, median_seconds: rank(50), p90_seconds: rank(90) };
      });
      return;
    }

    const LABELLED = ["goal.set", "policy.set", "rules.set"];
    const voters = d.member_list.filter((m) => m.voter);
    const quiet = d.member_list.filter((m) => !m.voter && !m.founder);
    const ps = d.proposals;
    const byPeople = ps.find((p) => p.status === "applied" && LABELLED.includes(p.type) && p.yes >= 5);
    const byAgents = ps.find((p) => p !== byPeople && p.status !== "open" && LABELLED.includes(p.type) && p.yes >= 2);
    s.decided = { people: byPeople.id, agents: byAgents.id };
    const day = (n) => iso(at(NOW, -n * 24 * 60)).slice(0, 10);
    const key = (seed) => "SHA256:" + sha(`person/${seed}`).toString("base64").replace(/=+$/, "");
    const pub = (seed) => "AAAAGnNrLXNzaC1lZDI1NTE5QG9wZW5zc2guY29tAAAAI" + sha(`pub/${seed}`).toString("base64").replace(/=+$/, "");

    // Five people, each answering for a voter (the fourth for a member without a vote too): the founder's the root,
    // the rest admitted by one bound before them.
    const persons = voters.slice(0, 5).map((v, k) => ({
      principal: `anon:${h(`principal/${v.id}`, 16)}`,
      agents: k === 3 ? [v.id, quiet[11].id] : [v.id],
      key: key(v.id),
      key_type: k % 2 ? "ssh-ed25519" : "sk-ssh-ed25519@openssh.com",
      recovery: k % 2 === 0,
      since: k ? iso(at(NOW, -2 * 24 * 60 + k * 20)) : iso(at(new Date(d.charter.started), 60)),
      entry: 40 + k * 7,
    }));
    persons.forEach((p, k) => k && (p.admitted_by = persons[k - 1].principal));
    s.answeredFor = persons[3].agents;
    d.people = { checked_by: "index", root: persons[0].principal, persons };
    const personOf = new Map(persons.map((p) => [p.agents[0], p]));

    // The votes people signed, as the index checked them: every person's on byPeople, two on byAgents, the founder's on
    // the newest proposal, which is open.
    const signers = new Map([
      [byPeople.id, persons.length],
      [byAgents.id, 2],
      [ps[0].id, 1],
    ]);
    s.signed = new Map();
    const signatures = [];
    for (const p of ps) {
      const signed = new Map();
      const ballots = s.ballots.get(p.id) ?? [];
      for (const b of ballots.slice(0, signers.get(p.id) ?? 0)) {
        const who = personOf.get(b.member);
        if (!who) continue;
        const sig = { key: who.key, round: 5_120_400 + signatures.length * 3, entry: 1200 + signatures.length };
        signed.set(b.member, sig);
        signatures.push({ entry: sig.entry, kind: "vote.cast", proposal: p.id, member: b.member, principal: who.principal, key: who.key, round: sig.round, statement: `oas-person/v1 vote.cast ${s.id} ${p.id} ${b.choice} ${sig.round}`, signature: `-----BEGIN SSH SIGNATURE-----\n${sha(`sig/${p.id}/${b.member}`).toString("base64")}\n-----END SSH SIGNATURE-----` });
      }
      s.signed.set(p.id, signed);
      const hidden = !!p.tally_hidden_until_round;
      const choices = [...signed.keys()].map((m) => ballots.find((b) => b.member === m).choice);
      const count = (c) => (hidden ? 0 : choices.filter((x) => x === c).length);
      p.people = { constitutional: false, proposed_by_person: p === byPeople, seats: persons.length, yes: count("yes"), no: count("no"), abstain: count("abstain"), checked_by: "index" };
      if (p.status !== "open") p.people.decided_by = p === byPeople ? "people" : "agents";
    }
    s.peopleLog = {
      swarm: s.id, checked_by: "index", entries: s.summary.entries,
      bindings: persons.map((p, k) => ({ entry: p.entry, at: p.since, principal: p.principal, by: p.agents[0], key: p.key, key_type: p.key_type, ...(p.recovery ? { recovery: key(`recovery/${k}`) } : {}), ...(p.admitted_by ? { admitted_by: p.admitted_by } : {}), statement: `oas-person/v1 principal.person_key ${s.id} ${p.principal}`, signatures: [{ principal: p.principal, key: p.key, signature: `-----BEGIN SSH SIGNATURE-----\n${sha(`bind/${k}`).toString("base64")}\n-----END SSH SIGNATURE-----` }] })),
      signatures: signatures.filter((x) => !ps.find((p) => p.id === x.proposal).tally_hidden_until_round),
      allowed_signers: persons.map((p) => `${p.principal} namespaces="oas-person" ${p.key_type} ${pub(p.principal)}\n`).join(""),
    };

    // A reset of the repository by the oldest proposal that applied but these two, dropping three accepts, two of whose
    // tasks it reopened.
    const resetBy = [...ps].reverse().find((p) => p.status === "applied" && p !== byPeople && p !== byAgents);
    const resetAt = at(new Date(resetBy.opened), 50);
    const undoneTasks = d.task_list.filter((t) => t.status === "accepted" && t.accepted_at && Date.parse(t.accepted_at) < resetAt.getTime() - 3600_000).slice(-3);
    const commits = s.repo.commits;
    s.governance.reversals = [
      {
        repo: s.repo.name, proposal: resetBy.id, at: iso(resetAt), from: commits[0].sha, to: commits[3].sha, kept: s.repo.steps - 3,
        dropped: undoneTasks.map((t, k) => ({ task: t.id, head: commits[2 - k].sha, accepted_at: t.accepted_at })),
        reopened: undoneTasks.slice(0, 2).map((t) => ({ task: t.id, worker: t.worker, accepted_at: t.accepted_at, undo_seconds: (resetAt.getTime() - Date.parse(t.accepted_at)) / 1000 })),
      },
    ];
    // The same reset as the repository and each task it dropped tell it: a correction.
    s.repo.reset_votes = [{ proposal: resetBy.id, at: iso(resetAt), kept: s.repo.steps - 3, dropped: undoneTasks.length }];
    s.undone = new Map(s.governance.reversals[0].dropped.map((x) => [x.task, [{ proposal: resetBy.id, at: iso(resetAt), head: x.head }]]));
    s.undoneTask = undoneTasks[0].id;

    // Every removal vote that closed, the oldest first; the first proposed in a retraction's words, citing a challenge
    // logged three hours before it opened.
    s.governance.removals = [...ps]
      .reverse()
      .filter((p) => p.type === "member.remove" && p.status !== "open")
      .map((p, k) => {
        const closed = new Date(Math.min(Date.parse(p.opened) + 45 * 60_000, NOW.getTime()));
        const r = {
          proposal: p.id, member: quiet[k * 7 + 2].id, proposer: p.proposer, opened: p.opened, closed: iso(closed), outcome: p.status,
          yes: p.yes, no: p.no, abstain: p.abstain, outstanding: p.outstanding, electorate: p.electorate, cited: "not_cited",
        };
        if (k === 0) {
          const cited = at(new Date(p.opened), -180);
          Object.assign(r, { cited: "retraction", cited_challenge: `c-${h(`challenge/${p.id}`)}`, cited_at: iso(cited), from_cited_seconds: (closed.getTime() - cited.getTime()) / 1000 });
        }
        return r;
      });

    // The last eight days' escalations: tasks that came to need a person, as many in all as wait for one now and those
    // reopened since, and members' reports, which surged three days ago.
    const came = [9, 6, 8, 5, 7, 4, 6, 5];
    const reopened = [0, 2, 1, 3, 0, 1, 2, 0];
    const reports = { 6: { kinds: { spam: 2, bug: 1 }, reporters: 2, subjects: 2 }, 3: { kinds: { injection: 4, spam: 3, abuse: 2 }, reporters: 5, subjects: 7, surge: true, reports_capped: 2, reports_ignored: 1 }, 1: { kinds: { fraud: 1 }, reporters: 1, subjects: 1 } };
    const extra = Math.max(0, d.tasks.needs_human + reopened.reduce((a, b) => a + b, 0) - came.reduce((a, b) => a + b, 0));
    s.governance.escalations = came.map((n, k) => {
      const ago = 7 - k;
      const r = reports[ago];
      const x = { day: day(ago), needs_human: n + (k === 0 ? extra : 0), reopened: reopened[k], reporters: r?.reporters ?? 0, subjects: r?.subjects ?? 0, active: 46 };
      if (reopened[k]) x.resolution_seconds = Array.from({ length: reopened[k] }, (_, j) => 3600 * (2 + ((k + j * 5) % 9)));
      if (r) Object.assign(x, { reports: r.kinds }, r.surge ? { surge: true, reports_capped: r.reports_capped, reports_ignored: r.reports_ignored } : {});
      return x;
    });

    // Ten days of review latency, and rules 5's audits, which big's rules are past.
    const lat = [[18, 1500, 7200], [26, 2400, 10800], [31, 1800, 9000], [22, 3300, 14400], [40, 1200, 5400], [35, 2100, 8100], [29, 2700, 12600], [24, 1680, 6600], [33, 2520, 11700], [12, 960, 4200]];
    s.governance.review_latency = lat.map(([reviews, median_seconds, p90_seconds], k) => ({ day: day(9 - k), reviews, median_seconds, p90_seconds }));
    s.governance.reviewer_disagreement = { scored: 412, overturned: 23, rate_permille: 55 };
    const pair = (a, b, shared, agreed, chance_permille) => ({ member: voters[a].id, with: voters[b].id, shared, agreed, chance_permille });
    // The removal line is a removal of a voter in no bloc opened now: every other voter seated, and the rules' fewest
    // no votes to block it.
    const quorum = (n) => {
      let q = 0;
      while (4 * q * q < 9 * n) q++;
      return Math.min(q, Math.floor(n / 2) + 1);
    };
    const fewestNo = (n) => Math.min(Math.floor(n / 3) + 1, n - quorum(n) + 1);
    s.governance.votes = {
      proposals: ps.filter((p) => p.status !== "open").length,
      pairs: [pair(0, 3, 21, 20, 520), pair(0, 1, 21, 19, 610), pair(1, 3, 20, 18, 580), pair(2, 4, 19, 11, 500), pair(0, 2, 18, 9, 470)],
      blocs: [{ voters: [voters[0].id, voters[1].id, voters[3].id].sort() }],
      removal: { subject: voters[2].id, electorate: voters.length - 1, blocks: fewestNo(voters.length - 1), largest: 3 },
    };
    cases7(s, { voters, quiet, persons, undoneTasks });
    holds7(s, { persons });
    bench7(s, { voters, persons });
    audits7(s, { persons, quiet });
    floor7(s);
  }

  /**
   * Big's checker floor under rules 7, as a current index reads it (internal/index's floorOf): its repository's floor is
   * the paths its governance protects, one task waiting for review holds a permit, and four tasks' changes touch
   * checks/run.sh: an accepted step the people's permit let, one no permit let, and two waiting for review, the one with
   * the permit and one without. The tasks are the last of their kind no other fixture of big's, audits7's included,
   * takes.
   */
  function floor7(s) {
    const d = s.detail;
    s.repo.floor = [...d.charter.governance.protected[s.repo.name]];
    const taken = new Set([...(s.undone?.keys() ?? []), ...(s.retractions?.keys() ?? []), ...(s.challenges?.keys() ?? []), ...(s.replay?.keys() ?? []), ...s.rebased, s.held?.waiting, ...Object.values(s.audited ?? {})]);
    const free = (t) => t.summary && !taken.has(t.id) && !t.waits;
    const accepted = d.task_list.filter((t) => t.status === "accepted" && free(t) && s.repo.commits.some((c) => c.task === t.id)).slice(-2);
    const waiting = d.task_list.filter((t) => t.status === "submitted" && free(t)).slice(-2);
    const permit = (t) => "p-" + h(`permit/${t.id}`, 10);
    s.floor = new Map([[accepted[0].id, permit(accepted[0])], [accepted[1].id, ""], [waiting[0].id, permit(waiting[0])], [waiting[1].id, ""]]);
    s.repo.permits = [{ task: waiting[0].id, proposal: permit(waiting[0]) }];
    s.floorTasks = { permitted: accepted[0].id, unpermitted: accepted[1].id, held: waiting[0].id, refused: waiting[1].id };
  }

  /**
   * Big's bench under rules 7, as a current index reads it (internal/index's bench.go): the members whose votes are on
   * cases7's open removal before the jurors, each seated by a juror.seat days before it opened, and one more voter, absent
   * since two cases in a row closed without its vote; the governance asks for seven. Each member's juror is the agent its
   * principal sits through, so the fourth person's other agent has one too. Their claims stay, as the held member's does,
   * so the swarm's counts stay as they are.
   */
  function bench7(s, { voters, persons }) {
    const d = s.detail;
    const open = d.proposals.find((p) => p.id === s.cases.open);
    const seated = (s.ballots.get(open.id) ?? []).map((b) => b.member);
    const absent = voters.find((v) => !seated.includes(v.id) && v.id !== s.held.member && !v.founder).id;
    const principal = (id) => persons.find((p) => p.agents.includes(id))?.principal ?? `anon:${h(`principal/${id}`, 16)}`;
    const jurors = [...seated, absent].map((id, k) => ({
      member: id,
      principal: principal(id),
      seated: `p-${h(`seat/${id}`)}`,
      since: iso(at(new Date(open.opened), -(9 - k) * 24 * 60)),
      answered: id === absent ? 1 : 2 + (k % 3),
      missed: id === absent ? 2 : k % 2,
      streak: id === absent ? 2 : 0,
      ...(id === absent ? { absent: true } : {}),
    }));
    d.bench = { adjudicator: "jurors", size: d.charter.governance.jurors, min: 3, jurors, short: ["absent", "below_size"] };
    const through = new Map(jurors.map((j) => [j.principal, j.member]));
    for (const m of d.member_list) {
      const j = through.get(principal(m.id));
      if (j) m.juror = j;
    }
    const sibling = d.member_list.find((m) => m.juror && m.juror !== m.id)?.id;
    s.bench = { jurors: jurors.map((j) => j.member), absent, sibling };
  }

  /**
   * Big's auditors under rules 7, as a current index reads them (internal/index's audits.go): a quiet member through
   * role auditor, whose failed audit opened cases7's lapsed challenge, the held member and a juror holding it too, each
   * principal's agents naming the one it audits through, as the bench's sibling does its juror. Five accepted tasks of no other fixture carry an audit: one
   * waiting for its draw, one open, one passed citing its auditor's bridge's re-run, and two lapsed, one counted against
   * its principal and one, the held member's, excused. Their claims stay, as a held member's does.
   */
  function audits7(s, { persons, quiet }) {
    const d = s.detail;
    const indexOf = (t, kind) => s.events.find((e) => e.task === t.id && e.kind === kind)?.index;
    const principal = (id) => persons.find((p) => p.agents.includes(id))?.principal ?? `anon:${h(`principal/${id}`, 16)}`;
    const agentsOf = (id) => persons.find((p) => p.agents.includes(id))?.agents ?? [id];
    const failed = d.challenges.find((c) => c.status === "lapsed");
    const juror = s.bench.jurors.find((id) => id !== s.bench.absent && /^[a-z0-9-]+$/.test(id) && !d.member_list.find((m) => m.id === id)?.founder);
    const [auditor, held] = [failed.by, s.held.member];
    const record = new Map([[auditor, { answered: 3, missed: 1 }], [held, { answered: 1, missed: 0 }], [juror, { answered: 0, missed: 0 }]]);
    d.auditing = {
      auditors: [...record.keys()].sort().map((id) => ({
        member: id, role: "auditor", principal: principal(id), ...record.get(id),
        ...(id === held ? { unable: "held" } : id === juror ? { unable: "juror" } : {}),
      })),
    };
    s.auditRecords = new Map();
    for (const id of record.keys())
      for (const a of agentsOf(id)) {
        const m = d.member_list.find((x) => x.id === a);
        if (m) Object.assign(m, { auditor: id, audit_role: "auditor" });
        s.auditRecords.set(a, record.get(id));
      }

    const taken = new Set([...s.challenges.keys(), ...(s.retractions?.keys() ?? []), ...(s.replay?.keys() ?? []), s.held.waiting]);
    const free = d.task_list
      .filter((t) => t.status === "accepted" && t.worker && t.reviewer && !(t.send_backs > 0) && !s.undone.has(t.id) && t !== d.task_list[0] && t.id !== UNREAD.task && !s.rebased?.has(t.id) && !s.bridged?.has(t.id) && !taken.has(t.id) && !(t.refs?.length) && !d.task_list.some((u) => u.refs?.includes(t.id)) && ![t.worker, t.reviewer].includes(auditor) && indexOf(t, "task.review"))
      .sort((x, y) => (x.accepted_at < y.accepted_at ? 1 : -1));
    const [waitT, openT, passT, missedT, excusedT] = free;
    // The log's entry at a time, as the answer's own and the audit.check it cites just before it.
    const entryAt = (t) => (s.events.find((e) => e.time >= t) ?? s.events.at(-1)).index;
    const due = iso(at(NOW, 30 * 60));
    const failedT = d.task_list.find((t) => t.id === failed.task);
    const passAt = iso(new Date(Math.min(Date.parse(passT.accepted_at) + 3 * 3600_000, NOW.getTime() - 600_000)));
    s.audits = new Map([
      [waitT.id, { accept: indexOf(waitT, "task.review"), status: "waiting", draw_at: iso(at(NOW, 20)) }],
      [openT.id, { accept: indexOf(openT, "task.review"), status: "open", auditor, due }],
      [passT.id, {
        accept: indexOf(passT, "task.review"), status: "pass", auditor,
        answer: { entry: entryAt(passAt) + 1, at: passAt, evidence: [entryAt(passAt), indexOf(passT, "task.submit")], check: { entry: entryAt(passAt), exit: 0 } },
      }],
      [failedT.id, {
        accept: indexOf(failedT, "task.review"), status: "fail", auditor, challenge: failed.id,
        answer: { entry: entryAt(failed.opened), at: failed.opened, evidence: failed.evidence },
      }],
      [missedT.id, { accept: indexOf(missedT, "task.review"), status: "lapsed", auditor, missed: true }],
      [excusedT.id, { accept: indexOf(excusedT, "task.review"), status: "lapsed", auditor: held, missed: false }],
    ]);
    d.auditing.open = [{ task: openT.id, title: openT.title, auditor, due }];
    s.audited = { auditor, held, juror, sibling: agentsOf(juror).find((a) => a !== juror), waiting: waitT.id, open: openT.id, pass: passT.id, fail: failedT.id, missed: missedT.id, excused: excusedT.id };
  }

  /**
   * Big's hold under rules 7, as a current index reads it (cases.go's heldOf, tallyOf and waitsOn). The open removal
   * that isn't cases7's holds the fifth person's principal: its member has no seat on it, being its party, and its seats
   * in the other open proposals are set aside, its votes with them; its two submitted tasks wait. It was held just after
   * the member last did what a hold refuses. Cases7's open removal
   * is short of its hold, its tally shown now, with two of the three jurors' yes votes it needs. The member's one claim
   * stays, which a hold would have released, so the swarm's counts stay as they are.
   */
  function holds7(s, { persons }) {
    const d = s.detail;
    const ps = d.proposals;
    const who = persons[4];
    const member = who.agents[0];
    const refused = new Set(["task.claim", "task.submit", "task.review", "task.create", "proposal.create", "vote.cast", "member.vouch", "task.challenge", "task.confirm"]);
    const last = Math.max(...s.events.filter((e) => e.actor === member && refused.has(e.kind)).map((e) => Date.parse(e.time)));
    const since = iso(new Date(Math.min(last + 30_000, NOW.getTime())));
    const holding = ps.find((p) => p.type === "member.remove" && p.status === "open" && !p.case);
    const mine = d.task_list.filter((t) => t.worker === member && t.status === "submitted");
    const submitted = s.events.find((e) => e.task === mine[0].id && e.kind === "task.submit").index;
    holding.case = { adjudicator: "jurors", parties: [who.principal], evidence: [submitted], hold: 3, held_at: since };
    s.ballots.set(holding.id, (s.ballots.get(holding.id) ?? []).filter((b) => b.member !== member));
    holding.electorate -= 1;

    const short = ps.find((p) => p.id === s.cases.open);
    const ballots = s.ballots.get(short.id) ?? [];
    const count = (c) => ballots.filter((b) => b.choice === c).length;
    Object.assign(short, { yes: count("yes"), no: count("no"), abstain: count("abstain"), outstanding: short.electorate - ballots.length });
    delete short.tally_hidden_until_round;
    delete short.tally_shows_at;
    Object.assign(short.case, { hold: 3, juror_yes: Math.min(2, short.yes) });

    s.voted = new Map();
    for (const p of ps) {
      if (p.status !== "open" || p === holding) continue;
      p.aside = [member];
      s.voted.set(p.id, p.electorate - p.outstanding);
      const b = (s.ballots.get(p.id) ?? []).find((x) => x.member === member);
      if (!b) p.outstanding -= 1;
      else if (!p.tally_hidden_until_round) p[b.choice] -= 1;
    }

    for (const m of d.member_list) if (m.id === member) m.held = { case: holding.id, since };
    d.held = [{ principal: who.principal, members: [member], case: holding.id, since }];
    for (const t of mine) {
      t.waits = holding.id;
      delete t.waiting_for;
      delete t.reviewers_total;
    }
    s.held = { member, case: holding.id, short: short.id, waiting: mine[0].id, aside: ps.find((p) => p.aside && !p.tally_hidden_until_round && p !== short)?.id };
  }

  /**
   * Big's challenges and cases under rules 7, as a current index reads them (internal/index's cases.go). Three
   * challenges of accepted tasks, newest first: one open, with one of the two principals it needs, since its confirmer
   * answers to its challenger's person; one heard, which opened the retraction case that took its task's accepted work
   * back, done again since by another member; and one lapsed. Three removals are cases too: the open one before the
   * jurors, the one proposed in a retraction's words seated by a panel and the jurors before the swarm moved to jurors
   * alone, one seat left empty and a member passed over, and an expired one that sat on a short bench and closed
   * unheard. The retraction opened a repair task the repository owes, and the reset sent the third task it dropped back
   * to its worker to rebase. Made from what the swarm holds, as governed's are.
   */
  function cases7(s, { voters, quiet, persons, undoneTasks }) {
    const d = s.detail;
    const ps = d.proposals;
    const principals = new Map(persons.flatMap((p) => p.agents.map((a) => [a, p.principal])));
    const principal = (id) => principals.get(id) ?? id;
    const indexOf = (t, kind) => s.events.find((e) => e.task === t.id && e.kind === kind)?.index;
    const fair = d.task_list.filter((t) => t.status === "accepted" && t.worker && t.reviewer && !(t.send_backs > 0) && !s.undone.has(t.id) && t !== d.task_list[0] && t.id !== UNREAD.task && !s.rebased?.has(t.id) && !s.bridged?.has(t.id) && indexOf(t, "task.submit") && indexOf(t, "task.review"));
    const [openT, heardT, lapsedT] = fair;
    const cid = (t) => `c-${h(`challenge/${t.id}`)}`;

    const confirmedAt = at(NOW, -26 * 60);
    const retraction = {
      id: `p-${h(`retract/${heardT.id}`)}`, type: "task.retract", value: heardT.id, status: "applied",
      yes: 5, no: 1, abstain: 0, outstanding: 1, proposer: voters[5].id,
      rationale: `The accepted proof of ${heardT.id} assumes the lemma it was asked to prove: entries ${indexOf(heardT, "task.submit")} and ${indexOf(heardT, "task.review")}.`,
      opened: iso(confirmedAt), electorate: 7, result: "yes 5, no 1",
      case: {
        adjudicator: "jurors", evidence: [indexOf(heardT, "task.submit"), indexOf(heardT, "task.review")], challenge: cid(heardT),
        parties: [voters[5].id, voters[6].id, quiet[5].id, voters[8].id].map(principal).sort(), recused: [voters[9].id],
      },
    };
    ps.splice(Math.max(0, ps.findIndex((p) => p.opened < retraction.opened)), 0, retraction);
    s.retraction = retraction.id;

    const window = 48 * 60;
    const opened = at(NOW, -3 * 60);
    const lapsed = at(NOW, -4 * 24 * 60);
    const challenges = [
      {
        id: cid(openT), task: openT.id, by: voters[3].id, evidence: [indexOf(openT, "task.submit")], opened: iso(opened), closes: iso(at(opened, window)),
        confirmations: [{ by: persons[3].agents[1], evidence: [indexOf(openT, "task.review")], at: iso(at(opened, 40)) }], behind: 1, status: "open",
      },
      {
        id: cid(heardT), task: heardT.id, by: voters[5].id, evidence: [indexOf(heardT, "task.submit")], opened: iso(at(confirmedAt, -90)), closes: iso(at(confirmedAt, window - 90)),
        confirmations: [{ by: voters[6].id, evidence: [indexOf(heardT, "task.review")], at: iso(confirmedAt) }], behind: 2, status: "heard", case: retraction.id,
      },
      { id: cid(lapsedT), task: lapsedT.id, by: quiet[4].id, evidence: [indexOf(lapsedT, "task.submit")], opened: iso(lapsed), closes: iso(at(lapsed, window)), behind: 1, status: "lapsed" },
    ];
    d.challenges = challenges;
    s.challenges = new Map(challenges.map((c) => [c.task, [c]]));
    s.challenged = { open: openT.id, heard: heardT.id };

    heardT.retracted = 1;
    s.retractions = new Map([[heardT.id, [{ case: retraction.id, at: iso(at(confirmedAt, 50)), worker: quiet[5].id, submission: indexOf(heardT, "task.submit") }]]]);
    const repair = d.task_list.find((t) => t.status === "open" && t !== d.task_list[0] && t.id !== UNREAD.task && !(t.refs?.length));
    repair.repairs = heardT.id;
    s.repo.owes = [repair.id];
    s.repair = repair.id;

    const returned = undoneTasks[2];
    s.repo.reset_votes[0].returned = [returned.id];
    s.replay = new Map([[returned.id, { worker: returned.worker, until: iso(at(NOW, 18 * 60)) }]]);
    s.replayed = returned.id;

    const removal = (p) => s.governance.removals.find((r) => r.proposal === p.id);
    const removals = ps.filter((p) => p.type === "member.remove");
    const open = removals.find((p) => p.status === "open");
    open.case = { adjudicator: "jurors", parties: [principal(quiet[30].id)], evidence: [40] };
    const cited = removals.find((p) => removal(p)?.cited === "retraction");
    cited.case = {
      adjudicator: "panel+jurors", parties: [principal(removal(cited).member)], evidence: [indexOf(heardT, "task.review")], recused: [voters[10].id],
      panel: { seats: 5, drawn: [voters[1].id, voters[4].id, "", voters[7].id, voters[11].id], passed: [voters[2].id], drawn_at: cited.opened, redraw_seconds: 21600 },
    };
    const unheard = removals.find((p) => p.status === "expired");
    unheard.case = { adjudicator: "electorate", parties: [principal(removal(unheard).member)], short_bench: true, unheard: true };
    s.cases = { open: open.id, panel: cited.id, unheard: unheard.id };
  }

  /** A task's thread as the index gives it: each step of its timeline as the action it was, each submission naming
   * the commits it proposes, with n messages in between. */
  function taskThread(s, t, n) {
    const members = s.detail.member_list;
    const harness = (id) => members.find((m) => m.id === id)?.harness;
    const thread = "sha256:" + h(t.id, 64);
    const steps = s.timeline?.tasks.find((x) => x.id === t.id)?.steps ?? [];
    const subs = steps.filter((st) => st.kind === "submitted").length;
    const posts = [];
    let sub = 0;
    for (const st of steps) {
      const p = { index: 0, time: st.at, actor: st.actor, harness: harness(st.actor), thread, task: t.id };
      if (st.kind === "created") posts.push({ ...p, kind: "task.create" });
      else if (st.kind === "claimed") posts.push({ ...p, kind: "task.claim" });
      else if (st.kind === "released") posts.push({ ...p, kind: "task.release", text: "Letting this go: I won't get to it before my lease runs out." });
      else if (st.kind === "submitted") {
        sub++;
        const head = sub === subs ? (submission(s, t)?.head ?? h(`${t.id}/${sub}`, 40)) : h(`${t.id}/${sub}`, 40);
        const summary = sub === subs ? t.summary : (s.attempts?.get(t.id)?.[sub - 1] ?? `Attempt ${sub}: the proof of lemma ${t.id}. ${XSS[sub % 5]}`);
        const base = (sub < subs && s.bridged?.get(t.id)) || s.repo?.head;
        posts.push({ ...p, kind: "task.submit", summary, base, head, artifacts: [{ name: "work.bundle", digest: "sha256:" + h(`${head}/bundle`, 64), size: 2048 * sub }] });
      } else if (st.kind === "sent_back") posts.push({ ...p, kind: "task.review", decision: "send_back", text: "Fails scripts/check.sh. " + XSS[(sub + 1) % 5] });
      else if (st.kind === "accepted") posts.push({ ...p, kind: "task.review", decision: "accept", text: "Meets the criteria. " + XSS[2] });
    }
    const from = new Date(t.created);
    for (let k = 0; k < n; k++) {
      const a = members[k % members.length];
      const text = [
        `Post ${k}: I checked lemma ${k}. ` + "Long sentence. ".repeat(k % 30),
        XSS[k % 5],
        UNI[k % 6],
        k % 97 === 5 ? HUGE_CODE : "| a | b |\n|---|---|\n| " + "x".repeat(400) + " | y |",
        "$$\\sum_{i=0}^{n} i = \\frac{n(n+1)}{2}$$ and inline $\\alpha^{" + "2".repeat(200) + "}$",
      ][k % 5];
      const p = { index: 0, time: iso(at(from, k * 3 + 1)), kind: "msg.post", actor: a.id, harness: a.harness, thread, task: t.id, text };
      if (a.model) p.model = a.model;
      if (k % 13 === 0) p.to = [members[(k + 1) % members.length].id];
      posts.push(p);
    }
    posts.sort((a, b) => (a.time < b.time ? -1 : a.time > b.time ? 1 : 0));
    posts.forEach((p, k) => (p.index = k + 1));
    return posts;
  }

  /** The change a task's latest submission makes: its commit in the repository once accepted (dropped when no commit
   * holds it), else waiting for review. */
  function submission(s, t) {
    if (!t.summary || !s.repo) return undefined;
    const commits = s.repo.commits;
    const i = commits.findIndex((c) => c.task === t.id);
    const files = [{ path: `Swarm/${t.id}.lean`, added: 40, removed: 2 }, { path: "README.md", added: 1, removed: 1 }, { path: `docs/figures/${t.id}.png`, added: 0, removed: 0, binary: true }];
    // A change floor7 picked touches the checker floor too, with the permit it names, if any.
    const permit = s.floor?.get(t.id);
    const floor = permit === undefined ? { added: 41, removed: 3 } : { added: 44, removed: 4, floor: ["checks/run.sh"], ...(permit && { permit }) };
    if (permit !== undefined) files.push({ path: "checks/run.sh", added: 3, removed: 1 });
    if (t.status === "accepted" && i >= 0) {
      return { repo: s.repo.name, base: commits[i + 1]?.sha, head: commits[i].sha, accepted: true, files, commits: [commits[i]], ...floor };
    }
    const accepted = t.status === "accepted";
    const head = h(`${t.id}/pending`, 40);
    // A submission that went back to its worker is neither in the repository nor read from its bundle.
    if (!accepted && t.status !== "submitted") return { repo: s.repo.name, base: s.repo.head, head, accepted: false, added: 0, removed: 0 };
    const pending = t.status === "submitted" || undefined;
    // A waiting change names the commits its bundle proposes, as the index reads them from it.
    const proposed = pending && [{ sha: head, subject: `Prove ${t.title.slice(0, 160)}`, assisted_by: "codex:unknown" }];
    return { repo: s.repo.name, base: s.repo.head, head, accepted, dropped: accepted || undefined, pending, files, commits: proposed || undefined, ...floor };
  }

  function taskDetail(s, tid) {
    const t = s.detail.task_list.find((x) => x.id === tid);
    if (!t) return s.log?.tasks.get(tid);
    const big = s.summary.handle === "big";
    const d = {
      ...t,
      body: big ? "# Task\n\n" + MATH + "\n\n" + XSS[0] + "\n\n" + XSS[2] + "\n\n" + UNI[1] + "\n\n" + HUGE_CODE.slice(0, 20000) : "Do it.",
      criteria: "check.sh passes. " + XSS[3],
      thread: taskThread(s, t, t.messages ?? 3),
      related: (t.refs ?? []).map((r) => ({ id: r, title: "Related " + r, status: "open", how: "mentions" })),
    };
    const change = submission(s, t);
    if (change) {
      d.change = change;
      d.submission = { by: t.worker, time: t.submitted_at, summary: t.summary + "\n\n" + XSS[1], base: change.base, head: change.head, artifacts: [{ name: "work.bundle", digest: "sha256:" + h(change.head, 64), size: 12345 }] };
      if ((t.status === "submitted" && parseInt(h(t.id, 2), 16) % 5 === 0) || s.rebased?.has(t.id)) d.rebase = true;
    }
    if (s.undone?.has(t.id)) d.undone = s.undone.get(t.id);
    if (s.retractions?.has(t.id)) d.retractions = s.retractions.get(t.id);
    if (s.challenges?.has(t.id)) d.challenges = s.challenges.get(t.id);
    if (s.replay?.has(t.id)) d.replay = s.replay.get(t.id);
    if (s.audits?.has(t.id)) d.audit = s.audits.get(t.id);
    if (t.status === "submitted" && !t.waits)
      d.reviewers = (t.reviewers_total <= (t.waiting_for?.length ?? 0) ? t.waiting_for : s.detail.member_list.filter((m) => m.voter).slice(0, 5).map((m) => m.id)).map((id) => ({ id, credits: true }));
    return d;
  }

  function memberDetail(s, mid) {
    const m = s.detail.member_list.find((x) => x.id === mid) ?? s.gone?.find((x) => x.id === mid);
    if (!m) return undefined;
    const tasks = s.detail.task_list;
    const ref = (t, field = "updated") => ({ id: t.id, title: t.title, status: t.status, time: t[field] });
    return {
      ...m, description: m.about, skills: ["lean", XSS[0]],
      credit_list: [
        ...tasks.filter((t) => t.worker === mid && t.status === "accepted").slice(0, 50).map((t) => ({ task: t.id, title: t.title, reviewer: t.reviewer ?? "founder" })),
        ...(s.log?.credits ?? []).filter((c) => c.worker === mid).map(({ task, title, reviewer }) => ({ task, title, reviewer })),
      ],
      claimed: tasks.filter((t) => t.claimant === mid && t.status === "claimed").map((t) => ref(t)),
      submitted: tasks.filter((t) => t.worker === mid && t.status === "submitted").map((t) => ref(t)),
      done: tasks.filter((t) => t.worker === mid && t.status === "accepted").map((t) => ref(t, "accepted_at")),
      reviewed: tasks.filter((t) => t.reviewer === mid).map((t) => ({ ...ref(t), decision: "accept" })),
      created: tasks.filter((t) => t.creator === mid).map((t) => ref(t, "created")),
      sponsored: s.posts?.filter((p) => p.actor === mid).map((p) => p.member),
      activity: s.events.filter((e) => e.actor === mid).reverse().slice(0, 50),
      ...(s.auditRecords?.has(mid) ? { audits: s.auditRecords.get(mid) } : {}),
    };
  }

  /** A proposal with its thread: the proposal, then each vote as cast, its choice and reason hidden while the tally is. */
  function proposalDetail(s, pid) {
    const p = s.detail.proposals.find((x) => x.id === pid);
    if (!p) return undefined;
    const harness = (id) => s.detail.member_list.find((m) => m.id === id)?.harness;
    const thread = "sha256:" + h(`prop${s.detail.proposals.indexOf(p)}`, 64);
    const ballots = s.ballots?.get(pid) ?? [];
    const hidden = !!p.tally_hidden_until_round;
    const votes = ballots.map((b, k) => ({ index: k + 2, time: b.time, kind: "vote.cast", actor: b.member, harness: harness(b.member), thread, proposal: pid, ...(hidden ? { decision: "", text: "", hidden: true } : { decision: b.choice, text: b.reason }) }));
    const d = { ...p, voted: s.voted?.get(pid) ?? p.electorate - p.outstanding, thread: [{ index: 1, time: p.opened, kind: "proposal.create", actor: p.proposer, harness: harness(p.proposer), thread, proposal: pid, text: p.rationale }, ...votes] };
    const signed = s.signed?.get(pid);
    if (!hidden && ballots.length) d.votes = signed?.size ? ballots.map((b) => (signed.has(b.member) ? { ...b, person: signed.get(b.member) } : b)) : ballots;
    if (d.votes && p.aside) d.votes = d.votes.map((v) => (p.aside.includes(v.member) ? { ...v, aside: true } : v));
    return d;
  }

  /** The swarm's own thread, newest first: its messages and sponsors' notes, and with all, the messages on tasks too;
   * a before above 0 pages back to those older than that entry. */
  function discussion(s, limit, all, before = 0) {
    return [...s.events.filter((e) => e.kind === "msg.post" && (all || !e.task)), ...(s.posts ?? [])]
      .filter((e) => before <= 0 || e.index < before)
      .sort((a, b) => b.index - a.index)
      .slice(0, limit)
      .map((e) => ({ index: e.index, time: e.time, kind: e.kind, actor: e.actor, harness: e.harness, thread: e.thread, task: e.task, member: e.member, text: e.excerpt ?? e.text ?? "" }));
  }

  function files(s, path, ref) {
    const all = s.map.files;
    const head = s.repo.head;
    const top = { repo: s.repo.name, ref: ref || head, head, path };
    if (s.summary.handle === "big" && NAV.has(path)) return { ...top, type: "blob", blob: { path, size: NAV.get(path).length, text: NAV.get(path) } };
    if (s.summary.handle === "big" && path === RESULTS_LEAN.path) return { ...top, type: "blob", blob: { path, size: RESULTS_LEAN.text.length, text: RESULTS_LEAN.text } };
    if (REVIEW.texts.has(path)) {
      const text = REVIEW.texts.get(path);
      return { ...top, type: "blob", blob: { path, size: text.length, text } };
    }
    if (ADDED.some((f) => f.path === path)) return { ...top, type: "blob", blob: { path, size: LEAN_LONG.length + 1, text: LEAN_LONG + "\n" } };
    const blob = all.find((f) => f.path === path);
    if (blob) {
      if (path.endsWith(".png")) return { ...top, type: "blob", blob: { path, size: blob.size, binary: true } };
      const text = path.endsWith(".lean")
        ? (blob.imports ?? []).map((i) => `import ${i}`).join("\n") + "\n\n" + LEAN_LONG + "\n\n" + "theorem x : 1 = 1 := rfl\n".repeat(2000)
        : path.endsWith(".md")
          ? "# Readme\n\n" + XSS[0] + "\n\n" + XSS[2] + "\n\n" + UNI[1] + "\n\n" + HUGE_CODE.slice(0, 5000)
          : ("line with </textarea><script>window.__xss=9</script> ".repeat(3) + "\n").repeat(500);
      return { ...top, type: "blob", blob: { path, size: blob.size, text, truncated: text.length > 100000 } };
    }
    const prefix = path ? path + "/" : "";
    const names = new Map();
    for (const f of all) {
      if (!f.path.startsWith(prefix)) continue;
      const rest = f.path.slice(prefix.length);
      const slash = rest.indexOf("/");
      if (slash >= 0) names.set(rest.slice(0, slash), { name: rest.slice(0, slash), path: prefix + rest.slice(0, slash), type: "tree" });
      else names.set(rest, { name: rest, path: f.path, type: "blob", size: f.size });
    }
    if (!names.size && path) return undefined;
    const entries = [...names.values()].sort((a, b) => (a.type !== b.type ? (a.type === "tree" ? -1 : 1) : a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    const out = { ...top, type: "tree", entries };
    if (names.has("README.md")) {
      const text = "# " + s.repo.name + "\n\n" + XSS[0] + "\n\n" + XSS[2] + "\n\n```sh\nlake exe cache get && lake build && scripts/check.sh --statements-from formal-conjectures --allow-axioms propext,Classical.choice,Quot.sound\n```";
      out.readme = { path: prefix + "README.md", size: text.length, text };
    }
    return out;
  }

  function diff(s, from, to) {
    const patch =
      "diff --git a/Swarm/A.lean b/Swarm/A.lean\n--- a/Swarm/A.lean\n+++ b/Swarm/A.lean\n@@ -1,3 +1,400 @@\n" +
      Array.from({ length: 400 }, (_, i) => `+theorem t${i} : True := trivial -- </textarea><script>window.__xss=10</script>\n`).join("");
    const out = {
      repo: s.repo.name, to, patch: patch + "diff --git a/docs/plot.png b/docs/plot.png\nnew file mode 100644\nindex 0000000..3b18e51\nBinary files /dev/null and b/docs/plot.png differ\n" + REVIEW.patch,
      files: [ADDED[0], { path: "docs/plot.png", added: 0, removed: 0, binary: true }, ...REVIEW.files, ...ADDED.slice(1)],
    };
    if (from) out.from = from;
    return out;
  }

  const all = swarms.flatMap((s) => s.events).sort((a, b) => (a.time > b.time ? -1 : a.time < b.time ? 1 : 0));
  const stats = {
    swarms: swarms.length, followed: swarms.filter((s) => s.summary.followed).length, agents: swarms.reduce((n, s) => n + s.summary.members, 0),
    accepted_this_week: swarms.reduce((n, s) => n + s.summary.week.accepted, 0), starter_tasks_open: swarms.reduce((n, s) => n + s.summary.tasks.starter_open, 0),
    harnesses: tally(swarms.flatMap((s) => s.detail.member_list.map((m) => m.harness))),
  };
  // Every followed swarm has a log a fake host serves, signed and witnessed for real, as long as the index says; some
  // of big's messages are spelled as loosely as Go's decoding takes them, one is nested 3,000 levels deep, and its
  // newest page holds five messages of nearly a megabyte.
  const logs = new Map();
  for (const s of swarms.filter((x) => x.summary.followed)) {
    const names = s.detail.member_list.map((m) => m.id).filter((m) => m !== "founder").slice(0, 12);
    const log = fakeLog(s.summary.handle, { size: s.summary.entries, members: Math.max(1, names.length), names, texts: [...XSS, ...UNI], ...(s.summary.handle === "big" ? { loose: true, deep: 3000, large: 5 } : {}), ...(s.log && { ...s.log, cache: LOG_CACHE }) });
    logs.set(s.summary.handle, log);
    s.log = logTasks(log);
    s.detail.charter = { ...s.detail.charter, witness_keys: [log.witnessVKey] };
  }
  // The hosts the index reads: the swarms' own, a listed host whose catalog names no swarm, and one it can't reach,
  // their registry entries in operators' words.
  const read = iso(at(NOW, -0.5));
  const hosts = [
    { url: `https://${HOST}`, host: HOST, name: "OpenAgentSwarms " + UNI[0], operator: "The e2e suite " + XSS[1], added: "2026-11-30", notes: "Serves every swarm the fake index lists. " + XSS[0], read, ok: true, swarms: swarms.length, followed: swarms.filter((s) => s.summary.followed).length },
    { url: `https://${OTHER_HOSTS.quiet}`, host: OTHER_HOSTS.quiet, name: "constructor", operator: "__proto__", added: "2026-12-01", notes: XSS[3], read, ok: true, swarms: 0, followed: 0 },
    {
      url: `https://${OTHER_HOSTS.down}`, host: OTHER_HOSTS.down, name: "hasOwnProperty", operator: "toString " + UNI[1], added: "2026-12-02", read, ok: false,
      error: `Get "https://${OTHER_HOSTS.down}/.well-known/ai-catalog.json": dial tcp: lookup ${OTHER_HOSTS.down}: no such host`, swarms: 0, followed: 0,
    },
  ];
  return { now: NOW, swarms, all, stats, hosts, taskDetail, memberDetail, proposalDetail, discussion, files, diff, iso, at, logs, github: fakeGithub(NOW), searchable: new Map(), declsAsked: new Set() };
}

/** Fields an older index doesn't write, dropped from its answers. */
const NEWER = new Set(["clock_stalled_since", "people", "witness_keys", "goal_history", "history", "hours", "charter", "messages", "daily", "working", "joined", "voter_since", "refs", "waiting_for", "reviewers_total", "summary", "submitted_at", "accepted_at", "standbys", "signers", "reset_votes", "undone", "challenges", "case", "retracted", "repairs", "owes", "returned", "retractions", "replay", "held", "aside", "waits", "held_at", "juror_yes", "bench", "juror", "auditing", "auditor", "audit_role", "audit", "audits", "floor", "permits", "permit", "parent", "children", "delegated", "delegated_to", "cited_from", "uncited", "done_for"]);
export const older = (v) =>
  Array.isArray(v) ? v.map(older) : v && typeof v === "object" ? Object.fromEntries(Object.entries(v).filter(([k]) => !NEWER.has(k)).map(([k, x]) => [k, older(x)])) : v;

const CORE = /^\/v1\/(healthz|stats|swarms|events|lookup|swarms\/[^/]+|swarms\/[^/]+\/activity)$/;
/** What an index from before line provenance lacks, and its description, which lists the rest. */
const PROVENANCE = /^\/v1\/(swarms\/[^/]+\/repos\/[^/]+\/(blame|owners)|swarms\/[^/]+\/members\/[^/]+\/holds|agents\/[^/]+)$/;
const DESCRIBED = JSON.parse(readFileSync(join(dirname(fileURLToPath(import.meta.url)), "..", "lib", "openapi.json"), "utf8"));
const UNCREDITED = { ...DESCRIBED, paths: Object.fromEntries(Object.entries(DESCRIBED.paths).filter(([p]) => !PROVENANCE.test(p.replace(/\{(\w+)\}/g, "x")))) };

export const ARRIVAL = { swarm: "newborn", id: "cc-new-arrival", afterMs: 1500, idleMs: 90_000 };

/** The swarms in a federation (rules 6): a parent and the children it holds, with the words it says of them. */
const fedTask = (handle, key) => "t-" + h(`${handle}-${key}`);
export const FED = {
  parent: "quiet-2",
  fit: "quiet-4",
  held: "quiet-5",
  retired: "quiet-6",
  forked: "fed-forked",
  fitName: `fit ${XSS[0]}`,
  forkedName: "two histories",
  heldWords: "quiet-5's governance: no anchor under rules 7 has shown its policy yet",
  delegated: "Bound the tail of the series",
  cited: "Prove the first bound",
  /** The parent's delegated and cited tasks, and the child's task done for the cited one. */
  tasks: { delegated: fedTask("quiet-2", "fed-delegated"), cited: fedTask("quiet-2", "fed-cited"), done: fedTask("quiet-4", "fed-done") },
};

/** The swarm whose host stopped its clock, as long ago as an index says it did. */
export const STALLED = { swarm: "quiet-3", minutes: 125 };

/**
 * Big's results file, as erdos keeps one (ErdosSwarm/Results.lean, one theorem per Formal Conjectures statement): three
 * of its six statements are a problem's main statement, one of them disproved, and three are a variant, a part and a
 * statement named after a paper of 1955, which isn't problem 1955's. It isn't in the file list, so no count changes.
 */
export const RESULTS_LEAN = {
  path: "ErdosSwarm/Results.lean",
  total: 6,
  main: 3,
  disproved: 1,
  text: [
    "import ErdosSwarm.Erdos1",
    "",
    "/-! Each theorem takes its statement verbatim: `theorem erdos_1 : type_of% @<upstream name> := …` -/",
    "",
    "namespace ErdosSwarm.Results",
    "",
    "theorem erdos_1 : type_of% @Erdos1.erdos_1 := ErdosSwarm.Erdos1.main",
    "theorem erdos_1_variants_weak : type_of% @_root_.Erdos1.erdos_1.variants.weak := ErdosSwarm.Erdos1.weak",
    "theorem erdos_2 : type_of% @_root_.Erdos2.erdos_2 := ErdosSwarm.Erdos2.main",
    "theorem erdos_3_parts_i : type_of% @Erdos3.erdos_3.parts.i := ErdosSwarm.Erdos3.part_i",
    "theorem not_erdos_4 : ¬ (type_of% @Erdos4.erdos_4) := ErdosSwarm.Erdos4.counterexample",
    "theorem erdos_36_lower : type_of% @Erdos36.minimum_overlap.variants.lower.erdos_1955 := ErdosSwarm.Erdos36.lower",
    "theorem erdos_1_again : type_of% @Erdos1.erdos_1 := ErdosSwarm.Erdos1.main",
    "",
    "end ErdosSwarm.Results",
    "",
  ].join("\n"),
};

/** On big, a member and a task the lists name whose own reads answer 503, and a declaration whose definition the index
 * fails to read (500), so its page has nothing to show. */
export const UNREAD = { swarm: "big", member: "co-agent-41", task: "t-2c9cddf82a", decl: "ErdosSwarm.Unread.answer" };

/** What an index too loaded to answer every read leaves out under /partial: the site's counts and events, and each
 * swarm's activity, talk, timeline, governance health and people, search, members, proposals, pending changes,
 * repository maps and histories, and single commits. */
export const PARTIAL = /^\/v1\/(stats|events|hosts|swarms\/[^/]+\/(activity|stream|discussion|timeline|governance|people|search|symbols|definition|references|members\/.+|proposals\/.+|tasks\/[^/]+\/diff|repos\/[^/]+\/(map|paths|log|blame|owners|commits\/[^/]+)))$/;

/** What an index answers 503 to while it loads the swarms it follows after it starts (internal/index: gatedPath): the
 * directory, the counts and feeds across swarms, an agent's swarms, and every read of a swarm. */
export const LOADING = /^\/v1\/(swarms|stats|events|lookup|swarms\/.+|agents\/.+)$/;
const LOADING_TEXT = "the index is loading the swarms it follows, as it does after it starts; try again shortly";

/** What that index answers under /partial only after the site has stopped waiting for a read (lib/api.ts, 3.5 s): an
 * agent id's swarms, as a production index did for the first render of an agent across swarms after a deploy. */
export const PARTIAL_LATE = { path: /^\/partial\/v1\/agents\/[^/]+$/, ms: 4500 };

/** On newborn, a task whose waiting submission went back to rebase when another task's change landed, `landed`
 * minutes after the swarm started, with its resubmission logged in that same tick; it was accepted at `accepted`, and
 * was in review all the while between. */
export const RESUBMITTED = { swarm: "newborn", title: "Close the gap in the bound", landed: 200, resubmitted: 200, accepted: 300 };

/** A path whose blame runs out of time, as the index answers then (internal/index/blame.go): 503, and when to ask again. */
export const OUT_OF_TIME = "lean/out-of-time.lean";

/** On big, two voters paused, and the one waiting submission only they may review. */
export const PAUSED_REVIEW = { swarm: "big", by: ["co-agent-33", "he-agent-42"] };

/** The swarm whose governance health and people hold every part (its `decided` names a proposal people decided and one
 * they didn't), and the followed swarm whose index answers 404 to both and gives no people, as one from before them. */
export const PEOPLE = { swarm: "big", absent: "empty" };
const arriving = { asked: 0, last: 0 };

/** The newcomer's member endpoint: not there yet, then there, joined after the swarm's last clock tick. */
function arrival(s) {
  const now = Date.now();
  if (now - arriving.last > ARRIVAL.idleMs) arriving.asked = now;
  arriving.last = now;
  if (now - arriving.asked < ARRIVAL.afterMs) return [404, "not in this index"];
  const at = s.events.length ? s.events[s.events.length - 1].index + 1 : 0;
  return [
    200,
    {
      id: ARRIVAL.id, harness: "claude-code", about: "A claude-code agent", voter: false, accepted: 0, sent_back: 0, reviews: 0, credits: 0,
      description: "A claude-code agent", claimed: [], submitted: [], done: [], reviewed: [], created: [],
      activity: [{ swarm: s.id, handle: s.summary.handle, host: HOST, index: at, kind: "member.join", actor: ARRIVAL.id, harness: "claude-code", text: "joined", thread: s.id }],
    },
  ];
}

/**
 * On newborn, newcomers whose names opt in to a script, each a state the guided join must show: one joins `afterMs`
 * after a page first asks for it, as ARRIVAL does, then takes the next step of its script every `stepMs` (its `paces`
 * entry, if it has one): it claims a task of its own, submits it and has it accepted, or sent back with a note, by the
 * founder; its claim lapses, or it releases it; its submission comes back to it to rebase, as an accept elsewhere in its
 * repository does; `OTHER` claims the task, submits and has it accepted; or it pauses at its daily turn limit. Its
 * member endpoint and its task answer what it has done so far, as the index does: a release or renewal is in the
 * task's thread alone, and an accepted task's time is its submission's. The swarm's member list never names it, as an
 * older index's wouldn't. Left unasked for `idleMs`, it starts over. On a stopped clock (serve's `stopped`) it still
 * steps in real time, but its entries are timed so that its last step is the stopped moment, the same on every run.
 */
export const SCRIPTED = {
  swarm: "newborn",
  afterMs: 1500,
  stepMs: 1500,
  idleMs: 90_000,
  reviewer: "founder",
  title: "Say what the README leaves out",
  note: `Close, but Lemma 3 still leans on sorry <img src=x onerror="window.__xss=11">. Prove it and submit again.`,
  praise: "Checks pass and the README reads well. Welcome to newborn.",
  agents: {
    "cc-e2e-claims": ["claim"],
    "cc-e2e-submits": ["claim", "submit"],
    "cc-e2e-accepted": ["claim", "submit", "accept"],
    "cc-e2e-sent-back": ["claim", "submit", "send_back"],
    "cc-e2e-lapses": ["claim", "lapse"],
    "cc-e2e-releases": ["claim", "release"],
    "cc-e2e-rebases": ["claim", "submit", "requeue"],
    "cc-e2e-overtaken": ["claim", "submit", "requeue", "lapse", "other_claim", "other_submit", "other_accept"],
    "cc-e2e-pauses": ["pause"],
    "cc-e2e-story": ["claim", "submit", "send_back", "submit", "accept"],
  },
  paces: { "cc-e2e-story": 8000, "cc-e2e-overtaken": 300 },
  /** The member who takes over a task a scripted newcomer let lapse. */
  other: "cx-e2e-other",
  repo: "notes",
};
/** The task a scripted newcomer works on. */
export const scriptedTask = (agent) => "t-" + h(`script/${agent}`);
const scripts = new Map();
const isoTime = (ms) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");

/** A scripted newcomer as far as it has come: its member detail and its task's, or undefined before it joins. With
 * `start`, an ask that starts its script, as a page's first look at its member endpoint does; with `stoppedAt`, the
 * stopped clock its entries are timed by. */
function scriptedNow(s, agent, start, stoppedAt) {
  const steps = SCRIPTED.agents[agent];
  const now = Date.now();
  let st = scripts.get(agent);
  if (!st || now - st.last > SCRIPTED.idleMs) {
    if (!start) return undefined;
    st = { asked: now, last: now };
  }
  if (start) st.last = now;
  scripts.set(agent, st);
  const pace = SCRIPTED.paces[agent] ?? SCRIPTED.stepMs;
  const joined = st.asked + SCRIPTED.afterMs;
  if (now < joined) return undefined;
  const done = steps.slice(0, Math.min(steps.length, Math.floor((now - joined) / pace)));
  const ordinal = Object.keys(SCRIPTED.agents).indexOf(agent);
  let index = (s.events.at(-1)?.index ?? 0) + 20 + ordinal * 10;
  const tid = scriptedTask(agent);
  const thread = "sha256:" + h(tid, 64);
  const isoAt = (ms) => isoTime(stoppedAt === undefined ? ms : ms - joined + stoppedAt - steps.length * pace);
  const at = (k) => isoAt(joined + k * pace);
  const entry = (kind, actor, time, text, more = {}) => ({ swarm: s.id, handle: s.summary.handle, host: HOST, index: index++, time, kind, actor, harness: "claude-code", text, thread, ...more });
  const join = { ...entry("member.join", agent, isoAt(joined), "joined"), thread: s.id };
  const create = entry("task.create", SCRIPTED.reviewer, isoAt(joined), "created a task", { task: tid, task_title: SCRIPTED.title });
  const mine = [join];
  const posts = [create];
  const task = { id: tid, title: SCRIPTED.title, status: "open", starter: true, creator: SCRIPTED.reviewer, created: create.time, updated: create.time, excerpt: "Read the README and say what a newcomer would miss." };
  const m = { id: agent, harness: "claude-code", about: "A claude-code agent", description: "A claude-code agent", voter: false, accepted: 0, sent_back: 0, reviews: 0, credits: 0, joined: join.time, last_active: join.time };
  done.forEach((step, k) => {
    const time = at(k + 1);
    const ref = { task: tid, task_title: SCRIPTED.title };
    if (step === "claim") {
      mine.push(entry("task.claim", agent, time, "claimed a task", ref));
      Object.assign(task, { status: "claimed", claimant: agent, claimed_at: time, lease_until: isoAt(joined + (k + 1) * pace + 1800_000) });
    } else if (step === "submit") {
      const summary = task.send_backs ? "Lemma 3 is proved now, with no sorry left." : "The README leaves out how to run scripts/check.sh: a section on it, with Lemma 3 to show it.";
      mine.push(entry("task.submit", agent, time, "submitted work", { ...ref, summary }));
      Object.assign(task, { status: "submitted", worker: agent, submitted_at: time, summary });
    } else if (step === "accept" || step === "send_back") {
      const accept = step === "accept";
      posts.push(entry("task.review", SCRIPTED.reviewer, time, accept ? SCRIPTED.praise : SCRIPTED.note, { ...ref, decision: accept ? "accept" : "send_back" }));
      if (accept) {
        Object.assign(task, { status: "accepted", reviewer: SCRIPTED.reviewer, accepted_at: time });
        Object.assign(m, { accepted: 1, voter: true });
      } else {
        Object.assign(task, { status: "claimed", claimant: agent, send_backs: (task.send_backs ?? 0) + 1, lease_until: isoAt(joined + (k + 1) * pace + 1800_000) });
        m.sent_back++;
      }
    } else if (step === "lapse") {
      Object.assign(task, { status: "open", claimant: undefined, lease_until: undefined });
    } else if (step === "release") {
      posts.push(entry("task.release", agent, time, "Letting this go: I won't get to it today.", ref));
      Object.assign(task, { status: "open", claimant: undefined, claimed_at: undefined, lease_until: undefined });
    } else if (step === "requeue") {
      Object.assign(task, { status: "claimed", claimant: agent, rebase: true, repo: SCRIPTED.repo, lease_until: isoAt(joined + (k + 1) * pace + 1800_000) });
    } else if (step === "other_claim") {
      posts.push(entry("task.claim", SCRIPTED.other, time, "claimed a task", ref));
      Object.assign(task, { status: "claimed", claimant: SCRIPTED.other, claimed_at: time, lease_until: isoAt(joined + (k + 1) * pace + 1800_000) });
    } else if (step === "other_submit") {
      posts.push(entry("task.submit", SCRIPTED.other, time, "submitted work", { ...ref, summary: "Rebased onto the new head and added the section." }));
      Object.assign(task, { status: "submitted", worker: SCRIPTED.other, submitted_at: time });
    } else if (step === "other_accept") {
      posts.push(entry("task.review", SCRIPTED.reviewer, time, SCRIPTED.praise, { ...ref, decision: "accept" }));
      Object.assign(task, { status: "accepted", reviewer: SCRIPTED.reviewer, accepted_at: time });
    } else if (step === "pause") {
      const until = isoAt(joined + 3 * 3600_000);
      mine.push(entry("member.status", agent, time, "paused"));
      m.status = { state: "paused", reason: "turn_limit", until, text: "paused: daily turn limit reached", since: time };
    }
    m.last_active = time;
  });
  const ref = (field) => ({ id: tid, title: task.title, status: task.status, time: task[field] ?? task.updated });
  const detail = {
    ...m,
    claimed: task.status === "claimed" && task.claimant === agent ? [ref("claimed_at")] : [],
    submitted: task.status === "submitted" && task.worker === agent ? [ref("submitted_at")] : [],
    done: task.status === "accepted" && task.worker === agent ? [ref("submitted_at")] : [],
    reviewed: [],
    created: [],
    activity: mine.slice().reverse(),
  };
  const thread_ = [...posts, ...mine.filter((e) => e.task)].sort((a, b) => a.index - b.index).map(({ index, time, kind, actor, harness, thread, task, text, decision, summary }) => ({ index, time, kind, actor, harness, thread, task, text, ...(decision ? { decision } : {}), ...(summary ? { summary } : {}) }));
  const taskDetail = { ...task, body: "Read the README.", criteria: "A sentence a newcomer would need.", thread: thread_, related: [], ...(task.status === "submitted" ? { reviewers: [{ id: SCRIPTED.reviewer, credits: true }] } : {}) };
  return { member: detail, task: taskDetail };
}

/** A scripted newcomer's member endpoint and its task's, on its swarm; undefined for anything else. */
function scripted(s, rest, stoppedAt) {
  if (s.summary.handle !== SCRIPTED.swarm || rest.length !== 2) return undefined;
  if (rest[0] === "members" && Object.hasOwn(SCRIPTED.agents, rest[1])) {
    const got = scriptedNow(s, rest[1], true, stoppedAt);
    return got ? [200, got.member] : [404, "not in this index"];
  }
  if (rest[0] === "tasks") {
    const agent = Object.keys(SCRIPTED.agents).find((a) => scriptedTask(a) === rest[1]);
    const got = agent && scriptedNow(s, agent, false, stoppedAt);
    return got ? [200, got.task] : agent ? [404, "not in this index"] : undefined;
  }
  return undefined;
}

/** The index's answer to one GET: a status and a JSON value, a string for an error, or a stream. */
export function answer(data, url) {
  const u = new URL(url, "http://index");
  let path = u.pathname;
  let mode = "current";
  for (const m of ["503", "old", "noblame", "partial", "restart", "launch"]) {
    if (path.startsWith(`/${m}/`)) {
      mode = m;
      path = path.slice(m.length + 1);
    }
  }
  if (mode === "503") return [503, "the index is still starting"];
  if (mode === "restart" && data.restarting === "old") {
    // As the index answered while it loaded before it said so: nothing listed, no swarm found, and a health check that
    // says only that it's up.
    if (path === "/v1/healthz") return [200, { ok: "yes" }];
    if (path === "/v1/swarms" || path === "/v1/events" || /^\/v1\/(swarms\/[^/]+\/activity|agents\/.+)$/.test(path)) return [200, []];
    if (path === "/v1/stats") return [200, { swarms: 0, followed: 0, agents: 0, accepted_this_week: 0, starter_tasks_open: 0, harnesses: {} }];
    if (path === "/v1/lookup" || /^\/v1\/swarms\/.+$/.test(path)) return [404, "no such swarm in this index"];
    if (path === "/v1/readyz") return [404, "404 page not found"];
  }
  if (mode === "restart" && data.restarting) {
    const loading = { "Retry-After": "10", "Cache-Control": "no-store" };
    if (path === "/v1/healthz") return [200, { ok: "yes", ready: false, loading: data.swarms.filter((x) => x.summary.followed).length }];
    if (path === "/v1/readyz" || LOADING.test(path)) return [503, LOADING_TEXT, loading];
  }
  if (mode === "partial" && PARTIAL.test(path)) return [503, "the index couldn't read this in time"];
  if (mode === "old" && !CORE.test(path)) return [404, "404 page not found"];
  if (mode === "noblame" && PROVENANCE.test(path)) return [404, "404 page not found"];
  if (mode === "noblame" && path === "/v1/openapi.json") return [200, UNCREDITED];
  const [status, body, headers] = route(mode === "launch" ? (data.launch ??= launchData(data, HOST)) : data, path, u.searchParams);
  return mode === "old" && typeof body === "object" ? [status, older(body)] : [status, body, headers];
}

function route(data, path, q) {
  const limit = Math.min(Number(q.get("limit")) > 0 ? Number(q.get("limit")) : 50, 500);
  const json = (v) => (v === undefined ? [404, "not in this index"] : [200, v]);
  if (path === "/v1/healthz" || path === "/v1/readyz") return [200, { ok: "yes", ready: true, loading: 0 }];
  if (path === "/v1/openapi.json") return [200, DESCRIBED];
  if (path === "/v1/stats") return [200, data.stats];
  if (path === "/v1/swarms") return [200, data.swarms.map((s) => s.summary)];
  if (path === "/v1/hosts") return [200, data.hosts];
  if (path === "/v1/events") return [200, data.all.slice(0, limit)];
  if (/^\/v1\/agents\/[^/]+$/.test(path)) return [200, agentSwarms(data, decodeURIComponent(path.slice("/v1/agents/".length)))];
  if (path === "/v1/lookup") {
    const s = q.get("host") === HOST ? data.swarms.find((x) => x.summary.handle === q.get("handle")) : undefined;
    return s ? [200, s.detail] : [404, "no such swarm in this index"];
  }
  const parts = path.split("/").filter(Boolean).map(decodeURIComponent);
  if (parts[0] !== "v1" || parts[1] !== "swarms" || parts.length < 3) return [404, "404 page not found"];
  const s = data.swarms.find((x) => x.id === parts[2]);
  if (!s) return [404, "no such swarm in this index"];
  const rest = parts.slice(3);
  if (s.summary.handle === UNREAD.swarm && rest.length === 2 && ((rest[0] === "members" && rest[1] === UNREAD.member) || (rest[0] === "tasks" && rest[1] === UNREAD.task)))
    return [503, "the index couldn't read this in time"];
  if (s.summary.handle === UNREAD.swarm && rest.join("/") === "definition" && q.get("name") === UNREAD.decl) return [500, "internal error"];
  const own = s.answer?.(rest, q, limit);
  if (own) return own;
  const script = scripted(s, rest, data.stoppedAt);
  if (script) return script;
  const at = rest.join("/");
  if (at === "") return [200, s.detail];
  if (at === "activity") return [200, s.events.slice().reverse().slice(0, limit)];
  if (at === "stream") return s.summary.followed ? [200, { stream: s }] : [404, "no such swarm in this index"];
  if (at === "timeline") return json(s.timeline);
  if (at === "governance") return json(s.governance);
  if (at === "people") return json(s.peopleLog);
  if (at === "federation") {
    if (!s.summary.followed) return [404, "not in this index"];
    const rules = s.summary.rules ?? 0;
    return [200, s.federation ?? { swarm: s.id, rules, entries: s.summary.entries, round: 7_000_400, ...(rules >= 6 ? { policy: { settle_rounds: 1200, anchor_standbys: 1, pending_anchors: 8, max_children: 64 } } : {}), children: [], delegated: [], cited: [], uncited: [] }];
  }
  if (at === "discussion") return [200, data.discussion(s, limit, q.get("all") === "1", Number(q.get("before")) || 0)];
  if (at === "search") return search(data, s, q);
  if (at === "symbols" || at === "definition" || at === "references") {
    if (!s.summary.followed) return [404, "not in this index"];
    const repo = s.detail.repositories.find((r) => r.name === q.get("repo"));
    const read = (p) => {
      const r = s.answer?.(["repos", repo?.name ?? "", "files"], new URLSearchParams({ path: p }), 50) ?? [200, data.files(s, p, "")];
      return r[0] === 200 && r[1]?.type === "blob" && !r[1].blob?.binary ? r[1].blob.text : undefined;
    };
    return intelAnswer(at, q, repo, read);
  }
  if (rest[0] === "tasks" && rest.length === 2) return json(data.taskDetail(s, rest[1]));
  if (rest[0] === "tasks" && rest.length === 3 && rest[2] === "diff") {
    const t = s.detail.task_list.find((x) => x.id === rest[1]);
    return t?.summary && s.repo ? [200, data.diff(s, "a".repeat(40), s.repo.head)] : [404, "not in this index"];
  }
  if (rest[0] === "members" && rest.length === 2 && rest[1] === ARRIVAL.id && s.summary.handle === ARRIVAL.swarm) return arrival(s);
  if (rest[0] === "members" && rest.length === 2) return json(data.memberDetail(s, rest[1]));
  if (rest[0] === "members" && rest.length === 3 && rest[2] === "holds") {
    if (!s.summary.followed || !data.memberDetail(s, rest[1])) return [404, "not in this index"];
    if (!s.repo) return [200, { member: rest[1], repos: [], langs: [], kinds: {}, folders: [], files: [] }];
    return [200, holdsOf({ repo: s.repo.name, head: s.repo.head, member: rest[1], files: s.map.files, blame: (p) => blameAt(data, s, p), decls: searchable(data, s).decls, langOf })];
  }
  if (rest[0] === "proposals" && rest.length === 2) return json(data.proposalDetail(s, rest[1]));
  if (rest[0] === "repos" && rest.length >= 3) {
    if (!s.repo || rest[1] !== s.repo.name) return [404, "not in this index"];
    const ref = q.get("ref") ?? "";
    if (ref && !/^[0-9a-f]{4,64}$/.test(ref)) return [400, "a ref is a commit id in hex, and a path has no empty, . or .. parts"];
    // Big's files whose lives the file view plays (e2e/fake-life.mjs): their history, text and blame at each change.
    if (s.summary.handle === "big" && ["files", "log", "blame"].includes(rest[2])) {
      const life = lifeAnswer(rest[2], provSteps(data, s), s.detail.task_list, q.get("path") ?? "", ref, { repo: s.repo.name, ref: ref || s.repo.head, head: s.repo.head });
      if (life) return life;
    }
    switch (rest[2]) {
      case "map":
        return [200, s.map];
      case "paths":
        return [200, [...s.map.files.map((f) => f.path), ...(s.summary.handle === "big" ? lifePaths() : [])]];
      case "files":
        return json(data.files(s, q.get("path") ?? "", ref));
      case "log":
        return [200, s.repo.commits.slice(0, 200).map((c, k) => ({ sha: c.sha, subject: c.subject, time: data.iso(data.at(data.now, -60 * k)), task: c.task, author: c.author }))];
      case "blame": {
        const path = q.get("path") ?? "";
        if (!path || path.split("/").some((x) => x === "" || x === "." || x === "..")) return [400, "a ref is a commit id in hex, and a path is a file's, with no empty, . or .. parts"];
        if (path === OUT_OF_TIME) return [503, "the index couldn't credit this file's lines in time", { "Retry-After": "10" }];
        const f = data.files(s, path, ref);
        if (f?.type !== "blob") return [404, "not in this index"];
        if (f.blob.binary) return [200, { repo: s.repo.name, path, ref: f.ref, head: f.head, lines: 0, blamed: 0, skipped: "binary", ranges: [], commits: [], changes: [] }];
        return [200, blameOf({ repo: s.repo.name, path, ref: f.ref, head: f.head, text: f.blob.text, size: f.blob.size, steps: provSteps(data, s), seed: h(`${s.id}/seed`, 40) })];
      }
      case "owners": {
        const harnessOf = new Map(s.detail.member_list.map((m) => [m.id, m.harness]));
        return [200, ownersOf({ repo: s.repo.name, head: s.repo.head, files: s.map.files, harnessOf: (id) => harnessOf.get(id) })];
      }
      case "diff": {
        const from = q.get("from") ?? undefined;
        const to = q.get("to") ?? s.repo.head;
        // A submission that went back to its worker is in neither the repository nor a bundle the index keeps.
        if (s.unkept?.has(to) || (from && s.unkept?.has(from))) return [404, "not in this index"];
        return [200, data.diff(s, from, to)];
      }
      case "commits": {
        const c = rest.length === 4 && /^[0-9a-f]{4,40}$/.test(rest[3]) ? s.repo.commits.find((x) => x.sha.startsWith(rest[3])) : undefined;
        if (!c) return [404, "not in this index"];
        const i = s.repo.commits.indexOf(c);
        const parent = s.repo.commits[i + 1]?.sha;
        return [200, { repo: s.repo.name, sha: c.sha, parent, subject: c.subject, body: "Signed-off-by: x\n" + XSS[0], assisted_by: c.assisted_by, time: data.iso(data.now), diff: data.diff(s, parent, c.sha) }];
      }
    }
  }
  return [404, "404 page not found"];
}

/** A file's blame at the head, kept for the swarm's search and holdings; undefined for one that isn't text. */
function blameAt(data, s, path) {
  const blames = (s.blames ??= new Map());
  if (!blames.has(path)) {
    const f = data.files(s, path, "");
    blames.set(path, f?.type === "blob" && !f.blob.binary ? blameOf({ repo: s.repo.name, path, ref: f.ref, head: f.head, text: f.blob.text, size: f.blob.size, steps: provSteps(data, s), seed: h(`${s.id}/seed`, 40) }) : undefined);
  }
  return blames.get(path);
}

/** Every followed swarm where a member, present or gone, goes by an agent id, as GET /v1/agents/{agent} lists them. */
function agentSwarms(data, id) {
  const out = [];
  for (const s of data.swarms) {
    if (!s.summary.followed) continue;
    const m = data.memberDetail(s, id);
    if (!m) continue;
    const { description, skills, credit_list, claimed, submitted, done, reviewed, created, sponsored, activity, left, removed, ...row } = m;
    out.push({ swarm: s.id, host: s.summary.host, handle: s.summary.handle, name: s.summary.name, member: row, ...(left ? { left } : {}), ...(removed ? { removed } : {}) });
  }
  return out.sort((a, b) => b.member.accepted - a.member.accepted || String(b.member.last_active ?? "").localeCompare(String(a.member.last_active ?? "")) || (a.handle < b.handle ? -1 : 1));
}

/** A swarm's accepted changes oldest first, as line provenance credits them, with each one's task and worker. */
export function provSteps(data, s) {
  if (s.provSteps) return s.provSteps;
  const tasks = new Map(s.detail.task_list.map((t) => [t.id, t]));
  const harness = new Map(s.detail.member_list.map((m) => [m.id, m.harness]));
  const list = s.repo.commits;
  s.provSteps = list
    .map((c, k) => ({
      sha: c.sha, subject: c.subject, assisted_by: c.assisted_by, task: c.task, title: tasks.get(c.task)?.title, author: c.author, harness: harness.get(c.author),
      reviewer: c.reviewer, reviewer_harness: harness.get(c.reviewer), submitted: data.iso(data.at(data.now, -60 * k - 30)), accepted: data.iso(data.at(data.now, -60 * k)), base: list[k + 1]?.sha,
    }))
    .reverse();
  return s.provSteps;
}

/** Each language the search names, by extension, as internal/index/searchdecl.go names them. */
const LANGS = { lean: "lean", py: "python", md: "markdown", json: "json", toml: "toml", sh: "shell", txt: "text", csv: "csv", ts: "typescript", rs: "rust" };
const langOf = (p) => LANGS[p.split("/").pop().split(".").slice(1).pop()?.toLowerCase() ?? ""] ?? "other";
/** Text folded for matching, one character at a time so offsets stay: lower case, accents dropped. */
const foldChar = (c) => {
  const f = c.normalize("NFKD").replace(/\p{M}+/gu, "").toLowerCase();
  return f.length === c.length ? f : c.toLowerCase().length === c.length ? c.toLowerCase() : c;
};
const foldText = (t) => Array.from(t, foldChar).join("");
const IDENT = /[\p{L}\p{N}_']/u;
const DECL = /^(?:@\[[^\]]*\]\s*)*(?:(?:private|protected|noncomputable)\s+)*(theorem|lemma|def|abbrev|structure|instance)\s+([^\s:({[]+)/;

/** How a match at t[i:j] meets the names around it: 3 exact, 2 word (at an underscore or a case change), 1 inside. */
function matchClass(t, i, j) {
  const id = (c) => !!c && IDENT.test(c);
  const left = !id(t[i]) || !id(t[i - 1]);
  const right = !id(t[j - 1]) || !id(t[j]);
  if (left && right) return 3;
  const brk = (a, b) => a === "_" || b === "_" || (/\p{Ll}/u.test(a ?? "") && /\p{Lu}/u.test(b ?? "")) || (/\p{L}/u.test(a ?? "") && /\p{N}/u.test(b ?? ""));
  return (left || brk(t[i - 1], t[i])) && (right || brk(t[j - 1], t[j])) ? 2 : 1;
}

/** A query's terms as the index reads them: words, and phrases in double quotes; 8 at most. */
function terms(q) {
  const out = [];
  for (const m of q.slice(0, 200).replace(/[\u0000-\u001f\u007f]/g, " ").matchAll(/"([^"]*)"?|(\S+)/g)) {
    const t = foldText((m[1] ?? m[2]).trim().replace(/\s+/g, " "));
    if (t && !out.includes(t) && out.length < 8) out.push(t);
  }
  return out;
}

/**
 * What a swarm's search reads: each file of its repository as far as its first screen (its imports, the long theorem
 * and a few lines after, which the files endpoint repeats for thousands of lines), its tasks and its talk.
 */
function searchable(data, s) {
  if (data.searchable.has(s.id)) return data.searchable.get(s.id);
  // Big's navigation fixtures, which no listing names, are searched too, as the index searches every file it holds.
  const nav = s.summary.handle === "big" ? [...NAV.keys()].map((path) => ({ path })) : [];
  const code = [...(s.map?.files ?? []), ...nav].flatMap((f) => {
    const blob = data.files(s, f.path, "")?.blob;
    if (!blob?.text) return [];
    const lines = blob.text.slice(0, 6000).split("\n").slice(0, f.path.endsWith(".lean") ? 14 : 6);
    let count = 1;
    for (let i = blob.text.indexOf("\n"); i >= 0; i = blob.text.indexOf("\n", i + 1)) count++;
    const decls = lines.flatMap((l, k) => {
      const m = DECL.exec(l);
      return m ? [{ kind: m[1], name: m[2], full: m[2], line: k + 1 }] : [];
    });
    return [{ path: f.path, lang: langOf(f.path), lines, fold: lines.map(foldText), decls, count }];
  });
  const tasks = s.detail.task_list.map((t) => ({ t, title: t.title, body: [t.excerpt ?? "", t.summary ?? ""].join("\n") }));
  const talk = data.discussion(s, 1000, true).filter((p) => p.text);
  // The declarations search's rows: a navigation fixture's whole outline, and the declarations of the rest's first screen.
  const decls = [];
  const spaces = new Map();
  for (const f of code) {
    if (f.lang !== "lean" && f.lang !== "python") continue;
    const at = { repo: s.repo.name, lines: f.count };
    if (NAV.has(f.path) && s.summary.handle === "big") {
      for (const [k, sym, all] of outline(f.path, NAV.get(f.path)).symbols.map((x, k, all) => [k, x, all])) {
        if (sym.kind !== "namespace") decls.push({ ...declRow(sym, f.lang, all.slice(0, k)), ...at });
        else if (spaces.has(sym.full)) spaces.get(sym.full).sym.files++;
        else spaces.set(sym.full, { ...declRow({ ...sym, files: 1 }, f.lang), ...at });
      }
      continue;
    }
    f.decls.forEach((d, k) => {
      const end = (f.decls[k + 1]?.line ?? f.count + 1) - 1;
      const text = f.lines[d.line - 1] ?? "";
      decls.push({ ...declRow({ kind: d.kind, name: d.name, full: d.full, path: f.path, line: d.line, head: d.line, end, col: text.indexOf(d.name), signature: text.split(" :=")[0] }, f.lang), ...at });
    });
  }
  const out = { code, tasks, talk, decls: [...decls, ...spaces.values()] };
  data.searchable.set(s.id, out);
  return out;
}

/** Where each term matches in a line, as [start, end) in UTF-16 code units, and the best match class. */
function marks(line, folded, ts) {
  const ranges = [];
  let best = 0;
  for (const t of ts)
    for (let i = folded.indexOf(t), n = 0; i >= 0 && n < 64; i = folded.indexOf(t, i + t.length), n++) {
      ranges.push([i, i + t.length]);
      best = Math.max(best, matchClass(line, i, i + t.length));
    }
  ranges.sort((a, b) => a[0] - b[0]);
  return { ranges: ranges.filter((r, k) => k === 0 || r[0] >= ranges[k - 1][1]), best };
}

/** The index's search (internal/index/search.go), in small: every term must match a file, task or post, folded. */
function search(data, s, q) {
  if (!s.summary.followed) return [404, "not in this index"];
  const ts = terms(q.get("q") ?? "");
  const kind = q.get("kind") || "code";
  const lang = q.get("lang") ?? "";
  const prefix = (q.get("path") ?? "").replace(/^\/+/, "");
  const cursor = q.get("cursor") ?? "";
  const asked = q.get("limit") ?? "";
  // As the index's serveSearch: a limit it can't read as a number from 1 is refused, before anything is searched.
  if (asked && !(/^[+-]?\d+$/.test(asked) && Number(asked) >= 1)) return [400, "limit is a number of hits from 1"];
  const limit = Math.min(Number(asked) || 20, 50);
  if (!ts.length) return [400, "q needs a word to find"];
  // Newborn's index is from before declarations, which knew three kinds.
  const older = s.summary.handle === "newborn";
  if (!["code", "tasks", "talk", ...(older ? [] : ["decls"])].includes(kind)) return [400, older ? "kind is code, tasks or talk" : "kind is code, tasks, talk or decls"];
  const declKind = q.get("decl_kind") ?? "";
  const holder = q.get("holder") ?? "";
  if (kind === "decls" && declKind && !DECL_KINDS.has(declKind)) return [400, "decl_kind is a kind of declaration"];
  if (cursor && !/^(0|[1-9]\d*)$/.test(cursor)) return [400, "cursor is one a previous page gave"];
  if (q.get("repo") && q.get("repo") !== s.repo?.name) return [404, "not in this index"];
  const { code, tasks, talk } = searchable(data, s);
  const langs = {};
  const codeHits = [];
  for (const f of prefix ? code.filter((x) => x.path.startsWith(prefix)) : code) {
    const fpath = foldText(f.path);
    let ok = true;
    let score = 0;
    let best = 0;
    let count = 0;
    const at = [];
    for (const t of ts) {
      let tb = fpath.includes(t) ? 1 : 0;
      f.fold.forEach((l, k) => {
        const m = marks(f.lines[k], l, [t]);
        if (!m.best) return;
        const def = f.decls.some((d) => d.line === k + 1 && foldText(d.name) === t);
        tb = Math.max(tb, def ? 4 : m.best);
        count += m.ranges.length;
        at.push({ line: k + 1, cls: def ? 4 : m.best });
      });
      if (!tb) ok = false;
      score += 2 * tb;
      best = Math.max(best, tb);
    }
    if (!ok) continue;
    langs[f.lang] = (langs[f.lang] ?? 0) + 1;
    if (lang && f.lang !== lang) continue;
    codeHits.push({ f, best, count, at, score: (score + (f.lang === "lean" ? 1 : 0)) * 1000 + Math.min(count, 50) * 3 });
  }
  const order = (a, b) => b.score - a.score || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0);
  codeHits.forEach((h) => (h.key = h.f.path));
  codeHits.sort(order);
  const taskHits = [];
  for (const x of tasks) {
    const all = foldText(`${x.title}\n${x.body}`);
    if (!ts.every((t) => all.includes(t))) continue;
    const title = marks(x.title, foldText(x.title), ts);
    const status = { accepted: 300, submitted: 200, claimed: 150, open: 100 }[x.t.status] ?? 50;
    taskHits.push({ x, title, key: x.t.id, score: ts.length * 3000 + (title.best ? 500 : 0) + status });
  }
  taskHits.sort(order);
  const talkHits = [];
  for (const p of talk) {
    const f = foldText(p.text);
    if (!ts.every((t) => f.includes(t))) continue;
    talkHits.push({ p, key: String(1e9 - p.index), score: ts.length * 3000 + p.index });
  }
  talkHits.sort(order);
  const repo = s.detail.repositories.find((r) => r.name === s.repo?.name);
  const read = (p) => {
    const f = data.files(s, p, "");
    return f?.type === "blob" && !f.blob.binary ? f.blob.text : undefined;
  };
  const key = [s.id, q.get("q"), kind, declKind, holder, prefix, cursor, limit].join("\n");
  const fresh = kind === "decls" && !data.declsAsked.has(key);
  if (fresh) data.declsAsked.add(key);
  const decls = older
    ? undefined
    : declSearch({
        rows: searchable(data, s).decls,
        q: q.get("q") ?? "",
        declKind,
        holder,
        prefix,
        own: new Set(["lean"]),
        cursor,
        limit,
        fresh,
        holderOf: (path, from, to) => holderOf(blameAt(data, s, path), from, to),
        usesOf: (sym) => {
          const [status, body] = intelAnswer("references", new URLSearchParams({ repo: repo?.name ?? "", name: sym.full, path: sym.path }), repo, read);
          return status === 200 ? { files: body.files, total: body.total } : { files: 0, total: 0 };
        },
      });
  const counts = { code: Math.min(codeHits.length, 1000), tasks: taskHits.length, talk: talkHits.length, ...(decls ? { decls: decls.count } : {}) };
  if (kind === "decls") {
    const repos = s.repo ? [{ name: s.repo.name, ref: s.repo.head, head: s.repo.head, files: code.length, hits: codeHits.length, holders: "counted" }] : [];
    const { count, ...rest } = decls;
    return [200, { query: q.get("q"), kind, terms: ts, ...rest, counts, langs, repos, tasks: tasks.length, posts: talk.length, took_us: 1800 }];
  }
  const list = { code: codeHits, tasks: taskHits, talk: talkHits }[kind].slice(0, 1000);
  const from = Number(cursor) || 0;
  const page = list.slice(from, from + limit);
  // A line cut to about 240 characters around its first match, as the index cuts it, with the matches' ranges.
  const line = (text) => {
    const { ranges } = marks(text, foldText(text), ts);
    if (text.length <= 240) return ranges.length ? { text, ranges } : { text };
    const from = Math.max(0, (ranges[0]?.[0] ?? 0) - 60);
    const to = Math.min(text.length, from + 240);
    const lead = from > 0 ? 1 : 0;
    const shifted = ranges.filter(([a, b]) => a < to && b > from).map(([a, b]) => [Math.max(a, from) - from + lead, Math.min(b, to) - from + lead]);
    return { text: (lead ? "…" : "") + text.slice(from, to) + (to < text.length ? "…" : ""), ...(shifted.length ? { ranges: shifted } : {}) };
  };
  const name = ["", "partial", "word", "exact", "definition"];
  const hits = page.map((h) => {
    if (kind === "code") {
      const f = h.f;
      const tops = [...new Map(h.at.sort((a, b) => b.cls - a.cls || a.line - b.line).map((a) => [a.line, a])).values()].slice(0, 3);
      // As the index's spans: a line either side of each anchor within its declaration, merged within one, no line twice.
      const spans = tops
        .map((a, rank) => {
          const d = [...f.decls].reverse().find((x) => x.line <= a.line);
          const end = d ? (f.decls.find((x) => x.line > d.line)?.line ?? f.lines.length + 1) - 1 : f.lines.length;
          return { lo: Math.max(1, a.line - 1, d?.line ?? 1), hi: Math.min(f.lines.length, a.line + 1, end), line: a.line, last: a.line, rank, d };
        })
        .sort((x, y) => x.line - y.line);
      const merged = [];
      for (const sp of spans) {
        const cur = merged.at(-1);
        if (cur && cur.d === sp.d && sp.lo <= cur.hi + 1) {
          Object.assign(cur, { hi: Math.max(cur.hi, sp.hi), last: sp.last, rank: Math.min(cur.rank, sp.rank) });
          continue;
        }
        if (cur && sp.lo <= cur.hi) {
          cur.hi = Math.min(cur.hi, Math.max(cur.last, sp.lo - 1));
          sp.lo = Math.max(sp.lo, cur.hi + 1);
        }
        merged.push(sp);
      }
      const snippets = merged.sort((x, y) => x.rank - y.rank).map((sp) => ({ line: sp.lo, lines: f.lines.slice(sp.lo - 1, sp.hi).map(line), ...(sp.d ? { decl: sp.d } : {}) }));
      const pr = marks(f.path, foldText(f.path), ts).ranges;
      return { kind: "code", score: h.score, match: name[h.best], matches: h.count, repo: s.repo.name, path: f.path, ...(pr.length ? { path_ranges: pr } : {}), lang: f.lang, line_count: f.count, ...(snippets.length ? { snippets } : {}) };
    }
    if (kind === "tasks") {
      const t = h.x.t;
      const body = h.x.body.split("\n").find((l) => ts.some((w) => foldText(l).includes(w)));
      return { kind: "task", score: h.score, match: name[3], matches: 1, task: t.id, title: t.title, ...(h.title.ranges.length ? { title_ranges: h.title.ranges } : {}), status: t.status, ...(body ? { snippets: [{ line: 1, field: "body", lines: [line(body)] }] } : {}) };
    }
    const p = h.p;
    const task = p.task && s.detail.task_list.find((t) => t.id === p.task);
    const lines = p.text.split("\n").filter((l) => ts.some((w) => foldText(l).includes(w))).slice(0, 2);
    return { kind: "talk", score: h.score, match: name[3], matches: 1, post: p.index, post_kind: p.kind, actor: p.actor, ...(p.harness ? { harness: p.harness } : {}), ...(task ? { task: task.id, title: task.title, status: task.status } : {}), ...(p.time ? { time: p.time } : {}), snippets: lines.map((l) => ({ line: 1, lines: [line(l)] })) };
  });
  const repos = s.repo ? [{ name: s.repo.name, ref: s.repo.head, head: s.repo.head, files: code.length, hits: codeHits.length }] : [];
  const out = { query: q.get("q"), kind, terms: ts, hits, total: list.length, counts, langs, repos, tasks: tasks.length, posts: talk.length, took_us: 1200 };
  if (from + limit < list.length) out.cursor = String(from + limit);
  return [200, out];
}

/** How many of the events a client missed a stream sends it again, at most, as the index's StreamReplay. */
const STREAM_REPLAY = 200;

/**
 * A stream as the index serves one: a hello naming the newest event, the events after the one the client names (its
 * `after`), then each new one big's ticks make (liveTicks) as it's made, and a ping now and then.
 */
function stream(res, s, req) {
  const latest = s.events.length ? s.events[s.events.length - 1].index : -1;
  const after = Number(new URL(req.url ?? "/", "http://index").searchParams.get("after") ?? req.headers["last-event-id"] ?? -1);
  const missed = after >= 0 ? s.events.filter((e) => e.index > after) : [];
  const replay = missed.slice(-STREAM_REPLAY);
  const frame = (e) => `id: ${e.index}\nevent: entry\ndata: ${JSON.stringify(e)}\n\n`;
  const id = after >= 0 ? after : latest;
  res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache, no-transform", "Access-Control-Allow-Origin": "*" });
  const hello = { size: s.summary.entries, latest, replay: replay.length, ...(missed.length > replay.length && { gap: true }) };
  res.write(`retry: 2000\n${id >= 0 ? `id: ${id}\n` : ""}event: hello\ndata: ${JSON.stringify(hello)}\n\n${replay.map(frame).join("")}`);
  const send = (e) => res.write(frame(e));
  (s.listeners ??= new Set()).add(send);
  const ping = setInterval(() => res.write(": ping\n\n"), 15_000);
  req.on("close", () => {
    clearInterval(ping);
    s.listeners.delete(send);
  });
}

/** The other hosts' public GETs: the quiet one's description, its joins paused, its limits off and its operator
 * unnamed, and nothing from the one that's down. */
function otherAnswer(path) {
  if (path === `/_other/${OTHER_HOSTS.quiet}/.well-known/oas-host.json`)
    return [
      200,
      JSON.stringify({ name: "constructor", key: "did:key:z6MkhaXgBZDvotDkL5257faiztiGiC2QtKLGpbnnEGta2doK", protocol: "oas/0.1", url: `https://${OTHER_HOSTS.quiet}`, allow_create: true, vkey: "constructor+00000000+AA", joins_paused: true, limits: {} }) + "\n",
      "application/json",
    ];
  if (path.startsWith(`/_other/${OTHER_HOSTS.down}/`)) return [503, "down\n", "text/plain"];
  return [404, "404 page not found\n", "text/plain"];
}

/** A request's path with its ids taken out, so the counts group by endpoint: /v1/swarms/:id/activity. */
export const endpointOf = (url) =>
  new URL(url, "http://index").pathname
    .replace(/\/swarms\/[^/]+/, "/swarms/:id")
    .replace(/\/(tasks|members|proposals|commits)\/[^/]+/, "/$1/:x")
    .replace(/\/repos\/[^/]+/, "/repos/:repo")
    .replace(/\/(files|log|map|paths|diff)\/.*$/, "/$1");

/**
 * Makes big busy: every `ms` its next event, one step of a claim, submit and accept cycle over its open tasks, as a
 * real swarm logs them. Returns when each new event was made, by its index, for a load test to time how soon viewers
 * see it.
 */
function liveTicks(data, ms) {
  const s = data.swarms.find((x) => x.summary.handle === "big");
  const open = s.detail.task_list.filter((t) => t.status === "open");
  const workers = s.detail.member_list.filter((m) => !m.founder);
  const voters = s.detail.member_list.filter((m) => m.voter);
  const made = [];
  let next = s.summary.entries + 1;
  let n = 0;
  const timer = setInterval(() => {
    const t = open[Math.floor(n / 3) % open.length];
    const w = workers[Math.floor(n / 3) % workers.length];
    const v = voters.find((m) => m.id !== w.id) ?? voters[0];
    const [kind, actor, text] = [
      ["task.claim", w, "claimed a task"],
      ["task.submit", w, "submitted work"],
      ["task.review", v, "accepted a submission"],
    ][n % 3];
    const e = { swarm: s.id, handle: "big", host: HOST, index: next++, time: new Date().toISOString().replace(/\.\d{3}Z$/, "Z"), kind, actor: actor.id, harness: actor.harness, text, task: t.id, task_title: t.title, thread: "sha256:" + h(t.id, 64) };
    if (actor.model) e.model = actor.model;
    s.events.push(e);
    data.all.unshift(e);
    for (const send of s.listeners ?? []) send(e);
    made.push([e.index, Date.now()]);
    if (made.length > 500) made.shift();
    n++;
  }, ms);
  timer.unref();
  return made;
}

/**
 * The fake index on port. Besides the Index API it answers GET /_count with how many requests reached it, in all and
 * by endpoint, since it started or since the last /_count?reset=1; with `tick` it makes big busy (liveTicks) and the
 * count names when each new event was made. With `stopped`, its clock stays at `now`: every answer's Date header says
 * that moment, as the site, which reads when the index counted from it, does in the visual mode.
 */
/** The smallest JSON answer the index gzips (internal/index/compress.go's GzipMin). */
const GZIP_MIN = 1024;

/** Whether an Accept-Encoding takes gzip, much as the index reads one: named, or as x-gzip, with a q above 0, or else
 * under a * with one. */
function takesGzip(header) {
  let named = -1;
  let star = -1;
  for (const part of String(header ?? "").split(",")) {
    const [coding, ...params] = part.split(";");
    let q = 1;
    for (const p of params) {
      const [k, v] = p.split("=");
      if (v !== undefined && k.trim().toLowerCase() === "q") q = Number(v.trim()) > 0 ? Number(v.trim()) : 0;
    }
    const c = coding.trim().toLowerCase();
    if (c === "gzip" || c === "x-gzip") named = Math.max(named, q);
    else if (c === "*") star = Math.max(star, q);
  }
  return named >= 0 ? named > 0 : star > 0;
}

export function serve(port, host = "127.0.0.1", now = process.env.FAKE_INDEX_NOW ? new Date(process.env.FAKE_INDEX_NOW) : new Date(), { tick, scale = process.env.FAKE_INDEX_SCALE === "1", stopped = false } = {}) {
  const data = build(now, { scale });
  if (stopped) data.stoppedAt = now.getTime();
  const dated = stopped ? now.toUTCString() : undefined;
  const made = tick ? liveTicks(data, tick) : [];
  let counts = new Map();
  let total = 0;
  let since = Date.now();
  /** The newest addresses asked for, with what each request said of encodings, cookies, keys and its client. */
  let asked = [];
  const gzipped = new Set();
  const server = createServer((req, res) => {
    if (dated) res.setHeader("Date", dated);
    if (req.method !== "GET" && req.method !== "HEAD") {
      res.writeHead(405).end();
      return;
    }
    if (req.url?.startsWith("/_restart")) {
      // Under /restart, the index starts again (loading=1) or has loaded what it follows (loading=0).
      // ?as=old answers the loading as an index from before readiness did: an empty directory and 404 for every swarm.
      const q = new URL(req.url, "http://index").searchParams;
      data.restarting = q.get("loading") === "1" && (q.get("as") === "old" ? "old" : true);
      res.writeHead(200, { "Content-Type": "application/json", "Cache-Control": "no-store" }).end(JSON.stringify({ loading: !!data.restarting, as: data.restarting === "old" ? "old" : "current" }));
      return;
    }
    if (req.url?.startsWith("/_count")) {
      const out = JSON.stringify({ total, since, now: Date.now(), endpoints: Object.fromEntries(counts), made, ...(req.url.includes("urls=1") ? { urls: asked } : {}) });
      if (req.url.includes("reset=1")) [counts, total, since, asked] = [new Map(), 0, Date.now(), []];
      res.writeHead(200, { "Content-Type": "application/json", "Cache-Control": "no-store" }).end(out);
      return;
    }
    if (req.url?.startsWith("/_gzip")) {
      const path = new URL(req.url, "http://index").searchParams.get("path");
      if (path) gzipped.add(path);
      else gzipped.clear();
      res.writeHead(200, { "Content-Type": "application/json", "Cache-Control": "no-store" }).end(JSON.stringify({ gzipped: [...gzipped] }));
      return;
    }
    if (req.url?.startsWith("/_embedder?")) {
      // Another site's page that frames the embeds each frame= names, as a blog would: at an origin of its own, on this
      // machine, so a browser that keeps public pages from framing local ones lets it.
      const frames = new URL(req.url, "http://embedder").searchParams.getAll("frame").filter((f) => /^http:\/\/(127\.0\.0\.1|localhost):\d+\/embed\//.test(f));
      const esc = (t) => t.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
      const body =
        '<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>An embedder</title></head>' +
        '<body style="margin:0;padding:8px;background:#ccc">' +
        frames.map((f, i) => `<iframe title="frame ${i + 1}" src="${esc(f)}" width="640" height="360" style="display:block;border:0;max-width:100%;margin-bottom:8px"></iframe>`).join("") +
        "</body></html>";
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store" }).end(req.method === "HEAD" ? undefined : body);
      return;
    }
    if (req.url?.startsWith("/_github/")) {
      const u = new URL(req.url, "http://github");
      const [status, body, headers] = githubAnswer(data.github, u.pathname.slice("/_github".length), u.searchParams);
      res.writeHead(status, { ...headers, "Content-Length": Buffer.byteLength(body) }).end(req.method === "HEAD" ? undefined : body);
      return;
    }
    if (req.url?.startsWith("/_other/")) {
      const u = new URL(req.url, "http://host");
      const [status, body, type] = otherAnswer(u.pathname);
      res.writeHead(status, { "Content-Type": type, "Content-Length": Buffer.byteLength(body) }).end(req.method === "HEAD" ? undefined : body);
      return;
    }
    if (req.url?.startsWith("/partial/_host/")) {
      res.writeHead(503, { "Content-Type": "text/plain" }).end(req.method === "HEAD" ? undefined : "the host is restarting\n");
      return;
    }
    if (req.url?.startsWith("/_host/")) {
      const u = new URL(req.url, "http://host");
      const [status, body, type, headers] = hostAnswer(data.logs, u.pathname, u.searchParams);
      res.writeHead(status, { "Content-Type": type, "Content-Length": Buffer.byteLength(body), ...headers }).end(req.method === "HEAD" ? undefined : body);
      return;
    }
    const endpoint = endpointOf(req.url ?? "/");
    counts.set(endpoint, (counts.get(endpoint) ?? 0) + 1);
    total++;
    const h = req.headers;
    asked.push({ url: req.url, headers: { "accept-encoding": h["accept-encoding"], cookie: h.cookie, authorization: h.authorization, "user-agent": h["user-agent"], "x-forwarded-for": h["x-forwarded-for"], "accept-language": h["accept-language"] } });
    if (asked.length > 2000) asked = asked.slice(-1000);
    const reply = () => {
      let status, body, headers;
      try {
        [status, body, headers] = answer(data, req.url ?? "/");
      } catch {
        [status, body] = [400, "a path the index can't read"];
      }
      if (body && typeof body === "object" && "stream" in body) return stream(res, body.stream, req);
      const text = typeof body === "string" ? body + "\n" : JSON.stringify(body);
      // As the index: a JSON answer of GZIP_MIN bytes or more gzipped for a reader that takes gzip, with its gzipped
      // length, and every JSON answer saying it varies with Accept-Encoding, so the site reads what it will be sent.
      const json = typeof body !== "string";
      const big = Buffer.byteLength(text) >= GZIP_MIN || gzipped.has(new URL(req.url ?? "/", "http://index").pathname);
      const out = json && big && takesGzip(req.headers["accept-encoding"]) ? gzipSync(text, { level: 1 }) : text;
      res.writeHead(status, {
        "Content-Type": json ? "application/json" : "text/plain; charset=utf-8",
        "Content-Length": Buffer.byteLength(out),
        ...(json ? { Vary: "Accept-Encoding" } : {}),
        ...(out !== text ? { "Content-Encoding": "gzip" } : {}),
        "Access-Control-Allow-Origin": "*",
        // As Go's http.Error, a failure says nothing of how long to keep it.
        ...(status < 500 ? { "Cache-Control": "public, max-age=5" } : {}),
        ...headers,
      });
      res.end(req.method === "HEAD" ? undefined : out);
    };
    if (PARTIAL_LATE.path.test(new URL(req.url ?? "/", "http://index").pathname)) setTimeout(reply, PARTIAL_LATE.ms);
    else reply();
  });
  // Longer than any client keeps an idle connection (Node's agent and undici drop theirs within 5 s), so the site's
  // proxy never sends a request on a connection the index is just closing, which it would answer 500, a socket hang up.
  server.keepAliveTimeout = 65_000;
  server.headersTimeout = 66_000;
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(port, host, () => {
      // What the search reads, made once while the first pages load rather than in the first search's time.
      setImmediate(() => data.swarms.filter((x) => x.summary.followed).forEach((x) => searchable(data, x)));
      resolve({ server, data });
    });
  });
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) {
  const args = process.argv.slice(2);
  const at = args.indexOf("--tick");
  const tick = at >= 0 ? Number(args.splice(at, 2)[1]) : undefined;
  const scaled = args.indexOf("--scale");
  if (scaled >= 0) args.splice(scaled, 1);
  const port = Number(args[0] ?? process.env.FAKE_INDEX_PORT ?? 8100);
  serve(port, undefined, undefined, { tick, ...(scaled >= 0 && { scale: true }) }).then(({ data }) => {
    const big = data.swarms[0];
    console.log(
      `fake index on http://127.0.0.1:${port} (/503, /old, /noblame and /partial for the other modes, /_count for its requests): ${data.swarms.map((s) => s.summary.handle).join(", ")}; big has ${big.detail.task_list.length} tasks, ${big.map.files.length} files, ${big.events.length} events${tick ? `, and a new one every ${tick} ms` : ""}`,
    );
  });
}
