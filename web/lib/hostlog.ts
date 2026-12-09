import "server-only";
import { describeEntries } from "./logEntry";
import type { EntryView } from "./logView";
import { PAGE } from "./logPaths";
import { parseEntries, readInParts, TooLarge, type RawEntry } from "./verify/page";

/**
 * Where a host is read from instead of its own address, for a test or a local copy: OAS_HOST_URLS lists
 * <host>=<base URL> pairs, comma-separated (the e2e suite points the fake index's host at its fake host).
 */
const OVERRIDES = new Map(
  (process.env.OAS_HOST_URLS ?? "")
    .split(",")
    .map((p) => p.trim().split("="))
    .filter((p) => p.length === 2 && p[0] && p[1])
    .map(([h, u]) => [h.toLowerCase(), u.replace(/\/$/, "")]),
);

/** Where OAS_HOST_URLS points a host, if it does. */
export const hostOverride = (host: string) => OVERRIDES.get(host.toLowerCase());

/**
 * A followed swarm's log on its host: https://<host>/s/<handle>, as the index found it in that host's catalog, or
 * where OAS_HOST_URLS points its host. Nothing else is ever fetched, so the swarm's own data can't aim a read elsewhere.
 */
export function hostBase(d: { host: string; handle: string; url: string; followed: boolean }): string | undefined {
  if (!d.followed) return undefined;
  const o = OVERRIDES.get(d.host.toLowerCase());
  if (o) return `${o}/s/${encodeURIComponent(d.handle)}`;
  let u: URL;
  try {
    u = new URL(d.url);
  } catch {
    return undefined;
  }
  if (u.protocol !== "https:" || u.host.toLowerCase() !== d.host.toLowerCase() || u.pathname !== `/s/${d.handle}` || u.username || u.search) return undefined;
  return `https://${u.host}/s/${encodeURIComponent(d.handle)}`;
}

/**
 * The most a read of the host may answer, by what it reads: entries fit a serverless response, and the site's own pages
 * read a page of them in parts Next's data cache keeps (a fetch under 2 MB, its body in base64), a lone entry up to the
 * pass-through's cap. An entry bundle holds each leaf with its 2-byte length.
 */
export const LIMITS = { checkpoint: 64 << 10, entries: 4 << 20, cached: 1 << 20, tile: 8 << 10, bundle: 256 * 34, proof: 8 << 10 };
const TIMEOUT_MS = 8000;

/** A read that failed: `down` when the host didn't answer, or answered with an error of its own. */
export type HostFailure = { ok: false; status: number; error: string; down?: boolean };
export type HostRead = { ok: true; body: Uint8Array } | HostFailure;

/**
 * One GET of the host, refused past `max` bytes (413, for a reader to ask for less) and when the host redirects: a
 * host's public reads are never elsewhere, and following one would aim the site's server wherever a host says. Server
 * pages pass `revalidate` to keep it in Next's data cache.
 */
export async function hostGet(url: string, max: number, revalidate?: number): Promise<HostRead> {
  try {
    const res = await fetch(url, {
      ...(revalidate === undefined ? { cache: "no-store" as const } : { next: { revalidate } }),
      redirect: "manual",
      signal: AbortSignal.timeout(TIMEOUT_MS),
      headers: { "User-Agent": "openagentswarms-site" },
    });
    if (res.status >= 300 && res.status < 400) return { ok: false, status: 502, error: "the host redirected" };
    if (!res.ok)
      return { ok: false, status: res.status === 404 || res.status === 400 ? res.status : 502, error: `the host answered ${res.status}`, down: res.status >= 500 };
    const tooLarge = { ok: false, status: 413, error: "the host's answer is too large" } as const;
    if (Number(res.headers.get("content-length") ?? 0) > max) return tooLarge;
    const reader = res.body?.getReader();
    const parts: Uint8Array[] = [];
    let n = 0;
    while (reader) {
      const { done, value } = await reader.read();
      if (done) break;
      n += value.length;
      if (n > max) {
        await reader.cancel();
        return tooLarge;
      }
      parts.push(value);
    }
    const body = new Uint8Array(n);
    let at = 0;
    for (const p of parts) {
      body.set(p, at);
      at += p.length;
    }
    return { ok: true, body };
  } catch {
    return { ok: false, status: 504, error: "the host isn't answering", down: true };
  }
}

/** A read of the log that failed, as a page tells it. */
export type LogFailure = { ok: false; error: string; down?: boolean };

export type LogPage = { ok: true; page: number; entries: EntryView[] } | LogFailure;

type Swarm = { host: string; handle: string; url: string; followed: boolean; entries: number };

/**
 * The size of the log the host's latest checkpoint signs, 0 if it can't be read. The host logs an entry before it
 * signs a checkpoint over it, so a range within it is one the host serves whole, and that never changes.
 */
async function signedSize(base: string): Promise<number> {
  const r = await hostGet(`${base}/checkpoint`, LIMITS.checkpoint, 15);
  const line = r.ok ? new TextDecoder().decode(r.body).split("\n")[1] : undefined;
  return line && /^\d{1,15}$/.test(line) ? Number(line) : 0;
}

class Unread extends Error {
  constructor(readonly failure: HostFailure) {
    super(failure.error);
  }
}

/** Entries of the log as the host served them, each message in its exact bytes, read in parts where it takes. */
async function rawEntries(d: Swarm, from: number, limit: number): Promise<{ ok: true; list: RawEntry[] } | LogFailure> {
  const base = hostBase(d);
  if (!base) return { ok: false, error: "the log isn't public" };
  const kept = from + limit <= (await signedSize(base)) ? 86_400 : 15;
  const read = async (f: number, l: number) => {
    const r = await hostGet(`${base}/entries?from=${f}&limit=${l}`, l === 1 ? LIMITS.entries : LIMITS.cached, kept);
    if (r.ok) return r.body;
    throw r.status === 413 ? new TooLarge(r.error) : new Unread(r);
  };
  let page: Uint8Array;
  try {
    page = await readInParts(read, from, limit);
  } catch (e) {
    if (e instanceof Unread) return { ok: false, error: e.message, down: e.failure.down };
    if (e instanceof TooLarge) return { ok: false, error: e.message };
    throw e;
  }
  const list = parseEntries(page);
  return typeof list === "string" ? { ok: false, error: "the host's entries don't parse" } : { ok: true, list };
}

const rawPage = (d: Swarm, page: number) => rawEntries(d, page * PAGE, PAGE);

/**
 * One page of the swarm's log, PAGE entries from page * PAGE, described for display. A page the host's checkpoint
 * covers never changes and stays cached a day; the newest one, a moment.
 */
export async function getLogPage(d: Swarm, page: number): Promise<LogPage> {
  const r = await rawPage(d, page);
  return r.ok ? { ok: true, page, entries: describeEntries(r.list) } : r;
}

export type LogEntry = { ok: true; entry: EntryView; raw: string; genesis: string; next: boolean } | (LogFailure & { missing?: boolean });

/**
 * One entry with its exact bytes, timed by the tick after it (from the next page when its own has none after it),
 * and the swarm's genesis, whose hash is the swarm's id and which names the host's key.
 */
export async function getLogEntry(d: Swarm, index: number): Promise<LogEntry> {
  const page = Math.floor(index / PAGE);
  const [r, g] = await Promise.all([rawPage(d, page), page === 0 ? undefined : rawEntries(d, 0, 1)]);
  if (!r.ok) return r;
  const raw = r.list.find((e) => e.index === index);
  if (!raw) return { ok: false, error: "no such entry", missing: true };
  const first = g ?? r;
  if (!first.ok) return first;
  if (!first.list.length) return { ok: false, error: "the log has no genesis" };
  let views = describeEntries(r.list);
  if (!views.find((e) => e.index === index)?.time && r.list.length === PAGE) {
    const after = await rawPage(d, page + 1);
    if (after.ok) views = describeEntries([...r.list, ...after.list]);
  }
  const dec = new TextDecoder();
  return {
    ok: true,
    entry: views.find((e) => e.index === index)!,
    raw: dec.decode(raw.message),
    genesis: dec.decode(first.list[0].message),
    next: r.list.some((e) => e.index === index + 1) || index + 1 < d.entries,
  };
}
