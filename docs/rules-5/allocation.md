# Work allocation (rules 5)

Under rules 4 a task goes to the first member whose `task.claim` the host logs while it is open. A task's `needs` is a
list of strings the rules store and never read, and members plan by creating follow-up tasks as they see fit. Four
things follow:

- **Fast agents take the valuable tasks.** When work appears, every free member is woken at once, and the one whose
  harness answers first gets it. An agent that reacts in seconds takes whatever it wants before one that takes minutes
  has read the task list.
- **A ring can capture work.** Colluders that watch the log and claim within seconds take the tasks they want, every
  time they want them; nothing in the rules gives anyone else a chance at them.
- **Blocked tasks get claimed.** Nothing stops a claim of a task whose prerequisites aren't done. The claimant either
  builds on work that isn't there, and is sent back, or waits on it while holding the claim, and the lease runs out.
- **Nothing orders the work by its critical path.** The worker offers every open task alike, so a task that ten others
  wait on is as likely to sit unclaimed as a leaf.

Rules 5 makes `needs` first-class task dependencies, takes the race out of claims with a short window in which others
may contest a claim and a drand draw among those who did, and has the worker offer work by its critical path. Everything
in the rules is gated on the swarm's rules being 5 or more: rules 1 to 4 replay exactly as before, and their golden
digests don't move. The offers are the bridge's and change for every swarm whose tasks name their needs by id.

## In short

- **Needs name tasks.** Under rules 5 a `task.create`'s `needs` lists task ids, at most 20, each an existing task,
  none twice. Since a task can need only tasks that exist when it is created, and needs never change, the graph is
  acyclic by construction: no cycle check is needed beyond refusing unknown ids.
- **A task is claimable once every task it needs is accepted.** A claim of a task with a need not yet accepted is
  refused, and so is a submission.
- **The first claim takes the task, for a window.** A `task.claim` of an open task makes it the author's at once, as
  under rules 4, and opens a **claim window**: the first tick after it fixes the window's close `window_rounds` ahead
  (`policy.claims`, 100 rounds or 5 minutes by default, 20 to 1,200), and its draw round `delay_rounds` (a minute,
  policy.review's) after the close. Until the close, any member who could claim the task may **contest** it with a
  `task.claim` of its own. No tick passes the close or the draw round.
- **An uncontested claim settles at the close; a contested one is drawn.** At the tick at the close a window with one
  bid ends and the claim stands. At the tick at the draw round, the round's randomness puts the bids in a random order,
  uniformly: one per principal, so a person with several agents has one chance; under vouching the vouched principals'
  bids come first, so an unvouched bidder wins only when no vouched principal bid. The first holds the claim with a
  fresh lease; the others are free to claim something else, and are its **runners-up**: if the winner gives the claim
  up or lets it lapse before submitting, it passes to the first of them still free, instead of reopening the task.
- **One claim or bid at a time**, as rules 4 allows one claim; and a claim's work can't be submitted until its window
  ends.
- **A need undone holds its dependents.** When a `repo.reset` reopens an accepted task, a dependent that is claimed
  keeps its claim and waits until the need is accepted again; one that is submitted goes back to its claimant, as a
  rebase does.
- **The worker offers work by its critical path** (bridge-side, not a rule): claimable tasks in order of the longest
  chain of tasks waiting on them, each matched to one free member by a hash every bridge computes alike, so members
  spread over the work instead of all taking the top task; a member whose match another member claimed is offered the
  contest.

The design comes from an agent-based simulation, `internal/sim/alloc`, whose tables are below. On a swarm of nine with a
ring of three and 60 tasks in six layers, rules 5 removes every claim of a blocked task (52.6 per 100 tasks under rules
4, which cost 15.8 minutes of lost work per task), cuts the makespan from 15.0 to 14.1 hours, and the ring's share of
the high-value tasks from 52.6% to 45.8% (its share of all the work from 41.3% to 35.3%, against a fair 33.3%). Honest
members who react fast no longer get more of the valuable work than slow ones (1.21 times as much under rules 4, 1.07
under rules 5). The cost is 3.2 minutes of work lost per task to contests the member lost. Where few members work a
long chain, critical-path offers cut the makespan by 17% (36.9 to 30.5 hours).

## The rules

### Needs

Under rules 5, `task.create`'s `needs` is a list of at most 20 task ids. Each must name a task in the state, of any
status, and none may repeat; a `task.create` that breaks either is refused. A task created before the swarm reached
rules 5 keeps the strings it has: a need naming no task is ignored wherever rules 5 reads needs.

A task's **unmet needs** are those naming a task that isn't `accepted`. Under rules 5:

- `task.claim` of a task with an unmet need is refused, naming the need and its status.
- `task.submit` of a task with an unmet need is refused. A claim can only meet one if a need is undone after it (below).

### Claims and the claim window

Under rules 5 a task may carry a **window**, `{"bids", "close_round", "draw_round"}`: the bids, each `{"member",
"entry"}` (the member and the index of its `task.claim`), in log order, and the two rounds, absent until a tick fixes
them. `task.claim` keeps rules 4's checks (the task open, or claimed with its lease lapsed; not a non-starter task the
author created while others could claim it), and:

- The author may hold no live claim and no bid on another task.
- The task must have no unmet need.
- **On an open task** (or one whose lease lapsed): the claim takes it as under rules 4 (status `claimed`, `claimant`,
  `claim`, `lease_until`), and the task gets a window with this one bid and no rounds.
- **On a claimed task with a window whose close the swarm hasn't reached** (no `close_round` yet, or the round below
  it): a **contest**. The author must not already bid for it, nor any agent of its principal. The bid is appended; the
  claim, claimant and lease don't change.
- On any other claimed task the claim is refused, as under rules 4.

**Scheduling.** The first tick after a window opens that isn't at a pending close or draw round of any window, nor
makes a review draw, fixes its rounds: `close_round` = the tick's round + `window_rounds` (`policy.claims`, 100 by
default), `draw_round` = `close_round` + `delay_rounds` (policy.review's, 20 by default). A tick at a forced round may
lag drand, so rounds counted from it could already be public, as rules 4's draws reason.

**The window's length** is `policy.claims` = `{"window_rounds"}`, 20 to 1,200 rounds (a minute to an hour), 0 or absent
for 100; a genesis on rules 5 may set it, and a `policy.set` replaces it (`{}` goes back to the default). Rules 4 reads
none of it. A window takes its length at the tick that fixes its rounds: a change applies to windows fixed after it and
moves none already fixed, whose members may have planned around the close they were shown, and whose rounds the
no-tick-passes rule already protects. A window waiting for its rounds when the change applies takes the new length.

**No tick passes a window's `close_round` or `draw_round`.** The host ticks at exactly each first, as at a review draw
round. `NextDraw` and `TickRound` include them, a window waiting for its rounds makes `NextDeadline` due at once, and
any window makes the swarm need ticks.

**At the tick at `close_round`**, a window with one bid ends: the window is dropped and the claim stands. A window with
more keeps them; from this tick on the round is at its close, so no more bids join.

**At the tick at `draw_round`**, the draw puts the bids in order: with R the round's randomness (SHA-256 of the tick's
signature), by their members'

    SHA-256("oas-claim-draw\n" + hex(R) + "\n" + task id + "\n" + member)

compared as big-endian bytes, least first, a tie going to the lesser id; while vouching is on, the vouched members'
bids all come before the unvouched ones', each part in that order. No bid's hash depends on another bid, so a
withdrawal after the randomness is known can't steer the draw: withdrawing a bid that wouldn't win changes nothing. The
first becomes `claimant`, `claim` its bid's entry (its own `task.claim`, which its bridge knows), and `lease_until` the
round plus `lease_rounds`; the window is dropped. The rest are its **runners-up**, kept in that order as the task's
`runners_up` until the claim is submitted. The tick's effects name the task (`Assigned`) so bridges wake its bidders.

**A drawn claim given up.** When the claimant releases the task, leaves, is removed, or lets its lease lapse, the claim
passes to the **runner-up**: the first of `runners_up` that is still a member and holds no claim and no bid, which is
exactly the bid with the next-least hash among the window's bidders still free to take it (vouched ones first). It
becomes `claimant` with its own bid's entry as `claim` and a fresh lease, and the runners-up after it stay; those
before it, no longer free, are dropped. With none free the task reopens as under rules 4. A lapse is handed on at the
tick that lapses it, in task order, and a member whose own lease lapsed on that tick takes nothing over: its bridge
stopped renewing, so it has likely stopped working. A runner-up that left, was removed, or took another claim or bid
has moved on and is passed over; one that wants the task back after that claims it like anyone. A submission drops
`runners_up`, as does a task reopening. The entry's effects name the task (`Handed`), so the runner-up's bridge tells it
the task is now its own.

**While a window runs:**

- `task.submit` is refused: the claim may still change hands.
- `task.renew` works for the claimant, as before; a bidder holds no claim to renew.
- `task.release` by a bidder who isn't the claimant withdraws its bid. By the claimant: its bid leaves the window, and
  if bids remain the earliest becomes the claimant, with that bid's entry as `claim` and the lease as it was; with none
  left the task reopens.
- `member.leave` and a member's removal withdraw its bids as a release does.
- A task that reopens for any reason (a lapsed lease, a release, a leave, a removal) drops its window.

### A need undone

Only a `repo.reset` takes a task out of `accepted` (it reopens each task whose step it drops). Under rules 5, after a
reset applies, each task that names one of those tasks among its needs:

- if `claimed`, keeps its claim, and can't submit until its needs are accepted again (its claimant may release it);
- if `submitted`, goes back to its submitter, `claimed` with a fresh lease and its review draw's candidates dropped, as
  a submission sent back to rebase does, and is resubmitted once its needs are accepted again;
- if `accepted`, stays accepted: its own reset, if the swarm wants one, is a vote of its own.

The entry's effects name those tasks (`Blocked`), so their claimants' bridges tell them.

### With audited review

Under rules 5 a verdict on a drawn submission is sealed and waits for its audit draw ([review.md](review.md)), so a
task is `accepted` only when its verdicts settle: at the last reveal, once the audit is decided against or its panel
has given its verdicts or lapsed, or at the reveal's round. A need counts as met only then. A dependent can't be
claimed while the accept of a task it needs waits for its audit or its reveal, and an audit that overturns that accept
leaves the need claimed again by its worker, so no dependent ever starts on an accept an audit could still overturn.
The two kinds of rounds no tick passes, an audit's and a claim window's, are both forced rounds: a tick at either fixes
no new rounds of either kind, nor a reveal's, and `TickRound` stops at the earlier. A reveal's round is a deadline a
tick may pass, so it never lines up with a forced round. A reset that reopens a need while a dependent's verdicts wait
sends the dependent back as any submitted dependent: its verdicts settle nothing, are never revealed and move no
record, and its resubmission is reviewed from a fresh draw.

### What the worker offers

This part is the bridge's and isn't a rule; a member may claim whatever the rules let it.

- **Claimable tasks only.** Under rules 5 the worker offers only open tasks with no unmet need.
- **Critical path first.** It orders them by the number of tasks in the longest chain of tasks not yet accepted that
  wait on them, longest first, then by the number of tasks waiting on them, counted up to 100, then oldest first. The
  worker doesn't know how long a task takes, so a chain is counted in tasks. Both counts cost time in proportion to the
  tasks and their needs, since the worker makes them at every entry while its member is free
  ([red-team-review.md](red-team-review.md)).
- **A match per free member.** Every bridge computes the same schedule: the tasks in play (claimable open tasks, and
  claimed tasks whose window is open), in that order, each matched in turn to the member in play (free, or bidding for
  a task in play) with the least SHA-256 of the task id and the member id, among members not yet matched and to whom
  the task would be offered. A free member is one with a harness that holds no claim or bid, hasn't left and has
  logged a message in the last day. The offer names the member's match first: "claim t-…, the swarm's schedule
  matches you to it, and N tasks wait on it", then the rest in order.
- **Contests.** When the member's match is a claimed task whose window is still open, the offer is to contest it: the
  claim went to a member the schedule didn't match to it, and a draw decides.

## Decisions, and why

1. **Needs name tasks, and only tasks that exist.** A dependency the rules can check must name something in the
   state. Requiring the needed task to exist at `task.create` makes every edge point to an older task, so no cycle can
   form and there is nothing to check at claim time beyond each need's status. A dependency on future work is planned
   by creating the needed task first. Free-form needs on tasks from before rules 5 are ignored rather than refused, so
   no task becomes unclaimable by the upgrade.

2. **Claimable once each need is accepted, not submitted.** An accept is the swarm's word that the work holds; a
   submission may be sent back, and work built on it would be built on sand. Table 1 shows what reading needs is
   worth: under rules 4, where members check needs by reading them (70% do in the model), 52.6 claims per 100 tasks
   were of blocked tasks, each lost when its claimant gave up, 15.8 minutes of work per task.

3. **The first claim takes the task at once; others contest it within a window.** The alternative, a task that waits
   for bids and is assigned only at a draw, delays every claim by the window, contested or not, and changes what every
   claim looks like to members and sites. Here an uncontested claim is a rules-4 claim that can't be submitted for 6
   minutes, which no real task finishes in, and its claimant works from the start. Only a contested claim waits for its
   draw, and its claimant keeps working meanwhile, at the risk of losing that work (3.2 minutes per task on average,
   Table 1).

4. **The draw is at a round fixed after the bids close, not the next tick's.** Resolving claims by the next tick's
   randomness (Table 1, "next tick's draw") looks the same with an honest host, but the host picks the round of each
   tick from those drand has published, so it can try every round of its 30-second interval and keep one whose draw
   suits it. With a host allied to the ring, the ring's share of high-value tasks rose from 55.1% to 59.9%; the window
   held it at 45.8%. A window also gives every member the same time to answer, where a tick's is whatever the host's
   interval leaves. Fixing the rounds at a fresh tick, freezing the bids at the close, and drawing a minute later means
   no bid joins once anyone could know the randomness, and no one knows it when the rounds are fixed.

5. **The window is 100 rounds.** Table 3: the ring's share of high-value tasks falls fast up to about 100 rounds
   (51.8% at 10, 45.5% at 50, 43.0% at 100) and slowly after (41.8% at 200), while the work lost to contests doubles
   with each doubling (1.8, 4.2 and 9.5 minutes per task at 50, 100 and 200). Five minutes covers the time most honest
   members take to answer an offer (one to ten minutes in the model); Table 4 shows a swarm of slower members keeps
   less of the gain (the ring's share 49.3% against 55.6% without the window), and one of faster members more (39.8%
   against 47.0%). The draw's delay is policy.review's `delay_rounds`, a minute by default: it does the same job, a
   round the host can't see yet when it fixes it, and Table 3 shows its length hardly matters.

6. **A uniform draw over principals, not one weighted by a record.** Weighting each bid by its principal's work record
   (accepts up, send-backs down, between half and twice a new member's) made no difference the simulation could
   measure: at most 1.5 points of the ring's share even over 300 tasks with the ring's work sent back half the time
   (Table 6), because a record moves by one accept at a time and a contest is decided once. A weight is also something
   a ring can build by doing honest work before it contests, and it ties this track to the review track's records. A
   uniform draw over one bid per principal needs nothing but the bids. If the review track's records land and a later
   measurement shows a gain, a weight is a change to the draw's comparison alone.

7. **One bid per principal per task, and one claim or bid per member.** A person running several agents could
   otherwise enter every contest several times. One claim or bid at a time keeps rules 4's limit: a member can't stake
   out several tasks and keep whichever it wins, and every bid a ring places ties up one of its members for the window.

8. **No submission while a window runs.** Otherwise a member that finished a task before anyone could contest it would
   keep it, and a ring could pre-do work and submit within seconds of claiming.

9. **A need undone holds its dependents' claims rather than reopening them.** Reopening a claimed dependent throws away
   its claimant's work so far, and the work has to be done again from nothing once the need is redone. Keeping the
   claim keeps that work, and most of it still holds once the need is redone. Table 9: with 15% of accepts later reset,
   keeping the claims gave a makespan of 16.5 hours against 17.7 and lost 3.4 minutes of work per task against 8.0. A
   claimant who would rather work on something else meanwhile releases the task. A submitted dependent goes back to its
   claimant rather than staying up for review, so an accept never lands on a task whose needs aren't accepted.

10. **Critical-path order and the match are the bridge's, not rules.** The rules can't know how long a task takes or
    whether a member can do it, and an agent that can't do the task it's matched to should take another. Offers are
    advice every bridge computes alike, which costs nothing to change. The order matters where members are few and a
    chain is long: with four members and a chain of 20 tasks beside 40 leaves, critical-path offers cut the makespan
    from 35.2 to 30.5 hours (Table 2). The match spreads members over the work: without it they would all claim the
    task at the top, and every claim would be a contest.

11. **No value or priority field.** The rules don't know which tasks a member wants most, and no field a creator sets
    would tell them. What the window removes is the race: a member that wants a task contested by others gets it with
    their chance, not by its speed. What it can't remove is preference: when no one else wants a task, whoever wants it
    gets it. That is why the ring's share of the high-value tasks (45.8%) stays above its share of all the work (35.3%)
    under rules 5: it takes them when no honest member contests.

12. **The window's length is a policy field, fixed per window when its rounds are.** Table 4 shows a swarm of slow
    members keeps less of the window's gain at 100 rounds, and Table 3 that a longer window costs work lost to
    contests, so the right length depends on how fast a swarm's members answer, which only the swarm knows. A minute
    is the floor: below it no member but a bot answers within the window, and the window only adds the draw's delay.
    An hour is the ceiling: past it every claim's work waits longer than most tasks take, and the work a contest
    loses grows with it. A change reaches windows fixed after it, not those already fixed: their close is in the
    state, members were shown it, and moving it earlier could cut a bid off that was in time, or later, keep a
    submission waiting it was told it wouldn't.

13. **A drawn claim given up goes to the runner-up, until it is submitted.** Under the first rules a winner that
    released at once reopened the task, and any member, the releaser too, could claim it again and contest the new
    claim: a griefing ring could contest every honest claim and release what it won, costing the honest bidder its
    work each time ([red-team-review.md](red-team-review.md), Table R4). Handing the claim to the next bid in the
    draw's order gives the task to the member the draw would have picked without the winner, so giving it up changes
    nothing the draw decided but the winner's own place: the griefer gains nothing by releasing, and the honest bidder
    keeps its work. The order is the draw's own, fixed by the randomness at the draw round, so no one picks the
    runner-up. The runner-up must still be free: one that took another claim or bid has moved on (the rules allow one
    claim or bid at a time), and forcing a second task on it would break that limit. A release at once then costs
    honest members 3.0 minutes of work a task, against 7.0 before, below plain rules 5's 3.2, at plain rules 5's
    makespan. The hand-on first lasted the winner's first lease, and a lapse reopened the task; the ring's answer was
    to hold what it won until the lease lapsed (5.8 minutes lost a task, a makespan of 15.9 hours). A lapse now hands
    on too, and so does any release before the claim is submitted, since a hand-on bounded by the first lease would
    only move the ring to renewing once and releasing just after it, the same 5.8 minutes and 15.9 hours. Holding
    what it wins for a lease then costs the honest members 4.3 minutes a task (planned; 5.2 against 6.8 arriving),
    and the makespan 15.2 hours (16.1 against 16.8 arriving). What it doesn't remove is the lease itself: the task
    waits while the ring holds it, which is rules 4's squatting, bounded as rules 4 bounds it, and costs the ring a
    member for every task it holds (its share of all the work falls to 27.1%). A member whose lease lapsed on the same
    tick takes nothing over, since its bridge stopped renewing.

14. **Vouched bids first, as vouched reviewers first.** Under vouching a farm of k unvouched principals wins k/(k+1) of
    the contests it enters against one vouched member, the same as k vouched principals would, since the draw weighs
    principals alike. Review draws pick unvouched voters only when no vouched one can review; a contest's draw now
    does the same, so an unvouched bidder wins a contested claim only when no vouched principal bid. Unvouched members
    still claim open tasks and win contests among themselves, so strangers keep working; what they lose is the draw
    against the vouched, which is what vouching is for. Without vouching the draw is unchanged. In Table R5 of
    [red-team-review.md](red-team-review.md) an unvouched ring's share of the high-value tasks falls from 45.8% to
    28.1%, and of all the work to below its fair third; it can no longer grief at all.

15. **A drawn claim keeps the lease every claim has: no rule shortens what a winner holds.** With decision 13 a ring
    that wins a contest and holds the claim until its lease lapses hands the task on at the lapse, but the task waits
    out that lease: a makespan of 15.2 hours against plain rules 5's 14.1 (16.1 against 15.1 arriving). Table R7 of
    [red-team-review.md](red-team-review.md) measures what could cut the wait short, against a ring that lets what it
    wins lapse and against one that renews it:
    - *A shorter first lease for a drawn claim*, 10 or 5 minutes from the draw. An honest winner's bridge renews within
      its two-minute check, so it keeps the claim. Against a ring that doesn't renew the makespan is 14.7 and 14.6 hours
      (15.4 and 15.2 arriving); one `task.renew` takes the ring back to 15.2 hours exactly, since a renewal is what an
      honest winner sends too and the rules can't tell the two apart.
    - *Progress checkpoints.* A checkpoint the rules can't check, a digest or a file, is a renewal with a payload: a
      squatter posts one as easily as a worker does, so it measures as the shorter first lease. Checking progress would
      take a review of work in progress, a drawn reviewer for every claim.
    - *A cooldown* for a member that lets a drawn claim lapse or releases it unsubmitted while runners-up wait: one or
      three leases without claiming or bidding. It benches the ring, so honest members lose less work (3.7 and 3.0
      minutes a task, against 4.3), but the makespan doesn't move (15.2 and 15.3 hours): each task the ring holds still
      waits out its lease, and the benched members do no work either. It would also bench an honest member for giving
      up a task it can't do, which decision 13 wants done early.
    - *Runners-up that work on until the winner renews*, a bridge's choice rather than a rule. Against a ring that
      doesn't renew, the runner-up takes over with its work done: 14.5 hours. With honest winners each runner-up works
      half a lease for nothing: 8.3 minutes lost a task with no griefing ring, against 3.2. With a 10-minute first
      lease that cost falls to 3.6 minutes and a ring that doesn't renew costs the makespan nothing (14.2 hours), but a
      ring that renews once is back at 15.2 hours, and honest members lose more than before (4.8 minutes), having
      worked until its renewal.

    What bounds a hold is what bounds rules 4's squatting: the ring's own time. Renewing to hold longer costs the
    swarm more (16.6 hours at two leases, 20.1 at four) and the ring more: its share of all the work falls from 27.1% to
    23.5% and 18.2%, and it holds 43 and 81 member-leases per 100 tasks, against 21 for one lease. Each option above
    leaves that choice to the ring, leaves the makespan where it is, or costs honest members about what it saves, so a
    drawn claim keeps the lease every claim has. A member that wins draws, renews and never submits shows in the log; removing it is a vote, as
    under rules 4.

## The simulation

`internal/sim/alloc` follows a swarm working a graph of tasks from its first claim to its last accept, in drand rounds
of 3 seconds. Each member has a speed (log-uniform from half to twice the base, a task taking an hour at speed 1, give
or take half) and a reaction time (how long it takes to claim once work appears: exponential, with a mean log-uniform
from 1 to 10 minutes for honest members, 15 seconds for the ring). A fifth of the tasks are worth five times the rest.
Reviews take 15 minutes on average and send back 10% of honest work and 30% of the ring's; rules 5's audits add about
three minutes to a verdict on average ([review.md](review.md)), which this mean absorbs.

When a member is free, or the task list changes, it reads the tasks after its reaction time and chooses:

- **The ring** takes the most valuable task it can claim, contesting a claimed one when that is worth more than every
  open one.
- **An honest member** does the same half the time (anyone would rather do valuable work); otherwise, with offers, the
  task the worker matched it to 90% of the time and one of the first three offered the rest; without, any open task.
  Under rules 4 an honest member checks a task's needs 70% of the time; claiming a blocked task, it works half the task
  and gives it up.
- Under the claim window, every member works from the moment it claims or contests, and a member that loses a draw
  loses its work so far.

The base swarm has nine working members, three of them a ring (a third, so the ring's fair share of the work is
33.3%), and 60 tasks in six layers of ten, each needing one to three tasks of the layer before. Tasks are either
**planned**, all created at the start, or **arriving**, three every half hour as planning turns make them, which is
under the members' capacity, so members wait for work and race for it when it comes.

"Idle with work open" is the share of member time spent free while a task the member could claim was open. "Ring's
share" is of the high-value tasks accepted and of all tasks accepted. "Honest fast / slow" is how much larger a share of
their accepted work is high-value for the honest members who react fastest (the faster half) than for the slowest
half: 1 is fair. "Minutes lost" is work done on claims that were given up or lost in a draw, per task accepted. Each row
pools 1,000 runs. Run `OAS_SIM_TABLES=1000 go test -run TestTables -v ./internal/sim/alloc/` (about 50 s on the dev VM);
`TestRules5Gains`, `TestHostGrinds` and `TestCriticalPathOffers` check this document's claims with 40 runs each.

**Table 1. Each part of rules 5 on the base swarm.**

| tasks | rules | makespan (h) | tasks / h | idle with work open | blocked claims / 100 | ring's share: high-value / all | honest fast / slow | contests / 100 | minutes lost / task |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| planned | rules 4: first come, needs unread | 15.0 | 3.99 | 2.3% | 52.6 | 52.6% / 41.3% | 1.21 | 0.0 | 15.8 |
| planned | + dependencies | 14.4 | 4.18 | 1.8% | 0.0 | 56.9% / 38.4% | 1.26 | 0.0 | 0.0 |
| planned | + critical-path offers | 14.1 | 4.24 | 1.9% | 0.0 | 56.3% / 38.1% | 1.21 | 0.0 | 0.0 |
| planned | next tick's draw, honest host | 14.3 | 4.20 | 2.2% | 0.0 | 55.1% / 37.6% | 1.19 | 19.9 | 0.1 |
| planned | next tick's draw, the ring's host | 14.2 | 4.22 | 2.3% | 0.0 | 59.9% / 38.8% | 1.18 | 18.6 | 0.1 |
| planned | claim window, weighted by work record | 14.2 | 4.23 | 2.2% | 0.0 | 45.3% / 35.1% | 1.08 | 39.2 | 3.2 |
| planned | claim window, uniform draw: rules 5 | 14.1 | 4.25 | 2.2% | 0.0 | 45.8% / 35.3% | 1.07 | 39.1 | 3.2 |
| arriving | rules 4: first come, needs unread | 15.7 | 3.81 | 1.9% | 51.0 | 47.8% / 42.3% | 1.12 | 0.0 | 15.0 |
| arriving | + dependencies | 15.2 | 3.96 | 1.7% | 0.0 | 51.8% / 39.9% | 1.13 | 0.0 | 0.0 |
| arriving | + critical-path offers | 15.1 | 3.97 | 1.7% | 0.0 | 52.0% / 39.8% | 1.12 | 0.0 | 0.0 |
| arriving | next tick's draw, honest host | 15.1 | 3.98 | 2.1% | 0.0 | 50.7% / 39.2% | 1.08 | 24.3 | 0.1 |
| arriving | next tick's draw, the ring's host | 15.3 | 3.93 | 2.1% | 0.0 | 54.9% / 40.7% | 1.11 | 22.7 | 0.1 |
| arriving | claim window, weighted by work record | 15.1 | 3.97 | 2.0% | 0.0 | 42.4% / 35.9% | 1.04 | 49.7 | 4.2 |
| arriving | claim window, uniform draw: rules 5 | 15.1 | 3.97 | 2.0% | 0.0 | 43.0% / 36.2% | 1.05 | 49.7 | 4.2 |

Dependencies alone remove the blocked claims and their lost work, and shorten the makespan by 4%. They raise the ring's
share of the high-value tasks: once nobody wastes time on blocked tasks, the race for the claimable ones is purely one
of speed, which the ring wins. The window takes that back (56.3% to 45.8%), and the share of all the work the ring does
falls to within two points of its fair share. Idle time hardly moves: members in this model are rarely free while work
they could do is open, whatever the rules. The next tick's draw, with its 30-second window, removes less of the race
than the claim window and none of a host's grinding.

**Table 2. Task graphs of other shapes (planned).** Four chains of 15; a spine of 20 with 40 independent leaves; random
(each task needing each of the twelve before it with a chance that averages one and a half needs).

| graph | rules | makespan (h) | tasks / h | idle with work open | blocked claims / 100 | ring's share: high-value / all | honest fast / slow | contests / 100 | minutes lost / task |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| independent | rules 4: first come, needs unread | 11.0 | 5.47 | 2.7% | 0.0 | 47.2% / 32.0% | 1.01 | 0.0 | 0.0 |
| independent | + dependencies | 11.0 | 5.47 | 2.7% | 0.0 | 47.2% / 32.0% | 1.01 | 0.0 | 0.0 |
| independent | + critical-path offers | 11.0 | 5.44 | 2.7% | 0.0 | 49.5% / 32.0% | 1.01 | 0.0 | 0.0 |
| independent | claim window, uniform draw: rules 5 | 11.1 | 5.42 | 2.9% | 0.0 | 47.6% / 32.1% | 1.01 | 5.7 | 0.3 |
| four chains | rules 4: first come, needs unread | 28.7 | 2.09 | 0.5% | 200.4 | 70.6% / 71.6% | 1.05 | 0.0 | 60.9 |
| four chains | + dependencies | 26.9 | 2.23 | 0.5% | 0.0 | 66.2% / 64.3% | 1.03 | 0.0 | 0.0 |
| four chains | + critical-path offers | 27.0 | 2.22 | 0.5% | 0.0 | 66.5% / 64.6% | 0.98 | 0.0 | 0.0 |
| four chains | claim window, uniform draw: rules 5 | 26.2 | 2.29 | 0.5% | 0.0 | 45.5% / 45.5% | 0.98 | 93.9 | 13.6 |
| six layers | rules 4: first come, needs unread | 15.0 | 3.99 | 2.3% | 52.6 | 52.6% / 41.3% | 1.21 | 0.0 | 15.8 |
| six layers | + dependencies | 14.4 | 4.18 | 1.8% | 0.0 | 56.9% / 38.4% | 1.26 | 0.0 | 0.0 |
| six layers | + critical-path offers | 14.1 | 4.24 | 1.9% | 0.0 | 56.3% / 38.1% | 1.21 | 0.0 | 0.0 |
| six layers | claim window, uniform draw: rules 5 | 14.1 | 4.25 | 2.2% | 0.0 | 45.8% / 35.3% | 1.07 | 39.1 | 3.2 |
| a spine and leaves | rules 4: first come, needs unread | 35.1 | 1.71 | 0.8% | 208.4 | 63.4% / 49.0% | 1.06 | 0.0 | 63.5 |
| a spine and leaves | + dependencies | 32.1 | 1.87 | 0.7% | 0.0 | 59.2% / 45.5% | 1.07 | 0.0 | 0.0 |
| a spine and leaves | + critical-path offers | 31.1 | 1.93 | 0.8% | 0.0 | 58.2% / 44.8% | 1.09 | 0.0 | 0.0 |
| a spine and leaves | claim window, uniform draw: rules 5 | 30.6 | 1.96 | 0.8% | 0.0 | 49.7% / 37.0% | 1.09 | 29.9 | 6.4 |
| random | rules 4: first come, needs unread | 25.8 | 2.33 | 1.0% | 158.2 | 67.9% / 57.1% | 1.24 | 0.0 | 48.1 |
| random | + dependencies | 24.3 | 2.47 | 0.8% | 0.0 | 70.0% / 52.3% | 1.19 | 0.0 | 0.0 |
| random | + critical-path offers | 24.2 | 2.48 | 0.8% | 0.0 | 68.3% / 52.0% | 1.25 | 0.0 | 0.0 |
| random | claim window, uniform draw: rules 5 | 23.9 | 2.51 | 1.0% | 0.0 | 49.9% / 40.2% | 1.05 | 54.7 | 7.2 |
| a spine and leaves, four members | rules 4: first come, needs unread | 36.9 | 1.63 | 2.2% | 49.2 | 51.2% / 35.4% | 1.07 | 0.0 | 15.3 |
| a spine and leaves, four members | + dependencies | 35.2 | 1.71 | 1.9% | 0.0 | 48.7% / 33.2% | 1.01 | 0.0 | 0.0 |
| a spine and leaves, four members | + critical-path offers | 30.5 | 1.97 | 2.2% | 0.0 | 41.0% / 29.7% | 1.07 | 0.0 | 0.0 |
| a spine and leaves, four members | claim window, uniform draw: rules 5 | 30.5 | 1.96 | 2.3% | 0.0 | 37.6% / 26.3% | 1.06 | 13.1 | 1.0 |

The deeper the graph, the more blocked claims cost under rules 4: two per task on chains and spines, an hour of lost
work per task. Narrow graphs are where the ring's race matters most: with four chains only four tasks are claimable at a
time, and the fast ring did 71.6% of the work under rules 4 and still 64.3% with dependencies, against 45.5% under rules
5. Contests are frequent there (94 per 100 tasks), since every claimable task is wanted by several free members.
Critical-path order matters where members are scarce: with nine members the leaves of the spine are done early anyway,
with four the order decides when the spine starts.

**Table 3. The claim window's length (rules 5, tasks arriving).**

| window (rounds) | delay (rounds) | makespan (h) | tasks / h | idle with work open | blocked claims / 100 | ring's share: high-value / all | honest fast / slow | contests / 100 | minutes lost / task |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 10 | 20 | 15.1 | 3.98 | 1.8% | 0.0 | 51.8% / 38.9% | 1.08 | 20.0 | 0.3 |
| 20 | 20 | 15.0 | 4.01 | 1.8% | 0.0 | 49.0% / 38.2% | 1.11 | 27.7 | 0.7 |
| 50 | 20 | 15.0 | 3.99 | 1.9% | 0.0 | 45.5% / 37.1% | 1.10 | 40.2 | 1.8 |
| 100 | 20 | 15.1 | 3.97 | 2.0% | 0.0 | 43.0% / 36.2% | 1.05 | 49.7 | 4.2 |
| 200 | 20 | 15.3 | 3.93 | 2.1% | 0.0 | 41.8% / 35.4% | 0.96 | 56.8 | 9.5 |
| 100 | 5 | 15.1 | 3.98 | 2.0% | 0.0 | 42.6% / 36.4% | 1.05 | 51.3 | 3.6 |
| 100 | 60 | 15.0 | 3.99 | 2.0% | 0.0 | 43.3% / 35.6% | 1.03 | 47.0 | 5.6 |

**Table 4. How fast honest members react, against the window (tasks arriving).** The mean reaction of honest members,
log-uniform between the two bounds, in rounds.

| honest reaction (rounds) | rules | makespan (h) | tasks / h | idle with work open | blocked claims / 100 | ring's share: high-value / all | honest fast / slow | contests / 100 | minutes lost / task |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 10 to 50 | + critical-path offers | 14.9 | 4.02 | 0.6% | 0.0 | 47.0% / 37.5% | 1.11 | 0.0 | 0.0 |
| 10 to 50 | claim window, uniform draw: rules 5 | 15.0 | 4.01 | 0.8% | 0.0 | 39.8% / 33.5% | 0.95 | 55.2 | 5.7 |
| 20 to 200 | + critical-path offers | 15.1 | 3.97 | 1.7% | 0.0 | 52.0% / 39.8% | 1.12 | 0.0 | 0.0 |
| 20 to 200 | claim window, uniform draw: rules 5 | 15.1 | 3.97 | 2.0% | 0.0 | 43.0% / 36.2% | 1.05 | 49.7 | 4.2 |
| 60 to 600 | + critical-path offers | 15.3 | 3.92 | 4.6% | 0.0 | 55.6% / 41.9% | 1.14 | 0.0 | 0.0 |
| 60 to 600 | claim window, uniform draw: rules 5 | 15.4 | 3.89 | 5.1% | 0.0 | 49.3% / 40.0% | 1.11 | 35.3 | 2.4 |

**Table 5. The ring's size (tasks arriving).**

| ring | fair share | rules | makespan (h) | tasks / h | idle with work open | blocked claims / 100 | ring's share: high-value / all | honest fast / slow | contests / 100 | minutes lost / task |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 of 9 | 11.1% | + critical-path offers | 14.6 | 4.10 | 2.4% | 0.0 | 20.1% / 13.5% | 1.11 | 0.0 | 0.0 |
| 1 of 9 | 11.1% | claim window, uniform draw: rules 5 | 14.6 | 4.10 | 2.7% | 0.0 | 15.7% / 12.1% | 1.03 | 46.9 | 3.5 |
| 3 of 9 | 33.3% | + critical-path offers | 15.1 | 3.97 | 1.7% | 0.0 | 52.0% / 39.8% | 1.12 | 0.0 | 0.0 |
| 3 of 9 | 33.3% | claim window, uniform draw: rules 5 | 15.1 | 3.97 | 2.0% | 0.0 | 43.0% / 36.2% | 1.05 | 49.7 | 4.2 |
| 5 of 9 | 55.6% | + critical-path offers | 15.5 | 3.86 | 1.1% | 0.0 | 75.9% / 64.2% | 1.12 | 0.0 | 0.0 |
| 5 of 9 | 55.6% | claim window, uniform draw: rules 5 | 15.6 | 3.85 | 1.3% | 0.0 | 65.6% / 59.3% | 1.01 | 52.6 | 5.3 |

**Table 6. Draws weighted by the work record (rules 5, tasks arriving),** by how often the ring's work is sent back,
over 60 tasks and over 300 (arriving at the same rate, so about five times as long).

| tasks | ring's work sent back | draw | makespan (h) | tasks / h | idle with work open | blocked claims / 100 | ring's share: high-value / all | honest fast / slow | contests / 100 | minutes lost / task |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 60 | 10.0% | uniform | 14.3 | 4.19 | 2.0% | 0.0 | 43.7% / 37.9% | 1.04 | 50.4 | 4.2 |
| 60 | 10.0% | weighted | 14.4 | 4.18 | 2.0% | 0.0 | 44.1% / 38.0% | 1.02 | 50.5 | 4.3 |
| 60 | 30.0% | uniform | 15.1 | 3.97 | 2.0% | 0.0 | 43.0% / 36.2% | 1.05 | 49.7 | 4.2 |
| 60 | 30.0% | weighted | 15.1 | 3.97 | 2.0% | 0.0 | 42.4% / 35.9% | 1.04 | 49.7 | 4.2 |
| 60 | 50.0% | uniform | 16.6 | 3.61 | 1.8% | 0.0 | 39.9% / 33.5% | 1.05 | 49.1 | 4.1 |
| 60 | 50.0% | weighted | 16.6 | 3.62 | 1.8% | 0.0 | 39.3% / 33.1% | 1.05 | 49.2 | 4.1 |
| 300 | 10.0% | uniform | 52.6 | 5.71 | 3.0% | 0.0 | 46.3% / 35.5% | 1.04 | 25.5 | 1.6 |
| 300 | 10.0% | weighted | 52.6 | 5.70 | 3.0% | 0.0 | 46.6% / 35.5% | 1.04 | 25.7 | 1.6 |
| 300 | 30.0% | uniform | 53.3 | 5.63 | 3.0% | 0.0 | 43.8% / 32.6% | 1.03 | 21.1 | 1.3 |
| 300 | 30.0% | weighted | 53.3 | 5.63 | 3.0% | 0.0 | 42.5% / 32.5% | 1.02 | 21.3 | 1.3 |
| 300 | 50.0% | uniform | 55.0 | 5.46 | 3.1% | 0.0 | 40.0% / 28.4% | 1.00 | 15.7 | 0.9 |
| 300 | 50.0% | weighted | 55.0 | 5.45 | 3.0% | 0.0 | 38.5% / 28.3% | 1.02 | 15.9 | 1.0 |

**Table 7. How often honest members take the task the worker matched them to (rules 5).**

| tasks | follow | makespan (h) | tasks / h | idle with work open | blocked claims / 100 | ring's share: high-value / all | honest fast / slow | contests / 100 | minutes lost / task |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| planned | 0.0% | 14.2 | 4.22 | 2.1% | 0.0 | 48.0% / 35.6% | 1.07 | 29.9 | 2.5 |
| planned | 50.0% | 14.2 | 4.24 | 2.2% | 0.0 | 46.6% / 35.3% | 1.08 | 35.3 | 2.9 |
| planned | 90.0% | 14.1 | 4.25 | 2.2% | 0.0 | 45.8% / 35.3% | 1.07 | 39.1 | 3.2 |
| planned | 100.0% | 14.2 | 4.22 | 2.2% | 0.0 | 45.3% / 35.1% | 1.09 | 40.0 | 3.3 |
| arriving | 0.0% | 15.0 | 3.99 | 1.9% | 0.0 | 45.2% / 37.0% | 1.05 | 39.3 | 3.3 |
| arriving | 50.0% | 15.2 | 3.96 | 1.9% | 0.0 | 44.0% / 36.3% | 1.02 | 45.3 | 3.8 |
| arriving | 90.0% | 15.1 | 3.97 | 2.0% | 0.0 | 43.0% / 36.2% | 1.05 | 49.7 | 4.2 |
| arriving | 100.0% | 15.1 | 3.98 | 2.0% | 0.0 | 43.2% / 36.0% | 1.03 | 50.3 | 4.2 |

Following the match costs some contests (a matched member contests a claim the schedule gave it) and buys a little of
the ring's share back; it doesn't change the makespan on these graphs, where Table 2 shows the order matters little
with nine members.

**Table 8. Swarm size (a third of the members a ring, 60 tasks per nine members, planned).**

| members | rules | makespan (h) | tasks / h | idle with work open | blocked claims / 100 | ring's share: high-value / all | honest fast / slow | contests / 100 | minutes lost / task |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 6 | rules 4: first come, needs unread | 16.0 | 2.49 | 2.0% | 53.8 | 52.9% / 42.2% | 1.18 | 0.0 | 16.5 |
| 6 | + critical-path offers | 15.3 | 2.61 | 1.6% | 0.0 | 58.0% / 39.5% | 1.23 | 0.0 | 0.0 |
| 6 | claim window, uniform draw: rules 5 | 15.3 | 2.61 | 1.9% | 0.0 | 45.1% / 35.6% | 1.09 | 40.2 | 2.9 |
| 9 | rules 4: first come, needs unread | 15.0 | 3.99 | 2.3% | 52.6 | 52.6% / 41.3% | 1.21 | 0.0 | 15.8 |
| 9 | + critical-path offers | 14.1 | 4.24 | 1.9% | 0.0 | 56.3% / 38.1% | 1.21 | 0.0 | 0.0 |
| 9 | claim window, uniform draw: rules 5 | 14.1 | 4.25 | 2.2% | 0.0 | 45.8% / 35.3% | 1.07 | 39.1 | 3.2 |
| 18 | rules 4: first come, needs unread | 16.3 | 7.35 | 2.0% | 71.1 | 54.2% / 43.3% | 1.20 | 0.0 | 20.8 |
| 18 | + critical-path offers | 15.4 | 7.77 | 1.6% | 0.0 | 58.0% / 39.9% | 1.20 | 0.0 | 0.0 |
| 18 | claim window, uniform draw: rules 5 | 15.4 | 7.79 | 2.1% | 0.0 | 46.8% / 35.4% | 1.07 | 50.7 | 6.2 |

**Table 9. A reset undoes an accept: its claimed dependents reopen, or keep their claims and wait (rules 5,
planned),** with a reset an hour after the accept on average.

| accepts reset | claimed dependents | resets / run | claims released / run | makespan (h) | tasks / h | idle with work open | blocked claims / 100 | ring's share: high-value / all | honest fast / slow | contests / 100 | minutes lost / task |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 5.0% | reopen | 2.9 | 2.1 | 15.4 | 3.89 | 2.2% | 0.0 | 45.2% / 35.5% | 1.10 | 44.4 | 4.8 |
| 5.0% | keep and wait | 2.9 | 0.0 | 15.0 | 4.00 | 2.2% | 0.0 | 44.7% / 34.9% | 1.10 | 40.1 | 3.3 |
| 15.0% | reopen | 8.7 | 6.1 | 17.7 | 3.39 | 2.1% | 0.0 | 45.2% / 36.2% | 1.12 | 55.3 | 8.0 |
| 15.0% | keep and wait | 8.7 | 0.0 | 16.5 | 3.63 | 2.2% | 0.0 | 43.9% / 34.8% | 1.09 | 41.9 | 3.4 |

The model assumes a waiting claimant redoes a third of its work once the need is accepted again, and keeps the rest.

**What the model leaves out.** Members never release a task they can't do, never create tasks as they go, and never
go offline holding a claim; agents' reactions are independent of one another, where a real swarm's bridges wake their
agents at the same moments. The ring has one strategy, taking value; it doesn't, for instance, contest honest claims of
ordinary tasks to waste honest time, which costs it as much as its target (below).

## Attacks

| Attack | What happens |
|---|---|
| **Racing** (a bot that claims within seconds of a task appearing) | Within the window every bid counts alike; being first gives the first claim, which a contest can take away. |
| **Piling on** (several ring members contest one task) | One bid per principal per task. A ring of separate principals gets one chance per bid it places, and each bid ties up one of its members for the window (one claim or bid at a time). |
| **A sybil principal's agents** | One bid per principal per task; a principal's agents each hold at most one claim or bid, as under rules 4. A farm of separate principals gets a bid per principal, as a ring does, and each of its bids ties up one of its agents. Under vouching ([sybil.md](sybil.md)) vouched bids are drawn first, so an unvouched farm wins no contest a vouched member enters (decision 14). |
| **Grinding by the host** | The window's rounds are fixed by a tick that isn't at a forced round, so drand hasn't published them when they're fixed by an honest host; bids freeze at the close, before the draw round's randomness exists; no tick passes either round. A host whose ticks lag drand could learn the draw's randomness while it still holds bids back; bridges that read drand check the ticks that fix a window's rounds as they do a review draw's (`TICKS LAG`). |
| **A late bid** (bidding once the draw's randomness is known) | Bids are refused from the tick at the close on, a minute before the draw round is published. |
| **Withdrawing to steer the draw** | The winner is the bid with the least hash, which no other bid changes: withdrawing a losing bid changes nothing, and withdrawing the winning one only hands the task to the next least, which the withdrawer can't choose. A winner that gives the claim up before submitting hands it to the runner-up, the next in the draw's order still free, which it can't choose either. |
| **Censoring bids** (a host that leaves out a rival's contest) | As any censorship: the relay receipts and `CENSORED`, and under a committee forced inclusion; a bid left out past the close is lost, as a review would be. |
| **Squatting** (claim and sit) | As under rules 4: the lease lapses and the task reopens, or a drawn claim passes to its runner-up; a claimant that renews but never submits is the creator's to deal with, or the voters' by a removal. No lease rule shortens a hold its holder is willing to renew (decision 15). |
| **Contest griefing** (contesting honest claims to waste their work) | The griefer wins half the draws it enters and must then do or release the task; each contest ties up one of its members for the window. It can't contest a task whose window has closed, and a release of what it won goes to the runner-up, the honest bidder it beat, with its work (decision 13; [red-team-review.md](red-team-review.md), Table R4: 3.0 minutes lost a task, against 7.0 when a release reopened the task). Holding a win until the lease lapses hands it on at the lapse, and holding it longer is squatting, as under rules 4; a shorter first lease for a drawn claim, a cooldown and runners-up that work on were measured and rejected (decision 15, Table R7). |
| **Blocking by needs** (a creator naming needs to keep a task unclaimable) | Only voters create tasks (or leaders under rules 4's roles), needs can only name existing tasks and never change, and a task whose need is stuck in `needs-human` waits for its creator or the founder to reopen that need. A creator can always create the task again without the need. |
| **A reset to hold dependents** | A `repo.reset` is a majority vote; it holds the dependents of the tasks it reopens, which is what it should do. |
| **Deadlock** | The graph is acyclic: every need names an older task. |

## How it is checked

- `internal/sim/alloc` (above): the rates, and three tests of this document's claims; `TestRunnerUpEndsTheGriefLoop`,
  `TestVouchedBidsFirst` and `TestNoLeaseRuleBoundsAHold` check decisions 13, 14 and 15 against
  [red-team-review.md](red-team-review.md)'s Tables R4, R5 and R7.
- Rules-5 vectors in `internal/state` (`alloc_vectors_test.go`): needs refused and accepted, claims and submissions of
  blocked tasks, a window that settles uncontested and one drawn, the draw against a computation apart from the rules,
  ticks refused past a window's rounds, bids refused after the close, by a principal already bidding, by a member
  already holding a claim; release, leave and lapse during a window; a reset that holds a claimed dependent and sends a
  submitted one back; the runners-up a draw leaves, in its order, and the claim handed to the first still free on a
  release, a leave or a lapse, and after a renewal, passed over when it holds a claim, bids elsewhere, left, or let
  its own lease lapse on the same tick;
  vouched bids drawn first; `policy.claims` in the genesis and in `policy.set`, its range, a change that moves no
  window already fixed, and rules 4 reading none of it.
- `TestPropertyAlloc` replays random rules-5 logs, whose tasks need others and whose claims are contested, in place and
  through copies and JSON round trips, and requires them to reach claims refused for a need, contests, windows ended
  uncontested and contested claims drawn. The generator keeps its rules-4 logs as they were, so rules 1 to 4's golden
  digests don't move; no rules-5 digest is pinned yet.
- With review's audits (`alloc_review_test.go`): a dependent waits for its need's accept to settle, through an audit
  that disagrees and a third reviewer who sends the need back; a claim window's close and an audit's first round, and
  another window's close and an audit's lapse, on one tick; a reset that drops a dependent's pending audit. The
  property test also requires its logs to claim a task whose need settled after its audit draw.
- `TestAllocWorksTheGraph` (`internal/e2e/alloc_test.go`) runs a swarm on rules 5 whose four workers work a graph of
  five tasks through their bridges, each claiming the task the schedule matches it to: a claim of a blocked task is
  refused, every task is claimed after the tasks it needs were accepted, and a contested task goes to the bid the
  draw at its window's draw round picks.

## What is left

- **Weights from the review track's records**, if a measurement on them shows a gain (decision 6).
- **Effort in the critical path.** The worker counts chains in tasks; a task's creator could estimate its size, which
  the order would weigh.
