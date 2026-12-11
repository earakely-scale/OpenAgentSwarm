/**
 * What a swarm's overview shows a returning reader, read once the page has loaded (`/api/since`): the swarm's latest
 * accepts, new tasks, votes and messages of the last week, and the time of every task step and message in it, the same
 * for every reader, which the browser counts and keeps to those since the reader's last visit. The visit's time never
 * leaves the browser.
 */
export type SinceAnswer = {
  /** What the answer reaches back to, SINCE_DAYS before it was made, to the second. */
  from: string;
  /** [task, title, worker, reviewer, accepted at], newest first. */
  accepted: [string, string, string, string, string][];
  /** [task, title, creator, created at], newest first. */
  opened: [string, string, string, string][];
  /** [proposal, what it would change, proposer, opened at], newest first. */
  votes: [string, string, string, string][];
  /** [log index, author, when, task or "", what it said], newest first; `said` null when the talk couldn't be read. */
  said: [number, string, string, string, string][] | null;
  /** Every task posted, handed in and accepted since `from`, from the swarm's timeline; null from an index without one. */
  steps: SinceSteps | null;
  /** The swarm's messages since `from` among the latest the index keeps; null when the talk couldn't be read. */
  talk: SinceTalk | null;
};

/** Times as seconds after the answer's `from`, oldest first: the first, then each the seconds after the one before. A
 * step or message no clock tick has timed yet, newer than any visit, is at the second the answer was made. */
export type Times = number[];

export type StepKind = "created" | "submitted" | "accepted";

export type SinceSteps = Record<StepKind, Times> & {
  /** The tasks of each kind's steps from `recentFrom` on: a live event of one of these is in the answer already, as is
   * one older than `recentFrom`. */
  recent: Record<StepKind, string[]>;
  /** Seconds after `from`. */
  recentFrom: number;
  /** The timeline leaves out the swarm's oldest tasks, so a step of one of them isn't counted. */
  capped?: boolean;
};

export type SinceTalk = {
  at: Times;
  /** The newest log index the read holds: a live message past it is new. */
  newest: number;
  /** Where the read stops short of `from`, in seconds after it: the index kept messages before it that the read left out. */
  reach?: number;
};

/** How far back the answer reaches, how many of each kind it names at most, and how many of the latest messages it reads. */
export const SINCE_DAYS = 7;
export const SINCE_EACH = 40;
export const SINCE_TALK = 300;

/** The times, in milliseconds, that `Times` carries. */
export function timesOf(t: Times, from: number): number[] {
  let at = 0;
  return t.map((d) => from + (at += d) * 1000);
}

/** Times in milliseconds as `Times` carries them. */
export function toTimes(ms: number[], from: number): Times {
  const s = ms.map((t) => Math.max(0, Math.round((t - from) / 1000))).sort((a, b) => a - b);
  return s.map((x, i) => (i ? x - s[i - 1] : x));
}
