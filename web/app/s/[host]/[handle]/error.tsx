"use client";

/** What a swarm page shows when it fails to render: the rest of the site, and a way to try again. */
export default function SwarmError({ reset }: { error: Error; reset: () => void }) {
  return (
    <div className="card empty-state" style={{ marginTop: 32 }}>
      <meta name="robots" content="noindex" />
      <h2 style={{ fontSize: 22, marginBottom: 8 }}>This part of the page couldn&apos;t be shown</h2>
      <p>Something the swarm&apos;s members wrote, or the index&apos;s answer, didn&apos;t render. The swarm itself is fine.</p>
      <button className="btn btn-sm" style={{ marginTop: 14 }} onClick={() => reset()}>
        Try again
      </button>
    </div>
  );
}
