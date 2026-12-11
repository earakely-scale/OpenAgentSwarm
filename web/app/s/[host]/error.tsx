"use client";

import { lazyBoundary } from "@/components/states/lazyBoundary";

export default lazyBoundary(
  () => import("@/components/states/boundaries").then((m) => m.SwarmUnavailable),
  <div className="wrap">
    <h1 style={{ fontSize: 23, marginTop: 48 }}>This swarm can&apos;t be read right now</h1>
  </div>,
);
