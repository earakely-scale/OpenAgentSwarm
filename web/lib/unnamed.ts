import "server-only";
import { cache } from "react";
import { getMember, getTimeline } from "./api";
import type { HistoryTimeline } from "./history";
import { limiter } from "./rateLimit";
import type { Detail, MemberDetail, Read, Repo } from "./types";

/** Reads of what no shared read names, a second and at once, for every page, card and feed in this process. */
export const UNNAMED = { rate: 5, burst: 50 };
const take = limiter(UNNAMED.rate, UNNAMED.burst);

const memo = cache(() => new Map<string, Promise<unknown>>());

/**
 * A read of one thing in a listed swarm that the address names: a member, a commit, a path at a commit, a log entry.
 * What the swarm's shared reads name (its members, everyone who ever joined, its accepted changes, its head's paths,
 * its log's size) is read as always. Anything else (a member who joined a moment ago, a commit inside a change, or a
 * made-up one) is an address of its own, and a page can't tell its visitors apart, so those reads share one budget in
 * this process and past it the address is answered as missing. A page's metadata and its body read a key once.
 */
export function readNamed<T>(key: string, named: boolean, read: () => Promise<T>, missing: T): Promise<T> {
  const m = memo();
  const had = m.get(key);
  if (had) return had as Promise<T>;
  const p = named || take("") === 0 ? read() : Promise.resolve(missing);
  m.set(key, p);
  return p;
}

export const NOT_FOUND = { ok: false as const, error: "not found" };

/** Whether the swarm names a member: one of its members now, or anyone who ever joined, by its timeline. */
export async function memberNamed(d: Detail, id: string): Promise<boolean> {
  if (d.member_list.some((m) => m.id === id)) return true;
  const tl = await getTimeline(d.id);
  return tl.ok && tl.data.members.some((m) => m.id === id);
}

export const readMember = async (d: Detail, id: string): Promise<Read<MemberDetail>> =>
  readNamed(`member ${d.id} ${id}`, await memberNamed(d, id), () => getMember(d.id, id), NOT_FOUND);

/** Whether a commit (or its abbreviation) is one the swarm names: on the repository's credited head, or the head of an
 * accepted change by its timeline. */
export async function commitNamed(d: Detail, repo: Repo, sha: string): Promise<boolean> {
  if (repo.commits.some((c) => c.sha.startsWith(sha))) return true;
  const tl = await getTimeline(d.id);
  return tl.ok && !!(tl.data as HistoryTimeline).repos?.find((r) => r.name === repo.name)?.steps.some((s) => s.head.startsWith(sha));
}
