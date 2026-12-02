import "server-only";
import { getSwarms } from "./api";
import type { Read, Summary } from "./types";

/**
 * A swarm's directory entry by its address: where its host is and whether the index follows it, from the directory's
 * one small read, for a route that needs no more than that and would otherwise read the swarm's whole detail.
 */
export async function swarmEntry(host: string, handle: string): Promise<Read<Summary>> {
  const r = await getSwarms();
  if (!r.ok) return r;
  const want = host.toLowerCase();
  const s = r.data.find((x) => x.host === want && x.handle === handle);
  return s ? { ok: true, data: s, at: r.at } : { ok: false, error: "not found" };
}
