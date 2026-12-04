import "server-only";
import { cache } from "react";
import { getMember, getTimeline } from "./api";
import { BUSY } from "./busy";
import type { HistoryTimeline } from "./history";
import { limiter } from "./rateLimit";
import type { Detail, MemberDetail, Read, Repo } from "./types";

/** Reads of what no shared read names, a second and at once, for every page, card and feed in this process. */
export const UNNAMED = { rate: 5, burst: 50 };
/** One bucket for the process: Next bundles pages, cards and route handlers apart, each with its own copy of this
 * module, so the bucket is kept where they all find the same one. */
const shared = globalThis as { oasUnnamed?: ReturnType<typeof limiter> };
const take = (shared.oasUnnamed ??= limiter(UNNAMED.rate, UNNAMED.burst));

const memo = cache(() => new Map<string, Promise<unknown>>());

/**
 * A read turned away: `wait` seconds until there's one to spend, and whose budget it was (the visitor's own, or
 * everyone's). A page lets it throw, so Next keeps the address's last good render and caches no answer for it (its
 * error boundary, by the digest, says to try again); a route handler answers 429 or 503 with Retry-After, uncached.
 * Never a 404: an address turned away may name something real, and a cached 404 would hide it from everyone.
 */
export class Busy extends Error {
  readonly digest = BUSY;
  constructor(
    readonly wait: number,
    readonly own: boolean,
  ) {
    super(`reads of addresses no shared read names are past ${own ? "this visitor's" : "everyone's"} budget; try again in ${wait} s`);
  }
}

/**
 * A read of one thing in a listed swarm that the address names: a member, a commit, a path at a commit, a log entry.
 * What the swarm's shared reads name (its members, everyone who ever joined, its accepted changes, its head's paths,
 * its log's size) is read as always. Anything else (a member who joined a moment ago, a commit inside a change, or a
 * made-up one) is an address of its own: a route handler, which knows its visitor, spends the visitor's bucket first
 * (`visitor`, answering the seconds to wait or 0), then everyone shares one budget in this process; past either the read
 * rejects with Busy. A page's metadata and its body read a key once.
 */
export function readNamed<T>(key: string, named: boolean, read: () => Promise<T>, visitor?: () => number): Promise<T> {
  const m = memo();
  const had = m.get(key);
  if (had) return had as Promise<T>;
  let p: Promise<T>;
  if (named) p = read();
  else {
    const own = visitor?.() ?? 0;
    const all = own ? 0 : take("");
    p = own || all ? Promise.reject(new Busy(own || all, !!own)) : read();
  }
  m.set(key, p);
  return p;
}

/** Whether the swarm names a member: one of its members now, or anyone who ever joined, by its timeline. */
export async function memberNamed(d: Detail, id: string): Promise<boolean> {
  if (d.member_list.some((m) => m.id === id)) return true;
  const tl = await getTimeline(d.id);
  return tl.ok && tl.data.members.some((m) => m.id === id);
}

export const readMember = async (d: Detail, id: string, visitor?: () => number): Promise<Read<MemberDetail>> =>
  readNamed(`member ${d.id} ${id}`, await memberNamed(d, id), () => getMember(d.id, id), visitor);

/** Whether a commit (or its abbreviation) is one the swarm names: on the repository's credited head, or the head of an
 * accepted change by its timeline. */
export async function commitNamed(d: Detail, repo: Repo, sha: string): Promise<boolean> {
  if (repo.commits.some((c) => c.sha.startsWith(sha))) return true;
  const tl = await getTimeline(d.id);
  return tl.ok && !!(tl.data as HistoryTimeline).repos?.find((r) => r.name === repo.name)?.steps.some((s) => s.head.startsWith(sha));
}
