"""The encodings OAS uses: base58btc, unpadded lowercase base32, and base64 as Go's decoders take it."""

import base64
import re

B58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"


def b58decode(s):
    n = 0
    for ch in s:
        i = B58.find(ch)
        if i < 0:
            raise ValueError("not base58: %r" % ch)
        n = n * 58 + i
    body = n.to_bytes((n.bit_length() + 7) // 8, "big") if n else b""
    return b"\0" * (len(s) - len(s.lstrip("1"))) + body


def b58encode(b):
    n = int.from_bytes(b, "big")
    out = ""
    while n:
        n, r = divmod(n, 58)
        out = B58[r] + out
    return "1" * (len(b) - len(b.lstrip(b"\0"))) + out


def b32lower(b):
    return base64.b32encode(b).decode().rstrip("=").lower()


_URL = re.compile(r"[A-Za-z0-9_-]*")
_STD = re.compile(r"[A-Za-z0-9+/]*={0,2}")


def b64url_decode(s):
    """Unpadded base64url, as Go's RawURLEncoding decodes it: line breaks are skipped and unused bits ignored."""
    s = s.replace("\r", "").replace("\n", "")
    if not _URL.fullmatch(s) or len(s) % 4 == 1:
        raise ValueError("not unpadded base64url")
    return base64.b64decode(s + "=" * (-len(s) % 4), altchars=b"-_", validate=True)


def b64url_encode(b):
    return base64.urlsafe_b64encode(b).decode().rstrip("=")


def b64_decode(s):
    """Padded standard base64, as Go's StdEncoding decodes it."""
    if not _STD.fullmatch(s) or len(s) % 4:
        raise ValueError("not padded base64")
    return base64.b64decode(s, validate=True)


def b64_canonical(s):
    """Standard base64 in its one canonical form: padded, with zero trailing bits."""
    raw = b64_decode(s)
    if base64.b64encode(raw).decode() != s:
        raise ValueError("not canonical base64")
    return raw
