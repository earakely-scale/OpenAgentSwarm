# A rotating host committee, in TLA+

`Committee.tla` models rules 5's host committee ([docs/rules-5/host-committee.md](../../docs/rules-5/host-committee.md)):
the policy's standbys lead in turn, a leader per drand epoch, round robin; each hands the log on with `epoch.end`, the
next takes over at the witnessed frozen log once its notice is the relay's first of the next tenure, logging the
relay's held messages first; members leave a host or a handoff that fails by an exit to the next member in rotation
that answers. One member may be faulty. TLC checks it at small bounds with `check.sh`. Six flags switch on the
design's rules; with one off a `*-prefix` config keeps what TLC finds.

Where [formal/exit](../exit/README.md) models one change of host process by process, with restarts, this model is one
level up: many changes of host, abstract logs, and the members as one honest party. The exit model's results (a move
or exit completes, members follow, a restart loses nothing) are what a single handoff here relies on.
`LateWinner.tla` ([below](#one-handoff-with-the-members-apart-latewinnertla)) takes the one case where acting as one
hides something: a faulty winner that serves some members and not others. `CatchUp.tla`
([below](#a-replica-that-missed-several-tenures-catchuptla)) takes another: a replica that missed several tenures.

## What is modelled

- **Time.** `now` is drand's epoch, 0 to `MaxEpoch`, then `Late`, which stands for any time after: every deadline has
  passed by then, and no new term or message begins. The swarm's clock (`st.clock`) is the epoch of its last tick.
- **The state the rules hold** (`st`): the tenure, its host, the term's epoch (`State.Epoch`), the clock, the member
  `moving` names and `handoff.round`. `wst` is the same at the latest witnessed checkpoint, which every standby
  cosigns; `inlog` and `winlog` are the messages in the log there.
- **Messages.** Each is sent once and reaches the relay at `rcv[m]`; the rules take it only while the clock is at most
  an epoch past its receipt (a vote whose proposal then closes). Every message goes through the relay: a bridge relays
  what the host doesn't log in time and resends what an exit dropped, which the model folds into the one relayed copy.
- **The relay**: one sequence of notices, each a move's (`host.move`, the incoming member) or an exit's (a member's
  `host.failure`, with its signatures), with its base, the tenure it starts, its receipt epoch and the member it skips.
  The first valid notice of a tenure decides it, valid as a bridge and the relay check it against the base.
- **Members**, honest and acting as one: they find a failure (omission, stall, overstay, a stalled handoff, a silent
  winner: the incoming member whose `host.move` is the relay's first of the next tenure, and that hasn't served it
  witnessed by the epoch after the notice's receipt), post an exit notice and sign it.
- **Witnesses** cosign the host's checkpoint when it asks (`Witness`); a faulty host may never ask.
- **The faulty member** (`Bad`) in mode `arbitrary` may take any step a member may, none of them fair, and also forge a
  move notice naming itself once a tenure, skip forced messages when it imports, take any term from the base's clock
  to drand's epoch when it imports by an exit, and, with `TickGate` off, tick past its term. In mode `down` it never
  answers or acts. In mode `silent` it takes every honest step, timely and fair, but never takes over a tenure its own
  `host.move` won: every turn of its is a silent winner's. In mode `late` it does the same but may take that tenure
  over, unfairly, once the members have posted the exit that skips it, so the members can follow it before the skip
  lands.

| Action | Go, under rules 5 |
|---|---|
| `Tick(h)` | `Swarm.tick`; `State.tick` refuses one at or past `TermEnd` (`committeeTick`) |
| `EndEpoch(h, x)` | `Swarm.endTerm` once drand passes `TermEnd` (after `DrainRelay`, at `EpochEndRound`); `State.epochEnd` |
| `Witness(h)` | `Swarm.Checkpoint` and the witnesses; each standby's `step` cosigns once final |
| `Claim(m)` | `Bridge.ClaimMove` on the incoming member's copy, from `Standby.promote` |
| `Forge` | any `host.move` post; the relay (`movingAtBase`) and bridges (`checkNoticeLocked`) check it |
| `Import(m, i)` | `Standby.promote` -> `importSwarm` -> `Host.Import`, then `Swarm.drainForced`; `State.committeeExit` |
| `RivalImport(m, i)` | the same on a second machine, which the relay's first notice (`ClaimMove`, `progressExit`) rules out |
| `PostExit` | `progressExit` -> `postNotice` with `exitTargetsLocked`, on `committeeFailureLocked`'s finding; for a silent winner the notice starts tenure + 2 from the frozen log and its target is neither the host left nor the winner, which bridges sign and the relay decides as its `Skip`; under a frozen handoff, when no other member answers, the rotation wraps around to the host left (`Eligible`) |
| `Log(m)` | `Swarm.DrainRelay`, and at a takeover `drainForced` |
| `Omission` with `owed` | `checkForcedLocked`: the relay's held messages in its order right after the `host.exit`, a forced one missing at its turn omitted at that entry |

**Timeliness.** Honest members are timely: drand doesn't move to the next epoch while an honest member owes something
due within the epoch (log what the relay holds, hand off once its term ends, have its checkpoints witnessed, take over
once it is `moving`'s target or the relay's first notice names it). `handoff_rounds` and `stall_after` are shorter
than an epoch, so this is what the protocol assumes of an honest host. At `Late` time no longer moves, so a deadline
counts as passed there only for the faulty member (`Due`).

**Fairness.** Time, the members' exits and every honest member's step are weakly fair; the faulty member's are not.

## The flags

| Flag | On (the design) | Off |
|---|---|---|
| `TickGate` | the rules refuse a tick at or past the term's end | a faulty host ticks on |
| `Forced` | a takeover logs the relay's held messages before its first clock entry; bridges check the forced set | an honest new host may tick first (rules 4's `freshen`) |
| `Skip` | an exit from a stalled handoff may name another member | only the incoming member |
| `Order` | a member takes over only once its notice is the relay's first of its tenure | it takes over on its certificate alone |
| `SkipSilent` | an exit may skip the tenure of a winner that never served | no notice can follow a silent winner |
| `WrapHost` | `"on"`: during a handoff an exit may go back to the host it leaves, which bridges try last, only when no other member answers, and for a stalled handoff only once the incoming member has had its deadline since a witnessed checkpoint covered the frozen log (`wAt`) | `"off"`: never; `"early"`: as soon as the handoff is found stalled |

## Properties

Invariants:

- `OneHostPerTenure`: no two members ever take one tenure over, on any machine.
- `ScheduledLeader`: a handoff goes to the leader of the epoch its `epoch.end` names: one leader per epoch.
- `WitnessedHandoff`: a move notice that checks out names the member its witnessed base moves to; every takeover's base
  is a witnessed checkpoint by construction (`Claim` needs the frozen log witnessed, `PostExit` uses `wst`), so no
  fork is handed on.
- `InTerm`: the clock is always before the host's term's end: no host orders the clock past its epoch.
- `Bounded`: the clock never moves more than an epoch past a relayed message's receipt without it in the log: a
  relayed message is logged within two epochs.
- `TypeOK`.

Temporal:

- `Settles`: eventually the log is never frozen again and the members follow the host (its tenure is witnessed).
- `Delivered`: every message sent is eventually in a witnessed checkpoint of the tenure the members follow.

## Results

TLC 2.19 (TLA+ v1.7.4) on a 16-core Linux VM, 4 to 14 workers. The prefix configs' counts when found vary from run
to run with several workers. `y` is on; the flags are `TickGate`, `Forced`, `Skip`, `Order`, `SkipSilent` and
`WrapHost` (`y` for `"on"`, `n` for `"off"`, `e` for `"early"`).

| Config | N | Faulty | Epochs | Messages | Flags | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|---|---|---|
| `honest` | 3 | none | 4 | 1 | y y y y y y | all | pass | 600 (816) | 30 | 1 s |
| `committee` | 3 | 2, arbitrary | 4 | 1 | y y y y y y | all | pass | 175,092 (395,026) | 35 | 19 s |
| `down` | 3 | 2, down | 4 | 1 | y y y y y y | all | pass | 677 (956) | 26 | 1 s |
| `silent` | 3 | 2, silent | 4 | 1 | y y y y y y | all | pass | 845 (2,602) | 28 | 1 s |
| `late` | 3 | 2, late | 4 | 1 | y y y y y y | all | pass | 3,293 (12,339) | 30 | 2 s |
| `two-down` | 2 | 2, down | 4 | 1 | y y y y y y | all | pass | 519 (681) | 21 | 1 s |
| `two-silent` | 2 | 2, silent | 4 | 1 | y y y y y y | all | pass | 706 (1,882) | 23 | 1 s |
| `two-arbitrary` | 2 | 2, arbitrary | 4 | 1 | y y y y y y | all | pass | 236,398 (492,372) | 33 | 23 s |
| `silent-reach` | 3 | 2, silent | 4 | 1 | y y y y y y | `NoSkippedTenure` | violated: a tenure is skipped | 61 when found | | 1 s |
| `late-reach` | 3 | 2, late | 4 | 1 | y y y y y y | `NotFollowingLate` | violated: members follow a late winner | 126 when found | | 1 s |
| `tickgate-prefix` | 3 | 2, arbitrary | 4 | 1 | n y y y y y | invariants | `InTerm` violated | 243 when found | | 1 s |
| `forced-prefix` | 3 | 2, arbitrary | 4 | 1 | y n y y y y | invariants | `Bounded` violated | 548 when found | | 1 s |
| `skip-prefix` | 3 | 2, down | 4 | 1 | y y n y y y | invariants, `Settles` | `Settles` violated | 483 (609) | | 1 s |
| `order-prefix` | 3 | 2, arbitrary | 4 | 1 | y y y n y y | invariants | `OneHostPerTenure` violated | 483 when found | | 1 s |
| `silent-prefix` | 3 | 2, arbitrary | 4 | 1 | y y y y n y | invariants, `Settles` | `Settles` violated | 68,118 when found | | 4 s |
| `two-down-prefix` | 2 | 2, down | 4 | 1 | y y y y y n | invariants, `Settles` | `Settles` violated | 43 (45) | | 1 s |
| `two-early-prefix` | 2 | 2, arbitrary | 4 | 1 | y y y y y e | invariants | `Bounded` violated | 16,332 when found | | 2 s |

The deep configs run only when named:

| Config | N | Faulty | Epochs | Messages | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|---|---|
| `two-msgs` | 3 | 2, arbitrary | 4 | 2 | invariants | pass | 2,103,508 (5,124,004) | 38 | 26 s (4 workers) |
| `four` | 4 | 2, arbitrary | 5 | 1 | all | pass | 466,971 (1,064,024) | 41 | 48 s (4 workers) |
| `committee-deep` | 3 | 2, arbitrary | 6 | 1 | all | pass | 2,766,964 (6,372,494) | 42 | 301 s (4 workers) |

With two messages and six epochs TLC explored 22,229,060 distinct states (51,220,014 generated) without breaking an
invariant before its liveness check, over 66,746,058 states of the tableau, outlasted an hour; that config was cut to
one message. TLC 2.19 (TLA+ 1.7) reports a broken temporal property as "Temporal properties were violated" without
its name; each config that expects one checks `Settles` alone, and `check.sh` (`liveness_violated`, as
formal/exit's) takes that report as `Settles`'s.

## What TLC found

With every flag on, four counterexamples changed the design (its "What the model changed" lists them): a faulty skip
target ticking across a forced message, an honest late leader exited at once, the same for a late `epoch.end`, and a
faulty leader that never had a logged message witnessed. Each `*-prefix` config keeps what turning one rule off
brings back:

- **`tickgate-prefix`** (9 states): member 1 hands to member 2 (faulty), which takes over for epoch 1 and ticks at
  epoch 2, its term's end, which the rules would refuse: the clock outruns the term.
- **`forced-prefix`** (10 states): member 1 hands to member 2 (faulty) at epoch 1, and a message reaches the relay;
  member 2 never claims; at epoch 3 the members skip it to member 3, which takes over and, as rules 4's host does to a
  stale clock, ticks at drand's epoch before logging the relay's messages: the clock passes the message's window and
  it is lost.
- **`skip-prefix`** (12 states): member 1 hands to member 2, which is down; the members find the handoff stalled, but
  the only exit the rules take from the frozen log names member 2, which never answers, so no notice can be posted (the
  wrap back to member 1 is a skip too, which the rules without `Skip` refuse): the swarm stays frozen.
- **`order-prefix`** (10 states): the faulty incoming member doesn't claim at once; the members find the handoff stalled and exit
  to member 3, which takes the tenure over; the faulty member then claims and imports by its move certificate, which
  the rules take, on its own machine: two members serve one tenure.
- **`silent-prefix`** (17 states): the faulty incoming member claims its turn, wins the relay and takes over, but
  never has a checkpoint of its tenure witnessed, so the members never follow it; no notice of that tenure can follow
  its winning one, and the swarm stays where it was.

The `silent` and `late` modes show the skip itself, with the members' finding as the bridges make it (a silent winner is
the incoming member whose `host.move` won the relay, never an exit's target). In `silent` the faulty member claims every
turn and never serves: each of its tenures is skipped by an exit of tenure + 2 to the next member in rotation, and the
swarm settles with every message delivered. `silent-reach` breaks `NoSkippedTenure`, so a tenure nobody served is
reached (11 states: member 1 hands to member 2, which claims tenure 1 at epoch 1 and never serves it; epochs later the
members post the skip and member 3 takes tenure 2 over). In `late` the faulty member may also take its tenure over once
the skip is posted, and the members follow it there; they still end on the skip's target, since the skip is the relay's
first notice of tenure + 2 and its base, the frozen log the host before the winner signed, is valid whatever tenure they
follow (`Valid`), and no two members serve one tenure. `late-reach` breaks `NotFollowingLate`, so that case is reached
(11 states: member 2 claims tenure 1 at epoch 1, the members post the skip at epoch 2, member 2 then takes tenure 1 over
and has it witnessed, and the members follow it while the skip waits).

**Two members.** With N = 2 a handoff that stalls leaves no member but the incoming one and the host it leaves, so
without `WrapHost` no exit can be posted: `two-down-prefix` (43 states) has member 1 hand to member 2, which is down,
at epoch 1, the members find the handoff stalled, and the swarm stays frozen for good, as the live run did. With it the
exit goes back to member 1, which takes the frozen log over under the next tenure, and `two-down`, `two-silent` (a
winner that never serves, skipped back to the host it leaves) and `two-arbitrary` (a member that does anything) settle
with every message delivered and every invariant kept. The wrap waits: for a stalled handoff it names the host left
only once the incoming member has had its deadline since a witnessed checkpoint covered the frozen log. Without that
wait (`"early"`), `two-early-prefix` finds a faulty host take the log back: member 1 hands to member 2 (faulty) at
epoch 1 and a message reaches the relay; member 2 takes tenure 1 over leaving the message out, logs `epoch.end` for
member 1 at once and has it witnessed only at epoch 3, past the deadline counted from the `epoch.end`; the members find
the honest member 1 stalled, the only member left in rotation is member 2, the exit goes back to it, and it ticks past
the message's window (`Bounded`). So bridges measure the wrap's deadline from the first final checkpoint that covers
the `epoch.end` (the incoming member can claim only then), not from the `epoch.end` itself, and sign an exit back to
the host only then (`backToHostLocked`); for the skip of a silent winner, whose own notice shows it silent, the wrap
needs no wait.

## What is not modelled

- Processes, restarts and the steps of one handoff (fetching, cosigning, importing, re-pointing): the exit model covers
  those for one change of host.
- Byzantine members or principals: the members are honest and act as one; an exit gets its signatures whenever they
  find a failure. A fork is reduced to "one witnessed history": witnesses are honest, so only one checkpoint per origin
  and size can count.
- Rounds within an epoch: deadlines (`handoff_rounds`, `stall_after`, `RelayGrace`) are shorter than an epoch, folded
  into timeliness. A message received during the epoch of a handoff counts as forced.
- Policy changes: the committee, its order and `epoch_rounds` are fixed.
- More than one faulty member, a relay that lies, a relay that drops posts, a member that loses messages.
- Members that part over a late winner: here the members either all follow a winner that served late or all skip it.
  `LateWinner.tla`, below, models them apart for one handoff.
- A replica that lags the others by several tenures, as a member's bridge that slept or a restarted standby's copy
  does: here every member follows each tenure as it begins. `Committee.tla` doesn't cover it, and neither does
  `LateWinner.tla`, whose parties miss one handoff at most. `CatchUp.tla`, below, models one replica catching up.

## One handoff with the members apart: LateWinner.tla

Host A froze tenure t's log (base F) for W, whose `host.move` is the relay's first notice of t+1. W is faulty: it may
take t+1 over, serve any members and standby copies it likes and not the rest, hand on to `Succ` at its term's end,
post notices of its own at bases in its log, or never serve. The members (three, honest; two make an exit's
certificate) and the copies of A and C each hold F, or W's log once W serves them; the relay holds what the posts it
keeps prove. Everyone else is honest and fair.

- A member W didn't serve finds it silent and posts the skip, an exit of t+2 from F to C. A member W serves that finds
  it failed (it overstays) or its handoff stalled posts an exit of t+2 from W's log, to a member whose copy holds it.
  `Succ`'s copy, holding W's frozen log, posts its `host.move`.
- A party decides t+2 by the relay's first notice of t+2 that it can check and that is valid: the skip, at F, anyone
  can (one that followed W by the previous host's signature on F); a notice at a base in W's log only a party holding
  that log. A member signs the exit it decided, once, on its own finding. A target takes t+2 over by the notice its
  copy decided, a move or an exit with its certificate, and a party follows it once it serves by that notice.
- The relay decides each notice as it arrives, as `Relay.decide` does, and a post that proves W's log (any of W's,
  `Succ`'s or a follower's at a base in W's log) moves it onto that log first, as a proof of the decided tenure does.

Three rules, each a constant, keep the parties together; each `split-*-prefix` config turns one off:

| Constant | The design | Off |
|---|---|---|
| `Evidence` | `"others"`: a party without W's log stops at a notice of t+2 at a base in W's log that W didn't post (a standby's `host.move` by its key, a member's `host.failure`), and posts and signs no skip after it | `"none"`: it passes over such a notice to the skip; `"any"`: it stops at W's own too |
| `CatchUp` | a party stopped so fetches W's log, up to the notice's base, from the copy of the notice's target, which holds it, and decides from there | it waits until W serves it |
| `FallBack` | a member W serves that finds it failed posts the skip when no standby's copy holds W's log for an exit from it | it posts nothing |

| Config | `Succ` | Evidence, CatchUp, FallBack | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|
| `split` | A | others y y | `OneTakeover`, `Agree`, `RelayAgrees`, `Settles` | pass | 48,349 (299,906) | 21 | 11 s |
| `split-succ-c` | C | others y y | the same | pass | 48,349 (299,906) | 21 | 11 s |
| `split-none-prefix` | A | none y y | `OneTakeover` | `OneTakeover` violated | 13,689 when found | | 1 s |
| `split-any-prefix` | A | any y y | invariants, `Settles` | `Settles` violated | 14,272 when found | | 4 s |
| `split-fetch-prefix` | A | others n y | invariants, `Settles` | `Settles` violated | 17,429 when found | | 4 s |
| `split-fallback-prefix` | A | others y n | invariants, `Settles` | `Settles` violated | 17,102 when found | | 4 s |

TLC 2.19 on the same VM, 16 workers. `OneTakeover`: t+2 is taken over once. `Agree`: every party that follows t+2
follows the same notice's tenure; `RelayAgrees`: the relay too. `Settles`: every member and the relay end on t+2.

What each prefix finds:

- **`split-none-prefix`** (10 states): W takes t+1 over, ends its term and serves only A's copy, which posts its
  `host.move` of t+2. The members, holding only F, pass over it, post the skip and sign it; C's copy, holding only F,
  takes the skip as the first notice of t+2 and C takes t+2 over by its certificate, while A's copy takes its own
  move as the first and A takes t+2 over too: two hosts of one tenure, the members and the relay on different ones.
- **`split-any-prefix`** (9 states): W posts a notice of t+2 at a base in its log naming itself, which no one can
  take, then serves one member and the copies. The members it didn't serve stop at that notice, can't fetch W's log
  from its target, W itself, and never sign the skip, while the member W serves exits to C alone: a faulty winner
  holds the swarm, which is what the skip is for.
- **`split-fetch-prefix`** (9 states): W serves one member and the copies; that member finds it overstaying and posts
  an exit of t+2 from W's log. The others stop at it and, without fetching W's log, wait for W, which never serves
  them; the exit never gets their signatures.
- **`split-fallback-prefix`** (7 states): W serves every member but no standby's copy, and ends its term: the members
  find the handoff stalled, but no standby holds a base in W's log for an exit (or `Succ`'s move), and they post
  nothing, though the skip from F is a notice the rules take.

So bridges need all three, beyond checking a skip's base note against the previous host's key: a bridge that didn't
follow the winner treats a notice of t+2 at a base in the winner's log, posted by anyone but the winner, as the first
notice of t+2 (it posts and signs no skip after it) and fetches the winner's log from that notice's target, as it
fetches up to a base past its replica for a notice of t+1; and a bridge that follows the winner posts the skip when no
standby's copy holds a base in the winner's log. With them, `split` and `split-succ-c` pass with every order of
notices, every subset W serves, and W handing on to A or to C.

What it leaves out: faulty members. W colluding with a member that posts a `host.failure` at a base in W's log, from a
copy no one can fetch, stops the members W didn't serve as `split-any-prefix`'s notice does; a bridge could refuse to
stop at a notice whose target can't serve that log, but whether a copy answers isn't a fact every bridge sees alike.

| Action | Go, under rules 5 |
|---|---|
| `PostSkip(m)` | `progressExit` -> `postNotice` on the silent-winner finding (`committeeFailureLocked`), and, with `FallBack`, on a follower's finding when no standby answers with a base in the winner's log |
| `PostSucc` | `Bridge.ClaimMove` on `Succ`'s copy |
| `PostExit(m)` | `postNotice` on a follower's finding (`committeeFailureLocked`, `failureLocked`) |
| `Sign(m)` | `progressExit`'s signature on the first notice that checks out |
| `Arrive(n)` | `Relay.Submit`: the proof's `keep` (moving onto the decided tenure's log), then `decide`, and the skip's decision |
| `Import(c)` | `Standby.promote` on the target's copy |
| `Fetch(x)` | `fetchCarried` from the notice's target, as for a notice of t+1 past the replica |

## A replica that missed several tenures: CatchUp.tla

A live soak found a replica stuck behind tenures it missed: following tenure t+1 needs its target to serve the swarm
with the `host.exit` at the base, and a committee member stops serving once it hands the swarm on, so a replica that
missed two tenures or more (a member's bridge asleep across epochs, a restarted standby's copy) waited until that member
happened to host again. `CatchUp.tla` has the relay decide tenures 1 to 3 in order, to members a, b and c; each serves
the swarm only while it is the current host, and b answers nothing at all once its turn is over. Every member's host
or copy holds the decided log, but a, which is faulty: it serves a rival log from tenure 2 on, a `host.exit` of tenure
2 to itself that the rules take but the relay didn't decide (as a member that imports on its certificate alone would,
`order-prefix`'s case). A replica L wakes at tenure 0, whose host never hosts again, while the swarm is at tenure 2 and
moves on to 3, and steps as the bridge does:

- `Repoint`: the next tenure's decided target serves the swarm, the current host; L follows it and its log (`tryRepoint`).
- `Carry(s)`: the target doesn't serve, or L can't reach it once (`Blips`); L takes the `host.exit` at the base from
  any member s that answers, only if it is the decided statement (`Match`), goes back to the base and pauses fetching
  from hosts (`carryTenure`, `exitFor`, `carryCap`).
- `Fetch(s)`: the next decided notice names a base past L's replica; L fetches up to it, from that notice's target or,
  with `FetchAny`, from any member, and keeps it only if it matches the notice's witnessed base note: never from a
  rival log (`fetchCarried`).
- `Follow`: L catches up from the host its config names once that host serves the swarm (`catchUp`); with `Unpause`
  off, only while it isn't paused.

`Agree`: L only ever follows the decided host of a tenure. `Caught`: L ends following the current tenure, live.

| Config | CarryOn, Match, FetchAny, Unpause | Checks | Result | Distinct states (generated) | Time |
|---|---|---|---|---|---|
| `catchup` | y y y y | `Agree`, `Caught` | pass | 15 (71) | 1 s |
| `catchup-old-prefix` | n y y y | `Agree`, `Caught` | `Caught` violated | 4 (13) | 1 s |
| `catchup-match-prefix` | y n y y | `Agree` | `Agree` violated | 14 (51) | 1 s |
| `catchup-fetch-prefix` | y y n y | `Agree`, `Caught` | `Caught` violated | 15 (52) | 1 s |
| `catchup-pause-prefix` | y y y n | `Agree`, `Caught` | `Caught` violated | 15 (67) | 1 s |

`Blips` is on in every config. TLC 2.19 on a 16-core VM, 4 workers.

- **`catchup-old-prefix`** (3 states), the bug as the soak found it: L fetches tenure 0 up to tenure 1's base, but
  tenure 1's host, a, no longer serves, and L waits for it for good.
- **`catchup-match-prefix`** (6 states): L carries tenure 1 from any member, fetches up to tenure 2's base, then takes
  a's rival `host.exit` of tenure 2, which the rules accept: it follows a host the relay never decided. Matching the
  carried entry against the relay's decided statement is what keeps a carried tenure the swarm's.
- **`catchup-fetch-prefix`** (4 states): L carries tenure 1, then the swarm moves to tenure 3; L needs tenure 1's entries
  up to tenure 2's base, asks only that notice's target, b, which stopped answering when its turn ended, and waits for
  good, though c's copy holds them.
- **`catchup-pause-prefix`** (7 states): L reaches tenure 2, the swarm moves to 3, and L fails to reach c once and
  carries tenure 3's `host.exit` from another member. It now follows tenure 3, the current one, with fetching from
  hosts paused until it repoints; but no later notice comes to repoint it, and c, which serves, is never read again.

For the Go, `catchup` passes only with all four: the carry, the match, fetching from any member and an unpause.
`carryTenure` and `exitFor` are the first two. The model found the last two missing from the first fix: `fetchCarried`
asked only the notice's target (its host, then its copy), which a member killed after its turn can't answer, and
`carryCap` was cleared only by a repoint, which a replica that carried the current tenure never gets. `fetchCarried`
now tries every committee member's host and copy, as `carryTenure` does, and `catchUp` lifts the pause once the host
the config names serves the carried `host.exit` (`servesCarried`).

| Action | Go, under rules 5 |
|---|---|
| `Repoint` | `tryRepoint`: the decided target serves the swarm with the `host.exit` at the base |
| `Carry(s)` | `tryRepoint` -> `carryTenure`, `exitFor`; `carryCap` pauses `catchUp`; `relayLoop` takes up to `maxCarrySteps` steps a pass |
| `Fetch(s)` | `progressExit`'s notice past the replica -> `fetchCarried`, checked by `checkNoticeLocked` against the base note |
| `Follow` | `catchUp` from the host the config names |

The restarted standby's own host is the other half of the fix and isn't modelled: under `Config.HoldLoaded` it holds
the swarm it served (`Host.Held`), logging nothing, until its copy has read the relay (`Bridge.RelayChecked`); then
`Standby.promote` retires the tenure if the copy holds an exit certificate of a later tenure to another member, and
otherwise releases it (`Host.Release`), so it logs no `epoch.end` on a log every member left.

## Running

```sh
formal/committee/check.sh                                 # every config but the deep ones, seconds
formal/committee/check.sh two-msgs committee-deep four    # the deep ones
```

It needs Java (checked with OpenJDK 21) and curl. It uses tla2tools.jar from TLA+ v1.7.4
(`https://github.com/tlaplus/tlaplus/releases/download/v1.7.4/tla2tools.jar`), the last full release, whose SHA-256 is
`936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`. v1.8.0 is a pre-release whose jar GitHub replaces
with each build (it was replaced on 2026-12-01), so a digest of it doesn't stay pinned. The script downloads the jar to
`TLA2TOOLS` (default `~/.cache/tlaplus/v1.7.4/tla2tools.jar`) if it is missing and refuses one whose digest differs.
Each config must pass, or fail with the error the script names; `TLC_OUT` keeps TLC's logs and traces.

## Trace validation

`check.sh` checks the design; trace validation checks the Go code against it. `CommitteeTrace.tla` takes
`Committee.tla`'s behaviors as the Go code runs them, TLC's simulator writes random ones, and
`internal/e2e/committee_trace_test.go` replays each on a genesis host, the committee's standbys (each a copy bridge, a
keep loop and an embedded host), a relay and two members' bridges, in one process, with drand under the test's
control.

**Behaviors.** TLC 1.7.4 has no JSON output for traces; `-simulate file=<prefix>,num=<n>` writes each behavior it
draws as a module of states, which the test reads (`internal/e2e/tlatrace_test.go`). `CommitteeTrace.tla` adds a
history variable, `step`, that names the action leading to each state and its arguments, and one restriction: the
environment's steps, drand's next epoch and a member's message, come only once the model is quiet, with no honest step
but a tick and no exit enabled. The Go members act at once, so a behavior in which drand moves on while an honest
member could still act, which the model allows within an epoch, has nothing to replay it with. A tick stays optional,
and time stops at `MaxEpoch`. The configs in `trace/` set the committee's size (at most four, as a policy names at most
four standbys) and the member that is down or silent; every flag is on, and `WrapHost` is `"on"`.

**The refinement mapping.** The test drives only the environment; every other step is the Go code's own:

| Model | Go, in the replay |
|---|---|
| member k; `Leader(e)` | the policy's k-th standby; the model's epoch e is drand epoch e0 + e, e0 a multiple of N, at 80 rounds an epoch and `handoff_rounds` 40 |
| `Init` | the genesis host's `epoch.end` at e0's first round hands the swarm to member 1: Go tenure 1 is the model's tenure 0 |
| `Advance` | drand's latest round set to the next epoch's first, where it stays until the next `Advance` |
| `Send(m)` | a member's bridge sends a `msg.post` reading `trace message <m>` to its host, which logs it or, during a handoff, refuses it so that it goes to the relay |
| `BadMode = "down"` | the member's standby (server, keep loop and host) stopped before the first step |
| `BadMode = "silent"` | the member's standby with the `faults` build's `Silent` on: it claims its turn and never takes it over |
| `Log`, `Tick`, `EndEpoch`, `Witness`, `Claim`, `Import`, `PostExit` | not driven: `Swarm.DrainRelay`, `tick`, `endTerm`, the standbys' cosigning, `ClaimMove`, `promote` and `progressExit` on their own |

After each environment step the test waits, up to 45 s, for the Go side to show the state the model is quiet in next,
then holds 1.5 s and checks again, so that a Go side that goes past the model's state is caught too:

| Model, at a quiet state | Go |
|---|---|
| `st.tenure`, `st.host`, `st.term` | the founder's replica: `Tenure` less 1, the standby holding `HostKey`, `EpochOf(TermRound)` less e0 |
| `st.frozen`, `st.ho` | the standby `Moving` names and `EpochOf(Handoff.Round)` less e0 |
| `wst.host`, `wst.tenure`: whom the members follow | the host in each bridge's swarm URL and its replica's tenure |
| `inlog` | the `trace message` posts in the log |
| `st.host` serves | the standbys whose report says they host the swarm (a stopped one's isn't read) |
| the first valid notice of each tenure so far (`First`) | the relay's first `host.move` or `host.failure` naming that tenure, its kind and target |

What doesn't map one to one:

- **The clock.** A Go host ticks only with something to tick for, and the model's ticks are optional, so the clock
  isn't compared; the test checks only that it stays before the term's end, as `InTerm` says.
- **Time within an epoch.** drand stays at an epoch's first round until the next `Advance`, so a deadline of
  `handoff_rounds` after a round in epoch x passes exactly when the model's `Due(x)` does, at x + 1. `stall_after`,
  measured in wall time, keeps its ten-minute default and never passes: with honest and stopped members only, no host
  that serves leaves a message unlogged. A replay can't scale it to an epoch: a bridge counts a stall from the final
  checkpoint's last growth, not from the message's own wait, so in a swarm quiet for longer than `stall_after` a
  message relayed once counts as a stall at once, where the model gives the host until the next epoch.
- **Faulty members.** `"down"` and `"silent"` are replayed. A `"late"` winner takes its tenure over or not as the
  order of two takeovers falls, which a replay would have to force on the Go side; the `"arbitrary"` member chooses
  step by step what to skip, while the `faults` hooks (a censoring or a stalled host) fix a behavior for a whole
  tenure, and a censor is found by `stall_after` here and by the epoch in the model.
- **The members as one.** Both bridges detect, post and sign; the model's one notice per exit is the relay's first of
  the tenure, and a second bridge's later notice isn't compared.
- **An exit's signatures.** `PostExit` posts an exit and has it signed in one step; in the code each bridge signs a
  poll after the post, on its own finding. A late winner that takes its tenure over in between leaves the members
  nothing to sign for: the skip stays the first notice of the tenure after, unsigned, so the next handoff's
  `host.move` can't win it, and the members sign it at that handoff's deadline, an epoch later, when the skip's target
  takes the tenure over from the frozen log, passing the late tenure over (in 2 of 6 `late3` behaviors when the replay
  woke the winner as soon as the skip was posted). The model has the same outcome at once. The replay wakes a late
  winner once the members signed the skip, as the model's step has it; `LateWinner.tla` covers the outcome with the
  members apart.

**Results.** On a 16-core Linux VM, eight replays at a time:

| Config | N | Faulty member | Epochs | Messages | Diverged before the fixes | After | Time per replay |
|---|---|---|---|---|---|---|---|
| `honest2` | 2 | none | 6 | 2 | 0 of 34 | 0 of 75 | 40 s |
| `down2` | 2 | 2, down | 6 | 2 | 3 of 3 | 0 of 69 | 25 s |
| `silent2` | 2 | 2, silent | 6 | 2 | | 0 of 26 | 30 s |
| `honest3` | 3 | none | 6 | 2 | 1 of 36 | 0 of 75 | 39 s |
| `down3` | 3 | 2, down | 6 | 2 | 2 of 34 | 0 of 75 | 35 s |
| `down3c` | 3 | 3, down | 6 | 2 | 6 of 34 | 0 of 75 | 33 s |
| `silent3` | 3 | 2, silent | 6 | 2 | | 0 of 68 | 34 s |
| `late3` | 3 | 2, late | 6 | 2 | 2 of 6 (the replay's mapping) | 0 of 32 | 36 s |
| `honest4` | 4 | none | 7 | 2 | 0 of 34 | 0 of 75 | 44 s |
| `down4` | 4 | 3, down | 7 | 2 | 3 of 34 | 0 of 75 | 37 s |
| `silent4` | 4 | 3, silent | 7 | 2 | | 0 of 68 | 38 s |

That is 928 replays. "Before" counts the replays on the code before each fix landed (seeds 1 and 2; `down2` on the
committee gaps' branch before the hand-back fix), "after" fresh draws (seeds 3 to 9) on the fixed code, the last 220
of them with every config at once. `internal/e2e/testdata/traces/committee` keeps five of them, replayed by every
`go test ./internal/e2e/` in under a minute with the five at once.

**What it found.**

Six divergences, each a Go bug, each fixed with a regression test of its own:

- **A stale drand read started a handoff's deadline in the past** (`TestAStaleDrandReadDoesntStartAHandoffsDeadline`).
  `pollDrand` reads drand without the bridge's lock, so a read that began before the replica applied an `epoch.end`
  could return a round from before the handoff's; taken as the bridge's first reading since the freeze, it put the
  handoff's deadline behind already. The next read found a timely handoff stalled, and the members exited from the
  incoming member's turn (the second behavior replayed, three honest members). With drand moving an epoch at once, as
  the replay moves it, that cost the member its tenure; at drand's 3-second rounds the deadline came a few rounds early.
  A reading older than the handoff's round no longer counts. The round a frozen log was first final at, from which a
  two-member committee may hand the log back (`finalDrand`), took the same read, and has the same guard.
- **A message sent during a handoff never reached the relay** (`TestAMessageDuringAHandoffGoesToTheRelay`). A frozen
  log refuses every member's message, and a bridge relays only what its replica takes, so a message sent while a
  handoff stalled went back to its author. The model has it reach the relay, and the next host logs the relay's
  messages before its first tick: in the code a vote sent then lost its window at the new host's first tick unless
  its author sent it again first. Under rules 5 a replica now checks a message as it applies once the log moves on.
- **A bridge that met the members' exit before its own finding never signed it**
  (`TestAnExitNoticeKeepsAStalledHandoffFound`). The handoff finding asked for no notice of the next tenure, so it was
  gone once the relay's first notice was the members' own exit; a bridge signs only on its own finding, so one whose
  deadline passed a poll after another bridge posted, or whose first try to sign failed, never signed, and with both
  voters needed the log stayed frozen for the member that was down (10 of 90 behaviors with a member down). Only the
  incoming member's `host.move` decides a handoff now.
- **A hand-back kept the exit that made it** (`TestATenureTakenOverEndsItsExit`). A bridge dropped an exit's
  certificate, its notice and its `host.move` only when it moved the membership to the new host. A hand-back's new
  host is the one the membership follows, so the replica caught up with the new tenure on its own, and the kept
  certificate made the bridge pass over every later stalled handoff: a two-member committee whose other member was
  down froze at that member's second turn (every `down2` behavior with two hand-backs, on the branch that added
  them). The exit's state now goes with the tenure it was for.
- **A quiet swarm's host was found stalled at once** (`TestAStallCountsFromTheWait`,
  `TestChaosAMessageRelayedInAQuietSwarmIsNoStall`). Mapping `Stall`, which gives a host until the next epoch after a
  message reaches the relay, turned up that a bridge counted `stall_after` from the final checkpoint's last growth
  alone: in a swarm quiet for longer, one member's message that reached only the relay made every bridge find a stall
  at its next relay read, and with the chaos profile all four voters exited a host that would have logged the message
  2 s later. The limit now also counts from when the bridge first saw the message wait. The replay itself keeps
  `stall_after` out of reach (above), so a chaos test holds this one.

One more, outside the model and not fixed here: with `OAS_TRACE_LAG` set, a third member's bridge stops once it
follows the second tenure's host and starts again after the behavior. The model's members act as one and follow each
tenure at once, so it has no replica tenures behind; in the code such a bridge follows the hosts it knows of until one
has handed on and retired the swarm (404), and stops there. In all four `down3` replays, none of the twelve
`honest3`, `honest4` and `down2` ones, bob reached tenure 2 on member 3, the exit's target, which had handed the swarm
on and retired it, while the swarm was at tenure 4 on member 1. A standby's copy that sleeps through tenures is in the
same place.

Run it with `OAS_TRACES=<n> go test -run TestCommitteeTracesTLC ./internal/e2e/` (needs Java and the jar `check.sh`
fetches); `docs/testing.md` has the options.
