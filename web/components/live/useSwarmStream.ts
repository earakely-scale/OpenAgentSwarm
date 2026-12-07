"use client";

import { useEffect, useRef, useState } from "react";
import type { LiveEvent, LiveSnapshot } from "@/lib/live";
import { heldStill } from "@/lib/still";

/**
 * live: the page's polls are answered, so an event shows by its next poll after the index logs it. connecting:
 * the first poll hasn't come back yet. offline: the index isn't answering, and the page keeps trying, less and less often.
 * held: the reader holds the site still (lib/still.ts), and the page follows nothing until they let it go.
 */
export type LiveStatus = "connecting" | "live" | "offline" | "held";

export type FeedHandlers = {
  /** New events, oldest first; `live` is false for those a page finds when it starts or comes back to following. */
  events: (events: LiveEvent[], live: boolean) => void;
  /** More happened since the last answer than an answer holds: only a fresh read of the page has it all. */
  gap?: () => void;
};

/** Longer than the two seconds a CDN keeps an answer (LIVE_CACHE), so a viewer alone in a region always gets a fresh one. */
export const POLL_MS = 2500;
/** A page in a background tab asks this often, so it isn't far behind when it's looked at again. */
const HIDDEN_MS = 30_000;
/**
 * With no new event and no click, key or scroll for this long, the page asks every QUIET_POLL_MS, and after
 * IDLE_AFTER_MS every IDLE_POLL_MS; a `steady` page, a screen left showing the swarm as Watch is, keeps POLL_MS.
 */
const QUIET_AFTER_MS = 2 * 60_000;
const QUIET_POLL_MS = 5000;
const IDLE_AFTER_MS = 15 * 60_000;
const IDLE_POLL_MS = 15_000;
/** While the site doesn't answer, each try waits twice as long as the one before, up to this. */
const MAX_BACKOFF_MS = 30_000;
/** An answer this long after the one before finds a page that wasn't following, whose events it words as catching up. */
const LOST_MS = 45_000;
const INPUT = ["pointerdown", "keydown", "wheel", "touchstart"];

/**
 * Follows a swarm's events by polling /api/live, an answer every viewer of the swarm shares through the CDN, so it
 * costs the index the same however many watch. `after` is the newest event the page already shows.
 */
export function useSwarmStream(swarm: string, after: number, on: FeedHandlers, { steady = false, held = false } = {}): LiveStatus {
  const [status, setStatus] = useState<LiveStatus>("connecting");
  const onRef = useRef(on);
  onRef.current = on;
  const afterRef = useRef(after);

  useEffect(() => {
    // Held still (lib/still.ts), the page follows nothing until the reader lets it go, and then catches up from the last
    // event it showed.
    if (held || heldStill()) {
      setStatus("held");
      return;
    }
    let stopped = false;
    let timer: number | undefined;
    let ctl: AbortController | undefined;
    let last = afterRef.current;
    let fails = 0;
    let answered = 0;
    let active = Date.now();
    const url = `/api/live?${new URLSearchParams({ swarm })}`;

    const delay = () => {
      if (fails > 0) return Math.min(MAX_BACKOFF_MS, POLL_MS * 2 ** fails);
      if (document.visibilityState !== "visible") return HIDDEN_MS;
      const quiet = Date.now() - active;
      if (steady || quiet <= QUIET_AFTER_MS) return POLL_MS;
      return quiet > IDLE_AFTER_MS ? IDLE_POLL_MS : QUIET_POLL_MS;
    };
    const schedule = (ms = delay()) => {
      window.clearTimeout(timer);
      timer = window.setTimeout(poll, ms * (0.85 + Math.random() * 0.3));
    };

    async function poll() {
      timer = undefined;
      ctl = new AbortController();
      try {
        const res = await fetch(url, { signal: ctl.signal });
        const body = res.ok ? ((await res.json()) as LiveSnapshot) : undefined;
        if (!body || body.error || !Array.isArray(body.events)) throw new Error(body?.error ?? String(res.status));
        if (stopped) return;
        const list = body.events.filter((e) => e.swarm === swarm).sort((a, b) => a.index - b.index);
        const fresh = list.filter((e) => e.index > last);
        const following = answered > 0 && Date.now() - answered < LOST_MS;
        if (fresh.length) {
          if (last >= 0 && list.length >= body.window && list[0].index > last) onRef.current.gap?.();
          last = fresh[fresh.length - 1].index;
          afterRef.current = last;
          active = Date.now();
          const now = Date.now();
          onRef.current.events(
            fresh.map((e) => ({ ...e, received: now })),
            following,
          );
        }
        answered = Date.now();
        fails = 0;
        setStatus("live");
      } catch (e) {
        if (stopped || (e as Error).name === "AbortError") return;
        fails++;
        setStatus("offline");
      }
      if (!stopped) schedule();
    }

    // A reader back at an idle page, or back to its tab, sees it catch up at once.
    const wake = () => {
      const wasQuiet = Date.now() - active > QUIET_AFTER_MS;
      active = Date.now();
      if (wasQuiet && timer !== undefined && fails === 0) schedule(POLL_MS / 5);
    };
    const onVisible = () => {
      if (document.visibilityState !== "visible" || timer === undefined) return;
      active = Date.now();
      if (Date.now() - answered > 1000) schedule(0);
    };
    const opts = { passive: true, capture: true };
    for (const type of INPUT) window.addEventListener(type, wake, opts);
    document.addEventListener("visibilitychange", onVisible);
    poll();
    return () => {
      stopped = true;
      ctl?.abort();
      window.clearTimeout(timer);
      for (const type of INPUT) window.removeEventListener(type, wake, opts);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [swarm, steady, held]);

  return status;
}
