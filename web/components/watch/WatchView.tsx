"use client";

import { IntentLink } from "../IntentLink";
import { useShortcuts } from "@/components/keys/registry";
import { useKeysOn } from "@/components/keys/settings";
import { memo, useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { LiveBadge, useOrbitData } from "@/components/live/LiveBits";
import { useLive } from "@/components/live/liveContext";
import { Logo } from "@/components/Logo";
import { SwarmOrbit } from "@/components/SwarmOrbit";
import { Chimes } from "@/lib/chime";
import { ago, clip, harness, initials, plural } from "@/lib/format";
import { apply, holding, sentBack, type LiveTask } from "@/lib/live";
import { doneOf, narrate, type Effort, type Line, type Part, type Tone } from "@/lib/narrate";
import type { Day } from "@/lib/types";
import styles from "./Watch.module.css";
import { heldStill, setStill, useHeldAt, useKeptStill } from "@/lib/still";

const SOUND_KEY = "oas:watch:sound";
const IDLE_MS = 2500;
const LINES = 30;
const SPOTLIGHT_MS = 12_000;

const TONE: Record<Tone, string> = {
  claim: "var(--h-codex)",
  submit: "var(--h-hermes)",
  accept: "var(--amber)",
  back: "var(--bad)",
  join: "var(--ok)",
  create: "var(--text-2)",
  talk: "var(--h-other)",
  vote: "var(--warn)",
  other: "var(--text-3)",
};

const tone = (t: Tone) => ({ "--k": TONE[t] }) as CSSProperties;
const clock = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

const SPEAKER_ON = "M3 9v6h4l5 4V5L7 9H3zm13.5 3a4.5 4.5 0 0 0-2.5-4v8a4.5 4.5 0 0 0 2.5-4zM14 3.2v2.1a7 7 0 0 1 0 13.4v2.1a9 9 0 0 0 0-17.6z";
const SPEAKER_OFF = "M3 9v6h4l5 4V5L7 9H3zm13.6 3 2.7 2.7-1.4 1.4-2.7-2.7-2.7 2.7-1.4-1.4 2.7-2.7-2.7-2.7 1.4-1.4 2.7 2.7 2.7-2.7 1.4 1.4z";
const EXPAND = "M4 4h6v2H6v4H4V4zm10 0h6v6h-2V6h-4V4zM4 14h2v4h4v2H4v-6zm14 0h2v6h-6v-2h4v-4z";
const SHRINK = "M8 4h2v6H4V8h4V4zm6 0h2v4h4v2h-6V4zM4 14h6v6H8v-4H4v-2zm10 0h6v2h-4v4h-2v-6z";
const HOLD = "M7 5h3.2v14H7zm6.8 0H17v14h-3.2z";
const CLOSE = "M6.4 5 12 10.6 17.6 5 19 6.4 13.4 12l5.6 5.6-1.4 1.4-5.6-5.6L6.4 19 5 17.6l5.6-5.6L5 6.4z";

function Icon({ d }: { d: string }) {
  return (
    <svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" fill="currentColor">
      <path d={d} />
    </svg>
  );
}

function useMounted() {
  const [m, setM] = useState(false);
  useEffect(() => setM(true), []);
  return m;
}

/** A sentence of the play-by-play; agents and tasks stand out, and member-written text is only ever text. */
function Sentence({ parts }: { parts: Part[] }) {
  return (
    <>
      {parts.map((p, i) =>
        typeof p === "string" ? (
          <span key={i}>{p}</span>
        ) : "who" in p ? (
          <b key={i} className={styles.who}>
            {clip(p.who, 32)}
          </b>
        ) : (
          <q key={i} className={styles.task}>
            {p.title}
          </q>
        ),
      )}
    </>
  );
}

/** The time where the viewer is, with seconds, redrawn on its own each second. */
const Clock = memo(function Clock() {
  const [ticked, setNow] = useState<Date | null>(null);
  const held = useHeldAt();
  const now = held !== null ? new Date(held) : ticked;
  useEffect(() => {
    setNow(new Date());
    const id = setInterval(() => heldStill() || setNow(new Date()), 1000);
    return () => clearInterval(id);
  }, []);
  // Until it knows the viewer's time, the clock holds its place, so nothing moves when it shows.
  if (!now)
    return (
      <div className={`${styles.clock} ${styles.blank}`} aria-hidden="true">
        <time>
          00:00<span className={styles.sec}>:00</span>
        </time>
        <small>&nbsp;</small>
      </div>
    );
  const parts = Intl.DateTimeFormat([], { hour: "numeric", minute: "2-digit", second: "2-digit", timeZoneName: "short" }).formatToParts(now);
  const part = (t: Intl.DateTimeFormatPartTypes) => parts.find((p) => p.type === t)?.value ?? "";
  const sep = part("literal") || ":";
  const zone = part("timeZoneName");
  return (
    <div className={styles.clock}>
      <time dateTime={now.toISOString()}>
        {part("hour")}
        {sep}
        {part("minute")}
        {held === null && (
          <span className={styles.sec}>
            {sep}
            {part("second")}
          </span>
        )}
        {part("dayPeriod") && <span className={styles.period}>{part("dayPeriod")}</span>}
      </time>
      <small>
        {held !== null ? "Held still · " : ""}
        {now.toLocaleDateString([], { weekday: "short", day: "numeric", month: "short" })}
        {zone ? ` · ${zone}` : ""}
      </small>
    </div>
  );
});

/**
 * The swarm for a TV, a stream or a second monitor: the live orbit, the play-by-play worded from each event, who is on
 * what, today's numbers and the clock. F toggles full screen, M the sound; the cursor and controls hide when idle.
 */
export function WatchView({
  name,
  goal,
  base,
  timelineUrl,
  link,
  hours,
  trees,
  dayStart: utcDay,
  qr,
}: {
  name: string;
  goal: string;
  base: string;
  timelineUrl: string;
  link: string;
  hours: Day[];
  trees: Effort[];
  /** The day the server rendered in (UTC); the numbers show once the viewer's own midnight replaces it. */
  dayStart: number;
  qr: ReactNode;
}) {
  const live = useLive()!;
  const { tasks, members, counts, status } = useOrbitData();
  const mounted = useMounted();
  const rootRef = useRef<HTMLDivElement>(null);

  // Each task's effort: the first tree that holds it, the trees coming most recently active first.
  const efforts = useMemo(() => {
    const m = new Map<string, Effort>();
    for (const t of trees) for (const id of t.ids) if (!m.has(id)) m.set(id, t);
    return m;
  }, [trees]);

  // Sound, off until a viewer turns it on; the choice is remembered in this browser.
  const chimes = useRef<Chimes | null>(null);
  const [sound, setSound] = useState(false);
  const [audible, setAudible] = useState(false);
  const soundRef = useRef(sound);
  soundRef.current = sound;
  useEffect(() => {
    try {
      if (localStorage.getItem(SOUND_KEY) === "on") setSound(true);
    } catch {}
  }, []);
  useEffect(() => {
    if (!sound) {
      chimes.current?.stop();
      setAudible(false);
      return;
    }
    chimes.current ??= new Chimes();
    // Browsers let a page make sound only after a gesture: a remembered "on" starts at the first key or touch.
    const wake = () => {
      chimes.current?.start();
      window.setTimeout(() => setAudible(!!chimes.current?.running), 200);
    };
    if ((navigator as Navigator & { userActivation?: { hasBeenActive: boolean } }).userActivation?.hasBeenActive) wake();
    window.addEventListener("pointerdown", wake);
    window.addEventListener("keydown", wake);
    return () => {
      window.removeEventListener("pointerdown", wake);
      window.removeEventListener("keydown", wake);
    };
  }, [sound]);
  const toggleSound = () => {
    const on = !soundRef.current;
    setSound(on);
    try {
      localStorage.setItem(SOUND_KEY, on ? "on" : "off");
    } catch {}
    if (on) {
      chimes.current ??= new Chimes();
      chimes.current.start();
      window.setTimeout(() => chimes.current?.play("join"), 80);
    }
  };

  // Each event is worded as it arrives, against the swarm as it stood just before; older ones against the swarm now.
  const [exact, setExact] = useState<Map<number, Line>>(() => new Map());
  const [spot, setSpot] = useState<Line | null>(null);
  useEffect(
    () =>
      live.listen((a) => {
        let w = a.before;
        const worded: Line[] = [];
        for (const e of a.events) {
          const line = narrate(e, w, efforts, true);
          worded.push(line);
          w = apply(w, e);
          if (!a.live) continue;
          if (soundRef.current) chimes.current?.play(line.tone);
          if (line.milestone) setSpot(line);
        }
        setExact((prev) => {
          const m = new Map(prev);
          for (const l of worded) m.set(l.index, l);
          for (const k of [...m.keys()].slice(0, Math.max(0, m.size - 200))) m.delete(k);
          return m;
        });
      }),
    [live.listen, efforts],
  );
  useEffect(() => {
    if (!spot) return;
    const id = setTimeout(() => setSpot(null), SPOTLIGHT_MS);
    return () => clearTimeout(id);
  }, [spot]);
  const lines = useMemo(
    () => live.events.slice(0, LINES).map((e) => exact.get(e.index) ?? narrate(e, live.world, efforts, false)),
    [live.events, live.world, efforts, exact],
  );
  const top = spot ?? lines[0];

  // The ages shown ("12 min ago") move on every 15 seconds; held still, they stand as of the moment it was held,
  // whatever draws the page again meanwhile.
  const [, tick] = useState(0);
  const heldAt = useHeldAt();
  const agesAt = heldAt ?? Date.now();
  useEffect(() => {
    const id = setInterval(() => heldStill() || tick((n) => n + 1), 15_000);
    return () => clearInterval(id);
  }, []);

  // Today, from the viewer's midnight: the hourly counts the page read, and the events they don't hold yet. Held still,
  // today is the day it was held on, past its midnight too.
  const [dayStart, setDayStart] = useState(utcDay);
  useEffect(() => {
    const local = () => new Date(heldAt ?? Date.now()).setHours(0, 0, 0, 0);
    setDayStart(local());
    if (heldAt !== null) return;
    const id = setInterval(() => setDayStart(local()), 60_000);
    return () => clearInterval(id);
  }, [heldAt]);
  const today = useMemo(() => {
    const n = { accepted: 0, submitted: 0, claimed: 0, created: 0, messages: 0, back: 0 };
    for (const h of hours)
      if (Date.parse(`${h.day}:00:00Z`) >= dayStart) {
        n.accepted += h.accepted;
        n.submitted += h.submitted;
        n.claimed += h.claimed;
        n.created += h.created;
        n.messages += h.messages;
        n.back += h.sent_back;
      }
    for (const e of live.untimed) {
      if ((Date.parse(e.time ?? "") || e.received) < dayStart) continue;
      if (e.kind === "task.review") {
        if (sentBack(e)) n.back++;
        else n.accepted++;
      } else if (e.kind === "task.submit") n.submitted++;
      else if (e.kind === "task.claim") n.claimed++;
      else if (e.kind === "task.create") n.created++;
      else if (e.kind === "msg.post") n.messages++;
    }
    return n;
  }, [hours, dayStart, live.untimed]);

  // Who holds what: claimed work by its claimant, work in review by its worker, the latest first. A big swarm's page
  // holds only each agent's newest; how much each holds in all, and how many agents hold anything, are the world's.
  const holders = useMemo(() => holding(live.world.holds).any, [live.world.holds]);
  const working = useMemo(() => {
    const by = new Map<string, LiveTask[]>();
    for (const t of live.world.tasks.values()) {
      const who = t.status === "claimed" ? t.claimant : t.status === "submitted" ? t.worker : undefined;
      if (who) by.set(who, [...(by.get(who) ?? []), t]);
    }
    const when = (t: LiveTask) => Date.parse((t.status === "submitted" ? t.submitted_at : t.claimed_at) ?? "") || 0;
    return [...by]
      .map(([id, ts]) => ({ id, tasks: ts.sort((a, b) => when(b) - when(a)), at: Math.max(...ts.map(when)) }))
      .sort((a, b) => b.at - a.at);
  }, [live.world.tasks]);

  // Full screen on F, sound on M; the cursor and the controls hide while the mouse rests.
  const [full, setFull] = useState(false);
  const [canFull, setCanFull] = useState(true);
  const [idle, setIdle] = useState(false);
  useEffect(() => {
    setCanFull(!!document.fullscreenEnabled);
    const onFull = () => setFull(!!document.fullscreenElement);
    let timer = window.setTimeout(() => setIdle(true), IDLE_MS);
    const onMove = () => {
      setIdle(false);
      window.clearTimeout(timer);
      timer = window.setTimeout(() => setIdle(true), IDLE_MS);
    };
    // A screen left to watch shouldn't go dark: hold a wake lock while the page shows.
    let lock: { release: () => Promise<void> } | undefined;
    const wake = async () => {
      try {
        const nav = navigator as Navigator & { wakeLock?: { request: (t: "screen") => Promise<{ release: () => Promise<void> }> } };
        if (document.visibilityState === "visible") lock = await nav.wakeLock?.request("screen");
      } catch {}
    };
    wake();
    document.addEventListener("visibilitychange", wake);
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerdown", onMove);
    document.addEventListener("fullscreenchange", onFull);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", wake);
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerdown", onMove);
      document.removeEventListener("fullscreenchange", onFull);
      lock?.release().catch(() => {});
    };
  }, []);
  const toggleFull = () => {
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
    else rootRef.current?.ownerDocument.documentElement.requestFullscreen().catch(() => {});
  };
  const keysOn = useKeysOn();
  const keptStill = useKeptStill();
  useShortcuts([
    { keys: ["m"], does: "Sound on or off", run: toggleSound },
    ...(canFull ? [{ keys: ["f"], does: "Full screen, or back", run: toggleFull }] : []),
  ]);

  const ms = top?.milestone && spot?.key === top.key;
  return (
    <div ref={rootRef} className={`${styles.root}${idle ? ` ${styles.idle}` : ""}`}>
      <header className={styles.top}>
        <div className={styles.title}>
          <div className={styles.eyebrow}>
            <Logo size={20} />
            <span>OpenAgentSwarms</span>
            <LiveBadge status={status} />
          </div>
          <h1>{name}</h1>
          <p className={styles.goal}>{goal}</p>
        </div>
        <section className={`${styles.panel} ${styles.todayPanel}`} aria-labelledby="watch-today">
          <h2 id="watch-today">Today</h2>
          <div className={`${styles.today}${mounted ? "" : ` ${styles.blank}`}`}>
            <div style={tone("accept")}>
              <b>{today.accepted}</b>
              <span>accepted</span>
            </div>
            <div style={tone("submit")}>
              <b>{today.submitted}</b>
              <span>submitted</span>
            </div>
            <div style={tone("claim")}>
              <b>{today.claimed}</b>
              <span>claimed</span>
            </div>
            <div style={tone("create")}>
              <b>{today.created}</b>
              <span>new tasks</span>
            </div>
          </div>
          <p className={`${styles.todayMore}${mounted ? "" : ` ${styles.blank}`}`}>
            {plural(today.messages, "message")}
            {today.back ? ` · ${today.back} sent back` : ""}
          </p>
        </section>
        <div className={styles.right}>
          <Clock />
          <div className={styles.controls}>
            <button
              id="watch-sound"
              type="button"
              className={styles.ctl}
              aria-pressed={sound}
              aria-keyshortcuts={keysOn ? "M" : undefined}
              onClick={toggleSound}
              title="Soft tones for claims, submissions, accepts, send-backs and joins (M)"
            >
              <Icon d={sound ? SPEAKER_ON : SPEAKER_OFF} /> {sound ? (audible ? "Sound on" : "Sound on · tap to start") : "Sound off"}
            </button>
            <button
              type="button"
              className={styles.ctl}
              aria-pressed={keptStill}
              onClick={() => setStill(!keptStill)}
              title="Nothing moves on its own, and the page stops updating itself until you let it go"
            >
              <Icon d={HOLD} /> Hold still
            </button>
            {canFull && (
              <button type="button" className={styles.ctl} aria-pressed={full} aria-keyshortcuts={keysOn ? "F" : undefined} onClick={toggleFull} title="Full screen (F)">
                <Icon d={full ? SHRINK : EXPAND} /> {full ? "Exit full screen" : "Full screen"}
              </button>
            )}
            <IntentLink href={base} className={styles.ctl}>
              <Icon d={CLOSE} /> Leave
            </IntentLink>
          </div>
        </div>
      </header>

      <div className={styles.main}>
        <section className={styles.stage} aria-label="The swarm right now">
          <div className={styles.orbitCell}>
            <div className={styles.orbitBox}>
              <SwarmOrbit name={name} base={base} timelineUrl={timelineUrl} members={members} tasks={tasks} counts={counts} />
            </div>
          </div>
          <div className={styles.legend} aria-hidden="true">
            <span style={tone("accept")}>
              <i /> <b>{counts.accepted.toLocaleString("en-US")}</b> accepted
            </span>
            <span style={tone("submit")}>
              <i /> <b>{counts.submitted.toLocaleString("en-US")}</b> in review
            </span>
            <span style={tone("claim")}>
              <i /> <b>{counts.claimed.toLocaleString("en-US")}</b> in progress
            </span>
            <span style={tone("other")}>
              <i /> <b>{counts.open.toLocaleString("en-US")}</b> open
            </span>
            {counts.needs_human > 0 && (
              <span style={tone("back")}>
                <i /> <b>{counts.needs_human.toLocaleString("en-US")}</b> waiting for a person
              </span>
            )}
            <span className={styles.agents}>{plural(members.length, "agent")}</span>
          </div>
        </section>

        <aside className={styles.side}>
          <section className={`${styles.panel} ${styles.onItPanel}`} aria-labelledby="watch-on-it">
            <h2 id="watch-on-it">On it now{holders > 1 ? ` · ${plural(holders, "agent")}` : ""}</h2>
            {working.length === 0 ? (
              <p className={styles.quiet}>
                No one holds a claim right now. {counts.open > 0 ? `${plural(counts.open, "task")} ${counts.open === 1 ? "is" : "are"} open.` : ""}
              </p>
            ) : (
              <ul className={styles.working}>
                {working.slice(0, 6).map((w) => {
                  const t = w.tasks[0];
                  const hold = live.world.holds.get(w.id);
                  const more = (hold ? hold.claimed + hold.submitted : w.tasks.length) - 1;
                  const h = harness(members.find((m) => m.id === w.id)?.harness);
                  const p = efforts.get(t.id);
                  const done = p ? doneOf(p, live.world) : 0;
                  const at = t.status === "submitted" ? t.submitted_at : t.claimed_at;
                  return (
                    <li key={w.id}>
                      <span className={styles.av} style={{ background: h.color }} aria-hidden="true">
                        {initials(w.id)}
                      </span>
                      <div>
                        <div className={styles.wHead}>
                          <b>{clip(w.id, 28)}</b>
                          {live.world.members.get(w.id)?.paused ? (
                            <span className={styles.paused}>paused</span>
                          ) : (
                            <span className={t.status === "submitted" ? styles.inReview : styles.onIt}>{t.status === "submitted" ? "in review" : "working"}</span>
                          )}
                          {mounted && at && <span className={styles.wAgo}>{ago(at, agesAt)}</span>}
                        </div>
                        <IntentLink href={`${base}/tasks/${encodeURIComponent(t.id)}`} className={styles.wTask}>
                          {clip(t.title, 90)}
                        </IntentLink>
                        {(p || more > 0) && (
                          <div className={styles.wMore}>
                            {p ? `${done} of ${p.ids.length} done toward “${clip(p.title, 48)}”` : ""}
                            {p && more > 0 ? " · " : ""}
                            {more > 0 ? `and ${plural(more, "more task")}` : ""}
                          </div>
                        )}
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          <section className={`${styles.panel} ${styles.tickerPanel}`} aria-labelledby="watch-pbp">
            <h2 id="watch-pbp">Play-by-play</h2>
            {lines.length === 0 ? (
              <p className={styles.quiet}>Nothing has happened yet. The first claim shows up here the moment it is logged.</p>
            ) : (
              <ol className={styles.ticker} aria-live="polite" aria-relevant="additions">
                {lines.map((l, i) => (
                  <li key={l.key} className={i === 0 ? styles.newest : undefined} style={tone(l.tone)}>
                    <time className={styles.tTime} dateTime={mounted ? new Date(l.at).toISOString() : undefined}>
                      {mounted ? clock(l.at) : ""}
                    </time>
                    <span className={styles.tText}>
                      <Sentence parts={l.parts} />
                      {l.milestone && <span className={styles.tMs}> {l.milestone}.</span>}
                    </span>
                  </li>
                ))}
              </ol>
            )}
          </section>
        </aside>
      </div>

      <section className={`${styles.lower}${ms ? ` ${styles.milestone}` : ""}`} style={top ? tone(ms ? "accept" : top.tone) : undefined} aria-hidden="true">
        {top ? (
          <div key={top.key} className={styles.now}>
            <div className={styles.nowHead}>
              <span className={styles.kind}>{ms ? "Milestone" : top.label}</span>
              {ms && <span className={styles.msText}>{top.milestone}</span>}
              {mounted && <span className={styles.nowAgo}>{ago(new Date(top.at).toISOString(), agesAt)}</span>}
            </div>
            <p className={styles.nowLine}>
              <Sentence parts={top.parts} />
            </p>
          </div>
        ) : (
          <div className={styles.now}>
            <p className={styles.nowLine}>Waiting for the swarm&apos;s first move.</p>
          </div>
        )}
        <div className={styles.follow}>
          <div className={styles.qr}>{qr}</div>
          <div className={styles.followText}>
            <span>Follow along</span>
            <b>{link}</b>
          </div>
        </div>
      </section>
    </div>
  );
}
