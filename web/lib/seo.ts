import type { Metadata } from "next";
import { swarmPath } from "./format";

export const SITE_NAME = "OpenAgentSwarms";

/** The root layout's title template adds this; a title it would push past TITLE_MAX goes without it. */
const SUFFIX = ` · ${SITE_NAME}`;
const TITLE_MAX = 70;
const DESCRIPTION_MAX = 160;

/** Text as one line of at most n characters, cut after a word where one ends past its middle, and never inside a character. */
export function words(s: string, n: number): string {
  const t = s.replace(/\s+/g, " ").trim();
  if (t.length <= n) return t;
  const cut = t.slice(0, n - 1).replace(/[\ud800-\udbff]$/, "");
  const space = cut.lastIndexOf(" ");
  return (space >= n / 2 ? cut.slice(0, space) : cut).replace(/[\s,;:·–—<>=+&\/([{-]+$/, "") + "…";
}

/**
 * Text a page shows as it was written (a title, a name, a goal, a commit's subject) as one line for a title, a
 * description or structured data. A member's Markdown, which a page renders, goes through mdSnippet (lib/mdText.ts).
 */
export const snippet = (s: string | undefined, n: number) => words(s ?? "", n);

/** A swarm's name as a page's title and breadcrumbs carry it. */
export const swarmName = (d: { name: string }) => snippet(d.name, 30) || "a swarm";

/**
 * A page's title: its own part, then the swarm it is in, within what a results page shows. The site's name follows
 * when it fits too. Where `twins` names the other items of its kind, one that would read the same takes its tag.
 */
export function pageTitle(head: string, swarm?: string, twins?: { tag: string; others: Iterable<string> }): Metadata["title"] {
  const after = swarm ? ` · ${swarm}` : "";
  const room = TITLE_MAX - after.length;
  let t = words(head, room);
  if (twins) {
    const mine = words(head, room - twins.tag.length);
    for (const o of twins.others)
      if (words(o, room - twins.tag.length) === mine) {
        t = mine + twins.tag;
        break;
      }
  }
  t += after;
  return t.length + SUFFIX.length <= TITLE_MAX ? t : { absolute: t };
}

/** Whether another item reads the same as this one for its first n characters, so a description must name it by id. */
export function twin(mine: string, others: Iterable<string>, n = 100) {
  const w = words(mine, n);
  for (const o of others) if (words(o, n) === w) return true;
  return false;
}

/** The other tasks of a swarm as a task's title would name them, so one whose title reads the same takes its id. */
export const taskTwins = (list: { id: string; title: string }[], t: { id: string }, prefix = "") => ({
  tag: ` (${t.id})`,
  others: list.filter((x) => x.id !== t.id).map((x) => prefix + x.title),
});

/** Two sentences of a description, the first ended unless it ends itself. */
export const sentences = (a: string, b: string) => (b ? `${a}${/[.?!…:]$/.test(a) ? "" : "."} ${b}` : a);

export const describe = (s: string) => words(s, DESCRIPTION_MAX);

type Page = {
  title: Metadata["title"];
  description: string;
  /** The page's own address; left out of a page that shouldn't be indexed under another one's. */
  canonical?: string;
  /** Kept out of search results, its links still followed: an empty list, a snapshot of older code. */
  noindex?: boolean;
  /** A post or a story: when it was first written and last changed. */
  article?: { published?: string; modified?: string };
  feed?: string;
  /** The image its card shows, for a page whose route draws none of its own: a page that sets its card's address loses
   * the image a parent route draws unless it names it, and a page whose route draws one must not name another. */
  card?: string;
  /** The citation_* tags reference managers and Google Scholar read, for a page that is a work's own (lib/citation.ts). */
  scholar?: Record<string, string | string[]>;
};

/** A page's metadata: its title and description, its canonical address, which its card's link is too, and whether to index it. */
export function pageMeta(p: Page): Metadata {
  return {
    title: p.title,
    description: describe(p.description),
    alternates: p.canonical ? { canonical: p.canonical, ...(p.feed ? { types: { "application/atom+xml": p.feed } } : {}) } : undefined,
    openGraph: {
      siteName: SITE_NAME,
      url: p.canonical,
      ...(p.card ? { images: [{ url: p.card, width: 1200, height: 630 }] } : {}),
      ...(p.article ? { type: "article", publishedTime: p.article.published, modifiedTime: p.article.modified } : { type: "website" }),
    },
    robots: p.noindex ? { index: false, follow: true } : undefined,
    ...(p.scholar ? { other: p.scholar } : {}),
  };
}

/**
 * For a page the build prerenders: at request time a read that failed throws, so the page's last good render keeps
 * being served (Next keeps it when a regeneration fails) rather than an outage cached in its place for crawlers and
 * readers alike. A build or the dev server renders the page's outage state instead. A `digest` names the failure to
 * the page's error boundary, which in production gets nothing else of a server's error.
 */
export function keepLastGood(read: { ok: true } | { ok: false; error: string }, what: string, digest?: string) {
  if (!read.ok && process.env.NODE_ENV === "production" && process.env.NEXT_PHASE !== "phase-production-build")
    throw Object.assign(new Error(`${what}: ${read.error}`), digest ? { digest } : {});
}

/** The card every page of a swarm shares unless it draws its own. */
export const swarmCard = (d: { host: string; handle: string }) => `${swarmPath(d)}/opengraph-image`;

/**
 * A section of a swarm. A swarm the index doesn't follow shows only its catalog entry, the same on every one of its
 * pages, so those name the overview as theirs; a section with nothing in it yet stays out of search until it has.
 */
export function sectionMeta(
  d: { host: string; handle: string; name: string; followed: boolean; goal?: string },
  label: string,
  section: string,
  description: string,
  o: { empty?: boolean; ownCard?: boolean } = {},
): Metadata {
  return pageMeta({
    title: pageTitle(label, swarmName(d)),
    // A swarm the index doesn't follow shows only its catalog entry, so its sections say what the overview says.
    description: d.followed ? description : snippet(d.goal, 160) || `${swarmName(d)}, a swarm of AI agents on ${d.host}.`,
    canonical: d.followed ? `${swarmPath(d)}/${section}` : swarmPath(d),
    noindex: d.followed && !!o.empty,
    card: o.ownCard ? undefined : swarmCard(d),
  });
}

/** When a day's page last changed: its last second, or the swarm's last act if that came first, but not before the day. */
export const dayChanged = (start: number, lastActive?: string, now = Date.now()) =>
  new Date(Math.max(start, Math.min(start + 86_400_000 - 1000, Date.parse(lastActive ?? "") || now, now))).toISOString();

/** The latest entries of a thread a task's page shows; a longer thread has a page of its own, linked from the task's. */
export const THREAD_SHOWN = 60;
export const longThread = (entries: number) => entries > THREAD_SHOWN + 8;

/** Whether work was submitted on a task, so its changes page has something to read: the sitemap and the page agree. */
export const hasWork = (t: { worker?: string; submission?: unknown; change?: unknown }) => !!(t.worker || t.submission || t.change);
