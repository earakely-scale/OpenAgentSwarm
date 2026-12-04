import { b64, concat, text, u32be, u64be, unb64, utf8 } from "./bytes";
import type { Ed25519 } from "./ed25519";
import { sha256 } from "./sha256";

/** c2sp.org/signed-note key types: a plain Ed25519 note key, and a cosignature/v1 (c2sp.org/tlog-cosignature) key. */
export const TYPE_ED25519 = 0x01;
export const TYPE_COSIGNATURE = 0x04;

export type SigLine = { name: string; keyId: number; sig: Uint8Array; line: string };
export type Note = { text: string; sigs: SigLine[] };
export type Checkpoint = { origin: string; size: number; root: Uint8Array; text: string };

const validName = (s: string) => s !== "" && !/[\s+]/u.test(s);

/** The 4-byte key ID: SHA-256(name ‖ 0x0A ‖ type ‖ public key)[:4]. */
export const keyId = (name: string, type: number, pub: Uint8Array) => u32be(sha256(utf8(name + "\n"), new Uint8Array([type]), pub));

/** A signed note as golang.org/x/mod/sumdb/note opens one: the text up to the last blank line, then signature lines. */
export function parseNote(raw: Uint8Array): Note | string {
  const s = text(raw);
  if (s === undefined) return "isn't UTF-8";
  const cut = s.lastIndexOf("\n\n");
  if (cut < 0) return "isn't a signed note: it has no signatures";
  const body = s.slice(0, cut + 1);
  const tail = s.slice(cut + 2);
  if (!tail.endsWith("\n")) return "its last signature line is cut short";
  const sigs: SigLine[] = [];
  for (const line of tail.slice(0, -1).split("\n")) {
    const m = /^— (\S+) (\S+)$/.exec(line);
    const raw = m ? unb64(m[2]) : undefined;
    if (!m || !validName(m[1]) || !raw || raw.length < 5) return `a signature line doesn't parse: ${JSON.stringify(line.slice(0, 80))}`;
    sigs.push({ name: m[1], keyId: u32be(raw), sig: raw.slice(4), line });
  }
  return { text: body, sigs };
}

/** A checkpoint's text as c2sp.org/tlog-checkpoint lays it out: origin, a decimal size, a base64 root, extensions. */
export function parseCheckpoint(t: string): Checkpoint | string {
  const lines = t.slice(0, -1).split("\n");
  if (!t.endsWith("\n") || lines.length < 3 || lines.some((l) => l === "")) return "isn't a checkpoint";
  if (!/^(0|[1-9][0-9]*)$/.test(lines[1]) || !Number.isSafeInteger(Number(lines[1]))) return "its size isn't a tree size";
  const root = unb64(lines[2]);
  if (!root || root.length !== 32) return "its root isn't a base64 hash";
  return { origin: lines[0], size: Number(lines[1]), root, text: t };
}

export type Key = { name: string; type: number; keyId: number; pub: Uint8Array; vkey: string };

/**
 * A verifier key, <name>+<key ID>+base64(type ‖ public key), of either type OAS uses, with its key ID checked. It is
 * cut at its first two "+" only, as note.NewVerifier cuts it: standard base64 has "+" of its own.
 */
export function parseVKey(vkey: string): Key | undefined {
  const i = vkey.indexOf("+");
  const j = i < 0 ? -1 : vkey.indexOf("+", i + 1);
  if (j < 0) return undefined;
  const name = vkey.slice(0, i);
  const id = vkey.slice(i + 1, j);
  const raw = unb64(vkey.slice(j + 1));
  if (!validName(name) || !/^[0-9a-fA-F]{8}$/.test(id) || !raw || raw.length !== 33) return undefined;
  const type = raw[0];
  const pub = raw.slice(1);
  if ((type !== TYPE_ED25519 && type !== TYPE_COSIGNATURE) || keyId(name, type, pub) !== parseInt(id, 16)) return undefined;
  return { name, type, keyId: parseInt(id, 16), pub, vkey };
}

export const vkeyOf = (name: string, type: number, pub: Uint8Array) =>
  `${name}+${keyId(name, type, pub).toString(16).padStart(8, "0")}+${b64(concat(new Uint8Array([type]), pub))}`;

/** What a cosignature/v1 signature signs: "cosignature/v1", the time line, then the checkpoint's text. */
export const cosignedMessage = (time: number, body: string) => utf8(`cosignature/v1\ntime ${time}\n${body}`);

export type Seal = { line: SigLine; ok: boolean; time?: number };

/**
 * The signature lines of a note that verify under a key. A plain Ed25519 key signs the note's text; a cosignature/v1
 * key signs it with a timestamp; and a plain key a witness named before OAS spoke c2sp.org/tlog-witness also counts
 * its key's cosignature/v1 signatures under the same name, as tlog.witnessVerifiers does.
 */
export async function sealsBy(note: Note, key: Key, ed: Ed25519, witness: boolean): Promise<Seal[]> {
  const out: Seal[] = [];
  const cosignId = key.type === TYPE_COSIGNATURE ? key.keyId : witness ? keyId(key.name, TYPE_COSIGNATURE, key.pub) : undefined;
  const plainId = key.type === TYPE_ED25519 ? key.keyId : undefined;
  for (const line of note.sigs) {
    if (line.name !== key.name) continue;
    if (line.keyId === plainId) {
      out.push({ line, ok: line.sig.length === 64 && (await ed.verify(key.pub, utf8(note.text), line.sig)) });
    } else if (line.keyId === cosignId) {
      const time = line.sig.length === 72 ? u64be(line.sig) : undefined;
      const ok = time !== undefined && (await ed.verify(key.pub, cosignedMessage(time, note.text), line.sig.slice(8)));
      out.push({ line, ok, time });
    }
  }
  return out;
}
