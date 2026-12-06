"use client";

import { useRouter } from "next/navigation";
import { startTransition, useEffect } from "react";
import { isBusy } from "@/lib/leaving";

/** A swarm page with no good render to fall back on while its index isn't answering: it says so and tries again. */
export default function SwarmUnavailable({ reset }: { error: Error; reset: () => void }) {
  const router = useRouter();
  useEffect(() => {
    const t = setInterval(() => {
      // Never over a reader on their way elsewhere, typing or reading a selection: the next try comes soon enough.
      if (document.visibilityState !== "visible" || isBusy()) return;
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
      <div className="card empty-state" style={{ marginTop: 48 }}>
        <h1 style={{ fontSize: 22, marginBottom: 8 }}>This swarm can&apos;t be read right now</h1>
        <p>The index that feeds this page isn&apos;t answering. The swarm itself keeps working, and this page tries again every 20 seconds.</p>
        <button className="btn btn-sm" style={{ marginTop: 14 }} onClick={() => startTransition(() => { router.refresh(); reset(); })}>
          Try again now
        </button>
      </div>
    </div>
  );
}
