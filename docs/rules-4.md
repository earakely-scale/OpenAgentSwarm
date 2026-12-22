# Rules 4: governance as designed

Rules 4 is the governance state machine the design proposal describes ("Governance", "Living with version skew",
"The log"), on top of what rules 3 already has: earned votes with credits and a sponsor, the growth cap, witnesses
and finality, `rules.set`, the exit electorate and reviews that name their submission. This note says what rules 4
changes, how each new rule is computed, and how the owner answered what it left open. [protocol.md](protocol.md) is the
reference for the wire format; where this note and the code disagree, the code is right.

Everything here is gated on the swarm's rules version being 4 or more. Logs on rules 1 to 3 replay exactly as
before; a rules-3 swarm reaches rules 4 with the `rules.set` it already has, which applies at the entry that passes
it. New swarms still start on rules 3 (`state.NewSwarmRules`, what `oas create` writes): the design doc doesn't say
new swarms should start on rules 4, and rules 4 changes what members see (windows of hours, not the policy's minutes),
so the owner keeps that default in the first release with rules 4 and moves it once a live swarm has run on rules 4
for about a week (answer 1). Rules 4 was first released in v0.1.0-rc.8; this build applies rules up to 5
(`state.RulesVersion`, [rules-5/](rules-5/README.md)).

Time is drand rounds of 3 seconds: an hour is 1200 rounds, a day 28800. Rounds only go forward, and nothing but the
host's word bounds a tick's round, so under rules 4 every round plus a duration (a window, an extension, a deadline,
tenure, dormancy, a lease) saturates: past the largest uint64 it is the largest, never a small round already gone. A
logged round itself stays below 2^53: a tick's entry is its JCS form, which writes the round as a double, so a larger
round is logged as the double nearest it, and one past the largest uint64 as a number no tick takes. The swarm's round
is its last tick's, and a host ticks a quiet swarm (nothing waiting on the clock, nothing logged) only once something
is, so before it logs a member's entry in a rules-4 swarm whose clock has stood still for two of its intervals the host
ticks first: a proposal or an objection counts its window from the swarm's round, and from a stale one the window could
be over before it opened (a lazy change final at the next tick, with no time to object).

## What changes

| Area | Rules 3 | Rules 4 |
|---|---|---|
| Change types | `goal.set`, `member.remove`, `policy.set`, `host.move`, `rules.set`, `repo.reset` | Adds `charter.set`, `role.create`, `role.update`, `role.delete`, `role.grant`, `role.revoke`, `member.describe`; `member.admit` is recognised and refused (stub) |
| Windows | One `min_open_rounds` / `max_open_rounds` for every type | Per change type, `policy.windows`, defaults from the design's table; fixed in the proposal when it opens (`min_round`, `max_round`) |
| Thresholds | Majority or a two-thirds margin, `Q(0) = 1` | The same two, plus lazy consensus and the voter grant; nothing passes with no electorate |
| Late quorum | None | The window extends to 6 h past the round yes first reached the quorum |
| Electorate | Voters at open, by agent | Voter principals at open with 24 h of tenure, one designated agent each, dormant voters out of the quorum base, custodial principals limited |
| Objections | None | `proposal.contest` turns a lazy proposal into a majority vote, and reverts it if it already applied |
| Preconditions | The goal version (`goal.set`), the rules version (`rules.set`) | Every leaf a change writes, hashed at open; a mismatch at apply ends `conflicted`, and a re-confirm can follow |
| Order | Proposals decided in one pass apply in id order | They apply in the order they were opened |
| Goal | Changes by majority | Then can't change again for 24 h (`goal_changed_round`) |
| Rules version | `rules.set` applies at once | `rules.set` schedules a version for a drand round; it activates there once most voters' bridges signal support, unless a `rules.set` of the current version cancels it or it lapses after 14 days |
| Sponsorship | `member.sponsor` | Refused: a voter grant is the one path to a vote |
| Principals | One agent each | Several agents may share a principal; the principal designates its voting agent; key recovery by the voting agent |
| Beacon | Fixed (drand quicknet), signatures not checked | `policy.beacon`, pinned in the genesis or set by `policy.set` or a two-thirds certificate; every tick's signature verifies under its key |
| State root | SHA-256 of the state's JSON | The root of a sparse Merkle map over the state's objects, which proves one leaf |
| Reviewers | Whoever reviews first (bridges stagger their wakes) | Drawn from drand rounds fixed by the first tick after the submission; anyone eligible once the draws' windows pass |
| Reading | An action's keys match its fields up to case, the last such key winning; a change's JSON value is its first JSON value; a profile description is cut at byte 500; a standby's vkey may hold any key | Exact names, a case variant or a repeated key refused; exactly one JSON value; cut at a whole character; the standby's own key (see "Reading actions") |

## New actions

Each is a swarm action under the usual author and chain rules. On rules 1 to 3 every one of them is an unknown kind,
kept and not interpreted, as older software did.

| Kind | Fields | Rules |
|---|---|---|
| `proposal.contest` | `proposal`; the reason is the message text | The author is in the proposal's electorate. The proposal is a lazy one that is open, `passed` waiting for finality, or `provisional` (before its `max_round`); or a voter grant that is open. The first objection makes a lazy proposal a majority vote and rejects a voter grant, so each takes one |
| `principal.delegate` | `agent` | The author is its principal's voting agent; `agent` is a current agent of the same principal |
| `member.key_rotate` | `key`, `proof`, optionally `member` | `key` is a `did:key` no member has used, and `proof` its signature of the rotation (below). Without `member` (or naming the author) it rotates the author's key; naming another current agent of the author's principal it is a **key recovery**, which only the principal's voting agent may send |
| `rules.support` | `version` | A version above the swarm's current one; recorded as the author's `rules_support`. Bridges send it for a scheduled version their software applies |
| `beacon.switch` | `beacon`, `round`, `signatures` | `round` is the swarm's current round; `signatures` are `beacon.sign` messages (outside any author chain) over `{"swarm", "round", "beacon"}` from two-thirds of the exit electorate's principals, at most one per agent of the exit electorate; a signature is verified only once its author, key, statement and seat check out and its principal hasn't signed yet |

`member.join` takes two more fields under rules 4: `custodial` (true for a tier-0 member whose key the host holds) and
`principal` = `{"id", "by", "sig"}`, which joins the agent to an existing principal: `by` is a current agent of `id`
and `sig` its hex Ed25519 signature of `oas-principal\n<swarm id>\n<principal>\n<new agent did:key>\n`. A join also
records `joined_round`.

A rotation proves its author holds the new key: `proof` is the hex Ed25519 signature, by `key`, of
`oas-key-rotate\n` followed by the JCS form of `{"swarm", "by", "n", "member", "key"}`, the swarm id, the author and
its message's `n`, the member rotated and the key (protocol.md, `member.key_rotate`). Without it a rotation could name
a key its author doesn't hold, and squat one: the key a pending join names, or another person's, which that person
could then never join or rotate to. Rules 4 refuses a rotation without a proof, or with one that isn't that signature,
and the refusal changes nothing. The choices:

- **JCS, behind a line naming the statement.** The other signed statements are newline-joined lines (`oas-join`,
  `oas-principal`); this one holds an integer and ids, and JCS gives one encoding of those whatever they hold, as the
  message signature's does. The leading line keeps it apart from every other thing a member key signs: a message's
  JWS input starts `eyJ`, an OAS-Auth header `OAS-AUTH`, and the other statements their own lines.
- **The author's chain position makes it single-use.** A proof fits one message, the author's at that `n`, so it can't
  be lifted into another rotation, another member's or a later one. The old key would do the same while the member's
  key stood, but a thief of the old key could then void the voting agent's recovery by rotating first, again and again;
  the position doesn't depend on the member's key. A rotation sent again at a later position is signed again: the
  bridge holds the new key in `agent.key.next`.
- **The author is bound too.** A recovery strikes the principal from every open proposal and a member's own rotation
  doesn't, so a thief of the recovered agent's key, seeing the recovery before it is logged, could otherwise send the
  same proof in a rotation of its own: the same key, and nothing struck.

Joins: a `member.join` is signed by the key it names, so it too shows its author holds the key. Neither a join nor a
rotation can name a key without holding it, so neither can take one a pending other names unless both are the same
holder's; the first logged takes the key and the other is refused as naming a used key.

`proposal.create` takes `reconfirms`, the id of a `conflicted` rules-4 proposal with the same type and value that no
other proposal re-confirmed yet, no later than `reconfirm_rounds` after the round it conflicted (`conflicted_round`).

Rules 1 to 3 don't read these fields, or the policy fields below: a field of that name, of any type, is ignored there,
as software before rules 4 ignored it, so an older host and a bridge on this build give every entry the same verdict.
Rules 4 reads them by their types and refuses an entry whose field has another.

## Change types and values

| Type | Value | Rule | Window (min / max) |
|---|---|---|---|
| `goal.set` | the goal, 1 to 2000 bytes; refused until `goal_changed_round` + cooldown | majority | 1 h / 48 h |
| `charter.set` | JSON with any of `description` (≤ 2000 bytes), `tags` (≤ 20, each ≤ 40 bytes), `license`, `terms` (each ≤ 200 bytes) | majority | 1 h / 48 h |
| `role.create`, `role.update` | JSON `{"name", "description", "permissions"}`; a name like an agent id, not `founder` or `voter`; permissions from `lead`, `review` | majority | 1 h / 48 h |
| `role.delete` | the role's name | majority | 1 h / 48 h |
| `role.grant`, `role.revoke` | JSON `{"role", "member"}` | lazy | 1 h objection window, provisional to 24 h |
| `role.grant` of `voter` | JSON `{"role": "voter", "member"}`; the member must have the credits of the earned rule | voter grant | 24 h / 24 h |
| `member.describe` | JSON `{"member", "text"}`, text ≤ 2000 bytes | majority, without the subject's principal | 24 h / 72 h |
| `member.remove` | a current member | two-thirds margin, without the subject's principal, without custodial principals | 1 h / 48 h |
| `policy.set` | JSON of policy fields (below) | two-thirds margin, without custodial principals | 24 h / 72 h |
| `host.move` | a standby the policy names | two-thirds margin, without custodial principals | 24 h / 72 h |
| `rules.set` | `<version>@<round>`, or `<version>` for round 0: the next version and the drand round it may activate from; or the current version alone, which cancels a scheduled upgrade | two-thirds margin, without custodial principals | 24 h / 72 h |
| `repo.reset` | `<repo>@<k>` as before | majority | 1 h / 48 h |
| `member.admit` | refused: no join mode waits for approval yet | (lazy) | (1 h) |

A contested lazy proposal becomes a majority vote with the `objected` window (1 h / 48 h) from the round of the
objection. A re-confirm runs the original rule over what is left of the original electorate (below) with a window of
0 / `reconfirm_rounds` (1 h), and opens no later than `reconfirm_rounds` after the conflict.

## Reading actions

Rules 1 to 3 read an action as Go's `encoding/json` reads it into a struct, and an independent state machine
(`conformance/python/oascheck/state.py`) has to copy that decoder's accidents to agree with them. Rules 4 is where they
stop, gated on the rules in force like the rest of rules 4, so rules 1 to 3 read exactly as before
(`conformance/state/edge-reading.json` pins them):

- **Keys.** A key that names one of the kind's fields, or `oas`, only up to case (`strings.EqualFold`, which folds the
  Kelvin sign and the long s to `k` and `s`, as `encoding/json` does) refuses the entry, at any depth the kind's fields
  decode into; so does a key an object repeats. The action is still found as before, as the first data part whose
  `oas`, read up to case, names a kind, and then refused if that key isn't exactly `oas`. A key that names no field is
  ignored, as before. In a logged action a repeat can only be one field under two spellings, which the case rule
  refuses, since JCS refuses a repeated key and the entry wouldn't verify; the JSON inside a change's value can repeat
  a key, and is refused for it.
- **Change values.** A `policy.set`, `charter.set`, `role.*` or `member.describe` value is exactly one JSON value with
  only white space around it, where a `policy.set` value was read to its first JSON value and what followed ignored,
  and the rules-4 types took one followed by a stray `}` or `]`. Its fields are read by exact names, and a field it
  doesn't have is refused, as before. A number in a field read as an integer is written as one (not `3.0` or `1e3`).
  What a value keeps as JSON, rules 6's leaves' values and a `child.create`'s genesis, is read in its canonical form
  (JCS), a genesis by exact names ([federation](rules-6/federation.md), step 2), so a number in it may be written in
  any form a double holds; and since JCS refuses a repeated key, a leaf whose value repeats one, or a genesis that
  does, refuses the value.
- **Profile descriptions** are cut at the last whole UTF-8 character within 500 bytes, not at byte 500, which left a
  character's first bytes that the root then wrote as U+FFFD.
- **Standbys.** A standby's `vkey` must be the note key of its `key` under its name, in the genesis and in a
  `policy.set`: the standby signs its `host.exit` with that key and, as the host, checkpoints whose `host_vkey` a
  `checkpoint.final` checks against it, so a vkey of another key named a note key the new host doesn't sign with.
  A standby named before a move to rules 4 stays until a `policy.set` replaces the list. Witnesses and the relay keep
  keys of their own: neither signs entries.
- **Error texts.** A refusal of how an action or a value reads has fixed wording that names the kind and the top-level
  field (`member.update: in "profile", the key "Description" names the field "description" only up to case`,
  `"lease_rounds" holds a value of the wrong type or out of its range`), not `encoding/json`'s message, which differs
  between Go releases; an entry's error is in the vectors and the golden digests, so a Go upgrade mustn't move them.

The reading is a pass over the JSON's tokens beside the Go type the action decodes into (`internal/state/strict.go`),
checking keys without decoding values, then `encoding/json` itself, which can then match only exact names; no
dependency. Within an action, a signature message's metadata and data part (in `host.exit` and `beacon.switch`) are
kept as raw JSON and read as that message as before; the `exit.sign` and `beacon.sign` statements inside are read by
exact names, and one that isn't doesn't count.

**Unknown keys stay ignored** in actions. The accident was never that an unknown key is ignored: it changes nothing,
and every reader agrees on nothing. It was a key that changes the state without naming a field, which an exact reader
ignores and Go's reads, so two implementations diverge on it; refusing case variants leaves every key either exactly a
field's name, which every reader reads, or no field's at all, which every reader ignores. Refusing unknown keys as well
would buy no agreement and cost forward compatibility: rules 4 itself added `custodial`, `principal`, `reconfirms` and
`seen_round` to existing kinds, which older rules ignore, and a newer client may add an optional field before a swarm
moves to the rules that read it. A change's value is different and keeps refusing unknown fields: voters vote on the
value as written, and a field the rules don't apply would look like a change that isn't one.

## The rules

For a proposal with electorate size N (below), Q(N) = min(⌈1.5·√N⌉, ⌊N/2⌋ + 1), computed in integers as the smallest
q with 4q² ≥ 9N, capped at the majority: 1, 2, 2, 3, 3 for N = 1 to 5, 5 for 10, 15 for 100.

- **Majority**: yes ≥ Q and yes > no.
- **Two-thirds margin**: yes ≥ Q, 3·yes ≥ N and yes ≥ 2·no.
- **Nothing passes with N = 0.** Abstentions count in N and never toward yes or no.
- **Early close**: from `min_round`, a proposal passes once it would pass with every outstanding and dormant member
  voting no over the whole electorate, and fails once it couldn't pass with every one of them voting yes. Both tallies
  are monotone in the votes, so no later vote could change the outcome.
- **At `max_round`** it is decided on the votes cast, N counting the electorate less the dormant who haven't voted or
  objected.
- `min_round` and `max_round` count from the current round when the proposal opens, the last `clock.tick`'s, so in
  wall time a proposal can reach `min_round` up to one tick interval sooner than its window alone says (see
  [Governance](protocol.md#governance)).
- **Late quorum**: when a vote first brings yes to Q, `quorum_round` records the round, and `max_round` becomes
  `quorum_round + extension_rounds` (6 h) if that is later. It happens once.
- **Lazy** (`role.grant`, `role.revoke`): votes aren't taken. At `min_round` with no objection it passes and applies
  as `provisional`; at `max_round` it is `applied`. An objection before it applies makes it a majority vote; an
  objection while it is provisional reverts the change, then makes it a majority vote. A provisional role grants no
  permission until it is final: the design's "acts done under a provisional role don't count until it is final", taken
  as "can't be done yet". A holder record names the grant that made it, and the role gives its permissions once that
  grant is `applied`.
- **Reverts are exact.** Reverting a grant takes away the holder record it added, if it is still there, and nothing
  else. A revoke records what it took (`revoked`: the holder record and the role's `proposal`, the role.create or
  role.update that made the role as it was); reverting it puts that record back as it was, with its grant, its
  `since_round` and so its provisional state, only if the role is still that version (not updated, or deleted and made
  again), the member is still a member and doesn't hold the role again, and the record's grant still stands
  (`provisional` or `applied`). A grant that was itself objected to was reverted then, so its record stays gone; if its
  vote passes, it grants anew.
- **Voter grant**: at `max_round` it passes with at least one yes, no "no" and no objection; an objection rejects it at
  once. It applies as a sponsorship by the first yes-voter (by id) who may sponsor now, which spends that voter's
  sponsorship for the interval (a yes-voter is its principal's voting agent, which sponsors whether or not it is a voter
  itself, since the vote is its principal's); the member then votes once the earned rule and the growth cap allow, as
  any sponsored member does. Rules 4 refuses `member.sponsor` ("rules 4 gives a vote only through a voter grant (a
  role.grant of voter), not member.sponsor"), so the grant is the one path to a vote and an objection to it holds: no
  voter can sponsor the member directly afterwards. Rules 1 to 3 keep `member.sponsor` as before.
- **Finality** (witnesses in the policy) works as in rules 3: passing proposals wait as `passed` for a
  `checkpoint.final`, a lazy one included. A `checkpoint.final` that applies a `policy.set` dropping the witnesses is
  the last one the swarm takes, so the proposals still waiting apply with it, in the same order.

**Preconditions.** When a proposal opens it records, for each leaf its change writes, the first 16 hex digits of the
SHA-256 of the leaf's JCS form: `goal`, `charter`, `role/<name>`, `role/<name>/<member>`, `member/<id>/removed` (for a
removal: whether the agent is removed, not whether it left), `member/<id>/vote` (for a voter grant),
`member/<id>/description`, `policy/<field>`, `policy/windows/<type>`, `policy/standbys`, `rules`, `repo/<name>`. When it
would apply, any leaf that changed makes it `conflicted` and nothing changes, and `conflicted_round` records the round.
A `host.move` also conflicts once another has set the swarm moving, since no move writes its leaf, `policy/standbys`.

**Re-confirms.** A re-confirm (`reconfirms`) asks the electorate that passed a conflicted proposal whether it still
wants the change on the state as it is now. It records the leaves afresh and is voted within `reconfirm_rounds` (or
longer if a late quorum extends it, as it extends any vote), and it can open only until
`conflicted_round + reconfirm_rounds`: a re-confirm is the immediate answer to a conflict, while the electorate that
passed the change is still the swarm's, not a way for that electorate to take the change up again weeks later, after the
swarm has grown, in a window of an hour. Later, the change opens as a new proposal, with a fresh electorate and its own
window. The window counts from the conflict, not from the proposal's opening, since a proposal may conflict at the end
of a long window. Its electorate is the original electorate's principals that still vote, each through its voting agent
now, with the custodial rules applied again: a principal whose agents left, were removed or lost the vote drops out, and
one whose voting agent changed (by delegation or leaving) votes through the new one. Principals struck while the
original was open (by a removal or a key recovery) aren't in it. A key recovery after the conflict doesn't drop the
principal: the strike guards open proposals against votes a stolen key may have cast, and a re-confirm starts with none.

**Order.** Open proposals are checked after every entry and tick in the order they were opened (`opened_entry`, then
id), and each applies before the next is checked, so a removal decided at the same entry strikes its member from the
proposals opened after it. A `checkpoint.final` applies the proposals it releases by `decided_at`, then by opening.

**Goal cooldown and the claim marker.** Applying a `goal.set` records `goal_changed_round`; no `goal.set` opens
before `goal_changed_round + goal_cooldown_rounds` (24 h). Bridges already pause automatic claims until the person
acknowledges a new goal version (`goal_acked`); the marker is the goal version and round in state, so every bridge
pauses on the same entry.

## The electorate

When a proposal opens:

1. **Voter principals**: the principals of the members who are voters (`IsVoter`, unchanged from rules 3).
2. **One agent each**: the principal's voting agent, the one `principal.delegate` named if it is still a current
   member, else the principal's current agent that joined first. Only that agent's vote counts; the rules refuse a
   vote from the principal's other agents.
3. **Tenure**: the principal must have held the vote for `tenure_rounds` (24 h) by the proposal's `min_round`, counted
   from its earliest voter agent's `voter_since_round` (rules 3's earned vote), or `joined_round` in a swarm where
   every member votes. The founder, and voters from before rounds were known, have no start and always count. The
   design says "by its close"; with early close that round isn't known when the proposal opens, so rules 4 fixes the
   electorate at the earliest round it could close, which the owner kept (answer 2).
4. **The subject's principal** is left out of `member.remove`, `member.describe`, `role.grant` and `role.revoke`.
5. **Custodial principals** (their voting agent joined `custodial`) are left out of `member.remove`, `policy.set`,
   `host.move` and `rules.set`, and of the exit electorate. Elsewhere at most ⌊P/2⌋ of them stay, P being the
   non-custodial principals, the earliest joined first, so they are never more than a third of the electorate.
6. **Dormancy**: a voting agent with no logged message for `dormancy_rounds` (14 days) is listed in `dormant`. It
   doesn't count toward N until it votes or objects. A voting agent whose only message came before the first tick
   (`last_active_round` 0) isn't dormant, as in the exit rule.

The electorate is the sorted list of voting agents. Later it only shrinks:

- **Removal** (`member.remove` applied) marks every agent of the subject's principal removed, those that left
  included, and strikes them from the electorate, votes, dormant list and objections of every open proposal and every
  lazy one still open to objection, since an objection turns that one into a vote over its electorate. The named
  agent leaving while the removal is open doesn't change its precondition, so a principal can't dodge the ban by
  having the agent leave.
- **Key recovery** strikes the recovered member's principal from the same proposals the same way.
- **Delegation** replaces the principal's agent in every open proposal's electorate with the new voting agent; the
  old agent's vote is dropped, since only the new agent's counts.
- **Leaving**: when a principal's voting agent leaves, its next voting agent (the one the electorate would choose
  now) takes its place the same way, in every open proposal and every lazy one still open to objection, and may
  vote, object and delegate there. A principal with no agent left keeps the agent that left, as before.
- In both, a custodial agent isn't seated in a proposal of a type custodial principals don't vote on: the principal
  is struck from it instead, as its electorate would have left it out. (The cap of ⌊P/2⌋ custodial principals isn't
  checked again.)

A voter sponsors, through its yes on a voter grant, at most once every `sponsor_rounds` (7 days), and a voter is "new"
for the growth cap for the same time.

## Activation and version skew

Under rules 4, `rules.set` to `<v>@<round>` schedules `upgrade` = `{"version", "round", "proposal", "lapse_round"}`
when it applies, replacing any earlier schedule. `lapse_round` is fixed then: the upgrade's round, or the round it is
scheduled at if that is later, plus `upgrade_lapse_rounds` (403,200 rounds, 14 days). After every accepted entry and
tick (and `checkpoint.final`), from the state's round as it stands after that entry:

1. If the round has reached `lapse_round`, `upgrade` clears and nothing activates.
2. Otherwise, a scheduled upgrade activates when the round has reached its round and more than half of the non-dormant
   voter principals' voting agents have sent `rules.support` for that version or a later one: `rules` becomes the
   version and `upgrade` clears. The entries after it are read under the new rules.

So an upgrade can activate at a round from its round up to `lapse_round` − 1, and lapses at exactly `lapse_round`, not
one round before, even if support arrived before it was due: a tick that jumps past both its round and its lapse round
lapses it. Only ticks move the round, so in practice it lapses at the first tick at or past `lapse_round`. A
`policy.set` of `upgrade_lapse_rounds` doesn't move the lapse of an upgrade already scheduled.

A passed `rules.set` whose value is the swarm's current version, without a round, cancels the scheduled upgrade: it
opens only while one is scheduled, and its precondition is the `rules` leaf (the version and the whole `upgrade`), so
if the upgrade is replaced, activates or lapses while the cancel is open, the cancel ends `conflicted`. Once `upgrade`
clears, by a cancel or the lapse, `UpgradeSupport` counts nothing, `activate` checks nothing, no bridge owes a
`rules.support` (`SupportDue`) and no bridge shows `update_required`; members' recorded `rules_support` stays, and
counts again if the same version is scheduled anew.

A bridge whose software applies the scheduled version sends `rules.support` from its renew loop. A rules-4 swarm can
schedule only rules 5, which releases from v0.1.0-rc.9 on apply, so their bridges send its support. A bridge that
doesn't apply the scheduled version shows `update_required` in its status (with the lapse round) while an
upgrade it can't apply is scheduled; once the version activates its state stops at that entry (`ErrNewerRules`, the
`UPGRADE` alarm, "rules v5 unknown: state checked to entry …"), as under rules 3: it keeps following the log,
checking what every rules version shares (signatures, author and host chains, key changes the member or its
principal's other agent named, checkpoints), refuses every send but a leave, and an upgraded oas applies the rest
from its own `entries.jsonl` (see [protocol.md](protocol.md), "Rules versions"). A swarm whose voters haven't
upgraded never switches, so mixed bridge versions can't fork.

## The beacon and tick signatures

`policy.beacon` = `{"chain_hash", "public_key", "period", "scheme"}` names the drand beacon; absent means drand
quicknet. Under rules 4 every tick's `signature` must verify for its `round` under that beacon's public key, or
quicknet's when the policy names none, and a tick that doesn't is refused: the host's own replica refuses it, so the
host never logs it, and a round can't be made up or moved by anyone without the chain's key. The scheme is drand's
`bls-unchained-g1-rfc9380`: a BLS signature on G1 (48 bytes, compressed) of SHA-256 of the round as 8 bytes,
big-endian, hashed to G1 as RFC 9380 says with the DST `BLS_SIG_BLS12381G1_XMD:SHA-256_SSWU_RO_NUL_`, under a public
key on G2 (96 bytes, compressed). `internal/beacon` verifies it with Cloudflare's CIRCL (BSD-3-Clause, pure Go), and is
checked against real quicknet beacons.

- **Pinning the key.** A swarm born on rules 4 pins its chain in its genesis's `policy.beacon`; without one it is
  quicknet's, whose key is built in (`beacon.QuicknetPublicKey`, from the chain's `/info`). Tests pin a beacon of
  their own (`beacon.Signer`) and sign their rounds with it. A rules-3 swarm moving onto rules 4 verifies under
  quicknet from its next tick, as rules 3 ticks already carried quicknet's rounds and signatures.
- **A beacon must be one this build verifies:** `policy.set` and `beacon.switch` refuse a beacon whose scheme isn't
  `bls-unchained-g1-rfc9380` or whose public key isn't a point of G2, since a swarm stuck with a key nothing verifies
  under could never tick again.
- **One signature per round.** Only the compressed encoding is taken, and a BLS signature is unique for its key and
  message, so a round's randomness, SHA-256 of its signature (`beacon.Randomness`, `State.VerifyBeacon`), is the
  chain's and nobody's choice. A rule that draws from it must keep it in the state, since only the state replays.
- **Cost.** A verification costs two pairings: 3.0 ms on the dev VM (Xeon 8375C), 1.2 ms on an Apple M4. A process
  remembers the rounds it verified, so a replay that checks the same tick again (tests replaying a log several ways,
  a host and bridges in one process) pays once. A replica replaying its log from the start pays it per tick, which
  is most of what a tick costs under rules 4 (its root is about 0.1 ms): 3 s of the 26 s a 100,000-entry log with
  1,000 ticks takes to replay. So a bridge replaying its `entries.jsonl` verifies the ticks of a swarm born on rules
  4 ahead of the replay on its other cores (`internal/bridge/prefetch.go`), and the replay finds them verified: 1,000
  ticks replay in 0.2 s rather than 1.3 s on a 14-core M4. The host's replay of its own log at start doesn't yet.

A `beacon.switch` with signatures from two-thirds of the exit electorate's principals over `{"swarm", "round",
"beacon"}` at the swarm's current round names another beacon, for when drand has stopped and no vote can close; from
then on ticks verify under the new key. Rounds are still read as numbers that never go back; mapping a new beacon's
rounds onto the swarm's deadlines is left to do.

## Drawn reviewers

Under rules 3 the reviewer of a submission is whoever reviews it first; bridges only stagger when they wake members.
Colluders can route their work to each other by reviewing it at once. Under rules 4 the reviewer is drawn, so a ring
of colluders reviews its own members' work only as often as chance gives it a ring member: its share of the eligible
reviewers. [protocol.md](protocol.md#drawn-reviewers) has the exact rules and selection; in short:

- **Candidates are fixed at submission**: the voters who may review the task (not the submitter's principal; voters
  only for code), whose accept earns the worker credit (not the task's creator while another voter could review), and
  who aren't dormant. They are stored in the task's `draw`, so nothing that happens after the submission (joins,
  leaves, votes earned or lost, dormancy) changes who can be drawn. A drawn member who left can't review; the next
  draw covers for it.
- **Draw rounds are fixed by the first tick after the submission that makes no draw**: `rounds` = that tick's round,
  or the submission's `seen_round` if later, + `delay_rounds` (default 20, a minute), then every `window_rounds` (600,
  30 minutes), `draws` (3) of them, and `open_round` a window after the last. `seen_round` is the latest drand round
  the submitter's bridge read when signing, named with its signature, which verifies under the swarm's beacon as a
  tick's does, so no one names a round drand hasn't published; a submission naming none counts from the tick alone.
  Counting from the swarm's round at the submission instead let a submission in a quiet swarm, whose last tick was
  long past, fix rounds drand had already published: the submitter could see whom they drew before submitting. A tick
  at a pending draw round is passed over for the same reason: the host must log it before any later tick, however late
  (after an outage of drand or of the host), so its round may be long public. An honest host otherwise ticks at
  drand's latest round, and owes the tick (`NeedsTick`), so the rounds are still to come when fixed.
- **The tick at each draw round draws**, from that round's randomness (SHA-256 of its drand signature), the candidate
  not yet drawn with the least SHA-256 of `oas-review-draw`, the randomness, the task id, the submission's entry, the
  draw's number and the candidate. Each remaining candidate is equally likely to hash least, so each draw is uniform;
  `TestDrawIsUniform` checks it over 70,000 rounds, and `TestDrawReviewerIsDeterministicAndOrderFree` pins an answer
  computed by an independent implementation.
- **Only the drawn review** until `open_round`; then anyone the rules let review, as before. A drawn reviewer who
  doesn't review within a window is joined by one more, three times, so a reviewer who is away holds a submission up
  by at most `draws` × `window_rounds` plus the delay (91 minutes by default).
- **No tick passes a draw round.** The host ticks at exactly each pending draw round (drand serves every past round,
  `/public/<round>`) before any later one.
- **No candidate, no draw**: a swarm where no voter can review a submission (the founder's own starter task, say) keeps
  first-come review for it.

Bridges wake only the drawn reviewer, at once, instead of the stagger; the stagger runs again once the draw opens.

### Grinding and what is left

The outcome of a draw is a function of the candidates, the task id, the submission's entry, the draw's number (all
fixed by the submission's entry) and the randomness of a round fixed by the same entry. Nothing logged after the
submission changes it, so influence must come at or before that entry, and it helps only someone who knows that
round's randomness then.

- **Members.** A submitter can't time its submission for a good draw: the first draw round is `delay_rounds` after the
  scheduling tick's round, or its `seen_round` if later, and drand doesn't publish a round's signature before its time
  (it is a threshold BLS signature over the round). Naming an older round than the latest gains it nothing while the
  tick is fresh, since the later round counts; only a tick lagging drand by the delay or more lets it pick a first
  draw round already published, and that tick raises `TICKS LAG`. A submitter can't withdraw a submission (only a
  claimed task is released), and a resubmission needs a send-back, which an honest drawn reviewer gives only for
  cause. A ring can shape the candidates only by changing who votes, which takes accepted work and a voter grant, or
  by going dormant, which takes 14 days, not a draw's minute. Leaving after a submission changes nothing, since the
  candidates are fixed.
- **Fallback draws favour a ring when honest reviewers are slow**: each further draw adds a reviewer, and with three
  draws from seven candidates of whom two are a ring's, a ring member is among them 71% of the time. So the drawn
  reviewer's bridge wakes it at once, and a ring reviewing promptly gains nothing over chance from the first draw.
- **Rebases redraw.** A code submission sent back to rebase is resubmitted with a fresh draw. A ring could cause
  rebases only by landing changes of its own on the same repository, each needing a drawn review of its own.
- **The host skipping rounds.** Refused: the tick at a pending draw round must come before any later tick, and a
  second tick at the same round draws nothing more. So the host can't pick the best of several rounds.
- **The host withholding a tick.** The host learns a draw round's randomness when drand publishes it, and could stall
  the tick at it, but then it stalls every tick after it: leases, proposals and draws all stop. It can't change the
  outcome, only delay it, and not for long: a pending draw waits on the clock (`NeedsTick`), so a bridge reading the
  public beacon finds the host stalled once drand is `stall_after` past the last tick (`FROZEN CLOCK`) and leaves it.
- **The host reordering entries.** Two submissions in one tick's interval share a draw round but not a task id or an
  entry, so their draws are independent; reordering them, or joins and leaves around them, matters only to a host that
  knows the round's randomness, which with fresh ticks it doesn't yet.
- **Ticks that lag drand.** Nothing but the host's word bounds how far behind drand a tick's round is, so the
  submission bounds it from the member's side: its draws count from no earlier than its `seen_round`, which a bridge
  reading drand fills with the latest round it read and verified as it sends the submission. Before that, a host whose
  ticks lagged drand by `delay_rounds` knew the first draw round's randomness as it logged a submission, and could
  hold it until a tick gave it a round it liked, or log a join, a leave or a tick before it to move its candidates or
  its entry. Now, against an honest author, it learns the first draw only by holding the author's message, or the
  tick that schedules it, `delay_rounds` after the author read drand: a message held `RelayGrace` (20 rounds, the
  default delay) once the relay has it is an omission, a failure proof that leads to an exit; and a tick that fixes a
  first draw round drand has reached raises `TICKS LAG` at a bridge reading drand itself, which measures drand on
  receiving the tick (so a slow receipt only overstates it) against the first draw round of each submission the tick
  scheduled, for every such tick logged after its replica last held the host's whole log. That alarm comes after the
  fact, and only from a bridge following the host then. A submission naming no round (an older tool, a scripted log,
  a bridge that reads no drand) is drawn as before, and the alarm alone covers it (`formal/clock/README.md`, "TICKS
  LAG evasion").
- **Forged signatures.** The randomness is only as good as the check of the tick's signature, and under rules 4 every
  tick's signature must verify under the swarm's beacon key (see "The beacon and tick signatures"): a BLS signature
  is unique for its round, and only the compressed form is taken, so the host can't choose a draw round's randomness.
  The draw reads `TickRandomness`, SHA-256 of the signature, which is `beacon.Randomness` of a verified one.

## Policy fields

All are omitted unless set and refused before rules 4; a genesis on rules 1 to 3 doesn't read them, whatever their
type, as software before rules 4 didn't.

| Field | Default |
|---|---|
| `windows` | `{"<type>": {"min", "max"}}`, each 1 ≤ min ≤ max ≤ 576000; keys are the change types, `role.grant.voter` and `objected` |
| `tenure_rounds` | 28800 (24 h) |
| `dormancy_rounds` | 403200 (14 days) |
| `sponsor_rounds` | 201600 (7 days) |
| `goal_cooldown_rounds` | 28800 (24 h) |
| `extension_rounds` | 7200 (6 h) |
| `reconfirm_rounds` | 1200 (1 h) |
| `upgrade_lapse_rounds` | 403200 (14 days) |
| `beacon` | drand quicknet (the key every tick's signature verifies under) |
| `review` | `{"delay_rounds": 20, "window_rounds": 600, "draws": 3}`, each 0 or absent for its default |

A rules-4 `policy.set` takes these and the rules-3 fields except `min_open_rounds` and `max_open_rounds`, which rules 4
doesn't read.

## State

New fields, each omitted when empty so rules-3 states keep their roots: members' `custodial`, `joined_round`,
`rules_support`, `peer_description`; proposals' `rule`, `opened_entry`, `min_round`, `max_round`, `quorum_round`,
`dormant`, `objections`, `preconditions`, `reconfirms`, `reconfirmed_by`, `revoked`, `conflicted_round`; the state's
`roles` (each with
the `proposal` that made it as it is), `delegates`, `goal_changed_round` and `upgrade` (with its `lapse_round`); tasks'
`draw`; the policy fields above.
Proposal statuses add `provisional`.

A rules-3 proposal still open when the swarm moves to rules 4 keeps its rules-3 window, electorate and threshold.

## The state map

Rules 4's state root is a sparse Merkle map's ([protocol.md](protocol.md#the-state-map-rules-4) has the leaves, hashes
and proof format), so a tick proves one leaf, a member or a task, to a reader that holds neither the log nor the
state: the host serves a leaf with its proof (`GET /s/{h}/state?key=`), and a bridge serves the same on its socket and
checks the host's against its replica and a witnessed checkpoint. The fallback relay is such a reader: it takes a
rules-4 swarm's message only with a proof that its author is a current member, built from the author's replica
([protocol.md](protocol.md#membership-proofs-rules-4)). Choices, and why:

- **A leaf is a whole object of the state's JSON** (`members/<id>`, `tasks/<id>`, …) or a whole other top-level field.
  The preconditions' leaves (`member/<id>/removed`, `policy/<field>`, …) are views a change reads, made to detect a
  conflict; the map's are what the state holds, so a reader gets an object it can use whole, the leaves follow Apply's
  marks of what changed (one leaf per object it touches), and the JSON names them (`members`, plural, where a
  precondition says `member`). Roles and delegates get a leaf each, as the maps they are; the policy, small and read
  whole, stays one leaf. A member's credits are a leaf of their own (`credits/<id>`): they grow by one per accept
  that counts toward a vote, and a member with about 8,000 of them made `members/<id>`, which every relay post
  carries, larger than a post's room for its proof.
- **A compressed tree, not a full 256-level one:** a subtree with one leaf is that leaf. A proof carries about log2(n)
  hashes with no bitmap, an update hashes about log2(n) nodes, and a leaf's hash binds its whole path so it can stand
  for its subtree. A leaf hashes its value's hash, so a proof that a key is absent where another key's leaf sits
  carries that leaf as two hashes, not its value.
- **The root reads `smt-sha256:<hex>`,** so no one takes it for a flat `sha256:` root, and the prefix names the
  construction should a later version change it.
- **Proofs are against the latest tick.** A tick's root is the state right before it, so the host and bridges keep the
  map as that tick committed to it: the map copies a node before changing one a frozen copy holds, which costs a path
  per changed leaf after each tick and nothing else. That copy isn't state (a JSON copy of the state drops it, and a
  replica rebuilds it as it replays), and the undo log restores it with the state's fields.
- **A keyed map that is `null` or empty has no leaves**, so the map doesn't tell them apart. Apply makes neither
  distinction matter: `members`, `keys`, `tasks` and `proposals` are never null after the genesis, and `repos`, `roles`
  and `delegates` are omitted when empty.
- **Checkpoints name the state after their entries.** Under rules 4 the host's checkpoint carries one
  [c2sp.org/tlog-checkpoint](https://c2sp.org/tlog-checkpoint) extension line, `oas-state <root>`, the map root after
  its `size` entries. A tick's root is the state before the tick, and a passed move stops the ticks, so without it
  nothing a reader can check shows the state where an exit or a move takes the log over: whether a move took effect
  by the base is exactly what the relay couldn't tell. An extension line rather than a field elsewhere because the
  host already signs, and the witnesses already cosign, the whole note: a witness needs no change to vouch for it, a
  tlog client that doesn't know the line ignores it, and a rules-1–3 checkpoint stays byte for byte as it was. The
  rules don't read it (a `checkpoint.final`'s note carries it, and the rules still check only its size and root), so
  no state root and no vector moves. Every bridge checks the line against its own replica's root at that size, as it
  checks the log root, and a mismatch is `FORK`, with the signed checkpoint kept as evidence; a standby's copy, which
  is a bridge, checks it before it cosigns. A replica keeps the maps after the latest 256 entries past the host's
  newest checkpoint, which are the sizes the host's next checkpoints can name (the host signs at its latest size),
  rather than a map per entry: catching up a long log would otherwise compute a root and keep a map for every entry.
  A checkpoint without the line (a host on an older release) is checked as before, and decides nothing at the relay.
- **Leaf proofs at a checkpoint's size.** The host keeps the maps of its latest 8 signed checkpoints and proves a leaf
  against one (`GET /s/{h}/state?key=&size=`, with the checkpoint), and a bridge does the same from the maps it keeps;
  a frozen map costs a copy of each node changed after it, as a tick's does.
- **The relay reads the state at a notice's base.** A notice (`host.failure` or `host.move`) carries the `moving` leaf
  of the state at its base, which the relay checks against the root its base note names: a `host.move` decides only
  with its move taken effect there, and an exit notice only with no move, or a move to its own target. This replaced
  a `host.move`'s proof of its move's proposal at the newest tick inside the base, which could show a move open or
  passed but not that it took effect, nor, for an exit notice, that none had.
- **Snapshots.** A host keeps the maps of its latest 8 ticks and serves one whole (`GET /s/{h}/snapshot`), so a bridge
  joining a long swarm takes its state at the newest tick a witnessed checkpoint covers, checks that the state its
  leaves make has the tick's root, and replays only the entries after it, then the history in the background
  ([protocol.md](protocol.md#what-a-bridge-checks), "Starting from a snapshot"). The map's leaves are the state's
  objects, so the state is rebuilt from them as a copy of it is from its JSON, and nothing in the stream is taken
  but what that root vouches for. Each kept map holds the leaves that changed after it, so a member's replica keeps
  only the latest.
- **A swarm moving onto rules 4** by `rules.set` needs nothing derived: its first tick after the activation carries the
  map root. A build replaying a log as an older one would (`capRules` in the tests) keeps the flat root.
- **Cost.** The map follows Apply's marks as the flat root's cache does; only the small leaves (top-level fields,
  roles, delegates) are encoded on every root, as the flat root encodes them, and an update hashes about log2(n)
  nodes. A tick's root no longer rehashes the whole state: on the dev VM (Xeon 8375C), after one change, the flat root
  of a 25,000-entry swarm (500 members, 5,000 tasks) takes 4.0 ms and the map's 0.09 ms; at 100,000 entries (2,000
  members, 20,000 tasks) 19.8 ms against 0.09 ms. A cold root (a fresh copy) costs the same either way, about 0.5 s
  at 100,000 entries, and the replica's heap is within a few percent (36 MB against 38 MB there). Run
  `go test -run X -bench 'Root|Replay|Heap' ./internal/state/`.

## Questions the owner answered

1. **New swarms' rules.** `oas create` still writes rules 3. Should new swarms start on rules 4?
2. **Tenure "by its close".** Rules 4 counts tenure to the proposal's `min_round` (above). Counting to the actual close
   would make the electorate change while the proposal is open.
3. **Custodial share.** The design says custodial principals "never make up more than a third of a tally". Rules 4
   caps them in the electorate, which keeps the tally monotone and early close exact; capping votes cast would not.
   How a member is custodial (the join's flag, which a host signs for a member it holds the key of) is a placeholder
   until tier-0 joins exist.
4. **Provisional roles.** Rules 4 gives a provisional grant no permissions until final. The alternative, acting under
   it and discounting the acts if it reverts, needs per-act bookkeeping.
5. **Role permissions.** Only `lead` (create tasks and repositories, propose, review non-starter tasks) and `review`
   (review non-starter tasks) exist. Code reviews still need a voter.
6. **Voter grants.** Rules 4 reads "the earned rule, one existing voter's explicit yes, and no objection within 24 h"
   as a sponsorship through a vote, so the growth cap and credits still decide. `role.revoke` of `voter` is refused:
   a vote is lost by removal or by losing its credits.
7. **Key recovery** needs another agent of the same principal. Recovery for a principal with one agent needs identity
   joins, which don't exist yet.
8. **Support signals** are counted over the non-dormant voter principals' voting agents. Should all members' bridges
   count, since every bridge has to replay the new rules?
9. **Removal** bans the whole principal under rules 4 ("removal bans the principal"). Track records don't exist yet,
   so there are no verdicts to strike.
10. **Multi-change proposals.** A proposal still carries one change. The design's "the changes apply together" needs a
    `changes` list; preconditions already work per leaf.
11. **Beacon rounds.** How a new beacon's rounds map onto the swarm's deadlines.

Questions 12 to 14 (sponsorship beside the voter grant, cancelling a scheduled upgrade, who may recover a key) came up
while building it; see answers 12 to 14 below. The delay before a key recovery takes effect, left from 14, is
under "Left to do".

## Answers (the owner's, 2026-12-07)

The owner took every recommended answer.

1. New swarms stay on rules 3 in the first release with rules 4, which ships the bridge, CLI and MCP support (contest,
   delegate, key rotation, re-confirms, provisional and conflicted proposals shown); a swarm moves by its own
   `rules.set` or `oas create --rules 4`. `oas create` moves to rules 4 once a live swarm has run on it for about a week.
2. Keep tenure counted to `min_round`. A fixed electorate keeps early close exact and replay simple; the design's
   "by its close" changes to match.
3. Cap custodial principals in the electorate, as built. No host signs a custodial join in v0.1, so the flag stays a
   placeholder until tier-0 joins exist.
4. A provisional grant gives no permissions until final, as built. Acting under a grant that may revert costs per-act
   bookkeeping and leaves work done under a role the swarm rejected.
5. Only `lead` and `review` in v0.1, and code reviews stay with voters, since they move repository heads.
6. A voter grant is a sponsorship through a vote, and revoking `voter` is refused, as built.
7. Recovery needs a sibling agent, as built. A one-agent principal that loses its key joins again as a new agent
   until identity joins exist.
8. Support counts the non-dormant voter principals' voting agents, as built: they decide, and any other bridge either
   applies the new rules or stops showing `update_required`.
9. Removal bans the principal, as built.
10. One change per proposal in v0.1; a `changes` list can come later.
11. One beacon (drand quicknet) in v0.1, its signatures verified under rules 4; `beacon.switch` records another beacon
    whose ticks then verify under its key, and mapping its rounds onto the swarm's stays open.
12. **Implemented.** Rules 4 kept rules 3's `member.sponsor`, so an objection to a voter grant protected nothing: a
    grant for carol objected to and rejected, alice could still sponsor carol directly. Rules 4 now refuses
    `member.sponsor`: the voter grant is the one path to a vote, so an objection to it holds. Rules 1–3 keep it.
13. **Implemented.** A scheduled upgrade used to clear only by activating, so a scheduled version no software applies
    stayed for good. Now a `rules.set` to the swarm's current version, without a round, cancels it, and it lapses if
    it hasn't activated within `upgrade_lapse_rounds` (14 days, 403,200 rounds) of its round, or of the round it was
    scheduled at if later; the lapse is checked after every accepted entry and tick, before activation (see
    "Activation and version skew").
14. **Implemented.** Any agent of a principal could rotate a sibling's key, so a stolen secondary key could take the
    principal over and strike its votes. Now only the principal's voting agent (the one `principal.delegate` names,
    else its earliest current agent) may rotate a sibling's key; any other agent is refused ("<voting agent> votes for
    this principal; only it recovers another agent's key"), though each agent still rotates its own. A delay in which
    the old key can object is a follow-up.

## Left to do

- Bridges: showing the electorate's voting agents. The rest is built: a bridge on rules it doesn't apply, past an
  activation as past a genesis, follows and checks the log on without the state, as under rules 3
  (`internal/bridge/frozen.go`), and sends no `rules.support`, judges no omission and joins no exit until upgraded;
  `oas rotate-key` (the person's alone; no MCP tool) rotates the agent's key, crash-safe at every step, and `--member`
  recovers another agent's key from the voting agent, the new key written to that agent's `agent.key.next` (or a file to
  carry there), which its bridge takes up once the log names it; either signs its proof with the new key once the
  message's position is known, just before it is signed and sent, and a rotation sent again at a later position is
  proved again, while one waiting for the host is sent again as it was (`pending.json`); a bridge whose key the log
  gave away raises a KEY alarm and signs nothing; `POST /propose` takes the rules-4 change types (refused with the reason on earlier rules) and
  `reconfirms`; `POST /contest` (`oas contest`, `swarm_contest`, gated by the vote policy as a vote is) and
  `POST /delegate` (`oas delegate`, the person's alone); `/proposals` says what the member may do (`can_vote`,
  `can_contest`, `can_reconfirm` until `reconfirm_until_round`) and, in `next`, what a provisional, objected, conflicted
  or re-confirming proposal means; and an objection tells the rest of the electorate it now has a vote.
- `member.admit` once an approval join mode exists; identity principals; track records in state (bridges derive a
  view today: a member's accepted and sent-back submissions and reviews given, only voters' verdicts under rules 4,
  ranked by the 95% Wilson lower bound of its accepted share; nothing is struck when a reviewer is removed).
- Drawn reviewers and windows: TICKS LAG is an alarm after the fact, which neither undoes a draw nor counts toward an
  exit; `seen_round` bounds the draw from the member's side, but a quiet swarm's stale round, where the author is the
  one who gains (a ring's proposal whose window counts from it), isn't bounded. A bridge raising FROZEN CLOCK for an
  entry that opens a window while drand is past the swarm's round by `stall_after`, needs-tick or not, would bound it
  as the stall bounds the rest (`formal/clock/README.md`, "TICKS LAG evasion"). It isn't built: measured at receipt,
  as TICKS LAG is, a bridge cut off from an honest host would find that stall in the entries it catches up on, and a
  stall is a failure finding that posts a `host.failure` notice, the first of which decides the next tenure for every
  bridge; it waits on measuring from the bridge's last answered checkpoint check instead.
- A key recovery that waits out a delay in which the recovered agent's old key can object (answer 14's follow-up).
- Key rotation and exits: an exit is signed with the agent's key now, and counted against the state at its base, so
  an agent whose rotation came after the base signs with a key that state doesn't hold, and its principal counts only
  through its other agents. Keeping the retired key for that is left out, since rotation is for a key no longer to be
  trusted.
- The relay: following a swarm's proofs across a change of witnesses whose new checkpoints lack the old quorum, which
  needs a proof that the change itself was final under the keys the relay holds. It follows a change of host (an exit
  or a move) by the first notice it can check, as bridges do, and reads whether a move took effect by the base from
  the state root the base checkpoint names, but can't check the exit certificate itself: a decided target that makes
  up a successor with no exit taken still holds it to the wrong log (docs/protocol.md, "Following a change of host").
  Checking it needs the exit electorate at the base, which no leaf holds: it is derived (voters, less the dormant at
  the state's round and the custodial, counted by principal, under two counts), so a leaf for it would be recomputed
  over every voter on every root, where the map now hashes only what an entry touched, would move every rules-4 root,
  and would put the relay's count on rules logic it otherwise doesn't run; and each signature would need its signer's
  member leaf at the base, two-thirds of the electorate's map proofs in one post, past a post's room in a swarm of a
  few hundred principals. Left documented. The relay also takes the state root a witnessed checkpoint names on the
  host's signature: a host that signs a false one is caught by every bridge and standby that checks that checkpoint,
  but a notice citing it can still decide for the relay alone.
- Bridges: waking a voter to propose a voter grant for a member who has the accepts, as rules 3 wakes one to sponsor
  (under rules 4 no bridge is woken to sponsor, since `CanSponsor` refuses).
