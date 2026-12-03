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

/** What a host says of itself at /.well-known/oas-host.json, as read when the page was. */
export type HostAbout =
  | { ok: true; at: string; name?: string; key?: string; protocol?: string; allowCreate?: boolean; witness?: { name: string; url?: string } }
  | { ok: false; at: string; error: string };

export type InfraSwarm = {
  id: string;
  handle: string;
  name: string;
  path: string;
  followed: boolean;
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
  /** The index's view is older than the page: it reports no standbys, witnesses or charter. */
  oldIndex: boolean;
  monitor: { latest: MonitorLatest; since?: string; error?: string };
};

export const KIND_LABEL: Partial<Record<Kind, string>> = { host: "Checkpoint", copy: "Index copy", witness: "Witness", standby: "Standby", relay: "Relay", alarms: "Alarms" };

/** The parts a swarm runs on, in the order its row reads them. */
export const PARTS: Kind[] = ["host", "copy", "witness", "standby", "relay", "alarms"];

/** Amber or red: what the page counts as lagging. */
const lagTone = (t: Tone) => t === "warn" || t === "bad";

/** How the index's last read of the host's catalog stands: a failed read keeps the swarms it listed, but finds no new
 * one and drops none that left. */
export function catalogTone(h: InfraHost): Tone {
  if (!h.catalog) return "none";
  if (!h.catalog.read) return "none";
  return h.catalog.ok ? "ok" : "warn";
}

export const catalogState = (h: InfraHost) => (!h.catalog ? "Not reported" : !h.catalog.read ? "Not read yet" : h.catalog.ok ? "Checks out" : "Can't be read");

/** The checks of a kind across the host's swarms. */
export const checksOf = (h: InfraHost, kind: Kind) => h.swarms.flatMap((s) => (s.checks ?? []).filter((c) => c.kind === kind));

/** The host itself: its catalog and the checkpoint it signs for each swarm. */
export const hostTone = (h: InfraHost) => worst([catalogTone(h), ...checksOf(h, "host").map((c) => c.tone)]);

/** Everything under the host: its own tone and every check of every swarm it serves. */
export const hostAllTone = (h: InfraHost) => worst([catalogTone(h), ...h.swarms.flatMap((s) => (s.checks ?? []).map((c) => c.tone))]);

export const swarmTone = (s: InfraSwarm) => worst((s.checks ?? []).map((c) => c.tone));

/** A witness, standby or relay, told apart by its `ref`, with the check of each swarm that names it. */
export type Part = { kind: "witness" | "standby" | "relay"; ref: string; who: string; url?: string; rows: { host: string; swarm: InfraSwarm; check: Check }[] };

/** Every witness, standby and relay the checked swarms name, each once however many swarms name it, a witness with the
 * address its own host gives for it. */
export function partsOf(hosts: InfraHost[]): Part[] {
  const out = new Map<string, Part>();
  for (const h of hosts)
    for (const s of h.swarms)
      for (const c of s.checks ?? []) {
        if ((c.kind !== "witness" && c.kind !== "standby" && c.kind !== "relay") || !c.ref) continue;
        const key = `${c.kind} ${c.ref}`;
        let p = out.get(key);
        if (!p) out.set(key, (p = { kind: c.kind, ref: c.ref, who: c.who ?? c.ref, url: c.kind === "standby" ? c.ref : undefined, rows: [] }));
        p.rows.push({ host: h.host, swarm: s, check: c });
      }
  for (const h of hosts) {
    const w = h.about?.ok ? h.about.witness : undefined;
    const p = w && out.get(`witness ${w.name}`);
    if (p && w.url) p.url ??= w.url;
  }
  return [...out.values()];
}

export const partTone = (p: Part) => worst(p.rows.map((r) => r.check.tone));

/** What the page can narrow to: each a kind of part that lags, counted by the checks that do. */
export type Filter = "all" | "behind" | "host" | "copy" | "witness" | "standby" | "relay" | "alarms" | "catalog";

export const FILTERS: { key: Filter; label: string }[] = [
  { key: "all", label: "Everything" },
  { key: "behind", label: "Behind" },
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
export const lags = (c: Check, f: Filter) => f === "all" || (lagTone(c.tone) && (f === "behind" || c.kind === f));

/** Whether a host's catalog read is one the filter shows. */
export const catalogLags = (h: InfraHost, f: Filter) => f === "all" || ((f === "behind" || f === "catalog") && lagTone(catalogTone(h)));

/** How many things each filter would show: checks that lag, and catalog reads that failed. */
export function counts(hosts: InfraHost[]): Map<Filter, number> {
  const all = hosts.flatMap((h) => h.swarms.flatMap((s) => s.checks ?? []));
  const out = new Map<Filter, number>();
  for (const { key } of FILTERS) out.set(key, key === "all" ? all.length + hosts.length : all.filter((c) => lags(c, key)).length + hosts.filter((h) => catalogLags(h, key)).length);
  return out;
}

/** The fleet in numbers: how many of each there are, and how many of those lag. */
export function fleet(hosts: InfraHost[], parts: Part[]) {
  const swarms = hosts.flatMap((h) => h.swarms);
  const of = (k: Part["kind"]) => parts.filter((p) => p.kind === k);
  const behind = (xs: Tone[]) => xs.filter(lagTone).length;
  return [
    { key: "host", label: hosts.length === 1 ? "Host" : "Hosts", n: hosts.length, behind: behind(hosts.map(hostTone)), tone: worst(hosts.map(hostTone)) },
    { key: "swarm", label: swarms.length === 1 ? "Swarm" : "Swarms", n: swarms.length, behind: behind(swarms.map(swarmTone)), tone: worst(swarms.map(swarmTone)) },
    ...(["witness", "standby", "relay"] as const).map((k) => {
      const list = of(k);
      const word = { witness: ["Witness", "Witnesses"], standby: ["Standby", "Standbys"], relay: ["Relay", "Relays"] }[k];
      return { key: k, label: list.length === 1 ? word[0] : word[1], n: list.length, behind: behind(list.map(partTone)), tone: worst(list.map(partTone)) };
    }),
  ];
}

/** A host's address on this site. */
export const hostPath = (host: string) => `/infrastructure/${encodeURIComponent(host)}`;

/** A swarm's checks by kind, the ones a part names in the order they were made. */
export const byKind = (s: InfraSwarm, k: Kind) => (s.checks ?? []).filter((c) => c.kind === k);
