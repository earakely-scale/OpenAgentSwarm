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


def _int(v):
    """An integer as Go reads one into an int: a JSON number without a fraction (a parsed entry's numbers are doubles),
    else None."""
    if isinstance(v, bool) or not isinstance(v, (int, float)) or v != int(v):
        return None
    return int(v)


def read_leaves(signed, leaves):
    """The state root a checkpoint names and the keys and parent its leaves prove under it, or raises ValueError. It
    checks no signature (a rebind takes a child's keys from its own leaves)."""
    text = _text(signed)
    note.parse_checkpoint_text(text)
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
    host, tenure, pol, parent = vals["host_key"], _int(vals["tenure"] or 0), vals["policy"], vals["parent"] or ""
    if not isinstance(host, str) or tenure is None or tenure < 0 or not isinstance(pol, dict) or \
            not isinstance(parent, str) or _int(pol.get("witness_quorum") or 0) is None:
        raise ValueError("malformed leaves")
    got = {"host_key": host, "tenure": tenure,
           "witnesses": [{"name": w["name"], "vkey": w["vkey"]} for w in pol.get("witnesses") or []] or None,
           "witness_quorum": _int(pol.get("witness_quorum") or 0),
           "standbys": [{"name": s["name"], "key": s["key"], "vkey": s["vkey"]} for s in pol.get("standbys") or []] or None}
    return state, got, parent


def checked(child, keys, standbys, signed, leaves):
    """A child checkpoint checked for an anchor under the keys the parent holds: the keys it names, which the parent
    holds next, the parent it names, its state root, size and root; or raises ValueError."""
    state, got, parent = read_leaves(signed, leaves)
    tenure, host = got["tenure"], got["host_key"]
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
    return got, parent, state, size, root


def extends(old_size, old_root, size, root, consistency):
    """Whether a checkpoint of size and root extends an anchor of old_size and old_root (base64) by its consistency
    proof; any checkpoint extends a size of 0. Raises ValueError for a malformed proof."""
    if old_size == 0:
        return True
    if size <= old_size:
        return False
    proof = []
    for x in consistency or []:
        h = base64.b64decode(x, validate=True)
        if len(h) != 32:
            raise ValueError("a hash is 32 bytes")
        proof.append(h)
    return merkle.verify_consistency(old_size, size, base64.b64decode(old_root), root, proof)


def check_anchor(child, keys, standbys, signed, leaves, last=None, consistency=None):
    """The keys the parent holds next, the parent the child names and its state root, or raises ValueError."""
    got, parent, state, size, root = checked(child, keys, standbys, signed, leaves)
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


def _state_root(text):
    lines = text[:-1].split("\n")[3:]
    states = [l[len(STATE_PREFIX):] for l in lines if l.startswith(STATE_PREFIX)]
    if len(states) != 1 or not states[0].startswith(smt.PREFIX):
        raise ValueError("no state root")
    return states[0]


def _verify_leaf(state, leaf):
    if not _leaf_ok(bytes.fromhex(state[len(smt.PREFIX):]), leaf):
        raise ValueError("leaf %s doesn't verify" % leaf["key"])


def verify_reference(ref, host_key, witnesses, quorum):
    """A cross-swarm reference checked under the parent's host key and witness rule alone: what it shows (the parent,
    its checkpoint's size, the parent task, the child's status there, and the child state root and size the citation
    names), or raises ValueError."""
    signed = ref["parent"]["checkpoint"].encode("utf-8")
    text = _text(signed)
    origin, size, _ = note.parse_checkpoint_text(text)
    name, parent, _ = _origin(origin)
    note.parse_checkpoint(signed, _host_vkey(name, host_key), [])
    if note.cosigners(signed, witnesses) < quorum:
        raise ValueError("short of the witness quorum")
    state = _state_root(text)
    leaves, side = ref["parent"]["leaves"] or [], ref["child"]
    if len(leaves) != 2 or leaves[0]["key"] != "children/" + side["swarm"] or "value" not in leaves[1]:
        raise ValueError("a reference proves the parent's children/<child> and tasks/<task> leaves")
    for l in leaves:
        _verify_leaf(state, l)
    child, pt = leaves[0].get("value"), leaves[1]["value"]
    if not isinstance(child, dict) or not isinstance(pt, dict):
        raise ValueError("the parent holds no such child, or no such task")
    cit = pt.get("citation")
    if leaves[1]["key"] != "tasks/%s" % pt.get("id") or pt.get("status") != "accepted" or not isinstance(cit, dict) \
            or cit.get("child") != side["swarm"] or cit.get("task") != side["task"]:
        raise ValueError("the parent task wasn't accepted on a citation of this child task")
    leaf = side["leaf"]
    if leaf["key"] != "tasks/" + side["task"] or "value" not in leaf:
        raise ValueError("the reference doesn't prove the child task's leaf")
    _verify_leaf(cit["state"], leaf)
    ct = leaf["value"]
    o = ct.get("origin") if isinstance(ct, dict) else None
    if not isinstance(o, dict) or ct.get("status") != "accepted" or o.get("swarm") != parent or o.get("task") != pt["id"]:
        raise ValueError("the child task isn't an accepted task done for the parent task")
    return {"parent": parent, "size": size, "task": pt["id"], "child_status": child.get("status", ""),
            "child_state": cit["state"], "child_size": cit.get("size", 0)}
