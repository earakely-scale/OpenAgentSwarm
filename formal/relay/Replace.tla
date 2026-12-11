---------------------------- MODULE Replace ----------------------------
(***************************************************************************)
(* One handoff of a rules-5 committee while its relay changes. Host A     *)
(* froze tenure t's log at F for In (epoch.end; moving names In); E is an *)
(* earlier witnessed checkpoint of the same log. R is the relay the state *)
(* names; Rp is the next one: the policy's backup_relay (Vote "backup"), *)
(* a voted change staged as next_relay until the takeover ("staged"), or *)
(* a voted change applied at once at a log position between E and F      *)
(* ("midtenure"), which the staging rule exists to rule out.              *)
(*                                                                         *)
(* Bridges decide tenure t+1 by the first notice of the relay their       *)
(* replica's state names (R, or under "midtenure" Rp once they hold F).   *)
(* R may be up, lost (it stops for good at any moment) or partial (only   *)
(* In and Minority reach it). A bridge that finds R lost (LostRule) reads *)
(* Rp and signs, once a tenure as for any exit, Rp's first replacement    *)
(* notice that checks: tenure t+1, base F, naming Rp, and naming In, the  *)
(* member an unsigned takeover would give (any member with AnyTarget).    *)
(* In takes over once: by its move when its move is the first notice it   *)
(* read from R, or by the replacement once two-thirds signed it (without *)
(* Quorum, on Rp's decision alone); the relay of t+1 is then Rp. Rp takes *)
(* the swarm up from R's follow note (any note without Anchored) and      *)
(* follows its decided target. Bridges follow the takeover their decision *)
(* names; with FollowAny, In's host.exit at F of either kind. Faulty      *)
(* members sign anything and post any notice a relay keeps. With         *)
(* SkipRepl, bridges holding the replacement's certificate skip an In    *)
(* that never serves: an exit of t+2 from F to C, ordered by Rp, which   *)
(* every party follows once C takes it over with the quorum.             *)
(*                                                                         *)
(* With Handoff2, the handoff after: once In serves t+1 its term ends, its *)
(* log frozen at F2 for C, and t+2 goes through a replacement naming C at  *)
(* F2, which Rp orders. A bridge can post a replacement of t+1 only while  *)
(* a copy still holds F, before any takeover of t+1 (each copy then moves  *)
(* on to the winner's log), and a bridge asleep across the freeze reaches  *)
(* F only from A, which serves it only until t+1 is taken over, or with    *)
(* RetireServes until t+2 is. With W3Fix, a bridge frozen at F that found  *)
(* R lost with no notice of t+1 (or only a replacement naming In) takes    *)
(* Rp's first notice of t+2, whose base is In's checkpoint F2, as evidence *)
(* In served: it carries its replica to F2 and follows In.                *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, Sequences

CONSTANTS
    Members,    \* the exit electorate at the frozen log, one principal each
    Faulty,     \* the faulty members among them
    Minority,   \* with RMode "partial", the members besides In that still reach R
    RMode,      \* R is "up", "lost" (it may stop for good at any moment) or "partial"
    Vote,       \* Rp is the "backup", a "staged" voted change, or a "midtenure" one
    InUp,       \* the incoming member is up
    Anchored,   \* Rp takes the swarm up only from a follow note R signed
    AnyTarget,  \* a replacement may name any committee member, not only the one moving names
    Quorum,     \* a replacement takes effect only with two-thirds of the exit electorate's signatures
    FollowAny,  \* a bridge whose decision names In at F follows In's host.exit at F of either kind
    LostRule,   \* a bridge finds R lost when it read no first notice from R ("unread"), or signed nothing for t+1 ("unsigned")
    Carry,      \* a bridge that signed on R and finds R lost posts its signature to Rp too; a target collects it from
                \* either relay, and a bridge follows any takeover of t+1 that carries the exit quorum
    SkipRepl,   \* bridges holding the replacement's certificate skip an incoming member that never serves: an exit of
                \* t+2 from F to C, naming Rp, ordered by Rp after its replacement, taken over with the quorum
    MaxQ,       \* bound on each relay's notices
    Handoff2,   \* model the handoff of t+2 from In's log, frozen at F2, to C (honest members, no skip)
    InMember,   \* with Handoff2, the bridge of the member moving names, which follows In once In takes t+1 over
    W3Fix,      \* a bridge stranded at F follows In by Rp's first notice of t+2, whose base In signed (847c67a)
    RetireServes \* A serves the frozen log read-only until t+2 is taken over, not only until t+1 is (799a07a)

ASSUME Faulty \subseteq Members /\ Minority \subseteq Members \ Faulty /\ 3 * Cardinality(Faulty) < Cardinality(Members)
ASSUME RMode \in {"up", "lost", "partial"} /\ Vote \in {"backup", "staged", "midtenure"}
ASSUME {InUp, Anchored, AnyTarget, Quorum, FollowAny, Carry, SkipRepl} \subseteq BOOLEAN /\ LostRule \in {"unread", "unsigned"}
ASSUME {Handoff2, W3Fix, RetireServes} \subseteq BOOLEAN /\ (Handoff2 => Faulty = {} /\ ~SkipRepl /\ InMember \in Members)

Honest == Members \ Faulty
Bridges == Honest              \* the honest members' bridges
Copies == {"In", "C"}          \* the committee members besides A: In, which moving names, and C
Parties == Bridges \cup Copies
Hosts == Copies

\* A notice of tenure t+1: its kind (In's host.move, an exit, a replacement naming Rp), its target and its base.
Notice == [k : {"move", "exit", "repl"}, h : Hosts, b : {"E", "F"}]
Move == [k |-> "move", h |-> "In", b |-> "F"]
ReplIn == [k |-> "repl", h |-> "In", b |-> "F"]
\* The relay a notice's base names orders it: under "midtenure" R names E and Rp names F; otherwise R names both.
OrderedBy(n) == IF Vote = "midtenure" /\ n.b = "F" THEN "Rp" ELSE "R"
\* Notices a faulty member may post to relay r: exits to r, which take any target with the quorum (an exit at F to
\* In would be the handoff itself, which only In posts); replacements to Rp when Rp is not the tenure's relay.
FaultyNotices(r) ==
    IF r = "R" \/ Vote = "midtenure"
    THEN {n \in {[k |-> "exit", h |-> "C", b |-> "F"], [k |-> "exit", h |-> "C", b |-> "E"],
                 [k |-> "exit", h |-> "In", b |-> "E"]} : OrderedBy(n) = r}
    ELSE {[k |-> "repl", h |-> hh, b |-> "F"] : hh \in Hosts}

NoDec == [r |-> "-", i |-> 0]
NoSig == [k |-> "-", h |-> "-", b |-> "-"]
NoHost == [h |-> "-", k |-> "-"]
Takeover == [h : Hosts \cup {"X"}, k : {"move", "exit", "repl"}]
\* The skip of t+2: C takes the frozen log over from F, skipping In's tenure, with Rp as the relay.
Skip2 == [h |-> "C", k |-> "skip"]

VARIABLES
    qR,      \* R's notices of t+1, in order
    qRp,     \* Rp's: replacements, or under "midtenure" every notice whose base names it
    rDead,   \* R stopped for good
    pos,     \* each party's replica: "E" (it lags, before the vote under "staged" and "midtenure") or "F"
    dec,     \* the first notice each party read from the relay its replica names: [r, i], or NoDec
    lost,    \* each bridge found R lost
    decRp,   \* the replacement each bridge that found R lost read first from Rp, or 0
    sig,     \* the statement each honest member signed for t+1, once, or NoSig
    at,      \* the relays it posted that signature to
    served,  \* the takeovers of t+1: [h, k]
    fol,     \* the takeover each bridge follows, or NoHost
    rFol,    \* the takeover R follows, or NoHost
    rpFol,   \* the takeover Rp follows, or NoHost
    rpBoot,  \* how Rp took the swarm up: "none", from R's note "R", or from a made-up note "fake"
    skipPosted, \* Rp holds a skip of t+2 to C, after its replacement of t+1
    sig2,    \* each honest member signed that skip
    served2, \* the takeover of t+2: {} or {Skip2}
    fol2,    \* each bridge follows the takeover of t+2, or NoHost
    rpFol2,  \* Rp follows it, or NoHost
    nEnd,    \* with Handoff2: In's term ended, its log frozen at F2 for C
    nAt,     \* each bridge holds F2
    nPosted, \* Rp holds the replacement of t+2 naming C at F2, its first notice of t+2
    nDec,    \* each bridge decided it
    nSig,    \* each bridge signed it
    nServed, \* C took t+2 over by it, with the quorum
    nFol     \* each bridge follows C's takeover of t+2

skipVars == <<skipPosted, sig2, served2, fol2, rpFol2>>
nVars == <<nEnd, nAt, nPosted, nDec, nSig, nServed, nFol>>
vars == <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot, skipPosted, sig2, served2,
          fol2, rpFol2, nEnd, nAt, nPosted, nDec, nSig, nServed, nFol>>

Q(r) == IF r = "R" THEN qR ELSE qRp
\* The relay party x's replica names for t+1's notices.
TR(x) == IF Vote = "midtenure" /\ pos[x] = "F" THEN "Rp" ELSE "R"
Reach(x, r) == r = "Rp" \/ (~rDead /\ (RMode # "partial" \/ x \in Minority \cup {"In"}))
N(d) == Q(d.r)[d.i]
Posted(r, n) == \E i \in 1..Len(Q(r)) : Q(r)[i] = n

\* A replacement a bridge checks: base F and, without AnyTarget, the member moving names.
Checks(n) == n.k = "repl" /\ n.b = "F" /\ (AnyTarget \/ n.h = "In")
HasRepl == Vote # "midtenure" /\ \E i \in 1..Len(qRp) : Checks(qRp[i])
FirstRepl == CHOOSE i \in 1..Len(qRp) : Checks(qRp[i]) /\ \A j \in 1..(i - 1) : ~Checks(qRp[j])

\* The signers of statement n whose signatures a party reading the relays rs finds; faulty members sign anything.
Signers(n, rs) == {m \in Honest : sig[m] = n /\ at[m] \cap rs # {}} \cup Faulty
Cert(n, rs) == 3 * Cardinality(Signers(n, rs)) >= 2 * Cardinality(Members)
Readable(x) == {r \in {"R", "Rp"} : Reach(x, r)}
Served(h) == \E s \in served : s.h = h

\* The relay a takeover leaves the swarm on: the replacement's names Rp; a staged change applies at any takeover.
RelayAfter(s) == IF Vote = "backup" /\ s.k # "repl" THEN "R" ELSE "Rp"

Decisions(x) == (IF dec[x] # NoDec THEN {N(dec[x])} ELSE {}) \cup (IF decRp[x] # 0 THEN {qRp[decRp[x]]} ELSE {})
\* Two takeovers by In at F that FollowAny treats as one: same target, same base.
Alike(n, s) == FollowAny /\ n.h = "In" /\ s.h = "In" /\ n.b = "F" /\ {n.k, s.k} \subseteq {"move", "repl"}
Takes(n, s) == n.h = s.h /\ (n.k = s.k \/ Alike(n, s))

TypeOK ==
    /\ qR \in Seq(Notice) /\ Len(qR) <= MaxQ /\ qRp \in Seq(Notice) /\ Len(qRp) <= MaxQ /\ rDead \in BOOLEAN
    /\ pos \in [Parties -> {"E", "F"}] /\ dec \in [Parties -> {NoDec} \cup [r : {"R", "Rp"}, i : 1..MaxQ]]
    /\ lost \in [Bridges -> BOOLEAN] /\ decRp \in [Bridges -> 0..MaxQ]
    /\ sig \in [Honest -> {NoSig} \cup Notice] /\ at \in [Honest -> SUBSET {"R", "Rp"}]
    /\ served \subseteq Takeover /\ fol \in [Bridges -> {NoHost} \cup Takeover]
    /\ rFol \in {NoHost} \cup Takeover /\ rpFol \in {NoHost} \cup Takeover /\ rpBoot \in {"none", "R", "fake"}
    /\ skipPosted \in BOOLEAN /\ sig2 \in [Honest -> BOOLEAN] /\ served2 \subseteq {Skip2}
    /\ fol2 \in [Bridges -> {NoHost, Skip2}] /\ rpFol2 \in {NoHost, Skip2}
    /\ nEnd \in BOOLEAN /\ nAt \in [Bridges -> BOOLEAN] /\ nPosted \in BOOLEAN /\ nDec \in [Bridges -> BOOLEAN]
    /\ nSig \in [Bridges -> BOOLEAN] /\ nServed \in BOOLEAN /\ nFol \in [Bridges -> BOOLEAN]

Init ==
    /\ qR = <<>> /\ qRp = <<>> /\ rDead = FALSE
    /\ pos \in {p \in [Parties -> {"E", "F"}] : p["In"] = "F" /\ (Vote = "backup" /\ ~Handoff2 => \A x \in Parties : p[x] = "F")}
    /\ dec = [x \in Parties |-> NoDec] /\ lost = [m \in Bridges |-> FALSE] /\ decRp = [m \in Bridges |-> 0]
    /\ sig = [m \in Honest |-> NoSig] /\ at = [m \in Honest |-> {}] /\ served = {} /\ fol = [m \in Bridges |-> NoHost]
    /\ rFol = NoHost /\ rpFol = NoHost /\ rpBoot = "none"
    /\ skipPosted = FALSE /\ sig2 = [m \in Honest |-> FALSE] /\ served2 = {} /\ fol2 = [m \in Bridges |-> NoHost]
    /\ rpFol2 = NoHost
    /\ nEnd = FALSE /\ nAt = [m \in Bridges |-> FALSE] /\ nPosted = FALSE /\ nDec = [m \in Bridges |-> FALSE]
    /\ nSig = [m \in Bridges |-> FALSE] /\ nServed = FALSE /\ nFol = [m \in Bridges |-> FALSE]

Append2(r, n) ==
    /\ Len(Q(r)) < MaxQ
    /\ IF r = "R" THEN qR' = Append(qR, n) /\ UNCHANGED qRp ELSE qRp' = Append(qRp, n) /\ UNCHANGED qR

\* R stops for good; not fair.
Die == RMode = "lost" /\ ~rDead /\ rDead' = TRUE /\
    UNCHANGED <<qR, qRp, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* A lagging replica catches up to the frozen log. With Handoff2 a bridge reads it from A, which stops serving it at the
\* takeover of t+1, or with RetireServes at the takeover of t+2.
AServes == served = {} \/ (RetireServes /\ ~nServed)
Advance(x) == pos[x] = "E" /\ (Handoff2 /\ x \in Bridges => AServes) /\ pos' = [pos EXCEPT ![x] = "F"] /\
    UNCHANGED <<qR, qRp, rDead, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* A party reads the first notice of t+1 of the relay its replica names, once: the relay keeps one order.
Decide(x) == dec[x] = NoDec /\ Reach(x, TR(x)) /\ Len(Q(TR(x))) > 0 /\
    dec' = [dec EXCEPT ![x] = [r |-> TR(x), i |-> 1]] /\
    UNCHANGED <<qR, qRp, rDead, pos, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* In posts its host.move once its copy holds the frozen log, to the relay its replica names.
PostMove == InUp /\ Reach("In", TR("In")) /\ ~Posted(TR("In"), Move) /\ OrderedBy(Move) = TR("In") /\
    Append2(TR("In"), Move) /\
    UNCHANGED <<rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* A bridge at the frozen log that can't reach R finds it lost (after handoff_rounds, abstracted).
Lost(m) == Vote # "midtenure" /\ ~lost[m] /\ pos[m] = "F" /\ ~Reach(m, "R") /\ fol[m] = NoHost /\
    (IF LostRule = "unread" THEN dec[m] = NoDec ELSE sig[m] = NoSig) /\
    lost' = [lost EXCEPT ![m] = TRUE] /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* With no replacement there that checks, it posts one, carrying R's latest follow note, which takes Rp up.
\* With Handoff2, only while a copy still holds F to give it a base note it can check: before any takeover of t+1.
PostRepl(m) == lost[m] /\ Vote # "midtenure" /\ ~HasRepl /\ (Handoff2 => served = {}) /\ Append2("Rp", ReplIn) /\
    rpBoot' = (IF rpBoot = "none" THEN "R" ELSE rpBoot) /\
    UNCHANGED <<rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* It reads Rp's first replacement that checks, once.
DecideRp(m) == lost[m] /\ decRp[m] = 0 /\ HasRepl /\ decRp' = [decRp EXCEPT ![m] = FirstRepl] /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* An honest member signs once for t+1: the exit it decided (posted to that relay), or the replacement it read.
Sign(m) == sig[m] = NoSig /\
    (\/ dec[m] # NoDec /\ N(dec[m]).k = "exit" /\ Reach(m, dec[m].r) /\
        sig' = [sig EXCEPT ![m] = N(dec[m])] /\ at' = [at EXCEPT ![m] = {dec[m].r}]
     \/ decRp[m] # 0 /\ sig' = [sig EXCEPT ![m] = qRp[decRp[m]]] /\ at' = [at EXCEPT ![m] = {"Rp"}]) /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* With Carry, a bridge that signed on R and can't reach it posts its signature to Rp, which keeps it like any post.
RePost(m) == Carry /\ Vote # "midtenure" /\ sig[m] # NoSig /\ at[m] = {"R"} /\ ~Reach(m, "R") /\ fol[m] = NoHost /\
    at' = [at EXCEPT ![m] = {"R", "Rp"}] /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* Takeovers, each committee member at most once. In by its move, when that is the first notice it read.
InMove == InUp /\ ~Served("In") /\ dec["In"] # NoDec /\ N(dec["In"]) = Move /\
    served' = served \cup {[h |-> "In", k |-> "move"]} /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars
\* Any member by Rp's first replacement that names it, which it reads while the log is frozen, with the quorum.
TakeRepl(h) == (h = "In" => InUp) /\ ~Served(h) /\ HasRepl /\ qRp[FirstRepl].h = h /\
    (Quorum => Cert(qRp[FirstRepl], {"Rp"})) /\
    served' = served \cup {[h |-> h, k |-> "repl"]} /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars
\* By an exit that is the first notice it read, with the quorum it collects from that relay; with Carry, by any exit to
\* it whose quorum it collects from either relay.
TakeExit(h) == (h = "In" => InUp) /\ ~Served(h) /\
    \E n \in Notice : n.k = "exit" /\ n.h = h /\
        (IF Carry THEN Cert(n, Readable(h))
         ELSE dec[h] # NoDec /\ N(dec[h]) = n /\ Reach(h, dec[h].r) /\ Cert(n, {dec[h].r})) /\
    served' = served \cup {[h |-> h, k |-> "exit"]} /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* A bridge follows a takeover its decision names; with Carry, also any that carries the exit quorum, since two
\* statements of one tenure can't both gather it.
Follow(m) == fol[m] = NoHost /\
    \E s \in served : ((\E n \in Decisions(m) : Takes(n, s)) \/ (Carry /\ s.k \in {"exit", "repl"}) \/
                       (Handoff2 /\ m = InMember /\ s.h = "In")) /\
        fol' = [fol EXCEPT ![m] = s] /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, rFol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* R follows the target of its first notice when the takeover leaves the swarm on R.
RFollow == ~rDead /\ rFol = NoHost /\ Len(qR) > 0 /\
    \E s \in served : RelayAfter(s) = "R" /\ Takes(qR[1], s) /\ rFol' = s /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rpFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* Rp follows a takeover that leaves the swarm on it: as the tenure's relay under "midtenure"; by R's decision, which
\* R's follow note carries, after a staged change; by its own first replacement, with its certificate.
RpTakes(s) ==
    \/ Vote = "midtenure" /\ Len(qRp) > 0 /\ Takes(qRp[1], s)
    \/ Vote = "staged" /\ Len(qR) > 0 /\ Takes(qR[1], s)
    \/ Vote # "midtenure" /\ rpBoot = "R" /\ HasRepl /\ Takes(qRp[FirstRepl], s) /\
       (s.k = "repl" => Cert(qRp[FirstRepl], {"Rp"}))
RpFollow == rpFol = NoHost /\ \E s \in served : RelayAfter(s) = "Rp" /\ RpTakes(s) /\ rpFol' = s /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpBoot>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* Faulty members post any notice a relay keeps. Rp keeps a post only once it has taken the swarm up, so the first post
\* to it carries R's follow note, which faulty members hold too; without Anchored they may instead take Rp up from a
\* note they made, onto a tenure t+1 hosted by X, a log no bridge holds.
FaultyPost(r, n) == Faulty # {} /\ n \in FaultyNotices(r) /\ (r = "R" => ~rDead) /\ ~Posted(r, n) /\ Append2(r, n) /\
    rpBoot' = (IF r = "Rp" /\ rpBoot = "none" THEN "R" ELSE rpBoot) /\
    UNCHANGED <<rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol>> /\ UNCHANGED skipVars /\ UNCHANGED nVars
FakeBoot == Faulty # {} /\ ~Anchored /\ rpBoot = "none" /\ rpBoot' = "fake" /\ rpFol' = [h |-> "X", k |-> "exit"] /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol>> /\ UNCHANGED skipVars /\ UNCHANGED nVars

\* With SkipRepl, the skip of an incoming member that never serves. A bridge that found R lost, holds the replacement's
\* certificate (two-thirds signed Rp's replacement to In) and follows no host yet finds In silent (after
\* handoff_rounds, abstracted) and posts to Rp the skip of t+2 to C, the next member in rotation; Rp decides it after its
\* replacement. Faulty members may post it as soon as Rp decided the replacement.
ReplCert == HasRepl /\ qRp[FirstRepl] = ReplIn /\ Cert(ReplIn, {"Rp"})
PostSkip(m) == SkipRepl /\ lost[m] /\ fol[m] = NoHost /\ ReplCert /\ ~skipPosted /\ skipPosted' = TRUE /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED <<sig2, served2, fol2, rpFol2>> /\ UNCHANGED nVars
FaultySkip == SkipRepl /\ Faulty # {} /\ HasRepl /\ ~skipPosted /\ skipPosted' = TRUE /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED <<sig2, served2, fol2, rpFol2>> /\ UNCHANGED nVars
\* It signs that skip once, though it signed the replacement of t+1: the skip is the next tenure of the chain. A bridge
\* that follows In signs no skip.
SignSkip(m) == SkipRepl /\ skipPosted /\ ~sig2[m] /\ lost[m] /\ fol[m] = NoHost /\ ReplCert /\
    sig2' = [sig2 EXCEPT ![m] = TRUE] /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED <<skipPosted, served2, fol2, rpFol2>> /\ UNCHANGED nVars
\* C takes the frozen log over for t+2 once two-thirds signed the skip.
TakeSkip == SkipRepl /\ served2 = {} /\ skipPosted /\
    3 * Cardinality({m \in Honest : sig2[m]} \cup Faulty) >= 2 * Cardinality(Members) /\ served2' = {Skip2} /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED <<skipPosted, sig2, fol2, rpFol2>> /\ UNCHANGED nVars
\* Every bridge follows the skip once C serves it, one that followed In late among them (the committee's late-winner
\* rules, LateWinner.tla); Rp, which decided the skip, follows it with its certificate.
Follow2(m) == served2 # {} /\ fol2[m] = NoHost /\ fol2' = [fol2 EXCEPT ![m] = Skip2] /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED <<skipPosted, sig2, served2, rpFol2>> /\ UNCHANGED nVars
RpFollow2 == served2 # {} /\ rpFol2 = NoHost /\ rpBoot = "R" /\ rpFol2' = Skip2 /\
    UNCHANGED <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, fol, rFol, rpFol, rpBoot>> /\ UNCHANGED <<skipPosted, sig2, served2, fol2>> /\ UNCHANGED nVars

\* With Handoff2, the handoff of t+2. In, serving t+1, ends its term: its log is frozen at F2 for C.
InServes == \E s \in served : s.h = "In"
TheIn == CHOOSE s \in served : s.h = "In"
nOthers == <<qR, qRp, rDead, pos, dec, lost, decRp, sig, at, served, rFol, rpFol, rpBoot>>
End2 == Handoff2 /\ InServes /\ ~nEnd /\ nEnd' = TRUE /\
    UNCHANGED nOthers /\ UNCHANGED fol /\ UNCHANGED skipVars /\ UNCHANGED <<nAt, nPosted, nDec, nSig, nServed, nFol>>
\* A bridge that follows In catches up to F2.
Reach2(m) == nEnd /\ fol[m] # NoHost /\ fol[m].h = "In" /\ ~nAt[m] /\ nAt' = [nAt EXCEPT ![m] = TRUE] /\
    UNCHANGED nOthers /\ UNCHANGED fol /\ UNCHANGED skipVars /\ UNCHANGED <<nEnd, nPosted, nDec, nSig, nServed, nFol>>
\* At F2 it finds the relay of t+1 lost (or reads Rp, the relay of t+1) and, with no notice of t+2 there, posts the
\* replacement naming C at F2: F2 is a checkpoint In signed, which it holds.
Post2(m) == nAt[m] /\ ~nPosted /\ nPosted' = TRUE /\
    UNCHANGED nOthers /\ UNCHANGED fol /\ UNCHANGED skipVars /\ UNCHANGED <<nEnd, nAt, nDec, nSig, nServed, nFol>>
\* At F2 it decides Rp's first notice of t+2, and signs it.
Decide2(m) == nAt[m] /\ nPosted /\ ~nDec[m] /\ nDec' = [nDec EXCEPT ![m] = TRUE] /\
    UNCHANGED nOthers /\ UNCHANGED fol /\ UNCHANGED skipVars /\ UNCHANGED <<nEnd, nAt, nPosted, nSig, nServed, nFol>>
Sign2n(m) == nDec[m] /\ ~nSig[m] /\ nSig' = [nSig EXCEPT ![m] = TRUE] /\
    UNCHANGED nOthers /\ UNCHANGED fol /\ UNCHANGED skipVars /\ UNCHANGED <<nEnd, nAt, nPosted, nDec, nServed, nFol>>
\* C takes t+2 over once two-thirds of the electorate signed.
Take2 == nPosted /\ ~nServed /\ 3 * Cardinality({m \in Bridges : nSig[m]}) >= 2 * Cardinality(Members) /\
    nServed' = TRUE /\
    UNCHANGED nOthers /\ UNCHANGED fol /\ UNCHANGED skipVars /\ UNCHANGED <<nEnd, nAt, nPosted, nDec, nSig, nFol>>
\* A bridge follows C's takeover of t+2 by its decision; one that never reached F2 carries the tenures it missed from
\* the takeover's notice and certificate, as a bridge two tenures behind does.
Follow2n(m) == nServed /\ ~nFol[m] /\ (nDec[m] \/ ~nAt[m]) /\ nFol' = [nFol EXCEPT ![m] = TRUE] /\
    UNCHANGED nOthers /\ UNCHANGED fol /\ UNCHANGED skipVars /\ UNCHANGED <<nEnd, nAt, nPosted, nDec, nSig, nServed>>
\* W3Fix: a bridge frozen at F that found R lost, holding no notice of t+1 or only a replacement naming In, takes Rp's
\* first notice of t+2, not In's own, whose base is a checkpoint of t+1 past F that In signed, as evidence In served: it
\* carries its replica to F2 and follows In.
Strand(m) == pos[m] = "F" /\ fol[m] = NoHost /\ lost[m] /\ dec[m] = NoDec /\
    IF decRp[m] = 0 THEN TRUE ELSE qRp[decRp[m]] = ReplIn
Rescue(m) == W3Fix /\ nPosted /\ Strand(m) /\
    fol' = [fol EXCEPT ![m] = TheIn] /\ nAt' = [nAt EXCEPT ![m] = TRUE] /\
    UNCHANGED nOthers /\ UNCHANGED skipVars /\ UNCHANGED <<nEnd, nPosted, nDec, nSig, nServed, nFol>>

Next ==
    \/ Die \/ FakeBoot \/ PostMove \/ InMove \/ RFollow \/ RpFollow
    \/ \E x \in Parties : Advance(x) \/ Decide(x)
    \/ \E m \in Bridges : Lost(m) \/ PostRepl(m) \/ DecideRp(m) \/ Sign(m) \/ RePost(m) \/ Follow(m)
    \/ \E h \in Hosts : TakeRepl(h) \/ TakeExit(h)
    \/ \E r \in {"R", "Rp"}, n \in Notice : FaultyPost(r, n)
    \/ FaultySkip \/ TakeSkip \/ RpFollow2
    \/ \E m \in Bridges : PostSkip(m) \/ SignSkip(m) \/ Follow2(m)
    \/ End2 \/ Take2 \/ \E m \in Bridges : Reach2(m) \/ Post2(m) \/ Decide2(m) \/ Sign2n(m) \/ Follow2n(m) \/ Rescue(m)

Fairness ==
    /\ WF_vars(PostMove) /\ WF_vars(InMove) /\ WF_vars(RFollow) /\ WF_vars(RpFollow)
    /\ \A x \in Parties : WF_vars(Advance(x)) /\ WF_vars(Decide(x))
    /\ \A m \in Bridges : WF_vars(Lost(m)) /\ WF_vars(PostRepl(m)) /\ WF_vars(DecideRp(m)) /\ WF_vars(Sign(m)) /\
                          WF_vars(RePost(m)) /\ WF_vars(Follow(m))
    /\ \A h \in Hosts : WF_vars(TakeRepl(h)) /\ WF_vars(TakeExit(h))
    /\ WF_vars(TakeSkip) /\ WF_vars(RpFollow2)
    /\ \A m \in Bridges : WF_vars(PostSkip(m)) /\ WF_vars(SignSkip(m)) /\ WF_vars(Follow2(m))
    /\ WF_vars(End2) /\ WF_vars(Take2)
    /\ \A m \in Bridges : WF_vars(Reach2(m)) /\ WF_vars(Post2(m)) /\ WF_vars(Decide2(m)) /\ WF_vars(Sign2n(m)) /\
                          WF_vars(Follow2n(m)) /\ WF_vars(Rescue(m))

Spec == Init /\ [][Next]_vars /\ Fairness

\* No two committee members take t+1 over, and the bridges follow one host.
OneHostPerTenure ==
    /\ Cardinality({s.h : s \in served}) <= 1
    /\ \A x, y \in Bridges : fol[x] # NoHost /\ fol[y] # NoHost => fol[x].h = fol[y].h
\* No relay follows a host for t+1 that a bridge doesn't.
RelaysAgree == \A m \in Bridges : fol[m] # NoHost =>
    /\ (rFol # NoHost => rFol.h = fol[m].h)
    /\ (rpFol # NoHost => rpFol.h = fol[m].h)
\* Every bridge at t+1 applied the same host.exit, so the state names one relay for t+1.
OneExitApplied == \A x, y \in Bridges : fol[x] # NoHost /\ fol[y] # NoHost => fol[x] = fol[y]
\* A skip of t+2 follows only a replacement of t+1 to In: no other takeover of t+1 has the quorum beside it, so the
\* chain of tenures is one, and it skips only the member it may.
SkipsTheWinner == served2 # {} => \A s \in served : s.h = "In" /\ s.k \in {"move", "repl"}
\* No relay follows a host for t+2 that a bridge doesn't.
RelaysAgree2 == rpFol2 # NoHost => \A m \in Bridges : fol2[m] \in {NoHost, rpFol2}
\* With Handoff2, a bridge reaches F2 only following In, which served t+1.
OneChain2 == \A m \in Bridges : nAt[m] => fol[m] # NoHost /\ fol[m].h = "In"
Safety == TypeOK /\ OneHostPerTenure /\ RelaysAgree /\ OneExitApplied /\ SkipsTheWinner /\ RelaysAgree2 /\ OneChain2

\* The swarm is settled on t+1: every bridge follows one takeover of it, and the relay that takeover leaves the swarm on
\* follows it too (R only while it is up).
SettledOn(s) ==
    /\ \A m \in Bridges : fol[m] = s
    /\ RelayAfter(s) = "Rp" => rpFol = s
    /\ RelayAfter(s) = "R" => (rFol = s \/ rDead)
\* Or, with SkipRepl, on t+2: every bridge and Rp follow the skip C took over.
SettledSkip == served2 # {} /\ (\A m \in Bridges : fol2[m] = Skip2) /\ rpFol2 = Skip2
Settles == <>(SettledSkip \/ \E s \in served : SettledOn(s))
\* With SkipRepl the swarm also stays settled: on t+2 once the skip is served, or on t+1 with no skip served.
SettlesChain == <>[](SettledSkip \/ (served2 = {} /\ \E s \in served : SettledOn(s)))

\* With Handoff2: every bridge reaches t+2, C's takeover, whichever of t+1 it saw.
Settles2 == <>(nServed /\ \A m \in Bridges : nFol[m])

=============================================================================
