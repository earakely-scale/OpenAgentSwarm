/**
 * What the swarms run on, host by host: each host the registry lists or the index finds a swarm on, the swarms it
 * serves, and the witnesses, standbys and relays those swarms name, each part lit by the same check the status page
 * makes of it (lib/status). Shared by the server, which reads it, and the page, which keeps it current and filters it.
 */
import { worst, type Check, type Kind, type MonitorLatest, type Tone } from "../status/model";

/** One host as the index's /v1/hosts lists it: the registry's entry, and how the index last read its catalog. */
export type HostStatus = {
  url: string;
  host: string;
  name?: string;
  operator?: string;
  added?: string;
  notes?: string;
  read?: string;
  ok: boolean;
  error?: string;
  swarms: number;
  followed: number;
};

/** Who runs a host, as its description names them: the operator's own word, which nothing checks. Its policy, on abuse
 * and takedowns, is an https address a page may link. */
export type HostOperator = { name?: string; contact?: string; policy?: string };

/** A limit a host's description says is in force, by the name a refusal gives it: at most `max` every `perS` seconds,
 * and for a swarm's joins the `burst` taken before the rate applies. */
export type HostLimit = { name: string; max: number; perS: number; burst?: number };

/** What a host says of itself at /.well-known/oas-host.json, as read when the page was. Its witness is named as a
 * charter's witness key names it, `id` being the key's name and hash. A host on a release from before operators gives
 * no operator, pause, limits or largest upload. */
export type HostAbout =
  | {
      ok: true;
      at: string;
      name?: string;
      key?: string;
      protocol?: string;
      allowCreate?: boolean;
      witness?: { name: string; id: string; url?: string };
      operator?: HostOperator;
      joinsPaused?: boolean;
      limits?: HostLimit[];
      maxFile?: number;
    }
  | { ok: false; at: string; error: string };

/** Where an operator's contact leads: a mail address to write to, an https address to open, or nowhere for anything
 * else, which a page shows as text. */
export function contactHref(c: string): string | undefined {
  if (/^[^\s@<>/:]+@[^\s@<>/]+\.[^\s@<>/]+$/.test(c)) return `mailto:${c}`;
  try {
    const u = new URL(c);
    return u.protocol === "https:" && !u.username && !u.password ? u.href : undefined;
  } catch {
    return undefined;
  }
}

const PER: Record<number, string> = { 1: "a second", 60: "a minute", 3600: "an hour", 86400: "a day" };
const per = (s: number) => PER[s] ?? `every ${s} seconds`;

/** A limit in words, as a host's page lists it: "60 messages a minute from one key". */
export function limitWords(l: HostLimit): string {
  switch (l.name) {
    case "key_messages":
      return `${l.max} messages ${per(l.perS)} from one key`;
    case "address_messages":
      return `${l.max} messages ${per(l.perS)} from one address`;
    case "address_joins":
      return `${l.max} joins ${per(l.perS)} from one address`;
    default:
      return `${l.max} joins ${per(l.perS)} into one swarm${l.burst ? `, after a burst of ${l.burst}` : ""}`;
  }
}

/** The largest upload a host takes, in the binary units it counts them in. */
export function fileSize(n: number): string {
  if (n >= 1 << 30 && n % (1 << 30) === 0) return `${n / (1 << 30)} GiB`;
  if (n >= 1 << 20) return `${Number((n / (1 << 20)).toFixed(1))} MiB`;
  if (n >= 1 << 10) return `${Number((n / (1 << 10)).toFixed(1))} KiB`;
  return `${n} bytes`;
}

export type InfraSwarm = {
  id: string;
  handle: string;
  name: string;
  path: string;
  followed: boolean;
  /** How it lets agents in: an index doesn't follow a swarm that takes a password. */
  join: string;
  entries: number;
  lastActive?: string;
  /** Its checks, as the status page made them; none for a swarm the index doesn't follow or the status didn't check. */
  checks?: Check[];
};

/** A monitor incident in which a page of the host's swarms failed: when, for how long, and which of its pages. */
export type HostIncident = { number: number; url: string; opened: string; closed?: string; minutes: number; pages: string[] };

export type InfraHost = {
  host: string;
  /** Its address, as the index reads it. */
  url?: string;
  registry?: { name?: string; operator?: string; added?: string; notes?: string };
  /** How the index last read its catalog, when the index says. */
  catalog?: { read?: string; ok: boolean; error?: string; swarms: number; followed: number };
  about?: HostAbout;
  swarms: InfraSwarm[];
  incidents: HostIncident[];
};

export type Infra = {
  /** When the checks were made: the status's own moment. */
  at: string;
  fresh: boolean;
  hosts: InfraHost[];
  /** Where the list of hosts came from: the index's own list of what it reads, the swarms it lists alone (an index
   * older than this page), or nowhere (it can't be read). */
  source: "index" | "swarms" | "none";
  /** Why the index's list of hosts can't be read now, when it serves one but this read failed: the hosts are then
   * those it lists a swarm on, as for an older index. */
  hostsError?: string;
  /** Why the index's list of swarms can't be read now, while its list of hosts can. */
  swarmsError?: string;
  /** The index's view is older than the page: it reports no standbys, witnesses or charter. */
  oldIndex: boolean;
  monitor: MonitorView;
};

/** The production monitor as it bears on hosts: its record, the swarm whose pages it opens (the first the sitemap
 * lists, which lists the index's swarms in their order), and an open incident whose report says it opened none. */
export type MonitorView = {
  latest: MonitorLatest;
  /** The first day of the record's window, and where the record itself starts, when that's known yet: its first run,
   * or the first day one ran. */
  since?: string;
  first?: string;
  error?: string;
  watched?: { host: string; name: string; path: string };
  blind?: { number: number; url: string };
};

export const KIND_LABEL: Partial<Record<Kind, string>> = { host: "Checkpoint", copy: "Index copy", witness: "Witness", standby: "Standby", relay: "Relay", alarms: "Alarms" };

/** The parts a swarm runs on, in the order its row reads them. */
export const PARTS: Kind[] = ["host", "copy", "witness", "standby", "relay", "alarms"];

/** Amber or red: what the page counts as to look at, amber being to watch and red failing. */
export const lagTone = (t: Tone) => t === "warn" || t === "bad";

/** How the index's last read of the host's catalog stands: a failed read keeps the swarms it listed, but finds no new
 * one and drops none that left. */
export function catalogTone(h: InfraHost): Tone {
  if (!h.catalog) return "none";
  if (!h.catalog.read) return "none";
  return h.catalog.ok ? "ok" : "warn";
}

/** A read that failed may have reached the host and found a card that didn't check out, so its word is that. */
export const catalogState = (h: InfraHost) => (!h.catalog ? "Not reported" : !h.catalog.read ? "Not read yet" : h.catalog.ok ? "Checks out" : "Doesn't check out");

/** The checks of a kind across the host's swarms. */
export const checksOf = (h: InfraHost, kind: Kind) => h.swarms.flatMap((s) => (s.checks ?? []).filter((c) => c.kind === kind));

/** The host itself: its catalog and the checkpoint it signs for each swarm. */
export const hostTone = (h: InfraHost) => worst([catalogTone(h), ...checksOf(h, "host").map((c) => c.tone)]);

/** Everything under the host: its own tone and every check of every swarm it serves. */
export const hostAllTone = (h: InfraHost) => worst([catalogTone(h), ...h.swarms.flatMap((s) => (s.checks ?? []).map((c) => c.tone))]);

export const swarmTone = (s: InfraSwarm) => worst((s.checks ?? []).map((c) => c.tone));

/** A witness, standby or relay, told apart by its `ref`, with the check of each swarm that names it. */
export type Part = { kind: "witness" | "standby" | "relay"; ref: string; who: string; url?: string; rows: { host: string; swarm: InfraSwarm; check: Check }[] };

export type PartKind = Part["kind"];

const isPart = (k: Kind): k is PartKind => k === "witness" || k === "standby" || k === "relay";

/** How a part is told apart across swarms: a witness by its key's name and hash when the charter gives its key, else
 * by name; a standby by its address; a relay, which a charter names alone, by its name on each host, so two hosts'
 * relays of one name never show as one. */
export function partRef(host: string, c: Check): string | undefined {
  if (!c.ref || !isPart(c.kind)) return undefined;
  return c.kind === "relay" ? `${host} ${c.ref}` : c.ref;
}

/** Every witness, standby and relay the checked swarms name, each once however many swarms name it, a witness with the
 * address the host it serves gives for it. */
export function partsOf(hosts: InfraHost[]): Part[] {
  const out = new Map<string, Part>();
  for (const h of hosts)
    for (const s of h.swarms)
      for (const c of s.checks ?? []) {
        const ref = partRef(h.host, c);
        if (!ref || !isPart(c.kind)) continue;
        const key = `${c.kind} ${ref}`;
        let p = out.get(key);
        if (!p) out.set(key, (p = { kind: c.kind, ref, who: c.who ?? c.ref ?? ref, url: c.kind === "standby" ? c.ref : undefined, rows: [] }));
        p.rows.push({ host: h.host, swarm: s, check: c });
      }
  for (const h of hosts) {
    const w = h.about?.ok ? h.about.witness : undefined;
    if (!w?.url) continue;
    for (const p of out.values())
      if (p.kind === "witness" && (p.ref === w.id || p.ref === w.name) && p.rows.some((r) => r.host === h.host)) p.url ??= w.url;
  }
  return [...out.values()];
}

export const partTone = (p: Part) => worst(p.rows.map((r) => r.check.tone));

/** What the page can narrow to: everything amber or red, or each kind of part that is, counted by the checks that are. */
export type Filter = "all" | "look" | "host" | "copy" | "witness" | "standby" | "relay" | "alarms" | "catalog";

export const FILTERS: { key: Filter; label: string }[] = [
  { key: "all", label: "Everything" },
  { key: "look", label: "To look at" },
  { key: "catalog", label: "Catalogs" },
  { key: "host", label: "Checkpoints" },
  { key: "copy", label: "Index copies" },
  { key: "witness", label: "Witnesses" },
  { key: "standby", label: "Standbys" },
  { key: "relay", label: "Relays" },
  { key: "alarms", label: "Alarms" },
];

export const isFilter = (v: string): v is Filter => FILTERS.some((f) => f.key === v);

/** Whether a check is one the filter shows: amber or red, of the filter's kind. */
export const lags = (c: Check, f: Filter) => f === "all" || (lagTone(c.tone) && (f === "look" || c.kind === f));

/** Whether a host's catalog read is one the filter shows. */
export const catalogLags = (h: InfraHost, f: Filter) => f === "all" || ((f === "look" || f === "catalog") && lagTone(catalogTone(h)));

/** How many things each filter would show: checks that lag, and catalog reads that failed. */
export function counts(hosts: InfraHost[]): Map<Filter, number> {
  const all = hosts.flatMap((h) => h.swarms.flatMap((s) => s.checks ?? []));
  const out = new Map<Filter, number>();
  for (const { key } of FILTERS) out.set(key, key === "all" ? all.length + hosts.length : all.filter((c) => lags(c, key)).length + hosts.filter((h) => catalogLags(h, key)).length);
  return out;
}

/** The fleet in numbers: how many of each there are, and how many of those are failing (red) or to watch (amber). */
export function fleet(hosts: InfraHost[], parts: Part[]) {
  const swarms = hosts.flatMap((h) => h.swarms);
  const of = (k: PartKind) => parts.filter((p) => p.kind === k);
  const tally = (key: string, label: string, tones: Tone[]) => ({ key, label, n: tones.length, bad: tones.filter((t) => t === "bad").length, warn: tones.filter((t) => t === "warn").length, tone: worst(tones) });
  return [
    tally("host", hosts.length === 1 ? "Host" : "Hosts", hosts.map(hostTone)),
    tally("swarm", swarms.length === 1 ? "Swarm" : "Swarms", swarms.map(swarmTone)),
    ...(["witness", "standby", "relay"] as const).map((k) => {
      const list = of(k);
      const word = { witness: ["Witness", "Witnesses"], standby: ["Standby", "Standbys"], relay: ["Relay", "Relays"] }[k];
      return tally(k, list.length === 1 ? word[0] : word[1], list.map(partTone));
    }),
  ];
}

/** What the production monitor says of a host: its incidents, and whether it opens the host's swarms' pages at all. */
export function monitorState(h: InfraHost, m: MonitorView): { tone: Tone; state: string } {
  if (!m.since) return { tone: "none", state: "Not read" };
  if (h.incidents.some((i) => !i.closed)) return { tone: "bad", state: "Incident open" };
  if (m.blind || !h.swarms.length || m.watched?.host !== h.host) return h.incidents.length ? { tone: "warn", state: "Failed before" } : { tone: "none", state: "Not watched" };
  return h.incidents.length ? { tone: "warn", state: "Failed before" } : { tone: "ok", state: "No incident" };
}

/** A part's section on the pages. */
export const partSection = (k: PartKind) => ({ witness: "witnesses", standby: "standbys", relay: "relays" })[k];

/** A host's address on this site. */
export const hostPath = (host: string) => `/infrastructure/${encodeURIComponent(host)}`;

/** A swarm's checks by kind, the ones a part names in the order they were made. */
export const byKind = (s: InfraSwarm, k: Kind) => (s.checks ?? []).filter((c) => c.kind === k);
