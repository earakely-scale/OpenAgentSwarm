"""BLS signatures of drand's bls-unchained-g1-rfc9380 scheme on BLS12-381, verified in pure Python.

A round's signature is a compressed G1 point signing SHA-256 of the round as 8 big-endian bytes, hashed to G1 as
RFC 9380 section 8.8.1 says (expand_message_xmd with SHA-256, simplified SWU, the 11-isogeny, clearing by h_eff), under
the chain's compressed G2 public key: e(sig, g2) == e(H(m), pk). Points are decoded as circl's SetBytes decodes them
(ZCash/IETF flags, canonical coordinates, on the curve, in the prime-order subgroup), and neither may be the identity.
G1 membership is Scott's endomorphism test (eprint 2021/1130). The pairing is the optimal ate pairing with G2 lines
precomputed in affine form, sparse line multiplication, Granger-Scott cyclotomic squaring (eprint 2009/565), and the
final exponentiation's hard part by the x-chain of Hayashida, Hayasaka and Teruya (eprint 2020/875), which raises to
three times the hard exponent; that keeps the result 1 exactly when the pairing is 1. Batches under one key are
checked with random 64-bit scalars and bisected when they fail.
"""

import binascii
import hashlib
import secrets

P = 0x1A0111EA397FE69A4B1BA7B6434BACD764774B84F38512BF6730D2A0F6B0F6241EABFFFEB153FFFFB9FEFFFFFFFFAAAB
R = 0x73EDA753299D7D483339D80809A1D80553BDA402FFFE5BFEFFFFFFFF00000001
X = 0xD201000000010000  # the curve parameter is -X

SCHEME = "bls-unchained-g1-rfc9380"
DST = b"BLS_SIG_BLS12381G1_XMD:SHA-256_SSWU_RO_NUL_"

G1 = (
    0x17F1D3A73197D7942695638C4FA9AC0FC3688C4F9774B905A14E3A3F171BAC586C55E83FF97A1AEFFB3AF00ADB22C6BB,
    0x08B3F481E3AAA0F1A09E30ED741D8AE4FCF5E095D5D00AF600DB18CB2C04B3EDD03CC744A2888AE40CAA232946C5E7E1,
)
G2 = (
    (
        0x024AA2B2F08F0A91260805272DC51051C6E47AD4FA403B02B4510B647AE3D1770BAC0326A805BBEFD48056C8C121BDB8,
        0x13E02B6052719F607DACD3A088274F65596BD0D09920B61AB5DA61BBDC7F5049334CF11213945D57E5AC7D055D042B7E,
    ),
    (
        0x0CE5D527727D6E118CC9CDC6DA2E351AADFD9BAA8CBDD3A76D429A695160D12C923AC9CC3BACA289E193548608B82801,
        0x0606C4A02EA734CC32ACD2B02BC28B99CB3E287E85A763AF267492AB572E99AB3F370D275CEC1DA1AAA9075FF05F79BE,
    ),
)

_HALF = (P - 1) // 2
_SQRT_EXP = (P + 1) // 4
_MASK381 = (1 << 381) - 1
_X_BITS = [int(b) for b in bin(X)[3:]]  # the bits after the leading one
_INF = (1, 1, 0)  # Jacobian point at infinity

# A cube root of unity: (x, y) -> (BETA x, y) is multiplication by -X^2 on G1.
_BETA = 0x5F19672FDF76CE51BA69C6076A0F77EADDB3A93BE6F89688DE17D813620A00022E01FFFFFFFEFFFE


def _sqrt(a):
    s = pow(a, _SQRT_EXP, P)
    return s if s * s % P == a else None


# Fp2 = Fp[u]/(u^2 + 1), elements as pairs; used off the hot path.


def _f2add(a, b):
    return ((a[0] + b[0]) % P, (a[1] + b[1]) % P)


def _f2sub(a, b):
    return ((a[0] - b[0]) % P, (a[1] - b[1]) % P)


def _f2mul(a, b):
    return ((a[0] * b[0] - a[1] * b[1]) % P, (a[0] * b[1] + a[1] * b[0]) % P)


def _f2sqr(a):
    return ((a[0] + a[1]) * (a[0] - a[1]) % P, 2 * a[0] * a[1] % P)


def _f2inv(a):
    t = pow((a[0] * a[0] + a[1] * a[1]) % P, -1, P)
    return (a[0] * t % P, -a[1] * t % P)


def _f2xi(a):
    """a (1 + u)."""
    return ((a[0] - a[1]) % P, (a[0] + a[1]) % P)


def _f2pow(a, e):
    r = (1, 0)
    for b in bin(e)[2:]:
        r = _f2sqr(r)
        if b == "1":
            r = _f2mul(r, a)
    return r


def _f2sqrt(a):
    a0, a1 = a
    if a1 == 0:
        s = _sqrt(a0)
        if s is not None:
            return (s, 0)
        s = _sqrt(-a0 % P)
        return None if s is None else (0, s)
    n = _sqrt((a0 * a0 + a1 * a1) % P)
    if n is None:
        return None
    half = (P + 1) // 2
    x0 = _sqrt((a0 + n) * half % P)
    if x0 is None:
        x0 = _sqrt((a0 - n) * half % P)
        if x0 is None:
            return None
    r = (x0, a1 * pow(2 * x0, -1, P) % P)
    return r if _f2sqr(r) == (a0 % P, a1 % P) else None


# G1: y^2 = x^3 + 4 over Fp. Affine points are (x, y), None the identity; Jacobian (X, Y, Z), Z == 0 the identity.


def _g1_double(p):
    x, y, z = p
    a = x * x % P
    b = y * y % P
    c = b * b
    t = x + b
    d = 2 * (t * t - a - c) % P
    e = 3 * a
    x3 = (e * e - 2 * d) % P
    return (x3, (e * (d - x3) - 8 * c) % P, 2 * y * z % P)


def _g1_madd(p, q):
    """p + q for p Jacobian and q affine (madd-2007-bl)."""
    x1, y1, z1 = p
    if z1 == 0:
        return (q[0], q[1], 1)
    zz = z1 * z1 % P
    h = (q[0] * zz - x1) % P
    r = 2 * (q[1] * z1 * zz % P - y1)
    if h == 0:
        return _g1_double(p) if r == 0 else _INF
    hh = h * h % P
    i = 4 * hh
    j = h * i % P
    v = x1 * i % P
    x3 = (r * r - j - 2 * v) % P
    return (x3, (r * (v - x3) - 2 * y1 * j) % P, 2 * z1 * h % P)


def _g1_add(p, q):
    x1, y1, z1 = p
    x2, y2, z2 = q
    if z1 == 0:
        return q
    if z2 == 0:
        return p
    z1z1 = z1 * z1 % P
    z2z2 = z2 * z2 % P
    u1 = x1 * z2z2 % P
    u2 = x2 * z1z1 % P
    s1 = y1 * z2 * z2z2 % P
    s2 = y2 * z1 * z1z1 % P
    h = u2 - u1
    r = s2 - s1
    if h == 0:
        return _g1_double(p) if r == 0 else _INF
    hh = h * h % P
    hhh = h * hh % P
    v = u1 * hh % P
    x3 = (r * r - hhh - 2 * v) % P
    return (x3, (r * (v - x3) - s1 * hhh) % P, z1 * z2 % P * h % P)


def _g1_affine(p):
    x, y, z = p
    if z == 0:
        return None
    zi = pow(z, -1, P)
    zi2 = zi * zi % P
    return (x * zi2 % P, y * zi2 % P * zi % P)


def _g1_mul_x(q):
    """[X]q for an affine q, Jacobian."""
    r = (q[0], q[1], 1)
    for bit in _X_BITS:
        r = _g1_double(r)
        if bit:
            r = _g1_madd(r, q)
    return r


def _g1_clear(q):
    """[h_eff]q for an affine q, affine; RFC 9380's h_eff for G1 is 1 - x = X + 1."""
    if q is None:
        return None
    return _g1_affine(_g1_madd(_g1_mul_x(q), q))


def _g1_in_subgroup(q):
    """Whether an affine point on the curve is in G1: (BETA x, y) == [-X^2](x, y)."""
    t = _g1_affine(_g1_mul_x(q))
    if t is None:
        return False
    x3, y3, z3 = _g1_mul_x(t)
    if z3 == 0:
        return False
    zz = z3 * z3 % P
    return (x3 - _BETA * q[0] % P * zz) % P == 0 and (y3 + q[1] * zz % P * z3) % P == 0


def _g1_neg(p):
    return (p[0], -p[1] % P, p[2])


def _g1_mul(q, k):
    """[k]q for an affine q and k >= 0, Jacobian."""
    r = _INF
    for b in bin(k)[2:]:
        r = _g1_double(r)
        if b == "1":
            r = _g1_madd(r, q)
    return r


def _msm(points, scalars, bits):
    """Sum of [k]q over affine points q (Pippenger's bucket method), Jacobian."""
    n = len(points)
    if n == 0:
        return _INF
    c = max(1, n.bit_length() - 2)
    mask = (1 << c) - 1
    acc = _INF
    for w in range((bits + c - 1) // c - 1, -1, -1):
        if acc[2]:
            for _ in range(c):
                acc = _g1_double(acc)
        buckets = [None] * mask
        shift = w * c
        for q, k in zip(points, scalars):
            d = (k >> shift) & mask
            if d:
                b = buckets[d - 1]
                buckets[d - 1] = (q[0], q[1], 1) if b is None else _g1_madd(b, q)
        run = tot = _INF
        for b in reversed(buckets):
            if b is not None:
                run = _g1_add(run, b)
            tot = _g1_add(tot, run)
        acc = _g1_add(acc, tot)
    return acc


def _g1_decompress(b):
    """A compressed G1 point as circl's SetBytes takes it, or None; the identity is None too."""
    if len(b) != 48:
        return None
    flags = b[0] & 0xE0
    if flags != 0x80 and flags != 0xA0:
        return None
    x = int.from_bytes(b, "big") & _MASK381
    if x >= P:
        return None
    y = _sqrt((x * x * x + 4) % P)
    if y is None:
        return None
    if (y > _HALF) != (flags == 0xA0):
        y = -y % P
    q = (x, y)
    return q if _g1_in_subgroup(q) else None


def _g1_compress(q):
    if q is None:
        return bytes([0xC0]) + bytes(47)
    b = bytearray(q[0].to_bytes(48, "big"))
    b[0] |= 0xA0 if q[1] > _HALF else 0x80
    return bytes(b)


# G2: y^2 = x^3 + 4(1 + u) over Fp2, affine (x, y) with Fp2 coordinates. Off the hot path: keys are decoded and their
# Miller loop lines computed once each.

_B2 = (4, 4)


def _g2_double(p):
    x, y, z = p
    a = _f2sqr(x)
    b = _f2sqr(y)
    c = _f2sqr(b)
    d = _f2sub(_f2sqr(_f2add(x, b)), _f2add(a, c))
    d = _f2add(d, d)
    e = _f2add(_f2add(a, a), a)
    x3 = _f2sub(_f2sqr(e), _f2add(d, d))
    c8 = _f2add(c, c)
    c8 = _f2add(c8, c8)
    c8 = _f2add(c8, c8)
    yz = _f2mul(y, z)
    return (x3, _f2sub(_f2mul(e, _f2sub(d, x3)), c8), _f2add(yz, yz))


def _g2_madd(p, q):
    x1, y1, z1 = p
    if z1 == (0, 0):
        return (q[0], q[1], (1, 0))
    zz = _f2sqr(z1)
    h = _f2sub(_f2mul(q[0], zz), x1)
    r = _f2sub(_f2mul(_f2mul(q[1], z1), zz), y1)
    r = _f2add(r, r)
    if h == (0, 0):
        return _g2_double(p) if r == (0, 0) else ((1, 0), (1, 0), (0, 0))
    hh = _f2sqr(h)
    i = _f2add(hh, hh)
    i = _f2add(i, i)
    j = _f2mul(h, i)
    v = _f2mul(x1, i)
    x3 = _f2sub(_f2sub(_f2sqr(r), j), _f2add(v, v))
    yj = _f2mul(y1, j)
    zh = _f2mul(z1, h)
    return (x3, _f2sub(_f2mul(r, _f2sub(v, x3)), _f2add(yj, yj)), _f2add(zh, zh))


def _g2_mul(q, k):
    r = ((1, 0), (1, 0), (0, 0))
    for b in bin(k)[2:]:
        r = _g2_double(r)
        if b == "1":
            r = _g2_madd(r, q)
    return r


def _g2_affine(p):
    x, y, z = p
    if z == (0, 0):
        return None
    zi = _f2inv(z)
    zi2 = _f2sqr(zi)
    return (_f2mul(x, zi2), _f2mul(_f2mul(y, zi2), zi))


def _g2_negative(y):
    return y[1] > _HALF or (y[1] == 0 and y[0] > _HALF)


def _g2_decompress(b):
    """A compressed G2 point as circl's SetBytes takes it, in G2 and not the identity, or None."""
    if len(b) != 96:
        return None
    flags = b[0] & 0xE0
    if flags != 0x80 and flags != 0xA0:
        return None
    x1 = int.from_bytes(b[:48], "big") & _MASK381
    x0 = int.from_bytes(b[48:], "big")
    if x0 >= P or x1 >= P:
        return None
    x = (x0, x1)
    y = _f2sqrt(_f2add(_f2mul(_f2sqr(x), x), _B2))
    if y is None:
        return None
    if _g2_negative(y) != (flags == 0xA0):
        y = (-y[0] % P, -y[1] % P)
    q = (x, y)
    return q if _g2_mul(q, R)[2] == (0, 0) else None


def _g2_compress(q):
    (x0, x1), y = q
    b = bytearray(x1.to_bytes(48, "big") + x0.to_bytes(48, "big"))
    b[0] |= 0xA0 if _g2_negative(y) else 0x80
    return bytes(b)


def _g2_lines(q):
    """The Miller loop's lines for q, in order: (c0, c1) with the line at P being c0 + c1 xP w^2 + yP w^3."""
    xq, yq = q
    xt, yt = q
    out = []
    for bit in _X_BITS:
        lam = _f2mul(_f2mul((3, 0), _f2sqr(xt)), _f2inv(_f2add(yt, yt)))
        c0 = _f2sub(_f2mul(lam, xt), yt)
        out.append((c0[0], c0[1], -lam[0] % P, -lam[1] % P))
        xn = _f2sub(_f2sqr(lam), _f2add(xt, xt))
        yt = _f2sub(_f2mul(lam, _f2sub(xt, xn)), yt)
        xt = xn
        if bit:
            lam = _f2mul(_f2sub(yq, yt), _f2inv(_f2sub(xq, xt)))
            c0 = _f2sub(_f2mul(lam, xt), yt)
            out.append((c0[0], c0[1], -lam[0] % P, -lam[1] % P))
            xn = _f2sub(_f2sub(_f2sqr(lam), xt), xq)
            yt = _f2sub(_f2mul(lam, _f2sub(xt, xn)), yt)
            xt = xn
    return out


# Fp12 = Fp6[w]/(w^2 - v), Fp6 = Fp2[v]/(v^3 - (1 + u)): a flat tuple of 12 ints, the Fp2 coefficients of
# w^0, w^2, w^4, w^1, w^3, w^5 in that order. Products are summed unreduced and reduced once at the end.

_F12_ONE = (1,) + (0,) * 11


def _f6mul(a0, a1, b0, b1, c0, c1, d0, d1, e0, e1, f0, f1):
    """(a + b v + c v^2)(d + e v + f v^2), unreduced (Karatsuba over Fp2)."""
    t00 = a0 * d0 - a1 * d1
    t01 = a0 * d1 + a1 * d0
    t10 = b0 * e0 - b1 * e1
    t11 = b0 * e1 + b1 * e0
    t20 = c0 * f0 - c1 * f1
    t21 = c0 * f1 + c1 * f0
    s0 = b0 + c0
    s1 = b1 + c1
    r0 = e0 + f0
    r1 = e1 + f1
    m0 = s0 * r0 - s1 * r1 - t10 - t20
    m1 = s0 * r1 + s1 * r0 - t11 - t21
    s0 = a0 + b0
    s1 = a1 + b1
    r0 = d0 + e0
    r1 = d1 + e1
    n0 = s0 * r0 - s1 * r1 - t00 - t10
    n1 = s0 * r1 + s1 * r0 - t01 - t11
    s0 = a0 + c0
    s1 = a1 + c1
    r0 = d0 + f0
    r1 = d1 + f1
    k0 = s0 * r0 - s1 * r1 - t00 - t20
    k1 = s0 * r1 + s1 * r0 - t01 - t21
    return (
        m0 - m1 + t00,
        m0 + m1 + t01,
        n0 + t20 - t21,
        n1 + t20 + t21,
        k0 + t10,
        k1 + t11,
    )


def _f12mul(x, y):
    a0, a1, a2, a3, a4, a5, b0, b1, b2, b3, b4, b5 = x
    c0, c1, c2, c3, c4, c5, d0, d1, d2, d3, d4, d5 = y
    t0, t1, t2, t3, t4, t5 = _f6mul(a0, a1, a2, a3, a4, a5, c0, c1, c2, c3, c4, c5)
    s0, s1, s2, s3, s4, s5 = _f6mul(b0, b1, b2, b3, b4, b5, d0, d1, d2, d3, d4, d5)
    u0, u1, u2, u3, u4, u5 = _f6mul(
        a0 + b0, a1 + b1, a2 + b2, a3 + b3, a4 + b4, a5 + b5,
        c0 + d0, c1 + d1, c2 + d2, c3 + d3, c4 + d4, c5 + d5,
    )
    return (
        (t0 + s4 - s5) % P,
        (t1 + s4 + s5) % P,
        (t2 + s0) % P,
        (t3 + s1) % P,
        (t4 + s2) % P,
        (t5 + s3) % P,
        (u0 - t0 - s0) % P,
        (u1 - t1 - s1) % P,
        (u2 - t2 - s2) % P,
        (u3 - t3 - s3) % P,
        (u4 - t4 - s4) % P,
        (u5 - t5 - s5) % P,
    )


def _f12sqr(x):
    """(a + b w)^2 = (a + b)(a + b v) - ab - ab v + 2ab w."""
    a0, a1, a2, a3, a4, a5, b0, b1, b2, b3, b4, b5 = x
    m0, m1, m2, m3, m4, m5 = _f6mul(a0, a1, a2, a3, a4, a5, b0, b1, b2, b3, b4, b5)
    s0, s1, s2, s3, s4, s5 = _f6mul(
        a0 + b0, a1 + b1, a2 + b2, a3 + b3, a4 + b4, a5 + b5,
        a0 + b4 - b5, a1 + b4 + b5, a2 + b0, a3 + b1, a4 + b2, a5 + b3,
    )
    return (
        (s0 - m0 - m4 + m5) % P,
        (s1 - m1 - m4 - m5) % P,
        (s2 - m2 - m0) % P,
        (s3 - m3 - m1) % P,
        (s4 - m4 - m2) % P,
        (s5 - m5 - m3) % P,
        2 * m0 % P,
        2 * m1 % P,
        2 * m2 % P,
        2 * m3 % P,
        2 * m4 % P,
        2 * m5 % P,
    )


def _f12mul_line(x, l0, l1, l2, l3, y):
    """x times the sparse line (l0 + l1 u) + (l2 + l3 u) w^2 + y w^3, y in Fp."""
    a0, a1, a2, a3, a4, a5, b0, b1, b2, b3, b4, b5 = x
    # ac = a (l0 + l2 v), a = x's w^0, w^2, w^4 part
    p0 = a0 * l0 - a1 * l1
    p1 = a0 * l1 + a1 * l0
    q0 = a2 * l2 - a3 * l3
    q1 = a2 * l3 + a3 * l2
    g0 = a4 * l2 - a5 * l3
    g1 = a4 * l3 + a5 * l2
    s0 = a0 + a2
    s1 = a1 + a3
    r0 = l0 + l2
    r1 = l1 + l3
    ac0 = g0 - g1 + p0
    ac1 = g0 + g1 + p1
    ac2 = s0 * r0 - s1 * r1 - p0 - q0
    ac3 = s0 * r1 + s1 * r0 - p1 - q1
    ac4 = a4 * l0 - a5 * l1 + q0
    ac5 = a4 * l1 + a5 * l0 + q1
    # bd = b y v
    e0 = y * b0
    e1 = y * b1
    e2 = y * b2
    e3 = y * b3
    e4 = y * (b4 - b5)
    e5 = y * (b4 + b5)
    # (a + b)(l0 + (l2 + y) v)
    a0 += b0
    a1 += b1
    a2 += b2
    a3 += b3
    a4 += b4
    a5 += b5
    l2 += y
    p0 = a0 * l0 - a1 * l1
    p1 = a0 * l1 + a1 * l0
    q0 = a2 * l2 - a3 * l3
    q1 = a2 * l3 + a3 * l2
    g0 = a4 * l2 - a5 * l3
    g1 = a4 * l3 + a5 * l2
    s0 = a0 + a2
    s1 = a1 + a3
    r0 = l0 + l2
    r1 = l1 + l3
    return (
        (ac0 + e2 - e3) % P,
        (ac1 + e2 + e3) % P,
        (ac2 + e4) % P,
        (ac3 + e5) % P,
        (ac4 + e0) % P,
        (ac5 + e1) % P,
        (g0 - g1 + p0 - ac0 - e4) % P,
        (g0 + g1 + p1 - ac1 - e5) % P,
        (s0 * r0 - s1 * r1 - p0 - q0 - ac2 - e0) % P,
        (s0 * r1 + s1 * r0 - p1 - q1 - ac3 - e1) % P,
        (a4 * l0 - a5 * l1 + q0 - ac4 - e2) % P,
        (a4 * l1 + a5 * l0 + q1 - ac5 - e3) % P,
    )


def _cyc_sqr(x):
    """Granger-Scott squaring, for elements of the cyclotomic subgroup only."""
    z0r, z0i, z4r, z4i, z3r, z3i, z2r, z2i, z1r, z1i, z5r, z5i = x
    # (z0 + z1 s)^2, s^2 = 1 + u
    ar = (z0r + z0i) * (z0r - z0i)
    ai = 2 * z0r * z0i
    br = (z1r + z1i) * (z1r - z1i)
    bi = 2 * z1r * z1i
    sr = z0r + z1r
    si = z0i + z1i
    t0r = ar + br - bi
    t0i = ai + br + bi
    t1r = (sr + si) * (sr - si) - ar - br
    t1i = 2 * sr * si - ai - bi
    n0r = 3 * t0r - 2 * z0r
    n0i = 3 * t0i - 2 * z0i
    n1r = 3 * t1r + 2 * z1r
    n1i = 3 * t1i + 2 * z1i
    # (z2 + z3 s)^2
    ar = (z2r + z2i) * (z2r - z2i)
    ai = 2 * z2r * z2i
    br = (z3r + z3i) * (z3r - z3i)
    bi = 2 * z3r * z3i
    sr = z2r + z3r
    si = z2i + z3i
    t0r = ar + br - bi
    t0i = ai + br + bi
    t1r = (sr + si) * (sr - si) - ar - br
    t1i = 2 * sr * si - ai - bi
    n4r = 3 * t0r - 2 * z4r
    n4i = 3 * t0i - 2 * z4i
    n5r = 3 * t1r + 2 * z5r
    n5i = 3 * t1i + 2 * z5i
    # (z4 + z5 s)^2
    ar = (z4r + z4i) * (z4r - z4i)
    ai = 2 * z4r * z4i
    br = (z5r + z5i) * (z5r - z5i)
    bi = 2 * z5r * z5i
    sr = z4r + z5r
    si = z4i + z5i
    t2r = ar + br - bi
    t2i = ai + br + bi
    t3r = (sr + si) * (sr - si) - ar - br
    t3i = 2 * sr * si - ai - bi
    n2r = 3 * (t3r - t3i) + 2 * z2r
    n2i = 3 * (t3r + t3i) + 2 * z2i
    n3r = 3 * t2r - 2 * z3r
    n3i = 3 * t2i - 2 * z3i
    return (
        n0r % P, n0i % P, n4r % P, n4i % P, n3r % P, n3i % P,
        n2r % P, n2i % P, n1r % P, n1i % P, n5r % P, n5i % P,
    )


def _f12conj(x):
    return x[:6] + tuple(-c % P for c in x[6:])


def _f6inv(c):
    c0, c1, c2 = (c[0], c[1]), (c[2], c[3]), (c[4], c[5])
    t0 = _f2sub(_f2sqr(c0), _f2xi(_f2mul(c1, c2)))
    t1 = _f2sub(_f2xi(_f2sqr(c2)), _f2mul(c0, c1))
    t2 = _f2sub(_f2sqr(c1), _f2mul(c0, c2))
    d = _f2inv(_f2add(_f2mul(c0, t0), _f2xi(_f2add(_f2mul(c2, t1), _f2mul(c1, t2)))))
    return _f2mul(t0, d) + _f2mul(t1, d) + _f2mul(t2, d)


def _f12inv(x):
    """(a + b w)^-1 = (a - b w) / (a^2 - b^2 v)."""
    a, b = x[:6], x[6:]
    aa = _f6mul(*(a + a))
    bb = _f6mul(*(b + b))
    d = _f6inv(
        (
            (aa[0] - bb[4] + bb[5]) % P,
            (aa[1] - bb[4] - bb[5]) % P,
            (aa[2] - bb[0]) % P,
            (aa[3] - bb[1]) % P,
            (aa[4] - bb[2]) % P,
            (aa[5] - bb[3]) % P,
        )
    )
    return tuple(c % P for c in _f6mul(*(a + d))) + tuple(-c % P for c in _f6mul(*(b + d)))


# Frobenius: (sum f_k w^k)^(p^n) = sum conj^n(f_k) xi^(k (p^n - 1)/6) w^k, k in the layout's order 0, 2, 4, 1, 3, 5.
_W_ORDER = (0, 2, 4, 1, 3, 5)
_FROB1 = [_f2pow((1, 1), k * (P - 1) // 6) for k in _W_ORDER]
_FROB2 = [_f2pow((1, 1), k * (P * P - 1) // 6)[0] for k in _W_ORDER]


def _f12frob(x):
    out = []
    for i in range(6):
        g0, g1 = _FROB1[i]
        c0, c1 = x[2 * i], -x[2 * i + 1]
        out.append((c0 * g0 - c1 * g1) % P)
        out.append((c0 * g1 + c1 * g0) % P)
    return tuple(out)


def _f12frob2(x):
    out = []
    for i in range(6):
        g = _FROB2[i]
        out.append(x[2 * i] * g % P)
        out.append(x[2 * i + 1] * g % P)
    return tuple(out)


def _exp_x(x):
    """x^(-X) for x in the cyclotomic subgroup."""
    r = x
    for bit in _X_BITS:
        r = _cyc_sqr(r)
        if bit:
            r = _f12mul(r, x)
    return _f12conj(r)


def _final_exp(f):
    t = _f12mul(_f12conj(f), _f12inv(f))
    t = _f12mul(_f12frob2(t), t)
    # t^(3 (p^4 - p^2 + 1) / r) = t^((x - 1)^2 (x + p) (x^2 + p^2 - 1) + 3)
    a = _f12mul(_exp_x(t), _f12conj(t))
    a = _f12mul(_exp_x(a), _f12conj(a))
    b = _f12mul(_exp_x(a), _f12frob(a))
    c = _f12mul(_f12mul(_exp_x(_exp_x(b)), _f12frob2(b)), _f12conj(b))
    return _f12mul(c, _f12mul(_cyc_sqr(t), t))


def _miller(pairs):
    """The product of the Miller loops f_{X,Q}(P) over (P affine in G1, lines of Q), conjugated as x < 0."""
    f = _F12_ONE
    k = 0
    for i, bit in enumerate(_X_BITS):
        if i:
            f = _f12sqr(f)
        for (xp, yp), lines in pairs:
            l0, l1, l2, l3 = lines[k]
            f = _f12mul_line(f, l0, l1, l2 * xp % P, l3 * xp % P, yp)
        k += 1
        if bit:
            for (xp, yp), lines in pairs:
                l0, l1, l2, l3 = lines[k]
                f = _f12mul_line(f, l0, l1, l2 * xp % P, l3 * xp % P, yp)
            k += 1
    return _f12conj(f)


def _pairing_product_is_one(pairs):
    pairs = [(p, lines) for p, lines in pairs if p is not None]
    if not pairs:
        return True
    return _final_exp(_miller(pairs)) == _F12_ONE


# Hashing to G1, RFC 9380.


def _expand_message_xmd(msg, dst, n):
    if len(dst) > 255:
        raise ValueError("dst too long")
    ell = (n + 31) // 32
    dst_prime = dst + bytes([len(dst)])
    b0 = hashlib.sha256(bytes(64) + msg + n.to_bytes(2, "big") + b"\x00" + dst_prime).digest()
    bi = hashlib.sha256(b0 + b"\x01" + dst_prime).digest()
    out = [bi]
    for i in range(2, ell + 1):
        bi = hashlib.sha256(bytes(a ^ b for a, b in zip(b0, bi)) + bytes([i]) + dst_prime).digest()
        out.append(bi)
    return b"".join(out)[:n]


def hash_to_field(msg, dst=DST):
    b = _expand_message_xmd(msg, dst, 128)
    return int.from_bytes(b[:64], "big") % P, int.from_bytes(b[64:], "big") % P


_ISO_A = 0x144698A3B8E9433D693A02C96D4982B0EA985383EE66A8D8E8981AEFD881AC98936F8DA0E0F97F5CF428082D584C1D
_ISO_B = 0x12E2908D11688030018B12E8753EEE3B2016C1F0F24F4070A0B9C14FCEF35EF55A23215A316CEAA5D1CC48E98E172BE0
_Z = 11
_MINUS_B_OVER_A = -_ISO_B * pow(_ISO_A, -1, P) % P
_B_OVER_ZA = _ISO_B * pow(_Z * _ISO_A, -1, P) % P
_SQRT_MINUS_Z3 = _sqrt(-(_Z**3) % P)

# The 11-isogeny's polynomials, coefficients from x^0 up (RFC 9380 appendix E.2).
_ISO_XNUM = (
    0x11A05F2B1E833340B809101DD99815856B303E88A2D7005FF2627B56CDB4E2C85610C2D5F2E62D6EAEAC1662734649B7,
    0x17294ED3E943AB2F0588BAB22147A81C7C17E75B2F6A8417F565E33C70D1E86B4838F2A6F318C356E834EEF1B3CB83BB,
    0x0D54005DB97678EC1D1048C5D10A9A1BCE032473295983E56878E501EC68E25C958C3E3D2A09729FE0179F9DAC9EDCB0,
    0x1778E7166FCC6DB74E0609D307E55412D7F5E4656A8DBF25F1B33289F1B330835336E25CE3107193C5B388641D9B6861,
    0x0E99726A3199F4436642B4B3E4118E5499DB995A1257FB3F086EEB65982FAC18985A286F301E77C451154CE9AC8895D9,
    0x1630C3250D7313FF01D1201BF7A74AB5DB3CB17DD952799B9ED3AB9097E68F90A0870D2DCAE73D19CD13C1C66F652983,
    0x0D6ED6553FE44D296A3726C38AE652BFB11586264F0F8CE19008E218F9C86B2A8DA25128C1052ECADDD7F225A139ED84,
    0x17B81E7701ABDBE2E8743884D1117E53356DE5AB275B4DB1A682C62EF0F2753339B7C8F8C8F475AF9CCB5618E3F0C88E,
    0x080D3CF1F9A78FC47B90B33563BE990DC43B756CE79F5574A2C596C928C5D1DE4FA295F296B74E956D71986A8497E317,
    0x169B1F8E1BCFA7C42E0C37515D138F22DD2ECB803A0C5C99676314BAF4BB1B7FA3190B2EDC0327797F241067BE390C9E,
    0x10321DA079CE07E272D8EC09D2565B0DFA7DCCDDE6787F96D50AF36003B14866F69B771F8C285DECCA67DF3F1605FB7B,
    0x06E08C248E260E70BD1E962381EDEE3D31D79D7E22C837BC23C0BF1BC24C6B68C24B1B80B64D391FA9C8BA2E8BA2D229,
)
_ISO_XDEN = (
    0x08CA8D548CFF19AE18B2E62F4BD3FA6F01D5EF4BA35B48BA9C9588617FC8AC62B558D681BE343DF8993CF9FA40D21B1C,
    0x12561A5DEB559C4348B4711298E536367041E8CA0CF0800C0126C2588C48BF5713DAA8846CB026E9E5C8276EC82B3BFF,
    0x0B2962FE57A3225E8137E629BFF2991F6F89416F5A718CD1FCA64E00B11ACEACD6A3D0967C94FEDCFCC239BA5CB83E19,
    0x03425581A58AE2FEC83AAFEF7C40EB545B08243F16B1655154CCA8ABC28D6FD04976D5243EECF5C4130DE8938DC62CD8,
    0x13A8E162022914A80A6F1D5F43E7A07DFFDFC759A12062BB8D6B44E833B306DA9BD29BA81F35781D539D395B3532A21E,
    0x0E7355F8E4E667B955390F7F0506C6E9395735E9CE9CAD4D0A43BCEF24B8982F7400D24BC4228F11C02DF9A29F6304A5,
    0x0772CAACF16936190F3E0C63E0596721570F5799AF53A1894E2E073062AEDE9CEA73B3538F0DE06CEC2574496EE84A3A,
    0x14A7AC2A9D64A8B230B3F5B074CF01996E7F63C21BCA68A81996E1CDF9822C580FA5B9489D11E2D311F7D99BBDCC5A5E,
    0x0A10ECF6ADA54F825E920B3DAFC7A3CCE07F8D1D7161366B74100DA67F39883503826692ABBA43704776EC3A79A1D641,
    0x095FC13AB9E92AD4476D6E3EB3A56680F682B4EE96F7D03776DF533978F31C1593174E4B4B7865002D6384D168ECDD0A,
    1,
)
_ISO_YNUM = (
    0x090D97C81BA24EE0259D1F094980DCFA11AD138E48A869522B52AF6C956543D3CD0C7AEE9B3BA3C2BE9845719707BB33,
    0x134996A104EE5811D51036D776FB46831223E96C254F383D0F906343EB67AD34D6C56711962FA8BFE097E75A2E41C696,
    0x00CC786BAA966E66F4A384C86A3B49942552E2D658A31CE2C344BE4B91400DA7D26D521628B00523B8DFE240C72DE1F6,
    0x01F86376E8981C217898751AD8746757D42AA7B90EEB791C09E4A3EC03251CF9DE405ABA9EC61DECA6355C77B0E5F4CB,
    0x08CC03FDEFE0FF135CAF4FE2A21529C4195536FBE3CE50B879833FD221351ADC2EE7F8DC099040A841B6DAECF2E8FEDB,
    0x16603FCA40634B6A2211E11DB8F0A6A074A7D0D4AFADB7BD76505C3D3AD5544E203F6326C95A807299B23AB13633A5F0,
    0x04AB0B9BCFAC1BBCB2C977D027796B3CE75BB8CA2BE184CB5231413C4D634F3747A87AC2460F415EC961F8855FE9D6F2,
    0x0987C8D5333AB86FDE9926BD2CA6C674170A05BFE3BDD81FFD038DA6C26C842642F64550FEDFE935A15E4CA31870FB29,
    0x09FC4018BD96684BE88C9E221E4DA1BB8F3ABD16679DC26C1E8B6E6A1F20CABE69D65201C78607A360370E577BDBA587,
    0x0E1BBA7A1186BDB5223ABDE7ADA14A23C42A0CA7915AF6FE06985E7ED1E4D43B9B3F7055DD4EBA6F2BAFAAEBCA731C30,
    0x19713E47937CD1BE0DFD0B8F1D43FB93CD2FCBCB6CAF493FD1183E416389E61031BF3A5CCE3FBAFCE813711AD011C132,
    0x18B46A908F36F6DEB918C143FED2EDCC523559B8AAF0C2462E6BFE7F911F643249D9CDF41B44D606CE07C8A4D0074D8E,
    0x0B182CAC101B9399D155096004F53F447AA7B12A3426B08EC02710E807B4633F06C851C1919211F20D4C04F00B971EF8,
    0x0245A394AD1ECA9B72FC00AE7BE315DC757B3B080D4C158013E6632D3C40659CC6CF90AD1C232A6442D9D3F5DB980133,
    0x05C129645E44CF1102A159F748C4A3FC5E673D81D7E86568D9AB0F5D396A7CE46BA1049B6579AFB7866B1E715475224B,
    0x15E6BE4E990F03CE4EA50B3B42DF2EB5CB181D8F84965A3957ADD4FA95AF01B2B665027EFEC01C7704B456BE69C8B604,
)
_ISO_YDEN = (
    0x16112C4C3A9C98B252181140FAD0EAE9601A6DE578980BE6EEC3232B5BE72E7A07F3688EF60C206D01479253B03663C1,
    0x1962D75C2381201E1A0CBD6C43C348B885C84FF731C4D59CA4A10356F453E01F78A4260763529E3532F6102C2E49A03D,
    0x058DF3306640DA276FAAAE7D6E8EB15778C4855551AE7F310C35A5DD279CD2ECA6757CD636F96F891E2538B53DBF67F2,
    0x16B7D288798E5395F20D23BF89EDB4D1D115C5DBDDBCD30E123DA489E726AF41727364F2C28297ADA8D26D98445F5416,
    0x0BE0E079545F43E4B00CC912F8228DDCC6D19C9F0F69BBB0542EDA0FC9DEC916A20B15DC0FD2EDEDDA39142311A5001D,
    0x08D9E5297186DB2D9FB266EAAC783182B70152C65550D881C5ECD87B6F0F5A6449F38DB9DFA9CCE202C6477FAAF9B7AC,
    0x166007C08A99DB2FC3BA8734ACE9824B5EECFDFA8D0CF8EF5DD365BC400A0051D5FA9C01A58B1FB93D1A1399126A775C,
    0x16A3EF08BE3EA7EA03BCDDFABBA6FF6EE5A4375EFA1F4FD7FEB34FD206357132B920F5B00801DEE460EE415A15812ED9,
    0x1866C8ED336C61231A1BE54FD1D74CC4F9FB0CE4C6AF5920ABC5750C4BF39B4852CFE2F7BB9248836B233D9D55535D4A,
    0x167A55CDA70A6E1CEA820597D94A84903216F763E13D87BB5308592E7EA7D4FBC7385EA3D529B35E346EF48BB8913F55,
    0x04D2F259EEA405BD48F010A01AD2911D9C6DD039BB61A6290E591B36E636A5C871A5C29F4F83060400F8B49CBA8F6AA8,
    0x0ACCBB67481D033FF5852C1E48C50C477F94FF8AEFCE42D28C0F9A88CEA7913516F968986F7EBBEA9684B529E2561092,
    0x0AD6B9514C767FE3C3613144B45F1496543346D98ADF02267D5CEEF9A00D9B8693000763E3B90AC11E99B138573345CC,
    0x02660400EB2E4F3B628BDD0D53CD76F2BF565B94E72927C1CB748DF27942480E420517BD8714CC80D1FADC1326ED06F7,
    0x0E0FA1D816DDC03E6B24255E0D7819C171C40F65E273B853324EFCD6356CAA205CA2F570F13497804415473A1D634B8F,
    1,
)


def _poly(coeffs, x):
    acc = coeffs[-1]
    for k in reversed(coeffs[:-1]):
        acc = (acc * x + k) % P
    return acc


def map_to_curve(u):
    """Simplified SWU onto the isogenous curve, then its 11-isogeny to G1's: an affine point, None the identity."""
    u2 = u * u % P
    zu2 = _Z * u2 % P
    tv1 = (zu2 * zu2 + zu2) % P
    x1 = _B_OVER_ZA if tv1 == 0 else _MINUS_B_OVER_A * (1 + pow(tv1, -1, P)) % P
    gx1 = ((x1 * x1 + _ISO_A) * x1 + _ISO_B) % P
    y = pow(gx1, _SQRT_EXP, P)
    if y * y % P == gx1:
        x = x1
    else:
        # gx1 isn't a square, so y^2 = -gx1 and g(Z u^2 x1) = Z^3 u^6 gx1 = (sqrt(-Z^3) u^3 y)^2
        x = zu2 * x1 % P
        y = y * u2 % P * u % P * _SQRT_MINUS_Z3 % P
    if (u & 1) != (y & 1):
        y = -y % P
    xd = _poly(_ISO_XDEN, x)
    yd = _poly(_ISO_YDEN, x)
    d = xd * yd % P
    if d == 0:
        return None
    di = pow(d, -1, P)
    return (_poly(_ISO_XNUM, x) * yd % P * di % P, y * _poly(_ISO_YNUM, x) % P * xd % P * di % P)


def _hash_uncleared(msg, dst=DST):
    """map_to_curve(u0) + map_to_curve(u1), affine, before clearing the cofactor."""
    u0, u1 = hash_to_field(msg, dst)
    q0 = map_to_curve(u0)
    q1 = map_to_curve(u1)
    if q0 is None:
        return q1
    if q1 is None:
        return q0
    return _g1_affine(_g1_madd((q0[0], q0[1], 1), q1))


def hash_to_g1(msg, dst=DST):
    """RFC 9380's hash_to_curve for BLS12381G1_XMD:SHA-256_SSWU_RO_: an affine point, None the identity."""
    return _g1_clear(_hash_uncleared(msg, dst))


# The scheme.


def message(round):
    """What a round's signature signs: SHA-256 of the round as 8 big-endian bytes."""
    return hashlib.sha256(round.to_bytes(8, "big")).digest()


def randomness(sig_hex):
    """A round's randomness: SHA-256 of its signature, hex."""
    return hashlib.sha256(binascii.unhexlify(sig_hex)).hexdigest()


def _unhex(s):
    try:
        return binascii.unhexlify(s)
    except (binascii.Error, TypeError, ValueError):
        return None


def _valid_round(r):
    return isinstance(r, int) and not isinstance(r, bool) and 0 <= r < 1 << 64


_KEYS = {}
_G2_LINES = []
_SEEN = {}
_MAX_SEEN = 1 << 17
_SCALAR_BITS = 64


def _key(pub):
    """The decoded key's Miller loop lines, or None for a key that isn't a point of G2."""
    if pub in _KEYS:
        return _KEYS[pub]
    q = _g2_decompress(pub)
    lines = None if q is None else _g2_lines(q)
    if len(_KEYS) >= 64:
        _KEYS.clear()
    _KEYS[pub] = lines
    return lines


# A batch's candidates are (sig, H'(m), r): the decoded signature, the message's hash before clearing the cofactor,
# and the candidate's scalar. A set of them holds when e(sum r sig, g2) == e(h_eff sum r H'(m), pk); with r in
# [1, 2^64) that is exact for one candidate, and for more it misses a bad one with probability at most 2^-63.


def _sums(cands, idxs):
    if len(idxs) == 1:
        sig, h, r = cands[idxs[0]]
        return _g1_mul(sig, r), _INF if h is None else _g1_mul(h, r)
    rs = [cands[i][2] for i in idxs]
    hs = [(cands[i][1], cands[i][2]) for i in idxs if cands[i][1] is not None]
    return (
        _msm([cands[i][0] for i in idxs], rs, _SCALAR_BITS),
        _msm([h for h, _ in hs], [r for _, r in hs], _SCALAR_BITS),
    )


def _holds(sums, pk_lines):
    if not _G2_LINES:
        _G2_LINES.extend(_g2_lines(G2))
    t = _g1_clear(_g1_affine(sums[1]))
    if t is not None:
        t = (t[0], -t[1] % P)
    return _pairing_product_is_one([(_g1_affine(sums[0]), _G2_LINES), (t, pk_lines)])


def _settle(cands, idxs, sums, pk_lines, out, failed=False):
    """Marks each candidate in idxs valid or not, bisecting a set that fails; failed says it is known to.

    A set's sums are its halves' sums added, so a right half's sums are the set's less its left half's, and when a
    failing set's left half holds its right half fails.
    """
    if not failed and _holds(sums, pk_lines):
        for i in idxs:
            out[i] = True
        return
    if len(idxs) == 1:
        out[idxs[0]] = False
        return
    left, right = idxs[: len(idxs) // 2], idxs[len(idxs) // 2 :]
    lsums = _sums(cands, left)
    rsums = (_g1_add(sums[0], _g1_neg(lsums[0])), _g1_add(sums[1], _g1_neg(lsums[1])))
    if _holds(lsums, pk_lines):
        for i in left:
            out[i] = True
        _settle(cands, right, rsums, pk_lines, out, True)
    else:
        _settle(cands, left, lsums, pk_lines, out, True)
        _settle(cands, right, rsums, pk_lines, out)


def verify_batch(pub_hex, items):
    """Whether each (round, sig_hex) in items is the round's signature under the public key; malformed is False."""
    items = list(items)
    out = [False] * len(items)
    pub = _unhex(pub_hex)
    if pub is None:
        return out
    todo = {}
    for i, item in enumerate(items):
        try:
            rnd, sig_hex = item
        except (TypeError, ValueError):
            continue
        if not _valid_round(rnd):
            continue
        sig = _unhex(sig_hex)
        if sig is None:
            continue
        hit = _SEEN.get((pub, rnd, sig))
        if hit is not None:
            out[i] = hit
            continue
        todo.setdefault((rnd, sig), []).append(i)
    if not todo:
        return out
    pk_lines = _key(pub)
    keys = list(todo)
    verdict = [False] * len(keys)
    cands, where = [], []
    if pk_lines is not None:
        for n, (rnd, sig) in enumerate(keys):
            s = _g1_decompress(sig)
            if s is None:
                continue
            r = 1 if len(keys) == 1 else secrets.randbits(_SCALAR_BITS) or 1
            cands.append((s, _hash_uncleared(message(rnd)), r))
            where.append(n)
    if cands:
        ok = [False] * len(cands)
        idxs = list(range(len(cands)))
        _settle(cands, idxs, _sums(cands, idxs), pk_lines, ok)
        for c, n in enumerate(where):
            verdict[n] = ok[c]
    if len(_SEEN) + len(keys) > _MAX_SEEN:
        _SEEN.clear()
    for n, (rnd, sig) in enumerate(keys):
        _SEEN[(pub, rnd, sig)] = verdict[n]
        for i in todo[(rnd, sig)]:
            out[i] = verdict[n]
    return out


def verify(pub_hex, round, sig_hex):
    """Whether sig_hex is round's signature under the public key pub_hex (a compressed G2 point, hex)."""
    return verify_batch(pub_hex, [(round, sig_hex)])[0]


def check_public_key(pub_hex):
    """Whether pub_hex is a public key verify takes: a compressed point of G2, not the identity."""
    pub = _unhex(pub_hex)
    return pub is not None and _key(pub) is not None


def forget():
    """Drops remembered verdicts, so a benchmark measures verifying afresh."""
    _SEEN.clear()


def public_key(sk):
    """The public key, hex, of the secret scalar sk: a test chain of one's own."""
    return _g2_compress(_g2_affine(_g2_mul(G2, sk % R))).hex()


def sign(sk, round):
    """round's signature, hex, under the secret scalar sk."""
    return _g1_compress(_g1_affine(_g1_mul(hash_to_g1(message(round)), sk % R))).hex()
