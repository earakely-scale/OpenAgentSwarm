"use client";

import { useEffect, type Dispatch, type RefObject, type SetStateAction } from "react";
import { clip } from "@/lib/format";
import { frameStep } from "@/lib/frame";
import type { Ev, Snap } from "@/lib/orbit";
import { eventsOf, replayStart, replayTo, type Replay } from "@/lib/orbitReplay";
import type { Timeline } from "@/lib/types";

export { replayStart };

/** An arc from an agent to the work it just moved. */
export type Flash = { key: number; task: string; from: string; color: string };

/** What the orbit keeps of its replay, which the replay's parts move: the orbit reads them as it draws. */
export type ReplayCtl = {
  vt: RefObject<number>;
  cursor: RefObject<number>;
  replay: RefObject<Replay | undefined>;
  pending: RefObject<Flash[]>;
  flashKey: RefObject<number>;
  snap: RefObject<Snap>;
  live: RefObject<Snap>;
  kick: RefObject<(jump?: boolean) => void>;
  scrub: RefObject<HTMLInputElement | null>;
  clock: RefObject<HTMLSpanElement | null>;
  setCursor: Dispatch<SetStateAction<number>>;
  setFlashes: Dispatch<SetStateAction<Flash[]>>;
  setPlaying: Dispatch<SetStateAction<boolean>>;
};

const REPLAY_SECONDS = 60;
/** How often a playing replay redraws its dots; the animation loop moves them every frame in between. */
const PAINT_MS = 100;

const VERB: Record<string, string> = {
  created: "created",
  claimed: "claimed",
  submitted: "submitted",
  accepted: "accepted",
  sent_back: "sent back",
  reopened: "reopened",
  released: "let go of",
};

/** How many events are at or before virtual time v, counted from a nearby answer. */
function cursorAt(events: Ev[], v: number, from = 0): number {
  let c = Math.max(0, Math.min(from, events.length));
  while (c > 0 && events[c - 1].v > v) c--;
  while (c < events.length && events[c].v <= v) c++;
  return c;
}

const hhmm = (ms: number) => new Date(ms).toISOString().slice(11, 16);

/** The replay's clock in UTC: the real time between the two events around a virtual time, looked for from `from`. */
function clockAt(events: Ev[], v: number, from = 0): string {
  if (!events.length) return "";
  let i = Math.max(0, Math.min(from, events.length - 1));
  while (i > 0 && events[i].v > v) i--;
  while (i < events.length - 1 && events[i + 1].v <= v) i++;
  const a = events[i];
  const b = events[Math.min(i + 1, events.length - 1)];
  const f = b.v > a.v ? Math.min(1, Math.max(0, (v - a.v) / (b.v - a.v))) : 0;
  const t = a.at + (b.at - a.at) * f;
  return `${new Date(t).toISOString().slice(5, 16).replace("T", " ")} UTC`;
}

const flashOf = (ctl: ReplayCtl, e: Ev): Flash | undefined =>
  (e.kind === "accepted" || e.kind === "sent_back") && e.task && e.actor
    ? { key: ++ctl.flashKey.current, task: e.task, from: e.actor, color: e.kind === "accepted" ? "var(--amber)" : "var(--bad)" }
    : undefined;

/** The swarm's whole history as the replay plays it, with the places its end gives accepted work in the core. */
export async function readReplay(res: Response, live: Snap) {
  if (!res.ok) throw new Error(String(res.status));
  const tl = (await res.json()) as Timeline;
  const events = eventsOf(tl, live);
  if (!events.length) throw new Error("empty");
  const end = replayTo(replayStart(), events, events.length);
  const placed = new Map<string, number>();
  for (const [id, t] of end.snap.tasks) if (t.s === "accepted" && t.order !== undefined) placed.set(id, t.order);
  return { events, placed, titles: new Map(tl.tasks.map((t) => [t.id, t.title])) };
}

/** Moves the replay to virtual time v, as the reader drags its slider. */
function scrubTo(ctl: ReplayCtl, events: Ev[], v: number) {
  ctl.vt.current = v;
  const c = cursorAt(events, v, ctl.cursor.current);
  ctl.cursor.current = c;
  ctl.replay.current = replayTo(ctl.replay.current ?? replayStart(), events, c);
  ctl.setCursor(c);
  if (ctl.clock.current) ctl.clock.current.textContent = clockAt(events, v, c - 1);
}

/** The replay's clock while it plays: advances virtual time, plays each event it passes, and lets React redraw a few
 * times a second. */
export function ReplayDriver({ ctl, events, speed }: { ctl: ReplayCtl; events: Ev[]; speed: number }) {
  useEffect(() => {
    const total = events.length ? events[events.length - 1].v : 0;
    if (!total) return;
    let raf = 0;
    let last = performance.now();
    let painted = 0;
    let dirty = false;
    const rate = (total / (REPLAY_SECONDS * 1000)) * speed;
    const paint = () => {
      dirty = false;
      ctl.setCursor(ctl.cursor.current);
      const fresh = ctl.pending.current.splice(0);
      if (fresh.length) ctl.setFlashes((f) => [...f, ...fresh].slice(-8));
    };
    const tick = (now: number) => {
      raf = requestAnimationFrame(tick);
      const dt = frameStep(now, last, 64);
      last = now;
      ctl.vt.current = Math.min(total, ctl.vt.current + dt * rate);
      const from = ctl.cursor.current;
      const c = cursorAt(events, ctl.vt.current, from);
      if (ctl.scrub.current) ctl.scrub.current.value = String(Math.round(ctl.vt.current));
      if (ctl.clock.current) ctl.clock.current.textContent = clockAt(events, ctl.vt.current, c - 1);
      if (c !== from) {
        for (let i = from; i < c; i++) {
          const f = flashOf(ctl, events[i]);
          if (f) ctl.pending.current.push(f);
        }
        ctl.pending.current = ctl.pending.current.slice(-8);
        ctl.cursor.current = c;
        ctl.replay.current = replayTo(ctl.replay.current ?? replayStart(), events, c);
        ctl.snap.current = c < events.length ? ctl.replay.current.snap : ctl.live.current;
        ctl.kick.current();
        dirty = true;
      }
      const done = ctl.vt.current >= total;
      if (dirty && (done || now - painted >= PAINT_MS)) {
        painted = now;
        paint();
      }
      if (done) ctl.setPlaying(false);
    };
    raf = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(raf);
      if (dirty) paint();
    };
  }, [ctl, events, speed]);
  return null;
}

/** The replay's big clock over the orbit. */
export function ReplayClock({ ctl, events }: { ctl: ReplayCtl; events: Ev[] }) {
  return (
    <span ref={ctl.clock} className="orbit-bigclock mono" aria-hidden="true">
      {events.length ? clockAt(events, 0) : ""}
    </span>
  );
}

/** The last few events the replay played, newest first. */
export function ReplayTicker({ events, cursor, titles, playing }: { events: Ev[]; cursor: number; titles: Map<string, string>; playing: boolean }) {
  const ticker = events.slice(Math.max(0, cursor - 4), cursor).reverse();
  return (
    <div className="orbit-ticker" aria-live={playing ? "off" : "polite"}>
      {ticker.map((e, i) => (
        <div key={cursor - 1 - i} className={i === 0 ? "tick-now" : undefined}>
          <time>{hhmm(e.at)}</time> <b>{clip(e.actor ?? "", 20)}</b>{" "}
          {e.kind === "joined" ? "joined the swarm" : <>{VERB[e.kind] ?? e.kind} <q>{clip(titles.get(e.task ?? "") ?? e.task ?? "", 54)}</q></>}
        </div>
      ))}
    </div>
  );
}

/** The replay's slider, its speed and the way back to the swarm now. */
export function ReplayControls({ ctl, events, cursor, speed, setSpeed, onLive }: { ctl: ReplayCtl; events: Ev[]; cursor: number; speed: number; setSpeed: Dispatch<SetStateAction<number>>; onLive: () => void }) {
  const total = events.length ? events[events.length - 1].v : 0;
  return (
    <>
      <input
        ref={ctl.scrub}
        type="range"
        min={0}
        max={Math.max(1, Math.round(total))}
        step={Math.max(1, Math.round(total / 200))}
        defaultValue={0}
        aria-label="Replay position"
        aria-valuetext={cursor > 0 && events[cursor - 1] ? `${new Date(events[cursor - 1].at).toISOString().slice(5, 16).replace("T", " ")} UTC` : "the start"}
        onChange={(e) => {
          ctl.setPlaying(false);
          scrubTo(ctl, events, Number(e.target.value));
        }}
      />
      <button type="button" className="btn btn-sm" onClick={() => setSpeed((s) => (s >= 4 ? 1 : s * 2))} aria-label={`Replay speed, ${speed}×`}>
        {speed}×
      </button>
      <button type="button" className="btn btn-sm" onClick={onLive}>
        Live
      </button>
    </>
  );
}
