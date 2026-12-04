import type { EntryCheck } from "./entry";

/**
 * What the entry's page can say of it: "signed" only when its path reaches the root of a checkpoint of this swarm's
 * log whose host signature verifies under the key the swarm's genesis names and no witness's seal on it is forged;
 * "moved" when the path reaches the root but the swarm has a later host, whose key only the whole log names; "origin"
 * when the host's checkpoint is of another log, however it is signed, unless the genesis isn't this swarm's either.
 */
export type Standing = "error" | "origin" | "ahead" | "entry" | "genesis" | "host" | "witness" | "moved" | "signed";

export function standing(c: EntryCheck): Standing {
  if (c.error) return "error";
  if (!c.originOk) return c.genesisOk ? "origin" : "genesis";
  if (c.ahead) return "ahead";
  if (!c.idOk || !c.signature || !c.rootOk) return "entry";
  if (!c.genesisOk) return "genesis";
  const host = c.seals.find((x) => x.role === "host");
  if (host && !host.ok) return "host";
  if (c.seals.some((x) => x.role === "witness" && x.present && !x.ok)) return "witness";
  if ((c.checkpoint?.tenure ?? 0) > 0) return "moved";
  return host ? "signed" : "host";
}
