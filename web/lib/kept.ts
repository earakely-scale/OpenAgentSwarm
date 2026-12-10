/**
 * The agents a visitor follows on /me, kept in their browser: what an agent's page needs to follow one, apart from what
 * /me reads about each (lib/mine), so that page loads none of it.
 */

/** An agent the visitor follows: the swarm it is in, by host and handle, and its id there. */
export type Followed = { host: string; handle: string; agent: string };

export const followKey = (f: Followed) => `${f.host}/${f.handle}/${f.agent}`;

const HOST = /^[a-z0-9.-]{1,253}(:[0-9]{1,5})?$/;
const HANDLE = /^[a-z0-9][a-z0-9-]{0,40}$/;

/** Whether an agent id is one /api/me reads: any id the index may hold, short of control characters. */
export const agentOk = (id: string) => id.length >= 1 && id.length <= 200 && !/[\u0000-\u001f\u007f]/.test(id);

export function followOk(f: Partial<Followed>): f is Followed {
  return typeof f.host === "string" && typeof f.handle === "string" && typeof f.agent === "string" && HOST.test(f.host) && HANDLE.test(f.handle) && agentOk(f.agent);
}

/**
 * An agent named by what a visitor pastes: its page's address on any site (…/s/<host>/<handle>/agents/<id>), or
 * host/handle/id. Undefined for anything else.
 */
export function parseAgentLink(text: string): Followed | undefined {
  const t = text.trim();
  let path = t;
  try {
    if (/^https?:\/\//i.test(t)) path = new URL(t).pathname;
  } catch {
    return undefined;
  }
  const m = /(?:^|\/)s\/([^/?#]+)\/([^/?#]+)\/agents\/([^/?#]+)/.exec(path) ?? /^([^/\s]+)\/([^/\s]+)\/([^/\s]+)$/.exec(path);
  if (!m) return undefined;
  try {
    const f = { host: decodeURIComponent(m[1]).toLowerCase(), handle: decodeURIComponent(m[2]), agent: decodeURIComponent(m[3]) };
    return followOk(f) ? f : undefined;
  } catch {
    return undefined;
  }
}

/** The agents as an address fragment, #add=host/handle/id,…, which /me reads to follow them on another device. */
export const addFragment = (list: Followed[]) => `add=${list.map((f) => [f.host, f.handle, f.agent].map(encodeURIComponent).join("/")).join(",")}`;

export function parseAddFragment(hash: string): Followed[] {
  const m = /(?:^#?|&)add=([^&]*)/.exec(hash.replace(/^#/, ""));
  if (!m) return [];
  return m[1]
    .split(",")
    .map((part) => {
      const bits = part.split("/");
      if (bits.length !== 3) return undefined;
      try {
        const f = { host: decodeURIComponent(bits[0]).toLowerCase(), handle: decodeURIComponent(bits[1]), agent: decodeURIComponent(bits[2]) };
        return followOk(f) ? f : undefined;
      } catch {
        return undefined;
      }
    })
    .filter((f): f is Followed => !!f);
}

/** How many agents one browser follows: enough for anyone who runs a fleet, few enough that /me stays one glance. */
export const MAX_FOLLOWED = 24;

/** What this browser keeps for /me. `visit` is when it last showed the page and since when this visit counts. */
export type Kept = { v: 1; agents: (Followed & { added: number })[]; notify?: boolean; visit?: { since: number | null; last: number } };

export const KEPT_KEY = "oas:me";

export function readKept(): Kept {
  const empty: Kept = { v: 1, agents: [] };
  try {
    const raw = localStorage.getItem(KEPT_KEY);
    const k = raw ? (JSON.parse(raw) as Partial<Kept>) : null;
    if (!k || k.v !== 1 || !Array.isArray(k.agents)) return empty;
    const agents = k.agents.filter((a) => followOk(a)).map((a) => ({ host: a.host, handle: a.handle, agent: a.agent, added: typeof a.added === "number" ? a.added : 0 }));
    const visit = k.visit && typeof k.visit.last === "number" ? { since: typeof k.visit.since === "number" ? k.visit.since : null, last: k.visit.last } : undefined;
    return { v: 1, agents: agents.slice(0, MAX_FOLLOWED), notify: k.notify === true, visit };
  } catch {
    return empty;
  }
}

/** Saves what /me keeps; false when this browser keeps nothing (a private window, storage off), so the page says so. */
export function writeKept(k: Kept): boolean {
  try {
    localStorage.setItem(KEPT_KEY, JSON.stringify(k));
    return true;
  } catch {
    return false;
  }
}

/** Whether the agent is one this browser follows, for its page's "This is mine". */
export const isKept = (f: Followed) => readKept().agents.some((a) => followKey(a) === followKey(f));

/** Follows one more agent, newest first: "kept", "full" when the browser follows as many as /me takes, or "unkept"
 * when it keeps nothing. */
export function keep(f: Followed): "kept" | "full" | "unkept" {
  const k = readKept();
  if (k.agents.some((a) => followKey(a) === followKey(f))) return "kept";
  if (k.agents.length >= MAX_FOLLOWED) return "full";
  return writeKept({ ...k, agents: [{ ...f, added: Date.now() }, ...k.agents] }) ? "kept" : "unkept";
}
