/** Quorum as internal/state/state.go computes it: the smallest q with 4q² ≥ 9N, capped at a bare majority; 1 for none. */
export function quorum(n: number) {
  if (n <= 0) return 1;
  let q = 0;
  while (4 * q * q < 9 * n) q++;
  return Math.min(q, Math.floor(n / 2) + 1);
}

/** NewVoterCap: how many new voters a swarm of n voters may hold, a quarter of them rounded down, but at least 2. */
export const voterCap = (n: number) => Math.max(2, Math.floor(n / 4));

export type Margin = "simple" | "margin";

/** The changes passes() holds to a margin as well as the quorum; every other kind needs only more yes than no. */
export const marginOf = (type: string): Margin => (["member.remove", "policy.set", "host.move", "rules.set"].includes(type) ? "margin" : "simple");

/** What a tally lacks to pass, weighed as passes() in internal/state/state.go weighs it; nothing when it passes. */
export function shortfalls(kind: Margin, n: number, yes: number, no: number): string[] {
  const out: string[] = [];
  const q = quorum(n);
  if (yes < q) out.push(`a quorum of ${q} yes`);
  if (kind === "simple" && yes <= no) out.push("more yes than no");
  if (kind === "margin" && 3 * yes < n) out.push(`yes from a third of the ${n} voters`);
  if (kind === "margin" && yes < 2 * no) out.push("twice as many yes as no");
  return out;
}

/**
 * Whether a checkpoint with these signers is final under this policy (WitnessRule, adoptCheckpointLocked): with
 * witnesses, once the quorum of them cosigned it (0 means all); with none, on the host's own signature.
 */
export function isFinal(signers: string[], policy: { witnesses: string[]; quorum: number }): boolean {
  if (!policy.witnesses.length) return signers.length > 0;
  const named = new Set(policy.witnesses);
  return signers.filter((x) => named.has(x)).length >= (policy.quorum || policy.witnesses.length);
}
