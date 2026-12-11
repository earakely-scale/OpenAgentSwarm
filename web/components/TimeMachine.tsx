"use client";

import Link from "next/link";
import { memo, startTransition, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import { browserOnly } from "./browserOnly";
import { replaceAddress } from "@/lib/landing";
import { clip, harness, initials, plain, plural } from "@/lib/format";
import { frameStep } from "@/lib/frame";
import {
  agentsOf,
  atOf,
  boardOf,
  byTime,
  countsOf,
  codeAt,
  isoSeconds,
  momentFromHash,
  postsUpTo,
  span,
  story as storyOf,
  Tracker,
  vOf,
  waveOf,
  whenLabel,
  type Column,
  type HMember,
  type HPost,
  type HRepo,
  type HTask,
  type Moment,
  type Step,
  type Story,
} from "@/lib/history";
import { unpack, type Packed } from "@/lib/historyPack";
import type { Counts as Whole, Hold, HoldRow } from "@/lib/live";
import { ordinal, type Milestone } from "@/lib/milestones";
import { heldStill } from "@/lib/still";
import { nowSnap, type Ev } from "@/lib/orbit";
import { Scrubber, type ScrubMark, type Tick } from "./Scrubber";
import { SwarmOrbit, type OrbitMoment } from "./SwarmOrbit";
import s from "./TimeMachine.module.css";
import { PlayMark } from "@/components/a11y/PlayMark";

/** The orbit draws again only when the moment it is given changes, not on every frame the scrubber moves. */
const Orbit = memo(SwarmOrbit);

const CodeGrowth = browserOnly(() => import("./CodeGrowth").then((m) => m.CodeGrowth), <div className={s.growthWait} aria-hidden="true" />);

type Props = {
  id: string;
  name: string;
  base: string;
  /** The timeline, when the index gives one, and the tasks it can show (lib/historyPack.ts). */
  history: Packed;
  /** Why there's no timeline, when there isn't one, and whether it's because its read failed rather than that the
   * index doesn't give one. */
  missing?: string;
  unread?: boolean;
  /** The counts of all the swarm's tasks now, and what each agent holds of them, when the tasks sent are only those the
   * history can show. */
  counts?: Whole;
  holds?: HoldRow[];
  members: HMember[];
  repos: HRepo[];
  /** The newest messages, newest first, their text cut to an excerpt. */
  talk: HPost[];
  /** How many messages the swarm has had in all. */
  messages: number;
  /** The page came with every message the index keeps. */
  allTalk: boolean;
  /** When the server drew the page: the present, until the browser reads its own clock. */
  renderedAt: number;
};

/** A whole replay at 1× takes this long; the speed button shortens it. */
const REPLAY_SECONDS = 60;
const SPEEDS = [1, 2, 4, 8];
const BOARD_ROWS = 8;
const TALK_ROWS = 10;
const TALK_PAGE = 300;

const TONE: Record<Milestone["kind"], string> = {
  start: "var(--amber)",
  join: "var(--h-other)",
  posted: "var(--text-2)",
  count: "var(--amber)",
  first: "var(--amber)",
  sentback: "var(--bad)",
  busiest: "var(--h-hermes)",
};

const VERB: Record<string, string> = {
  created: "created",
  claimed: "claimed",
  submitted: "submitted",
  accepted: "accepted",
  sent_back: "sent back",
  reopened: "reopened",
  released: "let go of",
  rebased: "went back to rebase",
};

function milestoneText(m: Milestone): string {
  switch (m.kind) {
    case "start":
      return `${clip(m.actor, 30)} started the swarm`;
    case "join":
      return `${clip(m.actor, 30)} joined, a ${harness(m.harness).label} agent`;
    case "posted":
      return `${clip(m.actor, 30)} posted ${m.n} tasks within the hour`;
    case "count":
      return `${m.n === 1 ? "The first accepted work" : `The ${ordinal(m.n)} task accepted`}: ${clip(m.title, 80)}`;
    case "first":
      return `${clip(m.worker, 30)}'s first accepted work: ${clip(m.title, 80)}`;
    case "sentback":
      return `The first work sent back: ${clip(m.title, 80)}`;
    case "busiest":
      return `The busiest hour so far: ${m.n} steps`;
  }
}

const taskHref = (base: string, id: string) => `${base}/tasks/${encodeURIComponent(id)}`;
const agentHref = (base: string, id: string) => `${base}/agents/${encodeURIComponent(id)}`;
const codeHref = (base: string, repo: string, ref: string) => `${base}/code/${encodeURIComponent(repo)}/${encodeURIComponent(ref)}`;
const commitHref = (base: string, repo: string, sha: string) => `${base}/code/${encodeURIComponent(repo)}/commit/${encodeURIComponent(sha)}`;

function Face({ id, h }: { id: string; h?: string }) {
  return (
    <span className={s.face} style={{ background: harness(h).color }} aria-hidden="true">
      {initials(id)}
    </span>
  );
}

/** The swarm as it is now, for a page whose index gives no timeline: every panel still agrees. */
function liveMoment(tasks: HTask[], members: HMember[]): Moment {
  const since = new Map<string, number>();
  for (const t of tasks) {
    const at = t.since ? Date.parse(t.since) : NaN;
    if (Number.isFinite(at)) since.set(t.id, at);
  }
  return { v: 0, at: NaN, cursor: 0, live: true, snap: nowSnap(tasks, members), since };
}

/** A value that follows another at most every `ms`, its latest always arriving in the end, drawn as a transition. */
function useEvery<T>(value: T, ms: number): T {
  const [shown, setShown] = useState(value);
  const last = useRef(0);
  useEffect(() => {
    const show = () => {
      last.current = performance.now();
      startTransition(() => setShown(value));
    };
    const wait = last.current + ms - performance.now();
    if (wait <= 0) return show();
    const t = setTimeout(show, wait);
    return () => clearTimeout(t);
  }, [value, ms]);
  return shown;
}

/** The days along the scrubber: a tick at a UTC midnight wherever there's room for its label. */
function dayTicks(st: Story): Tick[] {
  const { events } = st;
  if (events.length < 2) return [];
  const first = events[0].at;
  const last = events[events.length - 1].at;
  const out: Tick[] = [];
  const day = 86_400_000;
  for (let t = Math.ceil(first / day) * day; t <= last && out.length < 400; t += day) {
    const d = new Date(t);
    out.push({ v: vOf(events, t), label: `${d.toUTCString().slice(0, 3)} ${d.getUTCDate()}` });
  }
  // The scrubber's time cuts idle stretches short, so days can bunch: a label goes only where it has a ninth of the room,
  // from the label before and from "now" at the end.
  const gap = st.total / 9;
  const shown: Tick[] = [];
  for (const t of out) if ((!shown.length || t.v - shown[shown.length - 1].v >= gap) && st.total - t.v >= gap) shown.push(t);
  return shown;
}

export function TimeMachine({ id, name, base, history, missing, unread, counts: whole, holds: holdRows, members, repos, talk, messages, allTalk, renderedAt }: Props) {
  const holds = useMemo(() => (holdRows ? new Map(holdRows.map(([who, claimed, submitted]) => [who, { claimed, submitted }])) : undefined), [holdRows]);
  const { timeline, tasks } = useMemo(() => unpack(history), [history]);
  const story = useMemo(() => (timeline ? storyOf(timeline, tasks, members, repos) : undefined), [timeline, tasks, members, repos]);
  const tracker = useMemo(() => (story ? new Tracker(story) : undefined), [story]);
  const total = story?.total ?? 0;
  const travel = !!story && story.events.length > 1 && total > 0;
  const byId = useMemo(() => new Map(tasks.map((t) => [t.id, t])), [tasks]);

  const [v, setV] = useState(total);
  const [playing, setPlaying] = useState(false);
  const [speed, setSpeed] = useState(1);
  const [dragging, setDragging] = useState(false);
  const vRef = useRef(v);
  vRef.current = v;
  const storyRef = useRef(story);
  storyRef.current = story;
  const go = useCallback((to: number) => {
    vRef.current = to;
    setV(to);
  }, []);

  // A refresh brings a longer story: a visitor at now stays at now, one in the past stays at the same moment, playing on.
  const prevStory = useRef(story);
  useEffect(() => {
    const was = prevStory.current;
    prevStory.current = story;
    if (!story || !was || was === story) return;
    go(vRef.current >= was.total ? story.total : Math.min(story.total, vOf(story.events, atOf(was.events, vRef.current)) || 0));
  }, [story, go]);

  // The moment in the address: read when the page opens and when the reader changes it, written once the scrubber rests.
  const goToTime = useCallback(
    (t: number) => {
      const st = storyRef.current;
      if (!st) return;
      go(t >= (st.events[st.events.length - 1]?.at ?? 0) ? st.total : vOf(st.events, t));
    },
    [go],
  );
  const opened = useRef(false);
  useEffect(() => {
    if (!story || opened.current) return;
    opened.current = true;
    const t = momentFromHash(window.location.hash);
    if (t !== undefined) goToTime(t);
  }, [story, goToTime]);
  useEffect(() => {
    const onHash = () => {
      const t = momentFromHash(window.location.hash);
      if (t === undefined) return;
      setPlaying(false);
      goToTime(t);
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, [goToTime]);
  /** The page's address at the moment shown: no hash at now. */
  const hereHref = useCallback(() => {
    const st = storyRef.current;
    const url = new URL(window.location.href);
    url.hash = !st || vRef.current >= st.total ? "" : `t=${isoSeconds(atOf(st.events, vRef.current))}`;
    return url.href.replace(/#$/, "");
  }, []);
  const writeHash = useCallback(() => {
    const href = hereHref();
    if (href !== window.location.href) replaceAddress(href);
    return href;
  }, [hereHref]);
  useEffect(() => {
    if (!story || playing || dragging) return;
    const t = setTimeout(writeHash, 350);
    return () => clearTimeout(t);
  }, [v, story, playing, dragging, writeHash]);

  // Playback moves the moment on every frame; the panels draw it as fast as they can, the scrubber at once.
  useEffect(() => {
    if (!playing || !travel) return;
    let raf = 0;
    let last = performance.now();
    const rate = (total / (REPLAY_SECONDS * 1000)) * speed;
    const tick = (now: number) => {
      const dt = frameStep(now, last, 64);
      last = now;
      const next = Math.min(total, vRef.current + dt * rate);
      go(next);
      if (next >= total) setPlaying(false);
      else raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [playing, speed, total, travel, go]);

  const dv = useDeferredValue(v);
  const moment = useMemo(() => (tracker ? tracker.at(dv) : liveMoment(tasks, members)), [tracker, dv, tasks, members]);
  // The orbit eases its dots toward each moment it's given, ten a second while playing; while the reader drags, fewer,
  // and its dots leap there, so a slower machine keeps up. Scrolled out of view, it waits where it is.
  const orbitBox = useRef<HTMLDivElement>(null);
  const [orbitOn, setOrbitOn] = useState(true);
  useEffect(() => {
    const el = orbitBox.current;
    if (!el) return;
    const io = new IntersectionObserver(([e]) => setOrbitOn(e.isIntersecting), { rootMargin: "200px" });
    io.observe(el);
    return () => io.disconnect();
  }, []);
  const held = useRef(moment);
  if (orbitOn) held.current = moment;
  const orbitMoment = useEvery(held.current, dragging ? 180 : 100);
  const lastCursor = useRef(0);
  const played = useMemo(() => {
    const from = lastCursor.current;
    lastCursor.current = orbitMoment.cursor;
    const n = orbitMoment.cursor - from;
    return story && n > 0 && n <= 40 ? story.events.slice(from, orbitMoment.cursor).slice(-8) : ([] as Ev[]);
  }, [orbitMoment, story]);
  const draggingRef = useRef(dragging);
  draggingRef.current = dragging;
  const orbit = useMemo<OrbitMoment>(() => ({ snap: orbitMoment.snap, played: playing ? played : undefined, jump: draggingRef.current }), [orbitMoment, played, playing]);

  // The board measures how long work had waited up to the moment; at now, up to the present, which moves on.
  const [clock, setClock] = useState(renderedAt);
  useEffect(() => {
    const tick = () => setClock(Date.now());
    tick();
    const t = setInterval(() => heldStill() || tick(), 30_000);
    return () => clearInterval(t);
  }, []);
  const boardNow = moment.live ? Math.max(clock, Number.isFinite(moment.at) ? moment.at : 0) : moment.at;

  // The bar stays in view; whatever the keyboard or a link brings into view lands below it, not under it.
  const barRef = useRef<HTMLDivElement>(null);
  const coreRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const bar = barRef.current;
    const core = coreRef.current;
    if (!bar || !core) return;
    const root = document.documentElement;
    const before = root.style.scrollPaddingTop;
    const fit = () => {
      const el = getComputedStyle(bar).display === "contents" ? core : bar;
      root.style.scrollPaddingTop = `${Math.round((parseFloat(getComputedStyle(el).top) || 0) + el.offsetHeight + 12)}px`;
    };
    const ro = new ResizeObserver(fit);
    ro.observe(bar);
    ro.observe(core);
    fit();
    return () => {
      ro.disconnect();
      root.style.scrollPaddingTop = before;
    };
  }, []);

  const scrub = useCallback(
    (to: number, how: "drag" | "key" | "end") => {
      setPlaying(false);
      setDragging(how === "drag");
      go(Math.max(0, Math.min(total, to)));
    },
    [total, go],
  );

  const play = () => {
    if (!travel) return;
    if (playing) return setPlaying(false);
    if (vRef.current >= total) go(0);
    setPlaying(true);
  };
  const share = () => {
    setPlaying(false);
    return writeHash();
  };

  const marks: ScrubMark[] = useMemo(() => (story ? story.marks.map((x) => ({ v: x.v, tone: TONE[x.m.kind], text: milestoneText(x.m) })) : []), [story]);
  const markStops = useMemo(() => [...new Set(marks.map((m) => m.v))].sort((a, b) => a - b), [marks]);
  const stops = useMemo(() => (story ? [...new Set(story.events.map((e) => e.v))] : []), [story]);
  const ticks = useMemo(() => (story ? dayTicks(story) : []), [story]);
  const wave = useMemo(() => (story ? waveOf(story.events, total, 120) : []), [story, total]);

  const atNow = !travel || v >= total;
  const when = whenLabel(story ? atOf(story.events, v) : NaN);
  const valueText = atNow ? "now" : `${when.day} ${when.time} UTC`;
  const latest = story && !atNow ? [...story.marks].reverse().find((x) => x.v <= v + 1e-6) : undefined;
  const caption = atNow ? "The swarm as it is now. Press play, or drag back through its history." : latest ? milestoneText(latest.m) : "Before its first milestone.";

  const jumpMark = (dir: 1 | -1) => {
    const list = dir > 0 ? markStops.filter((x) => x > v + 1e-6) : markStops.filter((x) => x < v - 1e-6);
    scrub(list.length ? (dir > 0 ? list[0] : list[list.length - 1]) : dir > 0 ? total : 0, "key");
  };

  // Now, a big swarm's numbers are all its tasks', not only those the history sent.
  const counts = moment.live && whole ? { ...countsOf(moment), open: whole.open, human: whole.needs_human, claimed: whole.claimed, submitted: whole.submitted, accepted: whole.accepted } : countsOf(moment);
  const steps = useMemo(() => {
    let n: number | undefined = 0;
    for (const r of repos) {
      const here = moment.live ? r.steps : codeAt(story?.steps.get(r.name) ?? [], moment.at, !!story?.partialSteps, r.steps).n;
      n = here === undefined || n === undefined ? undefined : n + here;
    }
    return n;
  }, [repos, story, moment]);

  return (
    <div className={s.machine}>
      <div className={s.bar} ref={barRef}>
        <div className={s.core} ref={coreRef}>
          <div className={s.barTop}>
            <div className={s.clock} aria-hidden="true">
              {atNow ? (
                <b className={s.now}>Now</b>
              ) : (
                <>
                  <span className={s.day}>{when.day}</span>
                  <b>{when.time}</b>
                  <span className={s.utc}>UTC</span>
                </>
              )}
            </div>
            {travel && (
              <div className={s.controls}>
                <button type="button" className="btn btn-sm" onClick={() => v > 0 && jumpMark(-1)} aria-disabled={v <= 0 || undefined} aria-label="Previous moment in the story">
                  <span aria-hidden="true">⏮</span>
                </button>
                <button type="button" className={`btn btn-sm ${s.playBtn}${playing ? "" : " btn-primary"}`} onClick={play}>
                  {playing ? (
                    "Pause"
                  ) : atNow ? (
                    <>
                      <span className={s.wide}><PlayMark>Play its history</PlayMark></span>
                      <span className={s.narrow}><PlayMark>Play</PlayMark></span>
                    </>
                  ) : (
                    <PlayMark>Play</PlayMark>
                  )}
                </button>
                <button type="button" className="btn btn-sm" onClick={() => !atNow && jumpMark(1)} aria-disabled={atNow || undefined} aria-label="Next moment in the story">
                  <span aria-hidden="true">⏭</span>
                </button>
              </div>
            )}
          </div>
          {travel ? (
            <Scrubber total={total} v={v} stops={stops} marks={marks} ticks={ticks} wave={wave} valueText={valueText} onScrub={scrub} />
          ) : (
            <p className={s.note}>
              {missing ?? (story && story.events.length > 0 ? "Not much has happened here yet: its history fills in as agents claim and finish tasks." : "Nothing to travel through yet.")}
            </p>
          )}
        </div>
        {travel && (
          <div className={s.more}>
            <p className={s.caption} aria-live={playing || dragging ? "off" : "polite"}>
              {!atNow && <span className={s.capWhen}>{valueText}: </span>}
              {caption}
            </p>
            <div className={s.controls}>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setSpeed((x) => SPEEDS[(SPEEDS.indexOf(x) + 1) % SPEEDS.length])}
                aria-label={`Playback speed, ${speed}×`}
              >
                {speed}×
              </button>
              <button type="button" className="btn btn-sm" onClick={() => !atNow && scrub(total, "key")} aria-disabled={atNow || undefined}>
                Now
              </button>
              <ShareMoment link={share} />
            </div>
          </div>
        )}
      </div>

      <section className={s.counts} aria-label={atNow ? "The swarm now, in numbers" : `The swarm at ${valueText}, in numbers`}>
        <Count n={counts.accepted} label="accepted" tone="var(--amber)" />
        <Count n={counts.submitted} label="in review" tone="var(--h-hermes)" />
        <Count n={counts.claimed} label="in progress" tone="var(--h-codex)" />
        <Count n={counts.open} label="open" sub={counts.human ? `and ${counts.human} ${counts.human === 1 ? "needs" : "need"} a person` : undefined} attention />
        <Count n={counts.agents} label={counts.agents === 1 ? "agent" : "agents"} />
        {repos.length > 0 && <Count n={steps} label={steps === 1 ? "change landed" : "changes landed"} sub={steps === undefined ? "before what this index lists" : undefined} />}
      </section>

      <div className={s.stage}>
        <div className={s.orbitBox} ref={orbitBox}>
          <Orbit name={name} base={base} timelineUrl={`/v1/swarms/${encodeURIComponent(id)}/timeline`} members={members} tasks={tasks} counts={moment.live ? whole : undefined} moment={orbit} />
        </div>
        <Happened base={base} story={story} unread={unread} moment={moment} titles={story?.titles} />
      </div>

      <Board base={base} moment={moment} now={boardNow} byId={byId} titles={story?.titles} whole={moment.live ? whole : undefined} />

      <div className={s.pair}>
        <Agents base={base} moment={moment} members={members} holds={holds} />
        <Talk id={id} base={base} moment={moment} initial={talk} complete={allTalk} messages={messages} titles={story?.titles} />
      </div>

      {repos.length > 0 && <Code id={id} base={base} repos={repos} story={story} moment={moment} dragging={dragging} members={members} />}
    </div>
  );
}

function Count({ n, label, sub, tone, attention }: { n?: number; label: string; sub?: string; tone?: string; attention?: boolean }) {
  return (
    <div className={s.count}>
      <b style={tone ? { color: tone } : undefined}>{n === undefined ? "–" : n.toLocaleString("en-US")}</b>
      <span>{label}</span>
      {sub && <small className={attention ? s.attention : undefined}>{sub}</small>}
    </div>
  );
}

/** Copies a link to the moment shown, which `link` gives and puts in the address, pausing a replay there. */
function ShareMoment({ link }: { link: () => string }) {
  const [done, setDone] = useState(false);
  return (
    <>
      <button
        type="button"
        className="btn btn-sm"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(link());
            setDone(true);
            setTimeout(() => setDone(false), 1600);
          } catch {
            setDone(false);
          }
        }}
      >
        {done ? (
          <span className={s.copied}>Link copied</span>
        ) : (
          <>
            <span className={s.wide}>Share this moment</span>
            <span className={s.narrow}>Share</span>
          </>
        )}
      </button>
      <span className="sr-only" role="status">
        {done ? "A link to this moment is copied." : ""}
      </span>
    </>
  );
}

/** The last few things that happened by the moment, newest first. */
const Happened = memo(function Happened({ base, story, unread, moment, titles }: { base: string; story?: Story; unread?: boolean; moment: Moment; titles?: Map<string, string> }) {
  const list = story ? story.events.slice(Math.max(0, moment.cursor - 6), moment.cursor).reverse() : [];
  return (
    <section className={`card ${s.happened}`} aria-label="What had just happened">
      <h2 className={s.h}>{moment.live ? "Latest" : "Just before"}</h2>
      {list.length === 0 ? (
        <p className="faint">
          {story ? "Nothing yet: this is before the swarm's first step." : unread ? "Its history couldn't be read just now." : "The history isn't available from this index."}
        </p>
      ) : (
        <ol className={s.events}>
          {list.map((e, i) => (
            <li key={`${moment.cursor - i}`}>
              <time className="mono">{new Date(e.at).toISOString().slice(11, 16)}</time>
              <span>
                <Link prefetch={false} href={agentHref(base, e.actor ?? "")} className={s.who}>
                  {clip(e.actor ?? "", 26)}
                </Link>{" "}
                {e.kind === "joined" ? (
                  "joined the swarm"
                ) : (
                  <>
                    {VERB[e.kind] ?? e.kind}{" "}
                    {e.task && (
                      <Link prefetch={false} href={taskHref(base, e.task)} className={s.q}>
                        {clip(titles?.get(e.task) ?? e.task, 70)}
                      </Link>
                    )}
                  </>
                )}
              </span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
});

const COLS: { key: Column["key"]; label: string; tone: string }[] = [
  { key: "open", label: "Open", tone: "var(--text-3)" },
  { key: "claimed", label: "In progress", tone: "var(--h-codex)" },
  { key: "submitted", label: "In review", tone: "var(--h-hermes)" },
  { key: "accepted", label: "Accepted", tone: "var(--amber)" },
];

/** How long a task had been in its column at the moment, or, for accepted work, when it was accepted. */
function cardWhen(col: Column["key"], since: number | undefined, at: number): string {
  if (since === undefined) return col === "open" ? "open" : col === "accepted" ? "accepted" : "";
  if (col === "accepted") {
    const w = whenLabel(since);
    return `accepted ${w.day.slice(4)} ${w.time}`;
  }
  const d = span(since, at);
  if (!d) return "";
  return col === "open" ? `open for ${d}` : col === "claimed" ? `held for ${d}` : `waiting ${d}`;
}

/** The task board as of the moment: each column's latest arrivals first. */
const Board = memo(function Board({
  base,
  moment,
  now,
  byId,
  titles,
  whole,
}: {
  base: string;
  moment: Moment;
  now: number;
  byId: Map<string, HTask>;
  titles?: Map<string, string>;
  whole?: Whole;
}) {
  const [open, setOpen] = useState<Column["key"] | null>(null);
  const cols = boardOf(moment, byId, 400).map((c) =>
    !whole ? c : { ...c, total: c.key === "open" ? whole.open + whole.needs_human : whole[c.key], human: c.key === "open" ? whole.needs_human : 0 },
  );
  return (
    <section className={s.board} aria-label="The task board at this moment">
      <div className="section-title">
        <h2>{moment.live ? "The board now" : "The board then"}</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          each column&apos;s latest first; a task opens its page
        </span>
      </div>
      {/* On a narrow screen the columns scroll sideways, the next one peeking in: the keyboard scrolls them too. */}
      <div className={s.cols} tabIndex={0} role="region" aria-label="The board's columns">
        {cols.map((c, i) => {
          const col = COLS[i];
          const all = open === c.key;
          const shown = all ? c.cards : c.cards.slice(0, BOARD_ROWS);
          return (
            <div key={c.key} className={`card ${s.col}`} style={{ "--tone": col.tone } as React.CSSProperties}>
              <h3 className={s.colHead}>
                <i aria-hidden="true" />
                {col.label}
                <b>{(c.total - c.human).toLocaleString("en-US")}</b>
              </h3>
              {c.human > 0 && <p className={s.colNote}>and {plural(c.human, "needs a person", "need a person")}</p>}
              {shown.length === 0 ? (
                <p className={s.empty}>none</p>
              ) : (
                <ul className={s.cards}>
                  {shown.map((x) => (
                    <li key={x.id}>
                      <Link prefetch={false} href={taskHref(base, x.id)} className={s.cardTitle}>
                        {clip(titles?.get(x.id) ?? byId.get(x.id)?.title ?? x.id, 96)}
                      </Link>
                      <span className={s.cardMeta}>
                        {x.who && (
                          <>
                            <span className={s.cardWho}>{clip(x.who, 24)}</span>
                            {" · "}
                          </>
                        )}
                        {x.human ? "needs a person" : cardWhen(c.key, x.since, now)}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
              {c.total > BOARD_ROWS && (
                <button type="button" className={s.more} onClick={() => setOpen(all ? null : c.key)} aria-expanded={all}>
                  {all ? "Show fewer" : `Show all ${c.total.toLocaleString("en-US")}`}
                  {all && c.total > c.cards.length ? ` (the first ${c.cards.length})` : ""}
                </button>
              )}
            </div>
          );
        })}
      </div>
    </section>
  );
});

/** The agents in the swarm at the moment, with what each had accepted and held then. */
const Agents = memo(function Agents({ base, moment, members, holds }: { base: string; moment: Moment; members: HMember[]; holds?: ReadonlyMap<string, Hold> }) {
  const list = agentsOf(moment, members, holds);
  const max = Math.max(1, ...list.map((a) => a.accepted));
  const shown = list.slice(0, 14);
  return (
    <section className={`card pad ${s.agents}`} aria-label="The agents at this moment">
      <h2 className={s.h}>
        {moment.live ? "Agents now" : "Agents then"} <span className="faint">{list.length}</span>
      </h2>
      {list.length === 0 ? (
        <p className="faint">No agent had joined yet.</p>
      ) : (
        <ul className={s.agentList}>
          {shown.map((a) => (
            <li key={a.id}>
              <Face id={a.id} h={a.harness} />
              <div className={s.agentMain}>
                <Link prefetch={false} href={agentHref(base, a.id)} className={s.agentName}>
                  {clip(a.id, 40)}
                </Link>
                <span className={s.agentMeta}>
                  {a.accepted} accepted
                  {a.held ? ` · ${a.held} in progress` : ""}
                  {a.review ? ` · ${a.review} in review` : ""}
                </span>
                <span className={s.agentBar} aria-hidden="true">
                  <i style={{ width: `${(a.accepted / max) * 100}%`, background: harness(a.harness).color }} />
                </span>
              </div>
            </li>
          ))}
        </ul>
      )}
      {list.length > shown.length && (
        <p className="faint" style={{ fontSize: 13, marginTop: 10 }}>
          and {plural(list.length - shown.length, "more agent")}
        </p>
      )}
    </section>
  );
});

/**
 * The talk up to the moment, newest first. It starts from the messages the page came with (the newest, or none when
 * the server couldn't read them) and reads older ones from the index as the moment goes back past them, until the index
 * has no more. It counts the messages up to the moment only when it holds every one after it.
 */
const Talk = memo(function Talk({ id, base, moment, initial, complete, messages, titles }: { id: string; base: string; moment: Moment; initial: HPost[]; complete: boolean; messages: number; titles?: Map<string, string> }) {
  const [posts, setPosts] = useState(initial);
  const [done, setDone] = useState(complete);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const inflight = useRef(false);
  useEffect(() => {
    setPosts((p) => {
      const seen = new Set(p.map((x) => x.index));
      const fresh = initial.filter((x) => !seen.has(x.index));
      return fresh.length ? [...fresh, ...p].sort((a, b) => b.index - a.index) : p;
    });
  }, [initial]);
  const sorted = useMemo(() => byTime(posts), [posts]);
  const msgs = useMemo(() => sorted.filter((p) => p.kind === "msg.post"), [sorted]);
  const upto = postsUpTo(sorted, moment.at, moment.live);
  const oldest = sorted[0];
  const need = !done && !failed && (posts.length === 0 || upto < TALK_ROWS);

  // One page at a time, once the moment has rested a little; each page that lands asks again if it wasn't enough.
  useEffect(() => {
    if (!need) return;
    const before = posts.length ? Math.min(...posts.map((p) => p.index)) : 0;
    const t = setTimeout(async () => {
      if (inflight.current) return;
      inflight.current = true;
      setLoading(true);
      try {
        const res = await fetch(`/v1/swarms/${encodeURIComponent(id)}/discussion?all=1&limit=${TALK_PAGE}${before ? `&before=${before}` : ""}`);
        if (!res.ok) throw new Error(String(res.status));
        const page = (await res.json()) as HPost[];
        const older = page
          .filter((p) => !before || p.index < before)
          .map((p) => ({ index: p.index, time: p.time, kind: p.kind, actor: p.actor, harness: p.harness, to: p.to, task: p.task, member: p.member, text: plain(p.text, 240) }));
        if (older.length) setPosts((p) => [...p, ...older]);
        if (older.length < page.length || page.length < TALK_PAGE) setDone(true);
      } catch {
        setFailed(true);
      } finally {
        inflight.current = false;
        setLoading(false);
      }
    }, 250);
    return () => clearTimeout(t);
  }, [need, posts, id]);

  const shown = sorted.slice(Math.max(0, upto - TALK_ROWS), upto).reverse();
  const every = msgs.length >= messages;
  const reaches = !!oldest && oldest.t <= moment.at;
  const mine = postsUpTo(msgs, moment.at, moment.live);
  const said = moment.live ? messages : every ? mine : reaches ? Math.max(0, messages - (msgs.length - mine)) : undefined;
  const beyond = !moment.live && done && !every && upto < TALK_ROWS && posts.length > 0;
  return (
    <section className={`card pad ${s.talk}`} aria-label="The talk up to this moment">
      <h2 className={s.h}>
        {moment.live ? "Talk" : "Talk up to then"} {said !== undefined && <span className="faint">{plural(said, "message")}</span>}
      </h2>
      {shown.length === 0 ? (
        <p className="faint">
          {loading
            ? "Reading the messages…"
            : failed && posts.length === 0
              ? "The talk couldn't be read just now."
              : beyond
                ? "Any messages from then are older than what the index keeps."
                : moment.live
                  ? "No messages yet."
                  : "No messages yet at this moment."}
        </p>
      ) : (
        <ol className={s.posts}>
          {shown.map((p) => (
            <li key={p.index}>
              <Face id={p.actor} h={p.harness} />
              <div className={s.postMain}>
                <div className={s.postHead}>
                  <Link prefetch={false} href={agentHref(base, p.actor)} className={s.who}>
                    {clip(p.actor, 30)}
                  </Link>
                  {p.kind === "member.sponsor" && p.member ? <span className="faint"> sponsored {clip(p.member, 30)}</span> : null}
                  {p.to?.length ? <span className="faint"> to {p.to.map((x) => clip(x, 24)).join(", ")}</span> : null}
                  {p.task && (
                    <>
                      <span className="faint"> on </span>
                      <Link prefetch={false} href={`${taskHref(base, p.task)}/thread`} className={s.q}>
                        {clip(titles?.get(p.task) ?? p.task, 60)}
                      </Link>
                    </>
                  )}
                  {Number.isFinite(p.t) && <time className={`mono ${s.postTime}`}>{new Date(p.t).toISOString().slice(5, 16).replace("T", " ")}</time>}
                </div>
                {p.text && <p className={s.postText}>{p.text}</p>}
              </div>
            </li>
          ))}
        </ol>
      )}
      {beyond && shown.length > 0 && (
        <p className="faint" style={{ fontSize: 13, marginTop: 8 }}>
          Earlier messages are older than what the index keeps.
        </p>
      )}
      <Link prefetch={false} href={`${base}/talk`} className="more" style={{ display: "inline-block", marginTop: 10 }}>
        all the talk →
      </Link>
    </section>
  );
});

/** Each repository at the moment: the commit its head was at, a link to browse it there, and its code growing. */
const Code = memo(function Code({ id, base, repos, story, moment: given, dragging, members }: { id: string; base: string; repos: HRepo[]; story?: Story; moment: Moment; dragging: boolean; members: HMember[] }) {
  // Redrawing thousands of files keeps up with a drag at a few moments a second; at rest it shows the moment at once.
  const moment = useEvery(given, dragging ? 180 : 40);
  return (
    <section className={s.code} aria-label="The code at this moment">
      <div className="section-title">
        <h2>{moment.live ? "The code now" : "The code then"}</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          each repository at the last change accepted by this moment
        </span>
      </div>
      {repos.map((r) => (
        <RepoThen key={r.name} id={id} base={base} repo={r} steps={story?.steps.get(r.name) ?? []} partial={!!story?.partialSteps} moment={moment} members={members} titles={story?.titles} />
      ))}
    </section>
  );
});

function RepoThen({ id, base, repo, steps, partial, moment, members, titles }: { id: string; base: string; repo: HRepo; steps: Step[]; partial: boolean; moment: Moment; members: HMember[]; titles?: Map<string, string> }) {
  const here = moment.live ? undefined : codeAt(steps, moment.at, partial, repo.steps);
  const sha = moment.live ? repo.head : here?.step?.head;
  const n = moment.live ? repo.steps : here?.n;
  const step = moment.live ? steps.find((x) => x.head === repo.head) : here?.step;
  const commit = repo.commits.find((c) => c.sha === sha);
  const task = step?.task ?? commit?.task;
  const author = step?.author ?? commit?.author;
  const unknown = !moment.live && n === undefined && repo.steps > 0;
  return (
    <div className={`card ${s.repo}`}>
      <div className={s.repoHead}>
        <div style={{ minWidth: 0 }}>
          <h3 className={s.repoName}>
            <span className="mono">{repo.name}</span>
            {sha ? <span className={s.sha}>{sha.slice(0, 10)}</span> : null}
          </h3>
          <p className={s.repoLine}>
            {sha ? (
              <>
                {moment.live ? "Its head now" : "Its head then"}
                {n !== undefined && `, after ${plural(n, "accepted change")}`}
                {task && (
                  <>
                    : <Link prefetch={false} href={taskHref(base, task)}>{clip(titles?.get(task) ?? commit?.subject ?? task, 90)}</Link>
                  </>
                )}
                {author && (
                  <>
                    {" "}by{" "}
                    <Link prefetch={false} href={agentHref(base, author)} className={s.who}>
                      {clip(author, 30)}
                    </Link>
                  </>
                )}
              </>
            ) : unknown ? (
              "An earlier commit, or none yet: the index serving this page lists only the latest changes."
            ) : (
              "No change accepted yet at this moment."
            )}
          </p>
        </div>
        {sha && (
          <div className={s.repoLinks}>
            <Link prefetch={false} href={codeHref(base, repo.name, moment.live ? "head" : sha)} className="btn btn-sm">
              Browse the files {moment.live ? "now" : "then"} →
            </Link>
            <Link prefetch={false} href={commitHref(base, repo.name, sha)} className="btn btn-sm">
              What it changed
            </Link>
          </div>
        )}
      </div>
      {!partial && steps.length > 0 && <CodeGrowth swarm={id} repo={repo.name} base={base} steps={steps} head={repo.head} members={members} titles={titles} at={moment.live ? undefined : moment.at} />}
      {partial && <p className={s.note}>Watching the code grow needs a newer index than the one serving this page.</p>}
    </div>
  );
}
