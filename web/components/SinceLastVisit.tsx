"use client";

import { lazy, Suspense, useEffect, useState } from "react";
import type { Day } from "@/lib/types";

/** The card itself, which only a returning reader's browser loads: a first visit, and every crawler, costs nothing. */
const SinceCard = lazy(() => import("./since/SinceCard"));

const KEY = (swarm: string) => `oas:last-visit:${swarm}`;
/** A visit counts as new after this long away, so moving between a swarm's pages doesn't reset it. */
const AWAY_MS = 30 * 60 * 1000;

/** What this browser keeps: when it last showed the swarm, and since when this visit counts, unset on a first visit. */
type Seen = { v: 2; since: number | null; last: number };

function stored(swarm: string): Partial<Seen> | null {
  const raw = localStorage.getItem(KEY(swarm));
  return raw ? JSON.parse(raw) : null;
}

/**
 * What happened in a swarm since this browser last looked at it. When the reader last looked is kept in this browser
 * only and never sent; dismissing the card counts the visit as seen up to now.
 */
export function SinceLastVisit({ swarm, base, hours, days, accepted, url }: { swarm: string; base: string; hours: Day[]; days: Day[]; accepted: string[]; url: string }) {
  const [since, setSince] = useState<number | null>(null);
  const [gone, setGone] = useState(false);
  useEffect(() => {
    let prev: number | null = null;
    try {
      const seen = stored(swarm);
      // Back after a while, this visit counts from when the last one ended; within a visit, from where it started
      // counting; on a first visit, from nothing, so moving between tabs never reads as a visit minutes ago.
      if (typeof seen?.last === "number" && Date.now() - seen.last > AWAY_MS) prev = seen.last;
      else if (seen?.v === 2 && typeof seen.since === "number") prev = seen.since;
      localStorage.setItem(KEY(swarm), JSON.stringify({ v: 2, since: prev, last: Date.now() } satisfies Seen));
    } catch {
      prev = null;
    }
    setSince(prev);
    // While the page is open the visit goes on, so a long read here doesn't count as time away.
    const keep = () => {
      try {
        localStorage.setItem(KEY(swarm), JSON.stringify({ v: 2, since: stored(swarm)?.since ?? prev, last: Date.now() } satisfies Seen));
      } catch {}
    };
    const t = setInterval(() => document.visibilityState === "visible" && keep(), 60_000);
    window.addEventListener("pagehide", keep);
    return () => {
      clearInterval(t);
      window.removeEventListener("pagehide", keep);
      keep();
    };
  }, [swarm]);
  if (since === null || gone) return null;
  const dismiss = () => {
    try {
      localStorage.setItem(KEY(swarm), JSON.stringify({ v: 2, since: Date.now(), last: Date.now() } satisfies Seen));
    } catch {}
    setGone(true);
  };
  return (
    <Suspense fallback={null}>
      <SinceCard since={since} base={base} hours={hours} days={days} accepted={accepted} url={url} onDismiss={dismiss} />
    </Suspense>
  );
}
