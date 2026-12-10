"use client";

import { useEffect, useId, useState, useSyncExternalStore } from "react";
import type { LiveEvent } from "@/lib/live";
import { keyOf } from "@/lib/liveEvent";
import { sayArrival } from "@/lib/liveSay";
import { heldBadge, useHeldAt } from "@/lib/still";
import type { FeedStatus, Via } from "./feed";
import s from "./Tell.module.css";

/** The reader's choice to hear what arrives, kept in this browser; off unless they turn it on. */
const KEY = "oas:tell";
let on = false;
let read = false;
let said = { text: "", n: 0 };
const told = new Set<string>();
const watchers = new Set<() => void>();
const changed = () => watchers.forEach((w) => w());
const subscribe = (f: () => void) => {
  watchers.add(f);
  return () => {
    watchers.delete(f);
  };
};

function load() {
  if (read) return;
  read = true;
  try {
    on = localStorage.getItem(KEY) === "1";
  } catch {}
  if (on) changed();
}

function setOn(v: boolean) {
  on = v;
  try {
    if (v) localStorage.setItem(KEY, "1");
    else localStorage.removeItem(KEY);
  } catch {}
  said = { text: v ? "You'll hear what arrives on this page." : "", n: said.n + 1 };
  changed();
}

/**
 * Says what arrived, in the page's polite region, if the reader asked to be told: each event once, however many parts
 * of the page pass it on. Never assertive: it waits for the screen reader to finish what it's saying.
 */
export function tell(events: LiveEvent[]) {
  const fresh = events.filter((e) => !told.has(keyOf(e)));
  for (const e of fresh) told.add(keyOf(e));
  if (!on || !fresh.length) return;
  said = { text: sayArrival(fresh), n: said.n + 1 };
  changed();
}

const STATUS: Record<FeedStatus, string> = { live: "Live", connecting: "Connecting", offline: "Offline", held: "Held still" };

/** What the page's status means, for its title and screen readers. */
function means(status: FeedStatus, via: Via) {
  if (status === "offline") return "the index isn't answering; the page keeps trying, and reads itself again every 30 seconds meanwhile";
  if (status === "connecting") return "reaching the swarm's events";
  if (status === "held") return "you held the site still, so the page shows what it had until you let it go";
  return via === "stream" ? "the swarm's events arrive as they happen, and the page changes in place" : "the page checks for the swarm's events every few seconds and changes in place";
}

/**
 * How the page follows its swarm, with how many updates arrived since it opened, and the reader's switch to be told
 * what arrives. It holds the page's one polite region, which stays empty until the switch is on. The count rides in
 * the status, which has room for it, so its showing up moves nothing on a narrow screen either.
 */
export function LiveBar({ status, via, count, className }: { status: FeedStatus; via: Via; count: number; className?: string }) {
  useEffect(load, []);
  const v = useSyncExternalStore(subscribe, () => on, () => false);
  const text = useSyncExternalStore(subscribe, () => said, () => said);
  const [mounted, setMounted] = useState(false);
  useEffect(() => setMounted(true), []);
  const id = useId();
  const at = useHeldAt();
  const counted = count > 0 ? `; ${count === 1 ? "1 update" : `${count.toLocaleString("en-US")} updates`} since you opened it` : "";
  const held = status === "held" && at !== null ? heldBadge(at) : undefined;
  const label = held?.label ?? STATUS[status];
  const says = `${label}: ${held?.means ?? means(status, via)}${counted}`;
  return (
    <div className={`${s.bar}${className ? ` ${className}` : ""}`}>
      <span className={`${s.status} ${s[status]}`} title={says}>
        <i aria-hidden="true" />
        <span aria-hidden="true">{label}</span>
        {count > 0 && (
          <b className={s.count} aria-hidden="true">
            +{count.toLocaleString("en-US")}
          </b>
        )}
        <span className="sr-only">{says}</span>
      </span>
      <button type="button" className={s.tell} aria-pressed={mounted ? v : false} aria-describedby={id} onClick={() => setOn(!v)}>
        <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
          <path d="M8 1.6a4 4 0 0 0-4 4v2.7L2.7 10.6v1h10.6v-1L12 8.3V5.6a4 4 0 0 0-4-4ZM6.4 12.8a1.6 1.6 0 0 0 3.2 0Z" fill="currentColor" />
        </svg>
        Tell me what arrives
      </button>
      <span id={id} className="sr-only">
        Says each change to this page as it arrives, politely, after whatever your screen reader is saying.
      </span>
      <p className="sr-only" role="status" aria-live="polite" aria-atomic="true">
        {mounted && v && text.text ? `${text.text}${text.n % 2 ? "\u00a0" : ""}` : ""}
      </p>
    </div>
  );
}
