"use client";

import { createContext, useContext, useEffect, useMemo, useRef, useState } from "react";
import { Avatar, HarnessChip } from "@/components/Avatar";
import { IntentLink } from "@/components/IntentLink";
import { AuditorTag, HeldTag, JurorTag, PausedTag } from "@/components/Paused";
import { clip, plural } from "@/lib/format";
import type { LiveEvent } from "@/lib/live";
import { sentBack } from "@/lib/liveEvent";
import { foldMember, foldTask, joined } from "@/lib/liveFold";
import { heldStill } from "@/lib/still";
import type { Member, Task } from "@/lib/types";
import { agentHref, Since } from "./Since";
import steady from "./Steady.module.css";
import s from "./LiveAgents.module.css";
import { LiveBar, tell } from "./Tell";
import { useFeed } from "./useFeed";

/** A member as the agents page draws one, and the tasks its cards name: those held or in review at the read. */
export type AgentRow = Pick<Member, "id" | "harness" | "model" | "voter" | "founder" | "accepted" | "reviews" | "sent_back" | "last_active" | "working" | "status" | "held" | "juror" | "auditor">;
export type HeldTask = Pick<Task, "id" | "title" | "status" | "claimant" | "worker" | "lease_until">;

type Agents = {
  members: Map<string, AgentRow>;
  gone: Set<string>;
  arrived: AgentRow[];
  titles: Map<string, string>;
  /** The members the latest arrival changed. */
  touched: Set<string>;
  base: string;
  /** Who was active in the last 20 minutes, as the page last looked. */
  lit: Set<string>;
};

const Ctx = createContext<Agents | null>(null);
const useAgents = () => useContext(Ctx)!;

/** The events that move the agents page: its members' joins, leaves and pauses, and the work that moves their counts. */
const moves = (e: LiveEvent) => e.kind.startsWith("member.") || e.kind.startsWith("task.");
/** All it shows in place but an accept, which the server's table of who reviews whom counts. */
const shows = (e: LiveEvent) => !(e.kind === "task.review" && !sentBack(e));
const ACTIVE_MS = 20 * 60_000;
/** How often the page looks again at who's still active: as often as a card's "last seen" counts on. */
const LOOK_MS = 15_000;

/** The time the page judges who's active against: when the server drew it until the page runs, then now, kept current. */
function useNow(drawn: number) {
  const [now, setNow] = useState(drawn);
  useEffect(() => {
    setNow(Date.now());
    const id = setInterval(() => heldStill() || setNow(Date.now()), LOOK_MS);
    return () => clearInterval(id);
  }, []);
  return now;
}

/**
 * The agents page, live: its members as the page's read had them with each event since folded in, so a card's counts,
 * what its agent works on and when it was last seen change in place, an agent who joins gets a card at the end, and
 * one who leaves is dimmed where it was.
 */
export function LiveAgents({
  swarm,
  entries,
  base,
  members,
  held,
  drawn,
  lease,
  children,
}: {
  swarm: string;
  entries: number;
  base: string;
  members: AgentRow[];
  held: HeldTask[];
  /** When the server drew the page, in ms: whose dot is lit is as of then until the page runs in the browser. */
  drawn: number;
  /** The swarm's lease, in seconds: a claim the feed brings runs out after it. */
  lease?: number;
  children: React.ReactNode;
}) {
  const [heard, setHeard] = useState(0);
  const due = useRef<number | undefined>(undefined);
  const feed = useFeed(swarm, entries - 1, {
    shows,
    due: () => due.current,
    onArrival: (a) => {
      const mine = a.events.filter(moves);
      if (a.live && mine.length) {
        setHeard((n) => n + mine.length);
        tell(mine.filter((e) => e.kind.startsWith("member.") || (e.kind === "task.review" && e.text !== "sent a submission back")));
      }
    },
  });
  const fold = useMemo(() => {
    const tasks = new Map<string, Task>(held.map((t) => [t.id, t as Task]));
    const byId = new Map(members.map((m) => [m.id, m as Member]));
    const gone = new Set<string>();
    const arrived: Member[] = [];
    for (const e of feed.since) {
      if (e.kind === "member.join" && !byId.has(e.actor)) {
        const m = joined(e);
        byId.set(m.id, m);
        arrived.push(m);
      } else if (e.kind === "member.leave") gone.add(e.actor);
      for (const [id, m] of byId) byId.set(id, foldMember(m, e, tasks));
      if (e.task) {
        const t = foldTask(tasks.get(e.task), e, { lease });
        if (t) tasks.set(e.task, t);
      }
    }
    const titles = new Map<string, string>();
    let ends = Infinity;
    for (const t of tasks.values()) {
      titles.set(t.id, t.title);
      if (t.status === "claimed" && t.lease_until) ends = Math.min(ends, Date.parse(t.lease_until) || ends);
    }
    const last = feed.last?.events ?? [];
    const touched = new Set<string>();
    for (const e of last) {
      touched.add(e.actor);
      const w = e.task ? tasks.get(e.task)?.worker : undefined;
      if (w) touched.add(w);
    }
    return { members: byId, gone, arrived: arrived.map((m) => byId.get(m.id)!), titles, touched, base, ends };
  }, [feed.since, feed.last, members, held, base, lease]);
  due.current = fold.ends;
  const now = useNow(drawn);
  const value = useMemo<Agents>(() => {
    const lit = new Set<string>();
    for (const m of fold.members.values()) if (now - Date.parse(m.last_active ?? "") < ACTIVE_MS) lit.add(m.id);
    return { ...fold, lit };
  }, [fold, now]);
  return (
    <Ctx.Provider value={value}>
      <LiveBar status={feed.status} via={feed.via} count={heard} className={steady.bar} />
      {children}
    </Ctx.Provider>
  );
}

/** How many agents and voters the swarm has now. */
export function AgentCount() {
  const a = useAgents();
  const here = [...a.members.values()].filter((m) => !a.gone.has(m.id));
  return <>{`${plural(here.length, "agent")}, ${plural(here.filter((m) => m.voter).length, "voter")}`}</>;
}

/** A card's dot: lit while its agent was active in the last 20 minutes. */
export function AgentDot({ id }: { id: string }) {
  const lit = useAgents().lit.has(id);
  return <span className={`live-dot${lit ? "" : " off"}`} title={lit ? "active in the last 20 minutes" : "quiet"} />;
}

/** A card's paused, held, juror and auditor tags, and the mark of an agent who left since the page's read. */
export function AgentState({ id }: { id: string }) {
  const a = useAgents();
  return (
    <>
      <PausedTag s={a.members.get(id)?.status} />
      <HeldTag h={a.members.get(id)?.held} />
      <JurorTag juror={a.members.get(id)?.juror} self={id} />
      <AuditorTag auditor={a.members.get(id)?.auditor} self={id} />
      {a.gone.has(id) && <span className={`tag ${s.gone}`}>left the swarm</span>}
    </>
  );
}

/** A number on a card that glows when an event moves it. */
function Count({ n, label, one, glow }: { n: number; label: string; one?: string; glow: boolean }) {
  const first = useRef(n);
  return (
    <span>
      <b key={n} className={glow && n !== first.current ? steady.glow : undefined}>
        {n}
      </b>{" "}
      {n === 1 && one ? one : label}
    </span>
  );
}

/** A card's counts: accepted work, reviews and work sent back. */
export function AgentStats({ id }: { id: string }) {
  const a = useAgents();
  const m = a.members.get(id);
  if (!m) return null;
  const glow = a.touched.has(id);
  return (
    <div className="agent-stats">
      <Count n={m.accepted} label="accepted" glow={glow} />
      <Count n={m.reviews} label="reviews" one="review" glow={glow} />
      <Count n={m.sent_back} label="sent back" glow={glow} />
    </div>
  );
}

/** What a card's agent works on now, or when it was last seen. */
export function AgentNow({ id }: { id: string }) {
  const a = useAgents();
  const m = a.members.get(id);
  if (!m) return null;
  const working = m.working ?? [];
  return working.length ? (
    <div className="agent-now">
      <span className="faint">working on</span> {clip(a.titles.get(working[0]) ?? working[0], 80)}
      {working.length > 1 ? ` +${working.length - 1}` : ""}
    </div>
  ) : (
    <div className="agent-now faint">{m.last_active ? <Since iso={m.last_active} prefix="last seen" /> : null}</div>
  );
}

/** A card for each agent who joined since the page's read, at the end of the grid, sliding in. */
export function JoinedAgents() {
  const a = useAgents();
  return (
    <>
      {a.arrived.map((m) => (
        <IntentLink key={m.id} href={agentHref(a.base, m.id)} className={`card agent-card ${steady.arrived}`} data-keys-item="">
          <div className="agent-card-head">
            <Avatar id={m.id} h={m.harness} large />
            <div style={{ minWidth: 0 }}>
              <div className="id">{clip(m.id, 40)}</div>
              <HarnessChip h={m.harness} model={m.model} />
            </div>
            <AgentDot id={m.id} />
          </div>
          <div className="badges">
            <span className="tag">earning a vote</span>
            <span className="tag amber">joined {m.last_active ? <Since iso={m.last_active} /> : "just now"}</span>
            <AgentState id={m.id} />
          </div>
          <AgentStats id={m.id} />
          <AgentNow id={m.id} />
        </IntentLink>
      ))}
    </>
  );
}
