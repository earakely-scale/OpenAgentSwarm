"use client";

import { Down } from "@/components/states/Down";

/** A swarm page with no good render to fall back on while its index isn't answering: it says so and tries again. */
export default function SwarmUnavailable({ reset }: { error: Error; reset: () => void }) {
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
