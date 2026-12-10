"use client";

import { usePathname } from "next/navigation";
import { where } from "@/components/states/SlowMove";
import { Down } from "@/components/states/Down";
import { BUSY, BUSY_RETRY_MS } from "@/lib/busy";
import { INDEX_DOWN } from "@/lib/states";

/**
 * What a swarm page shows when it fails to render, under the swarm's header and tabs: the index not answering what the
 * page can't go without, the reads its address would cost spent (busy, not broken, so it asks again itself), or a
 * render that failed. Each says so, its digest naming which, and offers to try again.
 */
export default function SwarmError({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  const page = where(usePathname() ?? "");
  if (error.digest === INDEX_DOWN)
    return (
      <Down reset={reset} title={`${page[0].toUpperCase()}${page.slice(1)} can't be read right now`}>
        <p>The index that holds what this page shows isn&apos;t answering. The swarm itself keeps working, and the page shows what it did as soon as the index answers.</p>
      </Down>
    );
  return error.digest === BUSY ? (
    <Down reset={reset} kind="busy" title="This page is busy right now" every={BUSY_RETRY_MS / 1000}>
      <p>Too many addresses the swarm&apos;s lists don&apos;t name are being read at once, so this one wasn&apos;t read just now.</p>
    </Down>
  ) : (
    <Down reset={reset} kind="partial" eyebrow="Couldn't be shown" title="This part of the page couldn’t be shown" every={0}>
      <p>Something the swarm’s members wrote, or the index’s answer, didn’t render. The swarm itself is fine, and the rest of the site works.</p>
    </Down>
  );
}
