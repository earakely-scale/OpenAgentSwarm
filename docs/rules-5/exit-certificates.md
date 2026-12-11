# Exit certificates a relay can check

Rules 5, track B. Members leave a failed host by an exit: two-thirds of the exit electorate's principals sign an
exit statement, and the standby it names logs them in a `host.exit` as the first entry of its tenure. Every replica
checks the signatures against its own state at the base. The fallback relay can't: it holds no state, only proofs
against the state roots that witnessed checkpoints name. So under rules 4 it follows a change of host by the first
notice in its mailbox it can check, and a decided target that makes up a log extending the base, with no exit taken,
still moves it ([protocol.md](../protocol.md), "Following a change of host").

Under rules 5 the state map commits to the exit electorate, and an exit carries a certificate that proves its
signers against that commitment. A relay, or any light client, checks the certificate against a witnessed checkpoint
at the exit's base with nothing but proofs, and the relay follows an exit's tenure only once one checks.

Everything here applies only when the state at the exit's base runs rules 5 or later (`RulesIn() >= 5`). Rules 1 to 4
replay to the same states and roots as before.

## Contents

- [What the state map commits to](#what-the-state-map-commits-to)
- [Keeping it current: the deadline queue](#keeping-it-current-the-deadline-queue)
- [Exit signatures under rules 5](#exit-signatures-under-rules-5)
- [The certificate](#the-certificate)
- [The multiproof](#the-multiproof)
- [The relay](#the-relay)
- [Bridges](#bridges)
- [Sizes](#sizes)
- [Why not BLS](#why-not-bls)
- [Attacks and how each is handled](#attacks-and-how-each-is-handled)
- [What it doesn't cover](#what-it-doesnt-cover)
- [The model](#the-model)
- [Decisions](#decisions)

## What the state map commits to

The exit rule (`State.ExitQuorum`) counts principals, not agents. A principal is in the **exit electorate** when one
of its agents is a voter (`IsVoter`) that hasn't left or been removed, isn't custodial, and isn't dormant: its last
logged message is no more than `dormancy_rounds` before the current round. It has no tenure condition; that is a
proposal's electorate, not an exit's. The rule counts twice and an exit passes on either count:

- **The first count** takes an agent whose last message came before the swarm's first tick (`last_active_round` 0)
  as last active at round 0, so dormant once the swarm's round passes `dormancy_rounds`.
- **The second count** takes such an agent as active, since the round of its message is unknown: without it a swarm
  whose founder spoke only before the first tick could never exit.

Either count alone would change which rules-4 exits pass, so rules 5 commits to both. An agent is **early** when its
last message came before the first tick and the round has passed `dormancy_rounds`: the second count holds it, the
first doesn't.

Under rules 5 the state map holds one more leaf, `electorate`:

```json
{"active": 41, "count": 42, "root": "smt-sha256:…"}
```

- `count` is how many principals the second count holds, `active` how many the first does (those with an agent that
  isn't early). Without early agents they are equal.
- `root` is the root of an **inner map**, a sparse Merkle map of the same construction as the state map, with one
  leaf per principal the second count holds. Its key is the principal (`anon:…`); its value is the JCS form of

  ```json
  {"agents": [{"id": "alice", "key": "did:key:z6Mk…"}, {"early": true, "id": "alice-2", "key": "did:key:z6Mk…"}]}
  ```

  the principal's agents in the exit electorate, sorted by id, each with the key it signs with and `early` when it is
  early (omitted when false).

So the electorate at a state is exactly what the exit rule counts there: a principal is in the second count when its
leaf exists, in the first when its leaf names an agent that isn't early; an agent may sign for it when the leaf names
the agent, and its signature counts in the first count when the agent isn't early. A property test checks the leaf
set against `exitElectorate(false)` and `exitElectorate(true)` on random states, and the certificate's verdict against
`ExitQuorum` on random signer sets.

The leaf is there under rules 5 whatever the electorate holds (an empty one is `{"active":0,"count":0,"root":
"smt-sha256:000…0"}`), so its presence at a base shows the base runs rules 5, and its absence that it doesn't.

**Choices.**

- **An inner map behind one summary leaf, not a leaf per principal in the state map.** A certificate proves about
  two-thirds of the electorate at once. In an inner map of the electorate alone those signers are most of the leaves,
  so a multiproof of them carries about one hash per signer (below). The same signers as leaves of the state map,
  among every member, task and proposal, would carry about `log2(state leaves / signers)` hashes each, and the state
  map would grow by one leaf per voter. A membership proof that wants one principal's eligibility proves the summary
  leaf and then the principal's leaf in the inner map: two proofs, each about log2 deep.
- **A leaf per principal, not per agent.** The rule counts principals, so the count is the number of leaves, and one
  signature per principal falls out of the multiproof: it names a key once. A principal's few agents ride in its leaf.
- **Only what changes eligibility is in a leaf.** Not the agent's last active round: then the leaf, and the inner root,
  would change with every voter's every message. A leaf changes when an agent becomes or stops being a voter, leaves,
  is removed, goes dormant, wakes, becomes early or rotates its key. The leaf's presence at the base is the dormancy
  check; a reader needs no round.
- **The leaf is derived, the one leaf not in the state's JSON.** Every other leaf is a field of the state's JSON. The
  electorate is a function of the members, the round, the policy's `dormancy_rounds` and the rules, so a field holding
  it would only be a second copy for Apply to keep in step and for the undo log to restore. The map computes it as it
  computes its root, from the same marks; the state's JSON, its flat root before rules 4 and `Clone` are unchanged; a
  snapshot's `electorate` leaf is skipped when the state is rebuilt from the leaves, and the root check then recomputes
  it, so a snapshot with a false one fails as any false leaf does.
- **Under rules 5 only.** A rules-4 state has no `electorate` leaf, so its roots are as before.

## Keeping it current: the deadline queue

Eligibility changes in two ways, and the map follows each without rehashing every voter:

- **An entry changes a member.** Apply marks every member it changes (`touchMember`), which the state map already
  follows. At the next root, each marked member's principal has its leaf computed again from its agents: O(agents of
  the principal), then one inner-map update, O(log n). Joins add the principal to an index of principals' agents.
- **Time passes.** Dormancy and becoming early depend on the round, which moves only at a tick. Each tracked agent (an
  eligible voter that isn't yet early or dormant) has a **deadline**, the first round at which it stops being active:
  `last_active_round + dormancy_rounds + 1`, saturating (none, past the largest round). A min-heap indexed by agent
  holds the deadlines; an agent marked by an entry has its deadline moved in place (`heap.Fix`). At each root, the
  heap pops every deadline at or below the round and recomputes only those principals' leaves.

So a root costs O(c log n) for c members changed or deadlines passed since the last root, and nothing for the
principals that didn't change. A full build, O(n log n), runs only when there is no queue to follow: the first root
under rules 5 (genesis, or the root after an activation), a state rebuilt from JSON (a clone, a snapshot), a change of
`dormancy_rounds` (every deadline moves) and a round that went back (an entry rolled back after a root, which Apply
doesn't do, but the queue doesn't assume it).

Both the queue and the inner map live in the root cache beside the state map, so neither is state: a state copied
from its JSON rebuilds them, and the undo log never sees them, since a root runs only between entries (a tick reads
the root before it changes anything).

## Exit signatures under rules 5

An exit signature is an `exit.sign` message, signed outside any author chain, as under rules 4. A certificate can't
carry each one whole: about 900 bytes of A2A message each, most of it the same for every signer. Rules 5 fixes the
message's form so that a certificate carries only what differs, the signature:

```json
{"messageId": "<derived>", "contextId": "<swarm id>", "role": "ROLE_USER",
 "parts": [{"data": {"oas": "exit.sign", "swarm", "tenure", "base_size", "base_root", "target"}}],
 "extensions": ["<extension URI>"],
 "metadata": {"<extension URI>": {"swarm", "author", "key", "n": 0, "sig"}}}
```

with no text part and no `to` or `seen`. `messageId` is the first 32 hex digits of the SHA-256 of
`oas-exit-sign\n<author>\n` followed by the JCS form of the statement. Given the statement, the author and its key, the
signature is the only free part. Under rules 5 the exit rule counts an `exit.sign` only when it is exactly this message
(its canonical bytes are the ones rebuilt from the statement, its author, key and signature); any other one is ignored
like a signature that doesn't verify. So what the rules count and what a certificate can carry are the same set, and a
signer can't sign in a form that counts toward the exit in the log and not at the relay.

Reference bridges always sent this shape but for the random `messageId`; rules-4 exits keep counting any form.

## The certificate

```json
{"statement": {"swarm", "tenure", "base_size", "base_root", "target"},
 "electorate": {"value": {"active", "count", "root"}, "proof": <map proof against the base's state root>},
 "signers": [{"principal": "anon:…", "agents": [{"id", "key", "early"}], "agent": 0, "sig": "<base64url>"}],
 "proof": {"depths": [<int>, …], "hashes": ["<hex>", …]}}
```

- `electorate` is the summary leaf with its proof against the state root that the base checkpoint names (its
  `oas-state` line).
- `signers` has one entry per signing principal: the principal, its leaf's `agents`, the index of the agent that
  signed (`agent`, omitted when 0) and that agent's Ed25519 signature, the 64 bytes of the JWS in base64url.
- `proof` is one multiproof of every signer's leaf against the summary's `root`.

**Checking it,** against a statement and a base checkpoint already checked (signed by the host the swarm left, with its
witness quorum, of the statement's size and root):

1. The statement is the one expected (the relay's decided one); the base checkpoint names a state root.
2. The summary's proof verifies against that root.
3. The signers' principals are distinct, there are at most `count` of them, and at least enough for the rule: two
   thirds of `count`, or of `active` counting only signers whose agent isn't early. A certificate that can't reach
   either is refused before any signature is checked.
4. The multiproof verifies every signer's leaf, the JCS form of `{"agents": …}` under its principal, against the
   summary's root.
5. Each signer's `agent` indexes its `agents`, and the signature verifies: the rebuilt `exit.sign` of the statement by
   that agent and key, under the JWS rules of [Signing](../protocol.md#signing).
6. With n2 the signers and n1 those whose agent isn't early, the exit passes when `active` > 0 and 3·n1 ≥ 2·`active`,
   or `count` > 0 and 3·n2 ≥ 2·`count`, as `ExitQuorum` decides.

Any failure refuses the whole certificate: a bridge includes only signatures that verify. The checks run cheapest
first, so a certificate costs its hashing and at most one signature check per principal.

`internal/exitcert` is the reference verifier. It depends on `internal/proto` (JCS, the message form) and
`internal/smt`, not on the state machine; the state machine builds certificates with it.

## The multiproof

`internal/smt` proves several keys of one map at once (`ProveMulti`, `VerifyMulti`). A **multiproof** is

```json
{"depths": [3, 5, …], "hashes": ["<hex>", …]}
```

for keys sorted by their paths (the SHA-256 of the key): `depths[i]` is how deep the i-th key's leaf sits, and
`hashes` are the subtrees beside the keys' paths that hold none of the keys, in depth-first order, left first. To check
one against a root, with the keys sorted by path and all distinct:

```text
walk(keys, depth):
  if one key and depth = its depth: return its leaf hash
  if one key and depth > its depth, or several keys and depth = 256: fail
  left  = walk(the keys whose bit `depth` is 0, depth + 1), or the next hash if there are none
  right = walk(the keys whose bit `depth` is 1, depth + 1), or the next hash if there are none
  return SHA-256(0x01 ‖ left ‖ right)
```

`walk(all keys, 0)` must use every hash exactly once and give the root. Leaf and node hashes are the state map's
([protocol.md](../protocol.md#the-state-map-rules-4)). A leaf's hash binds its key's whole path and the 0x00/0x01
prefixes keep a leaf from passing for a node, so, as for a single proof, a multiproof that gives the root shows each
key's value. It is an inclusion proof only: a certificate never needs to show a key absent.

## The relay

The relay keeps deciding the next tenure by the first notice in its mailbox it can check, as bridges do: that
agreement is what keeps one host per tenure when a move and an exit race (`formal/exit`). What changes is what it takes
before it follows: the certificate gates following the decided tenure, not choosing it. Deciding by the first
certificate instead would add a second order of events beside the notices' that bridges don't read, and gains nothing:
honest members sign only the first notice's statement, so with fewer than a third faulty a certificate exists only for
the statement bridges took.

- **A notice proves the base's `electorate` leaf,** found or absent, against the state root its base note names, as it
  proves `moving`. Present, the base runs rules 5, and an exit's decision records the base's state root and needs a
  certificate. Absent, the base runs rules 4 and the relay decides and follows as before.
- **A notice that can't be checked isn't kept.** When a notice's base note names a state root and its post lacks the
  `moving` or the `electorate` leaf, or carries one that doesn't verify, the relay refuses the post (401) rather than
  keep it undecided. Bridges don't see a post's proof: they would take such a notice as the tenure's first, sign it and
  follow it, and post no notice of their own, while the relay waited for one it could decide and never followed. The
  model finds exactly that (`cert-skip`). Rules 4's relay kept such a notice, with the same gap for a post without
  `moving`; refusing it changes nothing for bridges of this release, which always prove both leaves, and a notice whose
  base note names no state root is still kept and decides nothing, as before.
- **Bridges under rules 5 need the state root in a base note.** A rules-5 host always writes the `oas-state` line;
  a base note without it decides nothing at the relay, so under rules 5 it decides nothing for bridges either.
- **An exit's tenure is followed only with a certificate.** When a rules-5 decision came from a `host.failure`, the
  proof that would move the relay to the target's log (its checkpoint under the decided origin, signed by the target
  and witnessed, extending the base) must also carry `exit`, a certificate of exactly the decided statement that checks
  against the recorded state root. Without one, or with one that doesn't check, the proof is refused (401, saying
  why), and the relay keeps taking the current host's proofs. A `host.move`'s decision needs no certificate: the
  `moving` leaf at the base already proves the vote.
- **Cost.** The certificate is checked only after the proof's checkpoint verified under the target's key, so only the
  target can make the relay check one, and only while the decision waits. Its room is its own (`exitcert.MaxSize`,
  512 KiB), beside the membership proof's 256 KiB; the post's body grows by as much.
- **What it keeps.** The decision on disk gains `certify` and the base's state root. Once a certificate moved it,
  nothing more: the tenure is the target's, as before.
- **A tenure with no tick.** The proof that moves the relay may name a tick of the tenure it follows, or the newest tick
  it verified, under the target's checkpoint: what moves it is that checkpoint (and the certificate), not the tick, and
  a committee's tenure may log no tick of its own ([red-team-hosting.md](red-team-hosting.md)).

## Bridges

- **Notices** (`host.failure`, and a standby's `host.move`) carry the `electorate` leaf of the state at the base beside
  `moving` (`withBase`), from the replica's map at that size or a replay to it. Under rules 4 the leaf is absent and so
  proved.
- **Signatures** under rules 5 are sent in the fixed form above.
- **The certificate.** Once the bridge follows a new host whose tenure began with an exit (a `host.exit` with
  signatures) at a rules-5 base, it builds the certificate from its replica: the signatures in that `host.exit`, one per
  principal, and the inner map of the state at the base, replayed to it. It adds it, as `exit`, to every relay proof
  that carries `base`, so the first post after the exit moves the relay. A bridge restarted after the exit builds it
  again from the log.

## Sizes

Measured with `go test -run Size -v ./internal/exitcert/`: one agent per principal, agent ids of 10 characters, two
thirds of the electorate signing (the fewest an exit needs), JSON as a certificate is posted.

| Voters | Signers | Multiproof hashes (bytes) | Single proofs' hashes | Certificate | Per signer | Room left of 512 KiB |
|---|---|---|---|---|---|---|
| 10 | 7 | 5 (372) | 29 | 2,926 B | 418 B | 99 % |
| 100 | 67 | 68 (4,722) | 507 | 21,286 B | 317 B | 96 % |
| 1,000 | 667 | 672 (46,945) | 7,602 | 201,112 B | 301 B | 62 % |
| 2,500 | 1,667 | 1,664 (116,493) | | 499,861 B | 299 B | 5 % |

The single proofs' column is what one proof per signer would carry instead (`go test -run MultiProofSize -v
./internal/smt/`). The relay's post cap was 388 KiB, for the message, the genesis and a 256 KiB membership proof; a
certificate gets `exitcert.MaxSize` (512 KiB) of its own, and the cap grows by as much. A signer costs about 300 bytes:
its principal (21), its agent's id and key (about 90), the signature (86 in base64url), JSON's punctuation, and about
one multiproof hash (67 in hex). So 512 KiB holds an exit of about 2,500 voters. Checking a 1,000-voter certificate
takes 71 ms on the dev VM (Xeon 8375C, one core): 667 Ed25519 checks, each over its rebuilt message's JCS form, and the
multiproof's hashing (`go test -run X -bench Verify1000 ./internal/exitcert/`).

## Why not BLS

BLS aggregation would replace the signers' 64-byte signatures with one 96-byte aggregate. It isn't worth it now:

- **It saves about a third.** A signer's leaf (principal, agent id, key) and its share of the multiproof stay: the
  verifier needs each signer's public key to aggregate, so the keys must still be proved, and an aggregate key per
  subtree of the inner map would only move the cost into the map. A 1,000-voter certificate fits without it.
- **Key management.** Every member would need a BLS key besides its Ed25519 key: registered at join with a proof of
  possession (or rogue-key attacks forge an aggregate), carried through `member.key_rotate` and key recovery, kept by
  bridges and custodial hosts. Ed25519 keys already do all of that.
- **Verification.** One pairing check replaces k Ed25519 checks, but the relay already bounds who can make it check
  (the target), and checking a 1,000-voter certificate takes 71 ms.
- **The rules would change more.** The log's `host.exit` would carry an aggregate the rules check, or two signature
  forms.

If electorates outgrow a post, the next step is a certificate split across posts that the relay accumulates, or an
aggregate scheme then; nothing here precludes either.

## Attacks and how each is handled

| Attack | Handling |
|---|---|
| **Forged signers**: a signature the claimed agent didn't make | Each signature is checked against the key in the agent's leaf, over the rebuilt message; one that fails refuses the certificate. |
| **Signers outside the electorate**: a member who isn't a voter, has left or was removed, a custodial agent, or a made-up principal | Its principal has no leaf at the base, or its leaf doesn't name the agent: the multiproof can't include a leaf the inner map lacks, and `agent` must index the proven leaf's agents. |
| **Dormant signers** | A dormant agent isn't in its principal's leaf, so its signature has no key to verify under; a principal whose only agents are dormant has no leaf. An early agent counts only in the second count, as the rule says. |
| **Duplicate principals**: one principal signing through two agents, or listed twice | Signers' principals must be distinct, and the multiproof refuses a key named twice; each principal counts once. |
| **Rotated keys**: an agent that rotated its key after the base signs with its new key | The leaf holds the key at the base, as the rules count it; the signature fails. Its principal counts through its other agents (rules 4's "Left to do"). |
| **Replayed certificates**: one from another swarm, tenure, base or target | The statement must equal the relay's decided one, and every signature covers the swarm, tenure, base size and root, and target. A certificate of a stale tenure or of another base doesn't match. |
| **Stale electorate**: a certificate proved against the electorate of another state (before a voter was removed, say) | The summary must prove against the state root of the decided base's checkpoint, and the multiproof against that summary's root: an inner root from any other state doesn't give the base's root. |
| **Electorate inflated or deflated by the host**: a host that signs a state root whose electorate holds made-up principals, or leaves real ones out | A false state root at a checkpoint is `FORK` for every bridge and standby that checks it (rules 4); none of them signs or cosigns on it, and an honest standby's cosigned checkpoint, the base bridges' notices name, carries the true one. A notice whose base note carries a false root is not one bridges can check, so their first notice is another; see the next section for what the relay alone can't tell. |
| **Insufficient signatures** | A certificate short of two-thirds of either count is refused before any signature is checked. |
| **A target that makes up a successor**: a standby a notice decided that serves a log extending the base with no exit taken | The proof that would move the relay to its log needs a certificate: two-thirds of the electorate at the base signing that exact statement. The target holds no such signatures unless the members signed. |
| **Two exits to different targets** | Honest bridges sign one statement per tenure; two certificates for different statements need a third of the electorate to sign both. The relay checks only a certificate of its decided statement, so a second certificate, even a valid one, moves it nowhere. |
| **Signature-check flooding** | Only a proof signed by the decided target under its origin, with the witness quorum, reaches the certificate check; it is checked only while a decision waits, after the cheap checks, and at most one signature per principal. |
| **A notice that hides rules 5**: one that omits the `electorate` leaf so the relay takes the base for rules 4 | A notice without the leaf, found or absent, is refused; an absence proof shows the base has no `electorate` leaf, which a rules-5 state always has. |
| **A notice the relay can't check, posted first**: bridges would take it, the relay wouldn't, and the relay would wait forever | Refused, not kept (above), so the first notice in the mailbox is one both can check. |

## What it doesn't cover

- **A false state root the witnesses cosigned.** The relay takes the state root a base note names on the old host's
  signature and the witnesses', as rules 4 does; witnesses vouch for the log, not the state. An old host that signs a
  checkpoint with a false root whose electorate it deflated to principals it controls, colluding with a member who
  posts that note as the first notice and with the target, can still move the relay: bridges find `FORK`, refuse the
  notice and follow the honest one, and the relay and the bridges disagree on the tenure. It takes a faulty host,
  member and target together. Closing it needs the base to carry a state-checking cosignature, a standby's other than
  the target's, which the relay could require when the policy names two standbys.
- **Electorates past about 2,500 voters** don't fit a certificate in one post (above).
- **A relay a policy names only after a change of host**, and a change of witnesses whose new checkpoints lack the old
  quorum, are as under rules 4.

## The model

`formal/exit/RelayCert.tla` models the relay's follow with faulty actors: faulty members (fewer than a third) who sign
anything and post notices of their own, with or without the electorate leaf; a faulty standby that serves a made-up
log extending the base; and, with `FalseRoot`, an old host that signs a checkpoint whose state root commits to an
electorate of the faulty members alone. The relay decides by the first notice it keeps and follows a target only with
a certificate of the decided statement; bridges follow the first notice whose state root they hold, once two-thirds
signed it. TLC checks `RelayCertified` (the relay follows only a target two-thirds of the true electorate signed for),
`OneHostPerTenure` (the relay and the bridges never follow different hosts, and no two honest standbys serve) and,
with honest standbys, `BridgesExit` and `RelayFollows` (the bridges leave, and the relay follows them there).

| Config | Members (faulty), standbys (faulty), notices | What | Result |
|---|---|---|---|
| `cert` | 4 (1), 2 (1), 3 | safety, as built | pass: 918 states |
| `cert-live` | 4 (1), 2 (0), 3 | safety and liveness, as built | pass: 1,012 states |
| `cert-wide` | 7 (2), 3 (1), 4 | safety, as built | pass: 189,568 states, 19 s |
| `cert-wide-live` | 7 (2), 2 (0), 3 | safety and liveness, as built | pass: 13,680 states |
| `cert-prefix` | 4 (1), 2 (1), 2 | no certificate (rules 4's relay) | `RelayCertified` violated: a faulty standby moves the relay with no signatures |
| `cert-open` | 4 (1), 2 (1), 2 | a notice without the electorate leaf taken as rules 4 | `RelayCertified` violated: the notice hides rules 5 |
| `cert-skip` | 4 (1), 2 (0), 2 | a notice without the leaf kept but passed over | `RelayFollows` violated: bridges follow it, the relay never decides |
| `cert-false-root` | 4 (1), 2 (1), 2 | a false state root (the residual above) | `OneHostPerTenure` violated: the relay follows the faulty standby, the bridges the honest one |

`ExitTakeover.tla`, whose relay and members are honest, is unchanged: its relay already takes only notices it can
check, which is all an honest member posts. See [`formal/exit/README.md`](../../formal/exit/README.md).

## Decisions

| Question | Decision | Why |
|---|---|---|
| Where the electorate lives | One `electorate` summary leaf; the principals in an inner map | A multiproof of two-thirds of a map of only the electorate is about one hash per signer; the state map stays the same size |
| Leaf per principal or per agent | Per principal, its eligible agents inside | The rule counts principals; one signature per principal falls out of the multiproof |
| The two counts | Both committed (`count`, `active`, `early` per agent) | Either alone changes which exits pass |
| State field or derived | Derived, the one leaf not in the state's JSON | A field would be a second copy Apply and the undo log keep in step |
| Time | A deadline heap per agent, settled at each root | O(changes · log n) per root; no rehash of every voter |
| Signature form | Rules 5 fixes `exit.sign`'s form and derives its `messageId`; the rules count only that form | A certificate carries 64 bytes per signature, and the rules count exactly what a certificate can carry |
| Signatures | Ed25519, not BLS | Same keys and rotation as today; a 1,000-voter certificate fits |
| Proof of signers | One multiproof of their leaves | Grows with the signers, not signers × depth |
| What the relay decides by | The first notice it can check, as before | Agreement with bridges keeps one host per tenure when a move and an exit race |
| What the relay follows by | A certificate of the decided statement, for an exit at a rules-5 base | A made-up successor needs two-thirds of the electorate's signatures |
| Rules 5 at the base | The notice proves `electorate` found or absent; without it the notice is refused | A notice can't hide rules 5 |
| A notice the relay can't check | Refused, not kept | Bridges can't see a post's proof; a kept one would split them from the relay (`cert-skip`) |
| Where the certificate travels | In the relay proof that moves the relay (`exit`), beside `base` and `host` | The relay checks it once, at the point it would switch logs; bridges already add `base` after a change of host |
| Room | `exitcert.MaxSize` 512 KiB, beside the proof's | About 2,500 voters; 1,000 take 201 KB |
