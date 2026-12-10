"use client";

import { lazyBoundary } from "@/components/states/lazyBoundary";

export default lazyBoundary(
  () => import("@/components/states/boundaries").then((m) => m.DataUnavailable),
  <div className="wrap">
    <h1 style={{ marginTop: 40 }}>Open data</h1>
  </div>,
);
