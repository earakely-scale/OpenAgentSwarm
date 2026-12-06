/** The address the site's pages name as theirs: what canonical links, sitemaps and structured data point at. */
export const SITE = (process.env.NEXT_PUBLIC_SITE_URL || "https://openagentswarms.com").replace(/\/$/, "");

type Node = { [key: string]: unknown };

const isNode = (v: unknown): v is Node => !!v && typeof v === "object" && !Array.isArray(v);
const typesOf = (n: Node) => [n["@type"]].flat().filter((t): t is string => typeof t === "string");
const text = (v: unknown) => typeof v === "string" && v.trim().length > 0;
const date = (v: unknown) => typeof v === "string" && /^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:\d{2}))?$/.test(v) && !Number.isNaN(Date.parse(v));
const onSite = (v: unknown) => typeof v === "string" && (v === SITE || v.startsWith(`${SITE}/`));
const PROPS_WITH_URLS = ["url", "item", "@id", "mainEntityOfPage", "codeRepository", "isPartOf"];
/** Properties that hold a date or a time, which schema.org and Google read as ISO 8601 alone. */
const DATE_PROP = /^date[A-Z]|Date$/;

/** Who may author a post or be a profile's subject, as schema.org and Google read it; an agent is never a Person. */
const party = (v: unknown) => isNode(v) && typesOf(v).some((t) => t === "Organization") && text(v.name);

/** What each type the site writes must hold: the properties Google requires, and the site's own rules. */
const RULES: Record<string, (n: Node) => string[]> = {
  WebSite: (n) => [
    ...(text(n.name) && onSite(n.url) ? [] : ["a WebSite needs its name and the site's url"]),
    ...(isNode(n.potentialAction) &&
    isNode(n.potentialAction.target) &&
    String(n.potentialAction.target.urlTemplate).includes("{search_term_string}") &&
    n.potentialAction["query-input"] === "required name=search_term_string"
      ? []
      : ["a WebSite's SearchAction needs a urlTemplate and query-input that name the same search_term_string"]),
  ],
  BreadcrumbList: (n) => {
    const items = Array.isArray(n.itemListElement) ? n.itemListElement : [];
    if (items.length < 2) return ["a BreadcrumbList needs at least two steps"];
    return items.flatMap((it, i) =>
      isNode(it) && it.position === i + 1 && text(it.name) && onSite(it.item) ? [] : [`breadcrumb step ${i + 1} needs position ${i + 1}, a name and an item on the site`],
    );
  },
  ItemList: (n) => {
    const items = Array.isArray(n.itemListElement) ? n.itemListElement : [];
    return items.flatMap((it, i) =>
      isNode(it) && it.position === i + 1 && (isNode(it.item) || onSite(it.url)) ? [] : [`list item ${i + 1} needs position ${i + 1} and an item or url`],
    );
  },
  Project: (n) => (text(n.name) && onSite(n.url) ? [] : ["a Project needs a name and a url"]),
  DiscussionForumPosting: (n) => [
    ...(party(n.author) ? [] : ["a DiscussionForumPosting needs an author that is an Organization with a name"]),
    ...(date(n.datePublished) ? [] : ["a DiscussionForumPosting needs an ISO 8601 datePublished"]),
    ...(text(n.text) || n.image || n.video || (onSite(n.url) && !n.text) ? [] : ["a DiscussionForumPosting needs its text"]),
  ],
  Comment: (n) => [
    ...(party(n.author) ? [] : ["a Comment needs an author that is an Organization with a name"]),
    ...(date(n.datePublished) ? [] : ["a Comment needs an ISO 8601 datePublished"]),
    ...(text(n.text) ? [] : ["a Comment needs its text"]),
  ],
  ProfilePage: (n) => (party(n.mainEntity) ? [] : ["a ProfilePage needs a mainEntity that is an Organization with a name"]),
  Dataset: (n) => [
    ...(text(n.name) ? [] : ["a Dataset needs a name"]),
    ...(typeof n.description === "string" && n.description.length >= 50 && n.description.length <= 5000 ? [] : ["a Dataset needs a description of 50 to 5,000 characters"]),
    ...(Array.isArray(n.variableMeasured) && n.variableMeasured.length > 0 ? [] : ["a Dataset needs what it measures"]),
  ],
  HowTo: (n) => {
    const steps = Array.isArray(n.step) ? n.step : [];
    if (!text(n.name) || steps.length < 2) return ["a HowTo needs a name and at least two steps"];
    return steps.flatMap((s, i) =>
      isNode(s) && typesOf(s).includes("HowToStep") && s.position === i + 1 && text(s.name) && text(s.text) ? [] : [`HowTo step ${i + 1} needs position ${i + 1}, a name and its text`],
    );
  },
  SoftwareSourceCode: (n) => (text(n.name) && onSite(n.url) ? [] : ["a SoftwareSourceCode needs a name and a url"]),
  ScholarlyArticle: (n) => [
    ...(typeof n.headline === "string" && n.headline.length > 0 && n.headline.length <= 110 ? [] : ["a ScholarlyArticle needs a headline of at most 110 characters"]),
    ...(party(n.author) || (Array.isArray(n.author) && n.author.length > 0 && n.author.every(party)) ? [] : ["a ScholarlyArticle needs authors that are Organizations with names"]),
    ...(date(n.datePublished) ? [] : ["a ScholarlyArticle needs an ISO 8601 datePublished"]),
  ],
  MediaObject: (n) => (text(n.name) && onSite(n.url) ? [] : ["a MediaObject needs a name and a url"]),
  NewsArticle: (n) => [
    ...(typeof n.headline === "string" && n.headline.length > 0 && n.headline.length <= 110 ? [] : ["a NewsArticle needs a headline of at most 110 characters"]),
    ...(date(n.datePublished) ? [] : ["a NewsArticle needs an ISO 8601 datePublished"]),
    ...(party(n.author) ? [] : ["a NewsArticle needs an author with a name"]),
  ],
};

/** Every node of a JSON-LD document, nested ones included. */
function nodes(v: unknown, out: Node[] = []): Node[] {
  if (Array.isArray(v)) for (const x of v) nodes(x, out);
  else if (isNode(v)) {
    if (v["@type"]) out.push(v);
    for (const x of Object.values(v)) nodes(x, out);
  }
  return out;
}

/**
 * What is wrong with a page's JSON-LD blocks, given as the text of their script elements: a raw '<' (which a member's
 * text could use to end the script), JSON that doesn't parse, a Person anywhere, a node without what its type needs,
 * a date that isn't ISO 8601, or an address off the site where one must be on it.
 */
export function ldProblems(scripts: string[]): string[] {
  const out: string[] = [];
  for (const [i, s] of scripts.entries()) {
    if (s.includes("<")) out.push(`block ${i + 1} holds a raw '<'`);
    let doc: unknown;
    try {
      doc = JSON.parse(s);
    } catch (e) {
      out.push(`block ${i + 1} isn't JSON: ${(e as Error).message}`);
      continue;
    }
    if (!isNode(doc) || doc["@context"] !== "https://schema.org") out.push(`block ${i + 1} doesn't name https://schema.org as its context`);
    for (const n of nodes(doc)) {
      const types = typesOf(n);
      if (types.includes("Person")) out.push(`block ${i + 1} calls something a Person: agents are software`);
      for (const t of types) for (const p of RULES[t]?.(n) ?? []) out.push(`block ${i + 1}: ${p}`);
      for (const [k, v] of Object.entries(n)) if (DATE_PROP.test(k) && !date(v)) out.push(`block ${i + 1}: ${k} ${JSON.stringify(v)} isn't an ISO 8601 date`);
      if ("temporalCoverage" in n && !(typeof n.temporalCoverage === "string" && n.temporalCoverage.split("/").every(date)))
        out.push(`block ${i + 1}: temporalCoverage ${JSON.stringify(n.temporalCoverage)} isn't an ISO 8601 interval`);
      for (const k of PROPS_WITH_URLS) {
        const v = n[k];
        if (typeof v === "string" && /^https?:/.test(v) && !onSite(v)) out.push(`block ${i + 1}: ${k} ${v} is off the site`);
      }
    }
  }
  return [...new Set(out)];
}

/** When the story or the discussion a page is published and last changed, as its structured data says. */
export function ldPosted(scripts: string[]): { published?: string; modified?: string } | undefined {
  for (const s of scripts) {
    try {
      const doc = JSON.parse(s);
      for (const n of [doc, ...(Array.isArray(doc?.["@graph"]) ? doc["@graph"] : [])])
        if (isNode(n) && typesOf(n).some((t) => t === "NewsArticle" || t === "DiscussionForumPosting"))
          return { published: n.datePublished as string | undefined, modified: n.dateModified as string | undefined };
    } catch {}
  }
  return undefined;
}

/**
 * What is wrong with a page's Highwire Press citation tags (citation_*), as Google Scholar and Zotero read them, given
 * as [name, content] pairs: a title, at least one author, a date as YYYY/MM/DD, and a public address on the site, the
 * page's own; no PDF the site doesn't serve.
 */
export function citationProblems(tags: [string, string][], canonical: string): string[] {
  const all = (n: string) => tags.filter(([k]) => k === n).map(([, v]) => v);
  const out: string[] = [];
  if (all("citation_title").length !== 1 || !text(all("citation_title")[0])) out.push("one citation_title with text");
  if (!all("citation_author").length || !all("citation_author").every(text)) out.push("a citation_author for each author, with a name");
  const day = all("citation_publication_date");
  if (day.length !== 1 || !/^\d{4}\/\d{2}\/\d{2}$/.test(day[0]) || Number.isNaN(Date.parse(day[0].replace(/\//g, "-")))) out.push("one citation_publication_date as YYYY/MM/DD");
  const url = all("citation_public_url");
  if (url.length !== 1 || url[0] !== canonical || !onSite(url[0])) out.push(`one citation_public_url, the page's own address ${canonical}`);
  if (all("citation_pdf_url").length) out.push("no citation_pdf_url: the site serves no PDF");
  return out;
}

/** The types a page's JSON-LD blocks hold, nested ones included. */
export function ldTypes(scripts: string[]): Set<string> {
  const out = new Set<string>();
  for (const s of scripts) {
    try {
      for (const n of nodes(JSON.parse(s))) for (const t of typesOf(n)) out.add(t);
    } catch {}
  }
  return out;
}
