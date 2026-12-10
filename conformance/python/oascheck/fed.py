"""Rules 6's federation checks (docs/rules-6/federation.md), written from the design: a child checkpoint checked for an
anchor under the keys a parent holds, and fork evidence."""

import base64
import hashlib
import json

from . import jcs, merkle, note, smt, wire

ANCHOR_LEAVES = ["host_key", "tenure", "policy", "parent"]
STATE_PREFIX = "oas-state "


def _text(signed):
    i = signed.find(b"\n\n")
    if i < 0:
        raise note.NoteError("malformed signed note")
    return signed[:i + 1].decode("utf-8")


def _origin(origin):
    name, sep, rest = origin.partition("/s/")
    swarm, sep2, tenure = rest.partition("/")
    if not sep or not sep2 or not name or not swarm or not tenure.isdigit() or str(int(tenure)) != tenure:
        raise ValueError("origin %r isn't <name>/s/<swarm>/<tenure>" % origin)
    return name, swarm, int(tenure)


def _host_vkey(name, host_key):
    return note.vkey(name, note.TYPE_ED25519, wire.parse_did_key(host_key))


def _witness_rule(keys):
    vkeys = [w["vkey"] for w in keys.get("witnesses") or []]
    q = keys.get("witness_quorum") or len(vkeys)
    return vkeys, q


def _parse_under(signed, child, host_key, keys):
    """The checkpoint's origin parts, size and root, once its host's signature and the witness quorum check."""
    origin, size, root = note.parse_checkpoint_text(_text(signed))
    name, swarm, tenure = _origin(origin)
    if swarm != child:
        raise ValueError("another swarm's checkpoint")
    note.parse_checkpoint(signed, _host_vkey(name, host_key), [])
    vkeys, q = _witness_rule(keys)
    if not vkeys or note.cosigners(signed, vkeys) < q:
        raise ValueError("short of the witness quorum")
    return tenure, size, root


def _leaf_ok(root, leaf):
    p = leaf["proof"]
    other = (bytes.fromhex(p["other"]["key_hash"]), bytes.fromhex(p["other"]["value_hash"])) if p.get("other") else None
    found = "value" in leaf
    value = jcs.canonical(leaf["value"]) if found else None
    return smt.verify(root, leaf["key"], found, value, [bytes.fromhex(x) for x in p["siblings"] or []], other)


def check_anchor(child, keys, standbys, signed, leaves, last=None, consistency=None):
    """The keys the parent holds next, the parent the child names and its state root, or raises ValueError."""
    text = _text(signed)
    origin, size, root = note.parse_checkpoint_text(text)
    lines = text[:-1].split("\n")[3:]
    states = [l[len(STATE_PREFIX):] for l in lines if l.startswith(STATE_PREFIX)]
    if len(states) != 1 or not states[0].startswith(smt.PREFIX):
        raise ValueError("no state root")
    state = states[0]
    sroot = bytes.fromhex(state[len(smt.PREFIX):])
    if [l["key"] for l in leaves] != ANCHOR_LEAVES:
        raise ValueError("the leaves an anchor proves, in order")
    for l in leaves:
        if not _leaf_ok(sroot, l):
            raise ValueError("leaf %s doesn't verify" % l["key"])
    vals = {l["key"]: l.get("value") for l in leaves}
    host, tenure, pol, parent = vals["host_key"], vals["tenure"] or 0, vals["policy"], vals["parent"] or ""
    if not isinstance(host, str) or not isinstance(tenure, int) or not isinstance(pol, dict):
        raise ValueError("malformed leaves")
    got = {"host_key": host, "tenure": tenure,
           "witnesses": [{"name": w["name"], "vkey": w["vkey"]} for w in pol.get("witnesses") or []] or None,
           "witness_quorum": pol.get("witness_quorum", 0),
           "standbys": [{"name": s["name"], "key": s["key"], "vkey": s["vkey"]} for s in pol.get("standbys") or []] or None}
    if tenure < keys.get("tenure", 0):
        raise ValueError("an earlier tenure")
    if tenure == keys.get("tenure", 0) and host != keys["host_key"]:
        raise ValueError("another host in the tenure held")
    if tenure > keys.get("tenure", 0) and host not in [s["key"] for s in keys.get("standbys") or []]:
        raise ValueError("a host no standby held")
    t, size, root = _parse_under(signed, child, host, keys)
    if t != tenure:
        raise ValueError("origin and state tenure differ")
    old, oq = _witness_rule(keys)
    new, nq = _witness_rule(got)
    if (sorted(old), oq) != (sorted(new), nq) and (not new or note.cosigners(signed, new) < nq):
        raise ValueError("a handover short of the new quorum")
    sbs = [s["vkey"] for s in keys.get("standbys") or [] if s["key"] != host]
    if note.cosigners(signed, sbs) < standbys:
        raise ValueError("short of the standbys")
    if last is not None:
        if size <= last["size"]:
            raise ValueError("not past the last anchor")
        if not merkle.verify_consistency(last["size"], size, base64.b64decode(last["root"]), root,
                                         [base64.b64decode(x) for x in consistency or []]):
            raise ValueError("doesn't extend the last anchor")
    return got, parent, state


def _node(l, r):
    return hashlib.sha256(b"\x01" + l + r).digest()


def _roots(path, m, n):
    """RFC 9162's consistency verification from m to n over a path whose first hash is the subtree at m."""
    if m <= 0 or m >= n or not path:
        raise ValueError("malformed path")
    fn, sn = m - 1, n - 1
    while fn & 1:
        fn, sn = fn >> 1, sn >> 1
    fr = sr = path[0]
    for c in path[1:]:
        if sn == 0:
            raise ValueError("malformed path")
        if fn & 1 or fn == sn:
            fr, sr = _node(c, fr), _node(c, sr)
            while not fn & 1 and fn != 0:
                fn, sn = fn >> 1, sn >> 1
        else:
            sr = _node(sr, c)
        fn, sn = fn >> 1, sn >> 1
    if sn != 0:
        raise ValueError("malformed path")
    return fr, sr


def is_fork(child, keys, a, b, consistency):
    """Whether two checkpoints, valid under keys and of its tenure, are a fork; raises ValueError for evidence that
    doesn't check."""
    ta, sa, ra = _parse_under(a, child, keys["host_key"], keys)
    tb, sb, rb = _parse_under(b, child, keys["host_key"], keys)
    if ta != keys.get("tenure", 0) or tb != keys.get("tenure", 0):
        raise ValueError("another tenure")
    if sa > sb:
        sa, ra, sb, rb = sb, rb, sa, ra
    if sa == sb:
        return ra != rb
    old, root = _roots([base64.b64decode(x) for x in consistency or []], sa, sb)
    if root != rb:
        raise ValueError("the path doesn't yield the larger root")
    return old != ra
