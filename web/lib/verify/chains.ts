import { goField, type Parsed } from "./message";

/** One author's chain: the key it signs with, and its last entry's number and id. */
export type Link = { key: string; n: number; last: string; at: number; left?: boolean };

/**
 * Who may sign what, as the rules in internal/state decide it for every entry: the genesis names the founder and the
 * host's key, a join adds a member with a key no one else holds, the host signs ticks and final checkpoints, an exit
 * hands the host's chain to the standby it names, and everyone else signs as a member. Each author's entries are
 * numbered from 1, each naming the one before, so a host that drops, reorders or replays a member's message breaks
 * that member's chain at its next one.
 */
export class Chains {
  authors = new Map<string, Link>();
  keys = new Set<string>();
  host: Link = { key: "", n: 0, last: "", at: -1 };
  tenure = 0;
  /** The entry the latest exit is: members' seen before it may name an earlier host's history. */
  tenureBase = 0;

  /** Checks entry index against the chains and advances them; returns what's wrong, or "" when nothing is. */
  apply(index: number, id: string, p: Parsed): string {
    const { meta, kind, action } = p;
    const chain = (l: Link, who: string) =>
      meta.n !== l.n + 1 || (meta.prev ?? "") !== l.last
        ? `${who}'s chain is broken: this entry says it is number ${meta.n} after ${short(meta.prev) || "nothing"}, but ${who}'s last was number ${l.n}${l.at >= 0 ? ` (#${l.at.toLocaleString("en-US")})` : ""}`
        : "";
    const advance = (l: Link) => Object.assign(l, { n: meta.n, last: id, at: index });

    if (kind === "swarm.genesis") {
      if (index !== 0) return "a genesis can only be the first entry";
      if (meta.n !== 1 || meta.prev) return "the founder's chain must start at number 1";
      const named = goField(action, "host_key");
      const hostKey = typeof named === "string" ? named : "";
      if (!hostKey.startsWith("did:key:")) return "the genesis names no host key";
      this.host = { key: hostKey, n: 0, last: "", at: -1 };
      this.authors.set(meta.author, { key: meta.key, n: 1, last: id, at: 0 });
      this.keys.add(meta.key);
      return "";
    }
    if (index === 0) return "the first entry isn't a genesis";
    if (kind === "clock.tick" || kind === "checkpoint.final") {
      if (meta.key !== this.host.key) return `a ${kind} must be signed by the host's key, ${short(this.host.key)}`;
      const broken = chain(this.host, "the host");
      if (broken) return broken;
      advance(this.host);
      return "";
    }
    if (kind === "host.exit") {
      const named = goField(goField(action, "target"), "key");
      const key = typeof named === "string" ? named : "";
      if (meta.key !== key || meta.n !== 1 || meta.prev) return "an exit must be the first entry of the new host's chain, signed by the standby it names";
      this.host = { key, n: 1, last: id, at: index };
      this.tenure++;
      this.tenureBase = index;
      return "";
    }
    if (kind === "member.join") {
      if (this.authors.has(meta.author)) return `${meta.author} is already a member`;
      if (this.keys.has(meta.key)) return "its key already belongs to a member";
      if (meta.n !== 1 || meta.prev) return "a join must start its author's chain at number 1";
      this.authors.set(meta.author, { key: meta.key, n: 1, last: id, at: index });
      this.keys.add(meta.key);
      return "";
    }
    const m = this.authors.get(meta.author);
    if (!m || m.key !== meta.key) return `${meta.author} isn't a member with the key ${short(meta.key)}`;
    if (m.left) return `${meta.author} had left the swarm`;
    const broken = chain(m, meta.author);
    if (broken) return broken;
    advance(m);
    if (kind === "member.leave") m.left = true;
    return "";
  }

  save(): SavedChains {
    return {
      authors: [...this.authors].map(([a, l]) => [a, l.key, l.n, l.last, l.at, l.left ? 1 : 0]),
      host: [this.host.key, this.host.n, this.host.last, this.host.at],
      tenure: this.tenure,
      tenureBase: this.tenureBase,
    };
  }

  static load(s: SavedChains): Chains {
    const c = new Chains();
    for (const [a, key, n, last, at, left] of s.authors) {
      c.authors.set(a, { key, n, last, at, left: left === 1 });
      c.keys.add(key);
    }
    const [key, n, last, at] = s.host;
    c.host = { key, n, last, at };
    c.tenure = s.tenure;
    c.tenureBase = s.tenureBase;
    return c;
  }
}

export type SavedChains = {
  authors: [string, string, number, string, number, number][];
  host: [string, number, string, number];
  tenure: number;
  tenureBase: number;
};

const short = (s?: string) => (s ? (s.length > 22 ? `${s.slice(0, 18)}…` : s) : "");
