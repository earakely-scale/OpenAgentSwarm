"""Ed25519 verification (RFC 8032), with S required below the group order and R compared as bytes, as Go does."""

import hashlib

P = 2**255 - 19
L = 2**252 + 27742317777372353535851937790883648493
D = -121665 * pow(121666, P - 2, P) % P
SQRT_M1 = pow(2, (P - 1) // 4, P)
IDENTITY = (0, 1, 1, 0)


def _add(a, b):
    x1, y1, z1, t1 = a
    x2, y2, z2, t2 = b
    pa = (y1 - x1) * (y2 - x2) % P
    pb = (y1 + x1) * (y2 + x2) % P
    pc = t1 * 2 * D * t2 % P
    pd = z1 * 2 * z2 % P
    e, f, g, h = pb - pa, pd - pc, pd + pc, pb + pa
    return (e * f % P, g * h % P, f * g % P, e * h % P)


def _double(a):
    x1, y1, z1, _ = a
    pa, pb, pc = x1 * x1 % P, y1 * y1 % P, 2 * z1 * z1 % P
    e = ((x1 + y1) * (x1 + y1) - pa - pb) % P
    g, h = pb - pa, -pa - pb
    f = g - pc
    return (e * f % P, g * h % P, f * g % P, e * h % P)


def _mul(s, pt):
    """[s]pt by 4-bit windows: a table of pt's first 15 multiples, then four doublings and an add per window."""
    table = [IDENTITY, pt]
    for _ in range(14):
        table.append(_add(table[-1], pt))
    q = IDENTITY
    for shift in range((max(s.bit_length(), 1) + 3) // 4 * 4 - 4, -4, -4):
        q = _double(_double(_double(_double(q))))
        q = _add(q, table[(s >> shift) & 15])
    return q


def _base_mul(s):
    """[s]B from a table of each 4-bit window's multiples of the base point, built once."""
    q = IDENTITY
    for i, row in enumerate(_BASE_TABLE):
        n = (s >> (4 * i)) & 15
        if n:
            q = _add(q, row[n])
    return q


def _x(y, sign):
    u = (y * y - 1) % P
    v = (D * y * y + 1) % P
    x = u * pow(v, 3, P) * pow(u * pow(v, 7, P), (P - 5) // 8, P) % P
    if v * x * x % P == (-u) % P:
        x = x * SQRT_M1 % P
    elif v * x * x % P != u:
        return None
    if x == 0 and sign:
        return None
    if x & 1 != sign:
        x = P - x
    return x


def decode(b):
    if len(b) != 32:
        return None
    n = int.from_bytes(b, "little")
    y, sign = n & ((1 << 255) - 1), n >> 255
    if y >= P:
        return None
    x = _x(y, sign)
    if x is None:
        return None
    return (x, y, 1, x * y % P)


def encode(pt):
    x, y, z, _ = pt
    zi = pow(z, P - 2, P)
    x, y = x * zi % P, y * zi % P
    return (y | (x & 1) << 255).to_bytes(32, "little")


_BY = 4 * pow(5, P - 2, P) % P
BASE = (_x(_BY, 0), _BY, 1, _x(_BY, 0) * _BY % P)


def _base_table():
    rows, pt = [], BASE
    for _ in range(64):
        row = [IDENTITY, pt]
        for _ in range(14):
            row.append(_add(row[-1], pt))
        rows.append(row)
        pt = _double(_double(_double(_double(pt))))
    return rows


_BASE_TABLE = _base_table()


def public_key(seed):
    h = hashlib.sha512(seed).digest()
    a = int.from_bytes(h[:32], "little")
    a &= (1 << 254) - 8
    a |= 1 << 254
    return encode(_base_mul(a))


def verify(pub, msg, sig):
    if len(pub) != 32 or len(sig) != 64:
        return False
    a = decode(pub)
    if a is None:
        return False
    s = int.from_bytes(sig[32:], "little")
    if s >= L:
        return False
    k = int.from_bytes(hashlib.sha512(sig[:32] + pub + msg).digest(), "little") % L
    neg_a = ((-a[0]) % P, a[1], a[2], (-a[3]) % P)
    r = _add(_base_mul(s), _mul(k, neg_a))
    return encode(r) == sig[:32]
