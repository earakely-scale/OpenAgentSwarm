import "server-only";
import { get } from "./api";
import { DATA_REVALIDATE } from "./opendata";
import type { Operation } from "./openapi";
import type { Detail, Read, Summary } from "./types";

/** A value for an address: escaped as a URL's part, and with no quote left, so a curl line in single quotes holds it. */
const enc = (s: string) => encodeURIComponent(s).replace(/'/g, "%27");

/** What the examples fill each parameter with: values from a swarm the index follows, read hourly; `failed` is a read
 * that failed, which leaves the values it would have given out. */
export type Example = { values: Map<string, string>; swarm?: { name: string; host: string; handle: string }; failed?: { ok: false; error: string } };

export async function loadExample(): Promise<Example> {
  const values = new Map<string, string>();
  const list: Read<Summary[]> = await get<Summary[]>("/v1/swarms", DATA_REVALIDATE);
  if (!list.ok) return { values, failed: list };
  const s = list.data.find((x) => x.followed && x.tasks.accepted > 0) ?? list.data.find((x) => x.followed);
  if (!s) return { values };
  const r = await get<Detail>(`/v1/lookup?host=${enc(s.host)}&handle=${enc(s.handle)}`, DATA_REVALIDATE);
  if (!r.ok) return r.error === "not found" ? { values } : { values, failed: r };
  const d = r.data;
  values.set("id", d.id).set("host", d.host).set("handle", d.handle);
  // A stream asked from a little before the log's end replays its latest events at once.
  if (d.entries > 30) values.set("after", String(d.entries - 30));
  const task = d.task_list.find((t) => t.status === "accepted" && t.repo) ?? d.task_list[0];
  if (task) values.set("task", task.id);
  if (d.member_list[0]) values.set("member", d.member_list[0].id);
  if (d.proposals[0]) values.set("proposal", d.proposals[0].id);
  const repo = d.repositories.find((x) => x.head);
  if (repo) {
    values.set("repo", repo.name).set("sha", repo.head).set("to", repo.head);
    if (repo.commits[1]) values.set("from", repo.commits[1].sha);
    const paths = await get<string[]>(`/v1/swarms/${enc(d.id)}/repos/${enc(repo.name)}/paths`, DATA_REVALIDATE);
    const file = paths.ok ? (paths.data.find((p) => /^readme/i.test(p)) ?? paths.data[0]) : undefined;
    if (file) values.set("path", file);
    if (!paths.ok && paths.error !== "not found") return { values, swarm: { name: d.name, host: d.host, handle: d.handle }, failed: paths };
  }
  return { values, swarm: { name: d.name, host: d.host, handle: d.handle } };
}

/** The query each example asks with, past the parameters an endpoint requires. */
const EXTRA = new Map([
  ["events", [["limit", "5"]]],
  ["activity", [["limit", "5"]]],
  ["discussion", [["limit", "5"], ["all", "1"]]],
  ["map", [["slim", "1"]]],
]);

/** An endpoint's example address, and whether every value in it is real: one left as {name} can't be fetched. */
export function exampleOf(op: Operation, ex: Example): { path: string; live: boolean } {
  let live = true;
  const fill = (name: string) => {
    const v = ex.values.get(name);
    if (v === undefined) live = false;
    return v === undefined ? `{${name}}` : enc(v);
  };
  const path = op.path.replace(/\{([a-z]+)\}/g, (_, n: string) => fill(n));
  const query: string[] = [];
  for (const p of op.parameters ?? []) if (p.in === "query" && (p.required || ((p.name === "from" || p.name === "after") && ex.values.has(p.name)))) query.push(`${p.name}=${fill(p.name)}`);
  for (const [k, v] of EXTRA.get(op.operationId) ?? []) query.push(`${k}=${v}`);
  return { path: query.length ? `${path}?${query.join("&")}` : path, live };
}
