"use client";

import type { ReactNode } from "react";
import { useScrolls } from "@/lib/useScrolls";

/** A box a server component draws that takes focus while its content scrolls (useScrolls). */
export function ScrollRegion({ className, label, children }: { className?: string; label: string; children: ReactNode }) {
  return (
    <div className={className} {...useScrolls<HTMLDivElement>(label)}>
      {children}
    </div>
  );
}
