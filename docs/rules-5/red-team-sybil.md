# Red-teaming votes one person can't multiply (rules 5)

This is what came of attacking [sybil.md](sybil.md)'s vouches and seats, and the rules-4 seats they build on, with the
real state machine: a sybil farm, a ring of insiders, a bribed or deceived voucher, a careless founder, an agent acting
for its person, and the clock. Each attack is a vector in `internal/state/vouch5_redteam_test.go`, run with the other
vouch vectors under the default and the test profile, or an existing vector named below. Four broke the bounds
sybil.md states, and are fixed: a vouch at round 0 was established at once, two agents of one principal could carry
different marks, dormant vouched principals made room for the third, and one deceived vouch by the founder could end
a young swarm's vouching for good. The rest held, three of them with an opening that a follow-up closed: a full third
passing a vote no vouched principal answered, a vouchee leaving before its removal to spare its vouchers, and a sybil
taking the name of someone the voucher knows. "Follow-ups" has them.

The bounds checked are sybil.md's: voter principals nobody vouched for hold at most a third of a vote's seats and none
of the constitutional ones; a principal gives no more than its lifetime budget of vouches; a farm reaches vouched seats
only through vouches from established principals; and an honest member loses no more than the doc says it can.

## In short

| Attack | Result | Fix, or why it holds |
| --- | --- | --- |
| A vouch before the swarm's first tick | **Broke** | `member.vouch` waits for the first tick |
| Turning vouching off and on, and the marks of a principal's agents | **Broke** | an agent takes its principal's mark with vouching off too; `standings` reads it in a fixed order |
| Dormant vouched principals and the third | **Broke** | the third is half the vouched principals seated that aren't dormant |
| A deceived founder and the bond | **Broke** | the founder's principal, whose vouches have no limit, takes no bond |
| A farm split across the custodial and unvouched caps | Held | a custodial principal nobody vouched for is unvouched, and shares the one cap |
| A farm that joins before the strangers | Held, within the third | the earliest joined are seated first, a farm that came first included |
| A vouch ring that compounds | Held | the budget is per principal, for life, summed over every agent it ever had |
| The founder's vouch alone, while fewer than two are established | Held | it applies to whoever is the only established principal, within its budget |
| A farm that votes before vouching is turned on | Held, by design | voters from before are vouched; turning vouching off takes the vouched two-thirds |
| A vouchee removed and rejoined under a new principal | Held | the new principal is unvouched and its old vouchers have no vouches left |
| A vouchee that leaves before it can be removed | Held, with a gap; **closed** | under vouching a member that left can be removed, with its bond |
| Vouches kept through key rotation, delegation or a new agent | Held | the budget counts the principal's agents, not one key |
| A vouched principal lending its mark to agents it adds | Held | one principal, one seat, one count in the exit electorate |
| Clock games other than round 0 | Held | rounds are drand's, checked, and never go back |
| Framing a voucher with a bond | Held, as the doc says | a deceived voucher loses its remaining vouches, and no more |
| Seats in a proposal whose type is reclassified, and re-confirms | Held | a voter grant keeps its seat type through a re-confirm; a re-confirm re-splits its seats |
| Draws that pick unvouched reviewers | Held | candidates are the vouched while any is; the task's creator is out by rules 3's credit rule |
| A farm's late verdict, and the review track's audits | Held | audits and third reviews draw from the same vouched candidates |
| Review records through rotation, delegation or a rejoin | Held | a record is its principal's; a rejoin sheds it with the vouched mark |
| An agent spending its person's vouch | Held, as the bridge's trust model has it | the tool and the command ask the person; the socket is the person's |
| A sybil taking a name the voucher knows | Open; **closed** | the question shows the member's key fingerprint and says ids and descriptions are its own |
| DoS by many vouches or a long `vouchers` list | Held | each entry is O(n log n), and a list holds one vouch per principal at most |
| Undo and the state root | Held | a vouch's changes go through the touch functions, and an undone one leaves the root as it was |
| A full third passing a majority vote its electorate ignores | Open; **closed** | a vote with a third needs a quorum of vouched yes too |

## What broke

### A vouch at round 0 was established at once

`vouched_round` 0 means "vouched from before vouching": the founder at the genesis, and the voters a `policy.set`
turns vouching on for. A principal vouched at round 0 is established as soon as it votes. But a swarm's round is 0
until its first tick, so a vouch sent before that was recorded at round 0 too, and its vouchee was established at
once. In a swarm born on rules 5 with `voting: all`, the founder's vouches for two members let them vouch a third
together, which was established and vouched a fourth with the second, and so on: a chain with no end, each link
established as it was made. The vector's chain vouched all 8 members before the first tick. Under earned voting the
founder's vouchees skipped the 90 days, and were established as soon as they earned a vote. A host ticks within its
interval (30 s by default) of any entry, so the window is short, but nothing in the rules closed it, and a host that
delays its first tick widens it.

The fix: `member.vouch` is refused while the round is 0 ("member.vouch waits for the swarm's first tick"), as the exit
electorate already treats a message from before the first tick as of an unknown round, not round 0. A founder vouches
after the first tick, within a host interval of creating the swarm. Vector: `redteam/no-vouch-before-the-first-tick`.

### Two agents of one principal could carry different marks

Every agent of a principal is meant to carry the same `vouched` and `vouched_round`. An agent that joined an existing
principal took the mark from the agent that signed its claim, but only while vouching was on. So a vouched principal
that added an agent while vouching was off had one agent marked and one not. Two things followed when vouching came
back on:

- If the principal voted, the `policy.set` marked the new agent at round 0, while the first kept the round it was
  vouched at. `standings` took the round of whichever agent Go's map iteration gave it last, so whether the principal
  was established, and how many vouches a vouch needed, depended on map order: of 200 calls on one state, 125 said
  established and 75 not. Two replicas could take and refuse the same `member.vouch`, a fork.
- If it didn't vote yet, the new agent stayed unvouched. Voting through it, the principal was seated as unvouched, and
  others could spend their vouches on a person already vouched.

The fix: an agent joining a principal takes the mark of the agent that signed its claim whether or not vouching is on,
so a principal's agents never differ (nothing else marks part of a principal: a vouch and turning vouching on mark
every agent of a principal none of whose agents is marked). And `standings` takes the least `vouched_round` of a
principal's marked agents, so no map order decides even if they did. Vector:
`redteam/agents-of-a-principal-share-one-mark`.

### Dormant vouched principals made room for the third

The third was half of V, the vouched non-custodial principals seated. But at a vote's `max_round` its N leaves out the
dormant who haven't voted (rules 4's quorum base), so dormant vouched seats held room in the third without voting. With
a share d of the vouched dormant and the third full, the farm holds 1/(3 − 2d) of the votes that count at the close:
half when half the vouched are dormant, and enough to outvote every vouched principal still there beyond that. In the
vector, six vouched principals, four dormant for 14 days, seated three of a farm of five in a `goal.set`. The farm said
yes, the two vouched principals still there said no, and the goal was the farm's, 3 to 2.

The fix: V counts the vouched non-custodial principals seated whose voting agent isn't dormant when the proposal opens,
the same list the proposal records as dormant. The third is then at most half the vouched who can be counted at the
close, and can't outvote them. Vector: `redteam/dormant-vouched-make-no-room-for-the-third`.

### One deceived vouch by the founder could end a swarm's vouching

A bond took the vouches of every principal that vouched for a removed one, the founder's included, whose vouches have
no limit. In a swarm born on rules 5 the founder is the only established principal for its first `established_rounds`,
and a vouch then takes the founder's alone. A stranger who got the founder's vouch and was then removed left the swarm
with no principal that could vouch and none that could become one: the founder had no vouches left, nobody else was
vouched, and a principal vouches only once it is vouched and established. Every newcomer after that stayed in the
third for good, unless the vouched turned vouching off and on, which vouches every current voter, farm voters
included. The same followed when the founder had vouched one other member before the removal: once that member was
established, a vouch took two, and it was the only established principal with vouches left.

The bond on the founder bounded nothing: a founder can vouch anyone, without limit, before or after a mistake. The fix:
the bond skips the founder's principal's agents. Its other vouchers still take it. Vector:
`redteam/the-bond-leaves-the-founders-vouches`.

## What held

**A farm split across the custodial and unvouched caps.** Any joiner may set `custodial`, and rules 4 caps custodial
principals at half the others on their own. Under vouching a custodial principal nobody vouched for is unvouched and
counts against the one cap, and only a vouched custodial principal is capped as custodial. A farm of unvouched and
custodial-unvouched principals got two seats in all beside five vouched (`vouch/custodial-unvouched-share-the-third`).

**Joining early.** The third seats the earliest joined first, so a farm can't jump honest strangers who joined before
it by working faster. The other side of it: a farm that joins first, even idle until its members earn votes, holds the
third ahead of every stranger who joins later, for as long as it votes. That is within the bound, which is the third.

**A vouch ring that compounds.** Two established insiders spent their four vouches on two sybils, which waited
`established_rounds` and vouched two more, and so on: two a period, a straight line
(`redteam/a-ring-grows-in-a-straight-line`). A sybil just vouched can't vouch, an exhausted principal can't, and
neither a key rotation nor a fresh agent it delegates to gives its vouches back: the budget is the principal's, summed
over every agent it ever had, the left ones included (`vouch/vouches-count-by-principal`).

**The founder's vouch alone.** A vouch takes as many vouchers as there are established principals, up to `vouches`.
While the founder is the only one, its vouch alone suffices, and the founder's vouches have no limit. If the founder
leaves and one other principal is established, that principal's vouch alone suffices too, within its budget, and its
vouchees need two vouches once they are established (`redteam/a-lone-established-principal-vouches-within-its-budget`).
That is the rule as sybil.md states it. The count can't be pushed down by a farm, which has no established principals
of its own beyond the vouches it was given. Round 0 was the one way past it (above).

**A farm that votes before vouching is turned on.** Turning vouching on vouches every voter that isn't vouched yet,
from before (`vouch/turned-on-by-policy-set`): the rules can't tell which voters are sybils. Turning it off takes a
`policy.set`, which only the vouched vote on, by two-thirds. While it is off, rules 4 seats everyone, and a farm that
earns votes meanwhile is vouched when it comes back on. Marks, vouches given and bonds survive the toggle: a principal
vouched by vouches keeps its round, so turning vouching off and on doesn't make it established early. A removal while
vouching is off takes no bond.

**A vouchee removed and rejoined.** It rejoins as a new principal, unvouched, with no seat in a removal. Its vouchers
lost their remaining vouches with the removal, and the founder's vouch is one of the two it now needs
(`redteam/a-removed-vouchee-rejoins-with-nothing`).

**A vouchee that leaves before it can be removed.** Only a current member was removable, so a vouchee whose agents all
left took no bond with it, and its vouchers kept the vouches they had left: at most `budget` − 1 per voucher, within
the lifetime bound. A follow-up closed it (below).

**Key rotation, delegation and principal re-binding.** A rotation changes a key, not a member or its principal, and
nothing re-binds an agent to another principal. A rejoin is a new principal, unvouched, with its own budget, and it
vouches only once vouched and established.

**A vouched principal lending its mark.** A principal can add agents that aren't its person's, and they carry its mark,
but they are one principal: one seat in a majority vote and in a removal, one count in the exit electorate, and one
draw candidate (`redteam/a-lent-mark-holds-one-seat`). An agent that isn't the principal's voter earns no credit as a
reviewer.

**Clock games.** Rules 4 ticks carry a drand round and its signature, checked against the beacon, and a tick never goes
back, so `established_rounds` runs at drand's pace. Only a vouched two-thirds `policy.set` changes it. Round 0, before
the first tick, was the exception (above).

**Framing a voucher with a bond.** A person who gets an honest member to vouch for it and then gets itself removed
costs the voucher its remaining vouches, as sybil.md says. A partial vouch counts: the bond takes the vouches of
everyone who vouched for any agent of the removed principal, vouched or not, which is the Bonds section's rule (its
summary says "a vouched principal"; it now says "a principal"). A deceived voucher loses that and no more: its own
mark, and the vouches it gave, stand. The founder is the exception (above). A swarm can still run short of vouchers
when fewer established principals have vouches left than a vouch needs, the founder always having some while it is a
member. That takes the honest established principals spending or losing their budgets, which a farm can't bring
about short of deceiving each of them.

**Seat types and re-confirms.** A voter grant is seated under its own type, with no unvouched seat, and a re-confirm of
one keeps the voter rule, so its seat type. A re-confirm of a lazy grant becomes a majority vote under the same type
it was seated under. A re-confirm seats what is left of its electorate through the same split, the third counted
against the vouched who aren't dormant (`seats`).

**Draws.** A draw's candidates are its vouched candidates while there are any (`vouch/draws-vouched-reviewers`). One
case gives the third a draw although a vouched voter could review: the task's creator isn't a candidate while another
voter could review (rules 3's credit rule: its accept earns the worker nothing), so when the creator and the worker are
the only vouched voters, the draw is the third's (`redteam/a-draw-falls-to-the-third-only-without-a-vouched-candidate`).
That is rules 3's rule, and a swarm with a third vouched voter that isn't dormant doesn't meet it.

**The review track's audits.** Rules 5's review ([review.md](review.md)) weights a draw's candidates by their records
after vouching has picked them, and draws an audit and a third reviewer from the same candidates, so while a vouched
voter can review, every drawn review is a vouched one. A farm member's accept of its peer's work, given once the draw
opened to everyone, is late and always audited: a vouched auditor sent it back, a vouched third decided, the work went
back, and the farm reviewer's record fell (`redteam/a-farms-late-verdict-is-audited-and-decided-by-the-vouched`). A
vouched auditor that lets its windows pass lets the late verdict stand, as review.md says of a slow auditor.

**Review records.** A record is its principal's (review.md, decision 10). A key rotation, an agent added to the
principal and a delegation to it keep the principal's low draw weight (the same vector). Rejoining sheds it: a new
principal starts at a new member's weight. Under vouching that fresh start costs the vouched mark, so the new principal
is no draw candidate while a vouched one is, and under earned votes it costs the vote and the credits too.

**An agent spending its person's vouch.** `swarm_vouch` asks the person whatever the vote policy and sends only their
yes; headless it refuses and tells the agent to bring it to them. `oas vouch` refuses in an agent's session and without
a terminal. The bridge's `POST /vouch` takes any caller on the socket, as `/vote` and `/delegate` do: the socket and the
member's key are the person's, and an agent running as the person can reach both. `cmd/oas/person.go` says as much:
the checks keep an agent from deciding by habit and are no boundary against one that drives a terminal of its own.
The relay forwards entries their authors signed and signs none. sybil.md's "no path lets an agent vouch on its own"
now says which paths. What the person was shown was thin, though: the member's id and the agent's reason (below).

**Many vouches and long lists.** A `member.vouch`, taken or refused, costs O(n log n) in the members, as a proposal
does. A member's `vouchers` grows by one vouch per principal, and only while it isn't vouched: a principal can't vouch
the same member twice, and the founder too vouches each member once.

**Undo and the state root.** `touchMember` saves a copy of `vouchers` before a vouch appends to it, `Clone` copies
through JSON, and an undone vouch that marked every agent of a principal leaves the root, the marks, the list and the
voucher's count as they were (`redteam/undo-a-vouch-that-marks-a-principal`, `vouch/vouch-entry-is-undone`).
`TestPropertyRules5` checks every cached root against one computed afresh over random logs with vouches.

## Follow-ups

**Silence and the third.** The third couldn't outvote the vouched who vote, but rules 4's quorum passes a majority vote
at its close on a quorum of yes and more yes than no, so a full third passed one when every vouched principal that
wasn't dormant stayed silent, in an electorate of 16 vouched or more: the farm set the goal 8 to 0 beside 17 silent
vouched principals. Any third passes a vote its electorate ignores, but a farm is a third that never sleeps. Now a
proposal records its third (`third`), and a vote with one passes only if the vouched seats' yes also meets the quorum
of their own N, at early close and at the close (sybil.md, "Seats"). The farm's 8 to 0 is rejected
(`redteam/a-silent-electorate-doesnt-let-the-third-pass`). The `third/` vectors pin the boundary (beside 17 vouched
seats, six vouched yes fail and seven pass, the whole third for it either way), an early fail the vouched quorum alone
decides, a swarm with seven of twelve vouched dormant (three of the five awake carry it, two don't), an objected lazy
proposal, a delegation inside the third (the new agent's yes counts as the third's), and rules 4 and rules 5 without
vouching, which pass the same 8 of 25 as before and seat no third. A lazy proposal passes unobjected as before: it
takes no votes, and any seat may object, which makes it a vote. A third's yes alone no longer starts the extension a
late quorum gets.

**Leaving before a removal.** Under vouching `member.remove` may name a member that left: it bans the principal, with
the bond and everything else a removal does, and strikes the seats its agents left in open votes, the third included
(`redteam/a-vouchee-that-leaves-is-removed-with-its-bond`, `left-removal/`). A member that left months ago is removed
by the vouched still here; a person who left and joined again keeps the new principal, which nobody vouched for; naming
an agent that left takes the principal's agents still there, as naming one of them would; and rules 4 and rules 5
without vouching still refuse it.

**Taking a known name.** A member chooses its own id and description, and the question `swarm_vouch` put to the person
named the member by its id and the agent's reason alone, so a sybil that joined as `alice` could collect the vouch of
someone who knows Alice. `oas vouch` didn't ask at all. Both now show the bridge's card of the member (`GET
/vouch-card`): its key's fingerprint, its principal and other agents, when it joined, who vouched for it and how many
vouches it needs, all from the log; its harness, model and description, marked as its own words, cut, with control
characters made '?'; a plain warning that ids and descriptions can copy anyone, and that the person should check the
fingerprint with the person they know, outside the swarm, whose `oas status` now shows it; and how many vouches the
person has left. `oas vouch` asks before it sends, and a vouch the rules would refuse is reported before anything is
asked (`TestVouchIsThePersons`, `TestVouchIsAlwaysThePersons`, `TestVouchThroughTheBridge`, which checks bob's card
against bob's own status, and `TestFingerprintPinned`, against Python's hashlib).

## Decided by the owner

- **The founder out of the bond** is built (above), and the owner decided to keep it: the founder's vouches have no
  limit, so a bond on them bounds nothing, and while the founder is the only established principal a bond would end a
  young swarm's vouching for good. The alternative was to keep the bond on the founder and count only established
  principals with vouches left in the number a vouch needs, which weakens every swarm's bound once honest budgets run
  out; reverting the fix alone would bring the stall back. [sybil.md](sybil.md) records it as decision 9.

## Consensus changes

Each applies only on rules 5 with vouching on, or to marks only vouching sets; no rules-1-to-4 vector or golden digest
moves. Four of the existing seat vectors opened their proposals with every member dormant, since `established_rounds`
outlasts `dormancy_rounds` and they posted nothing meanwhile; under the third fix they would seat no unvouched
principal, so their members now post first, as a live swarm's do, and they check what they checked before.

- `member.vouch` is refused while the swarm's round is 0.
- A member joining a principal takes its mark with vouching off, which changes the state root of a rules-5 swarm that
  had vouching on, turned it off, and joined an agent to a vouched principal.
- The unvouched seats of a proposal's electorate are half the vouched non-custodial principals seated that aren't
  dormant, not half of all of them.
- A removal under vouching sets no `vouch_forfeit` on the founder's principal's agents, so the founder vouches after
  a vouchee of its is removed.
- A rules-5 proposal under vouching records its `third`, and a vote with one passes only if the vouched seats' yes
  meets the quorum of their own N too; it also starts the extension only then.
- Under vouching, a `member.remove` naming a member that left is taken.

`standings` reading the least round changes nothing while a principal's agents agree, which the second change makes
always.

## What is left

- A farm in the third still earns credits by reviewing its own sybils' work once a draw opens to everyone, as any voter
  does; voter grants, which only the vouched vote on, are what stop those credits becoming votes.
- The simulation models neither dormancy nor a swarm's first `established_rounds`; the dormancy bound above is
  arithmetic, and the bootstrap stall is a vector.
