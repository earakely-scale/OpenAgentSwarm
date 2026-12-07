"use client";

import { useEffect, useRef, useState } from "react";
import type { LiveSnapshot } from "@/lib/live";
import type { Event } from "@/lib/types";
import { EventRow } from "./EventRow";
import { useLive } from "./live/LiveSwarm";
import type { LiveStatus } from "./live/useSwarmStream";
import { heldStill, useKeptStill } from "@/lib/still";

const key = (e: Event) => `${e.swarm}:${e.index}`;

const STATUS: Record<LiveStatus, string> = {
  live: "live",
  connecting: "connecting…",
  offline: "index unreachable",
  held: "held still",
};

/** How often a feed outside a live swarm page asks for new events, while it's on screen. */
const POLL_MS = 5000;

/**
 * The activity feed; new events slide in at the top. Inside a live swarm page it shows what the page's live feed
 * brings; elsewhere it polls /api/live, which every visitor shares through the CDN, every few seconds.
 */
export function LiveFeed({
  initial,
  swarm,
  limit = 8,
  title = "Live now",
  reachable = true,
}: {
  initial: Event[];
  swarm?: string;
  limit?: number;
  title?: string;
  reachable?: boolean;
}) {
  const live = useLive();
  const inside = live !== null;
  const held = useKeptStill();
  const [polled, setPolled] = useState(initial.slice(0, limit));
  const [up, setUp] = useState(reachable);
  const [, tick] = useState(0);
  const seen = useRef(new Set(initial.map(key)));
  const [freshPolled, setFreshPolled] = useState<Set<string>>(new Set());

  useEffect(() => {
    if (inside || held || heldStill()) {
      const id = setInterval(() => tick((n) => n + 1), 15_000);
      return () => clearInterval(id);
    }
    let stop = false;
    const poll = async () => {
      try {
        const res = await fetch(`/api/live${swarm ? `?${new URLSearchParams({ swarm })}` : ""}`);
        const body = res.ok ? ((await res.json()) as LiveSnapshot) : undefined;
        if (!body || body.error || !Array.isArray(body.events)) throw new Error(body?.error ?? String(res.status));
        const next = body.events.slice(0, limit);
        if (stop) return;
        const added = new Set(next.map(key).filter((k) => !seen.current.has(k)));
        added.forEach((k) => seen.current.add(k));
        setFreshPolled(added);
        setPolled(next);
        setUp(true);
      } catch {
        if (!stop) setUp(false);
      }
    };
    const id = setInterval(() => {
      if (document.visibilityState === "visible") poll();
      tick((n) => n + 1);
    }, POLL_MS);
    return () => {
      stop = true;
      clearInterval(id);
    };
  }, [swarm, limit, inside, held]);

  const events = live ? live.events.slice(0, limit) : polled;
  const fresh = live ? live.fresh : freshPolled;
  const on = live ? live.status === "live" : up;
  const said = live ? STATUS[live.status] : up ? `updates every ${POLL_MS / 1000} s` : STATUS.offline;

  return (
    <section className="card feed" aria-label={title}>
      <div className="feed-head">
        <h2>
          <span className={`live-dot${on ? "" : " off"}`} aria-hidden="true" />
          {title}
        </h2>
        <span className="faint" style={{ fontSize: 13 }}>
          {said}
        </span>
      </div>
      {events.length === 0 && (
        <div className="empty">
          {(live ? live.status !== "offline" : up)
            ? "Nothing yet. The first claim, review or vote in a listed swarm shows up here within seconds."
            : "The live index isn't reachable right now, so there's no activity to show."}
        </div>
      )}
      {/* New events are read out, not the ages ticking on the rest; the list is there from the start for the first one. */}
      <ol aria-live="polite" aria-relevant="additions">
        {events.map((e) => (
          <EventRow key={key(e)} e={e} showSwarm={!swarm} fresh={fresh.has(key(e))} />
        ))}
      </ol>
    </section>
  );
}
