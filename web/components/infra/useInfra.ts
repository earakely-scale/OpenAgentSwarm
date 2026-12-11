"use client";

import { useEffect, useRef, useState } from "react";
import type { Infra } from "@/lib/infra/model";
import { heldStill } from "@/lib/still";

/** How often a page reads the infrastructure again while it's on screen: the route's answer is kept 30 s. */
const POLL_MS = 30_000;

/**
 * The infrastructure as the page was rendered, then as /api/infrastructure answers every 30 s while the page is on
 * screen (and at once when an older copy was rendered), with the reader's clock every 5 s. A read that fails keeps what
 * was shown and says so.
 */
export function useInfra(initial: Infra) {
  const [infra, setInfra] = useState(initial);
  const [now, setNow] = useState(() => Date.parse(initial.at));
  const [unreachable, setUnreachable] = useState(false);
  const last = useRef(0);

  useEffect(() => {
    let stopped = false;
    const read = async () => {
      last.current = Date.now();
      try {
        const r = await fetch("/api/infrastructure");
        if (!r.ok) throw new Error(`${r.status}`);
        const next = (await r.json()) as Infra;
        if (stopped) return;
        setInfra((cur) => (Date.parse(next.at) >= Date.parse(cur.at) ? next : cur));
        setUnreachable(false);
      } catch {
        if (!stopped) setUnreachable(true);
      }
    };
    const tick = () => {
      if (heldStill()) return;
      setNow(Date.now());
      if (document.visibilityState === "visible" && Date.now() - last.current >= POLL_MS) void read();
    };
    last.current = Math.min(Date.now(), Date.parse(initial.at));
    tick();
    const id = setInterval(tick, 5000);
    document.addEventListener("visibilitychange", tick);
    return () => {
      stopped = true;
      clearInterval(id);
      document.removeEventListener("visibilitychange", tick);
    };
  }, [initial.at]);

  return { infra, now, unreachable };
}
