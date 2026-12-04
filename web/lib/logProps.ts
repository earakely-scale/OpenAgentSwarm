import type { Detail } from "./types";

/** The charter's witness keys, which an index from before it gave them leaves out: the verifier reads the genesis's. */
type Keys = { witness_keys?: string[] };

/** What the "Verify this swarm" panel needs of a swarm the index follows. */
export function verifyProps(d: Detail) {
  const c = d.charter as (Detail["charter"] & Keys) | undefined;
  const keys = c?.witness_keys?.filter((k) => typeof k === "string" && k.length < 200);
  return {
    host: d.host,
    handle: d.handle,
    swarm: d.id,
    entries: d.entries,
    witnessKeys: keys?.length ? keys : undefined,
    quorum: keys?.length ? c?.witness_quorum : undefined,
    witnessNames: keys?.length ? keys.map((k) => k.split("+")[0]) : c?.witnesses,
    hostName: d.integrity.signers?.[0],
  };
}
