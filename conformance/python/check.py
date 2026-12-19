"""Checks OpenAgentSwarm's conformance vectors (docs/conformance.md) with its own JCS, Ed25519, JWS, RFC 6962 proofs,
signed notes, cosignatures, BLS12-381, person keys' SSHSIG signatures, state machine of rules 1 to 7 and rules 6's
anchor, fork and reference checks, on the standard library alone.

Usage: python3 check.py <conformance dir>
"""

import base64
import glob
import hashlib
import json
import os
import struct
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from oascheck import bls, chain, ed25519, exitcert, fed, jcs, merkle, note, person, smt, state, wire  # noqa: E402

FORMAT = "oas-conformance/v1"


def h(s):
    return bytes.fromhex(s)


def check_jcs(v):
    data = h(v["input_hex"]) if "input_hex" in v else v["input"].encode("utf-8")
    try:
        out = jcs.transform(data).decode("utf-8")
    except jcs.JCSError as e:
        return None if "error" in v else "refused: %s" % e
    if "error" in v:
        return "accepted %r; the vector refuses it" % out
    return None if out == v["output"] else "got %r" % out


def check_number(v):
    f = struct.unpack(">d", h(v["bits"]))[0]
    try:
        out = jcs.number(f)
    except jcs.JCSError:
        return None if "error" in v else "refused"
    return None if out == v.get("output") else "got %r" % out


def check_did(v):
    try:
        pub = wire.parse_did_key(v["did"])
    except ValueError as e:
        return None if "error" in v else "refused: %s" % e
    if "error" in v:
        return "accepted"
    if pub.hex() != v["public_key"]:
        return "decodes to another key"
    return None if wire.did_key(pub) == v["did"] else "encodes to %s" % wire.did_key(pub)


def check_ed25519(v):
    if "seed" in v and ed25519.public_key(h(v["seed"])).hex() != v["public_key"]:
        return "the seed gives another public key"
    ok = ed25519.verify(h(v["public_key"]), h(v["message"]), h(v["signature"]))
    return None if ok == v["valid"] else "verify says %s" % ok


def check_message_id(v):
    canon = jcs.transform(v["input"].encode("utf-8"))
    if canon.decode("utf-8") != v["canonical"]:
        return "canonical form differs: %s" % canon
    return None if wire.digest(canon) == v["id"] else "id differs"


def check_swarm_id(v):
    if wire.digest(v["genesis"].encode("utf-8")) != v["genesis_id"]:
        return "genesis id differs"
    return None if wire.swarm_id(v["genesis_id"]) == v["swarm_id"] else "swarm id differs"


def check_signature(v):
    msg = jcs.parse(v["message"].encode("utf-8"))
    if jcs.canonical(msg).decode("utf-8") != v["message"]:
        return "the message isn't canonical"
    why = wire.verify(msg)
    if (why is None) != v["valid"]:
        return "verify says %s" % (why or "valid")
    if v["valid"] and wire.signing_payload(msg).decode("utf-8") != v["payload"]:
        return "the signing payload differs"
    return None


def check_hash(v):
    if v["type"] == "leaf":
        return None if merkle.leaf_hash(h(v["leaf"])).hex() == v["hash"] else "leaf hash differs"
    if v["type"] == "node":
        return None if merkle.node_hash(h(v["left"]), h(v["right"])).hex() == v["hash"] else "node hash differs"
    hashes = [merkle.leaf_hash(h(x)) for x in v["leaves"]]
    for i, want in enumerate(v["roots"]):
        if merkle.root(hashes[:i]).hex() != want:
            return "root of %d leaves differs" % i
    return None


def check_inclusion(v):
    ok = merkle.verify_inclusion(h(v["leaf"]), v["index"], v["size"], [h(p) for p in v["proof"]], h(v["root"]))
    return None if ok == v["valid"] else "verify says %s" % ok


def check_consistency(v):
    ok = merkle.verify_consistency(v["old_size"], v["new_size"], h(v["old_root"]), h(v["new_root"]),
                                   [h(p) for p in v["proof"]])
    return None if ok == v["valid"] else "verify says %s" % ok


def check_checkpoint(v):
    raw = base64.b64decode(v["note_base64"]) if "note_base64" in v else v["note"].encode("utf-8")
    try:
        origin, size, root, signers = note.parse_checkpoint(raw, v["host_vkey"], v["witness_vkeys"])
    except note.NoteError as e:
        return None if not v["valid"] else "refused: %s" % e
    if not v["valid"]:
        return "accepted; the vector refuses it (%s)" % v.get("error")
    got = (origin, size, base64.b64encode(root).decode(), signers)
    want = (v["origin"], v["size"], v["root"], v["signers"])
    return None if got == want else "parsed %r" % (got,)


def check_cosignature(v):
    if v["type"] == "vkey":
        got = note.vkey(v["name"], v["key_type"], h(v["public_key"]))
        return None if got == v["vkey"] else "got %s" % got
    if v["type"] == "message":
        got = note.cosigned_message(v["timestamp"], v["text"].encode("utf-8")).decode("utf-8")
        return None if got == v["message"] else "got %r" % got
    got = note.cosigners(v["note"].encode("utf-8"), v["vkeys"])
    return None if got == v["count"] else "counted %d" % got


def check_tiles(f):
    leaves = [h(x) for x in f["leaves"]]
    out = []
    for i, v in enumerate(f["vectors"]):
        if v["type"] == "path":
            got = merkle.tile_path(v["level"], v["index"], v["width"])
            if got != v["path"] or merkle.parse_tile_path(v["path"]) != (v["level"], v["index"], v["width"]):
                out.append((i, "path %s" % got))
            continue
        level, index, width = merkle.parse_tile_path(v["path"])
        got = merkle.tile_data(leaves[:v["size"]], level, index, width)
        if base64.b64encode(got).decode() != v["data"]:
            out.append((i, "tile %s differs" % v["path"]))
    return out


def check_state_map(v):
    if not v["root"].startswith(smt.PREFIX):
        return "a map root starts with %s" % smt.PREFIX
    root = h(v["root"][len(smt.PREFIX):])
    if v["type"] == "root":
        got = smt.root_of([(x["key"], x["value"].encode("utf-8")) for x in v.get("leaves", [])])
        return None if got == root else "root %s" % got.hex()
    p = v["proof"]
    other = (h(p["other"]["key_hash"]), h(p["other"]["value_hash"])) if "other" in p else None
    value = v["value"].encode("utf-8") if "value" in v else None
    ok = smt.verify(root, v["key"], v.get("found", False), value, [h(x) for x in p["siblings"]], other)
    return None if ok == v["valid"] else "verify says %s" % ok


def check_multiproof(v):
    if not v["root"].startswith(smt.PREFIX):
        return "a map root starts with %s" % smt.PREFIX
    root = h(v["root"][len(smt.PREFIX):])
    leaves = [(x["key"], x["value"].encode("utf-8")) for x in v["leaves"]]
    ok = smt.verify_multi(root, leaves, v["proof"]["depths"], [h(x) for x in v["proof"]["hashes"]])
    return None if ok == v["valid"] else "verify says %s" % ok


def check_exit_certificate(v):
    why, n1, n2 = exitcert.verify(v["certificate"], v["statement"], v["state_root"])
    if (why is None) != v["valid"]:
        return "verify says %s" % (why or "valid")
    if why is None and (n1, n2) != (v.get("first", 0), v.get("signers", 0)):
        return "counted %d/%d signers" % (n1, n2)
    return None


def check_child_anchor(v):
    try:
        got, parent, root = fed.check_anchor(v["child"], v["keys"], v["standbys"], v["checkpoint"].encode("utf-8"),
                                             v["leaves"], v.get("last"), v.get("consistency"))
    except (ValueError, KeyError, TypeError) as e:
        return None if not v["valid"] else "refused: %s" % e
    if not v["valid"]:
        return "accepted; the vector refuses it"
    want = dict(v["keys_after"], tenure=v["keys_after"].get("tenure", 0))
    if got != want or parent != v.get("parent", "") or root != v["state"]:
        return "found keys %r, parent %r, state %r" % (got, parent, root)
    return None


def check_child_fork(v):
    try:
        f = fed.is_fork(v["child"], v["keys"], v["a"].encode("utf-8"), v["b"].encode("utf-8"), v.get("consistency"))
    except (ValueError, KeyError, TypeError):
        f = False
    return None if f == v["fork"] else "fork says %s" % f


def check_beacon(v):
    """The message a round's signature signs, the BLS pairing check (oascheck/bls.py), and a valid round's
    randomness."""
    if hashlib.sha256(struct.pack(">Q", v["round"])).hexdigest() != v["message"]:
        return "the round's message differs"
    ok = bls.verify(v["public_key"], v["round"], v["signature"])
    if ok != v["valid"]:
        return "verify says %s" % ok
    if v["valid"] and hashlib.sha256(h(v["signature"])).hexdigest() != v["randomness"]:
        return "the randomness isn't the SHA-256 of the signature"
    return None


def check_person_key(v):
    try:
        k = person.parse_key(v["text"])
    except person.Refused as e:
        return None if not v["valid"] else "refused: %s" % e
    if not v["valid"]:
        return "accepted; the vector refuses it"
    if (k.type, k.app.hex(), k.fingerprint(), k.text()) != (v["type"], v.get("application_hex", ""), v["fingerprint"],
                                                             v["text"]):
        return "read as %s %r %s" % (k.type, k.app, k.fingerprint())
    return None


def check_sshsig(v):
    try:
        person.verify(person.parse_key(v["key"]), v["message"].encode("utf-8"), person.decode_sig(v["signature"]))
    except person.Refused as e:
        return None if not v["valid"] else "refused: %s" % e
    return None if v["valid"] else "verifies; the vector refuses it"


def check_person_statement(v):
    out = person.statement_bytes(v["fields"]).decode("utf-8")
    return None if out == v["bytes"] else "got %r" % out


def check_person_action(v):
    """A json_hex vector is read as its bytes and, where they decode with an encoded surrogate let through, as that
    text too, which a Python caller could hand over as a str: both must read alike."""
    texts = [v["json"]] if "json" in v else [bytes.fromhex(v["json_hex"])]
    if "json_hex" in v:
        try:
            texts.append(texts[0].decode("utf-8", "surrogatepass"))
        except UnicodeDecodeError:
            pass
    for text in texts:
        try:
            a = person.decode_action(text)
        except person.Refused as e:
            if v["valid"]:
                return "refused: %s" % e
            continue
        if not v["valid"]:
            return "accepted as %s; the vector refuses it" % type(text).__name__
        if a != v["action"]:
            return "read as %r" % a
    return None


def check_person_line(v):
    try:
        line = person.parse_line(v["text"])
    except person.Refused as e:
        return None if not v["valid"] else "refused: %s" % e
    if not v["valid"]:
        return "accepted; the vector refuses it"
    return None if line == v["line"] else "read as %r" % line


def check_person_binding(v):
    try:
        person.check_binding(v["swarm"], v["principal"], v["previous"], v["action"], v.get("admitter", ""))
    except person.Refused as e:
        return None if not v["valid"] else "refused: %s" % e
    return None if v["valid"] else "accepted; the vector refuses it"


def check_bytes(name, entries, final_state):
    """What a rules-4 or later log's entries and final state must be before the state machine replays them: each
    entry canonical JSON of a message as Go writes one back, whose id is its SHA-256 and whose kind is its action's,
    and the final state canonical."""
    problems = []
    for i, e in enumerate(entries):
        raw = e["entry"].encode("utf-8")
        try:
            msg = jcs.parse(raw)
        except jcs.JCSError as x:
            problems.append("%s entry %d: not JSON: %s" % (name, i, x))
            continue
        if not wire.canonical_entry(msg, raw):
            problems.append("%s entry %d: not canonical, or not a message as Go writes one back" % (name, i))
        if wire.digest(raw) != e["id"]:
            problems.append("%s entry %d: its id isn't its hash" % (name, i))
        act = wire.action_of(msg)
        if (act["oas"] if act else None) != e.get("kind"):
            problems.append("%s entry %d: kind %r, the entry's action is %r" % (name, i, e.get("kind"),
                                                                                 act and act["oas"]))
    raw = final_state.encode("utf-8")
    if jcs.canonical(jcs.parse(raw)) != raw:
        problems.append("%s: the final state isn't canonical" % name)
    return problems


def check_child_reference(v):
    try:
        got = fed.verify_reference(v["reference"], v["host_key"], v["witnesses"], v["quorum"])
    except (ValueError, KeyError, TypeError) as e:
        return None if not v["valid"] else "refused: %s" % e
    if not v["valid"]:
        return "the reference checks; the vector refuses it"
    return None if got == v["found"] else "shows %r" % got


CHECKS = {"jcs": check_jcs, "jcs-number": check_number, "did-key": check_did, "ed25519": check_ed25519,
          "message-id": check_message_id, "swarm-id": check_swarm_id, "message-signature": check_signature,
          "rfc6962-hash": check_hash, "inclusion-proof": check_inclusion, "consistency-proof": check_consistency,
          "checkpoint": check_checkpoint, "cosignature": check_cosignature, "state-map": check_state_map,
          "state-multiproof": check_multiproof, "exit-certificate": check_exit_certificate,
          "drand-beacon": check_beacon, "child-anchor": check_child_anchor, "child-fork": check_child_fork,
          "child-reference": check_child_reference, "person-key": check_person_key, "sshsig": check_sshsig,
          "person-statement": check_person_statement, "person-binding": check_person_binding,
          "person-action": check_person_action, "person-line": check_person_line}


def run(root):
    failures, total = [], 0
    paths = sorted(glob.glob(os.path.join(root, "*", "*.json")) + glob.glob(os.path.join(root, "*", "*", "*.json")))
    if not paths:
        print("no vector files under %s" % root)
        return 1
    for path in paths:
        rel = os.path.relpath(path, root)
        raw = open(path, "rb").read()
        f = json.loads(raw, object_pairs_hook=jcs.pairs_keep)
        if f.get("format") != FORMAT:
            failures.append("%s: format %r" % (rel, f.get("format")))
            continue
        kind = f["kind"]
        problems, note_text = [], ""
        if kind in CHECKS:
            for i, v in enumerate(f["vectors"]):
                try:
                    why = CHECKS[kind](v)
                except Exception as e:  # a vector that crashes the checker is a failure, not a stop
                    why = "%s: %s" % (type(e).__name__, e)
                if why:
                    problems.append("%s #%d (%s): %s" % (rel, i, v.get("name", v.get("type", "")), why))
            n = len(f["vectors"])
        elif kind == "tile":
            problems = ["%s #%d: %s" % (rel, i, why) for i, why in check_tiles(f)]
            n = len(f["vectors"])
        elif kind == "author-chain":
            n = 0
            for log in f["vectors"]:
                name = "%s %s" % (rel, log["name"])
                p, _ = chain.check_log(name, log["entries"], predict_all=True)
                problems += p + state.check_log(name, log["entries"])[0]
                n += len(log["entries"])
            note_text = ", every verdict predicted, and every root replayed"
        elif kind == "state-log" and f.get("applies", 3) <= 3:
            problems, counts = chain.check_log(rel, f["entries"], final_state=f["final_state"], swarm=f["swarm"])
            p, matched = state.check_log(rel, f["entries"], final_state=f["final_state"])
            problems += p
            n = len(f["entries"])
            note_text = ": %d predicted by the chains, %d applied with their chain checked, %d refusals left " \
                "to the rules; the state machine matches %d of %d" % (
                    counts["confirmed"], counts["chain_checked"], counts["rules_only"], matched, n)
        elif kind in ("state-log", "state-logs"):
            logs = [dict(f, name=rel)] if kind == "state-log" else f["vectors"]
            n = matched = 0
            counts = {"confirmed": 0, "chain_checked": 0, "rules_only": 0}
            for log in logs:
                name = rel if kind == "state-log" else "%s %s" % (rel, log["name"])
                problems += check_bytes(name, log["entries"], log["final_state"])
                p, c = chain.check_log(name, log["entries"], final_state=log["final_state"], swarm=log["swarm"],
                                       later=True)
                problems += p
                for k in counts:
                    counts[k] += c[k]
                p, m = state.check_log(name, log["entries"], final_state=log["final_state"],
                                       supports=log.get("applies", f["applies"]),
                                       default_beacon=log.get("default_beacon", f["default_beacon"]))
                problems += p
                n, matched = n + len(log["entries"]), matched + m
            note_text = ": rules up to %d, %d logs; %d predicted by the chains, %d applied with their chain " \
                "checked, %d refusals left to the rules; the state machine matches %d of %d" % (
                    f["applies"], len(logs), counts["confirmed"], counts["chain_checked"], counts["rules_only"],
                    matched, n)
        else:
            problems = ["%s: unknown kind %r" % (rel, kind)]
            n = 0
        total += n
        status = "ok" if not problems else "FAIL %d" % len(problems)
        print("%-34s %-18s %5d vectors  %s%s  sha256:%s" % (rel, kind, n, status, note_text,
                                                            hashlib.sha256(raw).hexdigest()[:12]))
        failures += problems
    for p in failures:
        print("FAIL", p)
    print("%d files, %d vectors, %d failures" % (len(paths), total, len(failures)))
    return 1 if failures else 0


if __name__ == "__main__":
    if len(sys.argv) != 2:
        print(__doc__)
        sys.exit(2)
    sys.exit(run(sys.argv[1]))
