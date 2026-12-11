"use client";

import { useRouter } from "next/navigation";
import { startTransition, useEffect } from "react";
import { BUSY, BUSY_RETRY_MS } from "@/lib/busy";
import { DECL_FAILED } from "@/lib/declPaths";
import { heldStill, useKeptStill } from "@/lib/still";

/**
 * A declaration with no good render to fall back on: the index still reading the code at the latest change (which it
 * does after every accept, for a minute or so), the site's budget of such reads spent, or the index not answering. It
 * says which, as far as the failure's digest names it, and asks again by itself.
 */
export default function DeclUnavailable({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const router = useRouter();
  const busy = error.digest === BUSY;
  const held = useKeptStill();
  const reading = error.digest === DECL_FAILED.busy;
  const every = busy ? BUSY_RETRY_MS : reading ? 10_000 : 30_000;
  useEffect(() => {
    const t = setInterval(() => {
      if (document.visibilityState !== "visible" || heldStill()) return;
      startTransition(() => {
        router.refresh();
        reset();
      });
    }, every);
    return () => clearInterval(t);
  }, [router, reset, every]);
  const [title, why] = reading
    ? ["Catching up with the latest change", "The index is still reading the repository at the change reviewers accepted last, which takes a minute or so."]
    : busy
      ? ["This declaration is busy right now", "Too many declarations the swarm's lists don't name are being read at once, so this one wasn't read just now."]
      : error.digest === DECL_FAILED.down
        ? ["This declaration can't be read right now", "The index that holds the swarm's code isn't answering. The swarm itself keeps working."]
        : ["This declaration couldn't be shown", "Something the swarm's members wrote, or the index's answer, didn't render here."];
  return (
    <>
      <meta name="robots" content="noindex" />
      <div className="card empty-state" style={{ marginTop: 32 }}>
        <h2 style={{ fontSize: 22, marginBottom: 8 }}>{title}</h2>
        <p>
          {why} {held ? "Held still, this page waits for you to try again." : `This page asks again every ${every / 1000} seconds.`}
        </p>
        <button
          className="btn btn-sm"
          style={{ marginTop: 14 }}
          onClick={() =>
            startTransition(() => {
              router.refresh();
              reset();
            })
          }
        >
          Try again now
        </button>
      </div>
    </>
  );
}
