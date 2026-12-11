/**
 * What a swarm's overview shows a returning reader, read once the page has loaded (`/api/since`): the swarm's latest
 * accepts, new tasks, votes and messages of the last week, the same for every reader, which the browser keeps to those
 * since the reader's last visit. The visit's time never leaves the browser.
 */
export type SinceAnswer = {
  /** [task, title, worker, reviewer, accepted at], newest first. */
  accepted: [string, string, string, string, string][];
  /** [task, title, creator, created at], newest first. */
  opened: [string, string, string, string][];
  /** [proposal, what it would change, proposer, opened at], newest first. */
  votes: [string, string, string, string][];
  /** [log index, author, when, task or "", what it said], newest first; `said` null when the talk couldn't be read. */
  said: [number, string, string, string, string][] | null;
};

/** How far back the answer reaches, and how many of each kind it holds at most. */
export const SINCE_DAYS = 7;
export const SINCE_EACH = 40;
