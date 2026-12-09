export type Shape = "task" | "agent" | "code";

/**
 * The shape of the page a move within a swarm goes to, for the pages that render the first time anyone reads them and
 * so keep a reader waiting: a task and its thread, an agent, and the pages of code (a file or folder, a commit, a
 * declaration, a task's changes). A tab, which the swarm keeps rendered, has none, nor does another swarm's page.
 */
export function shapeOf(here: string, to: string): Shape | undefined {
  const base = here.split("/").slice(0, 4).join("/");
  if (!base.startsWith("/s/") || !to.startsWith(`${base}/`)) return undefined;
  const [section, item, sub] = to.slice(base.length + 1).split("/");
  if (!item) return undefined;
  if (section === "tasks") return sub === undefined || sub === "thread" ? "task" : sub === "changes" ? "code" : undefined;
  if (section === "agents") return sub === undefined ? "agent" : undefined;
  if (section === "code") return sub === undefined ? undefined : "code";
  return undefined;
}
