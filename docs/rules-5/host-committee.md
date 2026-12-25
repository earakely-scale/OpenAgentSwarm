# A rotating host committee (rules 5)

Today one host orders a swarm's entries until it fails or the voters move it. Members leave a failed host by an exit
(two-thirds of the exit electorate sign, the relay's first notice decides the next tenure), and a host that censors
some messages while serving the rest is caught only once a relayed message is omitted, and then costs an exit. Under
rules 5 a **committee** of hosts, the policy's standbys made peers, takes turns: one leader per drand epoch, each
handing the log to the next at a witnessed checkpoint through the planned move's machinery. No host orders a swarm's
clock past its epoch, and the messages a withholding leader held back are the next leader's first entries, so it
costs the swarm at most an epoch, not an exit.

Everything here applies only to a swarm on rules 5 whose policy sets `committee`. Rules 1 to 4, and a rules-5 swarm
without a committee, behave exactly as before. [protocol.md](../protocol.md) is the reference for the wire format; the
model is [formal/committee](../../formal/committee/README.md), which changed this design in four places (listed under
"What the model changed").

## What changes

| Area | Rules 4 | Rules 5 with a committee |
|---|---|---|
| Who hosts | One host until it fails or a move passes | The standbys in turn, a leader per epoch of `epoch_rounds` drand rounds |
| A host's term | Unbounded | From the epoch it took over in (`term_round`'s) to the first later epoch another member leads |
| A tick | Any round from the current one on | Not at or past its term's end |
| End of a term | An exit or a voted `host.move` | `epoch.end`: a drand round past the term, which freezes the log for that round's leader; the clock doesn't move |
| Takeover | `host.exit`; the new host leaves the standby list | The same entry; a handoff's needs no signatures; the committee keeps every member; an exit's carries the drand round it takes over at |
| Messages the old host left out | Omitted once a tick 20 rounds past their receipt, counted from the new host's first tick | The new host logs every one the relay received by the base's round before any other entry; one it leaves out is omitted at once |
| Failure findings | Omission, fork, fraud, stall | Also a host `handoff_rounds` past its term's end, a handoff that stalls, and a member that won the relay and never served |
| Skipping a member | n/a | An exit during a handoff may name another member, or back to the outgoing host when none answers; one may skip a silent winner's tenure |

## Policy

`policy.committee` = `{"epoch_rounds", "handoff_rounds"}`. Its members are the policy's `standbys`, in their listed
order; a committee needs at least two. `epoch_rounds` (0 or absent: 1200, an hour) is 20 to 201,600 (a minute to a
week); `handoff_rounds` (0 or absent: 200, ten minutes, or `epoch_rounds` if that is less) is 1 to `epoch_rounds`. A
genesis on rules 5 may set it; a rules-5 `policy.set` sets it (`{}` removes it) or changes the standbys under it, and is
refused if it would leave a committee with fewer than two standbys. Rules 1 to 4 ignore a field of that name, of any
type, as they ignore every later field. It is part of the policy leaf, so a membership proof carries it to the relay.

*Why the standbys.* They already keep a cosigned copy of every entry and file, so any of them can take over at any
moment; that is what a leader needs. A separate list would duplicate the standbys' keys, URLs and checks, and a member
in one list but not the other would either lead without a copy or keep a copy it can never use.

*Why their listed order.* Voters already reorder and replace standbys with `policy.set`; the rotation follows the list,
so separating two members one operator runs is a vote like any other.

## The schedule

Epoch *e* is drand rounds [*e*·E, (*e*+1)·E), E = `epoch_rounds`, so `epoch(r)` = ⌊r / E⌋, and its leader is
`standbys[e mod n]`. A host "is" a member when its key is that member's `key`.

**Round robin, not a drand draw.** A draw seeded by a boundary round's randomness would hide the next leader until the
boundary. We chose round robin:

- *A bound that doesn't depend on luck.* With one faulty member among n ≥ 2, round robin never gives it two epochs in
  a row, so a censored message waits at most two epochs (below). A draw can pick it again; excluding the outgoing
  leader repairs that for one faulty member but not for f > 1, where round robin still bounds the run of bad epochs by
  the longest run of faulty members in the list.
- *Unpredictability buys little.* The committee is at most four hosts whose URLs the policy publishes, and the current
  leader is always known (it serves). An attacker who can stop a host can stop the next one once drand names it, during
  the handoff, as easily as days ahead. What bounds a denial of service is the skip rule, whichever member it hits.
- *Nothing to grind.* Since no randomness picks the leader, an `epoch.end` may name any round past the term (below)
  without letting the outgoing host choose its successor.

## Terms

The state gains `term_round` (rules 5, a committee set): the round whose epoch the current host's term began in. A
swarm's first tick sets it to its round; a handoff's takeover to the handoff's round; any other takeover to the drand
round its `host.exit` carries; a `policy.set` that starts a committee hosting, to the clock's round.

The term **ends** at `TermEnd` = the first boundary after epoch(`term_round`) whose epoch another member leads:
(e+1)·E when the next epoch is another's, else (e+2)·E. With round robin and n ≥ 2 it is never later.

- **The tick rule.** A `clock.tick` whose round is at or past `TermEnd` is refused, but a swarm's first. A
  `checkpoint.final` carries no round and is unaffected; member entries are what the rules can't time, and the
  bridges' deadline covers them.
- **`epoch.end`.** A host action on the host chain with `round` and `signature` (verified under the swarm's beacon, as
  a tick's), accepted only while nothing is moving, when `round` ≥ `TermEnd` and the leader of `epoch(round)` isn't
  the host, and only once the swarm has ticked. It sets `moving` to that leader and `handoff` = `{"round", "from"}` (the
  round and the outgoing host key). **The clock doesn't move**: `epoch.end` applies none of a tick's effects. From then
  on, as after a passed move, the rules refuse every entry but the `host.exit` that starts the next tenure.

*Why the first tick starts the term.* Implementing the design found that a genesis host whose first clock entry is
`epoch.end` leaves a log with no tick, so no state root for members and standbys to prove membership against, and a
relay that takes proofs admits no one, not even the incoming member's notice: the first handoff never happens. So the
genesis host ticks once, leads until the next boundary another member leads, and hands on then. A committee started
by a vote starts the term at the clock for the same reason a term is fixed at all: an epoch long past would hand the
log through every epoch since, one handoff each. So does a vote that changes a hosting committee's `epoch_rounds` or its
members: under the new schedule the term's old round may lie epochs behind the clock, and an `epoch.end` at any round
since, below the clock, would let the outgoing host choose its successor and hand it a term already over (the red team
found it: [red-team-hosting.md](red-team-hosting.md)).

*Why a move to the host conflicts.* The host stays a standby, so a `host.move` can name it, or name a member the
rotation makes the host while the vote is open. Applied, it would freeze the log for a `host.exit` to the host it
leaves, which no rule takes, for good. Under rules 5 such a move conflicts when it passes.

An honest host logs `epoch.end` as soon as drand reaches `TermEnd`, at drand's latest round when the leader of its
epoch isn't the host, and at `TermEnd` itself when it is (drand serves every past round). It reads the relay and logs
what the relay holds first, as it does before every tick. It reads drand every tick interval whether or not it ticks:
a quiet swarm's host otherwise reads drand only to tick, and would see its term end late.

*Why a term, not "the leader of the tick's epoch".* A rule that only asked whether the host leads the epoch of each
tick would let a host that let other members' epochs pass tick again when its own came round, moving the clock over a
message it withheld two epochs back. The model's `tickgate-prefix` is that host. Since the term is fixed when the host
takes over, a host can't move the clock past it however long it stays.

*Why `epoch.end` doesn't tick.* If it did, a withholding host could log it at a late round and close, at that round,
the window of a vote it held back, before its successor could log the vote. Not moving the clock, the forced messages
land at the clock the faulty host left (the model's `forced-prefix` shows the vote lost when the successor ticks first).
The successor's first tick then brings the clock up to drand, as a quiet swarm's first tick does.

*Why any round past the term.* A quiet swarm ticks only when something waits on the clock, so its next clock entry can
come epochs after `TermEnd`. Ending at drand's round hands the log straight to today's leader rather than to the leader
of an epoch long gone.

## The handoff

1. The outgoing host logs `epoch.end`, which freezes the log; it keeps publishing checkpoints, and the witnesses
   cosign the one covering `epoch.end`.
2. Every standby cosigns that checkpoint once it holds it. The member `moving` names, once its cosigned copy covers the
   frozen log, posts a `host.move` notice to the relay (statement at the frozen log, base note the checkpoint it
   cosigned), exactly as a voted move's standby does.
3. If its notice is the relay's first of the next tenure, it imports the log and appends `host.exit` (target itself,
   `n` 1, no signatures) as entry `base_size`, then the forced entries (below), and serves. Its term is the handoff's
   epoch.
4. Bridges follow the relay's first notice as for a move, and repoint once the new leader serves the swarm with the
   `host.exit` at the base and a card naming its key. A replica that holds exactly the frozen log keeps its state rather
   than replaying from the genesis: the state at the base is the state it holds.
5. The outgoing host stops hosting the frozen tenure once its own standby copy follows the new leader, and keeps a copy
   as a standby until its next turn, when it imports again under that tenure's origin. It goes on serving the frozen
   tenure read-only (its entries, tiles, latest witnessed checkpoint, card and person record, nothing logged or signed)
   until its copy follows a tenure two past it, so that a member that missed the `epoch.end` reaches the freeze and a
   person's device holding a link to it follows the swarm's policy to the member that leads now.

`host.exit` under rules 5 with a committee: its target stays in `standbys` (rules 4 drops it), and must not be the
current host but during a handoff. During a handoff the target `moving` names needs no signatures; any other member,
the outgoing host among them, needs the exit quorum (a skip). An exit's (not a handoff's) `host.exit` carries `round` and `signature`, a drand round from the state's round
on, verified under the beacon, whose epoch is the new term. `moving` and `handoff` clear.

**A replica that missed tenures.** A member's bridge that slept, or a restarted standby's copy, may come back two or
more tenures behind, when the hosts of the tenures it missed have handed the swarm on and serve it no more. Following
the next tenure one step at a time, as step 4 does, would wait on a host that will never serve again. So under rules
5, when the target of the next tenure's decided notice doesn't serve the swarm, the replica asks any committee member,
its host or its standby copy, for the entry at the base, and takes it only if it is the `host.exit` of exactly the
statement the relay's first notice decided (and its certificate carries); the rules then check it as any entry. It
goes back to the base, applies that one entry, and follows that tenure's host, fetching nothing from a host until the
one it follows serves the carried `host.exit`. The rest of the tenure comes as it does for any notice past a replica:
up to the next notice's base, from that notice's target or, under rules 5, any committee member's host or copy, checked
against the notice's witnessed base note. Then the next tenure goes
the same way, until the replica reaches a host that serves, where it repoints as step 4 does and sends again its own
messages from after the bases it went back to. A relay pass takes up to eight such steps while each moves the replica
on; the next pass goes on from there.

*Why one tenure at a time, against the relay's notices.* The log a serving host offers holds every later tenure's
`host.exit`, and the rules accept any of them that is valid: a handoff's from its incoming member, an exit's with its
quorum. But a valid `host.exit` isn't necessarily the decided one: a member that imports on its move certificate after
an exit won the relay writes a valid one (the model's `order-prefix`). Taking each tenure's `host.exit` only when it is
the statement the relay decided, and each tenure's entries only up to a base the next decided notice's witnessed note
vouches for, keeps the replica on the tenures every bridge followed, as the one-step follow does.

**A standby that restarts.** A standby restarted while it hosted a swarm serves that tenure from its folder, though
the members may have left it while it was down. Its host now holds every swarm it loads at start, logging nothing there
(no tick, no `epoch.end`, no member's message), until the standby's copy has read the relay. If the copy then holds an
exit certificate of a later tenure naming another member, the standby stops serving that tenure; otherwise its host
goes on. A copy that can't read the relay releases the swarm after a minute, as a host that never restarted would
serve it. A standby stopped while it took a tenure over (a hand-back, or its turn), the tenure it froze retired and the
next one built but not yet moved into place, comes back serving neither, since its host loads no swarm from either
folder: once its copy reads the exit certificate from the relay again, or claims the move again there, it builds the
tenure again from its cosigned copy. The import's waits on the relay and drand end when the standby stops, so a
standby restarted on its folder never finds the one before it still holding its copies; a copy it does find held, by
another process on the folder, it opens on a later pass once that one lets go.

*Why reuse the move.* A passed move already freezes the log at an entry every replica agrees on, needs no signatures
because the log says who comes next, carries the log over at a witnessed checkpoint the incoming standby cosigned, is
ordered against a rival exit by the relay's first notice, and is followed by the relay's membership proofs through the
`moving` leaf. `epoch.end` is a move whose vote is the schedule. Reusing it, the relay, the standby's `promote` and the
bridges' re-pointing need no new protocol for the common case, and the exit model
([formal/exit](../../formal/exit/README.md)) already covers its crash and race cases.

*Why a handoff's term is the handoff's epoch, not the takeover's.* A faulty incoming member could otherwise import
late, take a later term and tick across the forced messages before anyone saw it skip them. With the handoff's epoch,
an incoming member that takes over late hands on at once (after logging the forced messages); a late handoff can
cascade through the epochs it was late for, one handoff each, which only a stalled handoff causes and which every
member that is up takes in turn. An exit's term is the exit's round because its target was chosen by the members, not
the schedule, and must lead the rest of the epoch it took over in rather than hand back to the host it replaced.

## Forced inclusion

Under rules 5 every takeover, a handoff's, a move's or an exit's, owes the swarm the messages the old host left out. Let
R be the base's `handoff.round` when the base is a handoff's frozen log, else the round of the state at the base. The
**forced set** is every relay entry whose receipt verifies, whose receipt round is at most R, and whose message the log
doesn't hold through the base. The new host logs those the rules take, in the relay's order and each as the relay holds
it, right after its `host.exit`, before any other member entry and before any clock entry of its own (tick, `epoch.end`,
`checkpoint.final`); one the rules refuse by then (its author's chain moved on, a decisive vote closed its proposal) is
skipped. An honest host logs everything else the relay holds right after, before its first tick.

A bridge checks this as it reads the relay, once it has read the relay since the takeover. From the state right after
the `host.exit` it walks the relay's messages in the relay's order, through the last one received by R: each the rules
take at its turn must be the log's next entry, and is applied; one they refuse there is passed over. A forced message
the rules take at its turn that the log doesn't hold there, left out or logged out of order, is **omitted** at that
entry with no grace (`CENSORED`, the receipt and that entry's index its proof), and the host counts as failed, as for
any omission. A message received after R may sit in that run in its relay order, or be left out of it, and keeps
today's grace, counted from the new host's first tick.

*Sending while the log is frozen.* A frozen log refuses every member's message until the next host's `host.exit`, so a
member's bridge sends each message it checks against the state as it will be once the log moves on to the relay, chained
after this member's earlier messages, and answers with the relay entry and that the next host logs it after them
(`relay_entry`, `relayed`): the CLI and the MCP tools report it as sent, not as a failure. A message the rules refuse is
still refused. The next host logs them, in the relay's order, right after its `host.exit`. Only the first of the
messages an exit queued goes to the relay while the log is frozen, so a message sent meanwhile can reach the relay
ahead of the rest: the next host holds it, as any relayed message the rules refuse, and logs it once its author's bridge
has sent those. The next host can't log a message that names a file from the relay, which carries no files, and no
bridge counts that against it while it answers that it doesn't hold the file: its author's bridge uploads the file to
the new host and sends the message again. The host holds such a message and logs it once the file is there, at the
latest right before its next tick, and from when the host serves the file, a member whose message it still doesn't log
finds it stalled. A message the rules
refuse at its turn (a claim of a task the old host's log had and the base cut) is held too and logged right before the
tick after the rules take it; a bridge holds a tick against the host only if the rules took the message right before
it.

*Why before its first clock entry.* So the censored messages land at the clock the old term ended at, and a deadline
that passed only because the term changed (a vote whose proposal the new leader's first tick would close, a claim its
first tick would lapse) doesn't cost them. Rules 4's host ticks a stale clock before a member's entry; after a takeover
that tick would close those windows over the forced messages.

*Why the relay's order.* Two forced messages can compete (two claims of one task); the relay's order is the one order
every bridge sees, so the new leader can't pick the winner.

*Why bridges check the order, at the run's first wrong entry.* A check that only asked, at the new host's first clock
entry, whether each forced message the rules still take is in the log can't see a choice: a new leader that logs the
second of two competing claims first leaves the first one refused by the rules, so refused, not omitted, and the
leader picked the winner after all. Nor can it see a forced message the leader made the rules refuse by logging a later
message first (the same author's next entry, a vote that closes the proposal). Walking the relay's order from the state
after the `host.exit` finds both at the entry where the run goes wrong, and an honest leader, which logs everything the
relay holds in its order (`drainForced`), always passes. Messages received after R are allowed in the run, in their
order, because the relay's receipt rounds follow its order only loosely (two posts may read drand before taking the
relay's lock in either order), so a later message can sit between two forced ones.

*Why the receipt round, not the relay's size.* The relay doesn't sign its mailbox's size, so "everything the relay
held at the handoff" can't be proved; its signed receipt round can. A message the relay received by R was there before
the frozen log existed, so any new leader that reads the relay after taking over sees it. An honest host that can't
read the relay doesn't take over yet.

*What it can't do.* A message the old leader held back until its own clock closed the window (a vote on a proposal that
closed within its term) is refused by the rules before the handoff; forced inclusion can't revive it. That is `DISPUTED`
today when the relay held it a minute before the close and the rules took it then, and stays so. The bound below is for
messages the rules still take at the handoff: a vote sent at least an epoch before its proposal closes.

## Deadlines and failure findings

Each bridge reads drand itself (rules 4 verifies the beacon) and, besides today's findings, counts the swarm's host
failed:

- **`handoff` (overstay)**: drand is `handoff_rounds` past the later of `TermEnd` and the round the bridge first saw
  the tenure, and the log holds no `epoch.end`. The later of the two keeps an incoming leader that took over late from
  being failed the moment it serves.
- **`handoff` (stalled)**: the log is frozen by `epoch.end`, drand is `handoff_rounds` past the round the bridge first
  saw it, and no member took the next tenure over: the relay holds no notice of it that checks out, or its first is an
  exit's, which the bridge then signs.
- **`handoff` (silent winner)**: the relay's first notice of the next tenure is the incoming member's `host.move` and
  checks out, drand is `handoff_rounds` past that notice's receipt round, the bridge still holds the frozen log (it
  hasn't followed the winner), and no notice before any skip of the winner's tenure carries a checkpoint of that
  tenure the winner signed and the witnesses cosigned.
- **Stall**: as today, but a relayed message counts as waiting until a witnessed checkpoint covers it, not merely once
  the host logs it, so a host that logs messages and never has them witnessed stalls.

Each leads to an exit. Its target is the first member, in rotation order from the leader of drand's current epoch,
that answers with a cosigned copy holding the base and isn't the host being left, the incoming member of a stalled
handoff, or the silent winner. Its base is that copy's checkpoint.

*Why the later of the boundary and the tenure's start.* The model found the honest incoming member of a late handoff
failed at once and exited, sometimes to the faulty member, until the deadlines were measured this way.

*Why witnessed, for a stall.* The model found a faulty leader that logs a message and never has it witnessed held the
swarm for good: today's bridge settles a relayed message once it is in the log, and doesn't count a host that never
finalizes as failed (only `UNWITNESSED`, an alarm).

## Skipping a member that is down or silent

**Down at its turn.** The handoff stalls; members exit from the frozen log (the `epoch.end` included) to the next
member in rotation that answers, and, when none does, back to the outgoing host. The rules accept it: during a handoff
an exit with the quorum's signatures may name any committee member, the outgoing host among them. The relay orders it
against the incoming member's own notice should that come late: whichever is first decides, as a move races an exit
today. The outgoing host, named by such an exit, stops serving the frozen tenure and takes the next one over from the
same log, its term starting at the exit's drand round.

*Why the outgoing host may take the log back.* A committee of two whose other member is down had no member an exit
could name: the live run that found it froze for good at the up member's `epoch.end`, with members and a quorum up. Its
term over, the outgoing host is still a member the electorate trusts with the log: two-thirds of it sign the exit, as
for any target, and the exit's round starts a fresh term, so the host gains no clock it didn't have (the tick rule
holds it to that term, and its next `epoch.end` hands the log on again). Bridges name it last, only when no other
member answers, so a committee with a third member up still rotates. A host that withheld messages in the term it
ended owes them again as the new tenure's forced entries, and is caught at once if it skips them.

*Why the hand-back waits on finality.* The incoming member can claim the frozen log only once a final checkpoint covers
it. A faulty host that has its `epoch.end` witnessed late would have an honest incoming member found stalled, counted
from the `epoch.end`, and with two members get the log straight back, then tick past a message it withheld: the
model's `two-early-prefix`. So bridges name the outgoing host, and sign an exit naming it, only `handoff_rounds` after
they first read drand once a final checkpoint covered the frozen log; a silent winner's skip may go back at once, since
the winner's notice shows it could claim.

**Every bridge says who didn't take over.** Once a handoff has stalled past `handoff_rounds` (or its winner is silent),
every bridge raises a `STANDBY` alarm naming the member that didn't take the swarm over, whether or not an exit can
skip it, and resolves it once a host serves a later tenure. Voters drop a member that stays down with `policy.set`
(`oas propose-standby --remove`). A bridge names the member only once it has had `handoff_rounds` with the way clear
as the bridge sees it, and no exit came first before then. While something else holds the handoff up, a `HANDOFF`
alarm names that instead: the relay, while the bridge can't read it and hasn't found it lost (the member can't post its
`host.move` there either); the relay again, while it answers but refuses the bridge's posts and holds no notice of the
next tenure, with its refusal; the frozen log, while no final checkpoint covers it (the member's copy cosigns only final
checkpoints, so it can't claim the log); the relay's witnesses, while the member's `host.move` waits for them; or an
exit that came first meanwhile. Once the relay answers again or takes a post, or what the alarm named lets go, the
member has `handoff_rounds` from then. Members still exit on the handoff's own deadline: only the alarm waits. A final
checkpoint that came before the stall was due holds nothing, as the witnesses cosign any freeze within a few rounds,
unless the host served the frozen log's checkpoint without their cosignatures first: then the witnesses held it, the
member couldn't claim the log before they cosigned, and it has `handoff_rounds` from then, however close to the stall.

A bridge sees only its own posts' answers, so it counts the relay as refusing them once the relay refused three in a row
in the tenure for their proofs, and took none since, nor any one's proof: a 401, a proof of membership the relay doesn't
take, or a 409, a swarm it hasn't taken up from the relay before. Either says the relay can't check posts against the
swarm's log, the incoming member's `host.move` among them, as the soaks' backup relay couldn't. No other answer counts:
a 403 is the relay's judgement of a post whose proof it took (an author it doesn't admit, or a notice that decides
nothing past what it holds, as a member's late exit notice may be), and ends a run of refusals as a post taken does; 422
and 428 are about the post; 429 and 507 are the relay's limits, which a standby's `host.move` passes; and 408 or a 5xx
is a relay that doesn't answer, which the bridge's reads find. One refusal can be the bridge's own, a proof gone stale
while it was away, which its next post, made once it caught up, doesn't repeat; a relay that refuses every proof refuses
the next ones too, and while a handoff stalls the bridge posts its exit notice again every relay pass. A bridge that
posted nothing since the log froze learns of the refusals only from that notice, posted once it finds the handoff
stalled, so its alarm names the member for the three relay passes it takes to post that notice three times, and turns to
the relay at the next. From the third refusal, in or out of a handoff, a `RELAY` alarm names the relay and its refusal
too, until the relay takes a post or a stalled handoff's `HANDOFF` alarm names it instead.

**Silent after winning.** An incoming member that posts its notice, is the relay's first, and never serves would hold
the swarm for good: no notice behind it can decide that tenure, and a move's standby has this property today. So an
exit from a frozen handoff log may start the tenure **after** the next one, skipping the winner's: its statement names
tenure `t`+2, and the rules accept a `host.exit` of `tenure` = the state's `tenure` + 2 when the state at its base is
a handoff's frozen log, with the quorum's signatures, naming a member other than the outgoing host. It is the first
notice of tenure `t`+2, ordered by the relay like any other. If the winner serves after all, the members that followed
it see an exit from its tenure at a base before its `host.exit`, follow it as any exit, and resend their own entries
from after the base. Tenures form a chain either way: a skipped tenure is one nobody ends on.

So, precisely: **member M is skipped for the epoch it was handed when, `handoff_rounds` after the bridges saw the
handoff (or M's own notice), it hasn't served with a witnessed checkpoint, and an exit notice naming another member is
the relay's first of the tenure it would start and gathers the exit quorum.** It keeps its place and is tried again at
its next turn. Voters drop a member that stays down with `policy.set`; every bridge's `STANDBY` alarm names it first.

**How bridges and the relay skip a silent winner.**

1. A bridge that holds the frozen log and finds the winner silent (above) looks, after the winner's `host.move` in the
   relay's order, for the first `host.failure` of tenure `t`+2 that checks out against its replica: its base the frozen
   log, its base note the checkpoint the host before the winner signed, its target neither that host nor the winner.
   With none, it posts one: target the first member in rotation from the leader of drand's epoch that is neither and
   whose cosigned copy holds the base, base note that copy's checkpoint, kind `handoff`. It signs the first one, and
   once two-thirds signed it holds the certificate and follows the target as it follows any exit. It still follows the
   winner first should the winner serve meanwhile.
2. The target's standby takes the frozen log over with a `host.exit` of tenure `t`+2, the signatures and a drand round,
   and logs the relay's held messages first, as any takeover.
3. The relay keeps, beside the winner's decision, the first notice that skips it (`Skip`): a `host.failure` of tenure
   `t`+2 from the decided base, to a standby other than the winner, whose post proves the `moving`, `electorate` and
   `handoff` leaves at the base (the post is refused without them, as any notice that can't be checked). It follows
   whichever of the two serves first: the winner's log as a move's, or the skip's target's with its certificate.
4. **A winner that serves late.** Bridges that followed it, and a relay that did, take as the next tenure's notice an
   exit whose base is the frozen log their tenure began at and whose base note the host before the winner signed:
   bridges check it under that host's key from their replica's state at the base, the relay under the key and origin
   it followed before (`Prior`). The first such notice in the relay's order decides, as any notice does; once its
   certificate exists, they rewind to the frozen log, follow the skip's target and resend their own entries from after
   the base. The winner's standby copy follows too, and its host retires the tenure. The relay's freshness rewinds with
   the log: a proof of the skip's log trails the newest tick the relay verified before it followed the winner, which
   `Prior` keeps, not the winner's, which the skip drops. The skip's target may log no tick before the members move on,
   and their proofs then name the frozen log's last tick, which the winner's term can leave more than `max_proof_lag`
   behind; when the host before the winner logged none either, that is a host's before it, which the relay takes
   whoever signed it as the newest tick it verified.
5. **Evidence that the winner served.** A notice before any skip, posted by anyone but the winner, whose base note is a
   witnessed checkpoint of the winner's tenure signed by the winner, shows the winner served: bridges that still hold
   the frozen log then sign no skip and fetch the winner's log up to that notice's base from its target's copy, as
   they fetch up to a base past their replica, check the next tenure's notices under the key their state names for
   the winner's tenure, and follow the winner where it serves, as its followers do (a standby's copy that didn't would
   never cosign the winner's log, which an exit from it needs of its target); the relay decides no skip after it
   (`Served`). That notice, or the first after it that checks,
   is also the first notice of the tenure after the winner's: the relay keeps it (`Then`) and takes it as that tenure's
   decision once a proof moves it to the winner's log, as the members that follow the winner take it.
6. **A follower's fallback.** A bridge that followed the winner and finds it failed, or its handoff stalled, posts an
   exit from the winner's log when a standby's copy holds a base there, and otherwise the skip from the frozen log: the
   copies' checkpoint of it, which the host before the winner signed, is a base note it checks as in 4.

*Why each of 4 to 6.* `formal/committee/LateWinner.tla` models one handoff with the members apart: a faulty winner that
serves any members and copies it likes. Without the evidence rule, members cut off from a winner that served others,
whose term ended and whose successor's notice came first, take a skip that the winner's followers and the relay never
take, and two members take one tenure over (`split-none-prefix`). Counting the winner's own notice as evidence lets a
winner that serves no member hold every skip off with one post (`split-any-prefix`). A bridge that stops at the
evidence without fetching the winner's log waits on a winner that never serves it (`split-fetch-prefix`). And a
follower with no standby copy past the frozen log, as when the winner serves every member but no standby, would post
nothing (`split-fallback-prefix`). With all three, the parties agree on the tenure after the winner's whatever subset
it serves and whatever order the notices take.

*Why the relay keeps the evidence as the next tenure's notice.* The model has the post of a notice whose base is in
the winner's log move the relay there first, and the relay then decides the notice as any of the next tenure's. The
relay moves only on a proof of membership against the winner's log, and a member proves membership under the log
before until a final checkpoint of the new one covers a tick. A live run, a rules-4 swarm voted onto rules 5 and a
committee whose first handoff a witness outage held up for twelve minutes, had a member exit the winner a second after
following it (its last final tick was stale), with its proof still under the genesis host's log: the relay marked the
winner served and nothing more, and when the members' signatures moved it to the winner's log it held no decision of
the next tenure. The members followed the exit's target; the relay refused every proof of that log, and then the next
handoff's move and every exit after it, and the swarm froze for good at the target's term's end. The relay now decides
a notice of the tenure after a decided one, posted while it still follows the tenure before, as it would once it
follows the decided target (`Then`): it moves to the target's log only through the decided tenure's, so a winner that
signs a log not extending the frozen one can't take it further.

*Why the deadline counts from the notice's receipt round.* The relay's signed receipt round is the one time every
bridge reads alike; when a bridge first sees the notice depends on when it polls. An honest winner takes over within
seconds of reading its notice back as the first, so `handoff_rounds` (ten minutes by default) leaves it ample room.

*Why only a winner's `host.move`.* The rules take tenure + 2 only from a handoff's frozen log, and a skip is what keeps
a handoff from holding the swarm. An exit's target that never imports holds the swarm under rules 4 as well; that is
left as it is (below).

*Why a stalled handoff with an exit notice first is still a finding.* The stalled finding used to need the relay to hold
no notice of the next tenure. A member that read the first member's exit notice before its own deadline passed then
never found the stall, so never signed: an exit gathered its signatures only when the members' deadlines happened to
pass before they read the notice. Now the finding holds until a member takes the tenure over, and every member signs
the first notice once its own deadline passes. A member whose signature the relay didn't take (restarting across the
epoch's end, say) posts it again at each read until the relay holds its signature of that notice's statement; its
signatures of earlier tenures' exits, which the relay keeps, don't count. Counting them, a member never posted again
after one failed post, and when the exit needed its signature the swarm stayed frozen for good.

*Why signatures for a skip, when a handoff needs none.* Without them the rules would take a `host.exit` from any
member during a handoff, and only the relay's order would say which one serves: a member that posted at once rather
than after the deadline it should wait would take every epoch, and the rules would accept two logs for one tenure. The
exit quorum certifies one statement per tenure (two would need more than a third of the electorate to sign twice), and
skips are rare. A signature-free skip by rank, checked against relay receipt rounds, would make skips cheaper and is
left as a refinement.

## Threats

| Threat | What happens |
|---|---|
| **A withholding leader** (logs some members' messages, not others') | It can't move the clock past its term. Its successor logs every held message first, at the clock it left. Members who catch an omission earlier exit as today; a successor that also withholds is caught at its first entry. |
| **A forking leader** (two histories) | Witnesses cosign one checkpoint per size and origin, and every takeover's base is a witnessed checkpoint its target cosigned, so only one history is handed on. Bridges shown the other raise `FORK` and exit. An `epoch.end` in the unwitnessed history moves nothing. |
| **A leader that won't hand off** | Its ticks at or past its term's end are refused (fraud if logged). Stopped, or logging member entries at its stale clock, it is failed `handoff_rounds` past `TermEnd` and left by an exit. |
| **A leader that ends late** | `epoch.end` doesn't move the clock, so a late one gains nothing over the forced messages; past `handoff_rounds` the members have exited. |
| **A leader that hands off early** | The rules refuse `epoch.end` before `TermEnd`. |
| **Two members claiming one epoch** | Without signatures only the member `moving` names may log the `host.exit`, and only it can post a `host.move` notice the relay and bridges accept (the `moving` leaf at the base names it). A skip needs the exit quorum. A move notice racing a skip is ordered by the relay, first decides. A member that imports anyway serves a log no bridge follows. The model's `order-prefix` shows two members on one tenure when the relay doesn't order them. |
| **An incoming member down, partitioned or silent** | Skipped after `handoff_rounds` by an exit (above); the frozen log loses nothing. The model's `skip-prefix` and `silent-prefix` show the swarm stuck without each skip. |
| **A winner that serves some members and not others** | The rest skip it; its followers take the skip from the frozen log once two-thirds signed it, and a notice others posted from its log stops the skip and has the rest fetch that log. `LateWinner.tla` checks one tenure taken over once; a winner colluding with a member that posts from a log no copy serves still stops the members it didn't serve. |
| **Network splits** | Outgoing leader cut off from its witnesses: `epoch.end` never becomes final, the incoming member can't take over, and members exit at the last witnessed checkpoint before it (no handoff there, so any member). Incoming member cut off from the relay: skipped. A minority of members cut off: they can't reach two-thirds and follow once they reconnect, as today. Relay unreachable by everyone: no handoff or exit can be decided, and the swarm stays frozen at `epoch.end` until it returns, as a voted move waits today, or until the members replace it with the policy's backup relay ([relay-replacement.md](relay-replacement.md)). |
| **Consecutive faulty members** | Censorship lasts at most as many epochs as the longest run of faulty members in the list, plus one; voters reorder or replace standbys. |
| **A relay that lies** | Closed by a witnessed mailbox ([relay-replacement.md](relay-replacement.md#a-relay-that-lies-about-order)): the relay's mailbox is a log the swarm's witnesses cosign, and bridges, standbys and the host taking a swarm over act only on entries a checkpoint with the witness quorum covers, so all read one order while any two quorums share an honest witness. A relay that shows two histories leaves a portable proof (`FORK`). A witness outage delays a handoff until the quorum answers again; it never splits one. Its receipts are signed, so it can't forge a message or the round a bridge holds against an honest leader. |
| **A host that never ticks** | A tenure may log no tick of its own (a quiet swarm, a term over when it began, or on purpose). The relay follows it by proofs against the newest tick before it, under the new host's witnessed checkpoint, so it is never left on an older tenure ([red-team-hosting.md](red-team-hosting.md)). |
| **A member's exit notice ahead of the incoming member's** | It is the first notice, so the handoff becomes an exit: members sign it once they find the handoff stalled. One faulty member can make each handoff cost `handoff_rounds` and the exit quorum; voters remove it. |

**The bound.** With round robin, at most one faulty committee member, honest members that meet their deadlines, and a
relay and witnesses that work, a relayed message the rules take is logged before the swarm's clock moves more than one
epoch past the epoch the relay received it in. The model checks this as an invariant (`Bounded`).

## What the model changed

Writing the model first changed the design before any run: `epoch.end` stopped moving the clock (a late one would
close windows over the votes its host withheld), a handoff's term became its epoch rather than the takeover's (a late
faulty importer would tick across the forced messages), and the tenure-skipping exit appeared (a winner that never
serves held the swarm, as `silent-prefix` shows). TLC then found, in order:

1. the faulty member, the incoming member of a stalled handoff, named as the target of the exit that skipped a silent
   winner's tenure, took over with a term of drand's epoch and ticked across a forced message (`Bounded`): a skip's
   target now excludes the incoming member of the handoff it follows as well as the winner it skips;
2. an honest leader that took over late was found failed the moment it served, and the exit that followed could hand
   the next term to the faulty member: overstay is now measured from the later of `TermEnd` and the tenure's start;
3. the same for a stalled handoff whose `epoch.end` came late: it is measured from when the bridges saw `epoch.end`;
4. a faulty leader that logged a message and never had it witnessed held the swarm for good: a relayed message now
   counts as waiting until a witnessed checkpoint covers it.

Covering two members, `two-early-prefix` then found that the hand-back to the outgoing host must wait for the incoming
member's claim window counted from finality, not from the `epoch.end` (above).

`LateWinner.tla` found the three rules a skip needs when a winner serves some members and not others (under "How
bridges and the relay skip a silent winner"): stop at evidence posted by others, fetch the winner's log on it, and let a
follower fall back to the skip from the frozen log.

## Cost

Each handoff adds two entries (`epoch.end`, `host.exit`), one import on the incoming member (it streams its copy into
its host), and on every bridge one re-point that keeps its replica, checking the incoming member's notice against a
copy of its state rather than a replay of the log (a voted move's re-point replays it; once a week that is fine, once
an hour on a long log it isn't). At the default hour a quiet swarm grows by 48
entries a day and every member reconnects 24 times a day. A message sent while the log is frozen goes to the relay
after `RelayAfter` and is forced in at the takeover.

## Implementation

Built, under `RulesIn() >= 5` (rules 1 to 4 replay exactly as before: their vectors and golden digests are unchanged):

- `internal/state/rules5.go`: the policy field, the schedule (`CommitteeOn`, `EpochOf`, `LeaderOf`, `TermEnd`,
  `EndsTerm`, `EpochEndRound`), the tick rule, `epoch.end`, `host.exit` under a committee (the handoff, skips by the
  quorum including tenure + 2, the takeover round), `policy.set` of the committee (restarting the term when it changes
  the schedule), a `host.move` to the host conflicting; 42 vectors in `committee_vectors_test.go` for each rule and
  refusal, and the red team's in `redteam_vectors_test.go`.
- Host: `epoch.end` at the term's end after reading the relay, drand read every interval, forced inclusion in `Import`
  (refusing to take over without reading the relay), `Retire`.
- Standby: a takeover at each turn (`promoted` records the tenure), the tenure it handed on retired, the takeover's
  round named where the rules ask.
- Bridge: the `handoff` findings (overstay, stalled handoff), a relayed message waiting until a final checkpoint covers
  it, the rotation's exit targets, skip notices, the forced inclusion check, a pending message and relay entries kept
  waiting across a frozen handoff (it refuses everything for now, not for good), the replica kept when the base is all
  of it.
- Relay: a skip's notice decides, by the `handoff` leaf its proof carries; a tenure with no tick of its own is
  followed by proofs against the newest tick before it; a standby's `host.move` of the next tenure is kept past the
  per-key and per-mailbox limits, one a standby a tenure.
- Bridge and standby, after the red team: a move notice's own base is followed once it holds the frozen log, and the
  incoming member announces at its cosigned copy, so entries the old host logs after `epoch.end` don't hold the
  handoff up.
- End to end: `TestCommitteeRotates` (three hosts through five tenures while two members post),
  `TestCommitteeSkipsAMemberThatIsDown`, `TestChaosCommitteeForcedInclusion` (a leader withholds a member's post; the
  next leader logs it right after its `host.exit`), `TestCommitteeForcedRunLogsTheRelaysCopiesAsTheyAre` (a copy of the
  withheld vote with its swarm metadata written another way reaches the relay first; the run logs the copy as the relay
  holds it, and no bridge raises a dispute or an omission),
  `TestChaosCommitteeCensoringSuccessorIsCaught` (the next leader leaves it out too; every bridge raises the omission at
  the run's first entry and the members exit past it) and `TestChaosCommitteeLeaderThatWontHandOff` (a stalled leader is
  left by an exit to the next member in rotation).
- The silent-winner skip: bridges find the winner silent (`silentWinnerLocked`), post and sign a notice of tenure + 2
  from the frozen log (`progressExit`, `postNotice`), take one whose base note the host before a late winner signed
  (`baseNoteLocked`, `noteKey`), and sign no skip once a notice not the winner's shows it served
  (`servedNoteLocked`), fetching the winner's log from that notice's target; the
  relay keeps the skip beside the winner's decision (`Skip`, `decideSkip`), refuses a skip whose post doesn't prove
  the `handoff` leaf, follows whichever target serves first, and after following a late winner takes a skip from its
  base under the previous host's key (`Prior`). `TestChaosCommitteeSkipsASilentWinner` runs it end to end (a standby
  that wins the relay for its turn and never imports, with the `faults` build's `Standby.Silent`), and
  `TestChaosCommitteeFollowsASkipPastALateWinner` has the winner serve once two of four voters signed the skip: every
  member follows it, its own handoff stalls behind the skip, and the members sign the skip from the frozen log and end
  on its target; five relay tests cover the skip, the late winner both ways round, and the evidence rule.
- Forced inclusion in the relay's order (`checkForcedLocked`), at the run's first wrong entry rather than the new
  host's first clock entry; `TestForcedInclusionFollowsTheRelaysOrder` has a log that holds two forced messages in and
  out of the relay's order.
- A handoff that no other member answers goes back to the outgoing host: the rules take a quorum-signed exit to it
  during a handoff (vectors `handoff/the outgoing host …`), bridges name it last (`exitTargetsLocked`), the relay
  takes it (`movingAtBase`), and its standby retires the frozen tenure and imports the next (`promote`); bridges name
  and sign it only once the claim window counted from finality passed (`backToHostLocked`). Every bridge
  raises a `STANDBY` alarm naming the member that didn't take over once a handoff stalls, resolved once a host serves
  (`handoffAlarmLocked`). `TestCommitteeOfTwoHandsTheLogBack` stops the incoming member of a two-member committee: the
  alarm is raised, the log goes back to the host in about six seconds (`handoff_rounds` is four), and the alarm is
  resolved; `TestRelayFollowsAHandoffBackToTheHostItLeaves` checks the relay. A handoff something else holds up raises
  a `HANDOFF` alarm naming it instead (`handoffHeldLocked`, `clearedAt`):
  `TestCommitteeBlamesTheRelayForAHandoffItHoldsUp` takes the only relay down across a handoff, and
  `TestCommitteeExitBelowAFrozenLogIsNoFork` the witness, as a soak's chaos did; neither names the incoming member.
  `TestCommitteeBlamesARelayThatRefusesPosts` has the relay refuse every post across a handoff while it serves reads,
  as two soaks' backup relay did, and `TestARelayThatRefusesPostsHoldsAHandoffUp` replays both soaks; a member down
  with a healthy relay, or a single refusal, still gets named (`TestAnIsolatedRefusalDoesntHoldAHandoffUp`).
- `oas create --committee <epoch_rounds>[,<handoff_rounds>]` (with `--rules 5` and two or more `--standby`); a
  `committee` in `--policy` below rules 5 is refused rather than ignored. `oas propose policy.set '{"committee":…}'`
  starts, changes or (`{}`) stops one.

- A replica that missed tenures carries each from any committee member's host or copy, checked against the relay's
  decided notice (`carryTenure`, `exitFor`, `carryCap` lifted by `servesCarried`, `fetchCarried` asking every member,
  `relayLoop`'s `maxCarrySteps`), and a restarted standby's host
  holds the swarms it loads until its copy has read the relay (`Config.HoldLoaded`, `Host.Held`, `Host.Release`,
  `Standby.promote`). `TestChaosCommitteeLeaderRestartedTakesItsTurn` stalls and stops the leading member and starts
  it two tenures later; it stops serving its stale tenure and takes its next turn by a handoff.
  [formal/committee/CatchUp.tla](../../formal/committee/CatchUp.tla) models one replica catching up past hosts that
  stopped serving and a rival log. `TestCommitteeMemberCatchesUpAfterSleeping` stops a member's bridge
  through three tenures or more, an exit among them, and opens it again: it follows the current host and posts.

- A bridge compares a standby's cosigned checkpoint with its replica only when the checkpoint is the host's of the
  current tenure (`ownTenure`, the origin a `checkpoint.final` must name). A member that takes the swarm over by an
  exit from a base below the frozen log its copy cosigned as a standby serves that frozen log's checkpoint until its
  copy cosigns one of its own tenure, and it verifies under the key the member hosts with; bridges compared it with
  the new tenure's log at the same size, raised `FORK` and exited an honest host, as a witness outage across a handoff
  did in a soak. `TestCommitteeExitBelowAFrozenLogIsNoFork` runs that end to end, and
  `TestAStandbysCheckpointIsComparedWithItsOwnTenure` checks that a host that signs two checkpoints of one tenure's
  log is still a fork.
- A standby's copy that such a takeover cut back (`Bridge.TakeCut`, `copyOf.cutTo`) cosigns the new tenure from its
  base rather than once its log passes the size the copy cosigned before (until then no copy could be an exit's
  target), scans the new tenure's entries from the base for the files they name (it skipped those below the old size
  and cosigned without them), and drops the files only the old host's entries past the base named (a file no host of
  the new tenure holds kept it from cosigning for good). It cosigns a tenure's checkpoints in growing size only, never
  two of one tenure at one size. `TestCommitteeExitBelowAFrozenLogIsNoFork` checks the first two,
  `TestCommitteeCopyDropsFilesOnlyALeftLogNamed` the third.
- The member whose term froze serves its frozen log, past such an exit's base too, until its own copy follows a later
  tenure. An exit cut a replica back to its base and only then pointed it at the new host, so a catch-up that waited
  on the rebuild, or started before the switch, fetched that log past the base again: in a soak the frozen member's own
  copy did, under the load of every bridge rebuilding at once, then found every checkpoint of the new host a `FORK`
  and its entries against the rules (the swarm still moving to the member the log froze for), followed no later
  tenure, and was skipped at each of its turns after. Going back to the base and following the new host are now one
  step for a catch-up (`repointTo`, `carryTenure`, `truncate`'s `then`). `TestAnExitsCutTakesOnlyTheNewHostsLog` has
  the bridge lose the CPU after its cut (`faultCutPause`) and checks that a host that signs two checkpoints of one size
  is still a fork; `TestCommitteeHostThatFrozeTakesItsNextTurn` runs the soak's case end to end, the frozen member
  taking its next turn, and with `-tags faults` pauses that member's copy after its cut (`bridge.PauseAfterCut`),
  which made the race certain before the fix.

A committee's relay changes only at a takeover, a new relay takes the swarm up at a later tenure from the follow note of
the relay before, and members replace a relay that is lost with the policy's backup by an exit the quorum signs:
[relay-replacement.md](relay-replacement.md).

Left to do:

- A silent **exit** target: a member that an exit's certificate names and that never imports holds the swarm, as
  under rules 4; only a handoff's winner can be skipped (the rules take tenure + 2 only from a handoff's frozen log).
- A winner colluding with a faulty member: a `host.failure` at a base in the winner's log, posted by the member, whose
  target's copy never serves that log, stops the members the winner didn't serve as the winner's own notice would
  (`LateWinner.tla`'s README). Refusing to stop at a notice whose target can't serve the log would need a fact every
  bridge sees alike, which whether a copy answers isn't.
- A signature-free skip by rank (above) and an `oas` command that shows the schedule (who leads when, the current
  term's end) are refinements.

## The model

[formal/committee/Committee.tla](../../formal/committee/Committee.tla): three or four members through several epochs,
one of which may do anything a member can (withhold, overstay, end late, claim and stall, forge notices, import with a
term of its choosing) or be down; the relay ordering notices; witnesses cosigning one history; exits and both skips.
TLC checks one host per tenure, handoffs to the scheduled leader, witnessed handoff bases, no clock past a term, the
two-epoch bound, and that the swarm settles with every message logged under one faulty member; the `silent` and
`late` modes take the faulty member to be a winner that never serves, or serves once the skip is posted, and the
swarm still settles. [LateWinner.tla](../../formal/committee/LateWinner.tla) takes one handoff with the members apart.
Its README has the results and the counterexamples each `*-prefix` config keeps.
