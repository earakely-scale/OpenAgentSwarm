---------------------------- MODULE Backup ----------------------------
(***************************************************************************)
(* The backup relay of a rules-5 committee as internal/relay runs it,      *)
(* after the swarm's relay R is lost for good. Host A's log froze at F1   *)
(* for In (moving); E1 is an earlier point of it. R's first notice of      *)
(* tenure 1 may be an exit a member posted from E1 that never gathered     *)
(* the quorum. The backup Rp takes the swarm up from R's last follow note  *)
(* and inherits its decision; members who find R lost post and sign the   *)
(* replacement at Rp, and the swarm takes tenure 1 by it, by a carried     *)
(* exit that gathered the quorum, or by In's move on R. Then the log       *)
(* freezes for N, and the swarm takes tenure 2 by the first notice in      *)
(* Rp's mailbox that the members take.                                     *)
(*                                                                         *)
(* Rp is modelled as the code has it: a post's proof is checked against    *)
(* the trust Rp holds when it comes in, outside the lock (Send), and kept  *)
(* later under the lock (Apply), where it may move Rp to the log it        *)
(* proves (keep), and its notice may decide the next tenure (decide), mark *)
(* a handoff's winner served, or decide the tenure after (Then). Rp may    *)
(* restart, which drops posts in flight and every decision whose notice    *)
(* its mailbox doesn't hold (trustLocked), and may crash between saving    *)
(* its trust and appending a notice. Build is the code: "pre" before       *)
(* 2ac3e0c, "lostexit" at 2ac3e0c, "fixed" from 2624fc9 to d0dc885,       *)
(* "next": the two changes this model proposed (KeepsNoteDec), which      *)
(* ended the wedges it found; "yields", the relay red team's fixes; and    *)
(* "back", the code since: a backup that waits on a note goes back to the  *)
(* swarm from a note that a lie at a far tenure took it away from, and its *)
(* own decisions survive the bootstraps. A restart may move Rp onto        *)
(* UpgradeTo, as the soak's backup was restarted on 2ac3e0c. The R3        *)
(* constants model a follow note that lies and the checks a successor      *)
(* makes of it; LieFar a lying R that takes Rp up from a note it made at a *)
(* far tenure of a log no member holds.                                    *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, Sequences

CONSTANTS
    Build0,      \* the build Rp starts on: "pre", "lostexit", "fixed" or "next"
    UpgradeTo,   \* the build a restart may move it to (Build0 for none)
    RFirsts,     \* R's first notice of tenure 1, by name (RStmt): "none", "move", "exitIn", "exitC", "exitInF" or
                 \* "exitCF"
    SignerSets,  \* the sets of voters that may have signed R's first notice, when an exit, before R was lost
    Notes,       \* what R's last follow note decides: "first" (R's first notice), "stale" (nothing yet), or a lie,
                 \* "later" (a notice behind the first in R's mailbox) or "made" (one no notice made)
    NoteRule,    \* how Rp takes the note's decision: "trust" (on its word, e1e33b1), "drop" (only when it is R's
                 \* witnessed first notice, else none: R3 as the design first had it), "first" (R's witnessed first
                 \* notice, which the bootstrap's evidence shows, whatever the note says: R3 as the witnessed-notes
                 \* work builds it)
    Step1,       \* R3's step 1 at Rp: "off" (the code), "undecided" (refuse a notice that doesn't decide while Rp holds
                 \* no decision, as the doc designs it), "extended" (see Kept)
    FreshNote,   \* a bridge that followed R's decision holds a note that carries it (R3's step 5)
    EarlyNote,   \* a member takes Rp up before R decided, from R's note of then, and posts it the replacement: one whose
                 \* link to R failed while the others still read R, or a faulty one (docs/rules-5/red-team-relay.md)
    LieFar,      \* R, faulty, takes Rp up from a note it made at a far tenure of a log only it holds, at any time, with a
                 \* proof of that log: R needs no member, since it makes the log's members up
    MaxLies,     \* how many times, at most
    Crash,       \* Rp may crash between saving its trust and appending a notice
    Lagging,     \* members may post with a proof of the log of a tenure the swarm left
    MaxFly,      \* posts checked and not yet kept, at most
    MaxRestarts  \* Rp's restarts and crashes, at most

Builds == {"pre", "lostexit", "fixed", "next", "yields", "back"}
ASSUME Build0 \in Builds /\ UpgradeTo \in Builds /\ LieFar \in BOOLEAN /\ MaxLies \in Nat
ASSUME NoteRule \in {"trust", "drop", "first"} /\ Step1 \in {"off", "undecided", "extended"}
ASSUME Notes \subseteq {"first", "stale", "later", "made"} /\ {FreshNote, EarlyNote, Crash, Lagging} \subseteq BOOLEAN

Voters == {"founder", "alice", "bob"} \* the exit electorate, one principal each; two of them are the quorum
Quorum(S) == 3 * Cardinality(S) >= 2 * Cardinality(Voters)

\* A statement of tenure t: In's host.move ("move"), a member's exit ("exit") or the replacement naming Rp ("repl"),
\* to host h from base b. E1 < F1 are in A's log (tenure 0); F2In and F2C are where tenure 1's log froze for N, in In's
\* log or C's.
St(t, k, h, b) == [t |-> t, k |-> k, h |-> h, b |-> b]
NoS == St(0, "-", "-", "-")
Move1 == St(1, "move", "In", "F1")
Repl1 == St(1, "repl", "In", "F1")
RStmt(x) == CASE x = "move" -> Move1
              [] x = "exitIn" -> St(1, "exit", "In", "E1")
              [] x = "exitC" -> St(1, "exit", "C", "E1")
              [] x = "exitInF" -> St(1, "exit", "In", "F1")
              [] x = "exitCF" -> St(1, "exit", "C", "F1")
              [] OTHER -> NoS
F2(h) == IF h = "In" THEN "F2In" ELSE "F2C"
BaseSize(b) == CASE b = "E1" -> 1 [] b = "F1" -> 2 [] OTHER -> 3
\* The log a base is a point of: its tenure and host, which make its origin.
BaseLog(b) == IF b \in {"E1", "F1"} THEN [t |-> 0, h |-> "A"] ELSE [t |-> 1, h |-> IF b = "F2In" THEN "In" ELSE "C"]
Certify(s) == s.k \in {"exit", "repl"} \* an exit at a rules-5 base takes the quorum's certificate
Handoff(s) == s.k \in {"move", "repl"}  \* a move, or a replacement, from a frozen handoff

\* A notice: its statement and author. Its message id is the pair: the same author posting the same statement posts the
\* same message, to either relay.
Notice(s, a) == [s |-> s, a |-> a]
NoN == Notice(NoS, "-")
NoO == [t |-> 0, h |-> "-"]
\* A decision: its statement, its notice, whether R's note gave it ("note"), Rp's own notice made it ("rp"), or it is
\* a takeover a proof shows by its certificate alone ("carried"); the notice that showed a handoff's winner served
\* (sv); and, on a Then, the origin of the log it was decided against (from).
NoDec == [s |-> NoS, n |-> NoN, src |-> "-", sv |-> NoN, from |-> NoO]
Dec(s, n, src) == [s |-> s, n |-> n, src |-> src, sv |-> NoN, from |-> NoO]

VARIABLES
    rp,        \* Rp's trust: on (it holds the swarm), the tenure t it follows and the statement s that began it,
               \* dec (the next tenure's decision), then (the one after), repl (Replacing)
    mbox,      \* the notices in Rp's mailbox, in order
    fly,       \* posts Rp checked and hasn't kept: notice, proof, whether they carried the bootstrap, and the verdict
    took,      \* the statement by which the swarm took each tenure, or NoS
    served1,   \* every takeover of tenure 1, to check that one host takes it
    restarts,
    build,
    own,       \* the first decision Rp's own notice made of each tenure: R1's history
    rfirst,    \* R's first notice of tenure 1, its statement or NoS
    sgn,       \* the voters that signed it on R
    note,      \* what R's last follow note decides
    lies       \* how many times R took Rp up from a note at a far tenure (LieFar)

vars == <<rp, mbox, fly, took, served1, restarts, build, own, rfirst, sgn, note, lies>>

LostExitFix == build \in {"lostexit", "fixed", "next", "yields", "back"}
StaleFix == build \in {"fixed", "next", "yields", "back"}
\* "next" is "fixed" with the two changes this model proposed, the code's since: a restart keeps a decision R's note
\* gave, and a verdict whose takeover carries the quorum's certificate moves Rp as a carried one does, though the
\* decision it was checked against was replaced meanwhile.
KeepsNoteDec == build \in {"next", "yields", "back"}
\* "yields" is "next" with the relay red team's fixes (856f2ee to b2013bc): Rp's own replacement gives way at the same
\* tenure to R's decision of In's move at the same base, which the swarm may have taken instead (Yields), and Rp asks
\* for R's note (409) on a proof of a tenure past the one it follows.
YieldsFix == build \in {"yields", "back"}
\* "back" is "yields" with the fix of a lie at a far tenure: a backup that waits on a note (Waiting) answers a proof
\* it can't place by asking for a note (409) whatever tenure the proof claims, and takes a note up with which the post is
\* admitted whatever its tenure (TakesUp); its own decisions survive the bootstraps (Restore, and Follow); and members
\* whose post it refuses send it a proof under the host before, as bridges do after a 401 or a 409 nothing answered.
BackFix == build = "back"

\* R's mailbox: its first notice of tenure 1, and one behind it, which a lying note may name. A made-up notice is in
\* neither mailbox: In's move from E1.
RFirstN == Notice(rfirst, IF rfirst.k = "move" THEN "In" ELSE "bob")
RSecondN == IF rfirst.k = "move" THEN Notice(St(1, "exit", "C", "F1"), "alice") ELSE Notice(Move1, "In")
MadeN == Notice(St(1, "move", "In", "E1"), "made")

NoteDecRaw == CASE note = "first" -> IF rfirst = NoS THEN NoDec ELSE Dec(rfirst, RFirstN, "note")
                [] note = "later" -> Dec(RSecondN.s, RSecondN, "note")
                [] note = "made" -> Dec(MadeN.s, MadeN, "note")
                [] OTHER -> NoDec
\* R3: the note's decision is the first notice of its tenure in R's witnessed mailbox. With "first" the bootstrap
\* carries the evidence of that notice a bridge that acted on it keeps, and Rp inherits it in place of the note's.
NoteChecks == NoteDecRaw = NoDec \/ NoteDecRaw.n = RFirstN
NoteDec == CASE NoteRule = "trust" -> NoteDecRaw
             [] NoteRule = "first" -> IF rfirst = NoS THEN NoDec ELSE Dec(rfirst, RFirstN, "note")
             [] OTHER -> IF NoteChecks THEN NoteDecRaw ELSE NoDec
\* The trust a bootstrap from R's note gives: R's tenure, its decision, Replacing (the note names Rp only as backup).
BootT == [on |-> TRUE, t |-> 0, s |-> NoS, dec |-> NoteDec, then |-> NoDec, repl |-> TRUE]
NoTrust == [on |-> FALSE, t |-> 0, s |-> NoS, dec |-> NoDec, then |-> NoDec, repl |-> FALSE]

Origin(T) == [t |-> T.t, h |-> IF T.t = 0 THEN "A" ELSE T.s.h]
DOrigin(d) == [t |-> d.s.t, h |-> d.s.h]
\* A proof is of the log of tenure p.t that statement p.s began (A's log for tenure 0), and carries p.s's certificate
\* and base note when p.s certifies.
Proof(t, s) == [t |-> t, s |-> s]
POrigin(p) == [t |-> p.t, h |-> IF p.t = 0 THEN "A" ELSE p.s.h]
PBase(p) == IF p.t = 0 THEN "B0" ELSE p.s.b
\* Whether the policy at the proof's tick names Rp the relay: a replacement took a tenure up to it.
RelRp(p) == p.t >= 1 /\ (p.s.k = "repl" \/ (p.t = 2 /\ took[1].k = "repl"))

InBox(n) == \E i \in 1..Len(mbox) : mbox[i] = n
InFly(n) == \E i \in 1..Len(fly) : fly[i].n = n

\* The latest tenure the swarm took, and a proof of the log of tenure j it took.
Latest == IF took[2] # NoS THEN 2 ELSE IF took[1] # NoS THEN 1 ELSE 0
LogOf(j) == Proof(j, IF j = 0 THEN NoS ELSE took[j])

\* carried: a takeover a replacing relay follows by its certificate alone, of the tenure after the one it follows, from
\* a base in that tenure's log.
Carried(T, p) ==
    IF T.repl /\ p.t >= 1 /\ p.t = T.t + 1 /\ Certify(p.s) /\ BaseLog(p.s.b) = Origin(T)
    THEN Dec(p.s, NoN, "carried") ELSE NoDec
\* checkCheckpoint: a checkpoint of the log Rp follows, or of the decided target's (same tenure and host: one origin).
CheckCP(T, p) ==
    IF POrigin(p) = Origin(T) THEN [ok |-> TRUE, next |-> NoDec]
    ELSE IF T.dec # NoDec /\ POrigin(p) = DOrigin(T.dec) THEN [ok |-> TRUE, next |-> T.dec]
    ELSE [ok |-> FALSE, next |-> NoDec]
\* fits: the proof extends the decision's base and, for an exit at a rules-5 base, carries its certificate.
Fits(d, p) == p.t >= 1 /\ p.s.b = d.s.b /\ (Certify(d.s) => p.s = d.s)
\* verifyProof: whether Rp admits the proof against T, and the decision whose target's log it shows (succ). Before
\* 2ac3e0c a carried takeover is tried only when the checkpoint isn't one Rp places at all.
Verify(T, p) ==
    LET c == Carried(T, p)
        cc == CheckCP(T, p)
        useC == c # NoDec /\ (~cc.ok \/ (LostExitFix /\ cc.next # NoDec /\ ~Fits(cc.next, p)))
        next == IF useC THEN c ELSE cc.next
        ok == (useC \/ cc.ok) /\ (next # NoDec => PBase(p) = next.s.b /\ (Certify(next.s) => p.t >= 1 /\ p.s = next.s))
    IN [ok |-> ok, succ |-> IF ok THEN next ELSE NoDec, rel |-> RelRp(p)]

\* The lying R's note (LieFar): a tenure far past the swarm's, of a log X hosts that only R holds, deciding nothing; and
\* a post's proof of that log, against a tick whose policy names Rp the backup.
LieS == St(3, "lie", "X", "FX")
LieT == [on |-> TRUE, t |-> 3, s |-> LieS, dec |-> NoDec, then |-> NoDec, repl |-> TRUE]
LieP == Proof(3, LieS)

\* Rp waits on a note: it took the swarm up from one as the replacement and holds no decision its own notice made.
Waiting(T) == T.repl /\ T.dec.src # "rp" /\ T.then.src # "rp"
\* Rp places a proof: its checkpoint is of the log Rp follows or of one it decided.
Places(T, p) == CheckCP(T, p).ok
\* takesUp: a bootstrap takes Rp further: a later tenure, or a decision Rp waits for at the same one; with "back", any
\* note with which the post is admitted while Rp waits on a note that can't place the post's proof.
Yields(d, e) == d.src = "rp" /\ d.s.k = "repl" /\ e.s.k = "move" /\ e.s.t = d.s.t /\ e.s.h = d.s.h /\ e.s.b = d.s.b
TakesUp(H, B, p) ==
    \/ B.t > H.t /\ H.repl
    \/ B.t = H.t /\ H.repl /\ B.dec # NoDec /\ (H.dec = NoDec \/ (YieldsFix /\ Yields(H.dec, B.dec)))
    \/ BackFix /\ Waiting(H) /\ ~Places(H, p)
\* Rp's own decision of tenure k, as its own notice made it: of the next tenure, or with "back" a Then.
OwnDec(k) == IF k \in 1..2 /\ own[k] # NoN THEN Dec(own[k].s, own[k], "rp") ELSE NoDec
\* With "back" Rp's own decisions survive a bootstrap: taken up at tenure B.t, its own decision of B.t + 1 is its
\* decision again, unless it gives way to the note's (Yields), and only if its base is in the log B follows; and its
\* own decision of B.t + 2 is its Then again, when its base is in the log of the decision of B.t + 1.
Restore(B) ==
    LET o == OwnDec(B.t + 1)
        B1 == IF BackFix /\ o # NoDec /\ BaseLog(o.s.b) = Origin(B) /\ ~(B.dec # NoDec /\ Yields(o, B.dec))
              THEN [B EXCEPT !.dec = o, !.then = NoDec] ELSE B
        th == OwnDec(B.t + 2)
    IN IF BackFix /\ B1.dec # NoDec /\ th # NoDec /\ BaseLog(th.s.b) = DOrigin(B1.dec)
       THEN [B1 EXCEPT !.then = [th EXCEPT !.from = DOrigin(B1.dec)]] ELSE B1
\* R's note from before it decided anything, which a member whose link to R failed kept (EarlyNote).
EarlyT == [BootT EXCEPT !.dec = NoDec]
\* Rp asks for a note (409): it waits for a decision, or with "yields" the proof is of a tenure past Rp's, or with
\* "back" Rp waits on a note and can't place the proof.
Asks(T, p) == T.repl /\ (T.dec = NoDec \/ (YieldsFix /\ p.t > T.t) \/ (BackFix /\ Waiting(T) /\ ~Places(T, p)))
\* The trust a post is checked against, and whether it carried the bootstrap: Rp holds nothing and takes it up from
\* the note the post carries, B; or what Rp holds; or, when that refuses the proof and Rp asks for a note, R's last
\* note, with Rp's own decisions restored.
ViewWith(p, B) ==
    IF ~rp.on THEN [ok |-> Verify(B, p).ok, T |-> B, boot |-> TRUE]
    ELSE IF Verify(rp, p).ok THEN [ok |-> TRUE, T |-> rp, boot |-> FALSE]
    ELSE LET RB == Restore(BootT)
         IN IF Asks(rp, p) /\ TakesUp(rp, RB, p) /\ Verify(RB, p).ok THEN [ok |-> TRUE, T |-> RB, boot |-> TRUE]
            ELSE [ok |-> FALSE, T |-> rp, boot |-> FALSE]
View(p) == ViewWith(p, BootT)

\* follow: Rp follows the tenure d decided. A Then decided against d's log decides the tenure after; Replacing stays
\* while the policy names Rp only as the backup.
Follow(T, d, rel) ==
    LET th == T.then
        keep == th # NoDec /\ ~(d.src = "carried" /\ BaseSize(th.s.b) <= BaseSize(d.s.b)) /\ th.from = DOrigin(d)
        o == OwnDec(d.s.t + 1)
        \* With "back", Rp's own decision of the tenure after, which a bootstrap since took it away from, as a Then is
        \* kept.
        restored == BackFix /\ o # NoDec /\ BaseLog(o.s.b) = DOrigin(d) /\
                    ~(d.src = "carried" /\ BaseSize(o.s.b) <= BaseSize(d.s.b))
    IN [on |-> TRUE, t |-> d.s.t, s |-> d.s, dec |-> IF keep THEN th ELSE IF restored THEN o ELSE NoDec,
        then |-> NoDec, repl |-> d.s.k # "repl" /\ ~rel]
Same(d, e) == e # NoDec /\ d.n # NoN /\ d.n = e.n /\ d.s.t = e.s.t
\* keep: a verdict moves Rp to the log it shows when that is Rp's decision, or a carried takeover. From 2624fc9 a
\* carried takeover moves it only while it is the next tenure, and as the decision a notice made of it meanwhile.
Keep(T, v) ==
    LET d00 == v.succ
        d0 == IF KeepsNoteDec /\ d00 # NoDec /\ Certify(d00.s) /\ T.repl /\ ~Same(d00, T.dec)
              THEN Dec(d00.s, NoN, "carried") ELSE d00
        d == IF StaleFix /\ d0 # NoDec /\ d0.src = "carried" /\ T.dec # NoDec /\ d0.s = T.dec.s THEN T.dec ELSE d0
    IN IF d # NoDec /\ (Same(d, T.dec) \/ (d.src = "carried" /\ (~StaleFix \/ d.s.t = T.t + 1)))
       THEN Follow(T, d, v.rel) ELSE T
\* decide: the notice decides the next tenure: of that tenure, from a base in the log Rp follows, a move from its
\* target, and while replacing, only a replacement that names Rp.
Decide(T, n) ==
    IF n.s.t # T.t + 1 \/ (T.repl /\ n.s.k # "repl") \/ BaseLog(n.s.b) # Origin(T) \/ (n.s.k = "move" /\ n.a # n.s.h)
    THEN NoDec ELSE Dec(n.s, n, "rp")
\* decideNext: as Rp would decide once following prev's target.
DecideNext(T, prev, n) ==
    LET d == Decide(Follow(T, prev, ~T.repl), n) IN IF d = NoDec THEN NoDec ELSE [d EXCEPT !.from = DOrigin(prev)]
\* decideSkip's first part: a notice whose base note is of the winner's log, past its base, shows the winner served.
ShowsServed(d, n) == BaseLog(n.s.b) = DOrigin(d) /\ n.a # d.s.h

\* Submit's locked part, for post f: Rp (the bootstrap's trust when it holds nothing or the bootstrap takes it
\* further) keeps the verdict, then the notice decides the next tenure when Rp holds no decision, or from 2ac3e0c holds
\* an inherited exit it may replace (lostExit); else it may show a handoff's winner served; then it may decide the
\* tenure after the decided one. With R3's step 1 a notice that decides nothing is refused while Rp holds no
\* decision; "extended" also refuses one of the next tenure while Rp's decision is an exit it may replace, and one of a
\* later tenure that decides no Then while Rp holds none.
\* With "back", one of a tenure no later than the one Rp follows is refused while Rp waits on a note: a post checked
\* against R's note and kept once R's lie took Rp to a far tenure, which a later post takes it back from.
Kept(f) ==
    LET H0 == IF ~rp.on \/ (f.boot /\ TakesUp(rp, Restore(f.B), f.p)) THEN Restore(f.B) ELSE rp
        H1 == Keep(H0, f.v)
        lost == LostExitFix /\ H1.repl /\ H1.dec # NoDec /\ H1.dec.s.k = "exit"
        tryD == f.n # NoN /\ (H1.dec = NoDec \/ lost)
        D == IF tryD THEN Decide(H1, f.n) ELSE NoDec
        H2 == IF D # NoDec THEN [H1 EXCEPT !.dec = D, !.then = NoDec] ELSE H1
        sv == ~tryD /\ f.n # NoN /\ H1.dec # NoDec /\ Handoff(H1.dec.s) /\ H1.dec.sv = NoN /\ ShowsServed(H1.dec, f.n)
        H3 == IF sv THEN [H2 EXCEPT !.dec.sv = f.n] ELSE H2
        prev == H3.dec
        tn == f.n # NoN /\ prev # NoDec /\ prev.n # f.n /\ H3.then = NoDec /\ (~Handoff(prev.s) \/ prev.sv # NoN)
        TD == IF tn THEN DecideNext(H3, prev, f.n) ELSE NoDec
        H4 == IF TD # NoDec THEN [H3 EXCEPT !.then = TD] ELSE H3
        refused ==
            /\ Step1 # "off" /\ f.n # NoN /\ D = NoDec
            /\ \/ f.n.s.t >= H1.t + 1 /\ H1.dec = NoDec
               \/ Step1 = "extended" /\ f.n.s.t = H1.t + 1 /\ lost
               \/ Step1 = "extended" /\ f.n.s.t >= H1.t + 2 /\ TD = NoDec /\ H3.then = NoDec
               \/ BackFix /\ Waiting(H1) /\ f.n.s.t <= H1.t
    IN IF f.n # NoN /\ InBox(f.n) THEN [rp |-> rp, mbox |-> mbox, refused |-> TRUE]
    ELSE IF refused THEN [rp |-> rp, mbox |-> mbox, refused |-> TRUE]
    ELSE [rp |-> H4, mbox |-> IF f.n # NoN THEN Append(mbox, f.n) ELSE mbox, refused |-> FALSE]

\* trustLocked after a restart: a decision, a winner's served mark or a Then whose notice the mailbox doesn't hold is
\* dropped, R's inherited decision among them.
Reload(T, mb) ==
    LET held(n) == \E i \in 1..Len(mb) : mb[i] = n
        d1 == IF T.dec # NoDec /\ ~held(T.dec.n) /\ ~(KeepsNoteDec /\ T.dec.src = "note") THEN NoDec ELSE T.dec
        d2 == IF d1 # NoDec /\ d1.sv # NoN /\ ~held(d1.sv) THEN [d1 EXCEPT !.sv = NoN] ELSE d1
        th == IF T.then # NoDec /\ (~held(T.then.n) \/ d2 = NoDec \/ T.then.from # DOrigin(d2)) THEN NoDec ELSE T.then
    IN IF ~T.on THEN T ELSE [T EXCEPT !.dec = d2, !.then = th]

\* own records the first decision Rp's own notice made of each tenure; with "back" a Then is one, which Restore needs.
Rec(T) ==
    LET o1 == IF T.dec # NoDec /\ T.dec.src = "rp" /\ own[T.dec.s.t] = NoN THEN [own EXCEPT ![T.dec.s.t] = T.dec.n]
              ELSE own
    IN IF BackFix /\ T.then # NoDec /\ T.then.src = "rp" /\ o1[T.then.s.t] = NoN
       THEN [o1 EXCEPT ![T.then.s.t] = T.then.n] ELSE o1

TypeOK ==
    /\ rp.on \in BOOLEAN /\ rp.t \in 0..3 /\ rp.repl \in BOOLEAN /\ lies \in 0..MaxLies
    /\ Len(fly) <= MaxFly /\ restarts \in 0..MaxRestarts /\ build \in Builds
    /\ took \in [1..2 -> {NoS} \cup [t : {1, 2}, k : {"move", "exit", "repl"}, h : {"In", "N", "C"},
                                      b : {"E1", "F1", "F2In", "F2C"}]]

Init ==
    /\ rfirst \in {RStmt(x) : x \in RFirsts}
    /\ sgn \in {S \in SignerSets : rfirst.k = "exit" \/ S = {}}
    /\ note \in {x \in Notes : x = "later" => rfirst # NoS}
    /\ rp = NoTrust /\ mbox = <<>> /\ fly = <<>> /\ took = [k \in 1..2 |-> NoS] /\ served1 = {}
    /\ restarts = 0 /\ build = Build0 /\ own = [k \in 1..2 |-> NoN] /\ lies = 0

\* A post: Rp checks its proof now, against what it holds, and keeps it later. Rp keeps a notice once. With "back" a
\* member whose proof Rp refuses sends the same message with a proof of the log before (the bridges' proof under the
\* host before); the post carries the proof it was admitted with. (The views are bound with \E over a singleton so that
\* TLC evaluates each once: it doesn't cache a LET's value when it checks a fairness condition's ENABLED, and the
\* liveness configs with a lie otherwise ran at a few states a second.)
SendWith(n, p, B) ==
    /\ Len(fly) < MaxFly /\ (n # NoN => ~InBox(n) /\ ~InFly(n))
    /\ \E V \in {ViewWith(p, B)} :
       \E q \in {IF BackFix /\ ~V.ok /\ p.t \in 1..2 THEN LogOf(p.t - 1) ELSE p} :
       \E W \in {IF q # p THEN ViewWith(q, B) ELSE V} :
           W.ok /\ fly' = Append(fly, [n |-> n, p |-> q, boot |-> W.boot, v |-> Verify(W.T, q),
                                       B |-> IF W.boot THEN W.T ELSE NoTrust])
    /\ UNCHANGED <<rp, mbox, took, served1, restarts, build, own, rfirst, sgn, note, lies>>
Send(n, p) == SendWith(n, p, BootT)

\* A member's post with a proof of the log it follows (the latest, or one behind).
Plain(j) == (IF Lagging THEN j \in 0..Latest ELSE j = Latest) /\ Send(NoN, LogOf(j))
\* Members who find R lost post the replacement to Rp when it holds none; In posts its move there too; bob his exit.
HasRepl1 == \E i \in 1..Len(mbox) : mbox[i].s = Repl1
PostRepl1(a) == took[1] = NoS /\ ~HasRepl1 /\ Send(Notice(Repl1, a), LogOf(0))
PostMove1 == took[1] = NoS /\ Send(Notice(Move1, "In"), LogOf(0))
\* EarlyNote: before Rp holds anything, a member whose link to R failed (or a faulty one) takes it up from R's note of
\* before R decided, and posts the replacement there.
PostReplEarly(a) == EarlyNote /\ ~rp.on /\ took[1] = NoS /\ ~HasRepl1 /\ SendWith(Notice(Repl1, a), LogOf(0), EarlyT)
PostRFirst == took[1] = NoS /\ rfirst # NoS /\ Send(RFirstN, LogOf(0))
\* Once the swarm took tenure 1, its log freezes for N. With Rp the swarm's relay, N posts its move and a member that
\* finds the handoff stalled an exit to C; with R still named (lost), members post the replacement to N naming Rp.
RelayIsRp == took[1].k = "repl"
Move2 == Notice(St(2, "move", "N", F2(took[1].h)), "N")
Exit2 == Notice(St(2, "exit", "C", F2(took[1].h)), "alice")
Repl2(a) == Notice(St(2, "repl", "N", F2(took[1].h)), a)
HasRepl2 == \E i \in 1..Len(mbox) : mbox[i].s = Repl2("alice").s
Open2 == took[1] # NoS /\ took[2] = NoS
PostMove2 == Open2 /\ Send(Move2, LogOf(1))
PostExit2 == Open2 /\ RelayIsRp /\ Send(Exit2, LogOf(1))
PostRepl2(a) == Open2 /\ ~RelayIsRp /\ ~HasRepl2 /\ Send(Repl2(a), LogOf(1))
\* LieFar: R takes Rp up from its note at a far tenure, with a post whose proof is of that note's log. The post carries
\* the note at once, and Rp takes it whenever it takes Rp further; else the post is refused, a no-op in the model.
PostLie ==
    /\ LieFar /\ lies < MaxLies /\ Len(fly) < MaxFly
    /\ ~rp.on \/ TakesUp(rp, LieT, LieP)
    /\ Verify(LieT, LieP).ok
    /\ lies' = lies + 1
    /\ fly' = Append(fly, [n |-> NoN, p |-> LieP, boot |-> TRUE, v |-> Verify(LieT, LieP), B |-> LieT])
    /\ UNCHANGED <<rp, mbox, took, served1, restarts, build, own, rfirst, sgn, note>>

Apply(i) ==
    /\ i \in 1..Len(fly)
    /\ LET k == Kept(fly[i]) IN rp' = k.rp /\ mbox' = k.mbox /\ own' = Rec(k.rp)
    /\ fly' = SubSeq(fly, 1, i - 1) \o SubSeq(fly, i + 1, Len(fly))
    /\ UNCHANGED <<took, served1, restarts, build, rfirst, sgn, note, lies>>

\* Rp restarts: posts in flight are lost, and what it holds is read again; it may come back on UpgradeTo.
Restart ==
    /\ restarts < MaxRestarts /\ restarts' = restarts + 1 /\ build' \in {build, UpgradeTo}
    /\ rp' = Reload(rp, mbox) /\ fly' = <<>>
    /\ UNCHANGED <<mbox, took, served1, own, rfirst, sgn, note, lies>>
\* Or crashes keeping post i: its trust is saved, its notice isn't appended.
CrashKeeping(i) ==
    /\ Crash /\ restarts < MaxRestarts /\ i \in 1..Len(fly) /\ restarts' = restarts + 1 /\ build' \in {build, UpgradeTo}
    /\ rp' = Reload(Kept(fly[i]).rp, mbox) /\ fly' = <<>>
    /\ UNCHANGED <<mbox, took, served1, own, rfirst, sgn, note, lies>>

\* Takeovers of tenure 1, each member at most once: In by the replacement once the voters that didn't sign R's exit
\* (two-thirds) signed the first replacement at Rp; the exit's target by its carried signatures, when two-thirds
\* signed it; In by its move, when that was R's first notice and In read it before R was lost (with FreshNote, the
\* members that followed it hold a note that carries it).
Take1(s) ==
    /\ ~\E x \in served1 : x.h = s.h
    /\ served1' = served1 \cup {s} /\ took' = IF took[1] = NoS THEN [took EXCEPT ![1] = s] ELSE took
    /\ UNCHANGED <<rp, mbox, fly, restarts, build, own, rfirst, sgn, note, lies>>
TakeRepl == HasRepl1 /\ Quorum(Voters \ sgn) /\ Take1(Repl1)
TakeCarried == rfirst.k = "exit" /\ Quorum(sgn) /\ Take1(rfirst)
InMove == rfirst = Move1 /\ (FreshNote => note # "stale") /\ Take1(Move1)
\* Tenure 2: the members take the first notice of it in Rp's mailbox that they would act on.
Takes2(n) == n.s.t = 2 /\ BaseLog(n.s.b) = [t |-> 1, h |-> took[1].h] /\
    (IF RelayIsRp THEN n.s.k \in {"move", "exit"} ELSE n.s.k = "repl")
Take2 ==
    /\ Open2 /\ \E i \in 1..Len(mbox) : Takes2(mbox[i])
    /\ took' = [took EXCEPT ![2] = mbox[CHOOSE i \in 1..Len(mbox) : Takes2(mbox[i]) /\
                                          \A j \in 1..(i - 1) : ~Takes2(mbox[j])].s]
    /\ UNCHANGED <<rp, mbox, fly, served1, restarts, build, own, rfirst, sgn, note, lies>>

Posts ==
    \/ \E j \in 0..2 : Plain(j)
    \/ \E a \in {"alice", "bob"} : PostRepl1(a) \/ PostRepl2(a)
    \/ PostMove1 \/ PostRFirst \/ PostMove2 \/ PostExit2
    \/ \E a \in {"alice", "bob"} : PostReplEarly(a)
    \/ PostLie

Next ==
    \/ Posts
    \/ \E i \in 1..MaxFly : Apply(i) \/ CrashKeeping(i)
    \/ Restart
    \/ TakeRepl \/ TakeCarried \/ InMove \/ Take2

\* Members keep posting with proofs of the swarm's log, and post the notices a handoff needs, each until Rp keeps one
\* (strong fairness: a full set of posts in flight disables them for a while), each member its own replacement too, as
\* bridges post it on finding R lost whatever else is posted; Rp keeps what it checked; a takeover the quorum signed
\* happens. In's move on R, restarts, crashes, lagging posts and R's lies aren't fair.
NoticePosts == \/ \E a \in {"alice", "bob"} : PostRepl1(a) \/ PostRepl2(a)
               \/ PostMove2 \/ PostExit2
Fairness ==
    /\ SF_vars(Plain(Latest)) /\ SF_vars(NoticePosts)
    /\ \A a \in {"alice", "bob"} : SF_vars(PostRepl1(a)) /\ SF_vars(PostRepl2(a))
    /\ WF_vars(\E i \in 1..MaxFly : Apply(i))
    /\ WF_vars(TakeRepl) /\ WF_vars(TakeCarried) /\ WF_vars(Take2)

Spec == Init /\ [][Next]_vars /\ Fairness

\* One host takes each tenure: two statements of tenure 1 naming different hosts never both gather the quorum.
OneHostPerTenure == Cardinality({s.h : s \in served1}) <= 1
\* R1: Rp never replaces a decision its own notice made; and the one decision of tenure 1 it makes, in place of an
\* inherited one or not, is its mailbox's first replacement of tenure 1.
KeepsItsDecisions == \A k \in 1..2 : rp.dec # NoDec /\ rp.dec.s.t = k /\ own[k] # NoN =>
    \/ rp.dec.n = own[k]
    \/ (YieldsFix /\ rp.dec.src = "note" /\ Yields(Dec(own[k].s, own[k], "rp"), rp.dec))
ReplacesByTheFirst ==
    own[1] # NoN =>
        own[1] = mbox[CHOOSE i \in 1..Len(mbox) : mbox[i].s = Repl1 /\ \A j \in 1..(i - 1) : mbox[j].s # Repl1]
\* R2: the tenure Rp follows is one the swarm took, from the base the swarm took it from; and once Rp is the swarm's
\* relay, its own decision of the next tenure is the statement the members took. (A replacing Rp may hold a decision a
\* notice made as if it were the relay, since a Then is decided against the replacement's view of tenure 1 and kept
\* when Rp follows a carried exit of the same origin; it then follows the members' replacement as carried.)
FollowsTheSwarm == rp.on /\ rp.t \in 1..2 => took[rp.t] # NoS /\ rp.s.h = took[rp.t].h /\ rp.s.b = took[rp.t].b
DecidesTheMembersTenure ==
    rp.dec # NoDec /\ rp.dec.src = "rp" /\ rp.dec.s.t = 2 /\ ~rp.repl /\ took[2] # NoS => rp.dec.s = took[2]
Safety ==
    TypeOK /\ OneHostPerTenure /\ KeepsItsDecisions /\ ReplacesByTheFirst /\ FollowsTheSwarm /\ DecidesTheMembersTenure

\* R3: Rp inherits only R's first notice; and Rp's own decision is the first notice of its tenure in Rp's mailbox, as
\* a successor checking Rp's note by R3 needs it to be.
InheritsTheFirst == rp.on /\ rp.dec # NoDec /\ rp.dec.src = "note" => rp.dec.n = RFirstN
FirstOf(k) == LET is(i) == mbox[i].s.t = k IN
    IF \E i \in 1..Len(mbox) : is(i) THEN mbox[CHOOSE i \in 1..Len(mbox) : is(i) /\ \A j \in 1..(i - 1) : ~is(j)]
    ELSE NoN
OwnNoteFirst == rp.dec # NoDec /\ rp.dec.src = "rp" => rp.dec.n = FirstOf(rp.dec.s.t)

\* Liveness: the swarm hands on twice past the lost relay, and Rp follows it.
HandoffsProceed == <>(rp.on /\ rp.t = 2)
\* What HandoffsProceed needs of every state, which TLC checks fast on the whole state space: once the swarm took a
\* tenure past the one Rp follows, Rp takes a post with a proof of the swarm's log of the next, so a member's next post
\* moves it there. A state that breaks it is wedged until a restart.
TakesTheNextLog == rp.on /\ rp.t < Latest => View(LogOf(rp.t + 1)).ok
\* And Rp is never two tenures behind: the swarm takes tenure 2 by a notice Rp kept, whose post proved tenure 1's log
\* and moved Rp there, and members post proofs of the log they follow, not of the tenure before. With "back" it may be:
\* a post in flight with R's note takes a waiting Rp back from a tenure another post moved it to; members whose proof
\* it refuses then send one of the log before, which TakesTheNextLog has Rp take.
NeverTwoBehind == took[2] # NoS /\ ~BackFix => rp.t >= 1
\* And Rp, taken up from a note ahead of the swarm (only R's lie at a far tenure puts it there), takes a post with a
\* proof of the swarm's latest log, by R's note if it asks for one, or of the log before, which a member sends next.
Takes(p) == View(p).ok \/ (BackFix /\ p.t >= 1 /\ View(LogOf(p.t - 1)).ok)
TakesTheSwarmBack == rp.on /\ rp.t > Latest => Takes(LogOf(Latest))
NotWedged == TakesTheNextLog /\ NeverTwoBehind /\ TakesTheSwarmBack

=============================================================================
