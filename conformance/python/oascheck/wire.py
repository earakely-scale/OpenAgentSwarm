"""The wire format: did:key ids, message ids, swarm ids and the detached JWS on every message."""

import copy
import hashlib

from . import ed25519, jcs
from .encoding import b32lower, b58decode, b58encode, b64url_decode, b64url_encode

EXT = "https://github.com/earakely-scale/OpenAgentSwarm/ext/swarm/v1"
JWS_HEADER = b64url_encode(b'{"alg":"Ed25519"}')


def did_key(pub):
    return "did:key:z" + b58encode(b"\xed\x01" + pub)


def parse_did_key(did):
    """The Ed25519 public key a did:key names; ValueError for anything else."""
    if not isinstance(did, str) or not did.startswith("did:key:z"):
        raise ValueError("not a base58btc did:key")
    raw = b58decode(did[len("did:key:z"):])
    if len(raw) != 34 or raw[:2] != b"\xed\x01":
        raise ValueError("not an Ed25519 did:key")
    return raw[2:]


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def swarm_id(genesis_id):
    return "oas1" + b32lower(bytes.fromhex(genesis_id[len("sha256:"):]))


def meta_of(msg):
    md = msg.get("metadata") if isinstance(msg, dict) else None
    meta = md.get(EXT) if isinstance(md, dict) else None
    return meta if isinstance(meta, dict) else None


def fold(s):
    """A field name as Go's encoding/json compares it: ASCII case aside, the Kelvin sign is k and the long s is s."""
    return "".join("k" if c == "\u212a" else "s" if c == "\u017f" else c.lower() if c < "\x80" else c for c in s)


def action_of(msg):
    """The first data part that is an object with a non-empty string "oas", as the rules read the action: the key up
    to case, the last such key winning and null ones skipped, and a part whose "oas" isn't a string no action. The
    object is returned with its kind under "oas"."""
    for part in msg.get("parts") or []:
        data = part.get("data") if isinstance(part, dict) else None
        if not isinstance(data, dict):
            continue
        kind = ""
        for k, v in data.items():
            if fold(k) == "oas" and v is not None:
                kind = v if isinstance(v, str) else None
                if kind is None:
                    break
        if kind:
            return dict(data, oas=kind)
    return None


def text_of(msg):
    return "\n".join(p["text"] for p in msg.get("parts") or [] if isinstance(p, dict) and p.get("text"))


def signing_payload(msg):
    m = copy.deepcopy(msg)
    meta_of(m).pop("sig", None)
    return jcs.canonical(m)


def verify(msg):
    """Checks a parsed message's signature; returns None if it verifies, else why not."""
    meta = meta_of(msg)
    if meta is None:
        return "no swarm metadata"
    try:
        pub = parse_did_key(meta.get("key"))
    except ValueError as e:
        return str(e)
    sig = meta.get("sig")
    parts = sig.split(".") if isinstance(sig, str) else []
    if len(parts) != 3 or parts[0] != JWS_HEADER or parts[1] != "":
        return "malformed detached JWS"
    try:
        raw = b64url_decode(parts[2])
    except ValueError as e:
        return str(e)
    signing_input = (JWS_HEADER + "." + b64url_encode(signing_payload(msg))).encode()
    k = (pub, signing_input, raw)
    if k not in _verified:
        if len(_verified) >= 1 << 16:
            _verified.clear()
        _verified[k] = ed25519.verify(pub, signing_input, raw)
    return None if _verified[k] else "bad signature"


# Verdicts on (key, signing input, signature), so the chain model and the state machine verify each entry once.
_verified = {}
