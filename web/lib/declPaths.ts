import { swarmPath } from "./format";

type Where = { host: string; handle: string };
const seg = encodeURIComponent;
const at = (w: Where) => `${seg(w.host)}/${seg(w.handle)}`;

/** A declaration's own page, by its full name. */
export const declPath = (w: Where, repo: string, full: string) => `${swarmPath(w)}/code/${seg(repo)}/decl/${seg(full)}`;

/** The scheme an embed is drawn in: its reader's system's, unless the embedder fixes one, which ?theme= says. */
export type Scheme = "reader" | "light" | "dark";
const themed = (path: string, scheme: Scheme = "reader") => (scheme === "reader" ? path : `${path}?theme=${scheme}`);

/** A declaration's card and a file's life, made to be framed by other sites. */
export const declEmbedPath = (w: Where, repo: string, full: string, scheme?: Scheme) => themed(`/embed/${at(w)}/decl/${seg(repo)}/${seg(full)}`, scheme);
export const lifeEmbedPath = (w: Where, repo: string, path: string, scheme?: Scheme) =>
  themed(`/embed/${at(w)}/life/${seg(repo)}/${path.split("/").map(seg).join("/")}`, scheme);

/** The frame each embed is drawn for; the page inside fits whatever size it gets. */
export const DECL_EMBED = { width: 560, height: 300 };
export const LIFE_EMBED = { width: 640, height: 360 };
