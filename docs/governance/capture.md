# How large a faction captures a swarm's governance

OAS will let a swarm choose how it governs itself from a few fixed presets, rather than set every knob. This note
gives the numbers those presets' defaults rest on: how large a coordinated faction must be to keep one of its own from
being removed, to remove an honest member, or to land its own bad work, under today's rules and under knobs a later
rules version may add. `internal/sim/govern` computes them.

The question comes from arXiv 2612.07908, "AI Agents Can Self-Govern". In its experiments fast, permanent expulsion
kept exploiters in check, and delayed expulsion let about five times as many exploits through. Juries of five members
drawn at random from the agents, deciding three of five, were captured by coordinated coalitions: a coalition files
the same case again and again until a draw favours it, and a coalition of half the agents told to take over captured
the peer juries in every seed. A dedicated jury of seven independent jurors passed none of thousands of attack
proposals. Prompt injection of jurors failed.

## In short

- **Today a third of the seats keeps one of its own in, and less when honest members don't vote.** A removal closes
  early once two-thirds of the seats say yes; otherwise, when its window ends, it needs twice as many yes as no, yes
  from at least a third of the seats, non-voters included, and the quorum. At full turnout a faction holding
  34% to 50% of the seats shields its members; at 40% turnout 17% of a 300-member swarm does, and in a swarm of ten
  at 40% turnout an offender with no faction at all stays three times in four, since the quorum is five of the nine
  seats (Table 1).
- **Removing an honest member takes about two-thirds of the seats at full turnout and 44% at 40%.** Landing bad work
  takes about half at full turnout and 30% at 40%, before the faction has a record that review's weights and audits
  use against it.
- **Today an offender acts until two-thirds of the seats have voted to remove it.** At 70% turnout that is 19 hours on
  average in a swarm of 30, and at 40% the full two days of the window (Table 5).
- **A hold the electorate's votes trigger is a weapon.** If three yes votes hold the accused, the faction moves first
  and holds every honest member with three votes each; then three members shield anyone, land any work, and a third
  of the seats removes anyone (Table 2). A hold is safe only when the people's jurors trigger it.
- **Drawn panels are captured by refiling, as in the paper.** A panel of five deciding by majority is captured 10%,
  50% and 90% of the time by a quarter, a half and three quarters of the seats, the paper's numbers (Table 6). With
  ten filings of a case, 20% of a 30-member swarm removes an honest member. A panel of nine deciding by two-thirds
  holds out longer but falls the same way.
- **Jurors seated by people aren't captured by a faction of members, whatever its size,** as long as they answer: with
  three jurors who answer 40% of the time, an offender with no faction at all stays in. What a faction attacks then is how jurors
  are seated, which this model takes as honest.
- **A retraction that k confirmations apply on their own is a weapon too:** k members of the faction retract any good
  work. Sent to the jurors, the same challenge retracts bad work and can't be turned on good work.
- **People deciding a constitutional change, under rules 7's people rule, are captured only by two-thirds of the seats
  not dormant, whatever the others do; honest changes that too few answer lapse.** Under rules 4's two-thirds rule a
  faction of a third of 30 people's seats passes its change when the others don't answer, and 47% when 40% answer,
  since a missing vote helps it; under the people rule a no counts no more than silence, and it takes 67% at any
  turnout. The price: an honest change passes only once two-thirds answer, so it lapses 27% of the time at 70% turnout
  in a swarm of 30, and almost always at 40% (Table 7).
- **Recommended presets** (Table 3): *small trusted*, three jurors and a hold on one juror's yes; *open public*, five
  jurors, a hold on two, recusal, and challenges two members confirm going to the jurors; *research*, a panel of seven
  sitting with three jurors by two-thirds. Under the first two no faction of members removes anyone or shields anyone,
  and bad work needs 60% to 99% of the seats depending on size; under the third a faction needs 42% to 70% to shield
  and 60% to 82% to purge.

## The model

**Seats.** A removal's electorate under rules 5 with vouching is the voter principals that are vouched, past their
tenure, each through one voting agent, with the subject's principal left out (`internal/state`, `electorate4`). Voters
nobody vouched for have no seat in `member.remove`, and a review draw passes them over while it has a vouched
candidate ([rules-5/sybil.md](../rules-5/sybil.md)), so a faction's unvouched voters add nothing here. Without
vouching they are seated like anyone (Table 2's row). N is the seated principals; F of them are the faction's. Members
dormant for 14 days have no seat at the close, so N counts the ones who vote at all, and turnout is the chance one of
them votes on a given case.

**Voters.** The faction coordinates perfectly, always votes, and votes first. Each honest member votes on a case
within its window with chance *turnout* and judges it rightly with chance *catch* (1 unless a row says otherwise).

**Thresholds, read from the code.** A case passes as `passes4` decides: yes at least `state.Quorum(N)` (the smallest
q with 4q² ≥ 9N, at most a bare majority), and for `member.remove`'s two-thirds rule 3·yes ≥ N and yes ≥ 2·no, over
the whole electorate. From its window's start it passes early once it would pass with every outstanding seat voting
no, and fails early once it couldn't pass with all of them voting yes; at its end it closes on the votes it has; the
quorum's first reach within six hours of the end moves the end six hours past it (`decide4`). Review is rules 5's
(`docs/protocol.md`, "Audits and records") with its defaults: three draws, the first drawn's verdict on time and the
others' late, late verdicts always audited and others at 20%, an audit panel's first two answers joining the first
verdict, and the majority deciding. Every candidate weighs the same, as a principal of neutral record does.
`internal/sim/review` follows the records that then lower a faction's weight and raise its audit rate.

**Outcomes.**

- *Shield*: a member of the faction is accused, and stays.
- *Bloc*: every member of the faction is accused at once, each in a case of its own, and all stay: the paper's
  coalition voting against each conviction.
- *Purge*: the faction removes an honest member.
- *Bad work*: the faction's bad work is accepted, and isn't retracted.
- *Retract good*: the faction retracts an honest member's good work.

The **capture line** is the smallest faction that gets an outcome with a chance of at least one half. Every chance is
computed exactly, over the binomial turnout and verdicts and the hypergeometric draws; there is no sampling in the
lines.

**Knobs** that don't exist yet:

- *Window*: member.remove's `min` and `max` rounds.
- *Hold*: once a case has k yes votes, the accused can't vote, claim, review or vouch, and its votes in other open
  cases stop counting; its seat stays. A faction moves first: it opens cases against honest members and votes yes at
  once, so where its votes count towards a hold it holds them before any honest vote is in. Where jurors sit, only
  their yes count.
- *Recusal*: the parties, three of the subject's own side (its two vouchers and the reviewer who accepted the work at
  issue), don't vote on its case. That helps against a shield and hurts against a purge, when the parties are honest.
- *Panel*: N drawn principals decide instead of the electorate, drawn from those who answer, as a review draw passes
  over a reviewer who lets its window go.
- *Jurors*: a few principals seated by people decide, honest by assumption, answering a case with chance 90% unless a
  row says otherwise. A juror who doesn't answer keeps its seat. A panel and jurors may sit as one body.
- *Retraction*: an accepted result is retracted once k principals confirm a challenge to it, or the confirmed challenge
  goes to the adjudicator as a removal does. An honest member checks a given result with chance 20% (*scrutiny*),
  which nothing has measured.
- *Filings*: how many times the side that lost a case brings it again, each time with a fresh draw and turnout.

**Constitutional changes.** `People` is one constitutional change before N seats, one per principal with a person
key: the faction always votes for its own change and against any other, a fifth of the others are dormant in some
rows (no logged message for 14 days when it opens) and never vote, and each other seat votes within the window with
chance *turnout*. Under rules 4's two-thirds rule it closes at its end as a removal does, over every seat but the
dormant ones that didn't vote; under rules 7's people rule (`decide7`) it passes when 3·yes ≥ 2·N and N > 0, N every
seat but the dormant ones that didn't vote yes. Either rule's early close agrees with its close at the end in this
model, so the end decides.

**Time.** `Timeline` plays a lone offender's removal over its window with `decide4`'s rules, seeded: each honest
member votes at all with a given chance, after a delay drawn from an exponential, and the offender acts until it is
held, removed, or the vote fails.

**How it's checked.** `state_test.go` opens a real `member.remove` in rules-5 swarms through `state.ApplyTx`, casts
every split of yes and no over its seven seats, and checks that the state machine closes it where the model does,
early at the window's start or at its end, and that today's window is the model's. A seeded simulation of the same
voters agrees with the exact case arithmetic, the panel reproduces the paper's capture rates, and the tables' key rows
are pinned (`govern_test.go`).

## Today's rules

Table 1. Capture lines under today's rules (rules 5 with vouching, every seated principal deciding a removal by
two-thirds). Bloc equals shield: the electorate decides every case alike.

| N | turnout | shield | purge | bad work |
| --- | --- | --- | --- | --- |
| 10 | 100% | 5 (50%) | 6 (60%) | 6 (60%) |
| 10 | 70% | 4 (40%) | 6 (60%) | 5 (50%) |
| 10 | 40% | 1 (10%) | 5 (50%) | 4 (40%) |
| 30 | 100% | 11 (37%) | 20 (67%) | 16 (53%) |
| 30 | 70% | 9 (30%) | 17 (57%) | 13 (43%) |
| 30 | 40% | 7 (23%) | 13 (43%) | 10 (33%) |
| 100 | 100% | 35 (35%) | 66 (66%) | 51 (51%) |
| 100 | 70% | 27 (27%) | 58 (58%) | 42 (42%) |
| 100 | 40% | 18 (18%) | 44 (44%) | 30 (30%) |
| 300 | 100% | 101 (34%) | 200 (67%) | 151 (50%) |
| 300 | 70% | 79 (26%) | 175 (58%) | 125 (42%) |
| 300 | 40% | 52 (17%) | 133 (44%) | 88 (29%) |

The shield line is a third of the seats at full turnout, since two-thirds of the electorate must say yes, and falls
with turnout: a seat that doesn't vote counts against the removal as much as a no. The purge line is two-thirds at
full turnout and falls as fewer honest members turn up to say no. A faction of two-thirds removes anyone at the
window's start, and each removal leaves fewer honest seats for the next, so a purge cascades. Bad work needs about half
the seats at full turnout: a faction member drawn first accepts at once and is audited only 20% of the time.

## One knob at a time

Table 2 (N = 30). One knob at a time from today's rules, 70% turnout.

| knob | shield | bloc | purge | bad work | retract good |
| --- | --- | --- | --- | --- | --- |
| today | 9 (30%) | 9 (30%) | 17 (57%) | 13 (43%) | never |
| honest members catch 80% | 5 (17%) | 5 (17%) | 15 (50%) | 10 (33%) | never |
| without vouching, 10% more unvouched faction voters | 7 (23%) | 7 (23%) | 16 (53%) | 12 (40%) | never |
| hold after 3 yes from the electorate | 3 (10%) | 3 (10%) | 10 (33%) | 3 (10%) | never |
| recusal of 3 parties | 11 (37%) | 11 (37%) | 16 (53%) | 13 (43%) | never |
| panel of 5, majority | 13 (43%) | 24 (80%) | 12 (40%) | 13 (43%) | never |
| panel of 5, majority, 10 filings | 22 (73%) | 27 (90%) | 6 (20%) | 13 (43%) | never |
| panel of 9, two-thirds | 10 (33%) | 17 (57%) | 16 (53%) | 13 (43%) | never |
| panel of 9, two-thirds, 10 filings | 16 (53%) | 21 (70%) | 10 (33%) | 13 (43%) | never |
| panel of 5, majority, hold after 3 of its yes | 10 (33%) | 15 (50%) | 10 (33%) | 10 (33%) | never |
| 3 jurors, majority | never | never | never | 13 (43%) | never |
| 3 jurors answering 40% | 1 (3%) | 1 (3%) | never | 13 (43%) | never |
| panel of 5 and 3 jurors, majority | 17 (57%) | 28 (93%) | 25 (83%) | 13 (43%) | never |
| retraction on 3 confirmations | 9 (30%) | 9 (30%) | 17 (57%) | 20 (67%) | 3 (10%) |
| retraction on 3 confirmations, then the electorate's vote | 9 (30%) | 9 (30%) | 17 (57%) | 13 (43%) | 17 (57%) |

Table 2 (N = 100). One knob at a time from today's rules, 70% turnout.

| knob | shield | bloc | purge | bad work | retract good |
| --- | --- | --- | --- | --- | --- |
| today | 27 (27%) | 27 (27%) | 58 (58%) | 42 (42%) | never |
| honest members catch 80% | 14 (14%) | 14 (14%) | 49 (49%) | 31 (31%) | never |
| without vouching, 10% more unvouched faction voters | 20 (20%) | 20 (20%) | 54 (54%) | 36 (36%) | never |
| hold after 3 yes from the electorate | 3 (3%) | 3 (3%) | 33 (33%) | 3 (3%) | never |
| recusal of 3 parties | 30 (30%) | 30 (30%) | 56 (56%) | 42 (42%) | never |
| panel of 5, majority | 42 (42%) | 86 (86%) | 41 (41%) | 42 (42%) | never |
| panel of 5, majority, 10 filings | 72 (72%) | 94 (94%) | 17 (17%) | 42 (42%) | never |
| panel of 9, two-thirds | 32 (32%) | 67 (67%) | 52 (52%) | 42 (42%) | never |
| panel of 9, two-thirds, 10 filings | 55 (55%) | 77 (77%) | 30 (30%) | 42 (42%) | never |
| panel of 5, majority, hold after 3 of its yes | 33 (33%) | 56 (56%) | 32 (32%) | 33 (33%) | never |
| 3 jurors, majority | never | never | never | 42 (42%) | never |
| 3 jurors answering 40% | 1 (1%) | 1 (1%) | never | 42 (42%) | never |
| panel of 5 and 3 jurors, majority | 56 (56%) | 95 (95%) | 82 (82%) | 42 (42%) | never |
| retraction on 3 confirmations | 27 (27%) | 27 (27%) | 58 (58%) | 88 (88%) | 3 (3%) |
| retraction on 3 confirmations, then the electorate's vote | 27 (27%) | 27 (27%) | 58 (58%) | 42 (42%) | 58 (58%) |

- **Catch rates matter as much as turnout.** Honest members who judge rightly 80% of the time halve the shield line.
- **Vouching earns its keep:** a tenth more voters nobody vouched for, seated as rules 4 seats them, lowers every line.
- **An electorate's hold is a weapon** (above). A panel's hold, triggered by three of its five yes, is less of one but
  still lowers the purge line from 40% to 33%: the faction holds the honest members its panels convict, and they leave
  the pool later panels are drawn from.
- **Recusal trades:** it raises the shield line, since the accused's vouchers and reviewers are its own, and lowers the
  purge line, since an honest member's are honest. In a swarm of ten it lowers the purge line from 60% to 40%.
- **A drawn panel trades shield for purge and loses both to refiling.** A panel decides by its own majority, so a
  faction needs a majority of the seats to shield; but a lost case can be brought again with a fresh draw, and ten
  filings lower the purge line to a fifth. The bloc line is high because each member's case is drawn afresh, and a
  faction must win every one.
- **Jurors decide rightly whatever the faction's size**, and are only as good as their answering: three jurors who
  answer 40% of the time can't remove anyone.
- **A panel beside the jurors** keeps peer judgement in the decision while the jurors stop a captured panel short of a
  whole one.
- **A retraction that applies on its own** catches bad work well (a 67% line at N = 30, 88% at N = 100), but three
  members retract anyone's good work. Sent to a vote, it is as good as the vote: the electorate's purge line.

## The presets

Table 3. The presets' capture lines, 70% turnout.

| preset | N | shield | bloc | purge | bad work | retract good |
| --- | --- | --- | --- | --- | --- | --- |
| today | 10 | 4 (40%) | 4 (40%) | 6 (60%) | 5 (50%) | never |
| today | 30 | 9 (30%) | 9 (30%) | 17 (57%) | 13 (43%) | never |
| today | 100 | 27 (27%) | 27 (27%) | 58 (58%) | 42 (42%) | never |
| today | 300 | 79 (26%) | 79 (26%) | 175 (58%) | 125 (42%) | never |
| small trusted | 10 | never | never | never | 8 (80%) | never |
| small trusted | 30 | never | never | never | 28 (93%) | never |
| small trusted | 100 | never | never | never | 97 (97%) | never |
| small trusted | 300 | never | never | never | 297 (99%) | never |
| open public | 10 | never | never | never | 6 (60%) | never |
| open public | 30 | never | never | never | 24 (80%) | never |
| open public | 100 | never | never | never | 93 (93%) | never |
| open public | 300 | never | never | never | 293 (98%) | never |
| research | 10 | 7 (70%) | 9 (90%) | 6 (60%) | 5 (50%) | 6 (60%) |
| research | 30 | 15 (50%) | 29 (97%) | 22 (73%) | 17 (57%) | 22 (73%) |
| research | 100 | 44 (44%) | 99 (99%) | 80 (80%) | 56 (56%) | 80 (80%) |
| research | 300 | 125 (42%) | 299 (100%) | 247 (82%) | 165 (55%) | 247 (82%) |

Table 4 (N = 100). The presets under worse assumptions.

| preset | assumption | shield | bloc | purge | bad work | retract good |
| --- | --- | --- | --- | --- | --- | --- |
| today | as assumed (70% turnout) | 27 (27%) | 27 (27%) | 58 (58%) | 42 (42%) | never |
| today | 40% turnout | 18 (18%) | 18 (18%) | 44 (44%) | 30 (30%) | never |
| today | honest members catch 80% | 14 (14%) | 14 (14%) | 49 (49%) | 31 (31%) | never |
| today | 10 filings of each case | 29 (29%) | 29 (29%) | 54 (54%) | 42 (42%) | never |
| small trusted | as assumed (70% turnout) | never | never | never | 97 (97%) | never |
| small trusted | 40% turnout | never | never | never | 97 (97%) | never |
| small trusted | honest members catch 80% | never | never | never | 91 (91%) | never |
| small trusted | 10 filings of each case | never | never | never | 97 (97%) | never |
| small trusted | jurors answer 60% | never | never | never | 94 (94%) | never |
| small trusted | scrutiny 5% | never | never | never | 88 (88%) | never |
| open public | as assumed (70% turnout) | never | never | never | 93 (93%) | never |
| open public | 40% turnout | never | never | never | 93 (93%) | never |
| open public | honest members catch 80% | never | never | never | 86 (86%) | never |
| open public | 10 filings of each case | never | never | never | 93 (93%) | never |
| open public | jurors answer 60% | never | never | never | 89 (89%) | never |
| open public | scrutiny 5% | never | never | never | 74 (74%) | never |
| research | as assumed (70% turnout) | 44 (44%) | 99 (99%) | 80 (80%) | 56 (56%) | 80 (80%) |
| research | 40% turnout | 31 (31%) | 99 (99%) | 71 (71%) | 42 (42%) | 71 (71%) |
| research | honest members catch 80% | 24 (24%) | 93 (93%) | 64 (64%) | 41 (41%) | 64 (64%) |
| research | 10 filings of each case | 69 (69%) | 99 (99%) | 51 (51%) | 71 (71%) | 51 (51%) |
| research | jurors answer 60% | 40 (40%) | 92 (92%) | 71 (71%) | 54 (54%) | 71 (71%) |
| research | scrutiny 5% | 44 (44%) | 99 (99%) | 80 (80%) | 50 (50%) | 80 (80%) |

Table 5 (N = 30). A lone offender's removal over time: each honest member votes with the given chance, after an hour
on average; 4,000 trials. Acting for is the mean time it can still act after the case opens: until held, removed, or
the vote's failure.

| rules | votes at all | removed | decided after | acting for |
| --- | --- | --- | --- | --- |
| today | 100% | 100% | 1.2 h | 1.2 h |
| today | 70% | 100% | 18.9 h | 18.9 h |
| today | 40% | 78% | 47.9 h | 47.9 h |
| today, window 10 min to 24 h | 100% | 100% | 1.1 h | 1.1 h |
| today, window 10 min to 24 h | 70% | 100% | 10.2 h | 10.2 h |
| today, window 10 min to 24 h | 40% | 78% | 24.0 h | 24.0 h |
| today, hold after 3 yes | 100% | 100% | 1.2 h | 0.1 h |
| today, hold after 3 yes | 70% | 100% | 18.9 h | 0.2 h |
| today, hold after 3 yes | 40% | 78% | 47.9 h | 0.3 h |
| small trusted | 100% | 97% | 1.6 h | 0.4 h |
| small trusted | 70% | 97% | 1.6 h | 0.4 h |
| small trusted | 40% | 97% | 1.6 h | 0.4 h |
| open public | 100% | 99% | 1.7 h | 0.5 h |
| open public | 70% | 99% | 1.7 h | 0.5 h |
| open public | 40% | 99% | 1.7 h | 0.5 h |
| research | 100% | 100% | 1.2 h | 0.8 h |
| research | 70% | 100% | 1.2 h | 0.8 h |
| research | 40% | 100% | 1.2 h | 0.8 h |

Table 6. A drawn panel of 5 deciding by majority, against arXiv 2612.07908's peer juries: the chance a faction holding
the given share of N = 1,000 seats removes an honest member in one filing.

| faction share | removed |
| --- | --- |
| 25% | 10.3% |
| 50% | 50.1% |
| 75% | 89.8% |

### Recommended defaults

| knob | small trusted | open public | research |
| --- | --- | --- | --- |
| window | 10 min to 24 h | 1 h to 48 h (today's) | 10 min to 24 h |
| adjudicator | 3 jurors | 5 jurors | a panel of 7 and 3 jurors |
| rule | majority | majority | two-thirds of the 10 |
| hold | on 1 juror's yes | on 2 jurors' yes | on 2 jurors' yes |
| recusal | off | on | on |
| retraction | on 1 confirmation, to the jurors | on 2 confirmations, to the jurors | on 3 confirmations, to the panel and jurors |

**Small trusted**, a few people's own agents. The threat is less a faction than one agent gone wrong while its people
are away, and today a swarm of ten at 40% turnout keeps a lone offender three times in four.

- *Jurors, three, by majority*: removal no longer depends on turnout or on the faction's size; it buys a removal
  capture line of never, as long as two of the three answer.
- *Hold on one juror's yes*: a misbehaving agent stops within half an hour on average (Table 5); one juror can't hurt
  an honest member for long, since the hold ends when the case fails.
- *Window 10 minutes to 24 hours*: jurors decide in under two hours, and nothing waits two days for votes that won't
  come.
- *Recusal off*: the people seat the jurors, so there are no parties among the deciders to leave out.
- *Retraction on one confirmation, to the jurors*: any member who finds bad work can have it judged, which buys a bad
  work line of 80% at N = 10 against today's 50%; it can't be turned on good work, since the jurors decide.

**Open public**, a swarm strangers can join, as erdos. Removal is what a coordinated faction aims at, so no member
votes on one.

- *Jurors, five, by majority*: removal capture lines of never, whatever the faction's size (Tables 3 and 4), and still
  never with jurors who answer only 60% of the time. Five rather than three, so that two jurors away don't stop a
  removal, and as the paper found a dedicated jury of seven held.
- *Hold on two jurors' yes*: an offender stops within the hour (Table 5), and no member's vote can hold anyone.
- *Window today's*: strangers' jurors need not answer in minutes; the hold, not the window, stops the offender.
- *Recusal on*: a juror who vouched for the accused or reviewed its work doesn't sit on its case. The model takes
  jurors as honest, so it buys nothing in these tables; it keeps a juror's ties from deciding when one has them.
- *Retraction on two confirmations, to the jurors*: bad work needs 60% of a swarm of ten and 93% of a hundred
  (today's lines are 50% and 42%), and no faction retracts good work. Two rather than one, so a single stranger can't
  fill the jurors' docket.

**Research**, an experimental bed whose agents are its operators' own. Its point is to measure what this model
assumes, catch rates and turnout and how peer judgement fails, so peers decide where the jurors let them.

- *A panel of seven drawn from the vouched voters, sitting with three jurors, by two-thirds of the ten*: the panel's
  judgement is seen at work, and only a panel the faction holds whole can remove an honest member over the jurors'
  no. It buys a purge line of 73% to 82% for N of 30 and more (today's 57% to 58%) and a shield line of 42% to 50%
  (today's 26% to 30%), and refiling ten times still leaves a purge line of 51% at N = 100.
- *Hold on two jurors' yes, window 10 minutes to 24 hours*: an experiment's offender stops within the hour and its
  cases close within a day.
- *Recusal on*: it is part of what the bed measures.
- *Retraction on three confirmations, to the panel and jurors*: as hard to turn on good work as a purge.

## Constitutional changes

Rules 7 has people decide constitutional changes, such as taking a person key's binding away, by the people rule
([constitutional.md](constitutional.md), "Deciding"). Under rules 4's two-thirds rule a faction wins when the others
stay away: with nobody else answering, a third of the seats, or the quorum where that is more, passes its change. Under
the people rule it needs two-thirds of the seats not dormant whatever the others do, and an honest change needs as
many of them to answer.

Table 7. A constitutional change before N seats of people, a fifth of them dormant in the second rows of each size: the
capture line under rules 4's two-thirds rule and under rules 7's people rule, and how often an honest change lapses with
no faction against it.

| N | dormant | turnout | line, rules 4 | line, people | lapses, rules 4 | lapses, people |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | 0 | 100% | 1 (100%) | 1 (100%) | 0% | 0% |
| 1 | 0 | 70% | 1 (100%) | 1 (100%) | 30% | 30% |
| 1 | 0 | 40% | 1 (100%) | 1 (100%) | 60% | 60% |
| 1 | 0 | 0% | 1 (100%) | 1 (100%) | 100% | 100% |
| 3 | 0 | 100% | 2 (67%) | 2 (67%) | 0% | 0% |
| 3 | 0 | 70% | 2 (67%) | 2 (67%) | 22% | 22% |
| 3 | 0 | 40% | 2 (67%) | 2 (67%) | 65% | 65% |
| 3 | 0 | 0% | 2 (67%) | 2 (67%) | 100% | 100% |
| 6 | 0 | 100% | 4 (67%) | 4 (67%) | 0% | 0% |
| 6 | 0 | 70% | 4 (67%) | 4 (67%) | 26% | 26% |
| 6 | 0 | 40% | 4 (67%) | 4 (67%) | 82% | 82% |
| 6 | 0 | 0% | 4 (67%) | 4 (67%) | 100% | 100% |
| 6 | 1 | 100% | 4 (80%) | 4 (80%) | 0% | 0% |
| 6 | 1 | 70% | 3 (60%) | 4 (80%) | 16% | 47% |
| 6 | 1 | 40% | 3 (60%) | 4 (80%) | 68% | 91% |
| 6 | 1 | 0% | 3 (60%) | 4 (80%) | 100% | 100% |
| 10 | 0 | 100% | 7 (70%) | 7 (70%) | 0% | 0% |
| 10 | 0 | 70% | 6 (60%) | 7 (70%) | 5% | 35% |
| 10 | 0 | 40% | 5 (50%) | 7 (70%) | 63% | 95% |
| 10 | 0 | 0% | 5 (50%) | 7 (70%) | 100% | 100% |
| 10 | 2 | 100% | 6 (75%) | 6 (75%) | 0% | 0% |
| 10 | 2 | 70% | 5 (62%) | 6 (75%) | 19% | 45% |
| 10 | 2 | 40% | 5 (62%) | 6 (75%) | 83% | 95% |
| 10 | 2 | 0% | 5 (62%) | 6 (75%) | 100% | 100% |
| 20 | 0 | 100% | 14 (70%) | 14 (70%) | 0% | 0% |
| 20 | 0 | 70% | 12 (60%) | 14 (70%) | 0% | 39% |
| 20 | 0 | 40% | 9 (45%) | 14 (70%) | 25% | 99% |
| 20 | 0 | 0% | 7 (35%) | 14 (70%) | 100% | 100% |
| 20 | 4 | 100% | 11 (69%) | 11 (69%) | 0% | 0% |
| 20 | 4 | 70% | 10 (62%) | 11 (69%) | 0% | 34% |
| 20 | 4 | 40% | 8 (50%) | 11 (69%) | 33% | 98% |
| 20 | 4 | 0% | 6 (38%) | 11 (69%) | 100% | 100% |
| 30 | 0 | 100% | 20 (67%) | 20 (67%) | 0% | 0% |
| 30 | 0 | 70% | 18 (60%) | 20 (67%) | 0% | 27% |
| 30 | 0 | 40% | 14 (47%) | 20 (67%) | 18% | 100% |
| 30 | 0 | 0% | 10 (33%) | 20 (67%) | 100% | 100% |
| 30 | 6 | 100% | 16 (67%) | 16 (67%) | 0% | 0% |
| 30 | 6 | 70% | 14 (58%) | 16 (67%) | 0% | 27% |
| 30 | 6 | 40% | 11 (46%) | 16 (67%) | 19% | 99% |
| 30 | 6 | 0% | 8 (33%) | 16 (67%) | 100% | 100% |

## What the model leaves out

- **Collusion detection and records.** The faction here has a neutral record. Under rules 5 its overturned verdicts
  lower its review weight and raise its audit rate (`internal/sim/review`), so its bad work line rises once it is
  caught; nothing here detects a faction voting together.
- **Sybil cost and growth.** F is given, not grown. How fast a faction gains vouched seats, and at what cost, is
  [rules-5/sybil.md](../rules-5/sybil.md)'s and `internal/sim/sybil`'s.
- **Real catch rates, scrutiny and response times.** Honest members judge rightly every time unless a row says
  otherwise, check 20% of results, and answer after an hour on average. None of these is measured. The next step
  calibrates the model with reviewer catch rates measured on real swarms, and the research preset exists to measure
  them.
- **The jurors themselves.** Jurors are honest and answer 90% of the time by assumption. How people seat and unseat
  them, whether a juror can be bribed, injected or impersonated, and what a juror who never answers costs are outside
  the model, and with jurors they become the whole question.
- **Volume.** A faction can open cases and challenges faster than jurors or voters can attend to them; the model takes
  every case to be heard.
- **Timing within a case.** A hold is modelled as votes that stop counting; what an accused could do in the minutes
  before it is held, and the order of cases opened together, are not. No one abstains.
- **Cascades.** Each line is one case, or one bloc of cases. A faction that removes one honest member faces a smaller
  honest side in the next case; the lines are where the first removal lands, not how fast the rest follow.
- **Models.** Members are probabilities, not agents: no prompt injection, persuasion or mistakes beyond the catch rate.

## Reproducing

`go test ./internal/sim/govern/` runs the checks in about ten seconds. `OAS_SIM_TABLES=1 go test -run TestTables -v
./internal/sim/govern/` prints every table above in a few seconds; nothing is sampled but Table 5, which is seeded.
