"use client";

import { Down } from "@/components/states/Down";

/** A bench page with no good count to fall back on while its index isn't answering: it says so and tries again. */
export default function BenchUnavailable({ reset }: { error: Error; reset: () => void }) {
  return (
    <div className="wrap">
      <h1 style={{ marginTop: 40 }}>Swarm Bench</h1>
      <Down reset={reset} title="The bench can't be counted right now" style={{ marginTop: 24 }}>
        <p>The index that holds the swarms&apos; logs isn&apos;t answering. The swarms themselves keep working, and the bench counts them again once it answers.</p>
      </Down>
    </div>
  );
}
