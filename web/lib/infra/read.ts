import "server-only";
import { cache } from "react";
import { get } from "../api";
import { coalesce } from "../coalesce";
import { clip, swarmPath } from "../format";
import { hostGet, hostOverride } from "../hostlog";
import { lastHistory, readHistory } from "../status/history";
import type { MonitorHistory } from "../status/historyModel";
import { freshStatus, pageStatus } from "../status/live";
import type { Snapshot } from "../status/model";
import type { Read, Summary } from "../types";
import type { HostAbout, HostIncident, HostLimit, HostOperator, HostStatus, Infra, InfraHost, InfraSwarm, MonitorView } from "./model";

/** Hosts whose descriptions one read asks for; past them a host shows what the index says of it alone. */
const MAX_ABOUT = 24;
/** A host's description changes when its operator redeploys it: read again every five minutes. */
const ABOUT_S = 300;
/** How long a fresh read waits on GitHub for the monitor's record before it takes the one this process last read. */
const HISTORY_WAIT_MS = 2000;

const isObj = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
const str = (v: unknown, n: number) => (typeof v === "string" && v.trim() ? clip(v, n) : undefined);
const iso = (v: unknown) => (typeof v === "string" && Number.isFinite(Date.parse(v)) ? new Date(Date.parse(v)).toISOString() : undefined);

/** Where a host's own description is read: where OAS_HOST_URLS points it, or the https address the index reads it at.
 * A host the index gives no such address for isn't asked. */
function aboutURL(host: string, url?: string): string | undefined {
  const o = hostOverride(host);
  if (o) return `${o}/.well-known/oas-host.json`;
  if (!url) return undefined;
  try {
    const u = new URL(url);
    return u.protocol === "https:" && u.host.toLowerCase() === host && (u.pathname === "/" || u.pathname === "") && !u.search && !u.username
      ? `https://${u.host}/.well-known/oas-host.json`
      : undefined;
  } catch {
    return undefined;
  }
}

/** The address a host gives its witness, when it's one a page may link: https, and nothing but a place. */
function httpsURL(v: unknown): string | undefined {
  if (typeof v !== "string" || v.length > 300) return undefined;
  try {
    const u = new URL(v);
    return u.protocol === "https:" && !u.username && !u.password ? u.href : undefined;
  } catch {
    return undefined;
  }
}

/** The limits a page words, in the order it lists them: the names a host's refusals give them. */
const LIMITS = ["key_messages", "address_messages", "address_joins", "swarm_joins"];

const count = (v: unknown) => (typeof v === "number" && Number.isSafeInteger(v) && v > 0 ? v : undefined);

/** Who the host says runs it: undefined when it names no one, or nothing this page shows. */
function operatorOf(v: unknown): HostOperator | undefined {
  if (!isObj(v)) return undefined;
  const o: HostOperator = { name: str(v.name, 80), contact: str(v.contact, 160), policy: httpsURL(v.policy) };
  return o.name || o.contact || o.policy ? o : undefined;
}

/** The limits the host says are in force, each a page can word; none when it lists none, as with every limit off. */
function limitsOf(v: unknown): HostLimit[] | undefined {
  if (!isObj(v)) return undefined;
  return LIMITS.flatMap((name) => {
    const b = v[name];
    const max = isObj(b) ? count(b.max) : undefined;
    const perS = isObj(b) ? count(b.per_s) : undefined;
    return max && perS ? [{ name, max, perS, ...(isObj(b) && count(b.burst) ? { burst: count(b.burst) } : {}) }] : [];
  });
}

/** What a host says of itself: its name, key, protocol, whether it takes new swarms, its own witness, who runs it,
 * whether its joins are paused, its limits and the largest upload it takes. */
async function readAbout(where: string): Promise<HostAbout> {
  const at = new Date().toISOString();
  const r = await hostGet(where, 16 << 10, ABOUT_S);
  if (!r.ok) return { ok: false, at, error: r.status === 404 ? "the host serves no description" : r.error };
  let v: unknown;
  try {
    v = JSON.parse(new TextDecoder().decode(r.body));
  } catch {
    return { ok: false, at, error: "the host's description isn't JSON" };
  }
  if (!isObj(v)) return { ok: false, at, error: "the host's description isn't an object" };
  const w = typeof v.witness_vkey === "string" ? /^(([^+\s]{1,80})\+[0-9a-f]{8})\+/.exec(v.witness_vkey) : undefined;
  return {
    ok: true,
    at,
    name: str(v.name, 80),
    key: typeof v.key === "string" && /^did:key:z[1-9A-HJ-NP-Za-km-z]{20,120}$/.test(v.key) ? v.key : undefined,
    protocol: typeof v.protocol === "string" && /^[a-z]{1,10}\/[0-9.]{1,10}$/.test(v.protocol) ? v.protocol : undefined,
    allowCreate: typeof v.allow_create === "boolean" ? v.allow_create : undefined,
    witness: w ? { name: w[2], id: w[1], url: httpsURL(v.witness_url) } : undefined,
    operator: operatorOf(v.operator),
    joinsPaused: typeof v.joins_paused === "boolean" ? v.joins_paused : undefined,
    limits: limitsOf(v.limits),
    maxFile: count(v.max_file),
  };
}

/** The incidents of the monitor's record in which a page under this host's swarms failed. */
function incidentsOf(host: string, h: MonitorHistory | undefined): HostIncident[] {
  if (!h?.ok) return [];
  const prefix = `/s/${host}/`;
  return h.incidents
    .map((i) => ({ number: i.number, url: i.url, opened: i.opened, closed: i.closed, minutes: i.minutes, pages: i.failed.map((f) => f.what).filter((w) => w.toLowerCase().startsWith(prefix)) }))
    .filter((i) => i.pages.length > 0);
}

/** The monitor's record: a page waits for it, as /status does; a fresh read waits 2 s at most, then takes the last. */
async function history(fresh: boolean): Promise<MonitorHistory | undefined> {
  if (!fresh) return readHistory();
  const late = new Promise<undefined>((r) => setTimeout(() => r(undefined), HISTORY_WAIT_MS));
  return (await Promise.race([readHistory(), late])) ?? lastHistory();
}

/** What the monitor's record says of the swarms' pages: the swarm whose pages it opens, the first the sitemap lists (the
 * site's own pages, then every swarm the index lists, in its order: lib/sitemaps.ts), and an open incident whose report
 * says the sitemap listed none, so it opened no swarm's pages. */
function monitorView(snap: Snapshot, listed: Read<Summary[]>, h: MonitorHistory | undefined): MonitorView {
  const first = listed.ok ? listed.data[0] : undefined;
  const blind = h?.ok ? h.incidents.find((i) => !i.closed && i.note) : undefined;
  return {
    latest: snap.monitor,
    since: h?.ok ? h.since : undefined,
    first: h?.ok ? recordStart(h) : undefined,
    error: h && !h.ok ? h.error : h?.ok ? h.stale : undefined,
    watched: first && { host: first.host.toLowerCase(), name: clip(first.name || first.handle, 60), path: swarmPath(first) },
    blind: blind && { number: blind.number, url: blind.url },
  };
}

/**
 * Where the monitor's record starts: its first run in the window, as /status says, or (when the window holds more runs
 * than one read gives, so that run isn't known) the first day any ran. Unknown while a day before that is still to be
 * counted: the record may reach back further.
 */
function recordStart(h: Extract<MonitorHistory, { ok: true }>): string | undefined {
  if (h.first) return h.first;
  for (const d of h.days) {
    if (d.runs === undefined) return undefined;
    if (d.runs > 0) return d.day;
  }
  return undefined;
}

/** A failed read of /v1/hosts that isn't an older index's 404: the index serves the list, but not just now. */
const hostsDown = <T>(r: Read<T>): r is Extract<Read<T>, { ok: false }> => !r.ok && r.error !== "not found";

const order = (a: Summary, b: Summary) =>
  Number(b.followed) - Number(a.followed) || (b.last_active ?? "").localeCompare(a.last_active ?? "") || b.entries - a.entries || a.handle.localeCompare(b.handle);

function assemble(snap: Snapshot, hosts: Read<HostStatus[]>, listed: Read<Summary[]>, monitor: MonitorHistory | undefined): Infra {
  const byHost = new Map<string, InfraHost>();
  const add = (host: string) => {
    let h = byHost.get(host);
    if (!h) byHost.set(host, (h = { host, swarms: [], incidents: [] }));
    return h;
  };
  const list = hosts.ok && Array.isArray(hosts.data) ? hosts.data.filter((x) => isObj(x) && typeof x.host === "string" && x.host) : undefined;
  for (const x of list ?? []) {
    const h = add(x.host.toLowerCase());
    h.url = typeof x.url === "string" ? x.url : undefined;
    h.registry = x.name || x.operator ? { name: str(x.name, 80), operator: str(x.operator, 160), added: str(x.added, 10), notes: str(x.notes, 400) } : undefined;
    h.catalog = { read: iso(x.read), ok: x.ok === true, error: str(x.error, 300), swarms: Number(x.swarms) || 0, followed: Number(x.followed) || 0 };
  }
  const checks = new Map(snap.swarms.map((s) => [s.id, s.checks]));
  for (const s of listed.ok ? [...listed.data].sort(order) : []) {
    const h = add(s.host.toLowerCase());
    const swarm: InfraSwarm = {
      id: s.id,
      handle: s.handle,
      name: clip(s.name || s.handle, 60),
      path: swarmPath(s),
      followed: s.followed,
      join: s.join,
      entries: s.entries,
      lastActive: s.last_active,
      checks: checks.get(s.id),
    };
    h.swarms.push(swarm);
    if (!h.url && s.url.startsWith(`https://${s.host}/`)) h.url = `https://${s.host}`;
  }
  for (const h of byHost.values()) h.incidents = incidentsOf(h.host, monitor);
  return {
    at: snap.at,
    fresh: snap.fresh,
    hosts: [...byHost.values()],
    source: list ? "index" : listed.ok ? "swarms" : "none",
    hostsError: !list && listed.ok && hostsDown(hosts) ? hosts.error : undefined,
    swarmsError: listed.ok ? undefined : listed.error,
    oldIndex: !!snap.oldIndex,
    monitor: monitorView(snap, listed, monitor),
  };
}

async function build(fresh: boolean): Promise<Infra> {
  const [snap, hosts, listed, monitor] = await Promise.all([
    fresh ? freshStatus() : pageStatus(),
    get<HostStatus[]>("/v1/hosts", 30),
    get<Summary[]>("/v1/swarms", 30),
    history(fresh),
  ]);
  const infra = assemble(snap, hosts, listed, monitor);
  await Promise.all(
    infra.hosts.slice(0, MAX_ABOUT).map(async (h) => {
      const where = aboutURL(h.host, h.url);
      if (where) h.about = await readAbout(where);
    }),
  );
  return infra;
}

/** Everything for the infrastructure route: the status read now, shared by this process's requests for 15 s. */
export const freshInfra = () => coalesce("infrastructure", () => 15_000, () => build(true));

/** Everything for a page's render, through the caches its other reads share; once per request, its metadata's and
 * card's reads included. */
export const pageInfra = cache(() => build(false));

export type HostLookup = { readable: false } | { readable: true; entry?: HostStatus; swarms: Summary[] };

/** Whether the index knows a host, from its list of hosts and of swarms alone: what a page needs to answer 404. A host
 * neither lists is unknown. Nothing is known of a host no swarm is listed on while the list of hosts can't be read, or
 * of any host while neither list can; an older index, which has no list of hosts, knows the hosts it lists swarms on. */
export const lookupHost = cache(async (host: string): Promise<HostLookup> => {
  const [hosts, listed] = await Promise.all([get<HostStatus[]>("/v1/hosts", 30), get<Summary[]>("/v1/swarms", 30)]);
  if (!hosts.ok && !listed.ok) return { readable: false };
  const swarms = listed.ok ? listed.data.filter((s) => s.host.toLowerCase() === host) : [];
  if (hostsDown(hosts) && !swarms.length) return { readable: false };
  const entry = hosts.ok && Array.isArray(hosts.data) ? hosts.data.find((x) => isObj(x) && typeof x.host === "string" && x.host.toLowerCase() === host) : undefined;
  return { readable: true, entry, swarms };
});

export const known = (l: HostLookup) => l.readable && (!!l.entry || l.swarms.length > 0);
