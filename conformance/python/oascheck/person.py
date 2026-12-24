"""Person keys (docs/protocol.md, "Person keys"): OpenSSH key texts and fingerprints, SSHSIG signatures in the
namespace oas-person checked over Ed25519 (OpenSSH's PROTOCOL.sshsig and PROTOCOL.u2f), the statements a person signs,
and the signatures a principal.person_key needs."""

import base64
import hashlib
import json
import re
import struct

from . import ed25519, jcs, wire

ED25519 = "ssh-ed25519"
SK_ED25519 = "sk-ssh-ed25519@openssh.com"
NAMESPACE = "oas-person"
MAX_KEY_TEXT = 256
MAX_SIG = 1024
MAX_SIGS = 3
USER_PRESENCE = 0x01
STATEMENT_RULES = 7
MAX_DEPTH = 32
MAX_LINE = 16 << 10
LINE_PREFIX = "oas-person-bind:"
_B64 = re.compile(r"[A-Za-z0-9+/]*={0,2}")
_SURROGATE = re.compile("[\ud800-\udfff]")
_IDENTIFIER = re.compile(r"[\x21-\x7e]*")
_ESCAPE = re.compile(r"\\(u([0-9A-Fa-f]{4})|.)", re.S)


class Refused(ValueError):
    pass


class _Reader:
    def __init__(self, b):
        self.b, self.i = b, 0

    def take(self, n):
        if self.i + n > len(self.b):
            raise Refused("it ends early")
        out = self.b[self.i:self.i + n]
        self.i += n
        return out

    def u32(self):
        return struct.unpack(">I", self.take(4))[0]

    def string(self):
        n = self.u32()
        if self.i + n > len(self.b):
            raise Refused("a string runs past its end")
        return self.take(n)

    def done(self):
        if self.i != len(self.b):
            raise Refused("%d bytes after its end" % (len(self.b) - self.i))


def _string(b):
    return struct.pack(">I", len(b)) + b


def _std_b64(text, what):
    """The bytes of text, the standard padded base64 that is the only encoding of them."""
    if not _B64.fullmatch(text):
        raise Refused("%s isn't in standard base64" % what)
    try:
        raw = base64.b64decode(text, validate=True)
    except ValueError:
        raise Refused("%s isn't in standard base64" % what)
    if base64.b64encode(raw).decode("ascii") != text:
        raise Refused("%s isn't in standard base64" % what)
    return raw


class Key:
    """A person key; app is a security key's application, as bytes, which needn't be UTF-8."""

    def __init__(self, typ, pub, app=b""):
        self.type, self.pub, self.app = typ, pub, app

    def blob(self):
        b = _string(self.type.encode()) + _string(self.pub)
        return b + _string(self.app) if self.type == SK_ED25519 else b

    def text(self):
        return self.type + " " + base64.b64encode(self.blob()).decode("ascii")

    def fingerprint(self):
        return "SHA256:" + base64.b64encode(hashlib.sha256(self.blob()).digest()).decode("ascii").rstrip("=")

    def __eq__(self, other):
        return (self.type, self.pub, self.app) == (other.type, other.pub, other.app)


def check_point(pub):
    """Refused unless pub is the one encoding of a point on Ed25519 (RFC 8032, 5.1.3) whose order isn't small:
    [8]A the identity lets anyone sign under A, in libraries that don't refuse it."""
    n = int.from_bytes(pub, "little")
    if n & ((1 << 255) - 1) >= ed25519.P:
        raise Refused("a person key isn't the one encoding of its point: its y is 2^255-19 or more")
    if ed25519.decode(pub) is None:
        if ed25519.decode(bytes(pub[:31]) + bytes([pub[31] & 0x7f])) is not None:
            raise Refused("a person key isn't the one encoding of its point: its x is 0 and its sign bit is set")
        raise Refused("a person key isn't a point on Ed25519")
    if ed25519.small_order(ed25519.decode(pub)):
        raise Refused("a person key is one of Ed25519's 8 points of small order, under which anyone can sign")


def parse_key_blob(blob):
    r = _Reader(blob)
    try:
        typ = r.string().decode("utf-8", "replace")
        pub = r.string()
        app = r.string() if typ == SK_ED25519 else b""
    except Refused:
        raise Refused("a person key's blob doesn't parse")
    if typ not in (ED25519, SK_ED25519):
        raise Refused("a person key is %s or %s, not %r" % (ED25519, SK_ED25519, typ))
    r.done()
    if len(pub) != 32:
        raise Refused("an Ed25519 key is 32 bytes, not %d" % len(pub))
    if typ == SK_ED25519 and not app.startswith(b"ssh:"):
        raise Refused("a security key's application starts with ssh:, not %r" % app)
    if b"\x00" in app:
        raise Refused("a security key's application holds a NUL byte")
    check_point(pub)
    return Key(typ, pub, app)


def parse_key(text):
    """A key's text: its type, one space and the standard base64 of its blob, at most 256 bytes, nothing else."""
    if len(text.encode("utf-8", "surrogatepass")) > MAX_KEY_TEXT:
        raise Refused("a person key is at most %d bytes" % MAX_KEY_TEXT)
    typ, sep, b64 = text.partition(" ")
    if not sep or not typ or not b64:
        raise Refused("a person key is its type, a space and its blob in base64, with no comment")
    k = parse_key_blob(_std_b64(b64, "a person key's blob"))
    if k.type != typ:
        raise Refused("the key's text names %r and its blob %r" % (typ, k.type))
    return k


def parse_signature(blob):
    """An SSHSIG blob, read exactly: (key, namespace, hash, sig, flags, counter)."""
    r = _Reader(blob)
    try:
        if r.take(6) != b"SSHSIG":
            raise Refused("an SSHSIG signature starts with SSHSIG")
    except Refused:
        raise Refused("an SSHSIG signature starts with SSHSIG")
    version = r.u32()
    if version != 1:
        raise Refused("an SSHSIG signature is version 1, not %d" % version)
    key_blob, ns, reserved, hash_name, inner = (r.string() for _ in range(5))
    r.done()
    key = parse_key_blob(key_blob)
    if reserved:
        raise Refused("an SSHSIG signature's reserved field is empty")
    if hash_name not in (b"sha512", b"sha256"):
        raise Refused("an SSHSIG signature's hash is sha512 or sha256, not %r" % hash_name)
    r = _Reader(inner)
    if r.string() != key.type.encode():
        raise Refused("the signature inside isn't of its key's type")
    sig = r.string()
    flags = counter = 0
    if key.type == SK_ED25519:
        flags = r.take(1)[0]
        counter = r.u32()
    r.done()
    if len(sig) != 64:
        raise Refused("an Ed25519 signature is 64 bytes, not %d" % len(sig))
    return key, ns, hash_name.decode(), sig, flags, counter


def signed_data(ns, hash_name, message):
    h = hashlib.new(hash_name, message).digest()
    return b"SSHSIG" + _string(ns) + _string(b"") + _string(hash_name.encode()) + _string(h)


def sk_payload(app, flags, counter, data):
    return (hashlib.sha256(app).digest() + bytes([flags]) + struct.pack(">I", counter)
            + hashlib.sha256(data).digest())


def verify(key, message, blob):
    """Refused unless blob is key's SSHSIG signature of message in the namespace oas-person; a security key's must
    carry the user presence flag."""
    signer, ns, hash_name, sig, flags, counter = parse_signature(blob)
    if signer != key:
        raise Refused("the signature is by %s, not %s" % (signer.fingerprint(), key.fingerprint()))
    if ns != NAMESPACE.encode():
        raise Refused("the signature is in the namespace %r, not %s" % (ns, NAMESPACE))
    data = signed_data(ns, hash_name, message)
    if key.type == SK_ED25519:
        if not flags & USER_PRESENCE:
            raise Refused("the security key's signature doesn't say the person touched it")
        data = sk_payload(key.app, flags, counter, data)
    if not ed25519.verify(key.pub, data, sig):
        raise Refused("the signature doesn't verify")


def decode_sig(text):
    if len(text) > MAX_SIG:
        raise Refused("a person signature is at most %d bytes of base64" % MAX_SIG)
    return _std_b64(text, "a person signature")


def text(s):
    """A JSON string as Go's encoding/json reads it: a lone surrogate, which Python's json keeps, is U+FFFD."""
    return _SURROGATE.sub("\ufffd", s)


def _omit_empty(v):
    if isinstance(v, dict):
        out = {k: _omit_empty(x) for k, x in v.items()}
        return {k: x for k, x in out.items() if x not in ("", False, 0, None, {}, [])}
    return v


_STATEMENT_STRINGS = ("kind", "swarm", "principal", "key", "recovery", "admitted_by", "proposal", "entry", "type",
                      "value", "rationale", "choice")


def statement_bytes(fields):
    """What a person signs: the line oas-person, then the JCS form of the fields that aren't empty, false, zero, an
    object with none or an empty list; kind, swarm, rules and principal always. A proposal's evidence is the log
    indexes it cites, in its order. A field of the wrong type is refused, as Go's typed statement can't hold it."""
    fields = dict(fields)
    for k in _STATEMENT_STRINGS:
        v = fields.get(k, "")
        if not isinstance(v, str):
            raise Refused("the statement's %s isn't a string" % k)
        fields[k] = text(v)
    for k in ("rules", "round"):
        v = fields.get(k, 0)
        if type(v) is not int or not 0 <= v < 1 << 64:
            raise Refused("the statement's %s isn't a whole number" % k)
    if type(fields.get("strike", False)) is not bool:
        raise Refused("the statement's strike isn't true or false")
    ev = fields.get("evidence")
    if ev is None:
        ev = []
    if not isinstance(ev, list) or not all(type(e) is int and -(1 << 63) <= e < 1 << 63 for e in ev):
        raise Refused("the statement's evidence isn't a list of log indexes")
    fields["evidence"] = list(ev)
    prev = fields.get("previous") or {}
    if not isinstance(prev, dict) or not all(isinstance(prev.get(k, ""), str) for k in ("key", "recovery")):
        raise Refused("the statement's previous isn't a binding")
    if prev:
        fields["previous"] = {k: text(prev.get(k, "")) for k in ("key", "recovery")}
    body = _omit_empty(fields)
    for k in ("kind", "swarm", "rules", "principal"):
        body[k] = fields[k]
    return b"oas-person\n" + jcs.canonical(body)


_ACTION_FIELDS = ("oas", "key", "recovery", "admitted_by", "strike", "sigs")


def _exact(obj, names, what):
    """obj's fields by their exact names; a key that names one only up to case refuses it."""
    if not isinstance(obj, dict):
        raise Refused("%snot a JSON object" % what)
    for k in obj:
        if k not in names:
            for n in names:
                if wire.fold(k) == n:
                    raise Refused("%sthe key %r names the field %r only up to case" % (what, k, n))
    return obj


def _string_field(obj, name):
    v = obj.get(name)
    if v is None:
        return ""
    if not isinstance(v, str):
        raise Refused("%r isn't a string" % name)
    return text(v)


def _identifier(field, v):
    """Refused unless v, a principal's, swarm's or fingerprint's name, is printable ASCII without spaces; the error
    names the field, never the text."""
    if not _IDENTIFIER.fullmatch(v):
        raise Refused("%r holds a character that isn't printable ASCII" % field)


def action_fields(obj):
    """A principal.person_key action read by its fields' exact names, as Go's DecodeAction reads it: every field given,
    null the field left out; a value of the wrong type, or an admitted_by or signature key that isn't printable ASCII,
    is refused."""
    _exact(obj, _ACTION_FIELDS, "a principal.person_key action: ")
    a = {k: _string_field(obj, k) for k in ("oas", "key", "recovery", "admitted_by")}
    if a["oas"] != "principal.person_key":
        raise Refused("the action is a principal.person_key, not %r" % a["oas"])
    _identifier("admitted_by", a["admitted_by"])
    strike = obj.get("strike")
    if strike is not None and type(strike) is not bool:
        raise Refused("'strike' isn't true or false")
    a["strike"] = bool(strike)
    sigs = obj.get("sigs")
    if sigs is not None and not isinstance(sigs, list):
        raise Refused("'sigs' isn't a list")
    a["sigs"] = []
    for s in sigs or []:
        _exact(s, ("key", "sig"), 'a signature in "sigs": ')
        sig = {"key": _string_field(s, "key"), "sig": _string_field(s, "sig")}
        _identifier("a signature's key", sig["key"])
        a["sigs"].append(sig)
    return a


def _pairs(pairs):
    out = {}
    for k, v in pairs:
        k = text(k)
        if k in out:
            raise Refused("the key %r is given twice" % k)
        out[k] = v
    return out


def _no_constant(name):
    raise Refused("%s isn't JSON" % name)


def _readable(s):
    """Refused for text two readers could take differently, or that a recursive reader can't take: nesting deeper
    than MAX_DEPTH, or half of a surrogate pair alone, escaped or not."""
    if _SURROGATE.search(s):
        raise Refused("a lone surrogate")
    depth, i, n = 0, 0, len(s)
    while i < n:
        c = s[i]
        if c == '"':
            i += 1
            while i < n and s[i] != '"':
                if s[i] == "\\":
                    m = _ESCAPE.match(s, i)
                    if m is None:
                        break
                    u = int(m.group(2), 16) if m.group(2) else -1
                    if 0xdc00 <= u <= 0xdfff:
                        raise Refused("a lone surrogate")
                    if 0xd800 <= u <= 0xdbff:
                        lo = _ESCAPE.match(s, m.end())
                        if not (lo and lo.group(2) and 0xdc00 <= int(lo.group(2), 16) <= 0xdfff):
                            raise Refused("a lone surrogate")
                        m = lo
                    i = m.end()
                else:
                    i += 1
        elif c in "[{":
            depth += 1
            if depth > MAX_DEPTH:
                raise Refused("nested deeper than %d" % MAX_DEPTH)
        elif c in "]}":
            depth -= 1
        i += 1
    return s


def _loads(raw):
    """One JSON value from text, or from bytes that are UTF-8 with no byte order mark, with no key given twice in any
    object; numbers aren't kept."""
    if isinstance(raw, (bytes, bytearray)):
        try:
            raw = bytes(raw).decode("utf-8")
        except UnicodeDecodeError:
            raise Refused("not UTF-8")
    _readable(raw)
    try:
        return json.loads(raw, object_pairs_hook=_pairs, parse_constant=_no_constant, parse_int=lambda s: 0,
                          parse_float=lambda s: 0.0)
    except Refused:
        raise
    except (ValueError, RecursionError):
        raise Refused("not JSON")


def decode_action(raw):
    """A principal.person_key action from its JSON text: one object with nothing after it and no key given twice in
    any object, read by action_fields."""
    return action_fields(_loads(raw))


def parse_line(text):
    """A binding line, with any spaces, tabs or line ends around it: oas-person-bind: and the unpadded base64url of
    its JSON, nothing else; the JSON read as an action's, its swarm and principal printable ASCII."""
    text = text.strip(" \t\r\n")
    if not text.startswith(LINE_PREFIX):
        raise Refused("a binding line starts with %s" % LINE_PREFIX)
    if len(text.encode("utf-8", "surrogatepass")) > MAX_LINE:
        raise Refused("a binding line is at most %d bytes" % MAX_LINE)
    body = text[len(LINE_PREFIX):]
    try:
        raw = base64.urlsafe_b64decode(body + "=" * (-len(body) % 4))
    except ValueError:
        raise Refused("a binding line's body isn't base64url")
    if base64.urlsafe_b64encode(raw).decode("ascii").rstrip("=") != body:
        raise Refused("a binding line's body is unpadded base64url and nothing else")
    obj = _exact(_loads(raw), ("swarm", "principal", "previous", "action", "admitter"), "a binding line: ")
    line = {k: _string_field(obj, k) for k in ("swarm", "principal", "admitter")}
    _identifier("swarm", line["swarm"])
    _identifier("principal", line["principal"])
    prev = obj.get("previous")
    if prev is not None:
        _exact(prev, ("key", "recovery"), '"previous": ')
    line["previous"] = {k: _string_field(prev or {}, k) for k in ("key", "recovery")}
    if obj.get("action") is None:
        raise Refused("a binding line carries a principal.person_key action")
    line["action"] = action_fields(obj["action"])
    if not line["swarm"] or not line["principal"]:
        raise Refused("a binding line names its swarm and principal")
    return line


def binding_statement(swarm, principal, prev, action):
    return statement_bytes({"kind": "principal.person_key", "swarm": swarm, "rules": STATEMENT_RULES,
                            "principal": principal, "key": action["key"], "recovery": action["recovery"],
                            "previous": {"key": prev.get("key", ""), "recovery": prev.get("recovery", "")},
                            "admitted_by": action["admitted_by"], "strike": action["strike"]})


def signers(prev, nxt, admitter):
    """The slots a change of binding from prev to nxt needs filled, each the keys any one of which fills it: each key
    bound anew, then the one the binding as it stands asks for (the admitter's for a first binding, "" for the root)."""
    pk, pr = prev.get("key", ""), prev.get("recovery", "")
    nk, nr = nxt.get("key", ""), nxt.get("recovery", "")
    if (pk, pr) == (nk, nr):
        raise Refused("the binding changes nothing")
    if nk and nk == nr:
        raise Refused("a person key and its recovery key are two keys")
    if not pk and not pr and not nk:
        raise Refused("a first binding binds a key")
    slots = []
    if nk and nk != pk:
        slots.append([nk])
    if nr and nr != pr:
        slots.append([nr])
    if not pk and not pr:
        if admitter:
            slots.append([admitter])
    elif not pr:
        slots.append([pk])
    elif pk and not nk and nr == pr:
        slots.append([pk, pr])
    else:
        slots.append([pr])
    return slots


def check_binding(swarm, principal, prev, action, admitter):
    """Refused unless action's signatures are exactly one by a key of each slot signers gives, each over the
    binding's statement; what needs the swarm's state is left to the state machine of rules 7."""
    action = action_fields(action)
    if not action["admitted_by"]:
        admitter = ""
    for k in (action["key"], action["recovery"], prev.get("key", ""), prev.get("recovery", ""), admitter):
        if k:
            parse_key(k)
    sigs = action.get("sigs") or []
    if not 1 <= len(sigs) <= MAX_SIGS:
        raise Refused("a binding carries 1 to %d person signatures, not %d" % (MAX_SIGS, len(sigs)))
    first = not prev.get("key") and not prev.get("recovery")
    if action.get("admitted_by"):
        if not first:
            raise Refused("admitted_by names an admission where none is due")
        if not admitter:
            raise Refused("the admitting principal has no person key bound")
    else:
        admitter = ""
    slots = signers(prev, {"key": action.get("key", ""), "recovery": action.get("recovery", "")}, admitter)
    msg = binding_statement(swarm, principal, prev, action)
    filled, seen = [False] * len(slots), set()
    for s in sigs:
        if s["key"] in seen:
            raise Refused("two signatures by %s" % s["key"])
        seen.add(s["key"])
        match = next(((i, parse_key(t)) for i, slot in enumerate(slots) if not filled[i] for t in slot
                      if parse_key(t).fingerprint() == s["key"]), None)
        if match is None:
            raise Refused("a signature by %s, which this binding doesn't ask for" % s["key"])
        verify(match[1], msg, decode_sig(s["sig"]))
        filled[match[0]] = True
    if not all(filled):
        raise Refused("the binding needs a signature by every slot")
