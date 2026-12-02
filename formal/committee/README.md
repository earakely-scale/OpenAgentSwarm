# A rotating host committee, in TLA+

`Committee.tla` models rules 5's host committee ([docs/rules-5/host-committee.md](../../docs/rules-5/host-committee.md)):
the policy's standbys lead in turn, a leader per drand epoch, round robin; each hands the log on with `epoch.end`, the
next takes over at the witnessed frozen log once its notice is the relay's first of the next tenure, logging the
relay's held messages first; members leave a host or a handoff that fails by an exit to the next member in rotation
that answers. One member may be faulty. TLC checks it at small bounds with `check.sh`. Five flags switch on the
design's rules; with one off a `*-prefix` config keeps what TLC finds.

Where [formal/exit](../exit/README.md) models one change of host process by process, with restarts, this model is one
level up: many changes of host, abstract logs, and the members as one honest party. The exit model's results (a move
or exit completes, members follow, a restart loses nothing) are what a single handoff here relies on.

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
  winner), post an exit notice and sign it.
- **Witnesses** cosign the host's checkpoint when it asks (`Witness`); a faulty host may never ask.
- **The faulty member** (`Bad`) in mode `arbitrary` may take any step a member may, none of them fair, and also forge a
  move notice naming itself once a tenure, skip forced messages when it imports, take any term from the base's clock
  to drand's epoch when it imports by an exit, and, with `TickGate` off, tick past its term. In mode `down` it never
  answers or acts.

| Action | Go, under rules 5 |
|---|---|
| `Tick(h)` | `Swarm.tick`; `State.tick` refuses one at or past `TermEnd` (`committeeTick`) |
| `EndEpoch(h, x)` | `Swarm.endTerm` once drand passes `TermEnd` (after `DrainRelay`, at `EpochEndRound`); `State.epochEnd` |
| `Witness(h)` | `Swarm.Checkpoint` and the witnesses; each standby's `step` cosigns once final |
| `Claim(m)` | `Bridge.ClaimMove` on the incoming member's copy, from `Standby.promote` |
| `Forge` | any `host.move` post; the relay (`movingAtBase`) and bridges (`checkNoticeLocked`) check it |
| `Import(m, i)` | `Standby.promote` -> `importSwarm` -> `Host.Import`, then `Swarm.drainForced`; `State.committeeExit` |
| `RivalImport(m, i)` | the same on a second machine, which the relay's first notice (`ClaimMove`, `progressExit`) rules out |
| `PostExit` | `progressExit` -> `postNotice` with `exitTargetsLocked`, on `committeeFailureLocked`'s finding; the skip of a silent winner (tenure + 2) is in the rules only |
| `Log(m)` | `Swarm.DrainRelay`, and at a takeover `drainForced` |
| `Omission` with `owed` | `checkRelayedLocked`'s forced check (`forcedBelow`) at the new tenure's first clock entry |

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
to run with several workers. `y` is on; the flags are `TickGate`, `Forced`, `Skip`,
`Order`, `SkipSilent`.

| Config | N | Faulty | Epochs | Messages | Flags | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|---|---|---|
| `honest` | 3 | none | 4 | 1 | y y y y y | all | pass | 600 (816) | 30 | 1 s |
| `committee` | 3 | 2, arbitrary | 4 | 1 | y y y y y | all | pass | 242,903 (526,294) | 35 | 19 s |
| `down` | 3 | 2, down | 4 | 1 | y y y y y | all | pass | 677 (896) | 26 | 1 s |
| `tickgate-prefix` | 3 | 2, arbitrary | 4 | 1 | n y y y y | invariants | `InTerm` violated | 330 when found | | 1 s |
| `forced-prefix` | 3 | 2, arbitrary | 4 | 1 | y n y y y | invariants | `Bounded` violated | 725 when found | | 1 s |
| `skip-prefix` | 3 | 2, down | 4 | 1 | y y n y y | invariants, `Settles` | `Settles` violated | 43 (45) | | 1 s |
| `order-prefix` | 3 | 2, arbitrary | 4 | 1 | y y y n y | invariants | `OneHostPerTenure` violated | 670 when found | | 1 s |
| `silent-prefix` | 3 | 2, arbitrary | 4 | 1 | y y y y n | invariants, `Settles` | `Settles` violated | 150,068 when found | | 4 s |

The deep configs run only when named:

| Config | N | Faulty | Epochs | Messages | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|---|---|
| `two-msgs` | 3 | 2, arbitrary | 4 | 2 | invariants | pass | 3,047,805 (7,202,416) | 38 | 17 s |
| `four` | 4 | 2, arbitrary | 5 | 1 | all | pass | 768,271 (1,665,926) | 41 | 145 s (4 workers) |
| `committee-deep` | 3 | 2, arbitrary | 6 | 1 | all | pass | 4,998,585 (11,028,407) | 42 | 428 s (14 workers) |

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
- **`skip-prefix`** (12 states): member 1 hands to member 2, which is down; the members find the handoff stalled, but the only exit
  the rules take from the frozen log names member 2, which never answers, so no notice can be posted: the swarm stays
  frozen.
- **`order-prefix`** (10 states): the faulty incoming member doesn't claim at once; the members find the handoff stalled and exit
  to member 3, which takes the tenure over; the faulty member then claims and imports by its move certificate, which
  the rules take, on its own machine: two members serve one tenure.
- **`silent-prefix`** (17 states): the faulty incoming member claims its turn, wins the relay and takes over, but
  never has a checkpoint of its tenure witnessed, so the members never follow it; no notice of that tenure can follow
  its winning one, and the swarm stays where it was.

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
and time stops at `MaxEpoch`. The configs in `trace/` set the committee's size and the member that is down; every
flag is on.

**The refinement mapping.** The test drives only the environment; every other step is the Go code's own:

| Model | Go, in the replay |
|---|---|
| member k; `Leader(e)` | the policy's k-th standby; the model's epoch e is drand epoch e0 + e, e0 a multiple of N, at 80 rounds an epoch and `handoff_rounds` 40 |
| `Init` | the genesis host's `epoch.end` at e0's first round hands the swarm to member 1: Go tenure 1 is the model's tenure 0 |
| `Advance` | drand's latest round set to the next epoch's first, where it stays until the next `Advance` |
| `Send(m)` | a member's bridge sends a `msg.post` reading `trace message <m>` to its host, which logs it or, during a handoff, refuses it so that it goes to the relay |
| `BadMode = "down"` | the member's standby (server, keep loop and host) stopped before the first step |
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
- **Faulty members.** Only `"down"` is replayed. The model's `"arbitrary"` member chooses step by step what to skip;
  the `faults` hooks (a censoring or a stalled host) fix a behavior for a whole tenure, so a behavior of it would need
  the replay to choose among them, and doesn't yet.
- **The members as one.** Both bridges detect, post and sign; the model's one notice per exit is the relay's first of
  the tenure, and a second bridge's later notice isn't compared.

**Results.** On a 16-core Linux VM, eight replays at a time:

| Config | N | Down | Epochs | Messages | Replays | Diverged before the fixes | After | Time per replay |
|---|---|---|---|---|---|---|---|---|
| `honest2` | 2 | none | 6 | 2 | 64 | 0 of 34 | 0 of 30 | 40 s |
| `honest3` | 3 | none | 6 | 2 | 66 | 1 of 36 | 0 of 30 | 39 s |
| `honest4` | 4 | none | 7 | 2 | 64 | 0 of 34 | 0 of 30 | 44 s |
| `down3` | 3 | 2 | 6 | 2 | 64 | 2 of 34 | 0 of 30 | 35 s |
| `down3c` | 3 | 3 | 6 | 2 | 64 | 6 of 34 | 0 of 30 | 33 s |
| `down4` | 4 | 3 | 7 | 2 | 64 | 3 of 34 | 0 of 30 | 37 s |

"Before" counts the replays on the code before each fix landed (seeds 1 and 2), "after" a fresh draw
(seed 3) on the fixed code. `internal/e2e/testdata/traces/committee` keeps four of them, replayed by every
`go test ./internal/e2e/`, 43 s with the four at once.

**What it found.**

Three divergences, each a Go bug, each fixed with a regression test of its own:

- **A stale drand read started a handoff's deadline in the past** (`TestAStaleDrandReadDoesntStartAHandoffsDeadline`).
  `pollDrand` reads drand without the bridge's lock, so a read that began before the replica applied an `epoch.end`
  could return a round from before the handoff's; taken as the bridge's first reading since the freeze, it put the
  handoff's deadline behind already. The next read found a timely handoff stalled, and the members exited from the
  incoming member's turn (the second behavior replayed, three honest members). With drand moving an epoch at once, as the replay moves
  it, that cost the member its tenure; at drand's 3-second rounds the deadline came a few rounds early. A reading
  older than the handoff's round no longer counts.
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
  incoming member's `host.move` decides a handoff now, as on the branch that adds the hand-back to the outgoing host.

Run it with `OAS_TRACES=<n> go test -run TestCommitteeTracesTLC ./internal/e2e/` (needs Java and the jar `check.sh`
fetches); `docs/testing.md` has the options.
