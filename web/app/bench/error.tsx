"use client";

import { lazyBoundary } from "@/components/states/lazyBoundary";

export default lazyBoundary(
  () => import("@/components/states/boundaries").then((m) => m.BenchUnavailable),
  <div className="wrap">
    <h1 style={{ marginTop: 40 }}>Swarm Bench</h1>
  </div>,
);
