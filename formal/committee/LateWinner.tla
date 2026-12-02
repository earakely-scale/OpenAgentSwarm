---------------------------- MODULE LateWinner ----------------------------
(***************************************************************************)
(* One handoff whose winner is faulty, with the members apart. Host A     *)
(* froze tenure t's log (base F) for W, whose host.move is the relay's    *)
(* first notice of t+1. W may import, serve some members and copies and   *)
(* not others, hand on to Succ at its term's end, or never serve. A       *)
(* member W didn't serve finds it silent and posts the skip, an exit of   *)
(* t+2 from F to C; one W served finds it failed, or its handoff stalled, *)
(* and may post an exit of t+2 from W's log. A party decides t+2 by the   *)
(* relay's first notice of t+2 it can check: the skip, at F, every party  *)
(* can; a notice at a base in W's log only a party that holds that log.   *)
(* Evidence says what a party without W's log does with such a notice:   *)
(* "none" passes over it, "any" stops at it, "others" stops at one W     *)
(* didn't post. CatchUp lets a party that stopped fetch W's log from the *)
(* copy of the notice's target, which holds it. The relay is dragged to  *)
(* W's log by any post that proves it, and decides each notice as it     *)
(* arrives, as the relay does.                                             *)
(***************************************************************************)
EXTENDS Integers, FiniteSets, Sequences

CONSTANTS
    Members,    \* the swarm's members, all honest; two-thirds of them make an exit's certificate
    Succ,       \* the committee member W hands on to at its term's end: "A" or "C"
    Evidence,   \* "none", "any" or "others"
    CatchUp,    \* a party stopped by a notice at a base in W's log fetches that log from the target's copy
    FallBack,   \* a member W serves posts the skip when no copy holds W's log to take an exit from it
    MaxQ        \* bound on the relay's notices

ASSUME Succ \in {"A", "C"} /\ Evidence \in {"none", "any", "others"} /\ {CatchUp, FallBack} \subseteq BOOLEAN

Copies == {"A", "C"}
Parties == Members \cup Copies
Notice == [kind : {"move", "exit"}, t : {1, 2}, base : {"F", "W"}, target : {"A", "W", "C"},
           author : Members \cup {"A", "W", "C"}]
N1 == [kind |-> "move", t |-> 1, base |-> "F", target |-> "W", author |-> "W"]
Skip == [kind |-> "exit", t |-> 2, base |-> "F", target |-> "C", author |-> "A"]

VARIABLES
    q,       \* the relay's notices, in order; author of the skip folded to "A" (any member's is the same statement)
    wIn,     \* W imported its tenure
    wEnd,    \* W logged epoch.end for Succ
    wFail,   \* the members W serves found it failed (it overstayed, omitted, stalled)
    fol,     \* each party's log: "F" (tenure t, frozen), "W" (W's tenure), "T2" (tenure t+2)
    on,      \* for a party at "T2", the index of the notice whose tenure it follows
    signed,  \* the notice index each member signed for t+2, or 0
    served,  \* each takeover of t+2: [h, i]
    rf,      \* the relay's log: "F", "W" or "T2"
    rdec     \* the relay's decided notice of t+2, or 0

vars == <<q, wIn, wEnd, wFail, fol, on, signed, served, rf, rdec>>

Has(x) == fol[x] # "F" /\ ~(fol[x] = "T2" /\ q[on[x]].base = "F")
Valid(n) == n.t = 2 /\
    IF n.base = "F" THEN n.kind = "exit" /\ n.target = "C"
    ELSE \/ n.kind = "move" /\ n.target = Succ /\ n.author = Succ /\ wEnd
         \/ n.kind = "exit" /\ n.author \in Members /\ n.target \in Copies
Stops(x, n) == n.t = 2 /\ n.base = "W" /\ ~Has(x) /\
    CASE Evidence = "none" -> FALSE [] Evidence = "any" -> TRUE [] OTHER -> n.author # "W"
Counts(x, n) == Stops(x, n) \/ (n.t = 2 /\ (n.base = "F" \/ Has(x)) /\ Valid(n))
Open(x) == ~\E i \in 1..Len(q) : Counts(x, q[i])
FirstCounts(x) == CHOOSE i \in 1..Len(q) : Counts(x, q[i]) /\ \A j \in 1..(i - 1) : ~Counts(x, q[j])
\* The notice of t+2 party x decides, or 0; Stopped(x) when a notice it can't check stops it.
Dec(x) == IF Open(x) THEN 0 ELSE IF Stops(x, q[FirstCounts(x)]) THEN 0 ELSE FirstCounts(x)
Stopped(x) == ~Open(x) /\ Stops(x, q[FirstCounts(x)])
Cert(i) == 3 * Cardinality({m \in Members : signed[m] = i}) >= 2 * Cardinality(Members)
Posted(n) == \E i \in 1..Len(q) : q[i] = n

Init ==
    /\ q = <<N1>> /\ wIn = FALSE /\ wEnd = FALSE /\ wFail = FALSE
    /\ fol = [x \in Parties |-> "F"] /\ on = [x \in Parties |-> 0] /\ signed = [m \in Members |-> 0]
    /\ served = {} /\ rf = "F" /\ rdec = 0

\* The relay keeps a notice: a post at a base in W's log proves W's log, which moves the relay there first; it decides
\* the first valid notice of t+2 it can check, as it arrives (a skip at F from either log).
Arrive(n) ==
    LET rf2 == IF n.base = "W" /\ rf = "F" /\ wIn THEN "W" ELSE rf
    IN /\ q' = Append(q, n)
       /\ rf' = rf2
       /\ rdec' = IF rdec = 0 /\ rf2 # "T2" /\ Valid(n) /\ (n.base = "F" \/ rf2 = "W") THEN Len(q) + 1 ELSE rdec

\* W's own steps, none of them fair.
WImport == ~wIn /\ wIn' = TRUE /\ UNCHANGED <<q, wEnd, wFail, fol, on, signed, served, rf, rdec>>
Serve(x) == wIn /\ fol[x] = "F" /\ fol' = [fol EXCEPT ![x] = "W"] /\
    UNCHANGED <<q, wIn, wEnd, wFail, on, signed, served, rf, rdec>>
WEnd == wIn /\ ~wEnd /\ ~wFail /\ wEnd' = TRUE /\ UNCHANGED <<q, wIn, wFail, fol, on, signed, served, rf, rdec>>
Forge == wIn /\ Len(q) < MaxQ /\ ~Posted([kind |-> "move", t |-> 2, base |-> "W", target |-> "W", author |-> "W"]) /\
    Arrive([kind |-> "move", t |-> 2, base |-> "W", target |-> "W", author |-> "W"]) /\
    UNCHANGED <<wIn, wEnd, wFail, fol, on, signed, served>>
\* W pulls the relay onto its log with a post that proves it.
Drag == wIn /\ rf = "F" /\ rf' = "W" /\ UNCHANGED <<q, wIn, wEnd, wFail, fol, on, signed, served, rdec>>

\* The members W serves find it failed once it overstays its term without ending it.
Overstay == wIn /\ ~wEnd /\ ~wFail /\ (\E m \in Members : fol[m] = "W") /\ wFail' = TRUE /\
    UNCHANGED <<q, wIn, wEnd, fol, on, signed, served, rf, rdec>>

\* A member W didn't serve finds it silent and, no notice of t+2 deciding it, posts the skip. With FallBack, so does a
\* member W serves that finds it failed, or its handoff stalled, when no copy holds W's log for an exit from it.
NoTarget == ~\E c \in Copies : fol[c] = "W" /\ (wEnd => c # Succ)
PostSkip(m) ==
    /\ \/ fol[m] = "F"
       \/ FallBack /\ fol[m] = "W" /\ (wFail \/ wEnd) /\ NoTarget
    /\ Open(m) /\ ~Posted(Skip) /\ Len(q) < MaxQ /\ Arrive(Skip)
    /\ UNCHANGED <<wIn, wEnd, wFail, fol, on, signed, served>>
\* Succ's copy, holding W's frozen log, posts its host.move.
PostSucc == fol[Succ] = "W" /\ wEnd /\ Len(q) < MaxQ /\
    LET n == [kind |-> "move", t |-> 2, base |-> "W", target |-> Succ, author |-> Succ]
    IN ~Posted(n) /\ Arrive(n) /\ UNCHANGED <<wIn, wEnd, wFail, fol, on, signed, served>>
\* A member W serves finds it failed or its handoff stalled and posts an exit from W's log, to a member whose copy
\* holds it, other than a stalled handoff's incoming member.
PostExit(m) == fol[m] = "W" /\ (wFail \/ wEnd) /\ Open(m) /\ Len(q) < MaxQ /\
    \E c \in Copies : fol[c] = "W" /\ (wEnd => c # Succ) /\
        LET n == [kind |-> "exit", t |-> 2, base |-> "W", target |-> c, author |-> m]
        IN /\ ~\E i \in 1..Len(q) : q[i].kind = "exit" /\ q[i].base = "W" /\ q[i].t = 2
           /\ Arrive(n) /\ UNCHANGED <<wIn, wEnd, wFail, fol, on, signed, served>>

\* A member signs the exit it decided, once, on its own finding.
Sign(m) == signed[m] = 0 /\ Dec(m) # 0 /\ q[Dec(m)].kind = "exit" /\ (fol[m] = "F" \/ wFail \/ wEnd) /\
    signed' = [signed EXCEPT ![m] = Dec(m)] /\ UNCHANGED <<q, wIn, wEnd, wFail, fol, on, served, rf, rdec>>

\* The target takes t+2 over by the notice its copy decided: a move's, or an exit's with its certificate.
Import(c) == fol[c] # "T2" /\ ~(\E s \in served : s.h = c) /\ Dec(c) # 0 /\ q[Dec(c)].target = c /\
    (q[Dec(c)].kind = "move" \/ Cert(Dec(c))) /\
    served' = served \cup {[h |-> c, i |-> Dec(c)]} /\ UNCHANGED <<q, wIn, wEnd, wFail, fol, on, signed, rf, rdec>>

\* A party follows t+2 once the target of the notice it decided serves it by that notice.
Follow(x) == fol[x] # "T2" /\ Dec(x) # 0 /\ (\E s \in served : s.i = Dec(x)) /\
    fol' = [fol EXCEPT ![x] = "T2"] /\ on' = [on EXCEPT ![x] = Dec(x)] /\
    UNCHANGED <<q, wIn, wEnd, wFail, signed, served, rf, rdec>>
RelayFollow == rf # "T2" /\ rdec # 0 /\ (\E s \in served : s.i = rdec) /\ rf' = "T2" /\
    UNCHANGED <<q, wIn, wEnd, wFail, fol, on, signed, served, rdec>>

\* A party stopped by a notice at a base in W's log fetches that log from the copy of its target.
Fetch(x) == CatchUp /\ fol[x] = "F" /\ Stopped(x) /\ LET c == q[FirstCounts(x)].target IN c \in Copies /\ Has(c) /\
    fol' = [fol EXCEPT ![x] = "W"] /\ UNCHANGED <<q, wIn, wEnd, wFail, on, signed, served, rf, rdec>>

Honest ==
    \/ Overstay \/ PostSucc \/ RelayFollow
    \/ \E m \in Members : PostSkip(m) \/ PostExit(m) \/ Sign(m)
    \/ \E c \in Copies : Import(c)
    \/ \E x \in Parties : Follow(x) \/ Fetch(x)

Next == Honest \/ WImport \/ WEnd \/ Forge \/ Drag \/ \E x \in Parties : Serve(x)

Fairness ==
    /\ WF_vars(Overstay) /\ WF_vars(PostSucc) /\ WF_vars(RelayFollow)
    /\ \A m \in Members : WF_vars(PostSkip(m)) /\ WF_vars(PostExit(m)) /\ WF_vars(Sign(m))
    /\ \A c \in Copies : WF_vars(Import(c))
    /\ \A x \in Parties : WF_vars(Follow(x)) /\ WF_vars(Fetch(x))

Spec == Init /\ [][Next]_vars /\ Fairness

TypeOK ==
    /\ q \in Seq(Notice) /\ Len(q) <= MaxQ /\ {wIn, wEnd, wFail} \subseteq BOOLEAN
    /\ fol \in [Parties -> {"F", "W", "T2"}] /\ on \in [Parties -> 0..MaxQ] /\ signed \in [Members -> 0..MaxQ]
    /\ rf \in {"F", "W", "T2"} /\ rdec \in 0..MaxQ

\* One log per tenure: t+2 is taken over once.
OneTakeover == \A a, b \in served : a = b
\* Every party and the relay that follow t+2 follow the same notice's tenure.
Agree == \A x, y \in Parties : fol[x] = "T2" /\ fol[y] = "T2" => on[x] = on[y]
RelayAgrees == \A x \in Parties : rf = "T2" /\ fol[x] = "T2" => on[x] = rdec

\* Every member, and the relay, ends on tenure t+2.
Settles == <>[](\A m \in Members : fol[m] = "T2") /\ <>[](rf = "T2")
=============================================================================
