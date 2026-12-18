"""What a checker without the state machine can check in a state log: bytes, ids, signatures, actions, the swarm
id, and every author's and the host's chain, refusal classes included, and that the final state agrees."""

import hashlib

from . import jcs, wire

CLASSES = {"signature", "no_action", "no_genesis", "wrong_swarm", "newer_rules", "host_chain", "moving",
           "not_member", "author_chain", "rule"}
HOST_KINDS = {"clock.tick", "checkpoint.final"}

# What the chain model predicts for an entry: a verdict and class it is sure of, or MAYBE when the chains allow the
# entry and only the rest of the rules decide.
MAYBE = ("maybe", "")
# What it predicts for an entry only the rules in force decide, rules 4 and 5 being free to take or refuse it with any
# class the chains allow: a rules-5 epoch.end, or a member's entry signed with a key a rotation named.
UNSURE = ("unsure", "")


class Replica:
    def __init__(self, later=False):
        self.later = later  # a rules-4 or rules-5 log: keys rotate, and epoch.end may be the host's
        self.swarm = None
        self.host_key, self.host_n, self.host_last = "", 0, ""
        self.members, self.keys = {}, set()
        self.stopped = False

    def predict(self, i, msg, eid):
        """The outcome the chains imply, and whether a later check of the rules (moving, newer_rules) may take
        precedence over it."""
        if wire.verify(msg) is not None:
            return ("refused", "signature"), False
        msg = wire.go_message(msg)
        act = wire.action_of(msg)
        if act is None:
            return ("refused", "no_action"), False
        meta = wire.go_meta(msg)
        kind, author, key, n, prev = act["oas"], meta["author"], meta["key"], meta["n"], meta["prev"]
        if kind == "swarm.genesis":
            if self.swarm is None and i == 0 and n == 1 and prev == "":
                return MAYBE, False
            return ("refused", "rule"), False
        if self.swarm is None:
            return ("refused", "no_genesis"), False
        if meta["swarm"] != self.swarm:
            return ("refused", "wrong_swarm"), False
        if self.stopped:
            return ("refused", "newer_rules"), False
        if kind == "epoch.end" and self.later:
            return UNSURE, True
        if kind in HOST_KINDS:
            if key != self.host_key:
                return ("refused", "rule"), True
            if n != self.host_n + 1 or prev != self.host_last:
                return ("refused", "host_chain"), True
            return MAYBE, True
        if kind == "host.exit":
            return MAYBE, True
        if kind == "member.join":
            if author in self.members or key in self.keys or n != 1 or prev != "":
                return ("refused", "rule"), True
            return MAYBE, True
        m = self.members.get(author)
        if m is None or m["left"] or m["removed"] or (m["key"] != key and key not in m.get("named", ())):
            return ("refused", "not_member"), True
        if m["key"] != key:
            return UNSURE, True  # a key a rotation named, which the rules may have taken
        if n != m["n"] + 1 or prev != m["last"]:
            return ("refused", "author_chain"), True
        return MAYBE, True

    def apply(self, i, msg, eid):
        """Follows an entry the vector says the rules applied."""
        msg = wire.go_message(msg)
        act, meta = wire.action_of(msg), wire.go_meta(msg)
        kind, author, key, n = act["oas"], meta["author"], meta["key"], meta["n"]
        if kind == "swarm.genesis":
            self.swarm, self.host_key = wire.swarm_id(eid), act.get("host_key")
            self.members[author] = {"key": key, "n": 1, "last": eid, "left": False, "removed": False}
            self.keys.add(key)
        elif kind in HOST_KINDS or (kind == "epoch.end" and self.later and author not in self.members):
            self.host_n, self.host_last = n, eid
        elif kind == "host.exit":
            self.host_key, self.host_n, self.host_last = act["target"]["key"], 1, eid
            if key != self.host_key or n != 1 or meta["prev"]:
                return "an applied host.exit doesn't start the new host's chain with its key"
        elif kind == "member.join":
            self.members[author] = {"key": key, "n": 1, "last": eid, "left": False, "removed": False}
            self.keys.add(key)
        else:
            m = self.members[author]
            m["n"], m["last"], m["key"] = n, eid, key
            if kind == "member.leave":
                m["left"] = True
            if kind == "member.key_rotate" and self.later and isinstance(act.get("key"), str):
                target = self.members.get(act.get("member") or author)
                if target is not None:
                    # A key change the chains allow: to a key an earlier entry of the member's principal named.
                    target.setdefault("named", set()).add(act["key"])
                    self.keys.add(act["key"])
        return None


def check_log(name, entries, final_state=None, swarm=None, predict_all=False, later=False):
    """Checks one log; returns its problems and counts: outcomes the chains predict and the vector confirms, applied
    entries whose chain held (the rules decided the rest), and refusals only the rules explain."""
    problems, counts = [], {"confirmed": 0, "chain_checked": 0, "rules_only": 0}
    rep = Replica(later)
    counted = 0
    last_root = None

    def bad(i, what):
        problems.append("%s entry %d: %s" % (name, i, what))

    for i, e in enumerate(entries):
        raw = e["entry"].encode("utf-8")
        last_root = e["root"]
        try:
            msg = jcs.parse(raw)
        except jcs.JCSError as x:
            bad(i, "not JSON: %s" % x)
            continue
        if not wire.canonical_entry(msg, raw):
            bad(i, "not canonical, or not a message as Go writes one back")
        eid = wire.digest(raw)
        if eid != e["id"]:
            bad(i, "its id isn't its hash")
        act = wire.action_of(msg)
        if (act["oas"] if act else None) != e.get("kind"):
            bad(i, "kind %r, the entry's action is %r" % (e.get("kind"), act and act["oas"]))
        verdict, cls = e["verdict"], e.get("class", "")
        if verdict not in ("applied", "refused") or (verdict == "refused") != (cls in CLASSES):
            bad(i, "verdict %r with class %r" % (verdict, cls))
            continue
        want, overridable = rep.predict(e.get("index", i), msg, eid)
        if want == MAYBE and predict_all:
            text_blank = act and act["oas"] == "msg.post" and wire.text_of(msg).strip() == ""
            want = ("refused", "rule") if text_blank else ("applied", "")
        got = (verdict, cls)
        if got == want:
            counts["confirmed"] += 1
        elif want == UNSURE:
            counts["chain_checked" if verdict == "applied" else "rules_only"] += 1
        elif want == MAYBE and verdict == "applied":
            counts["chain_checked"] += 1
        elif want == MAYBE and (cls in ("rule", "moving", "newer_rules") or (
                cls == "not_member" and act["oas"] not in HOST_KINDS | {"swarm.genesis", "host.exit", "member.join"})):
            counts["rules_only"] += 1
        elif overridable and not predict_all and cls in ("moving", "newer_rules"):
            counts["rules_only"] += 1
        elif overridable and not predict_all and cls == "not_member" and want[1] == "author_chain":
            counts["rules_only"] += 1  # a member the rules removed by a vote, which the chains can't see
        else:
            bad(i, "the vector says %s %s; the chains say %s %s" % (verdict, cls, want[0], want[1]))
            continue
        if cls == "not_member" and act:
            meta = wire.go_meta(wire.go_message(msg))
            m = rep.members.get(meta["author"])
            if m and m["key"] == meta["key"] and not m["left"]:
                if m.get("named"):
                    m["key"] = None  # a rotation took the key: only a key one named signs now
                else:
                    m["removed"] = True
        if cls == "newer_rules":
            rep.stopped = True
        else:
            counted = e.get("index", i) + 1
        if verdict == "applied":
            why = rep.apply(i, msg, eid)
            if why:
                bad(i, why)
    if swarm is not None and swarm != (rep.swarm or ""):
        problems.append("%s: swarm %s, the genesis gives %s" % (name, swarm, rep.swarm))
    if final_state is not None:
        problems += check_final(name, final_state, last_root, rep, counted, later)
    return problems, counts


def check_final(name, final_state, last_root, rep, counted, later=False):
    """The final state against the chains; under rules 4 the root is the state map's, which the state machine checks."""
    problems = []
    raw = final_state.encode("utf-8")
    if last_root.startswith("sha256:") and "sha256:" + hashlib.sha256(raw).hexdigest() != last_root:
        problems.append("%s: the final state doesn't hash to the last root" % name)
    try:
        st = jcs.parse(raw)
    except jcs.JCSError as e:
        return problems + ["%s: the final state isn't JSON: %s" % (name, e)]
    if jcs.canonical(st) != raw:
        problems.append("%s: the final state isn't canonical" % name)
    if st.get("swarm") != (rep.swarm or ""):
        problems.append("%s: the final state's swarm differs" % name)
    if st.get("entries") != counted:
        problems.append("%s: the final state counts %r entries, the log %d" % (name, st.get("entries"), counted))
    if (st.get("host_key"), st.get("host_n"), st.get("host_last")) != (rep.host_key, rep.host_n, rep.host_last):
        problems.append("%s: the final state's host chain differs from the log's" % name)
    for mid, m in rep.members.items():
        got = (st.get("members") or {}).get(mid)
        if got is None:
            problems.append("%s: member %s missing from the final state" % (name, mid))
            continue
        keys = {m["key"]} | (m.get("named", set()) if later else set())
        if got.get("key") not in keys or (got.get("n"), got.get("last")) != (m["n"], m["last"]):
            problems.append("%s: member %s's chain differs from the log's" % (name, mid))
        if m["left"] and not got.get("left"):
            problems.append("%s: member %s left but the final state doesn't say so" % (name, mid))
    return problems
