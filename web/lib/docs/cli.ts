import doc from "./cli.json";

/**
 * The oas CLI's reference as the /docs pages read it: cli.json, which `go test ./cmd/oas -run TestCLIDocs -update`
 * writes from the CLI's own commands and flag sets, and which that test holds equal to them.
 */

export type DocFlag = {
  name: string;
  /** As -h names the value: string, int, uint, duration, or bool for a switch. */
  type: string;
  /** Given more than once, each adding a value. */
  repeat?: boolean;
  /** As -h prints it; left out at the type's zero. */
  default?: string;
  usage: string;
  required?: boolean;
  note?: string;
};

export type DocArg = { name: string; about: string; optional?: boolean; repeat?: boolean; choices?: string[] };
export type DocLink = { href: string; label: string };
export type DocExample = { cmd: string; about?: string };

export type DocCommand = {
  name: string;
  slug: string;
  synopsis: string;
  summary: string;
  about?: string[];
  /** It runs until stopped: a host, a witness, a bridge. */
  service?: boolean;
  parent?: string;
  subcommands?: string[];
  args?: DocArg[];
  flags?: DocFlag[];
  /** For a command with many flags, its flags by what they set, each in one. */
  sections?: { title: string; flags: string[] }[];
  env?: string[];
  examples?: DocExample[];
  see?: string[];
  links?: DocLink[];
  /** Its home group first, then the groups that also use it. */
  groups: string[];
  source: { file: string; func: string };
};

export type DocGroup = { id: string; title: string; summary: string; commands: string[]; also?: string[]; links?: DocLink[] };
export type DocEnv = { name: string; about: string; commands: string[] };

type Reference = { generator: string; groups: DocGroup[]; commands: DocCommand[]; env: DocEnv[]; usage: string };

export const CLI = doc as Reference;

const byName = new Map(CLI.commands.map((c) => [c.name, c]));
const bySlug = new Map(CLI.commands.map((c) => [c.slug, c]));
const groupById = new Map(CLI.groups.map((g) => [g.id, g]));
const envByName = new Map(CLI.env.map((e) => [e.name, e]));

export const commandNamed = (name: string) => byName.get(name);
export const commandAt = (slug: string) => bySlug.get(slug);
export const groupOf = (c: DocCommand) => groupById.get(c.groups[0])!;
export const groupNamed = (id: string) => groupById.get(id);
export const envNamed = (name: string) => envByName.get(name);

export const DOCS = "/docs";
export const docsPath = (c: { slug: string }) => `${DOCS}/${c.slug}`;
export const groupAnchor = (id: string) => `group-${id}`;
export const flagAnchor = (name: string) => `flag-${name}`;
export const envAnchor = (name: string) => `env-${name}`;

/** Every page of the reference, for the sitemap: the index and one per command. */
export const docsPaths = () => [DOCS, ...CLI.commands.map(docsPath)];

/** The commands in reading order: each group's own, groups in their order, as the index and the side list show them. */
export const ORDER: DocCommand[] = CLI.groups.flatMap((g) => g.commands.map((n) => byName.get(n)!));

/** How many commands, flags and variables the CLI has: a command with subcommands of its own isn't counted, and a flag
 * set several commands share counts once. */
export const COUNTS = {
  commands: CLI.commands.filter((c) => !c.subcommands).length,
  flags: new Set(CLI.commands.flatMap((c) => (c.flags ?? []).map((f) => `${c.source.func} ${f.name}`))).size,
  variables: CLI.env.length,
};

/** A byte count in the binary units the README gives limits in, when it is a whole number of them. */
export function bytes(n: number): string | undefined {
  for (const [unit, size] of [["GiB", 2 ** 30], ["MiB", 2 ** 20], ["KiB", 2 ** 10]] as const)
    if (n >= size && n % size === 0) return `${n / size} ${unit}`;
  return undefined;
}

/** A default of bytes, as the binary units say it; any other default reads as -h prints it. */
export const defaultGloss = (f: DocFlag) =>
  f.default !== undefined && /\bbytes\b/.test(f.usage) && /^\d+$/.test(f.default) ? bytes(Number(f.default)) : undefined;

/** The flag as typed: --name, and the kind of its value unless it is a switch. */
export const flagForm = (f: DocFlag) => (f.type === "bool" ? `--${f.name}` : `--${f.name} <${f.type}>`);
