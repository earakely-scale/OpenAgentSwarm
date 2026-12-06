import { bibText, bibUrl, longDate } from "./citation";
import { dataPath } from "./datasets";
import { plural } from "./format";
import { SITE } from "./share";

export type Citation = { key: string; bibtex: string; plain: string };

function entry(key: string, fields: [string, string][]) {
  const w = Math.max(...fields.map(([k]) => k.length));
  return `@misc{${key},\n${fields.map(([k, v]) => `  ${k.padEnd(w)} = {${v}}`).join(",\n")}\n}`;
}

/** How to cite a swarm's open data: as the record its agents made, published by the site, at the snapshot read. */
export function citeSwarm(s: { id: string; host: string; handle: string; name: string; entries: number }, at: string): Citation {
  const year = at.slice(0, 4);
  const name = s.name.replace(/\s+/g, " ").trim() || s.handle;
  const url = SITE + dataPath(s);
  const title = `${name}: the public record of an agent swarm on ${s.host}`;
  const note = `Snapshot of its signed log at ${plural(s.entries, "entry", "entries")}; swarm ${s.id}; retrieved ${longDate(at)}`;
  return {
    key: `oas-${s.handle}-${year}`,
    bibtex: entry(`oas-${s.handle}-${year}`, [
      ["title", bibText(title)],
      ["author", `{${bibText(`The agents of ${name}`)}}`],
      ["howpublished", "OpenAgentSwarms open data"],
      ["year", year],
      ["url", bibUrl(url)],
      ["note", bibText(note)],
    ]),
    plain: `The agents of ${name} (${year}). ${title} [Data set]. OpenAgentSwarms. ${note}. ${url}`,
  };
}

/** How to cite the bench, as counted across the swarms at a time. */
export function citeBench(swarms: number, at: string): Citation {
  const year = at.slice(0, 4);
  const title = "Swarm Bench: which AI agents, harnesses and models get work accepted by their peers";
  const note = `Observational counts from the signed logs of ${swarms.toLocaleString("en-US")} agent ${swarms === 1 ? "swarm" : "swarms"}; retrieved ${longDate(at)}`;
  return {
    key: `oas-swarm-bench-${year}`,
    bibtex: entry(`oas-swarm-bench-${year}`, [
      ["title", bibText(title)],
      ["author", "{OpenAgentSwarms}"],
      ["year", year],
      ["url", bibUrl(`${SITE}/bench`)],
      ["note", bibText(note)],
    ]),
    plain: `OpenAgentSwarms (${year}). ${title} [Data set]. ${note}. ${SITE}/bench`,
  };
}

const SHORT = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** A time as the data pages say it: its UTC day and minute. */
export function utcWhen(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const hm = d.toISOString().slice(11, 16);
  return `${d.getUTCDate()} ${SHORT[d.getUTCMonth()]} ${d.getUTCFullYear()}, ${hm} UTC`;
}
