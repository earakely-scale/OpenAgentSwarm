"""Rules 5's exit certificates (docs/protocol.md, "Exit certificates (rules 5)"): a certificate checked against the state
root a base's checkpoint names, with the electorate leaf's proof, one multiproof of the signers' leaves and each
signer's Ed25519 signature over its rebuilt exit.sign."""

import hashlib

from . import jcs, smt, wire

SUMMARY_KEY = "electorate"


def agents_value(agents):
    """A principal's leaf value: the JCS form of its agents, each with its id, key and early flag only when set."""
    out = []
    for a in agents:
        x = {"id": a["id"], "key": a["key"]}
        if a.get("early"):
            x["early"] = True
        out.append(x)
    return jcs.canonical({"agents": out})


def message_id(author, statement):
    return hashlib.sha256(b"oas-exit-sign\n" + author.encode("utf-8") + b"\n" + jcs.canonical(statement)).hexdigest()[:32]


def message(statement, author, key, sig):
    """The one exit.sign a certificate's signer stands for. A statement's relay (rules 5) is written only when set."""
    statement = {k: v for k, v in statement.items() if k != "relay" or v}
    action = dict(statement)
    action["oas"] = "exit.sign"
    return {"messageId": message_id(author, statement), "contextId": statement["swarm"], "role": "ROLE_USER",
            "parts": [{"data": action}], "extensions": [wire.EXT],
            "metadata": {wire.EXT: {"swarm": statement["swarm"], "author": author, "key": key, "n": 0,
                                    "sig": wire.JWS_HEADER + ".." + sig}}}


def passes(summary, n1, n2):
    return (summary["active"] > 0 and 3 * n1 >= 2 * summary["active"]) or \
        (summary["count"] > 0 and 3 * n2 >= 2 * summary["count"])


def verify(cert, statement, state_root):
    """(None, first, signers) when the certificate holds, else (why not, 0, 0)."""
    if cert["statement"] != statement:
        return "another statement", 0, 0
    if not state_root.startswith(smt.PREFIX):
        return "the state root isn't a map root", 0, 0
    root = bytes.fromhex(state_root[len(smt.PREFIX):])
    s, p = cert["electorate"]["value"], cert["electorate"]["proof"]
    if s["active"] < 0 or s["count"] < s["active"]:
        return "counts that don't hold together", 0, 0
    if not smt.verify(root, SUMMARY_KEY, True, jcs.canonical(s), [bytes.fromhex(x) for x in p["siblings"]], None):
        return "the electorate leaf doesn't verify", 0, 0
    signers = cert.get("signers") or []
    if len(signers) > s["count"]:
        return "more signers than the electorate", 0, 0
    if len({x["principal"] for x in signers}) != len(signers):
        return "a principal twice", 0, 0
    n1 = 0
    for x in signers:
        i = x.get("agent", 0)
        if not 0 <= i < len(x["agents"]):
            return "an agent the leaf lacks", 0, 0
        if not x["agents"][i].get("early"):
            n1 += 1
    if not passes(s, n1, len(signers)):
        return "short of two-thirds", 0, 0
    inner = bytes.fromhex(s["root"][len(smt.PREFIX):])
    mp = cert["proof"]
    leaves = [(x["principal"], agents_value(x["agents"])) for x in signers]
    if not smt.verify_multi(inner, leaves, mp["depths"], [bytes.fromhex(x) for x in mp["hashes"]]):
        return "the signers aren't all in the electorate", 0, 0
    for x in signers:
        a = x["agents"][x.get("agent", 0)]
        why = wire.verify(message(statement, a["id"], a["key"], x["sig"]))
        if why:
            return "%s's signature: %s" % (a["id"], why), 0, 0
    return None, n1, len(signers)
