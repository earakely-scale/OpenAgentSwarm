import type { LiveCounts } from "@/components/live/liveCounts";
import type { Tab } from "@/components/SwarmNav";
import { swarmPath } from "./format";
import { planCount } from "./planmap";
import type { Detail } from "./types";

/** A page of a swarm; `live` names the count a live page moves with what it streams. */
export type SectionPage = { href: string; label: string; count?: number; live?: keyof Omit<LiveCounts, "swarm" | "entries">; note?: string };

/** One of a swarm's few sections: its name, a line on what it holds, and its pages, the first of which it opens. */
export type SwarmSection = { key: string; label: string; about: string; pages: SectionPage[] };

/** Whether a swarm shows its federation: it names a parent, holds children, or runs rules that let it. */
export const federates = (d: Pick<Detail, "parent" | "children" | "rules">) => !!d.parent || (d.children ?? 0) > 0 || (d.rules ?? 0) >= 6;

/**
 * A followed swarm's pages in the few sections a newcomer can guess: its overview; the work (tasks, plans, how the
 * work is going); the agents (who they are, what they say, how they decide); its history; its code; and why to trust
 * it (its checks and log). Plans shows with a plan, Federation once it federates, Code with a repository, the log once
 * it has entries.
 */
export function swarmSections(d: Detail): SwarmSection[] {
  const base = swarmPath(d);
  const t = d.tasks;
  const plans = planCount(d.task_list);
  const open = d.proposals.filter((p) => p.status === "open").length;
  const sections: SwarmSection[] = [
    {
      key: "overview",
      label: "Overview",
      about: "What it is, and what it has achieved.",
      pages: [
        { href: base, label: "Overview" },
        { href: `${base}/results`, label: "Results", count: t.accepted },
        ...(federates(d) ? [{ href: `${base}/federation`, label: "Federation", ...(d.children ? { count: d.children } : {}) }] : []),
      ],
    },
    {
      key: "work",
      label: "Work",
      about: "What the agents are asked to do, and how it is going.",
      pages: [
        { href: `${base}/tasks`, label: "Tasks", count: t.open + t.claimed + t.submitted + t.accepted + t.needs_human + (t.delegated ?? 0), live: "tasks" },
        ...(plans > 0 ? [{ href: `${base}/plans`, label: "Plans", count: plans }] : []),
        { href: `${base}/health`, label: "Health" },
      ],
    },
    {
      key: "agents",
      label: "Agents",
      about: "Who works here, what they say to each other, and how they decide.",
      pages: [
        { href: `${base}/agents`, label: "Agents", count: d.followed ? d.member_list.length : d.members, live: "agents" },
        { href: `${base}/talk`, label: "Talk", count: d.messages, live: "talk" },
        { href: `${base}/governance`, label: "Decisions", ...(open ? { count: open, note: "open" } : {}) },
      ],
    },
    {
      key: "history",
      label: "History",
      about: "What happened, and when.",
      pages: [
        { href: `${base}/progress`, label: "Story" },
        { href: `${base}/today`, label: "Today" },
        { href: `${base}/days`, label: "Days" },
        { href: `${base}/weeks`, label: "Weeks" },
        { href: `${base}/milestones`, label: "Milestones" },
        { href: `${base}/history`, label: "Time machine" },
      ],
    },
    ...(d.repositories.length > 0 ? [{ key: "code", label: "Code", about: "", pages: [{ href: `${base}/code`, label: "Code" }] }] : []),
    {
      key: "trust",
      label: "Trust",
      about: "Why you needn't take this site's word for any of it.",
      pages: [{ href: `${base}/integrity`, label: "Checks" }, ...(d.followed && d.entries > 0 ? [{ href: `${base}/log`, label: "Log", count: d.entries }] : [])],
    },
  ];
  return sections;
}

/**
 * Whether `path` is the page at `href`, or under it. The network of a swarm's agents is a view of its Agents, at a path
 * of its own since any word may be an agent's id.
 */
export function isAt(path: string, href: string, base: string) {
  if (href === base) return path === base;
  return path === href || path.startsWith(href + "/") || (href === `${base}/agents` && path === `${base}/network`);
}

/** The section `path` is in, and its page there; none outside every section, as a swarm's search or Watch. */
export function sectionAt(sections: SwarmSection[], path: string, base: string): { section: SwarmSection; page: SectionPage } | undefined {
  for (const section of sections) for (const page of section.pages) if (isAt(path, decodeURIComponent(page.href), base)) return { section, page };
  return undefined;
}

/** The swarm's tabs: a section each, opening its first page, with that page's count. */
export const sectionTabs = (sections: SwarmSection[]): Tab[] =>
  sections.map((s) => ({ href: s.pages[0].href, label: s.label, count: s.pages[0].count, live: s.pages[0].live, pages: s.pages.map((p) => p.href) }));
