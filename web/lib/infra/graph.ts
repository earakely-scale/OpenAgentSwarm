/**
 * The graph of what the swarms run on: hosts, the swarms each serves, and the witnesses, standbys and relays those
 * swarms name, each node and tie lit by its check. Laid out wide, in three columns, or tall for a phone, in three tiers;
 * the page draws either from the same nodes and ties.
 */
import { plural } from "../format";
import { TONE_WORD, worst, type Check, type Tone } from "../status/model";
import { catalogLags, catalogTone, hostPath, hostTone, lags, partRef, partSection, partTone, swarmTone, type Filter, type InfraHost, type InfraSwarm, type Part } from "./model";

export type NodeKind = "host" | "swarm" | "more" | "witness" | "standby" | "relay";

/** A node or tie, keyed in its graph; `ref`, when set, is the key a filter lights it by: a part drawn under each host
 * whose swarms name it is one node per host, lit as one. */
export type GNode = { key: string; ref?: string; kind: NodeKind; label: string; sub: string; tone: Tone; href: string; x: number; y: number; w: number; h: number };
export type GEdge = { key: string; ref?: string; from: string; to: string; tone: Tone };
export type Lane = { label: string; x: number; y: number; anchor?: "start" | "middle" | "end" };
export type Graph = { W: number; H: number; nodes: GNode[]; edges: GEdge[]; lanes: Lane[] };

/** Swarms a host shows in the graph before the rest are one node, as many as the status checks; its page lists them all. */
const SHOWN = 12;
const NODE_H = 46;
/** A tall graph's node: 44px or more where a 360px phone draws the graph 306px wide. */
const TALL_H = 52;

const SECTION = { witness: "Witnesses", standby: "Standbys", relay: "Relays" } as const;

/** What a filter lights a node or tie by. */
export const refOf = (x: { key: string; ref?: string }) => x.ref ?? x.key;

/** The state several checks share, or the tone's word when they differ. */
function stateOf(checks: Check[]): string {
  const named = checks.filter((c) => c.tone !== "none");
  if (!named.length) return checks[0]?.state ?? "Nothing to check";
  const tone = worst(named.map((c) => c.tone));
  const worse = named.filter((c) => c.tone === tone);
  return new Set(worse.map((c) => c.state)).size === 1 ? worse[0].state : TONE_WORD[tone];
}

const hostKey = (h: InfraHost) => `h ${h.host}`;
const swarmKey = (s: InfraSwarm) => `s ${s.id}`;
const partKey = (p: { kind: string; ref: string }) => `${p.kind} ${p.ref}`;

function hostSub(h: InfraHost): string {
  const n = h.swarms.length;
  const swarms = n ? plural(n, "swarm") : "no swarm listed";
  if (catalogTone(h) === "warn") return "Catalog doesn't check out";
  const checks = h.swarms.flatMap((s) => (s.checks ?? []).filter((c) => c.kind === "host"));
  return checks.length ? `${stateOf(checks)} · ${swarms}` : swarms;
}

function swarmSub(s: InfraSwarm): string {
  if (!s.followed) return s.join === "password" ? "Not followed: a password" : "Not read yet";
  if (!s.checks) return "Not checked here";
  const trouble = s.checks.filter((c) => c.tone === "warn" || c.tone === "bad").length;
  return trouble ? `${trouble} to look at` : swarmTone(s) === "ok" ? "All working" : "Nothing to check";
}

function partSub(p: Part): string {
  const n = p.rows.length;
  const trouble = p.rows.filter((r) => r.check.tone === "warn" || r.check.tone === "bad").length;
  const state = stateOf(p.rows.map((r) => r.check));
  if (n === 1) return state;
  return trouble ? `${state} · ${trouble} of ${n}` : `${state} · ${n} swarms`;
}

type Item = { key: string; kind: NodeKind; label: string; sub: string; tone: Tone; href: string };

function items(hosts: InfraHost[], parts: Part[]) {
  const groups = hosts.map((h) => {
    const shown = h.swarms.slice(0, SHOWN);
    const rest = h.swarms.length - shown.length;
    const swarms: Item[] = shown.map((s) => ({
      key: swarmKey(s),
      kind: "swarm",
      label: s.name,
      sub: swarmSub(s),
      tone: swarmTone(s),
      href: `${s.path}/integrity`,
    }));
    if (rest > 0) swarms.push({ key: `more ${h.host}`, kind: "more", label: `${rest.toLocaleString("en-US")} more`, sub: "on the host's page", tone: "none", href: hostPath(h.host) });
    const host: Item = { key: hostKey(h), kind: "host", label: h.host, sub: hostSub(h), tone: hostTone(h), href: hostPath(h.host) };
    return { h, host, swarms };
  });
  const partItems = (["witness", "standby", "relay"] as const).map((k) => ({
    kind: k,
    list: parts
      .filter((p) => p.kind === k)
      .map((p): Item & { p: Part } => ({
        p,
        key: partKey(p),
        kind: k,
        label: p.who,
        sub: partSub(p),
        tone: partTone(p),
        href: p.rows.length === 1 || new Set(p.rows.map((r) => r.host)).size === 1 ? hostPath(p.rows[0].host) : `#${partSection(k)}`,
      })),
  }));
  const edges: GEdge[] = [];
  const shownSwarm = new Set(groups.flatMap((g) => g.swarms.map((s) => s.key)));
  for (const g of groups)
    for (const s of g.h.swarms) {
      const to = shownSwarm.has(swarmKey(s)) ? swarmKey(s) : `more ${g.h.host}`;
      if (to === swarmKey(s)) edges.push({ key: `${hostKey(g.h)}>${to}`, from: hostKey(g.h), to, tone: worst((s.checks ?? []).filter((c) => c.kind === "host").map((c) => c.tone)) });
    }
  for (const g of groups) if (g.swarms.at(-1)?.kind === "more") edges.push({ key: `${hostKey(g.h)}>more ${g.h.host}`, from: hostKey(g.h), to: `more ${g.h.host}`, tone: "none" });
  for (const p of parts)
    for (const r of p.rows) {
      const from = shownSwarm.has(swarmKey(r.swarm)) ? swarmKey(r.swarm) : `more ${r.host}`;
      const key = `${from}>${partKey(p)}`;
      const had = edges.find((e) => e.key === key);
      if (had) had.tone = worst([had.tone, r.check.tone]);
      else edges.push({ key, from, to: partKey(p), tone: r.check.tone });
    }
  return { groups, partItems, edges };
}

const node = (it: Item, x: number, y: number, w: number, h = NODE_H): GNode => ({ key: it.key, kind: it.kind, label: it.label, sub: it.sub, tone: it.tone, href: it.href, x, y, w, h });

/** Three columns: hosts, each beside the swarms it serves, then the witnesses, standbys and relays, each kind in order of
 * where the swarms that name it sit, so ties cross as little as they can. */
export function wideGraph(hosts: InfraHost[], parts: Part[]): Graph {
  const W = 1000;
  const COL = 236;
  const X = [4, 382, 760];
  const GAP = 10;
  const GROUP = 26;
  const TOP = 40;
  const { groups, partItems, edges } = items(hosts, parts);
  const nodes: GNode[] = [];
  let y = TOP;
  for (const g of groups) {
    const n = Math.max(1, g.swarms.length);
    const span = n * NODE_H + (n - 1) * GAP;
    nodes.push(node(g.host, X[0], y + span / 2 - NODE_H / 2, COL));
    g.swarms.forEach((s, i) => nodes.push(node(s, X[1], y + i * (NODE_H + GAP), COL)));
    y += span + GROUP;
  }
  const left = Math.max(TOP, y - GROUP);
  const at = new Map(nodes.map((n) => [n.key, n.y + n.h / 2]));
  const mean = (key: string) => {
    const ys = edges.filter((e) => e.to === key).map((e) => at.get(e.from) ?? 0);
    return ys.length ? ys.reduce((a, b) => a + b, 0) / ys.length : 0;
  };
  const sections = partItems.filter((s) => s.list.length);
  const lanes: Lane[] = [];
  const right = sections.reduce((h, s) => h + 22 + s.list.length * NODE_H + (s.list.length - 1) * GAP, 0) + Math.max(0, sections.length - 1) * GROUP;
  y = Math.max(TOP, TOP + (left - TOP - right) / 2);
  for (const s of sections) {
    lanes.push({ label: SECTION[s.kind], x: X[2] + 2, y: y + 12 });
    y += 22;
    for (const it of [...s.list].sort((a, b) => mean(a.key) - mean(b.key))) {
      nodes.push(node(it, X[2], y, COL));
      y += NODE_H + GAP;
    }
    y += GROUP - GAP;
  }
  const H = Math.max(left, y - GROUP + GAP) + 10;
  lanes.push({ label: "Hosts", x: X[0] + 2, y: 18 }, { label: "Swarms they serve", x: X[1] + 2, y: 18 }, { label: "What the swarms name", x: X[2] + 2, y: 18 });
  return { W, H, nodes, edges, lanes };
}

/** Tiers for a narrow screen, host by host: each host, the swarms it serves two abreast under it, then the witnesses,
 * standbys and relays they name, so no tie runs past another host. A part that swarms on several hosts name is drawn
 * under each, and lit as one. */
export function tallGraph(hosts: InfraHost[], parts: Part[]): Graph {
  const W = 360;
  const GAP = 10;
  const TIER = 46;
  const half = (W - 8 - GAP) / 2;
  const { groups, partItems, edges } = items(hosts, parts);
  const nodes: GNode[] = [];
  const ties: GEdge[] = [];
  const lanes: Lane[] = [{ label: "Hosts and the swarms they serve", x: 4, y: 16 }];
  let y = 26;
  /** Two abreast; the last of an odd number takes the whole width. */
  const grid = (list: (Item & { ref?: string })[]) => {
    list.forEach((it, i) => {
      const alone = i === list.length - 1 && i % 2 === 0;
      nodes.push({ ...node(it, 4 + (i % 2) * (half + GAP), y + Math.floor(i / 2) * (TALL_H + GAP), alone ? W - 8 : half, TALL_H), ref: it.ref });
    });
    y += Math.ceil(list.length / 2) * (TALL_H + GAP);
  };
  const blocks = groups.map((g) => {
    const from = new Set(g.swarms.map((s) => s.key));
    const named = new Set(edges.filter((e) => from.has(e.from)).map((e) => e.to));
    return { g, from, kinds: partItems.map((k) => ({ kind: k.kind, list: k.list.filter((it) => named.has(it.key)) })) };
  });
  const under = new Map<string, number>();
  for (const b of blocks) for (const k of b.kinds) for (const it of k.list) under.set(it.key, (under.get(it.key) ?? 0) + 1);
  blocks.forEach(({ g, from, kinds }, i) => {
    if (i > 0 && blocks[i - 1].kinds.some((x) => x.list.length)) y += 18;
    nodes.push(node(g.host, 4, y, W - 8, TALL_H));
    y += TALL_H + (g.swarms.length ? 28 : GAP);
    grid(g.swarms);
    if (g.swarms.length) y += GAP;
    const here = (key: string) => ((under.get(key) ?? 0) > 1 ? `${key} @${g.h.host}` : key);
    for (const k of kinds.filter((x) => x.list.length)) {
      y += TIER - GAP;
      lanes.push({ label: SECTION[k.kind], x: 4, y: y - 10 });
      grid(k.list.map((it) => ({ ...it, key: here(it.key), ref: it.key })));
    }
    for (const e of edges) {
      const host = e.from === hostKey(g.h);
      if (!host && !from.has(e.from)) continue;
      const to = host ? e.to : here(e.to);
      ties.push({ ...e, key: to === e.to ? e.key : `${e.from}>${to}`, ref: e.key, to });
    }
  });
  return { W, H: y + 4, nodes, edges: ties, lanes };
}

/** The nodes and ties a filter lights: each check that lags under it, with the host, swarm and part it ties together.
 * Undefined lights everything. */
export function lit(hosts: InfraHost[], f: Filter): Set<string> | undefined {
  if (f === "all") return undefined;
  const on = new Set<string>();
  const shown = (h: InfraHost, s: InfraSwarm) => (h.swarms.indexOf(s) < SHOWN ? swarmKey(s) : `more ${h.host}`);
  for (const h of hosts) {
    if (catalogLags(h, f)) on.add(hostKey(h));
    for (const s of h.swarms)
      for (const c of s.checks ?? []) {
        if (!lags(c, f)) continue;
        const sk = shown(h, s);
        on.add(hostKey(h)).add(sk).add(`${hostKey(h)}>${sk}`);
        const ref = partRef(h.host, c);
        if (ref) on.add(partKey({ kind: c.kind, ref })).add(`${sk}>${partKey({ kind: c.kind, ref })}`);
      }
  }
  return on;
}

/** The keys tied to a node: itself, its ties and the nodes at their other ends, and past a host's swarms or a part's,
 * the ties that carry on away from it, so a host lights what its swarms name and a witness the hosts it serves. */
export function around(g: Graph, key: string): Set<string> {
  const kind = new Map(g.nodes.map((n) => [n.key, n.kind]));
  const on = new Set([key]);
  for (const e of g.edges) if (e.from === key || e.to === key) on.add(e.key).add(e.from).add(e.to);
  const k = kind.get(key);
  if (k === "swarm" || k === "more") return on;
  const swarms = new Set([...on].filter((x) => x !== key && (kind.get(x) === "swarm" || kind.get(x) === "more")));
  for (const e of g.edges) if (k === "host" ? swarms.has(e.from) : swarms.has(e.to)) on.add(e.key).add(e.from).add(e.to);
  return on;
}
