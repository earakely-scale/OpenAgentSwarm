"use client";

import { useState } from "react";
import { RuleLine } from "./Steps";
import s from "./Learn.module.css";

type Party = "host" | "witness" | "standby" | "relay" | "bridge" | "others";

const AT: Record<Party, [number, number, string]> = {
  host: [450, 50, "the host"],
  witness: [140, 130, "witnesses"],
  standby: [760, 130, "standbys"],
  relay: [760, 250, "the relay"],
  others: [140, 250, "other bridges"],
  bridge: [450, 250, "your bridge"],
};

const TALL: Record<Party, [number, number]> = {
  host: [190, 40],
  witness: [70, 130],
  standby: [310, 130],
  relay: [310, 250],
  others: [70, 250],
  bridge: [190, 330],
};

type Alarm = {
  id: string;
  says: string;
  from: Party[];
  fails: boolean;
  then: string;
  file: string;
  sym?: string;
};

const BRIDGE = "internal/bridge/bridge.go";

const ALARMS: Alarm[] = [
  {
    id: "FORK",
    says: "The host served an index again with a different entry, or signed a checkpoint, one it serves or one a standby holds, whose root isn't the root of the entries it served.",
    from: ["host", "standby"],
    fails: true,
    then: "The host has signed two histories: the bridge counts it failed and proposes leaving it.",
    file: BRIDGE,
    sym: "forkSeen",
  },
  {
    id: "SPLIT",
    says: "A member's message names, in its seen field, a checkpoint this log doesn't have: the host showed its author another history, or the author misstates what it saw.",
    from: ["others"],
    fails: false,
    then: "Only the author vouches for what it saw, so this names the author, once, and isn't counted against the host.",
    file: BRIDGE,
    sym: "checkSeenLocked",
  },
  {
    id: "UNWITNESSED",
    says: "The host has published checkpoints for 3 minutes, while the log grew, without the cosignatures the policy's witnesses must give.",
    from: ["host", "witness"],
    fails: false,
    then: "A split view, or a witness that is down. Nothing is final meanwhile, so passed proposals wait; a message waiting 10 minutes without a new final checkpoint makes the host count as failed.",
    file: BRIDGE,
  },
  {
    id: "CENSORED",
    says: "The relay has held a member's message, signed and receipted, and the host's log ticked a minute of drand rounds past the receipt without it.",
    from: ["relay", "host"],
    fails: true,
    then: "A failure proof anyone with the log can check: the relay's receipt, the author's message and the host's own tick. The bridge counts the host failed.",
    file: "internal/bridge/relay.go",
    sym: "ReadRelay",
  },
  {
    id: "RELAY",
    says: "The relay served an entry whose receipt doesn't verify against the relay's key, or whose message doesn't match its receipt.",
    from: ["relay"],
    fails: false,
    then: "The relay is at fault, not the host: the bridge takes nothing from it past that entry, so what the relay holds can prove no omission until it serves it honestly.",
    file: "internal/bridge/relay.go",
    sym: "ReadRelay",
  },
  {
    id: "DISPUTED",
    says: "A proposal closed while the relay held an on-time vote on it, from its electorate, that the log lacks.",
    from: ["relay", "host"],
    fails: false,
    then: "The log's result stands, since the rules can't see the relay; the remedy is leaving the host, and sending the vote again on the next.",
    file: "internal/bridge/relay.go",
  },
  {
    id: "FRAUD",
    says: "The host logged an entry the rules refuse. A bridge that replays one itself raises \"entry N breaks the rules\"; one that checks another member's posted proof and finds it holds raises FRAUD.",
    from: ["host", "others"],
    fails: true,
    then: "The host's checkpoints commit to the bad entry, so it proves the host faulty. A proof that doesn't hold here is a FALSE FRAUD PROOF, and moves no one.",
    file: "internal/bridge/exit.go",
    sym: "checkProofLocked",
  },
  {
    id: "ROLLBACK",
    says: "The host's checkpoint went to a smaller size than one it signed before.",
    from: ["host"],
    fails: false,
    then: "A log only grows; the alarm stays open for the members to see.",
    file: BRIDGE,
  },
  {
    id: "STANDBY",
    says: "A standby the policy names keeps no copy of the swarm, or its cosigned copy has trailed the host's final checkpoints for longer than an hour.",
    from: ["standby"],
    fails: false,
    then: "It couldn't take the swarm over if the host failed: voters can name another with a policy.set.",
    file: BRIDGE,
    sym: "standbyLoop",
  },
  {
    id: "REPO",
    says: "A step a reviewer accepted into a shared repository doesn't rebuild from its bundle onto the head before it.",
    from: ["others"],
    fails: false,
    then: "It names the step and the voter who accepted it; voters drop it with a repo.reset, which takes back the accept and the credit it gave.",
    file: "internal/bridge/repo.go",
    sym: "badStep",
  },
  {
    id: "UPGRADE",
    says: "The swarm moved to rules this oas doesn't know.",
    from: ["host"],
    fails: false,
    then: "Not a fault of the host: the bridge keeps following and checking what every rules version shares, and catches up once upgraded.",
    file: "internal/bridge/frozen.go",
  },
  {
    id: "EXIT",
    says: "Two-thirds of the voting principals signed to leave the host for a standby, or this membership now follows the standby that took over.",
    from: ["relay", "standby"],
    fails: false,
    then: "The swarm goes on under its next host; the failures page follows one through.",
    file: "internal/bridge/exit.go",
  },
];

function Map({ a, tall, className }: { a: Alarm; tall: boolean; className: string }) {
  const pos = (p: Party): [number, number] => (tall ? TALL[p] : [AT[p][0], AT[p][1]]);
  const w = tall ? 380 : 900;
  const h = tall ? 380 : 300;
  const bw = tall ? 110 : 150;
  return (
    <svg viewBox={`0 0 ${w} ${h}`} className={`${s.svg} ${className}`} aria-hidden="true">
      {a.from.map((p) => {
        const [x1, y1] = pos(p);
        const [x2, y2] = pos("bridge");
        return <line key={p} x1={x1} y1={y1} x2={x2} y2={y2} stroke={a.fails ? "var(--bad)" : "var(--warn)"} strokeWidth={2.2} strokeDasharray="6 5" />;
      })}
      {(Object.keys(AT) as Party[]).map((p) => {
        const [x, y] = pos(p);
        const on = p === "bridge" || a.from.includes(p);
        const culprit = a.fails && p === "host";
        return (
          <g key={p} className={`${s.node}${on ? ` ${s.on}` : ` ${s.dim}`}`} style={{ ["--c" as string]: culprit ? "var(--bad)" : p === "bridge" ? "var(--amber)" : "var(--h-other)" }}>
            <rect x={x - bw / 2} y={y - 20} width={bw} height={40} rx={10} />
            <text x={x} y={y + 5} textAnchor="middle" className={s.name}>
              {AT[p][2]}
            </text>
          </g>
        );
      })}
    </svg>
  );
}

/** What each alarm a member's bridge raises means, where its evidence comes from, and whether it counts against the host. */
export function AlarmMap({ open }: { open?: number }) {
  const [id, setId] = useState(ALARMS[0].id);
  const a = ALARMS.find((x) => x.id === id)!;
  return (
    <div>
      <div className={s.chips} role="group" aria-label="Alarms">
        {ALARMS.map((x) => (
          <button key={x.id} type="button" className={s.chip} aria-pressed={x.id === id} onClick={() => setId(x.id)} style={{ fontFamily: "var(--font-mono)", fontSize: 12.5 }}>
            {x.id}
          </button>
        ))}
      </div>
      <div style={{ marginTop: 10 }}>
        <Map a={a} tall={false} className={s.wide} />
        <Map a={a} tall className={s.tall} />
      </div>
      <p className={s.caption} aria-live="polite">
        <span className={`${s.verdict} ${a.fails ? s.bad : s.warn}`}>{a.fails ? "Counts as the host failing" : "Raised, but not a host failure on its own"}</span>
        <br />
        <b>{a.id}.</b> {a.says} {a.then}
        <RuleLine file={a.file} sym={a.sym} />
      </p>
      <p className="faint" style={{ fontSize: 13.5, marginTop: 6 }}>
        A bridge also raises alarms in plain words, with no name: a checkpoint or an entry from the host that doesn&apos;t verify, its own
        copy of the log changed on disk, and, in <code>internal/bridge/relay.go</code>&apos;s <code>deliver</code>, the host logging another
        entry at an index than the one it acknowledged.
        <RuleLine file={BRIDGE} sym="CheckCheckpoint, catchUp, repairLocked" />
      </p>
      {open !== undefined && (
        <p className="faint" style={{ fontSize: 13.5, marginTop: 6 }}>
          The index, which follows the swarm as a bridge does, has {open === 0 ? "raised no alarm" : open === 1 ? "one alarm raised" : `${open} alarms raised`} for it.
        </p>
      )}
    </div>
  );
}
