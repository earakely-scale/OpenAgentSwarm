"use client";

import { useEffect, useState } from "react";
import { ago } from "@/lib/format";
import { heldStill } from "@/lib/still";

/** An agent's and a task's page, as lib/swarm.ts names them on the server. */
export const agentHref = (base: string, id: string) => `${base}/agents/${encodeURIComponent(id)}`;
export const taskHref = (base: string, id: string) => `${base}/tasks/${encodeURIComponent(id)}`;

/** A time as "12s ago" that keeps counting while the page is open, the exact time on hover. */
export function Since({ iso, prefix }: { iso: string; prefix?: string }) {
  const [, tick] = useState(0);
  useEffect(() => {
    const id = setInterval(() => heldStill() || tick((n) => n + 1), 15_000);
    return () => clearInterval(id);
  }, []);
  return (
    <time dateTime={iso} title={new Date(iso).toUTCString()} suppressHydrationWarning>
      {prefix ? `${prefix} ` : ""}
      {ago(iso)}
    </time>
  );
}
