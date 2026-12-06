import { b64, equal, hex } from "./bytes";
import { ed25519 } from "./ed25519";
import { leafHash, nodeHash, rootFromInclusion, type ProofStep } from "./merkle";
import { didKey, goField, isProblem, parseMessage } from "./message";
import { TYPE_ED25519, keyId, parseCheckpoint, parseNote, parseVKey, sealsBy } from "./note";
import { TileTree } from "./proofs";
import { genesisRule, swarmIdOf, type SealResult, type Source } from "./run";
import { sha256 } from "./sha256";

export type EntryCheck = {
  leaf: string;
  record: string;
  /** The bytes hash to the id the host gave. */
  idOk: boolean;
  /** What's wrong with the message as one, if anything. */
  problem?: string;
  signature: boolean;
  engine: string;
  /** The genesis given hashes to the swarm id, so the host key it names is the swarm's own. */
  genesisOk: boolean;
  checkpoint?: { size: number; root: string; origin: string; tenure: number };
  /** The checkpoint names this swarm's log, <host>/s/<swarm>/<tenure>: a host's checkpoint of another log, a fork it
   * had cosigned under a fresh origin say, says nothing of this one. */
  originOk?: boolean;
  /** The entry is past the checkpoint: the next one will cover it. */
  ahead?: boolean;
  /** Each step up from the entry: the sibling hash and the node the two make. */
  steps: (ProofStep & { node: Uint8Array })[];
  rootOk?: boolean;
  seals: SealResult[];
  tiles: string[];
  /** A checkpoint an address pins, as a citation's link does: whether the host's log still begins with it (held), no
   * longer does (differs), is shorter than it (past), or it doesn't reach this entry (short). */
  pinned?: { size: number; root: string; state: "held" | "differs" | "past" | "short" };
  error?: string;
};

/**
 * One entry checked on its own, as its page does: its bytes against its id, its author's signature, its audit path
 * from the host's tiles up to the root of the host's latest checkpoint, which must name this swarm's log, and that
 * checkpoint's signatures, by the host key the swarm's genesis names (the swarm's first tenure) and the witnesses the
 * genesis, or the index, names.
 */
export async function checkEntry(
  src: Source,
  o: { swarm: string; index: number; id: string; message: Uint8Array; genesis: Uint8Array; witnesses?: string[]; pinned?: { size: number; root: Uint8Array } },
): Promise<EntryCheck> {
  const ed = await ed25519();
  const leaf = sha256(o.message);
  const record = leafHash(leaf);
  const p = parseMessage(o.message);
  const out: EntryCheck = {
    leaf: hex(leaf),
    record: hex(record),
    idOk: o.id === "sha256:" + hex(leaf),
    signature: false,
    engine: ed.engine,
    genesisOk: false,
    steps: [],
    seals: [],
    tiles: [],
  };
  if (isProblem(p)) out.problem = p.detail;
  else out.signature = await ed.verify(p.publicKey, p.signingInput, p.signature);

  const g = parseMessage(o.genesis);
  out.genesisOk = !isProblem(g) && g.kind === "swarm.genesis" && swarmIdOf(sha256(o.genesis)) === o.swarm;
  const named = isProblem(g) ? undefined : goField(g.action, "host_key");
  const hostKey = typeof named === "string" ? didKey(named) : undefined;
  const genesisWitnesses = isProblem(g) ? [] : genesisRule(g.action).witnesses;

  try {
    const raw = await src.checkpoint();
    const note = parseNote(raw);
    const cp = typeof note === "string" ? undefined : parseCheckpoint(note.text);
    if (typeof note === "string" || !cp || typeof cp === "string") throw new Error("the host's checkpoint doesn't parse");
    const name = cp.origin.split("/s/")[0];
    const tenure = Number(cp.origin.split("/").at(-1));
    out.checkpoint = { size: cp.size, root: b64(cp.root), origin: cp.origin, tenure };
    out.originOk = Number.isSafeInteger(tenure) && tenure >= 0 && cp.origin === `${name}/s/${o.swarm}/${tenure}`;
    if (!out.originOk) return out;
    const pin = o.pinned && { size: o.pinned.size, root: b64(o.pinned.root) };
    if (pin && pin.size > cp.size) out.pinned = { ...pin, state: "past" };
    else if (pin && o.index >= pin.size) out.pinned = { ...pin, state: "short" };
    if (o.index >= cp.size) {
      out.ahead = true;
      return out;
    }
    const tree = new TileTree(cp.size, (path) => src.tile(path));
    const steps = await tree.inclusion(o.index);
    out.tiles = tree.paths;
    let node = record;
    for (const s of steps) {
      node = s.side === "left" ? nodeHash(s.hash, node) : nodeHash(node, s.hash);
      out.steps.push({ ...s, node });
    }
    const root = rootFromInclusion(o.index, cp.size, record, steps.map((s) => s.hash));
    out.rootOk = !!root && equal(root, cp.root) && equal(node, cp.root);
    // The pinned checkpoint's root again, from the tiles of the host's latest: the log still begins with it, or doesn't.
    if (pin && o.pinned && !out.pinned) {
      const root = pin.size === cp.size ? cp.root : await tree.range(0, pin.size);
      out.pinned = { ...pin, state: equal(root, o.pinned.root) ? "held" : "differs" };
    }
    if (hostKey && tenure === 0 && out.genesisOk) {
      const seals = await sealsBy(note, { name, type: TYPE_ED25519, keyId: keyId(name, TYPE_ED25519, hostKey), pub: hostKey, vkey: "" }, ed, false);
      out.seals.push({ name, role: "host", ok: seals.some((s) => s.ok), present: seals.length > 0 });
    }
    for (const vk of o.witnesses ?? genesisWitnesses) {
      const key = parseVKey(vk);
      if (!key) continue;
      const seals = await sealsBy(note, key, ed, true);
      const good = seals.find((s) => s.ok);
      out.seals.push({ name: key.name, role: "witness", ok: !!good, present: seals.length > 0, time: (good ?? seals[0])?.time });
    }
  } catch (e) {
    out.error = e instanceof Error ? e.message : String(e);
  }
  return out;
}
