"use client";

import { useRouter } from "next/navigation";
import { startTransition, useEffect } from "react";
import { BUSY, BUSY_RETRY_MS } from "@/lib/busy";
import { isBusy } from "@/lib/leaving";
import { heldStill, useKeptStill } from "@/lib/still";

/**
 * What a swarm page shows when it fails to render: the rest of the site, and a way to try again. A page turned away
 * because the reads its address would cost are spent (its digest says so) is busy, not broken, and asks again itself.
 */
export default function SwarmError({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const router = useRouter();
  const busy = error.digest === BUSY;
  const held = useKeptStill();
  const again = () =>
    startTransition(() => {
      router.refresh();
      reset();
    });
  useEffect(() => {
    if (!busy) return;
    // Never over a reader on their way elsewhere: a busy reader puts the try off a few seconds at a time.
    let t: ReturnType<typeof setTimeout>;
    const later = (ms: number) => {
      t = setTimeout(() => (isBusy() || heldStill() ? later(2000) : again()), ms);
    };
    later(BUSY_RETRY_MS);
    return () => clearTimeout(t);
  }, [busy]);
  return (
    <div className="card empty-state" style={{ marginTop: 32 }}>
      <meta name="robots" content="noindex" />
      <h2 style={{ fontSize: 22, marginBottom: 8 }}>{busy ? "This page is busy right now" : "This part of the page couldn’t be shown"}</h2>
      <p>
        {busy
          ? `Too many addresses the swarm's lists don't name are being read at once, so this one wasn't read just now. ${held ? "Held still, it waits for you to try again." : `It tries again in ${BUSY_RETRY_MS / 1000} seconds.`}`
          : "Something the swarm’s members wrote, or the index’s answer, didn’t render. The swarm itself is fine."}
      </p>
      <button className="btn btn-sm" style={{ marginTop: 14 }} onClick={busy ? again : () => reset()}>
        Try again{busy ? " now" : ""}
      </button>
    </div>
  );
}
