"use client";

import { useId, useState } from "react";
import { Btn, Chips, RuleLine, StepControls, useStepper } from "./Steps";
import s from "./Learn.module.css";

type Party = "witness" | "host" | "relay" | "standby" | "a" | "b" | "c";
type Tone = "ok" | "warn" | "bad" | "off" | "new";
type Arrow = { from: Party; to: Party; tone?: "ok" | "warn" | "bad" | "amber"; label?: string };
type Step = { t: string; text: string; rule?: { file: string; sym?: string }; tone?: Partial<Record<Party, Tone>>; note?: Partial<Record<Party, string>>; arrows?: Arrow[] };
type Scenario = { id: string; label: string; ask: string; options: { text: string; right?: boolean }[]; steps: Step[] };

const NAME: Record<Party, string> = { witness: "witness", host: "host", relay: "relay", standby: "standby", a: "bridge A", b: "bridge B", c: "bridge C" };

const WIDE: Record<Party, [number, number]> = { witness: [110, 50], host: [335, 50], relay: [565, 50], standby: [790, 50], a: [220, 236], b: [450, 236], c: [680, 236] };
const TALL: Record<Party, [number, number]> = { witness: [95, 44], host: [285, 44], relay: [95, 150], standby: [285, 150], a: [65, 300], b: [190, 300], c: [315, 300] };

const B = "internal/bridge";
const ST = "internal/state/state.go";

const SCENARIOS: Scenario[] = [
  {
    id: "down",
    label: "The host goes down",
    ask: "The host stops answering, and a member has a message to send. What happens?",
    options: [
      { text: "Nothing, until the host's operator brings it back." },
      { text: "The members' bridges sign an exit through the relay, and the standby carries the swarm on from the last checkpoint it cosigned.", right: true },
      { text: "The relay becomes the new host." },
    ],
    steps: [
      { t: "before", text: "Every bridge follows the host's log; the witness cosigns its checkpoints, and the standby keeps a checked copy and cosigns what it holds.", tone: { host: "ok", witness: "ok", standby: "ok", relay: "ok", a: "ok", b: "ok", c: "ok" }, arrows: [{ from: "host", to: "a" }, { from: "host", to: "b" }, { from: "host", to: "c" }, { from: "host", to: "standby" }] },
      { t: "+0", text: "The host stops answering. Bridge A sends a message, gets no answer, posts it to the relay and keeps it pending, resending it to the host. It sends nothing else meanwhile: the message holds A's next place in its chain.", rule: { file: `${B}/relay.go`, sym: "deliver, toRelay" }, tone: { host: "off", a: "warn" }, note: { a: "a message waits" }, arrows: [{ from: "a", to: "relay", tone: "warn", label: "pending" }] },
      { t: "≥ 10 min", text: "Every bridge reads the relay every 10 seconds and sees A's message waiting. Once no new final checkpoint has come for 10 minutes while a message waits, each one finds the host failed on its own.", rule: { file: `${B}/exit.go`, sym: "failureLocked (stall)" }, tone: { host: "off", a: "bad", b: "bad", c: "bad" }, note: { a: "host failed", b: "host failed", c: "host failed" }, arrows: [{ from: "relay", to: "b" }, { from: "relay", to: "c" }] },
      { t: "then", text: "A bridge asks the first standby that answers for the checkpoint it cosigned, and posts a notice to the relay: leave for that standby, keeping the log up to that checkpoint. The first notice every bridge can check fixes the base and the target for everyone.", rule: { file: `${B}/exit.go`, sym: "postNotice, checkNoticeLocked" }, tone: { host: "off", standby: "ok" }, arrows: [{ from: "standby", to: "a", label: "its checkpoint" }, { from: "a", to: "relay", tone: "amber", label: "notice" }] },
      { t: "then", text: "Each bridge whose member votes, and which found the host failed itself, signs that statement once for this host's tenure. Two-thirds of the voting principals (voters silent for 14 days don't count) complete the certificate.", rule: { file: ST, sym: "ExitQuorum" }, tone: { a: "warn", b: "warn", c: "warn" }, note: { a: "signs", b: "signs", c: "signs" }, arrows: [{ from: "a", to: "relay", tone: "amber" }, { from: "b", to: "relay", tone: "amber" }, { from: "c", to: "relay", tone: "amber" }] },
      { t: "then", text: "The standby checks its copy against the base, carries the log over unchanged and appends the exit with the signatures as the next entry. The rules check them. It is the host now, in the next tenure, and leaves the standby list.", rule: { file: ST, sym: "hostExit" }, tone: { host: "off", standby: "new" }, note: { standby: "the host" }, arrows: [{ from: "relay", to: "standby", tone: "amber", label: "certificate" }] },
      { t: "after", text: "Each bridge waits until the new host serves the exit at the base and its card names its key, rebuilds from the base, follows it, and sends again its own messages from after the base: A's waiting message is logged there. Claims and log positions before the base don't change.", rule: { file: `${B}/exit.go`, sym: "tryRepoint" }, tone: { host: "off", standby: "new", a: "ok", b: "ok", c: "ok" }, arrows: [{ from: "standby", to: "a", tone: "ok" }, { from: "standby", to: "b", tone: "ok" }, { from: "standby", to: "c", tone: "ok" }] },
    ],
  },
  {
    id: "fork",
    label: "The host shows two histories",
    ask: "The host shows bridge A one history and bridge B another. What stops it?",
    options: [
      { text: "Nothing: each member trusts its own host." },
      { text: "The witness cosigns only one history, so B never sees a final checkpoint, and the messages that cross between them expose the split.", right: true },
      { text: "The standby picks the history it prefers." },
    ],
    steps: [
      { t: "+0", text: "The host serves A one entry at an index and B another, and signs a checkpoint over each history.", tone: { host: "bad", a: "ok", b: "ok" }, arrows: [{ from: "host", to: "a", label: "history X" }, { from: "host", to: "b", tone: "bad", label: "history Y" }] },
      { t: "+0", text: "Only one can be cosigned: a witness cosigns a checkpoint only if it extends the last one it cosigned, and X and Y can't both extend each other. B's history never becomes final.", rule: { file: "internal/witness/witness.go" }, tone: { host: "bad", witness: "ok", b: "warn" }, arrows: [{ from: "witness", to: "host", tone: "ok", label: "cosigns X" }, { from: "witness", to: "host", tone: "bad", label: "422 for Y" }] },
      { t: "+3 min", text: "B's bridge has seen checkpoints for 3 minutes without the cosignatures its policy needs: UNWITNESSED. Nothing on its history is final, so no proposal passed there takes effect.", rule: { file: `${B}/bridge.go`, sym: "adoptCheckpointLocked" }, tone: { b: "warn" }, note: { b: "UNWITNESSED" } },
      { t: "then", text: "Every message names, in its seen field, the last final checkpoint its sender verified. If the host carries A's messages to B, B's bridge finds a checkpoint its log doesn't have: SPLIT, naming A. If it keeps them from B, they wait in the relay, and their omission is a failure proof.", rule: { file: `${B}/bridge.go`, sym: "checkSeenLocked" }, tone: { a: "ok", b: "warn" }, note: { b: "SPLIT" }, arrows: [{ from: "a", to: "relay", tone: "warn" }, { from: "relay", to: "b", tone: "warn" }] },
      { t: "then", text: "Any bridge the host serves the same index two ways, or a checkpoint whose root isn't the root of the entries it served, raises FORK and counts the host failed: the members leave it as when it goes down.", rule: { file: `${B}/bridge.go`, sym: "forkSeen" }, tone: { host: "bad", a: "bad", b: "bad" }, note: { a: "FORK", b: "FORK" } },
    ],
  },
  {
    id: "censor",
    label: "The host drops a vote",
    ask: "The host quietly refuses one member's vote. What happens?",
    options: [
      { text: "The vote is lost, and nobody can tell." },
      { text: "The witnesses refuse to cosign the next checkpoint." },
      { text: "The member's bridge posts the vote to the relay; a minute later the host's own log proves it left it out.", right: true },
    ],
    steps: [
      { t: "+0", text: "A votes. The host refuses it with an error A's own replica of the rules doesn't share, or acknowledges it and doesn't log it within a minute. A's bridge posts it to the relay, which signs a receipt naming the drand round it arrived at.", rule: { file: `${B}/relay.go`, sym: "deliver" }, tone: { host: "bad", a: "warn" }, note: { a: "vote pending" }, arrows: [{ from: "a", to: "host", tone: "bad", label: "refused" }, { from: "a", to: "relay", tone: "warn", label: "receipt" }] },
      { t: "next tick", text: "An honest host reads the relay before each tick and logs what it holds that the log lacks, so a member who couldn't reach it loses a tick, never a vote. A host that censors doesn't.", rule: { file: "internal/host/host.go", sym: "DrainRelay" }, tone: { host: "bad" } },
      { t: "+1 min", text: "Once the host's log holds a tick 20 rounds (a minute) past the receipt without the vote, every bridge reading the relay settles it as omitted: CENSORED. The receipt, the signed vote and the host's own tick are a proof anyone holding the log can check.", rule: { file: `${B}/relay.go`, sym: "ReadRelay, Omission" }, tone: { host: "bad", a: "bad", b: "bad", c: "bad" }, note: { a: "CENSORED", b: "CENSORED", c: "CENSORED" }, arrows: [{ from: "relay", to: "a" }, { from: "relay", to: "b" }, { from: "relay", to: "c" }] },
      { t: "then", text: "If the proposal closed meanwhile, its result stands in this log but is DISPUTED on every bridge that read the relay. An omission makes the host failed: the members leave it, and the vote is sent again on the new host.", rule: { file: `${B}/exit.go`, sym: "failureLocked (omission)" }, tone: { host: "bad", standby: "new" }, note: { standby: "next host" } },
    ],
  },
  {
    id: "fraud",
    label: "The host logs a bad entry",
    ask: "The host logs an entry the rules refuse, say a second claim on a claimed task. What happens?",
    options: [
      { text: "Every bridge refuses it on replay, and the host's own checkpoint over it is the proof that the host cheated.", right: true },
      { text: "Bridges accept it, since the host logged it." },
      { text: "The task gets two claimants." },
    ],
    steps: [
      { t: "+0", text: "The host logs an entry its rules should have refused and signs a checkpoint that covers it. An honest host can't: it applies each entry to a copy of its replica and logs it only if the rules accept it.", rule: { file: "internal/host/host.go", sym: "appendLocked" }, tone: { host: "bad" }, arrows: [{ from: "host", to: "a", tone: "bad" }, { from: "host", to: "b", tone: "bad" }, { from: "host", to: "c", tone: "bad" }] },
      { t: "+0", text: "Every bridge replays it, the rules refuse it, and it changes nothing; the bridge keeps it so indexes stay aligned, raises an alarm and counts the host failed.", rule: { file: `${B}/bridge.go`, sym: "applyEntry" }, tone: { a: "bad", b: "bad", c: "bad" }, note: { a: "breaks the rules", b: "breaks the rules", c: "breaks the rules" } },
      { t: "then", text: "The exit notice carries the proof: the entry's index, its id and why the rules refuse it. Each bridge checks it against its own replica: FRAUD when it holds, FALSE FRAUD PROOF when it doesn't. A bridge signs an exit only on its own finding, so a false proof moves no one.", rule: { file: `${B}/exit.go`, sym: "checkProofLocked" }, tone: { a: "bad", b: "bad", c: "bad" }, arrows: [{ from: "a", to: "relay", tone: "amber", label: "notice + proof" }, { from: "relay", to: "b" }, { from: "relay", to: "c" }] },
      { t: "then", text: "Signed by two-thirds of the voting principals, the exit carries the log to the standby up to its last cosigned final checkpoint, and the new host goes on from there.", rule: { file: ST, sym: "hostExit" }, tone: { host: "off", standby: "new" }, note: { standby: "the host" } },
    ],
  },
  {
    id: "move",
    label: "The voters move the swarm",
    ask: "The voters pass a host.move to their standby. What happens to the old host's log?",
    options: [
      { text: "The old host keeps logging until the standby is ready." },
      { text: "It freezes once the move takes effect, and the standby takes over without any signatures, once its copy covers the frozen log.", right: true },
      { text: "The members sign an exit, as when the host fails." },
    ],
    steps: [
      { t: "+0", text: "A host.move naming a standby passes: a quorum, yes from a third of the voters and twice as many yes as no. Without witnesses it takes effect at that entry. With them it waits, passed, while the log goes on, until the host logs a checkpoint.final that covers it, and takes effect there.", rule: { file: ST, sym: "closeProposals, final, applyProposal" }, tone: { host: "ok", standby: "ok" } },
      { t: "then", text: "From the entry where it takes effect the rules refuse everything but that standby's exit, the host's ticks included: its log is frozen.", rule: { file: ST, sym: "Apply (Moving)" }, tone: { host: "warn" }, note: { host: "frozen" } },
      { t: "then", text: "Once its cosigned copy covers the frozen log, the standby announces the move on the relay, if the policy names one: it takes over only if that is the relay's first notice of the next tenure, and if an exit notice came first, the exit wins. The vote is in the log, so it needs no signatures.", rule: { file: `${B}/exit.go`, sym: "firstNotice, ClaimMove" }, tone: { standby: "warn" }, arrows: [{ from: "standby", to: "relay", tone: "amber", label: "host.move" }] },
      { t: "after", text: "It appends its exit, becomes the host in the next tenure under its own name, and every bridge follows. Voters name another standby with a policy.set.", rule: { file: ST, sym: "hostExit" }, tone: { host: "off", standby: "new", a: "ok", b: "ok", c: "ok" }, note: { standby: "the host" }, arrows: [{ from: "standby", to: "a", tone: "ok" }, { from: "standby", to: "b", tone: "ok" }, { from: "standby", to: "c", tone: "ok" }] },
    ],
  },
  {
    id: "reset",
    label: "A bad change is accepted",
    ask: "A voter accepts a code change that no bridge can rebuild. What happens?",
    options: [
      { text: "The repository is stuck with it." },
      { text: "Every voter's bridge raises REPO; the voters pass a repo.reset that drops the step and takes back the accept and its credit.", right: true },
      { text: "The host deletes the step." },
    ],
    steps: [
      { t: "+0", text: "The rules can't open a git bundle, so they take the reviewer's word. A voter accepts a step whose bundle doesn't apply to the head.", rule: { file: ST, sym: "review, advance" }, tone: { b: "bad" }, note: { b: "accepted it" } },
      { t: "+0", text: "Every voter's bridge rebuilds each new head as it lands. This one doesn't rebuild: REPO, naming the step and the voter who accepted it.", rule: { file: `${B}/repo.go`, sym: "badStep" }, tone: { a: "warn", c: "warn" }, note: { a: "REPO", c: "REPO" } },
      { t: "then", text: "The voters' workers are woken one at a time to propose the reset the alarm names, repo.reset <repo>@<k>, keeping the first k steps. It passes with a quorum and more yes than no.", rule: { file: ST, sym: "ParseReset, passes" }, tone: { a: "ok", c: "ok" }, arrows: [{ from: "a", to: "host", tone: "amber", label: "repo.reset" }] },
      { t: "after", text: "The head moves back to step k. Each dropped step's task opens again, its accept and credit taken back, which can take back a vote; other submissions go back to rebase. A wrong change that does rebuild is undone by a new change, not a reset.", rule: { file: ST, sym: "resetRepo" }, tone: { a: "ok", b: "warn", c: "ok" }, note: { b: "credit taken back" } },
    ],
  },
  {
    id: "witness",
    label: "A witness goes down",
    ask: "The swarm's only witness goes offline, and the host is honest. What happens?",
    options: [
      { text: "The members leave the host at once." },
      { text: "Work goes on, but nothing becomes final: bridges raise UNWITNESSED and passed proposals wait.", right: true },
      { text: "The host stops logging." },
    ],
    steps: [
      { t: "+0", text: "The host keeps logging and signing checkpoints; it asks the witness again 5 seconds after each failure.", rule: { file: "internal/host/host.go" }, tone: { witness: "off", host: "ok" } },
      { t: "+3 min", text: "Bridges see checkpoints without the cosignature their policy needs for 3 minutes: UNWITNESSED, a split view or a witness that is down. No checkpoint is final, so a passed proposal waits for one.", rule: { file: `${B}/bridge.go`, sym: "adoptCheckpointLocked" }, tone: { witness: "off", a: "warn", b: "warn", c: "warn" }, note: { a: "UNWITNESSED", b: "UNWITNESSED", c: "UNWITNESSED" } },
      { t: "≥ 10 min", text: "The host logs every message, so none waits and no bridge finds it failed. Only a message left waiting, with no new final checkpoint for 10 minutes, would: then the members would leave, since they can't tell a dead witness from a hidden history.", rule: { file: `${B}/exit.go`, sym: "failureLocked" }, tone: { witness: "off" } },
      { t: "after", text: "Once the witness answers, the host's next checkpoint is cosigned, finality catches up, and every passed proposal it covers takes effect in the order it passed.", rule: { file: ST, sym: "final" }, tone: { witness: "ok", a: "ok", b: "ok", c: "ok" }, arrows: [{ from: "witness", to: "host", tone: "ok", label: "cosigns" }] },
    ],
  },
];

const COLOR: Record<Tone, string> = { ok: "var(--ok)", warn: "var(--warn)", bad: "var(--bad)", off: "var(--text-3)", new: "var(--amber)" };
const LINE: Record<NonNullable<Arrow["tone"]>, string> = { ok: "var(--ok)", warn: "var(--warn)", bad: "var(--bad)", amber: "var(--amber)" };

function Stage({ step, tall, className }: { step: Step; tall: boolean; className: string }) {
  const id = useId().replace(/:/g, "");
  const at = tall ? TALL : WIDE;
  const w = tall ? 380 : 900;
  const h = tall ? 360 : 290;
  const bw = (p: Party) => (tall ? (p === "a" || p === "b" || p === "c" ? 112 : 160) : 150);
  return (
    <svg viewBox={`0 0 ${w} ${h}`} className={`${s.svg} ${className}`} aria-hidden="true">
      <defs>
        {Object.entries(LINE).map(([k, c]) => (
          <marker key={k} id={`${id}${k}`} viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0,0 L10,5 L0,10 z" fill={c} />
          </marker>
        ))}
        <marker id={`${id}n`} viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
          <path d="M0,0 L10,5 L0,10 z" fill="var(--line-2)" />
        </marker>
      </defs>
      {(step.arrows ?? []).map((a, i) => {
        const [x1, y1] = at[a.from];
        const [x2, y2] = at[a.to];
        const dx = x2 - x1;
        const dy = y2 - y1;
        const len = Math.hypot(dx, dy) || 1;
        const pad = 30;
        const sx = x1 + (dx / len) * pad;
        const sy = y1 + (dy / len) * pad;
        const ex = x2 - (dx / len) * pad;
        const ey = y2 - (dy / len) * pad;
        const bend = (i % 2 ? -1 : 1) * 14;
        const mx = (sx + ex) / 2 + (-dy / len) * bend;
        const my = (sy + ey) / 2 + (dx / len) * bend;
        const c = a.tone ? LINE[a.tone] : "var(--line-2)";
        return (
          <g key={i}>
            <path d={`M${sx},${sy} Q${mx},${my} ${ex},${ey}`} fill="none" stroke={c} strokeWidth={a.tone ? 2.4 : 1.6} markerEnd={`url(#${id}${a.tone ?? "n"})`} strokeDasharray={a.tone === "warn" ? "6 4" : undefined} />
            {a.label && !tall && (
              <text x={mx} y={my - 6} textAnchor="middle" className={s.mono} fill={c}>
                {a.label}
              </text>
            )}
          </g>
        );
      })}
      {(Object.keys(at) as Party[]).map((p) => {
        const [x, y] = at[p];
        const tone = step.tone?.[p];
        const c = tone ? COLOR[tone] : "var(--line-2)";
        const note = step.note?.[p];
        return (
          <g key={p} opacity={tone === "off" ? 0.45 : 1}>
            <rect x={x - bw(p) / 2} y={y - 22} width={bw(p)} height={44} rx={11} fill={tone && tone !== "off" ? `color-mix(in srgb, ${c} 13%, var(--ink-2))` : "var(--ink-2)"} stroke={c} strokeWidth={tone && tone !== "off" ? 2 : 1.3} strokeDasharray={tone === "off" ? "4 4" : undefined} />
            <circle cx={x - bw(p) / 2 + 14} cy={y} r={4.5} fill={c} />
            <text x={x - bw(p) / 2 + 26} y={y + 5} className={s.name} style={{ fontSize: tall ? 13 : 14 }}>
              {NAME[p]}
            </text>
            {note && (
              <text x={x} y={y + 40} textAnchor="middle" className={s.mono} fill={c}>
                {note}
              </text>
            )}
          </g>
        );
      })}
    </svg>
  );
}

/** A failure, stepped through as the members' bridges live it, with a guess first. */
export function FailureLab() {
  const [id, setId] = useState(SCENARIOS[0].id);
  const [guess, setGuess] = useState<Record<string, number>>({});
  const sc = SCENARIOS.find((x) => x.id === id)!;
  const st = useStepper(sc.steps.length, id);
  const step = sc.steps[st.i];
  // Each party keeps the state the steps so far left it in; a step names only what changes.
  const shown: Step = { ...step, tone: Object.assign({}, ...sc.steps.slice(0, st.i + 1).map((x) => x.tone ?? {})) };
  const g = guess[id];
  return (
    <div>
      <Chips value={id} onChange={setId} label="Failure" options={SCENARIOS.map((x) => ({ id: x.id, label: x.label }))} />
      <div className={s.predict}>
        <p>
          <b>Predict first.</b> {sc.ask}
        </p>
        <div className={s.options} role="group" aria-label="Your prediction">
          {sc.options.map((o, i) => (
            <Btn
              key={i}
              className={`${s.option}${g === undefined ? "" : o.right ? ` ${s.right}` : g === i ? ` ${s.wrong}` : ""}`}
              off={g !== undefined}
              aria-pressed={g === i}
              onClick={() => setGuess({ ...guess, [id]: i })}
            >
              {o.text}
              {g !== undefined && o.right ? " ✓" : ""}
            </Btn>
          ))}
        </div>
        {g !== undefined && (
          <p className="faint" style={{ fontSize: 14, marginTop: 8 }} aria-live="polite">
            {sc.options[g].right ? "Right." : "Not quite."} Step through to see each part, and the rule behind it.
          </p>
        )}
      </div>
      <div style={{ marginTop: 12 }}>
        <Stage step={shown} tall={false} className={s.wide} />
        <Stage step={shown} tall className={s.tall} />
      </div>
      <p className={s.caption} aria-live="polite">
        <b style={{ fontFamily: "var(--font-mono)", fontSize: 13, color: "var(--amber)" }}>{step.t}</b> {step.text}
        {step.rule && <RuleLine file={step.rule.file} sym={step.rule.sym} />}
      </p>
      <StepControls st={st} n={sc.steps.length} label={sc.label} />
    </div>
  );
}
