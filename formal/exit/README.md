# Exit, standby takeover and host move, in TLA+

`ExitTakeover.tla` models how a swarm leaves its host for a standby: by an exit from a failed host (notice,
signatures, certificate) or by a voted `host.move`, with every process able to restart at any point. TLC checks it at
small bounds with `check.sh`. It covers one change of host, tenure 0 to tenure 1. Three flags switch on the fixes to
what an earlier version of the model found (a move racing an exit, an exit whose base most replicas lack, a bridge
restarted after its host died); with them off it is the code before those fixes, and the `*-prefix` configs keep the
counterexamples.

## What is modelled

Processes and what survives a restart:

| Process | On disk (kept) | In memory (lost) |
|---|---|---|
| Old host | its log; whether it answers (`ok`, `censor`: faulty but answering, `down`) | |
| Member's bridge (a voter, one principal each) | the host its config names, its replica's length, `exit-signed.json` | its failure finding, the old host's checkpoint |
| Relay | notices in order (`host.failure`, and with `MoveNotice` the move's standby's `host.move`), `exit.sign` messages | |
| Standby's copy bridge | the host it follows, its entries | `exitCert`, its final checkpoint |
| Standby | `cosigned` (size), its host's swarm (the imported base), `promoted` | a running `promote` call |

Entries are named by position, and the old host never forks, so a log is its host and its length; the new host's log
is the old log through the base followed by its `host.exit`.

| Action | Go |
|---|---|
| `HostAppend` | `Swarm.appendLocked`, `Swarm.Tick` (a passed move freezes the log: `Tick`, `Finalize`, `State.Apply`) |
| `HostMove(s)` | `State.applyProposal` for `host.move`: `Moving` names `s` from that entry on |
| `HostFault`, `HostDown` | a host that omits, forks or logs what the rules refuse while answering, then one that stops |
| `Fetch(m)` | `Bridge.catchUp` and the checkpoint check (`b.cp`, `mCp`) |
| `Detect(m)` | `failureLocked` (omission, fork, fraud, or a stall timed from the bridge's start) |
| `PostNotice(m, s)` | `progressExit` -> `postNotice`: base = the checkpoint `s` cosigned, checked by `checkNoticeLocked` against this replica, which with `CopyServes` first fetches up to it from `s`'s copy if short; with `MoveNotice` a replica holding a passed move may post too, but an exit whose base includes the move only to the move's standby (`checkNoticeLocked`, as `State.hostExit`); before `MoveNotice` such a replica returned on `MoveCertificate` first; without `NoticeFromDisk` it needs `b.cp` |
| `RecordSig(m)`, `PostSig(m)` | `progressExit`'s signing: own finding, the first notice when it is an exit's, `ExitVoter`, `targetHolds`, once per tenure; `durable.WriteFile("exit-signed.json")` before `postToRelay`, and the `unposted` resend after a crash between them |
| `FetchCarried(m)` | `fetchCarried`: a replica short of the first notice's base fetches up to it from the target, from its host once it serves and, with `CopyServes`, from its cosigned copy (`/standby/v1/{swarm}/entries`) before |
| `RepointExit(m)`, `RepointMove(m)` | `tryRepoint` with the certificate `ExitQuorum` completes on the first notice, or with `MoveCertificate` (with `MoveNotice`, once the first notice is the move's); `truncate`, `WriteConfig`, removing `exit-signed.json` |
| `RestartMember(m)` | `bridge.Open` (`loadEntries`, `loadExitSigned`; `lastAdvance` restarts) |
| `CopyFetch(s)` | the copy's `Follow`, then `Standby.step`: cosign the final checkpoint once its entries are on disk (`SyncEntries`) |
| `CopyTally(s)`, `CopyFetchCarried(s)`, `CopyRepoint(s)` | `progressExit` on the copy: before `MoveNotice` `MoveCertificate` first, else the tally into `exitCert`; since, the first notice decides; `fetchCarried`; `tryRepoint`, which points the copy at the standby's own host when it is the target and drops `exitCert` |
| `PostMove(s)` | with `MoveNotice`, `promote` on the move's standby: once its cosigned copy covers the frozen log and it finds no move notice in the relay, it posts one (base the frozen log, signed with its key) |
| `Import(s)` | `Standby.keep` -> `promote` -> `importSwarm` -> `Host.Import`, with `State.hostExit` applied to the carried log (atomic: built in `.import-<handle>` and renamed); a move only once its notice is the tenure's first, with `MoveNotice` |
| `Finish(s)` | the rest of `promote`: files to the host, `promoted` written |
| `RestartStandby(s)` | `standby.Open` and `copyOf` from disk |

`PreFix` switches the standby to the keep loop before `fix(standby): a takeover stopped after its import finishes
from the disk`: `promote` ran only while the copy's bridge held a certificate in memory (`ExitCertificate`, or
`MoveCertificate` with the bridge's in-memory `FinalCheckpoint` covering the frozen log), and a swarm already served
was finished only by such a pass. Since the fix `promote` checks `Host.Tenure` first and finishes a served swarm with
no certificate, and a move is taken over once `cosigned` on disk covers the frozen log.

The three later fixes, each a flag:

- `MoveNotice`: a passed move goes through the relay too. Its standby posts a `host.move` notice once its cosigned copy
  covers the frozen log, and everyone (members, every standby's copy, the standbys' `promote`) takes the tenure's first
  notice in the relay, an exit's or the move's, as the one that decides. A standby takes over by the move only if the
  first notice is its move notice; members follow whichever is first, a replica that holds the move entry included, and
  sign only an exit's. A replica that holds the move may post an exit notice too, though an exit whose base includes
  the move only to the move's standby, as the rules accept no other, so a move whose standby can't announce it still
  lets the members leave. Off, `progressExit` returns on `MoveCertificate` before it reads the relay, and `promote`
  takes a move over without the relay.
- `CopyServes`: a standby serves its cosigned copy's entries before it takes a swarm over, so `fetchCarried` reaches the
  first notice's base before the takeover the short replicas' signatures would make possible, and a replica short of
  every standby's cosigned checkpoint catches up from one before it posts a notice.
- `NoticeFromDisk`: `postNotice` no longer needs a checkpoint the bridge fetched from the host since it started (`b.cp`,
  `mCp`): the base is the standby's host-signed checkpoint, checked against the replica's entries on disk.

Fairness: every member, copy and standby step is weakly fair; the hosts' steps and restarts are not, and restarts
are bounded by `MaxRestarts`, so they are finitely many.

## What is not modelled

- Byzantine members, rival certificates, and members or principals with several agents: every member is an honest
  voter of its own principal, and the exit electorate is all of them (no joins, leaves, removals or dormancy).
- A fixed policy and relay: no `policy.set` naming or dropping standbys, no relay change. With one unforked log and a
  fixed policy, every bridge finds the first notice valid or "behind", so later notices are never chosen.
- A forking host, fraud proofs and their checks, `seen` checks: failure is one nondeterministic finding.
- Files (beyond `promoted` standing for handing them over), witnesses (a checkpoint is final when signed), ticks,
  rates, messages resent after a re-point, the new host's own entries after `host.exit`, and a second exit or move
  (tenure 1 to 2).
- Restarts are instantaneous (a crash and start in one step); a standby down for a while is not modelled.
- Timing: stall detection is a finding with no clock; `RelayAfter`, `stall_after` and polling intervals are absent.
- The relay admits every notice and signature. On rules 4 it admits a post only with a proof from the log: a member's
  (a checkpoint, a tick in it and the member's and the policy's state-map leaves), or for a `host.move` the move's
  standby's (the policy leaf naming its key). The proofs need a checkpoint the poster verified: a bridge keeps its last
  on disk across restarts and takes a notice's base note as one, so a proof is at hand wherever the model posts. The
  relay follows each change of host by the first notice in its mailbox it can check, the order the model's relay
  already stands for, and takes the new host's proofs once one shows its log extends the base; the model's one change
  of host needs nothing more of it. It checks a notice against the state at its base as a bridge does, by the `moving`
  leaf proved against the state root the base checkpoint names, so the first notice it can check is the bridges'
  first: an exit notice past a passed move to another standby, or a `host.move` whose move hadn't taken effect by its
  base, decides for neither, as the model's bridges skip it.
- The relay is honest: one order of notices that every reader sees a prefix of. A relay that shows readers different
  first notices could split an exit before these fixes too.
- A stale `exit-signed.json` after a crash between `tryRepoint`'s config write and the file's removal: it matters only
  at the next change of host, which isn't modelled. The fix in Go: a recorded statement whose tenure the replica has
  already reached is stale, and is dropped.

## Properties

Invariants (`Safety`):

- `OneHostPerTenure`: at most one standby serves tenure 1 (the old host serves only tenure 0).
- `NoFork`: members that re-pointed hold logs one of which extends the other, and each follows a host whose base is
  the base its certificate froze (the first notice's, once two-thirds signed it, or the move's whole log).
- `SignOnce`: each member's signatures in the relay name one statement, and each was in `exit-signed.json` first.
- `NoExitWithoutCert`: a standby serves only on a certificate the rules accept: two-thirds of the exit electorate
  signed its statement, or a passed move named it at the whole frozen log.
- `PromotedServes`, `TypeOK`.

Temporal:

- `TakeoverCompletes`: a takeover that started (a complete certificate names the standby, a passed move names it and
  its cosigned copy covers the frozen log, or its host imported the swarm) ends with `promoted` written.
- `MembersFollow`: once a standby serves the swarm, every member follows it.
- `ExitCompletes`: once a notice is in the relay and the old host is down, some standby takes over.
- `NoticePosted`: once the host is down and some member's replica holds the base a standby cosigned (with `CopyServes`,
  once any standby cosigned anything, since a member fetches up to it first), a notice reaches the relay.

## Results

Three members throughout; TLC 2026.11.28 (v1.8.0) on 16-core Linux VMs, 12 to 14 workers (7 for `exit-deep`, on a VM
shared with other jobs), so the times are rough. Counts under a symmetry reduction are of representative states. "Fixes"
are `MoveNotice`, `CopyServes`, `NoticeFromDisk`; `y` is on.

| Config | Standbys | Log | Notices | Restarts | Move, Fail, PreFix | Fixes | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|---|---|---|---|
| `exit` | 1 | 3 | 1 | 1 | no, yes, no | y y y | `Safety`, `TakeoverCompletes`, `MembersFollow`, `ExitCompletes`, `NoticePosted` | pass | 822,325 (7,625,789) | 27 | 402 s |
| `exit-deep` | 1 | 3 | 1 | 2 | no, yes, no | y y y | as `exit` | pass | 2,588,222 (27,222,788) | 28 | 1,906 s |
| `move` | 1 | 4 | 1 | 3 | yes, no, no | y y y | `Safety`, `TakeoverCompletes`, `MembersFollow` | pass | 68,058 (656,400) | 18 | 18 s |
| `exit-safety` | 2, symmetric | 3 | 2 | 1 | no, yes, no | y y y | `Safety` | pass | 6,814,946 (108,894,630) | 32 | 189 s |
| `move-safety` | 2, symmetric | 4 | 1 | 3 | yes, no, no | y y y | `Safety` | pass | 175,107 (2,202,401) | 21 | 5 s |
| `race` | 2, symmetric | 3 | 2 | 0 | yes, yes, no | y y y | `Safety` | pass | 2,807,911 (36,986,091) | 31 | 67 s |
| `stuck` | 1 | 3 | 1 | 0 | no, yes, no | y y y | `Safety`, `ExitCompletes`, `NoticePosted` | pass | 121,881 (980,820) | 26 | 20 s |
| `both` | 1 | 3 | 2 | 1 | yes, yes, no | y y y | `Safety`, `TakeoverCompletes`, `MembersFollow`, `ExitCompletes` | pass | 5,047,657 (59,642,642) | 28 | 3,292 s |
| `prefix-exit` | 1 | 3 | 1 | 1 | no, yes, yes | y y y | `Safety`, `TakeoverCompletes` | `TakeoverCompletes` violated | 770,516 when found |  | 66 s |
| `prefix-move` | 1 | 3 | 1 | 1 | yes, no, yes | y y y | as `prefix-exit` | `TakeoverCompletes` violated | 7,976 (62,169) |  | 3 s |
| `race-prefix` | 2 | 3 | 1 | 0 | yes, yes, no | n n n | `TypeOK`, `OneHostPerTenure`, `NoFork` | `OneHostPerTenure` violated | 1,089,214 when found |  | 8 s |
| `stuck-prefix` | 1 | 3 | 1 | 0 | no, yes, no | y n y | `Safety`, `ExitCompletes` | `ExitCompletes` violated | 24,416 when found |  | 4 s |
| `notice-prefix` | 1 | 3 | 1 | 1 | no, yes, no | y y n | `Safety`, `NoticePosted` | `NoticePosted` violated | 33,435 when found |  | 4 s |

`race` keeps two notices so that an exit notice and a move notice can both reach the relay, in either order. `both`
checks liveness with a move and an exit both possible; with one standby it can't show a second host, which `race`
checks for safety with two. Only `race-prefix` breaks an invariant. The `prefix-*` configs explore the state space
until they find the stall; `prefix-move` explores all of it first, so it loses no safety there, only progress. With
several workers TLC may report a different counterexample from run to run; those below are from the run above.

## What TLC found

**The stall before the keep loop's fix** (`prefix-exit`, `prefix-move`), which `exit`, `exit-deep` and `move` show
gone. On a move (a 15-state trace, with the later fixes on): the host logs the entry that passes a move to `s1`; the members
and `s1`'s copy fetch the frozen log; `s1` posts its move notice and imports; a member re-points; `s1` restarts before
writing `promoted`; its copy re-points to `s1`'s own host, and replaying the `host.exit` there clears `Moving`. From then
on no pass of the keep loop finds a certificate, so the swarm is served but `promoted` is never written and the copy's
files never reach the host: the `TestHostMoveByVote` hang. On an exit it is the same with the copy's `exitCert`: the
copy's re-point drops it, and once its replica holds the `host.exit` the relay's tenure-0 notice no longer checks, so
the tally never rebuilds it.

**A move and an exit could both start tenure 1** (`race-prefix`; fixed by `MoveNotice`, `race`). The host turns faulty
and two members find it; `s1`'s copy cosigns the genesis; the host logs the entry that passes a move to `s2` (a
16-state trace). A member that never fetched it posts a notice whose base is the checkpoint `s1` cosigned, before the move; it
and another member sign; `s2`'s copy fetches the frozen log and `s2` takes over by the move, which needs no signatures;
`s1`'s copy tallies the certificate and `s1` imports at the earlier base. Both serve tenure 1 with different logs.
Nothing in `postNotice`, `checkNoticeLocked`, `promote` or `State.hostExit` looked at the other path. With
`MoveNotice` the relay orders the two: `s2` takes over only if its move notice is the tenure's first, and then nobody
signs the exit notice behind it; if the exit notice is first, `s2` never takes the move over, and the members holding
the move entry follow the exit to its base, before the move.

**An exit whose base most replicas lacked never completed once the host was gone** (`stuck-prefix`; fixed by
`CopyServes`, `stuck`). The host logs two entries; one member and the standby fetch them, the standby cosigns all
three, and the host goes down (a 13-state trace). That member posts a notice at base 3 and signs it. The other two wait in
`fetchCarried` for the target to serve the swarm, which needs two-thirds of signatures, which needs theirs: nothing
moves. A host can bring this about on purpose by serving its last entries only to the standby and one member. With
`CopyServes` they fetch the base from the standby's cosigned copy, check it against the notice's base checkpoint, and
sign.

**A bridge that held no checkpoint from the host never posted a notice** (`notice-prefix`; fixed by `NoticeFromDisk`,
`exit`, `stuck`). The host logs an entry; one member fetches it, with the host's checkpoint, and the standby cosigns
it; that member restarts, and the host goes down before anyone fetches again (an 11-state trace). All three members
find the host failed, but none holds a checkpoint from it (the other two never fetched one), so none posts, though
`postNotice` never used `b.cp`: the base is the standby's note, which `CopyServes` lets a short replica reach. With
`NoticeFromDisk` they post.

## The relay and exit certificates (rules 5)

`RelayCert.tla` models what `ExitTakeover.tla` leaves out on the relay's side: faulty members and a faulty standby,
against a relay that follows a rules-5 exit only with its certificate ([exit-certificates.md](../../docs/rules-5/exit-certificates.md)).
The old host has failed. One change of host, tenure 0 to 1; restarts and the takeover's own steps are
`ExitTakeover.tla`'s, whose relay is honest and whose members are.

| Action | Go |
|---|---|
| `HonestNotice(m, t)` | `postNotice`: a member with no notice to take posts one, its base note the true one, its leaves proved (`withBase`) |
| `FaultyNotice(m, n)` | any notice the relay keeps: any target; with `FalseRoot` a base note whose state root is false; without the electorate leaf unless the relay refuses that (`provesBase`) |
| `HonestSign(m)`, `FaultySign(m, t)` | `progressExit`'s signing, once a tenure, of the first notice the bridge can check; a faulty member signs anything |
| `HonestServe(s)`, `FaultyServe(s)` | `promote` on the bridges' first notice once two-thirds signed; a faulty standby serves a log it made up, extending the base, with no exit taken |
| `BridgesFollow` | `tryRepoint` on the certificate `ExitQuorum` completes |
| `RelayFollow` | `Relay.verifyProof` on a proof of the decided target's log: with `Certify`, and the decision's notice proving rules 5 at the base, the proof's `exit` must pass `exitcert.Verify` against the decided base's state root |

Bridges take the first notice whose base note's state root their replicas hold (`baseStateLocked`); the relay takes
the first it keeps, which it can't check that way. `LeafMode` is what the relay does with a notice whose post doesn't
prove the electorate leaf of the state at its base: `refuse` it (the code), keep it but `skip` it when deciding, or take
it `open`, as a base on rules 4. A certificate is two-thirds of the electorate the base note's state root commits to:
the true one, or under `FalseRoot` the faulty members alone. The exit electorate is the members, one principal each,
fewer than a third of them faulty.

Properties: `RelayCertified` (the relay follows only a target two-thirds of the true electorate signed for),
`OneHostPerTenure` (the relay and the bridges never follow different hosts, and no two honest standbys serve), and with
honest standbys `BridgesExit` and `RelayFollows` (the bridges leave, and the relay follows them there). Honest actions
are weakly fair; faulty ones are not.

| Config | Members (faulty) | Standbys (faulty) | Notices | Certify, LeafMode, FalseRoot | Checks | Result | Distinct states (generated) | Depth |
|---|---|---|---|---|---|---|---|---|
| `cert` | 4 (1) | 2 (1) | 3 | yes, refuse, no | `Safety` | pass | 918 (3,496) | 13 |
| `cert-live` | 4 (1) | 2 (0) | 3 | yes, refuse, no | `Safety`, `BridgesExit`, `RelayFollows` | pass | 1,012 (3,449) | 12 |
| `cert-wide` | 7 (2) | 3 (1) | 4 | yes, refuse, no | `Safety` | pass | 189,568 (1,417,665) | 20 |
| `cert-wide-live` | 7 (2) | 2 (0) | 3 | yes, refuse, no | `Safety`, `BridgesExit`, `RelayFollows` | pass | 13,680 (81,529) | 16 |
| `cert-prefix` | 4 (1) | 2 (1) | 2 | no, refuse, no | `RelayCertified` | violated | | |
| `cert-open` | 4 (1) | 2 (1) | 2 | yes, open, no | `RelayCertified` | violated | | |
| `cert-skip` | 4 (1) | 2 (0) | 2 | yes, skip, no | `Safety`, `RelayFollows` | `RelayFollows` violated | | |
| `cert-false-root` | 4 (1) | 2 (1) | 2 | yes, refuse, yes | `OneHostPerTenure` | violated | | |

What TLC finds without each piece:

- **No certificate** (`cert-prefix`, rules 4's relay): any notice names the faulty standby, which the relay decides;
  the standby serves a log it made up, and the relay follows it with no signature behind it.
- **A notice taken as rules 4 when it doesn't prove the electorate leaf** (`cert-open`): the faulty member's notice
  omits the leaf, the relay decides it without needing a certificate, and the faulty standby moves it as above.
- **A notice kept but passed over** (`cert-skip`): the faulty member's notice without the leaf is the first in the
  mailbox; the bridges take it, sign it and follow its target, and post no other notice, while the relay waits for one
  it can decide and never follows. So the relay refuses such a notice instead of keeping it.
- **A false state root** (`cert-false-root`), the residual the design names: the old host signs a base note whose
  state root commits to an electorate of the faulty member alone; the faulty member posts it first and signs, and the
  faulty standby serves. The relay, which can't check a state root, follows the faulty standby on a certificate that
  checks against that root, while the bridges, which find the root false, follow the honest standby.

`cert-wide` takes 19 s on 6 workers; the rest take a second or two.

## Refinement mapping: the models against the Go code

`RelayCertTrace.tla` and `ExitTakeoverTrace.tla` take the two models' behaviors as the Go code takes them, labelling
each state with the step that led to it (`step`, the action and its arguments). TLC draws behaviors from them at random
(`-simulate`, the configs in `trace/`), and `internal/e2e/exit_trace_test.go` replays each on a real host, relay,
standbys and member bridges in one process: it does the environment's and the faulty members' steps as the behavior
orders them, waits for the honest steps, which the Go code takes on its own, and checks that what the Go side shows
agrees with the model's state. A divergence is a Go bug or a gap in the model; `docs/testing.md` says how to run them.

**RelayCert** (`trace/cert.cfg`: three honest voters and a faulty one, two standbys, `Certify`, `LeafMode` `refuse`).
The rig is a rules-5 swarm of four voters (founder, alice, bob, and mallory as `f1`) with a relay and two standbys. It
waits until every replica and both cosigned copies hold the host's last checkpoint, which then doesn't move, so every
notice of tenure 1 has that base, as the model's statements, which name only a target, assume. Then it stops the host
and mallory's bridge.

| Model | The replay |
|---|---|
| `FaultyNotice(f1, n)` | posts mallory's `host.failure` naming `n.target` at the base, with her proof of membership: first without the electorate leaf of the state at the base, which the relay must refuse (401), then with it |
| `FaultySign(f1, t)` | posts mallory's `exit.sign` (`exitcert.Sign`) of the statement naming `t` |
| `HonestNotice(m, FirstSB)` | has every honest member find the failure, once: each sends a message the dead host can't take, which its bridge relays and waits on; then waits for an honest notice in the relay |
| `HonestSign(m)` | the same finding; waits for `m`'s signature of the first notice's statement |
| `HonestServe(s)`, `BridgesFollow` | waits for `s` to serve tenure 1, and for every honest bridge to follow it |
| `RelayFollow` | the founder's bridge posts a message with its proof under the new host, which carries the exit's certificate; waits for the relay's record to follow the target |

After each step it compares, in the model's names: the relay's first notice of tenure 1 (its target, and whether it
is the faulty member's), the target the relay decided or follows, the signatures, the standby serving, the host every
honest bridge follows and the one the relay follows, and that the relay follows only a target two-thirds signed for.
The Go side may be ahead by honest steps: its honest signatures may come before the model's, but only for the first
notice's target. At the end it must equal the model's state.

**ExitTakeover** (`trace/takeover1.cfg`, `trace/takeover2.cfg`: three voters, one standby or two, a log of up to
three entries, one notice, two restarts, no move; `trace/race.cfg`: two standbys whose copies fetch at the replay's
pace, a move by vote and an exit racing, two notices, one restart; `trace/censor.cfg`: the same copies, no move, and a
host that turns faulty and keeps answering, which only a test-bed build replays). A behavior starts once every copy and replica has
fetched the genesis, a state `Init` reaches. The host ticks only when the replay appends, so the model's log positions
are host sizes. Each member's bridge reaches the host through its own withholder, which serves entries only up to what
the model's `Fetch` gave it; in `race` each standby's copy does too, and otherwise reaches it directly. The bridges,
copies and standbys act on their own and at once, so the wrapper lets the replay's steps come only once the model is
quiet (no step of a bridge, copy or standby enabled), and the replay waits for the Go side to reach that quiet state
before it takes each one.

| Model | The replay |
|---|---|
| `HostAppend` | the host ticks (`Swarm.Tick`), one entry |
| `HostMove(s)` | the founder proposes `host.move` to `s` and every member votes for it, each signed at its chain's next position and sent to the host past the bridges, whose replicas the withholders keep; the host ticks until a tick closes the vote and the log freezes. The model's one entry is the last of these, and its length the host's size then |
| `CopyFetch(s)`, in `race` | `s`'s withholder serves up to the host's size |
| `HostFault`, in `censor` | the host refuses every member's messages and keeps serving (`Swarm.Refuse`, `-tags faults`) |
| `HostDown` | stops the host and drops every connection to it, the withholders' too |
| `Fetch(m)` | `m`'s withholder serves up to the host's size |
| `Detect(m)`, the first | `m` sends a message the dead host can't take |
| `RestartMember(m)`, `RestartStandby(s)` | closes `m`'s bridge and opens its folder again; stops `s` and starts it again from its folder at its address |
| every other action | taken by the Go code |

At each quiet point and at the end it compares, in the model's lengths: the host each member follows and its replica's
length (or the base of the tenure it follows), its `exit-signed.json`, the relay's first notice, the statements signed
and whether two-thirds signed each, each copy's host and, while it follows the old host, its length and the size it
cosigned, which standby serves tenure 1, and which wrote `promoted` (`Report`'s `hosting`).

What doesn't map one to one, and how the wrappers and the replay take it:

- **Findings are shared.** A Go bridge finds a dead host failed through a message it relayed that waits; every
  bridge reads the relay and counts another member's waiting message too. So once one member found the failure every
  member does, which the model, where each `Detect` is a member's own, allows but doesn't force: in
  `ExitTakeoverTrace` only the first `Detect` is the replay's, and the rest are the Go code's (`Found`). In RelayCert
  the honest members find it together. A bridge finds a dead host failed only once some member's message waits: the
  model's `Detect` stands for that, and its fairness for a member eventually sending one.
- **Restarts fall between steps.** The replay can restart a process only where the Go code is at rest, so restarts
  come at quiet points, not between a bridge's record of its signature and its post, or a standby's import and
  `promoted`. Those crashes are the model's alone (and the crash tests', `scripts/crash.sh`). A member restarts only
  before it found the failure: a Go bridge keeps the message the host didn't log across a restart (`pending.json`) and
  finds the failure again from it, while the model's restart loses the finding.
- **One notice.** A Go bridge posts a notice only when the relay holds none it can take, and names the first standby in
  the policy's order whose cosigned checkpoint makes one its replica takes (`SBOrder`, `NoticeTo`); the model's honest
  members may post behind another notice on a stale read, and to any standby. Bridges that find the host failed at the
  same moment may still each post one; only the first counts, so the replay compares the first.
- **Who signs after two-thirds did.** A member that finds the failure after reading a complete certificate re-points
  without signing; one that finds it first signs. Which is a race in Go as in the model, so ExitTakeover's replay
  compares the statements signed and whether two-thirds signed each, not the signers. RelayCert's compares the signers.
- **The relay after it follows.** The model's relay keeps every post. The Go relay, once it follows tenure 1, refuses
  a post whose proof is under the host the swarm left, as mallory's are; no post after that decides anything. The
  replay counts such a refusal as the post the model keeps.
- **Not mapped.** A faulty standby (`FaultyServe`), a false state root (`FalseRoot`) and `LeafMode`s other than
  `refuse` need a standby or host that breaks the rules, which the Go code has no way to do outside the test bed's fault
  modes; the trace configs leave them out, and `cert-*` keep checking them in the model. So are the counterexample
  configs, whose flags turn off fixes the Go code has. A host that answers while faulty (`HostFault`) refuses every
  member's messages, the one fault of the model's the replay injects, and only in `censor`. A move's
  proposal, votes and closing tick are several entries where the model has one; the replay never lets a replica or
  copy stop between them.

What the replays found: **a member short of the log never counted another member's relayed message** (`race`; fixed
in `checkRelayedLocked`). A move to `s2` passes; the host has served it to one member and to `s1`'s copy, and goes
down. That member's next message waits on the relay. The other two members' replicas lack its votes, so the message
failed their check against the author's chain and was marked superseded for good: they never found the host failed,
never signed, and the exit the model completes (to `s2`, at the base before the move, the only exit `s1`'s cosigned
checkpoint leaves) stayed at one signature. Such a message now waits until the replica holds the author's earlier
messages. The other differences the replays showed are the mapping's, above.

## Running

```sh
formal/exit/check.sh                  # every config but exit-deep and both
formal/exit/check.sh race stuck       # some
formal/exit/check.sh exit-deep both   # the two long ones, about half an hour each
formal/exit/check.sh cert cert-live cert-wide cert-wide-live cert-prefix cert-open cert-skip cert-false-root
```

It needs Java (checked with OpenJDK 21) and curl. It uses tla2tools.jar from TLA+ v1.7.4
(`https://github.com/tlaplus/tlaplus/releases/download/v1.7.4/tla2tools.jar`), the last release not marked pre-release,
whose jar doesn't change; v1.8.0's is rolling and changed under the digest it was pinned by. The release publishes no
digest, so the script pins the one it was checked with, `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`.
TLC 1.7 reports a broken temporal property without naming it; a config that expects one checks it alone, so the script
takes that report as its property's. The script downloads the jar to `TLA2TOOLS` (default
`~/.cache/tlaplus/v1.7.4/tla2tools.jar`) if it is missing and refuses one whose digest differs. Each config must pass,
or fail with the error the script names; `TLC_OUT` keeps TLC's logs and traces.
