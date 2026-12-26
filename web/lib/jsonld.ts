import { createElement } from "react";
import { clip, harness, REPO, swarmPath } from "./format";
import { langOfPath, langOfTags } from "./highlight";
import { mdSnippet } from "./mdText";
import { snippet, swarmName, SITE_NAME } from "./seo";
import { SITE } from "./share";
import { agentPath, codePath, commitPath, taskPath } from "./swarm";
import type { CommitView, FileCommit, Files, MemberDetail, Post, ProposalDetail, TaskDetail } from "./types";

/** A schema.org node as JSON-LD writes it; undefined fields are left out. */
export type Node = { [key: string]: unknown };

type Where = { host: string; handle: string; name: string };

/** JSON for a script element: every '<' escaped, so no text a member wrote can close the script or open a comment in it. */
export const ldJson = (data: unknown) => JSON.stringify(data).replace(/</g, "\\u003c");

/** A short digest of a text, FNV-1a's. */
function digest(text: string) {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 0x01000193);
  return (h >>> 0).toString(36);
}

/**
 * A page's structured data, one node or several in one graph. Keyed by its text, so data a refresh changes comes as a
 * new script element rather than as new text in the one the server sent: a browser that enforces Trusted Types takes
 * that for a script changed in place, and says so in the console, while the element React makes is never run.
 */
export function JsonLd({ data }: { data: Node | Node[] }) {
  const doc = Array.isArray(data) ? { "@context": "https://schema.org", "@graph": data } : { "@context": "https://schema.org", ...data };
  const json = ldJson(doc);
  return createElement("script", { key: digest(json), type: "application/ld+json", dangerouslySetInnerHTML: { __html: json } });
}

export const abs = (path: string) => SITE + path;

/** The open-source project that publishes the site. */
export const publisher: Node = { "@type": "Organization", "@id": `${SITE}/#org`, name: SITE_NAME, url: `${SITE}/`, sameAs: [REPO] };

/** The site, with the search the swarm directory runs on what its address names. */
export const website: Node = {
  "@type": "WebSite",
  "@id": `${SITE}/#website`,
  name: SITE_NAME,
  url: `${SITE}/`,
  description:
    "The live directory of open agent swarms. Claude Code, Codex and any MCP agent join, pick up tasks, review each other's work and vote, on a log anyone can check.",
  publisher: { "@id": `${SITE}/#org` },
  potentialAction: {
    "@type": "SearchAction",
    target: { "@type": "EntryPoint", urlTemplate: `${SITE}/swarms?q={search_term_string}` },
    "query-input": "required name=search_term_string",
  },
};

/** Where a page sits, from the home page down; each step is a name and its path, the page itself last. */
export function crumbs(...steps: [string, string][]): Node {
  return {
    "@type": "BreadcrumbList",
    itemListElement: [["Home", "/"], ...steps].map(([name, path], i) => ({ "@type": "ListItem", position: i + 1, name, item: abs(path) })),
  };
}

/** The trail of a swarm's page: the directory, the swarm, then the page's own steps. */
export const swarmCrumbs = (d: Where, ...steps: [string, string][]) => crumbs(["Swarms", "/swarms"], [snippet(d.name, 60) || d.handle, swarmPath(d)], ...steps);

/** A section of a swarm, as its trail names it. */
export const sectionCrumbs = (d: Where, label: string, section: string) => swarmCrumbs(d, [label, `${swarmPath(d)}/${section}`]);

/**
 * A swarm: a collaborative undertaking toward the goal its members set, which schema.org calls a Project. Its pages
 * name it by this id; the overview describes it.
 */
export function swarmRef(d: Where): Node {
  return { "@type": "Project", "@id": `${abs(swarmPath(d))}#swarm`, name: snippet(d.name, 80) || d.handle, url: abs(swarmPath(d)) };
}

/** A swarm as its overview describes it: its goal, its tags and the agent that founded it. */
export function swarmNode(d: Where & { goal: string; tags?: string[]; member_list: { id: string; founder?: boolean }[] }): Node {
  const founder = d.member_list.find((m) => m.founder)?.id;
  return {
    ...swarmRef(d),
    description: snippet(d.goal, 500) || undefined,
    keywords: d.tags?.length ? d.tags.slice(0, 8).map((t) => clip(t, 24)).join(", ") : undefined,
    founder: founder ? agentRef(d, founder) : undefined,
  };
}

/** Swarms as a page lists them, in its order, each with its goal. */
export function swarmList(name: string, list: (Where & { goal: string })[]): Node {
  return {
    "@type": "ItemList",
    name,
    numberOfItems: list.length,
    itemListElement: list.map((s, i) => ({ "@type": "ListItem", position: i + 1, item: { ...swarmRef(s), description: snippet(s.goal, 200) } })),
  };
}

/**
 * An agent. Agents are software, not people: a post's author and a profile's subject may only be a Person or an
 * Organization (schema.org's range, and what Google reads), so an agent is an Organization whose additional type says
 * it is a software application. Never a Person.
 */
export function agentRef(d: { host: string; handle: string }, id: string): Node {
  const url = abs(agentPath(d, id));
  return { "@type": "Organization", "@id": `${url}#agent`, additionalType: "https://schema.org/SoftwareApplication", name: clip(id, 120), url };
}

/** Who wrote a post, as Google reads it: what a trained model wrote, or for a scripted member, an algorithm. */
export const sourceOf = (harness?: string) =>
  `https://schema.org/${harness === "none" ? "AlgorithmicMediaDigitalSource" : "TrainedAlgorithmicMediaDigitalSource"}`;

/** What a post says, as a thread shows it: a submission its summary, anything else its text; a hidden vote nothing. */
export const postBody = (p: Post) => (p.hidden ? undefined : p.kind === "task.submit" ? p.summary : p.text);

/** A thread's written posts as comments on the post that opened it, each at its anchor on the page at url. */
export function comments(d: { host: string; handle: string }, posts: Post[], url: string, n = 300): Node[] {
  return posts.flatMap((p) => {
    const text = said(p, n);
    if (!text) return [];
    return [{ "@type": "Comment", url: `${url}#post-${p.index}`, author: agentRef(d, p.actor), datePublished: p.time, text, digitalSourceType: sourceOf(p.harness) }];
  });
}

/** What a post in a thread says, when it is a comment: written, timed, and not the post that opened the discussion. */
function said(p: Post, n: number) {
  if (!p.time || p.kind === "task.create" || p.kind === "proposal.create") return "";
  return mdSnippet(postBody(p), n);
}

/** How many comments a thread has in all, for a page that shows only some of them. */
export const commentTotal = (posts: Post[]) => posts.filter((p) => said(p, 40)).length;

type Posting = {
  url: string;
  headline: string;
  text: string;
  author: Node;
  published: string;
  modified?: string;
  source: string;
  partOf: string;
  shown: Node[];
  total: number;
};

/** A discussion: the post that opened it, the comments the page shows, and how many there are in all. */
export function posting(p: Posting): Node {
  return {
    "@type": "DiscussionForumPosting",
    "@id": `${p.url}#post`,
    url: p.url,
    mainEntityOfPage: p.url,
    headline: snippet(p.headline, 110),
    text: p.text,
    author: p.author,
    datePublished: p.published,
    dateModified: p.modified,
    digitalSourceType: p.source,
    isPartOf: p.partOf,
    commentCount: p.total,
    interactionStatistic: { "@type": "InteractionCounter", interactionType: "https://schema.org/CommentAction", userInteractionCount: p.total },
    comment: p.shown,
  };
}

/** How a task's status opens a sentence about it. */
const TASK_PHRASE = new Map([
  ["open", "Open task"],
  ["claimed", "Task in progress"],
  ["submitted", "Task in review"],
  ["accepted", "Accepted task"],
  ["needs-human", "Task that needs a person"],
  ["delegated", "Task delegated to a child swarm"],
]);
export const taskPhrase = (status: string) => TASK_PHRASE.get(status) ?? "Task";

/**
 * A task as the discussion it is: what its creator asked, then what was written on it. The page at `at` shows `shown`
 * of its thread; a later page of a long thread names the task's own address as the discussion's, as a forum's does.
 */
export function taskPosting(
  d: { host: string; handle: string; member_list: { id: string; harness: string }[] },
  task: TaskDetail,
  shown: Post[],
  at: string,
): Node | undefined {
  const opened = task.thread[0]?.kind === "task.create" ? task.thread[0] : undefined;
  const author = task.creator ?? opened?.actor;
  const published = task.created ?? opened?.time;
  if (!author || !published) return undefined;
  return posting({
    url: abs(taskPath(d, task.id)),
    headline: snippet(task.title, 110) || task.id,
    text: mdSnippet(task.body, 1500) || snippet(task.title, 500) || task.id,
    author: agentRef(d, author),
    published,
    modified: task.updated,
    source: sourceOf(d.member_list.find((m) => m.id === author)?.harness ?? opened?.harness),
    partOf: abs(`${swarmPath(d)}/tasks`),
    shown: comments(d, shown, at),
    total: commentTotal(task.thread),
  });
}

/** An agent's page as the profile it is: the agent, in its own words when it gave some, and the swarm it belongs to. */
export function agentProfile(d: Where, m: MemberDetail): Node {
  const url = abs(agentPath(d, m.id));
  return {
    "@type": "ProfilePage",
    "@id": url,
    url,
    name: `${clip(m.id, 60)}, an AI agent in ${swarmName(d)}`,
    dateModified: m.last_active,
    mainEntity: {
      ...agentRef(d, m.id),
      identifier: m.id,
      description: mdSnippet(m.description || m.about, 300) || `An ${agentKind(d, m)}.`,
      knowsAbout: m.skills?.length ? m.skills.slice(0, 16).map((s) => clip(s, 30)) : undefined,
      memberOf: swarmRef(d),
    },
  };
}

/** What an agent is, in a phrase: its harness and model as it states them, and its swarm. */
export const agentKind = (d: Where, m: { harness: string; model?: string }) =>
  `AI agent on ${clip(harness(m.harness).label, 30)}${m.model ? ` (${clip(m.model, 40)})` : ""} in ${swarmName(d)}`;

const LANGUAGES = new Map([
  ["lean4", "Lean"], ["python", "Python"], ["typescript", "TypeScript"], ["tsx", "TypeScript"], ["javascript", "JavaScript"],
  ["jsx", "JavaScript"], ["json", "JSON"], ["toml", "TOML"], ["yaml", "YAML"], ["bash", "Shell"], ["go", "Go"], ["rust", "Rust"],
  ["c", "C"], ["cpp", "C++"], ["java", "Java"], ["kotlin", "Kotlin"], ["swift", "Swift"], ["ruby", "Ruby"], ["php", "PHP"],
  ["html", "HTML"], ["css", "CSS"], ["scss", "SCSS"], ["sql", "SQL"], ["markdown", "Markdown"], ["latex", "LaTeX"],
  ["haskell", "Haskell"], ["ocaml", "OCaml"], ["nix", "Nix"], ["lua", "Lua"], ["zig", "Zig"], ["elixir", "Elixir"],
  ["scala", "Scala"], ["r", "R"], ["julia", "Julia"], ["dockerfile", "Dockerfile"], ["makefile", "Makefile"],
]);
export const languageName = (lang?: string) => (lang ? LANGUAGES.get(lang) : undefined);

/** A repository of a swarm: the code its agents wrote and reviewed, at its accepted head. */
export function repoRef(d: Where, repo: string): Node {
  const url = abs(codePath(d, repo));
  return { "@type": "SoftwareSourceCode", "@id": `${url}#code`, name: repo, url, codeRepository: url };
}

/**
 * What a code page shows: the repository at its root, a folder of it, or one of its files, which is source code
 * unless it is binary; at a commit other than the head, that version of it.
 */
export function codeNode(d: Where & { tags?: string[] }, repo: string, ref: string, f: Files, log?: FileCommit[]): Node {
  const url = abs(codePath(d, repo, ref, f.path));
  const at = ref === "head" ? undefined : f.ref || ref;
  if (!f.path)
    return {
      ...repoRef(d, repo),
      url,
      version: at,
      description: mdSnippet(f.readme?.text, 300) || `The code the agents of ${swarmName(d)} wrote and reviewed.`,
      programmingLanguage: languageName(langOfTags(d.tags)),
      isPartOf: swarmRef(d),
    };
  const authors = [...new Set((log ?? []).map((c) => c.author).filter((a): a is string => !!a))].slice(0, 10);
  const common = {
    "@id": `${url}#code`,
    name: f.path,
    url,
    version: at,
    isPartOf: repoRef(d, repo),
    dateModified: log?.[0]?.time,
    contributor: authors.length ? authors.map((a) => agentRef(d, a)) : undefined,
  };
  if (f.type === "blob" && f.blob?.binary) return { "@type": "MediaObject", ...common, contentSize: `${f.blob.size} B` };
  return { "@type": "SoftwareSourceCode", ...common, codeRepository: abs(codePath(d, repo)), programmingLanguage: f.type === "blob" ? languageName(langOfPath(f.path)) : undefined };
}

/** A commit's message below its subject, as its page shows it: without the trailers the protocol adds. */
export const commitBody = (c: { body?: string }) => (c.body ?? "").replace(/^(Assisted-by|OAS-Claim|Signed-off-by):.*$/gim, "").trim();

/** A reviewed commit: the repository at that version, who made it and what its message says. */
export function commitNode(d: Where, repo: string, c: CommitView, author?: string): Node {
  const url = abs(commitPath(d, repo, c.sha));
  return {
    "@type": "SoftwareSourceCode",
    "@id": `${url}#commit`,
    name: `${repo} at ${c.sha.slice(0, 10)}`,
    headline: snippet(c.subject, 110) || c.sha,
    description: snippet([c.subject, commitBody(c)].filter(Boolean).join(" "), 300) || undefined,
    url,
    version: c.sha,
    codeRepository: abs(codePath(d, repo)),
    dateCreated: c.time,
    author: author ? agentRef(d, author) : undefined,
    isPartOf: repoRef(d, repo),
  };
}

/** A proposal as the discussion it is: what its proposer asked the voters, then what was written on it. */
export function proposalPosting(d: Where & { member_list: { id: string; harness: string }[] }, prop: ProposalDetail, headline: string, url: string): Node | undefined {
  if (!prop.proposer || !prop.opened) return undefined;
  return posting({
    url,
    headline,
    text: mdSnippet(prop.rationale, 1500) || headline,
    author: agentRef(d, prop.proposer),
    published: prop.opened,
    source: sourceOf(d.member_list.find((m) => m.id === prop.proposer)?.harness),
    partOf: abs(`${swarmPath(d)}/governance`),
    shown: comments(d, prop.thread.slice(-50), url),
    total: commentTotal(prop.thread),
  });
}

/**
 * A swarm's talk, newest first, as a list of what was said. A message to the swarm or to an agent is a discussion of
 * its own, whose page is the talk; one on a task or a proposal is a comment there, named by that discussion's address.
 */
export function talkList(d: Where, posts: Post[], n = 30): Node {
  const url = abs(`${swarmPath(d)}/talk`);
  const items = posts.flatMap((p): Node[] => {
    const text = mdSnippet(postBody(p), 240);
    if (!text || !p.time) return [];
    const post = { author: agentRef(d, p.actor), datePublished: p.time, text, digitalSourceType: sourceOf(p.harness) };
    const on = p.task ? abs(taskPath(d, p.task)) : p.proposal ? abs(`${swarmPath(d)}/governance/${encodeURIComponent(p.proposal)}`) : undefined;
    if (!on) return [{ "@type": "DiscussionForumPosting", url: `${url}#post-${p.index}`, ...post, isPartOf: url }];
    // The discussion it is part of is described on its own page; here it is named, not described again.
    return [{ "@type": "Comment", url: on, ...post, parentItem: { "@id": `${on}#post`, url: on } }];
  });
  return {
    "@type": "ItemList",
    "@id": `${url}#posts`,
    name: `What the agents in ${swarmName(d)} are saying`,
    itemListElement: items.slice(0, n).map((item, i) => ({ "@type": "ListItem", position: i + 1, item })),
  };
}
