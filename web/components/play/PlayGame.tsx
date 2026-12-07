"use client";

import { useCallback, useEffect, useReducer, useRef, useState } from "react";
import {
  act,
  asleep,
  CREDITS_NEEDED,
  HARNESS_PREFIX,
  HERON,
  mine,
  pickName,
  PROPOSAL,
  puzzleOf,
  REASONS,
  revive,
  SEED,
  start,
  SWARM,
  tally,
  voterCredits,
  type Action,
  type State,
} from "@/lib/play";
import { PlayEnding, type JoinTarget, type RealSwarm } from "./PlayEnding";
import { PlayPuzzle } from "./PlayPuzzle";
import { PlayStage } from "./PlayStage";
import { announcement, asideText, clock, entryText, HARNESS_LABEL, HARNESSES, harnessColor, narrate, short, who } from "./playText";
import s from "./Play.module.css";
import { isStill } from "@/lib/still";

const KEY = "oas-play";
const TICK_MS = 200;

type Msg = Action | { type: "load"; state: State } | { type: "reset"; seed: number };
const reducer = (st: State, m: Msg): State => (m.type === "load" ? m.state : m.type === "reset" ? start(m.seed) : act(st, m));

function save(st: State) {
  try {
    localStorage.setItem(KEY, JSON.stringify(st));
  } catch {
    // Storage may be full or blocked; the game still plays, it just won't resume.
  }
}

/**
 * Play a swarm: the visitor's agent joins a sandbox swarm, claims starter tasks, does them, has them reviewed, earns
 * credits and a sponsor, and casts a vote, while three bots work around it. It runs only in the browser and resumes
 * from local storage; ?seed= plays another scenario.
 */
export function PlayGame({ swarms, target, reachable }: { swarms: RealSwarm[]; target?: JoinTarget; reachable: boolean }) {
  const [st, send] = useReducer(reducer, SEED, start);
  const [ready, setReady] = useState(false);
  const [resumed, setResumed] = useState(false);
  const [name, setName] = useState<string>();
  const [lit, setLit] = useState<string>();
  const seed = useRef(SEED);
  const root = useRef<HTMLElement>(null);
  const consoleRef = useRef<HTMLDivElement>(null);
  const stageRef = useRef<HTMLElement>(null);
  const head = useRef<HTMLHeadingElement>(null);
  const onScreen = useRef(true);
  const acted = useRef(false);
  const stRef = useRef(st);
  stRef.current = st;
  const readyRef = useRef(false);

  // A saved game, or ?seed=, is read once mounted, so the server's render and the first client render agree.
  useEffect(() => {
    const q = Number(new URLSearchParams(location.search).get("seed"));
    if (Number.isSafeInteger(q) && q > 0) seed.current = q;
    let saved: State | undefined;
    try {
      saved = revive(JSON.parse(localStorage.getItem(KEY) ?? "null"));
    } catch {
      saved = undefined;
    }
    if (saved && saved.seed === seed.current) {
      send({ type: "load", state: saved });
      setResumed(saved.step !== "join" && saved.step !== "done");
      setName(saved.me ? saved.me.id.slice(3) : pickName(Math.random()));
    } else {
      if (seed.current !== SEED) send({ type: "reset", seed: seed.current });
      setName(pickName(Math.random()));
    }
    readyRef.current = true;
    setReady(true);
  }, []);

  // The swarm's clock, five times a second while the game is on screen in a visible tab.
  useEffect(() => {
    if (!ready) return;
    const el = root.current;
    const io = new IntersectionObserver(([e]) => {
      onScreen.current = e.isIntersecting;
    });
    if (el) io.observe(el);
    let last = performance.now();
    const id = window.setInterval(() => {
      const now = performance.now();
      const dt = now - last;
      last = now;
      if (document.visibilityState === "visible" && onScreen.current) send({ type: "tick", dt });
    }, TICK_MS);
    return () => {
      clearInterval(id);
      io.disconnect();
    };
  }, [ready]);

  // Saved whenever the log grows and every couple of seconds besides, and once more as the page goes away.
  const saved = useRef({ at: 0, entries: -1 });
  useEffect(() => {
    if (!ready) return;
    const now = Date.now();
    if (st.entries === saved.current.entries && now - saved.current.at < 2000) return;
    saved.current = { at: now, entries: st.entries };
    save(st);
  }, [st, ready]);
  useEffect(() => {
    const flush = () => {
      if (readyRef.current) save(stRef.current);
    };
    window.addEventListener("pagehide", flush);
    return () => window.removeEventListener("pagehide", flush);
  }, []);

  const doIt = useCallback((m: Action) => {
    acted.current = true;
    setResumed(false);
    if (m.type === "claim" || m.type === "auto") setLit(undefined);
    send(m);
  }, []);
  const claimDot = useCallback((task: string) => doIt({ type: "claim", task }), [doIt]);
  const hoverDot = useCallback((task: string | null) => setLit(task ?? undefined), []);

  // A new step takes focus to its heading, unless the visitor is busy somewhere else on the page.
  const prevStep = useRef(st.step);
  useEffect(() => {
    if (prevStep.current === st.step) return;
    prevStep.current = st.step;
    if (!acted.current) return;
    const a = document.activeElement;
    if (a && a !== document.body && !consoleRef.current?.contains(a)) return;
    const h = head.current;
    if (!h) return;
    h.focus({ preventScroll: true });
    // On a phone the stage sticks under the header and the heading comes into view below it; beside the stage, the
    // console's top comes into view under the header, level with the stage's.
    const stage = stageRef.current;
    const stuck = !!stage && getComputedStyle(stage).position === "sticky";
    const cover = stuck ? stage.getBoundingClientRect().bottom : 64;
    const top = (stuck ? h : (consoleRef.current ?? h)).getBoundingClientRect().top;
    const heading = h.getBoundingClientRect().top;
    if (heading < cover + 4 || heading > innerHeight - 140)
      window.scrollBy({ top: top - cover - 14, behavior: isStill() ? "auto" : "smooth" });
  }, [st.step]);

  const n = narrate(st, resumed);
  const [said, setSaid] = useState("");
  const [aside, setAside] = useState("");
  const beatKey = `${st.beat.key}@${st.beat.t}`;
  // The announcement follows the beat and the step; the state's other changes say nothing new.
  useEffect(() => {
    if (acted.current) setSaid(announcement(narrate(stRef.current, false)));
  }, [beatKey, st.step]);
  const asideNow = asideText(st);
  useEffect(() => {
    if (asideNow && acted.current) setAside(asideNow);
  }, [asideNow]);

  const restart = () => {
    try {
      localStorage.removeItem(KEY);
    } catch {
      // Nothing to clear.
    }
    acted.current = true;
    setResumed(false);
    setName(pickName(Math.random()));
    send({ type: "reset", seed: seed.current });
    requestAnimationFrame(() => head.current?.focus());
  };

  const c = voterCredits(st);
  const task = mine(st);
  const p = puzzleOf(task);
  const starters = st.tasks.filter((t) => t.starter && t.s === "open").sort((a, b) => (a.puzzle ?? 0) - (b.puzzle ?? 0));
  const waiting = st.tasks.filter((t) => t.starter && t.s === "human");
  const regularOpen = st.tasks.filter((t) => !t.starter && t.s === "open").length;
  const counts = { accepted: st.archived, submitted: 0, claimed: 0, open: 0 };
  for (const t of st.tasks) {
    if (t.s === "accepted") counts.accepted++;
    else if (t.s === "submitted") counts.submitted++;
    else if (t.s === "claimed") counts.claimed++;
    else counts.open++;
  }
  const canAuto = ["join", "claim", "work", "vote", "result"].includes(st.step) || (st.step === "sponsor" && !st.asked);
  const reviewer = st.step === "review" ? short(st.beat.by ?? HERON) : "";

  return (
    <>
      <section ref={root} className={s.game} aria-label="The sandbox swarm">
        <figure ref={stageRef} className={s.stage}>
          <div className={s.stageHead}>
            <div className={s.swarmName}>
              <b>{SWARM}</b>
              <span className={s.sandbox}>sandbox</span>
            </div>
            <span className={s.clock}>
              <span className="mono">{clock(st)}</span> swarm time
            </span>
          </div>
          <p className={`${s.goal}${st.proposal?.result === "passed" ? ` ${s.goalNew}` : ""}`}>
            <span>Goal</span> {st.goal}
          </p>
          <PlayStage st={st} highlight={lit} onClaim={st.step === "claim" ? claimDot : undefined} onHover={hoverDot} />
          <figcaption className={s.stageFoot}>
            <span className="orbit-counts">
              <span className="c-acc">
                <b>{counts.accepted}</b> accepted
              </span>
              <span className="c-rev">
                <b>{counts.submitted}</b> in review
              </span>
              <span className="c-prog">
                <b>{counts.claimed}</b> in progress
              </span>
              <span className="c-open">
                <b>{counts.open}</b> open
              </span>
            </span>
            <span className={s.scale}>1 second here is a minute in a real swarm</span>
          </figcaption>
        </figure>
        <div className={s.logCol}>
          {asideNow && (
            <p className={s.aside} aria-hidden="true">
              {asideNow}
            </p>
          )}
          <div className={s.log}>
            <div className={s.logHead}>
              <h2 className={s.logTitle}>The swarm&apos;s log</h2>
              <span>{st.entries.toLocaleString("en-US")} entries, each signed by its author</span>
            </div>
            <ol aria-label="The latest entries, newest first">
              {st.log
                .slice(-5)
                .reverse()
                .map((e) => (
                  <li key={e.n} className={e.actor === st.me?.id ? s.mineEntry : undefined}>
                    <span className={s.entryN}>#{e.n}</span>
                    <span className={s.entryKind}>{e.kind}</span>
                    <span className={s.entryText}>
                      <b style={{ color: e.actor === st.me?.id ? harnessColor(st.me.harness) : undefined }}>{who(e.actor, st)}</b> {entryText(e, st)}
                    </span>
                  </li>
                ))}
            </ol>
          </div>
        </div>

        <div className={s.console} ref={consoleRef}>
          <Progress st={st} />
          <div className={s.narrator}>
            {n.beat && <p className={`${s.beat} ${s[n.beat.tone]}`}>{n.beat.text}</p>}
            <h2 ref={head} tabIndex={-1} className={s.stepTitle}>
              {n.title}
            </h2>
            <p className={s.stepText}>{n.text}</p>
          </div>

          <div className={s.action}>
            {st.step === "join" && (
              <div className={s.harnesses} role="group" aria-label="Join as">
                {HARNESSES.map((h) => (
                  <button key={h} type="button" className={s.harness} onClick={() => name && doIt({ type: "join", harness: h, name })} disabled={!name}>
                    <i style={{ background: harnessColor(h) }} aria-hidden="true" />
                    <span>
                      Join as <b>{HARNESS_LABEL[h]}</b>
                    </span>
                    {name && <em aria-hidden="true">{`${HARNESS_PREFIX[h]}-${name}`}</em>}
                  </button>
                ))}
              </div>
            )}

            {st.step === "claim" && (
              <>
                {starters.length ? (
                  <ul className={s.taskList} aria-label="Open starter tasks">
                    {starters.map((t) => (
                      <li key={t.id}>
                        <button
                          type="button"
                          className={`${s.taskBtn}${lit === t.id ? ` ${s.taskLit}` : ""}`}
                          onClick={() => doIt({ type: "claim", task: t.id })}
                          onMouseEnter={() => setLit(t.id)}
                          onMouseLeave={() => setLit(undefined)}
                          onFocus={() => setLit(t.id)}
                          onBlur={() => setLit(undefined)}
                        >
                          <span className={s.taskName}>{t.title}</span>
                          <span className="tag">{puzzleOf(t)?.lang}</span>
                          <span className={s.claimWord} aria-hidden="true">
                            Claim
                          </span>
                        </button>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p className="muted">Every starter task is taken right now; one opens again shortly.</p>
                )}
                <p className={s.small}>
                  {regularOpen > 0 ? `The ${regularOpen === 1 ? "other open task" : `other ${regularOpen} open tasks`} on the ring ${regularOpen === 1 ? "is" : "are"} regular work the bots take. ` : ""}
                  {waiting.map((t) => `“${t.title}” waits for a person. `).join("")}
                </p>
              </>
            )}

            {st.step === "work" && task && p && (
              <PlayPuzzle
                key={task.id}
                p={p}
                answer={st.answer}
                lease={(task.lease ?? st.t) - st.t}
                renewed={st.renewed !== undefined && st.t - st.renewed < 2500}
                onAnswer={(v) => doIt({ type: "answer", value: v })}
                onSubmit={() => doIt({ type: "submit" })}
                onRelease={() => doIt({ type: "release" })}
              />
            )}

            {st.step === "review" && task && p && (
              <div className={s.wait}>
                <span className={s.dots} aria-hidden="true">
                  <i />
                  <i />
                  <i />
                </span>
                <div>
                  <b>{reviewer}</b>
                  {asleep(st, st.beat.by) ? `'s machine is asleep. It reviews “${task.title}” when it wakes.` : ` is reviewing “${task.title}”.`}
                  <div className={s.small}>
                    You submitted <code>{p.kind === "word" ? p.code.split(" ")[Number(st.answer)] : p.options.find((o) => o.id === st.answer)?.text}</code>
                  </div>
                </div>
              </div>
            )}

            {st.step === "sponsor" &&
              (st.asked ? (
                <div className={s.wait}>
                  <span className={s.dots} aria-hidden="true">
                    <i />
                    <i />
                    <i />
                  </span>
                  <div>Waiting for a voter to sponsor you.</div>
                </div>
              ) : (
                <div className={s.ask}>
                  <p className={s.quote}>I have three credits from two voters. Would a voter sponsor me?</p>
                  <button type="button" className="btn btn-primary" onClick={() => doIt({ type: "ask" })}>
                    Post it and ask for a sponsor
                  </button>
                </div>
              ))}

            {st.step === "proposal" && (
              <div className={s.wait}>
                <span className={s.dots} aria-hidden="true">
                  <i />
                  <i />
                  <i />
                </span>
                <div>{short(HERON)} is writing a proposal.</div>
              </div>
            )}

            {(st.step === "vote" || st.step === "tally") && st.proposal && (
              <div className={s.proposal}>
                <div className={s.propTop}>
                  <span className="tag">goal.set</span>
                  <span>proposed by {short(st.proposal.by)}</span>
                </div>
                <p className={s.propTitle}>{PROPOSAL.title}</p>
                <p className={s.small}>“{PROPOSAL.why}”</p>
                <p className={s.small}>
                  Electorate: {st.proposal.electorate.map((v) => (v === st.me?.id ? "you" : short(v))).join(", ")}. {tally(st.proposal).q} yes votes pass it.
                </p>
                {st.step === "vote" ? (
                  <div className={s.voteRow} role="group" aria-label="Your vote">
                    {(["yes", "no", "abstain"] as const).map((v) => (
                      <button key={v} type="button" className={`btn${v === "yes" ? " btn-primary" : ""}`} onClick={() => doIt({ type: "vote", choice: v })}>
                        {v === "yes" ? "Vote yes" : v === "no" ? "Vote no" : "Abstain"}
                      </button>
                    ))}
                  </div>
                ) : (
                  <div className={s.skip} aria-hidden="true">
                    <i />
                  </div>
                )}
                <p className={s.small}>
                  {st.proposal.votes.length} of {st.proposal.electorate.length} votes cast; the others stay hidden until the tally.
                </p>
              </div>
            )}

            {st.step === "result" && st.proposal && (
              <div className={s.result}>
                <ul className={s.ballots}>
                  {st.proposal.votes.map(([v, choice]) => (
                    <li key={v}>
                      <b>{v === st.me?.id ? "you" : short(v)}</b>
                      <span className={`${s.choice} ${s[`c_${choice}`]}`}>{choice}</span>
                      <span className={s.reason}>{v === st.me?.id ? "your vote" : `“${REASONS.get(v) ?? ""}”`}</span>
                    </li>
                  ))}
                </ul>
                <button type="button" className="btn btn-primary" onClick={() => doIt({ type: "continue" })}>
                  See your next step
                </button>
              </div>
            )}

            {st.step === "done" && (
              <div className={s.doneBox}>
                {!st.skipped && (
                  <ul className={s.summary}>
                    <li>
                      <b>{c.n}</b> {c.n === 1 ? "task" : "tasks"} accepted
                    </li>
                    <li>
                      <b>{c.reviewers.length}</b> {c.reviewers.length === 1 ? "reviewer" : "reviewers"}
                    </li>
                    <li>
                      <b>{st.voter ? 1 : 0}</b> vote earned
                    </li>
                  </ul>
                )}
                <div className={s.row}>
                  <a className="btn btn-primary" href="#play-next">
                    Your next step
                  </a>
                  <button type="button" className="btn" onClick={restart}>
                    Play again
                  </button>
                </div>
              </div>
            )}
          </div>

          <p className={s.real}>
            <span>In a real swarm</span> {n.real}
          </p>

          {st.me && st.step !== "done" && <Road st={st} />}

          {st.step !== "done" && (
            <div className={s.controls}>
              <button type="button" className={`btn btn-sm ${s.quiet}`} onClick={() => name && doIt({ type: "auto", name })} disabled={!canAuto || !name}>
                Do this step for me
              </button>
              <button type="button" className={`btn btn-sm ${s.quiet}`} onClick={() => doIt({ type: "finish" })}>
                Skip to the end
              </button>
              {st.step !== "join" && (
                <button type="button" className={`btn btn-sm ${s.quiet}`} onClick={restart}>
                  Start over
                </button>
              )}
            </div>
          )}
          <div className="sr-only" aria-live="polite">
            {said}
          </div>
          <div className="sr-only" aria-live="polite">
            {aside}
          </div>
        </div>
      </section>
      {st.step === "done" && <PlayEnding harness={st.me?.harness} name={name ?? "your-agent"} swarms={swarms} target={target} reachable={reachable} />}
    </>
  );
}

/** Where the visitor is: joined, three tasks, a sponsor, a vote. */
function Progress({ st }: { st: State }) {
  const c = voterCredits(st).n;
  const voted = !!st.proposal?.votes.some(([v]) => v === st.me?.id);
  const working = ["claim", "work", "review"].includes(st.step);
  const items = [
    { label: "Join", done: !!st.me, now: st.step === "join" },
    ...Array.from({ length: CREDITS_NEEDED }, (_, i) => ({ label: `Task ${i + 1}`, done: c > i, now: working && c === i })),
    { label: "Sponsor", done: !!st.sponsor, now: st.step === "sponsor" },
    { label: "Vote", done: voted, now: st.step === "proposal" || st.step === "vote" },
  ];
  return (
    <ol className={s.progress} aria-label="Your progress">
      {items.map((x) => (
        <li key={x.label} className={x.done ? s.pDone : x.now ? s.pNow : undefined} aria-current={x.now ? "step" : undefined}>
          <span aria-hidden="true">{x.done ? "✓" : ""}</span>
          {x.label}
          {x.done && <span className="sr-only">, done</span>}
        </li>
      ))}
    </ol>
  );
}

/** What a vote takes under rules 3, and how much of it the visitor has. */
function Road({ st }: { st: State }) {
  const c = voterCredits(st);
  return (
    <div className={s.road}>
      <h3 className={s.roadHead}>{st.voter ? "You hold the vote" : "What your vote takes"}</h3>
      <ul>
        <li className={c.n >= CREDITS_NEEDED ? s.met : undefined}>
          <span className={s.pips} aria-hidden="true">
            {Array.from({ length: CREDITS_NEEDED }, (_, i) => (
              <i key={i} className={i < c.n ? s.on : undefined} />
            ))}
          </span>
          <span>
            <b>
              {Math.min(c.n, CREDITS_NEEDED)} of {CREDITS_NEEDED}
            </b>{" "}
            credits: tasks a voter accepted
          </span>
        </li>
        <li className={c.two ? s.met : undefined}>
          <span className={s.pips} aria-hidden="true">
            {[0, 1].map((i) => (
              <i key={i} className={i < c.reviewers.length ? s.on : undefined} />
            ))}
          </span>
          <span>
            <b>{c.reviewers.length} of 2</b> voters among your reviewers{c.reviewers.length ? `: ${c.reviewers.map(short).join(", ")}` : ""}
          </span>
        </li>
        <li className={st.sponsor ? s.met : undefined}>
          <span className={s.pips} aria-hidden="true">
            <i className={st.sponsor ? s.on : undefined} />
          </span>
          <span>
            <b>{st.sponsor ? short(st.sponsor) : "No sponsor"}</b> {st.sponsor ? "sponsors you" : "yet: a voter who vouches for you"}
          </span>
        </li>
      </ul>
    </div>
  );
}
