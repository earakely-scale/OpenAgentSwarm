"""Rules 4's sparse Merkle map (docs/protocol.md, "The state map"): roots and proofs."""

import hashlib

EMPTY = bytes(32)
PREFIX = "smt-sha256:"


def sha(b):
    return hashlib.sha256(b).digest()


def leaf_hash(key_hash, value_hash):
    return sha(b"\x00" + key_hash + value_hash)


def node_hash(left, right):
    return sha(b"\x01" + left + right)


def bit(h, i):
    return (h[i // 8] >> (7 - i % 8)) & 1


def root_of(leaves):
    """The root of a list of (key, value bytes), built from scratch."""
    items = [(sha(k.encode("utf-8")), sha(v)) for k, v in leaves]

    def build(items, depth):
        if not items:
            return EMPTY
        if len(items) == 1:
            return leaf_hash(*items[0])
        return node_hash(build([x for x in items if bit(x[0], depth) == 0], depth + 1),
                         build([x for x in items if bit(x[0], depth) == 1], depth + 1))

    return build(items, 0)


def verify(root, key, found, value, siblings, other):
    """Whether the proof shows key holding value (found) or nothing, against root."""
    if len(siblings) > 256:
        return False
    kh = sha(key.encode("utf-8"))
    if found:
        if other is not None:
            return False
        h = leaf_hash(kh, sha(value))
    elif other is None:
        h = EMPTY
    else:
        okh, ovh = other
        if okh == kh or any(bit(okh, i) != bit(kh, i) for i in range(len(siblings))):
            return False
        h = leaf_hash(okh, ovh)
    for i in range(len(siblings) - 1, -1, -1):
        h = node_hash(h, siblings[i]) if bit(kh, i) == 0 else node_hash(siblings[i], h)
    return h == root
