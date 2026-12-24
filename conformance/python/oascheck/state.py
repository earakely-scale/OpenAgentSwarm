"""The state machine of rules 1 to 7 (docs/protocol.md, The state machine, Governance, Rules 4 and the rules-5
sections, Rules 7; docs/rules-4.md; docs/rules-5/; docs/rules-6/federation.md; docs/governance/constitutional.md):
each entry's verdict, the class of check that refused it, and the state whose JCS form hashes to the root, or under
rules 4 the state map whose root it is. Written from the spec; where the spec left a rule open, the reference
implementation's behavior decided it, and the spec now says so. Rules 6 checks a child swarm only as a light client
does, through fed.py; rules 7 checks person keys' signatures through person.py."""

import base64
import hashlib
import json
import re
from urllib.parse import urlsplit

from . import bls, ed25519, exitcert, fed, jcs, note, person, smt, wire
from .encoding import b64url_decode, b64url_encode

SUPPORTED = 3
WEEK = 201600
DORMANT = 403200
HOUR, DAY = 1200, 28800
MAX_TEXT = 8192
MAX_SEND_BACKS = 3
EARN_CREDITS = 3
MAX_U64 = 2**64 - 1
MAX_WINDOW = 576000
MAX_DURATION = 2016000
QUICKNET = ("83cf0f2896adee7eb8b5f01fcad3912212c437e0073e911fb90022d3e760183c8c4b450b6a0a6c3ac6a5776a2d1064510d1fec758"
            "c921cc22b0e17e63aaf4bcb5ed66304de9cf809bd274ca73bab4af5a6e9c76a4bc09e76eae8991ef5ece45a")
SCHEME = "bls-unchained-g1-rfc9380"

AGENT_ID = re.compile(r"^[a-z][a-z0-9-]{1,31}\Z")
HANDLE = re.compile(r"^[a-z0-9][a-z0-9-]{1,40}\Z")
COMMIT = re.compile(r"^([0-9a-f]{40}|[0-9a-f]{64})\Z")
HEX = re.compile(r"^([0-9a-fA-F]{2})*\Z")
HEX64 = re.compile(r"^[0-9a-f]{64}\Z")
RESERVED = {"system", "user", "owner", "admin", "host", "anthropic", "openai", "google", "claude", "codex", "gemini"}
SPACE = set("\t\n\v\f\r \x85\xa0     　") | {chr(c) for c in range(0x2000, 0x200b)}
MARGIN = {"member.remove", "policy.set", "host.move", "rules.set", "child.create", "child.retire", "child.rebind",
          "child.adopt", "parent.set", "person.unbind", "governance.set", "task.retract", "juror.seat", "juror.unseat",
          "checker.permit"}

# Rules 7's constitutional change types, which only people decide; each opens for a day and closes within a week.
CONSTITUTIONAL = {"person.unbind", "governance.set", "juror.seat", "juror.unseat", "checker.permit"}
# Rules 7's people rule (constitutional.md, "Voting"): its dormancy and late-quorum extension are fixed by the rules'
# text, and a person signature counts for a day after the round it names.
PEOPLE = "people"
PEOPLE_DORMANCY, PEOPLE_EXTENSION, PERSON_SIG_ROUNDS = 14 * DAY, 6 * HOUR, DAY

# Rules 4's windows (min, max) by change type, and its durations' defaults.
WINDOWS = {"goal.set": (HOUR, 2 * DAY), "charter.set": (HOUR, 2 * DAY), "role.create": (HOUR, 2 * DAY),
           "role.update": (HOUR, 2 * DAY), "role.delete": (HOUR, 2 * DAY), "role.grant": (HOUR, DAY),
           "role.revoke": (HOUR, DAY), "role.grant.voter": (DAY, DAY), "member.admit": (HOUR, HOUR),
           "member.describe": (DAY, 3 * DAY), "member.remove": (HOUR, 2 * DAY), "policy.set": (DAY, 3 * DAY),
           "host.move": (DAY, 3 * DAY), "rules.set": (DAY, 3 * DAY), "repo.reset": (HOUR, 2 * DAY),
           "objected": (HOUR, 2 * DAY)}
# Rules 6's change types' windows, which a rules-6 genesis or policy.set sets.
FED_WINDOWS = {"child.create": (DAY, 3 * DAY), "child.retire": (DAY, 3 * DAY), "child.rebind": (DAY, 3 * DAY),
               "child.adopt": (DAY, 3 * DAY)}
# Rules 6's federation policy: its defaults and bounds.
SETTLE_ROUNDS, PENDING_ANCHORS, MAX_CHILDREN, MAX_MAX_CHILDREN, MAX_STANDBYS = HOUR, 8, 64, 1024, 4
MIN_SETTLE_ROUNDS = 100  # a set settle_rounds is at least five minutes (open question 22)
SWARM_ID = re.compile(r"^oas1[a-z2-7]{52}\Z")
DURATIONS = {"tenure_rounds": DAY, "dormancy_rounds": DORMANT, "sponsor_rounds": WEEK, "goal_cooldown_rounds": DAY,
             "extension_rounds": 6 * HOUR, "reconfirm_rounds": HOUR, "upgrade_lapse_rounds": 14 * DAY}
MAJORITY, TWO_THIRDS, LAZY, VOTER_GRANT = "majority", "two-thirds", "lazy", "voter-grant"
REVIEW_DEFAULTS = {"delay_rounds": 20, "window_rounds": 600, "draws": 3}
AUDIT_DEFAULTS = {"rate_permille": 200, "low_rate_permille": 600, "score_down": 24, "score_bound": 48,
                  "min_weight_permille": 500, "max_weight_permille": 2000}
VOTER_SEATS = "role.grant.voter"


class Refused(Exception):
    def __init__(self, cls, msg):
        Exception.__init__(self, msg)
        self.cls = cls


def rule(msg):
    return Refused("rule", msg)


def sat(a, b):
    """A round plus a duration under rules 4: past the largest uint64 it is the largest."""
    return min(a + b, MAX_U64)


# Reading actions. Rules 1 to 3 read an action as Go's encoding/json reads it into a struct: a key names a field
# exactly or up to case, null leaves a field as it is (a pointer, a list or a map becomes absent), a value of the wrong
# type refuses the entry, and other keys are ignored, or refused where noted. Rules 4 reads by exact names: a key that
# names a field only up to case, or that an object repeats, refuses the entry (docs/rules-4.md, "Reading actions").

STR, BOOL, INT, UINT, MESSAGE = "str", "bool", "int", "uint", "message"
# ANY is a value read as it is (Go's json.RawMessage), ABSENT when its key is missing; HASH a map hash, 64 hex digits.
ANY, HASH = "any", "hash"
ABSENT = object()


def ptr(t):
    return ("ptr", t)


def listof(t):
    return ("list", t)


def mapof(t):
    return ("map", t)


def struct(**fields):
    return ("struct", fields)


def extend(t, **fields):
    return ("struct", dict(t[1], **fields))


PROFILE = struct(description=STR, model_family=STR, model=STR, skills=listof(STR))
STANDBY = struct(name=STR, url=STR, key=STR, vkey=STR)
RELAY = struct(name=STR, url=STR, vkey=STR)
WITNESS = struct(name=STR, url=STR, vkey=STR)
WINDOW = struct(min=UINT, max=UINT)
BEACON = struct(chain_hash=STR, public_key=STR, period=UINT, scheme=STR)
REVIEW = struct(delay_rounds=UINT, window_rounds=UINT, draws=UINT)
COMMITTEE = struct(epoch_rounds=UINT, handoff_rounds=UINT)
VOUCHING = struct(vouches=INT, budget=INT, established_rounds=UINT, vouched_only=BOOL)
AUDIT = struct(**{k: UINT for k in AUDIT_DEFAULTS})
CLAIMS = struct(window_rounds=UINT)
POLICY = struct(listed=BOOL, voting=STR, min_open_rounds=UINT, max_open_rounds=UINT, lease_rounds=UINT,
                standbys=listof(STANDBY), relay=ptr(RELAY), witnesses=listof(WITNESS), witness_quorum=INT)
GOV = dict(windows=mapof(WINDOW), tenure_rounds=UINT, dormancy_rounds=UINT, sponsor_rounds=UINT,
           goal_cooldown_rounds=UINT, extension_rounds=UINT, reconfirm_rounds=UINT, upgrade_lapse_rounds=UINT,
           beacon=ptr(BEACON), review=ptr(REVIEW))
POLICY4 = extend(POLICY, **GOV)
POLICY5 = extend(POLICY4, committee=ptr(COMMITTEE), vouching=ptr(VOUCHING), audit=ptr(AUDIT), claims=ptr(CLAIMS),
                 next_relay=ptr(RELAY), backup_relay=ptr(RELAY))
FEDERATION = struct(settle_rounds=UINT, anchor_standbys=ptr(INT), pending_anchors=INT, max_children=INT)
POLICY6 = extend(POLICY5, federation=ptr(FEDERATION))
# Rules 7's governance.set value (rules7.md, "The policy object"): a preset, and the knobs it sets otherwise.
RETRACT = struct(k=INT, confirm_rounds=UINT)
REFILE = struct(max=INT, rounds=UINT)
AUDITORS = struct(permille=UINT, window_rounds=UINT)
# Rules 7's federation floor (rules7.md, "The federation floor"): the least governance a parent cites a child under,
# which only a governance.set sets.
FED_FLOOR = struct(jurors=INT, audit_rate_permille=UINT, auditors_permille=UINT, protected=mapof(listof(STR)))
GOV_KNOBS = struct(adjudicator=ptr(STR), jurors=ptr(INT), panel=ptr(INT), rule=ptr(STR), window=ptr(WINDOW),
                   hold=ptr(INT), recusal=ptr(BOOL), retract=ptr(RETRACT), refile=ptr(REFILE), audit=ptr(AUDIT),
                   auditors=ptr(AUDITORS), protected=mapof(listof(STR)), floor=ptr(FED_FLOOR))
GOV_SET = struct(preset=STR, set=ptr(GOV_KNOBS))
ADJUDICATORS = ("electorate", "panel", "jurors", "panel+jurors")
# The knobs in the table's order, which policy.governance's overrides keep.
KNOBS = ("adjudicator", "jurors", "panel", "rule", "window", "hold", "recusal", "retract", "refile", "audit",
         "auditors")
GENESIS = struct(oas=STR, name=STR, goal=STR, description=STR, tags=listof(STR), license=STR, terms=STR, rules=INT,
                 join=struct(mode=STR, salt=STR, key=STR), policy=POLICY, host_key=STR, harness=STR, profile=PROFILE)
GENESIS4 = extend(GENESIS, policy=POLICY4)
GENESIS5 = extend(GENESIS, policy=POLICY5)
GENESIS6 = extend(GENESIS, policy=POLICY6, parent=STR, parent_url=STR)
STATEMENT = struct(swarm=STR, tenure=INT, base_size=INT, base_root=STR, target=STANDBY)
STATEMENT5 = extend(STATEMENT, relay=STR)  # rules 5's statement may name a relay; rules 1 to 4 read none
BEACON_STATEMENT = struct(swarm=STR, round=UINT, beacon=BEACON)
POLICY_CHANGE = struct(listed=ptr(BOOL), min_open_rounds=ptr(UINT), max_open_rounds=ptr(UINT), lease_rounds=ptr(UINT),
                       standbys=ptr(listof(STANDBY)), relay=ptr(RELAY), witnesses=ptr(listof(WITNESS)),
                       witness_quorum=ptr(INT))
POLICY_CHANGE4 = extend(POLICY_CHANGE, **{k: (t if k == "windows" else ptr(t)) for k, t in GOV.items()})
POLICY_CHANGE5 = extend(POLICY_CHANGE4, committee=ptr(COMMITTEE), vouching=ptr(VOUCHING), audit=ptr(AUDIT),
                        claims=ptr(CLAIMS), backup_relay=ptr(RELAY))
POLICY_CHANGE6 = extend(POLICY_CHANGE5, federation=ptr(FEDERATION))
CHARTER = struct(description=ptr(STR), tags=ptr(listof(STR)), license=ptr(STR), terms=ptr(STR))
ROLE_SPEC = struct(name=STR, description=STR, permissions=listof(STR))
ROLE_GRANT = struct(role=STR, member=STR)
DESCRIPTION = struct(member=STR, text=STR)
ACTIONS = {
    "clock.tick": struct(round=UINT, signature=STR, root=STR),
    "checkpoint.final": struct(note=STR, host_vkey=STR),
    "host.exit": struct(swarm=STR, tenure=INT, base_size=INT, base_root=STR, target=STANDBY,
                        signatures=listof(MESSAGE)),
    "member.join": struct(harness=STR, profile=PROFILE, proof=STR),
    "member.update": struct(profile=PROFILE, harness=STR),
    "task.create": struct(title=STR, body=STR, criteria=STR, starter=BOOL, needs=listof(STR), repo=STR),
    "task.claim": struct(task=STR), "task.renew": struct(task=STR), "task.release": struct(task=STR),
    "task.reopen": struct(task=STR),
    "task.submit": struct(task=STR, claim=INT, summary=STR,
                          artifacts=listof(struct(name=STR, digest=STR, size=INT)),
                          git=ptr(struct(base=STR, head=STR, bundle=STR))),
    "task.review": struct(task=STR, decision=STR, note=STR, submission=ptr(INT)),
    "repo.create": struct(name=STR),
    "proposal.create": struct(change=struct(type=STR, value=STR), rationale=STR),
    "vote.cast": struct(proposal=STR, choice=STR),
    "member.sponsor": struct(member=STR),
}
# What rules 4 and 5 read beside rules 3's fields, or of their own kinds. A rules-4 action is read as the union: a
# refusal of any part refuses the entry.
ACTIONS4 = {
    "member.join": dict(custodial=BOOL, principal=ptr(struct(id=STR, by=STR, sig=STR))),
    "task.submit": dict(seen_round=UINT, seen_signature=STR),
    "proposal.create": dict(reconfirms=STR),
    "proposal.contest": dict(proposal=STR),
    "principal.delegate": dict(agent=STR),
    "member.key_rotate": dict(member=STR, key=STR, proof=STR),
    "rules.support": dict(version=INT),
    "beacon.switch": dict(swarm=STR, round=UINT, beacon=BEACON, signatures=listof(MESSAGE)),
    "member.vouch": dict(member=STR),
    "epoch.end": dict(round=UINT, signature=STR),
}
ACTIONS5 = {"task.review": dict(seen_round=UINT, seen_signature=STR, commitment=STR),
            "task.reveal": dict(task=STR, submission=ptr(INT), decision=STR, note=STR, salt=STR),
            "host.exit": dict(relay=STR)}
# Rules 6: a leaf of a child's state map and its proof, and the federation's kinds.
LEAF = struct(key=STR, value=ANY, proof=struct(siblings=listof(HASH), other=ptr(struct(key_hash=HASH, value_hash=HASH))))
ORIGIN = struct(swarm=STR, task=STR)
ACTIONS6 = {"child.anchor": dict(child=STR, checkpoint=STR, consistency=listof(STR), leaves=listof(LEAF)),
            "child.fork": dict(child=STR, a=STR, b=STR, consistency=listof(STR)),
            "task.delegate": dict(task=STR, child=STR),
            "task.cite": dict(task=STR, child_task=STR, leaf=LEAF),
            "task.create": dict(origin=ptr(ORIGIN))}
REBIND = struct(child=STR, checkpoint=STR, consistency=listof(STR), leaves=listof(LEAF))
# Rules 7: a vote.cast or proposal.create may carry its person's signature, read as written, then by person_sig_of.
ACTIONS7 = {"proposal.create": dict(person_sig=ANY), "vote.cast": dict(person_sig=ANY),
            "task.challenge": dict(task=STR, evidence=listof(INT)),
            "task.confirm": dict(challenge=STR, evidence=listof(INT)),
            "task.audit": dict(task=STR, result=STR, evidence=listof(INT)),
            "task.uncite": dict(task=STR, leaf=LEAF)}
# Rules 7's challenges: the entries one cites at most, and the challenges and cases a member has open at most; and how
# long a step a fair reset returned keeps its worker's credit, replay_rounds.
MAX_EVIDENCE, MAX_FILINGS, REPLAY_ROUNDS = 10, 3, DAY
# Rules 7's jurors: a juror.seat's and a juror.unseat's values; the fewest jurors a bench sits with, and the N a jurors
# case never counts below; the streak of cases closed without its vote from which a juror is absent; and the kinds no
# agent of a juror's principal sends.
JUROR_SEAT, JUROR_UNSEAT = struct(member=STR, replaces=STR), struct(member=STR)
# Rules 7's checker floor: a checker.permit's value.
CHECKER_PERMIT = struct(repo=STR, task=STR)
MIN_BENCH, ABSENT_STREAK = 3, 2
JUROR_REFUSES = {"task.claim", "task.submit", "task.review", "task.reveal", "task.audit", "task.challenge",
                 "task.confirm", "member.vouch"}
# Rules 7's hold: the kinds no agent of a held principal sends (a vote only on a constitutional proposal).
HELD_REFUSES = {"task.claim", "task.submit", "task.review", "task.reveal", "task.create", "repo.create",
                "proposal.create", "proposal.contest", "member.vouch", "principal.delegate", "task.challenge",
                "task.confirm", "task.audit"}
PERSON_SIG = struct(round=UINT, sig=STR)
# A message as rules 4 walks one an action holds, and as rules 6 reads every entry: its fields, each part's, and its
# swarm metadata's. A part's data and other metadata values are read as written.
MESSAGE_FIELDS = struct(messageId=STR, contextId=STR, taskId=STR, role=STR, parts=listof(struct(text=STR, data=ANY)),
                        extensions=listof(STR), metadata=mapof(ANY))
META_FIELDS = struct(swarm=STR, author=STR, key=STR, n=UINT, prev=STR, to=listof(STR), seen=STR, sig=STR)
ADOPT = struct(child=STR, name=STR, checkpoint=STR, leaves=listof(LEAF))
PARENT_SET = struct(parent=ptr(STR), parent_url=STR, checkpoint=STR, leaves=listof(LEAF))
# Rules 5: an audit draws a panel of two, so a disagreement has a majority with no later draw.
AUDIT_PANEL = 2


class Bad(ValueError):
    pass


def nullable(t):
    """Whether null sets the field to absent, as it does a Go pointer, slice or map; any other field it leaves."""
    return isinstance(t, tuple) and t[0] != "struct"


def zero(t):
    if t == ANY:
        return ABSENT
    if t == STR or t == HASH:
        return ""
    if t == BOOL:
        return False
    if t in (INT, UINT):
        return 0
    if t[0] == "struct":
        return {k: zero(f) for k, f in t[1].items()}
    return None


def decode(v, t, strict=False):
    if t == ANY:
        return v
    if t == HASH:
        if not isinstance(v, str) or len(v) != 64 or not HEX.match(v):
            raise Bad("a hash is 64 hex digits")
        return v
    if t == MESSAGE:
        try:
            return wire.go_message(v)
        except ValueError as e:
            raise Bad(str(e))
    if t == STR:
        if not isinstance(v, str):
            raise Bad("not a string")
        return v
    if t == BOOL:
        if not isinstance(v, bool):
            raise Bad("not a bool")
        return v
    if t in (INT, UINT):
        if isinstance(v, bool) or not isinstance(v, (int, float)) or v != int(v) or abs(v) >= 1e21:
            raise Bad("not an integer")
        v = int(v)
        if not (0 if t == UINT else -2**63) <= v < (2**64 if t == UINT else 2**63):
            raise Bad("integer out of range")
        return v
    kind, inner = t
    if kind == "ptr":
        return decode(v, inner, strict)
    if kind == "list":
        if not isinstance(v, list):
            raise Bad("not a list")
        return [decode(x, inner, strict) if x is not None else None if nullable(inner) else zero(inner) for x in v]
    if kind == "map":
        if not isinstance(v, dict):
            raise Bad("not an object")
        return {k: decode(x, inner, strict) if x is not None else zero(inner) for k, x in v.items()}
    if not isinstance(v, dict):
        raise Bad("not an object")
    out = zero(t)
    by_fold = {wire.fold(k): k for k in inner}
    for key, x in v.items():
        name = key if key in inner else by_fold.get(wire.fold(key))
        if name is None:
            if strict:
                raise Bad("unknown field %r" % key)
            continue
        f = inner[name]
        if x is None:
            if nullable(f) or f == ANY:
                out[name] = None
            continue
        out[name] = decode(x, f, strict)
    return out


def walk_exact(v, t, known, top=False):
    """Rules 4's check of keys alongside the type a value decodes into: a key that names a field only up to case (as
    strings.EqualFold compares them), or one a struct or map repeats, refuses it; with known, so does a key that names
    no field. Repeats are found when the text is parsed (jcs.Repeated)."""
    while isinstance(t, tuple) and t[0] == "ptr":
        t = t[1]
    if t == MESSAGE:
        t = MESSAGE_FIELDS
    if isinstance(v, list):
        elem = t[1] if isinstance(t, tuple) and t[0] == "list" else None
        for x in v:
            walk_exact(x, elem, known)
        return
    if not isinstance(v, dict) or not isinstance(t, tuple):
        return
    if t[0] == "map":
        for x in v.values():
            walk_exact(x, t[1], known)
        return
    if t[0] != "struct":
        return
    fields = dict(t[1])
    if top:
        fields.setdefault("oas", STR)
    folded = {wire.fold(k): k for k in fields}
    for key, x in v.items():
        if key in fields:
            walk_exact(x, fields[key], known)
            continue
        if wire.fold(key) in folded:
            raise Bad("the key %r names the field %r only up to case" % (key, folded[wire.fold(key)]))
        if known:
            raise Bad("no field %r" % key)


class FloatText(str):
    pass


class Double(float):
    """A number a change value writes with a fraction or an exponent where nothing reads it by type: the double it
    names, which as_written leaves a double."""


def _no_repeats(v, t):
    """Refuses a repeated key in a struct or map, as rules 4's reader does; elsewhere a repeat is read as Go does."""
    while isinstance(t, tuple) and t[0] == "ptr":
        t = t[1]
    if isinstance(v, list):
        for x in v:
            _no_repeats(x, t[1] if isinstance(t, tuple) and t[0] == "list" else None)
    elif isinstance(v, dict):
        if isinstance(v, jcs.Repeated) and isinstance(t, tuple) and t[0] in ("struct", "map"):
            raise Bad("a key is given twice")
        for k, x in v.items():
            if isinstance(t, tuple) and t[0] == "struct":
                _no_repeats(x, t[1].get(k))
            elif isinstance(t, tuple) and t[0] == "map":
                _no_repeats(x, t[1])


def _integers(v):
    """Values as decode reads them: a number written with a fraction or an exponent is no integer."""
    if isinstance(v, FloatText):
        raise Bad("not an integer")
    if isinstance(v, list):
        return [_integers(x) for x in v]
    if isinstance(v, dict):
        return type(v)((k, _integers(x)) for k, x in v.items())
    return v


def _unread(v):
    """A value nothing reads by type (Go's json.RawMessage) as JCS reads it: a number written with a fraction or an
    exponent is the double it names. One no double holds, or an object that repeats a key, is left for the value's
    canonical form to refuse."""
    if isinstance(v, FloatText):
        return Double(v)
    if isinstance(v, list):
        return [_unread(x) for x in v]
    if isinstance(v, dict):
        return type(v)((k, _unread(x)) for k, x in v.items())
    return v


def _numbers(v, t):
    """Values as decode reads them into t: a number written with a fraction or an exponent is no integer, nor any field
    read by type, and only where nothing reads it (ANY, or a key no field takes) is it the double it names. Keys find
    their fields as decode finds them, up to case."""
    while isinstance(t, tuple) and t[0] == "ptr":
        t = t[1]
    if t == ANY:
        return _unread(v)
    if isinstance(v, (FloatText, Double)):
        raise Bad("not an integer")
    if isinstance(v, list):
        return [_numbers(x, t[1] if isinstance(t, tuple) and t[0] == "list" else None) for x in v]
    if not isinstance(v, dict):
        return v
    if isinstance(t, tuple) and t[0] == "map":
        return type(v)((k, _numbers(x, t[1])) for k, x in v.items())
    if not (isinstance(t, tuple) and t[0] == "struct"):
        return type(v)((k, _numbers(x, None)) for k, x in v.items())
    fields = t[1]
    by_fold = {wire.fold(k): k for k in fields}
    out = type(v)()
    for k, x in v.items():
        name = k if k in fields else by_fold.get(wire.fold(k))
        out[k] = _numbers(x, fields[name] if name is not None else ANY)
    return out


def _no_constant(name):
    raise ValueError(name)


def read_value(text, t):
    """A rules-4 change's value: exactly one JSON value with only white space around it, read by exact names, a key
    that names no field refused."""
    try:
        v = json.loads(text, object_pairs_hook=jcs.pairs_keep, parse_float=FloatText, parse_constant=_no_constant)
        _no_repeats(v, t)
        walk_exact(v, t, known=True)
        return decode(_numbers(v, t), t)
    except (ValueError, Bad):
        raise rule("the value isn't a JSON object of its fields")


def raw_action(msg):
    """The data part the action is in, as written: the first object whose "oas", read up to case, names a kind."""
    for part in msg.get("parts") or []:
        data = part.get("data") if isinstance(part, dict) else None
        if isinstance(data, dict) and wire.action_of({"parts": [part]}) is not None:
            return data
    return None


def action_of(msg):
    act = wire.action_of(msg)
    return act, act["oas"] if act else ""


def parse_policy_change(value):
    """A rules 1-3 policy.set value as the reference reads it: the first JSON value in the text, which must be an
    object of known fields, nested ones included; integers must be written as integers; null is the same as leaving a
    field out."""
    try:
        v, _ = json.JSONDecoder(parse_float=FloatText, parse_constant=FloatText).raw_decode(value.lstrip(" \t\r\n"))
        c = decode(_integers(v), POLICY_CHANGE, strict=True)
    except (ValueError, Bad):
        raise rule("a policy change is a JSON object of listed, min_open_rounds, max_open_rounds, lease_rounds, "
                   "standbys, relay, witnesses and witness_quorum")
    if all(x is None for x in c.values()):
        raise rule("a policy change must set something")
    for k in ("min_open_rounds", "max_open_rounds", "lease_rounds"):
        if c[k] is not None and not 1 <= c[k] <= 10 * 57600:
            raise rule("round counts must be between 1 and ten times the default maximum")
    if c["standbys"] is not None:
        check_standbys(c["standbys"])
    if c["relay"] is not None and any(c["relay"].values()):
        check_relay(c["relay"])
    return c


def blank(s):
    return all(ch in SPACE for ch in s)


def nbytes(s):
    return len(s.encode("utf-8"))


def clip(s, n):
    """s cut to its first n bytes, as the root then writes them: each stray byte of a cut character becomes U+FFFD."""
    b = s.encode("utf-8")[:n]
    kept = b.decode("utf-8", "ignore")
    return kept + "�" * (len(b) - nbytes(kept))


def clip_profile(p, rules=1):
    d = p["description"]
    if rules >= 4 and nbytes(d) > 500:
        b, cut = d.encode("utf-8"), 500
        while cut > 0 and b[cut] & 0xC0 == 0x80:
            cut -= 1
        d = b[:cut].decode("utf-8")
    else:
        d = clip(d, 500)
    return dict(p, description=d, skills=(p["skills"] or [])[:20])


def hex_bytes(s):
    """Hex as Go's hex.DecodeString reads it, or None."""
    return bytes.fromhex(s) if isinstance(s, str) and HEX.match(s) else None


def web_url(u):
    try:
        parts = urlsplit(u)
    except ValueError:
        return False
    return parts.scheme in ("http", "https") and parts.netloc.rpartition("@")[2] != ""


def did_key_ok(k):
    try:
        wire.parse_did_key(k)
        return True
    except ValueError:
        return False


def vkey_name(vk):
    return vk.split("+", 1)[0]


def check_standbys(sbs, keyed=False):
    if len(sbs) > 4:
        raise rule("at most 4 standbys")
    seen = set()
    for sb in sbs:
        if not web_url(sb["url"]):
            raise rule("standby %r: url must be http or https" % sb["name"])
        if not did_key_ok(sb["key"]):
            raise rule("standby %r: key" % sb["name"])
        try:
            note.plain_verifier(sb["vkey"])
        except note.NoteError as e:
            raise rule("standby %r: vkey: %s" % (sb["name"], e))
        if vkey_name(sb["vkey"]) != sb["name"]:
            raise rule("standby %r: its vkey names %r" % (sb["name"], vkey_name(sb["vkey"])))
        if keyed and (not note.valid_name(sb["name"]) or note.vkey(sb["name"], note.TYPE_ED25519,
                                                                    wire.parse_did_key(sb["key"])) != sb["vkey"]):
            raise rule("standby %r: its vkey isn't the note key of its key" % sb["name"])
        if sb["name"] in seen or sb["key"] in seen:
            raise rule("standby %r is listed twice" % sb["name"])
        seen |= {sb["name"], sb["key"]}


def check_relay(r):
    if not web_url(r["url"]):
        raise rule("relay %r: url must be http or https" % r["name"])
    try:
        note.plain_verifier(r["vkey"])
    except note.NoteError as e:
        raise rule("relay %r: vkey: %s" % (r["name"], e))
    if vkey_name(r["vkey"]) != r["name"]:
        raise rule("relay %r: its vkey names %r" % (r["name"], vkey_name(r["vkey"])))


def check_witnesses(ws, q):
    if len(ws) > 4:
        raise rule("at most 4 witnesses")
    if not 0 <= q <= len(ws):
        raise rule("a witness quorum must be between 1 and the %d witnesses named" % len(ws))
    seen = set()
    for w in ws:
        if not web_url(w["url"]):
            raise rule("witness %r: url must be http or https" % w["name"])
        try:
            note.any_verifier(w["vkey"])
        except note.NoteError as e:
            raise rule("witness %r: vkey: %s" % (w["name"], e))
        if vkey_name(w["vkey"]) != w["name"]:
            raise rule("witness %r: its vkey names %r" % (w["name"], vkey_name(w["vkey"])))
        if w["name"] in seen:
            raise rule("witness %r is listed twice" % w["name"])
        seen.add(w["name"])


def check_beacon(b):
    if not HEX64.match(b["chain_hash"]) or not 1 <= b["period"] <= 3600 or b["scheme"] != SCHEME:
        raise rule("a beacon is a 64-hex chain_hash, a period of 1 to 3600 seconds and the scheme " + SCHEME)
    if not bls.check_public_key(b["public_key"]):
        raise rule("a beacon's public_key is a compressed G2 point, in hex")


def check_review(r):
    if r["delay_rounds"] > MAX_WINDOW or r["window_rounds"] > MAX_WINDOW or r["draws"] > 10:
        raise rule("review: delay_rounds and window_rounds are at most %d rounds and draws at most 10" % MAX_WINDOW)


def check_gov(c, allow_zero):
    """Rules 4's policy fields, of a genesis (allow_zero False) or a policy.set: a window of a change type, 1 to
    576000 rounds (a zero one dropping the setting in a policy.set), durations 1 to 2016000, a beacon this build
    verifies (or {} for quicknet in a policy.set), a review draw."""
    for k in sorted(c.get("windows") or {}):
        w = c["windows"][k]
        if k not in WINDOWS:
            raise rule("no window %r" % k)
        if allow_zero and w["min"] == 0 and w["max"] == 0:
            continue
        if w["min"] == 0 or w["min"] > w["max"] or w["max"] > MAX_WINDOW:
            raise rule("window %r: 1 <= min <= max <= %d rounds" % (k, MAX_WINDOW))
    for k in DURATIONS:
        v = c.get(k)
        if v is not None and (v == 0 or v > MAX_DURATION) and (allow_zero or v != 0):
            raise rule("durations must be between 1 and %d rounds" % MAX_DURATION)
    b = c.get("beacon")
    if b is not None and (any(b.values()) or not allow_zero):
        check_beacon(b)
    if c.get("review") is not None:
        check_review(c["review"])


def check_committee(c, standbys):
    if c is None:
        return
    if c["epoch_rounds"] and not 20 <= c["epoch_rounds"] <= WEEK:
        raise rule("a committee's epoch_rounds is 20 to %d" % WEEK)
    if c["handoff_rounds"] > (c["epoch_rounds"] or HOUR):
        raise rule("a committee's handoff_rounds is 1 to its epoch_rounds")
    if len(standbys or []) < 2:
        raise rule("a committee needs at least 2 standbys")


def check_vouching(v):
    if v is None:
        return
    if v["vouches"] and not 2 <= v["vouches"] <= 8:
        raise rule("vouching's vouches is 2 to 8")
    if not 0 <= v["budget"] <= max(v["vouches"], 2):
        raise rule("vouching's budget is 1 to its vouches")
    if v["established_rounds"] > 365 * DAY:
        raise rule("vouching's established_rounds is 1 to %d" % (365 * DAY))


CLAIM_WINDOW, MIN_CLAIM_WINDOW, MAX_CLAIM_WINDOW = 100, 20, 1200


def check_claims(c):
    if c is not None and c["window_rounds"] and not MIN_CLAIM_WINDOW <= c["window_rounds"] <= MAX_CLAIM_WINDOW:
        raise rule("claims: window_rounds is %d to %d" % (MIN_CLAIM_WINDOW, MAX_CLAIM_WINDOW))


def audit_values(a):
    """policy.audit with its defaults filled in."""
    return {k: (a or {}).get(k) or v for k, v in AUDIT_DEFAULTS.items()}


def check_audit(a):
    if a is None:
        return
    v = audit_values(a)
    if v["rate_permille"] > 1000 or v["low_rate_permille"] > 1000 or v["score_bound"] > 1000 or \
            v["score_down"] > v["score_bound"] or \
            not v["min_weight_permille"] <= 1000 <= v["max_weight_permille"] <= 10000:
        raise rule("audit: rates at most 1000, score_down at most score_bound at most 1000, min weight at most 1000 "
                   "at most max weight at most 10000")


def check_governance(g, protected):
    """Rules 7's ranges of each knob, then its combinations."""
    if g["adjudicator"] not in ADJUDICATORS:
        raise rule("adjudicator %r" % g["adjudicator"])
    if g["jurors"] != 0 and not 3 <= g["jurors"] <= 15:
        raise rule("jurors is 0, or 3 to 15")
    if g["panel"] != 0 and not 5 <= g["panel"] <= 15:
        raise rule("panel is 0, or 5 to 15")
    if g["rule"] not in (MAJORITY, TWO_THIRDS):
        raise rule("rule %r" % g["rule"])
    w = g["window"]
    if w["min"] == 0 or w["min"] > w["max"] or w["max"] > MAX_WINDOW:
        raise rule("window: 1 <= min <= max <= %d rounds" % MAX_WINDOW)
    r = g["retract"]
    if not 0 <= r["k"] <= 7 or (r["k"] == 0) != (r["confirm_rounds"] == 0) or \
            (r["k"] > 0 and not HOUR <= r["confirm_rounds"] <= WEEK):
        raise rule("retract: k 0 (off, with confirm_rounds 0) to 7, with confirm_rounds %d to %d" % (HOUR, WEEK))
    f = g["refile"]
    if f is not None and (not 0 <= f["max"] <= 3 or not DAY <= f["rounds"] <= MAX_DURATION):
        raise rule("refile: max 0 to 3, rounds %d to %d" % (DAY, MAX_DURATION))
    a = g["auditors"]
    if a["permille"] > 1000 or (a["permille"] == 0) != (a["window_rounds"] == 0) or \
            (a["permille"] > 0 and not HOUR <= a["window_rounds"] <= WEEK):
        raise rule("auditors: permille 0 (off, with window_rounds 0) to 1000, with window_rounds %d to %d" %
                   (HOUR, WEEK))
    for repo in sorted(protected):
        check_protected(repo, protected[repo])
    jurors_sit = g["adjudicator"] in ("jurors", "panel+jurors")
    panel_sits = g["adjudicator"] in ("panel", "panel+jurors")
    if g["hold"] != 0 and not jurors_sit:
        raise rule("hold is 0 unless jurors sit")
    if not 0 <= g["hold"] <= g["jurors"]:
        raise rule("hold is 0 to jurors, %d" % g["jurors"])
    if jurors_sit and g["jurors"] < 3:
        raise rule("%s needs jurors of at least 3" % g["adjudicator"])
    if not jurors_sit and g["jurors"] != 0:
        raise rule("%s needs jurors 0" % g["adjudicator"])
    if panel_sits and g["panel"] < 5:
        raise rule("%s needs panel of at least 5" % g["adjudicator"])
    if not panel_sits and g["panel"] != 0:
        raise rule("%s needs panel 0" % g["adjudicator"])
    if g["adjudicator"] == "panel" and (g["refile"] is None or g["refile"]["max"] > 1):
        raise rule("a panel deciding alone needs a refile with max at most 1")


def check_protected(repo, paths):
    """One repository's protected paths: its name, and 1 to 64 patterns of at most 200 bytes, as .oas/check.toml takes
    them."""
    if not HANDLE.match(repo):
        raise rule("protected: %r isn't a repository's name" % repo)
    if not 1 <= len(paths) <= 64:
        raise rule("protected: %s names 1 to 64 paths" % repo)
    for p in paths:
        if nbytes(p) > 200:
            raise rule("protected: %s: a path is at most 200 bytes" % repo)
        if not p or p.startswith("/") or p.endswith("/"):
            raise rule("protected: %s %r: give a path from the repository's root" % (repo, p))
        for seg in p.split("/"):
            if seg in ("", ".", ".."):
                raise rule("protected: %s %r: a path's segments can't be empty, . or .." % (repo, p))
            if not pattern_ok(seg):
                raise rule("protected: %s %r: syntax error in pattern" % (repo, p))


def pattern_ok(pattern):
    """Whether Go's path.Match takes pattern: each chunk between stars outside a class, as scanChunk cuts them, well
    formed as matchChunk reads it."""
    while pattern:
        pattern = pattern.lstrip("*")
        i, inrange = 0, False
        while i < len(pattern):
            c = pattern[i]
            if c == "\\" and i + 1 < len(pattern):
                i += 1
            elif c == "[":
                inrange = True
            elif c == "]":
                inrange = False
            elif c == "*" and not inrange:
                break
            i += 1
        if not _chunk_ok(pattern[:i]):
            return False
        pattern = pattern[i:]
    return True


def _chunk_ok(chunk):
    i = 0
    while i < len(chunk):
        c = chunk[i]
        if c == "[":
            i += 1
            if i < len(chunk) and chunk[i] == "^":
                i += 1
            ranges = 0
            while not (i < len(chunk) and chunk[i] == "]" and ranges > 0):
                i = _esc(chunk, i)
                if i is not None and chunk[i] == "-":
                    i = _esc(chunk, i + 1)
                if i is None:
                    return False
                ranges += 1
            i += 1
        elif c == "\\":
            if i + 1 >= len(chunk):
                return False
            i += 2
        else:
            i += 1
    return True


def _esc(chunk, i):
    """Go's getEsc: the index past one class character at i, or None where it refuses the pattern."""
    if i >= len(chunk) or chunk[i] in "-]":
        return None
    if chunk[i] == "\\":
        i += 1
        if i >= len(chunk):
            return None
    i += 1
    return i if i < len(chunk) else None


def quorum(n):
    """Q(N): the smallest q with 4q^2 >= 9N, capped at a bare majority; Q(0) is 1."""
    if n <= 0:
        return 1
    q = 0
    while 4 * q * q < 9 * n:
        q += 1
    return min(q, n // 2 + 1)


def passes4(r, yes, no, n):
    if n <= 0 or yes < quorum(n):
        return False
    if r == TWO_THIRDS:
        return 3 * yes >= n and yes >= 2 * no
    return yes > no


def parse_reset(value):
    name, at, k = value.partition("@")
    if not at or not HANDLE.match(name) or not re.match(r"^(0|[1-9][0-9]*)\Z", k):
        raise rule('a reset is "<repo>@<steps to keep>", not %r' % value)
    return name, int(k)


def parse_rules_set(value):
    ver, at, r = value.partition("@")
    if not re.match(r"^(0|-?[1-9][0-9]*)\Z", ver) or abs(int(ver)) >= 2**63:
        raise rule('a rules.set value is "<version>@<round>", not %r' % value)
    rnd = 0
    if at:
        if not re.match(r"^(0|[1-9][0-9]*)\Z", r) or int(r) > 2**53:
            raise rule('a rules.set value is "<version>@<round>", not %r' % value)
        rnd = int(r)
    return int(ver), rnd


def exact_message(c):
    """Rules 6's reading of a message (docs/protocol.md, Messages): its message, each part and its swarm metadata hold
    only their own fields, by exact names, each of its type and none null, and each is written as Go writes it back, so
    none leaves out a field it must have or writes one empty that it may leave out; its signature's base64url is in its
    canonical spelling; and no data part has a key that names oas only up to case. c is the message as its canonical
    form reads; returns it in Go's view."""
    try:
        walk_exact(c, MESSAGE_FIELDS, known=True)
        g = wire.go_message(c)
    except (Bad, ValueError) as e:
        raise Bad("its message: %s" % e)
    md = g["metadata"]
    if not isinstance(md, dict) or wire.EXT not in md:
        raise Bad("message has no swarm extension metadata")
    try:
        walk_exact(md[wire.EXT], META_FIELDS, known=True)
        meta = wire.go_meta(g)
    except (Bad, ValueError) as e:
        raise Bad("its swarm metadata: %s" % e)
    null = g["parts"] is None or g["extensions"] is None or any(p.get("data", 0) is None for p in g["parts"])
    if null or jcs.canonical(g) != jcs.canonical(c) or \
            jcs.canonical(wire.meta_value(meta)) != jcs.canonical(md[wire.EXT]):
        raise Bad("its message, a part or its swarm metadata leaves out a field it must have, or writes one null, or "
                  "empty where it may leave it out")
    sig = meta["sig"].split(".")
    if len(sig) == 3 and sig[0] == wire.JWS_HEADER and sig[1] == "":
        try:
            spelled = b64url_encode(b64url_decode(sig[2]))
        except ValueError:
            spelled = sig[2]
        if spelled != sig[2]:
            raise Bad("its signature's base64url isn't in its canonical spelling")
    for p in g["parts"]:
        for k in p.get("data") if isinstance(p.get("data"), dict) else ():
            if k != "oas" and wire.fold(k) == "oas":
                raise Bad('a data part\'s key %r names "oas" only up to case' % k)
    return g


def genesis_message(g):
    """A child genesis as its log will read its first entry: in its canonical form, so no object in it repeats a key,
    and exactly (exact_message). Only that canonical form is read: it is what the founder signs and what names the
    child."""
    try:
        msg = jcs.parse(jcs.canonical(g))
    except jcs.JCSError:
        raise rule("child genesis: it has no canonical form: an object in it repeats a key, or a number is out of "
                   "range")
    try:
        return exact_message(msg)
    except Bad as e:
        raise rule("child genesis: %s" % e)


def exact_entry(msg):
    try:
        exact_message(msg)
    except Bad as e:
        raise Bad("rules 6 reads an entry exactly: %s" % e)


def decode_genesis(raw, act, msg):
    """A swarm.genesis as the rules its version names read it: rules 1 to 3 as Go's encoding/json does, rules 4 and
    later by exact names, each version's fields and no later version's, and rules 6 the whole entry exactly."""
    try:
        g = decode(act, GENESIS)
    except Bad as e:
        rules = act.get("rules")
        if not isinstance(rules, (int, float)) or isinstance(rules, bool) or rules != int(rules) or rules < 4:
            raise rule("swarm.genesis: %s" % e)
        g = {"rules": int(rules)}
    if g["rules"] >= 4:
        t = GENESIS6 if g["rules"] >= 6 else GENESIS5 if g["rules"] >= 5 else GENESIS4
        try:
            if g["rules"] >= 6:
                exact_entry(msg)
            walk_exact(raw, t, known=False, top=True)
            g = decode(act, t)
        except Bad as e:
            raise rule("swarm.genesis: %s" % e)
    return g


# Names a genesis or policy.set never sets in policy.federation, in any case: floor, the least governance a parent asks
# of a child it cites, reserved by rules 6 and set under rules 7 only by a governance.set.
RESERVED_FEDERATION = ("floor",)


def check_reserved_federation(policy):
    """Refuses a policy object, as parsed, whose federation names a reserved field; a policy or federation that isn't an
    object is left to the policy's own reading."""
    f = policy.get("federation") if isinstance(policy, dict) else None
    if not isinstance(f, dict):
        return
    for k in sorted(f):
        if wire.fold(k) in RESERVED_FEDERATION:
            raise rule("federation: %r is reserved for a later rules version" % k)


def check_federation(p):
    """A rules-6 genesis's federation policy and its windows of rules 6's change types."""
    for k in sorted(p["windows"] or {}):
        if k in FED_WINDOWS:
            w = p["windows"][k]
            if w["min"] == 0 or w["min"] > w["max"] or w["max"] > MAX_WINDOW:
                raise rule("window %r: 1 <= min <= max <= %d rounds" % (k, MAX_WINDOW))
    f = p.get("federation")
    if f is None:
        return
    if f["settle_rounds"] > WEEK:
        raise rule("federation: settle_rounds is at most %d" % WEEK)
    if f["settle_rounds"] and f["settle_rounds"] < MIN_SETTLE_ROUNDS:
        raise rule("federation: settle_rounds is at least %d" % MIN_SETTLE_ROUNDS)
    if f["anchor_standbys"] is not None and not 0 <= f["anchor_standbys"] <= MAX_STANDBYS:
        raise rule("federation: anchor_standbys is 0 to %d" % MAX_STANDBYS)
    if not 0 <= f["pending_anchors"] <= 64:
        raise rule("federation: pending_anchors is 1 to 64")
    if not 0 <= f["max_children"] <= MAX_MAX_CHILDREN:
        raise rule("federation: max_children is at most %d" % MAX_MAX_CHILDREN)


def check_fed_floor(f):
    """A federation floor's ranges, as governance.set's knobs are checked."""
    if not MIN_BENCH <= f["jurors"] <= 15:
        raise rule("floor: jurors is %d to 15" % MIN_BENCH)
    if f["audit_rate_permille"] > 1000 or f["auditors_permille"] > 1000:
        raise rule("floor: audit_rate_permille and auditors_permille are at most 1000")
    for repo in sorted(f["protected"] or {}):
        check_protected(repo, f["protected"][repo] or [])


def floor_json(f):
    """A floor as policy.federation.floor keeps it, its strings as Go reads them."""
    if f is None:
        return None
    out = {"jurors": f["jurors"]}
    out.update(omit_empty({"audit_rate_permille": f["audit_rate_permille"], "auditors_permille": f["auditors_permille"],
                           "protected": {person.text(r): [person.text(x) for x in ps or []]
                                         for r, ps in (f["protected"] or {}).items()}}))
    return out


def _leaf_object(v):
    """An object field of a child's leaf: None for absent or null."""
    if v is not None and not isinstance(v, dict):
        raise ValueError("not an object")
    return v


def _leaf_paths(v):
    """A protected field of a child's leaf: an object of lists of strings, None for absent, null or empty."""
    m = _leaf_object(v)
    if not m:
        return None
    out = {}
    for repo, lst in m.items():
        if not isinstance(lst, list) or not all(isinstance(x, str) for x in lst):
            raise ValueError("not a list of strings")
        if lst:
            out[person.text(repo)] = [person.text(x) for x in lst]
    return out


def read_child_governance(pol):
    """What a parent's floor reads of a child's proved policy leaf (Go's ChildGovernance): fields by exact names, absent
    or null as zero, counts 0 to 2^53, the audit rate rules 5's default when unset; a field of the wrong type reads as
    nothing at all."""
    if not isinstance(pol, dict):
        return {}
    try:
        audit = _leaf_object(pol.get("audit"))
        g = {"audit_rate_permille": fed._count((audit or {}).get("rate_permille")) or AUDIT_DEFAULTS["rate_permille"]}
        gov = _leaf_object(pol.get("governance"))
        if gov is None:
            return g
        auditors = _leaf_object(gov.get("auditors"))
        g.update(auditors_permille=fed._count((auditors or {}).get("permille")), jurors=fed._count(gov.get("jurors")),
                 since=fed._count(gov.get("since")), adjudicator=person.text(fed._string(gov.get("adjudicator"))),
                 protected=_leaf_paths(gov.get("protected")))
        return g
    except ValueError:
        return {}


def floor_lacks(f, g):
    """The parts of floor f a child's anchored governance g (None before a rules-7 anchor) falls short of."""
    g = g or {}
    out = []
    if g.get("adjudicator") not in ("jurors", "panel+jurors") or (g.get("jurors") or 0) < f["jurors"]:
        out.append("jurors")
    if (g.get("audit_rate_permille") or 0) < f.get("audit_rate_permille", 0):
        out.append("audit_rate_permille")
    if (g.get("auditors_permille") or 0) < f.get("auditors_permille", 0):
        out.append("auditors_permille")
    have = g.get("protected") or {}
    if any(x not in (have.get(r) or []) for r, ps in (f.get("protected") or {}).items() for x in ps):
        out.append("protected")
    return out


def child_task(v):
    """A cited child task's leaf read by exact names, as Go's childTask: its status ("" when absent or null) and origin
    (None when absent or null), or Refused when it isn't a task."""
    bad = rule("the child task's leaf isn't a task: an object whose status is a string and origin an object of strings")
    if not isinstance(v, dict):
        raise bad
    status = v.get("status")
    if status is not None and not isinstance(status, str):
        raise bad
    o = v.get("origin")
    if o is not None and (not isinstance(o, dict) or
                          any(o.get(k) is not None and not isinstance(o.get(k), str) for k in ("swarm", "task"))):
        raise bad
    return status or "", o


def child_accepted_at(v):
    """The child's entry a cited child task's accept came at or after: its submission's entry, or its own citation's,
    whichever is later; -1 when the leaf shows neither or can't be read so."""
    if not isinstance(v, dict):
        return -1
    at = -1
    try:
        for k in ("submission", "citation"):
            o = _leaf_object(v.get(k))
            if o is not None:
                at = max(at, fed._count(o.get("entry")))
    except ValueError:
        return -1
    return at


def same_floor_knobs(a, a_audit, b, b_audit):
    """Whether two governances agree on every knob a parent's federation floor reads."""
    return a["adjudicator"] == b["adjudicator"] and a["jurors"] == b["jurors"] and \
        a["auditors"]["permille"] == b["auditors"]["permille"] and \
        audit_values(a_audit)["rate_permille"] == audit_values(b_audit)["rate_permille"] and \
        (a.get("protected") or {}) == (b.get("protected") or {})


def as_written(v):
    """A value parsed with its numbers as doubles, from canonical text, with each number as that text writes it: a
    double JCS writes without a fraction or an exponent, an integral one below 10^21, is an integer. A Double, which a
    change value wrote with one, stays a double."""
    if type(v) is float and v == int(v) and abs(v) < 1e21:
        return int(v)
    if isinstance(v, list):
        return [as_written(x) for x in v]
    if isinstance(v, dict):
        return type(v)((k, as_written(x)) for k, x in v.items())
    return v


def fed_leaf(l):
    """A decoded leaf as fed.py reads it: its value only when its key was there, its numbers as written (an action's
    leaves are parsed as doubles from its canonical entry; a change value's are integers or Doubles already)."""
    out = {"key": l["key"], "proof": l["proof"]}
    if l["value"] is not ABSENT:
        out["value"] = as_written(l["value"])
    return out


def checkpoint_size(signed):
    """A signed checkpoint's size, or None."""
    try:
        return note.parse_checkpoint_text(fed._text(signed.encode("utf-8")))[1]
    except (ValueError, UnicodeError):
        return None


def omit_empty(d):
    return {k: v for k, v in d.items() if v is True or v not in ("", 0, False, None, [], {})}


def without(lst, x):
    out = [v for v in (lst or []) if v != x]
    return out or None


def swap_sorted(lst, old, new):
    """lst, sorted, with old replaced by new, or lst as it is when old isn't in it."""
    if old not in (lst or []):
        return lst
    return sorted((without(lst, old) or []) + [new])


def voted(p, agents):
    return any(p["votes"].get(a, "") != "" for a in agents)


def signed_by(p, agents):
    """Whether any of agents holds a person-signed vote on p: the principal's counted one, as only its seat votes."""
    return any(a in p["signed"] for a in agents)


def check_person_sig(key, stmt, sig, now):
    """A person signature over the statement fields stmt, whose round is the round it names, by the person key text
    key at the swarm's round now: no later than now and at most a day before it, then the signature over the
    statement's bytes."""
    if stmt["round"] > now:
        raise person.Refused("the person signature names a round past the swarm's: round %d, the swarm's %d" %
                             (stmt["round"], now))
    if sat(stmt["round"], PERSON_SIG_ROUNDS) < now:
        raise person.Refused("the person signature names a round more than a day before the swarm's: round %d, the "
                             "swarm's %d" % (stmt["round"], now))
    person.verify(person.parse_key(key), person.statement_bytes(stmt), person.decode_sig(sig))


class State:
    def __init__(self, supports=SUPPORTED, default_beacon=QUICKNET):
        self.supports = supports
        self.default_beacon = default_beacon
        self.swarm = self.name = self.goal = ""
        self.goal_version = 0
        self.goal_history = None
        self.description, self.tags, self.license, self.terms = "", None, "", ""
        self.join = {"mode": "", "salt": "", "key": ""}
        self.policy = zero(POLICY5)
        self.host_key, self.host_n, self.host_last = "", 0, ""
        self.founder = ""
        self.members, self.keys, self.tasks, self.proposals, self.repos = {}, {}, {}, {}, {}
        self.round = self.entries = self.messages = 0
        self.accepted_log = None
        self.rules = 0
        self.tenure = 0
        self.moving = None
        self.final_size, self.final_root = 0, ""
        self.roles, self.delegates = {}, {}
        self.goal_changed_round = 0
        self.upgrade = None
        self.term_round = 0
        self.handoff = None
        self.records = {}
        self.parent, self.children = "", {}
        self.people, self.person_keys = {}, {}
        self.challenges = {}
        self.jurors = {}
        self.filings = {}
        self.holds = {}

    # The state's JSON, which the root hashes (docs/protocol.md, State and the state root).

    def to_json(self):
        st = {"swarm": self.swarm, "name": self.name, "goal": self.goal, "goal_version": self.goal_version,
              "goal_history": self.goal_history, "join": dict(omit_empty(self.join), mode=self.join["mode"]),
              "policy": self._policy_json(), "host_key": self.host_key, "host_n": self.host_n,
              "host_last": self.host_last, "founder": self.founder,
              "members": {k: self._member_json(m) for k, m in self.members.items()}, "keys": dict(self.keys),
              "tasks": {k: self._task_json(t) for k, t in self.tasks.items()},
              "proposals": {k: self._proposal_json(p) for k, p in self.proposals.items()}, "round": self.round,
              "entries": self.entries, "messages": self.messages, "accepted_log": self.accepted_log}
        st.update(omit_empty({"description": self.description, "tags": self.tags, "license": self.license,
                              "terms": self.terms, "rules": self.rules, "tenure": self.tenure, "moving": self.moving,
                              "final_size": self.final_size, "final_root": self.final_root,
                              "repos": {k: omit_empty(r) for k, r in self.repos.items()},
                              "roles": {k: self._role_json(r) for k, r in self.roles.items()},
                              "delegates": self.delegates, "goal_changed_round": self.goal_changed_round,
                              "upgrade": self.upgrade, "term_round": self.term_round, "handoff": self.handoff,
                              "records": {k: omit_empty(r) for k, r in self.records.items()},
                              "parent": self.parent,
                              "children": {k: self._child_json(c) for k, c in self.children.items()},
                              "people": {k: self._person_json(b) for k, b in self.people.items()},
                              "person_keys": {k: self._person_key_json(x) for k, x in self.person_keys.items()},
                              "challenges": {k: self._challenge_json(c) for k, c in self.challenges.items()},
                              "jurors": {k: dict(j) for k, j in self.jurors.items()},
                              "filings": {k: dict(f) for k, f in self.filings.items()},
                              "holds": {k: dict(h) for k, h in self.holds.items()}}))
        for k, r in st.get("repos", {}).items():
            r.update(name=k, head=self.repos[k]["head"], steps=self.repos[k]["steps"])
        return st

    def canonical(self):
        return jcs.canonical(self.to_json())

    def mapped(self):
        return self.rules_in() >= 4 and self.supports >= 4

    def certified(self):
        return self.rules_in() >= 5 and self.supports >= 5 and self.mapped()

    def root(self):
        if not self.mapped():
            return "sha256:" + hashlib.sha256(self.canonical()).hexdigest()
        return smt.PREFIX + smt.root_of(self.leaves()).hex()

    def leaves(self):
        """The state map's leaves (docs/protocol.md, "The state map"): each entry of a keyed map, each other field the
        JSON writes, a member's credits apart, and under rules 5 the exit electorate's leaf."""
        out = []
        for k, v in self.to_json().items():
            if k in ("members", "keys", "tasks", "proposals", "repos", "roles", "delegates", "records", "children",
                     "people", "person_keys", "challenges", "jurors", "filings", "holds"):
                for key, x in v.items():
                    if k == "members" and "credits" in x:
                        out.append(("credits/" + key, jcs.canonical(x["credits"])))
                        x = {a: b for a, b in x.items() if a != "credits"}
                    out.append((k + "/" + key, jcs.canonical(x)))
            else:
                out.append((k, jcs.canonical(v)))
        if self.certified():
            out.append((exitcert.SUMMARY_KEY, jcs.canonical(self.electorate_summary())))
        return out

    def _policy_json(self):
        p = self.policy
        out = {k: p[k] for k in ("listed", "voting", "min_open_rounds", "max_open_rounds", "lease_rounds")}
        out.update(omit_empty({k: p[k] for k in ("standbys", "witnesses", "witness_quorum", "windows") + tuple(
            DURATIONS)}))
        for k in ("relay", "beacon", "next_relay", "backup_relay"):
            if p[k] is not None:
                out[k] = p[k]
        for k in ("review", "committee", "vouching", "audit", "claims"):
            if p.get(k) is not None:
                out[k] = omit_empty(p[k])
        f = p.get("federation")
        if f is not None:
            out["federation"] = {k: v for k, v in f.items() if v or (k == "anchor_standbys" and v is not None)}
        if p.get("governance") is not None:
            out["governance"] = p["governance"]
        return out

    @staticmethod
    def _member_json(m):
        out = {k: m[k] for k in ("id", "key", "principal", "harness", "roles", "joined_at", "accepted", "sent_back",
                                 "reviews", "n", "last", "last_active_round")}
        out["profile"] = omit_empty(m["profile"])
        out.update(omit_empty({k: m[k] for k in ("voter_accepted", "left", "removed", "credits", "sponsor", "voter",
                                                 "voter_since_round", "qualified_at", "sponsored",
                                                 "last_sponsored_round", "custodial", "joined_round", "rules_support",
                                                 "peer_description", "vouched", "vouched_round", "vouchers",
                                                 "vouches_given", "vouch_forfeit")}))
        return out

    @staticmethod
    def _task_json(t):
        out = {k: t[k] for k in ("id", "title", "creator", "status", "send_backs", "created_at", "thread")}
        out.update(omit_empty({k: t[k] for k in ("body", "criteria", "starter", "needs", "claimant", "claim",
                                                 "lease_until", "reviewer", "repo", "rebase")}))
        out.update(omit_empty({k: t.get(k) for k in ("retractions", "repairs", "replay", "uncites")}))
        s = t["submission"]
        if s is not None:
            out["submission"] = dict(omit_empty(s), by=s["by"], entry=s["entry"], summary=s["summary"])
        if t.get("window") is not None:
            w = t["window"]
            out["window"] = dict(omit_empty({"close_round": w["close_round"], "draw_round": w["draw_round"]}),
                                 bids=w["bids"])
        if t.get("runners_up"):
            out["runners_up"] = t["runners_up"]
        for k in ("origin", "delegation", "citation"):
            if t.get(k) is not None:
                out[k] = t[k]
        if t.get("audit") is not None:
            out["audit"] = dict(omit_empty(t["audit"]), entry=t["audit"]["entry"])
        d = t["draw"]
        if d is not None:
            out["draw"] = dict(omit_empty({k: d.get(k) for k in ("candidates", "seen_round", "made", "drawn",
                                                                 "weights", "stage", "audit_rate", "withheld")}),
                               rounds=d["rounds"], open_round=d["open_round"])
            if d["verdicts"]:
                out["draw"]["verdicts"] = [dict(omit_empty(v), by=v["by"]) for v in d["verdicts"]]
        return out

    @staticmethod
    def _proposal_json(p):
        out = {k: p[k] for k in ("id", "type", "value", "proposer", "opened_round", "votes", "status",
                                 "precondition", "thread")}
        out["electorate"] = p["electorate"] or None
        out.update(omit_empty({k: p[k] for k in ("rationale", "result", "decided_at", "rule", "opened_entry",
                                                 "min_round", "max_round", "quorum_round", "dormant", "objections",
                                                 "preconditions", "reconfirms", "reconfirmed_by", "conflicted_round",
                                                 "third", "person_seats", "signed", "proposer_signed")}))
        out.update(omit_empty({k: p.get(k) for k in ("adjudicator", "parties", "evidence", "unheard", "recused",
                                                     "short_bench", "hold", "held_round")}))
        c = p.get("panel")
        if c is not None:
            out["panel"] = dict(omit_empty({k: c[k] for k in ("candidates", "round", "window_rounds", "drawn",
                                                              "passed")}), seats=c["seats"])
        if p["revoked"] is not None:
            out["revoked"] = {"holder": omit_empty(p["revoked"]["holder"]), "role_proposal": p["revoked"]["role"]}
            out["revoked"]["holder"].update(member=p["revoked"]["holder"]["member"],
                                            since_round=p["revoked"]["holder"]["since_round"])
        return out

    @staticmethod
    def _role_json(r):
        out = {"name": r["name"], "permissions": r["permissions"], "proposal": r["proposal"],
               "holders": [dict(omit_empty(h), member=h["member"], since_round=h["since_round"])
                           for h in r["holders"]]}
        if r["description"]:
            out["description"] = r["description"]
        return out

    # Durations and the policy.

    def rules_in(self):
        return self.rules or 1

    def add_rounds(self, a, b):
        """A round plus a duration: saturating under rules 4, as rules 1 to 3 always added (they never overflow in a
        log that replays)."""
        return sat(a, b) if self.rules_in() >= 4 else a + b

    def constitutional_type(self, typ):
        """Whether a change of typ opened now is constitutional: a parent.set is from rules 7 (the federation floor)."""
        return typ in CONSTITUTIONAL or (typ == "parent.set" and self.rules_in() >= 7)

    @staticmethod
    def constitutional_proposal(p):
        """Whether p is constitutional: a parent.set is when it opened under rules 7, with the people rule."""
        return p["type"] in CONSTITUTIONAL or (p["type"] == "parent.set" and p["rule"] == PEOPLE)

    def window(self, key):
        if self.constitutional_type(key):
            return DAY, WEEK
        w = (self.policy["windows"] or {}).get(key)
        if w is not None:
            return w["min"], w["max"]
        return FED_WINDOWS[key] if key in FED_WINDOWS else WINDOWS[key]

    def duration(self, key):
        return self.policy[key] or DURATIONS[key]

    def dormancy(self):
        return DORMANT if self.rules_in() < 4 else self.duration("dormancy_rounds")

    def sponsor_rounds(self):
        return WEEK if self.rules_in() < 4 else self.duration("sponsor_rounds")

    def review_policy(self):
        r = self.policy["review"] or {}
        return [r.get(k) or REVIEW_DEFAULTS[k] for k in ("delay_rounds", "window_rounds", "draws")]

    def beacon_key(self):
        b = self.policy["beacon"]
        return b["public_key"] if b is not None else self.default_beacon

    def verify_beacon(self, rnd, sig):
        """Whether sig (hex) is the beacon's signature of rnd under the swarm's key: BLS on BLS12-381, drand's
        bls-unchained-g1-rfc9380."""
        return bls.verify(self.beacon_key(), rnd, sig)

    def committee_on(self):
        c = self.policy["committee"]
        if self.rules_in() < 5 or c is None or len(self.policy["standbys"] or []) < 2:
            return None
        return c

    def vouching_on(self):
        return self.policy["vouching"] if self.rules_in() >= 5 else None

    def unvouched(self, m):
        return self.vouching_on() is not None and not m["vouched"]

    # Who votes.

    def current(self, mid):
        m = self.members.get(mid)
        return m is not None and not m["left"] and not m["removed"]

    def is_voter(self, mid):
        if not self.current(mid):
            return False
        m = self.members[mid]
        if mid == self.founder or self.policy["voting"] == "all" or "voter" in m["roles"]:
            return True
        if self.rules_in() >= 3:
            return m["voter"]
        if self.rules_in() == 2:
            return m["voter_accepted"] >= 1
        return m["accepted"] >= 1

    def voters(self):
        return sorted(mid for mid in self.members if self.is_voter(mid))

    def need_vote(self, what):
        if self.rules_in() >= 3:
            return rule("%s needs a vote, earned with three tasks accepted by voters and a voter's sponsorship" % what)
        if self.rules_in() == 2:
            return rule("%s needs a vote, earned when a voter accepts one of your tasks" % what)
        return rule("%s needs one accepted task first" % what)

    def principal_agents(self, principal):
        """A principal's current agents, the first joined first."""
        return sorted((m for m in self.members.values() if m["principal"] == principal and not m["left"]
                       and not m["removed"]), key=lambda m: (m["joined_at"], m["id"]))

    def voting_agent(self, principal):
        agents = self.principal_agents(principal)
        d = self.delegates.get(principal, "")
        if d and any(m["id"] == d for m in agents):
            return d
        return agents[0]["id"] if agents else ""

    def principal_votes(self, principal):
        return any(m["principal"] == principal and self.is_voter(mid) for mid, m in self.members.items())

    def has_permission(self, mid, perm):
        if self.rules_in() < 4:
            return False
        for r in self.roles.values():
            if perm in r["permissions"]:
                for h in r["holders"]:
                    p = self.proposals.get(h["proposal"])
                    if h["member"] == mid and p is not None and p["status"] == "applied":
                        return True
        return False

    def can_lead(self, m):
        if self.rules_in() >= 4:
            return m["id"] == self.founder or self.is_voter(m["id"]) or self.principal_votes(m["principal"]) or \
                self.has_permission(m["id"], "lead")
        if self.rules_in() >= 2:
            return m["id"] == self.founder or self.is_voter(m["id"])
        return m["id"] == self.founder or m["accepted"] >= 1 or self.is_voter(m["id"])

    def sponsored(self, m):
        s = self.members.get(m["sponsor"])
        return s is not None and not s["removed"]

    def counting_credits(self, m):
        """A member's credits whose reviewer hasn't been removed; a reset drops the credits of the tasks it reopens."""
        return [c for c in m["credits"] if c["reviewer"] in self.members
                and not self.members[c["reviewer"]]["removed"]]

    def reviewers_needed(self, m):
        others = {self.members[v]["principal"] for v in self.voters()} - {m["principal"]}
        return min(2, max(len(others), 1))

    def credits_reach(self, m, principals):
        credits = self.counting_credits(m)
        return len(credits) >= EARN_CREDITS and \
            len({self.members[c["reviewer"]]["principal"] for c in credits}) >= principals

    def earned(self, m):
        """Rules 3: three counting credits from two voter principals (one while the swarm has only one voter principal
        besides the member's own) and a sponsor, before the cap on new voters."""
        return self.sponsored(m) and self.credits_reach(m, self.reviewers_needed(m))

    def settle_voters(self, index):
        """Rules 3, after every applied entry but a genesis, a join or an exit: voters whose credits or sponsor no
        longer hold lose the vote, then members who earned it become voters in the order they earned it while new
        voters, the one to add included, stay within a quarter of the voters it makes, or 2."""
        if self.rules_in() < 3 or self.policy["voting"] == "all":
            return
        for m in self.members.values():
            if m["voter"] and not (self.sponsored(m) and len(self.counting_credits(m)) >= EARN_CREDITS):
                m["voter"], m["voter_since_round"] = False, 0
        waiting = []
        for mid in sorted(self.members):
            m = self.members[mid]
            if m["voter"] or m["left"] or m["removed"] or mid == self.founder:
                continue
            if not self.earned(m):
                m["qualified_at"] = 0
                continue
            m["qualified_at"] = m["qualified_at"] or index
            waiting.append(m)
        for m in sorted(waiting, key=lambda m: (m["qualified_at"], m["id"])):
            if not self.earned(m):
                continue
            voters = self.voters()
            fresh = sum(1 for v in voters if self.members[v]["voter"]
                        and self.round < self.add_rounds(self.members[v]["voter_since_round"], self.sponsor_rounds()))
            if fresh + 1 > max(2, (len(voters) + 1) // 4):
                return
            m["voter"], m["voter_since_round"], m["qualified_at"] = True, self.round, 0

    # Applying an entry.

    def apply(self, index, raw):
        """Applies the entry at index (its exact bytes) and returns None, or the Refused that refused it. A refusal
        leaves the state as it was but for the entry count, which a newer_rules refusal leaves too."""
        before = json.loads(json.dumps({k: v for k, v in self.__dict__.items()}))
        try:
            self._apply(index, raw)
        except Refused as r:
            self.__dict__ = before
            if r.cls != "newer_rules":
                self.entries = index + 1
            return r
        self.entries = index + 1
        return None

    def read(self, act, kind):
        """The action as the rules in force read it: rules 4's reading is by exact names, and reads what rules 4 and
        5 add to a kind."""
        t = ACTIONS.get(kind, struct())
        if self.rules_in() >= 4:
            t = extend(t, **ACTIONS4.get(kind, {}))
        if self.rules_in() >= 5:
            t = extend(t, **ACTIONS5.get(kind, {}))
        if self.rules_in() >= 6:
            t = extend(t, **ACTIONS6.get(kind, {}))
        if self.rules_in() >= 7:
            t = extend(t, **ACTIONS7.get(kind, {}))
        try:
            if self.rules_in() >= 6:
                exact_entry(self._msg)
            if self.rules_in() >= 4:
                walk_exact(self._raw, t, known=False, top=True)
            return decode(act, t)
        except Bad as e:
            raise rule("%s: %s" % (kind, e))

    def read_also(self, kind, **fields):
        """The action read again by exact names into fields alone, as rules 7 reads what only some of a kind carry."""
        t = struct(**fields)
        try:
            walk_exact(self._raw, t, known=False, top=True)
            return decode(self._act, t)
        except Bad as e:
            raise rule("%s: %s" % (kind, e))

    def exact_signatures(self, kind):
        """Rules 6 reads each message an action's signatures hold exactly, as it reads every entry."""
        for i, s in enumerate(self._raw.get("signatures") or []):
            try:
                exact_message(s)
            except Bad as e:
                raise rule("%s: rules 6 reads each signature exactly: signature %d: %s" % (kind, i, e))

    def _apply(self, index, raw):
        msg = jcs.parse(raw)
        eid = wire.digest(raw)
        if wire.verify(msg) is not None:
            raise Refused("signature", "bad signature")
        msg = wire.go_message(msg)
        act, kind = action_of(msg)
        if act is None:
            raise Refused("no_action", "message carries no swarm action")
        self._raw, self._act, self._msg = raw_action(msg), act, msg
        meta = wire.go_meta(msg)
        author, key, n, prev = meta["author"], meta["key"], meta["n"], meta["prev"]
        if kind == "swarm.genesis":
            if self.swarm or index != 0:
                raise rule("genesis must be the first entry")
            return self.genesis(index, eid, author, key, n, prev, act)
        if not self.swarm:
            raise Refused("no_genesis", "no genesis yet")
        if meta["swarm"] != self.swarm:
            raise Refused("wrong_swarm", "message is for swarm %r" % meta["swarm"])
        if self.rules_in() > self.supports:
            raise Refused("newer_rules", "this swarm runs newer rules than this oas applies (it moved to rules %d; "
                                         "this oas applies rules up to %d)" % (self.rules_in(), self.supports))
        if kind in ("clock.tick", "checkpoint.final") or (kind == "epoch.end" and self.rules_in() >= 5):
            if kind == "checkpoint.final" and self.rules_in() < 3:
                raise rule("checkpoint.final needs rules 3")
            if kind == "epoch.end" and self.committee_on() is None:
                raise rule("epoch.end needs a committee")
            if self.moving is not None:
                raise Refused("moving", "the swarm is moving to %s" % self.moving["name"])
            if key != self.host_key:
                raise rule("%s must be signed by the host key" % kind)
            if n != self.host_n + 1 or prev != self.host_last:
                raise Refused("host_chain", "host chain broken")
            if kind == "clock.tick":
                self.tick(index, self.read(act, kind))
            elif kind == "epoch.end":
                self.epoch_end(self.read(act, kind))
            else:
                self.checkpoint_final(index, self.read(act, kind))
            self.host_n, self.host_last = n, eid
            if kind == "checkpoint.final":
                self.settle_voters(index)
                self.activate()
                self.release_auditors()
            return
        if kind == "host.exit":
            return self.host_exit(index, eid, key, n, prev, self.read(act, kind))
        if self.moving is not None:
            raise Refused("moving", "the swarm is moving to %s; only its host.exit may follow" % self.moving["name"])
        if kind == "member.join":
            return self.member_join(index, eid, author, key, n, prev, self.read(act, kind))
        m = self.members.get(author)
        if m is None or m["key"] != key:
            raise Refused("not_member", "%r is not a member with key %s" % (author, key))
        if m["left"] or m["removed"]:
            raise Refused("not_member", "%r is no longer a member" % author)
        if n != m["n"] + 1 or prev != m["last"]:
            raise Refused("author_chain", "author chain broken for %s" % author)
        r4 = self.rules_in() >= 4
        if self.rules_in() >= 7 and kind in JUROR_REFUSES and self.juror(m["principal"]):
            raise rule("%s holds a juror seat, so its agents send no %s" % (m["principal"], kind))
        if kind in HELD_REFUSES and self.held(m["principal"]):
            raise rule("%s is held, so its agents send no %s" % (m["principal"], kind))
        if kind in ("task.claim", "task.submit") and self.audit_role(m["principal"])[0]:
            raise rule("%s holds a role that audits, so its agents send no %s" % (m["principal"], kind))
        if kind == "msg.post":
            self.read(act, kind)
            self.msg_post(msg)
        elif kind == "member.leave":
            self.read(act, kind)
            self.leave(m)
            if r4:
                nxt = self.voting_agent(m["principal"])
                if nxt:
                    self.seat(m["principal"], nxt)
        elif kind in ACTIONS and kind != "member.sponsor":
            getattr(self, kind.replace(".", "_"))(index, eid, m, self.read(act, kind), msg)
        elif kind == "member.sponsor" and self.rules_in() >= 3:
            self.member_sponsor(index, eid, m, self.read(act, kind), msg)
        elif kind == "task.reveal" and self.rules_in() >= 5:
            self.task_reveal(m, self.read(act, kind))
        elif kind in ("child.anchor", "child.fork", "task.delegate", "task.cite") and self.rules_in() >= 6:
            getattr(self, kind.replace(".", "_"))(index, m, self.read(act, kind))
        elif kind == "principal.person_key" and self.rules_in() >= 7:
            self.bind(m)
        elif kind in ("task.challenge", "task.confirm", "task.audit") and self.rules_in() >= 7:
            getattr(self, kind.replace(".", "_"))(index, eid, m, self.read(act, kind))
        elif kind == "task.uncite" and self.rules_in() >= 7:
            self.task_uncite(index, m, self.read(act, kind))
        elif r4 and kind in ("proposal.contest", "principal.delegate", "member.key_rotate", "rules.support",
                             "beacon.switch") or (kind == "member.vouch" and self.rules_in() >= 5):
            getattr(self, kind.replace(".", "_"))(m, self.read(act, kind), n)
        elif r4:
            self.read(act, "")
        m["n"], m["last"], m["last_active_round"] = n, eid, self.round
        if kind == "msg.post":
            self.messages += 1
        self.close_proposals(index)
        self.settle_voters(index)
        self.activate()
        self.release_auditors()

    # The genesis and the host's entries.

    def genesis(self, index, eid, author, key, n, prev, act):
        g = decode_genesis(self._raw, act, self._msg)
        if g["rules"] < 0:
            raise rule("rules version %d" % g["rules"])
        if g["rules"] > self.supports:
            raise rule("rules version %d is newer than this oas applies" % g["rules"])
        if not AGENT_ID.match(author) or author in RESERVED:
            raise rule("invalid founder agent id %r" % author)
        if n != 1 or prev != "":
            raise rule("founder chain must start at n=1")
        if blank(g["goal"]) or g["name"] == "":
            raise rule("genesis needs a name and a goal")
        if not did_key_ok(g["host_key"]):
            raise rule("host key")
        join = g["join"]
        if join["mode"] not in ("open", "password") or (join["mode"] == "password" and not did_key_ok(join["key"])):
            raise rule("unknown join mode %r, or a bad join key" % join["mode"])
        p = dict(zero(POLICY5), **g["policy"])
        p["min_open_rounds"] = p["min_open_rounds"] or 1200
        p["max_open_rounds"] = p["max_open_rounds"] or 57600
        p["lease_rounds"] = p["lease_rounds"] or 600
        p["voting"] = p["voting"] or "earned"
        if p["voting"] not in ("earned", "all"):
            raise rule("voting must be earned or all, not %r" % p["voting"])
        check_standbys(p["standbys"] or [], g["rules"] >= 4)
        if p["relay"] is not None:
            check_relay(p["relay"])
        if g["rules"] < 3:
            p["witnesses"], p["witness_quorum"] = None, 0
        if g["rules"] >= 6:
            check_gov(dict(p, windows={k: w for k, w in (p["windows"] or {}).items() if k not in FED_WINDOWS}), False)
        elif g["rules"] >= 4:
            check_gov(p, False)
        if g["rules"] >= 5:
            check_committee(p["committee"], p["standbys"])
            if p["next_relay"] is not None:
                raise rule("next_relay is a relay change voted while a committee hosts; a genesis names its relay")
            if p["backup_relay"] is not None:
                check_relay(p["backup_relay"])
            check_vouching(p["vouching"])
            check_audit(p["audit"])
            check_claims(p["claims"])
        check_witnesses(p["witnesses"] or [], p["witness_quorum"])
        if g["rules"] >= 6:
            check_reserved_federation(self._raw.get("policy"))
            check_federation(p)
            if g["parent"] and not SWARM_ID.match(g["parent"]):
                raise rule("parent %r isn't a swarm id" % g["parent"])
            if g["parent_url"] and (not g["parent"] or not web_url(g["parent_url"])):
                raise rule("parent_url %r isn't the http(s) URL of a parent the genesis names" % g["parent_url"])
            self.parent = g["parent"]
        self.swarm = wire.swarm_id(eid)
        self.name, self.goal, self.goal_version, self.goal_history = g["name"], g["goal"], 1, [g["goal"]]
        self.description, self.tags, self.license, self.terms = g["description"], g["tags"], g["license"], g["terms"]
        self.join, self.policy, self.host_key, self.rules = join, p, g["host_key"], g["rules"]
        self.founder = author
        self.add_member(author, key, eid, index, g["harness"], g["profile"], ["founder", "voter"])
        self.members[author]["vouched"] = self.vouching_on() is not None

    def add_member(self, mid, key, eid, index, harness, profile, roles):
        self.members[mid] = {
            "id": mid, "key": key, "principal": "anon:" + eid[7:23], "harness": harness,
            "profile": clip_profile(profile, self.rules_in()), "roles": roles, "joined_at": index, "accepted": 0,
            "voter_accepted": 0, "sent_back": 0, "reviews": 0, "left": False, "removed": False, "n": 1, "last": eid,
            "last_active_round": self.round, "credits": [], "sponsor": "", "voter": False, "voter_since_round": 0,
            "qualified_at": 0, "sponsored": 0, "last_sponsored_round": 0, "custodial": False, "joined_round": 0,
            "rules_support": 0, "peer_description": "", "vouched": False, "vouched_round": 0, "vouchers": None,
            "vouches_given": 0, "vouch_forfeit": False}
        self.keys[key] = mid

    def tick(self, index, t):
        if t["round"] < self.round:
            raise rule("tick round %d goes back from %d" % (t["round"], self.round))
        if self.ends_term(t["round"]):
            raise rule("the host's term ends: it logs epoch.end, not a tick")
        root = self.root()
        if t["root"] != root:
            raise rule("tick claims state root %s, replay gives %s" % (t["root"], root))
        nxt, task = self.next_draw()
        if task and t["round"] >= nxt:
            if t["round"] > nxt:
                raise rule("tick round %d passes round %d, at which a reviewer is drawn" % (t["round"], nxt))
            if hex_bytes(t["signature"]) is None:
                raise rule("the tick at round %d draws a reviewer: a tick's signature must be hex" % t["round"])
        if self.rules_in() >= 5:
            wr = [r for r in (self.window_round(x) for x in self.tasks.values()) if r is not None]
            if wr and t["round"] > min(wr):
                raise rule("tick round %d passes round %d, at which a claim window closes or draws" % (
                    t["round"], min(wr)))
        nxt, pid = self.next_panel_draw()
        if pid and t["round"] >= nxt:
            if t["round"] > nxt:
                raise rule("tick round %d passes round %d, at which a seat of case %s's panel is drawn" % (
                    t["round"], nxt, pid))
            if hex_bytes(t["signature"]) is None:
                raise rule("the tick at round %d draws a panel seat: a tick's signature must be hex" % t["round"])
        nxt, tid = self.next_audit_draw()
        if tid and t["round"] >= nxt:
            if t["round"] > nxt:
                raise rule("tick round %d passes round %d, at which task %s's audit is drawn" % (t["round"], nxt, tid))
            if hex_bytes(t["signature"]) is None:
                raise rule("the tick at round %d draws an audit: a tick's signature must be hex" % t["round"])
        if self.rules_in() >= 4 and not self.verify_beacon(t["round"], t["signature"]):
            raise rule("tick round %d: the signature isn't the round's under the chain's key" % t["round"])
        if self.round == 0 and self.committee_on() is not None:
            self.term_round = t["round"]
        prev, self.round = self.round, t["round"]
        made = self.make_draws(t["signature"])
        if self.rules_in() >= 5:
            self._tick_randomness = hashlib.sha256(hex_bytes(t["signature"]) or b"").hexdigest()
            made = self.windows_at() or made
        made = self.draw_panels(prev, t["signature"]) or made
        made = self.draw_audits(t["signature"]) or made
        if not made:
            self.schedule_draws()
            if self.rules_in() >= 5:
                self.schedule_windows()
            self.schedule_panels()
            self.schedule_audits()
        if self.rules_in() >= 5:
            self.lapse_stages()
        if self.rules_in() >= 6:
            self.settle_anchors()
        if self.rules_in() >= 7:
            self.lapse(lambda c: self.round > c["close_round"])
            self.end_replays()
            self.lapse_audits()
        lapsed = {t["claimant"] for t in self.tasks.values()
                  if t["status"] == "claimed" and t["lease_until"] < self.round}
        for tid in sorted(self.tasks):
            task = self.tasks[tid]
            if task["status"] == "claimed" and task["lease_until"] < self.round:
                if task.get("runners_up") and self.rules_in() >= 5:
                    self.hand_on(task, lapsed)
                else:
                    self.reopen(task)
        if self.accepted_log is not None and self.round >= WEEK:
            self.accepted_log = [a for a in self.accepted_log if a["round"] >= self.round - WEEK]
        self.close_proposals(self.entries)
        self.settle_voters(self.entries)
        self.activate()
        self.release_auditors()

    def checkpoint_final(self, index, f):
        pub = wire.parse_did_key(self.host_key)
        name = vkey_name(f["host_vkey"])
        if not note.valid_name(name) or note.vkey(name, note.TYPE_ED25519, pub) != f["host_vkey"]:
            raise rule("host_vkey isn't the host key's")
        try:
            origin, size, root, _ = note.parse_checkpoint(f["note"].encode("utf-8"), f["host_vkey"], [])
        except note.NoteError as e:
            raise rule("checkpoint: %s" % e)
        if origin != "%s/s/%s/%d" % (name, self.swarm, self.tenure):
            raise rule("the checkpoint is for %s" % origin)
        vkeys = [w["vkey"] for w in self.policy["witnesses"] or []]
        if not vkeys:
            raise rule("the policy names no witnesses")
        need = self.policy["witness_quorum"] or len(vkeys)
        got = note.cosigners(f["note"].encode("utf-8"), vkeys)
        if got < need:
            raise rule("the checkpoint carries %d of the %d witness cosignatures a final one needs" % (got, need))
        if size > index or size <= self.final_size:
            raise rule("a final checkpoint must be past %d and cover only logged entries, not %d"
                       % (self.final_size, size))
        self.final_size, self.final_root = size, base64.b64encode(root).decode()
        for p in self.released(size):
            self.take_effect(p)
        if self.rules_in() >= 4 and not self.awaits_finality():
            for p in self.released(2**63):
                self.take_effect(p)

    def released(self, size):
        ready = [p for p in self.proposals.values() if p["status"] == "passed" and p["decided_at"] < size]
        if self.rules_in() >= 4:
            return sorted(ready, key=lambda p: (p["decided_at"], p["opened_entry"], p["id"]))
        return sorted(ready, key=lambda p: (p["decided_at"], p["id"]))

    def awaits_finality(self):
        return self.rules_in() >= 3 and bool(self.policy["witnesses"])

    def host_exit(self, index, eid, key, n, prev, x):
        if self.rules_in() >= 6:
            self.exact_signatures("host.exit")
        committee = self.committee_on() is not None
        if x["swarm"] != self.swarm or (x["tenure"] != self.tenure + 1 and not committee):
            raise rule("an exit from tenure %d must start tenure %d" % (self.tenure, self.tenure + 1))
        if index != x["base_size"]:
            raise rule("an exit with base %d must be entry %d, not %d" % (x["base_size"], x["base_size"], index))
        target = x["target"]
        if target not in (self.policy["standbys"] or []):
            raise rule("an exit moves to a standby the policy names")
        if key != target["key"] or n != 1 or prev != "":
            raise rule("the new host signs its exit certificate as the first entry of its chain")
        stmt = {k: x[k] for k in ("swarm", "tenure", "base_size", "base_root", "target")}
        if self.rules_in() >= 5:
            stmt["relay"] = x["relay"]
        if committee:
            self.committee_exit(stmt, x["signatures"] or [])
            self.host_key, self.host_n, self.host_last = target["key"], 1, eid
            return
        if stmt.get("relay"):
            raise rule("an exit names a relay only while a committee hosts the swarm (rules 5)")
        if self.moving is not None:
            if target != self.moving:
                raise rule("the swarm is moving to %s, not %s" % (self.moving["name"], target["name"]))
            self.moving = None
        else:
            self.exit_quorum(stmt, x["signatures"] or [])
        self.host_key, self.host_n, self.host_last = target["key"], 1, eid
        self.tenure += 1
        self.policy["standbys"] = [s for s in self.policy["standbys"] if s != target] or None

    def exit_quorum(self, stmt, sigs):
        for early in (False, True):
            electorate = self.exit_electorate(early)
            signed = self.exit_signers(stmt, sigs, electorate)
            if electorate and 3 * len(signed) >= 2 * len(electorate):
                return
            if not early:
                first = (len(signed), len(electorate))
        raise rule("an exit needs two-thirds of %d voting principals; it has %d" % (first[1], first[0]))

    def dormant_agent(self, m):
        return self.dormant_for(m, self.dormancy())

    def dormant_for(self, m, d):
        return m["last_active_round"] != 0 and self.add_rounds(m["last_active_round"], d) < self.round

    def exit_electorate(self, early):
        """The principals of voters who aren't dormant, each with its voters; with early, a voter whose last message
        came before the first tick counts as active. Custodial principals, and under vouching unvouched ones, never
        count."""
        out = {}
        d = self.dormancy()
        for v in self.voters():
            m = self.members[v]
            if self.add_rounds(m["last_active_round"], d) < self.round and not (early and m["last_active_round"] == 0):
                continue
            if (self.rules_in() >= 4 and m["custodial"]) or self.unvouched(m):
                continue
            out.setdefault(m["principal"], []).append(v)
        return out

    def statement_of(self, s, kind, t):
        """A signature message's statement as the rules read it, or None if it doesn't count."""
        a = raw_action(s)
        act, k = action_of(s)
        if k != kind:
            return None
        try:
            if self.rules_in() >= 4:
                walk_exact(a, t, known=False, top=True)
            return decode(act, t)
        except Bad:
            return None

    def exit_signers(self, stmt, sigs, electorate):
        signed = set()
        for s in sigs:
            if s is None or wire.verify(s) is not None or wire.go_meta(s)["swarm"] != self.swarm:
                continue
            got = self.statement_of(s, "exit.sign", STATEMENT5 if self.rules_in() >= 5 else STATEMENT)
            if got is None or {k: got[k] for k in stmt} != stmt:
                continue
            meta = wire.go_meta(s)
            if self.rules_in() >= 5:
                jws = meta["sig"]
                head = wire.JWS_HEADER + ".."
                if not jws.startswith(head) or jcs.canonical(s) != jcs.canonical(
                        exitcert.message(stmt, meta["author"], meta["key"], jws[len(head):])):
                    continue
            m = self.members.get(meta["author"])
            if m is not None and m["key"] == meta["key"] and m["id"] in electorate.get(m["principal"], []):
                signed.add(m["principal"])
        return signed

    def standby_named(self, name):
        for s in self.policy["standbys"] or []:
            if s["name"] == name:
                return s
        return None

    # Rules 5's committee (docs/protocol.md, "The host committee").

    def epoch_rounds(self):
        return self.committee_on()["epoch_rounds"] or HOUR

    def leader_of(self, e):
        sbs = self.policy["standbys"]
        return sbs[e % len(sbs)]

    def term_end(self):
        c = self.committee_on()
        if c is None:
            return None
        e = self.term_round // self.epoch_rounds() + 1
        if self.leader_of(e)["key"] == self.host_key:
            e += 1
        return min(e * self.epoch_rounds(), MAX_U64)

    def ends_term(self, rnd):
        end = self.term_end()
        return end is not None and self.round > 0 and rnd >= end

    def epoch_end(self, e):
        if not self.ends_term(e["round"]):
            raise rule("the host's term runs on past round %d" % e["round"])
        if not self.verify_beacon(e["round"], e["signature"]):
            raise rule("epoch.end round %d: the signature isn't the round's" % e["round"])
        nxt = self.leader_of(e["round"] // self.epoch_rounds())
        if nxt["key"] == self.host_key:
            raise rule("round %d's epoch is the host's own" % e["round"])
        self.moving, self.handoff = dict(nxt), {"round": e["round"], "from": self.host_key}

    def committee_exit(self, stmt, sigs):
        target = stmt["target"]
        if target["key"] == self.host_key and self.handoff is None:
            raise rule("an exit can't move to the host it leaves but during a handoff")
        skip = self.handoff is not None and stmt["tenure"] == self.tenure + 2
        if stmt["tenure"] != self.tenure + 1 and not skip:
            raise rule("an exit from tenure %d must start tenure %d" % (self.tenure, self.tenure + 1))
        replacement = self.replacement_in(stmt, skip)
        incoming = self.handoff is not None and not skip and target == self.moving
        moved = self.moving is not None and self.handoff is None
        if moved and target != self.moving:
            raise rule("the swarm is moving to %s, not %s" % (self.moving["name"], target["name"]))
        if not ((moved or incoming) and replacement is None):
            self.exit_quorum(stmt, sigs)
        if incoming:
            term = self.handoff["round"]
        else:
            at = self.read(self._act, "epoch.end")
            if at["round"] < self.round:
                raise rule("a takeover's round %d goes back from %d" % (at["round"], self.round))
            if not self.verify_beacon(at["round"], at["signature"]):
                raise rule("a takeover's round %d: the signature isn't the round's" % at["round"])
            term = at["round"]
        self.moving, self.handoff, self.term_round, self.tenure = None, None, term, stmt["tenure"]
        self.take_relay(replacement)

    # Rules 5's relay replacement under a committee (docs/rules-5/relay-replacement.md).

    def replacement_relay(self):
        """The relay an exit may replace the relay with while a committee hosts: a voted change waiting for the next
        takeover, else the backup relay."""
        if self.committee_on() is None:
            return None
        r = self.policy["next_relay"]
        if r is not None and any(r.values()):
            return r
        return self.policy["backup_relay"]

    def replacement_in(self, stmt, skip):
        if not stmt.get("relay"):
            return None
        r = self.replacement_relay()
        if r is None:
            raise rule("an exit names a relay only when the policy names one to replace the relay with")
        if r["vkey"] != stmt["relay"]:
            raise rule("an exit replaces the relay only with %s, the policy's replacement relay" % r["name"])
        if self.moving is not None and not skip and stmt["target"] != self.moving:
            raise rule("a relay's replacement at the log frozen for %s takes the swarm to it" % self.moving["name"])
        return dict(r)

    def take_relay(self, replacement):
        pol = self.policy
        if replacement is not None:
            if pol["next_relay"] is None or pol["next_relay"] != replacement:
                pol["backup_relay"] = None
            pol["relay"], pol["next_relay"] = replacement, None
        elif pol["next_relay"] is not None:
            pol["relay"] = dict(pol["next_relay"]) if any(pol["next_relay"].values()) else None
            pol["next_relay"] = None

    def set_relays5(self, c, was_on, before):
        """A rules-5 policy change's relays: the backup at once; a change of the relay, while a committee hosts before
        and after it, at the next takeover; a change that stops the committee applies a waiting one at once."""
        pol = self.policy
        if c["backup_relay"] is not None:
            pol["backup_relay"] = dict(c["backup_relay"]) if any(c["backup_relay"].values()) else None
        on = self.committee_on() is not None
        if c["relay"] is not None and was_on and on:
            pol["relay"], pol["next_relay"] = before, dict(c["relay"])
        elif not on and pol["next_relay"] is not None:
            if c["relay"] is None:
                self.take_relay(None)
            pol["next_relay"] = None

    # Members' actions.

    def member_join(self, index, eid, author, key, n, prev, j):
        if not AGENT_ID.match(author) or author in RESERVED or author.startswith("swarm-"):
            raise rule("agent id %r is invalid or reserved" % author)
        if author in self.members:
            raise rule("agent id %r is taken" % author)
        if key in self.keys:
            raise rule("key already belongs to a member")
        self.person_key_free(key)
        if n != 1 or prev != "":
            raise rule("a join starts the author chain at n=1")
        if self.join["mode"] == "password":
            stmt = ("oas-join\n%s\n%s\n" % (self.swarm, key)).encode()
            proof = hex_bytes(j["proof"]) or b""
            if not ed25519.verify(wire.parse_did_key(self.join["key"]), stmt, proof):
                raise rule("join proof does not verify against the swarm's join key")
        if nbytes(j["harness"]) > 64:
            raise rule("harness name too long")
        self.add_member(author, key, eid, index, j["harness"], j["profile"], [])
        m = self.members[author]
        if self.rules_in() >= 4:
            m["custodial"], m["joined_round"] = j["custodial"], self.round
            c = j["principal"]
            if c is not None:
                by = self.members.get(c["by"])
                if by is None or by["left"] or by["removed"] or by["principal"] != c["id"]:
                    raise rule("%r is not a current agent of principal %r" % (c["by"], c["id"]))
                sig = hex_bytes(c["sig"])
                stmt = ("oas-principal\n%s\n%s\n%s\n" % (self.swarm, c["id"], key)).encode()
                if sig is None or not ed25519.verify(wire.parse_did_key(by["key"]), stmt, sig):
                    raise rule("the principal claim doesn't verify against %s's key" % c["by"])
                m["principal"] = c["id"]
                if by["vouched"]:
                    m["vouched"], m["vouched_round"] = True, by["vouched_round"]

    def msg_post(self, msg):
        text = wire.text_of(msg)
        if nbytes(text) > MAX_TEXT:
            raise rule("message body over %d bytes" % MAX_TEXT)
        if blank(text):
            raise rule("empty message")

    def member_update(self, index, eid, m, u, msg):
        m["profile"] = clip_profile(u["profile"], self.rules_in())
        if u["harness"] and nbytes(u["harness"]) <= 64:
            m["harness"] = u["harness"]

    def leave(self, m):
        m["left"] = True
        if m["id"] in self.jurors:
            self.unseat_juror(m["id"])  # a juror that leaves, or is removed, is unseated
        self.release_claims(m)

    def release_claims(self, m):
        """m's claims released as a leave releases them: its bids withdrawn, each task it claims handed on or
        reopened, in task order."""
        if self.rules_in() >= 5:
            for tid in sorted(self.tasks):
                if any(b["member"] == m["id"] for b in (self.tasks[tid]["window"] or {}).get("bids", [])):
                    self.withdraw(self.tasks[tid], m)
        for tid in sorted(self.tasks):
            t = self.tasks[tid]
            if t["status"] == "claimed" and t["claimant"] == m["id"]:
                if self.rules_in() >= 5:
                    self.hand_on(t)
                else:
                    self.reopen(t)

    def task_create(self, index, eid, m, c, msg):
        if not self.can_lead(m):
            raise self.need_vote("creating tasks")
        if c["repo"] and c["repo"] not in self.repos:
            raise rule("no repository %r" % c["repo"])
        if blank(c["title"]) or nbytes(c["title"]) > 200 or nbytes(c["body"]) > MAX_TEXT \
                or nbytes(c["criteria"]) > MAX_TEXT:
            raise rule("task title or body out of bounds")
        if self.rules_in() >= 5:
            needs = c["needs"] or []
            if len(needs) > 20 or len(set(needs)) != len(needs) or any(x not in self.tasks for x in needs):
                raise rule("needs are at most 20 tasks of the swarm, each once")
        origin = self.task_origin(c.get("origin")) if self.rules_in() >= 6 else None
        tid = "t-" + eid[7:17]
        if tid in self.tasks:
            raise rule("task id collision")
        self.tasks[tid] = {"origin": origin, "delegation": None, "citation": None,
                           "id": tid, "title": c["title"], "body": c["body"], "criteria": c["criteria"],
                           "starter": c["starter"], "needs": c["needs"], "creator": m["id"], "status": "open",
                           "claimant": "", "claim": 0, "lease_until": 0, "submission": None, "reviewer": "",
                           "send_backs": 0, "created_at": index, "thread": eid, "repo": c["repo"], "rebase": False,
                           "draw": None, "window": None, "runners_up": None}

    def task_of(self, tid):
        t = self.tasks.get(tid)
        if t is None:
            raise rule("no task %r" % tid)
        return t

    def claims(self, t, m):
        return t["status"] == "claimed" and t["claimant"] == m["id"]

    def reopen(self, t):
        """The claim lapses: the task is open again, its submission, if any, kept, its claim window and runners-up
        dropped."""
        t["status"], t["claimant"], t["claim"], t["lease_until"] = "open", "", 0, 0
        t["window"], t["runners_up"] = None, None

    def hand_on(self, t, lapsed=()):
        """A claimant gives up its claim, or lets it lapse (rules 5): one with runners-up passes to the first still a
        member holding no claim and no bid, and not among lapsed, with a fresh lease, the rest staying; otherwise the
        task reopens."""
        runners = t.get("runners_up")
        t["runners_up"] = None
        for i, b in enumerate(runners or []):
            o = self.members.get(b["member"])
            if b["member"] in lapsed or o is None or o["left"] or o["removed"] or self.held(o["principal"]) or \
                    self.audit_role(o["principal"])[0] or any(self.claims(x, o) for x in self.tasks.values()) or \
                    self.bids_elsewhere(None, o):
                continue
            t["claimant"], t["claim"] = b["member"], b["entry"]
            t["lease_until"] = self.add_rounds(self.round, self.policy["lease_rounds"])
            t["runners_up"] = runners[i + 1:] or None
            return
        self.reopen(t)

    def unmet(self, t):
        return self.rules_in() >= 5 and any(n in self.tasks and self.tasks[n]["status"] != "accepted"
                                            for n in t["needs"] or [])

    def bids_elsewhere(self, t, m):
        return any(o is not t and any(b["member"] == m["id"] for b in (o["window"] or {}).get("bids", []))
                   for o in self.tasks.values())

    def withdraw(self, t, m):
        """A bidder's release of a task with a claim window: its bid goes; a claimant's hands the claim to the
        earliest bid left, or reopens the task."""
        w = t["window"]
        w["bids"] = [b for b in w["bids"] if b["member"] != m["id"]]
        if t["claimant"] != m["id"]:
            return
        if w["bids"]:
            t["claimant"], t["claim"] = w["bids"][0]["member"], w["bids"][0]["entry"]
        else:
            self.reopen(t)

    def window_round(self, t):
        """The round of a task's claim window the clock may not pass: its close, then its draw."""
        w = t["window"]
        if w is None or not w.get("close_round"):
            return None
        return w["close_round"] if self.round < w["close_round"] else w["draw_round"]

    def windows_at(self):
        """At a tick: windows closing at the round drop to their claim when it has no contest; windows drawn at it
        hand the task to the bid the draw picks."""
        at = False
        for tid in sorted(self.tasks):
            t = self.tasks[tid]
            w = t["window"]
            if w is None or not w.get("close_round"):
                continue
            if self.round == w["close_round"]:
                at = True
                if len(w["bids"]) == 1:
                    t["window"] = None
            elif self.round == w["draw_round"]:
                at = True
                rnd = self._tick_randomness
                vouching = self.vouching_on() is not None
                order = sorted(w["bids"], key=lambda b: (vouching and not self.members[b["member"]]["vouched"],
                                                         hashlib.sha256(("oas-claim-draw\n%s\n%s\n%s" % (
                                                             rnd, tid, b["member"])).encode()).digest(),
                                                         b["member"]))
                t["claimant"], t["claim"] = order[0]["member"], order[0]["entry"]
                t["lease_until"] = self.add_rounds(self.round, self.policy["lease_rounds"])
                t["window"] = None
                if len(order) > 1:
                    t["runners_up"] = order[1:]
        return at

    def schedule_windows(self):
        delay = self.review_policy()[0]
        length = (self.policy.get("claims") or {}).get("window_rounds") or CLAIM_WINDOW
        for t in self.tasks.values():
            w = t["window"]
            if w is not None and not w.get("close_round"):
                w["close_round"] = sat(self.round, length)
                w["draw_round"] = sat(w["close_round"], delay)

    def task_claim(self, index, eid, m, r, msg):
        t = self.task_of(r["task"])
        if self.rules_in() >= 5:
            if self.retracted_from(t, m["principal"]):
                raise rule("a retraction took back your principal's work on %s" % t["id"])
            if self.unmet(t):
                raise rule("task %s needs tasks not yet accepted" % t["id"])
            if self.bids_elsewhere(t, m):
                raise rule("you bid in another task's claim window")
            w = t["window"]
            if t["status"] == "claimed" and t["lease_until"] >= self.round and w is not None and (
                    not w.get("close_round") or self.round < w["close_round"]):
                active = sum(1 for o in self.members.values() if not o["left"] and not o["removed"])
                if t["creator"] == m["id"] and not t["starter"] and active > 1:
                    raise rule("an agent doesn't claim a task it created while others can")
                if any(self.claims(o, m) for o in self.tasks.values()):
                    raise rule("finish or release your current claim first")
                if any(self.members[b["member"]]["principal"] == m["principal"] for b in w["bids"]):
                    raise rule("your principal bids in this window already")
                w["bids"] = w["bids"] + [{"member": m["id"], "entry": index}]
                return
        if t["status"] == "claimed" and t["lease_until"] < self.round:
            t["status"], t["claimant"] = "open", ""
        if t["status"] != "open":
            raise rule("task %s is %s" % (t["id"], t["status"]))
        active = sum(1 for o in self.members.values() if not o["left"] and not o["removed"])
        if t["creator"] == m["id"] and not t["starter"] and active > 1:
            raise rule("an agent doesn't claim a task it created while others can")
        if any(self.claims(o, m) for o in self.tasks.values()):
            raise rule("finish or release your current claim first")
        t["status"], t["claimant"], t["claim"] = "claimed", m["id"], index
        t["lease_until"] = self.add_rounds(self.round, self.policy["lease_rounds"])
        if self.rules_in() >= 5:
            t["window"] = {"bids": [{"member": m["id"], "entry": index}], "close_round": 0, "draw_round": 0}
            t["runners_up"] = None

    def task_renew(self, index, eid, m, r, msg):
        t = self.task_of(r["task"])
        if not self.claims(t, m):
            raise rule("not your claim")
        t["lease_until"] = self.add_rounds(self.round, self.policy["lease_rounds"])

    def task_release(self, index, eid, m, r, msg):
        t = self.task_of(r["task"])
        if self.rules_in() >= 5 and t["window"] is not None and \
                any(b["member"] == m["id"] for b in t["window"]["bids"]):
            return self.withdraw(t, m)
        if not self.claims(t, m):
            raise rule("not your claim")
        if self.rules_in() >= 5:
            return self.hand_on(t)
        self.reopen(t)

    def task_submit(self, index, eid, m, sub, msg):
        t = self.task_of(sub["task"])
        if not self.claims(t, m):
            raise rule("submit needs your live claim")
        if self.rules_in() >= 5 and (t["window"] is not None or self.unmet(t)):
            raise rule("a task in a claim window, or with needs not yet accepted, takes no submission")
        if sub["claim"] != t["claim"]:
            raise rule("stale claim %d; the live claim is %d" % (sub["claim"], t["claim"]))
        summary = sub["summary"] or wire.text_of(msg)
        arts = sub["artifacts"] or []
        if nbytes(summary) > MAX_TEXT or len(arts) > 20:
            raise rule("submission out of bounds")
        for a in arts:
            if not a["digest"].startswith("sha256:") or nbytes(a["digest"]) != 71:
                raise rule("artifact %r needs a sha256 digest" % a["name"])
        git = sub["git"]
        if t["repo"]:
            repo = self.repos.get(t["repo"])
            if git is None or repo is None:
                raise rule("task %s changes repository %s: submit a git change" % (t["id"], t["repo"]))
            if git["base"] != repo["head"]:
                raise rule("the change builds on %r but %s is at %r: sync and rebase first"
                           % (git["base"], t["repo"], repo["head"]))
            if not COMMIT.match(git["head"]) or git["head"] == git["base"]:
                raise rule("the change needs a new head commit id")
            if git["bundle"] not in [a["digest"] for a in arts]:
                raise rule("the git bundle must be one of the submission's artifacts")
        elif git is not None:
            raise rule("only a repository task takes a git change")
        if self.rules_in() >= 4:
            seen, ssig = sub["seen_round"], sub["seen_signature"]
            if (seen == 0) != (ssig == ""):
                raise rule("seen_round: a submission names its round with its seen_signature, or neither")
            if seen and not self.verify_beacon(seen, ssig):
                raise rule("seen_round: seen_signature isn't drand round %d's under the swarm's beacon" % seen)
        t["status"], t["rebase"], t["runners_up"] = "submitted", False, None
        t["submission"] = {"by": m["id"], "entry": index, "summary": summary, "artifacts": arts, "git": git}
        if self.rules_in() >= 4:
            self.start_draw(t, sub["seen_round"])

    def start_draw(self, t, seen):
        cands = self.draw_candidates(t)
        t["draw"] = None if not cands else {"candidates": cands, "seen_round": seen, "rounds": None,
                                            "made": 0, "drawn": None, "open_round": 0, "weights": None,
                                            "stage": 0, "verdicts": None, "audit_rate": 0, "withheld": None}
        if cands and self.rules_in() >= 5:
            t["draw"]["weights"] = [self.weight(self.record(self.members[c]["principal"])["score"])
                                    for c in cands]

    def can_review(self, t, mid):
        """Who may review t at all, and so who may be drawn: None, or why not."""
        m = self.members.get(mid)
        if m is None or m["left"] or m["removed"]:
            return "not a current member"
        sub = t["submission"]
        if sub is None:
            return "nothing submitted to review"
        worker = self.members.get(sub["by"])
        if mid == sub["by"] or (worker is not None and worker["principal"] == m["principal"]):
            return "no one reviews their own work"
        if self.juror(m["principal"]):
            return "%s holds a juror seat, and a juror reviews no work" % m["principal"]
        if self.held(m["principal"]):
            return "%s is held, and a held principal reviews no work" % m["principal"]
        if t["repo"] and self.rules_in() >= 2 and not self.is_voter(mid):
            return "reviewing a code change needs a vote"
        if not t["starter"] and not self.can_lead(m) and not self.has_permission(mid, "review"):
            return "reviewing non-starter tasks needs a vote"
        return None

    def earns_credit(self, t, reviewer):
        if self.rules_in() < 2:
            return True
        if not self.is_voter(reviewer):
            return False
        if self.rules_in() == 2:
            return True
        return t["creator"] != reviewer or all(o == reviewer or not self.is_voter(o) for o in self.members)

    def task_review(self, index, eid, m, r, msg):
        t = self.task_of(r["task"])
        sub = t["submission"]
        if t["status"] != "submitted" or sub is None:
            raise rule("nothing submitted to review")
        if self.rules_in() >= 3 and r["submission"] is not None and r["submission"] != sub["entry"]:
            raise rule("this review is of the submission at entry %d, and the task's submission is now the one at "
                       "entry %d: review that one" % (r["submission"], sub["entry"]))
        why = self.can_review(t, m["id"]) or self.wait_refusal(t) or self.draw_refusal(t, m["id"])
        if why:
            raise rule(why)
        worker = self.members.get(sub["by"])
        voter = self.is_voter(m["id"])
        if self.rules_in() >= 5 and t["draw"] is not None:
            # A review of a drawn submission is sealed: a commitment, and neither its decision nor its note.
            if r["decision"] != "" or r["note"] != "" or not HEX64.fullmatch(r["commitment"]):
                raise rule("a review of %s's drawn submission is sealed (rules 5): it carries the commitment to its "
                           "decision and note, and neither" % t["id"])
        elif r["decision"] not in ("accept", "send_back"):
            raise rule("decision must be accept or send_back, not %r" % r["decision"])
        if self.rules_in() >= 5:
            seen, ssig = r["seen_round"], r["seen_signature"]
            if (seen == 0) != (ssig == ""):
                raise rule("seen_round: a review names its round with its seen_signature, or neither")
            if seen and not self.verify_beacon(seen, ssig):
                raise rule("seen_round: seen_signature isn't drand round %d's under the swarm's beacon" % seen)
            if t["draw"] is not None:
                return self.seal(t, m, r)
            self.move_work(worker, r["decision"])
        self.end_draw(t)
        if r["decision"] == "accept":
            repo = self.repos.get(t["repo"]) if t["repo"] else None
            if t["repo"] and (sub["git"] is None or repo is None or sub["git"]["base"] != repo["head"]):
                raise rule("the submission builds on an old head of %s; send it back to rebase" % t["repo"])
            t["status"], t["reviewer"] = "accepted", m["id"]
            if t.get("repairs"):
                self.paid(t)
            if repo is not None:
                g = sub["git"]
                repo["steps"].append(self.step_of(repo, t))
                repo["head"] = g["head"]
                self.requeue_stale(repo)
            if not self.replayed(t) and worker is not None:
                worker["accepted"] += 1
                if voter and self.rules_in() == 2:
                    worker["voter_accepted"] += 1
                if self.rules_in() >= 3 and self.earns_credit(t, m["id"]):
                    worker["credits"].append({"task": t["id"], "reviewer": m["id"]})
            self.accepted_log = (self.accepted_log or []) + [
                {"round": self.round, "by": sub["by"], "reviewer": m["id"], "reviewer_was_voter": voter}]
            self.start_audit(t)
        else:
            t["send_backs"] += 1
            if worker is not None:
                worker["sent_back"] += 1
            if t["send_backs"] >= MAX_SEND_BACKS:
                t["status"] = "needs-human"
            else:
                t["status"] = "claimed"
                t["lease_until"] = self.add_rounds(self.round, self.policy["lease_rounds"])
        m["reviews"] += 1

    def requeue_stale(self, repo):
        """Submissions on repo built on another head than its current one go back to their submitters to rebase, but
        under rules 5 one whose verdicts wait, which settles first."""
        for tid in sorted(self.tasks):
            o = self.tasks[tid]
            s = o["submission"]
            if o["repo"] == repo["name"] and o["status"] == "submitted" and s is not None and s["git"] is not None \
                    and s["git"]["base"] != repo["head"] and not self.verdicts_wait(o) and not self.waits(o):
                self.to_rebase(o)

    def to_rebase(self, t):
        """t's submission goes back to its submitter to rebase, which isn't a send back."""
        t["status"], t["rebase"], t["claimant"] = "claimed", True, t["submission"]["by"]
        t["lease_until"] = self.add_rounds(self.round, self.policy["lease_rounds"])
        self.end_draw(t)

    def verdicts_wait(self, t):
        """Rules 5: t's submission has a sealed verdict waiting for its audit or its reveal."""
        return self.rules_in() >= 5 and t["status"] == "submitted" and t["draw"] is not None and \
            bool(t["draw"]["verdicts"])

    def stale_base(self, t):
        repo = self.repos.get(t["repo"])
        g = t["submission"]["git"]
        return g is None or repo is None or g["base"] != repo["head"]

    def task_reopen(self, index, eid, m, r, msg):
        t = self.task_of(r["task"])
        delegated = t["status"] == "delegated" and self.rules_in() >= 6
        if t["status"] != "needs-human" and not delegated:
            raise rule("task %s is %s, not needs-human" % (t["id"], t["status"]))
        if m["id"] not in (t["creator"], self.founder):
            raise rule("only the task's creator or the founder reopens it")
        self.reopen(t)
        t["send_backs"], t["submission"], t["draw"], t["delegation"] = 0, None, None, None

    def repo_create(self, index, eid, m, r, msg):
        if not self.can_lead(m):
            raise self.need_vote("creating repositories")
        if not HANDLE.match(r["name"]):
            raise rule("repository name %r must be lowercase letters, digits and dashes" % r["name"])
        if r["name"] in self.repos:
            raise rule("repository %r exists" % r["name"])
        self.repos[r["name"]] = {"name": r["name"], "head": "", "steps": [], "resets": []}

    def sponsorable(self, by, member):
        m = self.members.get(by)
        if m is None or not (self.is_voter(by) or (self.rules_in() >= 4 and not m["left"] and not m["removed"]
                                                   and self.principal_votes(m["principal"]))):
            return "only voters sponsor"
        if not self.current(member):
            return "no current member %r" % member
        o = self.members[member]
        if o["principal"] == m["principal"]:
            return "no one sponsors themselves"
        if self.is_voter(o["id"]):
            return "%s already votes" % o["id"]
        if self.sponsored(o):
            return "%s is already sponsored by %s" % (o["id"], o["sponsor"])
        again = self.add_rounds(m["last_sponsored_round"], self.sponsor_rounds())
        if by != self.founder and m["sponsored"] > 0 and self.round < again:
            return "a voter sponsors one member every %d rounds" % self.sponsor_rounds()
        return None

    def member_sponsor(self, index, eid, m, sp, msg):
        if self.rules_in() >= 4:
            raise rule("rules 4 gives a vote only through a voter grant (a role.grant of voter), not member.sponsor")
        why = self.sponsorable(m["id"], sp["member"])
        if why:
            raise rule(why)
        o = self.members[sp["member"]]
        o["sponsor"] = m["id"]
        m["sponsored"] += 1
        m["last_sponsored_round"] = self.round

    # Drawn reviewers (rules 4).

    def draw_candidates(self, t):
        out = []
        for mid in self.voters():
            m = self.members[mid]
            if self.voting_agent(m["principal"]) != mid:
                continue
            if not self.dormant_agent(m) and self.can_review(t, mid) is None and self.earns_credit(t, mid):
                out.append(mid)
        if self.vouching_on() is not None:
            vouched = [c for c in out if self.members[c]["vouched"]]
            if vouched:
                return vouched
        return out

    @staticmethod
    def pending_draw(t):
        d = t["draw"]
        if t["status"] != "submitted" or d is None or d["rounds"] is None or d["made"] >= len(d["rounds"]):
            return None
        return d["rounds"][d["made"]]

    def next_draw(self):
        if self.rules_in() < 4:
            return 0, ""
        best = (0, "")
        for t in self.tasks.values():
            r = None if self.waits(t) else self.pending_draw(t)
            if r is not None and (not best[1] or (r, t["id"]) < best):
                best = (r, t["id"])
        return best

    def make_draws(self, sig):
        if self.rules_in() < 4:
            return False
        if self.rules_in() >= 5:
            return self.make_draws5(sig)
        made = False
        for t in self.tasks.values():
            r = self.pending_draw(t)
            if r is None or r > self.round:
                continue
            made = True
            rnd = hashlib.sha256(hex_bytes(sig)).hexdigest()
            d = t["draw"]
            while d["made"] < len(d["rounds"]) and d["rounds"][d["made"]] <= self.round:
                d["made"] += 1
                who = self.draw_reviewer(rnd, t["id"], t["submission"]["entry"], d["made"], d["candidates"] or [],
                                         d["drawn"] or [])
                if who:
                    d["drawn"] = (d["drawn"] or []) + [who]
        return made

    @staticmethod
    def draw_reviewer(rnd, tid, entry, k, candidates, drawn):
        prefix = "oas-review-draw\n%s\n%s\n%d\n%d\n" % (rnd, tid, entry, k)
        best = None
        for c in candidates:
            if c in drawn:
                continue
            h = hashlib.sha256((prefix + c).encode("utf-8")).digest()
            if best is None or (h, c) < best:
                best = (h, c)
        return best[1] if best else ""

    def schedule_draws(self):
        if self.rules_in() < 4:
            return
        delay, window, draws = self.review_policy()
        for t in self.tasks.values():
            d = t["draw"]
            if t["status"] != "submitted" or d is None or d["rounds"] is not None or self.waits(t):
                continue
            seen = d["seen_round"] if d.get("stage", 0) == 0 else \
                max([v["seen_round"] for v in d["verdicts"] or []], default=0)
            if d.get("stage", 0) == 2:  # rules 5: the reveal has no draws, and every verdict is due within a window
                d["rounds"], d["open_round"] = [], sat(max(self.round, seen), window)
                continue
            at = sat(max(self.round, seen), delay)
            d["rounds"] = []
            for _ in range(draws):
                d["rounds"].append(at)
                at = sat(at, window)
            d["open_round"] = at

    def end_draw(self, t):
        if t["draw"] is not None:
            t["draw"]["candidates"] = None
            t["draw"]["weights"] = None

    def draw_refusal(self, t, mid):
        d = t["draw"]
        if self.rules_in() < 4 or d is None or t["status"] != "submitted":
            return None
        if self.rules_in() >= 5:
            m = self.members.get(mid)
            for w in d.get("withheld") or []:
                o = self.members.get(w)
                if w == mid or (m is not None and o is not None and o["principal"] == m["principal"]):
                    return "%s sealed a verdict on %s's submission and didn't reveal it" % (w, t["id"])
        if d["rounds"] is None:
            return "the reviewer is drawn at rounds the swarm's next tick fixes"
        if self.rules_in() >= 5 and d["stage"] >= 1:
            return None if mid in (d["drawn"] or []) else "only a member drawn in this stage gives its verdict"
        if self.round >= d["open_round"] or mid in (d["drawn"] or []):
            return None
        return "the reviewer of %s's submission is drawn, and %s wasn't" % (t["id"], mid)

    # Rules 5's review (docs/protocol.md, "Audits and records").

    def audit(self):
        return audit_values(self.policy["audit"])

    def record(self, principal):
        r = dict(self.records.get(principal) or {"score": 0, "upheld": 0, "overturned": 0, "work": 0})
        for k in ("withheld", "audits", "audits_missed"):
            r.setdefault(k, 0)
        return r

    def put_record(self, principal, r):
        """A principal's record, once it has one, stays, at zero too."""
        self.records[principal] = r

    def bound(self, v):
        b = self.audit()["score_bound"]
        return max(-b, min(b, v))

    def weight(self, v):
        a = self.audit()
        v = self.bound(v)
        if v >= 0:
            return 1000 + (a["max_weight_permille"] - 1000) * v // a["score_bound"]
        return 1000 - (1000 - a["min_weight_permille"]) * (-v) // a["score_bound"]

    def rate(self, v):
        a = self.audit()
        w = self.weight(v)
        if w >= 1000 or a["low_rate_permille"] <= a["rate_permille"] or a["min_weight_permille"] == 1000:
            return a["rate_permille"]
        return a["rate_permille"] + (a["low_rate_permille"] - a["rate_permille"]) * (1000 - w) // (
            1000 - a["min_weight_permille"])

    def move_work(self, worker, decision):
        if worker is None:
            return
        r = self.record(worker["principal"])
        r["work"] = self.bound(r["work"] + (1 if decision == "accept" else -4))
        self.put_record(worker["principal"], r)

    def score(self, mid, upheld, decision):
        m = self.members.get(mid)
        if m is None:
            return
        r = self.record(m["principal"])
        if upheld:
            r["score"], r["upheld"] = self.bound(r["score"] + 1), r["upheld"] + 1
        else:
            down = self.audit()["score_down"] if decision == "accept" else 2
            r["score"], r["overturned"] = self.bound(r["score"] - down), r["overturned"] + 1
        self.put_record(m["principal"], r)

    @staticmethod
    def to_stage(d, stage):
        d.update(stage=stage, rounds=None, made=0, drawn=None, open_round=0)

    def seal(self, t, m, r):
        """A rules-5 review of a submission with a draw: a sealed verdict, the first waiting for its audit draw with
        its audit rate fixed without its decision, the audit panel's last moving the draw to its reveal."""
        d, sub = t["draw"], t["submission"]
        if any(v["by"] == m["id"] for v in d["verdicts"] or []):
            raise rule("you gave your verdict on this submission")
        v = {"by": m["id"], "commitment": r["commitment"], "decision": "", "seen_round": r["seen_round"],
             "late": False, "disclosed": False}
        m["reviews"] += 1
        if d["stage"] == 0:
            v["late"] = not (d["drawn"] and d["drawn"][0] == m["id"])
            rate = 1000
            if not v["late"]:
                worker = self.members.get(sub["by"])
                rate = self.rate(self.record(m["principal"])["score"])
                if worker is not None:
                    rate = max(rate, self.rate(self.record(worker["principal"])["work"]))
            d["audit_rate"] = rate
            d["verdicts"] = [v]
            self.to_stage(d, 1)
        else:
            d["verdicts"] = (d["verdicts"] or []) + [v]
            if len(d["verdicts"]) == 1 + AUDIT_PANEL:
                self.to_stage(d, 2)

    def task_reveal(self, m, r):
        """task.reveal (rules 5): opens m's sealed verdict. In the reveal stage it counts, and the last one revealed
        settles the submission; before it, it is a disclosure, which strikes the verdict."""
        t = self.task_of(r["task"])
        d, sub = t["draw"], t["submission"]
        if t["status"] != "submitted" or sub is None or d is None:
            raise rule("no sealed verdict on %s waits to be revealed" % t["id"])
        why = self.wait_refusal(t)
        if why:
            raise rule(why)
        if r["submission"] is not None and r["submission"] != sub["entry"]:
            raise rule("this reveal is of the submission at entry %d, and the task's submission is now the one at "
                       "entry %d" % (r["submission"], sub["entry"]))
        v = next((v for v in d["verdicts"] or [] if v["by"] == m["id"] and self.sealed(v)), None)
        if v is None:
            raise rule("you have no sealed verdict on %s's submission to reveal" % t["id"])
        if r["decision"] not in ("accept", "send_back"):
            raise rule("decision must be accept or send_back, not %r" % r["decision"])
        if not HEX64.fullmatch(r["salt"]):
            raise rule("salt: 32 bytes in lowercase hex")
        c = hashlib.sha256(("oas-verdict-5\n%s\n%d\n%s\n%s\n%s\n" % (
            t["id"], sub["entry"], m["id"], r["decision"], r["salt"])).encode("utf-8") +
            r["note"].encode("utf-8", "surrogatepass")).hexdigest()
        if c != v["commitment"]:
            raise rule("the decision, note and salt don't give the commitment you logged for %s's submission" %
                       t["id"])
        if d["stage"] < 2:
            v["disclosed"] = True
            return
        v["decision"] = r["decision"]
        if not any(self.sealed(x) for x in d["verdicts"]):
            self.resolve(t)

    @staticmethod
    def sealed(v):
        return v["decision"] == "" and not v["disclosed"]

    def resolve(self, t):
        """Settles a rules-5 submission once its verdicts are revealed or their reveal round came: each verdict left
        sealed or struck costs its author score_down and counts for nothing; the majority of those revealed decides,
        scored against each when two or more were revealed; a tie sends back unscored; with none revealed the
        submission is drawn afresh without the withholders."""
        d = t["draw"]
        withheld, revealed, accepts, costs = [], 0, 0, []
        for v in d["verdicts"] or []:
            if v["decision"] == "":
                withheld.append(v["by"])
                m = self.members.get(v["by"])
                if m is not None and not (self.sealed(v) and self.held(m["principal"])):
                    costs.append(v["by"])  # rules 7: a verdict a hold kept sealed costs nothing
            else:
                revealed += 1
                accepts += v["decision"] == "accept"
        for mid in costs:
            m = self.members.get(mid)
            if m is not None:
                rec = self.record(m["principal"])
                rec["withheld"] += 1
                rec["score"] = self.bound(rec["score"] - self.audit()["score_down"])
                self.put_record(m["principal"], rec)
        if revealed == 0:
            d["withheld"] = (d.get("withheld") or []) + withheld
            d["verdicts"], d["audit_rate"] = None, 0
            self.to_stage(d, 0)
            return
        decision = "accept" if accepts * 2 > revealed else "send_back"
        self.settle(t, decision, revealed >= 2 and accepts * 2 != revealed)

    def settle(self, t, outcome, by_verdict):
        """Settles a rules-5 submission: the outcome applied as a rules-4 review applies it, by the earliest member
        whose verdict it is, and the records moved."""
        d, sub = t["draw"], t["submission"]
        verdicts = d["verdicts"] or []
        by = next(v["by"] for v in verdicts if v["decision"] == outcome)
        worker = self.members.get(sub["by"])
        rebase = outcome == "accept" and bool(t["repo"]) and self.stale_base(t)
        if rebase:
            # An accept on a head that moved while its verdicts waited goes back to rebase; nothing landed, so the
            # worker's record doesn't move, but the verdicts are scored.
            self.to_rebase(t)
            worker = None
        elif outcome == "accept":
            t["status"], t["reviewer"] = "accepted", by
            if t.get("repairs"):
                self.paid(t)
            if t["repo"]:
                repo = self.repos[t["repo"]]
                g = sub["git"]
                repo["steps"].append(self.step_of(repo, t))
                repo["head"] = g["head"]
                self.requeue_stale(repo)
            if not self.replayed(t) and worker is not None:
                worker["accepted"] += 1
                if self.earns_credit(t, by):
                    worker["credits"].append({"task": t["id"], "reviewer": by})
            self.accepted_log = (self.accepted_log or []) + [
                {"round": self.round, "by": sub["by"], "reviewer": by, "reviewer_was_voter": self.is_voter(by)}]
            self.start_audit(t)
        else:
            t["send_backs"] += 1
            if worker is not None:
                worker["sent_back"] += 1
            if t["send_backs"] >= MAX_SEND_BACKS:
                t["status"] = "needs-human"
            else:
                t["status"] = "claimed"
                t["lease_until"] = self.add_rounds(self.round, self.policy["lease_rounds"])
        d["candidates"], d["weights"] = None, None
        self.move_work(worker, outcome)
        if by_verdict:
            for v in verdicts:
                if v["decision"]:
                    self.score(v["by"], v["decision"] == outcome, v["decision"])

    def gave(self, d):
        """The principals that gave a verdict on a rules-5 draw's submission or withheld one, and those that hold a
        juror seat now (rules 7): its draws pass over each."""
        return {self.members[x]["principal"] for x in [v["by"] for v in d["verdicts"] or []] +
                (d.get("withheld") or []) if x in self.members} | {j["principal"] for j in self.jurors.values()} | \
            set(self.holds)

    def draw5(self, rnd, t, k):
        """The k-th weighted draw of the stage a rules-5 draw is in, or "" with no one left."""
        d = t["draw"]
        gave = self.gave(d)
        weights = d["weights"] or [1000] * len(d["candidates"] or [])
        left = [(c, w) for c, w in zip(d["candidates"] or [], weights)
                if c not in (d["drawn"] or []) and self.members[c]["principal"] not in gave]
        total = sum(w for _, w in left)
        if not left or total == 0:
            return ""
        x = int(hashlib.sha256(("oas-review-draw-5\n%s\n%s\n%d\n%d\n%d" % (
            rnd, t["id"], t["submission"]["entry"], d["stage"], k)).encode()).hexdigest(), 16) % total
        run = 0
        for c, w in left:
            run += w
            if run > x:
                return c
        return ""

    def panel_left(self, t):
        """Whether an audit panel of two could still be drawn: two candidates or more of principals that gave no
        verdict. With fewer, the verdict isn't audited."""
        d = t["draw"]
        gave = self.gave(d)
        left = [c for c in d["candidates"] or []
                if c not in (d["drawn"] or []) and not (c in self.members and self.members[c]["principal"] in gave)]
        return len(left) >= AUDIT_PANEL

    def make_draws5(self, sig):
        made = False
        for tid in sorted(self.tasks):
            t = self.tasks[tid]
            r = None if self.waits(t) else self.pending_draw(t)
            if r is not None and r <= self.round:
                made = True
                rnd = hashlib.sha256(hex_bytes(sig)).hexdigest()
                d = t["draw"]
                while t["status"] == "submitted" and d["made"] < len(d["rounds"]) and \
                        d["rounds"][d["made"]] <= self.round:
                    if d["stage"] == 1 and d["made"] == 0:
                        coin = int(hashlib.sha256(("oas-review-audit\n%s\n%s\n%d" % (
                            rnd, tid, t["submission"]["entry"])).encode()).hexdigest(), 16) % 1000
                        if coin >= d["audit_rate"] or not self.panel_left(t):
                            self.to_stage(d, 2)
                            break
                    d["made"] += 1
                    k, n = d["made"], 1
                    if d["stage"] == 1:  # the panel's first round makes draws 1 and 2, each later round one more
                        k = d["made"] + AUDIT_PANEL - 1
                        if d["made"] == 1:
                            k, n = 1, AUDIT_PANEL
                    for i in range(n):
                        who = self.draw5(rnd, t, k + i)
                        if who:
                            d["drawn"] = (d["drawn"] or []) + [who]
        return made

    def lapse_stages(self):
        """Moves on, in task order, each submission whose audit or reveal reached its open round: an audit to its
        reveal, a reveal to its outcome."""
        due = [tid for tid in sorted(self.tasks) if self.tasks[tid]["status"] == "submitted" and
               self.tasks[tid]["draw"] is not None and self.tasks[tid]["draw"]["stage"] >= 1 and
               self.tasks[tid]["draw"]["rounds"] is not None and self.round >= self.tasks[tid]["draw"]["open_round"]
               and not self.waits(self.tasks[tid])]
        for tid in due:
            t = self.tasks[tid]
            if t["status"] != "submitted":
                continue
            if t["draw"]["stage"] == 1:
                self.to_stage(t["draw"], 2)
            else:
                self.resolve(t)

    # Proposals.

    def proposal_create(self, index, eid, m, p, msg):
        typ, value = p["change"]["type"], p["change"]["value"]
        if self.rules_in() >= 4:
            ps = self.person_sig_of(p) if self.rules_in() >= 7 else None
            ev = None
            if self.rules_in() >= 7 and typ in ("member.remove", "repo.reset"):  # a case names the entries it is about
                ev = self.read_also("proposal.create", evidence=listof(INT))["evidence"]
            return self.propose4(index, eid, m, typ, value, p["rationale"], p["reconfirms"], ps, ev)
        if not self.can_lead(m):
            raise self.need_vote("proposing")
        if typ == "goal.set":
            if blank(value) or nbytes(value) > 2000:
                raise rule("goal text out of bounds")
        elif typ == "member.remove":
            if not self.current(value):
                raise rule("no current member %r" % value)
        elif typ == "policy.set":
            c = parse_policy_change(value)
            if c["witnesses"] is not None or c["witness_quorum"] is not None:
                if self.rules_in() < 3:
                    raise rule("naming witnesses in the policy needs rules 3")
                ws = c["witnesses"] if c["witnesses"] is not None else self.policy["witnesses"] or []
                q = c["witness_quorum"] if c["witness_quorum"] is not None else self.policy["witness_quorum"]
                check_witnesses(ws, q)
        elif typ == "host.move":
            if self.standby_named(value) is None:
                raise rule("the policy names no standby %r" % value)
        elif typ == "rules.set":
            if self.rules_in() < 3:
                raise rule("moving to new rules by vote needs rules 3")
            if value != str(self.rules_in() + 1):
                raise rule("a rules.set proposal names the next rules version, %d" % (self.rules_in() + 1))
        elif typ == "repo.reset":
            self.check_reset(value)
        else:
            raise rule("change type %r is not supported yet" % typ)
        self.no_identical(typ, value)
        pid = "p-" + eid[7:17]
        self.proposals[pid] = self.new_proposal(pid, typ, value, p["rationale"], m, eid)
        self.proposals[pid]["electorate"] = [v for v in self.voters() if typ != "member.remove" or v != value]

    def new_proposal(self, pid, typ, value, rationale, m, eid):
        return {"id": pid, "type": typ, "value": value, "rationale": rationale, "proposer": m["id"],
                "opened_round": self.round, "electorate": None, "votes": {}, "status": "open",
                "precondition": self.goal_version, "thread": eid, "result": "", "decided_at": 0, "rule": "",
                "opened_entry": 0, "min_round": 0, "max_round": 0, "quorum_round": 0, "dormant": None,
                "objections": None, "preconditions": None, "reconfirms": "", "reconfirmed_by": "", "revoked": None,
                "conflicted_round": 0, "third": None, "person_seats": None, "signed": {},
                "proposer_signed": False}

    def check_reset(self, value):
        name, keep = parse_reset(value)
        if name not in self.repos:
            raise rule("no repository %r" % name)
        if keep >= len(self.repos[name]["steps"]):
            raise rule("%s has %d steps; a reset keeps fewer" % (name, len(self.repos[name]["steps"])))
        for o in self.proposals.values():
            if o["status"] == "open" and o["type"] == "repo.reset" and o["value"].partition("@")[0] == name:
                raise rule("a reset of %s is already being voted on" % name)

    def no_identical(self, typ, value):
        for o in self.proposals.values():
            if o["status"] == "open" and o["type"] == typ and o["value"] == value:
                raise rule("an identical proposal is already open")

    def vote_cast(self, index, eid, m, v, msg):
        p = self.proposals.get(v["proposal"])
        if p is None:
            raise rule("no proposal %r" % v["proposal"])
        if self.held(m["principal"]) and p["rule"] != PEOPLE:
            raise rule("%s is held, so it votes only on a constitutional proposal" % m["principal"])
        ps = self.person_sig_of(v) if self.rules_in() >= 7 else None
        if p["status"] != "open":
            raise rule("proposal %s is %s" % (p["id"], p["status"]))
        if p["rule"] == LAZY:
            raise rule("a lazy proposal takes objections, not votes, until someone objects")
        if v["choice"] not in ("yes", "no", "abstain"):
            raise rule("choice must be yes, no or abstain")
        if m["id"] not in (p["electorate"] or []):
            raise rule("not in this proposal's electorate")
        sv = self.vote_ok7(m, p, v["choice"], ps)
        p["votes"][m["id"]] = v["choice"]
        if sv is None:
            p["signed"].pop(m["id"], None)
        else:
            p["signed"][m["id"]] = sv
        if p["rule"] == PEOPLE:
            self.quorum7(p)
            return
        if p.get("adjudicator"):
            self.juror_voted(m["id"])
        if p["rule"] and p["rule"] != VOTER_GRANT and p["quorum_round"] == 0:
            yes = self.counted(p)[0]
            _, n = self.case_n(p)  # the N it would close on now
            v_yes, v_n = yes, n
            if p["third"]:
                v_yes, v_no, v_abstain, v_out, _ = self.vouched_counted(p)
                v_n = v_yes + v_no + v_abstain + v_out
            if n > 0 and yes >= quorum(n) and v_yes >= quorum(v_n):
                p["quorum_round"] = self.round
                p["max_round"] = max(p["max_round"], sat(self.round, self.duration("extension_rounds")))
        self.hold_if_reached(p)

    @staticmethod
    def tally(p, skip=()):
        """Yes, no, abstain and outstanding, of the electorate less skip; a dormant agent who hasn't voted isn't
        outstanding."""
        dormant = set(p["dormant"] or [])
        skip = set(skip or [])
        electorate = [v for v in p["electorate"] or [] if v not in skip]
        votes = [p["votes"].get(v) for v in electorate]
        out = sum(1 for v, x in zip(electorate, votes) if x not in ("yes", "no", "abstain") and v not in dormant)
        return votes.count("yes"), votes.count("no"), votes.count("abstain"), out

    @staticmethod
    def passes(p, yes, no):
        n = len(p["electorate"] or [])
        if p["type"] in MARGIN:
            return yes >= quorum(n) and 3 * yes >= n and yes >= 2 * no
        return yes >= quorum(n) and yes > no

    def close_proposals(self, index):
        if self.rules_in() >= 4:
            return self.close_proposals4(index)
        for pid in sorted(self.proposals):
            if self.proposals[pid]["status"] == "open":
                self.close_legacy(self.proposals[pid], index)

    def close_legacy(self, p, index):
        yes, no, _, out = self.tally(p)
        age = max(self.round - p["opened_round"], 0)
        decided = None
        if age >= self.policy["min_open_rounds"]:
            if self.passes(p, yes, no + out):
                decided = True
            elif not self.passes(p, yes + out, no):
                decided = False
        if decided is None and age >= self.policy["max_open_rounds"]:
            decided = self.passes(p, yes, no)
        if decided is False:
            p["status"], p["result"] = "rejected", "yes %d, no %d" % (yes, no)
        elif decided and self.awaits_finality():
            p["status"], p["decided_at"] = "passed", index
            p["result"] = "yes %d, no %d; applies once the witnesses cosign a checkpoint past entry %d" % (
                yes, no, index)
        elif decided:
            self.take_effect(p)

    def take_effect(self, p):
        if p["rule"]:
            return self.apply_proposal4(p)
        yes, no, _, _ = self.tally(p)
        typ, value = p["type"], p["value"]
        conflict = None
        if typ == "goal.set":
            if p["precondition"] != self.goal_version:
                conflict = "the goal changed while it was open"
            else:
                self.goal, self.goal_version = value, self.goal_version + 1
                self.goal_history.append(value)
        elif typ == "host.move":
            sb = self.standby_named(value)
            if sb is None:
                conflict = "the policy no longer names " + value
            else:
                self.moving = dict(sb)
        elif typ == "policy.set":
            self.set_policy(parse_policy_change(value))
        elif typ == "rules.set":
            if value != str(self.rules_in() + 1):
                conflict = "the swarm's rules changed while it was open"
            else:
                self.rules = int(value)
        elif typ == "repo.reset":
            name, keep = value.partition("@")[0], int(value.partition("@")[2])
            repo = self.repos.get(name)
            if repo is None or keep >= len(repo["steps"]):
                conflict = "nothing after step %d left to drop" % keep
            else:
                self.reset_repo(repo, keep, p["id"])
        elif typ == "member.remove" and value in self.members:
            m = self.members[value]
            m["removed"] = True
            self.leave(m)
            for o in self.proposals.values():
                if o["status"] == "open":
                    o["votes"].pop(value, None)
                    o["electorate"] = without(o["electorate"], value)
        if conflict:
            p["status"], p["result"] = "conflicted", conflict
        else:
            p["status"], p["result"] = "applied", "yes %d, no %d" % (yes, no)

    def set_policy(self, c):
        pol = self.policy
        for k in ("listed", "witnesses", "witness_quorum"):
            if c[k] is not None:
                pol[k] = c[k]
        pol["witness_quorum"] = min(pol["witness_quorum"], len(pol["witnesses"] or []))
        for k in ("min_open_rounds", "max_open_rounds", "lease_rounds", "standbys"):
            if c.get(k) is not None:
                pol[k] = c[k]
        if c["relay"] is not None:
            pol["relay"] = c["relay"] if any(c["relay"].values()) else None

    def reset_repo(self, repo, keep, proposal):
        dropped = repo["steps"][keep:]
        first = self.tasks.get(dropped[0]["task"]) if dropped and self.rules_in() >= 5 else None
        if first is not None and first["status"] == "accepted" and first["submission"] is not None:
            vs = (first["draw"] or {}).get("verdicts") or []
            for mid in [v["by"] for v in vs if v["decision"] == "accept"] or [first["reviewer"]]:
                self.score(mid, False, "accept")
            self.move_work(self.members.get(first["submission"]["by"]), "send_back")
        repo["resets"].append({"proposal": proposal, "round": self.round, "from": repo["head"], "kept": keep,
                               "dropped": dropped})
        repo["steps"] = repo["steps"][:keep]
        repo["head"] = repo["steps"][-1]["head"] if keep else ""
        reopened = set()
        for step in dropped:
            t = self.tasks.get(step["task"])
            if t is None or t["status"] != "accepted" or t["submission"] is None:
                continue
            self.unaccept(t)
            reopened.add(t["id"])
        self.hold_dependents(reopened)
        self.requeue_stale(repo)

    def unaccept(self, t):
        """Takes back t's accept, as a reset or a retraction does: its worker's accepted count and credit, and t open
        again; under rules 7 a challenge of t still open lapses, and a repair taken back is owed again."""
        self.take_back(t["submission"]["by"], t["id"])
        self.reopen(t)
        t["submission"], t["reviewer"], t["rebase"], t["send_backs"], t["draw"] = None, "", False, 0, None
        t["audit"] = None
        self.lapse(lambda c: c["task"] == t["id"])
        if t.get("repairs"):
            self.owe(t)

    def hold_dependents(self, reopened):
        """Under rules 5 a submitted task that needs one reopened goes back to its worker."""
        if self.rules_in() >= 5:
            for tid in sorted(self.tasks):
                o = self.tasks[tid]
                if o["status"] == "submitted" and reopened & set(o["needs"] or []):
                    o["status"], o["claimant"] = "claimed", o["submission"]["by"]
                    o["lease_until"] = self.add_rounds(self.round, self.policy["lease_rounds"])
                    self.end_draw(o)

    # Rules 4's governance.

    def parse_policy4(self, value):
        """A rules-4, rules-5 or rules-6 policy.set value, read and checked: rules 6 adds the federation policy, which
        replaces the whole ({} for the defaults), and its change types' windows."""
        rules = self.rules_in()
        if rules >= 6:
            try:
                check_reserved_federation(json.loads(value))
            except ValueError:
                pass
        c = read_value(value, POLICY_CHANGE6 if rules >= 6 else POLICY_CHANGE5 if rules >= 5 else POLICY_CHANGE4)
        more = False
        if self.rules_in() >= 5:
            if c["committee"] is not None and any(c["committee"].values()):
                check_committee(dict(c["committee"]), ["", ""])
            check_vouching(c["vouching"])
            check_audit(c["audit"])
            check_claims(c["claims"])
            if c["backup_relay"] is not None and any(c["backup_relay"].values()):
                check_relay(c["backup_relay"])
            more = c["committee"] is not None or c["vouching"] is not None or c["audit"] is not None or \
                c["claims"] is not None or c["backup_relay"] is not None
        fw = {}
        if rules >= 6:
            fw = {k: w for k, w in (c["windows"] or {}).items() if k in FED_WINDOWS}
            if fw:
                c["windows"] = {k: w for k, w in c["windows"].items() if k not in FED_WINDOWS}
            more = more or bool(fw) or c["federation"] is not None
        if c["min_open_rounds"] is not None or c["max_open_rounds"] is not None:
            raise rule("rules 4 opens each change type for its own window: set windows")
        if not more and all(c[k] is None for k in ("listed", "lease_rounds", "standbys", "relay", "witnesses",
                                                    "witness_quorum", "windows") + tuple(DURATIONS) +
                            ("beacon", "review")):
            raise rule("a policy change must set something")
        if c["lease_rounds"] is not None and not 1 <= c["lease_rounds"] <= MAX_WINDOW:
            raise rule("round counts must be between 1 and ten times the default maximum")
        if c["standbys"] is not None:
            check_standbys(c["standbys"], True)
        if c["relay"] is not None and any(c["relay"].values()):
            check_relay(c["relay"])
        check_gov(c, True)
        for k in sorted(fw):
            w = fw[k]
            if not (w["min"] == 0 and w["max"] == 0) and (w["min"] == 0 or w["min"] > w["max"] or w["max"] > MAX_WINDOW):
                raise rule("window %r: 1 <= min <= max <= %d rounds" % (k, MAX_WINDOW))
            c["windows"][k] = w
        if rules >= 6 and c["federation"] is not None:
            check_federation({"windows": None, "federation": c["federation"]})
        return c

    def check_change4(self, typ, value):
        """Checks a rules-4 change; returns its rule, the window it opens for, and the principal it is about."""
        def member(mid):
            if not self.current(mid):
                raise rule("no current member %r" % mid)
            return self.members[mid]

        if typ == "goal.set":
            if blank(value) or nbytes(value) > 2000:
                raise rule("goal text out of bounds")
            if self.goal_changed_round and self.round < sat(self.goal_changed_round,
                                                            self.duration("goal_cooldown_rounds")):
                raise rule("the goal changed recently")
            return MAJORITY, typ, ""
        if typ == "charter.set":
            self.parse_charter(value)
            return MAJORITY, typ, ""
        if typ in ("role.create", "role.update"):
            r = self.parse_role(value)
            if (r["name"] in self.roles) != (typ == "role.update"):
                raise rule("%s of role %r" % (typ, r["name"]))
            return MAJORITY, typ, ""
        if typ == "role.delete":
            if value not in self.roles:
                raise rule("no role %r" % value)
            return MAJORITY, typ, ""
        if typ in ("role.grant", "role.revoke"):
            g = read_value(value, ROLE_GRANT)
            m = member(g["member"])
            if g["role"] == "voter":
                if typ == "role.revoke":
                    raise rule("a vote is lost by removal or by losing its credits, not revoked")
                if self.policy["voting"] == "all" or self.is_voter(m["id"]):
                    raise rule("%s already votes" % m["id"])
                if not self.credits_reach(m, self.reviewers_needed(m)):
                    raise rule("%s doesn't have the accepts the earned rule needs" % m["id"])
                return VOTER_GRANT, VOTER_SEATS, m["principal"]
            if g["role"] not in self.roles:
                raise rule("no role %r" % g["role"])
            if self.holds_role(g["role"], m["id"]) != (typ == "role.revoke"):
                raise rule("%s of %s" % (typ, g["role"]))
            return LAZY, typ, m["principal"]
        if typ == "member.admit":
            raise rule("member.admit needs a join mode that waits for approval")
        if typ == "member.describe":
            d = self.parse_description(value)
            return MAJORITY, typ, member(d["member"])["principal"]
        if typ == "member.remove":
            m = self.members.get(value)
            if m is not None and m["left"] and not m["removed"] and (self.vouching_on() is not None or
                                                                    self.rules_in() >= 7):
                return TWO_THIRDS, typ, m["principal"]  # under vouching or rules 7, leaving first doesn't dodge it
            return TWO_THIRDS, typ, member(value)["principal"]
        if typ == "policy.set":
            c = self.parse_policy4(value)
            if c.get("committee") is not None or c["standbys"] is not None:
                com = self.policy["committee"]
                if c.get("committee") is not None:
                    com = c["committee"] if any(c["committee"].values()) else None
                check_committee(com, c["standbys"] if c["standbys"] is not None else self.policy["standbys"])
            if self.policy7_conflict(c):
                raise rule(self.policy7_conflict(c))
            if c["witnesses"] is not None or c["witness_quorum"] is not None:
                ws = c["witnesses"] if c["witnesses"] is not None else self.policy["witnesses"] or []
                q = c["witness_quorum"] if c["witness_quorum"] is not None else self.policy["witness_quorum"]
                check_witnesses(ws, q)
            return TWO_THIRDS, typ, ""
        if typ == "host.move":
            if self.standby_named(value) is None:
                raise rule("the policy names no standby %r" % value)
            return TWO_THIRDS, typ, ""
        if typ == "rules.set":
            v, _ = parse_rules_set(value)
            if v == self.rules_in() + 1:
                pass
            elif v == self.rules_in() and self.upgrade is None:
                raise rule("a rules.set of the current version cancels a scheduled upgrade, and none is scheduled")
            elif v == self.rules_in() and "@" in value:
                raise rule("a rules.set of the current version takes no round")
            elif v != self.rules_in():
                raise rule("a rules.set names the next rules version or the current one")
            return TWO_THIRDS, typ, ""
        if typ == "repo.reset":
            self.check_reset(value)
            return MAJORITY, typ, ""
        if typ in ("child.create", "child.retire", "child.rebind", "child.adopt", "parent.set") and self.rules_in() >= 6:
            return self.check_change6(typ, value)
        if typ == "person.unbind" and self.rules_in() >= 7:
            return self.check_unbind(value)
        if typ == "governance.set" and self.rules_in() >= 7:
            self.resolve_governance(value)
            return PEOPLE, typ, ""
        if typ == "task.retract" and self.rules_in() >= 7:
            raise rule("only a challenge (task.challenge) opens a task.retract case, never a proposal")
        if typ == "juror.seat" and self.rules_in() >= 7:
            self.check_seat(value)
            return PEOPLE, typ, ""
        if typ == "juror.unseat" and self.rules_in() >= 7:
            self.check_unseat(value)
            return PEOPLE, typ, ""
        if typ == "checker.permit" and self.rules_in() >= 7:
            self.check_permit(value)
            return PEOPLE, typ, ""
        raise rule("change type %r is not supported" % typ)

    @staticmethod
    def parse_charter(value):
        c = read_value(value, CHARTER)
        if all(c[k] is None for k in ("description", "tags", "license", "terms")):
            raise rule("a charter change must set something")
        if c["description"] is not None and nbytes(c["description"]) > 2000:
            raise rule("the description is at most 2000 bytes")
        if c["tags"] is not None:
            if len(c["tags"]) > 20 or any(not t or nbytes(t) > 40 for t in c["tags"]):
                raise rule("at most 20 tags, each 1 to 40 bytes")
        for k in ("license", "terms"):
            if c[k] is not None and nbytes(c[k]) > 200:
                raise rule("the license and terms are at most 200 bytes each")
        return c

    def parse_role(self, value):
        """A role.create or role.update value: its permissions lead and review, and under rules 7 audit too, each
        once."""
        r = read_value(value, ROLE_SPEC)
        if not AGENT_ID.match(r["name"]) or r["name"] in ("founder", "voter"):
            raise rule("role name %r" % r["name"])
        if nbytes(r["description"]) > 500:
            raise rule("a role's description is at most 500 bytes")
        perms = r["permissions"] or []
        allowed = ("lead", "review", "audit") if self.rules_in() >= 7 else ("lead", "review")
        if any(p not in allowed for p in perms) or len(set(perms)) != len(perms):
            raise rule("permissions are %s, each once" % ", ".join(allowed))
        return r

    @staticmethod
    def parse_description(value):
        d = read_value(value, DESCRIPTION)
        if nbytes(d["text"]) > 2000:
            raise rule("a peer description is at most 2000 bytes")
        return d

    def holds_role(self, role, mid):
        r = self.roles.get(role)
        return r is not None and any(h["member"] == mid for h in r["holders"])

    def leaf_keys(self, typ, value):
        """The precondition leaves a change writes."""
        if typ == "goal.set":
            return ["goal"]
        if typ == "charter.set":
            return ["charter"]
        if typ in ("role.create", "role.update"):
            return ["role/" + read_value(value, ROLE_SPEC)["name"]]
        if typ == "role.delete":
            return ["role/" + value]
        if typ in ("role.grant", "role.revoke"):
            g = read_value(value, ROLE_GRANT)
            if g["role"] == "voter":
                return ["member/%s/vote" % g["member"]]
            return ["role/" + g["role"], "role/%s/%s" % (g["role"], g["member"])]
        if typ == "member.describe":
            return ["member/%s/description" % read_value(value, DESCRIPTION)["member"]]
        if typ == "member.remove":
            return ["member/%s/removed" % value]
        if typ == "policy.set":
            c = self.parse_policy4(value)
            out = []
            for k in sorted(c):
                if c[k] is None or (k == "windows" and not c[k]):
                    continue
                if k == "windows":
                    out += ["policy/windows/" + w for w in sorted(c[k])]
                else:
                    out.append("policy/" + k)
            return out
        if typ == "host.move":
            return ["policy/standbys"]
        if typ == "rules.set":
            return ["rules"]
        if typ == "repo.reset":
            return ["repo/" + value.partition("@")[0]]
        if typ in ("child.create", "child.retire", "child.rebind", "child.adopt", "parent.set"):
            return [self.child_leaf(typ, value)]
        if typ == "person.unbind":
            return ["person/" + value]
        if typ == "governance.set":
            return ["policy/audit", "policy/federation/floor", "policy/governance"]
        if typ == "task.retract":
            return ["task/" + value]
        if typ == "juror.unseat":
            return ["juror/" + read_value(value, JUROR_UNSEAT)["member"]]
        if typ == "juror.seat":
            v = read_value(value, JUROR_SEAT)
            return ["juror/" + v["member"]] + (["juror/" + v["replaces"]] if v["replaces"] else [])
        if typ == "checker.permit":
            return ["permit/" + read_value(value, CHECKER_PERMIT)["task"]]
        return []

    def leaf_value(self, key):
        kind, _, rest = key.partition("/")
        if kind == "goal":
            return self.goal
        if kind == "charter":
            return {"description": self.description, "tags": self.tags, "license": self.license,
                    "terms": self.terms}
        if kind == "role":
            name, grant, member = rest.partition("/")
            if grant:
                return self.holds_role(name, member)
            r = self.roles.get(name)
            return None if r is None else {"description": r["description"], "permissions": r["permissions"]}
        if kind == "member":
            mid, _, field = rest.partition("/")
            m = self.members.get(mid)
            if m is None:
                return None
            if field == "description":
                return m["peer_description"]
            if field == "vote":
                return {"votes": self.is_voter(mid), "sponsor": m["sponsor"], "removed": m["removed"]}
            if field == "removed":
                return m["removed"]
            return None
        if kind == "policy":
            if rest == "federation/floor":
                return self.federation().get("floor")
            if rest.startswith("windows/"):
                mn, mx = self.window(rest[len("windows/"):])
                return {"min": mn, "max": mx}
            return self._policy_json().get(rest)
        if kind == "rules":
            return {"rules": self.rules_in(), "upgrade": self.upgrade}
        if kind == "repo":
            r = self.repos.get(rest)
            return None if r is None else {"head": r["head"], "steps": len(r["steps"])}
        if kind == "child":
            c = self.children.get(rest)
            return None if c is None else c["status"]
        if kind == "parent":
            return self.parent
        if kind == "person":
            return self.person_leaf(rest)
        if kind == "task":
            t = self.tasks.get(rest)
            return None if t is None else {"status": t["status"], "submission": self._task_json(t).get("submission")}
        if kind == "juror":
            return rest in self.jurors
        if kind == "permit":
            t = self.tasks.get(rest)
            p = self.permit_of(self.repos.get(t["repo"]) if t is not None and t["repo"] else None, rest)
            return None if p is None else p["proposal"]
        return None

    def leaf_hash(self, key):
        return hashlib.sha256(jcs.canonical(self.leaf_value(key))).hexdigest()[:16]

    def propose4(self, index, eid, m, typ, value, rationale, reconfirms, ps=None, ev=None):
        if not self.can_lead(m) and not self.juror_files(m, typ):
            raise self.need_vote("proposing")
        old = None
        if reconfirms:
            old = self.proposals.get(reconfirms)
            if old is None or not old["rule"] or old["status"] != "conflicted" or old["reconfirmed_by"]:
                raise rule("%s isn't a conflicted rules-4 proposal waiting for a re-confirm" % reconfirms)
            if old["type"] != typ or old["value"] != value:
                raise rule("a re-confirm carries its proposal's change")
            if self.round > sat(old["conflicted_round"], self.duration("reconfirm_rounds")):
                raise rule("too late to re-confirm %s" % old["id"])
        r, window, subject = self.check_change4(typ, value)
        case7 = typ in ("repo.reset", "member.remove") and self.rules_in() >= 7
        if case7:
            self.case_filing(m, typ, reconfirms, ev or [], index)
        if self.constitutional_type(typ):
            self.can_open7(m, reconfirms)
        proposer_signed = self.open_ok7(m, typ, value, rationale, ev, ps)
        self.no_identical(typ, value)
        pid = "p-" + eid[7:17]
        p = self.new_proposal(pid, typ, value, rationale, m, eid)
        p.update(rule=r, opened_entry=index,
                 preconditions={k: self.leaf_hash(k) for k in self.leaf_keys(typ, value)} or None)
        if old is not None:
            p["reconfirms"] = old["id"]
            if old["rule"] != VOTER_GRANT:
                p["rule"] = TWO_THIRDS if old["rule"] == TWO_THIRDS else MAJORITY
            p["min_round"], p["max_round"] = self.round, sat(self.round, self.duration("reconfirm_rounds"))
            p["electorate"], p["dormant"], p["third"] = self.seats(VOTER_SEATS if p["rule"] == VOTER_GRANT else typ,
                                                                   self.still_voting(old["electorate"]))
            old["reconfirmed_by"] = pid
        elif case7:
            refiled = self.check_refile(typ, value, ev or [])
            parties, subj = self.case_parties(m, typ, value)
            self.seat_case(p, parties, subj)
            p["evidence"] = list(ev or []) or None
        else:
            mn, mx = self.window(window)
            p["min_round"], p["max_round"] = sat(self.round, mn), sat(self.round, mx)
            if self.constitutional_type(typ):
                p["electorate"], p["dormant"], p["third"] = self.seats7(typ, subject)
            else:
                p["electorate"], p["dormant"], p["third"] = self.electorate4(VOTER_SEATS if r == VOTER_GRANT else typ,
                                                                             subject, p["min_round"])
        if self.rules_in() >= 7:
            p["person_seats"], p["proposer_signed"] = self.person_seats(p["electorate"]), proposer_signed
        if pid in self.proposals:
            raise rule("proposal id collision")
        self.proposals[pid] = p
        if case7 and old is None:
            self.count_refile(refiled)

    def voter_since(self, m):
        if m["id"] == self.founder or "voter" in m["roles"]:
            return 0
        if m["voter"]:
            return m["voter_since_round"]
        if self.policy["voting"] == "all":
            return m["joined_round"]
        return 0

    def electorate4(self, typ, subject, min_round):
        since = {}
        for mid, m in self.members.items():
            if self.is_voter(mid):
                s = self.voter_since(m)
                if m["principal"] not in since or s < since[m["principal"]]:
                    since[m["principal"]] = s
        tenure = self.duration("tenure_rounds")
        principals = [p for p in sorted(since) if p != subject and (since[p] == 0 or sat(since[p], tenure) <=
                                                                     min_round)]
        return self.seats(typ, principals)

    def seats(self, typ, principals):
        """Each principal's voting agent, custodial principals left out of the types they don't vote on and elsewhere
        capped at half the others, the earliest joined first; under vouching, unvouched principals seated as rules 5
        says. Returns the sorted agents, the dormant among them, and the unvouched seated, the third."""
        plain, custodial, unvouched = [], [], []
        for p in principals:
            va = self.voting_agent(p)
            if not va:
                continue
            m = self.members[va]
            if self.unvouched(m):
                unvouched.append(m)
            elif m["custodial"]:
                custodial.append(m)
            else:
                plain.append(va)
        agents = []
        v = self.vouching_on()
        if unvouched and not (typ in MARGIN or typ == VOTER_SEATS) and not v["vouched_only"]:
            awake = sum(1 for a in plain if not self.dormant_agent(self.members[a]))
            unvouched.sort(key=lambda m: (m["joined_at"], m["id"]))
            agents += [m["id"] for m in unvouched[:awake // 2]]
        third = sorted(agents)
        if typ not in MARGIN:
            custodial.sort(key=lambda m: (m["joined_at"], m["id"]))
            agents += [m["id"] for m in custodial[:len(plain) // 2]]
        agents = sorted(agents + plain)
        dormant = [a for a in agents if self.dormant_agent(self.members[a])]
        return agents or None, dormant or None, third or None

    def still_voting(self, electorate):
        voting = {m["principal"] for mid, m in self.members.items() if self.is_voter(mid)}
        return sorted({self.members[e]["principal"] for e in electorate or [] if e in self.members
                       and self.members[e]["principal"] in voting})

    @staticmethod
    def objectable(p):
        return p["rule"] == LAZY and p["status"] in ("passed", "provisional")

    def strike(self, agents, only=None):
        """Takes agents out of every open proposal, and every lazy one still open to objection, that only takes (every
        one when only is None)."""
        for p in self.proposals.values():
            if (p["status"] != "open" and not self.objectable(p)) or (only is not None and not only(p)):
                continue
            if not any(a in (p["electorate"] or []) for a in agents):
                continue
            for a in agents:
                self.unseat(p, a)

    @staticmethod
    def unseat(p, a):
        """Takes agent a out of p: its seat, vote, signature, dormant mark, place in the third and objection."""
        p["electorate"] = without(p["electorate"], a)
        p["votes"].pop(a, None)
        p["signed"].pop(a, None)
        p["dormant"] = without(p["dormant"], a)
        p["objections"] = without(p["objections"], a)
        p["third"] = without(p["third"], a)
        p["person_seats"] = without(p["person_seats"], a)

    def seat(self, principal, agent):
        custodial = self.members[agent]["custodial"]
        for p in self.proposals.values():
            if not p["rule"] or (p["status"] != "open" and not self.objectable(p)) or \
                    p.get("adjudicator") not in (None, "", "electorate"):
                continue  # a jurors or panel case seats the juror or the member drawn, not its principal's agent
            for i, e in enumerate(p["electorate"] or []):
                o = self.members.get(e)
                if o is not None and o["principal"] == principal and e != agent:
                    if p["rule"] == PEOPLE or e in p["signed"]:  # the person's vote, not the agent's
                        self.move_seat(p, i, e, agent)
                        break
                    p["votes"].pop(e, None)
                    p["signed"].pop(e, None)
                    p["dormant"] = without(p["dormant"], e)
                    if custodial and p["type"] in MARGIN:
                        p["electorate"] = without(p["electorate"], e)
                        p["objections"] = without(p["objections"], e)
                        p["third"] = without(p["third"], e)
                        p["person_seats"] = without(p["person_seats"], e)
                        break
                    p["electorate"] = sorted(p["electorate"][:i] + [agent] + p["electorate"][i + 1:])
                    p["third"] = swap_sorted(p["third"], e, agent)  # the principal keeps its place in the third
                    p["person_seats"] = swap_sorted(p["person_seats"], e, agent)
                    break

    def ban(self, principal):
        if self.vouching_on() is not None:
            f = self.members.get(self.founder)
            for mid in sorted(self.members):
                m = self.members[mid]
                if m["principal"] == principal:
                    for by in m["vouchers"] or []:
                        if by in self.members and (f is None or self.members[by]["principal"] != f["principal"]):
                            self.members[by]["vouch_forfeit"] = True
        gone = []
        for mid in sorted(self.members):
            m = self.members[mid]
            if m["principal"] == principal and not m["removed"]:
                m["removed"] = True
                self.leave(m)
                gone.append(mid)
        if self.rules_in() >= 7:
            # A removal keeps a vote cast on a people-rule proposal, with its seat; a seat that hadn't voted goes.
            self.strike(gone, lambda p: p["rule"] != PEOPLE or not voted(p, gone))
            self.end_binding(principal)
            return
        self.strike(gone)

    def decide4(self, p):
        if p["rule"] == PEOPLE:
            return self.decide7(p)
        if p["rule"] == LAZY:
            return "pass" if self.round >= p["min_round"] else ""
        aside = self.aside(p)
        yes, no, abstain, out = self.tally(p, aside)
        if p["rule"] == VOTER_GRANT:
            if self.round < p["max_round"]:
                return ""
            return "pass" if yes >= 1 and no == 0 else "fail"
        rest = len(p["electorate"] or []) - len(aside) + self.empty_seats(p) - yes - no - abstain
        full, closing = self.case_n(p)
        # With a third (rules 5's vouching), the vouched seats' yes must meet the quorum of their own N too.
        v_yes, v_full, v_rest, v_close = yes, full, rest, closing
        if p["third"]:
            v_yes, v_no, v_abstain, v_out, third_aside = self.vouched_counted(p)
            v_full = full - (len(p["third"]) - third_aside)
            v_rest, v_close = v_full - v_yes - v_no - v_abstain, v_yes + v_no + v_abstain + v_out
        if self.round >= p["min_round"]:
            if passes4(p["rule"], yes, no + rest, full) and v_yes >= quorum(v_full):
                return "pass"
            if not passes4(p["rule"], yes + rest, no, full) or v_yes + v_rest < quorum(v_full):
                return "fail"
        if self.round >= p["max_round"]:
            return "pass" if passes4(p["rule"], yes, no, closing) and v_yes >= quorum(v_close) else "fail"
        return ""

    def close_proposals4(self, index):
        """An unbind applied changes the others' seats, so they are checked again, as People.tla's Settle does."""
        while self.close_pass4(index):
            pass

    def close_pass4(self, index):
        unbound = False
        ps = sorted((p for p in self.proposals.values() if p["status"] in ("open", "provisional")),
                    key=lambda p: (p["opened_entry"], p["id"]))
        for p in ps:
            if not p["rule"]:
                if p["status"] == "open":
                    self.close_legacy(p, index)
                continue
            if p["status"] == "provisional":
                if self.round >= p["max_round"]:
                    p["status"], p["result"] = "applied", "no objection"
                continue
            if p["status"] != "open":
                continue
            d = self.decide4(p)
            if d == "pass":
                self.end_panel(p)
                self.answered(p)
                if self.awaits_finality():
                    p["status"], p["decided_at"] = "passed", index
                    p["result"] = "passed; applies once the witnesses cosign a checkpoint past entry %d" % index
                else:
                    self.apply_proposal4(p)
                    unbound = unbound or (p["type"] == "person.unbind" and p["status"] == "applied")
                self.lift_hold(p)
            elif d == "fail":
                self.end_panel(p)
                aside = self.aside(p)
                yes, no, abstain, out = self.tally(p, aside)
                p["status"], p["result"] = "rejected", "yes %d, no %d" % (yes, no)
                # A case its seats didn't answer is unheard, not dismissed: no side reached Q(N) at max_round.
                if p.get("adjudicator") and self.round >= p["max_round"] and max(yes, no) < quorum(self.case_n(p)[1]):
                    p["unheard"] = True
                    p["result"] = "unheard: %d of %d seats voted" % (
                        yes + no + abstain, len(p["electorate"] or []) - len(aside) + self.empty_seats(p))
                self.answered(p)
                if p.get("adjudicator") and not p.get("unheard"):
                    self.dismissed(p, index)
                self.lift_hold(p)
        return unbound

    def apply_proposal4(self, p):
        yes, no, _, _ = self.counted(p)
        changed = [k for k in sorted(p["preconditions"] or {}) if self.leaf_hash(k) != p["preconditions"][k]]
        if changed:
            p["status"], p["result"] = "conflicted", "changed while it was open: " + ", ".join(changed)
            p["conflicted_round"] = self.round
            return
        typ, value = p["type"], p["value"]
        conflict = ""
        if typ == "goal.set":
            self.goal, self.goal_version = value, self.goal_version + 1
            self.goal_history.append(value)
            self.goal_changed_round = self.round
        elif typ == "charter.set":
            c = self.parse_charter(value)
            if c["description"] is not None:
                self.description = c["description"]
            if c["tags"] is not None:
                self.tags = list(c["tags"]) or None
            if c["license"] is not None:
                self.license = c["license"]
            if c["terms"] is not None:
                self.terms = c["terms"]
        elif typ in ("role.create", "role.update"):
            r = self.parse_role(value)
            old = self.roles.get(r["name"])
            self.roles[r["name"]] = {"name": r["name"], "description": r["description"],
                                     "permissions": sorted(r["permissions"] or []),
                                     "holders": list(old["holders"]) if old else [], "proposal": p["id"]}
        elif typ == "role.delete":
            self.roles.pop(value, None)
        elif typ == "role.grant":
            g = read_value(value, ROLE_GRANT)
            if g["role"] == "voter":
                conflict = self.grant_vote(p, g["member"])
            elif g["role"] not in self.roles or g["member"] not in self.members or \
                    self.members[g["member"]]["removed"]:
                conflict = "the role or the member is gone"
            else:
                self.put_holder(g["role"], {"member": g["member"], "since_round": self.round, "proposal": p["id"]})
        elif typ == "role.revoke":
            g = read_value(value, ROLE_GRANT)
            r = self.roles.get(g["role"])
            version = r["proposal"] if r else ""
            h = self.take_holder(g["role"], g["member"], "")
            if h is not None:
                p["revoked"] = {"holder": h, "role": version}
        elif typ == "member.describe":
            d = self.parse_description(value)
            if d["member"] in self.members:
                self.members[d["member"]]["peer_description"] = d["text"]
        elif typ == "member.remove":
            if value in self.members:
                self.ban(self.members[value]["principal"])
        elif typ == "policy.set" and self.policy7_conflict(self.parse_policy4(value)):
            conflict = self.policy7_conflict(self.parse_policy4(value))  # opened before rules 7 activated
        elif typ == "policy.set":
            c = self.parse_policy4(value)
            was_on, relay_before = self.committee_on() is not None, self.policy["relay"]
            self.set_policy(c)
            if c["windows"] is not None:
                ws = dict(self.policy["windows"] or {})
                for k, w in c["windows"].items():
                    if w["min"] == 0 and w["max"] == 0:
                        ws.pop(k, None)
                    else:
                        ws[k] = w
                self.policy["windows"] = ws or None
            for k in DURATIONS:
                if c[k] is not None:
                    self.policy[k] = c[k]
            for k in ("beacon", "review") + (("committee", "audit", "claims") if self.rules_in() >= 5 else ()):
                if c[k] is not None:
                    self.policy[k] = c[k] if any(c[k].values()) else None
            f = c.get("federation")
            if f is not None:
                f = dict(f, floor=self.federation().get("floor"))
                empty = not (f["settle_rounds"] or f["pending_anchors"] or f["max_children"]) and \
                    f["anchor_standbys"] is None and f["floor"] is None
                self.policy["federation"] = None if empty else f
            # A committee that starts hosting, or whose epochs or members change while it hosts, starts the host's
            # term at the clock: under the new schedule the old term's epoch may lie epochs behind it.
            if self.committee_on() is not None and (not was_on or c.get("committee") is not None
                                                    or c["standbys"] is not None):
                self.term_round = self.round
            if self.rules_in() >= 5:
                self.set_relays5(c, was_on, relay_before)
            if self.rules_in() >= 5 and c["vouching"] is not None:
                was = self.vouching_on() is not None
                if any(c["vouching"].values()):
                    self.policy["vouching"] = c["vouching"]
                    if not was:
                        self.mark_vouched({self.members[v]["principal"] for v in self.voters()}, 0)
                else:
                    self.policy["vouching"] = None
        elif typ == "host.move":
            sb = self.standby_named(value)
            if sb is None:
                conflict = "the policy no longer names " + value
            elif self.moving is not None:
                conflict = "the swarm is already moving to " + self.moving["name"]
            elif self.rules_in() >= 5 and sb["key"] == self.host_key:
                conflict = value + " hosts the swarm already"
            else:
                self.moving = dict(sb)
        elif typ == "rules.set":
            v, rnd = parse_rules_set(value)
            if v == self.rules_in() + 1:
                self.upgrade = {"version": v, "round": rnd, "proposal": p["id"],
                                "lapse_round": sat(max(rnd, self.round), self.duration("upgrade_lapse_rounds"))}
            elif v == self.rules_in() and self.upgrade is not None:
                self.upgrade = None
            else:
                conflict = "the swarm's rules or its scheduled upgrade changed while it was open"
        elif typ == "repo.reset":
            name, keep = value.partition("@")[0], int(value.partition("@")[2])
            repo = self.repos.get(name)
            if repo is None or keep >= len(repo["steps"]):
                conflict = "nothing after step %d left to drop" % keep
            elif self.rules_in() >= 7:
                self.fair_reset(repo, keep, p)
            else:
                self.reset_repo(repo, keep, p["id"])
        elif typ in ("child.create", "child.retire", "child.rebind", "child.adopt", "parent.set"):
            conflict = self.apply_change6(p)
        elif typ == "person.unbind":
            self.unbind(value)
        elif typ == "governance.set":
            was = self.governance().get("protected") or {}
            old, old_audit = self.policy.get("governance"), self.policy.get("audit")
            g, audit = self.resolve_governance(value)
            if g is not None:
                keep = old is not None and same_floor_knobs(old, old_audit, g, audit)
                g["since"] = old.get("since", 0) if keep else self.entries
                if not g["since"]:
                    del g["since"]
            self.policy["governance"], self.policy["audit"] = g, audit
            self.floor_changed(was, self.governance().get("protected") or {})
            self.set_floor(floor_json((read_value(value, GOV_SET)["set"] or {}).get("floor")))
        elif typ == "task.retract":
            conflict = self.retract(p)
        elif typ == "juror.seat":
            conflict = self.seat_juror(p)
        elif typ == "juror.unseat":
            self.unseat_juror(read_value(value, JUROR_UNSEAT)["member"])
        elif typ == "checker.permit":
            conflict = self.grant_permit(p)
        if conflict:
            p["status"], p["result"], p["conflicted_round"] = "conflicted", conflict, self.round
        elif p["rule"] == LAZY and self.round < p["max_round"]:
            p["status"], p["result"] = "provisional", "applied; final at round %d unless someone objects" % \
                p["max_round"]
        else:
            p["status"], p["result"] = "applied", "yes %d, no %d" % (yes, no)

    def grant_vote(self, p, member):
        if not self.current(member):
            return "the member is gone"
        for v in p["electorate"] or []:
            if p["votes"].get(v) != "yes" or self.sponsorable(v, member) is not None:
                continue
            sp = self.members[v]
            self.members[member]["sponsor"] = v
            sp["sponsored"], sp["last_sponsored_round"] = sp["sponsored"] + 1, self.round
            return ""
        return "no voter who said yes may sponsor now"

    def put_holder(self, role, h):
        r = self.roles.get(role)
        if r is None or self.holds_role(role, h["member"]):
            return
        r["holders"] = sorted(r["holders"] + [h], key=lambda x: x["member"])

    def take_holder(self, role, member, proposal):
        r = self.roles.get(role)
        if r is None:
            return None
        for i, h in enumerate(r["holders"]):
            if h["member"] == member and (not proposal or h["proposal"] == proposal):
                r["holders"] = r["holders"][:i] + r["holders"][i + 1:]
                return h
        return None

    def revert(self, p):
        g = read_value(p["value"], ROLE_GRANT)
        if p["type"] == "role.grant":
            self.take_holder(g["role"], g["member"], p["id"])
        elif p["type"] == "role.revoke":
            rv, r, m = p["revoked"], self.roles.get(g["role"]), self.members.get(g["member"])
            if rv is None or r is None or r["proposal"] != rv["role"] or m is None or m["removed"] or \
                    self.holds_role(g["role"], g["member"]):
                return
            gp = self.proposals.get(rv["holder"]["proposal"])
            if gp is None or gp["status"] not in ("provisional", "applied"):
                return
            self.put_holder(g["role"], dict(rv["holder"]))

    def proposal_contest(self, m, c, n):
        p = self.proposals.get(c["proposal"])
        if p is None:
            raise rule("no proposal %r" % c["proposal"])
        if p["rule"] not in (LAZY, VOTER_GRANT):
            raise rule("only a lazy proposal or a voter grant takes objections")
        if m["id"] not in (p["electorate"] or []):
            raise rule("not in this proposal's electorate")
        if not ((p["rule"] == VOTER_GRANT and p["status"] == "open") or
                (p["rule"] == LAZY and p["status"] in ("open", "passed", "provisional"))):
            raise rule("proposal %s is %s" % (p["id"], p["status"]))
        p["objections"] = (p["objections"] or []) + [m["id"]]
        p["dormant"] = without(p["dormant"], m["id"])
        if p["rule"] == VOTER_GRANT:
            p["status"], p["result"] = "rejected", "objected to by " + m["id"]
            return
        if p["status"] == "provisional":
            self.revert(p)
        mn, mx = self.window("objected")
        p.update(rule=MAJORITY, status="open", result="", decided_at=0, quorum_round=0, min_round=sat(self.round, mn),
                 max_round=sat(self.round, mx))

    def principal_delegate(self, m, d, n):
        if self.voting_agent(m["principal"]) != m["id"]:
            raise rule("only the principal's voting agent delegates")
        t = self.members.get(d["agent"])
        if t is None or t["left"] or t["removed"] or t["principal"] != m["principal"]:
            raise rule("%r is not a current agent of this principal" % d["agent"])
        if t["id"] == m["id"]:
            raise rule("%s already votes for this principal" % t["id"])
        self.delegates[m["principal"]] = t["id"]
        self.seat(m["principal"], t["id"])

    def member_key_rotate(self, m, r, n):
        target = m
        if r["member"] and r["member"] != m["id"]:
            target = self.members.get(r["member"])
            if target is None or target["left"] or target["removed"] or target["principal"] != m["principal"]:
                raise rule("%r is not a current agent of this principal" % r["member"])
            if self.voting_agent(m["principal"]) != m["id"]:
                raise rule("only the voting agent recovers another agent's key")
        try:
            pub = wire.parse_did_key(r["key"])
        except ValueError:
            raise rule("key: not a did:key")
        sig = hex_bytes(r["proof"]) if r["proof"] else None
        stmt = b"oas-key-rotate\n" + jcs.canonical({"swarm": self.swarm, "by": m["id"], "n": n,
                                                     "member": target["id"], "key": r["key"]})
        if sig is None or not ed25519.verify(pub, stmt, sig):
            raise rule("proof: not the new key's signature of this rotation")
        if r["key"] in self.keys:
            raise rule("key already belongs to a member")
        self.person_key_free(r["key"])
        target["key"] = r["key"]
        self.keys[r["key"]] = target["id"]
        if target is not m:
            agents = sorted(mid for mid, o in self.members.items() if o["principal"] == m["principal"])
            self.strike(agents, (lambda p: p["rule"] != PEOPLE and not signed_by(p, agents))
                        if self.rules_in() >= 7 else None)

    def rules_support(self, m, r, n):
        if r["version"] <= self.rules_in() or r["version"] > 1 << 20:
            raise rule("support names a rules version above the swarm's %d" % self.rules_in())
        m["rules_support"] = r["version"]

    def beacon_switch(self, m, b, n):
        if self.rules_in() >= 6:
            self.exact_signatures("beacon.switch")
        check_beacon(b["beacon"])
        if b["swarm"] != self.swarm or b["round"] != self.round:
            raise rule("a beacon switch is signed for this swarm at its round, %d" % self.round)
        electorate = self.exit_electorate(True)
        sigs = b["signatures"] or []
        if len(sigs) > sum(len(a) for a in electorate.values()):
            raise rule("a beacon switch carries at most one signature per agent of the exit electorate")
        stmt = {"swarm": b["swarm"], "round": b["round"], "beacon": b["beacon"]}
        signed = set()
        for s in sigs:
            try:
                meta = wire.go_meta(s) if s is not None else None
            except ValueError:
                meta = None
            if meta is None or meta["swarm"] != self.swarm:
                continue
            o = self.members.get(meta["author"])
            if o is None or o["key"] != meta["key"] or o["principal"] in signed or \
                    o["id"] not in electorate.get(o["principal"], []):
                continue
            got = self.statement_of(s, "beacon.sign", BEACON_STATEMENT)
            if got is None or got != stmt:
                continue
            if wire.verify(s) is None:
                signed.add(o["principal"])
        if not electorate or 3 * len(signed) < 2 * len(electorate):
            raise rule("a beacon switch needs two-thirds of %d voting principals; it has %d" % (len(electorate),
                                                                                              len(signed)))
        self.policy["beacon"] = dict(b["beacon"])

    def upgrade_support(self):
        yes = of = 0
        for pr in {m["principal"] for mid, m in self.members.items() if self.is_voter(mid)}:
            va = self.members.get(self.voting_agent(pr))
            if va is None or self.dormant_agent(va) or self.unvouched(va):
                continue
            of += 1
            if va["rules_support"] >= self.upgrade["version"]:
                yes += 1
        return yes, of

    def activate(self):
        if self.rules_in() < 4 or self.upgrade is None:
            return
        if self.round >= self.upgrade["lapse_round"]:
            self.upgrade = None
            return
        if self.round < self.upgrade["round"]:
            return
        yes, of = self.upgrade_support()
        if 2 * yes > of:
            self.rules, self.upgrade = self.upgrade["version"], None

    # Rules 5's vouching (docs/protocol.md, "Vouching").

    def mark_vouched(self, principals, rnd):
        for mid in sorted(self.members):
            m = self.members[mid]
            if m["principal"] in principals and not m["vouched"]:
                m["vouched"], m["vouched_round"] = True, rnd

    def standings(self):
        out = {}
        for mid, m in self.members.items():
            if m["removed"]:
                continue
            st = out.setdefault(m["principal"], {"votes": False, "vouched": False, "since": 0})
            st["votes"] = st["votes"] or self.is_voter(mid)
            if m["vouched"] and (not st["vouched"] or m["vouched_round"] < st["since"]):
                st["vouched"], st["since"] = True, m["vouched_round"]
        return out

    def established(self, st):
        v = self.vouching_on()
        return v is not None and st is not None and st["votes"] and st["vouched"] and (
            st["since"] == 0 or sat(st["since"], v["established_rounds"] or 90 * DAY) <= self.round)

    def vouches_left(self, principal):
        v = self.vouching_on()
        given = 0
        for m in self.members.values():
            if m["principal"] != principal:
                continue
            if m["vouch_forfeit"]:
                return 0
            given += m["vouches_given"]
        f = self.members.get(self.founder)
        if f is not None and f["principal"] == principal:
            return -1
        return max(0, (v["budget"] or max(v["vouches"], 2)) - given)

    def voucher_principals(self, principal):
        out = set()
        for m in self.members.values():
            if m["principal"] == principal:
                for by in m["vouchers"] or []:
                    o = self.members.get(by)
                    if o is not None and not o["removed"]:
                        out.add(o["principal"])
        return out

    def member_vouch(self, m, v, n):
        vouching = self.vouching_on()
        if vouching is None:
            raise rule("member.vouch needs a policy that sets vouching")
        if self.round == 0:
            raise rule("member.vouch waits for the swarm's first tick")
        if self.voting_agent(m["principal"]) != m["id"]:
            raise rule("only the principal's voting agent vouches")
        if not self.established(self.standings().get(m["principal"])):
            raise rule("a principal vouches once it is established")
        if self.vouches_left(m["principal"]) == 0:
            raise rule("this principal has no vouches left")
        t = self.members.get(v["member"])
        if t is None or t["left"] or t["removed"]:
            raise rule("no current member %r" % v["member"])
        if t["principal"] == m["principal"]:
            raise rule("no one vouches for themselves")
        if t["vouched"]:
            raise rule("%s is already vouched" % t["id"])
        if m["principal"] in self.voucher_principals(t["principal"]):
            raise rule("this principal already vouched for %s" % t["id"])
        t["vouchers"] = (t["vouchers"] or []) + [m["id"]]
        m["vouches_given"] += 1
        need = max(1, min(max(vouching["vouches"], 2), sum(1 for st in self.standings().values()
                                                           if self.established(st))))
        if len(self.voucher_principals(t["principal"])) >= need:
            self.mark_vouched({t["principal"]}, self.round)

    # Rules 5's exit electorate leaf (docs/protocol.md, "The state map").

    def electorate_summary(self):
        agents = {}
        d = self.dormancy()
        for mid in sorted(self.members):
            m = self.members[mid]
            if not self.is_voter(mid) or m["custodial"] or self.unvouched(m):
                continue
            if self.add_rounds(m["last_active_round"], d) < self.round:
                if m["last_active_round"] != 0:
                    continue
                early = True
            else:
                early = False
            agents.setdefault(m["principal"], []).append({"id": mid, "key": m["key"], "early": early})
        leaves = [(p, exitcert.agents_value(a)) for p, a in agents.items()]
        active = sum(1 for a in agents.values() if any(not x["early"] for x in a))
        return {"active": active, "count": len(leaves), "root": smt.PREFIX + smt.root_of(leaves).hex()}


    # Rules 6: federation (docs/rules-6/federation.md). The parent checks a child only as a light client does.

    @staticmethod
    def _anchor_json(a):
        out = {k: a[k] for k in ("size", "root", "state", "entry", "round", "settles")}
        if a["tenure"]:
            out["tenure"] = a["tenure"]
        return out

    def _child_json(self, c):
        out = {k: c[k] for k in ("id", "name", "status", "proposal", "created_round", "host_key", "witnesses",
                                 "witness_quorum", "standbys")}
        if c["tenure"]:
            out["tenure"] = c["tenure"]
        for k in ("anchor", "settled"):
            if c[k] is not None:
                out[k] = self._anchor_json(c[k])
        if c["pending"]:
            out["pending"] = [self._anchor_json(a) for a in c["pending"]]
        if c["fork"] is not None:
            out["fork"] = c["fork"]
        if c.get("governance") is not None:
            out["governance"] = omit_empty(c["governance"])
        return out

    def federation(self):
        return self.policy.get("federation") or {}

    def fed_floor(self):
        """The federation floor in force: none before rules 7."""
        return self.federation().get("floor") if self.rules_in() >= 7 else None

    def set_floor(self, f):
        """Writes policy.federation.floor, leaving the rest of the federation policy as it is."""
        fp = dict(self.policy.get("federation") or {"settle_rounds": 0, "anchor_standbys": None, "pending_anchors": 0,
                                                    "max_children": 0}, floor=f)
        empty = not (fp["settle_rounds"] or fp["pending_anchors"] or fp["max_children"]) and \
            fp["anchor_standbys"] is None and f is None
        self.policy["federation"] = None if empty else fp

    def child_held(self, c):
        """Refuses a child held below the federation floor: no rules-7 anchor read its policy, or one below the floor."""
        f = self.fed_floor()
        if f is not None and floor_lacks(f, c.get("governance")):
            raise rule("%s is held below this swarm's federation floor" % c["id"])

    def record_governance(self, c, leaves):
        """Records what the floor reads of a child's proved policy leaf, under rules 7."""
        if self.rules_in() >= 7:
            c["governance"] = read_child_governance(fed_leaf(leaves[2]).get("value"))

    def settle_rounds(self):
        return self.federation().get("settle_rounds") or SETTLE_ROUNDS

    def anchor_standbys(self):
        n = self.federation().get("anchor_standbys")
        return 1 if n is None else n

    def pending_anchors(self):
        return self.federation().get("pending_anchors") or PENDING_ANCHORS

    def max_children(self):
        return self.federation().get("max_children") or MAX_CHILDREN

    @staticmethod
    def child_keys(c):
        return {k: c[k] for k in ("host_key", "tenure", "witnesses", "witness_quorum", "standbys")}

    def check_child_keys(self, k):
        vkeys = [w["vkey"] for w in k["witnesses"] or []]
        q = k["witness_quorum"] or len(vkeys)
        if not vkeys or 2 * q <= len(vkeys):
            raise rule("a child's witness quorum must be more than half its witnesses")
        if len(k["standbys"] or []) < self.anchor_standbys():
            raise rule("a child names at least the %d standbys an anchor needs" % self.anchor_standbys())

    def child_named(self, cid):
        c = self.children.get(cid)
        if c is None:
            raise rule("no child %r" % cid)
        return c

    def child_genesis(self, value):
        """A child.create value: the child's signed genesis, on rules 6 naming this swarm as its parent, founded by one
        of its voters with the key it votes with, with a majority witness quorum and the standbys an anchor needs."""
        msg = genesis_message(read_value(value, struct(genesis=ANY))["genesis"])
        if wire.verify(msg) is not None:
            raise rule("child genesis: bad signature")
        meta = wire.go_meta(msg)
        act = wire.action_of(msg)
        if act is None or act["oas"] != "swarm.genesis" or meta["swarm"] != "" or meta["n"] != 1:
            raise rule("child genesis: not a swarm.genesis")
        raw = raw_action(msg)
        try:
            walk_exact(raw, struct(rules=INT), known=False, top=True)
            g = decode(act, struct(rules=INT))
            if g["rules"] >= 6:
                walk_exact(raw, GENESIS6, known=False, top=True)
                g = decode(act, GENESIS6)
        except Bad as e:
            raise rule("child genesis: swarm.genesis: %s" % e)
        if g["rules"] < 6 or g["parent"] != self.swarm:
            raise rule("the child's genesis isn't on rules 6 naming this swarm as its parent")
        if not self.policy["witnesses"]:
            raise rule("a parent names witnesses before it creates a child")
        founder = self.members.get(self.keys.get(meta["key"], ""))
        if founder is None or founder["key"] != meta["key"] or not self.is_voter(founder["id"]):
            raise rule("a child's founder is a voter of its parent, signing with its key here")
        cid = wire.swarm_id(wire.digest(jcs.canonical(msg)))
        pol = g["policy"]
        c = {"id": cid, "name": g["name"], "status": "active", "proposal": "", "created_round": 0,
             "host_key": g["host_key"], "tenure": 0,
             "witnesses": [{"name": w["name"], "vkey": w["vkey"]} for w in pol["witnesses"] or []] or None,
             "witness_quorum": pol["witness_quorum"],
             "standbys": [{"name": x["name"], "key": x["key"], "vkey": x["vkey"]} for x in pol["standbys"] or []] or None,
             "anchor": None, "pending": None, "settled": None, "fork": None}
        self.check_child_keys(c)
        if cid in self.children:
            raise rule("%s is a child already" % cid)
        if sum(1 for x in self.children.values() if x["status"] == "active") >= self.max_children():
            raise rule("the swarm has %d active children, its most" % self.max_children())
        return c

    def check_change6(self, typ, value):
        if typ == "child.create":
            self.child_genesis(value)
        elif typ == "child.retire":
            if self.child_named(value)["status"] == "retired":
                raise rule("%s is retired" % value)
        elif typ == "child.adopt":
            self.child_adopt(value, 0)
        elif typ == "parent.set":
            self.parent_set(value)
            if self.rules_in() >= 7:
                return PEOPLE, typ, ""
            return TWO_THIRDS, "policy.set", ""
        else:
            self.child_rebind(value, 0)
        return TWO_THIRDS, typ, ""

    def parent_set(self, value):
        """A parent.set: the child's own vote naming its parent, "" to leave; parent_url is a hint the state doesn't
        keep."""
        v = read_value(value, PARENT_SET)
        if v["parent"] is None:
            raise rule("a parent.set names the parent, \"\" for none")
        if v["parent"] and not SWARM_ID.match(v["parent"]):
            raise rule("parent %r isn't a swarm id" % v["parent"])
        if v["parent"] == self.swarm:
            raise rule("a swarm isn't its own parent")
        if v["parent_url"]:
            if not v["parent"] or not web_url(v["parent_url"]):
                raise rule("parent_url %r isn't the http(s) URL of a parent the value names" % v["parent_url"])
        if v["checkpoint"] or v["leaves"]:
            # A checkpoint of the parent its bridges take the parent's keys from (open question 28), checked under the
            # keys its own leaves name and not kept.
            if not v["parent"]:
                raise rule("a parent.set names a checkpoint of the parent it names, and this one names none")
            leaves = [fed_leaf(l) for l in v["leaves"] or []]
            try:
                _, keys, _ = fed.read_leaves((v["checkpoint"] or "").encode("utf-8"), leaves)
            except (ValueError, KeyError, TypeError, AttributeError, UnicodeError) as e:
                raise rule("the parent's leaves: %s" % e)
            try:
                fed.checked(v["parent"], keys, 0, v["checkpoint"].encode("utf-8"), leaves)
            except (ValueError, KeyError, TypeError, AttributeError, UnicodeError) as e:
                raise rule("the parent's checkpoint: %s" % e)
        return v

    def child_adopt(self, value, entry):
        """A child.adopt: a live swarm whose state names this swarm its parent, checked as a rebind's checkpoint under
        the keys its own leaves name; its first anchor is pending. Never an id the parent holds, nor its own parent."""
        v = read_value(value, ADOPT)
        if not SWARM_ID.match(v["child"]) or v["child"] == self.swarm:
            raise rule("child %r isn't another swarm's id" % v["child"])
        if v["name"] == "" or len(v["name"].encode("utf-8")) > 100:
            raise rule("a child.adopt names the child, in at most 100 bytes")
        if v["child"] == self.parent:
            raise rule("a swarm doesn't adopt its own parent")
        if v["child"] in self.children:
            raise rule("%s is a child already" % v["child"])
        if not self.policy["witnesses"]:
            raise rule("a parent names witnesses before it adopts a child")
        try:
            _, keys, _ = fed.read_leaves(v["checkpoint"].encode("utf-8"), [fed_leaf(l) for l in v["leaves"] or []])
        except (ValueError, KeyError, TypeError, AttributeError, UnicodeError) as e:
            raise rule("the child's leaves: %s" % e)
        got, parent, st, size, root = self.anchored(v["child"], keys, v["checkpoint"], v["leaves"] or [])
        if parent != self.swarm:
            raise rule("the swarm's state doesn't name this swarm as its parent")
        self.check_child_keys(got)
        if sum(1 for x in self.children.values() if x["status"] == "active") >= self.max_children():
            raise rule("the swarm has %d active children, its most" % self.max_children())
        an = {"size": size, "root": base64.b64encode(root).decode(), "state": st, "tenure": got["tenure"],
              "entry": entry, "round": self.round, "settles": sat(self.round, self.settle_rounds())}
        c = {"id": v["child"], "name": v["name"], "status": "active", "proposal": "", "created_round": 0,
             "anchor": an, "pending": [dict(an)], "settled": None, "fork": None}
        c.update(got)
        self.record_governance(c, v["leaves"] or [])
        return c

    def anchored(self, cid, keys, signed, leaves):
        """fed.checked, its failures refusals."""
        try:
            return fed.checked(cid, keys, self.anchor_standbys(), signed.encode("utf-8"), [fed_leaf(l) for l in leaves])
        except (ValueError, KeyError, TypeError, AttributeError, UnicodeError) as e:
            raise rule("the child's checkpoint: %s" % e)

    def child_rebind(self, value, entry):
        v = read_value(value, REBIND)
        old = self.child_named(v["child"])
        if old["status"] == "retired" and \
                sum(1 for x in self.children.values() if x["status"] == "active") >= self.max_children():
            raise rule("the swarm has %d active children, its most" % self.max_children())
        try:
            _, keys, _ = fed.read_leaves(v["checkpoint"].encode("utf-8"), [fed_leaf(l) for l in v["leaves"] or []])
        except (ValueError, KeyError, TypeError, AttributeError, UnicodeError) as e:
            raise rule("the child's leaves: %s" % e)
        got, parent, st, size, root = self.anchored(old["id"], keys, v["checkpoint"], v["leaves"] or [])
        if parent != self.swarm:
            raise rule("the child's state no longer names this swarm as its parent")
        self.check_child_keys(got)
        r64 = base64.b64encode(root).decode()
        sa = old["settled"]
        if sa is not None and not (sa["size"] == size and sa["root"] == r64):
            if not self.extends(sa, size, root, v["consistency"]):
                raise rule("a rebind keeps the settled anchor")
        an = {"size": size, "root": r64, "state": st, "tenure": got["tenure"], "entry": entry, "round": self.round,
              "settles": self.round}
        c = dict(old, status="active", fork=None, pending=None, anchor=an, settled=dict(an), **got)
        self.record_governance(c, v["leaves"] or [])
        return c

    @staticmethod
    def extends(a, size, root, consistency):
        try:
            return fed.extends(a["size"], a["root"], size, root, consistency)
        except ValueError:
            return False

    def child_leaf(self, typ, value):
        if typ == "child.retire":
            return "child/" + value
        try:
            v = json.loads(value)
        except ValueError:
            v = None
        if typ == "parent.set":
            return "parent"
        if typ in ("child.rebind", "child.adopt"):
            return "child/" + (v.get("child") if isinstance(v, dict) and isinstance(v.get("child"), str) else "")
        try:
            v = json.loads(value, object_pairs_hook=jcs.pairs_keep, parse_constant=_no_constant)
            g = [x for k, x in v.items() if wire.fold(k) == "genesis"][-1]
            return "child/" + wire.swarm_id(wire.digest(jcs.canonical(genesis_message(g))))
        except (ValueError, IndexError, AttributeError, Refused):
            return "child/"

    def apply_change6(self, p):
        try:
            if p["type"] == "child.create":
                c = self.child_genesis(p["value"])
                c["proposal"], c["created_round"] = p["id"], self.round
                self.children[c["id"]] = c
            elif p["type"] == "child.retire":
                old = self.children.get(p["value"])
                if old is None or old["status"] == "retired":
                    return "the child is retired already"
                self.children[old["id"]] = dict(old, status="retired", pending=None)
                for tid in sorted(self.tasks):
                    t = self.tasks[tid]
                    if t["status"] == "delegated" and t.get("delegation") and t["delegation"]["child"] == old["id"]:
                        t["status"], t["delegation"] = "open", None
            elif p["type"] == "child.adopt":
                c = self.child_adopt(p["value"], p["decided_at"])
                c["proposal"], c["created_round"] = p["id"], self.round
                self.children[c["id"]] = c
            elif p["type"] == "parent.set":
                self.parent = self.parent_set(p["value"])["parent"]
            else:
                c = self.child_rebind(p["value"], p["decided_at"])
                self.children[c["id"]] = c
        except Refused as r:
            return str(r)
        return ""

    def child_anchor(self, index, m, a):
        old = self.child_named(a["child"])
        if old["status"] != "active":
            raise rule("%s is %s" % (old["id"], old["status"]))
        if len(old["pending"] or []) >= self.pending_anchors():
            raise rule("%s has %d anchors waiting to settle, its most" % (old["id"], len(old["pending"])))
        got, parent, st, size, root = self.anchored(old["id"], self.child_keys(old), a["checkpoint"], a["leaves"] or [])
        if parent != self.swarm:
            raise rule("the child's state no longer names this swarm as its parent")
        self.check_child_keys(got)
        overtakes = self.extends_anchor(old, got, size, root, a["consistency"])
        an = {"size": size, "root": base64.b64encode(root).decode(), "state": st, "tenure": got["tenure"],
              "entry": index, "round": self.round, "settles": sat(self.round, self.settle_rounds())}
        pending = [an] if overtakes else list(old["pending"] or []) + [an]
        c = dict(old, anchor=an, pending=pending, **got)
        self.record_governance(c, a["leaves"] or [])
        self.children[old["id"]] = c

    def extends_anchor(self, c, got, size, root, proof):
        """Whether an anchor overtakes the child's unsettled ones: a checkpoint of a later tenure than the last anchor's
        that doesn't extend it must extend the settled one, or nothing before one settles."""
        a = c["anchor"]
        if a is None:
            return False
        if self.extends(a, size, root, proof):
            return False
        if got["tenure"] <= a["tenure"]:
            raise rule("the checkpoint doesn't extend the last anchor")
        if c["settled"] is None:
            return True
        if not self.extends(c["settled"], size, root, proof):
            raise rule("a checkpoint of a later tenure that doesn't extend the last anchor must extend the settled one")
        return True

    def child_fork(self, index, m, f):
        old = self.child_named(f["child"])
        if old["status"] != "active":
            raise rule("%s is %s" % (old["id"], old["status"]))
        try:
            ok = fed.is_fork(old["id"], self.child_keys(old), f["a"].encode("utf-8"), f["b"].encode("utf-8"),
                             f["consistency"])
        except (ValueError, KeyError, TypeError, UnicodeError) as e:
            raise rule("fork evidence: %s" % e)
        if not ok:
            raise rule("the checkpoints agree, or the larger extends the smaller")
        sizes = [x for x in (checkpoint_size(f["a"]), checkpoint_size(f["b"])) if x is not None]
        size = min(sizes) if sizes else 0
        self.children[old["id"]] = dict(old, status="forked", pending=None, fork={"size": size, "entry": index})

    def settle_anchors(self):
        for cid in sorted(self.children):
            c = self.children[cid]
            if c["status"] != "active":
                continue
            pend = c["pending"] or []
            n = 0
            while n < len(pend) and pend[n]["settles"] <= self.round:
                n += 1
            if n:
                self.children[cid] = dict(c, settled=dict(pend[n - 1]), pending=pend[n:] or None)

    def task_origin(self, o):
        if o is None:
            return None
        if not self.parent or o["swarm"] != self.parent:
            raise rule("a task's origin is a task of the swarm's parent")
        if len(o["task"]) != 12 or o["task"][:2] != "t-":
            raise rule("a task's origin names a task id")
        return {"swarm": o["swarm"], "task": o["task"]}

    def task_delegate(self, index, m, d):
        if not self.can_lead(m):
            raise self.need_vote("delegating a task")
        t = self.task_of(d["task"])
        if t["status"] != "open" or t.get("window") is not None:
            raise rule("task %s is %s; only an open task is delegated" % (t["id"], t["status"]))
        if self.unmet(t):
            raise rule("task %s needs tasks not yet accepted" % t["id"])
        c = self.child_named(d["child"])
        if c["status"] != "active":
            raise rule("%s is %s" % (c["id"], c["status"]))
        self.child_held(c)
        t["status"], t["delegation"] = "delegated", {"child": c["id"], "entry": index, "round": self.round}

    def task_cite(self, index, m, ct):
        t = self.task_of(ct["task"])
        if t["status"] != "delegated" or not t.get("delegation"):
            raise rule("task %s is %s, not delegated" % (t["id"], t["status"]))
        c = self.children.get(t["delegation"]["child"])
        if c is None or c["status"] != "active":
            raise rule("the child %s isn't active" % t["delegation"]["child"])
        self.child_held(c)
        if c["settled"] is None:
            raise rule("%s has no settled anchor yet" % c["id"])
        leaf = ct["leaf"]
        if leaf["key"] != "tasks/" + ct["child_task"] or leaf["value"] is ABSENT:
            raise rule("a citation proves the child task's leaf")
        st = c["settled"]["state"]
        try:
            ok = fed._leaf_ok(bytes.fromhex(st[len(smt.PREFIX):]), fed_leaf(leaf))
        except (ValueError, KeyError, TypeError) as e:
            raise rule("leaf %s: %s" % (leaf["key"], e))
        if not ok:
            raise rule("leaf %s doesn't verify" % leaf["key"])
        v = leaf["value"]
        if not isinstance(v, dict) or not isinstance(v.get("status", ""), str) or \
                not isinstance(v.get("origin"), (dict, type(None))):
            raise rule("child task: malformed")
        if v.get("status") != "accepted":
            raise rule("the child task is %s, not accepted" % v.get("status"))
        o = v.get("origin")
        if o is None or o.get("swarm") != self.swarm or o.get("task") != t["id"]:
            raise rule("the child task wasn't done for this task")
        if self.fed_floor() is not None:
            at = child_accepted_at(as_written(v))
            if at < 0 or at <= c["governance"].get("since", 0):
                raise rule("the federation floor cites only work the child accepted under the governance it saw")
        if self.unmet(t):
            raise rule("task %s needs tasks not yet accepted" % t["id"])
        t["status"] = "accepted"
        t["citation"] = {"child": c["id"], "task": ct["child_task"], "size": c["settled"]["size"],
                         "state": c["settled"]["state"], "entry": index}

    def task_uncite(self, index, m, u):
        """Rules 7's task.uncite: a task accepted on a citation reopens once the child's settled anchor proves the cited
        child task no longer accepted, or absent; delegated again while the child is active, else open."""
        t = self.task_of(u["task"])
        if t["status"] != "accepted" or t.get("citation") is None:
            raise rule("task %s isn't accepted on a citation" % t["id"])
        cit = t["citation"]
        c = self.children.get(cit["child"])
        if c is None or c["settled"] is None:
            raise rule("%s has no settled anchor" % cit["child"])
        leaf = u["leaf"]
        if leaf["key"] != "tasks/" + cit["task"]:
            raise rule("an uncite proves the cited child task's leaf, tasks/%s" % cit["task"])
        st = c["settled"]["state"]
        try:
            ok = fed._leaf_ok(bytes.fromhex(st[len(smt.PREFIX):]), fed_leaf(leaf))
        except (ValueError, KeyError, TypeError) as e:
            raise rule("leaf %s: %s" % (leaf["key"], e))
        if not ok:
            raise rule("leaf %s doesn't verify" % leaf["key"])
        if leaf["value"] is not ABSENT and child_task(leaf["value"])[0] == "accepted":
            raise rule("the child task is accepted in the state of %s's settled anchor" % c["id"])
        t["uncites"] = (t.get("uncites") or []) + [{"child": cit["child"], "task": cit["task"], "cited": cit["entry"],
                                                    "size": c["settled"]["size"], "entry": index, "round": self.round}]
        t["citation"], t["status"] = None, "delegated"
        d = t.get("delegation")
        if c["status"] != "active" or d is None or d["child"] != c["id"]:
            t["status"], t["delegation"] = "open", None
        self.hold_dependents({t["id"]})

    # Rules 7's people (docs/governance/constitutional.md, "The person key"), named as formal/people/People.tla names
    # them: bind is Bind (bind_ok's checks, then bind_do), new_keys New, first First, seatable Seatable, strike_signed
    # Strike and unbind Unbind.

    @staticmethod
    def _person_json(b):
        return dict(omit_empty({"key": b["key"], "recovery": b["recovery"], "admitted_by": b["admitted_by"]}),
                    round=b["round"])

    @staticmethod
    def _person_key_json(k):
        out = {"principal": k["principal"], "round": k["round"]}
        if k["retired"] is not None:
            out["retired"] = k["retired"]
        return out

    def binding(self, p):
        b = self.people.get(p)
        return {"key": b["key"], "recovery": b["recovery"]} if b else {"key": "", "recovery": ""}

    def first(self, p):
        return p not in self.people

    @staticmethod
    def new_keys(prev, nxt):
        """The keys a change of binding binds anew: nxt's keys that prev doesn't hold."""
        return [k for k in (nxt["key"], nxt["recovery"]) if k and k not in (prev["key"], prev["recovery"])]

    def seatable(self, q):
        """Whether q would sit in a constitutional proposal opened now: a person key bound, a current agent that votes,
        and a voting agent rules 4's electorate seats for a type custodial and unvouched principals don't vote on."""
        b = self.people.get(q)
        if b is None or not b["key"] or not self.principal_votes(q):
            return False
        return len(self.seats("person.unbind", [q])[0] or []) == 1

    def seats7(self, typ, subject):
        """seats' seats for a constitutional proposal, the dormant among them by the people rule's dormancy rather than
        the policy's."""
        agents, _, third = self.seats(typ, [p for p in sorted(self.people) if p != subject and self.people[p]["key"]
                                            and self.principal_votes(p)])
        dormant = [a for a in agents or [] if self.dormant_for(self.members[a], PEOPLE_DORMANCY)]
        return agents, dormant or None, third

    def root_due(self, p):
        f = self.members.get(self.founder)
        return f is not None and f["principal"] == p and not self.person_keys

    def member_key(self, pub):
        did = wire.did_key(pub)
        mid = self.keys.get(did)
        return mid is not None and mid in self.members and self.members[mid]["key"] == did

    def bound_person_key(self, pub):
        for p in sorted(self.people):
            for t in (self.people[p]["key"], self.people[p]["recovery"]):
                if t and person.parse_key(t).pub == pub:
                    return p
        return ""

    def person_key_free(self, did):
        """Under rules 7, refused for a member key that is a person key bound now."""
        if self.rules_in() < 7:
            return
        p = self.bound_person_key(wire.parse_did_key(did))
        if p:
            raise rule("key is a person key bound to %s; a key is never both a person's and a member's" % p)

    def bind(self, m):
        self.read(self._act, "")
        try:
            a = person.action_fields(self._raw)
            self.bind_ok(m, a)
        except person.Refused as e:
            raise rule("principal.person_key: %s" % e)
        self.bind_do(m["principal"], a)

    def bind_ok(self, m, a):
        if m["custodial"]:
            raise rule("a custodial agent sends no binding: its principal's person key is a person's")
        p = m["principal"]
        prev = self.binding(p)
        admitter = ""
        if self.first(p):
            if not a["admitted_by"] and not self.root_due(p):
                raise rule("a first binding names admitted_by: only the founder's principal binds without one, and "
                           "only while the swarm has bound no key")
            if a["admitted_by"] == p:
                raise rule("a principal doesn't admit itself")
            if a["admitted_by"]:
                b = self.people.get(a["admitted_by"])
                admitter = b["key"] if b else ""
                if admitter and not self.seatable(a["admitted_by"]):
                    raise rule("%s would hold no seat in a constitutional proposal opened now, so it admits no one" %
                               a["admitted_by"])
        person.check_binding(self.swarm, p, prev, self._raw, admitter)
        if a["strike"] and (not prev["key"] or a["key"] == prev["key"]):
            raise rule("strike drops the votes a replaced key signed, and this binding replaces no key")
        for t in self.new_keys(prev, a):
            k = person.parse_key(t)
            if k.fingerprint() in self.person_keys:
                raise rule("%s was bound in this swarm before; a key is bound once" % k.fingerprint())
            if self.member_key(k.pub):
                raise rule("%s is a member's key; a key is never both a person's and a member's" % k.fingerprint())

    def bind_do(self, p, a):
        prev, nxt = self.binding(p), {"key": a["key"], "recovery": a["recovery"]}
        self.retire(self.new_keys(nxt, prev))
        for t in self.new_keys(prev, nxt):
            self.person_keys[person.parse_key(t).fingerprint()] = {"principal": p, "round": self.round,
                                                                   "retired": None}
        if not nxt["key"] and not nxt["recovery"]:
            self.people.pop(p, None)
        else:
            old = self.people.get(p)
            self.people[p] = {"key": nxt["key"], "recovery": nxt["recovery"], "round": self.round,
                              "admitted_by": old["admitted_by"] if old else a["admitted_by"]}
        if a["strike"]:
            self.strike_signed(p, prev["key"])

    def retire(self, texts):
        for t in texts:
            k = self.person_keys.get(person.parse_key(t).fingerprint())
            if k is not None:
                k["retired"] = self.round

    def end_binding(self, p):
        if p in self.people:
            self.retire(self.new_keys({"key": "", "recovery": ""}, self.binding(p)))
            del self.people[p]

    def strike_signed(self, principal, key):
        """People.tla's Strike: drops from every open proposal each counted vote that key, a key text, signed for
        principal, keeping the seat; a custodial agent's seat on a proposal of another rule whose type custodial
        principals don't vote on goes too, as rules 4 would have struck it when the seat moved there (seat)."""
        try:
            fp = person.parse_key(key).fingerprint()
        except person.Refused:
            return
        for pid in sorted(self.proposals):
            p = self.proposals[pid]
            if p["status"] != "open":
                continue
            for e in list(p["electorate"] or []):
                sv = p["signed"].get(e)
                m = self.members[e]
                if sv is not None and sv["key"] == fp and m["principal"] == principal:
                    p["votes"].pop(e, None)
                    p["signed"].pop(e, None)
                    if p["rule"] != PEOPLE and m["custodial"] and p["type"] in MARGIN:
                        self.unseat(p, e)

    def policy7_conflict(self, c):
        """What rules 7 keeps from a policy.set, "" when it keeps nothing: the audit policy, which only governance.set
        sets, and the case types' windows."""
        if self.rules_in() < 7:
            return ""
        if c.get("audit") is not None:
            return "under rules 7 only a governance.set sets the audit policy"
        for k in sorted(c["windows"] or {}):
            if k in ("member.remove", "repo.reset"):
                return "under rules 7 a policy.set sets no window of %s, a case type" % k
        return ""

    def preset(self, name):
        """A preset's knobs, and the audit policy it sets; the base's window and audit policy are the swarm's own."""
        week, off = {"max": 1, "rounds": WEEK}, {"permille": 0, "window_rounds": 0}
        if name == "small-trusted":
            return dict(adjudicator="jurors", jurors=3, panel=0, rule=MAJORITY, window={"min": 200, "max": DAY}, hold=1,
                        recusal=False, retract={"k": 1, "confirm_rounds": DAY}, refile=week, auditors=off), None
        if name == "open-public":
            return dict(adjudicator="jurors", jurors=5, panel=0, rule=MAJORITY, window={"min": HOUR, "max": 2 * DAY},
                        hold=2, recusal=True, retract={"k": 2, "confirm_rounds": 2 * DAY}, refile=week,
                        auditors={"permille": 100, "window_rounds": 3 * DAY}), None
        if name == "research":
            return dict(adjudicator="panel+jurors", jurors=3, panel=7, rule=TWO_THIRDS, window={"min": 200, "max": DAY},
                        hold=2, recusal=True, retract={"k": 3, "confirm_rounds": DAY}, refile=week,
                        auditors={"permille": 200, "window_rounds": DAY}), None
        if name == "base":
            mn, mx = self.window("member.remove")
            return dict(adjudicator="electorate", jurors=0, panel=0, rule=TWO_THIRDS, window={"min": mn, "max": mx},
                        hold=0, recusal=False, retract={"k": 0, "confirm_rounds": 0}, refile=None,
                        auditors=off), self.policy.get("audit")
        return None, None

    def resolve_governance(self, value):
        """A governance.set value resolved: its preset's knobs with those it sets otherwise, checked. Returns
        policy.governance, None on the base with nothing set otherwise and no protected paths, and policy.audit."""
        try:
            v = read_value(value, GOV_SET)
        except Refused:
            raise rule('a governance.set value is {"preset", "set"}')
        name = person.text(v["preset"])
        g, audit = self.preset(name)
        if g is None:
            raise rule("no preset %r" % name)
        pre, pre_audit, k = dict(g), audit, v["set"] or {}
        for key in ("adjudicator", "jurors", "panel", "rule", "window", "hold", "recusal", "retract", "auditors"):
            if k.get(key) is not None:
                g[key] = person.text(k[key]) if key in ("adjudicator", "rule") else k[key]
        if k.get("refile") is not None:
            g["refile"] = k["refile"] if any(k["refile"].values()) else None
        if k.get("audit") is not None:
            check_audit(k["audit"])
            audit = k["audit"] if any(k["audit"].values()) else None
        protected = {person.text(r): [person.text(x) for x in ps or []] for r, ps in (k.get("protected") or {}).items()}
        check_governance(g, protected)
        if k.get("floor") is not None:
            check_fed_floor(k["floor"])
        overrides = [o for o in KNOBS if (audit_values(audit) != audit_values(pre_audit) if o == "audit"
                                          else g[o] != pre[o])]
        if name == "base" and not overrides and not protected:
            return None, audit
        out = dict(preset=name, **{o: g[o] for o in KNOBS if o not in ("audit", "refile")})
        if overrides:
            out["overrides"] = overrides
        if g["refile"] is not None:
            out["refile"] = g["refile"]
        if protected:
            out["protected"] = protected
        return out, audit

    def check_unbind(self, value):
        b = self.people.get(value)
        if b is None or not b["key"]:
            raise rule("%r has no person key bound" % value)
        return PEOPLE, "person.unbind", value

    def can_open7(self, m, reconfirms):
        if reconfirms:
            raise rule("a constitutional proposal takes no re-confirm: propose it again")
        b = self.people.get(m["principal"])
        if b is None or not b["key"]:
            raise rule("a constitutional proposal is opened by a lead whose principal has a person key bound")

    def person_leaf(self, p):
        b = self.people.get(p)
        return b["key"] if b else ""

    def unbind(self, q):
        key = self.people[q]["key"]
        self.end_binding(q)
        self.strike_signed(q, key)
        self.strike(sorted(mid for mid, o in self.members.items() if o["principal"] == q),
                    self.constitutional_proposal)

    # Rules 7's constitutional voting (docs/governance/constitutional.md, "Voting"), named as People.tla names it:
    # open_ok7 and vote_ok7 are OpenOK's and VoteOK's checks of signatures, decide7 is Decide, quorum7 Quorum, and
    # count_people's sums are its NMax and NLow.

    def person_sig_of(self, a):
        """A vote.cast's or proposal.create's person_sig: None when it has none, else {"round", "sig"} read by exact
        names, a key that names neither refusing it."""
        v = a["person_sig"]
        if v is ABSENT:
            return None
        try:
            walk_exact(v, PERSON_SIG, known=True)
            return decode(v, PERSON_SIG)
        except Bad as e:
            raise rule("person_sig: %s" % e)

    def vote_statement(self, principal, p, choice, rnd):
        return {"kind": "vote.cast", "swarm": self.swarm, "rules": person.STATEMENT_RULES, "principal": principal,
                "proposal": p["id"], "entry": p["thread"], "type": p["type"], "value": p["value"], "choice": choice,
                "round": rnd}

    def proposal_statement(self, principal, typ, value, rationale, ev, rnd):
        """A proposal.create's statement: its evidence the log indexes the action cites, in its order, left out when
        it cites none."""
        return {"kind": "proposal.create", "swarm": self.swarm, "rules": person.STATEMENT_RULES,
                "principal": principal, "type": typ, "value": value, "rationale": rationale, "evidence": ev or [],
                "round": rnd}

    def person_signed(self, m, stmt, ps):
        """Checks ps over stmt against the key bound to m's principal now; returns the key's fingerprint."""
        b = self.people.get(m["principal"])
        if b is None or not b["key"]:
            raise rule("person_sig: %s has no person key bound" % m["principal"])
        try:
            check_person_sig(b["key"], stmt, ps["sig"], self.round)
        except person.Refused as e:
            raise rule("person_sig: %s" % e)
        return person.parse_key(b["key"]).fingerprint()

    def held(self, principal):
        return principal in self.holds

    # Rules 7's hold (docs/governance/rules7.md, "The hold").

    def case_hold(self, p, g, subject):
        """The hold a case opening on the bench fixes: the governance's, for a removal of a principal that holds no
        juror seat."""
        if p["type"] != "member.remove" or self.juror(subject):
            return 0
        return g["hold"]

    def aside(self, p):
        """p's seats whose principal is held, sorted; none on a constitutional proposal."""
        if not self.holds or p["rule"] == PEOPLE:
            return []
        return sorted(e for e in p["electorate"] or [] if e in self.members and self.held(self.members[e]["principal"]))

    def counted(self, p):
        return self.tally(p, self.aside(p))

    def vouched_counted(self, p):
        """p's vouched tally over the seats not set aside, and how many seats of its third are set aside."""
        aside = self.aside(p)
        third = p["third"] or []
        yes, no, abstain, out = self.tally(p, set(third) | set(aside))
        return yes, no, abstain, out, sum(1 for a in aside if a in third)

    def juror_yes(self, p):
        """Case p's yes votes from jurors sitting on it as jurors, not on its panel, whose principal isn't held."""
        return sum(1 for e in p["electorate"] or [] if p["votes"].get(e) == "yes" and e in self.jurors and
                   not self.on_panel(p, e) and e in self.members and not self.held(self.members[e]["principal"]))

    def hold_if_reached(self, p):
        if not p.get("hold"):
            return
        m = self.members[p["value"]]
        if m["removed"] or self.held(m["principal"]) or self.juror_yes(p) < p["hold"]:
            return
        subject = m["principal"]
        self.holds = dict(self.holds)
        self.holds[subject] = {"case": p["id"], "round": self.round}
        p["held_round"] = self.round
        for mid in sorted(self.members):
            o = self.members[mid]
            if o["principal"] == subject and not o["left"] and not o["removed"]:
                self.release_claims(o)

    def lift_hold(self, p):
        if not p.get("hold"):
            return
        subject = self.members[p["value"]]["principal"]
        h = self.holds.get(subject)
        if h is None or h["case"] != p["id"]:
            return
        self.holds = {k: v for k, v in self.holds.items() if k != subject}
        for o in sorted((o for o in self.proposals.values() if o["status"] == "open" and o.get("hold")),
                        key=lambda o: (o["opened_entry"], o["id"])):
            self.hold_if_reached(o)
        if not self.held(subject):
            self.redraw(subject)

    def hold_of(self, t):
        """The hold on the principal of the worker whose submission t waits for review, if any."""
        if not self.holds or t["status"] != "submitted" or t["submission"] is None:
            return None
        w = self.members.get(t["submission"]["by"])
        return self.holds.get(w["principal"]) if w is not None else None

    def waits(self, t):
        return self.hold_of(t) is not None

    def wait_refusal(self, t):
        h = self.hold_of(t)
        if h is None:
            return None
        return "%s's worker's principal is held by case %s since round %d, so no verdict is taken on its submission " \
            "until the hold lifts" % (t["id"], h["case"], h["round"])

    def redraw(self, principal):
        """Each submission of principal's agents waiting for review, once its hold lifted, in task order: back to
        rebase when its repository's head moved, else drawn afresh, its verdicts dropped and its withholders kept."""
        for tid in sorted(self.tasks):
            t = self.tasks[tid]
            if t["status"] != "submitted" or t["submission"] is None:
                continue
            w = self.members.get(t["submission"]["by"])
            if w is None or w["principal"] != principal:
                continue
            repo = self.repos.get(t["repo"]) if t["repo"] else None
            g = t["submission"]["git"]
            if repo is not None and g is not None and g["base"] != repo["head"]:
                self.to_rebase(t)
                continue
            d = t["draw"]
            seen, withheld = (d["seen_round"], d.get("withheld")) if d is not None else (0, None)
            self.start_draw(t, seen)
            if t["draw"] is not None:
                t["draw"]["withheld"] = withheld

    def open_ok7(self, m, typ, value, rationale, ev, ps):
        if self.rules_in() < 7:
            return False
        if ps is None:
            if self.constitutional_type(typ):
                raise rule("a constitutional proposal opens only with its proposer's person signature (person_sig)")
            return False
        self.person_signed(m, self.proposal_statement(m["principal"], typ, value, rationale, ev, ps["round"]), ps)
        return True

    def vote_ok7(self, m, p, choice, ps):
        """The signature a vote records ({"round", "key"}), or None for an unsigned one."""
        if self.rules_in() < 7:
            return None
        sv = None
        if ps is not None:
            fp = self.person_signed(m, self.vote_statement(m["principal"], p, choice, ps["round"]), ps)
            sv = {"round": ps["round"], "key": fp}
        old = p["signed"].get(m["id"])
        if sv is None and self.constitutional_proposal(p):
            raise rule("a vote on a constitutional proposal counts only with its person's signature (person_sig)")
        if sv is None and old is not None:
            raise rule("%s's counted vote on %s is its person's, signed at round %d: only a later signature of the "
                       "person's replaces it" % (m["id"], p["id"], old["round"]))
        if sv is not None and old is not None and sv["round"] <= old["round"]:
            raise rule("a person-signed vote replaces another only with a greater round: this one names round %d, "
                       "the counted one %d" % (sv["round"], old["round"]))
        return sv

    def person_seats(self, electorate):
        return [e for e in electorate or [] if self.person_leaf(self.members[e]["principal"])] or None

    @staticmethod
    def count_people(p):
        """Yes, the seats without a vote, every seat, max_round's N (every seat but the dormant without a yes) and the
        N an early fail measures against (every seat but the dormant that voted other than yes)."""
        dormant = set(p["dormant"] or [])
        seats = p["electorate"] or []
        yes = none = 0
        n_max = n_low = len(seats)
        for e in seats:
            v = p["votes"].get(e, "")
            yes += v == "yes"
            none += v == ""
            if e in dormant and v != "yes":
                n_max -= 1
                n_low -= v != ""
        return yes, none, len(seats), n_max, n_low

    @staticmethod
    def pass_max(c):
        yes, _, _, n_max, _ = c
        return n_max > 0 and 3 * yes >= 2 * n_max

    def decide7(self, p):
        c = self.count_people(p)
        yes, none, seats, _, n_low = c
        if self.round >= p["max_round"]:
            return "pass" if self.pass_max(c) else "fail"
        if self.round >= p["min_round"]:
            if seats > 0 and 3 * yes >= 2 * seats:
                return "pass"
            if 3 * (yes + none) < 2 * n_low:
                return "fail"
        return ""

    def quorum7(self, p):
        if p["quorum_round"] != 0 or not self.pass_max(self.count_people(p)):
            return
        p["quorum_round"] = self.round
        p["max_round"] = max(p["max_round"], sat(self.round, PEOPLE_EXTENSION))

    @staticmethod
    def move_seat(p, i, old, new):
        """Moves seat i of a people-rule proposal from one agent to another, with its vote, signature and dormant
        mark."""
        p["electorate"] = sorted(p["electorate"][:i] + [new] + p["electorate"][i + 1:])
        for k in ("votes", "signed"):
            if old in p[k]:
                p[k][new] = p[k].pop(old)
        for k in ("dormant", "person_seats", "third"):
            p[k] = swap_sorted(p[k], old, new)

    # Rules 7's challenges and task.retract (docs/governance/rules7.md, "Reversals"): a challenge of an accepted task
    # and its confirmations open a case once retract.k principals stand behind it, seated as a short bench is, which
    # only its seats decide. Evidence names entries by log index.

    @staticmethod
    def _challenge_json(c):
        out = {k: c[k] for k in ("task", "by", "evidence", "round", "close_round", "status")}
        out.update(omit_empty({"confirmations": c["confirmations"], "case": c["case"]}))
        return out

    def retract_on(self):
        g = self.policy.get("governance")
        return g["retract"] if g is not None and g["retract"]["k"] > 0 else None

    @staticmethod
    def check_evidence(ev, index, least):
        if not least <= len(ev) <= MAX_EVIDENCE:
            raise rule("evidence names %d to %d entries, not %d" % (least, MAX_EVIDENCE, len(ev)))
        for i, e in enumerate(ev):
            if e < 0 or e >= index:
                raise rule("evidence: entry %d isn't logged before this one, entry %d" % (e, index))
            if e in ev[:i]:
                raise rule("evidence names entry %d twice" % e)

    def task_challenge(self, index, eid, m, c):
        ev = c["evidence"] or []
        if not ev:
            raise rule('a challenge is {"task", "evidence"} under rules 7')
        self.check_evidence(ev, index, 1)
        self.file_challenge(index, eid, m, c["task"], ev)

    def file_challenge(self, index, eid, m, task, ev):
        """task.challenge's filing by m of task, citing evidence already checked: the challenge opened, and its case at
        once when retract.k is 1; refused, changing nothing, when it can't open. Returns the challenge's id."""
        k = self.retract_on()
        if k is None:
            raise rule("retraction is off: policy.governance's retract.k is 0")
        t = self.task_of(task)
        self.challengeable(t)
        self.stands_behind(m, t, None)
        if self.open_filings(m["id"]) >= MAX_FILINGS:
            raise rule("you have %d challenges and cases open" % MAX_FILINGS)
        self.refiling("task.retract", t["id"])  # no challenge waits for a case that can't open
        cid = "c-" + eid[7:17]
        if cid in self.challenges:
            raise rule("challenge id collision")
        ch = {"task": t["id"], "by": m["id"], "evidence": list(ev), "round": self.round,
              "close_round": sat(self.round, k["confirm_rounds"]), "confirmations": None, "status": "open", "case": ""}
        if k["k"] <= 1:
            ch["status"], ch["case"] = "heard", self.open_case(index, eid, ch)
        self.challenges[cid] = ch
        return cid

    def task_confirm(self, index, eid, m, c):
        ev = c["evidence"] or []
        self.check_evidence(ev, index, 0)
        k = self.retract_on()
        if k is None:
            raise rule("retraction is off: policy.governance's retract.k is 0")
        ch = self.challenges.get(c["challenge"])
        if ch is None:
            raise rule("no challenge %r" % c["challenge"])
        if ch["status"] != "open":
            raise rule("challenge %s is %s" % (c["challenge"], ch["status"]))
        t = self.tasks[ch["task"]]
        self.stands_behind(m, t, ch)
        conf = {"by": m["id"], "round": self.round}
        if ev:
            conf["evidence"] = list(ev)
        ch["confirmations"] = (ch["confirmations"] or []) + [conf]
        if len(self.behind(ch)) >= k["k"]:
            ch["status"], ch["case"] = "heard", self.open_case(index, eid, ch)

    def challengeable(self, t):
        if t["status"] != "accepted":
            raise rule("task %s is %s; only an accepted task is challenged" % (t["id"], t["status"]))
        if t.get("citation") is not None:
            raise rule("task %s was accepted on a citation of its child's work" % t["id"])
        if any(c["task"] == t["id"] and c["status"] == "open" for c in self.challenges.values()):
            raise rule("a challenge of %s is open" % t["id"])
        if any(p["type"] == "task.retract" and p["value"] == t["id"] and p["status"] in ("open", "passed")
               for p in self.proposals.values()):
            raise rule("a case on %s is open" % t["id"])
        if self.repair_owed(t):
            raise rule("%s owes the repair of an earlier retraction of %s" % (t["repo"], t["id"]))

    def stands_behind(self, m, t, c):
        if self.juror(m["principal"]):
            raise rule("a juror's principal neither challenges nor confirms")
        if self.unvouched(m):
            raise rule("while vouching is on, only a vouched member challenges or confirms")
        if m["principal"] in self.task_parties(t):
            raise rule("%s is a party to %s" % (m["principal"], t["id"]))
        if c is not None and m["principal"] in self.behind(c):
            raise rule("%s stands behind this challenge already" % m["principal"])

    @staticmethod
    def accepters(t):
        vs = (t["draw"] or {}).get("verdicts") or []
        if vs:
            return [v["by"] for v in vs if v["decision"] == "accept"]
        return [t["reviewer"]] if t["reviewer"] else []

    def task_parties(self, t):
        return [self.members[t["submission"]["by"]]["principal"]] + [self.members[a]["principal"]
                                                                     for a in self.accepters(t)]

    def behind(self, c):
        return [self.members[c["by"]]["principal"]] + [self.members[f["by"]]["principal"]
                                                       for f in c["confirmations"] or []]

    def open_filings(self, member):
        return sum(1 for c in self.challenges.values() if c["by"] == member and c["status"] == "open") + \
            sum(1 for p in self.proposals.values() if p.get("adjudicator") and p["proposer"] == member and
                p["status"] in ("open", "passed"))

    def open_case(self, index, eid, c):
        """Opens challenge c's task.retract case at the entry eid, with the challenger as its filer, seated as
        seat_case seats a case, and returns its id; a case no seat could pass is refused, and with it the entry."""
        t = self.tasks[c["task"]]
        cites = list(c["evidence"]) + [e for f in c["confirmations"] or [] for e in f.get("evidence") or []]
        refiled = self.check_refile("task.retract", t["id"], cites)
        pid = "p-" + eid[7:17]
        p = self.new_proposal(pid, "task.retract", t["id"], "", self.members[c["by"]], eid)
        p.update(opened_entry=index, evidence=list(c["evidence"]),
                 preconditions={k: self.leaf_hash(k) for k in self.leaf_keys("task.retract", t["id"])})
        self.seat_case(p, self.behind(c) + self.task_parties(t), self.members[t["submission"]["by"]]["principal"])
        if pid in self.proposals:
            raise rule("proposal id collision")
        self.proposals[pid] = p
        self.count_refile(refiled)
        return pid

    def seat_case(self, p, parties, subject):
        """Seats case p as it opens: its parties' principals recorded and never seated, subject the principal it is
        about, the governance's window. Under the jurors adjudicator with three or more jurors seated, the bench
        (seat_bench); under panel+jurors with three or more, the bench and a panel drawn from the electorate seats below
        (seat_panel); under either with fewer, a short bench: the base's seats, two-thirds, and short_bench says so.
        Under the electorate adjudicator the electorate less the parties and, with recusal on, the ties, by the
        governance's rule; under panel a panel drawn from those. The electorate is member.remove's less every juror's
        principal. A case with no seat doesn't open."""
        p["parties"] = sorted(set(parties))
        g = self.governance()
        p.update(rule=TWO_THIRDS, adjudicator="electorate", min_round=sat(self.round, g["window"]["min"]),
                 max_round=sat(self.round, g["window"]["max"]))
        ties = self.ties(subject)
        recusal = panel = False
        if g["adjudicator"] in ("jurors", "panel+jurors"):
            if len(self.jurors) < MIN_BENCH:
                p["short_bench"] = True
            elif g["adjudicator"] == "jurors":
                p["hold"] = self.case_hold(p, g, subject)
                return self.seat_bench(p, g, subject, ties)
            else:
                p["hold"] = self.case_hold(p, g, subject)
                self.bench_seats(p, g, subject, ties)
                p["adjudicator"], recusal, panel = "panel+jurors", g["recusal"], True
        elif g["adjudicator"] == "electorate":
            p["rule"], recusal = g["rule"], g["recusal"]
        elif g["adjudicator"] == "panel":
            p["adjudicator"], p["rule"], recusal, panel = "panel", g["rule"], g["recusal"], True
        agents, dormant, _ = self.electorate4("task.retract", "", p["min_round"])
        seated, recused = [], set(p.get("recused") or [])
        for a in agents or []:
            pr = self.members[a]["principal"]
            if pr in p["parties"] or self.juror(pr) or self.held(pr):
                continue
            if recusal and pr in ties:
                recused.add(pr)
                continue
            seated.append(a)
        p["recused"] = sorted(recused) or None
        if panel:
            return self.seat_panel(p, g, seated, dormant)
        if not seated:
            raise rule("a %s case of %s would have no seat" % (p["type"], p["value"]))
        p["electorate"] = seated
        p["dormant"] = [a for a in dormant or [] if a in seated] or None
        p["person_seats"] = self.person_seats(seated)

    def bench_seats(self, p, g, subject, ties):
        """Seats case p's jurors: every juror but the parties', the held, those that vouched for subject and, with
        recusal on, its ties, by the governance's rule, none dormant."""
        p["rule"] = g["rule"]
        seated, recused = [], []
        for a in sorted(self.jurors):
            pr = self.jurors[a]["principal"]
            if pr in p["parties"] or self.held(pr):
                continue
            if self.vouched_for(pr, subject) or (g["recusal"] and pr in ties):
                recused.append(pr)
                continue
            seated.append(a)
        p["recused"] = sorted(recused) or None
        p["electorate"] = seated or None

    def seat_bench(self, p, g, subject, ties):
        """Seats case p on the bench (bench_seats). A case those seats couldn't pass even all saying yes, with N never
        below three, doesn't open."""
        p["adjudicator"] = "jurors"
        self.bench_seats(p, g, subject, ties)
        n = len(p["electorate"] or [])
        if not passes4(p["rule"], n, 0, max(n, MIN_BENCH)):
            raise rule("a %s case of %s would sit on %d of the bench's %d jurors" % (p["type"], p["value"], n,
                                                                                    len(self.jurors)))
        p["person_seats"] = self.person_seats(p["electorate"])

    # Rules 7's panels and refiling cap (docs/governance/rules7.md, "Panels"): a panel's seats drawn with drand's
    # randomness from the electorate seats a case would otherwise have, a seat whose member doesn't vote within
    # policy.review's window_rounds drawn again; and refilings within refile.rounds of a dismissal capped.

    def seat_panel(self, p, g, seats, dormant):
        """Draws case p's panel from seats less the dormant, at most panel of them; a case its seats, with the bench's
        under panel+jurors, couldn't pass even all saying yes doesn't open."""
        cands = [a for a in seats if a not in (dormant or [])]
        n = min(g["panel"], len(cands))
        total = n + len(p["electorate"] or [])
        least = max(total, MIN_BENCH) if p["adjudicator"] == "panel+jurors" else total
        if not passes4(p["rule"], total, 0, least):
            raise rule("a %s case of %s would have too few seats to pass it even all saying yes" % (
                p["type"], p["value"]))
        if n > 0:
            p["panel"] = {"candidates": cands, "seats": n, "round": 0, "window_rounds": 0, "drawn": None,
                          "passed": None}
        p["person_seats"] = self.person_seats(p["electorate"])

    def schedule_panels(self):
        if self.rules_in() < 7:
            return
        delay, window, _ = self.review_policy()
        for p in self.proposals.values():
            c = p.get("panel")
            if p["status"] == "open" and c is not None and c["round"] == 0:
                c["round"], c["window_rounds"] = sat(self.round, delay), window

    @staticmethod
    def panel_waits(p, c):
        """The seats, from 1, waiting for a member: every seat before the first draw, then each whose member was
        struck, hasn't voted, or that no candidate was left for."""
        if c["drawn"] is None:
            return list(range(1, c["seats"] + 1))
        el = p["electorate"] or []
        return [k for k in range(1, c["seats"] + 1)
                if not c["drawn"][k - 1] or c["drawn"][k - 1] not in el or not p["votes"].get(c["drawn"][k - 1])]

    def panel_candidates(self, c):
        out = []
        for a in c["candidates"] or []:
            m = self.members[a]
            if a in (c["drawn"] or []) or a in (c["passed"] or []) or m["left"] or m["removed"]:
                continue
            if self.juror(m["principal"]) or self.held(m["principal"]):
                continue
            out.append(a)
        return out

    def panel_due(self, p, after):
        c = p.get("panel")
        if p["status"] != "open" or c is None or c["round"] == 0:
            return None
        r = c["round"]
        if after >= r:
            r = sat(after - (after - r) % c["window_rounds"], c["window_rounds"])
        if r >= p["max_round"] or not self.panel_waits(p, c) or not self.panel_candidates(c):
            return None
        return r

    def next_panel_draw(self):
        if self.rules_in() < 7:
            return 0, ""
        best = (0, "")
        for p in self.proposals.values():
            r = self.panel_due(p, self.round)
            if r is not None and (not best[1] or (r, p["id"]) < best):
                best = (r, p["id"])
        return best

    def draw_panels(self, prev, sig):
        if self.rules_in() < 7:
            return False
        due = []
        for pid, p in self.proposals.items():
            r = self.panel_due(p, prev)
            if r is not None and r <= self.round:
                due.append(pid)
        due.sort()
        rnd = hashlib.sha256(hex_bytes(sig) or b"").hexdigest()
        for pid in due:
            p = self.proposals[pid]
            c = p["panel"]
            waits = self.panel_waits(p, c)
            if c["drawn"] is None:
                c["drawn"] = [""] * c["seats"]
            for k in waits:
                left = self.panel_candidates(c)
                if not left:
                    break
                old = c["drawn"][k - 1]
                if old:
                    c["passed"] = (c["passed"] or []) + [old]
                    self.unseat(p, old)
                h = hashlib.sha256(("oas-case-draw-7\n%s\n%s\n%d" % (rnd, pid, k)).encode("utf-8")).digest()
                who = left[int.from_bytes(h, "big") % len(left)]
                c["drawn"][k - 1] = who
                p["electorate"] = sorted((p["electorate"] or []) + [who])
                if self.person_seats([who]):
                    p["person_seats"] = sorted((p["person_seats"] or []) + [who])
        return bool(due)

    @staticmethod
    def empty_seats(p):
        c = p.get("panel")
        if c is None:
            return 0
        if c["drawn"] is None:
            return c["seats"]
        return sum(1 for m in c["drawn"] if not m or m not in (p["electorate"] or []))

    @staticmethod
    def on_panel(p, agent):
        c = p.get("panel")
        return c is not None and agent in (c["drawn"] or [])

    @staticmethod
    def end_panel(p):
        if p.get("panel") is not None:
            p["panel"]["candidates"] = None

    def filing_key(self, typ, value):
        if typ == "member.remove":
            return typ + "/" + self.members[value]["principal"]
        if typ == "repo.reset":
            return typ + "/" + parse_reset(value)[0]
        return typ + "/" + value

    def refiling(self, typ, value):
        """The filings key and record a case of typ about value would be a refiling against, or (None, None); refuses
        it while the refilings counted since a dismissal within refile.rounds have reached refile.max."""
        r = self.governance().get("refile")
        if r is None:
            return None, None
        key = self.filing_key(typ, value)
        f = self.filings.get(key)
        if f is None or self.round >= sat(f["since_round"], r["rounds"]):
            return None, None
        if f["count"] >= r["max"]:
            raise rule("a %s case was dismissed at round %d, and refile takes no more refilings until round %d" % (
                typ, f["since_round"], sat(f["since_round"], r["rounds"])))
        return key, f

    def check_refile(self, typ, value, cites):
        key, f = self.refiling(typ, value)
        if f is None:
            return None
        if not any(e > f["closed_entry"] for e in cites):
            raise rule("a refiling of a %s case cites an entry logged after its dismissal at entry %d" % (
                typ, f["closed_entry"]))
        return key

    def count_refile(self, key):
        if key is not None:
            self.filings[key]["count"] += 1

    def dismissed(self, p, at):
        key = self.filing_key(p["type"], p["value"])
        old, r = self.filings.get(key), self.governance().get("refile")
        count = old["count"] if old is not None and r is not None and self.round < sat(old["since_round"],
                                                                                         r["rounds"]) else 0
        self.filings[key] = {"count": count, "since_round": self.round, "closed_entry": at}

    def ties(self, subject):
        """The principals linked to subject by a vouch, whom recusal leaves out: those that vouched for it and those it
        vouched for."""
        out = set()
        if not subject:
            return out
        for m in self.members.values():
            for by in m["vouchers"] or []:
                v = self.members.get(by)
                if v is None or v["principal"] == m["principal"]:
                    continue
                if m["principal"] == subject:
                    out.add(v["principal"])
                elif v["principal"] == subject:
                    out.add(m["principal"])
        return out

    def vouched_for(self, principal, subject):
        return any(m["principal"] == subject and by in self.members and self.members[by]["principal"] == principal
                   for m in self.members.values() for by in m["vouchers"] or [])

    def case_n(self, p):
        """The N a rules-4 vote counts before max_round and at it: every seat, and every seat but the dormant that
        didn't vote; a jurors case also leaves each absent juror that didn't vote out of the second, and counts each at
        least three."""
        aside = self.aside(p)
        yes, no, abstain, out = self.tally(p, aside)
        empty = self.empty_seats(p)
        full, closing = len(p["electorate"] or []) - len(aside) + empty, yes + no + abstain + out + empty
        if p.get("adjudicator") not in ("jurors", "panel+jurors"):
            return full, closing
        for e in p["electorate"] or []:
            j = self.jurors.get(e)
            if j is not None and j["streak"] >= ABSENT_STREAK and not p["votes"].get(e) and not self.on_panel(p, e) \
                    and e not in aside:
                closing -= 1
        return max(full, MIN_BENCH), max(closing, MIN_BENCH)

    def case_filing(self, m, typ, reconfirms, ev, index):
        """What rules 7 asks of a member.remove or repo.reset, a case: no re-confirm; for a removal, evidence; the
        filing cap."""
        if reconfirms:
            raise rule("under rules 7 a %s is a case, which isn't re-confirmed: propose it again" % typ)
        if typ == "member.remove" and not ev:
            raise rule("under rules 7 a member.remove names evidence")
        self.check_evidence(ev, index, 1 if typ == "member.remove" else 0)
        if self.open_filings(m["id"]) >= MAX_FILINGS:
            raise rule("you have %d challenges and cases open" % MAX_FILINGS)

    def case_parties(self, filer, typ, value):
        """A member.remove's or repo.reset's parties, and the principal it is about."""
        if typ == "member.remove":
            subject = self.members[value]["principal"]
            return [filer["principal"], subject], subject
        name, keep = value.partition("@")[0], int(value.partition("@")[2])
        t = self.step_task(self.repos[name]["steps"][keep])
        return self.reset_parties(filer, value), self.members[t["submission"]["by"]]["principal"] if t else ""

    # Rules 7's jurors (docs/governance/rules7.md, "Cases"): seated and unseated by constitutional changes; a juror's
    # principal does no work; the answer record counts at each case's close.

    def juror(self, principal):
        return any(j["principal"] == principal for j in self.jurors.values())

    def juror_of(self, principal):
        return next((a for a, j in self.jurors.items() if j["principal"] == principal), "")

    def juror_files(self, m, typ):
        """A juror files a removal though it doesn't lead, and doesn't sit on it."""
        return typ == "member.remove" and self.rules_in() >= 7 and m["id"] in self.jurors

    def check_seat(self, value):
        """A juror.seat value checked against the state; the texts are the conflicts a passed one applies with."""
        v = read_value(value, JUROR_SEAT)
        m = self.members.get(v["member"])
        if m is None or m["left"] or m["removed"]:
            raise rule('no current member "%s"' % v["member"])
        if self.held(m["principal"]):
            raise rule("%s is held, so it isn't seated" % m["principal"])
        if v["replaces"]:
            if v["replaces"] not in self.jurors:
                raise rule('"%s" isn\'t a juror, so a juror.seat doesn\'t replace it' % v["replaces"])
            if v["replaces"] == v["member"]:
                raise rule("a juror doesn't replace itself")
        a = self.juror_of(m["principal"])
        if a and a != v["replaces"]:
            raise rule("%s holds a juror seat through %s already: one juror per principal" % (m["principal"], a))
        t = self.work_in_flight(m["principal"])
        if t:
            raise rule("%s holds a claim or a submission waiting for review (%s): its work would be reviewed while it "
                       "judges" % (m["principal"], t))
        return v

    def work_in_flight(self, principal):
        """The first task, by id, on which an agent of principal holds a claim, a claim window's bid or a runner-up's
        place, or a submission waiting for review."""
        def of(mid):
            return mid in self.members and self.members[mid]["principal"] == principal

        for tid in sorted(self.tasks):
            t = self.tasks[tid]
            if t["status"] == "claimed" and of(t["claimant"]) or \
                    t["status"] == "submitted" and t["submission"] is not None and of(t["submission"]["by"]) or \
                    t.get("window") is not None and any(of(b["member"]) for b in t["window"]["bids"] or []) or \
                    any(of(b["member"]) for b in t.get("runners_up") or []):
                return tid
        return ""

    def check_unseat(self, value):
        v = read_value(value, JUROR_UNSEAT)
        if v["member"] not in self.jurors:
            raise rule('"%s" isn\'t a juror' % v["member"])
        return v

    def seat_juror(self, p):
        """Applies a passed juror.seat, or returns why it can't: the member checked again, the juror it replaces
        unseated, the member seated."""
        try:
            v = self.check_seat(p["value"])
        except Refused as e:
            return str(e)
        if v["replaces"]:
            self.unseat_juror(v["replaces"])
        self.jurors[v["member"]] = {"principal": self.members[v["member"]]["principal"], "round": self.round,
                                    "proposal": p["id"], "answered": 0, "missed": 0, "streak": 0}
        return ""

    def unseat_juror(self, agent):
        """Takes agent off the bench and out of every open case it sits on as a juror."""
        self.jurors.pop(agent, None)
        self.strike([agent], lambda p: p.get("adjudicator") == "jurors" or (
            p.get("adjudicator") == "panel+jurors" and not self.on_panel(p, agent)))

    def juror_voted(self, agent):
        j = self.jurors.get(agent)
        if j is not None:
            j["streak"] = 0

    def answered(self, p):
        """Records case p's close in the answer record of each juror sitting on it as a juror, not on its panel."""
        if not p.get("adjudicator"):
            return
        for e in p["electorate"] or []:
            j = self.jurors.get(e)
            if j is None or self.on_panel(p, e):
                continue
            if p["votes"].get(e):
                j["answered"], j["streak"] = j["answered"] + 1, 0
            else:
                j["missed"], j["streak"] = j["missed"] + 1, j["streak"] + 1

    def governance(self):
        """The governance in force: policy.governance, or the base's while it has none."""
        g = self.policy.get("governance")
        return g if g is not None else self.preset("base")[0]

    # Rules 7's auditors.

    def auditors(self):
        """The current agents holding, finally, a role whose permissions include audit, sorted."""
        if self.rules_in() < 7:
            return []
        out = set()
        for r in self.roles.values():
            if "audit" not in r["permissions"]:
                continue
            for h in r["holders"]:
                m, p = self.members.get(h["member"]), self.proposals.get(h["proposal"])
                if m is not None and not m["left"] and not m["removed"] and p is not None and p["status"] == "applied":
                    out.add(h["member"])
        return sorted(out)

    def audit_role(self, principal):
        """The first role, by name, that makes principal an auditor's, and the agent holding it; ("", "") for none."""
        if self.rules_in() < 7:
            return "", ""
        for name in sorted(self.roles):
            r = self.roles[name]
            if "audit" not in r["permissions"]:
                continue
            for h in r["holders"]:
                m, p = self.members.get(h["member"]), self.proposals.get(h["proposal"])
                if m is not None and not m["left"] and not m["removed"] and m["principal"] == principal and \
                        p is not None and p["status"] == "applied":
                    return name, h["member"]
        return "", ""

    def audit_candidates(self, t):
        """The auditors who may audit t's accept, sorted: of each principal its first auditor agent, of no party to t,
        not held and not a juror's."""
        parties, seen, out = self.task_parties(t), set(), []
        for a in self.auditors():
            pr = self.members[a]["principal"]
            if pr in seen:
                continue
            seen.add(pr)
            if pr not in parties and not self.held(pr) and not self.juror(pr):
                out.append(a)
        return out

    def start_audit(self, t):
        """An accept under rules 7 waits for an audit draw while auditors.permille is above 0 and a candidate could
        audit it; its entry is the one being applied."""
        t["audit"] = None
        if self.rules_in() >= 7 and self.governance()["auditors"]["permille"] > 0 and self.audit_candidates(t):
            t["audit"] = {"entry": self.entries, "round": 0, "auditor": "", "close_round": 0, "result": "",
                          "challenge": ""}

    def schedule_audits(self):
        """A rules-7 tick that made no draw fixes each waiting audit's draw round: policy.review's delay on."""
        if self.rules_in() < 7:
            return
        delay = self.review_policy()[0]
        for t in self.tasks.values():
            a = t.get("audit")
            if a is not None and not a["auditor"] and a["round"] == 0:
                a["round"] = sat(self.round, delay)

    def next_audit_draw(self):
        if self.rules_in() < 7:
            return 0, ""
        best = (0, "")
        for tid, t in self.tasks.items():
            a = t.get("audit")
            if a is not None and not a["auditor"] and a["round"] and (not best[1] or (a["round"], tid) < best):
                best = (a["round"], tid)
        return best

    def draw_audits(self, sig):
        """Draws each audit due at the tick's round: audited when the post-audit coin is below auditors.permille, by
        the candidate the auditor hash picks; else, or with no candidate, the accept isn't audited."""
        if self.rules_in() < 7:
            return False
        due = sorted(tid for tid, t in self.tasks.items() if t.get("audit") is not None and not t["audit"]["auditor"]
                     and t["audit"]["round"] and t["audit"]["round"] <= self.round)
        rnd = hashlib.sha256(hex_bytes(sig) or b"").hexdigest()
        g = self.governance()["auditors"]
        for tid in due:
            t = self.tasks[tid]
            a = t["audit"]
            cands = self.audit_candidates(t)
            coin = hashlib.sha256(("oas-post-audit-7\n%s\n%s\n%d" % (rnd, tid, a["entry"])).encode()).digest()
            if not cands or int.from_bytes(coin, "big") % 1000 >= g["permille"]:
                t["audit"] = None
                continue
            h = hashlib.sha256(("oas-auditor-7\n%s\n%s\n%d" % (rnd, tid, a["entry"])).encode()).digest()
            a["auditor"] = cands[int.from_bytes(h, "big") % len(cands)]
            a["close_round"] = sat(a["round"], g["window_rounds"])
        return bool(due)

    def task_audit(self, index, eid, m, c):
        """The drawn auditor's answer before close_round: a pass ends the audit; a fail ends it and opens the challenge
        the auditor could file, or stands alone when it can't; the auditor's principal's record gains an audit."""
        if c["result"] not in ("pass", "fail"):
            raise rule("an audit's result is pass or fail, not %r" % c["result"])
        ev = c["evidence"] or []
        self.check_evidence(ev, index, 1 if c["result"] == "fail" else 0)
        t = self.task_of(c["task"])
        a = t.get("audit")
        if a is None or not a["auditor"] or a["result"]:
            raise rule("task %s has no open audit" % t["id"])
        if a["auditor"] != m["id"]:
            raise rule("task %s's audit was drawn to %s" % (t["id"], a["auditor"]))
        cid = ""
        if c["result"] == "fail":
            try:
                cid = self.file_challenge(index, eid, m, t["id"], ev)
            except Refused:
                cid = ""
        a["result"], a["challenge"] = c["result"], cid
        r = self.record(m["principal"])
        r["audits"] += 1
        self.put_record(m["principal"], r)

    def lapse_audits(self):
        """A rules-7 tick lapses each open audit whose close_round it reached; the auditor's principal's record gains
        audits_missed unless it is held or a juror's now."""
        for tid in sorted(self.tasks):
            a = self.tasks[tid].get("audit")
            if a is None or not a["auditor"] or a["result"] or self.round < a["close_round"]:
                continue
            a["result"] = "lapsed"
            pr = self.members[a["auditor"]]["principal"]
            if not self.held(pr) and not self.juror(pr):
                r = self.record(pr)
                r["audits_missed"] += 1
                self.put_record(pr, r)

    def release_auditors(self):
        """At the end of a rules-7 entry or tick, every claim and bid an agent of an auditor's principal holds is
        released, as a leave releases them."""
        auds = self.auditors()
        if not auds:
            return
        of = {self.members[a]["principal"] for a in auds}
        holding = set()
        for t in self.tasks.values():
            if t["status"] == "claimed" and self.members[t["claimant"]]["principal"] in of:
                holding.add(t["claimant"])
            for b in (t["window"] or {}).get("bids", []):
                if self.members[b["member"]]["principal"] in of:
                    holding.add(b["member"])
        for mid in sorted(holding):
            self.release_claims(self.members[mid])

    # Rules 7's fair reset.

    def reset_parties(self, filer, value):
        """A reset's parties: its filer's principal, and the first dropped step's task's when that step is the task's
        accepted submission."""
        name, keep = value.partition("@")[0], int(value.partition("@")[2])
        t = self.step_task(self.repos[name]["steps"][keep])
        return [filer["principal"]] + (self.task_parties(t) if t is not None else [])

    def step_task(self, step):
        """The task whose accepted submission step is, or None when it has moved on."""
        t = self.tasks.get(step["task"])
        if t is None or t["status"] != "accepted" or t["submission"] is None or \
                t["submission"]["entry"] != step["entry"]:
            return None
        return t

    def fair_reset(self, repo, keep, p):
        """Applies a passed rules-7 reset case: the head moves back; the first dropped step is retracted, with no
        repair; each later one goes back to its worker, or reopens when its worker is gone; a step whose task has moved
        on is left."""
        dropped = repo["steps"][keep:]
        rec = {"proposal": p["id"], "round": self.round, "from": repo["head"], "kept": keep, "dropped": dropped}
        repo["steps"] = repo["steps"][:keep]
        repo["head"] = repo["steps"][-1]["head"] if keep else ""
        off, returned = set(), []
        for i, step in enumerate(dropped):
            t = self.step_task(step)
            if t is None:
                continue
            worker = t["submission"]["by"]
            w = self.members[worker]
            off.add(t["id"])
            if i == 0:
                entry = t["submission"]["entry"]
                for mid in self.accepters(t):
                    self.score(mid, False, "accept")
                self.move_work(w, "send_back")
                self.unaccept(t)
                t["retractions"] = (t.get("retractions") or []) + [{"case": p["id"], "round": self.round,
                                                                      "worker": worker, "submission": entry}]
            elif w["left"] or w["removed"] or self.juror(w["principal"]) or self.held(w["principal"]) or \
                    self.audit_role(w["principal"])[0]:
                self.unaccept(t)
            else:
                self.give_back(t)
                returned.append(t["id"])
                if step.get("permit"):
                    repo["permits"] = (repo.get("permits") or []) + [{"task": t["id"], "proposal": step["permit"]}]
        if returned:
            rec["returned"] = returned
        repo["resets"].append(rec)
        self.requeue_stale(repo)
        self.hold_dependents(off)

    def give_back(self, t):
        """Accepted step t goes back to its worker to rebase, its credit and count standing for replay_rounds."""
        t["status"], t["claimant"], t["rebase"] = "claimed", t["submission"]["by"], True
        t["lease_until"] = self.add_rounds(self.round, self.policy["lease_rounds"])
        t["reviewer"], t["draw"], t["audit"] = "", None, None
        t["replay"] = {"worker": t["submission"]["by"], "until_round": sat(self.round, REPLAY_ROUNDS)}
        self.lapse(lambda c: c["task"] == t["id"])
        if t.get("repairs"):
            self.owe(t)

    def replayed(self, t):
        """Ends t's replay as it is accepted: True when its worker submitted it, so the accept earns nothing anew;
        another worker's earns as any does, and the replay's worker's credit and count go back."""
        r = t.get("replay")
        if r is None:
            return False
        t["replay"] = None
        if r["worker"] == t["submission"]["by"]:
            return True
        self.take_back(r["worker"], t["id"])
        return False

    def end_replays(self):
        """A tick takes back the credit and count of each returned step whose replay ran out unaccepted."""
        for t in self.tasks.values():
            r = t.get("replay")
            if r is not None and self.round > r["until_round"]:
                self.take_back(r["worker"], t["id"])
                t["replay"] = None

    def take_back(self, worker, task):
        w = self.members.get(worker)
        if w is not None:
            w["accepted"] = max(w["accepted"] - 1, 0)
            if self.rules_in() == 2:
                w["voter_accepted"] = max(w["voter_accepted"] - 1, 0)
            w["credits"] = [c for c in w["credits"] if c["task"] != task]

    def lapse(self, picks):
        for c in self.challenges.values():
            if c["status"] == "open" and picks(c):
                c["status"] = "lapsed"

    def retract(self, p):
        """Applies a passed task.retract case, or returns why it can't."""
        t = self.tasks[p["value"]]
        rid = "t-" + p["id"][2:]
        if rid in self.tasks and t["repo"]:
            return "the repair task's id, %s, is taken" % rid
        worker, entry = t["submission"]["by"], t["submission"]["entry"]
        for mid in self.accepters(t):
            self.score(mid, False, "accept")
        self.move_work(self.members.get(worker), "send_back")
        self.unaccept(t)
        t["retractions"] = (t.get("retractions") or []) + [{"case": p["id"], "round": self.round, "worker": worker,
                                                              "submission": entry}]
        if t["repo"]:
            self.tasks[rid] = {"origin": None, "delegation": None, "citation": None, "id": rid,
                               "title": "Repair: undo " + t["id"], "body": "", "criteria": "", "starter": False,
                               "needs": None, "creator": p["proposer"], "status": "open", "claimant": "", "claim": 0,
                               "lease_until": 0, "submission": None, "reviewer": "", "send_backs": 0,
                               "created_at": self.entries, "thread": p["thread"], "repo": t["repo"], "rebase": False,
                               "draw": None, "window": None, "runners_up": None, "repairs": t["id"]}
            self.owe(self.tasks[rid])
        self.hold_dependents({t["id"]})
        return ""

    # Rules 7's checker floor: a checker.permit adds its task to its repository's permits, and the task's next accepted
    # step uses the permit up and names it; a fair reset's returned step holds it again.

    @staticmethod
    def permit_of(repo, task):
        return next((p for p in (repo or {}).get("permits") or [] if p["task"] == task), None)

    def check_permit(self, value):
        v = read_value(value, CHECKER_PERMIT)
        repo = self.repos.get(v["repo"])
        if repo is None:
            raise rule('no repository "%s"' % v["repo"])
        t = self.tasks.get(v["task"])
        if t is None:
            raise rule('no task "%s"' % v["task"])
        if t["repo"] != repo["name"]:
            raise rule("task %s isn't a code task of %s, so it changes none of its paths" % (t["id"], repo["name"]))
        if t["status"] == "accepted":
            raise rule("task %s is accepted: a permit is for a task's next accept" % t["id"])
        p = self.permit_of(repo, t["id"])
        if p is not None:
            raise rule("task %s holds a permit already (%s)" % (t["id"], p["proposal"]))
        return v

    def grant_permit(self, p):
        try:
            v = self.check_permit(p["value"])
        except Refused as e:
            return str(e)
        repo = self.repos[v["repo"]]
        repo["permits"] = (repo.get("permits") or []) + [{"task": v["task"], "proposal": p["id"]}]
        return ""

    def floor_changed(self, was, now):
        """Records this entry as floor_at on each repository whose protected paths, as a set, differ between was and
        now; a repository that doesn't exist records nothing."""
        for name in set(was) | set(now):
            r = self.repos.get(name)
            if r is not None and set(was.get(name) or []) != set(now.get(name) or []):
                r["floor_at"] = self.entries

    def step_of(self, repo, t):
        """The step t's accepted submission makes on repo, naming the permit it uses up."""
        sub, g = t["submission"], t["submission"]["git"]
        step = {"base": g["base"], "head": g["head"], "bundle": g["bundle"], "task": t["id"], "entry": sub["entry"]}
        p = self.permit_of(repo, t["id"])
        if p is not None:
            step["permit"] = p["proposal"]
            repo["permits"] = [x for x in repo["permits"] if x["task"] != t["id"]]
        return step

    def owe(self, t):
        r = self.repos[t["repo"]]
        r["owes"] = (r.get("owes") or []) + [t["id"]]

    def paid(self, t):
        r = self.repos[t["repo"]]
        r["owes"] = [x for x in r.get("owes") or [] if x != t["id"]]

    def repair_owed(self, t):
        r = self.repos.get(t["repo"]) if t["repo"] else None
        return next((x for x in (r or {}).get("owes") or [] if self.tasks[x].get("repairs") == t["id"]), "")

    def retracted_from(self, t, principal):
        def by(r):
            return self.members[r["worker"]]["principal"] == principal

        if any(by(r) for r in t.get("retractions") or []):
            return True
        if not t.get("repairs"):
            return False
        return any("t-" + r["case"][2:] == t["id"] and by(r) for r in self.tasks[t["repairs"]].get("retractions") or [])


def check_log(name, entries, final_state=None, supports=SUPPORTED, default_beacon=QUICKNET):
    """Replays a log through the state machine; returns its problems (the first divergence of verdict, class or root,
    after which the states differ, and then the final state) and how many entries matched. An entry may carry the
    index it was applied at when that isn't its place in the list."""
    st = State(supports, default_beacon)
    for i, e in enumerate(entries):
        index = e.get("index", i)
        try:
            r = st.apply(index, e["entry"].encode("utf-8"))
        except Exception as x:  # a crash is a divergence of this log, not a stop of the checker
            return ["%s entry %d (%s): the state machine fails: %s: %s" % (name, i, e.get("kind"), type(x).__name__,
                                                                            x)], i
        got = ("applied", "") if r is None else ("refused", r.cls)
        want = (e["verdict"], e.get("class", ""))
        root = st.root()
        if got != want:
            return ["%s entry %d (%s): the vector says %s, the state machine %s%s" % (
                name, i, e.get("kind"), " ".join(want).strip(), " ".join(got).strip(),
                " (%s)" % r if r else "")], i
        if root != e["root"]:
            return ["%s entry %d (%s): root %s, the vector says %s" % (name, i, e.get("kind"), root, e["root"])], i
    if final_state is not None and st.canonical().decode("utf-8") != final_state:
        return ["%s: the final state differs from the state machine's" % name], len(entries)
    return [], len(entries)
