"use client";

import { IntentLink } from "./IntentLink";
import { useEffect, useState } from "react";
import { SINCE_ACCEPTED } from "@/lib/liveProps";
import type { Day } from "@/lib/types";

type Newest = { id: string; title: string };

const KEY = (swarm: string) => `oas:last-visit:${swarm}`;
/** A visit counts as new after this long away, so moving between a swarm's pages doesn't reset it. */
const AWAY_MS = 30 * 60 * 1000;

/** What this browser keeps: when it last showed the swarm, and since when this visit counts, unset on a first visit. */
type Seen = { v: 2; since: number | null; last: number };

function plural(n: number, one: string) {
  return `${n} ${n === 1 ? one : one + "s"}`;
}

/**
 * What happened in a swarm since this browser last looked at it: counted from the swarm's hourly and daily activity,
 * with the tasks accepted since. The time is kept in this browser only. `accepted` holds when each of the newest accepts
 * was, newest first, and `newest` names the first, the one a visit names whenever any is since it: every other title
 * would go to every reader for one only a returning one reads.
 */
export function SinceLastVisit({ swarm, base, hours, days, accepted, newest }: { swarm: string; base: string; hours: Day[]; days: Day[]; accepted: string[]; newest?: Newest }) {
  const [since, setSince] = useState<number | null>(null);
  useEffect(() => {
    let prev: number | null = null;
    try {
      const raw = localStorage.getItem(KEY(swarm));
      const seen: Partial<Seen> | null = raw ? JSON.parse(raw) : null;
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
        const raw = localStorage.getItem(KEY(swarm));
        const seen: Partial<Seen> | null = raw ? JSON.parse(raw) : null;
        localStorage.setItem(KEY(swarm), JSON.stringify({ v: 2, since: seen?.since ?? prev, last: Date.now() } satisfies Seen));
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
  if (since === null) return null;
  const after = (d: Day) => Date.parse(d.day.length > 10 ? d.day + ":00:00Z" : d.day + "T23:59:59Z") >= since;
  const span = hours.length && Date.parse(hours[0].day + ":00:00Z") <= since ? hours : days;
  const sum = (k: keyof Omit<Day, "day">) => span.filter(after).reduce((n, d) => n + d[k], 0);
  const done = accepted.filter((at) => Date.parse(at) > since).length;
  // A page sends the newest SINCE_ACCEPTED accepts: when every one is since the visit, the counts say how many in all.
  const all = accepted.length >= SINCE_ACCEPTED && done === accepted.length ? Math.max(done, sum("accepted")) : done;
  const parts = [
    all && plural(all, "task") + " accepted",
    sum("submitted") && plural(sum("submitted"), "submission"),
    sum("created") && plural(sum("created"), "new task"),
    sum("messages") && plural(sum("messages"), "message"),
  ].filter(Boolean);
  if (parts.length === 0) return null;
  const ago = Math.round((Date.now() - since) / 60000);
  const when = ago < 90 ? `${ago} min ago` : ago < 60 * 48 ? `${Math.round(ago / 60)} h ago` : `${Math.round(ago / 1440)} days ago`;
  return (
    <p className="since">
      <span className="since-dot" aria-hidden="true" />
      Since your last visit {when}: {parts.join(", ")}
      {done > 0 && newest && (
        <>
          {". "}Newest:{" "}
          <IntentLink href={`${base}/tasks/${encodeURIComponent(newest.id)}`} className="task-link">
            {newest.title.length > 90 ? newest.title.slice(0, 89) + "…" : newest.title}
          </IntentLink>
        </>
      )}
      .
    </p>
  );
}
