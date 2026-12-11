# An honest host's relay drain and the bridges' omission and stall judgment, in TLA+

`Omission.tla` models a host's relay drain (`internal/host`: `DrainRelay`, `drainForced`, `retryRefusedLocked`)
against each bridge's judgment of the relay's messages (`internal/bridge`: `checkRelayedLocked`, `failureLocked`'s
waiting messages, the ticks it applies), across exits that cut entries and hosts that die, with members whose bridges
may be away. The host is honest in every behavior, so a bridge that holds it as a censor (`CENSORED`, an omission) or
finds it stalled while it is up is wrong: the safety properties say no bridge ever does. The liveness property says the
other side: a dead host that owes a relayed message is found failed by the members whose signatures its exit needs.

Two soak findings of one class led to it, "an honest host gets accused or abandoned", which the other models didn't
cover: the relay fix (2cc1c79c: a relayed message naming a file, which the rules no longer took, was never marked
superseded, so every bridge counted it as waiting and members left healthy hosts in turn) and C1 (ae0c0fcc: the host
read past a relayed claim the rules refused, never logged it once they took it, and members signed an omission exit
against an honest host). TLC finds both on the builds before their fixes. On ae0c0fcc it finds four more ways an
honest host is accused or left. Checking the fixes first proposed for those found three more rules they need, two so
that a dead host is still left and one so that an honest host isn't. With all of them every config passes; branch
`fix-honest-host` implements them.

TLC checks it at small bounds with `check.sh`. Each `*-prefix` config keeps a counterexample: a bug a commit fixed,
shown on the build before; one ae0c0fcc has; or a rule a fix needs, shown by turning it off. Each flag is one of the
code's rules with its alternatives, so every config names the rules it checks, in Go terms ([the rules](#the-rules)).

## What is modelled

The rules are abstract. A message is taken when its author's chain is at the one before it, the entry it rests on is
logged, and the entry that voids it isn't:

| Message | Author, place in chain | Rests on | Voided by | Names a file | Stands for |
|---|---|---|---|---|---|
| `c` | F, 1 | | | | the founder's `task.create` |
| `k` | A, 1 | `c` | | | A's `task.claim` of that task |
| `s` | A, 2 | `k` | `x` | yes | A's `task.submit` |
| `g` | A, 2 | | | | another second message of A's chain (a gap while `k` is missing) |
| `x` | B, 1 | | | | what stops the rules taking `s`: the tick that lapses A's claim, or B's claim |

One judging bridge, J, stands for every bridge: each judges alone, by the same rule.

| Action | Go |
|---|---|
| `Sign(m)` | an author's agent sends a message; the CLI uploads its file to the serving host first |
| `Upload(m)`, `Send(m)` | `flushPending`, while the replica takes the message: `uploadNamed`, then `SendMessage`, which the host logs |
| `RelayIt(m)` | a bridge that can't reach the host relays its pending message |
| `Drop(m)` | `flushPending`'s "dropping ..., which the rules can no longer take"; a carried message `resendCarried` sends once and the host refuses |
| `Drand` | drand's next round. An author not in `Slow` sends what the rules take of its pending messages before it: its bridge reads every 10 seconds, well inside the minute of grace |
| `Exit` | the swarm moves to a new host at a base: with `Cut`, any entry of the tenure on (a failed host's exit), else the whole log (a handoff). The new host logs its `host.exit`, reads the relay whole (`drainForced`) and retries what it holds (`tickUp`'s drain). The cut messages go back to their authors' bridges (carried). J rebuilds its replica at the base (`rebuildTo`), takes the `host.exit` (`tenureUnread`) and reads no checkpoint yet (`hostSize` 0) |
| `Die` | with `Deaths`, the serving host stops answering until an exit |
| `Drain` | `Host.Run`'s `DrainRelay` (every `TickEvery`), then `retryRefusedLocked` |
| `Tick` | `DrainRelay`, then `tickAt`: `retryRefusedLocked` under the tick's lock, then the `clock.tick` |
| `Fetch` | `CheckCheckpoint` (`hostSize`) and `catchUp`: any number of the entries it covers, each through `applyEntry` (a `host.exit` starts the tenure unread; a tick, with `GraceRule` "tick", `omitAtTickLocked`) |
| `ReadDrand` | `pollDrand`: the tenure's first read sets `tenureFrom` |
| `Check` | `ReadRelay` -> `takeRelayed` -> `checkRelayedLocked` |

## The rules

Each flag, in Go terms. The code at ae0c0fcc is the first value of each; `fix-honest-host` takes the last.

| Flag | Values |
|---|---|
| `OldDrain` | TRUE: before ae0c0fcc, `DrainRelay` and `drainForced` read past a message the rules refuse and hold nothing |
| `OldFiles` | TRUE: before 2cc1c79c, `checkRelayedLocked` sets a message naming a file aside before `ApplyTx` |
| `GraceRule` | "head": a relay pass finds a message omitted when `ApplyTx` takes it at the replica's head and any tick of the tenure (`tickRounds`) has a round of at least max(receipt, `tenureFrom`) + `RelayGrace`. "tick": `checkRelayedLocked` never omits; `applyEntry`, about to apply a `clock.tick` of the current tenure (`e.Index >= tenureBase`, not `secondhand`) with `tenureUnread` false, omits each relayed message of status waiting or refused, naming no file, not logged, its author's chain at n-1, that `ApplyTx` takes on the state right before the tick, when the tick's round is at least max(receipt, `tenureFrom`) + `RelayGrace` (`omitAtTickLocked`) |
| `Supersede` | "always": any `ApplyTx` refusal makes the status superseded for good. "caughtup": only while caught up (below). "passed": superseded only when the author's chain passed the message (`mem != nil && r.n <= mem.N`); any other refusal is "refused", judged again at every pass; and `rebuildTo` puts superseded entries back to waiting |
| `GapStall` | `failureLocked` counts a message waiting on a gap in its author's chain (`r.n > mem.N+1`) toward a stall "always", "never", or "behind": only while the bridge isn't caught up: caught up is `hostAnswered && hostSize > 0 && entries.len() >= hostSize`, `hostAnswered` the outcome of the last `CheckCheckpoint` (set false at a repoint). With `Supersede` "passed", a "refused" message counts the same way |
| `FileStall` | a waiting message naming a file counts "always"; "never"; "served": only once `HEAD /files/<digest>` answered 200 for every file it names (f4c27ba0); "answered": unless the host answers the checkpoint read and `HEAD` answers 404 for a file it names (`filesAbsent && hostAnswered`) |
| `KeepLogged` | TRUE: a status logged keeps `r.Logged` across an exit's rebuild. FALSE: `rebuildTo` puts entries logged at or past the new length back to waiting (78cb45fc) |
| `ForcedHolds` | FALSE: `drainForced` logs a `missingFile` refusal and reads past it. TRUE: it holds it (`holdRefusedLocked`) as `DrainRelay` does |

The environment's flags: `Msgs`, the messages in play; `Slow`, the authors whose bridges may stay away for any time;
`Cut`, exits that cut entries; `Deaths`, hosts that die; `TermEnd`, a rules-5 committee, whose bridges find a dead
host failed at its term's end with no message waiting when their replica holds all its checkpoint covers
(`committeeFailureLocked`); `Grace`, `MaxRound`, `MaxExits`, the bounds.

## Properties

- `NeverCensor`: J never finds a message omitted.
- `NeverStalled`: J never finds an up host stalled. It would, if the swarm stayed quiet for `stall_after`, in a state
  where the host answers, J holds its whole log and has read the relay at it, the host's next drain would log nothing,
  no author whose bridge is up has a message to send, and J counts a message as waiting (`StallFound`).
- `LeavesDead` (with `LiveSpec`: J's relay passes and drand reads go on): whenever the host is dead and the relay holds
  a message the rules take at its log, J finds it failed (it counts a message as waiting, or, with `TermEnd`, its
  replica holds all the host's last checkpoint covers), unless the swarm moves to another host meanwhile.

## Results

`Grace` 1 (a tick one round past the receipt's is past the grace), `MaxExits` 1, `MaxRound` 2, or 1 where only stalls
and liveness are checked (a stall needs no tick, and one round keeps the state space small). Away is `Slow`: with two
rounds, the authors whose bridges may let drand move on before they send; with one, the authors whose bridges may stay
away through a quiet `stall_after` (an author whose bridge is up acts before it, so a state where it still has
something to send is no stall). TLC v1.7.4 on a 16-core Linux VM, six workers at low priority beside a Go test run,
`proposed-claim` ten; run that way, `check.sh`'s default set took about thirteen minutes.

| Config | Messages | Away | Scope | Rules | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|---|---|
| `c1-prefix` | c, k | none | cut | before ae0c0fcc (old drain) | `NeverCensor` | violated | 79,283 when found |  | 3 s |
| `c1` | c, k | none | cut | ae0c0fcc | `NeverCensor` | pass | 505,491 (3,753,112) | 21 | 12 s |
| `relayfix-prefix` | c, k, s, x | none | handoffs | before 2cc1c79c (old file rule) | `NeverStalled` | violated | 104,803 when found |  | 3 s |
| `relayfix` | c, k, s, x | none | handoffs, 1 round | ae0c0fcc | `NeverStalled` | pass | 12,250,208 (107,248,340) | 23 | 316 s |
| `late-prefix` | c, k | F | cut | ae0c0fcc | `NeverCensor` | violated | 70,489 when found |  | 2 s |
| `file-prefix` | c, k, s, x | A | handoffs, 1 round | ae0c0fcc | `NeverStalled` | violated | 11,994 when found |  | 1 s |
| `gap-prefix` | c, k, g | none | cut, 1 round | ae0c0fcc with 78cb45fc | `NeverStalled` | violated | 27,250 when found |  | 2 s |
| `stale-prefix` | c, k | none | cut | ae0c0fcc | `NeverStalled` | violated | 266,472 when found |  | 5 s |
| `forced-prefix` | c, k, s, x | A | handoffs, 1 round | proposed, `drainForced` reads past | `NeverStalled` | violated | 45,941 when found |  | 2 s |
| `sticky-live-prefix` | c, k | none | handoffs, deaths, 1 round | proposed, superseded at any refusal | `LeavesDead` | violated | 55,758 when found |  | 3 s |
| `caughtup-live-prefix` | c, k | none | handoffs, deaths, 1 round | proposed, superseded while caught up | `LeavesDead` | violated | 46,788 when found |  | 4 s |
| `gapnever-live-prefix` | c, k, g | none | handoffs, deaths, 1 round | proposed, a gap never counts | `LeavesDead` | violated | 96,870 when found |  | 4 s |
| `served-live-prefix` | c, k, s | none | handoffs, deaths, 1 round | proposed, files count once served | `LeavesDead` | violated | 89,625 when found |  | 4 s |
| `proposed-live-claim` | c, k, g | none | cut, deaths, 1 round | proposed | `LeavesDead` | pass | 2,797,332 (18,309,008) | 24 | 232 s |
| `proposed-live-file` | c, k, s | none | handoffs, deaths, 1 round | proposed | `LeavesDead` | pass | 641,268 (3,808,205) | 20 | 59 s |
| `proposed-live-rules4` | c, k, s | none | handoffs, deaths, 1 round, no term end | proposed | `LeavesDead` | pass | 641,268 (3,808,205) | 20 | 51 s |
| `proposed-live-file-cut` | c, k, s | none | cut, deaths, 1 round | proposed | `LeavesDead` | pass | 4,682,186 (29,688,324) | 25 | 486 s |
| `proposed-live-rules4-cut` | c, k, s | none | cut, deaths, 1 round, no term end | proposed | `LeavesDead` | pass | 4,682,186 (29,688,324) | 25 | 493 s |
| `proposed-omission` | c, k | F, A | cut, deaths | proposed | `Safety` | pass | 1,118,982 (6,578,168) | 22 | 13 s |
| `proposed-stall-gap` | c, k, g | F, A | cut, deaths, 1 round | proposed | `Safety` | pass | 2,797,332 (18,309,008) | 24 | 38 s |
| `proposed-stall-file` | c, k, s, x | A | handoffs, deaths, 1 round | proposed | `Safety` | pass | 23,148,054 (150,716,532) | 23 | 306 s |
| `proposed-claim` | c, k, g | F, A | cut, deaths | proposed | `Safety` | pass | 35,326,836 (241,191,307) | 26 | 602 s |
| `proposed-file-a` | c, k, s, x | A | handoffs | proposed | `Safety` | pass | 147,694,368 (1,424,481,496) | 24 | 3342 s |
| `proposed-file-fb` | c, k, s, x | F, B | handoffs | proposed | `Safety` | pass | 147,780,144 (1,428,862,891) | 24 | 4140 s |

The deep configs (`relayfix`, `proposed-live-file-cut`, `proposed-live-rules4-cut`, `proposed-claim`,
`proposed-file-a`, `proposed-file-fb`) run only when named. The file scenario with exits that cut entries is checked for
liveness (`proposed-live-file-cut`) but not for safety: at one drand round with A away it passed 54 million distinct
states unfinished. The rules exits that cut need (`KeepLogged`, `Supersede`, the gap) are checked with cuts in the
claim and gap scenario (`proposed-stall-gap`, `proposed-claim`). The deep file configs at two rounds leave dead hosts
out too: with them, `proposed-file-a` passed 180 million distinct states unfinished, its queue filling the VM's disk.
They ran beside each other, eight and six workers.


## What TLC found

Each trace is TLC's shortest, in its own words; J stands for every bridge.

**C1: the host read past a claim the rules refused** (`c1-prefix`, before ae0c0fcc). F's task.create `c` is logged and
A's claim `k` of its task reaches only the relay. An exit cuts `c`; the new host's forced drain refuses `k` (no such
task) and reads past it, and A's bridge drops `k` for the same reason. F's bridge sends its carried `c` again. Drand
moves on and the host ticks; J, holding that tick and `c`, finds the rules take `k`, past its grace: `CENSORED`. With
the hold and retry (`c1`, the C1 scope with every author's bridge prompt) the host logs `k` right before that tick.

**The relay fix: a submit the rules no longer take waits for good** (`relayfix-prefix`, before 2cc1c79c). A's submit
`s`, naming a file, reaches only the relay, and B's `x` is logged, so the rules don't take `s`. J sets `s` aside as
naming a file before asking the rules: it waits, the host can't log it, and a quiet swarm finds the host stalled.
2cc1c79c asks the rules first (`relayfix`: handoffs, every author's bridge prompt, no stall).

Four ways ae0c0fcc still accuses or leaves an honest host:

1. **A late resend after a tick past the grace** (`late-prefix`, `NeverCensor`). F's `c` is logged and A's claim `k`
   reaches only the relay; an exit cuts `c`, and the new host holds `k`, refused (no task). Drand moves on and the host
   ticks, `k` still refused. F's bridge, away for more than the grace, sends `c` again. J reads the log at `c`, before
   the host's next drain and before A's bridge sends `k` again: the rules take `k`, and the tenure has a tick past its
   grace, so `CENSORED`. The tick rule counts only a tick right before which the rules took `k`, and the host's retry
   before each tick leaves none.
2. **A file the new host lacks, its author away** (`file-prefix`, `NeverStalled`). A uploads `s`'s file to the host and
   relays `s`; a handoff; the new host lacks the file and A's bridge stays away. The rules take `s`, so it waits, and
   every bridge counts it: a quiet swarm finds the honest host stalled, and the next host the same.
3. **A gap its author's bridge dropped** (`gap-prefix`, `NeverStalled`, every author's bridge prompt). F's `c` is
   logged; A's claim `k` is pending at its bridge and its next message `g` reaches only the relay. An exit cuts `c`, and
   A's bridge drops `k`, which the rules refuse while `c` isn't back (`flushPending`; `resendCarried` drops a carried
   message the same way). F's bridge sends `c` again. Nobody sends `k` again, and `g` waits on the gap at every bridge for
   good.
4. **A logged index an exit cut** (`stale-prefix`, `NeverStalled`). `c` is relayed and logged at 3 after two ticks; J
   marks it logged there. An exit cuts all three; the new host logs `c` again at 2 and its log is 2 long. Under rules 5 a
   logged message waits until a final checkpoint covers its index: J counts `c` as waiting and finds a quiet swarm's
   new host stalled. 78cb45fc puts it back to waiting at the rebuild.

What the first fixes proposed needed besides (each config is the rules below with one turned back):

- **drainForced must hold a message naming a file it lacks** (`forced-prefix`). A's `s` is relayed; at a handoff the
  new host's forced drain reads it without its file and, as the code did, doesn't hold it. A's bridge uploads the file
  and stops before it sends `s`. The host holds the file, so J counts `s`, and the host never logs it (`relayNext` is
  past it): stalled. Fixed by 7fd80456.
- **A refusal must not supersede for good** (`sticky-live-prefix`, `LeavesDead`). J holds the new host's log through
  its `host.exit`; `c` is logged next, and A's `k` reaches the relay. J reads the checkpoint that covers `c` but not
  `c`, and the host dies. J's pass refuses `k` at its head, which lacks `c`, and supersedes it for good. J's replica is
  short of the host's checkpoint, so the term-end check skips it, and `k` never counts: J never finds the dead host
  failed. Superseding only while caught up isn't enough (`caughtup-live-prefix`): J, caught up, refuses `k` just before
  `c` is logged, then reads the checkpoint that covers `c` but not `c` before the host dies. Only a message whose
  author's chain passed it is one the rules never take.
- **A gap must count while the replica is behind** (`gapnever-live-prefix`, `LeavesDead`). J holds `c` but not A's `k`
  under a checkpoint that covers it; A's `g` is relayed and the host dies. If a gap never counts, J, short of the
  checkpoint, never finds the dead host failed: the liveness TestARelayedMessageAheadOfTheReplicaWaits keeps.
- **A file must count while the host doesn't answer** (`served-live-prefix`, `LeavesDead`). J is short of the host's
  checkpoint; the host dies; A's `s` is relayed. Counting it only once `HEAD` answers 200 never counts it at a dead host,
  and J never finds it failed.

With every rule as proposed, the configs pass: no `CENSORED` and no stall of an up host with any author's bridge away
at will (`proposed-omission`, `proposed-stall-gap`, `proposed-stall-file`, and over the whole scope `proposed-claim`,
`proposed-file-a`, `proposed-file-fb`), and every member finds a dead host failed, with a committee's term end and
without (`proposed-live-claim`, `proposed-live-file`, `proposed-live-rules4`).

Which commit implements each rule (branch `fix-honest-host`, on `fix-oq20`):

| Rule | Commit |
|---|---|
| `OldDrain` FALSE: hold and retry a refused relayed message | ae0c0fcc |
| `OldFiles` FALSE: ask the rules before setting a file aside | 2cc1c79c |
| `KeepLogged` FALSE: an exit's rebuild puts a message logged at or past the base back to waiting | 78cb45fc |
| `ForcedHolds` TRUE: `drainForced` holds a message naming a file it lacks | 7fd80456 |
| `GraceRule` "tick", `Supersede` "passed" (and the rebuild's superseded reset), `GapStall` "behind", `FileStall` "answered" | 19fc135f |
| (not modelled) a disputed vote still omitted and counted; only `clock.tick`s count for the tick rule | 9bea5891 |


## What is not modelled

- The forced-inclusion check (`checkForcedLocked`) walks the relay in the order the host's `drainForced` does, with
  the same rules from the same state, so an honest host passes it by construction.
- Witnesses: every checkpoint is final at once. A witness outage stalls an honest host that has a relayed message
  logged but not final, by design (`failureLocked`'s rules-5 clause).
- The host's hold is unbounded (the code keeps 256, the oldest dropped), its relay never down, and a host that can't
  reach the relay but answers members is not modelled.
- Ticks lapse nothing, and nothing else voids a message but `x`. The abstract rules are monotone within a tenure: once
  the rules take a message they take it until it is logged, its author's chain passes it or `x` is logged. Real rules
  can take a claim, refuse it while another member holds the task, and take it again once that claim lapses; the tick
  rule is exact for that too, since it asks the rules at each tick, and the model doesn't show it.
- Votes and disputes (`DISPUTED`). In the code, a vote the relay held by the round its proposal closed at without it
  is omitted at a tick past its grace though the rules refuse it since, and counts toward a stall: a dispute is
  resolved by leaving the host, by design, even an honest one that closed the proposal before its next drain. A vote
  the relay received after its proposal closed is neither, under the tick rule.
- `epoch.end`: the tick rule counts `clock.tick`s only. The log an `epoch.end` freezes takes nothing more, and the next
  host owes the relay's messages at its takeover (`checkForcedLocked`, which the model doesn't run).
- Bridges that restart (they read the relay again from its start), and a bridge that lags the host and judges an
  earlier tenure's ticks (J follows each exit at once).

## Running

```bash
formal/omission/check.sh                      # every config but the deep ones
formal/omission/check.sh late-prefix c1       # only these
```

Needs Java and curl; the jar is downloaded and checked as in the other folders.
