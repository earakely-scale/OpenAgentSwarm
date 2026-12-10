"use client";

import { useSyncExternalStore } from "react";
import { ago } from "@/lib/format";
import { heldStill } from "@/lib/still";

/** How often the live step's relative times move on, all together. */
const TICK_MS = 10_000;

let now = 0;
let timer: number | undefined;
const subs = new Set<() => void>();

function subscribe(cb: () => void) {
  subs.add(cb);
  if (timer === undefined) {
    now = Date.now();
    timer = window.setInterval(() => {
      if (heldStill()) return;
      now = Date.now();
      for (const f of subs) f();
    }, TICK_MS);
  }
  return () => {
    subs.delete(cb);
    if (!subs.size) {
      window.clearInterval(timer);
      timer = undefined;
    }
  };
}

const read = () => (now ||= Date.now());

/** One clock for every relative time in the live step, so "3 min ago" on one row never trails another's. 0 on the server. */
export const useClock = () => useSyncExternalStore(subscribe, read, () => 0);

/** A relative time no finer than the clock ticks: "just now" for the last minute, then "3 min ago". */
export const fromNow = (iso: string, at: number) => (at - Date.parse(iso) < 60_000 ? "just now" : ago(iso, at));
