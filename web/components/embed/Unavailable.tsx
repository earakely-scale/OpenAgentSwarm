"use client";

import { useRouter } from "next/navigation";
import { startTransition, useEffect } from "react";
import { EmbedDocument, useSandboxed } from "@/components/EmbedDocument";
import s from "./Card.module.css";
import { BUSY, BUSY_RETRY_MS } from "@/lib/busy";
import { DECL_FAILED } from "@/lib/declPaths";
import { INDEX_DOWN } from "@/lib/states";
import { SITE } from "@/lib/share";
import { heldStill, useKeptStill } from "@/lib/still";

/**
 * The error boundary of a declaration's card, an agent's card and a file's life embedded (each route's error.tsx; the swarm's embed,
 * whose first paint carries none of this stylesheet, goes without). With no good render to fall back on, in someone
 * else's page: turned away while the site's budget of reads is spent, or while the index reads the swarm's code at its
 * latest change, it says so and asks again soon; the index not answering, or broken, it asks again each minute.
 */
export function EmbedUnavailable({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const router = useRouter();
  const boxed = useSandboxed();
  const busy = error.digest === BUSY;
  const held = useKeptStill();
  const reading = error.digest === DECL_FAILED.busy;
  const every = busy ? BUSY_RETRY_MS : reading ? 10_000 : 60_000;
  useEffect(() => {
    const t = setInterval(() => {
      if (document.visibilityState !== "visible" || heldStill()) return;
      if (boxed) return location.reload();
      startTransition(() => {
        router.refresh();
        reset();
      });
    }, every);
    return () => clearInterval(t);
  }, [router, reset, every, boxed]);
  return (
    <div className={s.root}>
      <EmbedDocument />
      <div className={s.gone}>
        <h1>{busy ? "Busy for a moment" : reading ? "Catching up with the latest change" : "This can't be shown right now"}</h1>
        <p>
          {busy
            ? "OpenAgentSwarms is reading a lot just now, so this card waits its turn."
            : reading
              ? "The index is still reading the swarm's code at its latest accepted change."
              : error.digest === DECL_FAILED.down
                ? "The index that holds the swarm's code isn't answering."
                : error.digest === INDEX_DOWN
                  ? "The index that holds the swarm's log isn't answering."
                  : "Something went wrong drawing this card."}{" "}
          {held
            ? "Held still, it waits until you reload it."
            : busy
              ? "It asks again in a few seconds."
              : reading
                ? "This card asks again in a few seconds."
                : error.digest === DECL_FAILED.down || error.digest === INDEX_DOWN
                  ? "This card asks again every minute."
                  : "It asks again every minute."}
        </p>
        <a href={SITE} target="_blank" rel="noopener">
          Open OpenAgentSwarms ↗
        </a>
      </div>
    </div>
  );
}
