"use client";

import { useEffect, useMemo, useState } from "react";
import type { Event } from "@/lib/types";
import { EventRow } from "./EventRow";
import { EVERY } from "./live/feed";
import { useLive } from "./live/liveContext";
import { useSwarmStream, type LiveStatus } from "./live/useSwarmStream";
import { useKeptStill } from "@/lib/still";

const key = (e: Event) => `${e.swarm}:${e.index}`;

const STATUS: Record<LiveStatus, string> = {
  live: "live",
  connecting: "connecting…",
  offline: "index unreachable",
  held: "held still",
};

/**
 * The activity feed; new events slide in at the top. Inside a live swarm page it shows what the page's live feed
 * brings; elsewhere it follows the tab's feed of every swarm (components/live/feed.ts), which polls /api/live, shared
 * by every visitor through the CDN, every few seconds.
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
  return live ? (
    <Feed events={live.events.slice(0, limit)} fresh={live.fresh} status={live.status} swarm={swarm} title={title} />
  ) : (
    <Polled initial={initial} swarm={swarm} limit={limit} title={title} reachable={reachable} />
  );
}

function Polled({ initial, swarm, limit, title, reachable }: { initial: Event[]; swarm?: string; limit: number; title: string; reachable: boolean }) {
  const after = useMemo(() => initial.reduce((n, e) => Math.max(n, e.index), -1), [initial]);
  const [got, setGot] = useState<Event[]>([]);
  const [fresh, setFresh] = useState<Set<string>>(new Set());
  const status = useSwarmStream(swarm ?? EVERY, swarm ? after : -1, {
    events: (list, isLive) => {
      setGot((g) => [...[...list].reverse(), ...g].slice(0, limit * 4));
      if (isLive) setFresh(new Set(list.map(key)));
    },
  });
  const events = useMemo(() => {
    const seen = new Set<string>();
    return [...got, ...initial].filter((e) => !seen.has(key(e)) && !!seen.add(key(e))).sort((a, b) => (a.swarm === b.swarm ? b.index - a.index : String(b.time ?? "").localeCompare(String(a.time ?? "")))).slice(0, limit);
  }, [got, initial, limit]);
  return <Feed events={events} fresh={fresh} status={status} reachable={reachable} swarm={swarm} title={title} polled />;
}

function Feed({
  events,
  fresh,
  status,
  reachable = true,
  swarm,
  title,
  polled,
}: {
  events: Event[];
  fresh: Set<string>;
  status: LiveStatus;
  reachable?: boolean;
  swarm?: string;
  title: string;
  polled?: boolean;
}) {
  const [, tick] = useState(0);
  const held = useKeptStill();
  useEffect(() => {
    if (held) return;
    const id = setInterval(() => tick((n) => n + 1), 15_000);
    return () => clearInterval(id);
  }, [held]);
  const on = status === "connecting" ? reachable : status !== "offline";
  return (
    <section className="card feed" aria-label={title}>
      <div className="feed-head">
        <h2>
          <span className={`live-dot${on && status !== "held" ? "" : " off"}`} aria-hidden="true" />
          {title}
        </h2>
        <span className="faint" style={{ fontSize: 13 }}>
          {!on ? STATUS.offline : polled && status !== "held" ? "updates every 5 s" : STATUS[status]}
        </span>
      </div>
      {events.length === 0 && (
        <div className="empty">
          {on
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
