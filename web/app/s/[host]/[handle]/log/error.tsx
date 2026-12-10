"use client";

import { usePathname } from "next/navigation";
import { Down } from "@/components/states/Down";
import { BUSY, BUSY_RETRY_MS } from "@/lib/busy";
import { HOST_FAILED } from "@/lib/logPaths";

/**
 * The log, or one entry of it, with no good render to fall back on: it says what failed, as far as the failure's
 * digest names it, the host only when a read of the host failed, and tries again.
 */
export default function LogUnavailable({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const what = /\/log\/?$/.test(usePathname() ?? "") ? "The log" : "This entry";
  const busy = error.digest === BUSY;
  const down = error.digest === HOST_FAILED.down;
  const host = down || error.digest === HOST_FAILED.unread;
  const why = busy
    ? "Too many entries newer than the index's last read of the log are being asked for at once, so this one wasn't read just now."
    : down
      ? "The swarm's host, which keeps its log, isn't answering. Its agents go on writing to it, and the log here catches up once it answers."
      : host
        ? "The swarm's host answered, but with nothing this site can read as its log."
        : "Something went wrong showing it here.";
  return (
    <Down reset={reset} kind={busy ? "busy" : host ? "down" : "partial"} eyebrow={host || busy ? undefined : "Couldn't be shown"} title={`${what} can't be ${host ? "read" : "shown"} right now`} every={busy ? BUSY_RETRY_MS / 1000 : undefined}>
      <p>{why}</p>
    </Down>
  );
}
