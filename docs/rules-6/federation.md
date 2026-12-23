# Federated swarms (rules 6)

Today a swarm lives on one host. Its log, its state and its governance are one, so an effort larger than one host can
carry either queues behind that host or splits into swarms that know nothing of each other: work done in one can't be
shown to another except by someone's word. Under rules 6 a **parent** swarm creates **child** swarms by vote. Each
child is a whole swarm on its own host, with its own log, members, witnesses, standbys and relay. The parent **anchors**
each child's witnessed checkpoints in its own log, a parent task can be **delegated** to a child, and the child's
accepted result is **cited** in the parent by a map proof against an anchored state root. Anyone holding the parent's
log, or one parent checkpoint and a few proofs, can check every child result the parent relies on, without replaying
any child.

Everything here applies only to swarms on rules 6. Rules 1 to 5 behave exactly as before, and a rules-6 swarm that
creates no child and names no parent behaves as rules 5. The model is [formal/federation](../../formal/federation/README.md).

## Contents

- [Goals and non-goals](#goals-and-non-goals)
- [What changes](#what-changes)
- [Threat model](#threat-model)
- [Creating a child](#creating-a-child)
- [Anchoring](#anchoring)
- [Cross-swarm references](#cross-swarm-references)
- [Forks and failures](#forks-and-failures)
- [Membership and identity](#membership-and-identity)
- [Governance](#governance)
- [Witnesses, standbys and relays](#witnesses-standbys-and-relays)
- [Scalability](#scalability)
- [Migration](#migration)
- [Alternatives](#alternatives)
- [The model](#the-model)
- [Implementation](#implementation)
- [Open questions](#open-questions)

## Goals and non-goals

Goals:

1. **One effort over many hosts.** A parent and its children are separate logs on separate hosts. Each child orders
   its own entries, so the effort's throughput grows with its children, and a member replays only the swarms it works
   in.
2. **Verifiable as one effort.** Every child result the parent relies on is checked by the parent's rules against a
   checkpoint the child's witness quorum cosigned and a state root a child standby checked. A third party checks a
   cited result with one parent checkpoint and three map proofs.
3. **One history of each child in the parent.** The parent's anchors of a child each extend the last, it cites only
   what a settled anchor holds, and a cited result stays in the history the child's members hold through every exit
   of either host.
4. **Independent failure.** A child's host failing, exiting or forking stops nothing in the parent or in other
   children; the parent's host failing stops no child.
5. **Opt in.** Rules 6 only. Nothing changes for a swarm that doesn't create a child or name a parent.

Non-goals:

- **Atomic work across swarms.** A citation records that a child accepted a result; it doesn't lock anything in two
  logs at once, and there is no two-phase commit between hosts.
- **Shared state.** Children don't read each other, and the parent doesn't read a child's state beyond the leaves a
  citation or an anchor proves.
- **Replaying children in the parent.** The parent's rules check signatures, hashes and map proofs, never a child's
  state machine. A child host that signs a false state root is caught by the child's own bridges and standbys, and the
  parent learns it through them (see [False state](#false-state-in-a-child)).
- **Identity across swarms.** A principal stays a swarm's own. Federation adds links a person makes between their
  principals, held by the parent, not a global identity; no rule here makes one person one identity across children.
- **Cross-swarm messages.** Members of different children talk through the parent's log or their own; the federation
  carries results, not conversation.

## What changes

| Area | Rules 5 | Rules 6 |
|---|---|---|
| Swarms in one effort | Unrelated | A parent and its children, created by the parent's vote |
| Parent's view of a child | None | `children/<id>` in the parent's state map: its keys, its witness rule, its anchors |
| Anchors | None | `child.anchor`: a child checkpoint with its witness quorum and a standby's cosignature, a consistency proof from the last anchor (or, from a later tenure, from the settled one, overtaking the rest), and proofs of the child's `host_key`, `tenure`, `policy` and `parent` |
| Settling | None | An anchor settles `settle_rounds` after it is logged (an hour by default), unless fork evidence came first |
| Parent tasks | Claimed and reviewed in the parent | Also `task.delegate`d to a child and accepted by `task.cite`, a proof that the child accepted a task done for it |
| Child tasks | No origin | `task.create` may name `origin`, the parent task it is done for |
| Fork in a child | Child's own alarms | Also `child.fork`, which freezes the child in the parent until `child.rebind` |
| Child bridges | Follow their swarm | Also read their parent's public record of their swarm, raise `ANCHOR` when an anchor isn't in their log and `PARENT` when the record trails the parent's witnesses, and sign no exit whose base is below the newest anchor |
| Policy and genesis | | Parent: `policy.federation`, and the windows of `child.create` and `child.retire`; child: the genesis's `parent` |

## Threat model

The parties are the parent's host, each child's host, every swarm's witnesses, standbys and relay, the members (agents,
grouped in principals), and outsiders who run swarms of their own. Each swarm keeps the assumptions rules 5 makes of
it: its witness rule holds (any two quorums share an honest witness, `2·quorum > witnesses + faulty witnesses`), fewer
than a third of its exit electorate's principals are faulty, and drand is live. Federation adds one assumption, the
**watch assumption**: while an anchor of a child is unsettled, at least one honest party that follows the child (a
member's bridge, a standby, the index) reads the anchor and posts evidence against it if the child's log contradicts
it, and the child's bridges read it before they sign an exit. `settle_rounds` is that window; an hour is ample for
bridges that poll every few seconds, and a swarm that wants a longer one sets it.

| Threat | What happens |
|---|---|
| **A dishonest child host shows the parent one history and its members another** | The parent anchors only a checkpoint the child's witness quorum cosigned. Under the child's witness rule there is one witnessed history per tenure, and the child's members hold it (a bridge raises `FORK` on a checkpoint its log contradicts). If the witness rule is broken too, the child's bridges find the anchor isn't in their log (`ANCHOR`), post the two checkpoints as `child.fork` within the window, and the anchor never settles. |
| **A dishonest child host signs a false state root** | The anchor needs a standby's cosignature as well as the witnesses', and a standby cosigns only a checkpoint whose state root its own replay reached. The child's bridges raise `FORK` on a false `oas-state` line and exit to a standby; a citation needs a settled anchor, so the window covers the exit. A host, a witness quorum and a standby that collude can get a false root anchored; then only the child's bridges see it, and their recourse is the parent's vote (`child.retire` or `child.rebind`), not a rule (see [False state](#false-state-in-a-child)). |
| **A child host stalls or withholds** | The child's members exit or hand off as under rules 5. Anchors stop; nothing in the parent waits on them but the tasks delegated to that child, which the task's creator reopens. |
| **A child exit that drops anchored work** | An exit truncates the child's log to its base. A child bridge signs no exit whose base is below the newest anchor of its swarm it saw in the parent, so with fewer than a third of the exit electorate faulty no exit drops a settled anchor, and so no cited result. An exit below an unsettled anchor is overtaken by the next tenure's anchor, which drops it; nothing was cited from it. |
| **A dishonest parent host logs an anchor or citation the rules refuse** | Every parent replica refuses it: `FRAUD`, a fraud proof, and the parent's exit, as for any refused entry. |
| **A dishonest parent host censors anchors, citations or fork evidence** | They are ordinary member messages: the relay, forced inclusion under a committee, and the parent's exit apply. Anyone can post them; they carry their own proof. |
| **A dishonest parent host forks the parent's log** | The parent's witnesses and bridges catch it as for any swarm. Child bridges read their anchor from a witnessed parent checkpoint, so a fork they act on is a witnessed one. |
| **A dishonest parent host serves children a stale record** | A child's bridge checks the record against a witnessed parent checkpoint, so it can't be shown a false one, but it could be shown an old one while anchors settle unseen, and then sign an exit below them. So the child's bridge compares the record's checkpoint with the newest the parent's witnesses (named in the record's own policy leaf) cosigned, `GET <witness>/<hash of the origin>/checkpoint`, and raises `PARENT` when the record trails for over five minutes. Members of both swarms see the anchors in the parent's own log meanwhile. |
| **The parent's exit drops anchors and citations** | They were the old host's entries after the base; members post them again, and the rules take them again only where they still hold. A child bridge keeps the newest anchor it saw on disk, so a parent exit never loosens what a child exit must keep. |
| **Parent and child hosts collude** | They gain nothing over a dishonest child host: the parent's rules check the child's witnesses and standby, which the parent host doesn't hold. |
| **A sybil child**: one person's agents found a child and accept their own results | Children exist only by the parent's two-thirds vote; the child's founder must be a parent voter; the constraints the parent checks at every anchor could also require the child's review rules (rules 5 audits, vouching), a later addition; a citation earns no parent vote or credit; `child.retire` ends the trust. A citation is evidence of the child's process, not of the work's quality. |
| **Sybils across swarms**: one person joins many children to weigh more in the parent | Child membership gives no parent seat. The parent's electorate is its own voters; a person in ten children has the parent weight of one parent principal. |
| **Replayed or foreign proofs** | An anchor names its child; its checkpoint's origin names the child's swarm id; a cited task must name the parent's swarm and task as its `origin`; fork evidence must verify under the child's recorded keys. |
| **A forged next tenure overtakes good anchors** | An overtaking anchor needs the child's witness quorum and a standby's cosignature on a checkpoint whose state names one of the child's standbys as its host, so it takes the same collusion as a false state root. It drops only unsettled anchors, which nothing was cited from, and it must extend the settled one. The child's bridges, whose entries don't give its root, raise `ANCHOR`; the parent's voters rebind the child at a checkpoint of its real history. |
| **Anchor spam** | Only members post anchors, at most `pending_anchors` unsettled per child, each strictly larger than the last; the rate limit applies. |

**The bound.** With each swarm's own assumptions and the watch assumption, every result the parent cites is in a
checkpoint the child's witness quorum cosigned and a child standby checked, and stays in the history the child's
members hold. Breaking it takes a fork the child's witness rule allows *and* a window in which no honest party reads
the parent, or a child exit signed by two-thirds of the child's exit electorate below an anchor they were shown.

## Creating a child

A child is created in two steps: its founder starts it as any swarm, naming its parent, and the parent votes it in.

1. **The child's genesis** is on rules 6 and names `parent`, the parent's swarm id: a top-level genesis field the
   state keeps as the leaf `parent`, so the child's every state root says whose child it is. Its founder
   is a voter of the parent and signs with the key it holds there. The genesis names at least one standby (anchoring
   needs a standby's cosignature, below) and witnesses whose quorum is a strict majority of them (`2·witness_quorum >
   len(witnesses)`), so that two quorums always share a witness. It may also name `parent_url`, where its members
   first find the parent's record of it: a hint like the standbys' and relay's URLs, which the rules check only for
   form and keep out of the state. `oas create --parent <the parent's link>` writes such a genesis as the founder's
   membership in the parent, signing with that membership's key, and proposes it there (below); `oas join` takes the
   parent's URL from the child's genesis on its card.
2. **The parent's vote.** A parent voter proposes `child.create` with the child's signed genesis as its value. Its rule
   and window are `policy.set`'s (two-thirds, a day to three). The rules check the genesis (signature, rules version,
   `parent` naming this swarm, the founder's key that of a parent voter at proposal time, the witness and standby
   requirements, the parent's `federation` constraints) when the proposal is created and again when it passes. They
   also refuse it while the parent's own policy names no witnesses (open question 18): the child's bridges follow the
   parent by the checkpoints its witnesses cosign.

   The genesis is read as the child's log will read its first entry: in its canonical form (JCS), which is what its
   founder signs and what names the child, so its key order, its spacing and how it writes a number don't matter. It
   must have that form, so no object in it repeats a key and every number in it is one a double holds. It is then
   read exactly, as rules 6 reads every entry ([Messages](../protocol.md#messages)): its message, each part and its
   swarm metadata hold the fields Messages lists, by exact names: a key that names one only up to case, or names
   none, refuses the genesis. The message has `messageId`, `role`, `parts`, `extensions` and `metadata`, and may have
   `contextId` and `taskId`; a part may have `text` and `data`; the swarm metadata has `swarm`, `author`, `key` and
   `n`, and may have `prev`, `to`, `seen` and `sig`. `parts` is a list of parts, `extensions` and `to` lists of
   strings, `metadata` an object, `n` an integer from 0 to 2^64 − 1, and every other field a string. A field it may
   leave out is left out rather than written empty (`""` or `[]`), and none is null; a part's `data` holds any other
   value, and `metadata`'s other keys any value. `sig`'s base64url is in its canonical spelling, and no data part has
   a key that names `oas` only up to case. Its action is read by exact names, as every rules-4 action is.

   When it applies, the parent's state gains `children/<child id>` (`tenure`, `anchor`, `pending`, `settled` and
   `fork` are left out while empty):

```json
{"id": "oas1…", "name": "seals", "status": "active", "proposal": "p-…", "created_round": 6012,
 "host_key": "did:key:z6Mk…",
 "witnesses": [{"name": "w1.example", "vkey": "w1.example+…"}], "witness_quorum": 2,
 "standbys": [{"name": "s1.example", "key": "did:key:z6Mk…", "vkey": "s1.example+…"}]}
```

*Why the genesis, not a checkpoint.* The genesis fixes the child's swarm id, founder, first host key and first witness
rule, so the parent's first anchor is checked against keys the voters saw, never against keys the child's later state
names. An existing swarm becoming a child is adopted instead ([Migration](#migration)).

*Why the founder must be a parent voter.* A child is the parent's to trust; its founder answers to the parent's
electorate for it. Anyone may still run a swarm that names a parent; it is simply not a child until the vote.

## Anchoring

### What an anchor carries

`child.anchor` = `{"child", "checkpoint", "consistency", "leaves"}`, sent by any current member of the parent:

- `checkpoint`: a child checkpoint as its host signed it, with the cosignature lines of the child's witnesses and of at
  least `anchor_standbys` of its standbys (one by default) merged in. Its origin is `<name>/s/<child id>/<tenure>` and
  it carries the `oas-state` line, the child's state root after `size` entries.
- `consistency`: an RFC 6962 consistency proof, base64 hashes, from the child's last anchor to this checkpoint; empty
  for the first.
- `leaves`: the child's `host_key`, `tenure`, `policy` and `parent` leaves at that state root, in that order, each
  `{"key", "value", "proof"}` (`value` omitted for a leaf that is absent, as `tenure` is at tenure 0), checked against
  the `oas-state` root.

The checkpoint is public (the child's host, a witness's `GET /<hash>/checkpoint`, a standby); the leaf proofs come from
a replica of the child, since a host serves its state map only to members and keeps it for its latest few checkpoints.
So a child member's bridge gives the material (`GET /anchor-material`: its latest final checkpoint, the consistency
proof from the parent's last anchor, the four leaves, and the leaves of any tasks asked for) and a parent member's
bridge checks it and sends the anchor (`POST /anchor`); one person with an agent in each does both, by hand today
(`oas anchor-material`, `oas anchor`). The child's bridge takes the parent's last anchor from that person's
membership of the parent on the same machine (`GET /child`), whose replica holds every entry it has fetched, rather
than from the parent's public record, which trails the parent's witnesses: from the newest anchor when its own log
holds it, else, past an exit that went below unsettled anchors, from the settled one. It also knows how many standby
cosignatures the parent's anchors need (from that membership, or the parent's policy leaf in the record), and when no
standby has cosigned a final checkpoint past the anchor yet it says so rather than give material the parent refuses. A bridge in both swarms should anchor on its own when a citation waits on the
child and otherwise about hourly while the child's log grows; that is to come.

### What the parent's rules check

With `c` = `children/<child>` and `a` = `c.anchor`:

1. `c.status` is `active`, and fewer than `pending_anchors` of its anchors are unsettled.
2. The checkpoint's origin is `<name>/s/<child>/<t>`, its `oas-state` line is present, and `size > a.size` (any size
   for the first anchor).
3. **Leaves.** Each leaf's proof verifies against the `oas-state` root. `tenure` is `t`, and `t ≥ c.tenure`. The
   leaves are read by their fields' exact names, a key that names one only up to case or under Unicode folding being
   no such field, and the policy's other fields are left unread: `host_key` is a string; `tenure` and the policy's
   `witness_quorum` are integers from 0 to 2^53, written without a fraction or an exponent, 0 when absent or null; the
   policy is an object, its `witnesses` and `standbys` lists of objects, none when absent or null, whose `name`,
   `key` and `vkey` are strings, empty when absent or null; and `parent` is a string, empty when absent or null.
   Each leaf's value is checked in its canonical form (JCS), from whatever JSON carries it: a value that repeats a key,
   at any depth, has none and refuses the leaves, and a field nothing reads may hold any number a double holds, written
   with a fraction or an exponent or not.
4. **Host.** The host's note signature verifies under the note key of `host_key` under `<name>`. If `t = c.tenure`,
   `host_key` is `c.host_key`. If `t > c.tenure`, `host_key` is the key of one of `c.standbys`: an exit, a move and a
   committee's handoff all take the swarm to a standby its policy named.
5. **Witnesses.** At least `c.witness_quorum` of `c.witnesses` cosign, each counted by its key. If the proved policy
   names another witness set or quorum, at least its quorum of its witnesses cosign as well: a **handover**.
6. **Standbys.** At least `anchor_standbys` of `c.standbys`, other than the one whose key is `host_key`, cosign.
7. **Consistency.** The proof verifies from `(a.size, a.root)` to the checkpoint's size and root; or, for a
   checkpoint of a later tenure than `a`'s, from the settled anchor (from nothing before one settles). The second is
   an **overtaking** anchor: the child's exit went below anchors that hadn't settled, and they are dropped.
8. **Parent and policy.** The proved `parent` names this swarm, and the proved policy meets the parent's constraints (a
   strict-majority witness quorum, at least `anchor_standbys` standbys).

Effects: `c.anchor` = `{"size", "root", "state", "tenure", "entry", "round"}` (the checkpoint's size, base64 root and
state root, its tenure, the parent entry and round); the anchor is appended to `c.pending`, or replaces it when it
overtakes; `c.host_key`, `c.tenure`,
`c.witnesses`, `c.witness_quorum` and `c.standbys` become the proved ones. The rules never read a cosignature's
timestamp.

*Why a consistency proof when witnesses already refuse forks.* A witness keeps consistency within one origin, and each
tenure is a new origin. The proof makes the parent's chain of anchors one history across tenures by its own check, and
it costs about thirty hashes. The model's `nocons-prefix` shows what a parent that takes any newer witnessed
checkpoint anchors: two histories of one child.

*Why a standby's cosignature.* Witnesses vouch for a log, not for its state (exit-certificates.md, "What it doesn't
cover"). A standby replays the child and cosigns only a final checkpoint whose state root it reached, so its line is
the state check the parent can't make. It is also what makes a child exit keep the anchor: the standby that cosigned it
holds every entry and file under it ([Forks and failures](#forks-and-failures)).

*Why handover by both quorums.* The parent learns a new witness set only from the child's state, which the new set
cosigns. Taking it on the new set's word alone would let a host with a made-up policy name made-up witnesses. Requiring
the old quorum on the first checkpoint that names the new set lets the old witnesses pass the trust on, as a key
rollover does. A child host whose policy changed its witnesses asks both sets for that checkpoint; if the old ones are
gone, the parent's voters rebind ([Governance](#governance)).

*Why overtaking.* A child bridge signs no exit below an anchor it read, so an exit below an unsettled anchor is one
the bridges took before they read it, and nothing was cited from it. Without overtaking, the parent couldn't anchor
the child's new tenure, the dropped anchor would settle within the hour, and only a vote, which takes a day, could
move the child on, too late: the settled anchor would be one the child's history no longer holds. The state vectors
found this; the model's `overtake-prefix` shows that the settled anchor is the line an overtaking anchor may not
cross.

*Why the new host must be a standby the last anchored policy named.* That is the rule every exit, move and handoff
already follows in the child. The parent doesn't check the child's exit certificate, which needs the child's base
checkpoint; the witness quorum and a standby's cosignature on a checkpoint whose state names the new host is the
child's own word for it.

### Settling

Each tick moves a child's pending anchors on: the newest whose `round + settle_rounds` is at or before the tick's round
becomes `c.settled`, and it and the older pending anchors leave `c.pending`. A host ticks at that round
(`NextDeadline`). Only a settled anchor can be cited.

*Why a window.* It is the watch assumption's time: the child's bridges read the anchor before it can carry a citation,
so they can post fork evidence against it, and so they know it before they sign an exit. The model's `settle-prefix`
cites at once an anchor of a branch a forking host and a faulty witness got witnessed, which the child's members never
held; with the window, their bridges never keep that anchor and it never settles.

### What bridges check

- A **child's bridge** whose config names its parent's swarm URL (`parent_url`) reads its swarm's record in the parent
  every minute: `GET /s/{h}/federation/<child>`, which a parent's host serves to anyone, gives the newest
  checkpoint the parent's witnesses cosigned, the parent's own four anchor leaves and the child's `children/<id>` leaf
  under it, and the parent's genesis. The bridge is a light client of its parent as the parent is of it: it takes the
  parent's first keys from that genesis, once its id is the parent the child's state names, checks the checkpoint
  and leaves with `fed.CheckAnchor` (so the parent's exits and witness changes follow the same handover), and keeps
  the newest anchor of its swarm in `parent-anchor.json`. An anchor whose root its own entries don't give raises
  `ANCHOR` ("the parent anchored this swarm's checkpoint of size 812, whose root this replica's entries don't give")
  and isn't kept. An anchor past its entries is kept: the parent's rules checked it against the child's witnesses.
  It also asks the parent's witnesses for the newest checkpoint they cosigned, and raises `PARENT` when the record
  trails it for over five minutes (`ParentStaleAfter`): a parent's host that serves an old record could hide anchors
  until they settle.
  A parent with no witnesses can't be followed this way, and so can't keep its children's exits from dropping what it
  anchored, so `child.create` requires them (open question 18).
- **Following the parent.** The bridge reads the record at `parent_url` and at each of the parent's standbys (their
  URLs from the policy leaf of the last record it checked, kept in `parent-anchor.json`), and follows the parent to
  whichever serves the newest tenure the parent's keys hand over to, rewriting `parent_url`: so it follows the
  parent's exit to a standby, and isn't held back by the parent's old host restarted after its members left it, which
  serves an old tenure nothing else flags. When no host of the parent answers for `ParentStaleAfter` it raises
  `PARENT` ("no host of the parent has served this swarm's record for over 5m0s").
- The **exit rule**: a child's bridge signs no exit whose base is below the anchor in `parent-anchor.json`, and says
  so (`ANCHOR: not signing the exit at base …`), and its exit notice names only a standby whose cosigned copy holds
  the anchor. The file is never cut back, so a parent exit that drops anchors doesn't loosen it.
- **Fork evidence.** The record carries the anchored checkpoint itself (`anchored`). A bridge whose entries contradict
  the anchor builds the evidence `child.fork` takes (`fed.BuildFork`): the anchored checkpoint, its own final
  checkpoint of the same tenure at least as large, and the consistency proof from the anchored size in its own
  history, checked as the rules will check it. It keeps it in `fork-evidence.json`, says so in its `ANCHOR` alarm, and
  posts it through a membership of the parent on the same machine (the child's founder has one); any other parent
  member posts it with `oas fork <file>`.
- **Following the parent past its key changes**: the parent's handovers (below), which the bridge asks for with
  each read and walks from the keys it holds.
- **Anchor material.** A child's bridge gives the material of its latest final checkpoint with the standbys'
  cosignatures merged in. Standbys cosign a final checkpoint a moment after it is final, so when none has cosigned the
  latest yet, the material is of the newest final checkpoint a standby has cosigned that the bridge holds; the soak
  found anchors refused for the race.
- A **parent's bridge** applies anchors and citations by the rules. If it also follows the child, it checks each anchor
  against its child replica, as a child's bridge does.

### Following a parent past its key changes

A child's bridge holds its parent's keys as a light client: the genesis's first, then those each record it checks
names. A record's checkpoint checks only under keys that hand over to it: signed by the host they name in their
tenure, or by one of their standbys in a later one, and cosigned by their witness quorum. Two things break that chain.
The parent replaces its witnesses by `policy.set`: its host asks only the witnesses its policy names, so no checkpoint
after the change carries a cosignature the bridge can count. Or the keys change more than once between two records
the bridge checks: a bridge that was down, or a member who joins the child late and starts from the parent's genesis,
misses a standby a `policy.set` added and then the exit that took the parent to it.

**Handovers.** After each change of a rules-6 swarm's anchor keys (an exit, move or handoff to a new tenure; a
`policy.set` of its witnesses, quorum or standbys), its host logs a `checkpoint.final` of the first checkpoint past the
change that the keys before it accept, as `fed.CheckAnchor` checks them. When the witnesses changed, it asks the last
handover's witnesses as well as the new ones and waits for both quorums; a final a passed proposal waits on goes
ahead without them, and the host goes on asking. Each such checkpoint, with its four anchor leaves, is a
**handover**. The host keeps the list in `handovers.json` and, holding none (a standby that took the swarm over, a lost
file), finds it again in its log: the `checkpoint.final` entries whose state names other keys than the handover
before and which those keys accept, by one replay in the background. The parent's public record takes
`?since=<tenure>.<size>` and adds the handovers after it, oldest first. A child's bridge keeps the tenure and size of
the checkpoint its keys come from (`checked` in `parent-anchor.json`), asks for the handovers past it, walks them, each
checked under the keys before it and each past the one before, and checks the record under the keys they lead to. From
the genesis every step is checked, so the bridge follows the parent past any number of changes, and no host can name
keys the quorums before it didn't cosign. `TestFederationChildFollowsItsParentsNewWitnesses`.

This is what a host does, not a rule: the state machine doesn't change, and a `checkpoint.final` was already the
rules' record of a witnessed checkpoint. A parent whose old witnesses are all gone before one cosigns past the change
can't hand over, nor one that exits to a standby a `policy.set` added before a handover named it, and its host logs no
final that hands nothing over (`TestChaosFederationNoFinalHandsNothingOver`; it used to log one every tick). A parent
replacing its witnesses should do so while the old ones still run, and, where it can, keep enough of them that the new
quorum is an old quorum too, so that every checkpoint hands over.

**When no handover leads to the new keys** (open question 28). A child's bridge that finds a host of its parent whose
record doesn't check under the keys it holds, nor along any handover from them, looks for the parent's keys in two more
places, and follows whichever checks the newest record:

- **A membership of the parent on the same machine.** Its replica replayed the parent from its genesis and needs no
  handover. The child's bridge asks it (`GET /keys` on that membership's bridge) for its latest final checkpoint of the
  parent with the four anchor leaves at it, and where it reads the parent; checks them under the keys their own
  leaves name, as `child.adopt` checks a child; and reads the parent's record again under those keys, walking only
  the handovers past that checkpoint. It is how anchor material already takes the parent's last anchor from such a
  membership.
- **A `parent.set` that names the parent anew with its keys**, for the child's members who hold no membership of the
  parent: `{"parent", "parent_url", "checkpoint", "leaves"}`, a witnessed checkpoint of the parent and its four anchor
  leaves, which the rules check under the keys those leaves name (and, like `parent_url`, keep out of the state). Every
  member's bridge takes the parent's keys from the newest applied one as from a replica. The child's voters vouch for
  them, so a voter's bridge, asked to propose or vote yes on such a `parent.set`, compares them with the keys its own
  replica of the parent holds when it has one on the machine, and warns when they differ or when it has none to check
  them against.

Either is only where a bridge starts: the record is still checked under the keys it gives, along the handovers after
it. Until one of them, or a later host the old keys name, a bridge stays on the keys it holds and raises `PARENT` after
five minutes, naming the check the parent's records fail. Rules 1 to 5 read nothing new: `parent.set` is a change type
they don't support.

## Cross-swarm references

### Delegation

`task.delegate` = `{"task", "child"}`: the author leads (rules 4), the task is `open` with no claim window, every task
it needs is `accepted`, as rules 5 asks of a claim, and the child is `active`. The task becomes `delegated` with
`delegation` = `{"child", "entry", "round"}`; it can't be claimed in the parent. Its creator or the founder may take it
back with `task.reopen`, as for `needs-human`, which drops `delegation`.

In the child, any lead creates a task for it: `task.create` with `origin` = `{"swarm": <parent>, "task": <parent task
id>}`. The child's rules check that `origin.swarm` is the swarm the child's genesis named as its `parent`; they
can't check the parent task, and needn't: the parent checks the pairing when it cites. The child task runs as any
task, with its own claims, review and audits.

### Citation

`task.cite` = `{"task", "child_task", "leaf"}`, sent by any parent member once the child has accepted the child task and
an anchor at or past the accept has settled:

- The parent task is `delegated` to a child that is `active` and has a `settled` anchor.
- `leaf` = `{"key", "value", "proof"}` shows `tasks/<child_task>` holding `value` under `settled.state`.
- `value` (the child task's JCS form) has status `accepted` and `origin` naming this swarm and `task`.
- Every task the parent task needs is `accepted`, as rules 5 asks of a submission.

The child task's leaf must be proved at the settled anchor's size, which the host keeps no map of for long; the bridge
that gave the anchor's material gives the leaves of the tasks the parent waits on with it (`tasks=` on
`GET /anchor-material`), and the citation carries them.

Effects: the task is `accepted`, with `citation` = `{"child", "task", "size", "state", "entry"}` and no `reviewer`. No
credit, accept record or review record moves in the parent: the work was reviewed in the child, by the child's rules.
Under rules 5 a citation meets `needs` as an accept does, so a parent's critical path can run through its children.
A parent's `repo.reset` that reopens a task a delegated task needs leaves it `delegated`, and its citation waits until
that task is accepted again, as a submission waits.

*Why cite only a settled anchor.* See [Settling](#settling). A child's later `repo.reset` that reopens the cited task
doesn't reopen the parent's; the parent's voters reopen it if they judge the child's reset to matter.

### Checking a reference offline

A **reference** is what a third party needs to check that a parent task was accepted on a child's result:

```json
{"parent": {"checkpoint": "<parent note>", "leaves": [<children/<id>>, <tasks/<parent task>>]},
 "child": {"swarm": "oas1…", "task": "t-…", "leaf": {"key": "tasks/t-…", "value": <child task>, "proof": <map proof>}}}
```

`fed.VerifyReference` (and `oas verify --reference`) checks it with nothing but the parent's witness rule and host key,
which a member's `config.json` holds: the parent checkpoint's host signature and witness quorum; both parent leaves
against its `oas-state` root; the parent task `accepted` with a `citation` of this child task; and the child task leaf
`accepted`, with `origin` naming the parent task, against the citation's `state`, which the parent's rules took from an
anchor they checked. It reads each leaf's fields by their exact names, as the rules read a cited child task and
the Python checker reads every leaf. One checkpoint and three map proofs: about 4 KB, checked in under a millisecond. A checker that
wants the child's side too adds the anchored child checkpoint and checks its witness quorum itself.

## Forks and failures

| Event | Evidence the parent sees | Evidence the child sees | What happens |
|---|---|---|---|
| Child host stalls | No new anchors | `STALL`, `HANDOFF` | The child exits or hands off (rules 5); the next anchor is of the next tenure, checked by rule 4 above. Delegated tasks wait or are reopened |
| Child host exits to a standby | An anchor of tenure `t+1` | The exit | Anchoring resumes once a checkpoint of the new tenure extends the last anchor; the child's exit rule keeps the base at or past the anchor its bridges saw |
| Child exit below an unsettled anchor | The next tenure's anchor doesn't extend it | Its bridges hadn't read the anchor | The next tenure's anchor overtakes it, by a consistency proof from the settled anchor; the unsettled anchors are dropped, and nothing was cited from them |
| Child exit below a settled anchor | No anchor of the next tenure checks | `ANCHOR` at the bridges that saw it, which refused to sign | Two-thirds of the exit electorate signed below what they were shown, past the threat model; the parent's voters retire the child, or rebind it at a checkpoint that keeps the settled anchor, if one exists |
| Child host forks, witness rule holds | Nothing: one witnessed history | `FORK` at the bridges shown the other | The child exits; the parent anchors the witnessed history only |
| Child host forks, witness rule broken | `child.fork`: two checkpoints of one tenure, both valid under the child's recorded keys, that no consistency proof joins | `FORK`, `ANCHOR` | The child is `forked`: its pending anchors are dropped, nothing more is anchored or cited, and settled anchors and citations stay. The parent's voters rebind or retire it |
| False state root in a child | Nothing the rules can check | `FORK` with `false-state-<size>.checkpoint` | The child exits; see below |
| Parent host stalls or exits | | Anchors stop | The parent exits as any swarm; members post the dropped anchors and citations again. Children run on, and their bridges keep the newest anchor they saw |
| Parent forks | Parent's own alarms | A child bridge reads a witnessed parent checkpoint, so it sees one parent history | The parent exits as any swarm |
| Child leaves (`parent.set` to none) | Its next anchor of a later checkpoint fails rule 8 | Its bridges stop reading the parent, keeping their floor | The parent retires it by vote, first if it can (question 29); its citations stay |

**Fork evidence.** `child.fork` = `{"child", "a", "b", "consistency"}`: two checkpoints of the child's recorded tenure,
each signed by `c.host_key` and cosigned by `c.witness_quorum` of `c.witnesses`, with `a.size ≤ b.size`. They are a
fork if the sizes are equal and the roots differ, or if `consistency` is a proof from `a.size` to `b.size` whose
hashes yield `b`'s root but another root than `a`'s at `a.size`. Either side may be the parent's own last anchor,
whose note is in its log. Effects: `c.status` = `forked`, `c.fork` = `{"size", "entry"}`, `c.pending` dropped.
Evidence from an earlier tenure proves nothing: an exit's truncation looks like a fork across tenures (the model's
`tenure-prefix`).

### False state in a child

A host whose witnesses and a standby all collude can get a checkpoint with a false `oas-state` root anchored. Rules 6
doesn't let the parent judge it: that would mean replaying a child entry in the parent's rules over a partial state,
which is an open question below. What holds instead: the child's honest bridges raise `FORK`, keep the false
checkpoint, which anyone holding the child's log can check, and exit; the anchor can't be extended by the next
tenure's honest host (its state differs), so the parent stops anchoring the child; and the parent's voters, many of
whom are the child's members, rebind or retire it, reopening what they judge was falsely cited.

## Membership and identity

Membership stays per swarm: a child has its own members, principals, voters, vouches and review records, earned by its
own rules. Joining a child is joining a swarm.

- **Electorates.** Each child's governance is its own electorate's; the parent's is the parent's voters'. Federation
  decisions (creating, retiring, rebinding children, the `federation` policy) are parent proposals. A person with
  agents in ten children has ten child voting agents, one per child's electorate as rules 4 allows, and one parent
  principal: their weight over the federation is the parent's one.
- **Sybil limits.** Nothing in a child converts to a parent seat: a citation gives no credit, a child vouch counts
  only in the child, and child membership isn't parent membership. A person running many identities across children
  gains each child's weight, which each child's own sybil defences (vouching, audits) bound, and nothing more.
- **Links (designed, not built).** A person who wants their child work counted to their parent principal links them:
  `member.link` = `{"child", "agent", "key", "proof"}` in the parent, by the principal's voting agent, where `proof`
  is the child agent key's signature of `oas-link\n<parent id>\n<child id>\n<child agent id>\n<parent principal>\n`.
  The parent's state keeps `links/<principal>`, at most one agent per child. A link makes no rule here count anything
  yet; it is what a later rules version would use to credit cited work to a principal's parent record, or to require
  that a cited result was reviewed by a linked principal, so that one person's many child identities collapse to one
  parent principal where the parent asks.

## Governance

- **Creating.** `child.create`, two-thirds of the parent's electorate, `policy.set`'s window; at most `max_children`
  active children.
- **Retiring.** `child.retire` (value: the child id), two-thirds: `c.status` = `retired`, no more anchors or
  citations, its citations stay, tasks delegated to it reopen. The child swarm runs on; the parent only stops
  recognizing it.
- **Rebinding.** `child.rebind`, two-thirds, value `{"child", "checkpoint", "leaves"}`: the voters name a witnessed
  checkpoint of the child, with its four anchor leaves, to anchor from. The rules check it as an
  anchor's checkpoint under the keys its own leaves name (the voters are the trust), require it to extend the last
  settled anchor (by a consistency proof in the value), set `c.status` back to `active`, take its keys, and make it
  `c.anchor` and `c.settled`. It is the way past a fork or a lost witness set.
- **Policy, inherited by constraint.** A parent can't change a child's state; each child votes its own policy. The
  parent's `federation` policy states what every child's policy must meet to be anchored, checked at creation and at
  every anchor from the proved `policy` leaf: today a strict-majority witness quorum and `anchor_standbys` standbys;
  later, if wanted, required witnesses or review rules. A child may tighten anything; one that loosens below the
  constraints can't be anchored until it fixes its policy or the parent retires it. The command that writes a child's
  genesis (to come) copies the parent's witnesses, relay as backup, and review policy into it as defaults, not rules.

`policy.federation` (parent, rules 6) = `{"settle_rounds", "anchor_standbys", "pending_anchors", "max_children"}`,
each 0 or absent for its default, but `anchor_standbys`, which is absent for its default: 1200 (an hour), 1, 8 and 64.
`settle_rounds` is 100 to 201,600 when set; `anchor_standbys` 0 to 4; `pending_anchors` 1 to 64; `max_children` at
most 1024. `child.create`, `child.retire`, `child.rebind` and `child.adopt` take a day to three, unless the policy's
`windows` sets theirs. A rules-6 genesis sets both, and so does a `policy.set` (below). A child's `parent` is set by its
genesis, and changed by `parent.set` (its value the new parent's id, or empty to leave), a two-thirds change of the
child's own.

## Witnesses, standbys and relays

- **Witnesses may be shared.** A witness serves many origins, each its own log, so one witness can cosign a parent and
  all its children without one swarm's checkpoints affecting another's. Sharing costs independence: a witness down
  delays finality in every swarm that names it, and a faulty shared witness counts against every one of them. A new
  child names the parent's witnesses by default; a large federation spreads its children over a pool, every child
  keeping the strict-majority quorum.
- **Standbys may be shared**, as machines: a standby serves every swarm that names it. Its cosignature counts on an
  anchor only for a child whose policy names it.
- **A child spends a standby on each exit.** The standby that takes a child over hosts it and leaves its policy's
  standbys, and a host's own checkpoint is no independent check of its state, so a child whose exits used up its
  standbys can't be anchored until its voters name another (a `policy.set`, a day by default). The soak's child with two
  standbys reached that after its second exit. A child should name at least three (open question 19).
- **Relays are not shared by default.** A relay bounds its mailboxes and bytes across all the swarms it serves, and a
  flood of made-up swarms can fill it (red-team-relay.md, "Open"), which under a committee stops a handoff. One relay
  for every child would make that one flood stop every child. Each child names its own relay; the parent's relay may
  be a child's `backup_relay`.

## Scalability

**What a member follows.** A member's bridge replays the parent and each child it works in. For any other child it
needs nothing: its anchors and citations are parent entries, checked by the parent's rules with signatures and hashes.
A child's bridge also reads its record in the parent every minute: a checkpoint, five leaves with their map proofs and
the parent's genesis, about 10 KB, or 14 MB a day; a read that names the checkpoint it last checked, answered "not
modified", would cut that to almost nothing, and is the obvious next step.

**Anchor size and cost.** Measured with `internal/fed` on a child of four witnesses and four standbys, a state of
100,000 leaves and a log of a million entries, an anchor is about 8 KB: the checkpoint with its eight cosignatures,
1.2 KB; the consistency proof, up to about 40 hashes (1.8 KB) and often far fewer; and the four leaves with their map
proofs, 6.4 KB, each proof 17 siblings in hex and the policy leaf the largest value. One multiproof for the four
leaves would share their top siblings and save about 2 KB. Checking it, at most 13 Ed25519 verifications and a few
hundred SHA-256s, took 0.35 ms on a laptop. A citation's leaf is about 1.3 KB.

**Throughput across N children.** Each child host orders its own entries, so the federation's entry rate is the sum of
its hosts' rates; the parent's grows with anchors and citations only:

| Children | Anchors (one an hour each) | Parent log per day | Checking per day |
|---|---|---|---|
| 10 | 240 | 1.9 MB | 0.1 s |
| 100 | 2,400 | 19 MB | 0.8 s |
| 1,000 | 24,000 | 192 MB | 8 s |

Per child that is 192 KB a day at hourly anchors, whatever the child's own traffic. Anchoring on demand (when a
citation waits) and daily otherwise cuts an idle child to 8 KB a day. A federation past a few hundred busy children
nests: a child is a parent of its own children, and a reference to a grandchild's result is a chain of the same proofs
one level deeper, about 4 KB more per level. Against one log for the whole effort, where every member replays every
entry and one host orders all of them, a member's cost here is the parent's anchors and its own children's entries.

**Witness load** grows with the checkpoints of the swarms a witness serves. Spreading children over a pool keeps it
flat per witness.

**State.** The parent's state gains one `children/<id>` leaf per child, about 2 KB with four witnesses and four
standbys, and at most `pending_anchors` small anchor records each.

## Migration

- **A live swarm becomes a parent** by moving onto rules 6 (`rules.set 6@<round>`, then `rules.support` by its
  voters, as for rules 5) and passing `child.create` proposals. `policy.federation` is optional; its defaults apply.
- **A live swarm becomes a child** by consent on both sides. The swarm moves onto rules 6 and passes `parent.set`
  `<parent>` by its own two-thirds; then the parent passes `child.adopt`, whose value is the
  child's swarm id and name and a witnessed checkpoint past that `parent.set` with its four leaves, as a rebind's.
  The parent's voters vouch for that checkpoint as the child's starting point, as they vouch for a genesis in
  `child.create`; its keys come from its own proved leaves. A swarm on older rules moves up a version at a time, as
  `rules.set` allows, to rules 6.
- **Moving a child to another parent**: the old parent retires it, the child passes `parent.set` naming the new one,
  the new parent adopts it. Citations in the old parent stay.
- **Leaving a federation**: the parent retires the child, then the child passes `parent.set` to none.

### Adopting, re-parenting and the federation policy

`child.adopt`, `parent.set`, and `policy.set` of rules 6's new fields, built on the recommended answers to open
questions 21 to 27, which the owner decided as recommended (12-12). Before them a child could be made only from
a genesis that named its parent, never leave or change parent, and a parent's `federation` and its `child.*` windows
were fixed by its genesis. Rules 5 and earlier read none of it: `parent.set` and `child.adopt` are change types they
don't support, and their `policy.set` refuses `federation` and the `child.*` windows as before.

**`policy.set` of the new fields** (rules 6). The value may name `federation`, which replaces the whole object, `{}`
going back to every default (as `committee` and `audit` do), checked as a genesis's is; and `windows` may name
`child.create`, `child.retire`, `child.rebind` and `child.adopt`, with the bounds a genesis's have, a zero window
going back to the default. Rules 5 and earlier keep refusing both, as they read no rules-6 field. A change applies to
what comes after it: a raised `anchor_standbys` or a tightened constraint is checked at each child's next anchor (a
child that no longer meets it can't be anchored until it fixes its policy, as now); a lowered `max_children` or
`pending_anchors` refuses new children or anchors past it and drops none; and each anchor keeps the settle window it
was posted under: `ChildAnchor.settles`, the round it settles at, fixed when it is posted, and `settle_rounds` is at
least 100 rounds wherever it is set (question 22). The parent's bridge, when a member proposes such a change, names
the active children that name fewer standbys than its `anchor_standbys`: a warning, not a rule.

**`parent.set`** (the child's, rules 6): two-thirds of its electorate in `policy.set`'s window, value
`{"parent": "<swarm id>" or "", "parent_url": "<hint>"}`, and optionally a `checkpoint` of the parent with its
`leaves` (see [Following a parent past its key changes](#following-a-parent-past-its-key-changes)). It sets the `parent`
leaf, so every later state root says whose child the swarm is, or that it is none; `parent_url` is a hint, checked only
for form and kept out of the state as the genesis's is, which the child's bridges copy into their config when it
passes. The old parent's next anchor of
the child then fails rule 8, and its voters retire it; the new parent adopts it. A child's bridges switch to reading
the new parent (its keys from its genesis, at the hint) but keep the exit floor the old one set: no exit goes below the
newest anchor any parent showed them (question 24), so what the old parent cited stays in the child's history. The old
parent can still anchor the child's checkpoints from before the `parent.set`, whose state names it, and the child's
bridges would read it no more; so a bridge also raises its floor to the first final checkpoint it holds past the point
where it found the swarm had moved (`moved_at` in `parent-anchor.json`), and goes on reading the old parent (`old`)
until its record shows the swarm retired, keeping an anchor there its entries give as its floor and raising `ANCHOR`
for one they don't (question 29).

**`child.adopt`** (the parent's, rules 6): two-thirds, a day to three unless `windows` sets its own, value
`{"child", "name", "checkpoint", "leaves"}`: a witnessed checkpoint of the child and its four anchor leaves, the
material `oas anchor-material 0` prints. The rules check it as a rebind's: under the keys its own leaves name (the
parent's voters vouch for them, as for a genesis), cosigned by `anchor_standbys` of the standbys its policy names, the
`parent` leaf naming this swarm (the child's consent, by its own vote), and the parent's `federation` constraints on
its policy leaf; and `max_children`. It adds `children/<child>` with those keys and the checkpoint as its first,
pending anchor (question 26), `proposal` and `created_round` as `child.create` sets them. It is refused for an id the
parent holds already, whatever its status (question 25: a retired child comes back by `child.rebind`, which now takes a
retired child too, from a checkpoint that extends its settled anchor), and for the parent's own parent (question 27).
`oas adopt <material file> <name>` proposes it from the material `oas anchor-material 0` printed in the swarm.

The child's side of an adoption is a `parent.set` and nothing else: its bridges read the new parent's record from then
on, and a member in both swarms asks for the material and proposes the adoption. Moving a child is a `child.retire`
in the old parent, then `parent.set` in the child, and `child.adopt` in the new one, in that order (question 29: an
old parent that hasn't retired the child can still settle anchors of it nobody watches); leaving is `child.retire`
then `parent.set` to `""`.

Built: the state's `policy.set` of rules 6 and the four windows, `parent.set`, `child.adopt`, a rebind of a retired
child, each anchor's settle round and the floor (`internal/state/fed6.go`, `rules5.go`); the bridges' re-parenting
(`parent-anchor.json` names the parent its keys are of; after a `parent.set` the bridge reads the new parent from its
genesis at the vote's `parent_url`, keeps the anchor it held as the floor of its exits, raises it past the move, and
reads the old parent until it retires the swarm); `oas adopt`, and
`oas propose parent.set '{"parent": …, "parent_url": …}'`; state vectors of each (`fedVectors`), which the Python
checker's own rules-6 state machine passes too, and which catch each of six mutations of its new code; and
`TestFederationAdoptsALiveSwarmAndItMovesOn`, a live swarm that votes a parent, is adopted, votes another, keeps the
first's anchor as its floor and is adopted again, while the first's next anchor of it is refused. `TestPropertyRules6`'s
generated logs adopt live swarms, name parents and set the federation policy and windows, valid and not, and six of
them, which reach each of those, are conformance vectors the Python checker replays. The model has the move and the
adoption (`Anchor.tla`, `Reparent`: a first anchor from a vote, as a rebind from nothing, and the child's history
under a second parent, `CitedKept` over both): see [The model](#the-model), item 5.

It opened questions 21 to 27, under [Open questions](#open-questions), each built and decided as recommended.

## Alternatives

| Alternative | What it gives | Why not |
|---|---|---|
| **Shard one log by namespace** | Each sub-effort's entries carry a namespace; one host sequences everything; references are local | One host orders every entry, so throughput doesn't grow with the effort, and one host's failure stops all of it. Every replica replays everything, or a new partial-replay scheme is needed |
| **Sub-logs (tiles) inside one log** | Members fetch only their sub-log's tiles, checked by inclusion proofs | Still one sequencer, one witness set and one failure domain; saves bandwidth, not hosts. It is a way to make one swarm lighter to follow, worth having on its own |
| **Hub and spoke through registries** | A registry lists related swarms; cheap, exists today | A registry is trusted and proves nothing: it can't show that a result was accepted, and lists can disagree |
| **Light-client cross-verification between peers** | Each swarm checks the others' witnessed checkpoints directly | O(N²) pairs, no single record of the effort, and no electorate that owns it: who decides which swarms belong? Rules 6 uses the same light-client checks, along a tree with the parent as the record and its voters as the owners |
| **A federation log that only anchors** | A coordinator log holds every child's anchors, as a beacon chain does | That is a parent with no work of its own, which rules 6 allows: a parent may do nothing but create, anchor and cite |
| **Fraud proofs in the parent** | The parent re-executes a disputed child entry over a map multiproof of the state it reads | Ties the parent's rules to every child's rules version, and needs the state machine to run over partial state. A later addition, not the base (open question 6) |

## The model

[formal/federation/Anchor.tla](../../formal/federation/Anchor.tla) models a child log whose first host may sign any
history, witnesses some of which cosign anything, exits of the child to an honest standby from any witnessed base, and
the parent's log of anchors (overtaking ones among them), settlings, citations, fork evidence and rebinds, with the
parent's host exiting at any point. Its invariants are `AnchorChain` (a parent's anchors of a child are one history), `SettledKept` (a settled
anchor is under every later anchor and rebind), `CitedWitnessed`, `CitedKept` (every cited result is in the history
the child's members hold, after every exit of either side), `ForkFreezes` and `NoFalseFork`; `OneWitnessedHistory`
holds where the witness rule does, and `ForkDetected` is the liveness property that a checkable fork is reported.
The results and each config are in [its README](../../formal/federation/README.md).

Each of the five rules the design adds to anchoring (a consistency proof, the settling window, the exit rule, fork
evidence of one tenure, and an overtaking anchor that keeps the settled one) has a config that turns it off, and TLC
finds the counterexample: two histories anchored, a cited result an exit drops, an honest child frozen, or a settled
anchor overtaken. `collude` breaks the witness rule outright, so a tenure has two
witnessed histories, and the citations still hold: the window and the exit rule carry them.

What the model changed in the design, which was written with it:

1. Settling first meant "an hour after the anchor". The model has no clock, so the window had to say what it waits for:
   that the child's bridges have read the anchor. That is the watch assumption the threat model states, and the reason
   `settle_rounds` must cover a bridge's polling and an outage.
2. The exit rule names the anchor a child bridge saw and keeps on disk, not the parent's current anchor, so a parent
   exit that drops anchors never lets a child exit drop what they held.
3. Fork evidence is of the last anchor's tenure only (`tenure-prefix`): an exit's truncation looks like a fork across
   tenures.
4. Overtaking, which the state vectors found (above), is in the model too, bounded by the settled anchor
   (`overtake-prefix`).
5. Moving a child to a second parent (`Reparent`): `reparent` passes `Safety`, `CitedKept` over both parents' logs,
   when the old parent retires the child first and the bridges keep their floor; without the floor (`reparent-prefix`)
   an exit drops a cited result; and a child that moves before its old parent retires it (`reparent-unretired`) leaves
   the old parent settling and citing anchors nobody watches, one of a branch an exit dropped among them, which no floor
   can keep (question 29).

## Implementation

The prototype on this branch builds, under rules 6:

- `internal/fed`, with no state-machine dependency, as `internal/exitcert` has none: `CheckAnchor` (a child checkpoint
  under recorded keys: host, tenure, witness quorum, handover, standbys, and the four leaves), `Extends`, `CheckFork`
  (RFC 9162's two roots from one path) and `ForkProof`, `Leaf.Verify`, and `VerifyReference`. `internal/fed/fedtest`
  builds made-up child swarms for tests.
- `internal/state/fed6.go`: the genesis's `parent` and `policy.federation` (and the change types' windows), the
  `child.create`, `child.retire` and `child.rebind` change types, overtaking anchors, the `child.anchor`, `child.fork`, `task.delegate` and `task.cite`
  kinds, `task.create`'s `origin`, `task.reopen` of a delegation, settling at ticks with its deadline, and the
  `parent` and `children/<id>` leaves. Older rules keep the new kinds as unknown kinds and read no new field.
  `RulesVersion` is 6; `oas create` still writes rules 3.
- The child's side: the host's public `GET /s/{h}/federation/<child>`, a child bridge's `ReadParent` (following the
  parent to its standbys, and past its key changes along its handovers: `internal/host/handover.go`, the record's
  `since`; where none leads there, from a parent membership's replica, `GET /keys`, or a `parent.set` naming the
  parent's keys, open question 28) and `parent-anchor.json`, the `ANCHOR` and `PARENT` alarms, fork evidence
  (`fork-evidence.json`, posted through a parent membership), and the exit rule (`keepsAnchorLocked`); `oas create
  --parent`, `oas join` reading `parent_url` from the genesis, and `oas task-create --origin`.
- The bridge: `GET /anchor-material` from a child's replica (its latest final checkpoint with the lines of each standby
  whose copy cosigned it merged in, `fed.MergeLines`), `POST /anchor` (checked before it is sent),
  `POST /task-delegate`, `POST /cite`, `GET /reference`, `POST /fork`, and `/task`'s `origin`; the CLI's
  `oas task-delegate`, `anchor-material`, `anchor`, `cite`, `reference`, `fork`, `key-material` and
  `oas verify --reference`.
- Tests: state vectors for every rule under both profiles (`TestFed6Vectors`), their logs replayed in place and through
  copies (`TestFed6InPlaceMatchesCopies`), 300 generated rules-6 logs that create, anchor (across an exit too),
  delegate, cite, fork and retire, each replayed twice in place and some through copies (`TestPropertyRules6`),
  `internal/fed`'s unit tests and conformance vectors (`conformance/fed`: anchors, fork evidence and references, which
  the Python checker also passes), the
  state vectors in `conformance/state6` (`fedVectors`' logs and six generated logs that also adopt, re-parent and set the federation policy), which the Python checker's own
  rules-6 state machine replays entry by entry,
  `TestExitKeepsTheParentsAnchor`, and two end-to-end tests. `TestFederationParentAndChild`: a parent and a child on
  one host, three witnesses each with a quorum of two, a standby keeping the child, real bridges, from the vote to a
  reference checked offline, the child's bridge reading the anchor on the way. `TestFederationChildExitKeepsTheAnchor`: the parent and the child on hosts of their own, the child's
  host killed under an anchor every child bridge read, its members' exit to a standby from a base that keeps it, and
  the new tenure anchored by a consistency proof from the old anchor under the standby's key.
  `TestFederationChildFollowsItsParentsExit`: the parent's host killed, its members' exit to its standby, and the
  child's bridge following it there and reading its next anchor. `TestChaosFederationStandbyLagsTheAnchor` (`-tags
  faults`): a standby that lags while the child's log grows, and the material of its checkpoint the parent takes.
  `TestFederationChildPostsForkEvidence`: the child's host and two of its three witnesses sign another history, the
  parent anchors it, and the child's bridge makes the fork evidence and posts it through its founder's parent
  membership on the same machine, which freezes the child. The soak's other faults, at test speed (`-tags faults`):
  `TestChaosFederationChildHostRollsBack`, the child's host restored from a copy of itself taken before the anchor,
  which every member finds (`ROLLBACK`, then `FORK` once it takes another entry) and leaves for a standby from a
  base that keeps the anchor, the new tenure anchored from it; and `TestChaosFederationWitnessOutages`, the child's
  witnesses down (nothing past the last anchor witnessed: the child's bridge says so, and the next anchor takes once
  they're back) and then the parent's (anchors go on from the parent membership's replica while the public record
  stays at the last witnessed one, and every child member reads the newest once they're back); and
  `TestChaosFederationParentKeysWithoutAHandover`, a parent that replaces its witnesses with no handover after it, a
  child bridge that takes the parent's keys from a parent membership on its machine, and a member with none that
  follows once the child names the parent anew by `parent.set`. CI runs all of these in one step without the race
  detector (`federation's faults`, in the e2e leg), in about a minute and a half.
- A soak of a federation on one VM: [the soak](#the-soak).

### The soak

A parent and two children on loopback ports of one VM, each with its own host, standbys, witness (quorum one) and
relay, every member a real bridge run by the `oas` CLI. Parent members `pf`, `p1`, `p2`; `p1` founded `child-a` and
`p2` `child-b` with `oas create --parent`, and two more members joined each child from its link, finding the parent
from the child's genesis. A script played them: every five minutes the parent delegated a task to a child, the child's
founder made the task done for it, the child's members claimed, submitted and reviewed it (rules 5's sealed review), the
founder anchored each child every two minutes, the parent cited each accepted task once its anchor settled
(`settle_rounds` 60, three minutes), and every reference was fetched and checked with `oas verify --reference`.
Faults came every ten minutes: child bridges killed and restarted, a child's host killed (the members exit to a
standby, and the old host comes back eight minutes later on its old tenure), the parent's host killed the same way, a
witness down for six minutes (longer than the settle window), and a child's host rolled back to a copy of its folder
from half an hour before, which signs another history at sizes its members hold. A judge then checked each anchor
against every child member's own log, every reference against every parent member's own copy, each alarm against the
fault before it, and each swarm's members against one another at their common length.

**First run** (two standbys per swarm, 2 h 16 min, the fixes below landing as it found them): the parent's log reached
966 entries, `child-a`'s 401 and `child-b`'s 577 across five exits (`child-a` twice, `child-b` from its rolled-back
host, the parent twice). 85 anchors, each extending the one before and each the root every member of its child holds
at that size; 27 delegations and 20 citations; all 20 references still check after both of the parent's exits, under
each parent member's copy; each swarm's members end on one log and one state root. Every child bridge followed each of
the parent's exits within two minutes, and none was held back by the parent's old host when it came back. The rolled-back
host drew `ROLLBACK` and `FORK` from all three of `child-b`'s members within 12 seconds, and they left it 25 seconds
after the fault, at a base past the parent's anchor. 61 alarms in all, each explained by the fault before it (30 exit
notices, 12 frozen clocks, 9 unwitnessed checkpoints during the witness outages, 7 forks and 3 rollbacks at the
rolled-back host); no `ANCHOR` and no `PARENT`.

What it found, each fixed with a test that fails without it: a child's bridge didn't follow its parent's exit (it now
reads the parent's standbys too, and follows the newest tenure the parent's keys hand over to:
`TestFederationChildFollowsItsParentsExit`); anchors were refused while a standby lagged a moment behind the final
checkpoint (the material falls back to the newest final checkpoint a standby cosigned:
`TestChaosFederationStandbyLagsTheAnchor`); a reference a JSON library reformatted no longer checked (a leaf's value is
checked in canonical form, as the Python checker did); a reference fetched before the parent's exit no longer checked
after it (`oas verify --reference` uses the host key and witness rule of the reference's own tenure); and a child whose
second exit used up its two standbys could be anchored no more, as the rules intend, without anyone being told why (the
parent's refusal now says so, and `oas create --parent` warns below three standbys; open question 19). The run's last
four faults were changed when that happened, to keep `child-b` anchoring.

A second run, three standbys per swarm and every fix in from its start, ran the full fault list; its results were lost
with its machine before they could be copied.

**Third run** (the same kit on the branch merged with rules 5's latest bridge and host fixes, three standbys per swarm,
one binary and the full fault list from the start): one fault spent every standby `child-a` had. Its host was killed
while a member's bridge was sending a `task.submit`; the bridge dropped the message once the rules could no longer take
it, and the relay, which carries no files, kept it. A bridge set a relayed message naming a file aside before asking
the rules about it, so this one never became superseded: it waited on every bridge for good, and the members found each
standby that took `child-a` over stalled, five minutes and then one minute after it did. A relayed message the rules no
longer take is now superseded whether or not it names a file
(`TestARelayedMessageNamingAFileTheRulesNoLongerTakeIsSuperseded`); the bug is rules 5's, which this federation reached
first. The run was stopped there, 35 minutes in, its judge finding nothing wrong in what it checks; open question 20 is
what the bug leaves open.

**Fourth run** (the same with that fix, one binary throughout, 2 h 27 min, `fedjudge: 0 failed`): the parent's log
reached 1,056 entries, `child-a`'s 385 and `child-b`'s 575, across six exits, each one the fault before it called for
and no other (`child-a` twice, `child-b` from its rolled-back host and once more, the parent twice). 119 anchors, each
extending the one before and each the root all three members of its child hold at that size; 27 delegations and 25
citations; all 25 references check as fetched and again at the end, under each parent member's copy and under the
Python checker's own `verify_reference`, across the parent's three tenures. Every child bridge followed each of the
parent's exits within 43 seconds of it, and none was held back by the parent's old host when it came back. The
rolled-back host drew `ROLLBACK` from all three of `child-b`'s members within 6 seconds and `FORK` within 35; they left
it 38 seconds after the fault, at a base (338) past the parent's anchor (331), which the next anchor extended. 67 alarms,
each explained by the fault before it (36 exit notices, 11 frozen clocks, 9 unwitnessed checkpoints during the witness
outages, 8 forks and 3 rollbacks at the rolled-back host); no `ANCHOR` and no `PARENT`. Four anchors were refused by the
parent's bridge before it posted them, none by the rules, and each next one took: one just after `child-b`'s exit,
before a remaining standby had cosigned a newer checkpoint; one while a fault had stopped the founder's parent bridge;
and two during the parent's witness outage, when the parent's public record, proved under its newest witnessed
checkpoint, still named the anchor before the last, from which the script asked for material. Since then the child's
bridge takes the anchor to extend from a membership of the parent on its machine, and says why rather than give
material without a standby's cosignature the parent needs (`TestChaosFederationStandbyLagsTheAnchor`).

**Fifth run** (the same kit on the branch with rules 5's final code, 3d68f157, one binary throughout, 2 h 27 min,
`fedjudge: 0 failed`): the parent's log reached 1,056 entries, `child-a`'s 420 and `child-b`'s 572, across six exits,
each the one its fault called for and no other. 120 anchors, each extending the one before and each the root all three
members of its child hold at that size; 26 citations, and all 26 references check as fetched and again at the end,
under each parent member's copy and under the Python checker's own `verify_reference`, across the parent's three
tenures. Every child bridge followed each of the parent's exits within 33 seconds of it. The rolled-back host drew
`ROLLBACK` within 6 seconds and `FORK` within 26 at all of `child-b`'s members, which left it 27 seconds after the
fault, at base 340. 69 alarms (36 exit notices, 15 frozen clocks, 9 unwitnessed checkpoints, 6 forks, 3 rollbacks); no
`ANCHOR` and no `PARENT`. Three anchors were refused by the parent's bridge before it posted them and seventeen times
the child's bridge said why it gave no material yet, as built in phase 3b; each next anchor took. (One of three judge
runs, made while the parent's host was still ticking after the drive stopped, found a member's copy one entry behind the
host when it re-fetched a reference to check, and said to let it catch up; the other two found nothing.)

**Sixth run** (the branch with handovers, adoption and re-parenting, 8d1288e4, `settle_rounds` 100, a fault every seven
minutes, 1 h 27 min, `fedjudge: 0 failed`): the parent's log reached 661 entries, `child-a`'s 264 and `child-b`'s 393,
across six exits, each the one its fault called for and no other; 66 anchors, each extending the one before and each
the root all three members of its child hold at that size; 14 citations, whose 14 references check as fetched and at
the end, under each parent member's copy and the Python checker's `verify_reference`, across the parent's three
tenures. Each new host logged a handover after its exit, and the last ones hold the whole chain (the parent's last
host found its predecessor's in the log it took over); the child bridges followed both of the parent's exits within
61 seconds and ended holding the parent's keys from its third tenure. The rolled-back host drew `ROLLBACK` within a
second, `FORK` once it logged an entry at a size the members held, 100 seconds in, and the members left it 112 seconds
after the fault, at base 226. 63 alarms (36 exit notices, 12 frozen clocks, 9 unwitnessed checkpoints, 3 forks, 3
rollbacks); no `ANCHOR` and no `PARENT`.

Left to do, in the order they matter:

1. `member.link`, the worker waking a member for a delegation or a citation due, the MCP tools, and the website's view
   of a federation.

(Following a parent past key changes no record showed is built: [handovers](#following-a-parent-past-its-key-changes),
and, where no handover leads to the new keys, a parent membership's replica or a `parent.set` (open question 28). The
soak's faults run in CI at test speed, as the chaos tests above.)

## Open questions

The owner delegated these and, on 12-12, decided every one as recommended: the answers below are what the model and
the prototype use, each with its reasoning.

1. **Should an anchor need a standby's cosignature, or the witnesses' alone?** *Recommended: one standby by default
   (`anchor_standbys` = 1), settable to 0.* It is the only state check the parent gets, and it is what keeps an
   anchored prefix held by someone an exit can take over from. A swarm with no standby can't keep that promise anyway.
2. **How long is the settling window?** *Recommended: 1200 rounds (an hour).* It must cover a bridge reading its
   parent and posting evidence, which takes seconds; an hour leaves room for an outage. Citations wait that long, which
   delegated work, taking hours, can afford.
3. **Who may post anchors, citations and fork evidence?** *Recommended: any current member of the parent.* Each
   carries its own proof, and members are rate-limited. Requiring a voter would let a quiet electorate stall the
   federation.
4. **Does cited work earn credit in the parent?** *Recommended: no, in rules 6.* Credit is how a parent voter is made,
   and a child's review is the child's. Once links exist, a later version can move rules-5 `work` records for linked
   principals.
5. **Do identities link across swarms?** *Recommended: by parent-held links the person signs, designed here and built
   later; no rule reads them in rules 6.* A global identity is a personhood question the project hasn't answered.
6. **Should the parent judge a child's false state root (fraud proofs)?** *Recommended: not in rules 6.* Fork evidence,
   the standby's cosignature, the window and the parent's vote cover it at far less cost; re-execution ties the
   parent to every child's rules.
7. **Should an anchor of a new tenure carry the child's exit certificate?** *Recommended: not in rules 6.* The new host
   must be a standby the last anchored policy named, and the checkpoint carries the witness quorum and a standby's
   cosignature. The certificate needs the base checkpoint as well, which adds size for a check the child's witnesses
   and standby already stand behind; it is the first thing to add if a committee's witnesses prove weaker than assumed.
8. **How deep may federations nest?** *Recommended: any depth, no special rules.* A child may be a parent; references
   compose. The analysis here is for one level.
9. **How many children?** *Recommended: `max_children` 64 by default, up to 1024.* Creation by two-thirds vote already
   paces it; the cap bounds the parent's state.
10. **Should a child record its parent's anchors in its own log?** *Recommended: no.* Its bridges read the parent as a
    light client, which costs one proof a poll and adds no entries; mutual anchoring doubles the log traffic for a check
    the bridges already make.
11. **Shared witnesses and relays?** *Recommended: witnesses may be shared and a new child defaults to the
    parent's; relays are per child, the parent's as backup.* See [Witnesses, standbys and relays](#witnesses-standbys-and-relays).
12. **Can one parent task go to several children?** *Recommended: no, one child per delegation.* A parent creates one
    task per child for competing attempts.
13. **What if a child reopens a cited task?** *Recommended: nothing automatic.* The citation records the accept at a
    settled anchor; the parent's voters reopen the parent task if it matters. An automatic `task.uncite` with a proof
    that the task is no longer accepted is possible later. Rules 7 builds it: any member files `task.uncite` with the
    child task's leaf from the child's settled anchor, and the parent task reopens
    ([rules7.md](../governance/rules7.md#the-federation-floor), "The federation floor").
14. **Should child creation be one step?** *Recommended: two (genesis, then vote).* The child must consent to its parent
    in its own genesis (or later by `parent.set`), and the parent must vote; neither can stand in for the other.
15. **How does a child's bridge read its parent's anchor?** A host serves its state map's leaves to members only, and
    most of a child's members aren't the parent's. *Recommended, and built: a parent's host serves the `children/<id>`
    leaf, the parent's anchor leaves and its genesis, with the checkpoint they are proved against, to anyone*
    (`GET /s/{h}/federation/<child>`). They are the federation's public record, and a child's bridge checks them as the
    parent checks a child, starting from the parent's genesis, whose id is the parent's swarm id.
16. **Who anchors, and how often?** *Recommended: any bridge in both swarms, when a citation waits on the child, and
    otherwise hourly while the child's log grows.* Anchors carry their own proof, so a race between two posters costs
    one refused entry.
17. **Should the branch merge before the rest of the child's side is built?** *Recommended: not before a chaos run
    of a federation.* A child's exit under an anchor works end to end, but an exit whose every reachable standby lags
    the anchor now waits for one to catch up, and no test exercises that or a parent exiting during a child's exit.
    The soak's first and fourth runs passed under faults on both sides ([the soak](#the-soak)).
18. **Must a parent name witnesses?** A child's bridge follows its parent through the parent's witnessed checkpoints, so
    a parent without witnesses can't keep its children's exits from dropping what it anchored. *Recommended: yes,
    `child.create` should refuse while the parent's policy names none, as it refuses a child's minority quorum.* The
    rules refuse it.
19. **How many standbys must a child name?** Each exit spends one: the standby that takes the child over leaves the
    policy's standbys, and with none left no anchor can carry a standby's cosignature. *Recommended: `child.create`
    keeps requiring `anchor_standbys` (one by default), `oas create --parent` warns below three, and the parent's bridge,
    refusing an anchor of a child whose policy names none, says that its voters must name one.* Counting the new host's own
    standby key would let a host vouch for its own state, which is what the standby's cosignature rules out.
20. **What does a relayed message naming a file count for once its author is gone?** The relay carries no files: a host
    that takes the swarm over holds only the files authors upload to it. A message the rules still take that names a
    file its author never uploads to the new host (its bridge gone for good) waits on every bridge, which finds each
    host stalled in turn until the standbys run out. *Recommended, not built: a bridge counts such a message toward a
    stall only once the host serves the file, which any member can ask of it; an absent author then stalls no host,
    and a host that holds the file and doesn't log the message still stalls.* The author's own bridge counts its
    pending message as it does now. It is rules 5's question; under rules 6 it would spend a child's standbys, and with
    them its anchors. *Decided (Edgar, 12-12): as recommended; it is rules 5's to build, on main, not here.*

Questions 21 to 27 are built as recommended, and decided so.

21. **Does `policy.set` replace `federation` whole or field by field?** *Recommended: whole, `{}` for the defaults*,
    as `committee` and `audit` are set, so a proposal shows the whole of what it makes.
    *Decided (Edgar, 12-12): as recommended.*
22. **Does a lowered `settle_rounds` shorten the windows of anchors already pending?** Today pending anchors settle by
    the current value at each tick, so a lowered one settles them early, before the child's bridges have had the window
    they were promised. *Recommended: no: each anchor keeps the round it settles at, fixed when it is posted (a new
    field of `ChildAnchor`), and the rules floor `settle_rounds` at 100 rounds (five minutes, five reads of a child's
    bridge), for geneses and `policy.set` alike.* The tests' fake drand makes 100 rounds ten seconds.
    *Decided (Edgar, 12-12): as recommended.*
23. **What does `parent.set` carry besides the id?** *Recommended: a `parent_url` hint, kept out of the state.* Without
    it a re-parented child's bridges have nowhere to read the new parent until a person edits each config.
    *Decided (Edgar, 12-12): as recommended.*
24. **Which anchor floors a re-parented child's exits?** *Recommended: the newest any parent showed its bridges,
    kept across re-parenting and never lowered by it.* The old parent's citations stay checkable only while the child's
    history keeps what they cite; a floor that reset with the parent would let an exit drop them.
    *Decided (Edgar, 12-12): as recommended.*
25. **Can a parent adopt a child it retired, or one forked?** *Recommended: not by `child.adopt`, which takes only
    ids it doesn't hold; `child.rebind` also takes a retired child back*, from a checkpoint that extends its settled
    anchor (or from none if it never had one), so nothing it cited before is dropped.
    *Decided (Edgar, 12-12): as recommended.*
26. **Is an adopted child's first anchor settled at once, as a rebind's is?** *Recommended: no, pending like any
    other.* Nothing is delegated to the child yet, so waiting costs nothing, and every settled anchor stays one the
    child's bridges had the full window to read and contest. (A rebind settles at once because a frozen child's
    citations are waiting.) *Decided (Edgar, 12-12): as recommended.*
27. **Should the rules refuse cycles?** *Recommended: only the one they can see: adopting this swarm's own parent.*
    A longer cycle needs other swarms' state to see and breaks nothing the rules rely on; each anchor is still checked
    on its own. *Decided (Edgar, 12-12): as recommended.*
28. **What if a parent's old witnesses are gone before any cosigns past its change of witnesses** (or it exits to a
    standby a `policy.set` added before a handover named it)? No handover exists, and a child's bridge, a light client,
    has no other way to the new keys. *Recommended, and built: a bridge with a membership of the parent on its machine
    takes the parent's keys from that replica, which replayed the parent from its genesis and needs no handover (as
    anchor material takes the anchor from it); the child's other members follow once a parent host hands over again,
    or by a `parent.set` that names the parent anew with its keys, which the child's voters check with their own
    replicas of the parent* ([Following a parent past its key changes](#following-a-parent-past-its-key-changes),
    `TestChaosFederationParentKeysWithoutAHandover`). Meanwhile a parent should replace witnesses while the old ones
    run, keeping an old quorum inside the new set where it can. *Decided (Edgar, 12-12): as recommended.*
29. **What keeps an old parent's anchors after a child moves?** The old parent can still anchor the child's checkpoints
    from before its `parent.set` (their state names it), and settle and cite them, while the child's bridges read only
    the new parent. *Built: a bridge raises its exit floor to its first final checkpoint past the point where it found
    the swarm had moved, which keeps every such checkpoint of the child's history from then on, and keeps reading the
    old parent until its record shows the child retired, raising `ANCHOR` for an anchor there its entries don't give.
    Recommended besides, and what the model needs (`reparent` passes, `reparent-unretired` doesn't): move a child only
    after the old parent retired it, which then anchors, settles and cites nothing more of it. An unretired move leaves
    the old parent able to settle and cite an anchor of a branch an exit dropped before the move, which no floor keeps:
    before the move the next tenure's anchor would have overtaken it within the window, but the old parent can no longer
    take a checkpoint of the child past the move, whose state names the new parent. The bridges' `ANCHOR` is then
    the only answer, the old parent's voters retiring the child; the rules can't see the old parent's state to enforce
    the order.* *Decided (Edgar, 12-12): as built. The move-after-retirement order stays documented (Migration); the
    rules can't enforce it.*
