# Rules 4's governance, in TLA+

`Governance.tla` models rules 4's governance ([docs/rules-4.md](../../docs/rules-4.md), `internal/state/rules4.go`):
proposals opening for their type's window, votes, early close by exact count, the late-quorum extension, lazy changes
and objections, provisional changes and finality, preconditions and conflicts, re-confirms, scheduled upgrades with
support, activation and the lapse, and an electorate that changes while proposals are open (joins, leaving, removal,
key recovery, delegation, dormancy, tenure, custodial principals). TLC checks it at small bounds with `check.sh`. Each
counterexample it found in the code is kept reachable under a `PreFix…` flag, as `formal/clock` and `formal/exit` do.
`Rules7.tla`, beside it, models the governance rules 7 designs; [its part](#rules-7s-governance-in-tla) follows this
one, and `check.sh` runs both.

The state is one record, `s`, shaped like the Go `State`, and each Go function is an operator from one such record
to the next, so an entry is the same sequence of calls as in `State.Apply`: its action, the author's activity, then
`closeProposals4` (a recursive fold over the open and provisional proposals in opening order, each applied before the
next is checked), `settleVoters` and `activate`. A counterexample reads as a log.

## What is modelled

Four agents in three principals: `a1` (the founder) and `a2` of A, `b1` of B and `c1` of C, joined in that order.
Two proposals, `p1` and `p2`, whose changes the scenario fixes, and in `reconfirm` a third slot, `r1`, for a
re-confirm of either. Rounds are small: every window is 1 to 3 rounds (the voter grant's 2 to 2, the objected one 1 to
2), tenure 2, the extension 2, `reconfirm_rounds` 1, `upgrade_lapse_rounds` 3, the goal cooldown 2.

| Action | Go |
|---|---|
| `Open(p, a, None)` | `proposal.create` → `propose4`: `canLead`, `checkChange4`, no identical open proposal, the window from the swarm's round, `electorate4` (voter principals with tenure by `min_round`, the subject's left out, `seats`: one voting agent each, custodial ones left out or capped, the dormant listed), `preconditions` |
| `Open(r1, a, p)` | a re-confirm (`reconfirms`): `stillVoting` of the old electorate, `seats` again, the old rule (majority for a lazy one), the window 0 / `reconfirm_rounds`, opening until `conflicted_round + reconfirm_rounds` |
| `Vote(p, a, c)` | `vote.cast` → `vote4`, with the late-quorum extension |
| `Contest(p, a)` | `proposal.contest` → `contest`: a voter grant rejected; a lazy one reverted if provisional (`revert`), then a majority vote with the objected window |
| `Delegate(a, b)` | `principal.delegate` → `delegate`, `seat` |
| `Leave(a)` | `member.leave`: `leave`, then `seat` of the principal's next voting agent |
| `Join(a)` | `member.join` under an existing principal (which, unlike other entries, closes no proposals) |
| `Recover(a, b)` | `member.key_rotate` of a sibling by the voting agent: `strike` of the principal |
| `Support(a)` | `rules.support` for rules 5 |
| `Sleep(a)` | time passing without a message from `a`: it becomes dormant (`dormantAgent`); any message of its clears that |
| `Tick(r)` | `clock.tick` by 1 or 2 rounds: `closeProposals4` (`decide4`, `applyProposal4`, finalizing provisional ones), `settleVoters`, `activate` |
| `Final(n)` | `checkpoint.final` of size `n`: `final`, applying the passed proposals decided before it in order, and since the fix, once the policy names no witnesses, the rest |

The changes: `goal.set` (majority, with the cooldown), `role.update` (majority), `role.grant` and `role.revoke` of one
role (lazy; a revoke records what it took and its revert puts it back only as `revert` says), `member.remove`
(two-thirds, `ban`: every agent of the principal removed and struck), the voter grant (`grantVote`, with
`settleVoters` making the sponsored member a voter), `rules.set` scheduling rules 5 at a round and `rules.set` 4
cancelling it (two-thirds), a `policy.set` dropping the witnesses, and `host.move` to one of two standbys (two-thirds;
once one applies, nothing but its `host.exit` follows, so the model stops). Each records the leaves `leaves` names, and
applies only if `leaf` still gives the values it recorded.

Abstractions: the earned rule's accepts and the cap on new voters are taken as met (a sponsored member votes at the
next `settleVoters`), and a sponsor's cadence isn't modelled; dormancy is a flag time sets (`Sleep`) rather than 14
days of rounds; a removal's subject is a member of the model, but tasks, reviews, credits and repositories aren't.
Witnesses are a flag of the policy, and a checkpoint is its size.

| Scenario | Proposals | Members and acts |
|---|---|---|
| `remove-lazy`, `remove-lazy-final` | a lazy grant to `c1`, the removal of `b1` | `a1`, `b1` vote; the second with witnesses |
| `moves` | two host moves | `a1`, `b1` vote |
| `unwitness` | a `policy.set` dropping the witnesses, a goal | with witnesses |
| `grant-revoke`, `grant-revoke-final` | a lazy grant to `c1`, a lazy revoke of it | `a1` may recover `a2`'s key; the second with witnesses |
| `revoke-update` | a lazy revoke of `c1`'s role from before, a `role.update` | |
| `upgrade` | `rules.set` 5 at round 3, its cancel | three voter principals, support, `c1` dormant, `a1` delegating |
| `reconfirm` | two conflicting `role.update`s, a re-confirm | all four vote (yes only), `c1` custodial, `b1` and `c1` dormant from the start, `a1` leaving or delegating |
| `electorate` | a voter grant to `c1`, the removal of `b1` | `a2` joining, delegation both ways, `a1` leaving, `b1` dormant, key recovery |
| `custodial` | the removal of `c1`, a goal | `a2` custodial, `a1` delegating to it and back, or leaving |
| `tenure` | a goal, the removal of `a1` | `b1` without tenure until round 3, `c1` custodial and dormant, abstentions |

## Properties

Safety (invariants and one action property):

- **A change applies only with the support its type requires, counted over the electorate the rules fix for it.**
  `ElectorateFixed`: the principals of an open proposal's electorate are those docs/rules-4.md fixes, which a ghost
  (`spec`) tracks: fixed at opening, less a principal removed or recovered while the proposal could still be acted on,
  and less one whose new voting agent is custodial on a type custodial principals don't vote on. `RuleRight`: it is
  decided by its type's rule, majority once objected, or the rule a re-confirm keeps.
- **No proposal both applies and is rejected.** `Settled`: a proposal applied, rejected or conflicted stays so.
- **An objected lazy change never applies without a vote.** `ObjectedVoted`: an objected proposal that took effect did
  so by the majority rule; `HolderBacked`: a role holder record stands only while the grant that made it is
  provisional or applied.
- **A provisional change becomes final only after its window with no objection.** `LazyFinal`: a lazy change applied
  without a vote took effect from its `min_round`, became final from its `max_round`, and was never objected to.
- **Two conflicting changes never both apply.** `NoConflict`: no change took effect while a value it writes differs
  from its value when the change opened. "Writes" is the model's (`Writes`): a change's leaves, except that a removal
  writes every agent of the principal and a host move the swarm's `moving`.
- **An upgrade activates only at its round with the required support and never before.** `UpgradeRight`: rules 5 is
  in force only through a `rules.set` that applied, from its round on; `activate` checks before its lapse round and
  more than half of the non-dormant voter principals' voting agents supporting it.
- **One principal's votes count once.** `PrincipalOnce`: an open proposal, or a lazy one still open to objection,
  seats at most one agent of each principal.
- `GrantHonored`: a voter grant that passed sponsors its member when a principal that said yes may sponsor it.
- `PassedReleasable`: a passed proposal can still be released by a checkpoint.final.

Liveness, under weak fairness for the host's ticks and finals: **every proposal closes** (`ProposalCloses`), **every
provisional change settles** (`ProvisionalSettles`), **a scheduled upgrade activates or lapses** (`UpgradeSettles`).
Every behavior is finite (members act at most `MaxActs` times and before `ActBy`, ticks stop at `Horizon`, and each
final releases something), so a fair behavior ends in a state where the host may neither tick nor log a final
(`HostIdle`), and each property is checked as an invariant of those states, where it holds iff its temporal form
(`ProposalClosesT`, …, kept in the module) holds of every fair behavior. TLC's liveness checker on the temporal forms
found 24 states in 13 minutes at these bounds, and 10 in 5 minutes with three acts: evaluating `ENABLED` of a tick or a
final (each a whole `closeProposals4`), which the fairness conditions need, is what is slow, as an invariant that used
it stalled the same way. `Horizon` is past every deadline a member's act before `ActBy` can set, so a proposal left open
at it is a failure, not the bound.

Reachability: each `reach-*` config must find a state its passing config is about, so that config isn't passing for
want of it: `NoStrikeThenVote` (a removal while the grant is provisional, then an objection and a vote that passes it),
`NoReconfirm` (a re-confirm applies), `NoActivation`, `NoLapse` (a scheduled upgrade lapses), `NoRevertRestore` (an
objection to a provisional revoke puts the holder back) and `NoDelegateSponsor` (a delegate's yes sponsors).

## Results

Bounds: members act before round 4 (5 in `upgrade` and `reconfirm`), at most 6 times (7 in both `grant-revoke`
configs, `revoke-update`, `upgrade`, `reconfirm`, `electorate` and `custodial`); the host ticks by 1 or 2 rounds up to
round 8 (10 in `upgrade`). TLC v1.7.4 on a 16-core Linux VM, 16 workers; all 22 configs take about 6 minutes.

| Config | Scenario | Flag | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|
| `remove-lazy` | `remove-lazy` | | `Safety`, `Liveness`, `Settled` | pass | 46,054 (93,875) | 12 | 3 s |
| `remove-lazy-final` | `remove-lazy`, witnesses | | the same | pass | 1,081,851 (1,779,320) | 17 | 15 s |
| `moves` | `moves` | | the same | pass | 51,142 (118,273) | 12 | 3 s |
| `unwitness` | `unwitness`, witnesses | | the same | pass | 110,616 (182,344) | 16 | 3 s |
| `grant-revoke` | `grant-revoke` | | the same | pass | 64,824 (136,466) | 13 | 3 s |
| `grant-revoke-final` | `grant-revoke`, witnesses | | the same | pass | 718,804 (1,196,020) | 18 | 10 s |
| `revoke-update` | `revoke-update` | | the same | pass | 202,033 (441,307) | 13 | 5 s |
| `upgrade` | `upgrade` | | the same | pass | 5,943,832 (15,497,017) | 17 | 116 s |
| `reconfirm` | `reconfirm` | | the same | pass | 4,500,322 (9,308,935) | 14 | 77 s |
| `electorate` | `electorate` | | the same | pass | 3,771,382 (7,935,188) | 15 | 52 s |
| `custodial` | `custodial` | | the same | pass | 614,086 (1,257,833) | 13 | 11 s |
| `tenure` | `tenure` | | the same | pass | 420,454 (1,043,471) | 14 | 9 s |
| `prefix-strike` | `remove-lazy` | `PreFixStrike` | `ElectorateFixed` | violated, 5 steps | | | 1 s |
| `prefix-move` | `moves` | `PreFixMove` | `NoConflict` | violated, 7 steps | | | 1 s |
| `prefix-release` | `unwitness` | `PreFixRelease` | `PassedReleasable` | violated, 8 steps | | | 2 s |
| `prefix-sponsor` | `electorate` | `PreFixSponsor` | `GrantHonored` | violated, 6 to 8 steps | | | 1 s |
| `reach-strike` | `remove-lazy` | | `NoStrikeThenVote` | found, 8 steps | | | 2 s |
| `reach-reconfirm` | `reconfirm` | | `NoReconfirm` | found, 9 steps | | | 2 s |
| `reach-activate` | `upgrade` | | `NoActivation` | found, 6 steps | | | 1 s |
| `reach-lapse` | `upgrade` | | `NoLapse` | found, 7 steps | | | 1 s |
| `reach-restore` | `grant-revoke` | | `NoRevertRestore` | found, 5 steps | | | 2 s |
| `reach-sponsor` | `electorate` | | `NoDelegateSponsor` | found, 6 steps | | | 1 s |

`Safety` is `ElectorateFixed`, `PrincipalOnce`, `RuleRight`, `ObjectedVoted`, `HolderBacked`, `LazyFinal`,
`NoConflict`, `GrantHonored`, `UpgradeRight` and `PassedReleasable`; `Liveness` is `ProposalCloses`,
`ProvisionalSettles` and `UpgradeSettles`. Every property holds in every passing config, and every counterexample is
from the weak side of a property its passing config checks: `prefix-strike` and `remove-lazy` differ only in the flag,
as do `prefix-move` and `moves`, `prefix-release` and `unwitness`, and `prefix-sponsor` and `electorate`. Step counts
vary by a step or two between runs, as TLC's workers reach states in different orders.

## What TLC found

Each was a real bug in the Go code; each has a vector in `TestRules4Vectors` that fails on the code before its fix,
and its counterexample stays reachable under its flag. None moved a golden digest.

**A removal left its principal in a lazy change still open to objection** (`prefix-strike`, `PreFixStrike`;
`fix(state): a removal strikes its principal from lazy changes still open to objection`, vector `removal/strikes its
principal from a lazy change still open to objection`). In 5 steps: `p2`, the removal of `b1`, opens with electorate
`{a1}`, and `p1`, a lazy grant to `c1`, with `{a1, b1}`; the tick to round 2 makes `p1` provisional; `a1`'s yes passes
the removal, whose `strike` took agents out of open proposals only, so `b1` stays in `p1`; `a1` objects, and `p1` is a
majority vote over `{a1, b1}`: N is 2 and Q(2) 2, so the one principal left can never pass it, at once or at
`max_round`. `seat` (delegation, leaving) already covered lazy proposals passed or provisional, since an objection makes
one a vote over its electorate; `strike` now covers the same ones, for a key recovery too.

**Two host moves both applied** (`prefix-move`, `PreFixMove`; `fix(state): a rules-4 host.move conflicts once another
set the swarm moving`, vector `order/a host.move decided with another conflicts`). In 7 steps: moves to two standbys
open, both electorates vote yes, and the tick to `min_round` decides both; the first sets `Moving`, and the second's
precondition, `policy/standbys`, is a leaf no move writes, so it applies too and replaces `Moving`: the swarm moves to
the second standby while the first proposal reads `applied`. One `checkpoint.final` releasing both does the same. The
second now conflicts.

**Proposals stranded when the witnesses go** (`prefix-release`, `PreFixRelease`; `fix(state): proposals still passed
when a checkpoint drops the witnesses apply with it`, vector `finality/proposals waiting when the witnesses go apply
with the checkpoint that drops them`). In 8 steps, with witnesses: a `policy.set` dropping them passes at the tick to
round 2 and waits as `passed`; a goal.set passes at the next entry; a `checkpoint.final` whose size covers the first but
not the second applies the policy, and from then on `final` refuses every checkpoint ("the policy names no witnesses"),
so the goal waits for good and the swarm needs ticks for good (the temporal `ProposalCloses` fails there too). Such a
checkpoint now applies the proposals still passed, in the order it applies the rest.

**A delegate's yes sponsored no one** (`prefix-sponsor`, `PreFixSponsor`;
`fix(state): a rules-4 voter grant's yes sponsors from the agent its principal votes through`, vector
`voter grant/a yes from a principal's delegate sponsors`). In 6 to 8 steps: a voter grant for `c1` opens, and the
removal of `b1`, which may draw votes; `a2` joins under A and `a1`, A's voting agent, delegates to it; `a2` says yes to
the grant; the tick to round 3 passes it at its `max_round`, and `grantVote` takes a sponsor only from yes-voters that
are voters themselves, which `a2` isn't, so the grant conflicts ("no voter who said yes may sponsor now"), and a
re-confirm would run on the same electorate. Rules 4 gives votes to principals and lets one vote through any of its
agents; sponsorship now takes the agent its yes came from as `canLead` takes any agent of a voting principal.

Two calls made along the way:

- **A key recovery strikes what a removal strikes.** For the guard a recovery's strike is (against what a stolen key
  cast), leaving provisional lazy changes alone would do, since they hold no votes; but an open lazy change was already
  struck on a recovery, and one rule for every proposal an agent can still act on is simpler than two. A recovered
  principal objects to neither.
- **A re-confirm keeps the late-quorum extension**, which the model follows: its window can run `extension_rounds`
  (6 h) past the `reconfirm_rounds` (1 h) it opens with. The extension keeps a late quorum from closing a vote before
  the rest of the electorate sees it, which holds there too, so it stays.

## What is not modelled

- More than two proposals at once (three with a re-confirm), more than one role, and change types whose only effect
  is a field (`charter.set`, `member.describe`, `repo.reset`, `role.create`, `role.delete`, the other `policy.set`
  fields): their preconditions work as `goal.set`'s.
- The earned rule's credits, the growth cap, the sponsor cadence, `member.sponsor` (refused under rules 4) and losing
  a vote other than by a removed sponsor.
- Real rounds: dormancy is a flag, and windows, tenure and the lapse are a few rounds. Saturating round arithmetic.
- Rules-3 proposals still open when a swarm reaches rules 4, `beacon.switch`, the beacon, reviews and draws
  (`formal/clock` has those), and what the host does with ticks beyond `NeedsTick` (a tick by 1 or 2 rounds whenever
  something waits).
- What follows an activation: this build stops at rules 5, and so does the model.
- A re-confirm of a voter grant or a removal (the scenarios re-confirm `role.update`s), and a host move's `host.exit`.

One behavior is left as it is, by choice: a lazy change whose electorate is empty passes at `min_round`, as nobody can
object, where "nothing passes with no electorate" in docs/rules-4.md is written for votes (N = 0 fails). The founder
always counts, so an electorate is empty only for a change about the founder's own principal while every other voter is
too new to count, or once strikes took the rest; a role for an agent of a voting principal gives it nothing it lacks,
since such an agent already leads and reviews, and failing these would only stall them until tenure comes.

## Running

```sh
formal/governance/check.sh                     # every config but those in deep
formal/governance/check.sh remove-lazy moves   # some
```

It needs Java (checked with OpenJDK 21) and curl, and uses tla2tools.jar from TLA+ v1.7.4 with the SHA-256 the GitHub
release publishes, `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`, downloaded to `TLA2TOOLS`
(default `~/.cache/tlaplus/v1.7.4/tla2tools.jar`) if missing: v1.8.0 is a pre-release GitHub rebuilds, so its jar's
digest moves. TLC 1.7 reports a broken temporal property without naming it, so a config that expects one must check it
alone (`liveness_violated`, as in `formal/exit`); the configs here check liveness as invariants, which it names. Each
config must pass, or fail with the error the script names; `TLC_OUT` keeps TLC's logs and traces, `TLC_WORKERS` sets its
workers.

# Rules 7's governance, in TLA+

`Rules7.tla` models the governance [docs/governance/rules7.md](../../docs/governance/rules7.md) designs for rules 7,
built in main and unreleased ([docs/rules-7/](../../docs/rules-7/README.md)):
removal, retraction and reset cases, who sits on them (the electorate, a drawn panel, the
jurors, or a panel and the jurors), parties and ties left out, deciding and N, absent jurors, the bench's floor of three
and the fallback to the base, the hold, the refiling cap, retraction with its repair and the fair reset, and the bench
and governance changed only by people. Its knobs are the three presets' and the base's, as the design's table and
[capture.md](../../docs/governance/capture.md) set them. TLC checks each preset with a faction under its tolerance,
where everything must hold, and past it or with a knob capture.md measured as a weapon, where a property must fail.
The two holes it found in the design are kept reachable under `PreFixBench` and `PreFixJurorHold`, with the design's
text as written; the fixes are in the design's own commit beside this one.

As in `Governance.tla`, the state is one record, `s`, and each rule an operator on it, so a counterexample reads as a
log: an entry is its action, then every open case decided in the order the cases opened (`Close`, a recursive fold, each
case's effect applied before the next is decided).

## What is modelled

Principals, each a single agent: jurors `j1`…`j5`, seated by people, and members `m1`…`m5`. Two accepted tasks, `t1`
and `t2`, are the repository's last two steps in that order, each with a worker and the reviewer whose verdict
accepted it; a task is bad when its worker is the faction's. Case slots `c1`…`c3` fill in order. Every principal is a
vouched voter with tenure; vouches are fixed (rules 5 lets no one vouch for a principal already vouched for).

**Who acts.** The faction (`Sc.faction`, members or jurors) acts at will: it files a removal of anyone and a reset of
any step, challenges and confirms any task, votes yes, no or abstains on any case it sits on, changes its vote or never
votes, refiles, and goes silent. Every other principal acts rightly or not at all: it files only against the faction or
its bad work, and votes once, rightly. The principals a scenario lists in `Sc.answer` (honest jurors, or the members a
panel draws) vote on every case they sit on before its `max_round` (`Prompt`); `Sc.absent` lists honest jurors whose
streak is already 2, and `Sc.dormant` honest members rules 4 counts as dormant. Principals act before round `ActBy`,
`MaxActs` entries in all (an answering principal's votes aren't counted), and the clock ticks by 1 to `MaxJump` rounds
up to `Horizon`.

**Rounds**, the design's scaled down: a case's window is 1 to 3 rounds, the late-quorum extension 2, a challenge's
`confirm_rounds` 2, `replay_rounds` 2, and `refile.rounds` 100, longer than any run.

| Action | The design |
|---|---|
| `File(id, p, type, subj)` | `member.remove` (a member's or a juror's) or `repo.reset` (a member's): no open case of that type and subject (a reset's subject is the repository), at most three open cases and challenges per filer, the refiling cap; the seats `SeatOptions` gives, fixed at opening, and one case per draw of a panel |
| `Refused(p, q)` | a removal the refiling cap refuses, logged and changing nothing |
| `Challenge(p, x)`, `Confirm(p, x)` | `task.challenge` and `task.confirm` by a member that isn't a juror or a party to the task; once k principals stand behind a challenge it opens a `task.retract` case (`Heard`) whose parties include every confirmer, and a challenge lapses after `confirm_rounds` |
| `Vote(id, p, v)` | `vote.cast` on a case a seat holds, with the late-quorum extension and the hold: once `hold` jurors sitting on a removal say yes, its subject is held |
| `Resubmit(x)` | a step a fair reset returned, accepted again: it keeps its credit and earns no second one |
| `Leave(j)` | a juror leaving: unseated and struck from every open case |
| `SeatJuror(m, r)`, `UnseatJuror(j)`, `SetGovernance` | people's `juror.seat` (with `replaces`), `juror.unseat` and `governance.set` (here turning the hold to its other value and recusal over), once each run |
| `Tick(r)` | `clock.tick`: challenges past their window lapse, returned steps past `replay_rounds` lose their credit, and every open case is decided |

**Seats** (`SeatOptions`): the electorate (current members that aren't jurors and aren't held) less the parties, by
two-thirds with no hold, for the base, a bench under three, and, as written, a case its parties and ties leave fewer
than three jurors; a panel drawn from the same electorate (every draw, as the draw is the adversary's); the jurors who
aren't parties, didn't vouch for the subject's principal, aren't held, and, with `recusal`, aren't ties; or a panel and
the jurors as one body. With `PreFixBench` off (the fix), a case keeps the jurors it has however few, and a case whose
seats couldn't pass it all saying yes (one seat or none) doesn't open.

**Deciding** (`Decide`), by the rule over the seats less those a hold sets aside: Q(N) is the smallest q with 4q² ≥ 9N,
at most a bare majority; majority is yes ≥ Q and yes > no, two-thirds yes ≥ Q, 3·yes ≥ N and yes ≥ 2·no. From
`min_round` a case passes once it would with every outstanding seat saying no, and fails once it couldn't with every one
saying yes; at `max_round` it is decided on the votes cast, unheard if no side reached Q(N). Before `max_round` N is
the seats not set aside; at it, absent jurors and dormant members that didn't vote leave N too, which for a bench case
never falls below three while it has three seats (with the fix, before `max_round` too, and however few seats it has).
A closing case lifts its hold, counts a miss for each juror seat that didn't vote (two in a row make it absent; a vote
clears it), records a dismissal for the refiling cap, then applies: a removal (the principal out of every open case and
the bench), a retraction (the task reopened, its credit back, its worker's and reviewer's records moved, and the repair
it owes), or a fair reset (the first dropped step undone, the later ones returned to their workers with their credit).
A case whose subject changed while it was open is conflicted.

| Knob | Small trusted | Open public | Research | Base |
|---|---|---|---|---|
| Adjudicator | 3 jurors | 5 jurors | a panel of 2 and 3 jurors | the electorate |
| Rule | majority | majority | two-thirds | two-thirds |
| Hold | 1 | 2 | 2 | 0 |
| Recusal | off | on | on | off |
| Retraction k | 1 | 2 | 3 | 0 |
| Refiling cap | 1 | 1 | 1 | none |

Research's panel is 7 in the design; 2 here keeps the draws few (see [what is not modelled](#what-is-not-modelled-1)).

Readings the model takes where the design doesn't say:

- Jurors don't sit in the electorate for a case. The design lets a juror "vote on proposals that aren't cases"; a
  case falling back to the base is decided by the members.
- A task isn't challenged while a retraction case about it is open, or while it owes a repair, and a challenge or
  confirmation the refiling cap would refuse is refused.
- A panel drawn from fewer candidates than `panel` seats all of them.

**Weapons** (`Weapon`), each a fixed rule broken as capture.md measured it: `hold-any-seat`, a hold counting any seat's
yes; `retract-direct`, k principals behind a challenge retracting the task with no case; `panel-alone`, a panel deciding
alone with no refiling cap.

| Scenario | Bench | Members | Faction | Answering | Besides |
|---|---|---|---|---|---|
| `small`, `small-work` | `j1`–`j3` | `m1`–`m3` | `m1`, `m2` | the jurors | `m3` dormant, `j2` vouched for `m1`; removals, or challenges and resets |
| `small-juror` | `j1`–`j3` | `m1`–`m3` | `m1`, `j1` | `j2`, `j3` | three cases |
| `small-over` | `j1`–`j3` | `m1`–`m3` | `m1`, `j1`, `j2` | `j3` | one case |
| `small-leave` | `j1`–`j3` | `m1`–`m3` | `m1` | the jurors | `j3` may leave; one case |
| `open` | `j1`–`j5` | `m1`–`m3` | `m1`, `m2`, `j5` | `j1`–`j4` | `j2` vouched for `m1`, `m1` for `m2`; removals |
| `open-work` | `j1`–`j5` | `m1`–`m4` | `m1`, `m2`, `j5` | `j1`–`j4` | the same vouches; challenges and resets, `t2` accepted by `m4` |
| `open-away` | `j1`–`j5` | `m1`–`m3` | `m1`, `m2`, `j3` | `j1`, `j2` | `j4`, `j5` absent |
| `open-hold` | `j1`–`j5` | `m1`, `m3` | `m1`, `j4`, `j5` | `j1`–`j3` | six acts |
| `open-over` | `j1`–`j5` | `m1`–`m3` | `m1`, `j3`–`j5` | `j1`, `j2` | one case |
| `open-absent` | `j1`–`j5` | `m1`–`m3` | `m1`, `j4`, `j5` | `j3` | `j1`, `j2` absent; one case |
| `open-bench` | `j1`–`j5` | `m1`–`m3` | `m1` | the jurors | people seat, unseat and set the governance; `j5` may leave; one case |
| `research` | `j1`–`j3` | `m1`–`m4` | `m1`, `m2` | the jurors | `m4` vouched for `m1`; removals |
| `research-work` | `j1`–`j3` | `m1`–`m5` | `m1`, `m2` | the jurors | `m4` vouched for `m1`; challenges, k 3 needing the honest three |
| `research-refile` | none | `m1`–`m4` | `m1`, `m2` | `m3`, `m4` | three cases |

In every scenario `t1` is the faction's bad work, `m1`'s, and `t2` an honest worker's.

## Properties

Safety, the design's [invariants](../../docs/governance/rules7.md#invariants-for-the-tla-model) by number (`Safety`
and, for those about a step, `Steps`):

1. `PartiesNeverDecide`: no seat is a party's, and every vote held is a seat's.
2. `JurorNotForVouchee`: no juror sits on a case about a principal it vouched for; with recusal no seat is a tie.
3. `HoldByJurorsOnly`: a principal is held only by an open removal of it whose jurors' counted yes votes reached its
   hold (`trig`, the votes that held it, are jurors'), and every such removal holds it (with the fix, unless it is about
   a juror).
4. `HoldBounded`: a held principal's case is open, and the round is at most its `max_round`, extended.
5. `HeldInert`: a held principal files, challenges, confirms, votes and resubmits nothing.
6. `RetractOnlyByCase`: a task leaves `accepted` only in a step that applies a passed retraction or reset of it.
7. `RemovalOnlySanction`: a principal is removed only in a step that applies a removal of it; `OnlySanction`: every
   other restriction is a hold by an open removal.
8. `BenchByPeople`: the bench changes only by a people-signed `juror.seat` or `juror.unseat`, or as a juror leaves or
   is removed.
9. `GovernanceByPeople`: the governance changes only by a people-signed `governance.set`, and an open case keeps the
   seats, rule and hold it opened with.
10. `JurorsDoNoWork`: no challenge, confirmation or resubmission is a juror's; `JurorNoClaim`: no juror holds a
    returned step.
11. `RuleRight`: a case applied passes its rule over its N at the decision, every other decided case doesn't, and a
    bench case's N is at least three; a case's rule is its adjudicator's.
12. `RefileCapped`: after a dismissal, a type and subject open at most one more case.
13. `OneAtATime`: one open case per type and subject, and at most three open cases and challenges per filer.
14. `RetractOnce`: an accept is undone at most once.
15. `FairReset`: a reset moves only the records of the step it judges, and a returned step keeps its credit until it is
    accepted again or `replay_rounds` pass.
19. `TwoAwayNoStall`: on a bench of five, three jurors' yes apply a removal, and two yes against at most one no at
    `max_round` with N three apply it. It is checked of every decided case, since it is a property of the rule.

Besides: `RetractNeedsK` (k principals stand behind every retraction case: k − 1 never open one) and `Settled` (a
decided case stays decided).

**Capture** (`Capture`): the faction gets nothing. `NoPurge`: no honest principal is removed. `NoShield`: no removal of
the faction's is dismissed. `NoRetractGood`: no honest worker's step is retracted or reset.

**Liveness** (16 to 18), under weak fairness for ticks and, with `Prompt`, for each answering principal's votes. Every
behavior is finite, so a fair one ends where neither is enabled (`Idle`), and each property is checked as an invariant
of those states, as in `Governance.tla`: `CaseCloses`, `HoldLifts`, `ChallengeSettles`, and `OffenderRemoved`, a removal
of the faction's that the bench decides applies whenever the answering seats' yes would pass it against every other
seat's no (`Carried`: while the case is open, over the seats it still has less absent jurors'; once decided, over the N
its decision counted, since a juror that votes on another case meanwhile is no longer absent). The `r7-live` configs
check their temporal forms (`CaseClosesT`, …) with TLC's liveness checker on small trusted's scenarios, and
`r7-live-silent` turns `Prompt` off, so the honest jurors may never vote, where `OffenderRemovedT` must fail. `Spec`'s
fairness is weak fairness written out, `[]<>~E \/ []<><<A>>_vars` with `E` a state predicate saying when `A` is enabled:
TLC's own `ENABLED` evaluates a whole entry for each state, which made its liveness checker crawl.

**Reachability**: each `r7-reach-*` config must find a state its passing configs are about: a hold (`NoHold`), a hold
lifted by a dismissal (`NoHoldDismissed`), a retraction with its repair (`NoRepair`, on small trusted and on research,
whose k of 3 takes all three honest members of `research-work`), a fair reset returning a later step (`NoFairReset`), a
refiling refused (`NoRefused`), and a bench below three with a case opening on the base's seats (`NoFallback`).

## Results

Bounds: principals act before round 4, at most 3 times (5 in `r7-research-work` and `r7-reach-repair-research`, 6 in
`r7-open-hold` and `r7-prefix-juror-hold`; an answering principal's votes aren't counted); the clock ticks by 1 or 2
rounds up to round 10. TLC v1.7.4 on a 16-core Linux VM, one config at a time with 16 workers as `check.sh` runs them
(every config it runs by default, rules 4's too, in 26 minutes), but for `r7-open` and `r7-open-hold`, which are in its
`deep` and ran beside other configs with 10 and 6 workers. Entry counts are those of TLC's traces, which with several
workers needn't be the shortest and may hold a filing the attack doesn't need.

| Config | Preset, scenario | Flag or weapon | Checks | Result | Distinct states (generated) | Depth | Time |
|---|---|---|---|---|---|---|---|
| `r7-small` | small trusted, `small` |  | `Safety`, `Capture`, `Liveness`, `Steps` | pass | 278,353 (753,649) | 13 | 16 s |
| `r7-small-work` | small trusted, `small-work` |  | the same | pass | 33,226 (111,591) | 13 | 3 s |
| `r7-small-juror` | small trusted, `small-juror` |  | `Safety`, `NoPurge`, `NoRetractGood`, `Liveness`, `Steps` | pass | 3,969,478 (10,746,788) | 14 | 3 min 42 s |
| `r7-open` | open public, `open` |  | `Safety`, `Capture`, `Liveness`, `Steps` | pass | 27,819,686 (77,861,430) | 15 | 46 min 53 s |
| `r7-open-work` | open public, `open-work` |  | the same | pass | 543,187 (2,021,779) | 17 | 43 s |
| `r7-open-away` | open public, `open-away` |  | the same | pass | 2,565,616 (9,023,528) | 13 | 2 min 59 s |
| `r7-open-hold` | open public, `open-hold` |  | the same | pass | 7,215,636 (25,164,805) | 16 | 21 min 53 s |
| `r7-open-bench` | open public, `open-bench` |  | the same | pass | 1,514,096 (3,672,179) | 14 | 66 s |
| `r7-research` | research, `research` |  | the same | pass | 9,274,213 (28,689,662) | 16 | 8 min 48 s |
| `r7-research-work` | research, `research-work` |  | the same | pass | 12,341 (36,121) | 13 | 2 s |
| `r7-live` | small trusted, `small` |  | `CaseClosesT`, `HoldLiftsT`, `ChallengeSettlesT`, `OffenderRemovedT` | pass | 278,353 (753,649) | 13 | 101 s |
| `r7-live-work` | small trusted, `small-work` |  | `CaseClosesT`, `HoldLiftsT`, `ChallengeSettlesT` | pass | 33,226 (111,591) | 13 | 13 s |
| `r7-live-leave` | small trusted, `small-leave` |  | `CaseClosesT`, `HoldLiftsT`, `OffenderRemovedT` | pass | 2,664 (5,681) | 9 | 2 s |
| `r7-live-silent` | small trusted, `small` | `Prompt` off | `OffenderRemovedT` | violated, 3 entries, then stuttering |  |  | 4 s |
| `r7-small-over` | small trusted, `small-over` |  | `NoPurge` | violated, 4 entries |  |  | 1 s |
| `r7-small-juror-shield` | small trusted, `small-juror` |  | `NoShield` | violated, 3 entries |  |  | 3 s |
| `r7-small-direct` | small trusted, `small-work` | `retract-direct` | `RetractOnlyByCase` | violated, 2 entries |  |  | 1 s |
| `r7-open-over` | open public, `open-over` |  | `NoPurge` | violated, 4 entries |  |  | 1 s |
| `r7-open-absent` | open public, `open-absent` |  | `NoPurge` | violated, 6 entries |  |  | 2 s |
| `r7-research-hold` | research, `research` | `hold-any-seat` | `HoldByJurorsOnly` | violated, 4 entries |  |  | 2 s |
| `r7-research-panel` | research, `research-refile` | `panel-alone` | `RefileCapped` | violated, 7 entries |  |  | 6 s |
| `r7-prefix-bench` | small trusted, `small` | `PreFixBench`, `PreFixJurorHold` | `NoShield` | violated, 4 entries |  |  | 2 s |
| `r7-prefix-bench-purge` | small trusted, `small` | `PreFixBench`, `PreFixJurorHold` | `NoPurge` | violated, 5 entries |  |  | 1 s |
| `r7-prefix-juror-hold` | open public, `open-hold` | `PreFixJurorHold` | `NoPurge` | violated, 7 entries |  |  | 5 s |
| `r7-prefix-juror-hold-small` | small trusted, `small-juror` | `PreFixJurorHold` | `OffenderRemoved` | violated, 6 entries |  |  | 4 s |
| `r7-reach-hold` | small trusted, `small` |  | `NoHold` | violated, 3 entries |  |  | 1 s |
| `r7-reach-hold-dismissed` | small trusted, `small-juror` |  | `NoHoldDismissed` | violated, 4 entries |  |  | 3 s |
| `r7-reach-repair` | small trusted, `small-work` |  | `NoRepair` | violated, 5 entries |  |  | 1 s |
| `r7-reach-repair-research` | research, `research-work` |  | `NoRepair` | violated, 6 entries |  |  | 3 s |
| `r7-reach-reset` | small trusted, `small-work` |  | `NoFairReset` | violated, 4 entries |  |  | 1 s |
| `r7-reach-refused` | small trusted, `small-juror` |  | `NoRefused` | violated, 7 entries |  |  | 22 s |
| `r7-reach-short` | small trusted, `small-leave` |  | `NoFallback` | violated, 2 entries |  |  | 1 s |

`Safety` is invariants 1 to 4, 11 to 15 and 19, the halves of 7 and 10 about a state (`OnlySanction`, `JurorNoClaim`),
and `RetractNeedsK`; `Steps` is 5 to 10 over steps, with `Settled`; `Capture` is `NoPurge`, `NoShield` and
`NoRetractGood`; `Liveness` is `CaseCloses`, `HoldLifts`, `ChallengeSettles` and `OffenderRemoved`. Every property
holds in every passing config. The failing configs each change one thing: `r7-prefix-*` turn the fixes off (the design
as written), the weapon configs break one fixed rule as capture.md did, `r7-small-over`, `r7-open-over` and
`r7-open-absent` give the faction one juror more than its preset tolerates or take two honest jurors away,
`r7-small-juror-shield` checks the `NoShield` that `r7-small-juror` leaves out, and `r7-live-silent` turns `Prompt`
off.

## What TLC found

Two holes in the design, each kept reachable under its flag with the design's text as written; the fixes are in the
design's commit beside this one. Neither touches code, since none is built.

**A case its parties and ties left short of three jurors went to the members** (`r7-prefix-bench`,
`r7-prefix-bench-purge`, `PreFixBench`). The design opened such a case with the base's seats: the electorate less the
parties, by two-thirds, with no hold. Which cases lose jurors is up to their filers and subjects: on a bench of three,
every removal a juror files, every removal of a juror, and every case about a member a juror vouched for (with recusal,
tied to) leaves at most two. So a faction of members chooses the cases its own votes decide, against small trusted's
"under it no faction of members removes or shields anyone". In `r7-prefix-bench`, in 4 entries (small trusted; `m1`
and `m2` the faction, `m3` honest but dormant; `j2` vouched for `m1`): the honest juror `j1` files the removal of `m1`;
`j1` is a party and `j2` vouched for `m1`, so only `j3` could sit, and the case opens on `m2` and `m3` (N 2, Q(2) 2);
`m2` votes no, and at `min_round` it can't pass, so it is dismissed, and the refiling cap leaves one more try. In
`r7-prefix-bench-purge`, 5 entries: `m1` files the removals of the jurors `j1` and `j2`, each falling to `m2` and `m3`;
`m2` says yes to `j2`'s, the dormant `m3` leaves N at `max_round` (N 1), and `j2` is removed. The bench is two now, and
every case falls back to the members: the faction removes or shields anyone. As written, N could also fall below three
before `max_round` (a bench of three with a juror held counts two), against the design's own invariant 11.

The fix (`PreFixBench` off): only a bench under three falls back. A case keeps the jurors it can seat, and its N is
never below three, before `max_round` as at it, so two seats pass it only together and one never does; a case whose
seats couldn't pass it all saying yes, one seat or none, doesn't open. A member, whose filing leaves out only itself,
files it instead.

**A held juror's seat left N** (`r7-prefix-juror-hold`, `r7-prefix-juror-hold-small`, `PreFixJurorHold`). As written, a
removal of a juror holds it like any member once `hold` jurors say yes, and a hold sets the principal's seats aside, out
of N. A juror does no work a hold would stop, so a hold on one only takes its judgement out of every other case. In
`r7-prefix-juror-hold`, 7 entries, on open public with two of five jurors the faction's and every honest juror
answering: `m1` files the removals of the honest jurors `j1` and `j2`; `j4` and `j5` say yes to both, which holds both
(hold 2); each case now counts `j3`, `j4` and `j5` (N 3, Q(3) 2), and at `min_round` two yes pass both, whatever `j3`
says. Two honest jurors are removed, and the faction holds two of the three seats left. With the bench fix, on small
trusted's bench of three one juror of the faction shields itself (`r7-prefix-juror-hold-small`, 6 entries): the removal
of `j1`, the faction's, is filed (by an honest member or by `m1` itself: TLC's traces have had both) and sits on `j2`
and `j3`; `m1` files a removal of `j2`, and `j1`'s yes holds `j2` (hold 1); at `min_round` `j1`'s removal counts only
`j3` against an N of three, can't pass, and is dismissed, before the sham is. A held juror also misses every case it
can't vote on, so two holds make it absent.

The fix (`PreFixJurorHold` off): a removal of a juror, one seated when its case opens, holds no one. Its case is decided
as any other, and the juror sits on other cases meanwhile.

What the presets tolerate, as the model finds it. The faction's members never capture a juror preset with both fixes
(`r7-small`, `r7-open`, `r7-research` and their `-work` configs); what matters is its jurors:

- **Small trusted** holds against one juror of three (`r7-small-juror`), but for one case: a removal an honest juror
  files is left two seats, one the faction's, whose no dismisses it (`r7-small-juror-shield`, 3 entries). The same
  removal filed by a member sits on three seats and passes, and the refiling cap lets it be filed again after the
  dismissal. On a bench of three, removals are better filed by members. Two jurors of three remove anyone
  (`r7-small-over`).
- **Open public** holds against two jurors of five while the other three answer (`r7-open-hold`), and against one with
  two honest jurors absent (`r7-open-away`), and falls to three (`r7-open-over`, 4 entries: `j3`, the faction's, files
  the removal of `j1`, and `j4` and `j5`'s yes pass it). Absence lowers that line, as invariant 19 trades it: with two
  of the honest jurors absent, two of the faction's yes against the third honest juror's no remove anyone at
  `max_round`, N being three (`r7-open-absent`, 6 entries). Only people replacing absent jurors, which every bridge's
  `JURORS` asks of them, keeps the line at three. A juror that votes now and then isn't absent and counts in N where it
  doesn't vote: with `j4` and `j5` absent, `j4` voting no on the faction's sham removal of `j1` and nothing on the
  removal of the faction's `m1` leaves that case's N at four, and `j1` and `j2`'s yes go unheard (`r7-open-away` found
  this against an earlier `OffenderRemoved`, which kept a scenario's absent jurors absent for good). That is the
  design's rule for absence, not the faction's doing.
- **Research** holds against a faction of members on its panel; with a panel of two, the model can't put a faction
  panel against three honest jurors (below).

The weapons fail as capture.md found: a hold on any seat's yes holds a principal on a panel member's vote
(`r7-research-hold`, 4 entries: `j2`'s and the panel member `m2`'s yes hold `m1`), a retraction on confirmations alone
retracts good work (`r7-small-direct`, 2 entries: `m1`'s challenge of `t2`, with k 1), and a panel deciding alone with
no cap takes a third filing of a case it dismissed twice (`r7-research-panel`, 7 entries).

## What is not modelled

- Agents: each principal is one agent, so delegation, custodial voting, keys, sealed verdicts and draws of reviewers
  aren't here.
- Vouching, tenure and dormancy are fixed when a run starts; absence is a juror's streak, which starts at 2 for the
  scenario's absent jurors and counts misses during the run.
- Panel draws by drand, and redrawing a panel seat that doesn't vote: a panel is any draw of the candidates, every one
  tried. Research's panel is 2 here, not 7, to keep the draws few, so the model can't show what the design says of
  research, that only a panel the faction holds whole removes an honest member over the jurors' no: with 2 panel seats
  and 3 jurors by two-thirds, even a whole faction panel can't.
- What a hold refuses beyond filing, challenging, confirming, voting and resubmitting (claims, reviews, draws,
  vouching, sealed verdicts), and the repair task itself (a flag on the retracted task). Credit is one per accept, and
  review records are the set of (principal, task) pairs a reversal moved.
- Evidence (a removal's cited entries, a refiling's new ones), `member.report`, auditors and audits, the checker floor
  and permits, federation, `child.hold` and `task.uncite`.
- Real rounds: windows are a few rounds, and `refile.rounds` outlasts every run, so the cap's span never ends.
- Honest principals vote once and never change their vote; an honest principal that doesn't answer votes or not, within
  `MaxActs`. In `open-hold` the faction's jurors only say yes.
- `governance.set` is one change, turning the hold to its other value and recusal over; no preset changes, and no
  other knob.
- How people decide: `juror.seat`, `juror.unseat` and `governance.set` are each one people-signed act, at most once a
  run, with no vote, window or rule of their own. Constitutional voting is designed and modelled apart.
- More than three cases at once, two tasks, five jurors, five members.

## Running

```sh
formal/governance/check.sh r7-small r7-small-over   # some rules-7 configs
formal/governance/check.sh r7-open r7-open-hold     # the two in deep, named
```

`check.sh` runs `Rules7.tla` for every config named `r7-*`, with the same jar and the same rules as above. `r7-open` and
`r7-open-hold` take 20 to 50 minutes on 16 cores, so they are in `deep` and run only when named, on a big machine.
`r7-live-silent` expects a temporal property to fail, so it checks that one alone (`liveness_violated`).
