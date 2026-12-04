import "server-only";
import { get, getSwarm, getSwarms, SAMPLE } from "./api";
import { keptRead } from "./indexCache";
import { swarmEntry } from "./swarmEntry";
import { build, byteLength, DATASETS, toCsv, toJson, toRecord, type Built, type Dataset, type FullTimeline, type Snapshot } from "./datasets";
import type { Detail, Read, Summary } from "./types";

/** The open data is rebuilt at most this often, in the pages and the files alike, and the CDN keeps each file as long. */
export const DATA_REVALIDATE = 3600;

const iso = (http?: string) => {
  const t = http ? Date.parse(http) : NaN;
  return new Date(Number.isFinite(t) ? t : Date.now()).toISOString().replace(/\.\d{3}Z$/, "Z");
};

/** The reads the open data is made from, kept as long as its files, so a page or a file regenerates at most hourly. */
export const readSwarm = (host: string, handle: string): Promise<Read<Detail>> =>
  SAMPLE ? getSwarm(host, handle) : keptRead<Detail>(`/v1/lookup?host=${encodeURIComponent(host)}&handle=${encodeURIComponent(handle)}`, DATA_REVALIDATE);

const readSwarms = (): Promise<Read<Summary[]>> => (SAMPLE ? getSwarms() : get<Summary[]>("/v1/swarms", DATA_REVALIDATE));

/** A followed swarm's snapshot: its full view and, from an index that serves one, its timeline. A swarm the index
 * doesn't follow has nothing public past its catalog entry, so none, and an address the directory doesn't list is
 * never asked of the index. */
export async function loadSnapshot(host: string, handle: string): Promise<Read<Snapshot>> {
  const listed = await swarmEntry(host, handle);
  if (!listed.ok && listed.error === "not found") return listed;
  const r = await readSwarm(host, handle);
  if (!r.ok) return r;
  if (!r.data.followed) return { ok: false, error: "not found" };
  const tl = await keptRead<FullTimeline>(`/v1/swarms/${encodeURIComponent(r.data.id)}/timeline`, DATA_REVALIDATE);
  if (!tl.ok && tl.error !== "not found") return tl;
  return { ok: true, data: { d: r.data, at: iso(r.at), ...(tl.ok ? { tl: tl.data, tlAt: iso(tl.at) } : {}) } };
}

/** A dataset of a snapshot with its files' sizes, for a page that lists it. */
export type Sized = { ds: Dataset; built: Built; csv: number; json: number };

export function sized(s: Snapshot): { sets: Sized[]; record: number } {
  const sets = DATASETS.map((ds) => {
    const built = build(ds.id, s);
    return built.ok ? { ds, built, csv: byteLength(toCsv(ds, built.rows)), json: byteLength(toJson(ds, s, built)) } : { ds, built, csv: 0, json: 0 };
  });
  return { sets, record: byteLength(toRecord(s)) };
}

/** The directory's swarms: those the index follows, whose records are public, and how many it lists only. */
export async function loadCatalog(): Promise<Read<{ followed: Summary[]; unfollowed: number; at: string }>> {
  const r = await readSwarms();
  if (!r.ok) return r;
  return { ok: true, data: { followed: r.data.filter((s) => s.followed), unfollowed: r.data.filter((s) => !s.followed).length, at: iso(r.at) } };
}

/** A route's params, decoded; a malformed escape names no swarm. */
export const decode = (x: string) => {
  try {
    return decodeURIComponent(x);
  } catch {
    return "";
  }
};
