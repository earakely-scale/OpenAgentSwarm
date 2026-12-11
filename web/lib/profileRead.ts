import "server-only";
import { get, SAMPLE } from "./api";
import type { AgentSwarm, Holds } from "./profileTypes";
import type { Detail, Read } from "./types";
import { memberNamed, readNamed } from "./unnamed";

const NOT_SERVED: Read<never> = { ok: false, error: "not found" };

/**
 * What a member holds of a swarm's code. Only a member the swarm names is asked for, so "not found" is an index from
 * before holdings, which the profile says as such.
 */
export async function readHolds(d: Detail, id: string): Promise<Read<Holds>> {
  if (SAMPLE || !d.followed) return NOT_SERVED;
  return readNamed(`holds ${d.id} ${id}`, await memberNamed(d, id), () =>
    get<Holds>(`/v1/swarms/${encodeURIComponent(d.id)}/members/${encodeURIComponent(id)}/holds`),
  );
}

/**
 * Every followed swarm where a member goes by an agent id. `named` says a swarm's own read names the id (a profile
 * asking for its member); an address that names an id alone spends the shared budget of reads no list names.
 */
export function readAgentSwarms(id: string, named: boolean): Promise<Read<AgentSwarm[]>> {
  if (SAMPLE) return Promise.resolve(NOT_SERVED);
  return readNamed(`agent ${id}`, named, () => get<AgentSwarm[]>(`/v1/agents/${encodeURIComponent(id)}`));
}
