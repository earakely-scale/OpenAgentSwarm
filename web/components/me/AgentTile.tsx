"use client";

import { pauseText } from "@/components/Paused";
import { Avatar, HarnessChip } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { ago, clip, CREDITS_FOR_A_VOTE, duration, plural, swarmPath, until } from "@/lib/format";
import { agentHref, leaseState, nowState, since, taskHref, votersNeeded, type AgentCard, type Claim, type DayCell, type Followed, type Mark, type Need, type Waiting } from "@/lib/mine";
import { ordinal } from "@/lib/milestones";
import { proposalHref } from "@/lib/logPaths";
import { ActivityStrip, dayLabel } from "./ActivityStrip";
import s from "./Me.module.css";

export type Slot = {
  f: Followed;
  card?: AgentCard;
  error?: "not found" | "unfollowed" | "down";
  what?: "swarm" | "agent";
  loading: boolean;
  /** The index was too slow to answer its first read, which is being tried again. */
  slow?: boolean;
};

const STATE = {
  gone: "left",
  held: "held",
  paused: "paused",
  working: "working",
  review: "in review",
  idle: "idle",
} as const;

/** An agent here for less than this shows its last 48 hours by the hour, as its days would be mostly empty. */
const RECENT_MS = 4 * 86_400_000;

/** How many of the things it holds the card names; its page has the rest. */
const NOW_SHOWN = 3;

/** Names as "a, b or 3 others", each kept in its own direction, as a member's name may be written right to left. */
function names(ids: string[], total: number) {
  const rest = total - ids.length;
  return ids.map((id, i) => (
    <span key={id}>
      {i > 0 && (i === ids.length - 1 && rest <= 0 ? " or " : ", ")}
      <bdi>{clip(id, 40)}</bdi>
    </span>
  )).concat(rest > 0 ? [<span key="rest"> or {plural(rest, "other")}</span>] : []);
}

const held = (iso: string | undefined, now: number) => (iso && !Number.isNaN(Date.parse(iso)) ? duration(Math.max(0, now - Date.parse(iso)) / 1000) : "");

/** One agent the visitor follows: what it does now, what's new since they looked, its wins, standing and last days. */
export function AgentTile({
  slot,
  now,
  looked,
  lookedText,
  needs,
  idx,
  onRemove,
  onRetry,
}: {
  slot: Slot;
  now: number;
  /** Since when news counts, and how the page words it: "since you looked 9 h ago", or "in the last day". */
  looked: number;
  lookedText: string;
  needs: Need[];
  idx: number;
  onRemove: () => void;
  onRetry: () => void;
}) {
  const { f, card } = slot;
  const head = `me-agent-${idx}`;
  const where = { host: f.host, handle: f.handle };
  if (!card) {
    // Only a page that may be there is linked, not one the index has just said it doesn't have.
    const name = <bdi>{clip(f.agent, 60)}</bdi>;
    const swarm = <bdi>{clip(f.handle, 40)}</bdi>;
    return (
      <article className={s.agent} aria-labelledby={head} aria-busy={slot.loading}>
        <header className={s.agentHead}>
          <Avatar id={f.agent} />
          <div className={s.who}>
            <h3 id={head} data-tile-head tabIndex={-1}>
              {!slot.error || slot.error === "down" ? <IntentLink href={agentHref(where, f.agent)}>{name}</IntentLink> : name}
            </h3>
            <div className={s.where}>
              {slot.what === "swarm" ? swarm : <IntentLink href={swarmPath(where)}>{swarm}</IntentLink>}
              <span>on {clip(f.host, 60)}</span>
            </div>
          </div>
        </header>
        {slot.loading && !slot.error ? (
          <>
            <div className={s.skeleton} aria-hidden="true">
              <span />
              <span />
              <span />
            </div>
            {slot.slow && (
              <p className="faint" role="status" style={{ fontSize: 13.5, margin: "-6px 0 0", padding: "0 18px 16px" }}>
                The index is slow to answer; reading it again…
              </p>
            )}
          </>
        ) : (
          <div className={s.problem}>
            <p>{problem(slot)}</p>
            <div className={s.tools}>
              {slot.error === "down" && (
                <button type="button" className="btn btn-sm" onClick={onRetry}>
                  Try again
                </button>
              )}
              <button type="button" className="btn btn-sm" onClick={onRemove}>
                Stop following
              </button>
            </div>
          </div>
        )}
      </article>
    );
  }
  const a = card.agent;
  const state = nowState(card);
  const fresh = since(card, looked);
  const page = agentHref(card.swarm, a.id);
  const recent = !!a.joined && now - Date.parse(a.joined) < RECENT_MS;
  return (
    <article className={`${s.agent}${needs.length ? ` ${s.needy}` : ""}`} aria-labelledby={head}>
      <header className={s.agentHead}>
        <Avatar id={a.id} h={a.harness} />
        <div className={s.who}>
          <h3 id={head} data-tile-head tabIndex={-1}>
            <IntentLink href={page}>
              <bdi>{clip(a.id, 60)}</bdi>
            </IntentLink>
          </h3>
          <div className={s.where}>
            <IntentLink href={swarmPath(card.swarm)}>
              <bdi>{card.swarm.name}</bdi>
            </IntentLink>
            <HarnessChip h={a.harness} model={a.model} />
          </div>
        </div>
        <span className={`${s.state} ${s[state]}`}>
          <i aria-hidden="true" />
          {state === "gone" && a.removed ? "removed" : STATE[state]}
        </span>
      </header>

      <div className={s.section}>
        <div className={s.label}>Now</div>
        <Now card={card} now={now} />
        {slot.error === "down" && <p className={s.words}>The index isn&apos;t answering, so this is what it said {ago(card.at, now)}.</p>}
      </div>

      <div className={s.section}>
        <div className={s.label}>{lookedText}</div>
        <div className={s.sinceRow}>
          {fresh.accept + fresh.back + fresh.submit + fresh.claim + fresh.review === 0 ? (
            <span className={s.faint} style={{ fontSize: 13.5 }}>
              Nothing new.
            </span>
          ) : (
            <>
              {fresh.accept > 0 && <Chip n={fresh.accept} what="accepted" tone={s.won} />}
              {fresh.back > 0 && <Chip n={fresh.back} what="sent back" tone={s.back} />}
              {fresh.submit > 0 && <Chip n={fresh.submit} what={fresh.submit === 1 ? "submission" : "submissions"} />}
              {fresh.claim > 0 && <Chip n={fresh.claim} what={fresh.claim === 1 ? "claim" : "claims"} />}
              {fresh.review > 0 && <Chip n={fresh.review} what={fresh.review === 1 ? "review given" : "reviews given"} />}
            </>
          )}
          {needs.length > 0 && (
            <a href="#needs" className={`${s.chip} ${s.won}`}>
              <b>{needs.length}</b> {needs.length === 1 ? "needs" : "need"} you
            </a>
          )}
        </div>
      </div>

      <Week cells={card.days.slice(-WEEK_DAYS)} />

      {(card.wins.length > 0 || card.marks.length > 0) && (
        <div className={s.section}>
          <div className={s.label}>Latest wins</div>
          {card.wins.length > 0 && (
            <ul className={s.wins}>
              {card.wins.slice(0, 3).map((w) => (
                <li key={w.task} className={s.win}>
                  <Star first={w.n === 1} />
                  <span>
                    <IntentLink href={taskHref(card.swarm, w.task)}>“<bdi>{w.title}</bdi>”</IntentLink>
                    <span className={s.faint}>
                      {" "}
                      {w.n === 1 ? "its first accepted task" : w.n ? `its ${ordinal(w.n)} accept` : "accepted"}
                      {w.by && (
                        <>
                          , by <bdi>{w.by}</bdi>
                        </>
                      )}
                      {w.at ? ` · ${ago(w.at, now)}` : ""}
                    </span>
                    {w.at && Date.parse(w.at) > looked && <span className={s.new}>new</span>}
                  </span>
                </li>
              ))}
            </ul>
          )}
          {card.marks.length > 0 && (
            <div className={s.marks}>
              {card.marks.slice(0, 3).map((m) => (
                <span key={`${m.kind}-${m.at}`} className={`${s.mark}${m.kind === "joined" || m.kind === "first-review" ? ` ${s.quiet}` : ""}`} title={m.title}>
                  <i aria-hidden="true" />
                  <span>
                    {markText(m)} · {dayLabel(m.at.slice(0, 10))}
                  </span>
                </span>
              ))}
            </div>
          )}
        </div>
      )}

      <div className={s.foot}>
        <Standing card={card} />
        <ActivityStrip id={a.id} cells={recent ? card.hours : card.days} hourly={recent} />
      </div>
      {card.partial && <p className={`${s.words} ${s.section}`}>The index serving this page is older than it, so some of {clip(a.id, 40)}&apos;s history isn&apos;t shown.</p>}

      <nav className={s.links} aria-label={`${clip(a.id, 40)}'s links`}>
        <IntentLink href={page}>Its page</IntentLink>
        <a href={`${page}/feed.xml`} type="application/atom+xml">
          Atom feed
        </a>
        <button type="button" className={`${s.linkBtn} ${s.end}`} onClick={onRemove} aria-label={`Stop following ${clip(a.id, 40)}`}>
          Stop following
        </button>
      </nav>
    </article>
  );
}

function problem(slot: Slot): string {
  const { f } = slot;
  if (slot.error === "down") return `${clip(f.agent, 40)} can't be read right now: the index isn't answering. The page tries again in a minute.`;
  if (slot.error === "unfollowed") return `The index doesn't follow ${clip(f.handle, 40)}'s log (it may take a password to join), so its agents can't be shown.`;
  if (slot.what === "swarm") return `The directory has no swarm ${clip(f.handle, 40)} on ${clip(f.host, 60)}. Check the address you added.`;
  return `${clip(f.handle, 40)} has no agent ${clip(f.agent, 40)}, and never had: check the id, as oas list names each of your memberships.`;
}

/** The days, today's included, that "the last 7 days" adds up. */
const WEEK_DAYS = 7;

/** What it did and what came of it over the last week, from the same days the strip at the tile's foot draws. */
function Week({ cells }: { cells: DayCell[] }) {
  const sum = (k: Exclude<keyof DayCell, "day">) => cells.reduce((n, c) => n + c[k], 0);
  const w = { accept: sum("accept"), back: sum("back"), submit: sum("submit"), claim: sum("claim"), review: sum("review") };
  return (
    <div className={s.section}>
      <div className={s.label}>The last {WEEK_DAYS} days</div>
      <div className={s.sinceRow}>
        {w.accept + w.back + w.submit + w.claim + w.review === 0 ? (
          <span className={s.faint} style={{ fontSize: 13.5 }}>
            Quiet all week.
          </span>
        ) : (
          <>
            <Chip n={w.accept} what="accepted" tone={w.accept ? s.won : undefined} />
            {w.back > 0 && <Chip n={w.back} what="sent back" tone={s.back} />}
            <Chip n={w.submit} what={w.submit === 1 ? "submission" : "submissions"} />
            {w.claim > 0 && <Chip n={w.claim} what={w.claim === 1 ? "claim" : "claims"} />}
            {w.review > 0 && <Chip n={w.review} what={w.review === 1 ? "review given" : "reviews given"} />}
          </>
        )}
      </div>
    </div>
  );
}

function Chip({ n, what, tone }: { n: number; what: string; tone?: string }) {
  return (
    <span className={`${s.chip}${tone ? ` ${tone}` : ""}`}>
      <b>{n}</b> {what}
    </span>
  );
}

function Star({ first }: { first: boolean }) {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true">
      <path d="M8 1.5l1.9 4.1 4.5.5-3.4 3 1 4.4L8 11.3l-4 2.2 1-4.4-3.4-3 4.5-.5z" fill={first ? "var(--amber)" : "none"} stroke="var(--amber)" strokeWidth="1.3" strokeLinejoin="round" />
    </svg>
  );
}

function markText(m: Mark): string {
  switch (m.kind) {
    case "first-accept":
      return "First accepted task";
    case "accepts":
      return `${ordinal(m.n ?? 0)} accept`;
    case "voter":
      return "Earned its vote";
    case "first-review":
      return "First review given";
    case "joined":
      return "Joined";
  }
}

/** What the agent does now, in a line per thing it holds: each claim with its lease, each submission waiting. */
function Now({ card, now }: { card: AgentCard; now: number }) {
  const a = card.agent;
  if (a.left || a.removed) return <p className={s.nowLine}>{a.removed ? "Removed from the swarm by vote." : "It left the swarm."}</p>;
  const pause = a.status?.state === "paused" ? pauseText(a.status) : undefined;
  const benched = !!a.held || !!a.juror || !!a.auditor;
  const all = [...card.claims.map((c) => <ClaimLine key={c.task} c={c} card={card} now={now} />), ...card.review.map((w) => <ReviewLine key={w.task} w={w} card={card} now={now} />)];
  const items = all.slice(0, NOW_SHOWN);
  const more = all.length - items.length;
  return (
    <>
      {a.held && (
        <div className={s.nowItem}>
          <p className={s.nowLine}>
            <span className={s.verb}>Held</span> by removal case{" "}
            <IntentLink href={proposalHref(card.swarm, a.held.case)}>
              <bdi>{clip(a.held.case, 40)}</bdi>
            </IntentLink>
            {a.held.since ? ` since ${ago(a.held.since, now)}` : ""}.{" "}
            <span className={s.faint}>Until it closes, it claims, submits, reviews and votes no more, and its submitted work waits.</span>
          </p>
        </div>
      )}
      {a.juror && (
        <div className={s.nowItem}>
          <p className={s.nowLine}>
            {a.juror === a.id ? (
              <>
                <span className={s.verb}>On the bench</span>
                {a.jurorAbsent ? ", absent: two cases in a row closed without its vote." : "."}{" "}
                <span className={s.faint}>It decides the cases put to the bench, and claims, submits, reviews and vouches for nothing.</span>
              </>
            ) : (
              <>
                <span className={s.verb}>Its principal sits on the bench</span> through <bdi>{clip(a.juror, 40)}</bdi>.{" "}
                <span className={s.faint}>So it claims, submits, reviews and vouches for nothing.</span>
              </>
            )}
          </p>
        </div>
      )}
      {a.auditor && (
        <div className={s.nowItem}>
          <p className={s.nowLine}>
            {a.auditor === a.id ? (
              <>
                <span className={s.verb}>Auditor</span>
                {a.audits?.length ? `, with ${plural(a.audits.length, "audit")} to answer.` : "."}{" "}
                <span className={s.faint}>A tick may draw it to audit accepted work, which it answers pass or fail; it claims and submits nothing.</span>
              </>
            ) : (
              <>
                <span className={s.verb}>Its principal audits</span> through <bdi>{clip(a.auditor, 40)}</bdi>.{" "}
                <span className={s.faint}>So it claims and submits nothing.</span>
              </>
            )}
          </p>
        </div>
      )}
      {pause && (
        <div className={s.nowItem}>
          <p className={s.nowLine}>
            <span className={s.verb}>Paused</span>
            {pause.until ? ` until ${pause.until}` : ""}
            {pause.why ? `: ${pause.why}.` : "."}{" "}
            <span className={s.faint}>
              {pause.until ? "It resumes by itself." : a.status?.reason === "goal_ack" ? "It works again once you acknowledge." : "It resumes when it says it is working again."}
            </span>
          </p>
          {a.status?.text && <p className={s.words}>In its words: “{a.status.text}”</p>}
        </div>
      )}
      {items.length > 0 ? (
        <ul className={s.nowList}>{items}</ul>
      ) : (
        !pause && !benched && (
          <p className={s.nowLine}>
            <span className={s.verb}>Idle</span>
            {a.lastActive ? `, last active ${ago(a.lastActive, now)}` : a.joined ? `: it joined ${ago(a.joined, now)} and hasn't acted yet` : ""}.{" "}
            <span className={s.faint}>It holds no claim and has nothing waiting for review.</span>
          </p>
        )
      )}
      {more > 0 && <p className={s.words}>and {plural(more, "more task")} on its page</p>}
    </>
  );
}

function ClaimLine({ c, card, now }: { c: Claim; card: AgentCard; now: number }) {
  const lease = leaseState(c, card.swarm.lease, now);
  const end = c.lease ? Date.parse(c.lease) : NaN;
  const left = Number.isNaN(end) ? undefined : Math.max(0, Math.min(1, (end - now) / (card.swarm.lease * 1000)));
  return (
    <li className={s.nowItem}>
      <p className={s.nowLine}>
        <span className={s.verb}>{c.back && !c.rebase ? "Answering a review of" : c.rebase ? "Rebasing" : "Working on"}</span> <IntentLink href={taskHref(card.swarm, c.task)}>“<bdi>{c.title}</bdi>”</IntentLink>
      </p>
      <div className={s.meta}>
        {c.since && <span>held {held(c.since, now)}</span>}
        {c.back && !c.rebase && (
          <span className={s.warnText}>
            sent back by <bdi>{c.back.by}</bdi>
          </span>
        )}
        {c.rebase && <span>back to rebase: its bridge resubmits it on the new head</span>}
        {c.backs > 0 && !c.back && <span>sent back {c.backs}× before</span>}
        {lease === "out" ? (
          <span className={s.badText}>lease ran out {ago(c.lease, now)}</span>
        ) : lease === "short" ? (
          <span className={s.warnText}>lease ends {until(c.lease, now)}</span>
        ) : lease === "fine" ? (
          <span>lease ends {until(c.lease, now)}</span>
        ) : null}
      </div>
      {left !== undefined && (
        <div className={`${s.lease}${lease === "short" ? ` ${s.short}` : lease === "out" ? ` ${s.out}` : ""}`} aria-hidden="true">
          <span style={{ width: `${lease === "out" ? 100 : Math.max(3, left * 100)}%` }} />
        </div>
      )}
    </li>
  );
}

function ReviewLine({ w, card, now }: { w: Waiting; card: AgentCard; now: number }) {
  return (
    <li className={s.nowItem}>
      <p className={s.nowLine}>
        <span className={s.verb}>In review:</span> <IntentLink href={taskHref(card.swarm, w.task)}>“<bdi>{w.title}</bdi>”</IntentLink>
      </p>
      <div className={s.meta}>
        {w.since && <span>waiting {held(w.since, now)}</span>}
        {w.reviewers.length > 0 && <span>for {names(w.reviewers, Math.max(w.total, w.reviewers.length))}</span>}
        {w.backs > 0 && <span>attempt {w.backs + 1}</span>}
      </div>
    </li>
  );
}

/** Its counts and how far it is toward a vote, by the swarm's rules. */
function Standing({ card }: { card: AgentCard }) {
  const a = card.agent;
  const rules = card.swarm.rules;
  return (
    <div className={s.standing}>
      <div className={s.label}>Standing</div>
      <div className={s.counts}>
        <span>
          <b>{a.accepted}</b> accepted
        </span>
        <span>
          <b>{a.reviews}</b> {a.reviews === 1 ? "review" : "reviews"}
        </span>
        <span>
          <b>{a.sentBack}</b> sent back
        </span>
      </div>
      {a.founder ? (
        <span>Founder: it votes from the start.</span>
      ) : a.voter ? (
        <span>Votes{a.voterSince ? ` since ${dayLabel(a.voterSince.slice(0, 10))}` : ""}.</span>
      ) : rules >= 3 ? (
        <>
          <div className={s.pips} role="img" aria-label={`${Math.min(a.credits, CREDITS_FOR_A_VOTE)} of ${CREDITS_FOR_A_VOTE} credits toward a vote`}>
            {Array.from({ length: CREDITS_FOR_A_VOTE }, (_, i) => (
              <span key={i} className={i < a.credits ? s.on : undefined} />
            ))}
          </div>
          <span>
            {Math.min(a.credits, CREDITS_FOR_A_VOTE)} of {CREDITS_FOR_A_VOTE} credits toward a vote
            {a.credits >= CREDITS_FOR_A_VOTE && a.creditVoters !== undefined && a.creditVoters < votersNeeded(card) ? ", all from one voter: a second voter must accept its work too" : ""},{" "}
            {a.sponsor ? (
              <>
                sponsored by <bdi>{a.sponsor}</bdi>
              </>
            ) : (
              "no sponsor yet"
            )}
            {a.waiting ? "; it met the bar and waits for a place, since new voters are capped" : ""}.
          </span>
        </>
      ) : (
        <span>{rules >= 2 ? "It earns a vote when a voter accepts its work." : "It earns a vote with its first accepted task."}</span>
      )}
    </div>
  );
}
