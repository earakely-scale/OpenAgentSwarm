# Replacing the relay, and a relay that lies, in TLA+

Three models for the relay of a rules-5 committee swarm
([relay-replacement.md](../../docs/rules-5/relay-replacement.md)):

- `Replace.tla`: one handoff while the swarm's relay changes, by a voted change or because the relay is lost for good.
  It checks that the rules keep one host per tenure and one relay ordering each tenure, and that a swarm whose relay is
  lost moves on to its replacement. With `Handoff2`, the handoff after too: members who missed the incoming member's
  move, or slept across the freeze, reach the tenure after it past the lost relay.
- `Equivocate.tla`: one handoff whose relay shows different members different first notices. It shows the split a
  lying relay causes without a witnessed mailbox, that a relay whose mailbox is a witnessed log can't cause it, and
  that a witness outage delays the handoff without splitting it. With a successor relay taken up from the relay's
  follow note, it shows what a successor must check of the note's decision to inherit the one the members acted on.
- `Backup.tla`: the backup relay as `internal/relay` runs it, over two handoffs after the relay is lost: the decision it
  inherits from the lost relay's note, its restarts, posts checked against what it held when they came in and kept
  later, and the lost relay, faulty, taking it up from a note it made at a far tenure. It checks that the backup never
  replaces a decision it made and follows the tenures the swarm takes, and that the swarm hands on past it. Trace
  validation replays its behaviors on the Go relay (`BackupTrace.tla`).

TLC checks them at small bounds with `check.sh`. Each `*-prefix` config keeps a counterexample: a rule the design needs,
shown by turning it off, a bug a commit fixed, shown on the build before, or a residual the design leaves.

## Replace.tla

### What is modelled

Host A froze tenure t's log at F for In (`epoch.end`, so `moving` names In); E is an earlier witnessed checkpoint of
the same log. Every party decides tenure t+1 by the relay its replica's state names:

| Party | What it does |
|---|---|
| Old relay R | Keeps notices in the order it receives them; its first notice decides t+1. `RMode` "up", "lost" (it stops for good at any moment, `Die`, not fair) or "partial" (only In and `Minority` reach it). |
| Next relay Rp | The policy's `backup_relay` (`Vote` "backup"), a voted change staged as `next_relay` until the takeover ("staged"), or a voted change applied at once at a log position between E and F ("midtenure"). As a replacement it decides by its first replacement notice that checks; it takes the swarm up from R's follow note (`rpBoot`). |
| Members' bridges | Read the first notice of their relay (`Decide`). Find R lost (`Lost`: at the frozen log, R out of reach, no host followed, and with `LostRule` "unsigned" nothing signed for t+1), then read Rp, post a replacement when it holds none (`PostRepl`, carrying R's note), read its first (`DecideRp`), and sign once a tenure (`Sign`): the exit they decided, or the replacement they read. With `Carry`, a bridge that signed on R and finds R lost posts the same signature to Rp (`RePost`). Follow a takeover their decision names (`Follow`); with `FollowAny`, In's host.exit at F of either kind; with `Carry`, any takeover that carries the exit quorum. |
| In | Posts its host.move to its relay (`PostMove`); takes over by it when it is the first notice it read (`InMove`), or by Rp's first replacement naming it once two-thirds signed it (`TakeRepl`; without `Quorum`, on Rp's decision alone). Down with `InUp` off. |
| C | Another committee member: takes over by an exit to it with the quorum (`TakeExit`), collected from the relay it decided by, or with `Carry` from either relay; with `AnyTarget`, by a replacement naming it; with `SkipRepl`, t+2 by the skip's quorum (`TakeSkip`). |
| The skip (`SkipRepl`) | A bridge that found R lost, holds the replacement's certificate (two-thirds signed Rp's replacement to In) and follows no host yet posts to Rp the skip of t+2 from F to C (`PostSkip`; a faulty member may post it once Rp decided the replacement, `FaultySkip`) and signs it once (`SignSkip`), though it signed the replacement of t+1. C takes t+2 over once two-thirds signed (`TakeSkip`); every bridge follows it, one that followed In late among them (`Follow2`, the late-winner rule of `formal/committee/LateWinner.tla`), and Rp follows it (`RpFollow2`). In may still take t+1 over at any time; how long a bridge waits before it posts the skip (`handoff_rounds`) is abstracted. |
| The handoff after (`Handoff2`) | Once In serves t+1 its term ends (`End2`): its log frozen at F2 for C. A bridge that follows In catches up to F2 (`Reach2`), posts to Rp the replacement of t+2 naming C at F2 when Rp holds none (`Post2`), decides Rp's first notice of t+2 and signs it (`Decide2`, `Sign2n`); C takes t+2 over with two-thirds (`Take2`); a bridge that decided it follows, and one that never reached F2 carries the tenures it missed from the takeover's notice and certificate, as a bridge two tenures behind does (`Follow2n`). `InMember`, the incoming member's own bridge, follows In once In takes t+1 over. Honest members only, no skip. |
| Faulty members | Fewer than a third. Post any notice a relay keeps (`FaultyPost`): exits to C from E or F, an exit to In from E, replacements naming any member; sign everything. Without `Anchored`, take Rp up from a note they made, onto a tenure t+1 hosted by X, a log no bridge holds (`FakeBoot`). |

A takeover's `RelayAfter` is the relay the state names once its host.exit is applied: Rp after a replacement or a staged
change, R otherwise. R follows the target of its first notice when the takeover leaves the swarm on R (`RFollow`). Rp
follows its own first replacement with its certificate, R's decision carried by R's follow note after a staged change,
or, under "midtenure", its own first notice (`RpFollow`).

### The flags

| Flag | Design | Off (or on) |
|---|---|---|
| `Vote` "staged" | A relay change is applied at the takeover, so every notice of t+1 is ordered by one relay | "midtenure": applied at once; lagging replicas order t+1 by R, the rest by Rp (`midtenure-prefix`) |
| `Anchored` | Rp takes the swarm up only from a note the relay it replaces signed, itself anchored to the genesis's relay | off: from any note (`noanchor-prefix`) |
| `AnyTarget` off | A replacement at a frozen log names `moving`, the member an unsigned takeover would give | on: any committee member (`anytarget-prefix`) |
| `Quorum` | A replacement takes effect only with the exit quorum | off: on Rp's decision alone; still one host (`replace-noquorum`), since the target rule fixes the host |
| `FollowAny` | A bridge whose decision names In at F follows In's host.exit at F of either kind | off: only the exact statement it decided (`followexact-prefix`) |
| `LostRule` "unsigned" | A bridge finds R lost unless it signed for t+1 or follows a host | "unread": only if it read no first notice from R (`lostunread-prefix`) |
| `Carry` | Signatures made on R are posted to Rp too; a target collects from either; any quorum takeover is followed | off (`lostexit-prefix`) |
| `SkipRepl` | Bridges holding the replacement's certificate skip an In that never serves, by an exit of t+2 to C through Rp | off (`indown-prefix`) |
| `W3Fix` (with `Handoff2`) | A bridge frozen at F that found R lost, holding no notice of t+1 or only a replacement naming In, takes Rp's first notice of t+2, whose base is a checkpoint of t+1 past F that In signed, as evidence that In served: it carries its replica to F2 and follows In (`Rescue`; 847c67a, `progressExit`'s `servedNoteLocked`, `fetchCarried`, `tenureExitLocked`) | off (`handoff2-w3-prefix`) |
| `RetireServes` (with `Handoff2`) | A, the outgoing host, serves the frozen log read-only until the swarm is two tenures past it (799a07a, `host.Retire`, `ForgetRetired`), so a bridge asleep across the freeze reaches F, finds R lost and goes on as above | off: A stops serving at t+1's takeover, and a bridge that slept across the freeze never reaches F (`handoff2-w3b-prefix`) |

With `Handoff2`, a bridge can post a replacement of t+1 (`PostRepl`) only before any takeover of t+1: its base note
must be one it can check, and once In serves, every standby's copy has moved on to In's log. A bridge reads F from A
(`Advance`) only while A serves it.

### Properties

- `OneHostPerTenure`: at most one committee member takes t+1 over, and every bridge that follows a host follows that one.
- `RelaysAgree`: no relay follows a host for t+1 that a bridge doesn't.
- `OneExitApplied`: every bridge at t+1 applied the same host.exit, so the state names one relay for t+1.
- `SkipsTheWinner`: a skip of t+2 is taken over only beside In's takeover of t+1 by its move or the replacement, never
  beside another quorum takeover of t+1, so the tenures form one chain.
- `RelaysAgree2`: Rp follows no host for t+2 that a bridge doesn't.
- `Settles` (liveness; weak fairness on every honest step, none on R's death or faulty steps): every bridge follows one
  takeover of t+1, and the relay that takeover leaves the swarm on follows it too (R only while it is up); or, with
  `SkipRepl`, every bridge and Rp follow the skip of t+2.
- `SettlesChain`: `Settles`, and the swarm stays settled (`<>[]`): on t+2 once the skip is taken over, or on t+1 with no
  skip taken over.
- With `Handoff2`: `OneChain2` (in `Safety`), a bridge reaches F2 only following In, which served t+1; and `Settles2`
  (liveness): C takes t+2 over and every bridge follows it, whichever of t+1 it saw.

### Results

Four members, one faulty, unless the config says honest (three members); `Minority` = {h1}; at most two notices per
relay. Every design config sets `Carry`; the skip configs set `SkipRepl`; the `Handoff2` configs have h1 as
`InMember`. TLC v1.7.4 on a 16-core Linux VM, auto workers for the configs before the skip's and six for those;
`replace-slowin` runs only when named, and `check.sh`'s default set took about four and a half minutes with six workers
before the `Handoff2` configs, which add about five and a half.

| Config | R | Vote | Faults | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|---|
| `replace-up` | up | backup | f1 | `Safety` | pass | 36,165 (265,458) | 18 | 2 s |
| `replace-lost` | lost | backup | f1 | `Safety` | pass | 993,525 (4,800,645) | 25 | 9 s |
| `replace-partial` | partial | backup | f1 | `Safety` | pass | 12,040 (63,936) | 19 | 2 s |
| `replace-staged` | lost | staged, replicas lagging | f1 | `Safety` | pass | 6,639,402 (43,567,555) | 25 | 56 s |
| `replace-noquorum` | partial | backup, no quorum | f1 | `Safety` | pass | 44,080 (261,945) | 19 | 2 s |
| `replace-live` | lost | backup | honest | `Safety`, `Settles` | pass | 19,496 (94,225) | 23 | 2 s |
| `replace-live-partial` | partial | backup | honest | `Safety`, `Settles` | pass | 409 (1,681) | 16 | 1 s |
| `replace-live-up` | up | backup | f1 | `Safety`, `Settles` | pass | 36,165 (265,458) | 18 | 3 s |
| `replace-live-staged` | lost | staged, replicas lagging | honest | `Safety`, `Settles` | pass | 68,896 (435,264) | 23 | 5 s |
| `replace-live-faulty` | lost | backup | f1 | `Safety`, `Settles` | pass | 993,525 (4,800,645) | 25 | 37 s |
| `replace-live-faulty-partial` | partial | backup | f1 | `Safety`, `Settles` | pass | 12,040 (63,936) | 19 | 2 s |
| `replace-live-indown` | partial | backup, In down, skip | honest | `Safety`, `Settles`, `SettlesChain` | pass | 39 (70) | 16 | 1 s |
| `replace-indown` | partial | backup, In down, skip | f1 | `Safety` | pass | 8,855 (37,763) | 22 | 2 s |
| `replace-slowin-partial` | partial | backup, In slow, skip | f1 | `Safety` | pass | 114,889 (898,718) | 27 | 4 s |
| `replace-slowin` (deep) | lost | backup, In slow, skip | f1 | `Safety` | pass | 18,961,974 (148,514,716) | 34 | 307 s |
| `replace-live-slowin` | lost | backup, In slow, skip | honest | `Safety`, `Settles`, `SettlesChain` | pass | 462,620 (3,552,259) | 32 | 75 s |
| `midtenure-prefix` | up | midtenure | f1 | `OneHostPerTenure` | violated | 48,795 when found |  | 2 s |
| `anytarget-prefix` | partial | backup, any target | f1 | `OneHostPerTenure` | violated | 7,235 when found |  | 2 s |
| `noanchor-prefix` | up | backup, unanchored | f1 | `RelaysAgree` | violated | 853 when found |  | 1 s |
| `followexact-prefix` | partial | backup, exact follow | honest | `Settles` | violated | 289 when found |  | 1 s |
| `lostunread-prefix` | lost | backup, "unread" | honest | `Settles` | violated | 3,976 when found |  | 1 s |
| `lostexit-prefix` | lost | backup, no carry | f1 | `Settles` | violated | 101,257 when found |  | 4 s |
| `indown-prefix` | partial | backup, In down, no skip | honest | `Settles` | violated | 19 when found |  | 1 s |
| `replace-handoff2` | lost | backup, two handoffs, bridges asleep across the freeze | honest | `Safety`, `Settles2` | pass | 1,341,112 (7,164,804) | 38 | 199 s (6 workers) |
| `handoff2-w3-prefix` | lost | two handoffs, no `W3Fix` | honest | `Settles2` | violated | 449,228 when found |  | 66 s (6 workers) |
| `handoff2-w3b-prefix` | lost | two handoffs, no `RetireServes` | honest | `Settles2` | violated | 518,596 when found |  | 69 s (6 workers) |

### What TLC found

**A relay change applied mid-tenure lets two relays decide one tenure** (`midtenure-prefix`). The vote passes between E
and F. In, at F, posts its move to Rp, which its state names, and takes t+1 over unsigned. f1 posts an exit to C from E
to R, which the state at E names; h2, h3 and C's copy, still at E, read it first, h2 and h3 sign, and with f1's
signature C takes t+1 over too. Staging the change until the takeover (`replace-staged`, with replicas lagging the same
way) leaves R the only relay of every notice of t+1.

**A replacement naming another member splits the tenure** (`anytarget-prefix`). R reaches In and h1 only. In posts its
move; In and h1 read it, and In takes over unsigned. h2 and h3 find R lost; f1 posts a replacement naming C to Rp first;
h2 and h3 sign it, and with f1's signature C takes over. Naming `moving` makes a replacement and the old relay's
handoff give the same host, whichever a member saw (`replace-partial`).

**A relay taken up from an unanchored note follows a made-up log** (`noanchor-prefix`). f1 takes Rp up from a note it
signed, naming a tenure t+1 hosted by X; R decides In's move, In takes over, a bridge follows In, and Rp follows X.

**Bridges must follow the incoming member's host.exit of either kind** (`followexact-prefix`). R reaches In and h1. In
and h1 read In's move; h2 and h3 find R lost and take Rp's replacement to In, which they sign. In takes over by one of
the two, and the bridges that decided the other, following only the exact statement they decided, never follow In.

**Finding R lost must not depend on having read nothing from it** (`lostunread-prefix`). In posts its move; h1 and h3
read it; R stops before In reads it back. In can't take over by its move; h2 finds R lost and signs Rp's replacement,
but h1 and h3, having read a first notice, never find R lost, so the replacement never reaches two-thirds. With
"unsigned", a bridge that read In's move (which it didn't sign) signs the replacement to In, the same host.

**Signatures made on R must reach Rp** (`lostexit-prefix`; fixed by `Carry`). f1 posts an exit to C from F ahead of In's
move. Every member reads it first and signs it on R, and R stops before C collects the signatures: C can't take over,
and no member may sign again for t+1. With `Carry`, the members post the same signatures to Rp, C collects them there,
and a member that took Rp's replacement instead follows whichever takeover gathered the quorum, since two statements
of one tenure can't both gather it (`replace-live-faulty`, `replace-live-faulty-partial`).

**A replacement can't name another member, so an incoming member that is down needs the skip** (`indown-prefix`; fixed
by `SkipRepl`). In is down and R reaches only h1: the other members find R lost and sign the replacement to In, which
never serves. Naming another member would allow the split `anytarget-prefix` shows. With `SkipRepl` the members that
hold the replacement's certificate post and sign the committee's own skip, an exit of t+2 from the frozen log to C,
ordered by Rp after its replacement; C takes it over and every party follows (`replace-live-indown`). One host per
tenure holds with a faulty member (`replace-indown`), and with In up but slow, taking t+1 over by its move or the
replacement before, while or after the skip is signed and served (`replace-slowin-partial`, `replace-slowin`): no
other takeover of t+1 has the quorum beside the skip, since the skip is signed only by holders of the replacement's
certificate, and the members that followed In late move to the skip (`replace-live-slowin`).

**Members who missed In's move are stranded past a lost relay** (`handoff2-w3-prefix`; the farm's W3, fixed by
`W3Fix`, 847c67a). In posts its move and reads it back as R's first notice; its own member's bridge h1 follows In; R
stops before h2 and h3 read it. h2 and h3 hold F and find R lost, but can post no replacement of t+1 (every copy has
moved on to In's log), and no relay holds a notice of t+1 for them. In's term ends; h1 reaches F2 and posts Rp's
replacement of t+2 naming C, and signs it. h2 and h3, still at F, skip a notice of t+2 as not their next: one signature
of three, C never takes t+2 over. With `W3Fix` they take that notice, its base a checkpoint In signed past F, as
evidence that In served, carry their replicas to F2, follow In and sign; C takes t+2 over and all three follow it
(`replace-handoff2`, with every member that may sleep across the freeze doing so).

**Members asleep across the freeze never reach it once A retires** (`handoff2-w3b-prefix`; W3b, fixed by
`RetireServes`, 799a07a). h2 and h3 sleep from before the epoch end, their replicas at E. In takes t+1 over by its
move and A stops serving the swarm. h2 and h3 wake short of F: a bridge finds R lost only at the frozen log, so they
never do, and never reach `W3Fix`'s rule. h1 alone signs the replacement of t+2. With `RetireServes` A serves the
frozen log until t+2 is taken over, which needs their signatures, so they catch up to F, find R lost and go on as
above.

### What is not modelled

- Without `Handoff2`, one handoff: the switch's next handoff, decided by Rp, is the committee's ordinary one. With it,
  the second handoff is the one the farm's W3 and W3b findings needed, after In took t+1 over by its move and R was lost
  (`RMode` "lost", `Vote` "backup"), with honest members: no faulty notices of t+2, no move of t+2 to R (it is lost or
  not, the first notice of t+2 Rp orders is the replacement), and no exit or skip of t+2. How long a bridge waits
  before it finds R lost for t+2 is abstracted, as for t+1.
- The follow note's freshness: Rp takes R's decision from R's note after a staged change, as if the note is current.
  The design has each bridge keep R's note as of its last read, and a note showing a decision supersedes one that
  doesn't; a stale note at bootstrap is left to the code.
- Faulty members sign everything. A faulty member that withholds its signature can, with `Carry`, still leave the
  honest members split between the exit decided on R and the replacement, each short of two-thirds; with the faulty
  members' signatures counted, one side always reaches it.
- How a bridge that reads R learns of a takeover Rp ordered: `Follow` (with `Carry`) and `Follow2` let any bridge follow
  a quorum takeover, including one that never found R lost (with R "partial", the minority). The code has to give such a
  bridge a way to see the quorum (for instance by reading Rp's exit signatures while the log is frozen, as a standby's
  copy does).
- The skip's late winner in full: `Follow2` takes every bridge to the skip once C serves it, as `LateWinner.tla`'s rules
  do; the evidence rule (no skip signed once a notice shows the winner served) is abstracted to "a bridge that follows In
  signs no skip". `LateWinner.tla` checks those rules for one handoff.
- Restarts, witnesses (a checkpoint is final when signed), the hand-back to the outgoing host, file transfer and forced
  inclusion.

## Equivocate.tla

### What is modelled

Host A froze tenure t's log for In. In posts its host.move to the relay; f1 posts an exit to C from the same frozen
log. Each party acts on the first notice it is shown (`Act`): In takes over unsigned when that is its move (`TakeIn`);
a member shown the exit finds the handoff stalled and signs it (`Sign`), and C takes over once two-thirds signed
(`TakeC`); members follow the host their first notice names (`Follow`).

- `Lie`: the relay shows each party any order of the notices it holds; off, the order it received them in.
- `Witnessed`: the relay's mailbox is a log, and its checkpoints are cosigned by `Witnesses`, of which `FaultyW` are
  faulty and `WQ` make a checkpoint witnessed. An honest witness cosigns only a checkpoint that extends the last it
  cosigned (`Cosign`); a faulty one cosigns anything. A party acts on a first notice only once a witnessed checkpoint
  covers it and every entry before it.
- `Outage`: each honest witness may go down once (`Down`), cosigning nothing while down; with `Ends` it comes back
  (`Up`, weakly fair), without it it may stay down for good.
- `Successor`: the relay signs a follow note naming its decision of t+1 (`Note`): an honest relay its mailbox's first
  notice, a lying one any notice it holds. A successor relay Rp takes the swarm up from it (`TakeUp`) and follows the
  host the decision names once it serves (`RpFollow`). `NoteRule` is how Rp checks the decision: `trust` on the note's
  word, `included` when the notice is in a checkpoint the witness quorum cosigned, `first` when it is the first notice
  of such a checkpoint. `RpAgrees` says the decision Rp inherits is the first notice every party acted on;
  `RpFollowsTheMembers` that Rp never follows a host the members don't; `RpSettles` that Rp ends up following the
  members' host.

### Results

| Config | Lie | Witnessed | Witnesses (faulty), quorum | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|---|
| `equivocate-prefix` | yes | no | 3 (0), 2 | `OneHostPerTenure` | violated | 2,319 when found |  | 1 s |
| `equivocate` | yes | yes | 4 (1), 3 | `OneHostPerTenure` | pass | 26,027 (207,712) | 19 | 2 s |
| `equivocate-quorum-prefix` | yes | yes | 3 (1), 2 | `OneHostPerTenure` | violated | 17,835 when found |  | 2 s |
| `equivocate-live` | no | yes | 4 (1), 3 | `OneHostPerTenure`, `Settles` | pass | 6,791 (38,040) | 18 | 2 s |
| `equivocate-outage` | yes | yes, outages end | 4 (1), 3 | `OneHostPerTenure` | pass | 702,729 (6,169,474) | 24 | 7 s |
| `equivocate-outage-live` | no | yes, outages end | 3 (0), 2 | `OneHostPerTenure`, `Settles` | pass | 183,357 (1,263,574) | 24 | 10 s |
| `equivocate-outage-prefix` | no | yes, outages may last | 3 (0), 2 | `Settles` | violated | 62,895 when found |  | 4 s |
| `equivocate-note-trust` | yes | yes, note on its word | 4 (1), 3 | `OneHostPerTenure`, `RpFollowsTheMembers` | pass | 140,923 (1,258,265) | 21 | 5 s |
| `equivocate-note-trust-prefix` | yes | yes, note on its word | 4 (1), 3 | `RpAgrees` | violated | 3,045 when found |  | 2 s |
| `equivocate-note-included-prefix` | yes | yes, note's notice witnessed | 4 (1), 3 | `RpAgrees` | violated | 4,166 when found |  | 1 s |
| `equivocate-note-first` | yes | yes, note's notice witnessed first | 4 (1), 3 | `OneHostPerTenure`, `RpAgrees`, `RpFollowsTheMembers` | pass | 115,951 (1,040,034) | 21 | 5 s |
| `equivocate-note-first-live` | no | yes, note's notice witnessed first | 4 (1), 3 | as above, `RpSettles` | pass | 23,757 (150,719) | 21 | 6 s |

### What TLC found

**A lying relay splits a handoff** (`equivocate-prefix`). The relay shows In its own move first, and two members and C
the exit first. In takes t+1 over unsigned; the two members sign the exit, and with f1's signature C takes t+1 over
too. The handoff needs no signatures, so nothing bounds the side that follows In.

**Witnessing the mailbox closes it** (`equivocate`): every party acts on the first entry of a witnessed history, and
the honest witnesses cosign one history, so every party acts on the same first notice.

**Only if any two witness quorums share an honest witness** (`equivocate-quorum-prefix`). With three witnesses, one
faulty, and a quorum of two, the relay has w1 cosign the mailbox with In's move first and w2 the one with the exit
first; w3 cosigns both, and both are witnessed. A witness rule for the relay's log needs `2·WQ > |Witnesses| +
|FaultyW|`, as any witnessed log's does for one history.

**An honest relay's witnessed mailbox still settles** (`equivocate-live`).

**A witness outage delays a handoff and never splits it.** With the honest witnesses going down and coming back, a
lying relay still can't have two orders witnessed (`equivocate-outage`): a witness that is down cosigns nothing, which
helps no second history. With an honest relay and every witness able to go down, the swarm settles once they are back
(`equivocate-outage-live`); if two of three may stay down for good, the mailbox is never witnessed and the handoff
waits for ever (`equivocate-outage-prefix`), which is why the code doesn't fall back to the relay's unwitnessed order
after a bound: a lying relay would only have to keep its mailbox from the witnesses until it passed.

**A follow note's decision, taken on its word, can be one no member acted on** (`equivocate-note-trust-prefix`). The
relay's mailbox holds In's move, then the faulty member's exit; every party acts on the move; the relay signs a note
naming the exit, and the successor inherits it. It never follows a host the members don't (`equivocate-note-trust`):
only In serves t+1, and the successor waits for C, which never does. **Checking that the notice is witnessed doesn't
help** (`equivocate-note-included-prefix`): the exit is in the witnessed mailbox, behind the move. **Checking that it is
the first notice of a witnessed checkpoint does** (`equivocate-note-first`): every witnessed checkpoint begins with the
notice the parties acted on, and with an honest relay the successor follows their host (`equivocate-note-first-live`).
The design that gives a relay that check is in [relay-replacement.md](../../docs/rules-5/relay-replacement.md#a-follow-note-that-lies-about-its-decision).

### What is not modelled

- Witnessing delay: a notice takes effect once witnessed, which costs the time a witness round takes, not modelled.
- The relay's other duties under a witnessed mailbox (receipts, forced inclusion's order), which the same witnessed
  order covers: the code has a new host log the forced messages only from the witnessed mailbox, and wait for the ones
  it owes to be witnessed.
- A change of the witness rule: the model's witnesses are fixed. The code has a reader read the mailbox again under its
  replica's new rule; a frozen log takes no vote, so a tenure's first notice is read under one rule.
- Readers that ask the witnesses for their checkpoints directly, and the fork proofs readers keep: the model's
  parties act on a witnessed checkpoint however they come by it.

## Backup.tla

`Replace.tla` checks the members' side of a relay's replacement with the replacement relay as an ideal party that
decides by its first replacement. A soak froze a swarm for good while that model passed: the backup the
code runs isn't that party. It inherits the lost relay's decision from a note, keeps it across some restarts and not
others, and checks a post's proof against what it held when the post came in, outside its lock, then keeps the post
under the lock against what it holds by then. `Backup.tla` models that relay as `internal/relay` has it, step for step,
over two handoffs, with the swarm around it as the environment.

### What is modelled

Host A's log froze at F1 for In (`moving`); E1 is an earlier point of it. The relay R is lost for good. Its first notice
of tenure 1 (`RFirsts`) may be none, In's move at F1, or a member's exit (bob's) to In or to C from E1 or F1, which the
voters in `SignerSets` signed on R before it was lost. Bridges hold R's last follow note (`Notes`): honest, it decides R's
first notice (`first`) or nothing yet (`stale`); lying, a notice behind the first (`later`) or one no notice made
(`made`, In's move from E1). Three voters, two of them the quorum; no faulty member (`Replace.tla` has them). With
`LieFar`, R is faulty and, at any time and up to `MaxLies` times, takes the backup up from a note it made at a far
tenure (3, the model's stand-in for 1000) of a log X hosts that only R holds, deciding nothing, with a post whose proof
is of that log: R needs no member, since it makes that log's members up (`PostLie`).

| Model | Go (`internal/relay`) |
|---|---|
| `rp`: `on`, `t`, `s`, `dec`, `then`, `repl` | the backup's `trust` for the swarm: held at all, `Tenure`, `Host` and `Base` (the statement that began it), `Decided` (with `Served`), `Then`, `Replacing`; `src` says whether `Decided` came from R's note, the backup's own notice, or a certificate alone (`Carried`) |
| `mbox` | the notices (`host.failure`, `host.move`) in the backup's mailbox, in order; a notice is its statement and author, which fix its message id |
| `BootT`, `TakesUp`, `View` | `bootstrap` from R's note (`Replacing`, the note's `Decided`), `takesUp`, and `trustView` with the 409 retry (`needsBootstrap`) a bridge makes with the note; with `back`, `Waiting` (taken up from a note, no decision of its own notice), `Places` (the proof's log is one it follows or decided), `Asks` (the 409) and `Restore` (its own decisions restored onto a bootstrap) |
| `Send(n, p)` | `Submit` up to its drand read: `precheck`, `trustView`, `check` (`verifyProof`, `carried`, `checkCheckpoint`, `extendsBase`, the certificate) against the trust as it is now; the verdict (`succeeds`, the policy's relays) is kept in `fly` |
| `Apply(i)` | the rest of `Submit`, under the lock: the bootstrap's trust if it still takes the backup further, `keep`, then `decide` when no decision is held or the held one is an inherited exit (`lostExit`), else `decideSkip`'s served mark, then `decideNext` (`Then`); the notice appended |
| `Restart`, `CrashKeeping(i)` | the backup reopened on its folder: posts in flight fail, `trustLocked` drops a decision, served mark or `Then` whose notice the mailbox lacks (from `next`, but one R's note gave); a crash between `saveTrustLocked` and the mailbox append |
| `Plain(j)`, `PostRepl1`, `PostMove1`, `PostRFirst`, `PostMove2`, `PostExit2`, `PostRepl2` | members' posts with proofs of the log of tenure `j` they follow (`Lagging`: of one the swarm left): messages, the replacement when the backup holds none, In's move, bob's exit posted again, N's move, a member's exit to C when the handoff stalls (with the backup the swarm's relay), the replacement to N (with R still named); with `back`, a post the backup refuses is sent again with a proof of the log before (the bridge's proof under the host before) |
| `PostLie` | R's post to the backup with its note at a far tenure and a proof of that note's log |
| `TakeRepl`, `TakeCarried`, `InMove`, `Take2` | the swarm takes tenure 1 by the replacement (the voters that didn't sign R's exit, a quorum), by R's exit carried to the backup (its signers, a quorum), or by In's move read on R; tenure 2 by the first notice in the backup's mailbox the members act on (a move or exit with the backup the relay, a replacement with R still named) |

`Build0` and `UpgradeTo` set the code: `pre` (c97d19e, before 2ac3e0c), `lostexit` (2ac3e0c), `fixed` (2624fc9 to
d0dc885), `next` (6b5499c): `fixed` with the two changes this model proposed (below), which ended the two wedges it
found on `fixed`; `yields` (the relay red team, 856f2ee to b2013bc): an early note's replacement gives way to R's
decision of In's move ([The relay red team](#the-relay-red-team-an-early-note)); and `back`, the code since: the fix of a
lie at a far tenure ([below](#a-lie-at-a-far-tenure)). A restart may move the backup onto `UpgradeTo`, as the soak's
backup was restarted on 2ac3e0c. `NoteRule`, `Step1` and `FreshNote` are R3's (below); `LieFar` and `MaxLies` the far
lie's; `Crash` allows the crash between saving the trust and appending; `MaxFly` bounds posts in flight together and
`MaxRestarts` restarts and crashes.

### Properties

- `OneHostPerTenure`: no two members take tenure 1 (two statements of it can't both gather the quorum).
- `KeepsItsDecisions` (R1): the backup never replaces a decision its own notice made (`own` keeps the first of each
  tenure, with `back` a `Then` among them); a decision it inherited is not its own. `ReplacesByTheFirst` (R1's
  exception): the decision of tenure 1 it makes, in place of an inherited exit (`lostExit`) or of nothing, is its
  mailbox's first replacement.
- `FollowsTheSwarm` (R2): the tenure the backup follows is one the swarm took, from the base it took it from.
  `DecidesTheMembersTenure` (R2 for decisions): once the backup is the swarm's relay, its own decision of tenure 2 is
  the statement the members took. A replacing backup may hold a decision of tenure 2 that a notice made as if it were
  the relay (a `Then` decided against the replacement of tenure 1 and kept when it follows a carried exit of the same
  log origin); it then follows the members' replacement as carried, so only liveness matters there.
- `HandoffsProceed` (liveness, under `Fairness`: strong for members' posts and the notices a handoff needs, and for
  each member's replacement on its own, as a bridge posts it on finding R lost whatever else is posted; weak for
  keeping a post and for a takeover the quorum signed; none for In's move, restarts, crashes, lagging posts or R's
  lies): the swarm hands on twice and the backup follows it. Without the per-member fairness, TLC finds a lasso in
  which In's move of tenure 2, refused again and again under `Step1 = "extended"`, is all the fairness on the notice
  posts taken together ever takes, while the members' replacement is never posted.
- `NotWedged`, a safety check of what `HandoffsProceed` needs of every state, which TLC checks on the whole state
  space: `TakesTheNextLog` (once the swarm took a tenure past the one the backup follows, the backup takes a post with
  a proof of the next tenure's log), `NeverTwoBehind` (the swarm doesn't take tenure 2 while the backup is before
  tenure 1; with `back` it may, since a post in flight with R's note takes a waiting backup back, and members then send
  a proof of the log before, which `TakesTheNextLog` has it take) and `TakesTheSwarmBack` (a backup ahead of the swarm,
  where only R's far lie puts it, takes a post with a proof of the swarm's latest log, or of the log before it).
- R3: `InheritsTheFirst` (the backup inherits only R's first notice) and `OwnNoteFirst` (the backup's own decision is
  the first notice of its tenure in its mailbox, as R3's check of the backup's own note will need).

### Results

TLC v1.7.4 on a 16-core Linux VM: the liveness configs with 14 workers, the rest with 6, and the rows from
`backup-safety` to `backup-stalenote-prefix` again with 12 once the code took `next` (the model itself didn't change, so
the other rows stand). `backup-live`, `backup-r3-first` and the far configs were checked once the far lie was
modelled, with 14 workers: the first two on the code's build and rule (`back`, `NoteRule = "first"`,
`Step1 = "extended"`) and the per-member fairness on the replacement; the configs on other builds give the counts they
gave before. A member's post binds its views with `\E` over a singleton (`SendWith`): TLC doesn't cache a `LET`'s value
when it evaluates a fairness condition's `ENABLED`, and the liveness configs with a lie ran at a few states a second
before; the binding changes no state and makes every liveness config here run in seconds (`backup-live` took 498 s
without it, `backup-r3-drop` 16 s now). TLC checks liveness here at about 10,000 distinct states a minute against
millions for safety, so the liveness configs are smaller, `NotWedged` carries the large state spaces, and
`backup-live-fly` runs only when named. A counterexample's "when found" count varies with the workers.

| Config | Build | What | Checks | Result | Distinct states (generated) | Depth, or states in the counterexample | Time |
|---|---|---|---|---|---|---|---|
| `backup-safety` | next | every first notice and signer set, honest notes, two posts in flight, two restarts or crashes, lagging posts | `Safety` | pass | 2,857,088 (11,718,703) | 23 | 27 s |
| `backup-next` | next | the same | `Safety`, `NotWedged` | pass | 2,857,088 (11,718,703) | 23 | 28 s |
| `backup-live` | back (the code) | every first notice and signer set, honest notes, one post in flight, one restart | `Safety`, `HandoffsProceed` | pass | 25,784 (51,958) | 17 | 19 s |
| `backup-live-fly` (deep) | next | R's exit from E1 signed by bob or by the quorum, two posts in flight | `Safety`, `HandoffsProceed` | pass | 88,400 (203,270) | 21 | 850 s |
| `backup-wedge-prefix` | fixed | as `backup-safety`, one post in flight | `TakesTheNextLog` | violated | 5,107 when found | 6 | 1 s |
| `backup-live-prefix` | fixed | R's first notice In's move, one restart | `HandoffsProceed` | violated | 680 | 8 (a lasso) | 5 s |
| `backup-behind-prefix` | fixed | as `backup-safety`, no restart | `NeverTwoBehind` | violated | 23,066 when found | 7 | 2 s |
| `backup-inherited-prefix` | pre | bob's exit from E1, signed by him alone | `HandoffsProceed` | violated | 1,128 | 7 (a lasso) | 2 s |
| `backup-twice-prefix` | lostexit | as `backup-safety`, one restart, no crash | `KeepsItsDecisions` | violated | 19,151 when found | 6 | 1 s |
| `backup-soak-prefix` | pre, restarting onto lostexit | bob's exit from E1, signed by him alone | `KeepsItsDecisions` | violated | 3,819 when found | 10 | 2 s |
| `backup-stalenote-prefix` | fixed | In's move, a stale note, no `FreshNote` | `HandoffsProceed` | violated | 304 | 5 (a lasso) | 3 s |
| `backup-r3-trust-prefix` | fixed | lying notes, on their word | `InheritsTheFirst` | violated | 30 when found | 3 | 1 s |
| `backup-r3-drop` | next | lying notes dropped, no move by R | `Safety`, `InheritsTheFirst`, `HandoffsProceed` | pass | 33,656 (68,199) | 17 | 182 s |
| `backup-r3-drop-prefix` | next | a note lying about In's move, dropped | `HandoffsProceed` | violated | 304 | 5 (a lasso) | 3 s |
| `backup-r3-first` | back (the code) | lying notes, R's witnessed first notice in their place, In's move among R's first notices | `Safety`, `InheritsTheFirst`, `HandoffsProceed` | pass | 20,140 (40,863) | 17 | 13 s |
| `backup-r3-step1-off-prefix` | fixed | no step 1 | `OwnNoteFirst` | violated | 93 when found | 7 | 1 s |
| `backup-r3-step1-prefix` | fixed | step 1 as designed | `OwnNoteFirst` | violated | 221 when found | 5 | 1 s |
| `backup-r3-step1` | next | step 1 extended, one restart | `Safety`, `OwnNoteFirst` | pass | 835,292 (2,477,832) | 22 | 14 s |
| `backup-early-prefix` | next | `EarlyNote`: In's move, an early replacement at the backup | `TakesTheNextLog` | violated | 215 when found | 4 | 1 s |
| `backup-early` | yields | `EarlyNote`, every first notice and signer set, two posts in flight, one restart or crash, lagging posts | `Safety`, `NotWedged` | pass | 1,977,780 (7,291,848) | 22 | 20 s |
| `backup-far-prefix` | yields | `LieFar`: R's note at a far tenure, R's first notice none or In's move | `TakesTheSwarmBack` | violated | 169 when found | 3 | 1 s |
| `backup-far` | back (the code) | `LieFar`, two lies, every first notice and signer set, two posts in flight, one restart or crash, lagging posts | `Safety`, `NotWedged`, `InheritsTheFirst`, `OwnNoteFirst` | pass | 8,089,227 (33,361,433) | 29 | 105 s |
| `backup-far-live` | back (the code) | `LieFar`, two lies, R's first notice none, In's move, bob's exit to In from E1 or to C from F1, signed by none or bob, one post in flight, no restart | `Safety`, `HandoffsProceed` | pass | 10,055 (15,994) | 20 | 148 s |

### What TLC found

**Before 2ac3e0c the backup kept the lost relay's exit and froze the swarm** (`backup-inherited-prefix`, the soak's
first bug). R's first notice is bob's exit to In from E1, which only bob signed, and the note carries it. The backup
takes the swarm up holding it; the members find R lost, bob posts the replacement, the voters that didn't sign the
exit (founder and alice) sign it, and In takes tenure 1 over by its certificate. The backup kept the replacement without deciding it (it held a decision), and checks every
proof of In's log against the exit: same target and tenure, so the same log origin, but a base the log doesn't
extend. Every post is refused and nothing moves it, for good. From 2ac3e0c the replacement decides in place of the
inherited exit (`lostExit`), and a proof that doesn't fit the decided statement is tried as a carried takeover.

**Before 2624fc9 the backup decided a tenure twice** (`backup-twice-prefix` on 2ac3e0c, `backup-soak-prefix` the
soak's path). In `twice`, R's exit to In from F1 gathered the quorum and In took tenure 1 by it; the note is stale, so
the backup holds no decision. bob's and alice's replacements of tenure 2 come in together, each with a proof of In's
log, which shows tenure 1 by its certificate alone (carried). The first moves the backup to tenure 1 and its notice
decides tenure 2; the second, checked before that, follows tenure 1 again, which undoes the decision, and its notice
decides tenure 2 a second time: `KeepsItsDecisions` fails, and the backup's note names a notice that isn't the first of
its tenure. In `soak`, the backup runs the build before 2ac3e0c, keeps the replacement undecided under bob's exit, and
restarts (onto either build; the soak's was restarted onto 2ac3e0c), which drops the exit, whose notice its mailbox
doesn't hold; N's move and alice's exit to C, in flight together with proofs of In's log by the replacement's
certificate alone, then decide tenure 2 one after the other: the members take the first, the backup keeps the second. From 2624fc9 a carried takeover moves the backup only while it
is the next tenure.

**A restart drops the move the backup inherited, and a replacement then wedges it** (`backup-wedge-prefix`, on `fixed`,
the code from 2624fc9 to d0dc885). R's first notice is In's move, which In read and took tenure 1 over by before R was
lost; the note carries it, and the backup takes the swarm up holding it. The backup restarts before any proof of In's
log reaches it: `trustLocked` drops the decision, since its notice is in R's mailbox, not the backup's. A member that
missed R's move finds R lost and posts the replacement, which now decides tenure 1 (the backup holds no decision). In's
log, which its move began, carries no certificate: the backup checks it against the replacement (same origin), which
needs one, finds no carried takeover (no certificate) and answers no 409 (it holds a decision). It refuses In's log for
good. `backup-live-prefix` finds the same lasso for `HandoffsProceed`. Before the replacement came, a proof of In's log
would have been answered 409, and the note's bootstrap would have restored the move (`takesUp`); the restart that
dropped it is the 2624fc9 soak's own (the commit says the restart dropped the lost relay's exit).

**A post checked against the inherited exit, kept after the replacement replaced it, doesn't move the backup**
(`backup-behind-prefix`, on `fixed`). R's exit to In from F1 gathered the quorum, and In took tenure 1 by it. bob's
replacement of tenure 1 and his replacement of tenure 2 come in together, the second with a proof of In's log, which
fits the inherited exit. The first is kept: it decides tenure 1 in place of the exit (`lostExit`). The second's verdict
names the exit, which isn't the decision any more and isn't carried, so `keep` drops it; its notice shows In served and
decides tenure 2 as a `Then`. The members take tenure 2 by that replacement, and the backup is still before tenure 1: it
can't take N's log (no carried takeover two tenures on, no 409 while it holds a decision). In the model no member posts
a proof of tenure 1's log after that; in a swarm the replacement's signers post their signatures to the backup with
such proofs before N can collect the certificate, and any of them checked after the replacement decided moves the
backup (carried). So the wedge needs every such post checked before the replacement decided, which the model's two
posts in flight stand for; it is narrow, and real, as the replay below shows on the Go relay.

**The changes this model proposed, now the code's** (`next`, `backup-next`, `backup-live`, `backup-live-fly`): a
restart keeps a decision taken over from R's note (`trustLocked` drops only a decision of the backup's own notice), and
`keep` follows a verdict that shows a takeover by the quorum's certificate (checked against its base's state root) of
the next tenure as it follows a carried one, though the decision it was checked against was replaced meanwhile. Two
statements of one tenure can't both gather the quorum, so following it is as safe as a carried takeover. With both,
`NotWedged` holds on 2.9 million states and `HandoffsProceed` on the liveness configs. The Go relay tells a decision R's
note gave by the note itself, the last of the pedigree it keeps (the same notice deciding the same tenure), with no new
state; it keeps the note's skip, `Then` and served mark across a restart by the same rule, which the model, whose note
carries a decision alone, doesn't reach: dropping an inherited `Then` would leave the backup the same wedge a tenure
later. And it leaves a verdict of the decided skip as it is, since a carried takeover moves the backup only to the next
tenure, and the skip's is the one after.

**A stale note costs the move's log** (`backup-stalenote-prefix`, `FreshNote` off). In took tenure 1 over by its
move; the note bridges kept predates R's decision. The backup decides the replacement and refuses In's log, which
carries no certificate. R3's step 5 (a bridge fetches the note after a read that took entries) is what makes the note
carry every decision a member acted on, and the witnessed-notes evidence gives the backup R's first notice whatever the note says;
with either, `backup-live` passes.

### R3: a follow note's decision is the witnessed mailbox's first notice

`NoteRule` is how the backup takes the note's decision: `trust`, on its word (e1e33b1); `drop`, only when it is R's
witnessed first notice, else none (the design as first written); `first`, R's witnessed first notice whatever the note
says, from the evidence a bridge that acted on it sends with the bootstrap (the witnessed-notes work, built while this was
written: `inheritWitnessed` takes that notice in place of a note's decision that isn't it, and
keeps the note as a fork proof). `Step1` is the design's step 1 at the backup, and `OwnNoteFirst` the design's evidence
(ordinal 0) applied to the backup's own note, which its own successor will check.

- `backup-r3-trust-prefix`: on the note's word, a lying R's later notice (In's move behind bob's exit) is inherited:
  `InheritsTheFirst` fails.
- `backup-r3-drop`: with `drop`, `Safety` and `InheritsTheFirst` hold with lying notes, and the swarm hands on whenever
  the members took tenure 1 through the backup. `backup-r3-drop-prefix`: when they took it by In's move, which needs no
  signature and which only the note can give the backup, a lie about it leaves the backup nothing to follow In's log
  by, for good.
- `backup-r3-first`: with `first` (the witnessed-notes rule), `Safety` and `InheritsTheFirst` hold and the swarm hands on with every first
  notice R may have left, In's move among them, and every note, honest or lying: the evidence gives the backup the move
  the members took. **Where the rules differ**: refusing a lie and taking nothing in its place (`drop`) leaves the
  move's case open; its substitution closes it, as long as some bridge that acted on R's first notice sends its
  evidence (the members that followed the move did, after R3's step 5).
- `backup-r3-step1-off-prefix`: without step 1 (e1e33b1), In's move, which a replacing backup keeps and doesn't decide,
  is the first notice of tenure 1, and the replacement that decides comes second: an honest backup's note fails R3's
  check of it.
- `backup-r3-step1-prefix`: with step 1 as the design words it (refuse a notice that decides nothing while the relay
  holds no decision of its tenure; the witnessed-notes `decidedUpTo` is the same), bob posts his exit to the backup again while it
  holds that exit from the note; it is kept, since the backup holds a decision of tenure 1, and the replacement that
  then replaces the inherited exit (R1's one exception) is the second notice of its tenure. **R3's evidence and R1's
  exception collide**: the backup's own decision can never be shown at ordinal 0, and the first notice a bridge's
  evidence shows a successor of the backup is the one the backup kept and didn't decide (bob's exit), not the
  replacement the members acted on. Step 1 must also refuse while the held decision is an inherited exit the first
  replacement may replace.
- `backup-r3-step1` (`Step1` "extended": that, and refuse a notice of a later tenure that decides no `Then` while none
  is held, as the witnessed-notes `decidedUpTo` does): `OwnNoteFirst` holds, also with a restart.

### The relay red team: an early note

The model takes the backup up from one note, R's last. The relay red team ([red-team-relay.md](../../docs/rules-5/red-team-relay.md))
found the backup wedged when it holds two of one tenure: a member whose link to R failed while the others still read R
finds R lost, takes the backup up from the note it kept, from before R decided In's move, and posts the replacement,
which the backup decides; the others read In's move on R, and In takes tenure 1 over by it, unsigned. With `EarlyNote`
that member's post (`PostReplEarly`) takes the backup up from `EarlyT`, R's note without its decision, and the fly
record carries the note a post took the backup up from. On `next`, `backup-early-prefix` finds the wedge in four
states: the early replacement, In's move, the backup keeping the replacement; then the backup takes no proof of In's
log, which carries no certificate, and R's note can't take it further, since it holds a decision of its own at that
tenure. The build `yields` is the code since: the backup's own replacement gives way to R's decision of In's move at the
same tenure, target and base (`Yields`, `decision.yields`), and the backup asks for R's note on a proof of a tenure past
the one it follows. `KeepsItsDecisions` allows exactly that. `backup-early` passes `Safety` and `NotWedged` on it. The
trace replay draws no early note (`BackupTrace.tla` doesn't take `PostReplEarly`); the Go relay's
`TestBackupsOwnReplacementYieldsToTheHandoffTheSwarmTook` runs the counterexample.

### A lie at a far tenure

The relay red team left one way a faulty R freezes the swarm for good on its own: R signs a note at a tenure far past
the swarm's, of a log a key of its own hosts with no witness, naming the backup, and takes the backup up from it with a
post whose proof is of that log, at any time before the members need the backup. A note's tenure, host, log and
witness rule stand on its word, and nothing short of replaying the swarm's tenures tells R's made-up log from the
swarm's (witnesses cosign any log a list names first, under the note name its key gives). `LieFar` models it: R's post
(`PostLie`) takes the backup to tenure 3 of X's log, at any point and up to `MaxLies` times.

On `yields`, `backup-far-prefix` violates `TakesTheSwarmBack` in three states: the lie, and then a backup that holds
tenure 3 refuses every member's proof of the swarm's log (401: a tenure below its own, not past it) and takes R's honest
note of tenure 0 no more (`takesUp` takes only a later tenure). Members can't take it back, and at the frozen log there
is no relay after it.

`back`, the code since, bounds what the far note can do instead of telling it from an honest one. A backup that waits on
a note (`Waiting`: taken up from one as the replacement, holding no decision its own notice made) asks for a note (409)
on any proof it can't place, whatever tenure the proof claims, and a note with which the post is admitted takes it up,
whatever its tenure (`TakesUp`'s third case). R can take it away again as often as it lies; each member's post takes it
back. What a lie can't take away is what the backup's own notices decided, which survive every bootstrap: `Restore`
puts its own decision of the note's next tenure back in place of the note's (unless it gives way to In's move, as
`yields` has it) and its own decision of the tenure after as its `Then`, and `Follow` puts its own decision of the next
tenure back when no `Then` is kept. And members whose post the backup refuses send it again with a proof of the log
before (a bridge's proof under the host before), which moves a backup that R's note left two tenures behind the swarm
on in two posts. TLC found three more things the fix needs before `backup-far` passed:

- A notice the backup checked against R's note and kept once the lie had taken it away decided nothing (a notice of
  tenure 1, behind the far tenure) and stood ahead of the replacement the backup decided once back:
  `ReplacesByTheFirst` and `OwnNoteFirst` failed. A backup that waits on a note now refuses a notice of a tenure no
  later than the one it follows that decides nothing (`Step1`'s refusal, extended); its member posts it again and it is
  kept once the backup is back.
- A `Then` the backup's own notice decided was lost to a lie, and the backup decided a second notice of tenure 2 once
  back: `OwnNoteFirst` failed. Its own `Then`s survive the bootstraps too (`own` records them under `back`).
- A post in flight with R's note takes a waiting backup back from a tenure another post moved it to, which can leave it
  two tenures behind the swarm for a post: `NeverTwoBehind` doesn't hold on `back`, and `TakesTheNextLog`, which does,
  is what the members' proof of the log before needs.

`backup-far` passes `Safety`, `NotWedged`, `InheritsTheFirst` and `OwnNoteFirst` with two lies at any point, every first
notice and signer set, a restart or a crash, lagging members and two posts in flight; `backup-far-live` passes
`HandoffsProceed` with two lies at any point, on fewer first notices: with every first notice and signer set, TLC's
liveness check slowed to hundreds of states a minute past 17,000.

### Trace validation

`BackupTrace.tla` labels each state with the step that led to it (`step`) and records whether the backup would take a
post with a proof of each tenure's log the swarm took (`acc`). `internal/relay/backup_trace_test.go` replays a behavior
on a real backup relay (`Open`, `Submit`, its trust file and mailbox), in-package, with the swarm's logs, notices, proofs
and certificates made by the relay tests' `world`:

| Model | The replay |
|---|---|
| `Init` | the lost relay (a real one) takes the swarm through A's log: alice's ticks, bob's exit at E1 when `rfirst` is one, the freeze for In at F1, then R's first notice at F1; R's follow note taken before that notice (`stale`) or after (`first`) |
| `Send(n, j)` | `Submit` in a goroutine, with the note's bootstrap when `boot` says the bridge sent it: a member's message, or the notice's message (the same message each time), with a proof of tenure `j`'s log (the log before the one the member asked for, when the backup refused that), its certificate and base note, and the leaves of the state at the notice's base. The relay reads drand through a client of the post's own whose transport holds the read: the replay waits until the post is there, its proof checked |
| `Lie` | the lost relay's post with a note it signed at a far tenure, of a log a key of its own hosts, and a proof of that log |
| `Apply(i)` | lets post `i`'s drand read answer, and waits for its `Submit`, which must succeed |
| `Restart` | fails the reads in flight (their `Submit`s must fail) and opens the backup again on its folder |
| `Take(s)` | the target's log carried over from `s`'s base (`takeOver`), with `s`'s certificate signed by the voters the model's quorum names; tenure 1's log then ticks and freezes for N |

After each step it compares, under the relay's lock: whether the backup holds the swarm, its tenure, host and base,
its decision (tenure, target, base and notice), `Then`, served mark and `Replacing`, the mailbox's notices in order, and
whether `trustView` and `check` (with the 409 retry) take a proof of each tenure's log the swarm took. Posts in flight
are any of them, kept in any order: each reads drand through its own client, so no read waits on another's.

Results, on a 16-core Linux VM:

- **The far lie** (`back`, the code since; `trace/backup.cfg` now has the code's rule, `NoteRule = "first"`,
  `Step1 = "extended"`, and one far lie): 500 fresh behaviors (seeds 2 to 6, 30 steps each) replay with no divergence, in about
  45 s per hundred. Of them 434 send R's far note, 325 see it take the backup up and every one of those sees a member's
  post take it back, 232 holding the backup's own decision again; 18 see a post in flight take a waiting backup back to
  an earlier tenure; 497 keep two posts out of order, all restart the backup, 89 replace an inherited decision, 4 reach
  a `Then`, and 375 see the backup follow tenure 2; tenure 1 is taken by the replacement in 339, a carried exit in 142
  and In's move in 19, and tenure 2 by an exit, a move or a replacement in 163, 144 and 158.
  `internal/relay/testdata/traces/backup` keeps five of them, drawn from `trace/backup.cfg` as it stands: four with the
  lie (one reaching a `Then`, one with tenure 1 taken by In's move, one a post in flight takes back to tenure 0, one
  replacing an inherited decision) and one without. With the waiting relay's fix taken out (`takesUp`'s third case and
  its 409), the four with the lie diverge where the lie is kept: the relay takes no proof of the swarm's log.
  `trace/then.cfg` (the code's rule, no lie) finds a `Then` the backup follows again, in 10 states (about 130,000
  distinct states when found, 9 s with 14 workers): bob's exit to In from F1 gathered the quorum and In took tenure 1 by
  it; a post with a proof of In's log moves the backup to tenure 1, and one in flight since before, with R's note and a
  proof of A's log, takes it back to tenure 0 (it waits on the note and can't place A's log); bob's replacement of
  tenure 2, checked at tenure 1, then decides a `Then` against the exit R's note gave, which the backup follows once the
  next post moves it to tenure 1 again. Kept as `then.trace`, it replays on the Go relay, which follows that `Then` as
  the model does.
- **7ea3960 to b2013bc** (`next`, then `yields`, with witnessed notes): the kept behaviors were drawn under
  `NoteRule = "first"` and `Step1 = "extended"` from scratch copies of `trace/backup.cfg`, which still said the rules
  before, and 400 fresh behaviors of seeds 2 to 5 replayed with no divergence.
- **6b5499c** (the code since the wedges' fix, the model's `next`): 500 fresh behaviors (`trace/backup.cfg`, seeds 2 to
  6, 30 steps each) replay with no divergence, in about 33 s per hundred. Of them 495 keep two posts out of order, all
  restart the backup, 111 replace an inherited decision, 437 see the backup follow tenure 2; tenure 1 is taken by the
  replacement in 341, a carried exit in 142 and In's move in 17, and tenure 2 by an exit, a move or a replacement in
  169, 163 and 159. In 32 a restart keeps a decision the backup took over from R's note, and in one a post checked
  against the inherited exit, kept once the replacement replaced it, moves the backup by the exit's certificate: on
  d0dc885 exactly those 33 diverge, the 32 at the restart (the relay drops the decision the model keeps) and the one at
  that post. `internal/relay/testdata/traces/backup` kept four of the 500, which `TestBackupTraces` replayed in under
  two seconds, under the race detector too: that one, and three whose restart keeps the note's decision, with tenure 1
  taken by In's move, by the replacement before an exit of tenure 2, and by the replacement before N's move. On `next`
  no behavior of the model reaches a `Then` the backup follows: `trace/then.cfg` passes (`NoThenFollowed` on 2,982,536
  states, 12 minutes with 2 workers), since a verdict gone stale was the model's one way to one; `next_test.go` covers
  the relay's `Then` on a proof of the frozen log, which the model's posts don't make.
- **e1e33b1** (`fixed`): 500 behaviors the same seeds drew on `fixed` replayed with no divergence, and a `Then` TLC
  found (`then.cfg`, a verdict gone stale) too. The hundred of seed 2 diverge on the builds before 2624fc9: 40 on
  c97d19e and 6 on 2ac3e0c, each first where a post the backup keeps makes a decision the model's doesn't.
- **The prefix counterexamples** (`internal/relay/testdata/traces/backup-prefix`, each TLC's counterexample from
  `BackupTrace.tla` under the config of its name in `trace/`), replayed on four builds with `OAS_TRACE_FILE`:

  | Behavior (model build) | c97d19e (before 2ac3e0c) | 2ac3e0c | e1e33b1 to d0dc885 | 6b5499c |
  |---|---|---|---|---|
  | `inherited-prefix` (pre): the backup keeps R's exit, refuses In's log | replays | diverges at state 3: the replacement decides tenure 1 at entry 7, the model keeps the exit at entry 3 | diverges at state 3, the same | diverges at state 3, the same |
  | `twice-prefix` (lostexit): tenure 2 decided twice | replays | replays | diverges at state 6: the relay keeps bob's notice, the model decides alice's | diverges at state 6, the same |
  | `wedge-prefix` (fixed): a restart drops the inherited move | replays | replays | replays: the Go relay refuses In's log | diverges at state 4, the restart: the relay keeps In's move, the model drops it |
  | `behind-prefix` (fixed): a stale verdict leaves the backup behind | diverges at state 5: the relay keeps R's exit, which no replacement replaces before 2ac3e0c | replays | replays: the Go relay stays before tenure 1 | diverges at state 6: the relay follows tenure 1 by the exit's certificate and decides tenure 2 by bob's replacement, the model stays before tenure 1 |

  So each fix shows on the Go code where the model puts it, and both wedges the model found on e1e33b1 were the Go
  relay's, from when the backup was built and from 2ac3e0c (which let a replacement replace an inherited exit), until
  6b5499c.

### Where the model and the code differ

- **Signatures and messages are posts the model folds together.** A member's `exit.sign` and its messages are `Plain`
  posts: the backup keeps no state of them but what their proofs move. Quorums are the voters' choice at `Init`
  (`SignerSets`), not signatures the backup collects; the backup never checks a quorum except in a certificate.
- **The backup's mailbox is one witnessed order**, which the members and the backup both read: a correct witness
  quorum is assumed, as `Equivocate.tla` shows it gives one history and a witness outage only delays it. Liveness is
  for a correct backup with such a quorum.
- **The members are one environment.** They take tenure 2 by the first notice in the backup's mailbox they act on,
  and gather a quorum on it at once; the committee's own rules for a stalled handoff are `formal/committee`'s.
- **One relay each side**: R's mailbox is its first notice and one behind it; R is lost before the backup takes the
  swarm up, but may still post to it (`LieFar`). A backup named by a voted change (`Inherited`), skips (`Skip`,
  `decideSkip` past its served mark), a `Then` decided after a skip, and a backup of the backup are not modelled. So a
  note that lies about its `skip` (the relay red team's second open item) isn't expressible here; nor is which swarms
  stamp notice ordinals (the third: from a rules-4 genesis once a verified proof's policy names a committee), since the
  model is rules-agnostic and its R and backup stamp, as R3 needs.
- **The far lie** is one note at tenure 3 deciding nothing; the code's lie is any note a relay of the pedigree signs.
  The members send R's last honest note after a 409, as bridges that still hold it do; a bridge that already reads the
  backup sends the backup's own note it kept, which the model's `Restore` stands for. Posts the lie's log admits, R's
  own, other than the one that takes the backup up, change nothing the model tracks.
- **Proofs** are of a log, its base and certificate; ticks, freshness (`MaxProofLag`), the member cache and the
  witness quorum on checkpoints are taken as the code checks them for an honest member. A crash between saving the
  trust and appending is the model's alone (`Crash`), not replayed.
- **R3 is the code**: witnessed notes (7ea3960) built `NoteRule = "first"` and `Step1 = "extended"`, which
  `trace/backup.cfg`, `trace/then.cfg`, `backup-live`, `backup-r3-first` and the far configs now set; the replay
  witnesses the lost relay's mailbox and sends the bridges' evidence in each bootstrap. `FreshNote` stands for a bridge
  fetching the note after a read that took entries.

## Running

```sh
formal/relay/check.sh                    # every config but the deep ones (replace-slowin, backup-live-fly)
formal/relay/check.sh replace-lost       # one
TLC_OUT=/tmp/tlc formal/relay/check.sh   # keep the logs
```

It needs Java (checked with 21) and curl; it downloads TLA+ tools v1.7.4 and checks its digest. The backup relay's
trace validation (`docs/testing.md` has the options):

```sh
go test -run TestBackupTraces ./internal/relay/                     # the kept sample
OAS_TRACES=100 go test -run TestBackupTracesTLC ./internal/relay/   # fresh behaviors from trace/backup.cfg
OAS_TRACE_FILE=$PWD/internal/relay/testdata/traces/backup-prefix/wedge-prefix.trace \
  go test -run TestBackupTracesTLC ./internal/relay/                # one behavior, here a counterexample
```
