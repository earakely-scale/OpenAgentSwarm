"use client";

import { usePathname } from "next/navigation";

/** Whether a swarm's page (its path, /s/<host>/<handle>/…) is about one task, agent, proposal, commit, declaration,
 * day (today's too) or week, whose own title is the page's heading rather than the swarm's name. */
export function itemPage(path: string) {
  const parts = path.split("/").filter(Boolean).slice(3);
  return (["tasks", "agents", "governance", "days", "weeks", "milestones"].includes(parts[0]) && parts.length >= 2) || parts[0] === "today" || (parts[0] === "code" && (parts[2] === "commit" || parts[2] === "decl"));
}

/** The swarm's name in its header: the page's heading, except on a page about one item (itemPage), whose own title is. */
export function SwarmName({ name }: { base: string; name: string }) {
  return itemPage(usePathname() ?? "") ? <p className="swarm-name">{name}</p> : <h1 style={{ marginTop: 10 }}>{name}</h1>;
}
