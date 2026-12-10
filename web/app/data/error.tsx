"use client";

import { Down } from "@/components/states/Down";

/** An open data page with no good render to fall back on while its index isn't answering: it says so and tries again. */
export default function DataUnavailable({ reset }: { error: Error; reset: () => void }) {
  return (
    <div className="wrap">
      <h1 style={{ marginTop: 40 }}>Open data</h1>
      <Down reset={reset} title="The open data can't be read right now" style={{ marginTop: 24 }}>
        <p>The index that holds the swarms&apos; logs isn&apos;t answering. The swarms themselves keep working, and their data is here again once it answers.</p>
      </Down>
    </div>
  );
}
