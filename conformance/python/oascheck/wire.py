"""The wire format: did:key ids, message ids, swarm ids and the detached JWS on every message."""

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


def fold(s):
    """A field name as Go's encoding/json compares it: ASCII case aside, the Kelvin sign is k and the long s is s."""
    return "".join("k" if c == "\u212a" else "s" if c == "\u017f" else c.lower() if c < "\x80" else c for c in s)


# Go's view of a message. Go's encoding/json reads a message into proto.Message, and its swarm metadata into proto.Meta,
# in place: a key names a field exactly or up to case (fold), each such key decoding into what the field holds, so the
# last wins, null leaves a string or a struct as it is and makes a list or a map absent, a list decodes into the one
# before it element by element and a map adds to it, other keys are dropped, and a value of the wrong type is an
# error. A part's data and every metadata value are kept as written (json.RawMessage), null included.

_STR, _U64, _RAW = "str", "u64", "raw"
_PART = ("struct", {"text": _STR, "data": _RAW})
_MESSAGE = ("struct", {"messageId": _STR, "contextId": _STR, "taskId": _STR, "role": _STR,
                       "parts": ("slice", _PART), "extensions": ("slice", _STR), "metadata": ("map", _RAW)})
_META = ("struct", {"swarm": _STR, "author": _STR, "key": _STR, "n": _U64, "prev": _STR, "to": ("slice", _STR),
                    "seen": _STR, "sig": _STR})
_UNSET = object()  # a json.RawMessage nothing set, which Go leaves out


class _Slice:
    """A Go slice: the elements up to n of a backing array that a later decode into it reuses past n."""

    def __init__(self):
        self.backing, self.n = [], 0


def _zero(t):
    if t == _STR:
        return ""
    if t == _U64:
        return 0
    if t == _RAW:
        return _UNSET
    if t[0] == "struct":
        return {k: _zero(f) for k, f in t[1].items()}
    return None


def _decode(cur, v, t):
    if v is None:
        if t == _RAW:
            return None
        return None if isinstance(t, tuple) and t[0] != "struct" else cur
    if t == _RAW:
        return v
    if t == _STR:
        if not isinstance(v, str):
            raise ValueError("a string field holds another type")
        return v
    if t == _U64:
        try:
            text = jcs.number(float(v)) if isinstance(v, (int, float)) and not isinstance(v, bool) else ""
        except OverflowError:
            text = ""
        if not text.isdigit() or int(text) >= 1 << 64:
            raise ValueError("n isn't an unsigned 64-bit integer")
        return int(text)
    kind, inner = t
    if kind == "slice":
        if not isinstance(v, list):
            raise ValueError("a list field holds another type")
        s = cur if cur is not None and v else _Slice()
        for i, x in enumerate(v):
            if i >= len(s.backing):
                s.backing.append(_zero(inner))
            s.backing[i] = _decode(s.backing[i], x, inner)
        s.n = len(v)
        return s
    if not isinstance(v, dict):
        raise ValueError("an object field holds another type")
    if kind == "map":
        m = cur if cur is not None else {}
        for k, x in v.items():
            m[k] = _decode(_zero(inner), x, inner)
        return m
    folded = {fold(k): k for k in inner}
    for k, x in v.items():
        name = k if k in inner else folded.get(fold(k))
        if name is not None:
            cur[name] = _decode(cur[name], x, inner[name])
    return cur


def _elems(s):
    return None if s is None else s.backing[:s.n]


def go_message(msg):
    """msg as Go reads it into proto.Message, in the shape Go writes it: every field it reads, contextId, taskId, a
    part's text and data only when set. Its canonical form is the message's canonical bytes as Go hashes them.
    ValueError for a value of the wrong type, which Go can't read."""
    m = _decode(_zero(_MESSAGE), msg, _MESSAGE)
    out = {"messageId": m["messageId"], "role": m["role"], "extensions": _elems(m["extensions"]),
           "metadata": m["metadata"], "parts": None}
    for k in ("contextId", "taskId"):
        if m[k]:
            out[k] = m[k]
    if m["parts"] is not None:
        out["parts"] = []
        for p in _elems(m["parts"]):
            q = {"text": p["text"]} if p["text"] else {}
            if p["data"] is not _UNSET:
                q["data"] = p["data"]
            out["parts"].append(q)
    return out


def go_meta(msg):
    """The swarm metadata of a message in Go's view (go_message) as Go's SwarmMeta reads it: every field, n an int and
    to None when absent. ValueError when it has none or Go can't read it."""
    md = msg.get("metadata")
    if not isinstance(md, dict) or EXT not in md:
        raise ValueError("message has no swarm extension metadata")
    m = _decode(_zero(_META), md[EXT], _META)
    m["to"] = _elems(m["to"])
    return m


def canonical_entry(msg, raw):
    """Whether raw, which parses as msg, is a log entry's bytes: canonical, of a message as Go writes it back (its
    message and parts in Go's shape, its metadata values as written)."""
    try:
        return jcs.canonical(msg) == raw and jcs.canonical(go_message(msg)) == raw
    except (ValueError, jcs.JCSError):
        return False


def meta_value(meta, sig=True):
    """Swarm metadata as Go writes it: swarm, author, key and n always, every other field only when set."""
    out = {k: meta[k] for k in ("swarm", "author", "key", "n")}
    for k in ("prev", "to", "seen") + (("sig",) if sig else ()):
        if meta[k]:
            out[k] = meta[k]
    return out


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


def _payload(g, meta):
    c = dict(g, metadata=dict(g["metadata"]))
    c["metadata"][EXT] = meta_value(meta, sig=False)
    return jcs.canonical(c)


def signing_payload(msg):
    """What a message's signature covers, as Go builds it: the JCS form of the message in Go's view, its swarm
    metadata written from its fields as read and without sig."""
    g = go_message(msg)
    return _payload(g, go_meta(g))


def verify(msg):
    """Checks a parsed message's signature as Go does, over its fields as Go reads them; returns None if it verifies,
    else why not."""
    try:
        g = go_message(msg)
        meta = go_meta(g)
        pub = parse_did_key(meta["key"])
    except ValueError as e:
        return str(e)
    parts = meta["sig"].split(".")
    if len(parts) != 3 or parts[0] != JWS_HEADER or parts[1] != "":
        return "malformed detached JWS"
    try:
        raw = b64url_decode(parts[2])
    except ValueError as e:
        return str(e)
    signing_input = (JWS_HEADER + "." + b64url_encode(_payload(g, meta))).encode()
    k = (pub, signing_input, raw)
    if k not in _verified:
        if len(_verified) >= 1 << 16:
            _verified.clear()
        _verified[k] = ed25519.verify(pub, signing_input, raw)
    return None if _verified[k] else "bad signature"


# Verdicts on (key, signing input, signature), so the chain model and the state machine verify each entry once.
_verified = {}
