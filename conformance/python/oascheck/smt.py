"""Rules 4's sparse Merkle map (docs/protocol.md, "The state map"): roots, proofs and rules 5's multiproofs."""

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


def verify_multi(root, leaves, depths, hashes):
    """Whether a multiproof shows each (key, value bytes) of leaves, keys distinct, against root."""
    if not leaves or len(depths) != len(leaves):
        return False
    items = sorted(((sha(k.encode("utf-8")), sha(v)) for k, v in leaves), key=lambda x: x[0])
    if any(items[i][0] == items[i - 1][0] for i in range(1, len(items))):
        return False
    ls = [(k, leaf_hash(k, v), d) for (k, v), d in zip(items, depths)]
    pos = [0]

    def sibling():
        if pos[0] == len(hashes):
            raise ValueError("out of hashes")
        pos[0] += 1
        return hashes[pos[0] - 1]

    def walk(lo, hi, depth):
        if hi - lo == 1:
            d = ls[lo][2]
            if d < depth or d > 256:
                raise ValueError("a leaf off its path")
            if d == depth:
                return ls[lo][1]
        elif depth == 256:
            raise ValueError("keys sharing a path")
        mid = lo
        while mid < hi and bit(ls[mid][0], depth) == 0:
            mid += 1
        left = walk(lo, mid, depth + 1) if mid > lo else sibling()
        right = walk(mid, hi, depth + 1) if mid < hi else sibling()
        return node_hash(left, right)

    try:
        h = walk(0, len(ls), 0)
    except ValueError:
        return False
    return pos[0] == len(hashes) and h == root
