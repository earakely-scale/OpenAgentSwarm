import { b64url, text, unb58, unb64url, utf8 } from "./bytes";
import { canonical, NotJson } from "./jcs";

/** The swarm data extension's key in a message's metadata. */
export const EXT = "https://github.com/earakely-scale/OpenAgentSwarm/ext/swarm/v1";

/** The protected header every message's detached JWS carries: {"alg":"Ed25519"}. */
const JWS_HEADER = b64url(utf8('{"alg":"Ed25519"}'));

export type Meta = { swarm: string; author: string; key: string; n: number; prev?: string; to?: string[]; seen?: string; sig?: string };

export type Parsed = {
  /** The message as JSON parsed it. */
  json: Record<string, unknown>;
  meta: Meta;
  /** The action's kind, from the first data part that names one; "" when none does. */
  kind: string;
  /** The action's fields: read them with goField, as the rules decode them. */
  action: Record<string, unknown>;
  text: string;
  /** What the author signed: the JWS signing input. */
  signingInput: Uint8Array;
  signature: Uint8Array;
  publicKey: Uint8Array;
};

export type MessageProblem = { reason: "decode" | "canonical" | "jws" | "key"; detail: string };

const isObj = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const own = (o: Record<string, unknown>, k: string) => (Object.hasOwn(o, k) ? o[k] : undefined);
const isStr = (v: unknown) => v === undefined || v === null || typeof v === "string";

/** A JSON name as encoding/json folds it to find a struct field: ASCII letters, and the two others that fold to one. */
const fold = (k: string) => k.replace(/[a-zſK]/g, (c) => (c === "ſ" ? "S" : c === "K" ? "K" : c.toUpperCase()));

/**
 * What encoding/json puts in a struct field of this name from a JSON object: the value of the last name that matches
 * it exactly or folded ("Host_Key" fills host_key), a null leaving the field as it was.
 */
export function goField(o: unknown, name: string): unknown {
  if (!isObj(o)) return undefined;
  const want = fold(name);
  let v: unknown;
  for (const [k, x] of Object.entries(o)) if (x !== null && fold(k) === want) v = x;
  return v;
}

/** The kind proto.Message.Action reads from a data part: "" when the part isn't an object whose oas is a string. */
export function actionKind(d: unknown): string {
  if (!isObj(d)) return "";
  for (const [k, x] of Object.entries(d)) if (x !== null && fold(k) === "OAS" && typeof x !== "string") return "";
  const kind = goField(d, "oas");
  return typeof kind === "string" ? kind : "";
}

/**
 * The fields a Go struct with these json tags keeps, in a fresh object: a null decodes to the zero value, "omitempty"
 * drops "", an empty list and an absent field, "raw" (a json.RawMessage with omitempty) only an absent one.
 */
function fields(o: Record<string, unknown>, keep: [string, "always" | "omitempty" | "raw"][]): Record<string, unknown> {
  const out: [string, unknown][] = [];
  for (const [k, how] of keep) {
    const got = own(o, k);
    const v = how !== "raw" && got === null ? undefined : got;
    if (how === "always") out.push([k, v === undefined ? (k === "parts" || k === "extensions" || k === "metadata" ? null : "") : v]);
    else if (how === "raw" ? v !== undefined : v !== undefined && v !== "" && !(Array.isArray(v) && v.length === 0)) out.push([k, v]);
  }
  return Object.fromEntries(out);
}

/**
 * The message as proto.Message holds it after Go decodes it: only its own fields, the parts' text and data, and the
 * metadata's values as they came (json.RawMessage). Re-encoded canonically it must give back the logged bytes, or
 * the bridge refuses the entry as not canonical.
 */
function asGoStruct(j: Record<string, unknown>): Record<string, unknown> {
  const parts = own(j, "parts");
  const ext = own(j, "extensions");
  const m = fields(j, [
    ["messageId", "always"],
    ["contextId", "omitempty"],
    ["taskId", "omitempty"],
    ["role", "always"],
    ["parts", "always"],
    ["extensions", "always"],
    ["metadata", "always"],
  ]);
  if (Array.isArray(parts)) m.parts = parts.map((p) => (isObj(p) ? fields(p, [["text", "omitempty"], ["data", "raw"]]) : {}));
  if (Array.isArray(ext)) m.extensions = ext.map((x) => x ?? "");
  return m;
}

const META_FIELDS = ["swarm", "author", "key", "n", "prev", "to", "seen", "sig"] as const;

/** The proto.Meta field a name in the swarm metadata fills, if any. */
export const metaFieldOf = (k: string) => META_FIELDS.find((x) => x.toUpperCase() === fold(k));

/**
 * The swarm metadata as encoding/json decodes it into proto.Meta, which is what the rules and the signature read: a
 * name matches a field exactly or folded, a later one wins, a null leaves a string or number as it was and empties a
 * list, and other names are ignored. Undefined when a value doesn't fit its field, as Go refuses the message then.
 */
export function swarmMeta(raw: Record<string, unknown>): Meta | undefined {
  const m: Meta = { swarm: "", author: "", key: "", n: 0 };
  for (const [k, v] of Object.entries(raw)) {
    const f = metaFieldOf(k);
    if (!f) continue;
    if (f === "to") {
      if (v === null) m.to = undefined;
      else if (Array.isArray(v) && v.every(isStr)) m.to = v.map((x) => (x as string | null) ?? "");
      else return undefined;
    } else if (v === null) continue;
    else if (f === "n") {
      if (typeof v !== "number" || !Number.isSafeInteger(v) || v < 0) return undefined;
      m.n = v;
    } else if (typeof v === "string") m[f] = v;
    else return undefined;
  }
  return m;
}

/** proto.Meta as Go marshals it to sign: its fields, the empty omitempty ones left out, and no signature. */
const unsignedMeta = (m: Meta) => ({
  swarm: m.swarm,
  author: m.author,
  key: m.key,
  n: m.n,
  ...(m.prev ? { prev: m.prev } : {}),
  ...(m.to?.length ? { to: m.to } : {}),
  ...(m.seen ? { seen: m.seen } : {}),
});

/** The Ed25519 public key a did:key names, or undefined when it names none. */
export function didKey(did: string): Uint8Array | undefined {
  if (!did.startsWith("did:key:z")) return undefined;
  const raw = unb58(did.slice(9));
  if (!raw || raw.length !== 34 || raw[0] !== 0xed || raw[1] !== 0x01) return undefined;
  return raw.slice(2);
}

/** How deep a bridge decodes a message: encoding/json refuses past 10,000 levels, and a page of entries is two of them. */
const MAX_DEPTH = 10_000 - 2;

/** The deepest a JSON text nests its arrays and objects, its strings skipped. */
function nesting(s: string): number {
  let depth = 0;
  let max = 0;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c === 0x22) {
      for (i++; s.charCodeAt(i) !== 0x22; i++) if (s.charCodeAt(i) === 0x5c) i++;
    } else if (c === 0x5b || c === 0x7b) max = Math.max(max, ++depth);
    else if (c === 0x5d || c === 0x7d) depth--;
  }
  return max;
}

/**
 * Reads a logged message's bytes as a member's bridge does: it must decode as a message, be in canonical form, and
 * carry a detached JWS, by the did:key it names, over its canonical form with its swarm metadata re-encoded as
 * proto.Meta without the signature.
 */
export function parseMessage(bytes: Uint8Array): Parsed | MessageProblem {
  const s = text(bytes);
  let json: unknown;
  try {
    json = s === undefined ? undefined : JSON.parse(s);
  } catch {
    json = undefined;
  }
  if (s === undefined || !isObj(json)) return { reason: "decode", detail: "isn't a JSON object" };
  if (nesting(s) > MAX_DEPTH) return { reason: "decode", detail: `nests deeper than the ${MAX_DEPTH.toLocaleString("en-US")} levels a bridge decodes` };
  const md = own(json, "metadata");
  const rawMeta = isObj(md) ? own(md, EXT) : undefined;
  if (!isObj(rawMeta)) return { reason: "decode", detail: "carries no swarm metadata" };
  const parts = own(json, "parts");
  const ext = own(json, "extensions");
  if (
    typeof own(json, "messageId") !== "string" ||
    typeof own(json, "role") !== "string" ||
    !isStr(own(json, "contextId")) ||
    !isStr(own(json, "taskId")) ||
    !Array.isArray(parts) ||
    !parts.every((p) => p === null || (isObj(p) && isStr(own(p, "text")))) ||
    !(ext === undefined || ext === null || (Array.isArray(ext) && ext.every(isStr)))
  )
    return { reason: "decode", detail: "doesn't decode as a message" };
  const meta = swarmMeta(rawMeta);
  if (!meta) return { reason: "decode", detail: "its swarm metadata doesn't decode" };
  let again: string;
  try {
    again = canonical(asGoStruct(json));
  } catch (e) {
    if (e instanceof NotJson) return { reason: "decode", detail: "holds a number past float64's range" };
    throw e;
  }
  if (again !== s) return { reason: "canonical", detail: "isn't in canonical form" };

  const jws = (meta.sig ?? "").split(".");
  const signature = jws.length === 3 && jws[0] === JWS_HEADER && jws[1] === "" ? unb64url(jws[2]) : undefined;
  if (!signature || signature.length !== 64) return { reason: "jws", detail: "carries no detached Ed25519 JWS" };
  const publicKey = didKey(meta.key);
  if (!publicKey) return { reason: "key", detail: "names no Ed25519 did:key" };

  const unsigned = { ...json, metadata: { ...(md as Record<string, unknown>), [EXT]: unsignedMeta(meta) } };
  const payload = utf8(canonical(asGoStruct(unsigned)));
  const signingInput = utf8(`${JWS_HEADER}.${b64url(payload)}`);

  let kind = "";
  let action: Record<string, unknown> = {};
  const texts: string[] = [];
  for (const p of parts) {
    if (!isObj(p)) continue;
    const t = own(p, "text");
    if (typeof t === "string" && t) texts.push(t);
    const d = own(p, "data");
    if (!kind && actionKind(d)) {
      kind = actionKind(d);
      action = d as Record<string, unknown>;
    }
  }
  return { json, meta, kind, action, text: texts.join("\n"), signingInput, signature, publicKey };
}

export const isProblem = (p: Parsed | MessageProblem): p is MessageProblem => "reason" in p;
