"use client";

import { useState } from "react";
import { quorum, voterCap, type Margin } from "@/lib/learn/rules";
import { Btn, RuleLine } from "./Steps";
import s from "./Learn.module.css";

const STATE = "internal/state/state.go";

function Stepper({ label, value, min, max, onChange }: { label: string; value: number; min: number; max: number; onChange: (v: number) => void }) {
  return (
    <div className={s.fieldRow}>
      <span>{label}</span>
      <span className={s.stepper} role="group" aria-label={label}>
        <Btn onClick={() => onChange(Math.max(min, value - 1))} off={value <= min} aria-label={`Fewer: ${label}`}>
          −
        </Btn>
        <output aria-live="polite">{value}</output>
        <Btn onClick={() => onChange(Math.min(max, value + 1))} off={value >= max} aria-label={`More: ${label}`}>
          +
        </Btn>
      </span>
    </div>
  );
}

const cap = voterCap;

const VOTER = { fill: "var(--ink-3)", stroke: "var(--line-2)" };
const FRESH = { fill: "color-mix(in srgb, var(--amber) 30%, var(--ink-2))", stroke: "var(--amber)" };

/** One dot of the electorate, as the picture and its key draw it. */
function Dot({ x, y, r, kind, joins }: { x: number; y: number; r: number; kind: "voter" | "fresh" | "me"; joins?: boolean }) {
  if (kind === "me") return <circle cx={x} cy={y} r={r} fill="transparent" stroke={joins ? "var(--ok)" : "var(--warn)"} strokeWidth={2} strokeDasharray="3 3" />;
  const c = kind === "fresh" ? FRESH : VOTER;
  return <circle cx={x} cy={y} r={r} fill={c.fill} stroke={c.stroke} strokeWidth={1.5} />;
}

/** The voters as dots, the new ones ringed, and the member who would join them dashed, with a key under them. */
function Electorate({ n, fresh, joins }: { n: number; fresh: number; joins: boolean }) {
  const per = Math.min(n + 1, 14);
  const W = 30 * per + 20;
  const rows = Math.ceil((n + 1) / per);
  const H = rows * 30 + 6;
  const dots = Array.from({ length: n + 1 }, (_, i) => i);
  const item = (kind: "voter" | "fresh" | "me", label: string) => (
    <span className={s.keyItem}>
      <svg viewBox="0 0 16 16" width={14} height={14} aria-hidden="true">
        <Dot x={8} y={8} r={6} kind={kind} joins={joins} />
      </svg>
      {label}
    </span>
  );
  return (
    <div>
      <svg viewBox={`0 0 ${W} ${H}`} className={s.svg} style={{ maxWidth: Math.min(W * 1.4, 560) }} aria-hidden="true">
        {dots.map((i) => (
          <Dot key={i} x={20 + (i % per) * 30} y={18 + Math.floor(i / per) * 30} r={10} kind={i === n ? "me" : i >= n - fresh ? "fresh" : "voter"} joins={joins} />
        ))}
      </svg>
      <p className={s.key} aria-hidden="true">
        {item("voter", "voter")}
        {item("fresh", "new this week")}
        {item("me", "this member")}
      </p>
    </div>
  );
}

/** How a member earns a vote under rules 3: credits from two voters, a sponsor, and room under the cap. */
export function VoteEarner({ preset }: { preset?: { id: string; credits: number; sponsor?: string; voters: number; fresh: number } }) {
  const most = Math.max(12, preset?.credits ?? 0);
  const [credits, setCredits] = useState(preset?.credits ?? 2);
  const [from, setFrom] = useState(Math.min(2, preset?.credits ?? 1));
  const [sponsor, setSponsor] = useState(!!preset?.sponsor);
  const [n, setN] = useState(preset?.voters ?? 3);
  const [fresh, setFresh] = useState(Math.min(preset?.fresh ?? 1, preset?.voters ?? 3));
  const need = Math.min(2, Math.max(n, 1));
  const f = Math.min(from, credits);
  const missing = [
    credits < 3 && `${3 - credits} more ${3 - credits === 1 ? "credit" : "credits"}`,
    credits >= 3 && f < need && `credits from ${need} different voters`,
    !sponsor && "a voter's sponsorship",
  ].filter(Boolean) as string[];
  const bar = missing.length === 0;
  const room = fresh + 1 <= cap(n + 1);
  const over = fresh + 1 - cap(n + 1);
  const verdict = !bar
    ? { tone: s.warn, head: "Not yet", text: `It needs ${missing.join(" and ")}.` }
    : room
      ? { tone: s.ok, head: "Votes", text: `It becomes a voter at the next entry or tick: new voters would be ${fresh + 1} of ${n + 1}, within the cap of ${cap(n + 1)}.` }
      : {
          tone: s.amber,
          head: "Waits for room under the cap",
          text: `It meets the bar, but new voters would be ${fresh + 1} of ${n + 1}, over the cap of ${cap(n + 1)} (a quarter of the voters, rounded down, or 2 if that is more). It keeps its place in line and becomes a voter once ${over === 1 ? "one of the new voters has" : `${over} of the new voters have`} held the vote for 7 days.`,
        };
  return (
    <div>
      <div className={s.grid2}>
        <div className={s.panel}>
          <h3>{preset ? `The member: ${preset.id}` : "The member"}</h3>
          <Stepper label="Credits: tasks voters accepted" value={credits} min={0} max={most} onChange={setCredits} />
          <Stepper label="From how many voters" value={f} min={credits ? 1 : 0} max={Math.min(3, credits)} onChange={setFrom} />
          <div className={s.fieldRow}>
            <label className={s.toggle}>
              <input type="checkbox" checked={sponsor} onChange={(e) => setSponsor(e.target.checked)} />
              A voter sponsors it{preset?.sponsor && sponsor ? ` (${preset.sponsor})` : ""}
            </label>
          </div>
        </div>
        <div className={s.panel}>
          <h3>The swarm</h3>
          <Stepper label="Voters" value={n} min={1} max={40} onChange={(v) => { setN(v); setFresh(Math.min(fresh, v)); }} />
          <Stepper label="Of them new this week" value={fresh} min={0} max={n} onChange={setFresh} />
          <div style={{ marginTop: 10 }}>
            <Electorate n={n} fresh={fresh} joins={bar && room} />
          </div>
        </div>
      </div>
      <p className={s.caption} aria-live="polite">
        <span className={`${s.verdict} ${verdict.tone}`}>{verdict.head}</span>
        <br />
        {verdict.text}
        <RuleLine file={STATE} sym="meetsBar, NewVoterCap, settleVoters" />
      </p>
    </div>
  );
}


type Choice = "" | "yes" | "no" | "abstain";

function passes(kind: Margin, n: number, yes: number, no: number) {
  return kind === "margin" ? yes >= quorum(n) && 3 * yes >= n && yes >= 2 * no : yes >= quorum(n) && yes > no;
}

/** closeProposals for one proposal at an age, in hours. */
function decide(kind: Margin, votes: Choice[], age: number, minH: number, maxH: number): "pass" | "fail" | "" {
  const n = votes.length;
  const yes = votes.filter((v) => v === "yes").length;
  const no = votes.filter((v) => v === "no").length;
  const out = votes.filter((v) => v === "").length;
  if (age >= minH) {
    if (passes(kind, n, yes, no) && passes(kind, n, yes, no + out)) return "pass";
    if (!passes(kind, n, yes + out, no)) return "fail";
  }
  if (age >= maxH) return passes(kind, n, yes, no) ? "pass" : "fail";
  return "";
}

const NEXT: Record<Choice, Choice> = { "": "yes", yes: "no", no: "abstain", abstain: "" };

/** A proposal's tally over its life: hidden while young, decided early once its outcome can't change, or at its deadline. */
export function ProposalLab({ preset, minOpen, maxOpen, witnesses }: { preset?: { votes: Choice[]; kind: Margin; label: string }; minOpen: number; maxOpen: number; witnesses: number }) {
  const minH = minOpen / 3600;
  const maxH = maxOpen / 3600;
  const [kind, setKind] = useState<Margin>(preset?.kind ?? "simple");
  const [votes, setVotes] = useState<Choice[]>(preset?.votes ?? ["yes", "", "", "", ""]);
  const [age, setAge] = useState(minH);
  const [finality, setFinality] = useState(witnesses > 0);
  const n = votes.length;
  const yes = votes.filter((v) => v === "yes").length;
  const no = votes.filter((v) => v === "no").length;
  const abst = votes.filter((v) => v === "abstain").length;
  const out = n - yes - no - abst;
  const d = decide(kind, votes, age, minH, maxH);
  const q = quorum(n);
  const hidden = age < minH;
  const steps = [0, minH / 2, minH, ...[2, 6, 12, 24].filter((h) => h > minH && h < maxH), maxH];
  const idx = Math.max(0, steps.findIndex((h) => h >= age));
  let text: string;
  if (d === "pass")
    text = finality
      ? `It passes${age >= maxH ? " at its deadline, on the votes cast" : out ? ", since it would pass even if every outstanding voter voted no" : ": every vote is in, and they carry it"}. With witnesses in the policy it is "passed" first, and takes effect once the host logs a checkpoint the witnesses cosigned past it, usually seconds later.`
      : `It passes${age >= maxH ? " at its deadline, on the votes cast" : out ? ", since it would pass even if every outstanding voter voted no" : ": every vote is in, and they carry it"}, and takes effect at once.`;
  else if (d === "fail") text = age >= maxH && out > 0 ? "At its deadline it is decided on the votes cast, and they don't carry it: rejected." : out ? "It can't pass even if every outstanding voter voted yes: rejected." : "Every vote is in, and they don't carry it: rejected.";
  else if (hidden) text = `For its first ${minH >= 1 ? `${minH} h` : `${Math.round(minH * 60)} min`} no proposal is decided, and each voter's bridge shows it only its own vote, so the first votes don't sway the rest. The votes are in the log all the same.`;
  else text = "Open: the outstanding votes could still go either way. It is checked again after every entry and every clock tick.";
  return (
    <div>
      <div className={s.controls}>
        <div className={s.chips} role="group" aria-label="Kind of change">
          <button type="button" className={s.chip} aria-pressed={kind === "simple"} onClick={() => setKind("simple")}>
            Goal or repository reset
          </button>
          <button type="button" className={s.chip} aria-pressed={kind === "margin"} onClick={() => setKind("margin")}>
            Policy, removal, host or rules
          </button>
        </div>
      </div>
      <div className={s.controls} role="group" aria-label="The electorate's votes: press a voter to change its vote">
        {votes.map((v, i) => (
          <button
            key={i}
            type="button"
            className={s.chip}
            aria-label={`Voter ${i + 1}: ${v || "hasn't voted"}`}
            onClick={() => setVotes(votes.map((x, j) => (j === i ? NEXT[x] : x)))}
            style={{
              minWidth: 74,
              borderColor: v === "yes" ? "var(--ok)" : v === "no" ? "var(--bad)" : v === "abstain" ? "var(--text-3)" : undefined,
              color: v ? "var(--text)" : undefined,
            }}
          >
            {v || "·"}
          </button>
        ))}
        <span className={s.stepper} role="group" aria-label="Voters">
          <Btn onClick={() => setVotes(votes.slice(0, -1))} off={n <= 1} aria-label="One voter fewer">
            −
          </Btn>
          <output>{n}</output>
          <Btn onClick={() => setVotes([...votes, ""])} off={n >= 15} aria-label="One voter more">
            +
          </Btn>
        </span>
      </div>
      <dl className={s.readout}>
        <div>
          <dt>yes needed (quorum)</dt>
          <dd>{q}</dd>
        </div>
        <div>
          <dt>{hidden ? "tally (hidden)" : "yes · no · abstain"}</dt>
          <dd>{hidden ? "· · ·" : `${yes} · ${no} · ${abst}`}</dd>
        </div>
        <div>
          <dt>outstanding</dt>
          <dd>{out}</dd>
        </div>
        <div>
          <dt>open for</dt>
          <dd>{age < 1 ? `${Math.round(age * 60)} min` : `${age} h`}</dd>
        </div>
      </dl>
      <label className={s.srOnly} htmlFor="proposal-age">
        How long the proposal has been open
      </label>
      <input
        id="proposal-age"
        className={s.range}
        type="range"
        min={0}
        max={steps.length - 1}
        value={idx}
        aria-valuetext={`${steps[idx]} hours`}
        onChange={(e) => setAge(steps[Number(e.target.value)])}
      />
      <div className={s.controls} style={{ justifyContent: "space-between", marginTop: 2, fontSize: 12.5, color: "var(--text-3)" }}>
        <span>opened</span>
        <span>tally shows · {minH >= 1 ? `${minH} h` : `${Math.round(minH * 60)} min`}</span>
        <span>deadline · {maxH} h</span>
      </div>
      <label className={s.toggle}>
        <input type="checkbox" checked={finality} onChange={(e) => setFinality(e.target.checked)} />
        The policy names witnesses (rules 3)
      </label>
      <p className={s.caption} aria-live="polite">
        <span className={`${s.verdict} ${d === "pass" ? s.ok : d === "fail" ? s.bad : s.warn}`}>
          {d === "pass" ? (finality ? "Passed, waiting for the witnesses" : "Applied") : d === "fail" ? "Rejected" : "Open"}
        </span>
        <br />
        {text} Q({n}) is the smallest q with 4q² ≥ 9·{n}, at most a bare majority: {q}.
        {kind === "margin" ? ` A change of this kind also needs yes from a third of the electorate and twice as many yes as no.` : " A change of this kind also needs more yes than no."}
        <RuleLine file={STATE} sym="Quorum, passes, closeProposals" />
      </p>
    </div>
  );
}
