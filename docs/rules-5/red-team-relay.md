# Red team: relay replacement under rules 5

Rules 5 lets a committee swarm change its relay: a voted change waits for the next takeover, a relay named later takes
the swarm up from a chain of follow notes, and a backup replaces a relay that is lost by an exit the quorum signs
([relay-replacement.md](relay-replacement.md)). This is a record of attacks on that path, by an adversary and by bad
luck, run against the real code: the relay (`internal/relay`), the bridge's side of it (`internal/bridge`'s `relay.go`
and `replace.go`), in unit tests and in the in-process e2e rigs (`internal/e2e`). For each attack it says what happened,
how it is classified, and what changed or why it holds.

The attacks ran first against `rules-5` at b617d53, after the five backup wedges the soaks and `formal/relay/Backup.tla`
found (2ac3e0c, 2624fc9, 6b5499c), and again after witnessed follow notes merged (7ea3960), whose new paths they also
attack: notes whose decision a successor inherits only on the evidence that it is the witnessed first notice of its
tenure. Every fix here is the relay's or the bridge's; no state rule, note format or receipt changes. `Backup.tla` gains the
flaky link's early note and the fixed build. Three items it left open (a far note at a waiting backup, a lying skip, and
lies on swarms voted onto rules 5) were closed after, again with no state rule changed: a bootstrap carries evidence of
one more notice (`next`, beside the note, outside its signed text), and a swarm voted onto a committee gets ordinals on
its receipts from the vote on. `Backup.tla` gains the far note (`LieFar`) and the code's build since, `back`.

Classes: a **safety break** is two hosts for one tenure, a split log, or a fork the honest side can't prove; a
**liveness break** a swarm frozen for good; a **recoverable stall** one that ends on its own; **held** nothing broke.
None of the attacks broke safety: members act on the witnessed mailbox's first notice and on certificates, never on a
relay's decision, so a relay that follows the wrong log only stops itself, and with it the swarm.

## Summary

| Attack | Result | Fix, or why it holds | Evidence |
|---|---|---|---|
| The relay lost while a voted change waits in `next_relay` | **Liveness break**: the next relay, the replacement relay then, took the swarm up as for a handoff the old relay orders, decided nothing, and refused the incoming member's log; with no backup, no bridge even kept a note to take it up from | The next relay takes the swarm up as the replacement; a note need not name it when the post's proof does; bridges keep the note whenever a committee hosts | `TestNextRelayReplacesARelayLostWhileTheChangeWaits`, `TestCommitteeReplacesARelayLostWhileAChangeWaits` |
| A faulty member takes the backup up from an old note with a decision | **Liveness break**: the backup answered 401, never 409, to proofs three tenures past it, so no bridge sent the fresh note | A proof of a tenure past the relay's asks for a note (409) | `TestBackupTakenUpFromAStaleNoteAsksForAFresherOne` (rules 5, and rules 4 voted onto a committee) |
| The backup decides a replacement the swarm doesn't take (one member's failed link, or a faulty member), then the relay is lost before following the next tenure | **Liveness break**: the backup took the incoming member's log only with the replacement's certificate, which the handoff's log never carries | The backup's own replacement gives way to the relay's handoff decision of the same member at the same base | `TestBackupsOwnReplacementYieldsToTheHandoffTheSwarmTook` |
| A third relay named while the backup orders the swarm, then the backup lost | Held for a new relay; **liveness break** for a relay the voters name again after the swarm left it | A re-elected relay asks for a note (409) on a proof past what it holds | `TestAThirdRelayReplacesTheBackupOnceItIsLostToo` |
| A relay the swarm left signs a note at a far tenure and takes the relay that orders the swarm up from it | **Liveness break**, with no member needed: the relay refused every member for good | A relay that orders the swarm takes a later tenure up only from a bootstrap carrying a note it signed itself | `TestARelayTheSwarmLeftCantTakeTheSwarmFromItsSuccessor` |
| The same lie at a backup still waiting | **Liveness break**, closed since | A relay that only waits asks for the members' note on any proof it can't place and takes it up at any tenure, keeping its own decisions; bridges send a relay its own note and keep none they couldn't take it back with | `TestAWaitingBackupComesBackFromAFarLie`, `TestABridgeKeepsNoNoteItCantTakeARelayBackWith`, `Backup.tla`'s `backup-far` |
| A faulty member fills the backup's mailbox while the relay is fine | **Liveness break**: once the relay was lost, the replacement and every signature were refused as full | Exit notices and signatures of the next two tenures are kept past the limits, one of each a key a tenure | `TestBackupKeepsTheReplacementPastAFullMailbox` |
| A note that lies by disowning its decision: no `firsts`, or no `by` | **Liveness break**: the witnessed-notes check was skipped and the lie inherited on its word | An ordinal in the relay's own witnessed mailbox shows it stamps; a decision with no `by` stands only when the note before gave it so; bridges send their evidence beside such notes | `TestRelayRefusesALyingNoteThatDisownsItsDecision`, `TestCommitteeBackupRefusesADisowningNote` |
| A note that lies about its `then`, at a relay a voted change makes the swarm's | **Liveness break**: the next relay kept the then, refused the next host's log, and had no note to be taken further from | A relay a takeover makes the swarm's drops a `then` another relay decided | `TestNextRelayOrdersTheTenureAfterItsTakeoverItself` |
| A note that lies about its `skip` | **Liveness break**, closed since | A skip, or a `then` of the tenure after the decision, is inherited only on the evidence that it is the first notice of its tenure in the deciding relay's witnessed mailbox, and the skip that evidence shows in place of a note's that isn't | `TestALyingNotesSkipIsntInherited`, `TestASkipIsInheritedOnItsEvidence` |
| A lying note on a swarm voted onto rules 5 from rules 4 | **Liveness break**, as witnessed notes left it; closed since | The relay stamps ordinals from the first proof whose policy names a committee | `TestRelayRefusesALyingNote` (rules 4 and 5), `TestRelayStampsNoticesFromTheCommitteeOnAnUpgradedSwarm` |
| The relay and the backup down together across a handoff, back in either order | Held: a stall for the outage | Nothing acts while both are down; either relay's order gives the same host | `TestCommitteeRelayAndBackupDownAcrossAHandoff` |
| A faulty member's replacement to another member than `moving`, first at the backup | Held | No honest bridge signs it; the members' certificate moves the backup as a carried takeover | `TestBackupFollowsTheReplacementTheMembersSignedPastAFaultyOne` |
| Backup restarts: after taking a note up in place of its own decision, between saving its trust and appending, with posts in flight | Held | A decision from the note it took the swarm up from survives a restart; its own is dropped with the notice a crash kept out | the yields test restarts the backup; `Backup.tla`'s trace replay |
| Bootstraps as a denial of service; the pedigree and note bounds | Held, with a residual: 32 relay changes in a swarm's life | Verification is bounded and runs outside the lock; a note is bounded by the policy's own bounds | analysis below |
| Made-up swarms use up a backup's mailboxes, or every relay's bytes | **Open** (liveness), a known limit whose cost replacement raises | A backup is a new swarm to its relay exactly when it is needed; bytes across mailboxes bind even a handoff's move | `TestMadeUpSwarmsLeaveABackupNoRoom`, analysis below |

## What broke

### The relay lost while a voted change waits

**Attack.** Voters move a committee swarm onto another relay; the change waits in `policy.next_relay` for the next
takeover, as rules 5 has it. The relay is lost for good before then, mid-term. The state's replacement relay is now the
next relay ("`next_relay` when a change waits, else `backup_relay`"), and the model's `Replace.tla` checks exactly that
under `Vote = "staged"`: the next relay decides the members' replacement and follows the incoming member's log by its
certificate.

**What happened.** Three things, each enough to freeze the swarm for good.

- The code took a next relay up as `Inherited`, as for a handoff the old relay orders: it decided nothing. When the lost
  relay's note held no decision of the next tenure (lost mid-term, before the log froze), the members' replacement
  decided nothing either; the incoming member took the log over with the quorum's certificate, and the next relay,
  holding no decision, couldn't place a proof of that log. It asked for a fresher note (409), which the lost relay
  could never sign. `TestNextRelayReplacesARelayLostWhileTheChangeWaits` failed on b617d53 with "the next relay's
  decision once the replacement came: nil".
- A relay learns ticks only from posts, so a relay lost soon after the vote passed signs notes whose policy names no
  next relay. A bootstrap's last note had to name the relay it takes up, so the next relay refused every bootstrap
  ("the last follow note's relay doesn't find this relay named by the swarm's policy").
- Bridges kept the relay's follow note only while the policy named a relay to come after it. A swarm with no backup
  that votes a change, whose relay is lost before a bridge reads it again, left no member holding any note.

`TestCommitteeReplacesARelayLostWhileAChangeWaits` loses the relay the moment the change passes; it froze at the
handoff, "RELAY relay-1 hasn't answered ... this bridge reads relay-2", with every post to relay-2 refused.

**Fix.**

- A relay taken up from a note that names it as the next relay, or only as the backup, is `Replacing`: it decides only
  an exit that names it, and still takes over the note's decision. Only a note that names it as the relay makes it
  `Inherited`. A next relay never decides a notice the old relay orders, which names no relay, so the old relay's
  handoff and its own replacement can't both be decided by it; a faulty member's early replacement there gives way to
  the old relay's decision (the third fix below).
- A bootstrap's last note need not name the relay: the post's own proof, a checkpoint of the log the note's relay
  followed, checked under that relay's trust as it would have checked it, must show a tick whose policy names it, which
  `verifyProof` requires of every proof, and the relay keeps the bootstrap only with a post it admitted.
- A bridge keeps its relay's note whenever a committee hosts, not only once a relay after it is named.

### A stale bootstrap, and a relay the voters name again

**Attack.** Any member can take a backup up while the relay is fine: the relay's note names the backup, so the backup
takes the swarm up as the replacement. A faulty member keeps an old note whose decision the swarm took three handoffs
ago (notes are public: `GET /relay/v1/{swarm}/follow`) and a proof of that tenure's log, which is fresh against the old
note's newest tick, and takes the backup up from it before any honest member posts there. Separately, by bad luck: a
relay that ordered the swarm and was lost (or voted out) is named again later, as the backup or the next relay, and the
relay it would replace is then lost too.

**What happened.** Both relays hold a tenure the swarm left, and answer a member's proof of the current tenure's log
with 401: the relay asks for a note (409) only while it holds nothing, or was taken up from a note and holds no
decision. The stale backup held the old note's decision; the re-elected relay held its own trust, neither inherited nor
replacing. Bridges send the note they keep only on a 409, and their fallback, a proof under the host before, places
neither relay. Every post was refused for good, and at the frozen log there is no relay after either.

**Fix.** A relay that can't place a proof of a tenure past the one it follows (the tenure its checkpoint's origin
claims, read unchecked) answers 409, under a committee, unless it orders the swarm and the proof is of the log it
decided, which it refuses for what the proof lacks (a certificate) and no other relay's note gives. The claim only turns
the refusal into the request; the bootstrap is checked on its own, and takes the relay further only by `takesUp`'s
rules. The 409's error wraps the 401's, so a caller checking for `ErrNeedProof` still finds it, and a bridge whose 409
no note answers tries the proof under the host before, as after a 401. (The first cut answered 409 to that ordering
relay's case too, and `TestRules5RelayFollowsAnExitByItsCertificate`, which expects 401 there, caught it in the
fullcheck.)

### The backup's own replacement, which the swarm didn't take

**Attack.** One member's link to the relay fails while a handoff is frozen: it finds the relay lost after
`handoff_rounds`, posts the replacement to the backup with the note it kept, which predates the incoming member's move,
and the backup decides it. The other members still read the relay, whose first notice is the incoming member's move,
and the incoming member takes the log over by the handoff, unsigned. The relay is then lost mid-term, before any post
moved it to the new log. A faulty member can do the same on purpose. (Witnessed notes made bridges keep reading a relay
that lies in its notes for this reason; a failed link reaches the same state honestly.)

**What happened.** At the next handoff the members turn to the backup. Its own decision of the tenure was the
replacement, which needs the quorum's certificate; the handoff's log carries none. It refused every proof of that log
(401), and the relay's note, whose decision is the move, couldn't take it further: same tenure, and the backup's own
decision is never replaced. Frozen for good.

**Fix.** At the same tenure, a backup's own replacement gives way to the note's decision when that is the incoming
member's move to the same member at the same base (`decision.yields`): both give that member the tenure, the members
follow its `host.exit` of either kind, and only the handoff's log can be the one the swarm took without the replacement's
certificate. With the 409 above the bridges send the note, and the backup follows the log and decides the next
replacement. The test restarts the backup after the swap: the move is the note's, kept across the restart.

### A relay the swarm left takes its successor's swarm

**Attack.** A bootstrap's first note is signed by the genesis's relay and each later one by a relay the note before
names; any relay in that chain, the genesis's among them, signs notes a bootstrap check takes. A relay the swarm left
(lost and come back, or voted out: one the members may have replaced for misbehaving) signs a note at tenure 1000 of a
log a key of its own hosts, with no witnesses, naming the relay that now orders the swarm; and posts there a message
with a proof of that log. It needs no member.

**What happened.** `takesUp` takes any bootstrap of a later tenure. The relay that orders the swarm took the made-up log
up, and refused every member's proof from then on; it still answers reads, so no bridge finds it lost, and the swarm
froze for good at its next handoff, unless voters stopped the committee first.

**Fix.** A relay that orders the swarm (it follows a tenure as its relay: neither inherited nor replacing) takes a later
tenure up only from a bootstrap carrying a note it signed itself at the tenure it follows or later. A relay the voters
name again after the swarm left it finds its own note in the chain: the relay after it took the swarm up from that note.
A relay the swarm still names (a backup, say) can still append its own note after the current relay's and lie: that is
the trusted relay's residual, as below.

**The same lie at a backup still waiting, closed since.** A backup that holds only another relay's note took up any
note of a later tenure from the relays in the chain, and a lying relay's note at a far tenure, with a proof of its
made-up log, wedged it for good: honest notes, all of earlier tenures, couldn't take it back, and it answered every
member's proof 401, since it claimed an earlier tenure than the one it followed.

*Why not anchor the note.* Every field of a note but its decision stands on its word: its tenure, host, log origin and
witness rule. Anchoring them would carry each change of host and witness rule since the genesis, the replay of tenures a
note exists to spare, and a witness doesn't help on its own: it takes a new log from any list it reads (a relay's
`/witness/logs` among them) when the origin is in the namespace of the key's name, first come, so a relay can have a
made-up log at a tenure the swarm hasn't reached cosigned by the swarm's own witnesses.

*The fix: a relay that only waits follows the members.* A relay taken up from a note that holds no decision its own
notice made (`waiting`) holds nothing of its own mailbox, only the note's word, so it is no reason to refuse a member:
it answers 409 to any proof whose log it can't place, whatever tenure the proof claims, and takes the note the member
sends then up at any tenure, earlier or the same, when the post's proof checks under it (`takesUp`). The lying relay can
take it away again with its next post, and each member's post takes it back; the decisions a relay's own notices made
survive both (`Own`: kept across bootstraps, held again once the relay is back at the tenure before them), so the
replacement the members acted on in its mailbox is never lost to a lie. Two bridge changes make the note the members
send one that takes the relay back: a bridge sends a relay its own note when that is the note it keeps (it used to send
nothing, and the members that had turned to the backup held only the backup's note), and keeps no note past its
replica's tenure, of its replica's tenure under another log, before the note it keeps or of that note's tenure under
another log (`keepsNoteLocked`): otherwise the note a lie took the backup to would replace the honest one at the next
read. A relay that orders the swarm, or holds a decision of its own, is taken elsewhere only as before.
`TestAWaitingBackupComesBackFromAFarLie` has the lost relay take the waiting backup up at tenure 1000, the members'
replacement take it back and decide, the lost relay take it again to tenure 2000, past that decision, and the incoming
member's log, by the replacement's certificate, take it back holding its own replacement, across a restart; once it is
the relay, the next lie is refused. `Backup.tla` models it (`LieFar`; `backup-far-prefix` finds the wedge on the
red team's build, `yields`, and `backup-far` and `backup-far-live` pass on the code's, `back`).

*The cost.* Churn: a lagging member's post can take a waiting relay back to the older note that member holds, and the
next post of a member that isn't lagging takes it on again. And a residual: a bridge can't check a note of a tenure
between the one it keeps and its replica's, so a relay that lies within that window, at most a tenure wide, could leave a
bridge keeping a note that doesn't take the relay back; the other bridges' notes still do.

### A full mailbox at the backup

**Attack.** A faulty member takes the backup up from the relay's note while the relay is fine and fills the swarm's
mailbox there within its key's limits: at 64 KiB a message and 60 a minute, one key fills the default 64 MiB in about
17 minutes, under its 2,000-entry limit. Nothing reads the backup until the relay is lost.

**What happened.** When the relay was lost, the members' replacement and every exit signature were refused as full
(507). Only a standby's `host.move` was kept past the limits, and the backup decides none while it replaces. Frozen for
good. The relay that orders the swarm had the same hole for exits and skips (a full mailbox there left a silent winner
unskippable); the fix covers it too.

**Fix.** A member's exit notice (`host.failure`) and exit signature (`exit.sign`) of the next two tenures are kept past
the per-key and per-swarm limits, held only to the relay's bytes and the key's rate, one of each a key a tenure, as a
standby's `host.move` already was. Before the proof is checked (which may move the relay on, from a note or to the next
tenure's log) any later tenure passes the precheck; after, the two-tenure window is the proof's.

### Notes that disown their decision

**Attack** (on witnessed notes, 7ea3960). A successor checks a note's decision against the evidence only for a note that
says `firsts`, and only for a decision that names its deciding relay (`by`): an old relay's note, and a decision taken
over from one, stand on their word. A relay that stamps ordinals and lies leaves `firsts` out, or `by` empty.

**What happened.** The successor inherited the lie on its word, and bridges, which keep their own evidence only beside a
note that names the relay's own decision, sent none. In `TestCommitteeBackupRefusesALyingNote`'s setting the backup then
refused every proof of the incoming member's log, and the swarm froze for good. The unit test failed on 7ea3960 with the
backup deciding bob's exit, the second notice of the tenure.

**Fix.** A note without `firsts` is an old relay's only while the bootstrap's evidence shows no ordinal in that relay's
own witnessed mailbox; with one, its decision is checked as that relay's own. A decision with no `by` stands on its word
only when the note before it in the bootstrap, which its relay took the swarm up from, gave it so; else it isn't
inherited, and the evidence's first notice is, where the evidence is of the note's own relay. Bridges keep their own
evidence beside a note that names no deciding relay too, and the successor uses it only where the note's word doesn't
stand. Old notes read as before (`TestRelayReadsAnOldNoteAsBefore`, `TestRelayInheritsADecisionTakenOverFromAnOldNote`).
No portable proof follows: a note carries no time, so a relay that signed an old note and stamps later isn't caught by
the two together.

### A `then` at a relay a takeover makes the swarm's

**Attack.** A relay with a voted change waiting signs a note whose decision of the handoff is honest and witnessed, and
whose `then` (the tenure after, decided while the relay waited to follow the decided host) is made up. Witnessed notes
inherited `skip` and `then` on the note's word beside a decision that checks (since, only on their own evidence:
[below](#a-lying-skip-closed-since)).

**What happened.** The next relay followed the incoming member's log, which the takeover made the swarm's relay, and the
`then` became its decision of the tenure after. It decided nothing more, refused every proof of the next host's log, and,
being the relay, had no note to be taken further from: frozen for good. An honest `then` does the same harm: the tenure
after a takeover that applies a change is ordered by the relay the change names, from its own mailbox, which every
member reads then, not by the notices the old relay held.

**Fix.** A relay taken up from another's note, at the takeover that makes it the swarm's relay (the replacement it
decided, a voted change, or the policy there), drops a `then` it didn't decide itself.

## What holds, and what stays open

### A lying `skip`, closed since

A skip of the incoming member's tenure has its base in the tenure the old relay orders, so it is the old relay's order,
and a successor needs it: the members may take the skip's target. The next relay inherited a made-up skip beside a
witnessed decision, became the swarm's relay, and refused the next host's log for good.

*Fixed.* A skip, or a `then` of the tenure after the decision, is inherited only on the evidence that it is the first
notice of its tenure (t+2) in the deciding relay's witnessed mailbox, as the decision is (`inheritNext`); a skip that
evidence shows in the note's own relay's mailbox is inherited in place of one the note leaves out or makes up
(`builtSkip`). The relay serves that evidence beside its note (`next`), and bridges keep their own (`relay-follow.json`,
`next`) and send it. Rule 2 makes it sound: a relay keeps a notice of a tenure it holds no decision of only when it
decides it, and a mark that a winner served decides nothing, so the first notice of t+2 is the relay's skip or its
`then`, and no notice before a skip showed the winner served. `TestALyingNotesSkipIsntInherited`: the made-up skip isn't
inherited, and the next relay orders tenure 2 itself; `TestASkipIsInheritedOnItsEvidence`: an honest skip is, from the
note or, when the note leaves it out, from the bridges' evidence, and the backup follows the skip's target by its
certificate; without evidence it isn't.

*Why a `then` couldn't wedge, and gets the evidence anyway.* An inherited `then` is followed by a relay that stays the
replacement, which follows the takeover the members then sign by its certificate (deciding the replacement in place of
an inherited exit, `lostExit`, or following it carried), or is dropped at the takeover that makes the relay the swarm's,
which orders that tenure from its own mailbox (`TestNextRelayOrdersTheTenureAfterItsTakeoverItself`). It sits on the same
evidence because it is the same notice, the first of t+2, and costs nothing without it. A `then` after a skip (t+3) is
never inherited, by the same reasoning.

### Swarms voted onto rules 5, closed since

`TestBackupTakenUpFromAStaleNoteAsksForAFresherOne` runs on a rules-4 genesis voted onto a committee as well, and every
fix here is rules-agnostic: the 409 asks for a note once a proof's policy names a committee. Such a swarm had no
ordinals, so its notes stood on their word, and every lie above that witnessed notes catch wedged its successors there.
*Fixed:* a relay stamps a swarm's notices from the first post whose verified proof's policy leaf names a committee, as
the design proposed (`Stamps`, never cleared), says `firsts` and refuses a notice that decides nothing from then on.
Receipts change at the vote, so the members' bridges, standbys and hosts must run the build that reads a sixth line
first; at the tenure the stamping starts in, a notice kept before the vote may stand ahead of the decision, which a
successor then doesn't inherit ([relay-replacement.md](relay-replacement.md#a-swarm-voted-onto-a-committee)).
`TestRelayStampsNoticesFromTheCommitteeOnAnUpgradedSwarm`, `TestRelayRefusesALyingNote` on rules 4, and
`TestCommitteeUpgradedFromRules4ReplacesALostRelay`, whose backup now inherits on the bridges' evidence.

### The relay and the backup down together

`TestCommitteeRelayAndBackupDownAcrossAHandoff` takes both down mid-term. The log freezes, the members find the relay
lost and can't reach the backup, and nothing moves: no takeover while both are down, however long. Backup first: the
members replace the relay there, and the relay, back later, is retired (the policy at the new tenure's ticks names
another relay). Relay first: the bridges go back to it (`probeLostRelay`) and the handoff proceeds by the incoming
member's move; the relay is then lost for good mid-term and the backup replaces it. A stall for the outage. Where the
backup took a replacement before the relay came back, the swarm may take the handoff instead: that is the state the
yields fix ends.

### A faulty replacement to another member

A faulty member posts the backup a replacement naming another member than `moving`, first. The relay doesn't check the
target against `moving` (it checks the base and the policy's standbys), so it decides it. No honest bridge signs it, the
rules wouldn't take it, and the members' replacement to `moving` gathers the quorum; the backup follows that takeover as a
carried one, by its certificate. Held.

### Restarts

The backup's restart points were the model's (`Backup.tla`: a restart drops posts in flight and every decision whose
notice the mailbox doesn't hold, except what the note it took the swarm up from gave; a crash between saving the trust and
appending the notice). The new paths keep that rule: a decision taken in place of the backup's own (yields) is the note's,
and survives a restart (the yields test restarts the backup after it); a next relay's replacement is its own notice; a
bootstrap taken up from a note that doesn't name the relay is kept only with the post that showed it named, which the
mailbox then holds. Two posts in flight with bootstraps are checked against the same trust and re-checked under the lock
(`takesUp`), as before. The trace replay (`TestBackupTraces`) passes on every change here.

### Bootstraps and the relay's bounds

A post may carry 33 notes of 16 KiB; each is opened under at most three keys, outside the relay's lock, after the
precheck of the key's limits and rate, and only for a swarm whose genesis the post carries. Cost: at most about 100
Ed25519 checks a post, a few milliseconds, where a membership proof costs half a dozen; no state is kept unless the post
is admitted. Fresh keys pass the rate limit, so this is a relay's CPU per post, which an attacker spends anyway with
junk proofs: held, as any public endpoint's cost. A note is bounded by the policy's own bounds (4 standbys, 4 witnesses,
3 relays): a few KiB (1.9 KiB for a committee of two with one witness and a witnessed claim), well under 16 KiB. The
pedigree bound, 32 relays in a swarm's life, counts every change, replacements and re-elections included: a swarm that
changes relays more often can't bootstrap a relay after the 32nd. Residual, as designed.

### Made-up swarms and the relay's room

Anyone can make a swarm whose policy names a relay, with its own host key and witnesses, and post there: its genesis's
host key checks its proofs, or its own made-up relay signs the notes that take another relay up. `docs/protocol.md`
records that made-up swarms "can still use up its mailboxes, which takes it away from new swarms" (1,000 by default).
Relay replacement makes that sharper. A backup, or a voted next relay, holds nothing of the swarm until the relay is
lost: it is a new swarm to its relay exactly when it is needed, and a relay whose mailboxes made-up swarms used up
refuses the replacement (507), for good. And the bytes across mailboxes (1 GiB by default) bind every post, a
standby's `host.move` and the exits kept past the other limits included: sixteen made-up swarms of 64 MiB, posted from
fresh keys in minutes, stop every committee that relay orders at its next handoff, while its reads still answer, so no
bridge finds it lost. Open: the relay has no admission control a made-up swarm can't pass. Two mitigations within the
current design: bridges take the backup up while the relay is fine (any member's post does it, so a backup always
holds a mailbox for the swarms that name it), and a relay keeps room, within its bytes, for the swarms it already holds,
refusing a new swarm's posts before an old one's move.

### Re-electing a relay lost in a narrow window

A relay that orders the swarm takes a later tenure up only from a bootstrap that carries a note it signed at the tenure
it follows or later. A relay lost right after a post moved it to the next tenure, before any bridge fetched its note
again, follows a tenure past the note the next relay took the swarm up from; named again later, it refuses every
bootstrap and the swarm waits on it. A bridge fetches the note after each read that brought entries, so the window is
one read; and the voters chose that relay. Residual.

### What stays open

- **Made-up swarms and the relay's room** (above): open, a known limit.
- **Re-electing a relay lost in a narrow window** (above): residual.
- **The tenure a voted committee's stamping starts in**: a notice of the next tenure kept before the vote has no
  ordinal, so a successor of a relay lost within that tenure inherits nothing for it and asks for a note; a backup still
  decides the members' replacement. Residual.
- **A made-up note between a bridge's kept note and its replica's tenure**: a bridge can't check it against a log it
  follows, and keeps it; a relay that lies would have to make one up of that tenure, at most one wide, between two of a
  bridge's reads, and take a relay that only waits up from it. Residual.
- **A relay that lies about a skip leaves no portable proof**: its note's skip claims no place, so the lie is refused,
  not proven. Residual.

## The model

`Backup.tla` modelled one backup taken up from one note, R's last; the breaks above live outside that: two notes of one
tenure, a relay that orders the swarm taking a note up, the next relay as the replacement (`Replace.tla` has it,
`Vote = "staged"`, but abstracts how a relay is taken up), the relay's limits, and the `then` a takeover to a new relay
inherits. The yields break is one the model can express, so it now does: `EarlyNote` lets a member take the backup up
from R's note of before R decided In's move and post it the replacement (`PostReplEarly`), while the others take tenure 1
by In's move. On the build before the fix (`next`), `backup-early-prefix` violates `TakesTheNextLog` in four states; the
code's build (`yields`: the backup's own replacement gives way to R's handoff decision, and a proof past its tenure asks
for the note) passes `backup-early` (`Safety`, `NotWedged`; 1,977,780 distinct states, 20 s with 14 workers). The other
backup configs give the counts the README records, unchanged ([formal/relay/README.md](../../formal/relay/README.md)).

The far note is one the model can express, so it now does: with `LieFar`, the lost relay R takes the backup up from a
note it made at a far tenure of a log only it holds, at any point, up to `MaxLies` times (`PostLie`). On `yields`,
`backup-far-prefix` violates `TakesTheSwarmBack` (a backup ahead of the swarm takes a proof of the swarm's latest log
back, or of the log before) in three states. The code's build since, `back` (a waiting backup asks for a note on any
proof it can't place and takes it up at any tenure; its own decisions and `then`s survive bootstraps; it refuses a
notice of a tenure it passed while it waits; members send a proof of the log before when theirs is refused, as bridges
do), passes `backup-far` (`Safety`, `NotWedged`, `InheritsTheFirst`, `OwnNoteFirst`, two lies, 8,089,227 distinct
states) and `backup-far-live` (`HandoffsProceed`). TLC found the refusal and the surviving `then` on the way: without
either, a backup taken back from the lie decided a tenure by a notice that wasn't the first of it in its mailbox
(`OwnNoteFirst`). The lying skip isn't expressible (the model has no skips), nor which swarms stamp (it is
rules-agnostic); the unit tests carry those
([formal/relay/README.md](../../formal/relay/README.md#a-lie-at-a-far-tenure)).

## Tests and how they run

- `internal/relay/redteam_relay_test.go`: every unit test above. They run in the `race` step (`go test -race ./...`)
  and CI's go-linux legs.
- `internal/e2e/relay_redteam_test.go`: `TestCommitteeReplacesARelayLostWhileAChangeWaits`,
  `TestCommitteeBackupRefusesADisowningNote` (with `relay_note_test.go`'s lying relay, which now also disowns) and
  `TestCommitteeRelayAndBackupDownAcrossAHandoff`. They skip under the race detector, like the other committee e2e
  tests; the fullcheck's `e2e-norace` step runs them (`-run ...|TestCommittee|...`), and CI's e2e list names the first,
  the one a minute long. With them and the witnessed notes' `TestCommitteeBackupRefusesALyingNote`, the `e2e-norace`
  set runs past the fullcheck's 1,800 s budget for that step; it needs 3,600 s, or splitting.
- No chaos test was needed: the attacks are posts any member or relay can make, which the unit tests make directly, and
  outages, which the e2e rigs' `relayGone` and `restartable` relays give.
- The items closed since: `internal/relay/lies_test.go` (the far note, the skip, the stamping of an upgraded swarm),
  `notice_test.go`'s `TestRelayRefusesALyingNote` on rules 4 and 5, `redteam_relay_test.go`'s
  `TestALyingNotesSkipIsntInherited`, and `internal/bridge/replace_test.go`'s
  `TestABridgeKeepsNoNoteItCantTakeARelayBackWith`, in the race step;
  `TestCommitteeUpgradedFromRules4ReplacesALostRelay` end to end, in CI's committee legs, whose backup now inherits the
  lost relay's decision on the bridges' evidence of a stamped first notice. A far note or a lying skip end to end needs
  a made-up log the e2e rigs can't make without the relay tests' world; the unit tests, the model and its trace replay
  on the Go relay carry them.
