----------------------------- MODULE CatchUp -----------------------------
(***************************************************************************)
(* A replica that missed several tenures catching up: a member's bridge    *)
(* that slept, or a restarted standby's copy. The relay decided tenures    *)
(* 1..K in order, each to the host Host(t); a committee member serves the *)
(* swarm only while it is the current host, and a member in Gone answers  *)
(* nothing once its turn is over. Every other member's host or copy holds *)
(* the decided log, but the faulty member F, which serves a rival log     *)
(* from tenure RivalAt on: a host.exit of that tenure to itself that the   *)
(* rules take but the relay didn't decide, as a member importing on its   *)
(* certificate alone would. The lagging party L starts at tenure 0 and    *)
(* steps as the bridge does: it follows a tenure's decided target once    *)
(* that target serves the swarm, or carries the tenure's host.exit from   *)
(* any member (carryTenure); it fetches a tenure's entries up to the next *)
(* decided notice's base (fetchCarried), checked against that notice's    *)
(* witnessed base note; and it catches up from the host it follows once   *)
(* that host serves the swarm.                                            *)
(***************************************************************************)
EXTENDS Integers, Sequences, FiniteSets

CONSTANTS
    F,          \* the faulty member, or "none"
    RivalAt,    \* the tenure whose rival host.exit F serves, or 0
    Gone,       \* members that answer nothing once their turn is over
    CurStart,   \* the swarm's tenure when L wakes
    CarryOn,    \* L carries a tenure whose target doesn't serve (carryTenure); off, it waits for the target
    Match,      \* L takes a carried host.exit only if it is the decided statement (exitFor); off, any the rules take
    FetchAny,   \* L fetches a tenure's entries from any member; off, only from the next notice's target
    Unpause,    \* L catches up from the host it follows once that host serves, after carrying; off, only by repointing
    Blips       \* L may fail to reach a serving target once, and carry from elsewhere instead

\* Hosts[t + 1] is the host the relay decided for tenure t: tenure 0 is the one L last followed, whose host (d) never
\* hosts again, and a, b and c the three it misses.
Hosts == <<"d", "a", "b", "c">>
K == Len(Hosts) - 1
Host(t) == Hosts[t + 1]
Members == {Host(t) : t \in 0..K} \cup (IF F = "none" THEN {} ELSE {F})

ASSUME K >= 1 /\ CurStart \in 1..K /\ RivalAt \in 0..K /\ Gone \subseteq Members
ASSUME {CarryOn, Match, FetchAny, Unpause, Blips} \subseteq BOOLEAN

VARIABLES
    cur,     \* the swarm's current tenure
    at,      \* the tenure L follows
    have,    \* L holds its tenure's log up to the next decided notice's base, or, at the current tenure, follows it live
    paused,  \* L carried its tenure and fetches nothing from a host until it repoints (carryCap)
    fol      \* fol[t] for t in 1..K: "none", "decided", or "rival", the tenure L followed

vars == <<cur, at, have, paused, fol>>

\* A member answers while it is the current host, or at all unless it is in Gone.
Answers(m) == m \notin Gone \/ Host(cur) = m
\* The host.exit at tenure t's base that member s serves.
Entry(s, t) == IF s = F /\ t = RivalAt THEN "rival" ELSE "decided"
OnDecided == IF at = 0 THEN TRUE ELSE fol[at] = "decided"
\* Everything from tenure at + 1 to the current one, followed as decided from a host that serves the current log.
FollowedUp == [t \in 1..K |-> IF t > at /\ t <= cur THEN "decided" ELSE fol[t]]

Init ==
    /\ cur = CurStart /\ at = 0 /\ have = FALSE /\ paused = FALSE
    /\ fol = [t \in 1..K |-> "none"]

\* The swarm moves on: the relay decides the next tenure.
Advance == cur < K /\ cur' = cur + 1 /\ UNCHANGED <<at, have, paused, fol>>

\* tryRepoint: the next tenure's decided target serves the swarm, with the host.exit at the base; L follows it and
\* catches up from its log, the current one.
Repoint ==
    /\ at < cur /\ have /\ Host(at + 1) = Host(cur)
    /\ at' = cur /\ have' = TRUE /\ paused' = FALSE /\ fol' = FollowedUp
    /\ UNCHANGED cur

\* carryTenure: the target doesn't serve (or L can't reach it, with Blips); L takes the entry at the base from any
\* member that answers, if it is the decided host.exit (Match), goes back to the base and follows the tenure's host.
Carry(s) ==
    /\ CarryOn /\ at < cur /\ have /\ (Host(at + 1) # Host(cur) \/ Blips)
    /\ Answers(s) /\ (Match => Entry(s, at + 1) = "decided")
    /\ at' = at + 1 /\ fol' = [fol EXCEPT ![at + 1] = Entry(s, at + 1)] /\ have' = FALSE /\ paused' = TRUE
    /\ UNCHANGED cur

\* fetchCarried: the next decided notice names a base past L's replica; L fetches up to it from the notice's target
\* (or, with FetchAny, any member), and keeps it only if it matches the notice's witnessed base note: never on a rival
\* log, nor from F past the base it forked at.
Fetch(s) ==
    /\ at < cur /\ ~have /\ OnDecided
    /\ Answers(s) /\ (FetchAny \/ s = Host(at + 1))
    /\ ~(s = F /\ RivalAt # 0 /\ at + 1 > RivalAt)
    /\ have' = TRUE
    /\ UNCHANGED <<cur, at, paused, fol>>

\* catchUp from the host L's config names, once it serves the swarm: it is the current host again.
Follow ==
    /\ ~paused \/ Unpause
    /\ OnDecided /\ Host(at) = Host(cur) /\ (at < cur \/ ~have \/ paused)
    /\ at' = cur /\ have' = TRUE /\ paused' = FALSE /\ fol' = FollowedUp
    /\ UNCHANGED cur

Next == Advance \/ Repoint \/ Follow \/ \E s \in Members : Carry(s) \/ Fetch(s)

Fairness ==
    /\ WF_vars(Advance) /\ WF_vars(Repoint) /\ WF_vars(Follow)
    /\ WF_vars(\E s \in Members : Carry(s)) /\ WF_vars(\E s \in Members : Fetch(s))

Spec == Init /\ [][Next]_vars /\ Fairness

TypeOK ==
    /\ cur \in 1..K /\ at \in 0..K /\ at <= cur /\ have \in BOOLEAN /\ paused \in BOOLEAN
    /\ fol \in [1..K -> {"none", "decided", "rival"}]

\* L only ever follows the decided host of a tenure.
Agree == \A t \in 1..K : fol[t] # "rival"

\* L ends following the swarm's current tenure, live.
Caught == <>[](at = K /\ ~paused /\ have)
=============================================================================
