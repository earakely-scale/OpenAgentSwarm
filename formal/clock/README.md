# Rules 4's clock and drawn reviewers, in TLA+

`ClockDraw.tla` models how a rules-4 swarm's clock moves and what waits on it: drand publishing rounds, the host's
ticks (an honest host, one late on what it owes, or an adversary within the rules), submissions whose review draws the
next tick schedules, the draws and fallback draws, the open round, reviews by drawn or open reviewers, a lazy proposal
with an objection and finality, and one bridge that applies the log and raises FROZEN CLOCK and TICKS LAG
([docs/rules-4.md](../../docs/rules-4.md), "Drawn reviewers"). With `Audit` it also models rules 5's sealed review
("Rules 5's sealed review" below). TLC checks it at small bounds with `check.sh`. Each counterexample it found in the
code is kept reachable under a `PreFix…` flag, as `formal/exit` does.

## What is modelled

Time is drand's latest round, `drand`, which only goes up by one, and the swarm's round, `round`, its last tick's.
"Knowing a round's randomness" is drand having published that round; the randomness itself isn't modelled, and a
draw picks any candidate not drawn yet, as `DrawReviewer`'s hash is uniform over them.

| Action | Go |
|---|---|
| `Advance` | drand publishing its next round. An honest host acts within `HostLag` rounds of what it owes (`Owed`): a submission sent to it, a draw to schedule, a deadline published, an interval tick |
| `Send(t)`, `LogSubmit(t)` | a member signs a `task.submit` when drand is at `sent`, naming `seen_round` (drand's latest, or with `LieLow` any round it read); the host logs it (`Swarm.append`, `State.submit`, `startDraw`: the candidates fixed, the rounds not yet) |
| `HonestTick` | `Host.Run` and `Swarm.tick`: a deadline published (`nextWake`, `NextDeadline`, at once for an unscheduled draw), the interval while entries were logged or `NeedsTick`, and since the fix a stale swarm before a member's entry (`Swarm.freshen`); always at `TickRound(drand)` |
| `AdvTick(r)` | a host ticking at any round the rules take: not back (`State.tick`), not past a pending draw round (`checkDrawTick`), and one drand has published |
| `DoTick(r)` | `State.tick`: `makeDraws`, then `scheduleDraws` (since the fix, not at a tick that made a draw; with `SeenRound`, from the later of `r` and the submission's `seen_round`), the proposal closing (`closeProposals4`) |
| `Review(t, m)` | `State.review` behind `CanReview`: `canReview`, then `drawRefusal` (only the drawn before the open round) |
| `Leave(m)` | `member.leave`: a drawn member who left can't review, and the next draw covers |
| `Propose`, `Object` | `propose4`, its window from the swarm's round; `contest`, which turns the lazy proposal into a majority vote with the objected window, reverting it if provisional |
| `Final` | `checkpoint.final` releasing the passed proposal (`final`, `applyProposal4`: provisional before `max_round`) |
| `Filler` | any entry the host logs (a member's message, or a second tick at the same round), so a tick needn't be its newest |
| `Event`, `CheckCP` | the bridge catching up on an event (`followOnce`, `catchUp`), and `CheckCheckpoint` (`hostSize`, and since the fix `followFrom`) then `catchUp` |
| `Poll` | `pollDrand` and `frozenLocked`: caught up, `NeedsTick`, and drand more than `stall_after` past the swarm's round |

The bridge's TICKS LAG check is in `CatchUp`: which ticks that fixed draws it measures (`replayLocked`) and when one
lags (`checkLagLocked`: drand has reached the earliest first draw round the tick fixed), at drand's round when the
bridge receives the tick, which the Go back-computes from the
receipt time. An honest host's event reaches the bridge with the entry; an adversary sends events when it likes.

Abstractions: members are voters, each its own principal; one worker submits every task, and the candidates are the
other members present at the submission (no dormancy, task creators or code tasks). A majority vote's tally is left
out: from its min round any entry or tick may close it either way, and its max round decides it. An honest host's log
length isn't counted, since its bridge holds each entry at once. One bridge, which starts holding the genesis.

## Properties

Safety (invariants):

- `DrawAfterSubmission`: every draw round is after the swarm's round at the submission.
- `SubmitterBlind`, `HostBlind`: the first draw round wasn't published when the submitter signed, nor when the host
  logged the tick that fixed it, so neither could know whom it draws.
- `OnlyDrawnBeforeOpen`: a review before the open round is a drawn member's.
- `NoTickPassesDraw`: every draw round the clock reached was drawn at.
- `LazyFinal`: the lazy change is final only past its `max_round` with no objection; `LazyWindowReal`: by drand too,
  objectors had the window's rounds, less the staleness `FreshLag` an honest host's round may have.
- `HonestNoAlarm`: an honest host raises neither alarm.
- `HostWaited`: a host that knew a draw's first round when it logged the tick that fixed it had held the author's
  submission, or that tick, `Delay` rounds after the author signed naming drand's latest round.
- `LagDetected`: a tick that fixed draws while the host could see the first draw's randomness raises TICKS LAG once the
  bridge holds it. `ChoiceBlind`: a tick that fixed draws and raised nothing trailed drand by less than the delay, so
  the host chose the draw's round only among rounds not yet published; `ChoiceSlack` is the bound before the fix.

Liveness, under weak fairness for drand, an honest host and the bridge:

- `ReviewOpens`: every submission is reviewed or reaches a state where some member may review it.
- `ProposalSettles`: the proposal, open, passed or provisional, ends applied or rejected.
- `QuietEventually`: the swarm comes to need no tick.
- `FrozenDetected`: a host that leaves the swarm needing a tick while drand passes the stall gets FROZEN CLOCK.

## Results

Three members, `m1` the worker; delay 2, window 2 and two draws (the late host's configs: delay 1, one draw; the
adversary's: one draw), `lagSlack` 1, the interval 2 rounds, `FreshLag` 2, the lazy window 2 to 4 rounds and the
objected one 1 to 2; drand to round 12 (an adversary's to 8, `frozen`'s to 7, with at most 7 and 5 log entries). The
audit configs take the settings of the config they extend: `audit-honest` and `audit-seen` `honest`'s, `audit-panel`
too but with four members, drand to 14 and no proposal, `audit-late` `late`'s with drand to 9 and submissions by
round 3, `audit-withhold` `audit-adversary`'s with an honest host, four members and drand to 16, and the adversary ones
`adversary`'s with drand to 7 and at most 8 log entries (`audit-collude`'s drand to 6, the task sent at round 1);
`prefix-reveal` is `audit-late`'s host with delay 2 and drand to 16. TLC v1.8.0 on a 16-core Linux VM, 8 workers (the
audit rows: TLC v1.7.4, 6 workers), shared with other jobs, so the times are rough.

| Config | Host | What runs | Flag | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|---|
| `honest` | on time | a task, the proposal and an objection, a member leaving | | `Safety`, `SubmitterBlind`, `HostBlind`, `LazyWindowReal`, `HonestNoAlarm`, `ChoiceBlind`; `ReviewOpens`, `ProposalSettles`, `QuietEventually` | pass | 85,041 (130,741) | 26 | 6 s |
| `witness` | on time, with witnesses | the proposal and an objection | | `Safety`, `LazyWindowReal`, `HonestNoAlarm`; `ProposalSettles`, `QuietEventually` | pass | 5,700 (6,594) | 21 | 1 s |
| `late` | a round late | two tasks | | `Safety`, `SubmitterBlind`, `HostBlind`, `HonestNoAlarm`; `ReviewOpens`, `QuietEventually` | pass | 1,500,119 (2,436,030) | 26 | 74 s |
| `adversary` | adversary | a task | | `Safety`, `LagDetected`, `ChoiceBlind` | pass | 11,698,577 (54,747,400) | 20 | 89 s |
| `frozen` | adversary | a task | | `Safety`; `FrozenDetected` | pass | 501,553 (1,781,959) | 17 | 11 s |
| `slack` | adversary | a task | `PreFixSlack` | `ChoiceSlack` | pass | 16,523,086 (76,472,658) | 20 | 103 s |
| `prefix-schedule` | a round late | two tasks | `PreFixSchedule` | `SubmitterBlind` | violated, 8 steps | 1,228 when found | | 1 s |
| `quiet` | on time | the proposal | `PreFixFresh` | `LazyWindowReal` | violated, 6 steps | 277 when found | | 0 s |
| `prefix-measure` | adversary | a task | `PreFixMeasure` | `LagDetected` | violated, 7 steps | 5,555 when found | | 1 s |
| `prefix-slack` | adversary | a task | `PreFixSlack` | `LagDetected` | violated, 6 steps | 2,810 when found | | 1 s |
| `prefix-passed` | on time, with witnesses | the proposal | `PreFixPassed` | `HonestNoAlarm` | violated, 12 steps | 1,603 when found | | 1 s |
| `seen-honest` | on time | a task, the proposal and an objection, a member leaving; the author names any round it read | `SeenRound`, `LieLow` | `Safety`, `SubmitterBlind`, `HostBlind`, `LazyWindowReal`, `HonestNoAlarm`, `ChoiceBlind`; `ReviewOpens`, `ProposalSettles`, `QuietEventually` | pass | 164,230 (254,163) | 26 | 10 s |
| `seen-late` | a round late | two tasks | `SeenRound` | `Safety`, `SubmitterBlind`, `HostBlind`, `HonestNoAlarm`; `ReviewOpens`, `QuietEventually` | pass | 1,500,119 (2,436,030) | 26 | 74 s |
| `seen-adversary` | adversary | a task | `SeenRound` | `Safety`, `LagDetected`, `ChoiceBlind`, `HostWaited` | pass | 11,644,450 (54,549,428) | 20 | 73 s |
| `seen-collude` | adversary, the author naming any round it read | a task | `SeenRound`, `LieLow` | `Safety`, `LagDetected`, `ChoiceBlind` | pass | 16,931,596 (79,180,187) | 20 | 119 s |
| `unseen` | adversary | a task | | `HostWaited` | violated, 6 steps | 1,562 when found | | 0 s |
| `audit-honest` | on time | a task, the proposal and an objection, a member leaving; sealed review | `Audit` | `Safety`, `SubmitterBlind`, `HostBlind`, `LazyWindowReal`, `HonestNoAlarm`, `ChoiceBlind`, `ReviewerBlind`, `HostBlindAudit`, `SealedBeforeDrawn`, `RevealDueAhead`, `RevealWindowReal`; `OnlyDrawnAudit`, `DrawnWhileSealed`; `ReviewOpens`, `ProposalSettles`, `QuietEventually`, `AuditSettles`, `RevealResolves` | pass | 162,179 (251,156) | 28 | 65 s |
| `audit-seen` | on time | as `audit-honest`; authors name any round they read | `Audit`, `SeenRound`, `LieLow` | as `audit-honest` | pass | 927,098 (1,764,062) | 28 | 635 s |
| `audit-late` | a round late | two tasks; sealed review | `Audit` | `Safety`, `SubmitterBlind`, `HostBlind`, `HonestNoAlarm`, `ReviewerBlind`, `HostBlindAudit`, `SealedBeforeDrawn`, `RevealDueAhead`, `RevealWindowReal`; `OnlyDrawnAudit`, `DrawnWhileSealed`; `ReviewOpens`, `QuietEventually`, `AuditSettles`, `RevealResolves` | pass | 72,711 (127,212) | 27 | 59 s |
| `audit-panel` | on time | four members, a task, a member leaving; the panel of two | `Audit` | `Safety`, `SubmitterBlind`, `HostBlind`, `HonestNoAlarm`, `ChoiceBlind`, `ReviewerBlind`, `HostBlindAudit`, `SealedBeforeDrawn`, `RevealDueAhead`, `RevealWindowReal`; `OnlyDrawnAudit`, `DrawnWhileSealed`; `ReviewOpens`, `QuietEventually`, `AuditSettles`, `RevealResolves` | pass | 48,671 (106,952) | 30 | 13 s |
| `audit-withhold` | on time | four members, a task; reviewers withhold, or reveal early | `Audit`, `Withhold` | `Safety`, `SubmitterBlind`, `HostBlind`, `HonestNoAlarm`, `ChoiceBlind`, `ReviewerBlind`, `HostBlindAudit`, `SealedBeforeDrawn`, `RevealDueAhead`, `RevealWindowReal`; `OnlyDrawnAudit`, `DrawnWhileSealed`; `QuietEventually`, `AuditSettles`, `RevealResolves`, `ReviewOpensOrExhausted` | pass | 68,333 (119,520) | 32 | 14 s |
| `audit-adversary` | adversary | a task; sealed review | `Audit` | `Safety`, `LagDetected`, `ChoiceBlind`, `SealedBeforeDrawn`, `RevealDueAhead`; `OnlyDrawnAudit`, `DrawnWhileSealed` | pass | 28,656,157 (121,342,773) | 20 | 421 s |
| `audit-seen-adversary` | adversary | a task; sealed review, the authors naming drand's latest | `Audit`, `SeenRound` | `Safety`, `LagDetected`, `ChoiceBlind`, `HostWaited`, `ReviewerBlind`, `SealedBeforeDrawn`, `RevealDueAhead`; `OnlyDrawnAudit`, `DrawnWhileSealed` | pass | 29,058,266 (122,351,532) | 20 | 401 s |
| `audit-collude` | adversary, the authors naming any round they read | a task; sealed review | `Audit`, `SeenRound`, `LieLow` | `Safety`, `LagDetected`, `ChoiceBlind`, `SealedBeforeDrawn`, `RevealDueAhead`; `OnlyDrawnAudit`, `DrawnWhileSealed` | pass | 19,941,845 (82,246,544) | 19 | 262 s |
| `audit-withhold-adversary` | adversary | a task; reviewers withhold, or reveal early | `Audit`, `Withhold` | `Safety`, `LagDetected`, `ChoiceBlind`, `SealedBeforeDrawn`, `RevealDueAhead`; `OnlyDrawnAudit`, `DrawnWhileSealed` | pass | 40,017,507 (168,212,243) | 20 | 532 s |
| `prefix-reveal` | a round late | two tasks; a reviewer slow to reveal | `Audit`, `Withhold`, `PreFixReveal` | `RevealWindowReal` | violated, 18 steps | 16,434 when found |  | 3 s |

`Safety` is `TypeOK`, `DrawAfterSubmission`, `OnlyDrawnBeforeOpen`, `NoTickPassesDraw`, `LazyFinal`,
`AuditAfterVerdict` and `NoTickPassesAudit` (the last two say nothing with `Audit` off); they hold in every config that
checks them. Every config adds the two constants `Withhold` and `PreFixReveal`; with `Audit` off they change nothing,
and each such config reaches the states it did before them. Every counterexample is from the weak side of a property the
fixed configs pass: `late` and `prefix-schedule` differ only in the flag, as do `witness` and `prefix-passed`,
`adversary` and `prefix-measure` or `prefix-slack`, and `seen-adversary` and `unseen` in `SeenRound`. Every config
before `seen-honest` runs with `SeenRound` and `LieLow` off, and every config before `audit-honest` with `Audit` off;
`Withhold` is on only in `audit-withhold`, `audit-withhold-adversary` and `prefix-reveal`, and `PreFixReveal` only in
`prefix-reveal`.

## What TLC found

Each was a real bug in the Go code; each has a test that fails on the code before its fix, and its counterexample stays
reachable under its flag.

**A tick at a draw round fixed new draws' rounds** (`prefix-schedule`, `PreFixSchedule`; fixed in `fix(state): a tick
at a draw round fixes no new draw's rounds`, test `draw/a tick at a draw round fixes no new draw's rounds, since drand
may be long past it` in `TestRules4Vectors`). In 8 steps: `t2` is submitted and scheduled (delay 1, its draw at round
2); drand reaches 3 before the host, a round late, ticks at 2; `t1` is sent and logged meanwhile; the tick at 2, which
no tick may pass, fixes `t1`'s first draw at 3, which drand published before `t1` was signed. The host owes a tick at a
pending draw round before any later one however late it is (a drand outage, a host restart), so `scheduleDraws`
counting from that round let a submitter that sees drand and the swarm submit only when it likes whom it would draw,
and the host choose to log a submission before or after the tick; an honest host's bridges also raised TICKS LAG then.
A tick that makes a draw now schedules nothing; the next, at drand's latest round, does.

**A window counted from a quiet swarm's stale round** (`quiet`, `PreFixFresh`; `fix(host): tick a quiet rules-4 swarm
before logging a member's entry`, `TestQuietSwarmCountsAWindowFromDrand` in `internal/e2e`). In 6 steps: nothing waits
on the clock, so the host doesn't tick while drand goes from 1 to 5; a lazy proposal opened then gets `min_round` 3 and
`max_round` 5 from the swarm's round, 1; the tick the host owes at once passes it and, being past `max_round`, applies
it final: no one had a round to object. On a real swarm idle for a day, a role grant (lazy, 24 h) or a voter grant
(24 h) opened then is decided at the next tick on the votes cast in the second before it. The host now ticks a rules-4
swarm whose clock has stood still for two intervals before logging a member's entry.

**TICKS LAG measured only the host's newest entry** (`prefix-measure`, `PreFixMeasure`; `fix(bridge): measure every
tick that fixed draws logged while following the host`, `TestTicksLagSeesATickTheHostFollowedAtOnce`). In 7 steps:
a submission waits; drand reaches 3; the host ticks at 1, fixing its first draw at 3, already published; it ticks
again at 1 (or logs any entry) and sends no event; the bridge's checkpoint check finds the host's size past the tick,
catches up, and measures only the last entry, which fixed nothing. Any lag goes unflagged this way. The bridge now
measures every tick that fixed draws logged after its replica last held the whole of the host's checkpoint.

**TICKS LAG waited for the delay plus `lagSlack`** (`prefix-slack`, `PreFixSlack`; `fix(bridge): raise TICKS LAG once a
tick trails drand by the review delay`, `TestTicksLagFromTheDelay`). In 6 steps: the host ticks at 1 with drand at 3
and delay 2, so the first draw round, 3, is published; the bridge measures a lag of 2, not more than 2 + 1, and says
nothing. Since the bridge reads drand only on receiving the tick, the measure can only overstate the lag; a lag of the
delay or more means the host knew the first draw's randomness. The slack let it choose among `lagSlack` + 1 = 11
published rounds unflagged (`slack` checks that bound, `ChoiceSlack`); the alarm now fires from the delay
(`ChoiceBlind`).

**A passed proposal needed no tick** (`prefix-passed`, `PreFixPassed`; `fix(state): a rules-4 proposal waiting for
finality needs ticks`, `lazy/a proposal waiting for finality needs ticks` in `TestRules4Vectors`). In 12 steps: the
lazy proposal passes at round 3 and waits for its `checkpoint.final`; nothing else waits, so the host stops ticking
while drand reaches 9; the final applies it provisionally at round 3, and from that entry the state waits on the clock
with drand past the stall: the bridge raises FROZEN CLOCK, a stall, against an honest host. Live, that takes finality
slower than `stall_after` (a witness down for 10 minutes). A rules-4 proposal waiting for finality now needs ticks.

## TICKS LAG evasion

What a host can do without either alarm, since the fixes (`adversary`, `slack`, `frozen`):

- **Lag a tick that fixes draws by less than the delay.** `ChoiceBlind` holds: a tick that fixed draws and raised no
  TICKS LAG trailed drand by at most `delay_rounds` − 1 when the bridge received it, so by no more when logged: the
  host picked the draw's round among the `delay_rounds` rounds from drand's latest − (delay − 1) to the latest, whose
  first draw rounds, latest + 1 to latest + delay, weren't published. That is the slack the design admits: it can
  choose the round but not see its outcome. Before the fix it was `delay_rounds` + `lagSlack` + 1 rounds, the last 11
  of them published (`ChoiceSlack`).
- **Lag anything else by less than `stall_after`.** FROZEN CLOCK needs drand past the swarm's round by the stall while
  something waits on the clock, so a host may run leases, windows and draws up to `stall_after` (10 minutes) late,
  and may delay a draw it can't change by as much.
- **Know a draw and be caught after the fact.** `LagDetected` holds for a bridge that follows the host; the alarm comes
  once the bridge holds the tick and doesn't undo the draw or count toward an exit. A host keeping every bridge from
  catching up (serving its checkpoint but not its entries) leaves them unable to judge at all; that is an availability
  failure the stall and omission rules cover, not modelled here.
- **Keep a quiet swarm's round stale.** With nothing waiting on the clock FROZEN CLOCK doesn't apply, so an adversarial
  host can leave the round where it is and log a ring's proposal against it (the `quiet` counterexample, with a
  host that means it). The host fix covers an honest host only.

So since the fixes no tick that fixed a published draw round goes unflagged by a bridge following the host; what is
left is that the flag comes after the fact, as an alarm, and that a quiet round is never flagged. Rules 4 now bounds
the draws from the author's side (`feat(state): a rules-4 submission's seen_round bounds its draw rounds from the
author's side`, the `seen round/…` vectors in `TestRules4Vectors`; `feat(bridge): name the drand round read in each
rules-4 submission, and measure TICKS LAG at its first draw`, `TestTicksLagFromTheSubmissionsFirstDraw`): a
`task.submit` carries `seen_round`, the drand round its author's bridge read when signing, with that round's
signature, verified as a tick's is (so it isn't in the future); its draw rounds count from the later of `seen_round`
and the scheduling tick's round; and the bridge's check is "drand at receipt has reached the submission's first draw
round", replacing "drand at receipt is `delay_rounds` past the tick's round". A host's lag then gains it nothing
against an honest author: it learns the first draw only by holding the author's message `delay_rounds` after it was
signed, and with `delay_rounds` ≥ `RelayGrace` (20 rounds, the default delay) that is an omission, a failure proof
that leads to an exit, once the host ticks past the relay's receipt; a host that holds the message, or logs it and
holds the tick, and then ticks short of that still fixes a published first round, which the new check flags. An
author lying low gains nothing while the tick is fresh, since the max takes the tick's round; against a tick lagging
by the delay or more it can name a round whose first draw is already published, which the check flags, as it flags a
host and an author colluding. A submission naming no round (older tools, scripted logs, a bridge reading no drand) is
drawn and checked as before.

In the model (`SeenRound`, `LieLow`; `unseen` without the rule): without it, in 6 steps, the author signs at drand 2;
drand reaches 3; the host logs the submission against round 1 and ticks at 1, fixing the first draw at 3, already
published: it held nothing and knew whom the submission draws as it arrived (`HostWaited` violated). With it, a host
that knew a draw when it fixed it had held an honest author's submission, or the tick that schedules it, the delay
after signing (`seen-adversary`); TICKS LAG, from drand at receipt reaching the earliest first draw round a tick
fixed, still catches every such tick (`LagDetected`) and stays quiet only for rounds not yet published
(`ChoiceBlind`), even when the author names any older round it read (`seen-collude`); and an honest or late host
raises no alarm while an author naming an old round still can't see its draw (`seen-honest`, `seen-late`). With the
rule on, `HostWaited` follows from the max; what TLC adds is that no path fixes draws another way, and that the new
measure keeps `LagDetected` and `ChoiceBlind`. The relay isn't modelled, so neither is the omission that holding the
message for `RelayGrace` becomes.

For the quiet round, where the author is the one who gains (a ring's proposal), the author's round can't help; a
bridge raising FROZEN CLOCK for an entry that opens a window while drand is past the swarm's round by `stall_after`,
needs-tick or not, would bound it as the stall bounds the rest. That isn't built: measured at receipt, as TICKS LAG
is, it would inherit the cost below, and there a false finding is a stall, which posts a `host.failure` notice (the
first of which decides the next tenure for every bridge), not an alarm.

One cost of the measuring fix, outside the model (whose honest host's entries reach the bridge at once): a bridge cut
off from its host while running measures, once it catches up, the ticks logged meanwhile at their late receipt, so it
can flag an honest host's. Measuring a tick from the bridge's last answered checkpoint check that didn't hold it,
rather than from its receipt, would keep that out; a host would then gain as many rounds as it fails those checks.

## Rules 5's sealed review

Under rules 5 a verdict on a submission with a draw, an accept or a send back, is sealed: its reviewer logs a
commitment, and reveals the verdict only once no later reviewer of the submission can be drawn
([docs/rules-5/review.md](../../docs/rules-5/review.md)). The first verdict opens an audit stage, whose rounds the clock
fixes as it fixes a submission's draws; if the coin audits it, a panel of two is drawn; then every verdict is revealed,
by a deadline the clock fixes. `Audit` turns it on; the configs from `audit-honest` on run with it, and every other
config runs with it off and reaches the same states as before it (`honest`'s 85,041, `late`'s 1,500,119, …).
`Withhold` lets reviewers keep a verdict sealed or reveal it early; `PreFixReveal` also fixes a reveal's deadline at a
tick that makes a draw, which the code doesn't.

| Action | Go |
|---|---|
| `Review(t, m)` | `seal`: a sealed verdict on a submission with a draw opens the audit stage, its rounds not yet fixed, naming `seen_round` as a submission does (with `SeenRound` drand's latest, with `LieLow` any round its author read); it is late unless it is the first drawn member's (a fallback reviewer's, or one in the open round). A member who withheld a verdict on the submission may not review it (`withheldRefusal`). A verdict on a submission with no draw settles it, as under rules 4 |
| `DoTick(r)` | `scheduleDraws`: the first tick after the verdict that makes no draw fixes the audit's coin round at the later of `r` and the verdict's `seen_round`, plus `Delay`, then a round every `Window`, `Draws` in all, and its lapse round a window after the last; and the first tick after the reveal begins that makes no draw fixes its deadline at the later of `r` and the verdicts' latest `seen_round`, plus `Window`. `drawStage`: the tick at the coin round decides whether the verdict is audited (always, for a late verdict); with fewer than two candidates left who gave and withheld no verdict, it isn't (`panelLeft`); not audited, the draw moves to its reveal; audited, the tick draws the panel, two of those left. Each later round draws one more. `lapseStages`: the first tick at or past the audit's lapse moves it to its reveal with the verdicts given, and the first at or past the reveal's deadline resolves it |
| `StageVerdict(t, m)` | `stageRefusal`, then `seal`: a sealed verdict by a member drawn in the audit, the only ones it takes, one each; the panel's second moves the draw to its reveal |
| `Reveal(t, m)` | `reveal`: in the reveal, the author of a sealed verdict opens it; the last one resolves the submission at once |
| `Disclose(t, m)` | `reveal` before the reveal: the verdict is struck, and counts as withheld (only with `Withhold`) |
| `Resolve` | `resolve`: with a verdict revealed the submission settles (the majority decides which way, which isn't modelled); with none it is drawn afresh, back to an unscheduled draw, every verdict's author added to the withholders its draws pass over |
| `Advance`, `Leave` | without `Withhold` and with an honest host, a bridge reveals its member's sealed verdict within the round its reveal begins (drand doesn't move on before), and a member doesn't leave with a verdict sealed, which would withhold it |

The rest is rules 4's, extended: no tick passes an audit's pending round (`TickOK`, as `checkDrawTick`); a reveal's
deadline is a deadline but no forced round, so a tick may pass it; an audit or a reveal needs ticks (`NeedsTick`);
`NextDeadline` is the swarm's round while an audit's rounds or a reveal's deadline are unfixed; an audit's pending and
lapse rounds and a reveal's deadline are deadlines; an honest host owes the tick that fixes either from drand's round
when it began; and the bridge measures a tick that fixed an audit's rounds as one that fixed draws, at the earliest
first round the tick fixed. A tick that fixes only a reveal's deadline fixes no round whose randomness anyone reads,
and the bridge doesn't measure it.

Abstractions: whether the coin audits, whom a draw picks among the candidates left and which way a verdict goes are
choices, and an outcome is "settled"; the audit rate, the scores and the weighted draws are `internal/sim/review`'s. A
verdict is logged as its author signs it: a host holding it gains what holding the tick that fixes its stage gains,
which is modelled. Members are their own principals, so passing over a withholder's principal is passing over it. For
an honest host's liveness a first verdict is given only while drand + 3 × `HostLag` + `Delay` + the audit's span (`Draws`
× `Window`, where a panel can be drawn) + `Window` ≤ `MaxDrand`, plus 2 × `HostLag` + `Delay` + `Draws` × `Window` with
`Withhold` for a fresh draw's open round, so whatever it starts ends before drand stops, as `Object` is bounded; the
adversary's verdicts aren't bounded. With three members no panel can be drawn (one candidate is left after the first
verdict's), so the coin round moves every verdict to its reveal, as the code does; `audit-panel` and `audit-withhold`
have four members, so panels are drawn.

Properties, beside rules 4's, which hold in every audit config that checks them:

- `AuditAfterVerdict` (in `Safety`): every audit's first round is after the swarm's round at the verdict that opened it.
- `ReviewerBlind`, `HostBlindAudit`: the coin round wasn't published when the reviewer signed its verdict, nor when the
  host logged the tick that fixed it, so neither knew whether the verdict is audited (a late verdict always is) or who
  audits.
- `NoTickPassesAudit` (in `Safety`): every audit round the clock reached was acted on at that round.
- `OnlyDrawnAudit`: a verdict in a stage is from a member drawn in it (an action property).
- `SealedBeforeDrawn`: a revealed verdict is one of a submission in its reveal, which draws no one, or settled; and
  `DrawnWhileSealed` (an action property): no member is drawn for a submission while a verdict on it is revealed, and a
  fresh draw follows only a review that revealed nothing. So no drawn reviewer can have read a revealed verdict of the
  review it is drawn into; a verdict revealed early is struck before anyone is drawn after it.
- `RevealDueAhead`: a reveal's deadline is a window past the round of the tick that fixed it and past every verdict's
  `seen_round`. `RevealWindowReal`: by an honest host, a window past drand when it was fixed, so every bridge has the
  window to reveal in.
- `LagDetected`, `ChoiceBlind` and `HostWaited` cover an audit's first round as they cover a submission's first draw.
- `AuditSettles`, under the same fairness: every audit and reveal ends with its submission settled or, with nothing
  revealed, drawn afresh; `RevealResolves`, the same for every reveal.
- `ReviewOpensOrExhausted` (with `Withhold`): every submission is settled, or some member may review it, or every
  member who could review it has withheld a verdict on it.

Each path is reached, as TLC shows by violating its negation (`reach/run.sh`, with `reach/Reach.tla`): in
`audit-honest` a coin that moves the verdict to its reveal (13 steps), a reveal's deadline fixed (13) and a revealed
verdict settling (13); in `audit-panel` a panel drawn (12), its two verdicts (14), a fallback draw (15), an audit that
lapses with one panel verdict (19), a reveal's deadline fixed (14) and a settled reveal (13); in `audit-late` two stages at once
(10 steps), an audit beside a pending draw (10), the coin and a fixed deadline (11 each) and a reveal beside a pending
draw (13); and in `audit-withhold` an early reveal struck (10), the panel's verdicts (15), a
review settled by its deadline with a verdict withheld (17), a fresh draw (17), and every candidate withheld (19); in
`audit-adversary` a reveal's deadline fixed and a revealed verdict settling (13 each); and in
`audit-withhold-adversary` an early reveal struck (9) and a reveal's deadline fixed (13), its bounds (drand to 7, eight
entries) leaving no room for a fresh draw, which `audit-withhold` reaches. In `audit-panel`, where bridges reveal, no
review settles with a verdict withheld.

**The deadline's liveness.** A reveal always resolves (`RevealResolves`): the last reveal resolves it at once, and
otherwise the first tick at or past its deadline does, which an honest host owes as it owes any deadline; withholding
can delay a submission by a window, never stall it. A review that revealed nothing is drawn afresh, and each fresh
draw passes over every member that sealed a verdict in it, at least one, so the fresh draws of a submission are at most
its candidates in number. Once every member who could review has withheld, no one may review it and it waits, as a
rules-4 submission no one reviews waits; `ReviewOpensOrExhausted` holds, and `ReviewOpens` doesn't with `Withhold`.
With bridges that reveal, a submission is never drawn afresh, and `ReviewOpens` holds as before.

**Fixing a deadline at a tick that makes a draw.** `prefix-reveal` lets a tick that makes a draw also fix a waiting
reveal's deadline, as `PreFixSchedule` does for draws. A host a round late ticks at a draw round drand has passed, and
the deadline counted from it gives bridges less than the window (`RevealWindowReal` fails in 18 steps). The code fixes
it only at a tick that makes no draw, as it fixes an audit's rounds, and every honest audit config holds it.

The coin round is fixed as a first draw round is, and the TICKS LAG argument is the same. An adversary that ticks at a
stale round fixes a coin round drand has published and knows whether the verdict it logged is audited, and by whom,
before it logs the tick; without `seen_round` on the verdict, a reviewer colluding with it knows as well. TICKS LAG
catches every such tick once the bridge holds it (`LagDetected`) and stays quiet only for a tick that trailed drand by
less than the delay, whose coin round wasn't published (`ChoiceBlind`), even when the reviewer names any older round
it read (`audit-collude`). With `seen_round` on verdicts an honest reviewer can't see its coin round whatever the host
does (`ReviewerBlind` holds in `audit-seen-adversary`), and a host that knew it when it fixed it had held the verdict,
or the tick, the delay after it was signed (`HostWaited`). An adversary can fix a reveal's deadline from a stale round,
or censor a reveal until the deadline passes; what bounds it from the reviewers' side is their `seen_round`
(`RevealDueAhead`), and the rest is censorship, which exits answer (`audit-withhold-adversary` checks the sealing
properties against such a host and withholding reviewers).

## What is not modelled

- Leases (claimed tasks), rules upgrades, re-confirms, the voter grant, early close by votes, the electorate
  (tenure, dormancy, custodial principals, delegation, removal), code tasks and rebases (a fresh draw), sponsorship.
- More than one bridge, bridge restarts and the event stream's reconnects; the relay, omissions and exits.
- The draw's hash and randomness: a draw is any candidate not drawn yet; `TestDrawIsUniform` and
  `TestDrawReviewerIsDeterministicAndOrderFree` cover it.
- The beacon's signatures and `beacon.switch` (a `seen_round` is a round drand has published, as its signature
  shows in the Go); drand outages (drand only goes forward, one round a step).
- Real time: the host's interval, `stall_after` and the honest host's lateness are counted in rounds, and the bridge
  measures drand exactly at receipt.
- An honest host's lateness is bounded by `HostLag`; the configs use 0 and 1.
- Rules 5's audit rate, scores and weighted draws, the verdicts' decisions and the majority; the commitment's hash
  (a reveal is the author's alone, as the hash binds it); panels only with four members (`audit-panel`,
  `audit-withhold`).

## Running

```sh
formal/clock/check.sh                 # every config
formal/clock/check.sh honest late     # some
formal/clock/reach/run.sh audit-panel R_Panel R_Lapse   # paths a config reaches: each must be violated
```

It needs Java (checked with OpenJDK 21) and curl, and uses tla2tools.jar from TLA+ v1.7.4 (a release whose jar doesn't change, unlike the rolling v1.8.0) with the SHA-256 the GitHub
release publishes, `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`, downloaded to `TLA2TOOLS`
(default `~/.cache/tlaplus/v1.7.4/tla2tools.jar`) if missing. Each config must pass, or fail with the error the script
names; `TLC_OUT` keeps TLC's logs and traces, `TLC_WORKERS` sets its workers.
