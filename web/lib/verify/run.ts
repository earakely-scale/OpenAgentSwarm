import { b64, equal, hex, unb64 } from "./bytes";
import { Chains, type SavedChains } from "./chains";
import { ed25519 } from "./ed25519";
import { Frontier, Tree, consistent, leafHash } from "./merkle";
import { didKey, goField, isProblem, parseMessage, type Parsed } from "./message";
import { TYPE_ED25519, keyId, parseCheckpoint, parseNote, parseVKey, sealsBy, type Key, type Note } from "./note";
import { parseEntries } from "./page";
import { sha256 } from "./sha256";
import { TILE, tilePath, tilesOf } from "./tiles";

/** Where a verifier reads a swarm's log: the host's public GETs, through the site's proxy in a browser. */
export type Source = {
  checkpoint(): Promise<Uint8Array>;
  entries(from: number, limit: number): Promise<Uint8Array>;
  tile(path: string): Promise<Uint8Array>;
  proof(from: number, to: number): Promise<Uint8Array>;
};

/** What a browser keeps of a swarm it verified, so its next visit checks only what's new against it. */
export type Saved = {
  v: 1;
  swarm: string;
  size: number;
  root: string;
  origin: string;
  at: number;
  frontier: string[];
  chains: SavedChains;
  /** The genesis's witness rule, for a later run that starts past the genesis. */
  witnesses: string[];
  quorum: number;
  /** Saved by a run part way, at a whole tile: its entries checked, but not yet against a root the host signed. */
  partial?: true;
};

export type Reason =
  | "fetch"
  | "page"
  | "hash"
  | "tile"
  | "decode"
  | "canonical"
  | "jws"
  | "key"
  | "signature"
  | "swarm"
  | "genesis"
  | "chain"
  | "root"
  | "checkpoint"
  | "witness"
  | "consistency"
  | "rollback"
  | "final"
  | "seen";

/** What a check found wrong, and where. `more` counts the later findings of the same kind it stands for. */
export type Issue = { reason: Reason; detail: string; entry?: number; tile?: string; who?: string; more?: number };

export type SealResult = { name: string; role: "host" | "witness"; ok: boolean; present: boolean; time?: number };

export type Event =
  | { t: "checkpoint"; size: number; root: string; origin: string; from: number; tiles: { level: number; n: number; w: number }[] }
  | { t: "tile"; level: number; n: number; w: number; state: "pending" | "loading" | "ok" | "bad" }
  | { t: "entries"; done: number; total: number; bytes: number; last?: { index: number; kind: string; author: string } }
  | { t: "root"; ok: boolean; root: string }
  | { t: "seal"; seal: SealResult }
  | { t: "consistency"; ok: boolean; from: number; at: number }
  | { t: "issue"; issue: Issue }
  | { t: "progress"; saved: Saved }
  | { t: "done"; verdict: Verdict };

export type Verdict = {
  /** Everything checked out. */
  ok: boolean;
  /** The check couldn't finish: the host or the proxy didn't answer. Nothing was found wrong. */
  incomplete: boolean;
  size: number;
  root: string;
  origin: string;
  tenure: number;
  /** The entries this run checked, and the size of the log a previous visit had verified, if it started from one. */
  checked: number;
  from: number;
  priorAt?: number;
  /** The size of the log this browser had verified whole before, which the host's consistency proof was checked from. */
  priorSize?: number;
  /** It went on from where an earlier run stopped, rather than from a log this browser had verified whole. */
  resumed?: boolean;
  /** The entries a run that couldn't finish kept, so the next one goes on from there. */
  kept?: number;
  seals: SealResult[];
  quorum: number;
  /** The witnesses' keys came from the index (a vote may have changed them) or from the genesis. */
  witnessesFrom: "index" | "genesis" | "none";
  final: boolean;
  /** Members' own word on the history they saw (their messages' seen), and how much of it matched. */
  vouches: number;
  finals: number;
  issues: Issue[];
  ms: number;
  bytes: number;
  engine: string;
  saved?: Saved;
};

export type Options = {
  swarm: string;
  /** The swarm policy's witness keys and quorum as the index replayed them; the genesis's are used without them. */
  witnesses?: string[];
  quorum?: number;
  /** What this browser last verified whole: the log must still extend it. */
  prior?: Saved;
  /** Where a run that stopped part way got to, past the prior: the run goes on from there when the log still reaches it. */
  resume?: Saved;
  /** Leave nothing to save: a tamper demo's run. */
  dry?: boolean;
  engine?: "noble";
  emit?: (e: Event) => void;
  /** Tiles fetched ahead of the one being checked. */
  ahead?: number;
};

/** Findings of one kind listed before the rest are only counted: one rewritten entry can break many after it. */
const PER_REASON = 5;
/** A run keeps what it has checked every this many tiles, so a closed tab or a host that stops answering costs at most
 * that much of the next run. */
const SAVE_EVERY = 16;

const B32 = "abcdefghijklmnopqrstuvwxyz234567";

/** The self-certifying swarm id: oas1 and the base32 of the genesis entry's leaf. */
export function swarmIdOf(leaf: Uint8Array): string {
  let bits = 0;
  let value = 0;
  let out = "";
  for (const b of leaf) {
    value = ((value << 8) | b) & 0xffff;
    bits += 8;
    while (bits >= 5) {
      out += B32[(value >>> (bits - 5)) & 31];
      bits -= 5;
    }
  }
  if (bits > 0) out += B32[(value << (5 - bits)) & 31];
  return "oas1" + out;
}

const fmt = (n: number) => n.toLocaleString("en-US");

class Fail extends Error {}

/**
 * Verifies a swarm's log the way a member's bridge does, from the swarm id alone: every entry's bytes against its id
 * and the host's tiles, its author's signature and chain, the tree's root against the host's signed checkpoint, the
 * checkpoint's signature by the host key the genesis (or the latest exit) names, and the witnesses' cosignatures
 * against the swarm's witness rule. Given what an earlier run saved, it checks only the entries since, extending the
 * tree it kept, and checks the host's consistency proof between the two checkpoints.
 */
export async function verify(src: Source, o: Options): Promise<Verdict> {
  const t0 = Date.now();
  const emit = o.emit ?? (() => {});
  const ed = await ed25519(o.engine);
  const issues: Issue[] = [];
  const byReason = new Map<Reason, Issue[]>();
  let bytes = 0;
  const issue = (i: Issue) => {
    const list = byReason.get(i.reason) ?? [];
    byReason.set(i.reason, list);
    if (list.length < PER_REASON) {
      list.push(i);
      issues.push(i);
      emit({ t: "issue", issue: i });
    } else list[PER_REASON - 1].more = (list[PER_REASON - 1].more ?? 0) + 1;
  };
  const verdict: Verdict = {
    ok: false,
    incomplete: false,
    size: 0,
    root: "",
    origin: "",
    tenure: 0,
    checked: 0,
    from: 0,
    seals: [],
    quorum: 0,
    witnessesFrom: "none",
    final: false,
    vouches: 0,
    finals: 0,
    issues,
    ms: 0,
    bytes: 0,
    engine: ed.engine,
  };
  const finish = () => {
    verdict.ms = Date.now() - t0;
    verdict.bytes = bytes;
    verdict.ok = !verdict.incomplete && !issues.some((i) => i.reason !== "seen");
    emit({ t: "done", verdict });
    return verdict;
  };
  const get = async (what: string, f: () => Promise<Uint8Array>) => {
    try {
      const b = await f();
      bytes += b.length;
      return b;
    } catch (e) {
      verdict.incomplete = true;
      issue({ reason: "fetch", detail: `couldn't read ${what}: ${e instanceof Error ? e.message : String(e)}` });
      throw new Fail();
    }
  };

  try {
    const rawCp = await get("the host's checkpoint", () => src.checkpoint());
    const note = parseNote(rawCp);
    const cp = typeof note === "string" ? note : parseCheckpoint(note.text);
    if (typeof note === "string" || typeof cp === "string") {
      issue({ reason: "checkpoint", detail: `the host's checkpoint ${typeof note === "string" ? note : cp}` });
      return finish();
    }
    Object.assign(verdict, { size: cp.size, root: b64(cp.root), origin: cp.origin });

    const ours = (x?: Saved) => (x && x.swarm === o.swarm && x.v === 1 ? x : undefined);
    const prior = ours(o.prior)?.partial ? undefined : ours(o.prior);
    // A run that stopped part way goes on from the tile it got to. It proved nothing against a root the host signed, so
    // the log is still held to the prior: a rollback from it or a proof that the log doesn't extend it fails the run. A
    // log now shorter than where the stopped run got goes on from the prior, or from its start.
    const r = ours(o.resume);
    const resume = r?.partial && r.size > (prior?.size ?? 0) && cp.size >= r.size ? r : undefined;
    const start = resume ?? prior;
    if (prior && cp.size < prior.size) {
      issue({ reason: "rollback", detail: `the host's checkpoint went back from ${fmt(prior.size)} entries, which this browser verified, to ${fmt(cp.size)}` });
      return finish();
    }
    if (prior && cp.size === prior.size && b64(cp.root) !== prior.root) {
      issue({ reason: "consistency", detail: `the host signed a different root for the ${fmt(cp.size)} entries this browser verified: it is showing another history` });
      return finish();
    }
    const from = start?.size ?? 0;
    verdict.from = from;
    verdict.priorAt = prior?.at;
    verdict.priorSize = prior?.size;
    verdict.resumed = !!resume;
    const full = !start;
    // The tiles holding an entry past where this run starts: none when the log hasn't grown since.
    const level0 = tilesOf(cp.size).filter((t) => t.level === 0 && t.n * TILE + t.w > from);
    const upper = full ? tilesOf(cp.size).filter((t) => t.level > 0) : [];
    emit({ t: "checkpoint", size: cp.size, root: b64(cp.root), origin: cp.origin, from, tiles: [...level0, ...upper] });

    const chains = start ? Chains.load(start.chains) : new Chains();
    let genesisWitnesses: string[] | undefined = start?.witnesses;
    let genesisQuorum = start?.quorum ?? 0;
    const tree = full ? new Tree() : undefined;
    const frontier = start ? new Frontier(start.size, start.frontier.map((h) => unb64(h)!)) : undefined;
    const roots = new Map<number, Uint8Array>();
    if (prior) roots.set(prior.size, unb64(prior.root)!);
    const rootAt = (n: number) => (tree ? tree.root(n) : roots.get(n));
    const add = (record: Uint8Array) => {
      if (tree) tree.addHash(record);
      else {
        frontier!.addHash(record);
        roots.set(frontier!.size, frontier!.root());
      }
    };
    const size = () => (tree ? tree.size : frontier!.size);
    /** What this browser keeps of the entries checked so far: the tree's right edge and every author's chain, and no
     * root the host signed until the run has checked one. */
    const keep = (): Saved => ({
      v: 1,
      swarm: o.swarm,
      size: size(),
      root: "",
      origin: "",
      at: Date.now(),
      frontier: (tree ? Frontier.of(tree) : frontier!).hashes().map(b64),
      chains: chains.save(),
      witnesses: genesisWitnesses ?? [],
      quorum: genesisQuorum,
    });
    /** Set once an entry's bytes differ from what the host's tree holds: members' seen after it can only echo that. */
    let diverged = false;

    // Pages and tiles are fetched a few ahead of the one being checked, which goes in order: chains and the tree do.
    const fetches = level0.map((t) => {
      let p: Promise<[Uint8Array, Uint8Array]> | undefined;
      return () =>
        (p ??= (emit({ t: "tile", ...t, state: "loading" }),
        Promise.all([
          get(`entries ${fmt(t.n * TILE)} to ${fmt(t.n * TILE + t.w - 1)}`, () => src.entries(t.n * TILE, t.w)),
          get(`tile ${tilePath(0, t.n, t.w)}`, () => src.tile(tilePath(0, t.n, t.w))),
        ])));
    });
    const ahead = o.ahead ?? 4;
    let done = 0;
    for (let k = 0; k < level0.length; k++) {
      for (let j = k; j < Math.min(level0.length, k + ahead); j++) fetches[j]().catch(() => {});
      const t = level0[k];
      const [page, tile] = await fetches[k]();
      const entries = parseEntries(page);
      const where = tilePath(0, t.n, t.w);
      let bad = false;
      if (typeof entries !== "string" && entries.length < t.w && tile.length === t.w * 32) {
        // The host signed a checkpoint it doesn't serve every entry of yet: a replica behind it, say. Nothing is wrong.
        verdict.incomplete = true;
        issue({
          reason: "fetch",
          tile: where,
          detail: `the host served ${fmt(entries.length)} of the ${fmt(t.w)} entries from #${fmt(t.n * TILE)} that its checkpoint covers`,
        });
        emit({ t: "tile", ...t, state: "pending" });
        return finish();
      }
      if (typeof entries === "string" || entries.length !== t.w || tile.length !== t.w * 32) {
        issue({
          reason: "page",
          tile: where,
          detail:
            typeof entries === "string"
              ? `the host's page of entries from ${fmt(t.n * TILE)} doesn't parse: ${entries}`
              : `the host served ${entries.length} entries and ${tile.length / 32} hashes for tile ${where}, not ${t.w}`,
        });
        emit({ t: "tile", ...t, state: "bad" });
        return finish();
      }
      const skip = Math.max(0, from - t.n * TILE);
      const todo = entries.slice(skip);
      const parsed: (Parsed | undefined)[] = [];
      const sigs: Promise<boolean>[] = [];
      for (const e of todo) {
        const p = parseMessage(e.message);
        if (isProblem(p)) {
          parsed.push(undefined);
          sigs.push(Promise.resolve(true));
          issue({ reason: p.reason, entry: e.index, detail: `entry #${fmt(e.index)} ${p.detail}` });
          bad = true;
        } else {
          parsed.push(p);
          sigs.push(ed.verify(p.publicKey, p.signingInput, p.signature));
        }
      }
      const verified = await Promise.all(sigs);
      for (let j = 0; j < todo.length; j++) {
        const e = todo[j];
        const at = t.n * TILE + skip + j;
        if (e.index !== at) {
          issue({ reason: "page", entry: at, detail: `the host served entry #${fmt(e.index)} where #${fmt(at)} belongs` });
          bad = true;
        }
        const leaf = sha256(e.message);
        const id = "sha256:" + hex(leaf);
        if (e.id !== id) {
          issue({ reason: "hash", entry: at, detail: `entry #${fmt(at)}'s bytes hash to ${id.slice(0, 19)}…, not the ${e.id.slice(0, 19)}… its host gave` });
          bad = diverged = true;
        }
        const record = leafHash(leaf);
        if (!equal(record, tile.subarray((at - t.n * TILE) * 32, (at - t.n * TILE + 1) * 32))) {
          issue({ reason: "tile", entry: at, tile: where, detail: `the host's tile ${where} holds another hash for entry #${fmt(at)} than its bytes give` });
          bad = diverged = true;
        }
        const p = parsed[j];
        if (p) {
          if (!verified[j]) {
            issue({ reason: "signature", entry: at, who: p.meta.author, detail: `entry #${fmt(at)} doesn't carry its author's signature: ${p.meta.author}'s key doesn't verify these bytes` });
            bad = true;
          }
          if (at === 0) {
            if (p.kind === "swarm.genesis" && swarmIdOf(leaf) !== o.swarm) {
              issue({ reason: "genesis", entry: 0, detail: `the genesis gives swarm ${swarmIdOf(leaf).slice(0, 16)}…, not ${o.swarm.slice(0, 16)}…, the swarm this page is about` });
              bad = true;
            }
            const w = genesisRule(p.action);
            genesisWitnesses = w.witnesses;
            genesisQuorum = w.quorum;
          } else if (p.meta.swarm !== o.swarm) {
            issue({ reason: "swarm", entry: at, detail: `entry #${fmt(at)} is a message for another swarm` });
            bad = true;
          }
          const tenure = chains.tenure;
          // An entry whose bytes don't match its id is reported already; its author's chain goes on from the id the
          // host gave, which is the one the author's next entry names.
          const wrong = chains.apply(at, e.id === id ? id : e.id, p);
          if (wrong) {
            issue({ reason: at === 0 ? "genesis" : "chain", entry: at, who: p.meta.author, detail: `entry #${fmt(at)}: ${wrong}` });
            bad = true;
          } else {
            const seen = diverged ? "" : checkSeen(p, at, tenure, chains.tenureBase, rootAt);
            if (seen === true) verdict.vouches++;
            else if (seen) issue({ reason: "seen", entry: at, who: p.meta.author, detail: `entry #${fmt(at)}: ${p.meta.author} ${seen}` });
            if (p.kind === "checkpoint.final") {
              const why = await checkFinal(p, at, o, genesisWitnesses, chains, rootAt, ed);
              if (why) {
                issue({ reason: "final", entry: at, detail: `entry #${fmt(at)} logs a final checkpoint that ${why}` });
                bad = true;
              } else verdict.finals++;
            }
          }
        }
        add(record);
        done++;
      }
      verdict.checked = done;
      if (!o.dry && (k + 1) % SAVE_EVERY === 0 && k < level0.length - 1 && !issues.some((i) => i.reason !== "seen")) {
        emit({ t: "progress", saved: { ...keep(), partial: true } });
        verdict.kept = size();
      }
      const last = parsed[parsed.length - 1];
      emit({
        t: "entries",
        done,
        total: cp.size - from,
        bytes,
        last: last ? { index: t.n * TILE + t.w - 1, kind: last.kind, author: last.meta.author } : undefined,
      });
      emit({ t: "tile", ...t, state: bad ? "bad" : "ok" });
    }

    if (size() !== cp.size) throw new Error(`checked ${size()} entries of ${cp.size}`);
    const root = tree ? tree.root() : frontier!.root();
    const rootOk = equal(root, cp.root);
    emit({ t: "root", ok: rootOk, root: b64(root) });
    if (!rootOk)
      issue({
        reason: "root",
        detail: `the ${fmt(cp.size)} entries make a tree whose root is ${b64(root).slice(0, 12)}…, not the ${b64(cp.root).slice(0, 12)}… the host signed`,
      });

    for (const t of upper) {
      emit({ t: "tile", ...t, state: "loading" });
      const where = tilePath(t.level, t.n, t.w);
      const data = await get(`tile ${where}`, () => src.tile(where));
      let ok = data.length === t.w * 32;
      for (let j = 0; ok && j < t.w; j++) ok = equal(data.subarray(j * 32, j * 32 + 32), tree!.subtree(8 * t.level, t.n * TILE + j));
      if (!ok) issue({ reason: "tile", tile: where, detail: `the host's tile ${where} doesn't hold the hashes of the subtrees its entries make` });
      emit({ t: "tile", ...t, state: ok ? "ok" : "bad" });
    }

    if (prior && cp.size > prior.size) {
      const raw = await get("the host's consistency proof", () => src.proof(prior.size, cp.size));
      let proof: Uint8Array[] | undefined;
      try {
        const list = JSON.parse(new TextDecoder().decode(raw));
        proof = Array.isArray(list) ? list.map((h) => unb64(String(h))).filter((h): h is Uint8Array => !!h && h.length === 32) : undefined;
        if (proof && proof.length !== list.length) proof = undefined;
      } catch {
        proof = undefined;
      }
      const ok = !!proof && consistent(prior.size, cp.size, unb64(prior.root)!, cp.root, proof);
      emit({ t: "consistency", ok, from: prior.size, at: prior.at });
      if (!ok)
        issue({ reason: "consistency", detail: `the host's proof doesn't show its log of ${fmt(cp.size)} entries extends the ${fmt(prior.size)} this browser verified` });
    }

    verdict.tenure = chains.tenure;
    const hostName = cp.origin.split("/s/")[0];
    const wantOrigin = `${hostName}/s/${o.swarm}/${chains.tenure}`;
    const hostPub = didKey(chains.host.key);
    if (cp.origin !== wantOrigin) issue({ reason: "checkpoint", detail: `the checkpoint is for ${cp.origin}, not this swarm's log, ${wantOrigin}` });
    const hostKey: Key | undefined = hostPub && hostName ? { name: hostName, type: TYPE_ED25519, keyId: keyId(hostName, TYPE_ED25519, hostPub), pub: hostPub, vkey: "" } : undefined;
    const hostSeals = hostKey ? await sealsBy(note, hostKey, ed, false) : [];
    const hostSeal: SealResult = { name: hostName, role: "host", ok: hostSeals.some((s) => s.ok), present: hostSeals.length > 0 };
    verdict.seals.push(hostSeal);
    emit({ t: "seal", seal: hostSeal });
    if (!hostSeal.ok)
      issue({
        reason: "checkpoint",
        who: hostName,
        detail: hostSeal.present ? "the host's signature on its checkpoint doesn't verify" : `the checkpoint isn't signed by the host's key, which ${chains.tenure ? "the latest exit" : "the genesis"} names`,
      });

    // The index's rule is used only where it differs from the genesis's: a policy vote changed it, which this doesn't replay.
    const fromIndex = !!o.witnesses && !sameRule(o.witnesses, o.quorum ?? 0, genesisWitnesses ?? [], genesisQuorum);
    const witnesses = (fromIndex ? o.witnesses : genesisWitnesses) ?? [];
    verdict.witnessesFrom = fromIndex ? "index" : witnesses.length ? "genesis" : "none";
    verdict.quorum = Math.min((fromIndex ? o.quorum : genesisQuorum) || witnesses.length, witnesses.length);
    let cosigned = 0;
    for (const vk of witnesses) {
      const key = parseVKey(vk);
      const name = key?.name ?? vk.split("+")[0];
      const seals = key ? await sealsBy(note, key, ed, true) : [];
      const good = seals.find((s) => s.ok);
      const seal: SealResult = { name, role: "witness", ok: !!good, present: seals.length > 0, time: (good ?? seals[0])?.time };
      verdict.seals.push(seal);
      emit({ t: "seal", seal });
      if (good) cosigned++;
      else if (seal.present) issue({ reason: "witness", who: name, detail: `the cosignature of ${name} on the checkpoint doesn't verify under its key` });
    }
    verdict.final = witnesses.length > 0 && cosigned >= verdict.quorum;

    if (!o.dry && !issues.some((i) => i.reason !== "seen")) verdict.saved = { ...keep(), root: b64(cp.root), origin: cp.origin };
    return finish();
  } catch (e) {
    if (!(e instanceof Fail)) {
      verdict.incomplete = true;
      issue({ reason: "fetch", detail: `the check stopped: ${e instanceof Error ? e.message : String(e)}` });
    }
    return finish();
  }
}

/** The witnesses and quorum a genesis's policy sets, as the rules read them: none before rules 3. */
export function genesisRule(action: Record<string, unknown>): { witnesses: string[]; quorum: number } {
  const rules = goField(action, "rules");
  const policy = goField(action, "policy");
  const list = goField(policy, "witnesses");
  const quorum = goField(policy, "witness_quorum");
  if (typeof rules !== "number" || rules < 3) return { witnesses: [], quorum: 0 };
  return { witnesses: Array.isArray(list) ? list.map((w) => String(goField(w, "vkey") ?? "")) : [], quorum: typeof quorum === "number" ? quorum : 0 };
}

/** Two witness rules that count the same cosigners the same way: a quorum of 0 is all of them. */
function sameRule(a: string[], qa: number, b: string[], qb: number): boolean {
  const n = (q: number, l: string[]) => Math.min(q || l.length, l.length);
  const sb = new Set(b);
  return a.length === b.length && new Set(a).size === sb.size && a.every((k) => sb.has(k)) && n(qa, a) === n(qb, b);
}

/** A member's seen, "<size> <root> [<tenure>]": true when it matches the log, else what's wrong, or "" to skip. */
function checkSeen(p: Parsed, index: number, tenure: number, tenureBase: number, rootAt: (n: number) => Uint8Array | undefined): true | string {
  const f = (p.meta.seen ?? "").split(/\s+/).filter(Boolean);
  if (f.length < 2 || p.meta.author === "host") return "";
  const size = Number(f[0]);
  if (!/^\d+$/.test(f[0]) || !Number.isSafeInteger(size)) return "";
  const seenTenure = f.length > 2 ? Number(f[2]) : -1;
  if (f.length > 2 && !/^-?\d+$/.test(f[2])) return "";
  if (seenTenure > tenure || (seenTenure !== tenure && size > tenureBase)) return "";
  if (size > index) return `says it had verified ${fmt(size)} entries, but its message is entry #${fmt(index)}`;
  const root = rootAt(size);
  if (!root) return "";
  return b64(root) === f[1] ? true : `says it verified a root at size ${fmt(size)} that isn't this log's: the host may have shown it another history`;
}

/** A logged checkpoint.final: signed by the host, cosigned by the witness rule, and committing to this log. */
async function checkFinal(
  p: Parsed,
  index: number,
  o: Options,
  genesisWitnesses: string[] | undefined,
  chains: Chains,
  rootAt: (n: number) => Uint8Array | undefined,
  ed: Awaited<ReturnType<typeof ed25519>>,
): Promise<string> {
  const text = goField(p.action, "note");
  const raw = typeof text === "string" ? new TextEncoder().encode(text) : undefined;
  const note: Note | string = raw ? parseNote(raw) : "has no note";
  if (typeof note === "string") return note;
  const cp = parseCheckpoint(note.text);
  if (typeof cp === "string") return cp;
  const hostPub = didKey(chains.host.key);
  const name = cp.origin.split("/s/")[0];
  if (!hostPub || cp.origin !== `${name}/s/${o.swarm}/${chains.tenure}`) return "is for another log";
  const seals = await sealsBy(note, { name, type: TYPE_ED25519, keyId: keyId(name, TYPE_ED25519, hostPub), pub: hostPub, vkey: "" }, ed, false);
  if (!seals.some((s) => s.ok)) return "the host didn't sign";
  const witnesses = [...new Set([...(o.witnesses ?? []), ...(genesisWitnesses ?? [])])];
  let n = 0;
  for (const vk of witnesses) {
    const key = parseVKey(vk);
    if (key && (await sealsBy(note, key, ed, true)).some((s) => s.ok)) n++;
  }
  if (witnesses.length && n === 0) return "no witness cosigned";
  if (cp.size > index) return `covers ${fmt(cp.size)} entries though it is entry #${fmt(index)}`;
  const root = rootAt(cp.size);
  if (root && !equal(root, cp.root)) return `commits to a root at size ${fmt(cp.size)} other than this log's`;
  return "";
}
