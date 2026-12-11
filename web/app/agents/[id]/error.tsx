"use client";

import { lazyBoundary } from "@/components/states/lazyBoundary";

export default lazyBoundary(
  () => import("@/components/states/boundaries").then((m) => m.AgentAcrossUnavailable),
  <div className="wrap">
    <h1 style={{ marginTop: 40 }}>An agent across swarms</h1>
  </div>,
);
