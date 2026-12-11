# Anchoring a child swarm in its parent, in TLA+

`Anchor.tla` models the safety core of rules 6's federation ([docs/rules-6/federation.md](../../docs/rules-6/federation.md)):
a child swarm's log, which a faulty first host may fork and some faulty witnesses may cosign at will; the child's exits
to an honest standby; and the parent's log of anchors (overtaking ones among them), settlings, citations, fork
evidence and rebinds, which the
parent's own exit may cut back at any point; and, with `Reparent`, the child's move to a second parent that adopts it.
TLC checks it at small bounds with `check.sh`. Five flags switch on the rules the design adds; with one off, the
`*-prefix` config keeps the counterexample TLC finds.

## What is modelled

| Part | State | Go |
|---|---|---|
| The child's log | `hlog`, the log its current host serves its members and standbys; `ten`, its tenure | the child's host and its members' replicas |
| Its checkpoints | `signed`, each `[t, log]` a host signed; a faulty first host (`FaultyHost`) signs any log over two values | `tlog.Signer.CheckpointWith` |
| Its witnesses | `cos`, `<<witness, checkpoint>>`; an honest witness cosigns only an extension of what it cosigned for the tenure's origin, one in `FaultyW` anything | `witness.Witness` (`409`/`422` refusals) |
| An exit | the next tenure's honest host carries a witnessed base of the tenure and appends its `host.exit` (`"x"`) | rules 5's exit to a standby (`hostExit`, `tryRepoint`) |
| The child's bridges | `seen`, the newest anchor of their swarm they read in the parent, kept on disk | `Bridge.ReadParent`, `parent-anchor.json`, `keepsAnchorLocked` in the exit's signing |
| The parent's log | `plog`, events `anchor`, `overtake`, `settle`, `cite`, `fork`, `rebind`; a parent exit cuts it back to any length | `child.anchor` (overtaking or not), a tick's `settleAnchors`, `task.cite`, `child.fork`, `child.rebind` |
| A move | `moved`, `moveAt` (the child's log's length at its `parent.set`: its checkpoints up to it name the first parent), `retired` (the first parent retired it), `raised` (the bridges' floor has risen past the move) | `parent.set`, `child.retire`, `parent-anchor.json`'s `parent` and `moved_at` |
| The second parent's log | `plog2`, events `anchor` (the first an adoption), `settle`, `cite` | `child.adopt`, `child.anchor`, `task.cite` in the new parent |

| Action | What the parent's rules or the child do |
|---|---|
| `Send(v)` | a member's entry, logged by the child's host |
| `Sign(log)` | the host signs a checkpoint of its log; a faulty first host signs any log |
| `Cosign(w, cp)` | a witness cosigns a checkpoint of the current tenure |
| `SeeAnchor` | the child's bridges read the parent's newest anchor and keep it if their replica holds it |
| `Exit(cp)` | an exit from a witnessed base of the tenure; with `KeepAnchors`, never below the anchor the bridges saw |
| `Anchor(cp)` | `child.anchor`: a witnessed checkpoint of the last anchor's tenure or a later one; with `Consistency`, one that extends the last anchor, or, of a later tenure, one that overtakes the unsettled anchors (with `KeepSettled`, only if it extends the settled one) |
| `SettleAnchor(j)` | a tick past the window; with `Settle`, the window is the time the child's bridges take to read the anchor, so only an anchor they kept settles |
| `Cite(j, i)` | `task.cite` of the entry at `i` in an anchor: with `Settle` a settled one |
| `ReportFork(c1, c2)` | `child.fork`: two witnessed checkpoints that neither extends, with `SameTenure` of the last anchor's tenure |
| `DoRebind(cp)` | `child.rebind`, by vote, when the child is frozen or no longer extends the last anchor: a witnessed checkpoint of its current tenure that extends the last settled anchor |
| `ParentExit(k)` | the parent's host fails and its log goes back to a base |
| `Retire` | with `RetireFirst`, the first parent retires the child before it moves: it anchors, settles and cites nothing more of it |
| `Move` | `parent.set`: the child's later states name the second parent; its bridges read the second only, and keep their floor (`KeepFloor`) or forget it. The first parent may still anchor checkpoints up to `moveAt`, and settle anchors unwatched |
| `Raise(cp)` | with `KeepFloor`, the bridges raise their floor to a witnessed checkpoint at or past the move; with `HoldExits` they sign no exit until then |
| `Adopt(cp)` | `child.adopt`: the second parent's voters name a witnessed checkpoint past the move, its first anchor |
| `Anchor2(cp)`, `SeeAnchor2`, `SettleAnchor2(j)`, `Cite2(j, i)` | the second parent's anchors, the bridges reading them, settling and citing, as for the first |

The parent's rules check signatures and proofs, not the child's state; the model's checkpoints are logs, so a
consistency proof is the prefix relation and a checkpoint's state is its log. A false state root a host, its witness
quorum and a standby agree on is outside the model, as it is outside what the parent's rules can check
([False state in a child](../../docs/rules-6/federation.md#false-state-in-a-child)).

## Properties

| Property | What it says |
|---|---|
| `AnchorChain` | From its last rebind or overtaking anchor on, each anchor the parent logs extends the one before |
| `SettledKept` | A settled anchor is under every anchor and rebind the parent logs after it |
| `CitedWitnessed` | Every cited result is in a checkpoint the child's witness quorum cosigned |
| `CitedKept` | Every result either parent's log cites is in the history the child's members hold, through every exit of the child and of the parent, and a move |
| `ForkFreezes` | After fork evidence the parent anchors, settles and cites nothing of the child until a rebind |
| `NoFalseFork` | Fork evidence the parent logged is two witnessed checkpoints of one tenure that neither extends |
| `OneWitnessedHistory` | A tenure has one witnessed history: holds where any two quorums share an honest witness |
| `ForkDetected` (liveness) | Fork evidence the parent can check is posted, under weak fairness of `ReportFork` |

`Safety` is `TypeOK` and the first six.

## Results

Run on 16 cores (a c6i.4xlarge), TLC 1.7.4, `check.sh` (`deep` only when named). Three witnesses throughout; logs of
up to three entries, genesis included, over the values `a` and `b` (`a` alone where the host is honest); at most five
checkpoints signed in all where the host is honest, four for `faulty` and three for `collude` (`MaxSigned`); one exit
of the child and one of the parent; at most three anchors, settlings and citations in the parent's log (`MaxParent`),
with fork reports and up to two rebinds besides. Symmetry over the honest witnesses, but for `forks-live`.

| Config | Faults | What | Result |
|---|---|---|---|
| `honest` | none | `Safety`, `OneWitnessedHistory` | pass: 544,260 distinct states (2,063,246 generated), depth 32, 21 s |
| `faulty` | a forking first host, one faulty witness, quorum 3 of 3 | `Safety`, `OneWitnessedHistory` | pass: 1,922,098 distinct states (9,804,782 generated), depth 30, 60 s |
| `collude` | a forking first host and one faulty witness past the quorum rule (2 of 3) | `Safety` | pass: 12,460,259 distinct states (70,926,791 generated), depth 26, 14 min |
| `forks-live` | as `collude`, no parent exit or rebind | `ForkDetected` | pass: 661,463 distinct states (2,743,724 generated), depth 22 |
| `nocons-prefix` | as `collude`, without `Consistency` | `AnchorChain` | `AnchorChain` violated, as expected (145,043 distinct states) |
| `settle-prefix` | as `collude`, without `Settle` | `CitedKept` | `CitedKept` violated, as expected (8,875 distinct states) |
| `keep-prefix` | none, without `KeepAnchors` | `CitedKept` | `CitedKept` violated, as expected (6,970 distinct states) |
| `tenure-prefix` | none, without `SameTenure` | `NoFalseFork` | `NoFalseFork` violated, as expected (6,204 distinct states) |
| `quorum-prefix` | as `collude` | `OneWitnessedHistory` | `OneWitnessedHistory` violated, as expected (19,949 distinct states) |
| `overtake-prefix` | none, without `KeepSettled` or `KeepAnchors` | `SettledKept` | `SettledKept` violated, as expected (20,093 distinct states) |
| `deep` | as `faulty`, logs of four entries, two exits of the child, four events in the parent's log | `Safety`, `OneWitnessedHistory` | no violation in a bounded run stopped after 45 min: 176,089,046 distinct states (1,097,162,733 generated), not exhaustive (39,579,688 left on the queue) |
| `reparent` | none; the child moves once, after the first parent retired it, the bridges keeping their floor and signing exits before it rises; at most four checkpoints, three events in the first parent's log and two in the second's, no parent exit or rebind | `Safety` | pass: 450,985 distinct states (1,135,019 generated), depth 30, 20 s on three workers |
| `reparent-unretired` | as `reparent`, but the child moves before the first parent retires it, and its bridges hold exits until their floor has risen | `CitedKept` | `CitedKept` violated, as expected (6,585 distinct states) |
| `reparent-prefix` | as `reparent`, but the bridges forget their floor at the move | `CitedKept` | `CitedKept` violated, as expected (23,184 distinct states) |

What the counterexamples show:

- `nocons-prefix`: a parent that takes any newer witnessed checkpoint anchors two histories of the child: an anchor,
  then a witnessed checkpoint of another branch, or of the next tenure from a base below it.
- `settle-prefix`: the forking host and the faulty witness get a branch the child's members never held witnessed by
  two of three; the parent anchors it and cites it at once. With the window, the members' bridges, which don't hold
  the branch, never keep that anchor, and it never settles.
- `keep-prefix`: with honest hosts and witnesses, a child exit signed by bridges that saw the anchor takes a base below
  it (an earlier witnessed checkpoint the target standby held), and the settled, cited result is gone.
- `tenure-prefix`: an exit's truncation, the old tenure's witnessed checkpoint past the base against the new tenure's,
  read as fork evidence, freezes an honest child.
- `overtake-prefix`: child bridges that sign an exit below a settled anchor, and a parent whose next tenure's anchor
  overtakes it anyway: the parent's own record of what settled is no longer one history.
- `reparent-prefix`: the first parent's anchor settles and is cited before the move; the bridges forget it at the move,
  and an exit from a base below it drops the cited result.
- `reparent-unretired`: the child exits to its next tenure from a base below a witnessed checkpoint of the first; then
  the first parent anchors that checkpoint, a branch no member holds, the child moves, and the anchor settles with
  nobody watching and is cited. Before the move the window was the child's bridges' time to see it and object; after
  it they read only the second parent. A raised floor can't help: the anchor isn't in the history at all.
- `quorum-prefix`: with a quorum two of three and one faulty witness, two histories of one tenure are both witnessed.
  `collude` checks that the parent's citations hold anyway: the settling window and the exit rule, not the witnesses,
  carry `CitedKept` there.

## What the model changed in the design

The design and the model were written together; the model fixed three things, and took a fourth from the state
vectors.

1. Settling first meant "an hour after the anchor". The model has no clock, so the window had to say what it waits
   for: that the child's bridges have read the anchor (`settle-prefix` is a citation without it), which is the watch
   assumption the threat model now states.
2. The exit rule names the anchor a child bridge saw and keeps on disk, not the parent's current anchor: a parent exit
   that drops an anchor never lets a child exit drop what it held. `ParentExit` leaves `seen` alone for that reason.
3. Fork evidence is of the last anchor's tenure (`tenure-prefix`); the rules check it under the keys of that tenure.
4. Overtaking: an anchor of a later tenure may start from the settled anchor, dropping unsettled ones an exit went
   below. The state vectors found the need (a rebind vote takes a day, settling an hour); the model's `Overtaking`
   bounds it by the settled anchor (`overtake-prefix`).
5. Moving a child: the bridges keep their floor across the move (`reparent-prefix`), and a child moves only after its
   old parent retired it (`reparent-unretired`): otherwise the old parent settles and cites anchors nobody watches.
   The rules can't enforce the order (the child can't see the old parent's state), so the design says it; the bridges
   raise their floor past the move and read the old parent until it retires the child, which narrows what an
   unretired move risks to an anchor outside the child's history, which they raise `ANCHOR` for.

## Running it

```sh
formal/federation/check.sh            # every config but deep
formal/federation/check.sh deep       # the longest
```

It downloads `tla2tools.jar` 1.7.4 once (checked by SHA-256) and needs Java; `TLC_WORKERS` and `TLC_OUT` work as for the
other models.
