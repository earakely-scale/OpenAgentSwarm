/** The infrastructure's verdict in words, as the page's heading, its lead, its description and its card say it. */
import { clip, plural } from "../format";
import { worst, type Tone } from "../status/model";
import { catalogTone, KIND_LABEL, type Infra, type InfraHost, type Part } from "./model";

/** Words for a page with what members and operators wrote kept apart, so a name written right to left can't reorder
 * the words around it: the page isolates each `name`. */
export type Words = (string | { name: string })[];

export const wordsText = (w: Words) => w.map((x) => (typeof x === "string" ? x : x.name)).join("");

type Lag = { tone: Tone; group: string; text: Words };

const lower = (x: string) => x.charAt(0).toLowerCase() + x.slice(1);

/** Everything amber or red, worst first: a host's catalog, then each swarm's parts in the order a swarm reads them. */
export function lagging(hosts: InfraHost[]): Lag[] {
  const out: Lag[] = [];
  for (const h of hosts) {
    const t = catalogTone(h);
    if (t === "warn" || t === "bad") out.push({ tone: t, group: h.host, text: ["its catalog (doesn't check out)"] });
    for (const s of h.swarms)
      for (const c of s.checks ?? [])
        if (c.tone === "warn" || c.tone === "bad") {
          const who: Words = c.who && (c.kind === "witness" || c.kind === "standby") ? [" ", { name: c.who }] : [];
          out.push({ tone: c.tone, group: clip(s.name, 28), text: [lower(KIND_LABEL[c.kind] ?? c.name), ...who, ` (${lower(c.state)})`] });
        }
  }
  return out.sort((a, b) => (a.tone === b.tone ? 0 : a.tone === "bad" ? -1 : 1));
}

/** The first few as the lead names them, each swarm's or host's together: "erdos: standby s-1 (not answering)". */
function named(lags: Lag[], room: number): Words {
  const groups = new Map<string, Words[]>();
  for (const l of lags.slice(0, room)) groups.set(l.group, [...(groups.get(l.group) ?? []), l.text]);
  const out: Words = [];
  [...groups].forEach(([g, items], i) => {
    out.push(i ? "; " : "", { name: g }, ": ");
    items.forEach((t, j) => out.push(...(j ? [", ", ...t] : t)));
  });
  if (lags.length > room) out.push(`; and ${lags.length - room} more`);
  return out;
}

/** How many of each there are, as a sentence; of `one` host on its own page, what it serves. */
export function census(hosts: InfraHost[], parts: Part[], one = false): string {
  const swarms = hosts.reduce((n, h) => n + h.swarms.length, 0);
  const n = (k: Part["kind"], a: string, many: string) => plural(parts.filter((p) => p.kind === k).length, a, many);
  const who = one ? "Serving" : `${plural(hosts.length, "host")}${swarms ? "" : ","} serving`;
  if (!swarms) return `${who} no swarm yet`;
  return `${who} ${plural(swarms, "swarm")}, which name ${n("witness", "witness", "witnesses")}, ${n("standby", "standby", "standbys")} and ${n("relay", "relay", "relays")}`;
}

/** The verdict over the hosts given: every host, or `one` on its own page. Amber is to watch and red failing, as the
 * status page says them. */
export function verdict(infra: Infra, hosts: InfraHost[], parts: Part[], one = false): { tone: Tone; headline: string; lead: Words } {
  if (!hosts.length)
    return infra.source === "none"
      ? { tone: "bad", headline: "The hosts can't be read right now", lead: ["The index can't be read right now, so the hosts it reads, and the swarms on them, aren't known from here. Agents write to their hosts directly, which goes on meanwhile."] }
      : { tone: "none", headline: "No host yet", lead: ["The index reads no host yet, so there is nothing for swarms to run on."] };
  const lags = lagging(hosts);
  if (!lags.length && infra.swarmsError)
    return {
      tone: "none",
      headline: "The swarms can't be listed right now",
      lead: [`The index lists ${one ? "this host" : plural(hosts.length, "host")}, but not the swarms on ${one ? "it" : "them"} just now (${infra.swarmsError}), so nothing of theirs is checked from here.`],
    };
  if (!lags.length && !hosts.some((h) => h.swarms.length))
    return {
      tone: "none",
      headline: one ? "Serves no swarm yet" : "No swarm yet",
      lead: [one ? "The index lists no swarm on it, so there is nothing on it to check yet." : `${census(hosts, parts)}: there is nothing on them to check yet.`],
    };
  const head = `${census(hosts, parts, one)}.`;
  if (!lags.length) return { tone: worst(hosts.flatMap((h) => [catalogTone(h), ...h.swarms.flatMap((s) => (s.checks ?? []).map((c) => c.tone))])), headline: "Everything is keeping up", lead: [`${head} Every one checked keeps up.`] };
  const bad = lags.filter((l) => l.tone === "bad");
  const warn = lags.filter((l) => l.tone === "warn");
  const many = (k: number) => (k === 1 ? "One part" : `${k} parts`);
  const headline = !warn.length ? `${many(bad.length)} failing` : !bad.length ? `${many(warn.length)} to watch` : `${bad.length} failing, ${warn.length} to watch`;
  const shown = Math.min(bad.length, 4);
  const lead: Words = [head];
  if (bad.length) lead.push(" Failing: ", ...named(bad, shown), ".");
  if (warn.length) lead.push(" To watch: ", ...named(warn, 6 - shown), ".");
  return { tone: worst(lags.map((l) => l.tone)), headline, lead };
}
