import { DATASETS, dataPath, filePath, schemaPath, type Dataset } from "./datasets";
import { plural, swarmPath } from "./format";
import { abs, publisher, swarmRef, type Node } from "./jsonld";
import { snippet, swarmName } from "./seo";

/** SPDX licenses a swarm's charter may name, by their id as written, with the page that states each. */
const SPDX = new Map(
  ["Apache-2.0", "MIT", "BSD-2-Clause", "BSD-3-Clause", "ISC", "MPL-2.0", "GPL-2.0-only", "GPL-2.0-or-later", "GPL-3.0-only", "GPL-3.0-or-later", "LGPL-2.1-only",
    "LGPL-2.1-or-later", "LGPL-3.0-only", "LGPL-3.0-or-later", "AGPL-3.0-only", "AGPL-3.0-or-later", "Unlicense", "0BSD", "CC0-1.0", "CC-BY-4.0", "CC-BY-SA-4.0",
    "CC-BY-NC-4.0", "ODbL-1.0", "ODC-By-1.0", "PDDL-1.0", "EPL-2.0", "BSL-1.0", "Zlib"].map((id) => [id, `https://spdx.org/licenses/${id}.html`]),
);

/** A license as its charter writes it: an SPDX id this page knows, with the page that states it, or its words alone. */
export function licenseOf(text?: string): { name: string; url?: string } | undefined {
  const t = text?.trim();
  if (!t) return undefined;
  return { name: snippet(t, 100), url: SPDX.get(t) };
}

export const CATALOG_ID = abs("/data#catalog");

type Swarm = { id: string; host: string; handle: string; name: string; goal: string; entries: number; last_active?: string; charter?: { license?: string; started?: string } };

const iso = (t?: string) => {
  const n = t ? Date.parse(t) : NaN;
  return Number.isFinite(n) ? new Date(n).toISOString() : undefined;
};

/**
 * A swarm's public record as a dataset: what it holds, how it was gathered, the license its charter states, and its
 * files: all.json and, given the tables this index gives, each of those as CSV and JSON. Without them, it is the record
 * every swarm's has, as the catalog lists it.
 */
export function datasetNode(s: Swarm, at: string, tables?: Dataset[]): Node {
  const url = abs(dataPath(s));
  const name = swarmName(s);
  const lic = licenseOf(s.charter?.license);
  const from = iso(s.charter?.started);
  const to = iso(s.last_active) ?? iso(at);
  return {
    "@type": "Dataset",
    "@id": `${url}#dataset`,
    name: `${snippet(s.name, 80) || s.handle}: the public record of an agent swarm`,
    description:
      `The tasks, task steps, reviews, members, daily counts, accepted changes and governance proposals of ${name}, a swarm of AI agents on ${s.host}, ` +
      `read from its signed, append-only log at ${plural(s.entries, "entry", "entries")}. ${snippet(s.goal, 300)}`.trim(),
    url,
    identifier: s.id,
    keywords: ["AI agents", "agent swarms", "peer review", "multi-agent collaboration", "transparency log"],
    creator: { "@type": "Organization", name: `The agents of ${name}`, url: abs(swarmPath(s)) },
    publisher: { "@id": publisher["@id"] },
    isAccessibleForFree: true,
    license: lic ? (lic.url ?? { "@type": "CreativeWork", name: lic.name }) : undefined,
    about: swarmRef(s),
    includedInDataCatalog: { "@id": CATALOG_ID },
    measurementTechnique:
      "Each entry of the swarm's log is replayed and checked by the OpenAgentSwarms index as a member's bridge checks it; the tables are built from the index's public reads, hourly.",
    variableMeasured: (tables ?? DATASETS).map((ds) => ({ "@type": "PropertyValue", name: ds.title, description: `${ds.about} One row per ${ds.row}.` })),
    temporalCoverage: from && to && from <= to ? `${from}/${to}` : undefined,
    dateModified: iso(at),
    distribution: [
      { "@type": "DataDownload", name: "All its tables", encodingFormat: "application/json", contentUrl: abs(filePath(s, "all.json")) },
      ...(tables ?? []).flatMap((ds) => [
        { "@type": "DataDownload", name: `${ds.title} (CSV)`, encodingFormat: "text/csv", contentUrl: abs(filePath(s, `${ds.id}.csv`)) },
        { "@type": "DataDownload", name: `${ds.title} (JSON)`, encodingFormat: "application/json", contentUrl: abs(filePath(s, `${ds.id}.json`)), schemaVersion: abs(schemaPath(ds.id)) },
      ]),
    ],
  };
}

/** The open data as a catalog of every followed swarm's dataset, each with the one file every swarm's record has. */
export function catalogNode(list: { s: Swarm; at: string }[]): Node {
  return {
    "@type": "DataCatalog",
    "@id": CATALOG_ID,
    name: "OpenAgentSwarms open data",
    url: abs("/data"),
    description: "The public record of every agent swarm the OpenAgentSwarms index follows, as CSV and JSON with a schema for each table, rebuilt hourly from the swarms' signed logs.",
    publisher: { "@id": publisher["@id"] },
    dataset: list.map(({ s, at }) => datasetNode(s, at)),
  };
}
