const enc = new TextEncoder();
const dec = new TextDecoder("utf-8", { fatal: true });

export const utf8 = (s: string) => enc.encode(s);

/** The bytes as UTF-8 text, or undefined when they aren't valid UTF-8. */
export function text(b: Uint8Array): string | undefined {
  try {
    return dec.decode(b);
  } catch {
    return undefined;
  }
}

export function concat(...parts: Uint8Array[]): Uint8Array {
  let n = 0;
  for (const p of parts) n += p.length;
  const out = new Uint8Array(n);
  let at = 0;
  for (const p of parts) {
    out.set(p, at);
    at += p.length;
  }
  return out;
}

export function equal(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}

const HEX = Array.from({ length: 256 }, (_, i) => i.toString(16).padStart(2, "0"));

export function hex(b: Uint8Array): string {
  let s = "";
  for (let i = 0; i < b.length; i++) s += HEX[b[i]];
  return s;
}

export function unhex(s: string): Uint8Array | undefined {
  if (s.length % 2 || !/^[0-9a-f]*$/.test(s)) return undefined;
  const out = new Uint8Array(s.length / 2);
  for (let i = 0; i < out.length; i++) out[i] = parseInt(s.slice(2 * i, 2 * i + 2), 16);
  return out;
}

const B64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
const B64URL = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";

function encode64(b: Uint8Array, abc: string, pad: boolean): string {
  let s = "";
  let i = 0;
  for (; i + 2 < b.length; i += 3) {
    const n = (b[i] << 16) | (b[i + 1] << 8) | b[i + 2];
    s += abc[n >> 18] + abc[(n >> 12) & 63] + abc[(n >> 6) & 63] + abc[n & 63];
  }
  if (i < b.length) {
    const n = (b[i] << 16) | ((b[i + 1] ?? 0) << 8);
    s += abc[n >> 18] + abc[(n >> 12) & 63];
    s += i + 1 < b.length ? abc[(n >> 6) & 63] : pad ? "=" : "";
    if (pad) s += "=";
  }
  return s;
}

function decode64(s: string, abc: string, pad: boolean): Uint8Array | undefined {
  let body = s;
  if (pad) {
    if (s.length % 4) return undefined;
    body = s.replace(/={1,2}$/, "");
  }
  if (body.length % 4 === 1) return undefined;
  const out = new Uint8Array(Math.floor((body.length * 3) / 4));
  let bits = 0;
  let value = 0;
  let at = 0;
  for (const c of body) {
    const v = abc.indexOf(c);
    if (v < 0) return undefined;
    value = (value << 6) | v;
    bits += 6;
    if (bits >= 8) {
      bits -= 8;
      out[at++] = (value >> bits) & 255;
    }
  }
  return out;
}

export const b64 = (b: Uint8Array) => encode64(b, B64, true);
export const b64url = (b: Uint8Array) => encode64(b, B64URL, false);

/** Standard padded base64, accepted only in its canonical spelling, as Go's StdEncoding.Strict() with a round trip. */
export function unb64(s: string): Uint8Array | undefined {
  const b = decode64(s, B64, true);
  return b && b64(b) === s ? b : undefined;
}

/** Unpadded URL-safe base64 (a JWS segment), canonical spelling only. */
export function unb64url(s: string): Uint8Array | undefined {
  const b = decode64(s, B64URL, false);
  return b && b64url(b) === s ? b : undefined;
}

const B58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz";

export function unb58(s: string): Uint8Array | undefined {
  let n = 0n;
  for (const c of s) {
    const v = B58.indexOf(c);
    if (v < 0) return undefined;
    n = n * 58n + BigInt(v);
  }
  const out: number[] = [];
  while (n > 0n) {
    out.push(Number(n & 255n));
    n >>= 8n;
  }
  for (const c of s) {
    if (c !== "1") break;
    out.push(0);
  }
  return Uint8Array.from(out.reverse());
}

export const u32be = (b: Uint8Array, at = 0) => ((b[at] << 24) | (b[at + 1] << 16) | (b[at + 2] << 8) | b[at + 3]) >>> 0;

/** An 8-byte big-endian unsigned integer, as a number (exact below 2^53). */
export const u64be = (b: Uint8Array, at = 0) => u32be(b, at) * 2 ** 32 + u32be(b, at + 4);
