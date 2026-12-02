import { swarmPath } from "./format";
import type { SearchHit, SearchKind, SearchedRepo } from "./findTypes";

type Where = { host: string; handle: string };
const seg = encodeURIComponent;

/** A file of a swarm's repository, at its head or at the commit the search read, at a line. */
export const fileHref = (w: Where, repo: string, path: string, line?: number, ref = "head") =>
  `${swarmPath(w)}/code/${seg(repo)}/${seg(ref)}/${path.split("/").map(seg).join("/")}${line ? `#L${line}` : ""}`;

/** The commit a repository's hits are line-numbered at: the one the search read while it reads a newer head, else head. */
export function refFor(repos: SearchedRepo[], name: string) {
  const r = repos.find((x) => x.name === name);
  return r?.ref && r.head && r.ref !== r.head ? r.ref : "head";
}

export const taskHref = (w: Where, id: string, post?: number) => `${swarmPath(w)}/tasks/${seg(id)}${post ? `#post-${post}` : ""}`;

/** Where a post is shown: in its task's thread, its proposal's, or the swarm's talk. */
export const postHref = (w: Where, h: SearchHit) =>
  h.task ? taskHref(w, h.task, h.post) : h.proposal ? `${swarmPath(w)}/governance/${seg(h.proposal)}#post-${h.post}` : `${swarmPath(w)}/talk#post-${h.post}`;

/** A search page: one swarm's, or every followed swarm's. */
export function searchHref(w: Where | undefined, q: string, kind: SearchKind = "code") {
  const p = new URLSearchParams({ q });
  if (kind !== "code") p.set("kind", kind);
  return `${w ? swarmPath(w) : ""}/search?${p}`;
}
