# Replacing the relay, and a relay that lies, in TLA+

Two models for the relay of a rules-5 committee swarm ([relay-replacement.md](../../docs/rules-5/relay-replacement.md)):

- `Replace.tla`: one handoff while the swarm's relay changes, by a voted change or because the relay is lost for good.
  It checks that the rules keep one host per tenure and one relay ordering each tenure, and that a swarm whose relay is
  lost moves on to its replacement.
- `Equivocate.tla`: one handoff whose relay shows different members different first notices. It shows the split a
  lying relay causes without a witnessed mailbox, that a relay whose mailbox is a witnessed log can't cause it, and
  that a witness outage delays the handoff without splitting it. With a successor relay taken up from the relay's
  follow note, it shows what a successor must check of the note's decision to inherit the one the members acted on.

TLC checks both at small bounds with `check.sh`. Each `*-prefix` config keeps a counterexample: a rule the design needs,
shown by turning it off, or a residual the design leaves.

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

### Results

Four members, one faulty, unless the config says honest (three members); `Minority` = {h1}; at most two notices per
relay. Every design config sets `Carry`; the skip configs set `SkipRepl`. TLC v1.7.4 on a 16-core Linux VM, auto
workers for the configs before the skip's and six for those; `replace-slowin` runs only when named, and `check.sh`'s
default set takes about four and a half minutes with six workers.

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

### What is not modelled

- One handoff: the switch's next handoff, decided by Rp, is the committee's ordinary one.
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

## Running

```sh
formal/relay/check.sh                    # every config
formal/relay/check.sh replace-lost       # one
TLC_OUT=/tmp/tlc formal/relay/check.sh   # keep the logs
```

It needs Java (checked with 21) and curl; it downloads TLA+ tools v1.7.4 and checks its digest.
