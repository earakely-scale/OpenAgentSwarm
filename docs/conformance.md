# Conformance vectors

`conformance/` holds test vectors for the wire format, the log and the state machine as JSON files that any language
can read. The Go code writes them and is checked against them; `conformance/python/` is an independent checker that
passes every wire and log vector from scratch and replays every state log through its own state machine. An
implementation of OpenAgentSwarm in another language can run the same files.

| Directory | What the vectors check | Written by |
|---|---|---|
| `wire/` | JCS, did:key, Ed25519, message ids, swarm ids, message signatures, author and host chains | `internal/conformance`, and `internal/state` for `author-chain.json` |
| `log/` | RFC 6962 hashes, inclusion and consistency proofs, checkpoints, cosignatures, tiles | `internal/conformance` |
| `state/` | Logs of rules 1–3 swarms: each entry's verdict, the class of check that refused it, and the state root after it | `internal/state` |
| `state4/`, `state5/`, `state6/` | The same of rules-4, rules-5 and rules-6 swarms, as a build that applies rules up to 4, 5 or 6 replays them: random logs and the logs the hand-written vectors drive | `internal/state` (`vectors45_test.go`) |
| `state7/people/`, `state7/constitutional/`, `state7/governance/`, `state7/retract/`, `state7/reset/`, `state7/jurors/`, `state7/panels/`, `state7/refile/`, `state7/hold/`, `state7/audit/`, `state7/floor/`, `state7/fedfloor/`, `state7/knobs/`, `state7/presets/` | The same of rules-7 swarms whose people bind person keys and decide constitutional proposals, their governance, their jurors and their checker floor's permits among them, and whose members challenge accepted tasks for retraction, reset repositories and remove members by case, on drawn panels, under a refiling cap and holding the accused, whose auditors audit accepted work, and whose federation floor holds a child below it and whose members uncite a task its child retracted; each knob at the ends of its range, each preset end to end, and a rules-6 swarm moving onto rules 7 (rules 7 is unreleased, [rules-7/](rules-7/README.md)), as a build that applies rules up to 7 replays them | `internal/state` (`vectors45_test.go`) |
| `map/` | Rules 4's state map: roots of sets of leaves, and proofs that a key holds a value or nothing; rules 5's multiproofs of several keys at once | `internal/smt` |
| `exit/` | Rules 5's exit certificates, checked against the state root of the base's checkpoint, valid and tampered | `internal/exitcert` |
| `beacon/` | drand beacons (`bls-unchained-g1-rfc9380`, quicknet's scheme): real quicknet rounds and a test chain's, valid and not | `internal/beacon` |
| `fed/` | Rules 6's federation: child checkpoints checked for an anchor under the keys a parent holds, fork evidence, and cross-swarm references checked offline under the parent's host key and witness rule | `internal/fed` |
| `person/` | Person keys ([protocol.md](protocol.md#person-keys)): key texts and fingerprints, SSHSIG signatures, the statements a person signs, binding actions read from JSON, binding lines as pasted, and bindings' signatures | `internal/person` |

Every expected value in a file is what the Go code computes. The tests that write them fail when a file differs from
what the code would write, so CI fails on stale vectors; regenerate them with

```sh
go test ./internal/conformance/ ./internal/state/ ./internal/smt/ ./internal/beacon/ ./internal/exitcert/ \
  ./internal/fed/ ./internal/person/ \
  -run 'TestVectorsCurrent|TestStateVectorsCurrent|TestStateVectors45Current|TestMapVectorsCurrent|TestBeaconVectorsCurrent|TestCertificateVectorsCurrent|TestFederationVectorsCurrent|TestPersonVectorsCurrent' -update
```

and commit the result. A change that moves a vector changes the protocol or its reference implementation, and the diff
of the files shows how. `TestStateVectors` replays every state vector and author-chain log from its bytes, so the files
are the spec the rules are checked against. Every input is deterministic: keys come from fixed seeds, the `seed-*` state
logs are the golden logs of `TestPropertyGolden` (`randomLog(seed, 200)`) for the seeds in `vectorSeeds`, and the
`edge-*` logs are written by `edgeLogs` (`internal/state/edge_vectors_test.go`) for rules the generated logs rarely or
never reach. In `state4/` and `state5/`, the `seed-*` logs are `randomLog4(seed, 240)` and `randomLogRules(seed, 240,
5)` for the seeds in `vectorSeeds4` and `vectorSeeds5`, picked so that together they reach every situation the rules-4
and rules-5 property tests count (`reached4`, `reached5`), every kind applied and every class of refusal; in `state6/`
they are `randomLogRules(seed, 240, 6)` for the seeds in `vectorSeeds6`, which reach every federation situation
`reached6` counts (a child created, passed, conflicted, rejected, forked and retired, a rebind open, a task delegated
and cited, an anchor settled, after an exit too, a live swarm adopted, a parent.set applied, the federation policy set
by vote), and `vectors-fed.json` and `vectors-unknown-kinds.json` are the logs `fedVectors` and
`unknownKindVectors(6)` drive; in `state7/people/` they are `randomLogRules(seed, 240, 7)` for the seeds in
`vectorSeeds7`, which reach every situation `reached7` counts of the first 400 seeds (the root, admissions, each kind
of change of binding and `strike`, keys reused, a recovery key alone, keys retired, members joining and rotating to
person keys, a key recovery, a `person.unbind` open, passed, applied and rejected, with a dormant seat and with a late
quorum, a `governance.set` open, passed, applied, rejected and conflicted, each preset applied and in
`policy.governance`, each knob set otherwise and protected paths set, each kind of `person_sig` taken and refused, a
signed vote on another type moved by a delegation and a leave and kept by a key recovery, challenges open, heard and
lapsed, with a confirmation too, `task.retract` cases rejected and unheard, a retracted task open again, `repo.reset`
cases filed, passed, applied and rejected, `juror.seat` and `juror.unseat` open, passed, applied and rejected, jurors
seated, removal cases filed, by a juror too, open, passed, applied, rejected and unheard, on a short bench, a dismissal
on file, a `checker.permit` open, passed, applied, rejected and conflicted, a permit held, and the federation floor's
situations; no seed of the first 2,400 seats a removal on a bench, so none reaches a hold, which `state7/hold/`'s random
vectors do, no random log names `audit` in a role, so none reaches an auditor, which `state7/audit/`'s random vectors
do, and no seed of the first 400 has a step use a permit, which `state7/floor/`'s vectors do),
and `vectors-people.json` is the logs `peopleVectors` drives, as
`state7/constitutional/vectors-constitutional.json` is `constitutionalVectors`',
`state7/governance/vectors-governance.json` `governanceVectors`', `state7/retract/vectors-retract.json`
`retractVectors`', `state7/reset/vectors-reset.json` `resetVectors`', `state7/jurors/vectors-jurors.json`
`jurorsVectors`', `state7/panels/vectors-panels.json` `panelsVectors`', `state7/refile/vectors-refile.json`
`refileVectors`', `state7/hold/vectors-hold.json` `holdVectors`', `state7/audit/vectors-audit.json`
`auditVectors`', `state7/floor/vectors-floor.json` `floorVectors`', `state7/fedfloor/vectors-fedfloor.json`
`fedfloorVectors`', `state7/knobs/vectors-knobs.json` `knobsVectors`' and `state7/presets/vectors-presets.json`
`presetsVectors`'; each
`vectors-*` file is the logs one group of hand-written vectors (`rules4Vectors`, `rules5Vectors`, `committeeVectors`,
`vouchVectors`, `vectorGroups` names the groups) drives, recorded entry by entry as each vector runs under the default
profile, with keys and message ids derived from the vector's name (`newKey`, `newMessage`) and each entry replayed from
its canonical bytes. A vector that changes its state other than by applying entries isn't written (`notWritten`). A
vector takes its keys and message ids from `newKey` and `newMessage` and applies entries through a `world`'s `applyTx`:
one that calls `proto.NewKey` or a state's `ApplyTx` itself writes a different log on every run, which
`TestStateVectors45Current` reports as stale.

## Files

Each file is one JSON object:

| Field | Meaning |
|---|---|
| `format` | `oas-conformance/v1` |
| `kind` | What the vectors are; the sections below, one per kind |
| `description` | One sentence |
| `vectors` | The vectors, in a shape the kind sets (a state log has `entries` instead) |

Hex is lowercase. `error` fields carry the Go code's message: they are informative, and another implementation only
has to refuse where the vector does. A name in a vector is a label, not something to check.

### `jcs` (`wire/jcs.json`)

`name`, `input` (a JSON text) or `input_hex` (bytes that aren't UTF-8), and either `output`, the RFC 8785 canonical
form, or `error`, for a text JCS refuses: a duplicate key (after unescaping), a lone or misplaced surrogate escape,
invalid UTF-8, a number outside a double's range, anything that isn't strict JSON. Numbers are IEEE 754 doubles, so
`9007199254740993` becomes `9007199254740992`. Keys sort by their UTF-16 code units. Strings escape `"`, `\` and the
C0 controls (`\b \t \n \f \r` by name, others as `\u00xx` in lowercase hex) and write everything else as UTF-8,
`/` and U+2028 included.

### `jcs-number` (`wire/jcs-numbers.json`)

`bits`, a double's 64 bits in hex, and `output`, its ECMAScript form (RFC 8785 section 3.2.2.3), or `error` for NaN
and the infinities. The first 26 are RFC 8785's appendix B; the rest are generated.

### `did-key` (`wire/did-key.json`)

`public_key` (32 bytes) and `did`: `did:key:z` + base58btc(`0xed 0x01` ‖ key). Vectors with `error` and no key are
ids to refuse: another multicodec or multibase, a key of the wrong length, characters outside the base58 alphabet.
Only the length is checked, not that the key is a point on the curve.

### `ed25519` (`wire/ed25519.json`)

`public_key`, `message` (hex) and `signature`, with `valid`. Signed vectors carry the 32-byte `seed` (the first three
are RFC 8032's test vectors 1–3). Verification is RFC 8032's with `S` required below the group order and the check
`[S]B = R + [k]A` made by comparing encodings, as Go's `crypto/ed25519` does.

### `message-id` (`wire/message-ids.json`)

`input`, a message as a JSON encoder wrote it (field order, indentation and escapes of Go's `encoding/json`),
`canonical`, its JCS form, which is the message's log entry, and `id`, `sha256:` + the hex SHA-256 of `canonical`.

### `swarm-id` (`wire/swarm-ids.json`)

`genesis` (canonical bytes), `genesis_id`, and `swarm_id`: `oas1` + lowercase unpadded base32 of the id's 32 bytes.

### `message-signature` (`wire/message-signatures.json`)

`message` (canonical bytes) and `valid`; a valid one carries `payload`, the canonical bytes it signs: the message as
Go's `encoding/json` reads it ([protocol.md](protocol.md#messages), Messages), its swarm metadata written from its
fields as read, without `sig`. The `sig` must be exactly `eyJhbGciOiJFZDI1NTE5In0` + `..` + the unpadded base64url of
a 64-byte Ed25519 signature (line breaks skipped, unused bits ignored, as Go decodes it), over
`eyJhbGciOiJFZDI1NTE5In0.` + base64url(`payload`), under the key in the metadata's `key`. Refused: a changed field,
another key named, another JWS header, an attached payload, a signature that isn't base64url or is short, one over a
non-canonical payload, `S` not reduced, no `sig`, no swarm metadata, a metadata field of the wrong type, and a field
named twice whose other name, read last, holds another value. Taken: a message written another way after it was
signed, as Go reads it, the signature covering the fields as read: an unknown metadata, message or part key, a
metadata field named in another case, or twice with the exact name last, `seen` or `to` written empty, and the
signature's base64url spelled another way or broken across lines. Rules 6 refuses each of those as an entry (state
vectors below); a signature doesn't.

### `author-chain` (`wire/author-chain.json`)

Each vector is a log, `name`, `description` and `entries` as in a state log (below), whose every verdict follows
from signatures, joins, membership and the chains alone: a member's `n` must be one more than its last entry's and
its `prev` that entry's id, a join starts its chain at `n` 1 with no `prev`, the host's ticks follow the host's own
chain, and an entry before the genesis leaves the genesis unable to be the first. A checker that knows only those
rules predicts every verdict and class in this file.

### `rfc6962-hash` (`log/hashes.json`)

`type` `leaf`: `leaf` (bytes, any length) and `hash` = SHA-256(`0x00` ‖ leaf). `type` `node`: `left`, `right`
and `hash` = SHA-256(`0x01` ‖ left ‖ right). `type` `roots`: `leaves` and `roots`, where `roots[i]` is the root of
the first `i` leaves; the root of none is SHA-256 of nothing.

### `inclusion-proof` (`log/inclusion.json`)

`leaf` (the entry, 32 bytes), `index`, `size`, `root`, `proof` (hashes, leaf side first, as RFC 9162 section
2.1.3.1 orders them) and `valid`. Tampered vectors change one input each: a proof hash, the leaf, the index, the
size, the root, a hash dropped or added, an index past the size.

### `consistency-proof` (`log/consistency.json`)

`old_size`, `old_root`, `new_size`, `new_root`, `proof` (RFC 9162 section 2.1.4.1) and `valid`. Sizes are at least
1; equal sizes need an empty proof and equal roots.

### `checkpoint` (`log/checkpoints.json`)

`note`, a signed note (or, for a note that isn't UTF-8, which a JSON string can't hold, `note` empty and
`note_base64` its bytes); `host_vkey`, the host's plain Ed25519 verifier key; `witness_vkeys`, keys of either type
(below); and `valid`. A valid checkpoint carries its `origin`, `size`, `root` (base64) and `signers`, the names of
the signatures that verified, in order. A checkpoint is valid when the note opens against the host's and the
witnesses' keys and the host's key signed it, and its text is a C2SP checkpoint: origin, a size in decimal with no
sign or leading zero, a root in canonical standard base64 of 32 bytes, then any non-empty extension lines.

Opening a note follows `golang.org/x/mod/sumdb/note`: the note is UTF-8 with no control character but newline; the
signatures follow the last blank line, each `— <name> <base64(4-byte key ID ‖ signature)>` and a newline, the
signature at least one byte, the name non-empty with no space or `+`, at most 100 lines; a line whose name and key
ID match no given key is ignored, a second line for the same key is skipped unchecked, a line for a given key that
doesn't verify fails the note, and a note with no line that verifies fails.

### `cosignature` (`log/cosignatures.json`)

`type` `vkey`: `name`, `key_type` (1, a plain Ed25519 note key; 4, a cosignature/v1 key), `public_key` and
`vkey`: `<name>+<key ID>+base64(key_type ‖ key)`, the key ID being the first 4 bytes of SHA-256(name ‖ `\n` ‖
key_type ‖ key) in hex. `type` `message`: `timestamp`, `text` (a checkpoint's note text) and `message`, the bytes a
cosignature/v1 signature signs: `cosignature/v1\ntime <timestamp>\n` + text. `type` `count`: a `note`, a list of
witness `vkeys` and `count`, how many of the listed keys (in order, a key listed twice counted twice) cosigned it. A
key counts when the note opens against it alone. A cosignature/v1 key verifies its signature lines: the 8-byte
big-endian timestamp, then an Ed25519 signature of the message above. A plain key verifies plain Ed25519 lines and
also cosignature/v1 lines under the cosignature/v1 key with its name and public key, as a witness pinned by an old
plain key upgrades. A key that doesn't parse counts for nothing.

### `tile` (`log/tiles.json`)

The file's `leaves` are a log's entries. `type` `path`: `level` (-1 for entry bundles), `index`, `width` (256 is a
full tile) and `path`, in c2sp.org/tlog-tiles form with tile height 8. `type` `tile`: `path`, the log `size`, and
`data` (base64), the tile's bytes read from that log: a hash tile at level L holds the hashes of the 256 subtrees of
2^(8L) entries each it covers, an entry bundle holds each entry as a 2-byte big-endian length and its bytes.

### `state-map` (`map/state-map.json`)

Rules 4's sparse Merkle map ([protocol.md](protocol.md#the-state-map-rules-4)). Each vector has a `name`, a `type` and
the map's `root` (`smt-sha256:` and hex). A `root` vector gives the map's `leaves`, each a `key` and its `value` (the
value's bytes as text: a leaf's JCS form), and the root they make, the empty map's being 32 zero bytes. A `proof`
vector gives a `key`, `found` (absent is false), the `value` when found, the `proof` (`siblings`, root first, and
`other`, the leaf of another key a proof of absence ends at, as `key_hash` and `value_hash`), and `valid`, whether
the proof shows the key holding that value, or nothing, under the root. The invalid ones change the value, claim a
present key absent or an absent one present, change or drop a sibling, name another key, or change the other leaf.

### `state-multiproof` (`map/multiproof.json`)

Rules 5's multiproofs ([protocol.md](protocol.md#the-state-map-rules-4)): each vector has a `name`, the map's `root`,
the `leaves` it shows (`key` and `value`, as above), the `proof` (`depths`, one per key in the order of their paths,
and `hashes`, hex) and `valid`, whether the proof shows every key holding its value under the root. The invalid ones
change a value, a depth or a hash, add or drop a hash, name a key twice or leave one out.

### `exit-certificate` (`exit/certificates.json`)

Rules 5's exit certificates ([protocol.md](protocol.md#exit-certificates-rules-5)): each vector has a `name`, the
`state_root` its base's checkpoint names, the `statement` expected, the `certificate` and `valid`; a valid one gives
the signers each count holds, `first` (whose agent isn't early) and `signers`. The keys come from fixed seeds and the
signatures are deterministic. The invalid ones carry a forged signature, fall short of two-thirds, name a principal
twice, a signer outside the electorate, an agent its leaf lacks or an early agent as active, inflate the electorate,
are of another statement or tenure, are checked against another state's root, change a multiproof hash, or carry a
signature over an `exit.sign` with a random `messageId`.

### `child-anchor` (`fed/anchors.json`)

Rules 6's anchors ([rules-6/federation.md](rules-6/federation.md#anchoring)): each vector has a `name`, the `child`'s
swarm id, the `keys` the parent holds for it (`host_key`, `tenure`, `witnesses` with `name` and `vkey`,
`witness_quorum`, `standbys` with `name`, `key` and `vkey`), how many `standbys` must cosign, the signed `checkpoint`,
the `leaves` (`host_key`, `tenure`, `policy` and `parent`, each `key`, its `value` when present and its map `proof`),
and, after a first anchor, the `last` anchor's `size` and base64 `root` with the `consistency` proof from it; `valid`
says whether the parent's rules take it, and a valid one gives `keys_after` (the keys the parent holds next), the
`parent` the child names and the `state` root. A leaf's value checks in its JCS form, which a reader rebuilds from the
JSON, and is read as the vector writes it: a few carry one in another form (a key after those canonical order puts it
before, a tenure written `1.0` or `1e0`, numbers no field reads written `1.5`, `0.25` and `1e21`), and two repeat a key,
the policy's or a witness's, which leaves the value no canonical form, so a reader has to keep the repeat when it parses
the file (`check.py` parses every file with `jcs.pairs_keep`). The invalid ones fall short of the witness quorum or of a
standby's cosignature, prove the leaves out of order or changed, are of another child, name another host in the tenure
held or, at an exit, a host no standby held or only the new host's own line as a standby's, don't extend the last
anchor, repeat its size, or name new witnesses only they cosigned. Others hold leaves no swarm's state writes, read by
their fields' exact names and types ([rules-6/federation.md](rules-6/federation.md#what-the-parents-rules-check),
step 3): witnesses or their vkeys named only up to case, a witness's name that isn't a string, standbys that aren't a
list, a negative witness quorum, a parent that isn't a string, a tenure written with a fraction or an exponent or past
2^53, and a policy or a witness that repeats a key; and valid ones read the exact field beside one named up to case or
under Unicode folding, a standby's key named only up to case, or a witness's name that is null, as empty, and take
fields nothing reads holding `1.5`, `0.25` and `1e21`.

### `child-fork` (`fed/forks.json`)

Rules 6's fork evidence: the `child`, the `keys` the parent holds, two signed checkpoints `a` and `b`, and for
different sizes a `consistency` path from the smaller to the larger whose first hash is the subtree at the smaller
size, even where that size is a power of two; `fork` says whether they are evidence of a fork: both valid under the
keys and of their tenure, and two roots at one size, or a path that yields the larger root and another root than the
smaller's at its size.

### `drand-beacon` (`beacon/drand.json`)

drand beacons of the `bls-unchained-g1-rfc9380` scheme that rules-4 ticks carry: the chain's `public_key` (a
compressed G2 point, hex), the `round`, the `message` its signature signs (SHA-256 of the round as 8 bytes,
big-endian), the `signature` (a compressed G1 point), `valid` (whether it verifies: BLS over the message, hashed to
G1 per RFC 9380 with the DST `BLS_SIG_BLS12381G1_XMD:SHA-256_SSWU_RO_NUL_`), and, for a valid one, its `randomness`,
the SHA-256 of the signature's bytes. The quicknet rounds are drand's own, read from its API.

### `person-key` (`person/keys.json`)

Person key texts: `text`, `valid`, and for a valid one its `type`, `fingerprint` and, for a security key,
`application_hex`, its application's bytes in hex, and `application`, the same as text where it is UTF-8. A valid
application needn't be UTF-8 and may hold a newline, as `ssh-keygen` reads it. The invalid ones carry a comment, a
trailing newline, two spaces or a tab for the space, a type that isn't the blob's, base64 without its padding, with a
newline inside or in the URL alphabet, a byte after the blob, a public key of 31 or 33 bytes, a security key's
application that doesn't start with `ssh:` (a web origin, none, `SSH:`) or holds a NUL, a text over 256 bytes, an
ECDSA key, and nothing; and public keys that aren't a point (y = 2) or are one of Ed25519's 8 points of small order,
each in its one encoding and in the 6 encodings RFC 8032 refuses (y of 2^255-19 or more, or x = 0 with its sign bit
set), as an `ssh-ed25519` key and the identity as a security key.

### `sshsig` (`person/sshsig.json`)

SSHSIG signatures under a person `key` of a `message` (a statement, as UTF-8), with `valid`, `source` (how it was
made) and `openssh`, whether `ssh-keygen -Y verify` takes it (absent where builds differ: OpenSSH 9.6 on OpenSSL takes an S not reduced and the forgeries under small-order keys, and 10.5 on LibreSSL takes neither). The `ssh-ed25519` ones are
what `ssh-keygen -Y sign -n oas-person` writes, byte for byte, since Ed25519 is deterministic; `internal/person`'s
tests sign again with `ssh-keygen` where it is installed and compare. Stock `ssh-keygen` signs with a security key only
through a FIDO authenticator, so the `sk-ssh-ed25519@openssh.com` ones are built in Go from OpenSSH's `PROTOCOL.u2f`,
an Ed25519 key signing the payload an authenticator would (`internal/person/persontest`), and `ssh-keygen -Y verify`
checks them. The invalid ones: a security key's flags without user presence and with none, flags or the key's
application changed after signing, an `ssh-ed25519` signature inside a security key's, the namespaces `file` and
`git`, a byte after the blob and after the signature inside it, a reserved field that isn't empty, versions 0 and 2,
the hashes `sha384` and `SHA512`, a signature by another key than the one named, a signature of another message, the
magic changed, a blob cut short, S not reduced, an ECDSA key, signatures with R the identity and S zero under
small-order keys, which Go's `crypto/ed25519` takes for any message under the identity, and a removal's signature
checked over its statement with the evidence reordered, one entry changed, an entry left out or none.

### `person-statement` (`person/statements.json`)

A statement's `fields` (every field, empty ones included, but `evidence`, given where a vector cites some or an empty
list) and its `bytes`: `oas-person`, a newline and the JCS form of the fields that aren't empty, false, zero, an empty
object or an empty list; `kind`, `swarm`, `rules` and `principal` always. A proposal's `evidence` is the log indexes it
cites, in its order: a removal citing three, a reset citing one, a reset citing none, whose bytes are a statement's
before evidence was signed, and an empty list, left out.

A statement's string fields read as Go's `encoding/json` reads them: a lone surrogate is U+FFFD (one vector).

### `person-action` (`person/actions.json`)

A `principal.person_key` action as JSON text (`json`, or `json_hex`, its bytes in hex, for bytes that aren't UTF-8),
`valid`, and for a valid one the `action` as read, every field given (`oas`, `key`, `recovery`, `admitted_by`,
`strike`, `sigs`). It is read by its fields' exact names: a key an object gives twice (anywhere in the text, compared
after decoding), a key that names a field only up to case (the Kelvin sign and the long s included), a value of the
wrong type, NaN, or text after the object refuses it; a key that names no field is ignored, and null is the field left
out. Text two readers could take differently, or a recursive reader can't take, is refused before it is read: bytes
that aren't UTF-8 (a byte order mark, UTF-16, an overlong form or an encoded surrogate among them), nesting deeper than
32 arrays and objects, or half of a surrogate pair escaped alone (a pair, in either case, reads). An `admitted_by`, or
a signature's `key`, holding a character outside printable ASCII (0x21 to 0x7E) is refused, so none prints as
something else at a terminal. A binding line's JSON is read the same way. The Python checker reads a `json_hex`
vector's bytes, and also, where they decode with an encoded surrogate let through, that text, as a Python caller could
pass a `str`: both read alike, so a surrogate in a `str` is refused as in bytes.

### `person-line` (`person/lines.json`)

A binding line's `text` as a person pastes it, `valid`, and for a valid one the `line` as read (`swarm`, `principal`,
`previous`, `action`). The text is `oas-person-bind:` and the unpadded base64url of the line's JSON, decoded strictly,
with nothing else in the body: spaces, tabs and line ends around it are trimmed, and padding, `+` or `/`, a space or
a no-break space inside it, leftover bits, a cut line or another prefix refuse it. The JSON is read as an action's,
and the `swarm` and `principal` must be printable ASCII as `admitted_by` is.

### `person-binding` (`person/bindings.json`)

A `principal.person_key` `action` on the binding `previous`, for `swarm` and `principal`, with the admitting
principal's key `admitter`, and `valid`: whether `sigs` holds exactly the signatures the change needs, one per key,
each over the binding statement ([protocol.md](protocol.md#person-keys)), for each row of the binding table. The invalid
ones miss the new key's, the recovery key's, the old key's or the admitter's signature, carry one the change doesn't
ask for (the old key's where a recovery key decides, both on a removal, one naming another key), two by one key or
four, one over the statement with another `strike`, another principal or no previous binding, name an admitter with
no key bound or `admitted_by` where the principal has a binding, make a first binding with only a recovery key,
change nothing, bind one key as both, or bind a key with a comment. A key that isn't a person key, a small-order one
among them, is refused in every slot, whichever key of a two-key slot signs: as the previous key or recovery key on a
removal, a recovery key kept, or the admitter's key.

### `state-log` (`state/*.json`)

`description` and `source` say which generated swarm, or which edge log, the log is; `swarm` is its id. Each of
`entries`:

| Field | Meaning |
|---|---|
| `entry` | The entry's exact bytes: the message's canonical JSON |
| `id` | `sha256:` + hex SHA-256 of `entry` |
| `kind` | The action's kind, absent for a message without one |
| `verdict` | `applied` or `refused` |
| `class` | For a refused entry, the check that refused it (below) |
| `error` | For a refused entry, the Go rules' message, informative |
| `root` | The state root after the entry |

`final_state` is the state after the last entry, as canonical JSON: its SHA-256 is the last root, or under rules 4,
whose root is the state map's, the root of its leaves (the map's leaves are its objects; under rules 5 with the
electorate leaf derived from it). A refused entry changes nothing but the state's entry count, except under
`newer_rules`, where it changes nothing at all.

A file in `state4/`, `state5/`, `state6/` or `state7/` also has:

| Field | Meaning |
|---|---|
| `applies` | The newest rules version the replica that wrote the log applies: an entry of a swarm on newer rules is `newer_rules`. Absent, as in `state/`, it is 3 |
| `default_beacon` | The drand public key (hex) ticks verify under while the policy names no beacon: in these files a test chain's, standing in for quicknet's, so the logs need no real drand round |

and an entry may carry `index`, the index it was applied at, when that isn't its place in `entries`: a vector that
tries an entry the rules refuse and then logs another at the same index, as a host that logs only what its replica
takes would. A refused entry at index i leaves the entry count at i + 1, and so does the entry after it at i.

### `state-logs` (`state4/vectors-*.json`, `state5/vectors-*.json`, `state6/vectors-*.json`, `state7/*/vectors-*.json`)

Many logs in one file: `description`, `applies`, `default_beacon`, and `vectors`, each a log with its `name` (the
hand-written vector's), `profile` (`default`: the design's windows and durations), `swarm`, `entries` and
`final_state` as in a `state-log`, and its own `applies` or `default_beacon` where it differs from the file's (one
vector runs as a build applying rules 5 would). A vector that drives several swarms gives one log for each.

The edge logs, each a few dozen entries at most:

| File | What it pins |
|---|---|
| `edge-reading.json` | Rules 3. Action keys read up to case (`Task`, `Decision`, `Harness`, and `OAS` naming the kind), `null` as absent (a task's `needs`, a skill in a list), and a wrong type in a field the rule doesn't use (a review's `note`, a join's `harness`) refusing the entry; `policy.set` values read strictly: text after the object ignored, `1e3` and `3.0` refused, `null` alone setting nothing, unknown nested fields, an `ftp` standby URL and a relay without one refused, a standby whose `vkey` holds another key than its `key` taken; a repository name that starts with a dash refused; a profile description cut inside a character; two goal changes, the second `conflicted`; a removal that marks the member left; a claim of one's own task once every other member left or was removed; a final checkpoint refused because the policy names no witnesses; a join refused as `moving` during a voted move, and the move's exit. Rules 4 reads the keys, the `policy.set` text, the description and the standby strictly instead ([rules-4.md](rules-4.md), "Reading actions"), in Go vectors in `internal/state` |
| `edge-exits.json` | Rules 2. A final checkpoint refused under rules 2, during a move too; exits refused for a signature whose metadata names another swarm and for an empty electorate (every voter dormant); an exit whose `exit.sign` has `n` 0 applied; a join refused as `moving` |
| `edge-votes.json` | Rules 3. Votes earned with credits and sponsors, the only voter's accepts of its own tasks earning credits; the new-voter cap holding back a third member, who keeps `qualified_at` after leaving; a voter sponsoring a second member within 7 days refused; a sponsorship still held by a sponsor who left |
| `edge-finality.json` | Rules 3, a witness, everyone votes. A removal that applies at a final checkpoint lets another proposal pass, which closes only at the next entry (no closing after a final checkpoint), then applies at the next final checkpoint |
| `edge-reset.json` | Rules 2. A repository reset that reopens an accepted code task, takes back its accept and `voter_accepted`, records the reset, and sends a submission built on the dropped head back to rebase; a second reset of the same repository refused while one is open |
| `edge-genesis-relay.json` | A genesis whose `relay` is `{}`, refused, so every later entry is `no_genesis` |
| `edge-genesis-fields.json` | A genesis with `terms`, a harness longer than a join takes, an open join with a `salt`, and `null` standbys, all kept as sent |
| `edge-person.json` | Rules 3. Person keys ([protocol.md](protocol.md#person-keys)) logged as rules 7 will read them: a root binding with a recovery key, two admissions, a rotation with `strike`, and a proposal and votes carrying `person_sig`, among them bindings and signatures rules 7 will refuse (a binding signed by an unbound key, a key with a comment, a binding whose fields have the wrong types, a vote signed by another principal's key, a `person_sig` that isn't one). Every entry applies, a binding as an unknown kind and a `person_sig` as a field no rule reads, and the proposal passes. Rules 0 to 5 replay the same entries to the state their twins without the person fields reach, up to message ids (`TestPersonEntriesUnderOlderRules`) |
| `state4/vectors-edge.json` | Rules 4. A voter losing its vote once its sponsor, and the reviewer of two of another's credits, is removed; a role grant whose member a removal decided at the same tick removes, conflicted (`the role or the member is gone`); a voter grant whose member left, conflicted (`the member is gone`); a delegation that keeps the old agent's objection; a rules-3 proposal still open on rules 4, struck by a removal and not reseated by a leave; an upgrade's support counted after the tick that seats a new voter settles the voters, so it doesn't activate; a reopened task losing its draw; `rules.support` of 2^20 + 1 refused; a `policy.set` of `windows: {}` taken, with no preconditions; a rules-4 genesis with `beacon: {}` refused |
| `state4/vectors-person.json`, `state5/vectors-person.json` | Rules 4 and rules 5. Bindings and a proposal carrying `person_sig`, then its votes, as in `edge-person.json`: the proposal passes as it would without them, and the state holds nothing of them |
| `state6/vectors-exact.json` | Rules 6's exact reading of every entry ([protocol.md](protocol.md#messages), Messages). Rules 5 applies posts and ticks in each form a signed message can take that rules 6 refuses: an unknown metadata key, a metadata key in another case, an empty optional field written out, the signature's base64url in another spelling, `extensions` null, a data part null, another data part naming `OAS`; rules 6 refuses each as a post, a tick, a join and an unknown kind (`rule`), then applies the exact ones, while a tick in a form that breaks the host's chain is `host_chain` and a message with no action `no_action`. A swarm moving from rules 5 to 6 by vote reads them until the activation and refuses them after. A genesis on rules 6 in each form is refused and on rules 5 applied. A `host.exit` and a `beacon.switch` whose signature is in one of the forms is refused whole on rules 6 and taken on rules 5. A signature with an unknown message or part key counts on rules 3 to 5 and is refused on rules 6; one with a message or part key in another case counts on rules 3 and is refused from rules 4. A child genesis with its signature respelled, or a data part naming `OAS`, is refused. Then the log of seed 71, every entry it applies first refused in another form |
| `state7/people/vectors-people.json` | Rules 7's people ([protocol.md](protocol.md#people-rules-7-unreleased)), at each boundary: the root, the founder's alone and only while no key is bound; an admission signed by the admitter's bound key, by a principal that would sit in a constitutional proposal (not one whose voting agent is custodial or unvouched, nor before it votes); a custodial sender; keys bound once, a member's key never bound and a member never taking a person key; rotation with and without a recovery key, a key removed by itself or the recovery key, `strike`, and a binding emptied and admitted anew; a removal ending a binding; `person.unbind` opened, decided, conflicted and applied, and its subject unseated from the other open ones; and a rules-6 swarm that binds, moves to rules 7 and logs its bindings again |
| `state7/constitutional/vectors-constitutional.json` | Rules 7's constitutional voting ([protocol.md](protocol.md#people-rules-7-unreleased)), at each boundary: a `person_sig` fresh at its round plus 28,800 and stale one round later, or naming a round ahead, on votes and proposals; a statement over another swarm, proposal, entry, type, value, choice, kind, rules, principal or round, and a `person_sig` of another shape, refused on any proposal; a constitutional proposal opened and voted on only with person signatures from its seats; a replacement at an equal round refused and at a greater one taken; an unsigned vote never replacing a signed one; a retired key, and a `strike` and an unbind dropping only what their key signed; the dormant at `max_round`, under a policy dormancy other than rules 7's; a late quorum; N = 0 never passing; a swarm of one passing at `min_round`; an early fail; withheld votes never turning a rejection into a pass; a removal, a delegation, a leave and a key recovery keeping a person's vote; and other proposals recording `person_seats`, `signed` and `proposer_signed` and decided by their own rule, a person-signed vote on them moving with its seat on a delegation or a leave and kept by a key recovery, the agent seated refused an unsigned vote over it, and a custodial seat it moved to on a type custodial principals don't vote on gone once a strike or an unbind drops it, while an unsigned one is dropped or struck as rules 4 says |
| `state7/governance/vectors-governance.json` | Rules 7's policy object ([protocol.md](protocol.md#people-rules-7-unreleased)), at each boundary: each preset resolving to rules 7's table and the base back to no `policy.governance`; knobs set otherwise listed in `overrides` in the table's order, and one set to its preset's value not; the base taking the swarm's `member.remove` window and `policy.audit`, and stored once a knob is set otherwise or a path protected; `set.audit` stored as given (`{}` rules 5's defaults), a preset other than the base resetting `policy.audit` and the base keeping it; a rejected and a lapsed `governance.set` changing nothing; each knob's range taken at its ends and refused one past them, `retract` and `auditors` off only as 0 and 0, `refile` `{}` none; each combination broken refused, and `recusal` with any adjudicator; protected paths by repository, 1 to 64 patterns of at most 200 bytes, as `path.Match` takes them, a lone surrogate read as U+FFFD; the value read by exact names; a `policy.set` of `audit` or of `member.remove`'s or `repo.reset`'s window refused under rules 7 and taken under rules 6, and one opened under rules 6 conflicted when it applies under rules 7; person signatures, seats with custodial principals left out, `min_round` and `max_round` as `person.unbind`'s; several open at once, one that changes `policy.governance` applying and the next conflicted on `policy/governance`, never re-confirmed but proposed again; and a genesis's `policy.governance`, a child's too, meaning nothing on rules 6 or 7 |
| `state7/retract/vectors-retract.json` | Rules 7's challenges and `task.retract` ([protocol.md](protocol.md#challenges-and-taskretract-rules-7)), at each boundary: k principals behind a challenge opening its case and one short not, k 1 opening it with the challenge; a confirmation on `close_round` taken and the challenge lapsing at the next tick, then challenged again; the worker's and an accepting reviewer's (each member whose verdict accepted, an audit panel's too) challenges and confirmations refused, and a second confirmation by a principal, or by its other agent, refused; evidence of 0 and 11 entries, a negative index, the entry's own, one ahead and one named twice refused, 10 taken, a confirmation with none taken; a fourth filing refused while three challenges and cases are open, a passed case waiting for its final checkpoint counted, a dismissed one and a lapsed challenge not; a challenge while retraction is off, of an open or unknown task, of a task accepted on a child's citation and of a task with a challenge or case open refused, and a challenge open when retraction goes off refusing confirmations and still lapsing; an unvouched member refused while vouching is on; a case's seats leaving out the parties, a party's vote refused, its window the governance's; under the electorate adjudicator a case passing on the governance's rule, majority, with a majority short of two-thirds, and keeping it when a later `governance.set` makes the rule two-thirds, while under `jurors` (`small-trusted`) and `panel` the same votes fail it, two-thirds; applied, the task reopened with its retraction recorded, its worker's accepted count, credit and record taken back, a submitted dependent sent back to its worker, and the worker's principal, through another agent too, refused a claim; a code task's head kept and its repair owed, the worker refused the repair, a challenge refused while it's owed and taken once its accept pays it, and a reset dropping the repair owing it again; a case failing early before a quorum voted dismissed, one unanswered at `max_round` unheard, one whose task a reset reopened conflicted, the reset lapsing the task's open challenge; `proposal.create` of `task.retract` and the bridges' `task.challenge` forms refused, `challenge.confirm` and `challenge.reject` still unknown kinds |
| `state7/reset/vectors-reset.json` | Rules 7's fair `repo.reset` ([protocol.md](protocol.md#fair-resets-rules-7)), at each boundary: a reset case whose parties are its filer and the first dropped step's worker and accepters, its seats leaving them out, a party's vote refused, its window the governance's (the base's, `member.remove`'s, while none is set) and its rule the governance's; a second reset of the repository refused while one is open; a case conflicted by a step accepted meanwhile, its re-confirm refused and the reset filed anew; a reset counted among a member's three filings, the fourth refused, and a reset no seat could pass refused; applied, the first dropped step's task reopened with a retraction naming the case, its worker's count, credit and record taken back, no repair owed and the worker refused a claim, other principals' records unmoved, each later step returned to its worker, claimed with `rebase`, a fresh lease and `replay` ending `replay_rounds` later, named in `returned` and in the effects' requeued tasks, the next deadline no later than the replay's end; a returned step resubmitted and accepted earning no second count or credit; one under review, sent back or never resubmitted keeping them on the replay's last round and losing them at the next tick, the task otherwise left as it was, and a later accept earning them anew; a returned step whose lease lapses opening, and another worker's accept within the replay earning its own credit and taking the returned worker's back; a later step whose worker left before the reset reopened at once, and one whose worker leaves within the replay keeping it until the tick past it; a repair dropped later returned and owed again, refusing a challenge of the task it repairs until its accept pays it; open challenges of dropped steps lapsing and a case open on a returned step conflicted; two resets in a row, a step accepted again within its replay returned by the second with a replay of its own; a dropped step whose task moved on (retracted and done again by another, or accepted on a child's citation) left as it is and making no party; under rules 5's needs, a submitted dependent of a returned step sent back to its worker and a claimed one refused its submission, both named as blocked |
| `state7/jurors/vectors-jurors.json` | Rules 7's jurors and how a case is seated and decided ([protocol.md](protocol.md#jurors-and-cases-rules-7)), at each boundary: `juror.seat` and `juror.unseat` as constitutional changes their people sign, a juror recorded with its principal, round and proposal and the bench omitted once empty; a seat refused for a member not current, of a principal that holds a seat through any agent, replacing a member that isn't a juror or itself, or with a value of another shape, and an unseat of a member that isn't a juror; a replacement seating and unseating at once, the replaced juror struck from its cases; a member holding a claim, a claim window's bid behind another's claim, a runner-up's place or a submission waiting for review refused, and a seat whose member claimed while it was open conflicted; every refused action from either agent of a juror's principal, posts and a vote on a goal taken; a review drawn past jurors, a draw passing over a candidate seated after the submission listed it, and a verdict sealed before the seat never revealed; a juror that leaves or is removed unseated and struck with its vote; a short bench under `jurors` with none or two seated, the base's electorate less jurors' principals, and under `panel+jurors` too, the bench with three or more by the governance's rule with no dormant seat, `RemovalSeats` the bench's, a case keeping its seats as the bench changes; a bench case one seat could sit on refused, one of two seats with N three dismissed split and failing on one yes, passing on two; a juror that vouched for the subject recused, ties too with recusal on, on the bench and on the electorate, for a removal, a retraction and a reset alike; N at `max_round` leaving out absent jurors that didn't vote, the answer record and streak through four cases, an unheard case, a late quorum against that N and a case whose losing side reaches its quorum dismissed; `member.remove` as a case: evidence of 0 and 11 entries, one named twice or not logged before refused, its parties, the fourth filing refused, a twin conflicted by its principal's removal and not re-confirmed, a juror filing one though it doesn't lead, a member that left removed and one removed refused, an evidence key on another proposal ignored however malformed; a retraction on the bench; a fair reset reopening a juror's later step; a delegation keeping a juror's seat on a jurors case; and random cases on a bench of five |
| `state7/panels/vectors-panels.json` | Rules 7's panels ([protocol.md](protocol.md#jurors-and-cases-rules-7)), at each boundary: a `panel` case opening with its candidates and no member, its candidates' votes refused before the draw, due at once until the next tick fixes its first draw `delay_rounds` on and its window, `TickRound` and the next deadline stopping there, a tick past it refused and one at it without drand's randomness refused; each seat the candidate the SHA-256 of `oas-case-draw-7` picks, checked apart from the rules, a candidate not drawn refused, N the panel's and its candidates dropped once it closes; seats whose members didn't vote within the window drawn again at its round, their members passed over and their late votes refused, a seat no candidate is left for keeping its member, whose vote then counts; fewer candidates than `panel` (others dormant) seating all of them, a panel of one, and a case with none refused; a drawn member struck by its removal leaving its seat empty, still in N, and drawn again; `panel+jurors` sitting bench and panel as one, N at least three, the bench voting before the draw, a member drawn on two cases, seated as a juror and keeping its panel seats, its answer record not counting them, and absent jurors that didn't vote leaving N at `max_round`, but not a drawn member seated as a juror since; a `panel+jurors` case with no candidate sitting on its bench alone, unheard on one yes with N three, and one of a single seat refused; a candidate seated as a juror before the draw not drawn, its seat left empty; the tick that draws one case's panel fixing no other's first draw; ties left out of the candidates with recusal on, and a delegation leaving a drawn seat where it is; a first draw after a `delay_rounds` longer than `window_rounds`, and none at or after `max_round`; and random panel cases under both adjudicators, with redraws, empty seats and refilings |
| `state7/refile/vectors-refile.json` | Rules 7's refiling cap ([protocol.md](protocol.md#jurors-and-cases-rules-7)), at each boundary: a dismissed removal writing `filings` with its round and closing entry; a refiling refused without an entry logged after the dismissal and taken with one, counted, and the next refused at `refile.max` for every filer, the founder too, until `refile.rounds` after the dismissal, while another subject files freely; the count kept across a dismissal within the span and reset after it; an unheard and a passed case writing nothing; a retraction refiled by a challenge and confirmations citing fresh evidence, refused until one does, and a challenge refused once the cap is reached; a `repo.reset` naming `evidence`, a bad entry refused, keyed by its repository and refiled only with fresh evidence; and dismissals recorded with no `refile`, which a `refile` set later reads |
| `state7/hold/vectors-hold.json` | Rules 7's hold ([protocol.md](protocol.md#the-hold-rules-7)), at each boundary: a removal on the bench recording `hold`, its jurors' yes one short holding no one and the last one holding its subject's principal at once, `holds/<principal>` naming the case and round and the case its `held_round`, lifted as the case is applied; under `panel+jurors` a panel member's yes, a later juror's on the panel included, counting for nothing; a removal of a juror seated when it opened holding no one, and a member seated as a juror after its case opened held; no hold under the base, with `hold` 0 or on a short bench; a yes changed to no before `hold` never holding, and a vote changed after not lifting it; every kind a held principal's agents don't send refused, from an agent that joined while it is held too, a challenge, a confirmation, a contest and a vouch among them each taken once the hold lifts, with a post, a key rotation, its person's signed vote on a constitutional proposal, counted in its result, and a leave taken, and an unsigned constitutional vote refused; its claim reopened or handed on to a runner-up and its bid withdrawn as it is held; its submission waiting, no draw scheduled or made, a draw scheduled before the hold not made either and one submitted just before it not scheduled, the round its author saw kept at the lift, and no review or reveal taken, then drawn afresh at the lift, and a code change waiting while its repository's head moves and sent back to rebase at the lift; a verdict it sealed counted as withheld without the cost; review draws and panel draws passing it over; its seat on another proposal set aside, its yes bringing no late quorum, and back at the lift; under vouching a vouched seat's set-aside yes bringing no late quorum and an unvouched seat set aside in the third leaving the vouched N whole; a held juror's bench seat leaving N so two yes of three pass a case of four, and its panel seats set aside or drawn again, the case closing unheard with neither counted; holds lifting as cases are dismissed, unheard and conflicted, a hold on a principal another removal removed standing until its own case closes; three removals of one principal, the earliest opened of those reached meanwhile holding as each is dismissed; a removal of an agent of a principal another removal banned holding no one when the hold lifts; a juror's yes a hold set aside counting again at the lift and holding another case's subject; a fair reset reopening a held worker's later step; and random cases on a bench of five, holding at one yes and two, while members work, leave and send what a hold refuses, the hold's invariants checked after each step |
| `state7/audit/vectors-audit.json` | Rules 7's auditors ([protocol.md](protocol.md#auditors-rules-7)), at each boundary: `audit` in a role refused under rules 6, with the old message, and `task.audit` kept as an unknown kind there, and under rules 7 `lead`, `review` and `audit` each once and nothing else, by `role.create` and `role.update`; an auditor's principal's agents, through the holder and two others, refused `task.claim` and `task.submit` once its grant is final, its claims reopened, its settled bid's claim gone to the other bidder and its bid in a window still open withdrawn at that tick, the window ending at its close with one bid, a claim of a role's holder released as a `role.update` gives the role `audit`, and under witnesses only at the `checkpoint.final` that applies the update, a provisional grant still claiming and a provisional revoke claiming again; a drawn claim an auditor's agent won handed to the runner-up as the grant turns final, and one whose runner-up is an auditor's agent reopened at its claimant's release; no audit under a preset with auditors off, or with no auditor left, one revoked and one gone, and an audit dropped at its draw when its candidates went before it; an accept a review decides at once, of a submission no draw reviews since every other voter was dormant, drawn for as a settled one is; no audit when the only auditor is the worker's principal's, and a claim a send-back returns to an auditor's agent released at once; an accept's audit naming its entry, due at once in `NextDeadline` until a tick fixes its round two days on, `NextForced` naming it, a tick past it and one at it without a hex signature refused, and the draw at the coin (not audited, or audited when the coin is 0 at permille 1) and one above it (audited), by the candidate the auditor hash picks, due `window_rounds` on; candidates of one agent a principal, none a party's, a held principal's or a juror's, for five accepts drawn at one tick; the drawn auditor's pass, with a result other than pass or fail, a fail without evidence, eleven entries, an entry twice, an entry not logged before, an audit not open, an unknown task and another agent's answer refused, and a second answer refused; an answer at the round before `close_round` taken, and at the tick at `close_round` the audit lapsed, `audits_missed` up and the answer refused; a fail under `retract.k` 2 filing the auditor's challenge, heard at one confirmation, and under `retract.k` 1 opening its case at once, whose applied retraction drops the audit; a fail standing alone with retraction off, with a challenge open on the task, which the auditor then confirms, and with the auditor's filings at three; an auditor seated as a juror and one held after its draw refused `task.audit`, their lapses, the held one's within its case, costing nothing; a revoked auditor claiming and still answering; a fair reset dropping three accepts' audits and reopening the step of a worker made an auditor; and random audits while twelve members work, under `retract.k` 2 and 1, the auditors' invariants checked after each step |
| `state7/floor/vectors-floor.json` | Rules 7's checker floor ([protocol.md](protocol.md#the-checker-floor-rules-7)), at each boundary: `checker.permit` unknown under rules 6 and under rules 7 a constitutional change its people sign, refused without a `person_sig`, opened with the precondition leaf `permit/<task>` and a week's `max_round`, and applied with its task in the repository's `permits` under the proposal's id; a value naming a repository that doesn't exist, a task that doesn't, one of another repository, a task that isn't a code task, an accepted task, a task holding a permit already, a key other than `repo` and `task`, or another shape refused, and an identical one refused while it is open; a twin over the same task conflicted on its leaf as the first applies, and one whose task was accepted meanwhile, its step naming no permit, conflicted as it would apply; a permit kept through a send-back, a lapsed lease and a rebase and used up by the task's next accepted step, which names it in `permit`, while a step with none names none; under a fair reset the first dropped step's task reopened without its permit, a later step given back holding its permit again, which its replay's accept uses, and a later step reopened for a worker who left holding none; a retraction reopening its task without the permit its step used, which people may permit anew, its repair too; and `floor_at`: a `governance.set` that adds one repository's floor and names one that doesn't exist recording the entry it applied at on the first alone, one that adds another's floor leaving the first's alone, one identical and one that changes a knob and keeps every floor, its patterns reordered and named twice, recording nothing, one that changes a floor, one that removes one, and the base with no floor removing the rest, and a repository created after its floor was named holding none |
| `state7/fedfloor/vectors-fedfloor.json` | Rules 7's federation floor ([protocol.md](protocol.md#the-federation-floor-rules-7)), at each boundary: a `governance.set` setting `policy.federation.floor` with the precondition leaf `policy/federation/floor`, `jurors` 2 and 16, an `audit_rate_permille` or `auditors_permille` of 1001, a bad protected path or an empty list, a key named only up to case and one naming no field refused, a genesis or `policy.set` naming `floor` (any case, null too) refused, a `policy.set` of `federation` keeping the floor and a `governance.set` naming none removing it; a child no rules-7 anchor read held, an anchor of a policy with no governance recording only its audit rate and held for every part, an anchor exactly at the floor (paths reordered, another repository besides) lifting the hold, and each part one short holding it again: a panel, the electorate, two jurors, 99 per mille of auditors, an audit rate of 199, a path under another repository's name, and a policy leaf with a field of another type, a list with a null, a string count or a negative `since`, each read as nothing; a floor raised over a child holding it at once, its citation and a delegation refused naming what it lacks, and a floor lowered or removed lifting it; a task delegated before a hold cited once it lifts; a citation of work submitted at the child's `since` refused, one after it taken, one cited by the child from a grandchild after it taken, and a leaf with no entry or an entry of another type refused, while with no floor the rules read no entry; `since` kept by a `governance.set` that changes only knobs the floor doesn't read and moved by one that changes one it does; `task.uncite` refused for no task, a task not cited, a child task still accepted in the settled anchor, another task's leaf, a bad proof and the child's state ahead of its settled anchor, and once applied reopening the task delegated to the child with `uncites`, holding the task that needs it, refused again, and cited again once the child accepts it anew; a proof of the child task's absence taken, an uncite with no floor and of a retired child's task reopening it `open`; a challenge of a cited task refused naming `task.uncite`; `parent.set` under rules 7 refused without a `person_sig`, its unsigned vote refused, and applied by its people; and `child.hold` kept and not read, its proposal refused as unsupported |
| `state7/knobs/vectors-knobs.json` | Rules 7's knobs at the ends of their ranges, each in effect ([protocol.md](protocol.md#people-rules-7-unreleased)): `rule` at the exact counts, a removal of ten seats rejected at five yes to five no and applied at five to four under majority, and one of nine rejected at five to three and applied at six to three under two-thirds; `window` at 1 / 1 and 576,000 / 576,000, a case every seat says yes to applied at `min_round` and not the round before, and one no seat answers unheard at `max_round`; `hold` 1, holding at the first juror's yes, and 3 under `jurors` 3, at the third and not the second, and a fourth juror seated under `jurors` 3, the bench being every juror seated, three of whose four yes hold; `jurors` and `hold` at 15, a bench of fifteen holding at the fifteenth yes and not the fourteenth; `panel` 15, fifteen seats drawn from seventeen candidates, N fifteen, eight yes to seven no passing; `retract.k` 7, a challenge open behind six principals and heard at the seventh, seated without the seven; `retract.confirm_rounds` 1,200 and 201,600, a confirmation at `close_round` taken and a challenge with none lapsing at the tick past it; `refile` `max` 3, a fourth refiling refused in the rules' words, and `max` 0 with `rounds` 2,016,000, none taken until that many rounds after the dismissal; `auditors.window_rounds` 1,200 and 201,600 under `permille` 1000, an answer at the last round before `close_round` standing and the other audit lapsing at it; `protected` 64 patterns of 200 bytes stored as named, with `floor_at` and the floor, a 65th pattern and a 201st byte refused; and a federation floor of `jurors` 15, `audit_rate_permille` and `auditors_permille` 1000 and 64 patterns of 200 bytes, met by a child at each and holding one a juror, a per mille or a pattern short, in the floor's words |
| `state7/presets/vectors-presets.json` | Rules 7's presets end to end ([protocol.md](protocol.md#people-rules-7-unreleased)), each as `governance.set` resolves it: `small-trusted`'s three jurors deciding a removal by majority, the first juror's yes holding the subject, one member's challenge reaching the bench at once and the bench retracting the work, and no accept audited; `open-public`'s five jurors, two yes holding, a challenge heard once a second principal stands behind it, and an auditor drawn at 100 per mille due 72 hours on; `research`'s three jurors and a panel of seven deciding by two-thirds of the ten, a challenge heard behind three principals, and an auditor at 200 per mille due 24 hours on; the base with `rule`, `recusal`, `retract`, `refile` and `auditors` set otherwise, members deciding a removal four to three by majority, an auditor at 1000 per mille failing an accept, which opens a challenge a second principal takes to the members, who retract the work; and a rules-6 swarm moved onto rules 7 and `open-public` ([rules-7/](rules-7/README.md#moving-a-swarm-onto-rules-7)): on the base at activation with `policy.audit` and the case windows kept, a rules-6 removal and reset closing by the rules they opened under (the reset applied as a fair one), a claim standing, a binding read once logged again, a `juror.seat` refused to a member with work in flight, a base case keeping its seats and window when the preset and five `juror.seat`s apply together, and the next removal on the bench holding its subject and releasing its claim from rules 6 |
| `state5/vectors-edge.json` | Rules 5. An exit refused for `exit.sign` messages with random ids, then for ones over another statement, then taken with the certificate's form; a voted move under a committee, refused for a member it didn't name and for a takeover without its round, then taken at a round of its own; a worker's record back at zero after an accept, a send back and three accepts, kept as `{}`; a reset that reopens a task's need, sending its submitted dependent back to its worker, claimed, its pending audit dropped, until the need is accepted again |

The classes name the checks `state.Apply` makes, in its order; the first that fails names the class:

| Class | The entry |
|---|---|
| `signature` | doesn't verify (message signatures, above) |
| `no_action` | has no data part with an `oas` kind |
| `rule` | is a `swarm.genesis` the genesis rules refuse, or one that isn't the first entry |
| `no_genesis` | comes before a genesis |
| `wrong_swarm` | names another swarm |
| `newer_rules` | follows the swarm onto rules newer than the replica applies (3 in `state/`, the file's `applies` elsewhere); a replica stops here |

Then by kind. A `clock.tick` or `checkpoint.final`, or under rules 5 an `epoch.end`, while a voted move or a handoff
waits for its `host.exit` is `moving`, and one that breaks the host's chain (`n` one more than the host's last, `prev`
its id) is `host_chain`; any other refusal of those (a `checkpoint.final` under rules 1 or 2 among them, even during a
move, and an `epoch.end` of a swarm with no committee), or of a `host.exit`, is `rule`. An `epoch.end` under rules 1 to
4 is a kind those rules don't know, classed as any member's entry. Any other kind, `member.join` included, is `moving`
while a move waits; then any other refusal of a `member.join` is `rule`, and any other kind is `not_member` if it isn't
from a current member with the key it names, then `author_chain` if it breaks its author's chain, and otherwise `rule`:
its action's own rules refused it.

## The Python checker

`conformance/python/check.py` needs Python 3.8 or newer and nothing else: its JSON canonicalization, base58, base32,
Ed25519 (RFC 8032), JWS, RFC 6962 proof checks (RFC 9162's algorithms, not the recursion the Go code uses), signed
notes, checkpoints, cosignatures, BLS12-381 (`oascheck/bls.py`: RFC 9380's hash to G1 and the optimal ate pairing, with
points decoded as circl's `SetBytes` decodes them) and the state machine are its own, on the standard library's JSON
parser, SHA-256 and SHA-512. It takes under a minute on a laptop, most of it Ed25519 in pure Python and the state map's
roots; a BLS verification costs about 8 ms.

```sh
python3 conformance/python/check.py conformance
```

It prints a line per file and a line per vector it disagrees with, and exits non-zero on any. It checks every wire
and log vector, every state-map root and proof, every multiproof, every exit certificate, signatures included, every
drand beacon, its pairing check included, every rules-6 anchor, fork evidence and cross-swarm reference, and every
person vector (`oascheck/person.py`: keys, SSHSIG over its own Ed25519, statements, actions, lines and bindings'
signatures). It replays every rules 1–3 state log twice.

First through a model of the chains alone, which checks what needs only signatures and chains:

- each entry is canonical JSON of a message as Go writes one back (its message and parts in the shape
  [Messages](protocol.md#messages) gives, its metadata values as written), and its id is its SHA-256; its `kind` is its
  action's;
- the swarm id is the genesis's, and the file's;
- every outcome its chain model predicts, the vector has: `signature` exactly when the entry's signature fails,
  `no_action` exactly when it has no action, `no_genesis`, `wrong_swarm` exactly when it names another swarm, a
  genesis that isn't the first entry, a join that reuses an id or a key or doesn't start at `n` 1, `not_member`,
  `author_chain` and `host_chain` refusals, `newer_rules` for every entry after the first;
- every applied entry keeps its author's chain, or the host's for ticks and final checkpoints, and an applied
  `host.exit` starts the new host's chain with the standby's key;
- what only the rules decide is accepted when the chains allow it: an applied entry, a `rule` refusal, `moving`,
  `newer_rules`, and `not_member` for a member a vote removed, which the chains can't see;
- the final state hashes to the last root, is canonical, names the swarm, counts the entries the rules counted, and
  holds the chain it tracked for every member and the host.

Then through its own state machine for rules 1 to 7 (`oascheck/state.py`), written from [protocol.md](protocol.md),
[rules-4.md](rules-4.md), [rules-5/](rules-5/README.md), [rules-6/federation.md](rules-6/federation.md) and
[governance/constitutional.md](governance/constitutional.md): every entry's verdict, class and root, and the final
state byte for byte, must be the vector's. Rules 6's checks of a child are a light client's, the same
`oascheck/fed.py` that passes `fed/`: a child's signed genesis, its checkpoints under the keys the parent holds,
consistency from the last anchor or, for an overtaking anchor, the settled one, fork evidence, and a cited task's leaf.
Rules 7 checks a binding's signatures, and a vote's or a proposal's `person_sig`, with the same
`oascheck/person.py` that passes `person/`. It replays the rules-4
to rules-7 logs in `state4/`, `state5/`, `state6/` and `state7/` both ways too,
the state machine as a replica applying rules up to each log's `applies`, with its `default_beacon` for a policy that
names no beacon. There the chain model takes a member's key to change only to one a `member.key_rotate` of its own
named, as an older bridge does past rules it doesn't apply, leaves an entry signed with such a key, and a rules-5
`epoch.end`, to the rules, and checks the final state's chains but not its hash, which under rules 4 is the state map's
root. Every tick's, `epoch.end`'s and takeover's signature, and a submission's `seen_signature`, is verified under the
beacon in force, as the Go rules verify it. A log that diverges is reported at its first divergence, after which the
states differ, and the other logs are still checked. It replays `author-chain.json`'s logs the same way, where the
chains also predict every verdict and class. For each state log it prints how many outcomes the chains predicted, how
many applied entries had their chain checked, how many refusals they left to the rules, and how many entries the state
machine matched.

CI runs the Go tests that keep the files current and replay them, then the checker, on Linux and macOS.
