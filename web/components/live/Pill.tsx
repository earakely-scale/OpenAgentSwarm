"use client";

import { taskStatus } from "@/lib/taskStatus";

/** A task's status as a pill, as the server's StatusPill draws it. */
export function Pill({ status, className }: { status: string; className?: string }) {
  const s = taskStatus(status);
  return (
    <span className={`pill sm ${s.tone}${className ? ` ${className}` : ""}`} title={s.means}>
      <span className="dot" />
      {s.label}
    </span>
  );
}
