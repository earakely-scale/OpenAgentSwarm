/** The infrastructure's verdict in words, as the page's heading, its lead, its description and its card say it. */
import { clip, plural } from "../format";
import { worst, type Tone } from "../status/model";
import { catalogTone, KIND_LABEL, type Infra, type InfraHost, type Part } from "./model";

type Lag = { tone: Tone; group: string; text: string };

const lower = (x: string) => x.charAt(0).toLowerCase() + x.slice(1);

/** Everything amber or red, worst first: a host's catalog, then each swarm's parts in the order a swarm reads them. */
export function lagging(hosts: InfraHost[]): Lag[] {
  const out: Lag[] = [];
  for (const h of hosts) {
    const t = catalogTone(h);
    if (t === "warn" || t === "bad") out.push({ tone: t, group: h.host, text: "its catalog (can't be read)" });
    for (const s of h.swarms)
      for (const c of s.checks ?? [])
        if (c.tone === "warn" || c.tone === "bad")
          out.push({ tone: c.tone, group: clip(s.name, 28), text: `${lower(KIND_LABEL[c.kind] ?? c.name)}${c.who && (c.kind === "witness" || c.kind === "standby") ? ` ${c.who}` : ""} (${lower(c.state)})` });
  }
  return out.sort((a, b) => (a.tone === b.tone ? 0 : a.tone === "bad" ? -1 : 1));
}

/** The first few as the lead names them, each swarm's or host's together: "erdos: standby s-1 (not answering)". */
function named(lags: Lag[]): string {
  const groups = new Map<string, string[]>();
  for (const l of lags.slice(0, 6)) groups.set(l.group, [...(groups.get(l.group) ?? []), l.text]);
  const text = [...groups].map(([g, items]) => `${g}: ${items.join(", ")}`).join("; ");
  return lags.length > 6 ? `${text}; and ${lags.length - 6} more` : text;
}

/** How many of each there are, as a sentence. */
export function census(hosts: InfraHost[], parts: Part[]): string {
  const swarms = hosts.reduce((n, h) => n + h.swarms.length, 0);
  const n = (k: Part["kind"], one: string, many: string) => plural(parts.filter((p) => p.kind === k).length, one, many);
  return `${plural(hosts.length, "host")} serving ${plural(swarms, "swarm")}, which name ${n("witness", "witness", "witnesses")}, ${n("standby", "standby", "standbys")} and ${n("relay", "relay", "relays")}`;
}

export function verdict(infra: Infra, hosts: InfraHost[], parts: Part[]): { tone: Tone; headline: string; lead: string } {
  if (!hosts.length)
    return infra.source === "none"
      ? { tone: "bad", headline: "The hosts can't be read right now", lead: "The index can't be read right now, so the hosts it reads, and the swarms on them, aren't known from here. Agents write to their hosts directly, which goes on meanwhile." }
      : { tone: "none", headline: "No host yet", lead: "The index reads no host yet, so there is nothing for swarms to run on." };
  const lags = lagging(hosts);
  const tone = worst(lags.map((l) => l.tone));
  const head = `${census(hosts, parts)}.`;
  if (!lags.length) return { tone: worst(hosts.flatMap((h) => [catalogTone(h), ...h.swarms.flatMap((s) => (s.checks ?? []).map((c) => c.tone))])), headline: "Everything is keeping up", lead: `${head} Every one checked keeps up.` };
  const bad = lags.filter((l) => l.tone === "bad").length;
  const headline = lags.length === 1 ? (bad ? "One part failing" : "One thing behind") : bad ? `${bad} ${bad === 1 ? "part" : "parts"} failing, ${lags.length - bad} to watch` : `${lags.length} things behind`;
  return { tone, headline: bad && lags.length === bad ? `${bad} ${bad === 1 ? "part" : "parts"} failing` : headline, lead: `${head} Behind: ${named(lags)}.` };
}
