#!/usr/bin/env node
/**
 * Checks the in-browser verifier (lib/verify) in Node: SHA-256 against node:crypto, a fake host's whole log verifying
 * with both Ed25519 engines, a later run checking only what's new, every tamper a host could try failing with the
 * reason it should, messages as deep and as large as a member may log them, the pass-through read as the browser
 * reads it, and the log's pages reading an action as the rules do. Given a host's swarm (`--host https://host/s/<handle> --swarm oas1…`), it also verifies that live
 * log; given a folder of a host's saved answers (`--dir`), that copy: checkpoint, entries-<from>.json pages, tiles/.
 *
 *   node scripts/verify-check.mjs [--host URL --swarm ID] [--dir DIR --swarm ID]      (from web/)
 */
import assert from "node:assert/strict";
import { createHash, createPrivateKey, randomBytes, sign } from "node:crypto";
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import ts from "typescript";
import { canonical, EXT, fakeLog, keyOf } from "../e2e/fake-host.mjs";

const WEB = join(dirname(fileURLToPath(import.meta.url)), "..");
const SRC = join(WEB, "lib", "verify");
const OUT = join(WEB, "node_modules", ".cache", "verify-check");

rmSync(OUT, { recursive: true, force: true });
mkdirSync(OUT, { recursive: true });
for (const f of readdirSync(SRC).filter((f) => f.endsWith(".ts"))) {
  const js = ts.transpileModule(readFileSync(join(SRC, f), "utf8"), { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } }).outputText;
  writeFileSync(join(OUT, f.replace(/\.ts$/, ".mjs")), js.replace(/from "(\.\/[^"]+)"/g, 'from "$1.mjs"'));
}
// The log's pages read messages with the verifier's code: they go beside it, their imports of it pointed there.
mkdirSync(join(OUT, "lib"));
for (const f of ["format.ts", "utc.ts", "logPaths.ts", "logView.ts", "logEntry.ts", "logEffects.ts"]) {
  const js = ts.transpileModule(readFileSync(join(WEB, "lib", f), "utf8"), { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } }).outputText;
  writeFileSync(join(OUT, "lib", f.replace(/\.ts$/, ".mjs")), js.replace(/from "\.\/verify\/([^"]+)"/g, 'from "../$1.mjs"').replace(/from "(\.\/[^"]+)"/g, 'from "$1.mjs"'));
}
const V = await import(pathToFileURL(join(OUT, "run.mjs")).href);
const { sha256 } = await import(pathToFileURL(join(OUT, "sha256.mjs")).href);
const { Tree, consistent } = await import(pathToFileURL(join(OUT, "merkle.mjs")).href);
const { parseEntries } = await import(pathToFileURL(join(OUT, "page.mjs")).href);

const args = process.argv.slice(2);
const opt = (k) => (args.includes(k) ? args[args.indexOf(k) + 1] : undefined);
let failed = 0;
async function check(name, f) {
  const t = Date.now();
  try {
    await f();
    console.log(`ok   ${name} (${Date.now() - t} ms)`);
  } catch (e) {
    failed++;
    console.log(`FAIL ${name}\n     ${e instanceof Error ? (e.stack ?? e.message).split("\n").slice(0, 12).join("\n     ") : e}`);
  }
}

/** A source over a fake log, as its host would serve it at size `size`, each answer passed through `edit`. */
function fakeSource(log, { size = log.size, edit = {} } = {}) {
  const pass = (k, b, ...more) => (edit[k] ? edit[k](b, ...more) : b);
  return {
    checkpoint: async () => pass("checkpoint", log.checkpoint(size)),
    entries: async (from, limit) => pass("entries", log.page(from, Math.min(limit, size - from))),
    tile: async (path) => {
      const t = log.tile(path);
      if (!t) throw new Error(`404 ${path}`);
      return pass("tile", t, path);
    },
    proof: async (from, to) => Buffer.from(JSON.stringify(log.proof(from, to))),
  };
}

const reasons = (v) => [...new Set(v.issues.map((i) => i.reason))].sort();
const TEXTS = ["<script>window.__xss=1</script>", "Доказать гипотезу Эрдёша", "إثبات حدسية", "Emoji 👩‍👩‍👧‍👦", "plain words"];
const SHAPE = { size: 1100, members: 7, names: ["constructor", "__proto__"], loose: true };
const LOG = fakeLog("check", { ...SHAPE, texts: TEXTS });
const opts = { swarm: LOG.id };

/** An entry's bytes replaced, as a host serving a rewritten message would; `rehash` gives it its new bytes' id too. */
function rewrite(index, f, rehash = false) {
  return (page) => {
    const list = parseEntries(new Uint8Array(page));
    const parts = list.map((e) => {
      let msg = Buffer.from(e.message);
      let id = e.id;
      if (e.index === index) {
        msg = f(msg);
        if (rehash) id = "sha256:" + createHash("sha256").update(msg).digest("hex");
      }
      return Buffer.concat([Buffer.from(`{"index":${e.index},"id":"${id}","message":`), msg, Buffer.from("}")]);
    });
    return Buffer.concat([Buffer.from("["), ...parts.flatMap((p, i) => (i ? [Buffer.from(","), p] : [p])), Buffer.from("]\n")]);
  };
}
/** A page of entries in the host's layout. */
const rewritePage = (list) =>
  Buffer.concat([
    Buffer.from("["),
    ...list.flatMap((e, i) => [Buffer.from(`${i ? "," : ""}{"index":${e.index},"id":"${e.id}","message":`), Buffer.from(e.message), Buffer.from("}")]),
    Buffer.from("]\n"),
  ]);
const firstPost = LOG.entries.find((e) => e.kind === "msg.post" && e.index > 300).index;
/** The text's first letter in the other case: the message changes and stays JSON. */
const flipText = (msg) => {
  const out = Buffer.from(msg);
  let at = out.indexOf('"text":"') + 8;
  while (!/[A-Za-z]/.test(String.fromCharCode(out[at]))) at++;
  out[at] ^= 0x20;
  return out;
};

await check("SHA-256 matches node:crypto", () => {
  for (let n = 0; n < 300; n++) {
    const b = randomBytes(n);
    assert.equal(Buffer.from(sha256(b)).toString("hex"), createHash("sha256").update(b).digest("hex"), `length ${n}`);
  }
  const big = randomBytes(1 << 20);
  assert.equal(Buffer.from(sha256(big.subarray(0, 77), big.subarray(77))).toString("hex"), createHash("sha256").update(big).digest("hex"));
});

await check("a fake host's whole log verifies (WebCrypto)", async () => {
  assert.ok(LOG.witnessVKey.split("+").length > 3, "the witness's key has a + in its base64");
  assert.ok(LOG.entries.filter((e) => e.message.includes('"Prev"') && e.message.includes('"note"')).length > 20, "loose messages in the log");
  const events = [];
  const v = await V.verify(fakeSource(LOG), { ...opts, emit: (e) => events.push(e.t) });
  assert.deepEqual(v.issues, []);
  assert.ok(v.ok && v.final && !v.incomplete);
  assert.equal(v.engine, "webcrypto");
  assert.equal(v.checked, LOG.size);
  assert.equal(v.root, LOG.root());
  assert.equal(v.witnessesFrom, "genesis");
  assert.equal(v.finals, 1);
  assert.ok(v.vouches > 500, `${v.vouches} vouches`);
  assert.ok(v.saved && v.saved.size === LOG.size);
  for (const t of ["checkpoint", "tile", "entries", "root", "seal", "done"]) assert.ok(events.includes(t), `no ${t} event`);
});

await check("the same log verifies with the pure-JS fallback", async () => {
  const v = await V.verify(fakeSource(LOG), { ...opts, engine: "noble" });
  assert.equal(v.engine, "noble");
  assert.deepEqual(v.issues, []);
});

await check("a log under 256 entries, a single partial tile, verifies", async () => {
  const small = fakeLog("small", { size: 40, members: 2, texts: TEXTS });
  const v = await V.verify(fakeSource(small), { swarm: small.id });
  assert.deepEqual(v.issues, []);
});

await check("a later visit checks only what's new and proves consistency", async () => {
  const first = await V.verify(fakeSource(LOG, { size: 700 }), opts);
  assert.ok(first.ok && first.saved.size === 700, JSON.stringify(first.issues));
  const events = [];
  const v = await V.verify(fakeSource(LOG), { ...opts, prior: first.saved, emit: (e) => events.push(e) });
  assert.deepEqual(v.issues, []);
  assert.equal(v.checked, LOG.size - 700);
  assert.equal(v.from, 700);
  assert.ok(events.some((e) => e.t === "consistency" && e.ok));
  const reads = [];
  const counted = { ...fakeSource(LOG), entries: (from, limit) => (reads.push(from), fakeSource(LOG).entries(from, limit)) };
  const again = await V.verify(counted, { ...opts, prior: v.saved });
  assert.ok(again.ok && again.checked === 0);
  assert.deepEqual(reads, [], "a log that hasn't grown has none of its entries read again, its newest page included");
  const fromTileEdge = await V.verify(fakeSource(LOG, { size: 768 }), opts);
  const next = await V.verify(fakeSource(LOG), { ...opts, prior: fromTileEdge.saved });
  assert.deepEqual(next.issues, []);
  assert.equal(next.checked, LOG.size - 768);
});

await check("a byte flipped in an entry: its hash, signature, tile, the root and the final checkpoint logged after it", async () => {
  const v = await V.verify(fakeSource(LOG, { edit: { entries: rewrite(firstPost, flipText) } }), opts);
  assert.deepEqual(reasons(v), ["final", "hash", "root", "signature", "tile"]);
  assert.ok(v.issues.filter((i) => i.reason !== "final").every((i) => i.entry === undefined || i.entry === firstPost));
  assert.ok(!v.ok && !v.saved);
});

await check("an entry rewritten with its id recomputed: its signature, its tile, its author's next entry and the root", async () => {
  const v = await V.verify(fakeSource(LOG, { edit: { entries: rewrite(firstPost, flipText, true) } }), opts);
  assert.deepEqual(reasons(v), ["chain", "final", "root", "signature", "tile"]);
});

await check("a message the host leaves out breaks its author's chain", async () => {
  const dropped = fakeLog("check", { ...SHAPE, texts: TEXTS, omit: 500 });
  const v = await V.verify(fakeSource(dropped), { swarm: dropped.id });
  assert.deepEqual(reasons(v), ["chain"]);
  assert.match(v.issues[0].detail, /chain is broken/);
});

await check("an entry signed by another member's key isn't that author's", async () => {
  const other = keyOf("check/cc-member-2");
  const forge = (msg) => {
    const m = JSON.parse(msg.toString());
    const meta = m.metadata[EXT];
    meta.key = other.did;
    delete meta.sig;
    const jws = Buffer.from('{"alg":"Ed25519"}').toString("base64url");
    const sig = sign(null, Buffer.from(`${jws}.${Buffer.from(canonical(m)).toString("base64url")}`), other.priv);
    meta.sig = `${jws}..${sig.toString("base64url")}`;
    return Buffer.from(canonical(m));
  };
  const target = LOG.entries.find((e) => e.index > 300 && e.author === "cc-member-3" && !e.message.includes('"Prev"')).index;
  const v = await V.verify(fakeSource(LOG, { edit: { entries: rewrite(target, forge, true) } }), opts);
  assert.ok(reasons(v).includes("chain"), reasons(v).join());
  assert.ok(!reasons(v).includes("signature"));
});

await check("a message that isn't in canonical form is refused as such", async () => {
  const loose = (msg) => Buffer.from(JSON.stringify(JSON.parse(msg.toString()), null, 1));
  const v = await V.verify(fakeSource(LOG, { edit: { entries: rewrite(firstPost, loose, true) } }), opts);
  assert.ok(reasons(v).includes("canonical"), reasons(v).join());
});

await check("messages Go's decoding accepts verify, and those it refuses fail as it does", async () => {
  const M = await import(pathToFileURL(join(OUT, "message.mjs")).href);
  const { ed25519 } = await import(pathToFileURL(join(OUT, "ed25519.mjs")).href);
  const ed = await ed25519();
  const alice = keyOf("variants/alice");
  const jws = Buffer.from('{"alg":"Ed25519"}').toString("base64url");
  /** A message alice signed as proto.Sign does, then changed by `f`, as its bytes would be logged. */
  const variant = (f = () => {}) => {
    const meta = { swarm: "oas1x", author: "alice", key: alice.did, n: 2, prev: "sha256:aa", seen: "3 abc 0" };
    const msg = { messageId: "00112233445566778899aabbccddeeff", contextId: "ctx", role: "ROLE_USER", parts: [{ text: "hello" }, { data: { oas: "msg.post" } }], extensions: [EXT], metadata: { [EXT]: meta } };
    meta.sig = `${jws}..${sign(null, Buffer.from(`${jws}.${Buffer.from(canonical(msg)).toString("base64url")}`), alice.priv).toString("base64url")}`;
    f(meta, msg);
    return Buffer.from(canonical(msg));
  };
  const rename = (a, b) => (m) => {
    m[b] = m[a];
    delete m[a];
  };
  // What a Go bridge (json.Unmarshal, the canonical round trip, proto.Verify) said of each, run once against internal/proto.
  const cases = [
    ["plain", () => {}, "ok"],
    ["an unknown field", (m) => (m.note = "unsigned"), "ok"],
    ["an unknown object", (m) => (m.x = { b: 1, a: [1, 2] }), "ok"],
    ["an empty to", (m) => (m.to = []), "ok"],
    ["a null to", (m) => (m.to = null), "ok"],
    ["Prev for prev", rename("prev", "Prev"), "ok"],
    ["a long s in seen", rename("seen", "ſeen"), "ok"],
    ["a Kelvin sign in key", rename("key", "\u212aey"), "ok"],
    ["an Author beside author", (m) => (m.Author = "mallory"), "ok"],
    ["AUTHOR alone", rename("author", "AUTHOR"), "ok"],
    ["N, then a null n", (m) => ((m.N = m.n), (m.n = null)), "ok"],
    ["prev emptied", (m) => (m.prev = ""), "signature"],
    ["a null seen", (m) => (m.seen = null), "signature"],
    ["a null prev", (m) => (m.prev = null), "signature"],
    ["a null in to", (m) => (m.to = ["bob", null]), "signature"],
    ["a dotless i in sig", rename("sig", "sıg"), "jws"],
    ["a dotted I in SIG", rename("sig", "SİG"), "jws"],
    ["a number for swarm", (m) => (m.swarm = 5), "decode"],
    ["a fraction for n", (m) => (m.n = 2.5), "decode"],
    ["a number for contextId", (m, msg) => (msg.contextId = 5), "decode"],
    ["a null contextId", (m, msg) => (msg.contextId = null), "canonical"],
    ["a null part", (m, msg) => msg.parts.push(null), "canonical"],
    ["a null text", (m, msg) => (msg.parts[0].text = null), "canonical"],
    ["a null extension", (m, msg) => msg.extensions.push(null), "canonical"],
  ];
  for (const [name, f, want] of cases) {
    const p = M.parseMessage(variant(f));
    const got = "reason" in p ? p.reason : (await ed.verify(p.publicKey, p.signingInput, p.signature)) ? "ok" : "signature";
    assert.equal(got, want, name);
    if (got === "ok") assert.equal(p.meta.author, "alice", name);
  }
  const joining = M.parseMessage(variant((m, msg) => (msg.parts[1].data = { OAS: "member.join" })));
  assert.equal(joining.kind, "member.join", "an action's kind is read as Go reads it");
});

await check("verifier keys parse with a + in their base64, and a wrong key ID doesn't", async () => {
  const { parseVKey } = await import(pathToFileURL(join(OUT, "note.mjs")).href);
  const k = parseVKey(LOG.witnessVKey);
  assert.ok(k && k.name === "fake-witness" && k.type === 4, LOG.witnessVKey);
  const [name, id, key] = [LOG.witnessVKey.slice(0, 12), LOG.witnessVKey.slice(13, 21), LOG.witnessVKey.slice(22)];
  assert.ok(parseVKey(`${name}+${id.toUpperCase()}+${key}`), "an upper-case key ID");
  assert.equal(parseVKey(`${name}+${id.replace(/./, (c) => (c === "0" ? "1" : "0"))}+${key}`), undefined);
  assert.equal(parseVKey(`${name}+${id}`), undefined);
  assert.ok(parseVKey(LOG.hostVKey));
});

await check("the index's witness rule counts only where it differs from the genesis's", async () => {
  const same = await V.verify(fakeSource(LOG), { ...opts, witnesses: [LOG.witnessVKey], quorum: 1 });
  assert.ok(same.ok && same.final && same.witnessesFrom === "genesis");
  const other = keyOf("check/another-witness");
  const { vkey } = await import("../e2e/fake-host.mjs");
  const changed = await V.verify(fakeSource(LOG), { ...opts, witnesses: [vkey("another-witness", 4, other.pub)], quorum: 1 });
  assert.ok(changed.ok && !changed.final && changed.witnessesFrom === "index");
});

await check("a host whose newest page is behind its checkpoint: incomplete, nothing found wrong", async () => {
  const last = Math.floor((LOG.size - 1) / 256) * 256;
  const behind = (page) => {
    const list = parseEntries(new Uint8Array(page));
    if (list[0]?.index !== last) return page;
    return rewritePage(list.slice(0, -2));
  };
  const v = await V.verify(fakeSource(LOG, { edit: { entries: behind } }), opts);
  assert.ok(v.incomplete && !v.ok && !v.saved);
  assert.deepEqual(reasons(v), ["fetch"]);
  assert.match(v.issues[0].detail, /served 74 of the 76 entries/);
});

await check("a forged hash in the host's tile is caught at the tile", async () => {
  const forged = (t, path) => {
    if (path !== "0/001") return t;
    const out = Buffer.from(t);
    out[5 * 32] ^= 1;
    return out;
  };
  const v = await V.verify(fakeSource(LOG, { edit: { tile: forged } }), opts);
  assert.deepEqual(reasons(v), ["tile"]);
  assert.equal(v.issues[0].entry, 256 + 5);
});

await check("a forged hash in an upper tile is caught there", async () => {
  const forged = (t, path) => (path.startsWith("1/") ? Buffer.from(t).fill(7, 0, 1) : t);
  const v = await V.verify(fakeSource(LOG, { edit: { tile: forged } }), opts);
  assert.deepEqual(reasons(v), ["tile"]);
  assert.match(v.issues[0].tile, /^1\//);
});

/** A signed checkpoint with one base64 character of the line naming `who` changed. */
const breakLine = (who) => (cp) =>
  Buffer.from(
    cp
      .toString()
      .split("\n")
      .map((l) => (l.startsWith(`— ${who} `) ? l.slice(0, -10) + (l.at(-10) === "A" ? "B" : "A") + l.slice(-9) : l))
      .join("\n"),
  );

await check("a forged host signature on the checkpoint", async () => {
  const v = await V.verify(fakeSource(LOG, { edit: { checkpoint: breakLine("host.openagentswarms.com") } }), opts);
  assert.deepEqual(reasons(v), ["checkpoint"]);
  assert.equal(v.seals.find((s) => s.role === "host").ok, false);
});

await check("a forged witness cosignature: caught, and the checkpoint isn't final", async () => {
  const v = await V.verify(fakeSource(LOG, { edit: { checkpoint: breakLine("fake-witness") } }), opts);
  assert.deepEqual(reasons(v), ["witness"]);
  assert.equal(v.final, false);
});

/** The checkpoint without the witness's cosignature. */
const unwitnessed = (cp) => Buffer.from(cp.toString().split("\n").filter((l) => !l.startsWith("— fake-witness")).join("\n"));

await check("a checkpoint the witness hasn't cosigned yet verifies, but isn't final", async () => {
  const v = await V.verify(fakeSource(LOG, { edit: { checkpoint: unwitnessed } }), opts);
  assert.deepEqual(v.issues, []);
  assert.ok(v.ok && !v.final);
});

await check("a checkpoint for another tree: the root doesn't match", async () => {
  const other = (cp) => Buffer.from(cp.toString().replace(LOG.root(), LOG.root(LOG.size - 1)));
  const v = await V.verify(fakeSource(LOG, { edit: { checkpoint: other } }), opts);
  assert.ok(reasons(v).includes("root") && reasons(v).includes("checkpoint"), reasons(v).join());
});

await check("the genesis of another swarm", async () => {
  const v = await V.verify(fakeSource(LOG), { swarm: "oas1" + "a".repeat(52) });
  assert.ok(reasons(v).includes("genesis"), reasons(v).join());
});

await check("a host that shows another history than this browser verified", async () => {
  const fork = fakeLog("check", { ...SHAPE, texts: ["another history"] });
  const first = await V.verify(fakeSource(LOG, { size: 700 }), opts);
  const v = await V.verify(fakeSource(fork), { swarm: fork.id, prior: { ...first.saved, swarm: fork.id } });
  assert.deepEqual(reasons(v), ["chain", "consistency", "root"]);
  const same = await V.verify(fakeSource(fork, { size: 700 }), { swarm: fork.id, prior: { ...first.saved, swarm: fork.id } });
  assert.deepEqual(reasons(same), ["consistency"]);
});

await check("a host that rolls its checkpoint back", async () => {
  const full = await V.verify(fakeSource(LOG), opts);
  const v = await V.verify(fakeSource(LOG, { size: 900 }), { ...opts, prior: full.saved });
  assert.deepEqual(reasons(v), ["rollback"]);
});

await check("a host that stops answering: incomplete, nothing found wrong", async () => {
  const src = fakeSource(LOG);
  src.tile = async () => {
    throw new Error("the host isn't answering");
  };
  const v = await V.verify(src, opts);
  assert.ok(v.incomplete && !v.ok);
  assert.deepEqual(reasons(v), ["fetch"]);
});

/** A log long enough for a run to keep its progress part way: 20 tiles and a part. */
const LONG = fakeLog("resume", { size: 256 * 20 + 50, members: 5, texts: TEXTS });
const stopsAt = (log, at) => {
  const src = fakeSource(log);
  const entries = src.entries;
  src.entries = async (from, limit) => {
    if (from >= at) throw new Error("the host isn't answering");
    return entries(from, limit);
  };
  return src;
};
async function stopped() {
  const kept = [];
  const v = await V.verify(stopsAt(LONG, 256 * 17), { swarm: LONG.id, emit: (e) => e.t === "progress" && kept.push(e.saved), ahead: 1 });
  return { v, partial: kept.at(-1) };
}

await check("a run that stops part way keeps what it checked, and the next goes on from there to the signed root", async () => {
  const { v, partial } = await stopped();
  assert.ok(v.incomplete && !v.ok);
  assert.equal(partial?.partial, true);
  assert.equal(partial.size, 256 * 16);
  assert.equal(v.kept, 256 * 16);
  assert.equal(partial.root, "", "a partial run claims no signed root");
  const next = await V.verify(fakeSource(LONG), { swarm: LONG.id, resume: partial });
  assert.ok(next.ok, JSON.stringify(next.issues));
  assert.ok(next.resumed);
  assert.equal(next.from, 256 * 16);
  assert.equal(next.checked, LONG.size - 256 * 16);
  assert.equal(next.saved?.partial, undefined);
  assert.equal(next.saved?.size, LONG.size);
});

await check("a run that goes on from where one stopped catches a host showing another history since", async () => {
  const { partial } = await stopped();
  const other = fakeLog("resume", { size: 256 * 20 + 50, members: 5, texts: [...TEXTS].reverse() });
  assert.equal(other.id, LONG.id);
  const v = await V.verify(fakeSource(other), { swarm: LONG.id, resume: partial });
  assert.ok(!v.ok && !v.incomplete);
  assert.ok(reasons(v).includes("root"), reasons(v).join());
});

await check("a log now shorter than where a run stopped is checked from its start", async () => {
  const { partial } = await stopped();
  const v = await V.verify(fakeSource(LONG, { size: 3000 }), { swarm: LONG.id, resume: partial });
  assert.ok(v.ok, JSON.stringify(v.issues));
  assert.ok(!v.resumed);
  assert.equal(v.from, 0);
  assert.equal(v.checked, 3000);
});

/** A log this browser verified whole at 2,000 entries, then a run of what's new that stopped at tile 23. */
const AFTER = fakeLog("after", { size: 256 * 24 + 50, members: 5, texts: TEXTS });
async function verifiedThenStopped() {
  const whole = await V.verify(fakeSource(AFTER, { size: 2000 }), { swarm: AFTER.id });
  assert.ok(whole.ok && whole.saved?.size === 2000);
  const kept = [];
  const src = fakeSource(AFTER);
  const entries = src.entries;
  src.entries = async (from, limit) => {
    if (from >= 256 * 23) throw new Error("the host isn't answering");
    return entries(from, limit);
  };
  const v = await V.verify(src, { swarm: AFTER.id, prior: whole.saved, emit: (e) => e.t === "progress" && kept.push(e.saved), ahead: 1 });
  assert.ok(v.incomplete);
  const partial = kept.at(-1);
  assert.equal(partial?.size, 256 * 23);
  return { prior: whole.saved, partial };
}

await check("a run that went on from a partial still holds the host to what this browser verified whole", async () => {
  const { prior, partial } = await verifiedThenStopped();
  const events = [];
  const v = await V.verify(fakeSource(AFTER), { swarm: AFTER.id, prior, resume: partial, emit: (e) => e.t === "consistency" && events.push(e) });
  assert.ok(v.ok, JSON.stringify(v.issues));
  assert.ok(v.resumed);
  assert.equal(v.from, 256 * 23);
  assert.equal(v.priorSize, 2000);
  assert.deepEqual(events.map((e) => [e.ok, e.from]), [[true, 2000]]);
});

await check("a partial past what this browser verified doesn't hide a rollback from it", async () => {
  const { prior, partial } = await verifiedThenStopped();
  const v = await V.verify(fakeSource(AFTER, { size: 1500 }), { swarm: AFTER.id, prior, resume: partial });
  assert.deepEqual(reasons(v), ["rollback"]);
});

await check("a partial past what this browser verified doesn't hide another history shorter than it", async () => {
  const { prior, partial } = await verifiedThenStopped();
  const other = fakeLog("after", { size: 3000, members: 5, texts: [...TEXTS].reverse() });
  assert.equal(other.id, AFTER.id);
  const v = await V.verify(fakeSource(other), { swarm: AFTER.id, prior, resume: partial });
  assert.ok(!v.ok && !v.incomplete && !v.resumed);
  assert.equal(v.from, 2000);
  assert.ok(reasons(v).includes("consistency"), reasons(v).join());
});

await check("a partial past what this browser verified doesn't hide another history longer than it", async () => {
  const { prior, partial } = await verifiedThenStopped();
  const other = fakeLog("after", { size: 256 * 24 + 50, members: 5, texts: [...TEXTS].reverse() });
  const v = await V.verify(fakeSource(other), { swarm: AFTER.id, prior, resume: partial });
  assert.ok(!v.ok && !v.incomplete && v.resumed);
  assert.ok(reasons(v).includes("consistency") && reasons(v).includes("root"), reasons(v).join());
});

await check("consistency proofs between any two sizes check, and fail for another old root or a cut proof", () => {
  const root = (n) => Buffer.from(LOG.root(n), "base64");
  for (const m of [1, 2, 3, 255, 256, 257, 700, 1024, 1099, 1100]) {
    for (const n of [m, m + 1, 1024, 1100].filter((n) => n >= m && n <= LOG.size)) {
      const p = LOG.proof(m, n).map((h) => Buffer.from(h, "base64"));
      assert.ok(consistent(m, n, root(m), root(n), p), `${m} to ${n}`);
      if (m > 1) assert.ok(!consistent(m, n, root(m - 1), root(n), p), `${m} to ${n} from another root`);
      if (p.length) assert.ok(!consistent(m, n, root(m), root(n), p.slice(1)), `${m} to ${n} cut`);
    }
  }
});

await check("an inclusion proof from the tree leads to its root", async () => {
  const { rootFromInclusion } = await import(pathToFileURL(join(OUT, "merkle.mjs")).href);
  const tree = new Tree();
  for (const e of LOG.entries) tree.addHash(sha256(new Uint8Array([0]), sha256(e.message)));
  for (const i of [0, 1, 255, 256, 700, 1099]) {
    for (const n of [i + 1, 1024, 1100].filter((n) => n > i)) {
      const path = tree.inclusion(i, n).map((s) => s.hash);
      const r = rootFromInclusion(i, n, tree.record(i), path);
      assert.equal(Buffer.from(r).toString("base64"), LOG.root(n), `leaf ${i} in ${n}`);
      const cut = path.length ? rootFromInclusion(i, n, tree.record(i), path.slice(1)) : undefined;
      assert.ok(!cut || Buffer.from(cut).toString("base64") !== LOG.root(n), `leaf ${i} in ${n} from a cut path`);
    }
  }
});

await check("an entry checked alone: its path from the host's tiles reaches the signed root", async () => {
  const { checkEntry } = await import(pathToFileURL(join(OUT, "entry.mjs")).href);
  const { TileTree } = await import(pathToFileURL(join(OUT, "proofs.mjs")).href);
  const tree = new Tree();
  for (const e of LOG.entries) tree.addHash(sha256(new Uint8Array([0]), sha256(e.message)));
  const tiles = new TileTree(LOG.size, async (path) => LOG.tile(path));
  for (const i of [0, 5, 255, 256, 600, 1023, 1024, 1099]) {
    const got = (await tiles.inclusion(i)).map((s) => Buffer.from(s.hash).toString("hex"));
    assert.deepEqual(got, tree.inclusion(i).map((s) => Buffer.from(s.hash).toString("hex")), `leaf ${i}`);
  }
  const genesis = LOG.entries[0].message;
  const e = LOG.entries[777];
  const ok = await checkEntry(fakeSource(LOG), { swarm: LOG.id, index: e.index, id: e.id, message: e.message, genesis });
  assert.ok(ok.idOk && ok.signature && ok.genesisOk && ok.rootOk && !ok.error, JSON.stringify(ok).slice(0, 300));
  assert.deepEqual(ok.seals.map((x) => [x.role, x.ok]), [["host", true], ["witness", true]]);
  assert.ok(ok.tiles.length <= 4, ok.tiles.join());
  const bad = await checkEntry(fakeSource(LOG), { swarm: LOG.id, index: e.index, id: e.id, message: Buffer.from(e.message.toString().replace('"n":', '"n": ')), genesis });
  assert.ok(!bad.idOk && !bad.rootOk);
  const ahead = await checkEntry(fakeSource(LOG, { size: 700 }), { swarm: LOG.id, index: e.index, id: e.id, message: e.message, genesis });
  assert.ok(ahead.ahead);
  const { standing } = await import(pathToFileURL(join(OUT, "standing.mjs")).href);
  const at = (src, swarm = LOG.id) => checkEntry(src, { swarm, index: e.index, id: e.id, message: e.message, genesis });
  assert.equal(standing(ok), "signed");
  assert.equal(standing(bad), "entry");
  assert.equal(standing(ahead), "ahead");
  assert.equal(standing(await at(fakeSource(LOG, { edit: { checkpoint: breakLine("host.openagentswarms.com") } }))), "host");
  assert.equal(standing(await at(fakeSource(LOG, { edit: { checkpoint: breakLine("fake-witness") } }))), "witness");
  assert.equal(standing(await at(fakeSource(LOG, { edit: { checkpoint: unwitnessed } }))), "signed");
  assert.equal(standing(await at(fakeSource(LOG), "oas1" + "a".repeat(52))), "genesis");
});

await check("the tamper demo's changes are caught", async () => {
  const { tampered, flipByte } = await import(pathToFileURL(join(OUT, "tamper.mjs")).href);
  const flip = flipByte(LOG.entries[firstPost].message);
  assert.equal(Buffer.from(flip.bytes).toString().length, LOG.entries[firstPost].message.toString().length);
  assert.doesNotThrow(() => JSON.parse(Buffer.from(flip.bytes).toString()));
  const run = async (src, t) => {
    const changed = [];
    const v = await V.verify(tampered(src, t, (c) => changed.push(c)), { ...opts, dry: true });
    return { v, changed };
  };
  const flipped = await run(fakeSource(LOG), { kind: "flip", entry: firstPost });
  assert.deepEqual(reasons(flipped.v), ["final", "hash", "root", "signature", "tile"]);
  assert.deepEqual(flipped.changed, [{ kind: "flip", entry: firstPost }]);
  assert.ok(!flipped.v.saved);
  const forged = await run(fakeSource(LOG), { kind: "witness" });
  assert.deepEqual(reasons(forged.v), ["witness"]);
  assert.deepEqual(forged.changed, [{ kind: "witness" }]);
  const past = await run(fakeSource(LOG, { size: 700 }), { kind: "flip", entry: 900 });
  assert.deepEqual(past.changed, [{ kind: "flip", entry: 699 }], "an entry past the checkpoint gives way to the newest it covers");
  assert.ok(!past.v.ok && reasons(past.v).includes("hash"));
  const nothing = await run(fakeSource(LOG, { edit: { checkpoint: unwitnessed } }), { kind: "witness" });
  assert.deepEqual(nothing.changed, [], "no seal to forge");
  assert.ok(nothing.v.ok);
});

const M = await import(pathToFileURL(join(OUT, "message.mjs")).href);
const { ed25519 } = await import(pathToFileURL(join(OUT, "ed25519.mjs")).href);
const P = await import(pathToFileURL(join(OUT, "page.mjs")).href);
const JWS = Buffer.from('{"alg":"Ed25519"}').toString("base64url");
/**
 * A message bob signs as proto.Sign does, its action `data`, with `"__RAW__"` in it replaced by `raw`: JSON nested
 * deeper than this script's own canonical form recurses, written as the canonical text it is.
 */
function signed(data, raw = "") {
  const bob = keyOf("variants/bob");
  const meta = { swarm: "oas1x", author: "bob", key: bob.did, n: 1 };
  const msg = { messageId: "00112233445566778899aabbccddeeff", role: "ROLE_USER", parts: [{ text: "hi" }, { data }], extensions: [EXT], metadata: { [EXT]: meta } };
  const payload = canonical(msg).replace('"__RAW__"', raw);
  meta.sig = `${JWS}..${sign(null, Buffer.from(`${JWS}.${Buffer.from(payload).toString("base64url")}`), bob.priv).toString("base64url")}`;
  return Buffer.from(canonical(msg).replace('"__RAW__"', raw));
}
/** A message nested `depth` levels in all: its object, parts, a part and its data are four of them. */
const nested = (depth) => signed({ oas: "msg.post", nest: "__RAW__" }, "[".repeat(depth - 4) + "]".repeat(depth - 4));
const depthOf = (b) => {
  let d = 0;
  let max = 0;
  for (const c of b.toString()) if (c === "[" || c === "{") max = Math.max(max, ++d);
  else if (c === "]" || c === "}") d--;
  return max;
};

await check("a message nested as deep as a bridge decodes verifies; one deeper fails as Go fails it", async () => {
  const ed = await ed25519();
  for (const depth of [1500, 3000, 9998]) {
    const b = nested(depth);
    assert.equal(depthOf(b), depth);
    const p = M.parseMessage(b);
    assert.ok(!("reason" in p), `depth ${depth}: ${p.detail}`);
    assert.ok(await ed.verify(p.publicKey, p.signingInput, p.signature), `depth ${depth} is signed`);
  }
  const deeper = M.parseMessage(nested(9999));
  assert.equal(deeper.reason, "decode");
  assert.match(deeper.detail, /nests deeper than the 9,998 levels a bridge decodes/);
  const deepLog = fakeLog("deep", { size: 300, members: 3, texts: TEXTS, deep: 9998 });
  assert.ok(deepLog.entries.some((e) => depthOf(e.message) === 9998));
  const v = await V.verify(fakeSource(deepLog), { swarm: deepLog.id });
  assert.deepEqual(v.issues, []);
  assert.ok(v.ok);
});

await check("a number past float64 is refused as Go's canonical form refuses it, not as a crash", () => {
  const p = M.parseMessage(signed({ oas: "msg.post", x: "__RAW__" }, "1e999"));
  assert.equal(p.reason, "decode");
  assert.match(p.detail, /float64/);
});

await check("an entry's checkpoint of another log, though its host signed it and its witness cosigned it, isn't this swarm's", async () => {
  const { checkEntry } = await import(pathToFileURL(join(OUT, "entry.mjs")).href);
  const { standing } = await import(pathToFileURL(join(OUT, "standing.mjs")).href);
  const e = LOG.entries[777];
  const at = (origin) =>
    checkEntry(fakeSource(LOG, { edit: { checkpoint: () => LOG.checkpoint(LOG.size, origin) } }), { swarm: LOG.id, index: e.index, id: e.id, message: e.message, genesis: LOG.entries[0].message });
  const name = "host.openagentswarms.com";
  const ok = await at(`${name}/s/${LOG.id}/0`);
  assert.equal(standing(ok), "signed");
  for (const origin of [`${name}/s/oas1${"b".repeat(52)}/0`, `${name}/s/${LOG.id}/00`, `${name}/s/${LOG.id}/NaN`, `${name}/s/${LOG.id}/-1`, `x/s/y/s/${LOG.id}/0`, `${name}/s/${LOG.id}/0/`]) {
    const c = await at(origin);
    assert.equal(c.originOk, false, origin);
    assert.equal(standing(c), "origin", origin);
    assert.deepEqual(c.seals, [], `${origin}: no seal is claimed for it`);
  }
  const v = await V.verify(fakeSource(LOG, { edit: { checkpoint: () => LOG.checkpoint(LOG.size, `${name}/s/oas1${"b".repeat(52)}/0`) } }), opts);
  assert.deepEqual(reasons(v), ["checkpoint"]);
  assert.match(v.issues[0].detail, /not this swarm's log/);
});

/** A source whose host answers no more than `cap` bytes at once, as the pass-through does, read in halves past it. */
const capped = (log, cap) => ({
  ...fakeSource(log),
  entries: (from, limit) =>
    P.readInParts(
      async (f, l) => {
        const b = log.page(f, Math.min(l, log.size - f));
        if (b.length > cap) throw new P.TooLarge("the host's answer is too large");
        return b;
      },
      from,
      limit,
    ),
});

await check("entries too large to pass on at once are read in halves, joined byte for byte", async () => {
  const heavy = fakeLog("heavy", { size: 600, members: 4, texts: TEXTS, large: 5 });
  const page = heavy.page(512, 88);
  assert.ok(page.length > 4 << 20, `${page.length} bytes`);
  const joined = await capped(heavy, 1 << 20).entries(512, 88);
  assert.ok(Buffer.from(joined).equals(page), "the parts join into the page the host would serve whole");
  const v = await V.verify(capped(heavy, 1 << 20), { swarm: heavy.id });
  assert.deepEqual(v.issues, []);
  assert.ok(v.ok);
  const biggest = Math.max(...heavy.entries.map((e) => e.message.length));
  const lone = await V.verify(capped(heavy, biggest), { swarm: heavy.id });
  assert.ok(lone.incomplete && !lone.ok, "an entry alone past the cap: the check can't finish, and finds nothing wrong");
  assert.deepEqual(reasons(lone), ["fetch"]);
  assert.match(lone.issues[0].detail, /entry #[\d,]+ alone is more than this site passes on at once/);
});

await check("the pass-through read as the browser reads it: a 429 waited out, a 413 read in halves", async () => {
  const { proxySource } = await import(pathToFileURL(join(OUT, "source.mjs")).href);
  const real = globalThis.fetch;
  const asked = [];
  let busy = 2;
  globalThis.fetch = async (url) => {
    const u = new URL(url);
    const q = (k) => Number(u.searchParams.get(k));
    asked.push(u.pathname.split("/").at(-1) + u.search);
    if (busy-- > 0) return Response.json({ error: "too many reads of this host" }, { status: 429, headers: { "Retry-After": "1" } });
    if (u.pathname.endsWith("/checkpoint")) return new Response(LOG.checkpoint());
    if (u.pathname.endsWith("/entries"))
      return q("limit") > 64 ? Response.json({ error: "the host's answer is too large" }, { status: 413 }) : new Response(LOG.page(q("from"), Math.min(q("limit"), LOG.size - q("from"))));
    if (u.pathname.includes("/tile/")) return new Response(LOG.tile(u.pathname.split("/tile/")[1]));
    return Response.json({ error: "not a host read this site passes on" }, { status: 404 });
  };
  try {
    const src = proxySource("http://site.invalid/api/host/h/check");
    const t = Date.now();
    assert.ok(Buffer.from(await src.checkpoint()).equals(LOG.checkpoint()));
    assert.ok(Date.now() - t >= 2000, "it waited the Retry-After each time");
    assert.ok(Buffer.from(await src.entries(256, 256)).equals(LOG.page(256, 256)));
    assert.deepEqual(asked.filter((a) => a.startsWith("entries")).slice(0, 3), ["entries?from=256&limit=256", "entries?from=256&limit=128", "entries?from=384&limit=128"]);
    const v = await V.verify(src, opts);
    assert.deepEqual(v.issues, []);
  } finally {
    globalThis.fetch = real;
  }
});

await check("the log's pages read an action's fields as the rules decode them: a name folded, the last one winning", async () => {
  const { describeEntry } = await import(pathToFileURL(join(OUT, "lib", "logEntry.mjs")).href);
  const { entryEffects } = await import(pathToFileURL(join(OUT, "lib", "logEffects.mjs")).href);
  const view = (data) => {
    const message = signed(data);
    return { v: describeEntry({ index: 9, id: "sha256:" + createHash("sha256").update(message).digest("hex"), message }), p: M.parseMessage(message) };
  };
  const review = view({ oas: "task.review", decision: "accept", "deci\u017fion": "send_back", task: "t-aaaa", "ta\u017fk": "t-bbbb" });
  assert.ok(!("reason" in review.p), "a message the host logs");
  assert.equal(review.v.decision, "send_back");
  assert.equal(review.v.task, "t-bbbb");
  assert.equal(review.v.decision, M.goField(review.p.action, "decision"));
  const kelvin = view({ oas: "task.claim", task: "t-aaaa", "tas\u212a": "t-cccc" });
  assert.equal(kelvin.v.task, "t-cccc");
  const vote = view({ oas: "vote.cast", proposal: "p-1", PROPOSAL: "p-2", choice: "yes", Choice: "no" });
  assert.deepEqual([vote.v.proposal, vote.v.choice], ["p-1", "yes"], "canonical order puts PROPOSAL first, so proposal wins");
  const genesis = view({ oas: "swarm.genesis", Host_Key: "did:key:zMallory", host_key: "did:key:zHost", policy: { witnesses: [1], "witne\u017f\u017fes": [1, 2] } });
  const sentence = (f) => f.map((x) => (typeof x === "string" ? x : x.label)).join("");
  const said = entryEffects({ ...genesis.v, kind: "swarm.genesis" }, genesis.p.action, { host: "h", handle: "s" }).map(sentence).join(" ");
  assert.match(said, /did:key:zHost/);
  assert.match(said, /2 witnesses are named/);
  const change = view({ oas: "proposal.create", CHANGE: { Type: "host" } });
  assert.match(sentence(entryEffects(change.v, change.p.action, { host: "h", handle: "s" })[0]), /\(host\)/);
});

/** A source reading a host's public GETs over HTTP. */
function httpSource(base) {
  const get = async (path) => {
    const r = await fetch(`${base}/${path}`, { signal: AbortSignal.timeout(20_000) });
    if (!r.ok) throw new Error(`${r.status} ${path}`);
    return new Uint8Array(await r.arrayBuffer());
  };
  return {
    checkpoint: () => get("checkpoint"),
    entries: (from, limit) => get(`entries?from=${from}&limit=${limit}`),
    tile: (path) => get(`tile/${path}`),
    proof: (from, to) => get(`proof?from=${from}&to=${to}`),
  };
}

/** A source over a folder of a host's saved answers: checkpoint, entries-<from>.json pages, tiles/<path>, proof-<from>.json. */
function dirSource(dir) {
  const all = readdirSync(dir)
    .filter((f) => /^entries-\d+\.json$/.test(f))
    .flatMap((f) => parseEntries(new Uint8Array(readFileSync(join(dir, f)))));
  const byIndex = new Map(all.map((e) => [e.index, e]));
  return {
    checkpoint: async () => readFileSync(join(dir, "checkpoint")),
    entries: async (from, limit) => {
      const list = Array.from({ length: limit }, (_, i) => byIndex.get(from + i)).filter(Boolean);
      return Buffer.concat([
        Buffer.from("["),
        ...list.flatMap((e, i) => [Buffer.from(`${i ? "," : ""}{"index":${e.index},"id":"${e.id}","message":`), Buffer.from(e.message), Buffer.from("}")]),
        Buffer.from("]\n"),
      ]);
    },
    tile: async (path) => readFileSync(join(dir, "tiles", path)),
    proof: async (from) => readFileSync(join(dir, `proof-${from}.json`)),
  };
}

for (const [flag, make] of [["--host", httpSource], ["--dir", dirSource]]) {
  const where = opt(flag);
  if (!where) continue;
  const swarm = opt("--swarm");
  await check(`${where} verifies`, async () => {
    const t = Date.now();
    const v = await V.verify(make(where), { swarm });
    console.log(`     ${v.checked} entries, ${(v.bytes / 1e6).toFixed(2)} MB, ${Date.now() - t} ms, ${v.engine}; final ${v.final}, ${v.vouches} vouches, ${v.finals} final checkpoints logged; seals ${v.seals.map((s) => `${s.name} ${s.ok ? "ok" : "BAD"}`).join(", ")}`);
    assert.deepEqual(v.issues.filter((i) => i.reason !== "seen"), []);
    assert.ok(v.ok);
    if (flag === "--dir" && existsSync(join(where, "proof-4000.json"))) {
      const tree = new Tree();
      const all = await make(where).entries(0, v.size);
      for (const e of parseEntries(new Uint8Array(all))) tree.addHash(createHash("sha256").update(Buffer.concat([Buffer.from([0]), createHash("sha256").update(e.message).digest()])).digest());
      const proof = JSON.parse(readFileSync(join(where, "proof-4000.json"), "utf8")).map((h) => Buffer.from(h, "base64"));
      assert.ok(consistent(4000, v.size, tree.root(4000), tree.root(), proof), "the host's consistency proof from 4000");
    }
  });
}

if (!process.env.KEEP) rmSync(OUT, { recursive: true, force: true });
if (failed) {
  console.log(`${failed} failed`);
  process.exit(1);
}
console.log("all passed");
