# Replacing a committee's relay (rules 5)

Under a rotating host committee ([host-committee.md](host-committee.md)) the relay does more than carry messages a host
won't log: its first notice of each tenure decides every handoff, every exit and every skip, once an epoch. The red team
([red-team-hosting.md](red-team-hosting.md), "A new relay, or a lost one") found three ways that leaves a swarm with no
way forward:

- **A committee swarm can't move to a new relay.** A relay that first meets a swarm trusts the genesis's host key, so it
  can check no checkpoint of a later tenure and refuses every member's proof. A `policy.set` that names another relay
  after the first handoff leaves the next `host.move` nowhere to go.
- **Losing the relay for good stops the swarm.** The first `epoch.end` after the relay is gone freezes the log, and only
  a notice the relay decides moves it on; a vote can't pass on a frozen log.
- **A relay can't pick a swarm up at a later tenure.** It follows a swarm from the genesis, or from what it saw.

This document is the design that fixes all three, the rules and code built for it, and the model
([formal/relay](../../formal/relay/README.md)) that checked it and changed it in three places. It also fixes a relay
that shows members different first notices, with a witnessed mailbox, and a follow note that lies about its decision,
checked against that mailbox: designed, modelled and built.

Everything here applies only to a swarm on rules 5 while a committee hosts it. Rules 1 to 4, and a rules-5 swarm
without a committee, replay exactly as before: their vectors and golden digests are unchanged.

## Contents

- [What changes](#what-changes)
- [One relay per tenure: a voted change waits for the takeover](#one-relay-per-tenure-a-voted-change-waits-for-the-takeover)
- [A relay that takes a swarm up at a later tenure](#a-relay-that-takes-a-swarm-up-at-a-later-tenure)
- [Replacing a relay that is lost](#replacing-a-relay-that-is-lost)
- [Membership proofs and the card's chain](#membership-proofs-and-the-cards-chain)
- [Threats](#threats)
- [A relay that lies about order](#a-relay-that-lies-about-order)
- [A follow note that lies about its decision](#a-follow-note-that-lies-about-its-decision)
- [The model](#the-model)
- [Implementation](#implementation)
- [Left to do](#left-to-do)

## What changes

| Area | Before | Rules 5 with a committee |
|---|---|---|
| A voted relay change | Takes effect at the entry that passes it | Waits in `policy.next_relay` for the next `host.exit`, which applies it |
| Which relay orders tenure t+1 | The policy's relay, which may change mid-tenure | The relay the state names during tenure t; it can't change until t+1 begins |
| A relay named after the genesis | Trusts the genesis's host key; checks nothing later | Takes the swarm up from the follow note of the relay before, anchored to the genesis's relay |
| A relay that is lost | The swarm freezes at the next `epoch.end` | The policy's `backup_relay` (or a waiting `next_relay`) replaces it by an exit the quorum signs |
| An exit statement | `swarm`, `tenure`, `base_size`, `base_root`, `target` | May also name `relay`: the replacement, which the takeover makes the swarm's relay |
| A relay's answers | Receipts | Also a signed follow note of what it follows, and 409 when it needs one |

## One relay per tenure: a voted change waits for the takeover

**The rule.** While a committee hosts the swarm before and after it, a `policy.set` that changes `relay` (to another
relay, or `{}` to remove it) doesn't change `policy.relay`. It sets `policy.next_relay`, and the next `host.exit`, of any
kind (a handoff's, a voted move's, an exit's or a skip's), sets `policy.relay` to it and clears it. A change that starts
a committee takes effect at once, as before; one that stops the committee applies a waiting change at once. A genesis
can't set `next_relay`.

**Why.** Every notice of tenure t+1 has its base in tenure t, or at the frozen log that ends it. With the relay fixed
through tenure t, every such notice names one relay in the state at its base, and that relay's first notice decides
t+1 for every member, standby and relay. Applied at once, a change at entry k would leave notices from bases before k
to the old relay and later ones to the new one, two mailboxes and two first notices for one tenure. The model's
`midtenure-prefix` is exactly that: the vote passes between an earlier witnessed checkpoint and the frozen log; the
incoming member, past the vote, posts its move to the new relay and takes t+1 over without signatures; a faulty member
posts an exit to another member from the earlier base to the old relay, which members still behind the vote read
first, sign, and that member takes t+1 over too. With the change staged (`replace-staged`, replicas lagging the same
way) the old relay is the only relay of every notice of t+1.

*Why the takeover, not the vote's close.* The takeover is the one entry every replica agrees begins a tenure, and the
one after which no notice of the tenure before can matter. A close at a tick would put the switch inside a tenure.

*What the old relay does.* It orders tenure t+1, as the state names it: the handoff's `host.move`, an exit, a skip. Its
mailbox holds tenure t's relayed messages, and the takeover's host reads the forced messages from it (below). Proofs
against tenure t+1's ticks name another relay, and it refuses them (403); it is retired from then on.

*What the new relay does.* It takes the swarm up at tenure t+1 from the old relay's follow note (next section) when the
first post reaches it, usually the next incoming member's `host.move` at the end of t+1, and orders t+2 on.

**The forced set.** A takeover owes the swarm the messages the old host left out, from the relay that ordered the
takeover: the relay the state names at the base, or, for a replacement (below), the relay its exit names. The host's
`drainForced` reads that relay, not the one the `host.exit` leaves in the policy, and so does every bridge's check of the
takeover's first entries: after a takeover that applied a voted change, a bridge reads the old relay until it has
checked them, then turns to the new one. Reading the new relay at once, a bridge would never see the messages a
censoring incoming member owed (`TestChaosCommitteeCensorsAcrossARelaySwitch` fails that way). A bridge that can't read
the old relay for a minute gives the check up, with an alarm, and reads the new one.

## A relay that takes a swarm up at a later tenure

**Follow notes.** Every relay signs, for each swarm it follows, a note of what it follows (`GET
/relay/v1/{swarm}/follow`), with its receipts' key:

```text
oas-relay-follow/v1
{"swarm","rules","tenure","host","base","origin","newest","witnesses","quorum","standbys","decided","skip","then","prior","relays","firsts"}
```

the JCS form of the relay's trust: the tenure it follows, that tenure's host, base and log origin, the newest tick it
verified (index, round, leaf hash, the checkpoint that covered it), the witness rule and standbys that tick's policy
names, the next tenure's decision and any skip of it or decision of the tenure after it, and `relays`, the `relay`, `next_relay` and `backup_relay` that
tick's policy names. A decision also records the relays the policy at its base names, from the policy leaf the notice's
post proves there (`base_policy`): the takeover it decides applies a voted change waiting at that base, and the vote
may have passed after the last tick the relay verified, so no tick it holds shows the next relay. It serves the note
with its **pedigree**: the notes it took the swarm up from itself, none for the genesis's relay. On a swarm born on
rules 5, or voted onto a committee since, the note also says `firsts`, each decision names the relay whose notice made
it (`by`) and, once witnessed, claims its place in that relay's mailbox (`witnessed`), and the relay serves the
decision's **evidence** beside the note, and the same of its skip or `then` of the tenure after (`next`) ([A follow
note that lies about its decision](#a-follow-note-that-lies-about-its-decision)).

**Bootstrap.** A post may carry `bootstrap: {"notes": [...], "evidence": {...}, "next": {...}}`: a pedigree and, last,
the note of the relay before, and the evidence of the first notice of the next tenure, and of the tenure after, in a
witnessed mailbox. A
relay that holds nothing of the swarm, or less than the bootstrap shows (an earlier tenure, or the same tenure without
the decision the bootstrap carries), checks it:

1. The first note verifies under the key of the relay the swarm's genesis names, which the swarm id binds.
2. Each later note verifies under a key the note before it names, in `relays` or in its decisions' relays.
3. Every note is of this swarm and of a relay that verified a checkpoint.
4. The last note names this relay so: as the relay or the next relay, or only as the backup; or the post's proof,
   checked under the last note's trust (its host's key, its origin, its witnesses), shows a tick whose policy names it.
   A relay learns ticks only from posts, so a vote that named this relay may have passed after the last tick the note's
   relay verified, and that relay may be lost before a post reached it.

It then holds what the last note's relay held, and follows as that relay would: it takes over that relay's decision of
the next tenure, on a note that says `firsts` only on the evidence that it is the witnessed first notice of that
tenure (below), and moves to that target's log on a proof that extends the decided base, with the exit's certificate
where the decision asks for one. Named as the relay, it decides nothing until it follows a tenure whose policy names it
the relay (`Inherited`); named as the next relay or only as the backup (or by the proof alone), it decides only an exit
that names it, the replacement below (`Replacing`): a next relay is the replacement relay while the relay that orders
the takeover is lost, and decides no notice that relay orders. A relay a rules-5 genesis doesn't name, holding nothing
of the swarm, takes a post on the genesis as before when the genesis's host key checks its proof (a swarm still at its
first tenure), and answers 409 when it doesn't; one taken up from a note that decided nothing answers a proof it can't
place with 409 too, and so does any relay for a proof of a tenure past the one it follows (the tenure its checkpoint's
origin claims, read unchecked; for a relay that orders the swarm, not a proof of the log it decided), so that a bridge
sends a fresher note: a backup a faulty member took up from an old note,
or a relay the voters name again after the swarm left it ([red-team-relay.md](red-team-relay.md)). A relay that orders
the swarm takes a later tenure up only from a bootstrap that carries a note it signed itself at the tenure it follows or
later, so that a relay the swarm left can't take it up onto a log it makes up; and at the same tenure, a backup's own
replacement gives way to the note's decision of the incoming member's move to the same member at the same base, which
the swarm may have taken instead. A swarm that began on rules 4 and voted itself onto rules 5 and a committee is answered
the same way once a post's proof names the committee in its policy leaf: the genesis says rules 4, and a relay that
holds only the genesis can't check the proof, so the leaf is read unchecked, which only turns the refusal (401) into the
request for the note (409) that a bridge sends it on. A swarm still on rules 3 or 4 names no committee and gets 401 as
before. Answering by the genesis's rules alone, a backup named after such an upgrade refused every member's proof with
401 once the relay was lost, and the swarm froze for good (`TestCommitteeUpgradedFromRules4ReplacesALostRelay`).

*A relay that only waits.* A relay taken up from a note that holds no decision its own notice made (Inherited or
Replacing, `waiting`) holds nothing of its own mailbox: only what the note said. It answers 409 to any proof whose log
it can't place (neither the log it follows nor one it decided), whatever tenure the proof claims, and takes the note
that comes with the member's next post up at any tenure, earlier or the same, when the trust it holds can't place that
post's proof and the bootstrap's can. A note signs no time, and any relay of the pedigree may sign one at any tenure of
a log it makes up: a relay lost to the members but still able to post took a waiting backup up at tenure 1000 of such a
log, and no honest note, all of earlier tenures, could take it back, so the backup refused every member for good once
the members needed it ([red-team-relay.md](red-team-relay.md)). A relay that made a decision of its own is taken
elsewhere only as before, and keeps its own decisions across the bootstraps that take it elsewhere, holding the one of
the next tenure again once it is back at the tenure before, with its skip or `then` of the tenure after (`Own`,
`restoreOwn`): the members acted on them in its witnessed mailbox. While it waits it also refuses (403) a notice of a
tenure no later than the one it follows that decides nothing: a member's notice checked against the members' note and
kept after a lie took the relay elsewhere would stand undecided ahead of the decision the relay makes of its tenure once
taken back (`TestAWaitingRelayRefusesANoticeOfATenureItPassed`). Bridges send a relay its own note when that is the note
they keep, and keep no note past their replica's tenure, of their replica's tenure under another log, before the kept
note's tenure or of that tenure under another log, so the note they keep is one a relay can be taken back to the swarm
with. Churn is the cost: a lagging member's post may take a waiting relay back to the note that member holds, and the
next post of a member that isn't lagging takes it on again.

*Why anchored to the genesis.* The relay is trusted for order, and a relay's trust in a swarm is the chain of decisions
it followed. A relay that took the swarm up from any note it was shown would follow any made-up log a faulty member
or host signs: the model's `noanchor-prefix` has a faulty member take the new relay up onto a tenure hosted by a key no
bridge follows, while every bridge follows the incoming member. A note signed by the relay the genesis names, or by a
relay a note so anchored names, carries the same trust the relay before held. The pedigree grows by one note per relay
change, which voters make rarely; 32 relays are allowed.

*Why a note and not a replay of the tenures.* A swarm with hour epochs changes host 24 times a day. Checking each
tenure's `host.exit` from the genesis would cost a relay O(tenures) to take a swarm up, and still not say which of two
valid successors the relay before decided (an unsigned handoff and a quorum exit can both be valid; only the order
decides). The note says exactly that: the decision.

*Why the old relay's decision.* A staged change takes effect at a takeover the old relay decided. The new relay follows
that decision rather than deciding the same tenure again: otherwise two relays would decide it.

**Freshness.** A relay moves to a tenure's log only when a proof of that log reaches it. A committee's every handoff
posts one, the incoming member's `host.move` with a proof against the frozen log, so a relay's note is at most one
tenure behind the swarm and carries the decision of the next. Bridges keep the latest note of the relay they read while
a committee hosts the swarm, or the policy names a relay to come after it (`next_relay` or `backup_relay`), fetching it
each time they read the relay and keeping it on disk (`relay-follow.json`), and fetch it again, when that relay
answers, before they bootstrap the next one.

## Replacing a relay that is lost

**The policy.** `policy.backup_relay` names a relay (`{}` removes it), set by a rules-5 genesis or `policy.set`, at once.
The **replacement relay** is `next_relay` when a change waits, else `backup_relay`.

**The statement.** An exit statement may name `relay`, the replacement relay's note key. The rules take a `host.exit`
whose statement names one only while a committee hosts, and then:

- `relay` is the state's replacement relay;
- the exit carries the exit quorum's signatures, even to the member `moving` names, which needs none for a handoff;
- at a log frozen for a change of host (`moving` set), the target is `moving`, unless the exit skips that member's
  tenure (tenure + 2, as any skip);
- the takeover sets `policy.relay` to it and clears `next_relay`, and `backup_relay` when it was the backup.

The exit signature (`exit.sign`) covers the statement, `relay` included; a statement without it has the same canonical
form as before, so rules-4 signatures and certificates are unchanged. Rules 1 to 4 read no `relay` in an exit or its
signatures.

**Finding the relay lost.** A bridge finds the relay lost for a tenure when the log is frozen for a change of host and
its reads of the relay have failed for `handoff_rounds` (by drand, as every committee deadline). From then until the
tenure moves on it reads and posts to the replacement relay: its relayed messages, its notices and its signatures. It
posts there, if the replacement relay holds none, a `host.failure` of kind `relay`: the next tenure, the incoming
member's cosigned copy of the frozen log as the base, `moving` as the target, the replacement relay's key. It signs the
first such notice there that checks against its replica, once, as it signs any exit (`exit-signed.json`). A `RELAY`
alarm says which relay it found lost and which it turned to. While it finds the relay lost it asks the relay whether it
answers again, and goes back to it if it does: a bridge whose own link failed for a while would otherwise miss the
relay's decision, and going back is safe, since it signs nothing more than it already signed and follows either kind of
`host.exit` the incoming member logs.

**Ordering.** The replacement relay decides by its first notice that names it, as any relay decides; it decides no
notice that doesn't name it, and no relay decides a notice that names another. Two rival replacements of one tenure
can't both take effect: each needs two-thirds of the electorate, and an honest member signs one statement per tenure.
A replacement and the lost relay's own decision can't name two hosts: at a frozen log a replacement names `moving`, the
host the unsigned takeover would give.

**The takeover.** The incoming member's standby takes the swarm over with the replacement's certificate: its `host.exit`
names the relay, and the takeover makes it the swarm's. A standby's copy reads the replacement relay too while the log is
frozen, whether or not the relay answers it, and holds the replacement's certificate once two-thirds signed; it signs
nothing and reads no drand. Every bridge follows the incoming member's `host.exit` at the frozen base of either kind,
handoff or replacement: both are valid for that tenure and give the same host.

**The new relay.** The replacement relay takes the swarm up from the lost relay's last follow note, which every bridge
kept, the first time a member posts to it. It inherits that relay's decision, so it can follow the swarm to the frozen
log, decides the replacement, and follows the incoming member's log only with the replacement's certificate. Once
following it, it is the swarm's relay and orders the tenures after; it also takes proofs against ticks from before that
takeover, whose policy named it the backup.

*An inherited exit.* The lost relay's decision of the next tenure may be an exit a member posted from an earlier base,
the first notice of that tenure, that never gathered the quorum: the host went on, the log froze for `moving`, and the
relay was lost. The members that find it lost sign the replacement instead, as the model's replacement relay decides by
its first replacement whatever the lost relay decided. So the first replacement that names the backup decides the
tenure in place of an inherited exit, which needs the quorum's certificate as the replacement does; an inherited
handoff's move, which needs none and names the replacement's target at its base, stays the decision. Should the exit
gather the quorum after all from signatures carried to the backup, the backup follows its takeover by its certificate,
as any carried exit (below): two statements of one tenure can't both gather it. Keeping the inherited exit instead, a
backup refused every proof of the incoming member's log when the exit named that member too, since both take one log
origin and the proofs didn't extend the exit's base, and the swarm froze at that member's term's end
(`TestCommitteeReplacesALostRelayWhoseFirstNoticeWasAnExit`). The backup's own decision of a tenure is never replaced:
it replaces only a decision it took over from the lost relay's note, whose notice its mailbox doesn't hold. On a swarm
born on rules 5, the decision it takes over is one the bootstrap's evidence shows was the lost relay's witnessed first
notice of the tenure, or that notice in place of one that wasn't
([A follow note that lies about its decision](#a-follow-note-that-lies-about-its-decision)); from an older note, the
note's word.

*A takeover shown by its certificate alone, twice.* A relay checks a post's proof against what it held when the post
came in, outside its lock, so two posts in flight together are checked against the same trust. A takeover a proof shows
by its certificate alone (the carried exit's, or the replacement's at a backup that holds no decision of it) moves the
relay only while it is still the next tenure: a second post's proof of the same takeover, checked before the first
moved the relay on, would follow it again and undo the decision the first post's notice had made of the tenure after,
and the second notice would decide that tenure too, against the first notice in the mailbox that every member takes. The relay would then hold a decision no
member follows, which it keeps across restarts since the notice is its own, and refuse every later log.

*A restart, and a verdict that went stale* (the model's `backup-wedge-prefix` and `backup-behind-prefix`). A restart
drops a decision whose notice the relay's mailbox lacks, as a crash between saving the decision and appending its notice
leaves it; it keeps one it took over from the note it took the swarm up from, whose notice is in the lost relay's
mailbox, and a winner's served mark, skip or next tenure that note gave, and the witnessed first notice it took up in
place of that note's decision, which its evidence names ([A follow note that lies about its
decision](#a-follow-note-that-lies-about-its-decision); `TestRelayKeepsTheFirstNoticeItInheritedAcrossARestart`). Dropping those too, a backup restarted after
taking up the incoming member's move let a replacement decide the tenure in its place, and refused for good the log the
move began, which carries no certificate. And a post checked against an inherited exit that gathered the quorum, and
kept after the replacement decided the tenure in its place, moves the backup to the exit's target as a carried takeover
would: its proof showed the takeover by the quorum's certificate, checked against the state root at its base, and two
statements of one tenure can't both gather the quorum. Dropping it, the backup could still be before that tenure when
the swarm took the one after, and no proof places a relay two tenures behind.

*Why a quorum, when the target rule already keeps one host.* The model's `replace-noquorum` passes without it: naming
`moving` is what keeps one host per tenure. The quorum keeps one member, the incoming member among them, from moving a
swarm onto its backup relay on its own say. A relay replacement is a governance act the electorate makes, as an exit is.

*Why `moving`, not any member.* `anytarget-prefix`: the relay reaches the incoming member and one other member only; the
incoming member takes over by its move, which only they saw, while the rest find the relay lost and sign a replacement a
faulty member posted naming another member, who takes the same tenure over.

*Why "lost" doesn't wait for an unread relay.* `lostunread-prefix`: the incoming member posts its move, two members read
it, the relay stops before the incoming member reads it back. Had finding the relay lost needed a bridge to have read
no first notice, those two would never sign the replacement and it would never reach two-thirds. A bridge that read the
incoming member's move, which it never signs, signs the replacement to the same member.

*Why either kind of `host.exit`.* `followexact-prefix`: members who read the handoff on the old relay and members who
signed the replacement must all follow whichever the incoming member logged, or one side waits forever.

*Why the backup is named in advance.* A swarm whose relay is gone can't vote: its log is frozen. The replacement relay
must already be in the state, and every bridge must compute the same one.

**Carrying signatures past a lost relay** (the model's `lostexit-prefix` and `Carry`). A faulty member posts an exit
to another member ahead of the handoff, or the incoming member is down and the members find the handoff stalled; every
member signs the exit on the relay, which is lost before the exit's target collects the signatures, and no member may
sign again for that tenure. So:

- a bridge that signed an exit and finds the relay lost posts the same signature to the replacement relay (the
  signature is deterministic, so it is held there once);
- the target's copy, and every bridge that found the relay lost, take an exit whose signatures on the replacement
  relay reach the exit quorum at a base they hold, whichever relay ordered it: honest members sign one exit a tenure,
  so two exits of one tenure can't both reach it;
- the target's host reads the replacement relay for the takeover's forced messages when the relay that ordered it is
  gone; the messages the lost relay held reach the log again from their authors' bridges, which resend what the new
  host hasn't logged;
- the replacement relay, which took the swarm up as a replacement and never saw that exit's notice, follows the
  takeover by its certificate alone, checked against the state root of the base's checkpoint, which bridges send beside
  the certificate in their proofs (`base_note`, the old host's checkpoint they held when they followed the exit). So
  it can order the handoffs after: the carried exit names no relay, and the next handoff replaces the lost one.

**Skipping a member that is down while the relay is lost** (the model's `indown-prefix`, fixed by `SkipRepl`). A
replacement must name `moving`, so it can't take the swarm over while that member is down. The members still post and
sign it: its base note is any member's copy of the frozen log should `moving`'s not answer, and it is signed whether or
not its target answers, since its certificate is what lets them skip that target. Once a bridge holds the replacement's
certificate and the target hasn't served for `handoff_rounds` since, it posts to the replacement relay the exit the
rules already take: of the tenure after (tenure + 2), from the replacement's base, naming the replacement relay, to the
next member in rotation that answers, and signs the first such skip there that comes after the replacement, besides
the replacement it signed, as the committee's skip of a silent winner goes. The replacement relay decides the skip
after its replacement (`decideSkip`), never before one, and follows the skip's target by its certificate. Where both
carry the quorum, a bridge takes the later tenure's.

*Why the replacement's certificate first.* The model's skip is signed only by a bridge that holds it, which is what
keeps a skip beside the incoming member's own tenure (`SkipsTheWinner`): two-thirds agreed the relay was lost and the
tenure was the incoming member's before anyone skips it.

**Following what others took through the replacement relay** (the model's `Follow` with `Carry`, and `Follow2`). A
bridge that still reaches the relay never finds it lost, and would never see a quorum the others gathered on the
replacement relay. So every bridge reads the replacement relay beside its own: while the log is frozen, for any exit of
the next tenure or the one after whose signatures there reach the quorum (a replacement, a carried exit, a skip); and
early in a tenure an unsigned handoff began, for a skip of that tenure from the frozen log it began at, which
supersedes it as the committee's skip of a late winner does: the bridge goes back to that base and follows the skip's
target. A standby's copy, which reads no drand, sees the replacement and the skip that take the swarm to it the same
way.

**A move some members missed** (the validation farm's third wedge, `TestCommitteeMembersWhoMissedAMoveFollowItPastALostRelay`).
The relay may be lost just after the incoming member read its `host.move` back and took the swarm over: the bridges
that read the move follow it, while one that read the relay before the move and not after holds the frozen log and
nothing that leads past it. No relay will hold a notice of that tenure for it: the replacement relay is taken up from
the note of a bridge that followed the move, and its first notice is the replacement of the tenure after, which those
bridges post once the new host's own term ends. Nor can it post a replacement of its own, which needs a base note it
can check, while every standby's copy has moved on to the new host's log. Where those bridges are a third of the
electorate or fewer, the replacement of the tenure after never gathers the quorum, and the swarm stays frozen for good.
So a bridge whose log is frozen for the incoming member, holding no notice of that member's tenure but a replacement
(which names the same member), takes the first notice of the tenure after in the mailbox of the relay it orders by as
evidence that the member served, when that notice, not the member's own, carries as its base note a checkpoint of the
member's tenure past the frozen log, signed by the member under that tenure's log origin and cosigned by the witness
rule's quorum: the served mark a winner's skip already reads. It carries its replica up to that base, from the
notice's target and the committee's copies, every entry checked by the rules (the member's `host.exit` at the frozen
base among them), and once its replica holds that checkpoint's root at its size, so that the member's log extends
the frozen log, follows the member where it serves, as a bridge that read the move does. The notice of the
tenure after is then its next, decided as any. This decides nothing: the member took its tenure over only on reading
its move back as the lost relay's first notice, a checkpoint it signed for that tenure exists only once it did, and a
replacement of that tenure names the same member at the frozen base (`FollowAny`). An exit that took the tenure to
another member, or a skip of the member's tenure, carries no checkpoint the member signed for it, so it moves no one
this way; and every bridge stranded so reads the same first notice in the same witnessed mailbox.

A bridge asleep across the freeze as well (`TestCommitteeMembersWhoMissedTheFreezeFollowItPastALostRelay`) wakes
holding the log short of the `epoch.end`, and the host it follows handed the swarm on within a second of the takeover.
A bridge finds the relay lost only while its log is frozen, so it would never turn to the replacement relay and never
reach the rule above. So the outgoing host serves the frozen tenure read-only after it hands the swarm on: its entries,
tiles, consistency proofs, latest witnessed checkpoint and card as they stood, nothing logged or signed, no send,
upload or event stream (`host.Retire`). The bridge catches up to the freeze from it, finds the relay lost, and goes on
as above. It serves so until its standby's copy follows a tenure two past the one it handed on, or the standby
restarts. By then the incoming member served its whole term and the handoff after it went through, which needed the
stranded bridges' signatures where they were more than a third of the electorate; serving longer would help none of
them, and a bridge two tenures behind carries the tenures it missed from the relay's notices, as any bridge that slept
through tenures does. The copy, not a clock, bounds it, so a swarm held up at the next handoff keeps the frozen log
served for as long as it is held up.

**Residual.** Faulty members who withhold their signatures: with carried signatures, a faulty minority that signs
nothing can leave honest members split between an exit decided on the lost relay and the replacement, each short of
two-thirds. The model's faulty members sign everything.

## Membership proofs and the card's chain

**Proofs.** Their shape doesn't change; what a relay takes does. A proof's policy leaf must name the relay as `relay`,
`next_relay` (a staged change: proofs against ticks of the tenure before the switch, which a tenure that logs no tick of
its own needs), or `backup_relay`, only while it replaces a lost relay or against ticks from before the takeover that
made it the relay. A post may carry `bootstrap` beside the genesis and the proof, within the post's bound (33 notes of
16 KiB at most), and a proof that carries an exit's certificate carries the base's checkpoint beside it (`base_note`). A notice of the next tenure proves the same `moving`, `electorate` and `handoff` leaves at its base as
before; the replacement relay checks them against the state root the lost relay's host signed.

**The card's chain.** A swarm's card carries its genesis and every `host.exit`, and binds the host it names to the swarm
id through them (`boundHostKey`). A replacement is a `host.exit` like any other, signed by the host it moves to, in
tenure order, so the chain needs nothing new. The card names no relay: members read the relay from their replica's
state, and a client that wants it reads the policy leaf.

## Threats

| Threat | What happens |
|---|---|
| **Two relays ordering one tenure** | A voted change waits for the takeover; a replacement is ordered only by the relay it names, and needs the quorum; a relay decides no notice that names another. |
| **A replacement racing the old relay's handoff** | Both give `moving` at the frozen base: one host. Bridges follow either `host.exit`. The relay that orders the tenure after is the one the logged `host.exit` leaves. |
| **Two rival replacements** | Each needs two-thirds; honest members sign one statement a tenure. |
| **A single member switching relays** | A replacement needs the quorum, and only the backup or a voted next relay can be named. |
| **A made-up bootstrap** | Notes must chain from the genesis's relay; a note of another key is refused (409), and one that names neither the relay nor the post's proof does is refused (403). A relay that orders the swarm takes a later tenure up only from a bootstrap carrying a note of its own. |
| **A stale note** | A relay taken up from a note follows the swarm along that note's decision; a newer note supersedes one without a decision. A note more than a tenure behind can't place a proof (left to a newer note). |
| **The old relay alive for some members** | Members it reaches follow its decision; the rest find it lost and sign the replacement to the same member. The incoming member's standby reads both relays while frozen. |
| **A false state root at the base** | As for exit certificates: the replacement relay takes the state root on the lost relay's host's signature and the witnesses', and bridges check it. |
| **The backup lost too** | The swarm waits, as with no backup. Voters can name a backup only while the log moves. |
| **A relay that lies about order** | Below: closed by a witnessed mailbox, while any two of the policy's witness quorums share an honest witness. A relay caught showing two histories leaves a portable proof (`FORK`). |
| **A follow note that lies about its decision** | On a swarm whose relay stamps ordinals (born on rules 5, or voted onto a committee since), a relay inherits a note's decision, and its skip or `then`, only on the evidence that each is the first notice of its tenure in a witnessed mailbox, and inherits that notice in place of a decision, or a skip, that isn't; a note that claims a place it doesn't hold is a portable proof (`FORK`). Older notes are read as before: [below](#a-follow-note-that-lies-about-its-decision). |
| **A follow note at a tenure no member holds** | A relay that only waits (taken up from a note, no decision of its own) asks for the members' note on any proof it can't place, and takes it up at any tenure; its own decisions survive the bootstraps. A relay that orders the swarm takes a later tenure up only from a note of its own. |

## A relay that lies about order

**The attack.** A handoff needs no signatures, so the relay's first notice is all that decides it. A relay that shows
the incoming member its own `host.move` first and everyone else a faulty member's exit first splits the tenure: the
incoming member takes it over unsigned, the others find the handoff stalled, sign the exit, and its target takes it
over too. The exit needs two-thirds, so at most a third of the electorate can be on the incoming member's side, but
nothing bounds that side to zero. `Equivocate.tla`'s `equivocate-prefix` shows it, and so does
`TestChaosCommitteeRelayLiesAboutOrder` without the fix: a relay that holds the move back from every reader but the
incoming member's copy has two committee members take one tenure over.

**The fix: a witnessed mailbox.** The relay's mailbox of each swarm is also a transparency log, and every party that
acts on the relay's order reads one history of it.

- *The log.* Its leaves are the SHA-256 of each entry's receipt text (`oas-relay-receipt/v1`, the swarm, the index, the
  message id and the round), so a leaf binds an entry to its place. The relay signs checkpoints of it with its receipt
  key under the origin `<key name>/r/<swarm>` (`relay.MailboxOrigin`), the name of the relay's note key, which is the
  namespace a witness takes the relay's logs in.
- *Cosigning.* After each post, and when a reader asks for the checkpoint and the newest witnessed one is behind, the
  relay asks the witnesses of the newest policy it verified (their URLs from that policy, or the genesis's) to cosign a
  checkpoint at the mailbox's size, over the same c2sp.org/tlog-witness API a host uses, proving consistency from the
  size each last cosigned. It keeps the newest checkpoint the policy's quorum cosigned, on disk (`<swarm>.cp`), and
  serves it; a witness that fails rests five seconds. A witness cosigns a checkpoint only when it extends the last one
  it cosigned for that origin, so two orders of one mailbox can't both gather quorums that share an honest witness.
- *Readers.* While a committee hosts a rules-5 swarm, a bridge, which is also how a standby's copy reads, takes a relay
  entry only once a checkpoint with the policy's witness quorum covers it and every entry before it
  (`relay.Witnessed`). It holds every leaf it took, so it checks a checkpoint within them by its own tree, and one past
  them by the relay's consistency proof; each witnessed checkpoint must extend the one before. When the relay's
  checkpoint lacks the quorum, it asks the witnesses themselves for the newest each cosigned (`GET
  <witness>/<sha256 of the origin>/checkpoint`) and merges their cosignatures. Entries read and not yet covered wait
  for the next read. So every bridge, the incoming member's copy among them, acts on the first notice of one history.
  A restarted standby's copy counts the relay read (which lets its host serve a swarm it held) only once a read leaves
  no entry waiting for the witnesses, or after the minute it gives a relay it can't read, as before.
- *Forced inclusion.* A host that takes a swarm over logs the forced messages only from the witnessed part of the
  mailbox, as the bridges that check it read them, and doesn't take the swarm over while a message the relay received
  before the base's round isn't witnessed yet (for up to the 30 seconds it gives the import, then fails it). A
  bridge's check of a takeover waits the same way: it runs once a read finds every such message witnessed.
- *Evidence.* A checkpoint the relay signed that contradicts the receipts a reader holds (its root isn't theirs), or
  a second checkpoint of the same size with another root, is a portable proof that the relay showed two histories
  (`relay.Fork`: the checkpoints, or one checkpoint and the relay's receipts of its first entries; `Fork.Check` needs
  only the relay's key). The bridge raises `FORK: relay ...`, keeps the proof in `relay-fork.json`, and takes nothing
  more from that relay: every read of it fails from then on, so while the log is frozen for a change of host,
  `handoff_rounds` of them find it lost, and the members replace it with the backup relay as for a relay that doesn't
  answer (naming `moving`, the host the handoff gives). Otherwise voters replace it. A relay that only withholds
  witnessing, short of a fork, holds the handoff as a witness outage does.
- *A forked relay stays lost.* A bridge holding a proof against the relay finds it lost at once, the first time it
  would read it while the log is frozen for a change of host with a replacement relay to turn to, not after
  `handoff_rounds` of failed reads, and never goes back to it because its `/relay/v1/info` answers (`probeLostRelay`
  goes back only to a relay it holds no proof against). It reads the proof back from `relay-fork.json` when it starts,
  checked under the key it names, so a restart doesn't read the forked relay again. A bridge that went back would read
  the forked relay, fail, find it lost again after `handoff_rounds`, and flip between the two relays until the
  replacement took effect. This is what the model already does: its `Lost` is for good, and finding a relay lost is
  abstracted from the time it takes, so the change needs no new configuration. `TestAForkedRelayStaysLost` covers it,
  across a restart, beside a proof that doesn't check, which leaves the relay as before.
- *Checking a proof.* `oas verify` checks the membership's `relay-fork.json`, or a proof `--relay-fork` names (one
  another member sent): of this swarm, against a relay the replayed log's policy named as `relay`, `next_relay` or
  `backup_relay`, and checking under that relay's key (`Fork.Check` takes the key from the proof, so a proof against
  a key the swarm never named proves nothing about its relay). A proof that checks is reported as the relay's fork,
  which is no fault of the log; any other file is a problem. `TestVerifyChecksARelayForkProof` checks a valid proof, a
  forged one, one by a relay the log never named, one of another swarm, and a file that isn't a proof.
- *Witnesses learn the relay's logs* from its log list, `GET /witness/logs` on the relay, which names each mailbox
  whose swarm names witnesses. An `oas witness` finds it by default through a host's `/witness/lists`, which names the
  lists of the relay, the next relay and the backup relay of every witnessed swarm the host serves, as it names its
  standbys'; or the operator adds it with `--log-list <relay>/witness/logs`. Following was opt-in
  (`--follow-standbys`) until a live upgrade voted a committee onto a swarm whose witnesses read only the hosts'
  lists: the mailbox was never witnessed and the first handoff waited for good. The alternative, a witness learning a
  relay from the logs it already witnesses, isn't open to it: a witness sees checkpoints, not the swarm's policy, and
  taking the relay from the relay's own request would let any key claim a mailbox's origin first. A host's list is
  what the witness's operator already trusts, and it names the relays from the swarm's state. Bridges check before a
  committee is voted on that the witnesses will cosign the mailbox, and name them while a handoff waits on them
  ([README.md](README.md#upgrading-a-swarm-onto-rules-5-and-a-committee)).

Rules 1 to 4, and a rules-5 swarm without a committee, read the relay as before: no state rule, vector or golden
digest changes. A committee swarm whose policy names no witness has a quorum of none, and its mailbox checkpoints are
the relay's signature alone: no protection, as for the swarm's own log.

- *The witness rule.* `equivocate-quorum-prefix`: with three witnesses, one faulty, and a quorum of two, the relay has
  one honest witness cosign the order with the move first and the other the order with the exit first; the faulty one
  cosigns both. A witnessed mailbox stops the split only when any two quorums share an honest witness,
  2·quorum > witnesses + faulty witnesses, as for any log with one history. The policy's witness rule already asks that
  of the swarm's own log.
- *Which witness rule.* A reader takes entries under its replica's witness rule, and when that rule changes (a vote
  that changed the witnesses, applied as its replica catches up) it reads the mailbox again from the start under the
  new one. Building found this: a replica behind a vote that replaced the witnesses would otherwise take the notices of
  the next tenure under the old witnesses, which voters may have removed for cosigning two histories, and act on them
  once it caught up. A log frozen for a handoff takes no vote, so every replica that acts on the tenure's first notice
  reads it under the witness rule of the frozen state.
- *Why the mailbox and not only the decisions.* Witnessing a per-swarm log of decisions, one entry a tenure, would stop
  the handoff split at less witness load. But forced inclusion also reads the relay's order (which forced message a new
  host must log first), and receipts' rounds; only a witnessed mailbox makes those one history for every reader. A
  witness already cosigns a swarm's log every few seconds; the mailbox adds one more log a swarm, mostly quiet.
- *Why not signatures on handoffs.* Requiring the exit quorum for every handoff would make the relay's order matter
  only between quorum statements, which can't both pass; but it would cost two-thirds of the electorate a signature
  every epoch and stop a swarm whose voters are away, which is what the signature-free handoff avoids.

**Liveness: a witness outage delays a handoff, and never splits one.** No party acts on a notice until the quorum has
cosigned a checkpoint covering it, so:

- Witnesses down short of the quorum change nothing: the rest cosign.
- With the quorum lost, for the relay or for everyone, every first notice waits. The incoming member's `host.move`
  sits unwitnessed; bridges find the handoff stalled after `handoff_rounds` and post exits, which wait too; the
  silent-winner clock starts only when a bridge first sees the move, so a member isn't skipped for the outage. Nothing
  acts on an unwitnessed order, so no tenure splits however long it lasts (`equivocate-outage`).
- When the quorum answers again, the relay's next round, on the next post or the next reader's request for its
  checkpoint and at most five seconds after a witness's last failure, cosigns the whole mailbox at once, and every
  party acts on its first notice of the tenure: the incoming member's move when it came first, as it usually does
  (`equivocate-outage-live`; `TestCommitteeWaitsOutAWitnessOutage` holds the relay off its witnesses for three
  handoff periods, and the incoming member takes over unsigned once they return). The delay is the outage plus one
  witness round and one read. An outage longer than the incoming member's term has it take over and hand on at once;
  a bridge finds such a host failed only `handoff_rounds` after its first drand read in the new tenure. Building found
  that it used the round it read before the takeover, posted an exit that skipped the late tenure, and the members
  followed it there: a needless exit, though every member followed one host.
- An outage that never ends holds the swarm at `epoch.end` for good (`equivocate-outage-prefix`). That is no new
  dependency in kind: the handoff already waits for the witnesses to cosign the frozen log (host-committee.md, the
  handoff's step 1), and every relay proof is against a checkpoint the quorum cosigned. What the mailbox adds is that
  the witnesses must know the relay's log, which `/witness/lists` gives them.
- Not falling back to the relay's own order after a bound is deliberate: a relay that lies would only have to keep
  its mailbox from the witnesses until the bound passed.

**The relay-replacement paths.** A backup relay's mailbox is witnessed by the same witnesses, and bridges that found
the relay lost read it under the same rule; the backup takes the genesis's witness URLs when it takes the swarm up
from a follow note, and later ones from the proofs it verifies. Carried signatures and skips are quorum certificates
read from the replacement relay beside the relay (`readReplacement`), which don't depend on any relay's order: honest
members sign one exit a tenure, each after acting on a witnessed first notice, so they aren't gated.
`TestCommitteeReplacesALostRelayWitnessed` loses the relay for good under two-of-three witnesses, and the members
replace it through the backup's witnessed mailbox. A follow note's decision is the relay's own: a relay that took a
swarm up from a lying relay's note may follow a log no bridge follows, and refuse their proofs, which costs liveness,
never a split, since every member acts on its own witnessed reads (next section).

## A follow note that lies about its decision

**The gap.** A relay taken up from a follow note inherited the note's decision of the next tenure on the note's word
(`bootstrap`). The witnessed mailbox makes every member act on one first notice, but nothing tied the note's decision
to it: a relay can sign a note naming any notice, or a decision no notice made. The successor then follows a target the
members don't, and refuses their proofs against the log they do follow.

**What it costs: liveness, and more than one relay's.** The model shows it never splits a tenure: with the mailbox
witnessed only one host serves the tenure, so a successor holding a false decision waits for a host that never serves
(`equivocate-note-trust` passes `OneHostPerTenure` and `RpFollowsTheMembers`, a successor never follows a host the
members don't). But the wait is for good, and it spreads. A backup relay recovers from most false decisions by the
certificates it follows ([An inherited exit](#replacing-a-relay-that-is-lost)), but not where the members already took
the tenure over by the incoming member's `host.move`, which nothing certifies, and the relay was lost before a post
of that tenure's log reached it: its last note is a tenure behind and carries the false decision, the backup refuses
every proof of the new host's log, and the swarm freezes at the next handoff for good
(`TestCommitteeBackupRefusesALyingNote` does that, and froze before this was built).

**What a fix must show the successor.** That the decision is the first notice of its tenure in the deciding relay's
witnessed mailbox, the one every member acted on. The model (`Equivocate.tla` with `Successor`) compares three rules:

| `NoteRule` | The successor inherits the note's decision when | Result |
|---|---|---|
| `trust` | always, as before | `RpAgrees` violated (`equivocate-note-trust-prefix`): the note names the faulty member's exit, which the mailbox holds behind In's move |
| `included` | the notice is in a checkpoint the witness quorum cosigned | `RpAgrees` violated (`equivocate-note-included-prefix`): the exit is in the witnessed mailbox, second |
| `first` | the notice is the first of its tenure in such a checkpoint | passes (`equivocate-note-first`), and with an honest relay the successor follows the members' host (`equivocate-note-first-live`) |

So carrying the witnessed checkpoint and the notice's inclusion proof, the cheap reading of "check the decision against
the checkpoint", buys nothing: the relay picks a later witnessed notice. The successor has to see that no notice of the
tenure came before it. Built so (`internal/relay/notice.go`), for a swarm whose genesis is on rules 5, and for one voted
onto a committee from an older genesis from the first post whose proof the relay verified names the committee in its
policy leaf (`Stamps`; [below](#a-swarm-voted-onto-a-committee)):

1. **Notice ordinals.** A relay's receipt of a notice (a `host.failure` or `host.move` whose statement parses,
   `relay.NoticeTenure`) carries a sixth line, `notice <tenure> <k>`: the statement's tenure and how many notices of
   that tenure the mailbox holds before it. The leaf hashes the receipt's whole text, so the ordinals are part of the
   witnessed history. Every reader that takes entries (`relay.Witnessed`: bridges, standbys' copies, a host's forced
   read) counts each tenure's notices by their messages and refuses a receipt whose ordinal isn't that count, an
   ordinal on a message that is no notice, or, once any receipt carried one, a notice without one. Receipts of entries
   from before the relay stamped carry none, and a relay can't begin stamping at a lie to hide a notice before it: the
   count is by message. A swarm still on rules 3 or 4, whose proofs name no committee, keeps the five-line receipt.
2. **The first notice is the decision.** While a relay holds no decision of a tenure (it follows none of it, and no
   `decided`, `skip` or `then` of it), or holds only a lost relay's exit that a replacement may still decide in place
   of (`lostExit`), it refuses a notice of that tenure (or, without a decision, a later one) that decides nothing
   (403), where it used to keep it and decide nothing; a notice that only marks a handoff's winner served decides
   nothing. The bridge that posted it posts it again on its next pass, as it does any notice the relay didn't take.
   The post is refused whole, as `Backup.tla`'s `Apply` refuses it: nor what its proof would have moved the relay to,
   nor a bootstrap it carried, is kept (keeping them, the relay followed a tenure the model's backup didn't, in 16 of
   300 behaviors the trace replay drew). So the decision a relay makes is the first notice of its tenure in its
   mailbox, ordinal 0. Bridges lose nothing: a notice the relay can't decide on is one they must not act on either
   (`provesBase` already refused some), and the readers and the relay now see one first notice.
3. **The claim and the evidence.** A relay's note names, on its decision of the next tenure, the relay whose notice
   made it (`by`): its own for a decision it made, the deciding relay's for one it took over, `""` for one it took
   over from a note that didn't say. Once a checkpoint of its mailbox the witness quorum cosigned covers its own
   decision's notice, and the notice's receipt says ordinal 0, the note claims that place, inside the signed text:
   `witnessed: {"index", "checkpoint"}`. Beside the note, outside the signed text, it serves the **evidence**
   (`relay.NoticeEvidence`): the deciding relay's key, a checkpoint of its mailbox, the entry's index, receipt and
   message, and the receipt's inclusion proof. It passes on the claim and the evidence of a decision it took over.
4. **Bridges check the note and send their own evidence.** A bridge fetches the note of the relay it reads after a
   read that took entries, not before, so the note it keeps carries any decision it acted on. Unless the note names
   another relay's decision, it keeps beside the note (`relay-follow.json`, `own`) its own evidence of the first notice
   of the note's next tenure in that relay's mailbox, from the entries it took under witnessed checkpoints: the notice
   it acted on. A note that claims a place the bridge's entries contradict is a lie (rule 5 below): the bridge raises
   `FORK: relay ... signed a follow note` and keeps the proof in `relay-fork.json` (unless that holds a proof the relay
   showed two histories of its mailbox). It goes on reading that relay: the lie misleads only a relay taken up from
   the note, which the bridge's evidence corrects, while the relay's witnessed mailbox still orders the swarm; voters
   can replace it. Building found why: bridges that found the relay lost as soon as they caught the lie did so in the
   middle of the handoff whose note it was, posted the replacement while the incoming member took over by its move,
   and left the backup holding the replacement, which needs a certificate the move's log never carries. A bootstrap
   carries the bridge's own evidence, else the relay's.
5. **The rule a successor takes a note's decision by** (`inheritWitnessed`). The note is the bootstrap's last, signed
   by relay L, of tenure t; D its decision of t+1; E the bootstrap's evidence.
   - E *shows the first notice of t+1* when: E's relay signed a note of the bootstrap; E's checkpoint is that relay's,
     of this swarm's mailbox, cosigned by the quorum of the note's witness rule, and covers E's index; E's receipt is
     that relay's of that index, included in the checkpoint; E's message is the one the receipt names, signed for this
     swarm, a notice of t+1; and the receipt's ordinal is `t+1 0`.
   - D is inherited, with the note's `skip` and `then`, when E shows the first notice of t+1, E's relay is D's `by`,
     and the notice is D's: its id, and what the notice alone fixes of D (tenure, target, base, relay, a `host.move`
     from its target, and for a decision that needs a certificate the state root its base note names).
   - Otherwise D is not inherited, nor its `skip` or `then`. When E shows the first notice of t+1 in L's own mailbox
     and D was L's own decision or there was none, the successor inherits that notice in its place, as far as the notice
     fixes it (a `host.move` or a replacement is a handoff, a `host.failure` needs the certificate checked against the
     state root its base note names, its base note checked against the note's log): the swarm's own witnessed order.
   - A **lie**: D is L's own and claims index i, and an entry of L's mailbox under a checkpoint L signed is a notice of
     t+1 before i, or is the entry at i and isn't D's notice with ordinal `t+1 0`. The note and that entry are a portable
     proof (`relay.Fork` with `note` and `entry`, checked with L's key alone); the successor keeps it in
     `<swarm>.note-fork.json` and logs `FORK`. An honest relay never claims a notice another of its tenure came before,
     so no honest note is ever proven a lie.
   - A note that doesn't say `firsts` is read as before, D on the note's word, unless E shows an ordinal in L's own
     witnessed mailbox: L stamps, and D is checked as L's own. A D whose `by` is `""` is on its word only when the note
     before L's in the bootstrap, which L took the swarm up from, gave it so; else it isn't inherited, and E's first
     notice is in its place as above. Bridges keep their own evidence beside such notes too. Without these, a relay that
     stamps lied unchecked by disowning its decision ([red-team-relay.md](red-team-relay.md)).
   Then, as before, a backup decides the first replacement that names it while it holds no decision, or in place of an
   inherited exit, and follows a takeover by its certificate ([An inherited exit](#replacing-a-relay-that-is-lost)).
6. **Skips and the tenure after** (`inheritNext`). Beside a decision D inherited by rule 5 (or built in its place), the
   note's decision of tenure t+2, a skip of D's winner or a `then` decided while the relay waited to follow D, is
   inherited only when the bootstrap's `next` evidence shows it the first notice of t+2 in the witnessed mailbox of the
   relay whose notice it was, as rule 5 shows D. Else it isn't; and when `next` shows, as the first notice of t+2 in L's
   own mailbox, an exit from D's frozen base to another member, a skip of D's winner, that skip is inherited in its
   place, its certificate checked against the state root its base note names (`builtSkip`). A relay keeps only a
   notice of a tenure it decides once it holds no decision of it (rule 2), and a mark that a winner served decides
   nothing, so the first notice of t+2 is the skip or the `then`, whichever it decided, and no notice before a skip
   showed the winner served. A `then` after a skip (t+3) is never inherited. Bridges keep, beside the note, their own
   evidence of the first notice of t+2 in the relay's mailbox (`relay-follow.json`, `next`), and the relay serves its
   own beside its note. Why a skip needs this, and why a `then` alone doesn't wedge: a skip of the incoming member's
   tenure has its base in the tenure the relay before orders, so a successor needs it when the members take it, and a
   next relay that a takeover makes the swarm's held a made-up skip as its decision of the tenure after for good
   (`TestALyingNotesSkipIsntInherited`). An inherited `then` is followed only by a relay that stays the replacement,
   which follows the takeover the members sign then by its certificate (in place of an exit, `lostExit`, or carried),
   or is dropped at the takeover that makes the relay the swarm's, which orders that tenure from its own mailbox; it
   gets the same evidence for symmetry, and costs nothing when it lacks it.

**Old notes.** A note without `firsts` is a relay's from before ordinals, and a decision with no `by` one taken over
from such a note: it is inherited on the note's word, with its skip and `then`, with everything 2ac3e0c and 2624fc9
built for an inherited decision (a backup decides the first replacement naming it in place of an inherited exit,
follows a carried takeover by its certificate, and keeps its own decision against a stale proof). Swarms already
running read their relays' old notes so until each relay runs a build that stamps; old relays, which read a note's JSON
with unknown fields ignored, take a new note as an old one, and a bootstrap's `next` as nothing. A bridge from before
ordinals refuses a receipt with a sixth line, so on a swarm born on rules 5, or voted onto a committee, the members'
bridges, standbys and hosts take the build that reads it before its relays do.

<a id="a-swarm-voted-onto-a-committee"></a>**A swarm voted onto a committee.** A relay knows a swarm's genesis rules,
not its current ones, but every proof it verifies carries the policy leaf of a tick it checked: from the first such
proof whose policy names a committee (`committee` set) it stamps the swarm's notices (`Stamps`, kept in the trust file,
never cleared), says `firsts` in its notes and refuses a notice that decides nothing, as for a swarm born on rules 5. A
relay taken up from a note that says `firsts` stamps from the start. The readers' count already spans the receipts
before, stamped or not, so the first stamped notice of a tenure counts the unstamped ones before it, and stamping only
ever starts. A swarm still on rules 3 or 4 names no committee and keeps the five-line receipt and old notes. What it
means for a swarm that upgrades:

- *The order of the upgrade.* The relay's receipts change at the vote that starts the committee, not at a build: the
  members' bridges, standbys and hosts must run a build that reads a sixth line before the relay runs one that stamps,
  as for a swarm born on rules 5 ([Old notes](#a-follow-note-that-lies-about-its-decision)). A bridge from before
  refuses the relay's every entry from the vote on.
- *The tenure the stamping starts in.* A notice of the next tenure kept before the vote has no ordinal, and a relay
  that decided the tenure by it can't show that decision first, nor claim it; a successor taken up from that relay's
  note while the decision is that tenure's inherits nothing for it (no evidence shows an unstamped notice first) and
  answers 409 to a proof it can't place, as for a note that decided nothing: a backup still decides the members'
  replacement. Only a relay lost within that one tenure, after a notice of the next one came before the vote, meets it.
- *From the next tenure on* a lying note is refused on such a swarm as on one born on rules 5:
  `TestRelayRefusesALyingNote` runs on both, and `TestRelayStampsNoticesFromTheCommitteeOnAnUpgradedSwarm` checks the
  receipts from the vote on, across a restart.

**Why the decision must be the first notice, and why ordinals.** A relay decides by the first notice that checks, and
before rule 2 it kept notices that didn't: a faulty member's notice ahead of the incoming member's move would have been
ordinal 0 and made every honest note's decision unprovable. With rule 2, an honest relay's own decision is ordinal 0, and
the ordinal, which every reader checks and the witnesses cosign, shows a successor that no notice of the tenure came
before it without the successor reading the mailbox. The alternative, carrying every notice before the decision and
deciding on each again, needs the proof each was posted with, which the mailbox doesn't keep.

**What stays open.**

- *A relay that lies without claiming.* A relay that signs a decision with no claim, or serves no evidence, is refused
  only by the evidence a bridge sends: the bridges' own, which shows the notice they acted on. That is no portable
  proof, since an honest relay's own decision may lack a claim (not yet witnessed, or below). When no bootstrap carries
  evidence (no member acted on a witnessed notice of the tenure), the successor inherits nothing and answers 409 to a
  proof it can't place, as for a note that decided nothing. A skip a note claims with no evidence is not inherited
  either; a relay that lies about a skip leaves no portable proof (its note's skip claims no place).
- *An honest decision that isn't the first notice of its tenure.* A `then` dropped at a carried takeover leaves its
  notice ahead of the tenure's later decision. Such a relay claims nothing, and a successor taken up from its note while
  it is in that state inherits the first notice instead; only a second relay loss within one handoff reaches it. (A
  backup holding an inherited exit kept the notices of that tenure before the replacement it decided in its place,
  until the model showed its own note could then never be shown first: rule 2 refuses them now.)
- *A decision's relays at its base and whether it was a handoff* are taken with an inherited decision as the note says;
  the post's proof gave them to the relay, and the mailbox doesn't keep proofs. A decision inherited in place of a lie
  has no relays at its base.
- *A swarm voted onto a committee*, at the one tenure the stamping starts in ([above](#a-swarm-voted-onto-a-committee)).
- *A note between the kept note and the replica.* A bridge keeps no note past its replica's tenure, nor one of that
  tenure under another log; one of a tenure between the kept note's and its replica's, which it can't check against a
  log it follows, it keeps. A bridge reads the relay often enough that its kept note is at most a tenure behind, so a
  relay that lies would have to sign a made-up note of that one tenure in the window between two reads, and take a
  relay that only waits up from it, for a bridge to keep a note that can't take that relay back.

## The model

[formal/relay](../../formal/relay/README.md) has three TLA+ models, checked with TLA+ tools v1.7.4 (`check.sh`):

- `Replace.tla`: one frozen handoff while the relay changes, by a staged or mid-tenure vote or because the relay is lost
  for good, with the old relay up, lost at any moment, or reaching only the incoming member and a minority; faulty
  members (fewer than a third) posting any notice to any relay and signing everything; with `Carry`, signatures carried
  past the lost relay, and with `SkipRepl`, the skip of an incoming member that is down or slow. It checks one host per
  tenure, that no relay follows a host the bridges don't, that every bridge applied the same `host.exit`, that a skip
  stands only beside the incoming member's own tenure, and that the swarm settles, and stays settled, on the
  replacement or the skip. Fifteen configurations pass by default, up to 6.6 million states, and `replace-slowin`
  (19 million states, five minutes) when named.
- `Equivocate.tla`: one handoff whose relay may show each party its own order, with and without a witnessed mailbox,
  and with the witnesses going down and coming back, or not; and a successor relay taken up from the relay's follow
  note, which inherits its decision on the note's word, by inclusion in a witnessed checkpoint, or as the first notice
  of a witnessed checkpoint (`equivocate-note-*`).
- `Backup.tla`: the backup relay as the code runs it, step for step, over two handoffs after the relay is lost, with
  posts checked against one trust and kept under another, restarts, notes that lie about their decision and, with
  `LieFar`, the lost relay taking the backup up from a note it made at a far tenure; its behaviors replay on the Go
  relay (`TestBackupTraces`). On the code's build (`back`, with `NoteRule = "first"` and `Step1 = "extended"`),
  `backup-far` passes `Safety`, `NotWedged`, `InheritsTheFirst` and `OwnNoteFirst` with two lies at any point (8,089,227
  distinct states), `backup-far-live`, `backup-live` and `backup-r3-first` pass `HandoffsProceed` with strong fairness on
  each member's replacement, and `backup-far-prefix` shows the far lie's wedge on the red team's build (`yields`).
  Skips, and which swarms stamp ordinals, aren't modelled there.

`Replace.tla` has one handoff, and its bridges follow the incoming member's `host.exit` of either kind on the decision
of the replacement relay's first replacement whether or not it gathered the quorum (`FollowAny`); it doesn't model
how a bridge with no certificate learns that the member served, nor a replacement relay whose first notice is of the
tenure after, posted by the bridges that followed the move. [A move some members missed](#replacing-a-relay-that-is-lost)
is that case: modelling it needs a second handoff in `Replace.tla`, left to do.

What the model changed in the design, before code ran: a bridge finds the relay lost whether or not it read a first
notice from it (`lostunread-prefix`); bridges follow the incoming member's `host.exit` of either kind
(`followexact-prefix`); and the incoming member's standby reads the replacement relay while the log is frozen, not only
once it finds the relay lost, since it may still reach the relay the members lost. It also found
`lostexit-prefix` and its fix (`Carry`), the witness rule a witnessed mailbox needs, and, for the skip, that a bridge
must hold the replacement's certificate before it signs one, and that a bridge that still reaches the relay must read
the replacement relay to follow what the others took there. For the witnessed mailbox it checks that a witness outage
delays a handoff and never splits it (`equivocate-outage`, `equivocate-outage-live`, `equivocate-outage-prefix`).

## Implementation

Built (rules 1 to 4 replay as before; their vectors and golden digests are unchanged):

- **Rules** (`internal/state/relay5.go`): `policy.next_relay` and `policy.backup_relay`; a relay change staged while a
  committee hosts (`setRelays5`) and applied at any takeover (`takeRelay`); an exit statement's `relay`
  (`exitcert.Statement.Relay`) checked by `replacementIn` in `committeeExit`; rules 1 to 4 reading exits and their
  signatures without it (`readExit`, `readStatement`). 20 vectors in `relay5_vectors_test.go`, exported as
  `conformance/state5/vectors-relay-replacement.json`; the Python checker (`conformance/python/oascheck`) takes them.
- **Relay** (`internal/relay/follow.go`): follow notes and `GET /relay/v1/{swarm}/follow`; bootstraps checked against the
  genesis's relay; the inherited decision and the `Inherited` and `Replacing` modes; a notice that names a relay
  decided only by that relay; the policy leaf taken as naming the relay, the next relay or the backup as above; 409
  (`ErrNeedBootstrap`); a decision's relays from the base's policy leaf. `TestRelayTakesASwarmUpFromTheRelayBefore`,
  `TestRelayTakesASwarmUpAsTheReplacementOfALostRelay`, `TestRelayTakesASwarmUpFromADecisionsBase`,
  `TestRelayNamedAtTheFirstTenureNeedsNoBootstrap` and `TestRelayTakesUpASwarmThatMovedOntoRules5` cover them, with
  forged, unnamed and undecided notes; `TestBackupKeepsTheDecisionItTookOverAcrossARestart`,
  `TestBackupDropsItsOwnDecisionACrashKeptOut` and `TestBackupFollowsACertifiedTakeoverCheckedBeforeTheReplacement` a
  backup's restarts and stale verdicts.
- **The relay red team's fixes** ([red-team-relay.md](red-team-relay.md), `internal/relay/redteam_relay_test.go`): a
  next relay taken up as the replacement; a bootstrap whose last note the post's proof shows naming the relay; bridges
  keeping the note under any committee; 409 for a proof of a later tenure; a backup's own replacement giving way to the
  relay's handoff decision (`decision.yields`); a relay that orders the swarm taking a later tenure up only from a
  bootstrap with a note of its own (`takesUp`); a member's exit notice and exit signature of the next two tenures kept
  past the limits, one of each a key a tenure (`pastLimits`); a note that disowns its decision checked; and a `then`
  dropped at a takeover that makes the relay the swarm's. `TestCommitteeReplacesARelayLostWhileAChangeWaits`,
  `TestCommitteeBackupRefusesADisowningNote` and `TestCommitteeRelayAndBackupDownAcrossAHandoff` end to end.
- **Host**: `drainForced` reads the relay that ordered the takeover; so does a bridge's check of the takeover's forced
  messages (`readingRelayLocked`). `TestChaosCommitteeCensorsAcrossARelaySwitch` has a censoring member take the swarm
  over at the takeover that applies a voted change: every bridge raises the omission from the old relay, and the
  members leave the censor through the new relay.
- **Bridge** (`internal/bridge/relay.go`, `replace.go`): it keeps the follow note of the relay it reads while the policy
  names one after it, on disk, and bootstraps a relay that answers 409; its notices prove the policy at their base; it
  finds the relay lost, reads and posts to the replacement relay, posts and signs the replacement, and goes back to the
  relay if it answers again; a standby's copy reads the replacement relay while frozen (`readReplacement`); notices
  count only on the relay that orders them.
- **Standby**: its `host.exit` names the replacement relay.
- **Carried signatures and the skip** (`replace.go`'s `carrySignature`, `quorumExitLocked`, `skippingLocked`; the
  relay's `carried` and its skip decision; the host's read of the replacement relay when the one that ordered a takeover
  is gone). `TestCommitteeCarriesAnExitPastALostRelay` stops the incoming member and loses the relay as the second
  signature of the members' exit to the next member reaches it: the members carry the signatures to the backup relay,
  the target takes the frozen log over, and at the next term's end the backup relay replaces the lost one.
  `TestCommitteeSkipsADownMemberPastALostRelay` stops the incoming member and loses the relay together: the members
  skip it through the backup relay, which becomes the swarm's.
- **An inherited exit** (the relay's `lostExit`, and `carried` for a proof that doesn't fit the decided statement):
  `TestRelayDecidesTheReplacementInPlaceOfTheLostRelaysExit` and `TestRelayFollowsTheLostRelaysExitThatGatheredTheQuorum`;
  `TestCommitteeReplacesALostRelayWhoseFirstNoticeWasAnExit` has a member's exit to the next member be the lost
  relay's first notice, and the backup order the handoffs after the replacement. A stale proof of a carried takeover
  (`keep`): `TestRelayKeepsItsDecisionAgainstAStaleCarriedProof`, `TestRelayDecidesATenureOnceFromConcurrentCarriedProofs`
  and `TestRelayRestartedBehindTheSwarmFollowsTheTenuresItTook`; `TestCommitteeBackupRestartedBehindTheSwarmFollowsIt`
  restarts the backup in the state the build before left it in, with the next handoff's notices waiting, and has it
  order three handoffs.
- **CLI**: `oas create --backup-relay <url>` (rules 5, beside `--relay`).
- **Witnessed mailbox** (`internal/relay/mailbox.go`, `witnessed.go`): the mailbox log and its cosigning, `GET
  /relay/v1/{swarm}/checkpoint`, `GET /relay/v1/{swarm}/consistency?old=&new=` and `GET /witness/logs` on the relay;
  `relay.Witnessed`, the reader's copy, and `relay.Fork`, the portable proof. Bridges take entries through it under a
  committee (`ReadRelay`, `witnessedPrefix`), and a host's forced read waits for it (`forcedEntries`); a host's
  `/witness/lists` names its swarms' relays. `TestMailboxIsAWitnessedLog` covers cosigning, a witness down, two of
  three down and one back, a consistency proof past the entries read, both kinds of fork proof, a witness refusing the
  other history, a restart, and checkpoints read from the witnesses. End to end: `TestChaosCommitteeRelayLiesAboutOrder`
  (faults build) splits a handoff with bridges that trust the relay's order (`bridge.TrustRelayOrder`) and doesn't
  with the witnessed mailbox, where every member keeps a fork proof that checks; `TestCommitteeWaitsOutAWitnessOutage`
  and `TestCommitteeReplacesALostRelayWitnessed` as above.
- **A backup that became the relay stays the relay**: a backup that follows a tenure on a proof against a tick from
  before the takeover that made it the relay (tenures that logged no tick of their own, their terms over when they
  began), whose policy named it only the backup, took itself for the replacement again and refused the next handoff's
  move. It now takes the relay a takeover leaves from the policy at the decision's base, which the notice's post
  proves (`follow`), and a newer tick naming it the relay ends it too (`keep`;
  `TestRelayThatBecameTheRelayOrdersPastAStaleTick`). Building `TestCommitteeBackupRefusesALyingNote` found it.
- **A follow note checked against the witnessed mailbox** (`internal/relay/notice.go`; the bridge's
  `judgeFollowLocked` and `bootstrapFor`): receipt ordinals and the readers' check, the refusal of a notice that decides
  nothing, the claim and the evidence, the successor's rule (`inheritWitnessed`) and the note's lie as a `relay.Fork`,
  which `oas verify --relay-fork` checks (kind `note`). `TestRelayStampsNoticeOrdinals`,
  `TestRelayRefusesANoticeThatDecidesNothing`, `TestRelayInheritsAWitnessedDecision`, `TestRelayRefusesALyingNote` (a
  claimed lie, a claimed place holding another notice, a changed target, a decision the witnesses never saw) and
  `TestRelayReadsAnOldNoteAsBefore`; `TestVerifyChecksARelayForkProof` checks a note's proof. `TestBackupTraces`
  replays behaviors of `Backup.tla` drawn on the `next` build with `NoteRule = "first"` and `Step1 = "extended"`, with the lost relay's
  mailbox witnessed and the bridges' evidence in each bootstrap, and a refused notice where the model refuses one. End to end,
  `TestCommitteeBackupRefusesALyingNote` has the relay lie in its note about the tenure its handoff decided, with and
  without a claim, after the incoming member took it over by its move; the relay is lost, and the backup refuses the
  lie, inherits the move, and orders two handoffs. The skip and replacement tests that posted a notice deciding
  nothing now see it refused, `TestRelayDecidesTheReplacementInPlaceOfTheLostRelaysExit` among them: the replacement
  naming the lost relay and win's move, which it posts while the backup holds the lost relay's exit.
- **The red team's open items, closed** (`internal/relay/lies_test.go`, `internal/bridge/replace_test.go`): a relay that
  only waits asks for the members' note on any proof it can't place and takes it up at any tenure, keeping its own
  decisions across bootstraps (`waiting`, `places`, `takesUp`, `Own`, `restoreOwn`;
  `TestAWaitingBackupComesBackFromAFarLie`, `TestARelayTheSwarmLeftCantTakeTheSwarmFromItsSuccessor`); bridges send a
  relay its own note and keep no note they couldn't take a relay back with (`keepsNoteLocked`;
  `TestABridgeKeepsNoNoteItCantTakeARelayBackWith`); a note's skip and `then` are inherited on the evidence of the
  tenure after (`Bootstrap.Next`, `nextLocked`, `inheritNext`, `builtSkip`; `TestALyingNotesSkipIsntInherited`,
  `TestASkipIsInheritedOnItsEvidence`); and a swarm voted onto a committee from rules 4 is stamped from the first proof
  that names it (`Stamps`; `TestRelayStampsNoticesFromTheCommitteeOnAnUpgradedSwarm`, `TestRelayRefusesALyingNote` on
  rules 4 and 5, and `TestCommitteeUpgradedFromRules4ReplacesALostRelay` end to end, whose backup now inherits the lost
  relay's decision on the bridges' evidence). `Backup.tla` models the waiting relay and the far note (`LieFar`, build
  `back`); `TestBackupTraces` replays its behaviors, the made-up note among them.
- **End to end**: `TestCommitteeMovesToANewRelay` votes a committee onto another relay at tenure 2 or later; the change
  waits for the next takeover, the new relay takes the swarm up at that tenure from the old relay's note and orders the
  handoffs after. `TestCommitteeReplacesALostRelay` loses the relay for good mid-term: the log freezes at the next
  `epoch.end`, the members find the relay lost, the incoming member takes the frozen log over with the backup as the
  relay, and the swarm hands on through it. `TestCommitteeRelayJoinsAtALaterTenure` switches twice, so that the third
  relay takes the swarm up at tenure 5 through a pedigree of two notes and orders the handoffs after.

## Left to do

- `oas create --backup-relay` names the backup at the start; a status line naming the backup and the relay a staged
  change will make next is a refinement.
- What [A follow note that lies about its decision](#a-follow-note-that-lies-about-its-decision) leaves open: a relay
  that lies without claiming leaves no portable proof, the tenure a voted committee's stamping starts in, and a made-up
  note of a tenure between a bridge's kept note and its replica.
- A second handoff in `Replace.tla`, for [a move some members missed](#replacing-a-relay-that-is-lost): the incoming
  member's term ends, the bridges that followed it post the replacement of the tenure after, and the stranded bridges
  follow the member on the served mark that notice carries.
