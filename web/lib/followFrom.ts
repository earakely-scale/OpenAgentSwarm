import { LIVE_WINDOW } from "./live";

/** How far back a part follows from: half the newest events every viewer shares, so they still reach back that far
 * once a few more have been logged. */
const CATCH_UP = Math.floor(LIVE_WINDOW / 2);

/**
 * The newest entry a live part follows its swarm's events from. A page reads the swarm (`entries`, answered at
 * `swarmAt`) and the part's own list (its newest `listAfter`, answered at `listAt`) apart, each kept by its own cache:
 * when the list's read is the older, what was logged between the two is in neither, so the part follows from the
 * list's newest instead, as far back as the swarm's newest events can fill (components/live/feed.ts backfill).
 */
export function followFrom(entries: number, swarmAt: string | undefined, listAfter: number, listAt: string | undefined): number {
  const older = !!swarmAt && !!listAt && Date.parse(listAt) < Date.parse(swarmAt);
  return older ? Math.min(entries - 1, Math.max(listAfter, entries - 1 - CATCH_UP)) : entries - 1;
}
