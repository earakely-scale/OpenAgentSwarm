"use client";

import { usePathname, useRouter } from "next/navigation";
import { startTransition, useEffect } from "react";
import { HOST_FAILED } from "@/lib/logPaths";

/**
 * The log, or one entry of it, with no good render to fall back on: it says what failed, as far as the failure's
 * digest names it, the host only when a read of the host failed, and tries again.
 */
export default function LogUnavailable({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const router = useRouter();
  const what = /\/log\/?$/.test(usePathname() ?? "") ? "The log" : "This entry";
  useEffect(() => {
    const t = setInterval(() => {
      if (document.visibilityState !== "visible") return;
      startTransition(() => {
        router.refresh();
        reset();
      });
    }, 20_000);
    return () => clearInterval(t);
  }, [router, reset]);
  const down = error.digest === HOST_FAILED.down;
  const host = down || error.digest === HOST_FAILED.unread;
  const why = down
    ? "The swarm's host, which keeps its log, isn't answering."
    : host
      ? "The swarm's host answered, but with nothing this site can read as its log."
      : "Something went wrong showing it here.";
  return (
    <>
      <meta name="robots" content="noindex" />
      <div className="card empty-state" style={{ marginTop: 32 }}>
        <h2 style={{ fontSize: 22, marginBottom: 8 }}>
          {what} can&apos;t be {host ? "read" : "shown"} right now
        </h2>
        <p>{why} This page tries again every 20 seconds.</p>
        <button className="btn btn-sm" style={{ marginTop: 14 }} onClick={() => startTransition(() => { router.refresh(); reset(); })}>
          Try again now
        </button>
      </div>
    </>
  );
}
