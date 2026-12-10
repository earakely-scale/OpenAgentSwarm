"use client";

import { lazyBoundary } from "@/components/states/lazyBoundary";

export default lazyBoundary(() => import("@/components/states/boundaries").then((m) => m.SwarmUnavailable));
