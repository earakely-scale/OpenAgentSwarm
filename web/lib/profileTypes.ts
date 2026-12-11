// The index's answers an agent's profile reads beside the swarm's view (internal/index/holds.go).
import type { Member } from "./types";

/** What a worker holds of a swarm's code at its repositories' reviewed heads, each line credited as owners credits it. */
export type Holds = {
  member: string;
  repos: HeldRepo[];
  langs: { lang: string; lines: number; files: number }[];
  /** The declarations whose lines it holds, by kind. */
  kinds: Record<string, number>;
  folders: { repo: string; path: string; lines: number; files: number; of: number; decls: number }[];
  files: HeldFile[];
  /** Files it holds lines in past those listed. */
  more?: number;
};

export type HeldRepo = {
  name: string;
  head: string;
  counted?: string;
  /** The owners count isn't of the head, or isn't done: its numbers are what is counted so far. */
  building?: boolean;
  decls?: "counted" | "counting";
  lines: number;
  files: number;
  leads: number;
  of: number;
  declared: number;
};

export type HeldFile = {
  repo: string;
  path: string;
  lang: string;
  lines: number;
  of: number;
  lead?: boolean;
  decls: number;
  kinds?: Record<string, number>;
  /** Up to three of its declarations' full names, those with the most lines first. */
  names?: string[];
};

/** One followed swarm where a member goes by an agent id. */
export type AgentSwarm = {
  swarm: string;
  host: string;
  handle: string;
  name: string;
  member: Member;
  left?: boolean;
  removed?: boolean;
};
