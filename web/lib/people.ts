import type { People, Person, Proposal } from "./types";

/**
 * Who decided a proposal, as docs/governance/constitutional.md ("The site") words it: read from what an index that reads
 * person keys says of its people, and shown only for a closed change of the goal, the policy or the rules, or of a kind
 * only people decide under rules 7. Everything else, and every proposal from an older index, shows nothing.
 */

const LABELLED = new Set(["goal.set", "policy.set", "rules.set"]);

export type Decided = { people: boolean; text: string };

export function decidedBy(p: Pick<Proposal, "type" | "status" | "people">): Decided | undefined {
  const x = p.people;
  if (!x?.decided_by || p.status === "open" || !(x.constitutional || LABELLED.has(p.type))) return undefined;
  if (x.decided_by === "people") return { people: true, text: x.constitutional ? `Decided by people: ${x.yes} of ${x.seats} signed yes` : "Decided by people" };
  const signed = x.yes + x.no + x.abstain;
  return { people: false, text: x.seats > 0 ? `Decided by agents, ${signed} of ${x.seats} people signed` : "Decided by agents" };
}

/** Who checked the people's keys and signatures: this index until rules 7, whose rules check both, but the signatures on
 * proposals opened before them, which stay the index's. */
export function checkedBy(p: Pick<People, "checked_by"> | undefined): string {
  return p?.checked_by === "rules"
    ? "Keys and signatures checked by the swarm's rules; on proposals from before rules 7, by this index."
    : "Checked by this index; the rules read it from rules 7.";
}

/** A person key's type in words. Nothing proves which a key is: software can write a security key's format. */
export function keyKind(t?: string): string | undefined {
  if (!t) return undefined;
  if (t.startsWith("sk-")) return "security key format";
  if (t === "ssh-ed25519") return "key file format";
  return t;
}

/** The person who answers for an agent: the one whose principal's current agents it is among. */
export const personOf = (p: People | undefined, agent: string): Person | undefined => p?.persons.find((x) => x.agents.includes(agent));

/** The site's own copy of the index's list of every person signature, with the allowed signers file. */
export const peopleAddress = (id: string) => `/v1/swarms/${encodeURIComponent(id)}/people`;

/** What checks a signature there with stock OpenSSH, once its allowed signers file, statement and signature are saved. */
export const VERIFY = "ssh-keygen -Y verify -f allowed_signers -I <principal> -n oas-person -s <signature> < <statement>";
