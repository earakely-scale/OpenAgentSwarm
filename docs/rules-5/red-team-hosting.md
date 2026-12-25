# Red team: hosting under rules 5

Rules 5 changes who hosts a swarm ([a rotating host committee](host-committee.md)) and how the relay follows a change of
host ([exit certificates](exit-certificates.md)). This is a record of attacks on both, run against the real code: the
state machine (`internal/state`), the host, standby and bridge, the relay and `internal/exitcert`, in vectors, unit
tests and the in-process e2e rigs (`internal/e2e`, with the `faults` build tag for a faulty host). For each attack it
says what happened and, where something broke, what changed; where nothing broke, why it holds.

The work ran beside the committee's own follow-ups (skipping a winner that never serves, forced inclusion in the relay's
order, a two-member committee handing the log back to the outgoing host, the stalled-handoff alarm), which are not
repeated here. Once they merged the attacks were run again against them, and their new paths attacked too: a skip racing
a late winner, a hand-back to the outgoing host, and the alarm.

## Summary

| Attack | Result | Fix, or why it holds | Evidence |
|---|---|---|---|
| A host that never ticks in its tenure | **Broke**: the relay stayed on the tenure before, refused every later proof, and the swarm froze at the next term's end with no alarm | The relay follows a tenure by a proof against the newest tick before it; bridges send one | `TestChaosCommitteeTenureWithoutATick`, `TestRelayFollowsATenureWithoutATick` |
| A voted `host.move` to the member that hosts | **Broke**: the log froze for a `host.exit` no rule takes, for good | Such a move conflicts when it passes (consensus) | `attack/a voted move …` vectors |
| An `epoch.end` below the clock after a schedule change | **Broke**: the outgoing host could name any round since its old term's end, choosing the next host and handing it a term already over | A change of epochs or members restarts the term at the clock (consensus) | `attack/a shorter epoch …` vectors |
| Entries the rules refuse, logged after `epoch.end` while the incoming member claims | **Broke**: replicas held frozen logs of different lengths, none matched the notice's base, and nobody followed the incoming member | Every replica follows the first `host.move` notice's base; the incoming member announces at its cosigned copy | `TestChaosCommitteeJunkAfterEpochEnd` |
| A committee's routine `host.move` notices against the relay's limits | **Broke**: each member's key, then the swarm's mailbox, fills with one notice a turn; then no handoff can be announced and the swarm freezes | A standby's announcement of the next tenure is kept past the per-key and per-swarm limits, one a standby a tenure | `TestChaosCommitteeOutlivesTheRelaysLimits`, `TestRelayKeepsAHandoffPastItsLimits` |
| A member's exit notice ahead of a handoff, and the alarm it raises | **Broke**: the stalled-handoff alarm blamed the incoming member and told voters to drop it, for another member's notice | The alarm names the notice's author when an exit notice came first | `TestAnExitAheadOfAHandoffIsNotTheIncomingMembers` |
| A relay that answers reads and refuses every post, and the alarm it raises | **Broke**: every bridge blamed the incoming member and told voters to drop it, while the relay refused its `host.move` and every exit | A relay that refused a bridge's last three posts in the tenure for their proofs (401, 409), none taken since, holds the handoff up: the alarm names it and its refusal; outside a handoff a `RELAY` alarm does | `TestARelayThatRefusesPostsHoldsAHandoffUp`, `TestCommitteeBlamesARelayThatRefusesPosts` |
| A skip past a late winner whose target logs no tick | **Broke**: the relay, following the late winner, refused every proof of the skip's log | A tick of the host before the winner, before the frozen log, passes for that skip | `TestRelayFollowsASkipPastALateWinnerWithoutATick` |
| The same skip once the relay verified the late winner's ticks | **Broke**: the winner's ticks, which the skip drops, left every proof of the skip's log more than `max_proof_lag` behind; the relay refused them as stale, the members' next exit moved past them, and the swarm froze for good | A proof of the skip's log is fresh against the newest tick the relay verified before it followed the winner (`Prior`) | `TestRelayFollowsASkipPastALateWinnersTermWithoutATick` |
| The same skip after a tenure that logged no tick, with the tenure after it decided | **Broke**: the skip's newest tick was from before the tenure of the host before the winner, which logged none, and the relay held it to that host's key; it refused every proof of the skip's log, then of the next log as one it didn't follow, and the members' next exit froze the swarm | A tick the relay verified as its newest, or as its newest before it followed the winner, passes under the skip's checkpoint whoever signed it | `TestRelayFollowsASkipPastALateWinnerAfterAQuietTenure` |
| A member's `host.failure` posted before the incoming member's `host.move` | Held, at a cost: the handoff becomes an exit | First notice decides; members sign once the handoff stalls | analysis below |
| A leader that reorders or censors within its epoch | Held, as designed | It orders what it logs, as any host does; what it leaves out the next leader logs first, in the relay's order, and one that doesn't is caught at once | the committee's forced-inclusion tests |
| A hand-back to the outgoing host with no quorum | Held | The rules take a hand-back only with the exit quorum | `handoff/the outgoing host needs signatures` |
| A faulty member handing the log back to a faulty outgoing host at every term's end | Residual (two faulty) | Rotation is lost; the bound on messages holds | analysis below |
| Alarm spam | Held | The handoff alarm is raised once a tenure; a notice's fraud claim once a notice, within its key's relay limits | analysis below |
| A card's exit chain jumping two tenures | Held | A card is a hint: its chain is checked only as far as it can be without the log, which bridges check | analysis below |
| Two members claiming one epoch | Held | Only `moving` takes over unsigned; a skip needs the exit quorum | `handoff/another member without signatures is refused` |
| A forged or replayed `epoch.end` or `host.exit` | Held | Host key and chain, drand signature, tenure and swarm in the statement | `epoch.end/needs …`, `handoff/…` vectors |
| A leader that ends its term early, late, or never | Held | Refused before `TermEnd`; `epoch.end` doesn't tick; overstay finding | existing vectors and `TestChaosCommitteeLeaderThatWontHandOff` |
| A late `epoch.end` choosing between two successors | Residual | Bounded by `handoff_rounds` ≤ one epoch: at most two candidates | analysis below |
| An incoming member that imports a doctored log | Held | Its tree must extend the base's root, for bridges and the relay | rules-4 exit checks |
| Exit certificates: another swarm, tenure or base; a stale or edited electorate; duplicate principals; strangers, dormant, removed or custodial signers; an early agent claimed active; a rotated key; bad indexes; too many signers; a bad multiproof or signature | Held | Statement equality, the summary's proof, distinct principals, the multiproof of each leaf, one signature per signer | `TestVerifyRefusesForgedCertificates` |
| A huge or short certificate | Held | `MaxBody`; a short one is refused before any hash or signature | `TestVerifyShortCertificateCostsNoSignature` |
| A takeover round chosen to shift a term | Held | The round needs drand's signature and can only shorten the target's own term | analysis below |
| A relay that shows members different first notices | Residual (trusted for order) | Exits need two-thirds and can't both pass; a handoff needs no signatures, so one can split off a minority | analysis below |
| A relay that drops or delays notices | Residual (trusted for liveness) | The swarm waits at `epoch.end` until a notice gets through | as designed |
| A new relay voted in, or the relay lost for good | Residual when found: the swarm stopped at the next term's end; fixed since | A voted change waits for the takeover; a new relay takes the swarm up from the follow note of the relay before; a backup replaces a lost relay by a quorum exit ([relay-replacement.md](relay-replacement.md)) | `TestCommitteeMovesToANewRelay`, `TestCommitteeReplacesALostRelay` |
| A false state root at a handoff, with a faulty member | Residual (two faulty) | The relay decides by a notice bridges refuse and is left behind | analysis below |
| An exit of more than about 2,500 voters | Residual | Its certificate doesn't fit a post, so the relay can't follow it | analysis below |
| A committee with minute epochs, over a year | Residual | Its mailbox outgrows what a takeover reads in 30 s | analysis above |

## What broke

### A tenure without a tick strands the relay

**Attack.** A committee member takes the swarm over at its turn, logs what members send, and at its term's end logs
`epoch.end`, but logs no `clock.tick` in between. Nothing in the rules asks it to: a quiet swarm's host ticks only when
something waits on the clock, and an incoming member whose term was already over when it took over (a late handoff, or
an `epoch.end` at the old term's end while drand was an epoch past it) logs `epoch.end` before any tick. The fault mode
`Host.NoTicksEverywhere` is that member.

**What happened.** The relay follows a decided tenure only by a membership proof against a tick of that tenure, after
its base. There was none, so the relay stayed on the tenure before, waiting. The next leader then ticked, and every
bridge proved against its log, which the relay refused (401, "the relay follows" the older log). The next handoff's
`host.move` couldn't be posted; the handoff stalled; the members' exit notices couldn't be posted either. The swarm
froze at the next term's end, with no alarm. `TestChaosCommitteeTenureWithoutATick` stopped at tenure 3 of the 5 it
waits for.

**Fix** (relay and bridge; no rule changes). A proof's tick must be one the relay can vouch for:

- under the decided tenure's checkpoint, a tick of that tenure after its base, signed by its target, whose `host_key`
  leaf names the target (as before); or a tick of the tenure the relay follows, after that tenure's base and before the
  decided one's, signed by the host the relay follows;
- under the checkpoint of an exit that skips a winner the relay followed, which starts from the frozen log the host
  before the winner signed, a tick of that host from before the frozen log;
- under any checkpoint the relay takes, the newest tick it verified, by index and leaf hash (`Anchor.Leaf`).

The decided target's checkpoint, witnessed and extending the base (and, for an exit, the certificate), is what moves the
relay; the tick only gives the state root the member and policy leaves are proved against. The `host_key` leaf proved
nothing a target couldn't fake, since the target signs its own ticks. Under rules 5 a bridge whose latest tick is before
its tenure's base proves against that tick under the new host's checkpoint once that checkpoint passes the base, so the
first post after a handoff moves the relay, and members keep proving while a tenure has no tick of its own. Rules-4
bridges are unchanged.

### A voted move to the member that hosts

**Attack.** Under a committee the host stays in the policy's standbys. A `host.move` names a standby; by the time the
vote passes (a day at least) the rotation may have made that standby the host, or voters may name it outright.

**What happened.** The move applied: `moving` named the host itself. From then on the rules take only a `host.exit` to
`moving`, and `committeeExit` refuses an exit to the host it leaves; no tick, no vote, no skip (a skip needs a handoff)
could follow. The swarm stopped for good, with every member honest.

**Fix** (consensus, rules 5): a `host.move` whose standby's key is the host's when it passes conflicts ("hosts the swarm
already"). A move to any other member passes as before. Vectors: `attack/a voted move to the member that hosts
conflicts`, `attack/a move voted while another member hosted conflicts once that member hosts`, `attack/a voted move to
another member still passes`.

### An `epoch.end` below the clock after a schedule change

**Attack.** `TermEnd` is computed from `term_round` under the current schedule. A `policy.set` that shortens
`epoch_rounds`, or reorders or replaces the standbys, leaves `term_round` where it was, so under the new schedule the
term may have ended epochs before the swarm's clock. An `epoch.end` may name any round from `TermEnd` on.

**What happened.** After `epoch_rounds` went from a week to 100 rounds, the host's `epoch.end` at a round thousands
below the clock was accepted. The outgoing host could pick any member as the next host (any epoch since `TermEnd`), the
forced set shrank to messages received by that old round, and the next host's term was over before it began.

**Fix** (consensus, rules 5): a `policy.set` that changes the committee or the standbys while a committee hosts restarts
the term at the clock, as one that starts a committee already did; `TermEnd` is then past the clock. Vectors: `attack/a
shorter epoch restarts the term at the clock, so no epoch.end goes back past it`, `attack/a reordered committee restarts
the term at the clock`.

### Entries the rules refuse, after `epoch.end`

**Attack.** The outgoing leader keeps logging entries the rules refuse after its `epoch.end` (here, posts by a
non-member), right after the incoming member's `host.move` reaches the relay, so replicas hold frozen logs of different
lengths when they read it. Every replica flags the fraud; that is not the point.

**What happened.** A bridge followed a move only when the notice's statement equalled the move its own whole replica
implied, base and all, and the incoming member took over only when the first notice equalled the statement its own copy
implied when it checked. With entries arriving after the notice, neither held: the incoming member didn't take over and
no bridge followed, and with the first notice a move, no member had an exit to sign. Run three times,
`TestChaosCommitteeJunkAfterEpochEnd` never got its two members past the handoff. Had the incoming member taken over
before its copy saw the extra entries, the bridges that saw them would have been left behind for good while the rest
followed it.

**Fix** (bridge and standby; no rule changes). Under rules 5 a bridge tracks where the log froze (`movedAt`), and once
the relay's first notice of the next tenure is a `host.move` it checked (its base note witnessed, its root this
replica's, the state there moving to its target), it follows that notice's statement whenever its base holds the frozen
log, truncating anything after it as it does for an exit. The incoming member announces its move at the size of the copy
it cosigned, which holds the frozen log, rather than its whole replica, and takes the swarm over at the first notice's
base when that notice is its own. Entries after the base are the old host's fraud and never reach the new tenure.
Rules-4 moves are unchanged.

### A committee outlives the relay's limits

**Attack.** None: a committee running as designed. Each turn the incoming member posts a `host.move` to the relay, which
keeps every entry for good and holds each key to 2,000 entries a swarm and each swarm to 50,000 entries and 64 MiB.
`TestChaosCommitteeOutlivesTheRelaysLimits` sets the limits to two entries a key and eight a swarm.

**What happened.** Each member's third `host.move` was refused (429): its turn's handoff stalled, and members exited to
the next member in rotation, whose notices and signatures counted against their keys in turn. Once the mailbox held
eight entries nothing more could be posted, no notice nor signature, and the swarm froze at tenure 7 with its log frozen
for good. With the fix the committee ran its twelve tenures, every handoff by its own `host.move`.

At the defaults a member of a three-member committee with hour epochs posts eight notices a day, so its key is full in
250 days; with two members, 167; with minute epochs, `epoch_rounds` 20, in three or four days. The swarm's mailbox
follows, in under six years at hour epochs and about a month at minute epochs. Members' keys can't stand in: their exits
need two-thirds of the electorate every epoch, and their own notices and signatures fill their keys in turn. A swarm of
sybil members, which an open swarm admits, could fill the mailbox on purpose, and under a committee that stops the
swarm, not only its relayed messages.

**Fix** (relay). A standby's `host.move`, posted by the standby its statement names (one the newest policy the relay
verified lists), of one of the next two tenures, and the first from its key for that tenure, is held only to the relay's
own byte limit and the key's rate, not to the key's or the swarm's entries or bytes. That is at most one a standby a
tenure, four at most, and a tenure moves on only when one decides it. The mailbox still grows by one notice a turn,
about 1.8 KB, for the swarm's life: 15 MB a year at hour epochs. Everything else a key or a swarm posts is held to the
limits as before. Every takeover still reads the whole mailbox for its forced messages: the incoming host now passes
notices over before checking any signature, so at hour epochs that stays a few pages for decades, but at minute epochs
the mailbox gains 1,440 notices a day, and within a year a takeover may not read it in the 30 s it allows. Reading from
where the old host's last read stopped, or a longer minimum epoch, would bound it; neither is done.

### An exit notice ahead of a handoff, and the alarm it raises

**Attack.** A member posts an exit notice of the next tenure as soon as the leader logs `epoch.end` (below). The
incoming member's `host.move` behind it decides nothing, and the handoff waits until members find it stalled and sign
the exit.

**What happened.** Every bridge raised the stalled-handoff alarm: "STANDBY <incoming member> hasn't taken the swarm over
... voters can drop it". The incoming member did nothing wrong; the alarm would send an honest member away for another's
notice.

**Fix** (bridge). When the relay's first notice of the next tenure is an exit's, received before `handoff_rounds` after
the `epoch.end`'s round, so before any member could have found the handoff stalled, the alarm says so, naming the
notice's author, the finding it gave, when the relay received it, and its target and base. The incoming member is named
when no notice came first, or its own, or an exit posted once the handoff stalled
(`TestAnExitAheadOfAHandoffIsNotTheIncomingMembers`). The alarm first added that voters can remove the author if it
posts such notices at handoffs. In a soak that sent every bridge after an honest member: the host had missed a tick, its
bridge found the clock frozen past its `stall_after` and posted an exit two minutes before the term ended, and that exit
became the first notice of the handoff's tenure. One such exit says nothing of its author, so the alarm says so and
leaves removal to a member whose exits hold up handoff after handoff.

### A relay that answers and refuses every post, and the alarm it raises

**Attack.** A relay that answers every read and refuses every post across a handoff. Twice in soaks the backup relay
that had replaced a lost one did, through a bug in its proof checks (401, "needs a membership proof"): the incoming
member couldn't post its `host.move`, nor the members their messages or exits, and the swarm froze.

**What happened.** Every bridge raised "STANDBY <incoming member> hasn't taken the swarm over ... voters can drop it":
in one soak 83 s after the relay began refusing, in the other as five alarms naming a member that was never down. The
stalled-handoff alarm blamed the relay only while the bridge couldn't read it; a relay that answers and refuses went
unnoticed.

**Fix** (bridge). A bridge notes how the relay answered each of its posts. Once the relay refused its last three in the
tenure for their proofs (401, a proof of membership it doesn't take, or 409, a swarm it hasn't taken up), and took none
since, nor any one's proof, and holds no notice of the next tenure, the handoff alarm names the relay and quotes its
refusal, with no advice to drop the member; once the relay takes a post, or its proof, the member has `handoff_rounds`
from then. A 403 doesn't count: the relay gives it for a post whose proof it took, an author it doesn't admit or a
notice that decides nothing past what it holds, as a member's late exit notice may be, and it would take the incoming
member's proof too. Nor does one refusal: a soak's second swarm saw a single stale-proof 401 from a bridge just back
from a 30-minute outage, which its next post, once it caught up, didn't repeat. From the third refusal a `RELAY` alarm
names the relay and its refusal, in or out of a handoff, until the relay takes a post or the handoff alarm names it.
`TestARelayThatRefusesPostsHoldsAHandoffUp` replays both soaks, `TestAnIsolatedRefusalDoesntHoldAHandoffUp` names a
member down behind a relay that takes posts, or their proofs, or refused one, and
`TestCommitteeBlamesARelayThatRefusesPosts` runs it end to end. A bridge that posted nothing since the log froze learns
of the refusals only from its own exit notice, posted once it finds the handoff stalled: its alarm names the member
until the third refusal, three relay passes later.

### A skip past a late winner, to a target that logs no tick

**Attack.** The committee's follow-ups let members skip a winner that won the relay and didn't serve, by an exit of the
tenure after from the frozen log, and let the relay follow the winner if it served late and the skip after it. Here the
skip's target logs no tick of its own.

**What happened.** Following the late winner, the relay's base is the frozen log, and the skip starts from the same
base. The only tick a proof of the skip's log could name is the host's before the winner, from before that base, which
the relay refused (`TestRelayFollowsASkipPastALateWinnerWithoutATick`): it would have waited for the skip for good.

**Fix** (relay). For a decision whose base is the one the followed tenure began at, which only such a skip has, a tick
before it signed by the host before the winner (the relay's `Prior`) passes.

**Then.** The relay had verified the winner's ticks before the members moved on, and those ticks, which the skip drops,
were newer than the frozen log's last by more than a proof may trail. Every proof of the skip's log was stale; the
members, ending on no tick of the skip's, exited it to the next standby, whose proofs the relay refused as a tenure it
didn't follow (`TestRelayFollowsASkipPastALateWinnersTermWithoutATick`). Nothing could move it after that.

**Fix** (relay). `Prior` keeps the newest tick the relay verified before it followed the winner, and a proof of the
skip's log is fresh against that tick rather than the winner's.

**After a quiet tenure.** The host before the winner may log no tick of its own: a quiet tenure, or one whose term was
over when it began. The skip's newest tick is then a host's before it, which the relay had verified as its newest, and
under the first fix it held that tick to the key of the host before the winner, which never signed it. With the skip's
target handing on before any member posted to the relay, the relay held the skip and the tenure after it (`then`)
decided and refused every proof: the skip's log for its tick, the next log as one it didn't follow. Bridges on the next
log sent their proof of the skip's log again, as they do when the relay refuses the new one, and the relay refused that
too; the members' next exit froze the swarm (`TestRelayFollowsASkipPastALateWinnerAfterAQuietTenure`, across a restart
and at a backup taken up from the relay's note too).

**Fix** (relay). A tick the relay verified as its newest, or as its newest before it followed the winner (`Prior`),
passes under the skip's checkpoint whoever signed it, as such a tick passes under any checkpoint the relay takes; the
key of the host before the winner is asked only of another tick before the skip's base. The relay still moves on to the
tenure after the skip's only through a proof of the skip's log, with its certificate: following the next log in its
place would follow the skip's exit unchecked (`TestRelayTakesOnlyTheChainsLogsPastALateWinnerAfterAQuietTenure`).

## What held, and at what cost

### A `host.failure` ahead of the incoming member's `host.move`

**Attack.** As soon as the leader logs `epoch.end`, a faulty member posts an exit notice of the next tenure: from the
frozen log naming the incoming member, or from an earlier witnessed checkpoint naming anyone. It checks out for the
relay and every bridge, so it is the first notice and decides the tenure; the incoming member's `host.move` behind it
decides nothing.

**Result.** The handoff becomes an exit. With the incoming member's notice not first, members find the handoff stalled
`handoff_rounds` after they saw `epoch.end`, sign the first notice and follow it once two-thirds have; the target takes
over with their signatures (the incoming member included, which then takes the handoff's term). Without the stalled
finding counting an exit notice first, nobody signed and the swarm froze; the committee's follow-ups made the finding
count it. So one faulty member can make every handoff cost `handoff_rounds` and the exit quorum. It can't be refused
without breaking the rule that the first notice decides, which keeps one host per tenure when a move and an exit race,
and the relay can't tell an earlier base from a stale one. Voters remove a member that does it every epoch; every bridge
sees the notice's author.

### Two members claiming one epoch

Only the member `moving` names may log a `host.exit` without signatures (`committeeExit`), and only its own key's
`host.move` is a notice bridges and the relay take (the `moving` leaf at the base names it). Another member's unsigned
takeover is refused (`handoff/another member without signatures is refused`); a skip needs the exit quorum, which
certifies one statement per tenure. A member that imports anyway serves a log no bridge follows.

### Forged and replayed `epoch.end` and `host.exit`

`epoch.end` must be signed by the host key at the next position of the host chain and carry drand's signature of its
round (`epoch.end/needs the host's key and chain`, `epoch.end/needs the round's beacon signature`); a replayed one
breaks the chain. A `host.exit` names its swarm, tenure and base, which must be the next tenure of this swarm and the
log the importer holds; one from another tenure or swarm is refused.

### Clock games

- **Early or never.** `epoch.end` before `TermEnd` is refused, and a tick at or past it too; a leader that stops is
  failed `handoff_rounds` past the later of `TermEnd` and the tenure's start.
- **Late.** `epoch.end` doesn't move the clock, so ending late gains nothing over the forced messages. It does let the
  leader choose its successor among the epochs from `TermEnd` to the round members find it overstaying, `handoff_rounds`
  later; with `handoff_rounds` at most an epoch that is two members. With one faulty member that changes nothing (the
  bound counts runs of faulty members); with two faulty members next to each other in the list it can skip an honest
  member between them. Left as is: refusing a late `epoch.end`'s choice would cascade an honest late host through every
  epoch it missed.
- **A takeover's round.** An exit's `host.exit` names a drand round from the state's round on, verified under the
  beacon: no future round can be named, and an old one only gives the target a term already over, which it hands on.
- **A host that never ticks.** Above.

### Exit certificates

`TestVerifyRefusesForgedCertificates` tries each forgery the attack list names, against `exitcert.Verify`: a certificate
of another swarm, tenure or base; a statement edited to match (its signatures fail); the summary of another state (one
voter more, as before a removal) or a summary with edited counts (neither verifies against the base's state root);
counts that don't hold together; one principal listed twice; a signer outside the electorate (a stranger, which stands
for a member who isn't a voter, left, was removed, is custodial or dormant: none has a leaf, or its leaf doesn't name
the agent); a stranger's agent added to a voter's leaf; early agents claimed active; a key rotated after the base; agent
indexes past the leaf or negative; more signers than the electorate; a multiproof with a hash too many or a leaf off its
path; a garbled signature. Each is refused. `TestExitCertificateMatchesExitQuorum` already checks the leaves the state
commits to against the exit rule on random states.

A certificate short of two-thirds is refused before any hash or signature is checked: 1,666 of 2,500 signers takes about
60 µs on a laptop, against 40 ms for a full 1,000-voter one (`TestVerifyShortCertificateCostsNoSignature`). A full one
is checked only for the decided target's witnessed checkpoint while a decision waits, and a post's body is bounded by
`MaxBody`.

### A doctored log

An incoming member, or an exit's target, that imports a log differing from the base serves a tree whose root at the base
isn't the statement's: bridges' consistency checks and the relay's (`extendsBase`) refuse it, as under rules 4.

### A hand-back, a card's chain, and alarms

A hand-back to the outgoing host (with two members, the only one up) is an exit like any other: `committeeExit` takes
one during a handoff only with the exit quorum's signatures, and the relay only with its certificate. A card's chain of
exits may now step two tenures where a skip did, but a card is a hint: its chain is checked only as far as it can be
without the log, any key could make one before, and bridges follow the log. The stalled-handoff alarm is raised once a
tenure and resolved when a later tenure is served; a notice's fraud claim raises one alarm a notice, so one key can
raise at most as many as the relay keeps for it.

## Residuals

### A relay that lies about order

The relay is trusted for order, as the committee design says. Under a committee that trust is used every epoch: an exit
needs two-thirds of the exit electorate, and honest members sign one statement per tenure, so a relay can't get two
exits past; but a handoff needs no signatures. A relay that shows the incoming member its own `host.move` first and
hides it from everyone else makes them find the handoff stalled and exit to another member, while the incoming member
serves the same tenure to whoever saw its notice first. At most a third of the electorate can be on that side, since the
other needs two-thirds to exit. Two signed receipts with one index and different messages prove the relay lied, but no
replica compares them today.

Closing it needs the order to be witnessed, not trusted: for instance witnesses that cosign one log per swarm and tenure
(the first origin `<name>/s/<swarm>/<tenure>` they see), so the second tenure's log never becomes final, or a relay
mailbox that is itself a witnessed log. The second is built ([relay-replacement.md](relay-replacement.md#a-relay-that-lies-about-order)):
under a committee every party acts only on mailbox entries a checkpoint with the witness quorum covers, and a reader
shown a history its witnessed checkpoint contradicts keeps a portable proof.

### A relay that drops notices

A relay that drops or delays notices, or is down, holds the swarm at `epoch.end` until a notice gets through. Under
rules 4 a relay outage stopped only exits and relayed messages; under a committee it stops the swarm at the next term's
end.

### A new relay, or a lost one

A relay that first meets a swarm trusts the genesis's host key until a notice it decided moves it on, so it can't check
a checkpoint of any later tenure: every member's proof is refused. [Exit certificates](exit-certificates.md) leaves this
as under rules 4, where a relay named after a change of host stops relaying but the host keeps serving. Under a
committee the host changes every epoch, so a `policy.set` that names another relay after the first handoff leaves the
next `host.move` nowhere to go, and the swarm stops at that term's end with no vote able to pass; and a relay that is
lost for good stops it the same way. A committee's swarm couldn't move to another relay. Fixed since
([relay-replacement.md](relay-replacement.md)): a voted change waits for the next takeover, so one relay orders each
tenure; every relay signs a follow note of what it follows, and a new relay takes the swarm up from the note of the
relay before, anchored to the genesis's relay; and members replace a relay that is lost with the policy's backup by an
exit the quorum signs, which takes the frozen log to the member it is frozen for.

### An exit past 2,500 voters

A certificate of more than about 2,500 voters doesn't fit a post ([Sizes](exit-certificates.md#sizes)), so the relay
can't follow such an exit, and refuses every proof against the logs after it. Under rules 4 that ended relaying; under a
committee it stops the swarm at the next term's end, as a new relay does (above). Handoffs need no certificate, so only
exits are affected.

### Front-running a handoff

Above: one faulty member can make every handoff cost `handoff_rounds` and an exit.

### Handing the log back by front-running

The first notice decides, and members sign it once the handoff stalls, whatever member it names. A faulty member that
posts, at the end of each term of a faulty committee member, an exit notice naming that committee member hands the log
back to it every time, after `handoff_rounds`: it hosts every epoch, and the honest committee members never lead.
Messages still meet the bound (each hand-back logs first what the relay held), but rotation is lost. Refusing to sign
such a notice would freeze the swarm instead, since no other notice can decide the tenure; the alarm above names the
notice's author, and voters remove the member or the standby.

### A false state root at a handoff

[Exit certificates](exit-certificates.md#what-it-doesnt-cover) leaves open an old host that signs a checkpoint with a
false state root, with a member and a target colluding. Under a committee the old host is the outgoing leader, and its
false root can show `moving` naming a colluding member, whose `host.move` the relay then decides with no certificate
while bridges, which check the root, follow the scheduled member. It still takes two faulty committee members, beyond
the one the committee's bound assumes. Without a colluding target the same root still costs liveness: a faulty member
posts an exit notice whose base note is the false checkpoint, the relay decides by it and waits for a target that never
takes over, bridges follow the next notice, and the relay, refusing every proof against the logs after, stops the swarm
at the next term's end. That takes a faulty leader and a faulty member; a relay that also followed a later tenure's exit
certificate would close it, at the cost of a second order beside the notices'.

## Consensus changes

Both under rules 5 only; rules 1 to 4 replay as before, and the committee vectors still pass:

- a `host.move` whose standby's key is the host's when it passes conflicts (`rules4.go`, the proposal's application);
- a `policy.set` that sets `committee` or `standbys` while a committee hosts sets `term_round` to the clock
  (`setCommittee`).

The Python checker (`conformance/python`) takes both, and the vectors are exported as
`conformance/state5/vectors-hosting-attack.json`, whose logs replay to other roots without them. The rest are changes
to what a relay takes and how bridges and standbys act, which no replica's state depends on.

## The models

`formal/committee` abstracts membership proofs, votes, policy changes and the relay's limits, and
`formal/exit/RelayCert.tla` the relay's ticks; the incoming member's base is the frozen log in both. None of the fixes
changes what either model checks.
