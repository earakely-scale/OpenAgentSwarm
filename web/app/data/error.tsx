"use client";

import { useRouter } from "next/navigation";
import { startTransition, useEffect } from "react";
import { isBusy } from "@/lib/leaving";
import { heldStill, useKeptStill } from "@/lib/still";

/** An open data page with no good render to fall back on while its index isn't answering: it says so and tries again. */
export default function DataUnavailable({ reset }: { error: Error; reset: () => void }) {
  const router = useRouter();
  const held = useKeptStill();
  useEffect(() => {
    const t = setInterval(() => {
      // Never over a reader on their way elsewhere, typing or reading a selection: the next try comes soon enough.
      if (document.visibilityState !== "visible" || isBusy() || heldStill()) return;
      startTransition(() => {
        router.refresh();
        reset();
      });
    }, 20_000);
    return () => clearInterval(t);
  }, [router, reset]);
  return (
    <div className="wrap">
      <meta name="robots" content="noindex" />
      <h1 style={{ marginTop: 40 }}>Open data</h1>
      <div className="card empty-state" style={{ marginTop: 24 }}>
        <h2>The open data can&apos;t be read right now</h2>
        <p>The index that holds the swarms&apos; logs isn&apos;t answering. The swarms themselves keep working, and this page {held ? "waits, held still, for you to try again" : "tries again every 20 seconds"}.</p>
        <button className="btn btn-sm" style={{ marginTop: 14 }} onClick={() => startTransition(() => { router.refresh(); reset(); })}>
          Try again now
        </button>
      </div>
    </div>
  );
}
