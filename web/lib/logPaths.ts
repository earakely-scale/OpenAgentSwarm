import { swarmPath } from "./format";

/** Entries per page of the log: one level-0 tile's worth, so a page and its tile line up and both cache whole. */
export const PAGE = 256;

type At = { host: string; handle: string };

export const logPath = (d: At) => `${swarmPath(d)}/log`;
export const taskHref = (d: At, id: string) => `${swarmPath(d)}/tasks/${encodeURIComponent(id)}`;
export const agentHref = (d: At, id: string) => `${swarmPath(d)}/agents/${encodeURIComponent(id)}`;
export const proposalHref = (d: At, id: string) => `${swarmPath(d)}/governance/${encodeURIComponent(id)}`;
export const entryPath = (d: At, index: number) => `${logPath(d)}/${index}`;

/**
 * The digest a log page's failed read of its host throws with (lib/seo.ts keepLastGood), for its error boundary to say
 * what failed: the host didn't answer, or answered with nothing the site can read as its log.
 */
export const HOST_FAILED = { down: "oas-host-down", unread: "oas-host-unread" } as const;

/** The site's pass-through of the swarm host's public GETs (app/api/host), which the browser reads the log from. */
export const hostApi = (d: At) => `/api/host/${encodeURIComponent(d.host)}/${encodeURIComponent(d.handle)}`;

/** When an entry happened, as the log explorer shows it: a fixed UTC time, the same on the server and in the browser. */
export const utcTime = (iso: string) =>
  new Date(iso).toLocaleString("en-US", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false, timeZone: "UTC" }) + " UTC";

/** drand quicknet: the round a clock tick names, as a time. */
export const roundTime = (round: number) => new Date((1692803367 + (round - 1) * 3) * 1000).toISOString();

const KEY = "oas-verified:";
/** The localStorage key a browser keeps what it verified of a swarm under. */
export const savedKey = (swarm: string) => KEY + swarm;
