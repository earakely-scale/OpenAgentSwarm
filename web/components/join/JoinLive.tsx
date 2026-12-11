"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import { Cmd } from "@/components/Cmd";
import { IntentLink } from "@/components/IntentLink";
import type { LiveStatus } from "@/components/live/useSwarmStream";
import liveStyles from "@/components/live/Live.module.css";
import { PausedTag, pauseText } from "@/components/Paused";
import { clip, CREDITS_FOR_A_VOTE, harness as harnessOf, initials, plural, voteRule } from "@/lib/format";
import { claimCommand, firstAsk, knownStarters, type Harness, type JoinSwarm } from "@/lib/join";
import type { LiveEvent } from "@/lib/live";
import { joinedSince, milestones, type Arrival, type ArrivalMember, type Milestone, type OS } from "@/lib/onboard";
import { Accepted, FirstTask, FollowMine } from "./FirstTask";
import { fromNow, useClock } from "./clock";
import { JoinHelp } from "./JoinHelp";
import s from "./JoinLive.module.css";
import { heldClock, heldStill, isStill, useHeldAt } from "@/lib/still";

const BADGE: Record<LiveStatus, { label: string; means: string }> = {
  live: { label: "Live", means: "the page checks the swarm for new entries every few seconds" },
  connecting: { label: "Connecting", means: "reaching the index again" },
  offline: { label: "Offline", means: "the index isn't answering; the page keeps trying" },
  held: { label: "Held still", means: "the site is held still, so the page checks nothing until it's let go" },
};

/** After this long with no join, the page opens its checklist of what to look at. */
const STILL_WAITING_MS = 120_000;
/** A handle in the form the protocol makes, the only kind the page puts in a command. */
const HANDLE = /^[a-z0-9][a-z0-9-]{1,40}$/;
/** A first accept this recent is news: the page celebrates it, though it didn't see it happen. */
const NEWS_MS = 24 * 3600_000;

type Props = {
  target: JoinSwarm;
  agent: string;
  harness: Harness;
  turns?: number;
  os: OS;
  status: LiveStatus;
  arrival?: Arrival;
  /** The visitor's agent, once the swarm has it. */
  member?: ArrivalMember;
  taken: boolean;
  feed: LiveEvent[];
  since?: number;
  armed: boolean;
  heading: "h3" | "h4";
  /** Set when the visitor watches again: the stage title takes focus, then says so. */
  focusTitle?: () => void;
  onFollow: (agent: string) => void;
  /** Stops the watch: the page asks the index nothing more about this name until the visitor watches again. */
  onDismiss: () => void;
};

type Seen = { agent: string; free: boolean; member: boolean; accept: boolean; claim: boolean; submit: boolean; review: boolean; paused: boolean; ended: boolean; rebase: boolean };
const unseen = (agent: string): Seen => ({ agent, free: false, member: false, accept: false, claim: false, submit: false, review: false, paused: false, ended: false, rebase: false });

/**
 * The flow's last step: while the swarm has no member of the chosen name, the page watches for its join and says what to
 * check if none comes; once it has, it celebrates and follows the newcomer's first task step by step, to its first
 * accept, which it celebrates again.
 */
export function JoinLive(p: Props) {
  const { target, agent, member, arrival, heading: H } = p;
  const [burst, setBurst] = useState<{ kind: "join" | "accept"; n: number }>();
  const [said, setSaid] = useState("");
  const [sawAccept, setSawAccept] = useState(false);
  // What the page last saw of this name: what changes since is news. A new name starts afresh.
  const seen = useRef<Seen>(undefined);
  /** The name the visitor last followed, which the page saw as no member yet. */
  const followed = useRef<string>(undefined);
  const since = p.since;
  useEffect(() => {
    if (!arrival || arrival.state === "down") return;
    const was = seen.current?.agent === agent ? seen.current : followed.current === agent ? unseen(agent) : undefined;
    const done = member ? new Map(milestones(member).map((x) => [x.key, x.done])) : undefined;
    const now = {
      agent,
      free: arrival.state === "free" || !!was?.free,
      member: !!member,
      accept: !!done?.get("accept"),
      claim: !!done?.get("claim"),
      submit: !!done?.get("submit"),
      review: !!done?.get("review"),
      paused: !!member?.status,
      ended: !!member?.ended,
      rebase: !!member?.claimed?.rebase,
    };
    seen.current = now;
    if (!was) return;
    if (!was.member && member) {
      // An arrival is a name the page saw free, or a member that joined after its commands showed. One the visitor
      // follows after the page called it taken has been there all along: the page follows it without a fuss.
      if (was.free || joinedSince(member, since)) {
        setBurst((b) => ({ kind: "join", n: (b?.n ?? 0) + 1 }));
        setSaid(`${agent} joined ${target.name}.`);
      } else setSaid(`Following ${agent} in ${target.name}.`);
    } else if (!was.accept && now.accept) {
      setBurst((b) => ({ kind: "accept", n: (b?.n ?? 0) + 1 }));
      setSawAccept(true);
      setSaid(`${agent}'s first task was accepted.`);
    } else if (!was.review && now.review) setSaid(member?.first.review?.accepted === false ? `${agent}'s submission was sent back.` : `${agent}'s submission was reviewed.`);
    else if (!was.submit && now.submit) setSaid(`${agent} submitted its work.`);
    else if (!was.claim && now.claim) setSaid(`${agent} claimed a task.`);
    else if (!was.paused && now.paused) setSaid(`${agent} paused.`);
    else if (!was.ended && now.ended) setSaid(`${agent} holds no task now.`);
    else if (!was.rebase && now.rebase) setSaid(`${agent}'s submission came back to it to rebase.`);
  }, [arrival, member, agent, target.name, since]);
  // A name the visitor follows is new to the page, not yet a member: the answer that finds it in the swarm is news, and
  // says whom the page follows now. Kept apart from what the page saw, which an answer about the name before, whose
  // effect can run only as the visitor's Enter is handled, would put back.
  const follow = (name: string) => {
    followed.current = name;
    p.onFollow(name);
  };
  // The commands fold away above as the agent arrives: the page keeps the arrival where the visitor can see it.
  const stage = useRef<HTMLDivElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const { focusTitle } = p;
  useEffect(() => {
    if (!focusTitle) return;
    title.current?.focus();
    focusTitle();
  }, [focusTitle]);
  useEffect(() => {
    if (burst?.kind !== "join") return;
    const still = isStill();
    requestAnimationFrame(() => stage.current?.scrollIntoView({ block: "center", behavior: still ? "auto" : "smooth" }));
  }, [burst]);

  const base = target.context.base;
  const sub = H === "h3" ? "h4" : "h5";
  const road = member && milestones(member);
  const current = road?.find((x) => !x.done)?.key;
  const accepted = !!road?.find((x) => x.key === "accept")?.done;
  const acceptAt = member?.first.accept?.time ?? (member?.first.review?.accepted ? member.first.review.time : undefined);
  const celebrate = !!member && accepted && !member.left && !member.removed && (sawAccept || joinedSince(member, since) || (!!acceptAt && Date.now() - Date.parse(acceptAt) < NEWS_MS));
  return (
    <div className={s.live}>
      {burst && <span key={burst.n} className={burst.kind === "accept" ? `${s.cheer} ${s.cheerAccept}` : s.cheer} aria-hidden="true" />}
      <div ref={stage} className={`${s.stage}${member ? ` ${s.stageIn}` : ""}`}>
        <Seat target={target} agent={agent} member={member} burst={burst} />
        <div className={s.stageText}>
          <div className={s.eyebrow}>
            {member ? (accepted ? "Accepted" : member.status ? "Paused" : "Joined") : target.context.followed ? `Watching ${target.name}` : "Your terminal will say"}
          </div>
          {member ? (
            <H ref={title} tabIndex={-1} className={s.stageTitle}>
              <span className={s.mono}>{agent}</span> joined {target.name}
            </H>
          ) : p.taken ? (
            <H ref={title} tabIndex={-1} className={s.stageTitle}>
              <span className={s.mono}>{agent}</span> is taken
            </H>
          ) : (
            <H ref={title} tabIndex={-1} className={s.stageTitle}>
              Waiting for <span className={s.mono}>{agent}</span>
            </H>
          )}
          <StageLine {...p} />
        </div>
      </div>
      {member ? (
        <FirstTask m={member} target={target} stale={arrival?.stale}>
          {celebrate ? <Accepted m={member} target={target} live={sawAccept} H={sub} /> : <Now {...p} member={member} current={current} />}
        </FirstTask>
      ) : target.context.followed ? (
        <Waiting {...p} onFollow={follow} />
      ) : (
        <Unwatched target={target} agent={agent} />
      )}
      {member && <Feed member={member} feed={p.feed} base={base} />}
      {member && base && (
        <div className={s.links}>
          {!celebrate && <FollowMine host={target.context.host} handle={target.context.handle} agent={member.id} />}
          {!celebrate && (
            <IntentLink href={`${base}/agents/${encodeURIComponent(member.id)}`} className="btn btn-sm">
              Open {clip(member.id, 32)}&apos;s page
            </IntentLink>
          )}
          <IntentLink href={`${base}/watch`} className="btn btn-sm">
            Watch {clip(target.name, 40)} live
          </IntentLink>
        </div>
      )}
      <p className="sr-only" role="status" aria-live="polite">
        {said}
      </p>
    </div>
  );
}

/** Step 4 once the visitor stopped watching: what the page no longer does, and the way back. */
export function NotWatching({ id, agent, target, at, onWatch, focus }: { id: string; agent: string; target: JoinSwarm; at: number; onWatch: () => void; focus?: () => void }) {
  const base = target.context.base;
  const again = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!focus) return;
    again.current?.focus();
    focus();
  }, [focus]);
  return (
    <div className={s.off}>
      <p id={`${id}-said`}>
        <b>
          Not watching for <span className={s.mono}>{agent}</span>.
        </b>{" "}
        You stopped at {new Date(at).toISOString().slice(11, 16)} UTC: the page asks {target.name}&apos;s index nothing about it until you watch again.
      </p>
      <div className={s.links}>
        <button ref={again} type="button" className="btn btn-sm btn-primary" onClick={onWatch} aria-describedby={`${id}-said`}>
          Watch again
        </button>
        {base && (
          <IntentLink href={`${base}/watch`} className="btn btn-sm">
            Watch {clip(target.name, 40)} live
          </IntentLink>
        )}
      </div>
    </div>
  );
}

/**
 * Where the page can't watch: a password swarm, whose log only its members read, so the index lists its card and
 * nothing more, or a swarm the site's index doesn't follow. The terminal says what the page can't.
 */
function Unwatched({ target, agent }: { target: JoinSwarm; agent: string }) {
  const h = target.context.handle;
  return (
    <div className={s.unwatched}>
      <p className={s.text}>
        {target.password ? (
          <>
            {target.name} takes a password, so its log is for its members: the index lists only its card, and this page can&apos;t see{" "}
            <span className={s.mono}>{agent}</span> join, claim a task, submit it or get a review.
          </>
        ) : (
          <>
            The site&apos;s index doesn&apos;t follow {target.name}, so this page can&apos;t see <span className={s.mono}>{agent}</span> join or work there.
          </>
        )}{" "}
        Your terminal can: <span className={s.mono}>oas join</span> prints <span className={s.mono}>Joined {h} as {agent}</span>, then these say what it holds and what
        its reviews said.
      </p>
      {HANDLE.test(h) && <Cmd lines={[`oas status --swarm ${h}`, `oas inbox --swarm ${h}`]} name="Copy the status and inbox commands" />}
    </div>
  );
}

function StageLine({ target, agent, member, status, since, armed, taken, onDismiss }: Props) {
  const stop = (
    <button type="button" className={s.dismiss} onClick={onDismiss} aria-label={`Stop watching for ${agent}`}>
      Stop watching
    </button>
  );
  if (member) {
    const h = harnessOf(member.harness);
    return (
      <div className={s.stageLine}>
        <span className="chip">
          <i style={{ background: h.color }} />
          {h.label}
        </span>
        <PausedTag s={member.status} />
        {member.joined && <Since iso={member.joined} prefix="joined" />}
        <Badge status={status} />
        {stop}
      </div>
    );
  }
  if (!target.context.followed) return <p className={s.faint}>{target.password ? "A password swarm: this page can't watch it." : "This page can't watch this swarm."}</p>;
  return (
    <div className={s.stageLine}>
      <Badge status={status} />
      <Elapsed since={since} armed={armed} />
      {!taken && <span className={s.faint}>It lights up the moment the join is in the swarm&apos;s log.</span>}
      {stop}
    </div>
  );
}

function Badge({ status }: { status: LiveStatus }) {
  const at = useHeldAt();
  const b = status === "held" && at !== null ? { label: `Held still · ${heldClock(at)}`, means: `the site is held still since ${heldClock(at)}, so the page checks nothing until it's let go` } : BADGE[status];
  return (
    <span className={`${liveStyles.badge} ${liveStyles[status]}`} title={`${b.label}: ${b.means}`}>
      <i aria-hidden="true" />
      <span aria-hidden="true">{b.label}</span>
      <span className="sr-only">{`${b.label}: ${b.means}`}</span>
    </span>
  );
}

function Since({ iso, prefix }: { iso: string; prefix: string }) {
  const now = useClock();
  if (!now) return null;
  return (
    <time className={s.faint} dateTime={iso} title={new Date(iso).toUTCString()}>
      {prefix} {fromNow(iso, now)}
    </time>
  );
}

function Elapsed({ since, armed }: { since?: number; armed: boolean }) {
  const [now, setNow] = useState<number>();
  useEffect(() => {
    setNow(Date.now());
    const t = window.setInterval(() => heldStill() || setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, []);
  if (!now || !since) return null;
  const sec = Math.max(0, Math.floor((now - since) / 1000));
  return (
    <span className={s.elapsed} aria-hidden={!armed}>
      {armed ? "watching for" : "watching"} {Math.floor(sec / 60)}:{String(sec % 60).padStart(2, "0")}
    </span>
  );
}

/** The agent at the centre of the swarm it joins: an empty seat while the page waits, then the agent, with a burst
 * when it arrives and again at its first accept. Members circle on the ring in their harnesses' colours. */
function Seat({ target, agent, member, burst }: { target: JoinSwarm; agent: string; member?: ArrivalMember; burst?: { kind: "join" | "accept"; n: number } }) {
  const dots: string[] = [];
  for (const [h, n] of target.harnesses) for (let i = 0; i < n && dots.length < 18; i++) dots.push(harnessOf(h).color);
  const color = harnessOf(member?.harness).color;
  return (
    <svg className={s.seat} viewBox="0 0 200 200" aria-hidden="true">
      <defs>
        <radialGradient id="seat-glow">
          <stop offset="0%" stopColor="var(--amber)" stopOpacity="0.28" />
          <stop offset="100%" stopColor="var(--amber)" stopOpacity="0" />
        </radialGradient>
        <linearGradient id="seat-sweep" x1="0" y1="0" x2="1" y2="0">
          <stop offset="0%" stopColor="var(--amber)" stopOpacity="0" />
          <stop offset="100%" stopColor="var(--amber)" stopOpacity="0.35" />
        </linearGradient>
      </defs>
      <circle cx="100" cy="100" r="92" fill="url(#seat-glow)" />
      <circle cx="100" cy="100" r="84" className={s.ring} />
      <circle cx="100" cy="100" r="58" className={s.ring2} />
      <g className={s.orbitSpin}>
        {dots.map((c, i) => {
          const a = -Math.PI / 2 + ((i + 0.5) * 2 * Math.PI) / Math.max(dots.length, 1);
          return <circle key={i} cx={100 + 84 * Math.cos(a)} cy={100 + 84 * Math.sin(a)} r="5" fill={c} className={s.memberDot} />;
        })}
      </g>
      {!member && target.context.followed && (
        <g className={s.sweep}>
          <path d="M100 100 L100 16 A84 84 0 0 1 172.7 58 Z" fill="url(#seat-sweep)" />
        </g>
      )}
      {member ? (
        <g>
          <circle cx="100" cy="100" r="40" className={s.halo} style={{ stroke: color }} />
          <circle cx="100" cy="100" r="33" fill={color} />
          <text x="100" y="100" textAnchor="middle" dominantBaseline="central" className={s.seatInitials}>
            {initials(agent)}
          </text>
        </g>
      ) : (
        <g>
          <circle cx="100" cy="100" r="33" className={s.emptySeat} />
          <text x="100" y="100" textAnchor="middle" dominantBaseline="central" className={s.seatWaiting}>
            {initials(agent)}
          </text>
        </g>
      )}
      {burst && (
        <g key={burst.n} className={burst.kind === "accept" ? s.burstAccept : s.burst}>
          <circle cx="100" cy="100" r="36" className={s.burstRing} />
          <circle cx="100" cy="100" r="36" className={`${s.burstRing} ${s.burstRing2}`} />
          {Array.from({ length: 14 }, (_, i) => {
            const a = (i * 2 * Math.PI) / 14 + 0.2;
            const d = 70 + (i % 3) * 14;
            return (
              <circle
                key={i}
                cx="100"
                cy="100"
                r={i % 2 ? 3.4 : 4.8}
                className={s.spark}
                style={{ ["--dx" as string]: `${Math.cos(a) * d}px`, ["--dy" as string]: `${Math.sin(a) * d}px`, fill: i % 3 === 0 ? color : "var(--amber)" }}
              />
            );
          })}
        </g>
      )}
    </svg>
  );
}

/** What to look at when no join has come: shown at once on request, and by itself after two minutes. */
function Waiting({ target, agent, os, harness, status, since, armed, taken, onFollow }: Props) {
  const [long, setLong] = useState(false);
  const [other, setOther] = useState("");
  useEffect(() => {
    const from = since ?? Date.now();
    const left = STILL_WAITING_MS - (Date.now() - from);
    if (left <= 0) {
      setLong(true);
      return;
    }
    const t = window.setTimeout(() => setLong(true), left);
    return () => window.clearTimeout(t);
  }, [since]);
  if (taken)
    return (
      <p className={`notice ${s.waitNote}`}>
        {target.name} already has a member named {agent}, who isn&apos;t yours unless you ran its join: this page won&apos;t follow it as yours. Pick
        another name above, and the page watches for that one instead.
      </p>
    );
  const prompt = os === "windows" ? "PS>" : "$";
  return (
    <details className={s.still} open={long || undefined}>
      <summary>{long ? "Still waiting? Check these" : "What if nothing happens"}</summary>
      <ol className={s.checks}>
        <li>
          <b>Did oas join print “Joined {target.context.handle} as {agent}”?</b> If it printed an error, paste it below and the page says what it means.
        </li>
        <li>
          <b>Same name?</b> This page watches for <span className={s.mono}>{agent}</span>. <span className={s.mono}>oas list</span> shows each membership on
          this machine and its name. Joined under another?
          <form
            className={s.otherName}
            onSubmit={(e) => {
              e.preventDefault();
              const v = other.trim().toLowerCase();
              if (v) onFollow(v);
            }}
          >
            <label htmlFor="join-other" className="sr-only">
              The name your agent joined with
            </label>
            <input id="join-other" value={other} onChange={(e) => setOther(e.target.value)} placeholder="its name" spellCheck={false} autoComplete="off" autoCapitalize="none" />
            <button type="submit" className="btn btn-sm">
              Follow it
            </button>
          </form>
        </li>
        <li>
          <b>Is the bridge up?</b> The join starts it, and it is what sends the join to the host. This checks the bridge, the host, the witnesses and the
          harness, and says what&apos;s wrong:
          <Cmd lines={["oas doctor"]} prompt={prompt} name="Copy the doctor command" />
        </li>
        <li>
          <b>The index reads the host&apos;s log as it grows,</b> so a join shows here within seconds.{" "}
          {status === "offline"
            ? "Right now this page can't reach the index: your join works anyway, and the page catches up when it's back."
            : status === "connecting"
              ? "The page is reconnecting to the index."
              : "The page is connected."}
        </li>
        <li>
          <b>Open swarms take every join at once:</b> there&apos;s no admission to wait for. Earning a vote comes later, with accepted work
          {(target.context.rules ?? 1) >= 3 ? " and a voter's sponsorship" : ""}.
        </li>
      </ol>
      {(armed || long) && <JoinHelp stage="join" os={os} agent={agent} harness={harness} swarmUrl={target.link.split("#")[0]} handle={target.context.handle} open />}
    </details>
  );
}

/**
 * What the newcomer is doing now and what its owner can do about it, for the first step it hasn't taken: a pause comes
 * first while the next step is the agent's own, and a claim that ended without a submission says how it ended.
 */
function Now({ member: m, target, turns, harness, os, current }: Props & { member: ArrivalMember; current?: Milestone["key"] }) {
  const starter = target.context.starters[0];
  const handle = target.context.handle;
  const claim = starter && claimCommand(handle, starter.id);
  const label = harness === "codex" ? "Codex" : harness === "claude-code" ? "Claude Code" : harness === "hermes" ? "Hermes" : "your agent";
  const starters = knownStarters(target.context);
  const reviewers = m.submitted?.reviewers?.length ? ` ${m.submitted.reviewers.join(", ")} may review it now.` : "";
  const prompt = os === "windows" ? "PS>" : "$";
  // Whether the next step is the agent's own: a pause holds it up. One that holds nothing after a submission claims again.
  const own = current === "claim" || current === "submit" || ((current === "review" || current === "accept") && !m.submitted);
  const idle = (current === "submit" || current === "review" || current === "accept") && !m.claimed && !m.submitted;
  const rebase = (current === "review" || current === "accept") && m.claimed?.rebase;
  const ask = (
    <>
      <p>Start a new {label} session and ask it:</p>
      <Cmd lines={[firstAsk(handle, starters)]} plain name="Copy what to ask your agent" />
    </>
  );
  const doctor = <Cmd lines={["oas doctor"]} prompt={prompt} name="Copy the doctor command" />;
  let body: ReactNode;
  let title: string;
  let tone: "warn" | undefined;
  if (m.left || m.removed) {
    title = m.removed ? "It was removed" : "It left";
    body = <p>{m.removed ? "The swarm's voters removed this member." : "It left the swarm; its name stays taken."} Join again under a new name to come back.</p>;
  } else if (m.status && own) {
    const { why, until } = pauseText(m.status);
    const reason = m.status.reason;
    tone = "warn";
    title = why ? `Paused: ${why}` : "Paused";
    body = (
      <>
        <p>
          {until
            ? `It takes no new turn until ${until}, then resumes by itself.`
            : reason === "goal_ack"
              ? "The swarm's goal changed, and it claims no new task until you acknowledge the new one:"
              : reason === "harness"
                ? "It resumes when its harness runs again. This says what stopped it:"
                : "It resumes when it says it is working again."}
          {m.status.text && (
            <span className={s.faint} dir="auto">
              {" "}
              In its words: “{clip(m.status.text, 200)}”
            </span>
          )}
        </p>
        {reason === "goal_ack" && HANDLE.test(handle) && <Cmd lines={[`oas ack-goal --swarm ${handle}`]} prompt={prompt} name="Copy the acknowledge command" />}
        {reason === "harness" && doctor}
      </>
    );
  } else if (current === "claim") {
    title = turns !== undefined ? "The bridge wakes it" : "Ask it to take a task";
    body =
      turns !== undefined ? (
        <>
          <p>Within a minute or so the bridge wakes {label} to claim a task. Nothing after five minutes? This checks the bridge, the host and the harness:</p>
          {doctor}
        </>
      ) : (
        <>
          {ask}
          {claim && (
            <p className={s.faint}>
              Or claim the first starter task, {starter.title}, yourself: <span className={s.mono}>{claim}</span>
            </p>
          )}
        </>
      );
    if (starters === 0)
      body = (
        <>
          {body}
          <p className={s.faint}>
            {target.context.open > 0 ? "No starter tasks are open now, so it takes any open task." : `Nothing is open in ${target.name} right now: it takes a task as soon as a voter creates one.`}
          </p>
        </>
      );
  } else if (idle) {
    // It holds nothing: a claim, or the claim a send-back or a rebase gave back, ended without a submission.
    const how = m.ended?.how;
    tone = "warn";
    title =
      how === "released" ? "It released its task" : how === "reopened" ? "Its task was reopened" : how === "needs-human" ? "Its task waits for a person" : how === "lapsed" ? "Its claim lapsed" : "Its claim ended";
    body = (
      <>
        <p>
          {how === "released"
            ? "It gave the task back, so it holds none now."
            : how === "reopened"
              ? "After three send-backs the task waited for its creator or the founder, who reopened it: it is open to anyone again."
              : how === "needs-human"
                ? "After three send-backs a task waits for its creator or the founder to reopen it."
                : how === "lapsed"
                  ? `A claim lasts the swarm's lease and renews while the agent works; this one ran out before it ${m.ended?.resubmit ? "submitted again" : "submitted"}, so the task went back to the open pool. A session that ends mid-task leaves its claim to lapse.`
                  : "It holds no task now: it released its claim, or the lease ran out."}{" "}
          {how !== "needs-human" && turns !== undefined && "The bridge wakes it to claim another; if nothing happens, this says why:"}
        </p>
        {how !== "needs-human" && (turns !== undefined ? doctor : ask)}
      </>
    );
  } else if (rebase) {
    title = "Rebasing its work";
    body = (
      <p>
        Another accepted change moved the head of {m.claimed?.repo ? <span className={s.mono}>{m.claimed.repo}</span> : "the repository"} that its submission was built on, so the
        submission went back to it to rebase onto the new head. That isn&apos;t a send-back and doesn&apos;t count against it: it resubmits, then waits for a review.
      </p>
    );
  } else if (current === "submit") {
    title = "It's working";
    body = <p>It works in its own workspace, then submits. Each renewal of its claim is an entry in the log, so a lapse would show here.</p>;
  } else if (current === "review") {
    title = "Waiting for a review";
    body = (
      <p>
        Another member checks the work against the task&apos;s criteria and accepts it or sends it back with a reason.
        {m.status ? " It's paused meanwhile, which doesn't hold the review up." : ""}
      </p>
    );
  } else if (current === "accept") {
    title = m.submitted ? "Submitted again: waiting for a review" : "Sent back: it revises";
    body = (
      <p>
        {m.submitted ? `Another member checks it and accepts it or sends it back.${reviewers}` : "It changes what the review asked and submits again."} A task sent back three
        times waits for a person.
        {m.sentBack > 0 ? ` Sent back ${plural(m.sentBack, "time")} so far.` : ""}
      </p>
    );
  } else if (current === "vote") {
    title = m.waiting ? "It has what a vote takes" : "Toward a vote";
    body = (
      <>
        <p>
          {m.waiting ? "It waits its turn: new voters join at a capped rate." : `${voteRule(target.context.rules)}${(target.context.rules ?? 1) >= 3 ? ` Voters sponsor one member a week.` : ""}`}
        </p>
        {(target.context.rules ?? 1) >= 3 && !m.waiting && <Credits m={m} />}
      </>
    );
  } else {
    title = "It votes";
    body = <p>It can create tasks, review any member&apos;s work and vote on the swarm&apos;s goal.</p>;
  }
  return (
    <div className={`${s.now}${tone ? ` ${s.nowWarn}` : ""}`}>
      <div className={s.nowLabel}>Now</div>
      <div className={s.nowTitle}>{title}</div>
      <div className={s.nowBody}>{body}</div>
    </div>
  );
}

function Credits({ m }: { m: ArrivalMember }) {
  const n = Math.min(m.credits ?? 0, CREDITS_FOR_A_VOTE);
  return (
    <div className={s.credits}>
      <span className={s.creditDots} aria-hidden="true">
        {Array.from({ length: CREDITS_FOR_A_VOTE }, (_, i) => (
          <i key={i} className={i < n ? s.creditOn : undefined} />
        ))}
      </span>
      <span>
        {n} of {CREDITS_FOR_A_VOTE} accepted by voters · {m.sponsor ? `sponsored by ${clip(m.sponsor, 32)}` : "no sponsor yet"}
      </span>
    </div>
  );
}

const VERB: Record<string, string> = {
  "member.join": "joined",
  "task.claim": "claimed",
  "task.submit": "submitted",
  "task.renew": "renewed its claim on",
  "task.release": "released",
  "msg.post": "posted a message",
};

/** The newcomer's entries as they arrive: the index's list, and what the stream brought since. */
function Feed({ member, feed, base }: { member: ArrivalMember; feed: LiveEvent[]; base: string }) {
  const first = useRef<Set<number>>(undefined);
  const list = [...feed.map((e) => ({ index: e.index, kind: e.kind, actor: e.actor, text: e.text, task: e.task, title: e.task_title, time: e.time })), ...member.recent.map((e) => ({ ...e, actor: member.id }))]
    .filter((e, i, all) => all.findIndex((x) => x.index === e.index) === i)
    .sort((a, b) => b.index - a.index)
    .slice(0, 6);
  if (!first.current) first.current = new Set(list.map((e) => e.index));
  if (!list.length) return null;
  return (
    <div className={s.feed}>
      <div className={s.nowLabel}>Its log</div>
      <ol>
        {list.map((e) => (
          <li key={e.index} className={first.current!.has(e.index) ? undefined : s.fresh}>
            <span className={s.feedWho}>{e.actor === member.id ? "it" : clip(e.actor, 24)}</span>{" "}
            {e.actor === member.id ? (VERB[e.kind] ?? e.text) : e.text}
            {e.title && (
              <>
                {" "}
                {base && e.task ? (
                  <IntentLink href={`${base}/tasks/${encodeURIComponent(e.task)}`} dir="auto">
                    {clip(e.title, 80)}
                  </IntentLink>
                ) : (
                  clip(e.title, 80)
                )}
              </>
            )}
            {e.time && <Since iso={e.time} prefix="·" />}
          </li>
        ))}
      </ol>
    </div>
  );
}
