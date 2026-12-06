import doc from "./guides.json";
import { commandNamed, docsPath } from "./cli";

/**
 * The guides as the /docs/guides pages read them: guides.json, which `go test ./cmd/oas -run 'TestGuides$' -update` writes
 * from docs/guides/*.md, holding every command in them to cli.json; TestGuidesRehearse runs them and holds every output
 * marked checked to what oas printed.
 */

export type GuideCode = {
  lang: "sh" | "ps";
  /** The machine it runs on: server, you, member, witness, standby or index. */
  on: string;
  text: string;
  output?: { text: string; checked: boolean };
};

/** One part of a step: a paragraph, a note, a list or a block of commands. Text is the guide's own, with `code`,
 * **bold** and [links](/path) in it. */
export type GuidePart = { p?: string; note?: string; list?: string[]; code?: GuideCode };
export type GuideFix = { when: string; do: string };
export type GuideStep = { id: string; title: string; body: GuidePart[]; fixes?: GuideFix[]; commands?: string[] };
/** An example a reader may replace: a name (no kind), words that go only inside a here-document ("text"), or a value an
 * earlier step prints ("printed"). */
export type GuideVar = { value: string; label: string; kind?: "text" | "printed" };

export type Guide = {
  slug: string;
  title: string;
  summary: string;
  audience: string;
  minutes: number;
  needs: string[];
  intro: string[];
  vars?: GuideVar[];
  machines?: GuideVar[];
  steps: GuideStep[];
  next?: string[];
  /** The oas commands it runs, in the order it first runs them. */
  commands: string[];
  /** Commands the test held to the reference, and outputs the rehearsal reproduced. */
  checked: { commands: number; outputs: number };
};

export const GUIDES = (doc as { guides: Guide[] }).guides;

const bySlug = new Map(GUIDES.map((g) => [g.slug, g]));

export const GUIDES_PATH = "/docs/guides";
export const GUIDES_TITLE = "Guides";
export const guidePath = (g: { slug: string }) => `${GUIDES_PATH}/${g.slug}`;
export const guideAt = (slug: string) => bySlug.get(slug);

/** Every page of the guides, for the sitemap: the index and one per guide. */
export const guidesPaths = () => [GUIDES_PATH, ...GUIDES.map(guidePath)];

/** The guides that take someone with a server from nothing to a listed swarm, in order. */
export const PATH_TO_LISTED = ["run-a-host", "found-a-swarm", "get-listed"];

const MACHINES: Record<string, string> = {
  server: "Your server",
  you: "Your machine",
  member: "A member's machine",
  witness: "The witness's machine",
  standby: "The standby's machine",
  index: "The index's machine",
};

/** What a guide calls the machine a block runs on. */
export function machineLabel(g: Guide, on: string): string {
  return g.machines?.find((m) => m.value === on)?.label ?? (Object.hasOwn(MACHINES, on) ? MACHINES[on] : on);
}

/** The machines a guide's commands run on, in the order it first uses them. */
export function machinesOf(g: Guide): string[] {
  const out: string[] = [];
  for (const s of g.steps) for (const p of s.body) if (p.code && !out.includes(p.code.on)) out.push(p.code.on);
  return out;
}

/** Where the guides run a command: each guide and step that does, in the guides' order. */
export function stepsUsing(command: string): { guide: Guide; step: GuideStep; n: number }[] {
  const out: { guide: Guide; step: GuideStep; n: number }[] = [];
  for (const g of GUIDES) g.steps.forEach((step, i) => step.commands?.includes(command) && out.push({ guide: g, step, n: i + 1 }));
  return out;
}

/** The reference page of a command a guide runs. */
export const commandPage = (name: string) => {
  const c = commandNamed(name);
  return c ? docsPath(c) : undefined;
};

/** The text of a guide's inline markup, without it: for descriptions, search and structured data. */
export const plainText = (t: string) =>
  t
    .replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, "$1")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/`([^`]+)`/g, "$1");

/** A step's first paragraph, as plain text: what it does, for its summary. */
export function stepGist(s: GuideStep): string {
  const p = s.body.find((x) => x.p)?.p;
  return p ? plainText(p) : s.title;
}

/** Totals across the guides, for the index's facts. */
export const TOTALS = {
  guides: GUIDES.length,
  steps: GUIDES.reduce((n, g) => n + g.steps.length, 0),
  commands: GUIDES.reduce((n, g) => n + g.checked.commands, 0),
  outputs: GUIDES.reduce((n, g) => n + g.checked.outputs, 0),
  fixes: GUIDES.reduce((n, g) => n + g.steps.reduce((m, s) => m + (s.fixes?.length ?? 0), 0), 0),
};
