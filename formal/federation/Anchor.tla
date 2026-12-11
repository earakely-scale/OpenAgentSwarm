------------------------------- MODULE Anchor -------------------------------
(***************************************************************************)
(* Anchoring a child swarm in its parent's log (rules 6, docs/rules-6/).  *)
(* The child is a log of entries whose host signs checkpoints that its    *)
(* witnesses cosign; a host of tenure 0 may be faulty and sign any log,   *)
(* and the witnesses in FaultyW cosign anything. An exit moves the child  *)
(* to the next tenure: the new, honest host carries a witnessed base and  *)
(* appends its host.exit ("x"). The parent's log is a sequence of events  *)
(* its rules accepted: an anchor of a witnessed child checkpoint, the     *)
(* settling of an anchor once its window passed, a citation of an entry   *)
(* in a settled anchor, fork evidence, and a rebind its voters passed.    *)
(* The parent's host may exit too, which cuts its log back to any point.  *)
(* The child's bridges remember the newest anchor they saw, which an      *)
(* anchor's window lets them see before it settles.                       *)
(*                                                                         *)
(* Consistency, Settle, KeepAnchors, SameTenure and KeepSettled switch on *)
(* the rules the design adds; off, the model is a parent without them,    *)
(* whose counterexamples the *-prefix configs keep.                       *)
(*                                                                         *)
(* With Reparent the child may move to a second parent (parent.set),      *)
(* which adopts it (child.adopt: a first anchor from a vote, as a rebind  *)
(* from nothing) and anchors, settles and cites it in a log of its own.   *)
(* The first parent can still anchor the child's checkpoints from before  *)
(* the move, whose state names it, and settle and cite them, unseen: the  *)
(* child's bridges read only the parent they name. KeepFloor keeps the    *)
(* newest anchor they saw across the move and raises it to a witnessed    *)
(* checkpoint past the move; HoldExits has them sign no exit until it has *)
(* risen; RetireFirst moves the child only after the first parent retired *)
(* it, after which it anchors, settles and cites nothing more of it.      *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, Sequences, TLC

CONSTANTS
    Witnesses,      \* the child's witnesses
    FaultyW,        \* the witnesses that cosign anything
    Quorum,         \* the child's witness_quorum
    Vals,           \* the entries a member can send; two let a faulty host fork
    MaxLen,         \* bound on a child log's length, genesis included
    MaxSigned,      \* bound on the checkpoints the child's hosts sign
    MaxTenure,      \* bound on the child's exits
    MaxParent,      \* bound on the parent's anchors, settlings and citations
    MaxParentExits, \* bound on the parent's exits
    FaultyHost,     \* the child's first host may sign two histories
    Rebind,         \* the parent's voters may rebind a child whose anchors can't go on
    Consistency,    \* the parent's rules take an anchor only if it extends the last one
    Settle,         \* a citation needs a settled anchor: one the child's bridges saw in its window
    KeepAnchors,    \* a child bridge signs no exit whose base is below the newest anchor it saw
    SameTenure,     \* fork evidence is two checkpoints of one tenure, the tenure of the last anchor
    KeepSettled,    \* an anchor of a later tenure overtakes the unsettled ones only if it extends the settled one
    Reparent,       \* the child may move to a second parent, which adopts it
    KeepFloor,      \* the child's bridges keep their floor across the move and raise it past the move
    HoldExits,      \* they sign no exit after the move until the floor has risen
    RetireFirst,    \* the first parent retires the child before it moves
    MaxParent2      \* bound on the second parent's anchors, settlings and citations

ASSUME Quorum \in 1..Cardinality(Witnesses) /\ FaultyW \subseteq Witnesses
ASSUME MaxLen >= 2 /\ MaxSigned >= 1 /\ MaxTenure \in Nat /\ MaxParent \in Nat /\ MaxParentExits \in Nat
ASSUME {FaultyHost, Rebind, Consistency, Settle, KeepAnchors, SameTenure, KeepSettled} \subseteq BOOLEAN
ASSUME {Reparent, KeepFloor, HoldExits, RetireFirst} \subseteq BOOLEAN /\ MaxParent2 \in Nat

Genesis == <<"g">>
ExitEntry == "x"
\* Every log a faulty first host can sign.
ZeroLogs == {Genesis \o s : s \in UNION {[1..n -> Vals] : n \in 0..(MaxLen - 1)}}
NoCp == [t |-> 0, log |-> <<>>]

VARIABLES
    ten,     \* the child's tenure
    hlog,    \* the log the child's current host serves its members and standbys
    signed,  \* the checkpoints the child's hosts signed: [t, log]
    cos,     \* the cosignatures: <<witness, checkpoint>>
    seen,    \* the newest anchor the child's bridges saw (kept on disk, so a parent exit doesn't take it back)
    plog,    \* the parent's log of federation events: [k, cp, i]
    pexits,
    moved,   \* the child's state names the second parent
    moveAt,  \* the child's log's length at the move: its checkpoints up to it name the first parent
    raised,  \* the bridges' floor has risen past the move
    retired, \* the first parent retired the child
    plog2    \* the second parent's log of the child's anchors, settlings and citations

fedvars == <<moved, moveAt, raised, retired, plog2>>
vars == <<ten, hlog, signed, cos, seen, plog, pexits, moved, moveAt, raised, retired, plog2>>

IsPrefix(s, t) == Len(s) <= Len(t) /\ SubSeq(t, 1, Len(s)) = s
Compatible(s, t) == IsPrefix(s, t) \/ IsPrefix(t, s)
Max(S) == CHOOSE x \in S : \A y \in S : y <= x
Cosigners(cp) == {w \in Witnesses : <<w, cp>> \in cos}
Witnessed(cp) == Cardinality(Cosigners(cp)) >= Quorum
Event(k, cp, i) == [k |-> k, cp |-> cp, i |-> i]

Idx(k) == {j \in 1..Len(plog) : plog[j].k = k}
\* A rebind, or an anchor of a later tenure that overtakes the unsettled ones, starts the parent's anchors of the child
\* again from its checkpoint.
EpochIdx == Idx("rebind") \cup Idx("overtake")
EpochStart == IF EpochIdx = {} THEN 0 ELSE Max(EpochIdx)
AnchorIdx == Idx("anchor") \cup Idx("rebind") \cup Idx("overtake")
ChainIdx == {j \in AnchorIdx : j >= EpochStart}
Last == IF ChainIdx = {} THEN NoCp ELSE plog[Max(ChainIdx)].cp
Forked == \E j \in Idx("fork") : j > EpochStart
Settled(cp) == \E j \in Idx("settle") : plog[j].cp = cp
SettledCps == {plog[j].cp : j \in Idx("settle")}
LastSettled == IF SettledCps = {} THEN NoCp
               ELSE CHOOSE c \in SettledCps : \A d \in SettledCps : Len(d.log) <= Len(c.log)
Cited(log) == \E j \in Idx("cite") : SubSeq(plog[j].cp.log, 1, plog[j].i) = log
Full == Cardinality(Idx("anchor") \cup Idx("overtake") \cup Idx("settle") \cup Idx("cite")) >= MaxParent
\* Two witnessed checkpoints of one tenure that neither extends: proof that the child's host showed two histories and
\* that the witnesses' quorum let it.
ForkPair(c1, c2) == c1 \in signed /\ c2 \in signed /\ Witnessed(c1) /\ Witnessed(c2)
                    /\ ~Compatible(c1.log, c2.log)
                    /\ (SameTenure => c1.t = c2.t /\ c1.t = Last.t)
LiveFork == \E c1, c2 \in signed : ForkPair(c1, c2)

TypeOK ==
    /\ ten \in 0..MaxTenure
    /\ hlog \in Seq(Vals \cup {"g", ExitEntry}) /\ Len(hlog) <= MaxLen
    /\ \A c \in signed : c.t \in 0..MaxTenure /\ Len(c.log) <= MaxLen
    /\ cos \subseteq Witnesses \X signed
    /\ seen \in Seq(Vals \cup {"g", ExitEntry})
    /\ \A j \in 1..Len(plog) : plog[j].k \in {"anchor", "settle", "cite", "fork", "rebind", "overtake"}
    /\ pexits \in 0..MaxParentExits
    /\ moved \in BOOLEAN /\ raised \in BOOLEAN /\ retired \in BOOLEAN /\ moveAt \in 0..MaxLen
    /\ \A j \in 1..Len(plog2) : plog2[j].k \in {"anchor", "settle", "cite"}

Init ==
    /\ ten = 0 /\ hlog = Genesis /\ signed = {} /\ cos = {} /\ seen = <<>>
    /\ plog = <<>> /\ pexits = 0
    /\ moved = FALSE /\ moveAt = 0 /\ raised = FALSE /\ retired = FALSE /\ plog2 = <<>>

(******************************* The child ********************************)

\* A member's entry, logged by the current host.
Send(v) ==
    /\ Len(hlog) < MaxLen
    /\ hlog' = Append(hlog, v)
    /\ UNCHANGED <<ten, signed, cos, seen, plog, pexits>> /\ UNCHANGED fedvars

\* The host signs a checkpoint of the log it serves; a faulty first host signs any log it likes.
Sign(log) ==
    /\ \/ log = hlog
       \/ FaultyHost /\ ten = 0 /\ log \in ZeroLogs
    /\ [t |-> ten, log |-> log] \notin signed /\ Cardinality(signed) < MaxSigned
    /\ signed' = signed \cup {[t |-> ten, log |-> log]}
    /\ UNCHANGED <<ten, hlog, cos, seen, plog, pexits>> /\ UNCHANGED fedvars

\* A witness cosigns a checkpoint of the tenure's origin only if it extends the last one it cosigned there; a faulty
\* witness cosigns anything. (Cosigning an earlier tenure's checkpoints after an exit adds nothing a cosignature before
\* it didn't.)
Cosign(w, cp) ==
    /\ cp \in signed /\ cp.t = ten /\ <<w, cp>> \notin cos
    /\ w \in FaultyW \/ \A c \in signed : <<w, c>> \in cos /\ c.t = cp.t => IsPrefix(c.log, cp.log)
    /\ cos' = cos \cup {<<w, cp>>}
    /\ UNCHANGED <<ten, hlog, signed, seen, plog, pexits>> /\ UNCHANGED fedvars

\* The child's bridges read the parent's newest anchor and keep it if their replica holds it. One that doesn't is the
\* evidence ReportFork posts, or a reason not to let the anchor settle.
SeeAnchor ==
    /\ ~moved /\ Last /= NoCp
    /\ IsPrefix(Last.log, hlog) /\ ~IsPrefix(Last.log, seen)
    /\ seen' = Last.log
    /\ UNCHANGED <<ten, hlog, signed, cos, plog, pexits>> /\ UNCHANGED fedvars

\* An exit: two-thirds of the child's exit electorate sign a base, a witnessed checkpoint of this tenure that the target
\* standby cosigned, and the standby takes over from it, logging its host.exit at the base.
Exit(cp) ==
    /\ ten < MaxTenure
    /\ cp \in signed /\ cp.t = ten /\ Witnessed(cp) /\ Len(cp.log) < MaxLen
    /\ KeepAnchors => IsPrefix(seen, cp.log)
    /\ HoldExits /\ moved => raised
    /\ ten' = ten + 1
    /\ hlog' = Append(cp.log, ExitEntry)
    /\ UNCHANGED <<signed, cos, seen, plog, pexits>> /\ UNCHANGED fedvars

(******************************* The parent *******************************)

\* child.anchor: the parent's rules check the checkpoint's signatures and its witness quorum, that it is of the last
\* anchor's tenure or a later one, and, with Consistency, a consistency proof from the last anchor; or, for a
\* checkpoint of a later tenure, from the last settled anchor, when the child's exit went below anchors that hadn't
\* settled: the new anchor overtakes them.
Extending(cp) == IsPrefix(Last.log, cp.log) /\ cp.log /= Last.log
Overtaking(cp) == cp.t > Last.t /\ (KeepSettled => IsPrefix(LastSettled.log, cp.log)) /\ ~IsPrefix(Last.log, cp.log)
Anchor(cp) ==
    /\ cp \in signed /\ Witnessed(cp) /\ ~Forked /\ ~Full
    /\ ~retired /\ (moved => Len(cp.log) <= moveAt)
    /\ cp.t >= Last.t
    /\ IF Consistency THEN Extending(cp) \/ Overtaking(cp)
       ELSE cp.t > Last.t \/ Len(cp.log) > Len(Last.log)
    /\ plog' = Append(plog, Event(IF Consistency /\ Overtaking(cp) THEN "overtake" ELSE "anchor", cp, 0))
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, pexits>> /\ UNCHANGED fedvars

\* A tick past an anchor's window settles it. With Settle, the window is long enough for the child's bridges to see the
\* anchor and to object to one their replicas don't hold; the model gives them that time by settling only an anchor
\* they kept.
SettleAnchor(j) ==
    /\ j \in AnchorIdx /\ j >= EpochStart /\ ~Forked /\ ~Full
    /\ ~Settled(plog[j].cp) /\ ~retired
    \* After the move the child's bridges read the first parent no more: its windows pass unwatched.
    /\ Settle => IsPrefix(plog[j].cp.log, seen) \/ moved
    /\ plog' = Append(plog, Event("settle", plog[j].cp, 0))
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, pexits>> /\ UNCHANGED fedvars

\* task.cite: a parent task delegated to the child is accepted on a proof that the child accepted its result, the
\* entry at position i, in an anchor's state: with Settle a settled anchor, without it any.
Cite(j, i) ==
    /\ j \in AnchorIdx /\ ~Forked /\ ~Full
    /\ Settle => Settled(plog[j].cp)
    /\ i \in 2..Len(plog[j].cp.log) /\ plog[j].cp.log[i] \in Vals
    /\ ~Cited(SubSeq(plog[j].cp.log, 1, i)) /\ ~retired
    /\ plog' = Append(plog, Event("cite", plog[j].cp, i))
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, pexits>> /\ UNCHANGED fedvars

\* child.fork: anyone posts two checkpoints the parent's rules can check; the child is frozen.
ReportFork(c1, c2) ==
    /\ ~Forked /\ ForkPair(c1, c2) /\ ~moved /\ ~retired
    /\ plog' = Append(plog, Event("fork", c1, 0))
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, pexits>> /\ UNCHANGED fedvars

\* child.rebind: the parent's voters name a witnessed checkpoint of the child's current tenure to anchor from, when the
\* child is frozen or its log no longer extends the last anchor. The rules take it only if it extends every settled
\* anchor, so what was cited stays.
DoRebind(cp) ==
    /\ Rebind /\ ~moved /\ ~retired
    /\ Forked \/ ~IsPrefix(Last.log, hlog)
    /\ cp \in signed /\ cp.t = ten /\ Witnessed(cp) /\ IsPrefix(cp.log, hlog)
    /\ IsPrefix(LastSettled.log, cp.log)
    /\ Cardinality(Idx("rebind")) < MaxTenure + 1
    /\ plog' = Append(plog, Event("rebind", cp, 0))
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, pexits>> /\ UNCHANGED fedvars

\* The parent's host fails and its members leave it: the log goes back to a base, and what came after is posted again.
ParentExit(k) ==
    /\ pexits < MaxParentExits /\ k < Len(plog)
    /\ plog' = SubSeq(plog, 1, k)
    /\ pexits' = pexits + 1
    /\ UNCHANGED <<ten, hlog, signed, cos, seen>> /\ UNCHANGED fedvars

(*************************** Moving to a second parent ***************************)

\* child.retire in the first parent: it anchors, settles and cites nothing more of the child.
Retire ==
    /\ RetireFirst /\ ~retired /\ ~moved
    /\ retired' = TRUE
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, plog, pexits, moved, moveAt, raised, plog2>>

\* parent.set in the child: its later states name the second parent. Its bridges read the second from now on and keep
\* their floor, or, without KeepFloor, start again from nothing.
Move ==
    /\ Reparent /\ ~moved /\ (RetireFirst => retired)
    /\ moved' = TRUE /\ moveAt' = Len(hlog)
    /\ seen' = IF KeepFloor THEN seen ELSE <<>>
    /\ UNCHANGED <<ten, hlog, signed, cos, plog, pexits, raised, retired, plog2>>

\* The bridges raise their floor to a witnessed checkpoint of the tenure at or past the move.
Raise(cp) ==
    /\ moved /\ KeepFloor /\ ~raised
    /\ cp \in signed /\ cp.t = ten /\ Witnessed(cp) /\ IsPrefix(cp.log, hlog) /\ Len(cp.log) >= moveAt
    /\ IsPrefix(seen, cp.log)
    /\ seen' = cp.log /\ raised' = TRUE
    /\ UNCHANGED <<ten, hlog, signed, cos, plog, pexits, moved, moveAt, retired, plog2>>

Idx2(k) == {j \in 1..Len(plog2) : plog2[j].k = k}
Last2 == IF Idx2("anchor") = {} THEN NoCp ELSE plog2[Max(Idx2("anchor"))].cp
Settled2(cp) == \E j \in Idx2("settle") : plog2[j].cp = cp
Cited2(log) == \E j \in Idx2("cite") : SubSeq(plog2[j].cp.log, 1, plog2[j].i) = log
Full2 == Len(plog2) >= MaxParent2

\* child.adopt in the second parent: its voters name a witnessed checkpoint of the child's tenure past the move.
Adopt(cp) ==
    /\ moved /\ plog2 = <<>> /\ ~Full2
    /\ cp \in signed /\ cp.t = ten /\ Witnessed(cp) /\ IsPrefix(cp.log, hlog) /\ Len(cp.log) > moveAt
    /\ plog2' = <<Event("anchor", cp, 0)>>
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, plog, pexits, moved, moveAt, raised, retired>>

\* The second parent's next anchor extends its last.
Anchor2(cp) ==
    /\ moved /\ plog2 /= <<>> /\ ~Full2
    /\ cp \in signed /\ Witnessed(cp) /\ cp.t >= Last2.t /\ IsPrefix(Last2.log, cp.log) /\ cp.log /= Last2.log
    /\ plog2' = Append(plog2, Event("anchor", cp, 0))
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, plog, pexits, moved, moveAt, raised, retired>>

\* The child's bridges read the second parent's newest anchor.
SeeAnchor2 ==
    /\ moved /\ Last2 /= NoCp
    /\ IsPrefix(Last2.log, hlog) /\ IsPrefix(seen, Last2.log) /\ seen /= Last2.log
    /\ seen' = Last2.log
    /\ UNCHANGED <<ten, hlog, signed, cos, plog, pexits, moved, moveAt, raised, retired, plog2>>

SettleAnchor2(j) ==
    /\ j \in Idx2("anchor") /\ ~Settled2(plog2[j].cp) /\ ~Full2
    /\ Settle => IsPrefix(plog2[j].cp.log, seen)
    /\ plog2' = Append(plog2, Event("settle", plog2[j].cp, 0))
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, plog, pexits, moved, moveAt, raised, retired>>

Cite2(j, i) ==
    /\ j \in Idx2("anchor") /\ ~Full2
    /\ Settle => Settled2(plog2[j].cp)
    /\ i \in 2..Len(plog2[j].cp.log) /\ plog2[j].cp.log[i] \in Vals
    /\ ~Cited2(SubSeq(plog2[j].cp.log, 1, i))
    /\ plog2' = Append(plog2, Event("cite", plog2[j].cp, i))
    /\ UNCHANGED <<ten, hlog, signed, cos, seen, plog, pexits, moved, moveAt, raised, retired>>

Next ==
    \/ \E v \in Vals : Send(v)
    \/ \E l \in ZeroLogs \cup {hlog} : Sign(l)
    \/ \E w \in Witnesses, cp \in signed : Cosign(w, cp)
    \/ SeeAnchor
    \/ \E cp \in signed : Exit(cp)
    \/ \E cp \in signed : Anchor(cp)
    \/ \E j \in 1..Len(plog) : SettleAnchor(j)
    \/ \E j \in 1..Len(plog), i \in 2..MaxLen : Cite(j, i)
    \/ \E c1, c2 \in signed : ReportFork(c1, c2)
    \/ \E cp \in signed : DoRebind(cp)
    \/ \E k \in 0..Len(plog) : ParentExit(k)
    \/ Retire
    \/ Move
    \/ \E cp \in signed : Raise(cp)
    \/ \E cp \in signed : Adopt(cp)
    \/ \E cp \in signed : Anchor2(cp)
    \/ SeeAnchor2
    \/ \E j \in 1..Len(plog2) : SettleAnchor2(j)
    \/ \E j \in 1..Len(plog2), i \in 2..MaxLen : Cite2(j, i)

Spec == Init /\ [][Next]_vars

\* The honest witnesses are interchangeable (safety configs only).
Sym == Permutations(Witnesses \ FaultyW)

\* For the liveness configs: fork evidence, once it exists, is posted.
FairSpec == Spec /\ WF_vars(\E c1, c2 \in signed : ReportFork(c1, c2))

(****************************** Properties *********************************)

\* The parent's anchors of the child, from its last rebind on, are one history: each extends the one before.
AnchorChain ==
    \A a, b \in ChainIdx : a < b => IsPrefix(plog[a].cp.log, plog[b].cp.log)

\* A settled anchor stays under every anchor and rebind the parent logs after it.
SettledKept ==
    \A s \in Idx("settle"), j \in AnchorIdx :
        s < j => IsPrefix(plog[s].cp.log, plog[j].cp.log)

\* Every result the parent cites is in a checkpoint the child's witness quorum cosigned.
CitedWitnessed ==
    \A j \in Idx("cite") : Witnessed(plog[j].cp)

\* The safety core: every result the parent's log cites is in the history the child's members hold, through every exit
\* of the child and of the parent.
CitedKept ==
    /\ \A j \in Idx("cite") : IsPrefix(SubSeq(plog[j].cp.log, 1, plog[j].i), hlog)
    /\ \A j \in Idx2("cite") : IsPrefix(SubSeq(plog2[j].cp.log, 1, plog2[j].i), hlog)

\* Once fork evidence is logged, the parent anchors, settles and cites nothing of the child until its voters rebind it.
ForkFreezes ==
    \A f \in Idx("fork"), j \in Idx("anchor") \cup Idx("overtake") \cup Idx("settle") \cup Idx("cite") :
        (f < j) => \E r \in Idx("rebind") : f < r /\ r < j

\* Fork evidence the parent logged shows two witnessed checkpoints of one tenure.
NoFalseFork ==
    \A f \in Idx("fork") : \E c1, c2 \in signed :
        Witnessed(c1) /\ Witnessed(c2) /\ ~Compatible(c1.log, c2.log) /\ c1.t = c2.t

\* With any two quorums sharing an honest witness, a tenure has one witnessed history.
OneWitnessedHistory ==
    \A c1, c2 \in signed : Witnessed(c1) /\ Witnessed(c2) /\ c1.t = c2.t => Compatible(c1.log, c2.log)

Safety == TypeOK /\ AnchorChain /\ SettledKept /\ CitedWitnessed /\ CitedKept /\ ForkFreezes /\ NoFalseFork

\* Liveness: a fork the parent can check is reported, and the child stays frozen until a rebind.
ForkDetected == LiveFork ~> (Forked \/ ~LiveFork)

=============================================================================
