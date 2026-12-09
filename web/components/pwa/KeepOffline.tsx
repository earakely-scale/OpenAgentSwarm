"use client";

import { useEffect, useRef } from "react";
import { useLive } from "@/components/live/liveContext";
import { holdRows } from "@/lib/live";
import type { SavedSwarm } from "@/lib/pwa/saved";

/** A page saves its swarm at most this often while events arrive, and once more as the visitor leaves. */
const EVERY_MS = 10_000;
const EVENTS = 30;

export type KeptSwarm = { id: string; host: string; handle: string; name: string; goal: string };

/**
 * Keeps the swarm as this live page holds it in the browser, for the offline page to show when the network is gone:
 * its tasks, its agents and its newest events. Only where a service worker can show that page.
 */
export function KeepOffline({ swarm }: { swarm: KeptSwarm }) {
  const live = useLive()!;
  const latest = useRef({ live, swarm });
  latest.current = { live, swarm };
  const dirty = useRef(true);
  const flush = useRef<() => void>(() => {});

  useEffect(() => {
    if (!("serviceWorker" in navigator) || !("indexedDB" in window)) return;
    // What keeps it loads once the page is up: a save waits on nothing the page shows.
    let kept: typeof import("@/lib/pwa/saved") | undefined;
    let gone = false;
    let saved = 0;
    let timer: number | undefined;
    // Held open so the save as the visitor leaves starts at once; let go as the page is put away, so it can be kept.
    let db: IDBDatabase | undefined;
    let held = true;
    const hold = () => {
      held = true;
      void kept?.connect().then((d) => (held ? (db = d) : d?.close()));
    };
    const release = () => {
      held = false;
      db?.close();
      db = undefined;
    };
    const record = (): SavedSwarm => {
      const { live, swarm } = latest.current;
      const tasks = [...live.world.tasks.values()].map((t) => (t.title || !live.titles.has(t.id) ? t : { ...t, title: live.titles.get(t.id)! }));
      return { v: 1, ...swarm, at: Date.now(), tasks, counts: live.world.counts, holds: holdRows(live.world.holds), members: [...live.world.members.values()], events: live.events.slice(0, EVENTS) };
    };
    const write = (leaving: boolean) => {
      window.clearTimeout(timer);
      timer = undefined;
      if (!dirty.current || !kept) return;
      dirty.current = false;
      saved = Date.now();
      if (leaving && db) kept.saveNow(db, record());
      else void kept.save(record());
    };
    flush.current = () => {
      if (timer === undefined) timer = window.setTimeout(() => write(false), Math.max(1500, EVERY_MS - (Date.now() - saved)));
    };
    const onHidden = () => document.visibilityState === "hidden" && write(true);
    const onPageHide = () => {
      write(true);
      release();
    };
    const onPageShow = (e: PageTransitionEvent) => e.persisted && hold();
    void import("@/lib/pwa/saved").then((m) => {
      if (gone) return;
      kept = m;
      if (held) hold();
      flush.current();
    });
    document.addEventListener("visibilitychange", onHidden);
    window.addEventListener("pagehide", onPageHide);
    window.addEventListener("pageshow", onPageShow);
    return () => {
      gone = true;
      write(true);
      release();
      document.removeEventListener("visibilitychange", onHidden);
      window.removeEventListener("pagehide", onPageHide);
      window.removeEventListener("pageshow", onPageShow);
    };
  }, [swarm.id]);

  useEffect(() => {
    dirty.current = true;
    flush.current();
  }, [live.world, live.events, live.titles]);

  return null;
}
