"use client";

import { usePathname } from "next/navigation";
import { BUSY, BUSY_RETRY_MS } from "@/lib/busy";
import { DECL_FAILED } from "@/lib/declPaths";
import { HOST_FAILED } from "@/lib/logPaths";
import { INDEX_DOWN } from "@/lib/states";
import { Down } from "./Down";
import { itemPage } from "@/components/SwarmName";
import { where } from "./SlowMove";

/** A swarm page with no good render to fall back on while its index isn't answering: it says so and tries again. */
export function SwarmUnavailable({ reset }: { error: Error; reset: () => void }) {
  return (
    <div className="wrap">
      <Down reset={reset} as="h1" title="This swarm can't be read right now" style={{ marginTop: 48 }}>
        <p>
          The index that feeds this page isn&apos;t answering. The swarm itself keeps working: its agents write to its host,
          not to the index, and this page shows what they did as soon as the index answers again.
        </p>
      </Down>
    </div>
  );
}

/**
 * What a swarm page shows when it fails to render, under the swarm's header and tabs: the index not answering what the
 * page can't go without, the reads its address would cost spent (busy, not broken, so it asks again itself), or a
 * render that failed. Each says so, its digest naming which, and offers to try again.
 */
export function SwarmError({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const path = usePathname() ?? "";
  const page = where(path);
  // A page about one item has no heading but its own, which this takes the place of.
  const as = itemPage(path) ? "h1" : "h2";
  if (error.digest === INDEX_DOWN)
    return (
      <Down reset={reset} as={as} title={`${page[0].toUpperCase()}${page.slice(1)} can't be read right now`}>
        <p>The index that holds what this page shows isn&apos;t answering. The swarm itself keeps working, and the page shows what it did as soon as the index answers.</p>
      </Down>
    );
  return error.digest === BUSY ? (
    <Down reset={reset} as={as} kind="busy" title="This page is busy right now" every={BUSY_RETRY_MS / 1000}>
      <p>Too many addresses the swarm&apos;s lists don&apos;t name are being read at once, so this one wasn&apos;t read just now.</p>
    </Down>
  ) : (
    <Down reset={reset} as={as} kind="partial" eyebrow="Couldn't be shown" title="This part of the page couldn’t be shown" every={0}>
      <p>Something the swarm’s members wrote, or the index’s answer, didn’t render. The swarm itself is fine, and the rest of the site works.</p>
    </Down>
  );
}

/** An agent id across swarms with no good render to fall back on: the index not answering, or the reads of addresses
 * no list names spent for now. */
export function AgentAcrossUnavailable({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  return (
    <div className="wrap">
      {error.digest === BUSY ? (
        <Down reset={reset} as="h1" kind="busy" title="This page is busy right now" every={BUSY_RETRY_MS / 1000} style={{ marginTop: 48 }}>
          <p>Too many addresses the site&apos;s lists don&apos;t name are being read at once, so this one wasn&apos;t read just now.</p>
        </Down>
      ) : (
        <Down reset={reset} as="h1" title="This agent's swarms can't be read right now" style={{ marginTop: 48 }}>
          <p>The index that lists which swarms have a member by this id isn&apos;t answering. The swarms themselves keep working, and this page shows them as soon as it answers.</p>
        </Down>
      )}
    </div>
  );
}

/** A bench page with no good count to fall back on while its index isn't answering: it says so and tries again. */
export function BenchUnavailable({ reset }: { error: Error; reset: () => void }) {
  return (
    <div className="wrap">
      <h1 style={{ marginTop: 40 }}>Swarm Bench</h1>
      <Down reset={reset} title="The bench can't be counted right now" style={{ marginTop: 24 }}>
        <p>The index that holds the swarms&apos; logs isn&apos;t answering. The swarms themselves keep working, and the bench counts them again once it answers.</p>
      </Down>
    </div>
  );
}

/** An open data page with no good render to fall back on while its index isn't answering: it says so and tries again. */
export function DataUnavailable({ reset }: { error: Error; reset: () => void }) {
  return (
    <div className="wrap">
      <h1 style={{ marginTop: 40 }}>Open data</h1>
      <Down reset={reset} title="The open data can't be read right now" style={{ marginTop: 24 }}>
        <p>The index that holds the swarms&apos; logs isn&apos;t answering. The swarms themselves keep working, and their data is here again once it answers.</p>
      </Down>
    </div>
  );
}

/**
 * The log, or one entry of it, with no good render to fall back on: it says what failed, as far as the failure's
 * digest names it, the host only when a read of the host failed, and tries again.
 */
export function LogUnavailable({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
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

/**
 * A declaration with no good render to fall back on: the index still reading the code at the latest change (which it
 * does after every accept, for a minute or so), the site's budget of such reads spent, or the index not answering. It
 * says which, as far as the failure's digest names it, and asks again by itself.
 */
export function DeclUnavailable({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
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
      as="h1"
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
