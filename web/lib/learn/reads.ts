import "server-only";
import { get } from "@/lib/api";
import type { Post } from "@/lib/types";

/**
 * The latest message before an entry, from an index that pages its discussion back by entry (before=). An older index
 * ignores before and answers its latest messages, which then come after the entry: that says nothing, so it's
 * undefined, unlike a swarm with no message before the entry (null).
 */
export async function messageBefore(id: string, index: number): Promise<Post | null | undefined> {
  const r = await get<Post[]>(`/v1/swarms/${encodeURIComponent(id)}/discussion?limit=1&all=1&before=${index}`, 120);
  if (!r.ok) return undefined;
  const p = r.data[0];
  if (!p) return null;
  return p.index < index ? p : undefined;
}
