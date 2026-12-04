----------------------------- MODULE Committee -----------------------------
(***************************************************************************)
(* A rotating host committee under rules 5: members 1..N of the policy's  *)
(* standbys lead in turn, one per drand epoch, round robin. The host logs  *)
(* epoch.end once drand passes its term, which freezes the log for the     *)
(* epoch's leader; that leader takes over at the witnessed frozen log once *)
(* its notice is the relay's first of the next tenure, logging the relay's *)
(* held messages first. Members leave a host that fails (omits, stalls,    *)
(* overstays its term) or a handoff that stalls by an exit to the next     *)
(* member in rotation that answers. One member, Bad, may be faulty.        *)
(*                                                                         *)
(* Time is drand's epoch (now); the swarm's clock is the epoch of its last *)
(* tick. Logs are abstract: the state the host serves (st), the messages   *)
(* in it (inlog), and the same at the last witnessed checkpoint (wst,      *)
(* winlog). The rules take a relayed message only while the clock is at    *)
(* most an epoch past its receipt (a vote whose proposal then closes).     *)
(* Every member's message goes through the relay (a bridge relays what     *)
(* the host doesn't log in time, and resends what an exit dropped). The    *)
(* members are honest and act as one, since the relay shows them one      *)
(* order; an exit gets its signatures whenever they find a failure.        *)
(*                                                                         *)
(* TickGate, Forced, Skip, Order, SkipSilent and WrapHost switch on the    *)
(* design's rules; with one off the *-prefix configs keep what TLC finds.  *)
(***************************************************************************)
EXTENDS Integers, FiniteSets, Sequences, TLC

CONSTANTS
    N,          \* committee members 1..N, in rotation order
    Bad,        \* the faulty member, or 0 for none
    BadMode,    \* "arbitrary": any subset of a member's steps, none of them fair, plus forged notices;
                \* "down": never answers and never acts; "silent": acts as an honest member but never takes
                \* over a tenure whose relay it won; "late": the same, but may take it over once the members
                \* posted the exit that skips it
    MaxEpoch,   \* drand runs from epoch 0 to MaxEpoch
    Msgs,       \* the messages members send
    MaxNotices, \* bound on the relay's notices
    TickGate,   \* the rules refuse a tick past the host's term
    Forced,     \* a takeover logs the relay's held messages before its first clock entry
    Skip,       \* an exit during a handoff may name a member other than the incoming one
    Order,      \* a member takes over only once its notice is the relay's first of its tenure
    SkipSilent, \* an exit may skip the tenure of an incoming member that won the relay and never served
    WrapHost    \* "on": during a handoff an exit may go back to the host it leaves, which bridges try last, once
                \* the incoming member had its deadline after the frozen log was witnessed; "early": as soon as
                \* the handoff is found stalled; "off": never

ASSUME N >= 2 /\ Bad \in 0..N /\ BadMode \in {"arbitrary", "down", "silent", "late"} /\ MaxEpoch >= 1
ASSUME MaxNotices >= 1
ASSUME {TickGate, Forced, Skip, Order, SkipSilent} \subseteq BOOLEAN /\ WrapHost \in {"on", "early", "off"}

Members == 1..N
\* Late stands for any time after MaxEpoch: every deadline has passed by then, and no new term or message begins.
Late == MaxEpoch + 1
Epochs == 0..Late
None == -1
Leader(e) == (e % N) + 1
Honest(m) == m # Bad
\* A member that takes an honest member's steps, timely and fair: every one but a silent or late winner's takeover.
Behaves(m) == Honest(m) \/ BadMode \in {"silent", "late"}
Answers(m) == m # Bad \/ BadMode # "down"

\* The host's state as the rules hold it: the tenure, its host, the epoch its term began in (State.Epoch), the clock,
\* the member moving names (0: none) and the epoch.end's epoch (handoff.round).
St == [tenure : Nat, host : Members, term : Epochs, clock : Epochs, frozen : 0..N, ho : Epochs]

\* The first epoch after the term's that another member leads: a tick may not reach it; epoch.end may.
TermEnd(s) == IF Leader(s.term + 1) # s.host THEN s.term + 1 ELSE s.term + 2

\* A relay notice of tenure t, received at epoch at: the incoming member's host.move or the members' host.failure,
\* with its base, and for an exit that skips a tenure the member whose tenure it skips.
Notice == [kind : {"move", "exit"}, tenure : Nat, target : Members, base : St, blog : SUBSET Msgs, at : Epochs,
           skips : 0..N]

VARIABLES
    now,      \* drand's epoch
    st,       \* the state the current tenure's host serves
    inlog,    \* the messages in its log
    wst,      \* the state at the latest witnessed checkpoint
    winlog,   \* the messages in the log there
    rcv,      \* the epoch the relay received each message at, or None
    notices,  \* the relay's notices, in order
    ticked,   \* the current host made a clock entry in its tenure (tick or epoch.end)
    owed,     \* the forced messages the current host didn't log at its takeover
    served,   \* every takeover, on whichever machine: [t, m, how, x], how "move" or "exit", x the handoff's epoch
    since,    \* drand's epoch when the current tenure began, which bridges measure a late host from
    endAt,    \* drand's epoch when the host logged epoch.end, which bridges measure a late handoff from
    wAt       \* drand's epoch when a witnessed checkpoint first covered the frozen log

vars == <<now, st, inlog, wst, winlog, rcv, notices, ticked, owed, served, since, endAt, wAt>>

Takeable(m, s) == rcv[m] # None /\ s.clock <= rcv[m] + 1
Pending(m) == Takeable(m, st) /\ m \notin inlog
\* The members follow the current host once its tenure is witnessed.
Followed == wst.tenure = st.tenure
Witnessed == wst = st /\ winlog = inlog

TypeOK ==
    /\ now \in Epochs /\ since \in Epochs /\ endAt \in Epochs /\ wAt \in Epochs
    /\ st \in St /\ wst \in St /\ inlog \subseteq Msgs /\ winlog \subseteq Msgs
    /\ rcv \in [Msgs -> Epochs \cup {None}]
    /\ notices \in Seq(Notice) /\ Len(notices) <= MaxNotices
    /\ ticked \in BOOLEAN /\ owed \subseteq Msgs

S0 == [tenure |-> 0, host |-> Leader(0), term |-> 0, clock |-> 0, frozen |-> 0, ho |-> 0]

Init ==
    /\ now = 0 /\ st = S0 /\ wst = S0 /\ inlog = {} /\ winlog = {}
    /\ rcv = [m \in Msgs |-> None] /\ notices = <<>> /\ ticked = FALSE /\ owed = {}
    /\ served = {[t |-> 0, m |-> Leader(0), how |-> "move", x |-> 0]} /\ since = 0 /\ endAt = 0 /\ wAt = 0

(****************************** Validity ************************************)

\* What a bridge (and the relay) checks of a notice against the state at its base: a move's names the member moving
\* names; an exit's names a member other than the host it leaves (with WrapHost, during a handoff, that host too),
\* and during a handoff the incoming member, or with Skip any other. With SkipSilent an exit may start the tenure after
\* next, skipping a member that won the relay for the next one and never served it.
Valid(n) ==
    IF n.kind = "move"
    THEN n.base.frozen = n.target /\ n.tenure = n.base.tenure + 1
    ELSE /\ n.target # n.base.host \/ (WrapHost # "off" /\ n.base.frozen # 0)
         /\ \/ /\ n.tenure = n.base.tenure + 1
               /\ n.base.frozen = 0 \/ n.base.frozen = n.target \/ Skip
            \/ SkipSilent /\ n.tenure = n.base.tenure + 2 /\ n.target # n.skips

\* The relay's first valid notice of tenure t.
HasFirst(t) == \E i \in 1..Len(notices) : notices[i].tenure = t /\ Valid(notices[i])
First(t) == notices[CHOOSE i \in 1..Len(notices) :
                /\ notices[i].tenure = t /\ Valid(notices[i])
                /\ \A j \in 1..(i - 1) : ~(notices[j].tenure = t /\ Valid(notices[j]))]

\* Member m posted its host.move for tenure t.
Claimed(m, t) == \E i \in 1..Len(notices) : notices[i].kind = "move" /\ notices[i].target = m /\ notices[i].tenure = t

(****************************** Time and members *****************************)

\* Honest members are timely: drand doesn't move on past an obligation an honest member still owes within the epoch
\* (handoff_rounds and stall_after are shorter than an epoch): logging what the relay holds, handing off once its
\* term is over, having its checkpoints witnessed, and taking over, witnessed, once it is moving's target or the
\* relay's first notice of the next tenure names it.
HonestOwes ==
    \/ Behaves(st.host) /\ st.frozen = 0 /\ (\E m \in Msgs : Pending(m) /\ rcv[m] <= now)
    \/ Behaves(st.host) /\ st.frozen = 0 /\ now >= TermEnd(st) /\ TermEnd(st) <= MaxEpoch
    \/ Behaves(st.host) /\ ~Witnessed
    \/ st.frozen # 0 /\ Behaves(st.frozen) /\ Witnessed /\ (Honest(st.frozen) \/ ~Claimed(st.frozen, st.tenure + 1))
    \/ HasFirst(wst.tenure + 1) /\ Honest(First(wst.tenure + 1).target)

Advance ==
    /\ now < Late /\ ~HonestOwes
    /\ now' = now + 1
    /\ UNCHANGED <<st, inlog, wst, winlog, rcv, notices, ticked, owed, served, since, endAt, wAt>>

\* A member sends m; it reaches the relay.
Send(m) ==
    /\ rcv[m] = None /\ now <= MaxEpoch
    /\ rcv' = [rcv EXCEPT ![m] = now]
    /\ UNCHANGED <<now, st, inlog, wst, winlog, notices, ticked, owed, served, since, endAt, wAt>>

\* A deadline after epoch x has passed. At Late time no longer moves but deadlines still pass; an honest member meets
\* its own (it is timely), so only a faulty one is found past one there.
Due(x, who) == now > x \/ (now = Late /\ ~Honest(who))
Max(a, b) == IF a > b THEN a ELSE b
\* A message is settled once a witnessed checkpoint covers it: a host that logs it and never has it witnessed hasn't.
Unsettled(m) == rcv[m] # None /\ m \notin winlog /\ Takeable(m, st)

\* failureLocked, against the host the members follow: an omission (a forced message missing at the host's first
\* clock entry, or a later tick past a message's receipt), a stall (a message no witnessed checkpoint covers since an
\* earlier epoch), a host past its term (handoff_rounds after the boundary, or after its tenure began if that came
\* later); while the log is frozen, a handoff no notice decided by the epoch after epoch.end; and a member that won the
\* relay for the next tenure and hasn't served it witnessed by the epoch after its notice.
Omission == ticked /\ \E m \in Msgs : Pending(m) /\ (rcv[m] < st.clock \/ m \in owed)
Stall == \E m \in Msgs : Unsettled(m) /\ Due(rcv[m], st.host)
Overstay == TermEnd(st) <= MaxEpoch /\ Due(Max(TermEnd(st), since), st.host)
HandoffStalled == ~HasFirst(st.tenure + 1) /\ Due(endAt, IF Witnessed THEN st.frozen ELSE st.host)
Silent == HasFirst(wst.tenure + 1) /\ LET w == First(wst.tenure + 1) IN w.kind = "move" /\ Due(w.at, w.target)

Failed ==
    \/ Followed /\ st.frozen = 0 /\ (Omission \/ Stall \/ Overstay)
    \/ Followed /\ st.frozen # 0 /\ HandoffStalled
    \/ Silent

\* The exit's target: the first member in rotation from drand's leader that answers and isn't the host left; during a
\* handoff not the incoming member either (without Skip the rules take only that one), and for an exit that skips a
\* silent winner's tenure, neither the winner nor the incoming member of the handoff before it. With WrapHost, during a
\* handoff no other member answers, the rotation wraps around to the host left (exitTargetsLocked tries it last): for a
\* stalled handoff only once the incoming member has had its whole deadline since a witnessed checkpoint covered the
\* frozen log, since an outgoing host that delays that checkpoint could otherwise have an honest incoming member found
\* stalled and the exit hand the log back to itself; for the skip of a silent winner, whose own notice shows it
\* silent, at once.
Candidates(b, skips) ==
    {m \in Members : Answers(m) /\ m # b.host /\ m # skips /\
        (b.frozen # 0 => IF Skip \/ skips # 0 THEN m # b.frozen ELSE m = b.frozen)}
Eligible(b, skips) ==
    IF /\ Candidates(b, skips) = {} /\ WrapHost # "off" /\ b.frozen # 0 /\ Answers(b.host)
       /\ (skips # 0 \/ WrapHost = "early" \/ Due(wAt, b.frozen))
    THEN {b.host}
    ELSE Candidates(b, skips)
Rank(m) == (m - Leader(now) + N) % N
Target(b, skips) == CHOOSE m \in Eligible(b, skips) : \A k \in Eligible(b, skips) : Rank(m) <= Rank(k)

\* progressExit -> postNotice: a host.failure at the witnessed base once no valid notice decides the tenure it would
\* start (the next one, or with a silent winner the one after); then two-thirds sign it.
PostExit ==
    /\ Failed /\ Len(notices) < MaxNotices
    /\ LET skips == IF Silent THEN First(wst.tenure + 1).target ELSE 0
           t == IF Silent THEN wst.tenure + 2 ELSE wst.tenure + 1
       IN /\ ~HasFirst(t) /\ Eligible(wst, skips) # {}
          /\ notices' = Append(notices, [kind |-> "exit", tenure |-> t, target |-> Target(wst, skips), base |-> wst,
                                         blog |-> winlog, at |-> now, skips |-> skips])
    /\ UNCHANGED <<now, st, inlog, wst, winlog, rcv, ticked, owed, served, since, endAt, wAt>>

(****************************** The host **********************************)

\* The host logs a relayed message the rules still take. Before its first clock entry, with Forced, the forced
\* messages come first.
Log(m) ==
    /\ st.frozen = 0 /\ Pending(m)
    /\ inlog' = inlog \cup {m}
    /\ owed' = owed \ {m}
    /\ UNCHANGED <<now, st, wst, winlog, rcv, notices, ticked, served, since, endAt, wAt>>

\* clock.tick at drand's epoch: not past the term (TickGate). An honest host reads the relay first; without Forced its
\* first tick of a tenure may come before (Swarm.freshen ticks a stale clock before a member's entry).
Tick(h) ==
    /\ st.frozen = 0 /\ st.host = h /\ now > st.clock
    /\ TickGate \/ Behaves(h) => now < TermEnd(st)
    /\ Behaves(h) /\ (Forced \/ ticked) => ~\E m \in Msgs : Pending(m)
    /\ st' = [st EXCEPT !.clock = now]
    /\ ticked' = TRUE
    /\ UNCHANGED <<now, inlog, wst, winlog, rcv, notices, owed, served, since, endAt, wAt>>

\* epoch.end at drand round x past the term, whose epoch another member leads: moving names that member. The clock
\* doesn't move. An honest host ends at drand's epoch, or at its term's end when it leads drand's epoch again, and
\* reads the relay first. No term begins after MaxEpoch.
EndEpoch(h, x) ==
    /\ st.frozen = 0 /\ st.host = h
    /\ x >= TermEnd(st) /\ x <= now /\ x <= MaxEpoch /\ Leader(x) # h
    /\ Behaves(h) => /\ x = IF Leader(now) # h THEN now ELSE TermEnd(st)
                    /\ ~\E m \in Msgs : Pending(m)
    /\ st' = [st EXCEPT !.frozen = Leader(x), !.ho = x]
    /\ ticked' = TRUE
    /\ endAt' = now
    /\ UNCHANGED <<now, inlog, wst, winlog, rcv, notices, owed, served, since, wAt>>

\* The witnesses cosign the host's checkpoint, and every standby once it holds it. The members follow a new host
\* once its tenure is witnessed; notices of tenures up to it are spent.
Witness(h) ==
    /\ st.host = h /\ ~Witnessed
    /\ wst' = st /\ winlog' = inlog
    /\ notices' = IF st.tenure > wst.tenure THEN SelectSeq(notices, LAMBDA k : k.tenure > st.tenure) ELSE notices
    /\ wAt' = IF st.frozen # 0 THEN now ELSE wAt
    /\ UNCHANGED <<now, st, inlog, rcv, ticked, owed, served, since, endAt>>

(****************************** Takeover ************************************)

\* ClaimMove: the member moving names posts its host.move once the frozen log is witnessed (its copy cosigned it).
Claim(m) ==
    /\ st.frozen = m /\ wst = st /\ Followed /\ Len(notices) < MaxNotices
    /\ ~Claimed(m, st.tenure + 1)
    /\ notices' = Append(notices, [kind |-> "move", tenure |-> st.tenure + 1, target |-> m, base |-> wst,
                                   blog |-> winlog, at |-> now, skips |-> 0])
    /\ UNCHANGED <<now, st, inlog, wst, winlog, rcv, ticked, owed, served, since, endAt, wAt>>

\* A faulty member posts a host.move naming itself at the witnessed base, whatever that base says; once a tenure, as
\* the relay keeps one key's posts within its limits.
Forge ==
    /\ Bad # 0 /\ BadMode = "arbitrary" /\ Len(notices) < MaxNotices
    /\ ~Claimed(Bad, wst.tenure + 1)
    /\ notices' = Append(notices, [kind |-> "move", tenure |-> wst.tenure + 1, target |-> Bad, base |-> wst,
                                   blog |-> winlog, at |-> now, skips |-> 0])
    /\ UNCHANGED <<now, st, inlog, wst, winlog, rcv, ticked, owed, served, since, endAt, wAt>>

\* promote -> importSwarm: member m takes tenure n.tenure over at n's base, with Order only when n is the relay's first
\* valid notice of that tenure. Its term is the handoff's epoch for a move, and drand's epoch (a faulty member: any
\* epoch from the base's on) for an exit. It logs, before anything else, the messages the relay holds that the rules
\* take: with Forced an honest member all of them, a faulty one any it likes, owing the rest of the forced set (those
\* received by the base's round: epoch.end's, or the clock's).
TakeOver(m, n, logged, term) ==
    LET b == n.base
        forced == {k \in Msgs : rcv[k] # None /\ k \notin n.blog /\ Takeable(k, b) /\
                                rcv[k] <= (IF b.frozen # 0 THEN b.ho ELSE b.clock)}
    IN /\ st' = [tenure |-> n.tenure, host |-> m, term |-> term, clock |-> b.clock, frozen |-> 0, ho |-> 0]
       /\ inlog' = n.blog \cup logged
       /\ owed' = IF Forced THEN forced \ logged ELSE {}
       /\ ticked' = FALSE
       /\ served' = served \cup {[t |-> n.tenure, m |-> m, how |-> n.kind, x |-> b.ho]}
       /\ since' = now
       /\ UNCHANGED <<now, wst, winlog, rcv, notices, endAt, wAt>>

Visible(n) == {k \in Msgs : rcv[k] # None /\ k \notin n.blog /\ Takeable(k, n.base)}

Import(m, i) ==
    LET n == notices[i] IN
    /\ n.target = m /\ Valid(n) /\ n.tenure > st.tenure
    /\ Order => n = First(n.tenure)
    /\ \/ /\ Behaves(m)
          /\ ~Honest(m) /\ n.kind = "move" =>
                BadMode = "late" /\ \E j \in 1..Len(notices) : notices[j].skips = m /\ notices[j].tenure = n.tenure + 1
          /\ TakeOver(m, n, IF Forced THEN Visible(n) ELSE {}, IF n.kind = "move" THEN n.base.ho ELSE now)
       \/ /\ ~Honest(m) /\ BadMode = "arbitrary"
          /\ \E logged \in SUBSET Visible(n), term \in Epochs :
                /\ IF n.kind = "move" THEN term = n.base.ho ELSE term \in n.base.clock..now
                /\ TakeOver(m, n, logged, term)

\* Without Order, a member whose certificate the rules take imports on its own machine although another member took
\* the same tenure over first: the swarm the model follows stays the first's, and served records the second.
RivalImport(m, i) ==
    LET n == notices[i] IN
    /\ ~Order /\ n.target = m /\ Valid(n) /\ n.tenure = st.tenure /\ st.host # m
    /\ Honest(m) \/ BadMode = "arbitrary"
    /\ served' = served \cup {[t |-> n.tenure, m |-> m, how |-> n.kind, x |-> n.base.ho]}
    /\ UNCHANGED <<now, st, inlog, wst, winlog, rcv, notices, ticked, owed, since, endAt, wAt>>

(****************************** Spec **************************************)

HonestStep ==
    \/ \E m \in Msgs : Behaves(st.host) /\ Log(m)
    \/ \E h \in Members : Behaves(h) /\ (Tick(h) \/ Witness(h) \/ \E x \in Epochs : EndEpoch(h, x))
    \/ \E m \in Members : Behaves(m) /\ (Claim(m) \/ \E i \in 1..Len(notices) : Import(m, i))

BadStep ==
    /\ Bad # 0 /\ BadMode = "arbitrary"
    /\ \/ \E m \in Msgs : st.host = Bad /\ Log(m)
       \/ Tick(Bad) \/ Witness(Bad) \/ \E x \in Epochs : EndEpoch(Bad, x)
       \/ Claim(Bad) \/ Forge \/ \E i \in 1..Len(notices) : Import(Bad, i)

Next ==
    \/ Advance
    \/ \E m \in Msgs : Send(m)
    \/ PostExit
    \/ HonestStep
    \/ BadStep
    \/ \E m \in Members, i \in 1..Len(notices) : RivalImport(m, i)

Fairness ==
    /\ WF_vars(Advance)
    /\ WF_vars(PostExit)
    /\ \A m \in Msgs : WF_vars(Behaves(st.host) /\ Log(m))
    /\ \A h \in {k \in Members : Behaves(k)} :
        /\ WF_vars(Tick(h)) /\ WF_vars(Witness(h)) /\ WF_vars(\E x \in Epochs : EndEpoch(h, x)) /\ WF_vars(Claim(h))
    /\ \A h \in Members \ {Bad} : WF_vars(\E i \in 1..Len(notices) : Import(h, i))
    /\ \A h \in {k \in {Bad} \cap Members : Behaves(k)} :
        WF_vars(\E i \in 1..Len(notices) : notices[i].kind = "exit" /\ Import(h, i))

Spec == Init /\ [][Next]_vars /\ Fairness

(****************************** Properties ********************************)

\* One leader per tenure: no two members ever take the same tenure over.
OneHostPerTenure == \A a, b \in served : a.t = b.t => a.m = b.m

\* A handoff goes to the leader of the epoch its epoch.end names: one leader per epoch.
ScheduledLeader == \A a \in served : a.how = "move" => a.m = Leader(a.x)

\* No fork: every takeover's base is a witnessed checkpoint, so the history a tenure carries over is the one every
\* member checked. Notices take only witnessed bases (Claim needs wst = st; PostExit uses wst); this checks the move's.
WitnessedHandoff == \A i \in 1..Len(notices) : notices[i].kind = "move" /\ Valid(notices[i]) =>
                        notices[i].base.frozen = notices[i].target

\* No host orders entries past its term: the clock stays before its term's end.
InTerm == st.clock < TermEnd(st)

\* Bounded censorship: the clock never moves two epochs past a relayed message's receipt without it in the log, so a
\* relayed message the rules take is logged within two epochs.
Bounded == \A m \in Msgs : rcv[m] # None /\ m \notin inlog => st.clock <= rcv[m] + 1

Safety == TypeOK /\ OneHostPerTenure /\ ScheduledLeader /\ WitnessedHandoff /\ InTerm /\ Bounded

\* Reachability, each checked as an invariant TLC must break: a tenure nobody served (a silent winner's, skipped), and
\* the members following a winner that served late while the exit that skips its tenure waits at the relay.
NoSkippedTenure == \A a \in served : a.t > 0 => \E b \in served : b.t = a.t - 1
NotFollowingLate ==
    ~(wst.host = Bad /\ \E i \in 1..Len(notices) : notices[i].skips = Bad /\ notices[i].tenure = wst.tenure + 1)

\* Liveness under one faulty member: handoffs complete and the members follow, and every message sent is logged in a
\* witnessed checkpoint of the tenure they follow.
Settles == <>[](st.frozen = 0 /\ Followed)
Delivered == \A m \in Msgs : rcv[m] # None ~> (m \in winlog /\ Followed)
=============================================================================
