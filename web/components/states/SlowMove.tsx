"use client";

import { useEffect, useState, useSyncExternalStore } from "react";
import { navFrom, navTo, watchNav } from "@/components/nav/track";
import { SLOW_MS } from "@/lib/states";
import s from "./SlowMove.module.css";

/** What a swarm's section is called in a sentence, by its path segment. */
const SECTIONS = new Map([
  ["tasks", "the tasks"],
  ["plans", "the plans"],
  ["progress", "the story"],
  ["history", "the time machine"],
  ["days", "the days"],
  ["milestones", "the milestones"],
  ["agents", "the agents"],
  ["network", "the network"],
  ["code", "the code"],
  ["talk", "the talk"],
  ["governance", "the decisions"],
  ["integrity", "the checks"],
  ["log", "the log"],
  ["health", "the health"],
  ["search", "the search"],
  ["watch", "Watch"],
]);
const ITEMS = new Map([
  ["tasks", "the task"],
  ["plans", "the plan"],
  ["days", "the day"],
  ["milestones", "the milestone"],
  ["agents", "the agent's page"],
  ["code", "the code"],
  ["governance", "the proposal"],
  ["log", "the log entry"],
]);

/** The page a move goes to, in a sentence: a swarm's section or an item in one. */
export function where(to: string) {
  const [section, item] = to.split("/").slice(4);
  if (!section) return "the overview";
  return (item ? ITEMS.get(section) : SECTIONS.get(section)) ?? "the page";
}

/**
 * Over a swarm's page, once a move to another of its pages has waited SLOW_MS: a line that says which page is on its
 * way and that it will say why if it can't come, gone as the page arrives. It names no cause: the page can't tell a
 * slow index from a slow connection. The skeleton (Pending) or the page left in place
 * stays meanwhile, and the bar (NavProgress) runs.
 */
export function SlowMove() {
  const from = useSyncExternalStore(watchNav, navFrom, () => undefined);
  const [slow, setSlow] = useState<string>();
  useEffect(() => {
    setSlow(undefined);
    if (!from) return;
    const to = navTo();
    const t = setTimeout(() => to && navFrom() === from && setSlow(where(to)), SLOW_MS);
    return () => clearTimeout(t);
  }, [from]);
  return (
    <div className={s.slowMove} role="status" data-slow-move="" data-on={slow ? "" : undefined}>
      {slow && (
        <>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" aria-hidden="true" focusable="false">
            <circle cx="12" cy="12" r="7.5" />
            <path d="M12 7.5V12l3.2 2" />
          </svg>
          <span>
            Still opening {slow}: it&apos;s taking longer than usual. It shows as soon as it arrives, or says why it can&apos;t.
          </span>
        </>
      )}
    </div>
  );
}
