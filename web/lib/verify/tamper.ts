import { parseCheckpoint, parseNote } from "./note";
import { parseEntries, writeEntries } from "./page";
import type { Source } from "./run";

/** The tamper demo: what it changes, in this browser's memory only, before the verifier reads it. */
export type Tamper = { kind: "flip"; entry: number } | { kind: "witness" };

const enc = new TextEncoder();

/**
 * One byte of a message flipped where it stays valid JSON: the case of the first letter of its text, or else of the
 * first letter inside a string value after its action's kind. Returns the byte's offset with the new bytes.
 */
export function flipByte(msg: Uint8Array): { bytes: Uint8Array; at: number } {
  const s = new TextDecoder().decode(msg);
  const letter = (from: number) => {
    for (let i = from; i < s.length; i++) {
      const c = s.charCodeAt(i);
      if (c === 0x22) return -1;
      if ((c >= 0x41 && c <= 0x5a) || (c >= 0x61 && c <= 0x7a)) return i;
    }
    return -1;
  };
  const text = s.indexOf('"text":"');
  let i = text >= 0 ? letter(text + 8) : -1;
  if (i < 0) i = letter(s.indexOf('"oas":"') + 7);
  const at = enc.encode(s.slice(0, i)).length;
  const bytes = new Uint8Array(msg);
  bytes[at] ^= 0x20;
  return { bytes, at };
}

/** One base64 character of a witness's signature line changed, past its key ID, so the line still parses. */
export function forgeWitness(checkpoint: Uint8Array): Uint8Array {
  const lines = new TextDecoder().decode(checkpoint).split("\n");
  const host = lines[0].split("/s/")[0];
  let k = lines.length - 1;
  while (k >= 0 && !(lines[k].startsWith("— ") && !lines[k].startsWith(`— ${host} `))) k--;
  if (k < 0) return checkpoint;
  const l = lines[k];
  const at = l.length - 12;
  lines[k] = l.slice(0, at) + (l[at] === "A" ? "B" : "A") + l.slice(at + 1);
  return enc.encode(lines.join("\n"));
}

/** The size of the log a checkpoint note covers, if it reads as one. */
function signedSize(raw: Uint8Array): number | undefined {
  const note = parseNote(raw);
  const cp = typeof note === "string" ? note : parseCheckpoint(note.text);
  return typeof cp === "string" ? undefined : cp.size;
}

/**
 * A source that hands the verifier what the tamper demo changed and the rest as the host served it, and says what it
 * changed: an entry past the host's checkpoint, which the check doesn't read, gives way to the newest one it covers,
 * and a checkpoint no witness has cosigned yet has no seal to forge.
 */
export function tampered(src: Source, t: Tamper, changed: (c: Tamper) => void): Source {
  if (t.kind === "witness")
    return {
      ...src,
      checkpoint: async () => {
        const raw = await src.checkpoint();
        const out = forgeWitness(raw);
        if (out !== raw) changed(t);
        return out;
      },
    };
  let target = t.entry;
  return {
    ...src,
    checkpoint: async () => {
      const raw = await src.checkpoint();
      const size = signedSize(raw);
      if (size !== undefined) target = Math.min(target, size - 1);
      return raw;
    },
    entries: async (from, limit) => {
      const page = await src.entries(from, limit);
      if (target < from || target >= from + limit) return page;
      const list = parseEntries(page);
      if (typeof list === "string" || !list.some((e) => e.index === target)) return page;
      changed({ kind: "flip", entry: target });
      return writeEntries(list.map((e) => (e.index === target ? { ...e, message: flipByte(e.message).bytes } : e)));
    },
  };
}
