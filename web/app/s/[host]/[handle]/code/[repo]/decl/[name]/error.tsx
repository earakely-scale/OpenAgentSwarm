"use client";

import { Down } from "@/components/states/Down";
import { BUSY, BUSY_RETRY_MS } from "@/lib/busy";
import { DECL_FAILED } from "@/lib/declPaths";

/**
 * A declaration with no good render to fall back on: the index still reading the code at the latest change (which it
 * does after every accept, for a minute or so), the site's budget of such reads spent, or the index not answering. It
 * says which, as far as the failure's digest names it, and asks again by itself.
 */
export default function DeclUnavailable({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const busy = error.digest === BUSY;
  const reading = error.digest === DECL_FAILED.busy;
  const down = error.digest === DECL_FAILED.down;
  const [title, why] = reading
    ? ["Catching up with the latest change", "The index is still reading the repository at the change reviewers accepted last, which takes a minute or so."]
    : busy
      ? ["This declaration is busy right now", "Too many declarations the swarm's lists don't name are being read at once, so this one wasn't read just now."]
      : down
        ? ["This declaration can't be read right now", "The index that holds the swarm's code isn't answering. The swarm itself keeps working."]
        : ["This declaration couldn't be shown", "Something the swarm's members wrote, or the index's answer, didn't render here."];
  return (
    <Down
      reset={reset}
      kind={reading ? "slow" : busy ? "busy" : down ? "down" : "partial"}
      eyebrow={reading ? "Catching up" : !busy && !down ? "Couldn't be shown" : undefined}
      title={title}
      every={busy ? BUSY_RETRY_MS / 1000 : reading ? 10 : 30}
    >
      <p>{why}</p>
    </Down>
  );
}
