/**
 * The states every page is designed for besides its full one, named once so that each says the same thing the same way
 * (docs/ux-states.md lists them page by page): nothing there yet, a read under way, a read that is slow, one part that
 * couldn't be read while the rest could, and the index or a host not answering at all.
 */
export type StateKind = "empty" | "loading" | "slow" | "partial" | "down" | "missing" | "busy" | "old";

/** How long a read or a move takes before the page says it is slow: past this the reader is told what's happening. */
export const SLOW_MS = 3000;

/** How often a page that couldn't be read tries again on its own. */
export const RETRY_S = 20;

/** The small capitals over each state's title. */
export const EYEBROW: Record<StateKind, string> = {
  empty: "Nothing here yet",
  loading: "Reading",
  slow: "Still reading",
  partial: "Partly read",
  down: "Not answering",
  missing: "Not found",
  busy: "Busy",
  old: "Needs a newer index",
};

/** Why a read failed, in the words a page says it in, from the error a read of the index gives (lib/api.ts). */
export type Why = { said: string; old: boolean };

/**
 * A read's error in a reader's words. A part whose endpoint an older index lacks answers "not found" for it, which only
 * the part's page can tell from a missing item: `endpoint` says the read was of such an endpoint, so not found means
 * an older index.
 */
export function why(error: string, endpoint = false): Why {
  if (endpoint && error === "not found") return { said: "the index this site reads is older and doesn't serve it", old: true };
  if (error === "not ready") return { said: "the index isn't ready to answer it yet", old: false };
  if (error === "busy") return { said: "too many reads are under way at once", old: false };
  const status = /^the index answered (\d{3})$/.exec(error)?.[1];
  if (status) return { said: `the index answered with an error (${status})`, old: false };
  return { said: "the index isn't answering", old: false };
}

/** Why a read failed as a sentence's start: "The index isn't answering". */
export function because(error: string, endpoint = false) {
  const { said } = why(error, endpoint);
  return said[0].toUpperCase() + said.slice(1);
}

/** The digest a page's read throws with when the index didn't answer what the page can't go without: Next keeps the
 * page's last good render meanwhile, and its error boundary, by the digest, says the index isn't answering. */
export const INDEX_DOWN = "oas-index-down";

export class IndexDown extends Error {
  readonly digest = INDEX_DOWN;
  constructor(error: string) {
    super(`the index isn't answering: ${error}`);
  }
}
