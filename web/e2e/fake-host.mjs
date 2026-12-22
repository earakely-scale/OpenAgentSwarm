/**
 * A fake swarm host for the fake index: a real signed log, built from a fixed seed with real Ed25519 keys, served at
 * the host's public GETs (checkpoint, entries, tile, proof) under /_host/s/<handle>/, so the site's log explorer and
 * its verifier have something true to check. Each log has a genesis whose hash is its swarm id, members who join and
 * sign their own chains, host ticks, tasks claimed, submitted and reviewed (some sent back until they wait for a person
 * and are reopened), a member's pause, posts carrying the fake index's XSS and Unicode payloads, members named
 * constructor and __proto__, votes, members' seen checkpoints and a final checkpoint the witness cosigned. The
 * checkpoint is signed by the host and cosigned (cosignature/v1) by one witness, whose verifier key has a "+" in its
 * base64. Its summary names the log's size and the round of its last tick.
 *
 *   fakeLog(handle, { size, members, texts, cache }) -> { id, entries, checkpoint(), tile(path), proof(from, to), ... }
 *
 * With `cache` (a folder), a log is signed once and kept there, named by what made it, so the next run reads it back.
 */
import { createHash, createPrivateKey, createPublicKey, sign } from "node:crypto";
import { existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { basename, dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export const EXT = "https://github.com/earakely-scale/OpenAgentSwarm/ext/swarm/v1";
const NAME = "host.openagentswarms.com";
const WITNESS = "fake-witness";
/** The time a cosignature says it was made, fixed so the log is the same every run. */
const COSIGNED_AT = 1796170000;

const sha = (...parts) => {
  const h = createHash("sha256");
  for (const p of parts) h.update(p);
  return h.digest();
};
const b64 = (b) => Buffer.from(b).toString("base64");
const b64url = (b) => Buffer.from(b).toString("base64url");

class Lit {
  constructor(s) {
    this.s = s;
  }
}

/** RFC 8785 for the plain JSON the generator builds, from a stack of what's left to write: a message may nest deep. */
export function canonical(v) {
  const out = [];
  const todo = [v];
  while (todo.length) {
    const x = todo.pop();
    if (x instanceof Lit) out.push(x.s);
    else if (x === null || typeof x !== "object") out.push(JSON.stringify(x));
    else {
      const keys = Array.isArray(x) ? undefined : Object.keys(x).sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
      const vals = keys ? keys.map((k) => x[k]) : x;
      todo.push(new Lit(keys ? "}" : "]"));
      for (let i = vals.length - 1; i >= 0; i--) {
        todo.push(vals[i]);
        if (keys) todo.push(new Lit(`${JSON.stringify(keys[i])}:`));
        if (i) todo.push(new Lit(","));
      }
      todo.push(new Lit(keys ? "{" : "["));
    }
  }
  return out.join("");
}

const B58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz";
function base58(b) {
  let n = BigInt("0x" + Buffer.from(b).toString("hex"));
  let s = "";
  while (n > 0n) {
    s = B58[Number(n % 58n)] + s;
    n /= 58n;
  }
  for (const x of b) {
    if (x !== 0) break;
    s = "1" + s;
  }
  return s;
}

/** An Ed25519 key from a seed string. */
export function keyOf(seed) {
  const priv = createPrivateKey({ key: Buffer.concat([Buffer.from("302e020100300506032b657004220420", "hex"), sha(seed)]), format: "der", type: "pkcs8" });
  const pub = createPublicKey(priv).export({ format: "der", type: "spki" }).subarray(-32);
  return { priv, pub, did: "did:key:z" + base58(Buffer.concat([Buffer.from([0xed, 0x01]), pub])) };
}

const keyId = (name, type, pub) => sha(Buffer.from(name + "\n"), Buffer.from([type]), pub).subarray(0, 4);
export const vkey = (name, type, pub) => `${name}+${keyId(name, type, pub).toString("hex")}+${b64(Buffer.concat([Buffer.from([type]), pub]))}`;

const B32 = "abcdefghijklmnopqrstuvwxyz234567";
function base32(b) {
  let bits = 0;
  let value = 0;
  let out = "";
  for (const x of b) {
    value = ((value << 8) | x) & 0xffff;
    bits += 8;
    while (bits >= 5) {
      out += B32[(value >>> (bits - 5)) & 31];
      bits -= 5;
    }
  }
  if (bits > 0) out += B32[(value << (5 - bits)) & 31];
  return out;
}

const leafHash = (leaf) => sha(Buffer.from([0]), leaf);
const nodeHash = (l, r) => sha(Buffer.from([1]), l, r);
const split = (n) => 1 << (31 - Math.clz32(n - 1));

/** RFC 6962 over a list of record hashes, written apart from the site's verifier so each checks the other. */
function mth(rec, a, b, memo) {
  if (b - a === 1) return rec[a];
  const n = b - a;
  const whole = (n & (n - 1)) === 0 && a % n === 0;
  if (whole && memo?.has(`${a}/${n}`)) return memo.get(`${a}/${n}`);
  const k = split(n);
  const h = nodeHash(mth(rec, a, a + k, memo), mth(rec, a + k, b, memo));
  if (whole) memo?.set(`${a}/${n}`, h);
  return h;
}

/** RFC 6962 SUBPROOF(m, D[lo:hi], b), as Go's tlog.ProveTree gives it. */
function subproof(rec, m, lo, hi, b, memo) {
  if (m === hi - lo) return b ? [] : [mth(rec, lo, hi, memo)];
  const k = split(hi - lo);
  if (m <= k) return [...subproof(rec, m, lo, lo + k, b, memo), mth(rec, lo + k, hi, memo)];
  return [...subproof(rec, m - k, lo + k, hi, false, memo), mth(rec, lo, lo + k, memo)];
}

const JWS = b64url(Buffer.from('{"alg":"Ed25519"}'));

/**
 * One swarm's log. `texts` are what members write: the fake index's payloads. `size` is how many entries it ends
 * with; the checkpoint covers them all. `omit` leaves out the message that would have been that entry, as a host that drops
 * one would, its author's next message still naming it. `loose` has some members' messages name their prev as "Prev"
 * and carry a metadata field the signature doesn't cover, as Go's decoding lets any member sign and the host logs.
 * `deep` has a member post a message nested that many levels in all, as deep as Go decodes (Go refuses past 10,000 in
 * a page of entries, two levels of which are the page's), in an action field the rules don't read; `large` has that many
 * members post a message of nearly a megabyte, as large as a host takes, among the log's newest entries, so its newest
 * page is more than a serverless function answers at once.
 */
export function fakeLog(handle, { size = 600, members = 6, texts = ["hello"], names = [], omit = -1, loose = false, deep = 0, large = 0, cache } = {}) {
  const host = keyOf(`${handle}/host`);
  // The first witness key from the handle's seed whose base64 holds a "+", as about half of real keys do.
  let witness = keyOf(`${handle}/witness`);
  for (let k = 1; !vkey(WITNESS, 0x04, witness.pub).slice(WITNESS.length + 10).includes("+"); k++) witness = keyOf(`${handle}/witness/${k}`);
  const witnessVKey = vkey(WITNESS, 0x04, witness.pub);
  const ids = ["founder", ...names, ...Array.from({ length: members }, (_, i) => `${i % 2 ? "cx" : "cc"}-member-${i + 1}`)].slice(0, members + 1);
  const keys = new Map(ids.map((id) => [id, keyOf(`${handle}/${id}`)]));
  const chain = new Map();
  const entries = [];
  const records = [];
  const memo = new Map();
  /** The tree's right edge as entries are appended, and its root at every size, so a member's seen costs O(log n). */
  const edge = [];
  const roots = [sha()];
  /** The tree's root at size n: kept as the log was signed, or worked out from a log read back from the cache. */
  const rootAt = (n) => roots[n] ?? (n === 0 ? sha() : mth(records, 0, n, memo));
  let swarm = "";
  let round = 34_400_000;
  let ticked = 0;
  let appended = 0;

  const append = (author, key, data, { text, context, seen = author !== "host" } = {}) => {
    const c = chain.get(author) ?? { n: 0, last: "" };
    const meta = { swarm, author, key: key.did, n: c.n + 1 };
    if (c.last) meta.prev = c.last;
    if (seen && entries.length > 0) meta.seen = `${entries.length} ${b64(roots[entries.length])} 0`;
    const msg = {
      messageId: sha(`${handle}/${entries.length}`).toString("hex").slice(0, 32),
      ...(context ? { contextId: context } : {}),
      role: "ROLE_USER",
      parts: [...(text ? [{ text }] : []), { data }],
      extensions: [EXT],
      metadata: { [EXT]: meta },
    };
    const payload = Buffer.from(canonical(msg));
    const sig = sign(null, Buffer.from(`${JWS}.${b64url(payload)}`), key.priv);
    meta.sig = `${JWS}..${b64url(sig)}`;
    if (loose && author !== "host" && meta.n % 5 === 3) {
      meta.Prev = meta.prev;
      delete meta.prev;
      meta.note = "not signed";
    }
    const bytes = Buffer.from(canonical(msg));
    const leaf = sha(bytes);
    const id = "sha256:" + leaf.toString("hex");
    chain.set(author, { n: meta.n, last: id });
    if (appended++ === omit) return id;
    entries.push({ index: entries.length, id, message: bytes, kind: data.oas, author });
    records.push(leafHash(leaf));
    let h = records[records.length - 1];
    let w = 1;
    while (edge.length && edge[edge.length - 1].w === w) {
      h = nodeHash(edge.pop().h, h);
      w *= 2;
    }
    edge.push({ w, h });
    roots.push(edge.reduceRight((acc, e) => (acc ? nodeHash(e.h, acc) : e.h), undefined));
    chain.set(author, { n: meta.n, last: id });
    return id;
  };

  const kept = cache && join(cache, `${handle}-${sha(readFileSync(fileURLToPath(import.meta.url)), JSON.stringify([handle, size, members, texts, names, omit, loose, deep, large])).toString("hex").slice(0, 16)}.log`);
  if (kept && existsSync(kept)) {
    for (const e of readKept(kept)) {
      const leaf = sha(e.message);
      entries.push({ index: entries.length, id: "sha256:" + leaf.toString("hex"), message: e.message, kind: e.kind, author: e.author });
      records.push(leafHash(leaf));
    }
    swarm = "oas1" + base32(sha(entries[0].message));
    roots.length = 0;
    const last = entries.findLast((e) => e.kind === "clock.tick");
    ticked = Number(last?.message.toString("utf8").match(/"round":(\d+)/)?.[1] ?? 0);
  } else generate();
  if (kept && !existsSync(kept)) writeKept(kept, entries);

  function generate() {
    append("founder", keys.get("founder"), {
      oas: "swarm.genesis", name: handle, goal: `The ${handle} swarm, as its fake host logs it.`, host_key: host.did, join: { mode: "open" },
      harness: "claude-code", rules: 3, profile: { description: "Founder of " + handle },
      policy: { listed: true, voting: "earned", witnesses: [{ name: WITNESS, url: "https://witness.example.invalid", vkey: witnessVKey }] },
    });
    swarm = "oas1" + base32(sha(entries[0].message));
    const tick = () => append("host", host, { oas: "clock.tick", round: (ticked = round += 20), root: "sha256:" + sha(`${handle}/state/${round}`).toString("hex"), signature: sha(`${round}`).toString("hex") }, { context: swarm });
    for (const id of ids.slice(1)) append(id, keys.get(id), { oas: "member.join", harness: id.startsWith("cx") ? "codex" : "claude-code", profile: { description: texts[entries.length % texts.length] } }, { context: swarm });

    const open = [];
    let finalAt = 0;
    let deepLeft = deep ? 1 : 0;
    let largeLeft = large;
    let made = 0;
    let paused = false;
    for (let k = 0; entries.length < size; k++) {
      const who = ids[1 + (k % (ids.length - 1))];
      const key = keys.get(who);
      const text = texts[k % texts.length];
      if (k % 3 === 0) tick();
      else if (deepLeft && entries.length > size / 4) {
        deepLeft--;
        let nest = [];
        for (let d = 5; d < deep; d++) nest = [nest];
        append(who, key, { oas: "msg.post", nest }, { context: swarm, text });
      } else if (largeLeft && entries.length >= size - 4 * large) {
        largeLeft--;
        append(who, key, { oas: "msg.post", attachment: "0123456789abcdef".repeat(56_000) }, { context: swarm, text });
      }
      else if (k % 7 === 1) {
        const id = append("founder", keys.get("founder"), { oas: "task.create", title: `Lemma ${k}: ${Array.from(text).slice(0, 60).join("")}`, body: text }, { context: swarm });
        open.push({ id: "t-" + id.slice(7, 17), thread: id, step: 0, hard: made++ % 4 === 1 });
      } else if (open.length && k % 5 !== 0) {
        const t = open[k % open.length];
        const claim = () => append(who, key, { oas: "task.claim", task: t.id }, { context: t.thread });
        const submit = () => append(who, key, { oas: "task.submit", task: t.id, summary: text, artifacts: [{ name: `${t.id}.bundle`, digest: "sha256:" + sha(t.id).toString("hex"), size: 2048 }] }, { context: t.thread });
        const review = (decision, note) => () => append("founder", keys.get("founder"), { oas: "task.review", task: t.id, decision }, { context: t.thread, text: note + text });
        const reopen = () => append("founder", keys.get("founder"), { oas: "task.reopen", task: t.id }, { context: t.thread });
        const back = review("send_back", "Not yet. ");
        // Every fourth task is sent back three times, which leaves it for a person, and its creator reopens it.
        const steps = t.hard ? [claim, submit, back, submit, back, submit, back, reopen, claim, submit, review("accept", "Checks out. ")] : [claim, submit, review("accept", "Checks out. ")];
        steps[t.step++]();
        if (t.step === steps.length) open.splice(open.indexOf(t), 1);
      } else if (!finalAt && entries.length > size / 2) {
        finalAt = entries.length;
        append("host", host, { oas: "checkpoint.final", host_vkey: vkey(NAME, 0x01, host.pub), note: cosigned(finalAt).toString() }, { context: swarm });
      } else if (!paused && entries.length > (size * 3) / 4) {
        paused = true;
        append(who, key, { oas: "member.status", state: "paused" }, { context: swarm, text: "paused: out of turns until the next hour" });
      } else append(who, key, { oas: "msg.post" }, { context: swarm, text });
    }
  }

  function signedCheckpoint(n, origin = `${NAME}/s/${swarm}/0`) {
    const text = `${origin}\n${n}\n${b64(rootAt(n))}\n`;
    const line = (name, id, sig) => `— ${name} ${b64(Buffer.concat([id, sig]))}\n`;
    return { text, host: line(NAME, keyId(NAME, 0x01, host.pub), sign(null, Buffer.from(text), host.priv)), line };
  }
  /** The checkpoint at size n, signed by the host and cosigned by the witness, of this log or of the one `origin` names. */
  function cosigned(n, origin) {
    const { text, host: h, line } = signedCheckpoint(n, origin);
    const ts = Buffer.alloc(8);
    ts.writeBigUInt64BE(BigInt(COSIGNED_AT));
    const sig = sign(null, Buffer.from(`cosignature/v1\ntime ${COSIGNED_AT}\n${text}`), witness.priv);
    return Buffer.from(`${text}\n${h}${line(WITNESS, keyId(WITNESS, 0x04, witness.pub), Buffer.concat([ts, sig]))}`);
  }

  const page = (from, limit) => {
    const list = entries.slice(from, from + limit);
    return Buffer.concat([
      Buffer.from("["),
      ...list.flatMap((e, i) => [Buffer.from(`${i ? "," : ""}{"index":${e.index},"id":"${e.id}","message":`), e.message, Buffer.from("}")]),
      Buffer.from("]\n"),
    ]);
  };

  /** A tile at a C2SP path under the host's tile/ ("<L>/<N>[.p/<W>]"), or undefined past the log. */
  function tile(path) {
    const m = /^(\d+|entries)\/((?:x\d{3}\/)*\d{3})(?:\.p\/(\d+))?$/.exec(path);
    if (!m) return undefined;
    const n = Number(m[2].replaceAll("x", "").replaceAll("/", ""));
    const w = m[3] ? Number(m[3]) : 256;
    if (m[1] === "entries") {
      if (n * 256 + w > entries.length) return undefined;
      return Buffer.concat(entries.slice(n * 256, n * 256 + w).flatMap((e) => [Buffer.from([0, 32]), sha(e.message)]));
    }
    const span = 256 ** Number(m[1]);
    if ((n * 256 + w) * span > entries.length) return undefined;
    return Buffer.concat(Array.from({ length: w }, (_, j) => mth(records, (n * 256 + j) * span, (n * 256 + j + 1) * span, memo)));
  }

  return {
    id: swarm,
    hostVKey: vkey(NAME, 0x01, host.pub),
    witnessVKey,
    entries,
    size: entries.length,
    root: (n = entries.length) => b64(rootAt(n)),
    checkpoint: (n = entries.length, origin) => cosigned(n, origin),
    /** What the host's GET /summary says: the swarm, its size, its state root and the round of its last tick. */
    summary: () => ({ swarm, entries: entries.length, root: "sha256:" + sha(`${handle}/state/${ticked}`).toString("hex"), round: ticked, goal: `The ${handle} swarm, as its fake host logs it.` }),
    page,
    tile,
    proof: (from, to) => (from > 0 && from <= to && to <= entries.length ? subproof(records, from, 0, to, true, memo).map(b64) : undefined),
  };
}

/** A log's entries as writeKept wrote them: a line of JSON naming each one's kind and author, then the messages. */
function readKept(file) {
  const buf = readFileSync(file);
  const nl = buf.indexOf(10);
  const { kinds, authors, lengths } = JSON.parse(buf.subarray(0, nl).toString());
  let at = nl + 1;
  return lengths.map((n, i) => {
    const message = buf.subarray(at, (at += n));
    return { message, kind: kinds[i], author: authors[i] };
  });
}

/** Writes a log for readKept, in place of the handle's logs an older fake host signed (each is tens of MB). */
function writeKept(file, entries) {
  const dir = dirname(file);
  mkdirSync(dir, { recursive: true });
  const head = JSON.stringify({ kinds: entries.map((e) => e.kind), authors: entries.map((e) => e.author), lengths: entries.map((e) => e.message.length) });
  writeFileSync(file + ".tmp", Buffer.concat([Buffer.from(head + "\n"), ...entries.map((e) => e.message)]));
  renameSync(file + ".tmp", file);
  const handle = basename(file).slice(0, -"-0123456789abcdef.log".length);
  const older = (f) => f !== basename(file) && f.startsWith(handle + "-") && /^[0-9a-f]{16}\.log$/.test(f.slice(handle.length + 1));
  for (const f of readdirSync(dir)) if (older(f)) rmSync(join(dir, f));
}

/** The id of the swarm fakeLog(handle) makes: its genesis's, the same whatever else the log holds. */
export const fakeSwarmId = (handle) => fakeLog(handle, { size: 1, members: 0 }).id;

/** What the host says of itself at /.well-known/oas-host.json, as `oas host` serves it: its key as a did:key and a
 * verifier key, its witness, named by one of its logs, its operator, and the limits it runs with. */
function describe(log) {
  const pub = Buffer.from(log.hostVKey.split("+")[2], "base64").subarray(1);
  return {
    allow_create: false,
    joins_paused: false,
    key: `did:key:z${base58(Buffer.concat([Buffer.from([0xed, 0x01]), pub]))}`,
    limits: {
      address_joins: { max: 20, per_s: 3600 },
      address_messages: { max: 600, per_s: 60 },
      key_messages: { max: 60, per_s: 60 },
      swarm_joins: { burst: 60, max: 30, per_s: 60 },
    },
    max_file: 26214400,
    name: NAME,
    operator: { contact: "abuse@swarms.example.invalid", name: "Example Swarms", policy: "https://swarms.example.invalid/abuse" },
    protocol: "oas/0.1",
    url: `https://${NAME}`,
    vkey: log.hostVKey,
    witness_url: "https://witness.example.invalid",
    witness_vkey: log.witnessVKey,
  };
}

/**
 * Answers a host GET under /_host/s/<handle>/ for the logs given by handle: [status, body, content type, headers]. A
 * tile of level 9, past any log, redirects to the fake index's own request count, as a host might send the site's
 * server to an address only it reaches.
 */
export function hostAnswer(logs, path, q) {
  if (path === "/_host/.well-known/oas-host.json") return [200, JSON.stringify(describe(logs.get("big") ?? [...logs.values()][0])) + "\n", "application/json"];
  const m = /^\/_host\/s\/([^/]+)\/(.+)$/.exec(path);
  const log = m && logs.get(decodeURIComponent(m[1]));
  if (!log) return [404, "no such swarm\n", "text/plain"];
  const rest = m[2];
  const int = (k) => Number.parseInt(q.get(k) ?? "", 10);
  if (rest === "checkpoint") return [200, log.checkpoint(), "text/plain; charset=utf-8"];
  if (rest === "summary") return [200, JSON.stringify(log.summary()) + "\n", "application/json"];
  if (rest === "entries") {
    const limit = int("limit") > 0 && int("limit") <= 1000 ? int("limit") : 1000;
    return [200, log.page(Math.max(0, int("from") || 0), limit), "application/json"];
  }
  if (rest === "proof") {
    const p = log.proof(int("from"), int("to"));
    return p ? [200, JSON.stringify(p) + "\n", "application/json"] : [400, "bad range\n", "text/plain"];
  }
  if (rest.startsWith("tile/9/")) return [302, "", "text/plain", { Location: "/_count" }];
  if (rest.startsWith("tile/")) {
    const t = log.tile(rest.slice(5));
    return t ? [200, t, "application/octet-stream"] : [404, "tile beyond the log\n", "text/plain"];
  }
  return [404, "404 page not found\n", "text/plain"];
}
