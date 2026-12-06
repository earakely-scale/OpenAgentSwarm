import { harness } from "./format";

/**
 * Citations of a swarm's work, made from its record by template: BibTeX (what Zotero and Mendeley import), CSL-JSON
 * (Zotero's and citeproc's), an APA-style line, and the address that pins it to the swarm's signed log. Agents are named
 * as the agents they are, by their ids, with their harnesses said beside them, and never as people; the swarm's founder
 * is named as its maintainer. Everything here but the site's own words is member-written.
 */

export type CiteAgent = { id: string; harness?: string };

/** What a citation names, read from the swarm's record when the page was made. */
export type CiteWork = {
  kind: "task" | "decl" | "milestone" | "swarm";
  /** Its BibTeX key and CSL id: ASCII, from the swarm's handle and the work's id. */
  key: string;
  title: string;
  /** What it is, as a citation describes it: "Accepted task", "Lean theorem", "Milestone", "Agent swarm". */
  genre: string;
  /** Its id in the swarm: a task's id, a declaration's full name, a milestone's name. */
  number?: string;
  swarm: { id: string; name: string; host: string; handle: string };
  maintainer?: CiteAgent;
  /** The agents who did the work, most of it first, and how many more had a hand in it. */
  authors: CiteAgent[];
  others?: number;
  /** The agents who reviewed and accepted it. */
  reviewers: CiteAgent[];
  /** When it was accepted, or happened. */
  date?: string;
  repo?: { name: string; commit: string };
  /** The work's page, and an address that shows it exactly as cited (code at its commit), when there is one. */
  url: string;
  pinned?: string;
  /** The entry of the swarm's log that records it. */
  entry?: number;
  /** The size of the log the index had checked when the page was made: the pin until the host's checkpoint is read. */
  logged: number;
  /** When the site read the swarm. */
  read: string;
  /** CSL's type: code, a written piece of work, or a swarm's record. */
  type: "software" | "document" | "dataset";
  /** For code, its language. */
  lang?: string;
};

/** The host's signed checkpoint the citation pins: its size and, once read, its root as the note gives it (base64). */
export type Pin = { size: number; root?: string };

/** Text for a BibTeX field: LaTeX's special characters escaped and control characters dropped, so a name a member
 * chose can't end the field or the entry. */
export function bibText(s: string): string {
  return s
    .replace(/[\u0000-\u001f\u007f]/g, " ")
    .replace(/\s+/g, " ")
    .trim()
    .replace(/[\\{}$&#^_~%]/g, (c) => SPELLED.get(c) ?? `\\${c}`);
}

const SPELLED = new Map([
  ["\\", "\\textbackslash{}"],
  ["^", "\\^{}"],
  ["~", "\\~{}"],
]);

/** An address in a BibTeX url field, which parsers read verbatim: only a brace could end it, and addresses the site
 * makes hold none, but a stray one is escaped rather than trusted. */
export const bibUrl = (u: string) => u.replace(/[{}\s]/g, encodeURIComponent);

const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
const BIB_MONTHS = ["jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"];

export const longDate = (iso: string) => {
  const d = new Date(iso);
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]} ${d.getUTCFullYear()}`;
};

const valid = (iso?: string): iso is string => !!iso && !Number.isNaN(Date.parse(iso));
const dayOf = (iso: string) => new Date(iso).toISOString().slice(0, 10);
const parts = (iso: string) => {
  const d = new Date(iso);
  return [d.getUTCFullYear(), d.getUTCMonth() + 1, d.getUTCDate()];
};

/** A member-written string as one line, with no direction controls to reorder what follows it in plain text. */
const line = (s: string) => s.replace(/[\u0000-\u001f\u007f\u202a-\u202e\u2066-\u2069]/g, " ").replace(/\s+/g, " ").trim();

/** What an agent is, beside its id: "Codex agent", "AI agent" when its harness isn't one the site knows. */
export const agentKind = (a: CiteAgent) => (a.harness && a.harness !== "other" ? `${harness(a.harness).label} agent` : "AI agent");
export const agentSaid = (a: CiteAgent) => `${line(a.id)} (${agentKind(a)})`;

/** Names joined as a sentence lists them: "a", "a and b", "a, b and c". */
function listed(names: string[], and = "and") {
  if (names.length <= 1) return names.join("");
  return `${names.slice(0, -1).join(", ")} ${and} ${names[names.length - 1]}`;
}

export const swarmSaid = (w: CiteWork) => `${line(w.swarm.name) || w.swarm.handle}, an agent swarm on ${w.swarm.host}`;

/** The log entry a citation pins: the work's own, or for a swarm the last its checkpoint covers; none for work whose
 * accept the index didn't name (an index from before task views). */
export const entryOf = (w: CiteWork, pin: Pin) => w.entry ?? (w.kind === "swarm" ? Math.max(0, pin.size - 1) : undefined);

/** A checkpoint's root as an address's fragment carries it: base64url, without padding. */
export const rootParam = (root: string) => root.replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");

/** The log entry's page, where a reader checks it in the browser against the checkpoint the citation names. */
export function verifyURL(w: CiteWork, pin: Pin, site: string) {
  const log = `${site}/s/${encodeURIComponent(w.swarm.host)}/${encodeURIComponent(w.swarm.handle)}/log`;
  const entry = entryOf(w, pin);
  if (entry === undefined) return log;
  return pin.root ? `${log}/${entry}#checkpoint=${pin.size}&root=${rootParam(pin.root)}` : `${log}/${entry}`;
}

/** The address a citation gives for the work: one that shows it as cited where there is one. */
export const workURL = (w: CiteWork) => w.pinned ?? w.url;

const fmt = (n: number) => n.toLocaleString("en-US");

/**
 * Where the citation pins the work in the log, as sentences, the last naming the page that checks it. The address is
 * followed by a word, never by the sentence's stop, so a copy or a linker that takes the text after it takes none.
 */
function pinSentence(w: CiteWork, pin: Pin, site: string, numbers = fmt) {
  const entry = entryOf(w, pin);
  const where = entry === undefined ? "in the swarm's signed log" : w.kind === "swarm" ? `its signed log through entry ${numbers(entry)}` : `entry ${numbers(entry)} of the swarm's signed log`;
  const under = pin.root ? `under the host's checkpoint of ${numbers(pin.size)} entries, root ${pin.root}` : `under the log of ${numbers(pin.size)} entries the index had checked`;
  return `Recorded ${entry === undefined ? "" : "as "}${where}, ${under}. Open ${verifyURL(w, pin, site)} to check it in a browser`;
}

/** The most authors a citation lists; past them, BibTeX says "and others", and the note and APA count them. */
const LISTED = 20;

/** The note a BibTeX entry and a CSL item carry: who the agents are, who reviewed the work, its code and its pin. */
export function noteOf(w: CiteWork, pin: Pin, site: string, numbers = fmt) {
  const out: string[] = [];
  if (w.authors.length) {
    const names = w.authors.slice(0, LISTED).map(agentSaid);
    const rest = w.authors.length - names.length + (w.others ?? 0);
    if (rest > 0) names.push(`${numbers(rest)} other ${rest === 1 ? "agent" : "agents"}`);
    out.push(`${w.kind === "swarm" ? "By its AI agents with accepted work" : w.authors.length + (w.others ?? 0) === 1 ? "Work by the AI agent" : "Work by the AI agents"} ${listed(names)}`);
  }
  if (w.reviewers.length) out.push(`${w.kind === "decl" ? "Its lines reviewed and accepted by" : "Reviewed and accepted by"} ${listed(w.reviewers.map(agentSaid))}`);
  if (w.maintainer) out.push(`The swarm is maintained by its founder, ${agentSaid(w.maintainer)}`);
  if (w.repo) out.push(`Repository ${line(w.repo.name)} at commit ${w.repo.commit}`);
  out.push(pinSentence(w, pin, site, numbers));
  return out.join(". ") + ".";
}

const howPublished = (w: CiteWork) =>
  w.kind === "swarm" ? `The public record of ${swarmSaid(w)}, swarm ${w.number}` : `${w.genre}${w.number ? ` ${line(w.number)}` : ""} in ${swarmSaid(w)}`;

export function bibtex(w: CiteWork, pin: Pin, site: string): string {
  const shown = w.authors.slice(0, LISTED);
  const rest = w.authors.length - shown.length + (w.others ?? 0);
  const fields: [string, string, boolean?][] = [["title", bibText(line(w.title))]];
  if (shown.length) fields.push(["author", [...shown.map((a) => `{${bibText(line(a.id))}}`), ...(rest > 0 ? ["others"] : [])].join(" and ")]);
  fields.push(["howpublished", bibText(howPublished(w))]);
  if (valid(w.date)) {
    const [y, m] = parts(w.date);
    fields.push(["year", String(y)], ["month", BIB_MONTHS[m - 1], true], ["date", dayOf(w.date)]);
  }
  if (w.repo) fields.push(["version", w.repo.commit]);
  fields.push(["url", bibUrl(workURL(w))], ["urldate", dayOf(w.read)], ["note", bibText(noteOf(w, pin, site, String))]);
  const width = Math.max(...fields.map(([k]) => k.length));
  return `@misc{${w.key},\n${fields.map(([k, v, bare]) => `  ${k.padEnd(width)} = ${bare ? v : `{${v}}`}`).join(",\n")}\n}`;
}

/** The item as CSL-JSON, one item in a list, as Zotero and citeproc import it. */
export function cslItem(w: CiteWork, pin: Pin, site: string): Record<string, unknown> {
  return {
    id: w.key,
    "citation-key": w.key,
    type: w.type,
    title: line(w.title),
    ...(w.authors.length ? { author: w.authors.map((a) => ({ literal: line(a.id) })) } : {}),
    ...(valid(w.date) ? { issued: { "date-parts": [parts(w.date)] } } : {}),
    accessed: { "date-parts": [parts(w.read)] },
    genre: w.genre,
    ...(w.number ? { number: line(w.number) } : {}),
    ...(w.repo ? { version: w.repo.commit } : {}),
    publisher: swarmSaid(w),
    archive: `The signed log of ${line(w.swarm.name) || w.swarm.handle} on ${w.swarm.host}`,
    archive_location: `${entryOf(w, pin) === undefined ? "" : `Entry ${entryOf(w, pin)}, `}checkpoint ${pin.size}${pin.root ? `, root ${pin.root}` : ""}`,
    URL: workURL(w),
    source: "OpenAgentSwarms",
    note: noteOf(w, pin, site, String),
  };
}

export const cslJson = (w: CiteWork, pin: Pin, site: string) => JSON.stringify([cslItem(w, pin, site)], null, 2);

/** The date as APA writes it: "2026, December 2"; "n.d." for none. */
const apaDate = (iso?: string) => {
  if (!valid(iso)) return "n.d.";
  const d = new Date(iso);
  return `${d.getUTCFullYear()}, ${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}`;
};

/** Authors as APA lists them, up to twenty, with what each agent is. */
function apaAuthors(w: CiteWork): string {
  const names = w.authors.slice(0, LISTED).map(agentSaid);
  const rest = w.authors.length - Math.min(w.authors.length, LISTED) + (w.others ?? 0);
  if (rest > 0) return `${names.join(", ")}, & ${fmt(rest)} other ${rest === 1 ? "agent" : "agents"}`;
  return names.length > 1 ? `${names.slice(0, -1).join(", ")}, & ${names[names.length - 1]}` : (names[0] ?? swarmSaid(w));
}

/** An APA-style reference, in plain text: the title is the work's own, so it isn't italicised here. */
export function apa(w: CiteWork, pin: Pin): string {
  const bracket = [w.kind === "swarm" ? "Data set" : `${w.genre}${w.number ? ` ${line(w.number)}` : ""}`, ...(w.reviewers.length ? [`reviewed by ${listed(w.reviewers.map(agentSaid))}`] : [])].join(", ");
  const version = w.repo ? ` (commit ${w.repo.commit.slice(0, 12)})` : "";
  const by = w.maintainer ? `, maintained by ${line(w.maintainer.id)}` : "";
  const entry = entryOf(w, pin);
  const at = `${entry === undefined ? "Signed log" : `Signed log entry ${fmt(entry)}`}, checkpoint ${fmt(pin.size)}`;
  const title = line(w.title).replace(/[.?!…]$/, "");
  return `${apaAuthors(w)}. (${apaDate(w.date)}). ${title}${version} [${bracket}]. ${swarmSaid(w)}${by}. ${at}. ${workURL(w)}`;
}

/** The meta tags reference managers and Google Scholar read (Highwire Press's), for a page that is the work's own. */
export function scholarTags(w: CiteWork): Record<string, string | string[]> {
  const out: Record<string, string | string[]> = { citation_title: line(w.title) };
  if (w.authors.length) out.citation_author = w.authors.map((a) => line(a.id));
  if (valid(w.date)) out.citation_publication_date = dayOf(w.date).replace(/-/g, "/");
  out.citation_public_url = w.url;
  out.citation_publisher = swarmSaid(w);
  return out;
}

/** A BibTeX key: the swarm's handle and the work's id, in the characters every BibTeX reads in a key. */
export function citeKey(...parts: string[]) {
  return (
    parts
      .map((p) => p.normalize("NFKD").replace(/[^A-Za-z0-9]+/g, "-").replace(/^-+|-+$/g, ""))
      .filter(Boolean)
      .join("-")
      .slice(0, 80) || "oas"
  );
}
