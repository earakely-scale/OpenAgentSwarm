"use client";

import { usePathname } from "next/navigation";

/** The swarm's name in its header: the page's heading, except on a page about one task, agent, proposal or commit, whose own title is. */
export function SwarmName({ base, name }: { base: string; name: string }) {
  const parts = decodeURIComponent(usePathname() ?? "")
    .slice(decodeURIComponent(base).length)
    .split("/")
    .filter(Boolean);
  const detail = (["tasks", "agents", "governance"].includes(parts[0]) && parts.length >= 2) || (parts[0] === "code" && parts.includes("commit"));
  return detail ? <p className="swarm-name">{name}</p> : <h1 style={{ marginTop: 10 }}>{name}</h1>;
}
