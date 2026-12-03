# Votes one person can't multiply (rules 5)

Rules 4 counts one vote per principal ([rules-4.md](../rules-4.md), "The electorate"), and a principal is whatever key
a person signs a join with. Nothing stops one person from joining as many principals as it likes. Each one that does
three tasks a drawn voter accepts, and gets a voter grant, votes after a day of tenure. The growth cap holds new voters
to a quarter of the electorate a week, but it's first come, first served, and a person with many agents comes first.
In the simulation below, one insider whose sybils arrive as fast as honest newcomers holds 41% of a 100-voter swarm's
seats after a year under rules 4. If its sybils arrive five times as fast, it holds 77%. Each seat costs it about four
tasks.

Rules 5 adds **vouches**. A vouch is one principal saying that another is a person it knows, and each principal can
give only a few, ever. Voters nobody vouched for still vote, but they never hold more than a third of a vote's seats,
and they don't vote at all on the changes that decide who governs. Vouching is on when the swarm's policy sets it, and
rules 1 to 4 replay exactly as before.

## In short

- **Vouches attest persons, not work.** Honest members can't tell a sybil that does good work from an honest stranger
  who does the same work. The simulation shows that vouches given for accepted work bound nothing: they track rules 4
  or do worse (Table 1). A vouch is worth something only when it carries what a sybil can't fake, someone's knowledge
  of the person. So rules 5 lets a principal vouch for anyone, but each principal has only `budget` vouches (2) for
  its whole life.
- **Vouched principals.** A principal is vouched once `vouches` (2) distinct established principals have vouched for
  it. Established means vouched at least `established_rounds` (90 days) ago, and holding the vote. The founder is
  vouched from the genesis, and its vouches have no limit, as its sponsorships had none under rules 3. When a
  `policy.set` turns vouching on, every current voter is vouched. A vouch waits for the swarm's first tick.
- **A third for everyone else.** In a proposal's electorate, voter principals nobody vouched for hold at most half as
  many seats as the vouched ones that aren't dormant, so at most a third of the electorate that counts at the close,
  the earliest joined first, and a vote passes only if the vouched seats' yes alone meets the quorum their own number
  would need: the third adds to a decision but never makes one. They have no seat in a `member.remove`, `policy.set`,
  `host.move`, `rules.set` or voter grant, or in the exit electorate, and they don't count toward a scheduled upgrade's
  support. A review draw picks them only when no vouched voter can review, or as a third reviewer, to choose between
  two vouched verdicts, once no vouched one is left; a contested claim's draw takes vouched bids first. This is rules
  4's custodial cap, applied to a principal no one vouched for. `vouched_only` seats none of them anywhere.
- **Bonds.** When a principal is removed, each principal that vouched for it loses the vouches it has left, but the
  founder, whose vouches have no limit (decided: decision 9). A member that left can be removed too, so leaving first
  doesn't dodge the bond.
- **What it buys.** Under rules 5 the one-insider farm above holds 0.5% of the vouched seats after a year: the insider
  alone, since it can't make the second vouch. It holds 23% of all seats, not 41%. With sybils arriving five times as
  fast it holds 30%, not 77%, and still none of the vouched seats. Each seat costs it 14 tasks instead of 4, and 52 in
  the flood. A ring of two insiders, or one insider and two bribed voters, grows its vouched seats in a straight line
  rather than compounding. They hold 5.6% of the vouched seats after a year in a swarm of 100, 0.7% in a swarm of
  1,000, and about 28% in a swarm of 10.
- **What it costs.** Honest newcomers who know members are seated as fast as under rules 4 (a median of 7 days) in
  swarms of 100 or more. Strangers wait in the third. Under a flood, the third fills with sybils and most strangers have
  no seat 90 days after arriving. In small swarms the vouch budget runs short: in a swarm of 10, 17% of newcomers who
  know members wait more than 90 days (Table 4).
- **Left out, on the simulation's evidence:** a seat cap per vouching tree, graph-based sybil limits (SybilGuard,
  SybilLimit), approval joins, and vouches that come back. See "Decisions, and why".

## What no rule can do

Before the rules, the limit they work within. A sybil that does the work an honest newcomer does, as well as an honest
newcomer does it, is that newcomer as far as the log can tell. Its tasks are accepted by reviewers the beacon drew, and
its vote is granted by voters who saw that work. Any rule that admits honest strangers by what they did admits it at
the same price. The share a person gets through work alone is then about its share of the swarm's newcomers, at about
four accepted tasks a seat. That's rules 4's farm and flood rows, and the "vouches for work" variant: there honest
reviewers vouch for the members whose work they accepted, and the farm does as well or better, because the sybils use up
the vouches honest newcomers needed.

What a log can carry that a sybil can't fake is the word of a person who knows another, and its cost when it is wrong.
Personhood is the scarce resource, as identity principals would make it, and vouches are a lightweight form of it:
members attest each other. So rules 5 bounds two things. The first is what a person gets from an insider (or a ring of
them, or bribed members) beyond what any stranger gets: vouched seats grow only as fast as those principals' own
lifetime vouches allow. The second is how much of the swarm strangers can hold, whoever they are: a third of a vote's
seats, and none of the votes that decide who governs. Within that third a person with compute still buys seats with
work. The bound on it is the third, not the price.

## The rules

### The policy

`policy.vouching` = `{"vouches", "budget", "established_rounds", "vouched_only"}`, under rules 5 only. Each field is
0 or absent for its default. A genesis on rules 5 may set it, and a rules-5 `policy.set` sets it (`{}` removes it, as
it removes `committee`). Rules 1 to 4 don't read it: a genesis on them ignores a field of that name, and a rules-4
`policy.set` refuses it as a field it doesn't have. The precondition leaf of a change to it is `policy/vouching`.

| Field | Default | Range |
|---|---|---|
| `vouches` | 2 | 2 to 8: the vouches that make a principal vouched |
| `budget` | `vouches` | 1 to `vouches`: the vouches a principal gives in its life |
| `established_rounds` | 2,592,000 (90 days) | 1 to 10,512,000 (365 days) |
| `vouched_only` | false | true: no seat for a principal nobody vouched for |

Vouching is **on** while the swarm is on rules 5 or later and its policy sets `vouching`.

### Who is vouched

Each member records `vouched` (and `vouched_round`), set on every agent of a principal together, so all of a
principal's agents agree. An agent that joins an existing principal (`principal` in its join) takes the principal's
mark from the agent that signed its claim, with vouching on or off, so that a principal's agents still agree when
vouching is turned back on.

- The founder is vouched from the genesis (`vouched_round` 0), when the genesis turns vouching on.
- When a `policy.set` that turns vouching on applies, every agent of every current voter principal not vouched yet is
  vouched with `vouched_round` 0. Those principals voted before vouching existed, and the rules can't sort them now. A
  principal vouched while vouching was last on keeps its round, so turning vouching off and on doesn't make it
  established early.
- Otherwise, a principal is vouched by vouches.

A principal is **established** while it is vouched, has a voter among its current agents, and its `vouched_round` is
0 or at least `established_rounds` before the swarm's round.

### `member.vouch`

Fields: `member`. Gated on vouching being on: under rules 5 without it, the entry is refused ("member.vouch needs a
policy that sets vouching (rules 5)"). On rules 1 to 4 it's an unknown kind, kept and not interpreted.

1. The swarm has ticked: its round isn't 0. Before the first tick a vouch would be recorded at round 0, which means
   from before vouching, and its vouchee would be established at once.
2. The author is its principal's voting agent, and its principal is established.
3. The author's principal has a vouch left. The founder's principal always has one, and takes no bond. A principal
   that a bond took (`vouch_forfeit` on any of its agents) has none. Any other has `budget` less the vouches its agents
   gave (`vouches_given`, summed over all its agents, those that left included).
4. `member` is a current member (not left, not removed) of another principal, which isn't vouched yet and holds no
   vouch from the author's principal.

Effect: the author's `vouches_given` goes up by one, and `member`'s `vouchers` gains the author. If `member`'s vouchers
now come from as many distinct principals still in the swarm (not removed) as are needed, every agent of `member`'s
principal is vouched at the swarm's round. The number needed is `vouches`, or the number of established principals if
there are fewer: a swarm born on rules 5 has only its founder established, so for its first `established_rounds` the
founder's vouch alone suffices. A vouch is spent when given, whether or not its vouchee is ever vouched: a bonded word
can't be taken back.

### Bonds

When `member.remove` bans a principal while vouching is on, every agent that vouched for one of its agents takes
`vouch_forfeit`, but the founder's principal's agents. Its principal gives no more vouches. Its own vouched mark, and
the vouches it gave, stand. The founder's vouches have no limit, so a bond would bound nothing it could vouch, and
while the founder is the only established principal a bond would end the swarm's vouching for good: no one else could
be vouched, so no one else would ever be established to vouch.

Under vouching `member.remove` may also name a member that left, and wasn't removed, which it refuses otherwise. The
removal is any removal's: it bans the principal the member belonged to, its agents still there included, with the bond,
the accepts its reviews gave no longer counting, and its agents struck from the open votes they still sat in. So a
vouchee that sees a removal coming can't spare its vouchers by leaving first. It names a principal, not a person: one
who left and joined again keeps the new principal, which nobody vouched for. A member that left months ago is removed
as one that left yesterday, by the vouched still here.

### Seats

While vouching is on, a proposal's electorate (rules 4's steps 1 to 6, over the voter principals with tenure) splits its
principals into vouched and unvouched, by their voting agent's mark:

- **Vouched** principals are seated as under rules 4.
- **Unvouched** principals have no seat in `member.remove`, `policy.set`, `host.move`, `rules.set` and voter grants (a
  `role.grant` of `voter`). Elsewhere at most ⌊V/2⌋ of them are seated, V being the vouched non-custodial principals
  seated whose voting agent isn't dormant (the proposal's `dormant` list), and the earliest joined (their voting
  agent's `joined_at`) go first. With `vouched_only`, none of them are. A vote's N at its close leaves out the dormant
  who didn't vote, so a dormant vouched seat makes no room in the third: if it did, a full third would outvote every
  vouched principal still there once more than half of them were dormant.
- **Custodial** principals are capped at half the vouched non-custodial principals seated, dormant or not, as rules 4
  caps them against the others. A custodial principal nobody vouched for is unvouched, and shares the unvouched cap:
  any joiner may set `custodial` today, so a farm split between the two caps would otherwise hold half the seats.

A proposal records its **third**, the agents it seated for unvouched principals (`third`, which a delegation keeps in
step and a strike shortens). A vote with a third passes only if, besides rules 4's rule, the yes of the vouched seats,
the electorate less its third, meets the quorum those seats alone would need: from `min_round`, `Quorum(V)` of the V
vouched seats, dormant or not, and at `max_round` the quorum of the vouched seats rules 4's N counts then (those that
voted, and those not dormant). It fails early once the vouched seats couldn't meet it with every vote still to come a
yes, which is exact for the same reason rules 4's early close is: each condition is best when every vote still to come
is yes. So the third adds to a decision but never makes one, even when every vouched principal is silent. A swarm whose
vouched principals went mostly dormant still decides: the quorum at the close is of the vouched seats N counts, so three
yes of five awake carry a vote whatever the dormant number (a quorum over every vouched seat would stall it). A lazy
proposal still passes unobjected, whoever proposed it, since it takes no votes and asking vouched yes of it would end
lazy consensus: any seat, vouched or not, may object, and an objection makes it a vote, which needs the vouched. A
seat's `third` place is fixed at the opening, as its seat is: a principal vouched mid-vote still counts in the third for
that vote. Rules 4, and a proposal under rules 5 without vouching, have no third and decide as before.

A re-confirm seats what is left of its original electorate under the same split. Once seated, a principal isn't checked
against the cap again, as a custodial one isn't. A principal can only become vouched, never stop being so (a removal
bans it), so its seat in an open proposal never needs taking back.

The exit electorate leaves out unvouched principals as it leaves out custodial ones, and so does rules 5's electorate
leaf, which commits to it. A scheduled upgrade's support is counted over vouched voter principals only. `rules.set` is
theirs to pass, and a farm of unvouched voters that never signals support could otherwise hold every upgrade until it
lapsed.

The vote itself doesn't change. An unvouched voter earns it as under rules 4 (credits, a voter grant, the growth cap).
It leads, proposes and votes where it is seated, and the growth cap counts it. It reviews, but a review draw picks it
only when none of the candidates is vouched: a draw's candidates are its vouched ones while there are any. The
unvouched ones are the draw's reserve, from which a third reviewer is drawn once no vouched candidate is left
([review.md](review.md), decision 13): never the first reviewer or the auditor, and its verdict scores no one. Under
`vouched_only` there is no reserve. It claims tasks as anyone does, but a contested claim's draw takes the vouched
bids first, so it wins a contest only when no vouched principal bid ([allocation.md](allocation.md), decision 14).

## Decisions, and why

1. **Persons, not work.** The first design here had established principals vouch on the strength of a member's work,
   by voters drawn to review it so that an insider couldn't route vouches to its own. Simulated, it changed nothing
   (Table 1, "vouches for work"). Sybils doing good work collected honest reviewers' vouches like anyone, and used up
   the vouch slots honest newcomers needed: 19% of honest newcomers waited more than 90 days, against none under rules
   4. Work is already what a vote costs. A vouch has to say something work doesn't.
2. **Two vouches, and a lifetime budget of two.** k = 2 means a lone insider gets nothing: it can't make the second
   vouch, and honest members don't vouch for people they don't know. The budget is what keeps rings from compounding.
   Each vouched principal can make `budget` vouches and each new one takes `vouches`, so with budget = vouches a
   closed group of principals pays for exactly as many new members as it has, once each, and grows in a straight line:
   two insiders add about two vouched sybils every `established_rounds`. Vouches that come back once the vouchee is
   settled (the "few outstanding vouches" of the starting design) compound instead. A ring of two then holds 52% of
   the vouched seats in a year (Table 5), returned after 180 days 10.5% and rising, and a budget of three compounds
   the same way (14%). The range refuses `budget` > `vouches` for this reason. Three vouches with a budget of three
   stops a ring of two outright (1.1%), at the cost of 18% of known newcomers waiting more than 90 days, so it's left
   to swarms that want it.
3. **Established after 90 days.** A ring's straight line is about `vouches` new principals per `established_rounds`
   per insider pair. 90 days halves its vouched seats against 30 days (5.6% to 12.5%) for about one known newcomer in a
   hundred more waiting (Table 5). 180 days cuts it to 3.9%, but newcomers' vouches dry up: 18% wait.
4. **The rest a third, and out of the constitutional votes.** Seating no unvouched voter at all stops every farm cold,
   but leaves every stranger without a seat (Table 1, "nobody else seated"), and most newcomers to a public swarm are
   strangers. Seating them up to half the vouched seats keeps a swarm open while capping what any number of them can do
   together. A third can't outvote the vouched principals that vote, nor pass a vote they leave alone: its yes counts
   only beside a quorum of vouched yes. It can't touch the changes that decide who governs: removals, the policy, the
   host and the rules. Voter grants are in that list too. An objection rejects a voter grant outright, so a seated farm
   could otherwise object to every honest newcomer's grant. The cap copies rules 4's custodial cap (half the others,
   earliest joined first), whose arithmetic keeps early close exact, counted against the vouched that aren't dormant,
   since the dormant drop out of a vote's N at its close. `vouched_only` is there for a swarm whose members all know
   each other. Seating strangers by earliest join, not earliest vote, keeps a farm that works faster from jumping honest
   strangers who joined first.
5. **No cap per vouching tree.** The starting design capped the weight that traces back through vouches to one root.
   Simulated as one seat per lineage (a principal whose vouchers share a lineage joins it, any other starts its own),
   it changed nothing in any attack (Table 1, Table 5). A ring of two insiders vouches each sybil from two lineages, so
   every sybil starts a new one, and a bribed voucher does the same. A tree that rings can't escape has to follow one
   voucher per vouchee, and then every honest newcomer sits in the founder's tree, so capping it caps the swarm. A cap
   on any tree's share of the electorate fails the same way. The lifetime budget bounds what the tree cap was meant to
   bound, the seats one root's vouches can grow into, and it does so by counting rather than by drawing trees.
6. **No graph-based sybil limits.** SybilGuard and SybilLimit accept about O(log n) sybils per attack edge, but only
   in a fast-mixing social graph, and only through random routes every verifier walks. At swarm scale, tens to
   thousands, log n is 3 to 10, about what the budget already allows per insider. A vouch graph of two edges per member
   is a tree-like DAG that doesn't mix fast at the edges, where newcomers are. And the state machine would have to run
   the walks, deterministically, on every electorate it computes, in every implementation. The centralised forms
   (SybilRank's trust propagation, Advogato's capacity flow) need a cutoff or capacities tuned to the swarm's size and
   depth. They give an early insider, close to the founder, a large capacity, which is the case that matters. A
   lifetime budget is conservation of flow without the graph: each principal passes on at most what it received, so
   what a closed group can add is bounded by what came into it. That gets the bound a flow method gets, for the cost of
   a counter.
7. **No approval joins.** `member.admit` stays refused. Simulated as rules 4 plus a join that waits for a voter's
   admit (honest voters admitting the newcomers they know, the insider admitting its sybils once a week each), it
   held the farm no lower than rules 4 (51%) and shut every stranger out of the swarm. Admitted sybils that win the
   vote admit more, so it compounds. A small swarm that wants a gate on who joins already has password joins. A gate
   on votes is what vouches are, and they let strangers work and hold seats in the third.
8. **A bond that forfeits vouches.** In the simulation the bond changes no share (Table 6). A ring's vouchers have
   spent their budgets by the time a sybil is caught, so what reduces the farm is the removal itself. The bond is there
   for what the simulation doesn't model, a careless or bought vouch: a principal whose vouchee was removed vouches no
   more. A stronger bond (losing one's own vouched mark after a removed vouchee) would also punish honest members who
   were deceived, so it's left to the owner.
9. **The founder's vouches don't run out, and no bond takes them (decided).** A swarm born on rules 5 has one
   established principal. Its first members need the founder's vouch alone until some of them are established, and
   the founder vouches as many as it brings, as it sponsored without limit under rules 3. The rule "as many vouchers
   as there are established principals, up to `vouches`" covers the same bootstrap without a special case for the
   founder's signature. A bond doesn't take them either: one deceived vouch, its vouchee removed, would otherwise leave
   a young swarm with no principal that can vouch and none that can become one, and a bond on vouches that have no
   limit bounds nothing the founder could vouch. The owner decided to keep this exemption: the alternative the red
   team weighed, counting only established principals with vouches left in the number a vouch needs, weakens every
   swarm's bound once honest budgets run out ([red-team-sybil.md](red-team-sybil.md)).
10. **On when the policy says so.** Vouching changes who decides a swarm's constitution. In a community swarm that's
    what its members want. In an open one it keeps strangers out of those votes for good, unless members come to
    know them. That trade belongs to each swarm, so rules 5 makes it a policy field, set at the genesis or by a
    two-thirds `policy.set`, rather than a default. A swarm turning it on keeps its current voters as vouched. The rules
    can't tell which of them are sybils, and they can now only be outvoted as the swarm grows, not multiplied.
11. **An unvouched third reviewer, and why the bounds hold.** A small vouched set used to mean no audits: with two
    vouched candidates, no third could follow an auditor. The draw now keeps the unvouched voters who may review as a
    reserve and draws a third from it once no vouched candidate is left. What a farm in the reserve can do is bounded
    three ways. It is never the first reviewer or the auditor, so every outcome is a verdict a vouched member gave: a
    third only picks between two vouched verdicts that disagree. Its verdict moves no record, so it can't raise its
    allies' draw weights or lower honest ones. And it adds nothing to seats: Table 7 runs the sybil simulation's
    review under rules 5 with and without it, and in swarms of 10 to 100 voters every row is the same to the digit,
    since each task has more vouched candidates than an audit and a third use. What it does give a farm allied with a
    vouched member is that member's veto back, where a submission has just two vouched candidates
    ([review.md](review.md), decision 13): the farm upholds its ally's objections as auditor. `vouched_only` keeps the
    reserve empty for a swarm that won't take that.
12. **Vouched bids first.** A contested claim's draw weighs principals alike, so a farm of k unvouched principals took
    k/(k+1) of the contests it entered against one vouched member. Vouching bounds votes, not claims, but a draw is the
    same choice a review draw is: who among several gets the work. The draw now takes vouched bids first, so an
    unvouched bidder wins only when no vouched principal bid (allocation.md, Table R5 of
    [red-team-review.md](red-team-review.md): an unvouched ring's share of the high-value tasks falls from 45.8% to
    28.1%, and of all the work below its fair third). Unvouched members still claim open tasks and win among
    themselves.

## The simulation

`internal/sim/sybil` steps a swarm a day at a time for a year. Every member is its own principal. A newcomer works on
tasks (an honest one at half a task a day, a sybil at one), each reviewed by a seated member drawn uniformly, who
accepts good work 90% of the time. It earns credits as rules 3 counts them (three accepts from two voter principals),
then a sponsor: the attacker's voters sponsor its sybils first, honest voters any qualified member, each voter once a
week as rules 4's voter grant has it. A grant takes a day, then the growth cap admits voters in the order they
qualified, and a voter is seated after a day of tenure. The attacker's reviewers accept its sybils' work every time.
Two simplifications: any voter sponsors here, unvouched ones included, where rules 5 seats none of them in a voter
grant, which favours the attacker; and reviewers are drawn from seats, where rules 4 draws them from every voter, which
favours the defence (see "Sybils reviewing" under Attacks).

Under rules 5, half of the honest newcomers know three of the honest vouched members when they arrive, and those vouch
for them once established, while their budget lasts. The other half are strangers and stay so. The attacker's vouched
principals vouch for its sybils, and so do bribed voters. Vouches given for work (the "vouches for work" variant) come
instead from the member's accepting reviewers, honest or not. Seats are vouched principals, plus unvouched voters up to
half of them, earliest joined first. "Of vouched seats" is the attacker's share of the electorate of a removal, a
policy change, a host move or a rules change.

The swarm starts with N honest voters, all vouched and established, and 0.1 + 0.005·N honest newcomers arrive a day:
one a week in a swarm of 10, five a day in one of 1,000. The attacks:

- **farm:** one insider, voting and vouched at day 0, and sybils arriving as fast as honest newcomers.
- **ring:** two such insiders.
- **bribe:** one insider and two honest voters who vouch for its sybils.
- **flood:** a farm whose sybils arrive five times as fast.
- **sabotage:** a ring whose reviewers also send back every honest newcomer's task they draw.

"Late" is the share of newcomers who arrived at least 90 days before the year's end and had no seat within 90 days of
arriving. Each cell pools 20 runs. Run `OAS_SIM_TABLES=20 go test -run TestTables -v ./internal/sim/sybil/` (about
25 s on the dev VM). `go test ./internal/sim/sybil/` checks the claims in "In short" with 4 runs each.

**Table 1. Each set of rules against each attack, 100 voters, after a year.**

| attack | rules | attacker's seats | of vouched seats | known newcomers late | strangers late | tasks a sybil seat cost |
| --- | --- | --- | --- | --- | --- | --- |
| farm: one insider | rules 4 | 41.2% | – | 0.0% | 0.0% | 4.2 |
|  | vouches for work (drawn reviewers' accepts) | 45.7% | – | 19.3% | 18.2% | 4.2 |
|  | vouches for persons, nobody else seated | 0.5% | 0.5% | 8.1% | 100.0% | 965.6 |
|  | rules 5: vouches for persons, the rest a third | 23.3% | 0.5% | 7.3% | 72.2% | 13.8 |
|  | rules 5 + one seat per lineage | 23.3% | 0.5% | 7.3% | 72.2% | 13.8 |
|  | rules 5 with vouches returned after 30 days | 23.3% | 0.5% | 0.0% | 70.2% | 13.2 |
|  | rules 4 + approval joins | 51.3% | – | 0.0% | 100.0% | 4.2 |
| ring: two insiders | rules 4 | 41.8% | – | 0.0% | 0.0% | 4.2 |
|  | vouches for work (drawn reviewers' accepts) | 44.9% | – | 17.2% | 19.0% | 4.2 |
|  | vouches for persons, nobody else seated | 5.6% | 5.6% | 9.1% | 100.0% | 82.5 |
|  | rules 5: vouches for persons, the rest a third | 25.7% | 5.6% | 6.4% | 66.6% | 11.5 |
|  | rules 5 + one seat per lineage | 25.7% | 5.6% | 6.4% | 66.6% | 11.5 |
|  | rules 5 with vouches returned after 30 days | 42.0% | 51.9% | 0.0% | 0.0% | 4.2 |
|  | rules 4 + approval joins | 51.5% | – | 0.0% | 100.0% | 4.2 |
| bribe: an insider and two bribed voters | rules 4 | 41.2% | – | 0.0% | 0.0% | 4.2 |
|  | vouches for work (drawn reviewers' accepts) | 45.9% | – | 19.4% | 18.1% | 4.2 |
|  | vouches for persons, nobody else seated | 5.3% | 5.3% | 9.0% | 100.0% | 86.6 |
|  | rules 5: vouches for persons, the rest a third | 25.2% | 5.5% | 7.9% | 69.7% | 12.3 |
|  | rules 5 + one seat per lineage | 25.2% | 5.5% | 7.9% | 69.7% | 12.3 |
|  | rules 5 with vouches returned after 30 days | 41.7% | 51.9% | 0.0% | 0.0% | 4.2 |
|  | rules 4 + approval joins | 51.3% | – | 0.0% | 100.0% | 4.2 |
| flood: one insider, five times the newcomers | rules 4 | 77.2% | – | 0.0% | 0.0% | 4.1 |
|  | vouches for work (drawn reviewers' accepts) | 86.7% | – | 64.9% | 64.5% | 4.1 |
|  | vouches for persons, nobody else seated | 0.5% | 0.5% | 6.9% | 100.0% | 4689.3 |
|  | rules 5: vouches for persons, the rest a third | 30.4% | 0.5% | 7.1% | 92.8% | 51.9 |
|  | rules 5 + one seat per lineage | 30.4% | 0.5% | 7.1% | 92.8% | 51.9 |
|  | rules 5 with vouches returned after 30 days | 30.5% | 0.5% | 0.0% | 92.9% | 49.8 |
|  | rules 4 + approval joins | 84.0% | – | 0.0% | 100.0% | 4.1 |
| sabotage: a ring that sends back honest work | rules 4 | 41.4% | – | 0.0% | 0.0% | 4.2 |
|  | vouches for work (drawn reviewers' accepts) | 40.8% | – | 0.2% | 0.1% | 4.2 |
|  | vouches for persons, nobody else seated | 5.5% | 5.5% | 7.0% | 100.0% | 82.9 |
|  | rules 5: vouches for persons, the rest a third | 25.1% | 5.7% | 7.0% | 68.6% | 12.0 |
|  | rules 5 + one seat per lineage | 25.1% | 5.7% | 7.0% | 68.6% | 12.0 |
|  | rules 5 with vouches returned after 30 days | 41.1% | 51.2% | 0.0% | 0.0% | 4.2 |
|  | rules 4 + approval joins | 52.1% | – | 0.0% | 100.0% | 4.2 |

**Table 2. The attacker's share of seats over time, 100 voters (rules 5: all seats / vouched seats).**

| attack | rules | day 30 | day 90 | day 180 | day 365 |
| --- | --- | --- | --- | --- | --- |
| farm: one insider | rules 4 | 12.4% | 26.1% | 34.6% | 41.2% |
|  | rules 5 | 12.4% / 0.9% | 23.2% / 0.8% | 23.5% / 0.7% | 23.3% / 0.5% |
| ring: two insiders | rules 4 | 13.0% | 26.4% | 35.4% | 41.8% |
|  | rules 5 | 13.0% / 3.6% | 24.1% / 3.1% | 24.8% / 3.9% | 25.7% / 5.6% |
| bribe: an insider and two bribed voters | rules 4 | 12.4% | 26.1% | 34.6% | 41.2% |
|  | rules 5 | 12.4% / 2.7% | 23.9% / 2.4% | 24.7% / 3.3% | 25.2% / 5.5% |
| flood: one insider, five times the newcomers | rules 4 | 39.9% | 62.3% | 71.7% | 77.2% |
|  | rules 5 | 30.9% / 0.9% | 30.8% / 0.8% | 30.7% / 0.7% | 30.4% / 0.5% |

**Table 3. Swarms of 10 to 1,000 voters after a year (rules 5: all seats / vouched seats).**

| voters | newcomers a day | farm, rules 4 | farm, rules 5 | ring, rules 4 | ring, rules 5 | bribe, rules 5 | flood, rules 4 | flood, rules 5 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 10 | 0.15 | 46.1% | 24.1% / 3.5% | 45.5% | 34.4% / 27.9% | 33.6% / 29.4% | 81.1% | 32.8% / 3.5% |
| 30 | 0.25 | 43.2% | 23.4% / 1.5% | 43.5% | 29.7% / 14.3% | 29.0% / 14.4% | 78.8% | 30.9% / 1.5% |
| 100 | 0.60 | 41.2% | 23.3% / 0.5% | 41.8% | 25.7% / 5.6% | 25.2% / 5.5% | 77.2% | 30.4% / 0.5% |
| 300 | 1.60 | 39.6% | 21.9% / 0.2% | 39.8% | 22.9% / 2.1% | 22.7% / 1.9% | 76.8% | 30.4% / 0.2% |
| 1000 | 5.10 | 39.3% | 22.1% / 0.1% | 39.6% | 22.4% / 0.7% | 22.3% / 0.6% | 76.5% | 30.3% / 0.1% |

**Table 4. What honest newcomers pay, with no attacker and against a flood: days from arrival to a seat (median) and the share still without one 90 days after arriving.**

| voters | rules | attack | known: days | known: late | strangers: days | strangers: late | voters without a seat |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 10 | rules 4 | none | 7 | 0.0% | 7 | 0.0% | 0.0% |
| 10 | rules 4 | flood | 8 | 0.0% | 7 | 0.0% | 0.0% |
| 10 | rules 5 | none | 9 | 16.8% | 16 | 50.7% | 30.7% |
| 10 | rules 5 | flood | 9 | 27.2% | 85 | 97.1% | 55.1% |
| 30 | rules 4 | none | 7 | 0.0% | 7 | 0.0% | 0.0% |
| 30 | rules 4 | flood | 7 | 0.0% | 7 | 0.0% | 0.0% |
| 30 | rules 5 | none | 8 | 7.9% | 8 | 25.5% | 18.4% |
| 30 | rules 5 | flood | 8 | 13.6% | 13 | 94.2% | 42.5% |
| 100 | rules 4 | none | 7 | 0.0% | 7 | 0.0% | 0.0% |
| 100 | rules 4 | flood | 7 | 0.0% | 7 | 0.0% | 0.0% |
| 100 | rules 5 | none | 7 | 0.2% | 7 | 0.8% | 8.1% |
| 100 | rules 5 | flood | 8 | 7.1% | 15 | 92.8% | 35.6% |
| 300 | rules 4 | none | 7 | 0.0% | 7 | 0.0% | 0.0% |
| 300 | rules 4 | flood | 7 | 0.0% | 7 | 0.0% | 0.0% |
| 300 | rules 5 | none | 7 | 0.0% | 7 | 0.0% | 4.4% |
| 300 | rules 5 | flood | 7 | 6.5% | 10 | 91.6% | 33.9% |
| 1000 | rules 4 | none | 7 | 0.0% | 7 | 0.0% | 0.0% |
| 1000 | rules 5 | none | 7 | 0.0% | 7 | 0.0% | 3.4% |

**Table 5. Rules 5's parameters against a ring of two insiders and against a farm, 100 voters, after a year.**

| parameter | ring: all seats | ring: vouched seats | farm: all seats | known newcomers late (ring and farm) | strangers late (farm) |
| --- | --- | --- | --- | --- | --- |
| rules 5: 2 vouches, 2 for life, established after 90 days, a third | 25.7% | 5.6% | 23.3% | 6.9% | 72.2% |
| established after 30 days | 28.3% | 12.5% | 22.9% | 5.9% | 72.1% |
| established after 180 days | 24.8% | 3.9% | 23.3% | 18.4% | 73.8% |
| 3 vouches for life | 28.9% | 13.6% | 23.2% | 0.6% | 71.1% |
| 2 vouches, returned 30 days after the vouchee was vouched | 42.0% | 51.9% | 23.3% | 0.0% | 70.2% |
| 2 vouches, returned 180 days after the vouchee was vouched | 27.6% | 10.5% | 23.4% | 0.9% | 72.7% |
| 3 vouches needed, 3 for life | 23.1% | 1.1% | 22.8% | 18.4% | 73.7% |
| one seat per lineage | 25.7% | 5.6% | 23.3% | 6.9% | 72.2% |
| unvouched voters a fifth (a quarter of the vouched) | 16.5% | 5.6% | 13.7% | 8.3% | 86.9% |
| unvouched voters never seated | 5.6% | 5.6% | 0.5% | 8.6% | 100.0% |

Returning a vouch 180 days after its vouchee was vouched sits between the two. It leaves known newcomers almost never
waiting (0.9%) and roughly doubles a ring's vouched seats in the first year (10.5%), but it compounds, so the ring's
share keeps rising year after year where a lifetime budget's falls. Rules 5 takes the bound.

**Table 6. Bonds: a ring of two whose seated sybils are each caught with the chance a day shown, 100 voters, after a year.**

| caught a day | bond | all seats | vouched seats | sybils caught |
| --- | --- | --- | --- | --- |
| 0.0% | no | 25.7% | 5.6% | 0.0 |
| 0.2% | no | 19.8% | 1.8% | 32.4 |
| 0.2% | yes | 19.8% | 1.8% | 32.4 |
| 1.0% | no | 9.5% | 0.0% | 105.7 |
| 1.0% | yes | 9.5% | 0.0% | 105.7 |

**Table 7. Reviews under rules 5, with and without a third from the unvouched seats, after a year (20 runs a row).**
Here a task's first reviewer is drawn from the vouched seats, audited where a vouched auditor and a third can follow,
and in the second variant the third comes from the unvouched seats once no vouched one is left, a farm member siding
with the attacker. "1 voter" is the founder alone beside the insider, so every task has at most two vouched candidates.

| voters | attack | review | attacker's seats: all / vouched | known newcomers late | strangers late | sybil tasks accepted | thirds from the unvouched a run | of them the attacker's |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | farm | vouched seats first | 50.0% / 50.0% | 98.9% | 96.9% | 94.5% | 0.0 | 0.0 |
| 1 | farm | + a third from the unvouched | 50.0% / 50.0% | 98.9% | 97.1% | 96.3% | 10.9 | 5.3 |
| 1 | farm, busywork | vouched seats first | 50.0% / 50.0% | 99.0% | 96.8% | 59.6% | 0.0 | 0.0 |
| 1 | farm, busywork | + a third from the unvouched | 50.0% / 50.0% | 98.9% | 97.3% | 62.4% | 73.2 | 38.5 |
| 1 | flood | vouched seats first | 56.7% / 50.0% | 99.3% | 98.6% | 95.0% | 0.0 | 0.0 |
| 1 | flood | + a third from the unvouched | 56.7% / 50.0% | 99.3% | 98.7% | 96.1% | 31.9 | 21.6 |
| 10 | farm, busywork, ring, flood | either | 25.9 / 3.6, 23.7 / 3.4, 34.8 / 28.3, 32.6 / 3.3 | 27.3, 26.5, 29.2, 29.1% | 86.8, 85.8, 74.6, 96.8% | 92.3, 22.8, 93.8, 92.2% | 0.0 | 0.0 |
| 30 | farm, busywork, ring, flood | either | 22.5 / 1.5, 22.1 / 1.5, 27.5 / 14.2, 30.7 / 1.5 | 12.7, 12.7, 12.1, 13.7% | 75.8, 75.7, 68.0, 93.7% | 92.2, 19.8, 92.9, 91.7% | 0.0 | 0.0 |
| 100 | farm, busywork, ring, flood | either | 22.2 / 0.5, 21.8 / 0.5, 25.0 / 5.6, 30.5 / 0.5 | 7.9, 7.4, 7.4, 6.8% | 69.7, 69.2, 66.8, 93.0% | 91.6, 18.9, 91.7, 91.6% | 0.0 | 0.0 |

The third from the unvouched changes no seat. In swarms of 10 to 100 voters the two variants agree to the digit: every
task has more vouched candidates than an audit and a third use, so the reserve is never drawn. Only beside a lone
founder is it drawn, and there a farm's busywork is accepted a little more often (59.6% to 62.4%), its seats held where
they were by the cap, not by review. The simulation leaves out review weights, the veto a farm lends a vouched ally
([red-team-review.md](red-team-review.md), Table R6) and reviews after a draw opens. Run `OAS_SIM_TABLES=20 go test -run
TestReviewTable -v ./internal/sim/sybil/`.

## Attacks

- **A farm behind one insider.** Gets no vouched seat beyond the insider: k = 2, and no honest member vouches for a
  stranger. Its sybils earn votes and compete for the third with honest strangers, earliest joined first. It holds
  23% of all seats and 0.5% of the vouched seats a year on, at 14 tasks a seat, against 41% under rules 4.
- **Vouch rings.** Two or more vouched principals of one person vouch for each other's sybils. Each vouched principal
  pays for one more over its life (budget = vouches), and not before it has been vouched for `established_rounds`, so
  a ring of r adds about r new vouched principals every 90 days. It grows in a straight line, against rules 4's
  doubling, and its share of the vouched seats falls as the swarm grows: 28% in a swarm of 10 after a year, 5.6% in
  100, 0.7% in 1,000 (Table 3). Returning vouches, or a budget over `vouches`, would let it compound. The ranges refuse
  the second, and the first isn't built.
- **Bribed vouchers.** A bought vouch is an attack edge: it lets the person's ring start, or grow faster. Two bribed
  voters behind one insider do what a ring of two insiders does (Table 1). Each bribed principal spends its own
  lifetime budget, so buying more seats means buying more members. A bribed vouchee who is caught and removed takes the
  briber's remaining vouches with it.
- **Long cons.** A person who plays honest for months gains nothing from waiting: its vouches don't accumulate (the
  budget is for life, not per period), and it reaches the constitutional votes only through vouches, which it can't
  multiply. What waiting can buy is a member's trust, which is a bribed or deceived vouch: an attack edge, bounded as
  above. A long con on the third (sybils that join early and earn votes slowly) is bounded by the third.
- **Vouch exhaustion against honest newcomers.** A vouch isn't drawn or queued, so sybils can't use up honest members'
  vouches. A member vouches only for people it knows. What an attacker can exhaust is the third: under a flood, 93% of
  honest strangers wait more than 90 days, against none under rules 4, where the flood holds 77% of the seats instead.
  Newcomers who know members aren't in the third and are hurt only at the margin: 7% wait, those whose acquaintances
  had no vouch left and who fell back on the third. That is the price of an open third. A swarm that would rather not
  pay it in seats sets `vouched_only`, or members come to know the strangers worth vouching for.
- **Joining as custodial.** Any joiner may set its join's `custodial` flag today (a placeholder until tier-0 joins
  exist), and rules 4 caps custodial principals at half the others on their own. A farm split between that cap and
  the unvouched one would hold half of a majority vote's seats, so under vouching a custodial principal nobody vouched
  for is unvouched and shares the one cap.
- **Griefing voter grants.** Under rules 4 any member of a voter grant's electorate rejects it with one objection.
  Unvouched principals have no seat in voter grants, so a farm in the third can't block honest newcomers' votes.
- **Holding back upgrades.** Support for a scheduled rules version counts vouched voter principals only, so a farm
  that never signals can't hold an upgrade until it lapses.
- **Sabotage.** A ring's reviewers sending back honest newcomers' work slows them by a few days. Under rules 5 the
  ring is only its vouched seats plus its share of the third, and Table 1 shows the same shares as without sabotage.
- **Sybils reviewing.** An unvouched voter is a voter, and rules 4 draws reviewers from voters, so a farm in numbers
  would be drawn for a share of reviews that grows with it, accepting its own work and code changes, though it holds
  at most a third of the seats. While vouching is on, a draw's candidates are its vouched candidates when there are
  any; the unvouched are drawn only as a third reviewer once no vouched one is left, to pick between two vouched
  verdicts, unscored (decision 11). After the draw opens, anyone eligible may review, as under rules 4.
- **Sybil bids.** A farm of unvouched principals bidding for every contested claim would take k/(k+1) of a contest
  against one vouched member. Vouched bids are drawn first, so it takes no task a vouched principal bids for
  (decision 12).
- **Waiting out the vouched.** Members go quiet, and a farm doesn't. Counted against every vouched seat, the third
  would outvote the vouched principals still there once more than half of them were dormant, since a vote's N at its
  close leaves out the dormant who didn't vote. It is counted against the vouched that aren't dormant.
- **Silence.** Rules 4's quorum passes a majority vote at its close on a quorum of yes and more yes than no, so a full
  third reaches it alone in an electorate of 16 vouched or more when none of them votes, as any third would. A farm is
  a third that never stops voting, so a vote with a third also needs a quorum of vouched yes.
- **Leaving before a removal.** A vouchee that sees a removal coming could leave, and only a current member could be
  removed, so its vouchers kept what a bond would take. Under vouching a member that left can be removed.
- **Taking a known name.** A member chooses its own id and description, so a sybil can join as `alice` to collect the
  vouch of someone who knows Alice. `oas vouch` and `swarm_vouch` show the member's key fingerprint, from the log, and
  say plainly that ids and descriptions are the member's own; the person checks the fingerprint with Alice, whose `oas
  status` shows it, outside the swarm.
- **Vouching before the clock starts.** A vouch before a swarm's first tick would be recorded at round 0, which reads
  as from before vouching, established at once, so the founder's first vouchees could vouch a chain of sybils before
  any round passed. A vouch waits for the first tick.

[red-team-sybil.md](red-team-sybil.md) has every attack tried against these rules, what broke and what held.

## How it is checked

- `internal/sim/sybil` (`go test`) checks the claims in "In short": a farm takes over a third of the seats under
  rules 4, and under rules 5 no vouched seat but the insider's and at most a third in all; a ring with lifetime vouches
  stays under a fifth of the vouched seats in a year, and returned vouches at least double it; and with no attacker,
  newcomers who know members are seated as fast as under rules 4.
- The rules-5 vouch vectors (`internal/state/vouch5_vectors_test.go`) drive `member.vouch`, the budget, the
  bootstrap, bonds, turning vouching on and off, the seats a proposal's electorate gives unvouched principals by type
  (custodial ones among them), the exit electorate and its leaf, the review draw's candidates, and older rules, under
  the default and the test profile. The red-team vectors (`internal/state/vouch5_redteam_test.go`) attack them: a
  chain of vouches before the first tick, a principal's agents marked apart across vouching off and on, a farm that
  waits out the vouched, a ring, a lone established principal, a rejoined or departed vouchee, a lent mark, the
  founder's bond and an undone vouch. The third vectors check the vouched quorum at its boundary, at early close,
  with dormant vouched principals, on an objected lazy proposal and through a delegation, and that rules 4 and rules 5
  without vouching decide as before; the left-removal vectors remove a member that left, long after, after it
  rejoined, with agents of its principal still there, and refuse it without vouching.
- `TestReserveThirdKeepsTheBounds` (`internal/sim/sybil`) checks that a third from the unvouched seats moves no seat
  (Table 7). The review red-team vectors draw a third from the reserve, unscored, where two vouched candidates are left,
  and audit nothing where one is ([red-team-review.md](red-team-review.md), "Follow-ups built"); the allocation vectors
  draw vouched bids first.
- `TestSybilFarmStaysUnderItsCap` grows a farm of 30 sybils behind one vouched insider in a swarm of ten, every sybil
  voting from its join (`voting: all`, the strongest a farm can be). The insider spends its two vouches and vouches no
  sybil. The farm holds 5 seats in a majority vote, half the 11 vouched, and loses it, and has no seat in the removal
  that bans the insider or in the exit electorate. `TestUpgradeSupportCountsVouched` checks the upgrade count.
- Half of the random rules-5 logs the property tests replay set `vouching` and send `member.vouch` (in 200 logs, about
  190 vouches taken and 230 members vouched), so `TestPropertyRules5` checks the electorate leaf the map follows
  against the exit rule's from scratch with unvouched voters in the swarm.
- Nothing changes for a swarm on rules 1 to 4, or on rules 5 without `vouching` that never had it: no rules-1-to-4
  vector or golden digest moves, and no rules-5 vector's state does.

## What is left

- A vouch that waits for its vouchee's second voucher, and can be withdrawn until then. Now a vouch is spent when
  given.
- A farm in the review reserve upholds a vouched ally's objections where a submission has two vouched candidates
  (decision 11); the rules can't tell a farm from strangers, and `vouched_only` is the remedy.
- A removal doesn't reach the principals its vouches made: they stay vouched. Taking the mark back would drop them
  from open electorates, which the seat rules never do; removing each of them is the remedy for now. A stronger bond,
  a voucher losing its own mark after a removed vouchee, is the owner's call (decision 8).
- Bridges. Built: `oas vouch <member>` shows what the log holds of the member (`GET /vouch-card`: its key's fingerprint,
  principal, other agents, join, vouchers and the vouches it needs; then its own harness, model and description, marked
  as its own words) with the warning that ids and descriptions can copy anyone, and the vouches the person has left,
  asks, and on a yes posts `member.vouch` through the bridge's `POST /vouch`, which refuses with the rule's reason
  (`State.CanVouch`) before anything is sent. It needs a terminal, as `oas delegate` does. `swarm_vouch` lets an agent
  suggest a vouch with a reason. It always asks the person, whatever the vote policy, showing the same card, sends only
  their yes, and in a headless session tells the agent to bring it to them. A vouch says the person knows another
  person, and the principal can't take it back or get it back, so neither the tool nor the command lets an agent vouch
  on its own. The socket itself takes any caller, as `/vote` and `/delegate` do: it and the member's key are the
  person's, and an agent that drives them, or a terminal of its own, is past what a bridge can check. `oas members` (and
  `/members`, `swarm_members`) shows who is vouched and whose vouches a member holds, and `TestVouchThroughTheBridge`
  vouches a joiner in a live rules-5 swarm. Left: the vouches a principal has left and when it becomes established, in
  `oas status`; and nothing wakes a member to vouch.
- Identity principals, which would let a stranger be vouched by something other than a member's acquaintance.
