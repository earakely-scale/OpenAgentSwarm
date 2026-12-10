"use client";

import { useEffect, useState } from "react";
import type { Watched } from "@/lib/start";
import { heldStill } from "@/lib/still";

/**
 * What the directory says of a swarm, asked every `every` ms while the page is visible and at once when it comes back
 * into view: nothing is asked without a host and a name, and nothing more once the directory lists it.
 */
export function useWatch(host: string | undefined, handle: string | undefined, every: number) {
  const [got, setGot] = useState<{ key: string; w: Watched; at: number }>();
  const key = host && handle ? `${host}/${handle}` : "";
  const listed = got?.key === key && got.w.state === "listed";
  useEffect(() => {
    if (!host || !handle || listed) return;
    let stop = false;
    let timer: number | undefined;
    let busy: AbortController | undefined;
    let asked = false;
    const run = async () => {
      window.clearTimeout(timer);
      // Held still, the page asks once, for what the visitor typed, and not again on its own.
      if (document.visibilityState === "visible" && !(asked && heldStill())) {
        asked = true;
        busy?.abort();
        busy = new AbortController();
        try {
          const res = await fetch(`/api/start/watch?${new URLSearchParams({ host, handle })}`, { cache: "no-store", signal: busy.signal });
          const w = (await res.json()) as Watched;
          if (!stop) setGot({ key: `${host}/${handle}`, w, at: Date.now() });
        } catch {
          if (!stop && !busy.signal.aborted) setGot({ key: `${host}/${handle}`, w: { state: "down" }, at: Date.now() });
        }
      }
      if (!stop) timer = window.setTimeout(run, every);
    };
    timer = window.setTimeout(run, 400);
    const onVisible = () => {
      if (document.visibilityState === "visible") {
        window.clearTimeout(timer);
        timer = window.setTimeout(run, 300);
      }
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      stop = true;
      window.clearTimeout(timer);
      busy?.abort();
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [host, handle, every, listed]);
  return got?.key === key ? got : undefined;
}
