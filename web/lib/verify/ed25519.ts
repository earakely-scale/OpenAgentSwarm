import { hex, unhex } from "./bytes";

export type Ed25519 = {
  /** "webcrypto" when the browser checks signatures itself, "noble" for the pinned pure-JS fallback. */
  engine: "webcrypto" | "noble";
  verify(publicKey: Uint8Array, message: Uint8Array, signature: Uint8Array): Promise<boolean>;
};

const bytes = (s: string) => unhex(s) as Uint8Array<ArrayBuffer>;

/** RFC 8032's second test vector, a signature of the byte 0x72: a browser that checks it checks Ed25519. Not the first,
 * of the empty message, which WebKit's WebCrypto refuses however it is signed: the log signs no empty message, and that
 * probe sent Safari to the pure-JS fallback, several times slower. */
const PROBE = {
  pub: bytes("3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c"),
  msg: bytes("72"),
  sig: bytes("92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00"),
};

async function webcrypto(): Promise<Ed25519 | undefined> {
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) return undefined;
  const keys = new Map<string, Promise<CryptoKey>>();
  const key = (pub: Uint8Array) => {
    const id = hex(pub);
    let k = keys.get(id);
    if (!k) {
      k = subtle.importKey("raw", new Uint8Array(pub), { name: "Ed25519" }, false, ["verify"]);
      keys.set(id, k);
    }
    return k;
  };
  const verify = async (pub: Uint8Array, msg: Uint8Array, sig: Uint8Array) => {
    if (pub.length !== 32 || sig.length !== 64) return false;
    try {
      return await subtle.verify({ name: "Ed25519" }, await key(pub), new Uint8Array(sig), new Uint8Array(msg));
    } catch {
      return false;
    }
  };
  try {
    const ok = await subtle.verify({ name: "Ed25519" }, await key(PROBE.pub), PROBE.sig, PROBE.msg);
    const bad = await subtle.verify({ name: "Ed25519" }, await key(PROBE.pub), PROBE.sig, new Uint8Array([0x73]));
    return ok && !bad ? { engine: "webcrypto", verify } : undefined;
  } catch {
    return undefined;
  }
}

async function noble(): Promise<Ed25519> {
  const ed = await import("@noble/ed25519");
  return {
    engine: "noble",
    verify: async (pub, msg, sig) => {
      try {
        return await ed.verifyAsync(sig, msg, pub, { zip215: false });
      } catch {
        return false;
      }
    },
  };
}

/** Ed25519 verification: WebCrypto's where the browser has it, else the pinned pure-JS one, loaded only then. */
export async function ed25519(prefer?: "noble"): Promise<Ed25519> {
  return (prefer === "noble" ? undefined : await webcrypto()) ?? noble();
}
