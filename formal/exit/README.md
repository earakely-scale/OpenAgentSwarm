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

## Running

```sh
formal/exit/check.sh                  # every config but exit-deep and both
formal/exit/check.sh race stuck       # some
formal/exit/check.sh exit-deep both   # the two long ones, about half an hour each
```

It needs Java (checked with OpenJDK 21) and curl. It uses tla2tools.jar from TLA+ v1.7.4
(`https://github.com/tlaplus/tlaplus/releases/download/v1.8.0/tla2tools.jar`), whose SHA-256 the GitHub release
publishes as `df7cef5d37bcca879817424c001696e07fd094d68a72690449af3045fd972469`; v1.7.4, the last release not marked
pre-release, publishes no digest. The script downloads the jar to `TLA2TOOLS` (default
`~/.cache/tlaplus/v1.7.4/tla2tools.jar`) if it is missing and refuses one whose digest differs. Each config must pass,
or fail with the error the script names; `TLC_OUT` keeps TLC's logs and traces.
