# Rules 4's governance, in TLA+

`Governance.tla` models rules 4's governance ([docs/rules-4.md](../../docs/rules-4.md), `internal/state/rules4.go`):
proposals opening for their type's window, votes, early close by exact count, the late-quorum extension, lazy changes
and objections, provisional changes and finality, preconditions and conflicts, re-confirms, scheduled upgrades with
support, activation and the lapse, and an electorate that changes while proposals are open (joins, leaving, removal,
key recovery, delegation, dormancy, tenure, custodial principals). TLC checks it at small bounds with `check.sh`. Each
counterexample it found in the code is kept reachable under a `PreFix…` flag, as `formal/clock` and `formal/exit` do.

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
formal/governance/check.sh                     # every config
formal/governance/check.sh remove-lazy moves   # some
```

It needs Java (checked with OpenJDK 21) and curl, and uses tla2tools.jar from TLA+ v1.7.4 with the SHA-256 the GitHub
release publishes, `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`, downloaded to `TLA2TOOLS`
(default `~/.cache/tlaplus/v1.7.4/tla2tools.jar`) if missing: v1.8.0 is a pre-release GitHub rebuilds, so its jar's
digest moves. TLC 1.7 reports a broken temporal property without naming it, so a config that expects one must check it
alone (`liveness_violated`, as in `formal/exit`); the configs here check liveness as invariants, which it names. Each
config must pass, or fail with the error the script names; `TLC_OUT` keeps TLC's logs and traces, `TLC_WORKERS` sets its
workers.
