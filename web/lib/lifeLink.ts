/** The address's fragment that opens the player, at a step when it names one by its commit: #life, #life-1a2b3c4. */
export function lifeHash(hash: string): { sha?: string } | undefined {
  const m = /^#life(?:-([0-9a-f]{7,40}))?$/.exec(hash);
  return m ? { sha: m[1] } : undefined;
}

export const lifeAnchor = (sha: string) => `#life-${sha.slice(0, 7)}`;

/** The step a fragment names: the commit it gives by a prefix of its id, else the first. */
export function stepOf(steps: { sha: string }[], sha?: string) {
  if (!sha) return 0;
  const i = steps.findIndex((s) => s.sha.startsWith(sha));
  return i < 0 ? 0 : i;
}
