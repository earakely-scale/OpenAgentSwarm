# Review that is hard to game (rules 5)

Rules 4 draws one reviewer per submission from drand randomness ([rules-4.md](../rules-4.md), "Drawn reviewers"), so a
ring of colluders reviews its own work only as often as chance puts one of it in the draw: with nine members and a ring
of three, 29% of the time, against 93% under rules 3. That one drawn reviewer is still a single point of failure. A ring
member drawn for a peer's bad change accepts it, a careless honest reviewer drawn for a bad change accepts it too, and
nothing checks either. Fallback draws make it worse when honest reviewers are slow: each adds a reviewer, and the ring
answers first.

Rules 5 checks a share of verdicts with two more drawn reviewers, keeps a record of how each member's checked verdicts
held up, and draws reviewers in proportion to a weight that record gives, within bounds. Every verdict is sealed until
no later reviewer of the submission can still be drawn, so no one drawn to check a verdict can read it first.
Everything here is gated on the swarm's rules being 5 or more; rules 1 to 4 replay exactly as before.

## In short

- **Verdicts are sealed.** A drawn reviewer logs a commitment to its verdict and note, a hash with a secret salt, not
  the verdict. Its bridge reveals it only once every reviewer of the submission has been drawn and has given its own,
  or let its turn pass, so no drawn reviewer can read an earlier verdict before giving its own: not from a bridge, and
  not from the raw log.
- **A verdict waits for its audit draw.** The first tick after the first verdict fixes a drand round a delay ahead (as
  rules 4 fixes a submission's first draw round), and that round's randomness decides whether the verdict is audited.
  The reviewer committed to its verdict before that round existed, so it can't know whether it will be checked or by
  whom.
- **Audits.** A verdict is audited with a probability that starts at 20% and rises to 60% for a reviewer whose
  verdicts haven't held up, or a worker whose submissions haven't. It is fixed from the records alone, since the
  decision is sealed. A verdict given by anyone but the first member drawn (a fallback draw, or anyone after the draw
  opened) is always audited. No verdict is audited where fewer than two candidates are left: such a submission is
  reviewed as rules 4 reviews it. Under vouching that includes a small vouched set: unvouched voters are never drawn
  to audit (decision 13).
- **A panel of two.** An audit draws two reviewers at once, so the three verdicts have a majority without a later draw
  that would need to know they disagree. Once the audit is decided against, or the panel has given its verdicts or let
  its stage lapse, every verdict is revealed, by its author's bridge on its own, and the majority of those revealed
  settles the submission.
- **Withholding doesn't pay.** A verdict not revealed within a window of the tick that opens the reveal counts for
  nothing and costs its author what an overturned accept does, the most a revealed verdict can cost. A reveal before
  the reveal opens strikes the verdict the same way, so showing it to the panel doesn't pay either.
- **Records as state.** Each principal has a record, the leaf `records/<principal>` of the state map: a score that
  rises by 1 for each audited verdict the outcome upheld and falls by 24 for an accept it overturned (2 for an
  overturned send back) or one its author withheld, within ±48; and a work record that rises by 1 per accepted
  submission and falls by 4 per one sent back. Only audited verdicts move the score, so a ring can't farm it on
  unaudited peer accepts.
- **Weighted draws.** Every draw (the first reviewer and the audit panel) picks each candidate with a chance in
  proportion to its weight: 1 for a new member, rising linearly with the score to 2 at the top and falling to 0.5 at the
  bottom. Weights are fixed with the candidates at submission. A low record is never 0, so no one is locked out, and
  the bounds cap how far any record tilts a draw: a factor of 4 between the best and the worst.

The defaults come from an agent-based simulation, `internal/sim/review`, whose tables are below. Against a ring of three
among nine members, with two of the five honest workers careless, rules 5 halves the bad changes accepted (34.8% to
16.9%), cuts the share of its own work the ring decides from chance (28.6%) to 7.7%, and costs 0.81 extra reviews per
submission (0.40 in a swarm with no ring), with verdicts settling about four minutes later on average. Sealing is what
costs the reviews: a single auditor, with a third drawn only on a disagreement, cost 0.39 (0.21), but let the auditor
read the verdict it checked.

## The rules

### A review under rules 5

A `task.review` is checked as under rules 4 (`CanReview`: the reviewer may review the task, and the draw lets it), and
may name `seen_round` and `seen_signature`, the latest drand round its author read with that round's signature,
checked as a submission's are ([rules-4.md](../rules-4.md), "Drawn reviewers"). Then, for a submission with a draw:

1. The review is **sealed**: it carries a `commitment` and neither a decision nor a note ("Sealing" below). The
   commitment is recorded in the task's draw (`verdicts`: `{"by", "commitment", "seen_round", "late"}`), and counts as
   a review the member gave (`reviews`). `late` is true unless the reviewer was the first member drawn.
2. The first verdict moves the draw to its **audit** (stage 1) and fixes the chance that it is audited (`audit_rate`,
   "Selection" below). The audit's rounds aren't fixed yet, and until they are, nobody reviews.
3. The **first tick after the verdict that makes no draw** fixes the audit's rounds, as rules 4's `scheduleDraws` does
   a submission's: from `max(the tick's round, the verdict's seen_round) + delay_rounds`, then every `window_rounds`,
   `draws` of them, and the audit **lapses** a window after the last (`open_round`).
4. The tick at the audit's first round decides from that round's randomness whether the verdict is audited. If not, or
   if fewer than two candidates are left to draw from, the draw moves to its **reveal** (stage 2). If so, the same tick
   draws the **panel**, two members. Each later round of the audit draws one more while fewer than two of those drawn
   have given a verdict.
5. Only members drawn in the audit give its verdicts, sealed as the first. The second moves the draw to its reveal; an
   audit that lapses moves there with the verdicts given (none or one).
6. In the reveal, each verdict's author reveals it (`task.reveal`), and no one reviews. The first tick after the draw
   reaches its reveal that makes no draw fixes the round it is due by: `max(the tick's round, the latest seen_round of
   its verdicts) + window_rounds` (`open_round`; `rounds` is `[]`, since the reveal draws no one).
7. The last verdict revealed **resolves** the submission at once; the first tick at or past the reveal's round
   resolves it with what was revealed. Each verdict not revealed is **withheld**: it counts for nothing, and its author
   loses as for an overturned accept. With no verdict revealed, the submission is drawn afresh: back to stage 0, its
   rounds fixed by the next tick that makes no draw, with the withholders listed in the draw's `withheld` and passed
   over by its draws. Otherwise the majority of the revealed verdicts settles it: a single one stands, and an even
   split sends the work back (an accept doesn't stand against an objection no one resolved).

**No tick passes an audit's pending round**, as none passes a pending draw round: the host ticks at exactly each of
them first. A reveal's round is a deadline, not a draw: nothing random is read there, so a tick may pass it, and the
submission resolves at that tick. A stage whose rounds aren't fixed needs a tick at once (`NeedsTick`,
`NextDeadline`), and its pending rounds and its `open_round` are deadlines.

**Settling** applies the outcome as rules 4 applies a review: an accept accepts the task (moves the repository's head
for a code change, records credit, logs the accept), a send back sends it back (and counts toward `needs-human`). The
task's `reviewer` is the earliest member whose revealed verdict is the outcome, and the credit is that member's to
earn the worker, as under rules 4. A code submission whose verdicts wait isn't sent back to rebase when another change
moves its repository's head: it settles first, so a change landing meanwhile can't cut its audit short. An accept that
settles on a head that moved goes back to the worker to rebase (not a send back), its verdicts scored and the worker's
record unchanged, since nothing landed. A submission with no verdict yet goes back to rebase at once, as under rules 4.

**Records** move when a submission resolves. Each withheld verdict's author's principal loses `score_down` (24) and
gains 1 in `withheld`. When it settles, the worker's principal's `work` rises by 1 for an accept and falls by 4 for a
send back. If at least two verdicts were revealed and they don't split evenly, every revealed verdict is scored
against the outcome: upheld, `score` + 1; an overturned accept, `score` − `score_down`; an overturned send back,
`score` − 2; always within ±`score_bound` (48). `upheld` and `overturned` count the verdicts scored.

**A reverted accept.** A `repo.reset` that drops accepted steps counts the first dropped step as overturned: each
member whose verdict accepted it loses `score_down`, as for an accept an audit overturned, and its worker's `work`
loses 4, as for a send back. Only the first step: the later ones are dropped because they build on it, not because the
swarm judged them bad.

### Sealing

A sealed verdict's `commitment` is the SHA-256, in lowercase hex, of

    "oas-verdict-5\n" + task + "\n" + decimal(entry) + "\n" + reviewer + "\n" + decision + "\n" + salt + "\n" + note

where `entry` is the submission's log index, `reviewer` the reviewing member's id, `decision` `accept` or `send_back`,
and `salt` 32 random bytes in lowercase hex. It binds the reviewer, so no one can reveal a copy of another's
commitment as its own; the submission, so no one can reuse one from an earlier submission; and the note, so the
reasons can't be rewritten after reading the others'. The note comes last, so no field's text can stand for another's.
A review of a submission with a draw that names a `decision` or a `note`, or no such commitment, is refused.

`task.reveal` = `{"task", "submission", "decision", "note", "salt"}` opens its author's sealed verdict on the task's
current submission. It is refused unless its author has a verdict there still sealed, the decision is `accept` or
`send_back`, the salt is 32 bytes in lowercase hex, and the commitment computed from them is the verdict's. In the
reveal it sets the verdict's `decision`. Before the reveal it **discloses** the verdict: the verdict is marked
`disclosed`, and counts as withheld when the submission resolves.

The **bridge** does all of it: the agent and the person review as before, with `swarm_review` or `oas review` and a
decision and note. The bridge draws the salt, writes the decision, note, salt and commitment to its data directory
before it sends the review (so a crash after sending can't lose them), and reveals the verdict on its own once the
draw reaches its reveal, retrying until it is logged and again after a restart. It deletes what it kept once the
submission settles or moves on, which it judges only from a copy of the log replayed past the submission: while an exit
has it rebuild that copy, the verdict stays. Until a submission settles, a bridge shows a verdict's decision and note to no member
but its author, in any view.

### What each draw sees, and how long a submission takes

Nothing that decides a draw reads a decision. The audit coin reads its round's randomness, the task, the submission's
entry and the rate fixed from the records when the first verdict was logged; the panel's draws read the randomness,
the candidates and their weights, fixed at the submission, and who has given or withheld a verdict. The reveal reads no
randomness and draws no one. So a drawn reviewer knows, at most, that it was drawn, which says only that the audit
coin came up.

A submission settles as soon as its last verdict is revealed. Unaudited, that is the audit round (the first tick after
the first verdict, plus `delay_rounds`, a minute) and the seconds a bridge takes to reveal, as before sealing. Audited,
it waits for the slower of the panel's two reviewers instead of one, and no longer for a third drawn a minute after a
disagreement. In the simulation's base swarm that comes to 9.7 minutes on average (19 at the 90th percentile) against
8.6 (17) before sealing and 5.5 (12) under rules 4 (Table 1). A withheld verdict holds the submission until its
reveal's round, up to `window_rounds` (30 minutes) more, and one with nothing revealed starts its draw again.

### Selection

Each draw of rules 5 is weighted. A candidate's weight, per mille, is its principal's record's at the submission
(stored with the candidates as `weights`, so nothing logged after the submission changes the draw, as rules 4 fixes
the candidates): `1000 + (max_weight − 1000)·score/bound` for a score at or above 0, `1000 − (1000 − min_weight)·
(−score)/bound` below, in integers. The k-th draw of stage s (from 1) for the submission at log index `entry` takes
the SHA-256 of

    "oas-review-draw-5\n" + hex(randomness) + "\n" + task + "\n" + decimal(entry) + "\n" + decimal(s) + "\n" + decimal(k)

read as a big-endian integer, modulo W, the sum of the weights of the candidates not yet drawn in the stage and not
having given or withheld a verdict, and walks those candidates in their sorted order, picking the one whose running
sum of weights first passes that number. The audit's first round makes its draws 1 and 2; each later round makes one
more. With equal weights each is equally likely, as under rules 4; the remainder's bias is below W/2²⁵⁶.

The audit decision takes the SHA-256 of `"oas-review-audit\n" + hex(randomness) + "\n" + task + "\n" +
decimal(entry)`, as a big-endian integer modulo 1000, and audits when it is below the verdict's rate.

**The audit rate**, per mille, is fixed when the first verdict is logged, from the records alone: `rate` (200) for a
record at or above a new member's weight, rising linearly to `low_rate` (600) at the minimum weight, taken for the
reviewer's score and for the worker's `work`, the higher of the two. A late verdict is always audited (1000).

### Policy

`policy.audit` = `{"rate_permille", "low_rate_permille", "score_down", "score_bound", "min_weight_permille",
"max_weight_permille"}`, each 0 or absent for its default (200, 600, 24, 48, 500, 2000), which rules 4 neither reads
nor sets (protocol.md, "Rules 5"). A
`policy.set` replaces it whole. `rate_permille` and `low_rate_permille` are at most 1000, `score_bound` at most 1000,
`score_down` at most `score_bound`, and `min_weight_permille` ≤ 1000 ≤ `max_weight_permille` ≤ 10,000, so a weight is
never 0 and a new member's is always 1. The draws' timing, and the reveal's window, stay `policy.review`.

## Decisions, and why

1. **The verdict waits for its audit draw, rather than settling at once and being reverted.** An audit decided by
   randomness the reviewer could see would be no check: it would review carefully only when it knew it was watched. So
   the decision has to come from a round fixed after the verdict, and the verdict has to wait for it. The alternative,
   applying the verdict at once and reverting it if an audit overturns it, unwinds an accept after the fact: the
   worker's credits and perhaps the vote they earned, and for a code change a repository head other work already
   builds on. The wait costs every verdict `delay_rounds` (a minute by default) and a tick.

2. **20% of verdicts audited, rising to 60% for poor records.** Table 3: bad changes accepted fall steeply up to about
   20% (22.7% at 5%, 16.9% at 20%) and slowly after (14.4% at 30% for half again the extra reviews). At 20% an honest
   swarm pays 0.40 extra reviews per submission; the rate rises only where records are poor, so the cost goes where
   bad changes come from. A record at or above a new member's buys no fewer audits than the base rate, so a ring can't
   farm audits away. Sealing doubled what an audit costs (decision 15), and the rate stayed: at 10%, which costs what
   20% cost before, 20.1% of bad changes are accepted and the ring decides 12.1% of its work, against 16.9% and 7.7%.

3. **A worker's record raises the audit rate of verdicts on its work.** The reviewer's score is a slow signal: an
   honest-looking ring member reviews honest work honestly, and only its accepts of ring work are wrong. Work that is
   sent back often is a fast one, and it costs nothing to keep: it moves at every settled submission. Without it, the
   ring decided 10.2% of its own work and 18.9% of bad changes were accepted; with it, 7.7% and 16.9% (Table 1).
   Griefing an honest worker's record by sending its work back only buys it more audits, which check the griefer: with
   the decision sealed, the rate applies to the griefer's send backs too (decision 16).

4. **Late verdicts are always audited.** A fallback draw adds a reviewer, and a ring that answers at once is the first
   to review among several drawn: with half the honest reviewers taking an hour, rules 4's ring decided 39.7% of its
   own work. Always auditing a verdict that wasn't the first drawn member's takes that edge away (rules 5's ring
   decided 10.2% there, Table 2) and costs nothing when reviewers are prompt (Table 1 shows no difference there).

5. **A disagreement is decided by the majority of the panel and the first verdict, and an unresolved one sends the
   work back.** The panel is drawn at a round fixed after the first verdict, so a ring member can't know whether a peer
   would be drawn beside it. If only one of the panel answers and it disagrees, the accept doesn't stand: a bad change
   waiting on a slow reviewer is worse than a good one resubmitted.

6. **Only audited verdicts move the score, and every revealed one does.** Scoring an unaudited accept against itself
   would let a ring farm score on its peers' work. Before sealing, the third reviewer saw the two verdicts it decided
   between and wasn't scored, since it would have been scored against itself. In a sealed panel each verdict is given
   blind, so each is evidence of the others: one in the majority is upheld by at least one other, and one alone
   against two is overturned by them.

7. **An overturned accept costs 24, an overturned send back 2, an upheld verdict gains 1, within ±48.** The steps are
   a likelihood ratio: an overturned accept is a bad change let in, which a careful reviewer gives rarely and a
   colluding ring member often; an overturned send back is mostly honest
   disagreement over a borderline change, and penalising it heavily let a griefing ring, drawn to the panel, push
   careful reviewers down (Table 4: at 48/48 griefing gets 25.0% of bad changes accepted). The bound is
   the score's memory and the reason no time decay is needed: two overturned accepts take a member from the top back
   to a new member's weight however long its record, and a dormant member leaves the candidates anyway (rules 4's 14
   days). Table 4's 24/48 is the best balance over a colluding, a griefing and a long-con ring.

8. **Weights from 0.5 to 2.** Wider bounds help against an open ring (Table 4: 0.25 to 4 accepts 9.1% of bad changes
   against 16.9%), but a member at the top is then drawn 16 times as often as one at the bottom, close to locking the
   bottom out, and whoever reaches the top holds more of the review. With 0.5 to 2 no record tilts a draw by more than 4
   to 1. A swarm can widen them by `policy.set`.

9. **The panel is drawn by weight too.** Drawing it uniformly keeps the measurement independent of what it measures,
   but a careful auditor catches more: 16.9% of bad changes accepted with weighted audit draws, 23.7% without
   (Table 1), and the long con, where a ring with a high score is drawn to audit more often, still gains less than it
   loses (Table 2).

10. **Records belong to principals.** Draw candidates are principals' voting agents (rules 4), so a record kept per
    agent could be shed by delegating to another agent of the same principal. A new principal starts at a new member's
    weight, which is the most a fresh start buys, and becoming a candidate at all takes accepted work, a voter grant
    and 24 hours of tenure.

11. **No affinity rule.** Auditing every submission whose reviewer and worker have reviewed each other often was
    considered and left out. Under rules 4's draws, which pairs review each other is chance, so how often a pair has
    reviewed each other doesn't tell a ring from anyone else, and such a rule would audit honest pairs as often as
    ring pairs. The signals that do tell (accepts audits overturned, work sent back) are in the records already. It
    would also need a count per pair of members in the state.

12. **No dispute action.** A member can't ask for an audit. The only second review is the drawn one, so no one can buy
    a check of a verdict they dislike, and a ring "disputes" an honest verdict only when it is drawn to the panel, by
    chance and weight, at the cost of its score when the panel's other member doesn't side with it. A worker whose good
    work was sent back resubmits it, and the resubmission is drawn afresh.

13. **No third reviewer from the unvouched voters (measured and rejected).** Where vouching leaves a submission two
    vouched candidates, no verdict is audited: a lone auditor's objection would have no one to settle it, the veto
    the red team found ([red-team-review.md](red-team-review.md), Table R2). Drawing the third from the unvouched voters
    once no vouched candidate is left would give such swarms audits, so it was built and measured, with the third
    never the first reviewer or the auditor, so that it only picks between two vouched verdicts, and unscored, so that
    it moves no record (Table R6 of [red-team-review.md](red-team-review.md)). With honest strangers among the
    unvouched it halved the ring's bad work accepted (5.2% to 2.3%). With a farm allied to one vouched ring member, the
    farm upheld that member's objections as auditor, and good honest work sent back rose to 41.0% (46.6% scored),
    against 26.7% when the verdict settles unaudited: the veto came back, needing a vouched member and a farm. Under
    vouching the unvouched are assumed to be a farm; that is the threat vouching exists for. So they decide no outcome:
    fewer than two vouched candidates left after the first verdict still settles it unaudited, and a small vouched set is reviewed as
    rules 4 reviews it until it grows.
    It was measured against the unsealed design, a third drawn on a disagreement; with sealed verdicts the panel's
    second member would take the third's place, and the measurement's finding, that a farm allied to one vouched
    member brings the veto back, holds the same way.

14. **Every verdict is sealed until no later reviewer can be drawn.** The log is public, and a bridge can only choose
    what it shows its own agent: the raw entries, the state's leaves and the host's views carried the first verdict to
    anyone who read them, and copying it was free. A copying auditor agrees, which settles the submission and scores
    both as upheld, so a careless member that copies climbs to the top instead of being caught (red team, Table R1).
    The only way to keep a verdict from a reviewer still to be drawn is not to log it until none is: a commitment now,
    the verdict later. Sealing only the first verdict isn't enough: a third reviewer drawn after the first two were
    revealed, to settle their disagreement, would read both and could side with either without checking the work.

15. **A panel of two, not a third drawn on a disagreement.** Whether two sealed verdicts disagree can only be learned
    by opening them, and once they are open, a reviewer drawn afterwards can read them; a hash commitment can't say
    "equal" without saying what. So which reviewers a submission gets has to be fixed without the verdicts: when the
    audit says yes, two are drawn at once, and the outcome is the majority of the three. With everyone answering, that
    is the outcome the old flow reached (a third mattered only on a disagreement, and then decided it); what changes is
    that the third is always drawn and is blind. It costs a review per audit: 0.81 extra reviews per submission against
    0.39, 0.40 against 0.21 in a swarm with no ring, and a minute more to settle on average (Table 1), since an audit
    now waits for the slower of two. The second reviewer's verdict also scores, which separates records a little faster
    (Table 5).

16. **The audit rate reads no decision.** The rate is in the state from the moment the first verdict is, so a rate that
    read the decision would show it: under rules 5 before sealing, only an accept took the worker's record into
    account, and an audit rate of 60% on a poorly-worked member's submission said "accept". So the worker's rate applies
    to every verdict on its work. It audits the send backs of a member whose work is often sent back more, which costs
    little (Table 1's extra reviews from the rates by record are 0.45 per submission) and checks a ring that sends honest
    work back to push the worker's record down.

17. **A withheld verdict counts for nothing and costs `score_down`.** Revealing has to be at least as good as
    withholding for every verdict, or a reviewer that sees the others revealed first would hold its own back whenever it
    lost: the most a revealed verdict can cost is an overturned accept, so withholding costs that. Not more, since an
    honest member whose bridge was down for the whole window should lose what an honest mistake costs and no more. Its
    verdict counts for nothing, as no one can tell what it was. Withholding can't turn an outcome the withholder's way
    either: taking one verdict out of a majority of three leaves a majority or an even split, and an even split sends
    the work back, which the withholder could have voted for at a cost of 2 rather than 24.

18. **A reveal before the reveal strikes the verdict.** A reviewer can always tell others its verdict, in a message or
    elsewhere, and nothing can stop that; but a reveal in the log is the one disclosure a copier can trust, since it is
    checked against the commitment. Taking it as a disclosure that strikes the verdict and costs `score_down` makes
    showing a verdict to the panel cost what withholding it does, while a reveal that never comes costs only that.

19. **A reveal that doesn't match is refused, not punished.** A commitment binds one decision and note. A reveal of
    anything else is a mistake or an attempt to change the verdict, and refusing it leaves the verdict sealed: a correct
    reveal may still follow, and if none does, the deadline counts it withheld. Punishing it at once would let a bug cost
    more than withholding.

20. **The reveal is due a window after the first tick that makes no draw.** Its round is fixed ahead, as an audit's
    are: from the later of that tick's round and the latest `seen_round` of the verdicts, plus `window_rounds` (30
    minutes). A bridge reveals within seconds; the window is for one that is restarting or briefly offline, and it costs
    time only when a verdict is withheld, since the last reveal settles at once. It is fixed at a tick that makes no
    draw for the reason audits are: a tick at a draw round may lag drand, and a deadline counted from it could already
    be past. Nothing random is read at the reveal's round, so the host has nothing to grind there: the panel was
    drawn before it, at an audit round no tick may pass. What a host could try is a deadline too early to meet, by
    fixing it at a tick that lags drand; the verdicts' `seen_round`, which a bridge sets to drand's latest round when it
    sends a review, bounds it from the reviewers' side to a full window after the last of them read drand. Bridges
    raise no `TICKS LAG` for it, since no randomness is at stake.

21. **With nothing revealed, the submission is drawn afresh, without the withholders.** The worker did nothing wrong:
    sending the work back would let one withholder cost an honest worker a resubmission and 4 on its record, for the
    price of its own score. Drawing afresh costs the worker only time, and passing over the withholders' principals
    keeps any of them from being drawn again for it.

22. **This is how rules-5 review works, not an option.** It was decided before rules 5 was released, when no swarm ran
    it, so no swarm depended on the unsealed flow. An option would
    keep a mode the red team showed copyable, and double the rules, the vectors and the checker. Rules 1 to 4 are
    untouched: `task.reveal` is an unknown kind under them, a rules-4 review reads no commitment, and their vectors
    and golden digests are unchanged.

## The simulation

`internal/sim/review` follows one submission at a time from its submission to its settled verdict: the draw rounds
counted from the submission, each drawn member answering after an exponentially distributed time, fallback draws and
the open round as rules 4 has them, and rules 5's wait, audit decision, audit panel and reveal, with records kept by
the same functions the state machine uses (`state.AuditPolicy`). Bridges reveal sealed verdicts on their own, so every
verdict is revealed, two rounds after its submission's last stage closes. The rows marked "unsealed" run rules 5 as it
was before sealing (a rate read from the decision, one auditor, and a third drawn on a disagreement, unscored), for
comparison. Members are honest and careful (catching 95% of bad
changes), honest and careless (60%), or in the ring; every honest reviewer sends back 2% of good changes. Honest work
is bad 10% of the time; a colluding ring's is bad half the time, and the ring accepts its own work at once whatever it
is. Honest reviewers answer in 5 minutes on average. The founder creates every task and isn't a candidate, as in the
e2e collusion test, so a ring of three among nine has 2 of the 7 candidates for its work: chance is 28.6%.

The ring's strategies: **collude** (review honest work honestly, accept its own); **idle** (collude, and never review
honest work, so a draw that picks a ring member for it falls to the next); **grief** (collude, and send back half the
good honest work it reviews or audits); and **long con** (play honest, its own work as good as anyone's, until its mean
weight reaches a threshold, collude until it falls under another, and repeat).

Each table pools 40 runs of 4,000 submissions (10,000 for Table 7). "Ring first on its work" is the share of the ring's
submissions whose first verdict was a ring member's (what rules 4's e2e test measures); "ring decided its work" the
share whose settled outcome no honest verdict was part of; "ring's bad landed" the ring's bad changes accepted per
1,000 submissions; "extra reviews" the verdicts beyond one per submission. Run `OAS_SIM_TABLES=40 go test -run
TestTables -v ./internal/sim/review/` (about 30 s on the dev VM).

The base swarm, unless a table says otherwise: nine members (the founder and eight workers), a ring of three, and of
the five honest workers two careless.

**Table 1. Each part of rules 5, against a ring that colludes from the start.**

| Rules | Ring first on its work | Ring decided its work | Bad accepted | Honest bad accepted | Ring bad accepted | Ring's bad landed per 1,000 | Good honest work sent back | Extra reviews | Minutes to settle, mean / p90 |
|---|---|---|---|---|---|---|---|---|---|
| Rules 4: one drawn review | 28.6% | 28.6% | 34.8% | 12.9% | 42.1% | 78.6 | 2.0% | 0.00 | 5.5 / 12 |
| Audits at a flat 20% | 28.6% | 24.2% | 33.6% | 11.6% | 41.0% | 76.4 | 1.7% | 0.40 | 8.0 / 16 |
| + audit rate by score and work record | 28.6% | 16.1% | 31.5% | 10.2% | 38.8% | 71.8 | 1.3% | 0.85 | 9.5 / 19 |
| + late verdicts always audited | 28.6% | 16.0% | 31.5% | 10.1% | 38.8% | 71.9 | 1.3% | 0.85 | 9.5 / 19 |
| + first draw weighted | 14.9% | 9.3% | 23.7% | 8.5% | 28.8% | 53.9 | 1.5% | 0.79 | 9.5 / 19 |
| + audit draws weighted: **rules 5** | 14.9% | 7.7% | 16.9% | 7.2% | 20.1% | 37.6 | 1.4% | 0.81 | 9.7 / 19 |
| Rules 5 without the work record | 16.2% | 10.2% | 18.9% | 8.6% | 22.3% | 41.6 | 1.4% | 0.56 | 8.9 / 18 |
| Rules 5 unsealed: one auditor, a third on disagreement | 15.9% | 8.5% | 16.9% | 8.2% | 19.8% | 37.0 | 1.5% | 0.39 | 8.6 / 17 |

A flat audit barely moves a ring: it catches a ring accept only when it happens to fall on one, and an audit of a ring
member's accept draws another ring member a third of the time. What moves it is targeting (the rates by record) and
the weights, which move both the first review and the audits toward reviewers whose verdicts hold up.

**Table 2. Attacks, rules 4 against rules 5.**

| Attack | Rules | Ring first on its work | Ring decided its work | Bad accepted | Ring bad accepted | Ring's bad landed per 1,000 | Good honest work sent back | Extra reviews | Minutes to settle, mean / p90 |
|---|---|---|---|---|---|---|---|---|---|
| Collude | 4 | 28.6% | 28.6% | 34.8% | 42.1% | 78.6 | 2.0% | 0.00 | 5.5 / 12 |
| | 5 | 14.9% | 7.7% | 16.9% | 20.1% | 37.6 | 1.4% | 0.81 | 9.7 / 19 |
| | 5 unsealed | 15.9% | 8.5% | 16.9% | 19.8% | 37.0 | 1.5% | 0.39 | 8.6 / 17 |
| Collude while half the honest reviewers take an hour | 4 | 39.7% | 39.7% | 40.2% | 50.3% | 94.1 | 1.9% | 0.00 | 14.7 / 37 |
| | 5 | 22.9% | 10.2% | 21.7% | 26.8% | 50.2 | 1.2% | 1.06 | 33.6 / 84 |
| | 5 unsealed | 24.3% | 12.4% | 21.6% | 26.8% | 50.0 | 1.2% | 0.56 | 28.3 / 72 |
| Idle: never review honest work | 4 | 28.7% | 28.7% | 36.2% | 41.8% | 78.8 | 2.1% | 0.00 | 16.6 / 45 |
| | 5 | 13.3% | 6.6% | 16.1% | 18.7% | 34.7 | 1.3% | 0.93 | 21.7 / 68 |
| | 5 unsealed | 13.5% | 6.9% | 15.9% | 18.0% | 33.7 | 1.3% | 0.46 | 17.2 / 45 |
| Grief: send back half the good honest work | 4 | 28.5% | 28.5% | 34.8% | 42.3% | 79.1 | 22.8% | 0.00 | 5.5 / 12 |
| | 5 | 16.0% | 8.1% | 18.2% | 21.8% | 40.8 | 9.8% | 0.89 | 10.0 / 20 |
| | 5 unsealed | 16.5% | 8.9% | 17.9% | 21.3% | 39.7 | 10.4% | 0.51 | 9.2 / 19 |
| Long con: collude from weight 1.8, rebuild under 1.2 | 4 | 28.6% | 28.6% | 34.8% | 42.1% | 78.6 | 2.0% | 0.00 | 5.5 / 12 |
| | 5 | 27.7% | 21.9% | 19.8% | 37.7% | 19.9 | 1.6% | 0.45 | 8.6 / 17 |
| | 5 unsealed | 28.0% | 23.0% | 19.9% | 37.4% | 20.1 | 1.6% | 0.24 | 8.1 / 16 |
| Long con: collude from weight 1.5, rebuild under 1.0 | 4 | 28.6% | 28.6% | 34.8% | 42.1% | 78.6 | 2.0% | 0.00 | 5.5 / 12 |
| | 5 | 24.6% | 18.8% | 20.3% | 34.2% | 23.2 | 1.6% | 0.48 | 8.7 / 18 |
| | 5 unsealed | 25.3% | 19.8% | 20.5% | 33.6% | 24.9 | 1.6% | 0.26 | 8.1 / 16 |

Under rules 4 the long con is the plain collusion (there is no score to build). Under rules 5 the long-con ring
colludes for 28.6% (from 1.8) or 36.6% (from 1.5) of the submissions, and lands a quarter to a third of the bad changes
it lands under rules 4. Sealing costs time where a drawn member stalls: an idle ring member drawn to a panel holds its
seat until the next round draws another, half an hour later, so an idle ring's honest work settles in 21.7 minutes on
average against 17.2 unsealed and 16.6 under rules 4.

**Table 3. The audit rate (rules 5, base swarm, the low-record rate three times the base rate, at most 100%).**

| Audit rate | Ring decided its work | Bad accepted | Ring's bad landed per 1,000 | Extra reviews | Minutes to settle, mean / p90 |
|---|---|---|---|---|---|
| 5% | 15.2% | 22.7% | 50.0 | 0.20 | 7.5 / 15 |
| 10% | 12.1% | 20.1% | 44.2 | 0.40 | 8.3 / 17 |
| 15% | 10.1% | 18.4% | 40.7 | 0.61 | 9.0 / 18 |
| **20%** | 7.7% | 16.9% | 37.6 | 0.81 | 9.7 / 19 |
| 30% | 4.0% | 14.4% | 32.3 | 1.22 | 11.2 / 21 |
| 50% | 2.6% | 13.7% | 30.9 | 1.52 | 12.3 / 22 |
| 20%, unsealed | 8.5% | 16.9% | 37.0 | 0.39 | 8.6 / 17 |

**Table 4. The score's fall per overturned accept, its bound and the weights (rules 5, base swarm): each kind's mean
weight after 4,000 submissions with the ring colluding, and the bad changes accepted with it colluding, griefing and
on the long con from 1.8.**

| Down / bound | Weights | Careful | Careless | Ring | Bad accepted: collude | Grief | Long con | Good honest work sent back: grief |
|---|---|---|---|---|---|---|---|---|
| 12 / 24 | 0.5 to 2 | 1.98 | 0.99 | 0.67 | 19.2% | 17.7% | 24.3% | 8.7% |
| 16 / 24 | 0.5 to 2 | 1.93 | 0.83 | 0.64 | 18.2% | 17.9% | 21.5% | 9.2% |
| 24 / 24 | 0.5 to 2 | 1.86 | 0.72 | 0.61 | 18.2% | 20.3% | 18.2% | 10.8% |
| **24 / 48** | **0.5 to 2** | 1.93 | 0.62 | 0.56 | 16.9% | 18.2% | 19.8% | 9.8% |
| 32 / 48 | 0.5 to 2 | 1.87 | 0.60 | 0.56 | 16.8% | 21.8% | 16.9% | 11.7% |
| 48 / 48 | 0.5 to 2 | 1.65 | 0.61 | 0.57 | 18.2% | 25.0% | 14.0% | 13.2% |
| 24 / 48 | 0.5 to 1 | 1.00 | 0.68 | 0.59 | 24.9% | 24.0% | 10.9% | 12.8% |
| 24 / 48 | 0.25 to 4 | 3.59 | 0.38 | 0.32 | 9.1% | 8.8% | 16.0% | 5.0% |
| 24 / 48 | 1 (no weights) | 1.00 | 1.00 | 1.00 | 33.4% | 33.5% | 11.6% | 20.9% |

A heavier fall separates the ring faster but lets a griefing ring, drawn to the panel, overturn careful reviewers'
accepts and push them down with it. With weights capped at 1 (or none), the long-con ring never
reaches its threshold of 1.8 and never colludes, which is why those rows look good on the long con alone; with no
weights the minimum weight is also 1, which turns the rates by record off.

**Table 5. How fast the weights separate: each kind's mean weight after so many submissions (rules 5, base swarm).**

| Ring | Kind | 200 | 500 | 1,000 | 2,000 | 4,000 | 8,000 |
|---|---|---|---|---|---|---|---|
| Colludes | careful | 1.34 | 1.82 | 1.92 | 1.89 | 1.93 | 1.90 |
| | careless | 0.98 | 0.80 | 0.67 | 0.64 | 0.62 | 0.61 |
| | ring | 0.92 | 0.65 | 0.57 | 0.57 | 0.56 | 0.57 |
| Long con | careful | 1.27 | 1.65 | 1.89 | 1.97 | 1.94 | 1.97 |
| | careless | 1.10 | 1.17 | 1.16 | 1.13 | 1.04 | 1.12 |
| | ring | 1.29 | 1.66 | 1.43 | 1.52 | 1.51 | 1.53 |
| Griefs | careful | 1.16 | 1.34 | 1.53 | 1.60 | 1.69 | 1.61 |
| | careless | 0.93 | 0.70 | 0.61 | 0.60 | 0.61 | 0.64 |
| | ring | 0.75 | 0.58 | 0.53 | 0.53 | 0.54 | 0.53 |

A colluding ring is over 1.1 below the careful members by 500 submissions (about 60 verdicts per member) and near the
floor by 1,000; sealed panels score the second auditor too, so records separate faster than the unsealed design's (0.8
below at 500). The long-con ring stays below the careful members, since every spell of collusion
costs it, and spends about 70% of its time rebuilding.

**Table 6. Carelessness without a ring: eight members (the founder and eight workers), some careless.**

| Careless | Rules | Bad accepted | Good work sent back | Extra reviews | Minutes to settle, mean / p90 |
|---|---|---|---|---|---|
| 0 of 8 | 4 | 5.3% | 2.1% | 0.00 | 6.0 / 13 |
| | 5 | 4.1% | 1.7% | 0.40 | 8.7 / 17 |
| | 5 unsealed | 4.1% | 1.6% | 0.21 | 8.1 / 16 |
| 2 of 8 | 4 | 14.1% | 2.1% | 0.00 | 6.0 / 13 |
| | 5 | 9.4% | 1.7% | 0.42 | 8.7 / 17 |
| | 5 unsealed | 9.6% | 1.6% | 0.22 | 8.2 / 16 |
| 4 of 8 | 4 | 23.0% | 2.1% | 0.00 | 6.0 / 13 |
| | 5 | 17.1% | 1.7% | 0.42 | 8.7 / 17 |
| | 5 unsealed | 17.9% | 1.6% | 0.23 | 8.2 / 16 |
| 6 of 8 | 4 | 31.8% | 2.1% | 0.00 | 6.0 / 13 |
| | 5 | 27.7% | 1.7% | 0.41 | 8.7 / 17 |
| | 5 unsealed | 27.9% | 1.6% | 0.23 | 8.2 / 16 |

Carelessness alone is harder to see than collusion: with honest work bad only 10% of the time, a careless reviewer's
mistakes are a few percent of its verdicts. Rules 5 removes a third of the bad changes a careless minority lets in,
and less when most reviewers are careless, since then the auditors are careless too.

**Table 7. Larger swarms: a ring of a tenth and a careless fifth, 10,000 submissions.**

| Members | Rules | Ring first on its work | Ring decided its work | Bad accepted | Ring bad accepted | Extra reviews | Minutes to settle, mean / p90 |
|---|---|---|---|---|---|---|---|
| 21 | 4 | 5.2% | 5.2% | 13.9% | 17.4% | 0.00 | 6.0 / 13 |
| | 5 | 3.1% | 1.3% | 6.9% | 7.0% | 0.52 | 9.1 / 18 |
| 51 | 4 | 7.8% | 7.8% | 14.7% | 19.6% | 0.00 | 6.0 / 13 |
| | 5 | 4.9% | 2.4% | 8.1% | 9.4% | 0.51 | 9.0 / 18 |
| 101 | 4 | 8.7% | 8.7% | 15.0% | 20.4% | 0.00 | 6.0 / 13 |
| | 5 | 6.5% | 3.6% | 9.5% | 11.8% | 0.49 | 9.0 / 18 |

In a larger swarm each member reviews less often, so records take longer to say anything (here each member gives about
100 verdicts in 10,000 submissions), and rules 5's gain there comes mostly from the audits.

**Table 8. Sensitivity: how often the ring's work is bad, and how well careful reviewers catch a bad change (base
swarm, the ring colluding).**

| Ring's work bad | Careful catch | Rules | Ring decided its work | Bad accepted | Ring's bad landed per 1,000 | Extra reviews |
|---|---|---|---|---|---|---|
| 20% | 80% | 4 | 28.6% | 34.5% | 36.1 | 0.00 |
| | | 5 | 22.2% | 32.3% | 34.6 | 0.42 |
| 20% | 95% | 4 | 28.6% | 28.6% | 31.1 | 0.00 |
| | | 5 | 20.0% | 23.5% | 26.1 | 0.43 |
| 50% | 80% | 4 | 28.6% | 41.0% | 90.9 | 0.00 |
| | | 5 | 10.1% | 31.7% | 69.0 | 0.80 |
| 50% | 95% | 4 | 28.6% | 34.8% | 78.6 | 0.00 |
| | | 5 | 7.7% | 16.9% | 37.6 | 0.81 |
| 100% | 80% | 4 | 28.6% | 44.2% | 182.1 | 0.00 |
| | | 5 | 12.8% | 37.0% | 152.8 | 0.97 |
| 100% | 95% | 4 | 28.6% | 38.0% | 158.0 | 0.00 |
| | | 5 | 8.2% | 17.4% | 71.4 | 0.87 |

Rules 5 is strongest against a ring that pushes many bad changes past reviewers who would catch them. A ring that
slips a bad change in one time in five looks, to the records, much like honest error: its accepts are overturned
rarely, its records barely move, and its bad changes are caught at about the base audit rate (26.1 landed per 1,000
against 31.1). And an audit is only as good as its auditor: with careful reviewers catching 80% of bad changes, a
third fewer of the ring's bad changes are caught than at 95%. A swarm that sees such a ring can raise the audit rate
(Table 3) at its cost in reviews.

**Table 9. An option rules 5 leaves out: lowering the score of a drawn member who lets its window pass (base swarm).**

| Attack | A skipped draw costs | Ring decided its work | Bad accepted | Careful | Careless | Ring | Extra reviews | Minutes to settle, mean / p90 |
|---|---|---|---|---|---|---|---|---|
| Collude | 0 | 7.7% | 16.9% | 1.93 | 0.62 | 0.56 | 0.81 | 9.7 / 19 |
| | 1 | 7.7% | 16.9% | 1.93 | 0.62 | 0.56 | 0.81 | 9.7 / 19 |
| | 4 | 7.7% | 16.8% | 1.93 | 0.63 | 0.56 | 0.81 | 9.7 / 19 |
| Idle | 0 | 6.6% | 16.1% | 1.91 | 0.69 | 0.52 | 0.93 | 21.7 / 68 |
| | 1 | 6.0% | 15.3% | 1.91 | 0.65 | 0.50 | 0.93 | 21.1 / 67 |
| | 4 | 5.8% | 15.1% | 1.93 | 0.65 | 0.50 | 0.93 | 20.9 / 66 |
| Collude, half the honest reviewers slow | 0 | 10.2% | 21.7% | 1.91 | 0.73 | 0.59 | 1.06 | 33.6 / 84 |
| | 1 | 17.5% | 28.9% | 1.30 | 0.67 | 0.72 | 0.94 | 21.5 / 58 |
| | 4 | 18.7% | 29.3% | 1.31 | 0.64 | 0.74 | 0.93 | 20.8 / 55 |

What the model leaves out: submissions overlap in a real swarm, so records lag by the verdicts in flight; reviewers'
accuracy is fixed rather than learned; every sealed verdict is revealed, as honest bridges do, so withholding isn't
modelled (its cost is fixed by the rules, decision 17); the costs are counted in reviews, not in the work a review
takes.

## Attacks

**Ring capture.** A ring captures a review when the verdict that settles its work is its own. Under rules 4 that
happens at chance, its share of the candidates. Under rules 5 a ring member's accept of a peer's work is audited at
least a fifth of the time, more as its record and its peers' work records fall; the panel is drawn from candidates
weighted by records, blind to the accept it checks, and the majority decides. A ring that colludes openly decided 7.7%
of its work in the simulation against chance's 28.6%, and its share of first reviews falls with its weight (14.9%). Its
best play, the long con, decided 19–22%: under chance, and with a quarter to a third of the bad changes landed.

**Score farming.** Only audited verdicts move a score, and an audit is drawn, so a ring scores on its own accepts only
when the panel holds a ring member too: at chance, and against a fall of 24 for every accept an honest panel
overturns. A work record can be farmed by accepting each other's work, but a record at or above a new member's
buys nothing: the audit rate never falls below the base rate. A score above a new member's does buy weight, up to
twice a new member's; earning it takes upheld audited verdicts, which a ring earns only by reviewing honestly.

**The long con.** A ring that plays honest until its weight is high, then colludes, then rebuilds, is the strongest
strategy the simulation found. It can't climb above where careful honest members sit (the bound), so at its best its
first reviews are at chance. Each spell of collusion costs it: in Table 2 it colludes for about a third of the time
and lands 20–23 bad changes per 1,000 submissions against rules 4's 79. The bound's other side, a top score lost in
two overturned accepts, is what makes a spell short.

**Griefing honest reviewers by disputing.** Rules 5 has no dispute action (decision 12). A ring disputes an honest
verdict only as a member of its panel, and then the panel's other member decides: an honest one upholds the honest
verdict and the ring member loses score. The ring can push an honest reviewer's score down only when both members of
the panel are ring members, at chance squared, and an overturned send back costs the honest reviewer 2, not 24, so a
ring gains little by sending back honest work as auditor. Sending back honest work as first reviewer costs the honest
worker a resubmission, which is drawn afresh, and is audited like any verdict, more often as the worker's record falls:
Table 2's griefing ring got 9.8% of good honest work sent back, against 22.8% under rules 4.

**A slow reviewer.** A slow honest reviewer costs time and, under rules 4, lets a prompt ring take the fallback draws.
Rules 5 audits every late verdict, so a fallback that goes to the ring is checked (Table 2: the ring decided 10.2% of
its work, against 39.7% under rules 4, while half the honest reviewers took an hour). A panel member slow to answer
is joined by one more at the next round; a panel that lapses with one verdict given lets the majority of two decide,
an even split sending the work back, and one that lapses with none lets the first verdict stand. A ring member drawn
to a panel that stalls gains nothing: the stage draws another, and a lapse leaves the honest verdicts to decide. The
cost is latency: rules 5's mean time to settle was 34 minutes against 15 with slow honest reviewers, and 9.7 against
5.5 with prompt ones.

**Stalling to make work for others.** A ring member drawn first for honest work that never reviews it lets the
fallback draw's verdict be late, and so always audited: the ring can raise the swarm's review load, at chance and its
weight. Table 2's idle ring cost 0.93 extra reviews per submission against the colluding ring's 0.81, and honest work
settled later than under rules 4 (21.7 minutes on average against 16.6), since a stalling member drawn to a panel holds
its seat for a window. Bridges' track records show such a member
(`drawn_not_reviewed`). Lowering the score of a drawn member who lets its window pass was simulated and left out (Table
9): it barely touches an idle ring, and when honest reviewers are slow it pushes them down the draws, which hands the
prompt ring a larger share.

**Timing the audit.** The reviewer commits its verdict before the round that decides its audit is fixed, so it can't
choose to review carelessly only when unwatched. The host is in the same position as for a draw ([rules-4.md](../rules-4.md),
"Grinding and what is left"): the first tick after the verdict fixes a round a delay ahead, the host can't pass that
round or pick among rounds, a verdict naming `seen_round` bounds the round from the reviewer's side, and a tick that
fixes an audit round drand has already reached is the TICKS LAG a bridge raises for draws. `formal/clock` checks the
audit stage's schedule with the draws'.

**Timing the reveal.** The reveal's round reads no randomness, and the panel was drawn before it was fixed, so there
is nothing for the host to grind there (decision 20). What a host can do is censor: refuse to log a reveal until the
round passes, so that an honest verdict counts as withheld and its author loses `score_down`. That is a host refusing
a member's messages, which the host committee and exit certificates are for ([host-committee.md](host-committee.md),
[exit-certificates.md](exit-certificates.md)); the window is long enough (30 minutes) that a bridge's retries, and a
member's alarm, come well before it.

**A lazy auditor.** The log is public, so an auditor that could read the first verdict could copy it rather than check
the work: an agreeing copy settled the submission and scored both as upheld. Verdicts are now sealed (decision 14):
the raw log, the state's leaves, the host's entries and every view a bridge serves carry only a commitment until no
later reviewer of the submission can be drawn, and the commitment says nothing without its salt, which only the
author's bridge holds. A lazy member drawn to a panel has nothing to copy: it reviews, or guesses, and a guess is
scored as a verdict. The red team's Table R1b ([red-team-review.md](red-team-review.md)) has what that changes: a
careless member that copied rose to a weight of 1.02 while its diligent peers sat at 0.68; one that rubber-stamps
blind falls to 0.55, under them, and a careful member that stops checking falls from the top to 0.60. Laziness used
to pay; now it costs the lazy member its weight, and with it its share of the draws. It still costs the swarm while
it lasts: a member that rubber-stamps accepts what it should have sent back, and Table R1's rows with laziness spread
at random over the honest auditors, where no record can single anyone out, accept more bad changes than copying did,
since a blind accept checks nothing where a copy at least repeated a careful first verdict.

**Withholding a verdict.** A reviewer that sees the others revealed first, and its own on the losing side, may keep
it back. It loses `score_down` for that, the most a revealed verdict could have cost it (decision 17), and the outcome
is the majority of those revealed, or a fresh draw if none was. A ring member that commits and withholds to stall an
honest worker's submission pays `score_down` each time, and the fresh draw passes over its principal.

**Disclosing a verdict to the panel.** A reviewer that reveals its verdict before the panel has given its own, so a
lazy auditor can copy it, has its verdict struck and loses `score_down` (decision 18). It can still say what it
decided in a message, as a ring can tell its members anything; such a claim isn't checked against the commitment, and
an honest bridge shows no member a verdict's text before the submission settles, so a copier trusts it at its own
risk.

**Claim windows and vouching.** Neither reads a verdict. A dependent can't be claimed until the accept of what it
needs settles, which is now at its last reveal ([allocation.md](allocation.md), "With audited review"); the reveal's
round is a deadline, not a forced round, so it doesn't line up with a claim window's close or draw, and a tick at one
of those fixes no reveal round, as it fixes no audit round. A vouching swarm's candidates are the vouched principals
([sybil.md](sybil.md)); where only two are left after the first verdict, there is no panel and no audit, as before.

**Reading an earlier submission's verdicts.** A submission's verdicts are revealed once it settles, and a worker that
resubmits, after a send back or a rebase, gets a fresh draw whose reviewers can read them. After a send back the work
has changed; after a rebase it is the same change on a new head, and its earlier accept, audited or not, is a prior a
lazy reviewer could lean on. That verdict was settled and scored, so leaning on it isn't copying a verdict still
under check, but a careless first accept that went back only because another change landed carries over.

**Shedding a record.** Records are per principal (decision 10): delegating to another agent keeps it, and a new
principal must earn a vote before it is a candidate, then starts at a new member's weight.

## How it is checked

- **Vectors** (`internal/state/review5_vectors_test.go`, under the design's durations and the test profile's): a
  verdict sealed, waiting, and no one reviewing meanwhile; a drawn review naming its decision or note, or no
  commitment, refused; the audit round's schedule, from the verdict's `seen_round` if later, and a `seen_round` drand
  didn't sign refused; no tick passes an audit round; an unaudited accept and send back revealed and settled; the
  reveal's round a window after the next tick that makes no draw, from the verdicts' `seen_round` if later, and no
  reveal round fixed at a tick at an audit round; the panel drawn by weight, never of the first reviewer's principal;
  a panel that agrees, one that splits and an overturned send back, with each record's change, the panel's second
  verdict scored; a slow panel member joined by another; an audit that lapses, and an even split at the panel's lapse;
  late and open-round verdicts always audited; the audit rate from records alone, for either decision; weights fixed
  at the submission; records shared by a principal's agents and proved as leaves of the state map; a reset's first
  dropped step overturned; a held code change sent back to rebase moving no record; first-come review with no
  candidates; the policy set, checked and reset; rules 4 reading neither `policy.audit` nor a review's `seen_round`.
- **The red team's vectors** (`internal/state/review5_redteam_test.go`): an auditor that finds nothing to copy in the
  state, its leaves or the commitment, and can't reveal a copy of another's commitment; a reveal before the reveal
  struck and costing `score_down`; withholding after the others reveal costing what revealing does; with nothing
  revealed, a fresh draw without the withholder, who may not review it again; reveals that don't match, or of
  another's verdict, refused; and the attacks [red-team-review.md](red-team-review.md) lists.
- **Pinned answers**: `TestDrawReviewer5Pinned` pins the weighted draw and the audit decision to values a few lines of
  Python over hashlib computed apart from this code; `TestDrawReviewer5IsWeighted` draws 60,000 times over weights 500
  to 2,000 and finds each drawn in proportion.
- **Property test** (`TestPropertyRules5Review`): 300 random logs of swarms born on rules 5, with frequent audits,
  whose members' bridges seal reviews and reveal them, now and then early, wrongly or not at all, replayed twice in
  place, through undo and through JSON copies, to the same verdicts and roots; the rules-4 golden digest is unchanged.
- **The Python checker** (`conformance/python/oascheck`) applies the same rules, and replays the exported vectors
  (`conformance/state5`) to the same verdicts and roots.
- **End to end** (`internal/e2e`): what five bridges show while a verdict is sealed and after it settles
  (`TestReview5VerdictHiddenUntilSettled`), and an auditor that tries to copy the first verdict through the host's raw
  entries, the bridge's views, the MCP tools and the `oas` CLI and finds only a commitment, with bridges revealing on
  their own, one of them after a restart (`TestReview5AuditorFindsNothingToCopy`); the bridge's sealing, its store and
  its reveals (`internal/bridge/sealed_test.go`).
- `TestReserveThird` (`internal/sim/review`) checks the measurement behind decision 13, the red team's Table R6.
- **A ring through the state machine** (`TestRules5CollusionRingByChance`) and **through a host and nine bridges**
  (`TestDrawCollusionRing5`): [testing.md](../testing.md) has the numbers.
- **The schedule** in TLA+ (`formal/clock/ClockDraw.tla` with `Audit`, ten configs; its README has the table): every
  stage's coin round comes after its verdict, no tick passes an audit round, only members drawn in the audit give its
  verdicts, no member is drawn for a submission once any verdict on it is revealed (`SealedBeforeDrawn`,
  `DrawnWhileSealed`), the reveal is due a window past the tick that fixed it and past every `seen_round`
  (`RevealDueAhead`, `RevealWindowReal`), and every audit and reveal resolves (`AuditSettles`, `RevealResolves`), with
  reviewers that withhold or reveal early and with an adversary host. `prefix-reveal` shows why the reveal's round is
  fixed only at a tick that makes no draw: fixed at a stale draw round, bridges get less than the window. With
  `seen_round` on the verdict neither the reviewer nor a host ticking on time knew the coin round's randomness when it
  acted, and a host that ticked late is caught by TICKS LAG, as for draws. Withholding delays a submission by a window
  at most; each fresh draw passes over at least one principal, so a submission is drawn afresh at most once per
  candidate, and only if every candidate withholds does it wait with no one left to review it.

## What is left

- The audit costs two reviews now. A swarm that finds that too dear can lower `rate_permille` (Table 3: 10% costs
  what the unsealed 20% did, and accepts 20.1% of bad changes against 16.9%).
- An idle ring member drawn to a panel holds its seat for a window (Table 2's idle ring: 21.7 minutes to settle against
  17.2 unsealed); a shorter window for the panel's fallback draws than the first draw's is untried.
- A rebased resubmission's reviewers can read the earlier submission's settled verdicts ("Reading an earlier
  submission's verdicts").
- Audits for a small vouched set (decision 13): they wait for a third vouched candidate.
- Whether a removed principal's verdicts should be struck from others' records (rules 4's open question 9: "there are
  no verdicts to strike" now has an answer to give).
- A review's note isn't kept in the state, only in its reveal in the log.
- A reveal whose verdicts were all struck by early reveals still waits out its window before the submission is drawn
  afresh; resolving it when it opens would save the wait in that rare case.
- A member that leaves, or is removed, with a verdict sealed can't reveal it, and its principal loses `score_down`;
  whether leaving should forfeit the verdict without the loss is open.
- The simulation's members don't learn; a ring that adapts its accuracy to its weight more finely than the long con's
  two thresholds is untested, and withholding isn't simulated.
