---------------------------- MODULE Omission ----------------------------
(***************************************************************************)
(* An honest host's relay drain against a bridge's omission and stall      *)
(* judgment (internal/host DrainRelay, drainForced, retryRefusedLocked;    *)
(* internal/bridge checkRelayedLocked, failureLocked). The host is honest  *)
(* in every behavior: it logs each message the rules take, as the host     *)
(* algorithm does. A bridge that finds it failed, by an omission (CENSORED)*)
(* or a stall, is wrong, so the properties are that no bridge ever does.   *)
(*                                                                         *)
(* The rules are abstract: a message is taken when its author's chain is   *)
(* at the one before it, the entry it rests on is logged, and the entry    *)
(* that voids it is not. Messages (AllMsgs): the founder F's task.create   *)
(* c; member A's claim k of c's task, its submit s, which names a file,    *)
(* and g, another second message of A's chain; B's x, which voids s (the   *)
(* lapse of A's claim, or B's claim of the task). A message is sent to the *)
(* host (uploading its file first) or relayed (the relay carries no        *)
(* files). An exit moves the swarm to a new host at a base that may drop   *)
(* entries; the authors' bridges carry the dropped ones and send them      *)
(* again. Authors in Slow may stay away for any time; the others' bridges  *)
(* send what the rules take of their pending messages before drand's next  *)
(* round. One judging bridge J stands for every bridge: each judges alone. *)
(* The serving host may die until an exit; then the liveness property      *)
(* says every member finds it failed. Each flag is one of the bridges' or  *)
(* the host's rules, the code's at ae0c0fcc first (README.md).             *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS
    Msgs,          \* the messages in play, a subset of AllMsgs
    Slow,          \* authors whose bridges may stay away for any time
    OldDrain,      \* the host reads past a relayed message the rules refuse (before ae0c0fcc)
    OldFiles,      \* bridges set a relayed message naming a file aside before asking the rules (before 2cc1c79c)
    GraceRule,     \* "head" (ae0c0fcc): a relay pass finds a message omitted if the rules take it at the replica's head
                   \* and any tick of the tenure is past its grace; "tick": as the bridge applies a tick past the grace,
                   \* a waiting message the rules take right before it is omitted, and a relay pass finds none
    GapStall,      \* a relayed message waiting on a gap in its author's chain counts toward a stall "always" (ae0c0fcc),
                   \* "never", or unless the host answers and the replica holds all it serves ("behind")
    FileStall,     \* a waiting relayed message naming a file counts toward a stall "always" (ae0c0fcc), "never", once
                   \* the host the bridge follows serves the file ("served"), or unless the host answers without it
                   \* ("answered")
    Supersede,     \* a relayed message the rules refuse at the replica is superseded for good "always" (ae0c0fcc), only
                   \* while the host answers and the replica holds all it serves ("caughtup"), or only once its author's
                   \* chain passed it ("passed"; else it is "refused", judged again at each pass, and superseded
                   \* messages are judged afresh at a repoint)
    KeepLogged,    \* a bridge keeps a relayed message's status "logged", and where, across an exit that cut that entry
                   \* (ae0c0fcc); FALSE: it looks for the message again from the base
    ForcedHolds,   \* drainForced holds a message naming a file the host lacks to try again, as DrainRelay does; FALSE
                   \* (ae0c0fcc): it reads past it
    Grace,         \* RelayGrace, in rounds
    MaxRound,      \* drand's rounds are 1..MaxRound
    MaxExits,      \* host changes
    Cut,           \* an exit's base may leave out entries of the tenure (a host that failed); FALSE: handoffs only
    Deaths,        \* the serving host may die (stop serving for good) until an exit
    TermEnd        \* a rules-5 committee: a bridge whose replica holds all the host's checkpoint covers finds a dead host
                   \* failed at its term's end (committeeFailureLocked), with no message waiting

AllMsgs == {"c", "k", "s", "x", "g"}
Authors == {"F", "A", "B"}
Auth(m) == CASE m = "c" -> "F" [] m = "x" -> "B" [] OTHER -> "A"
Num(m) == IF m \in {"c", "k", "x"} THEN 1 ELSE 2
Dep(m) == CASE m = "k" -> "c" [] m = "s" -> "k" [] OTHER -> "none"
Kill(m) == IF m = "s" THEN "x" ELSE "none"
File(m) == m = "s"

ASSUME Msgs \subseteq AllMsgs /\ Slow \subseteq Authors /\ Grace \in Nat \ {0} /\ MaxRound \in Nat /\ MaxExits \in Nat
ASSUME {OldDrain, OldFiles, KeepLogged, ForcedHolds, Cut, Deaths, TermEnd} \subseteq BOOLEAN
ASSUME GraceRule \in {"head", "tick"} /\ GapStall \in {"always", "never", "behind"}
ASSUME FileStall \in {"always", "never", "served", "answered"} /\ Supersede \in {"always", "caughtup", "passed"}

\* Log entries: a message, a tick at a round, or a host.exit.
E(m) == [k |-> "m", v |-> m]
Tk(r) == [k |-> "t", v |-> r]
Ex(n) == [k |-> "x", v |-> n]
Entry == {E(m) : m \in Msgs} \cup {Tk(r) : r \in 1..MaxRound} \cup {Ex(n) : n \in 1..MaxExits}

VARIABLES
    log,      \* the serving host's log
    now,      \* drand's latest round
    relay,    \* the relay's mailbox: [m, r], the message and the round of its receipt
    hNext,    \* the next relay entry the host reads
    held,     \* the relayed messages the host holds to try again (the fix)
    files,    \* the files the serving host holds
    exits,    \* host changes so far
    up,       \* the serving host is up (it answers); a dead one serves nothing until an exit
    signed,   \* the messages their authors signed
    pend,     \* the messages their authors' bridges still send: signed or carried, not logged, not dropped
    ever,     \* the messages any host logged: an author signs a message only after reading the entry it rests on
    jl,       \* J's replica: the first jl entries of log
    jSize,    \* hostSize: the size of the host's newest checkpoint J read, 0 after a repoint
    jStatus,  \* J's status for each message it read from the relay
    jAt,      \* where J found each one logged
    jCk,      \* the replica length and relay entries J's last check saw
    jFrom,    \* tenureFrom: drand's round at J's first read in the tenure
    jUnread   \* tenureUnread: J read drand in the tenure not yet

hostVars == <<log, hNext, held, files, exits, up>>
envVars == <<now, relay, signed, pend, ever>>
jVars == <<jl, jSize, jStatus, jAt, jCk, jFrom, jUnread>>
vars == <<hostVars, envVars, jVars>>

Max(a, b) == IF a >= b THEN a ELSE b
Min(a, b) == IF a <= b THEN a ELSE b

MsgsIn(L) == {L[i].v : i \in {j \in 1..Len(L) : L[j].k = "m"}}
InLog(L, m) == E(m) \in {L[i] : i \in 1..Len(L)}
ChainN(L, a) == Cardinality({m \in MsgsIn(L) : Auth(m) = a})
Passed(L, m) == ChainN(L, Auth(m)) >= Num(m)
\* The tenure's host.exit in L, or 0.
TB(L) == LET xs == {i \in 1..Len(L) : L[i].k = "x"} IN IF xs = {} THEN 0 ELSE CHOOSE i \in xs : \A j \in xs : j <= i
TicksIn(L) == {L[i].v : i \in {j \in 1..Len(L) : j > TB(L) /\ L[j].k = "t"}}
LastTick(L) == LET ts == TicksIn(L) IN IF ts = {} THEN 0 ELSE CHOOSE t \in ts : \A u \in ts : u <= t

\* The rules take m at L (ApplyTx), and the host can log it (it holds its file).
Takes(L, m) ==
    /\ ~InLog(L, m) /\ ChainN(L, Auth(m)) = Num(m) - 1
    /\ (Dep(m) = "none" \/ InLog(L, Dep(m))) /\ (Kill(m) = "none" \/ ~InLog(L, Kill(m)))
HostTakes(L, m, fs) == Takes(L, m) /\ (File(m) => m \in fs)

Relayed(m) == \E i \in 1..Len(relay) : relay[i].m = m
RIdx(m) == CHOOSE i \in 1..Len(relay) : relay[i].m = m

\* DrainRelay's read of relay entries i..: logs each the rules take; with the fix holds each refused one whose author's
\* chain hasn't passed it (holdRefusedLocked). drainForced (forced) reads past one naming a file it lacks, unless
\* ForcedHolds.
RECURSIVE ReadFrom(_, _, _, _, _)
ReadFrom(i, L, H, fs, forced) ==
    IF i > Len(relay) THEN [log |-> L, held |-> H]
    ELSE LET m == relay[i].m IN
        IF HostTakes(L, m, fs) THEN ReadFrom(i + 1, Append(L, E(m)), H, fs, forced)
        ELSE IF OldDrain \/ InLog(L, m) \/ Passed(L, m) \/ (forced /\ ~ForcedHolds /\ File(m) /\ m \notin fs)
             THEN ReadFrom(i + 1, L, H, fs, forced)
        ELSE ReadFrom(i + 1, L, H \cup {m}, fs, forced)

\* retryRefusedLocked: passes over the held messages in the relay's order, logging those the rules take and letting go
\* of those their authors' chains passed, again while a pass logs one.
RECURSIVE PassOver(_, _, _, _, _)
PassOver(S, L, H, fs, p) ==
    IF S = {} THEN [log |-> L, held |-> H, p |-> p]
    ELSE LET m == CHOOSE m \in S : \A n \in S : RIdx(m) <= RIdx(n) IN
        IF HostTakes(L, m, fs) THEN PassOver(S \ {m}, Append(L, E(m)), H \ {m}, fs, TRUE)
        ELSE IF Passed(L, m) \/ InLog(L, m) THEN PassOver(S \ {m}, L, H \ {m}, fs, p)
        ELSE PassOver(S \ {m}, L, H, fs, p)
RECURSIVE Retry(_, _, _)
Retry(L, H, fs) == LET r == PassOver(H, L, H, fs, FALSE) IN
    IF r.p THEN Retry(r.log, r.held, fs) ELSE [log |-> r.log, held |-> r.held]
\* The old drain holds nothing, so it retries nothing.
RetryIf(L, H, fs) == IF OldDrain THEN [log |-> L, held |-> H] ELSE Retry(L, H, fs)

\* An author with a pending message the rules take uploads its file and sends it before drand's next round, unless its
\* bridge may stay away.
Urgent == up /\ \E m \in pend : Auth(m) \notin Slow /\ Takes(log, m)

TypeOK ==
    /\ log \in Seq(Entry) /\ now \in 1..MaxRound /\ relay \in Seq([m : Msgs, r : 1..MaxRound])
    /\ hNext \in 1..(Len(relay) + 1) /\ held \subseteq Msgs /\ files \subseteq Msgs /\ exits \in 0..MaxExits
    /\ up \in BOOLEAN /\ jSize \in 0..Len(log)
    /\ signed \subseteq Msgs /\ pend \subseteq signed /\ ever \subseteq Msgs
    /\ jl \in 0..Len(log)
    /\ jStatus \in [Msgs -> {"none", "waiting", "refused", "logged", "superseded", "omitted"}] /\ jAt \in [Msgs -> 0..100]
    /\ jCk \in [l : 0..100, r : 0..100] /\ jFrom \in 1..MaxRound /\ jUnread \in BOOLEAN

Init ==
    /\ log = <<>> /\ now = 1 /\ relay = <<>> /\ hNext = 1 /\ held = {} /\ files = {} /\ exits = 0 /\ up = TRUE
    /\ signed = {} /\ pend = {} /\ ever = {}
    /\ jl = 0 /\ jSize = 0 /\ jStatus = [m \in Msgs |-> "none"] /\ jAt = [m \in Msgs |-> 0]
    /\ jCk = [l |-> 0, r |-> 0] /\ jFrom = 1 /\ jUnread = FALSE

----------------------------------------------------------------------------
(* The environment: authors, drand, exits. *)

\* An author signs its next message once it read the entry it rests on, with none of its chain's pending at that place;
\* the CLI uploads a message's file to the serving host first.
Sign(m) ==
    /\ m \notin signed
    /\ Num(m) = 1 \/ \E n \in signed : Auth(n) = Auth(m) /\ Num(n) = Num(m) - 1
    /\ ~\E n \in pend : Auth(n) = Auth(m) /\ Num(n) = Num(m)
    /\ Dep(m) = "none" \/ Dep(m) \in ever
    /\ signed' = signed \cup {m} /\ pend' = pend \cup {m} /\ files' = IF File(m) /\ up THEN files \cup {m} ELSE files
    /\ UNCHANGED <<log, hNext, held, exits, up, now, relay, ever>> /\ UNCHANGED jVars

\* Its bridge (flushPending) uploads a pending message's file to the serving host while its replica takes the message,
\* then sends it, and the host logs it.
Upload(m) ==
    /\ up /\ m \in pend /\ File(m) /\ m \notin files /\ Takes(log, m) /\ files' = files \cup {m}
    /\ UNCHANGED <<log, hNext, held, exits, up>> /\ UNCHANGED envVars /\ UNCHANGED jVars
Send(m) ==
    /\ up /\ m \in pend /\ Takes(log, m) /\ (File(m) => m \in files)
    /\ log' = Append(log, E(m)) /\ pend' = pend \ {m} /\ ever' = ever \cup {m}
    /\ UNCHANGED <<hNext, held, files, exits, up, now, relay, signed>> /\ UNCHANGED jVars

\* It can't reach the host: it relays the message (once), and keeps it pending.
RelayIt(m) ==
    /\ m \in pend /\ ~Relayed(m) /\ relay' = Append(relay, [m |-> m, r |-> now])
    /\ UNCHANGED hostVars /\ UNCHANGED <<now, signed, pend, ever>> /\ UNCHANGED jVars

\* The rules can no longer take it: the bridge drops it ("dropping ..., which the rules can no longer take; relay entry
\* N keeps it").
Drop(m) ==
    /\ m \in pend /\ ~Takes(log, m) /\ pend' = pend \ {m}
    /\ UNCHANGED hostVars /\ UNCHANGED <<now, relay, signed, ever>> /\ UNCHANGED jVars

\* The serving host dies: it logs and serves nothing more. Not fair.
Die ==
    /\ Deaths /\ up /\ up' = FALSE
    /\ UNCHANGED <<log, hNext, held, files, exits>> /\ UNCHANGED envVars /\ UNCHANGED jVars

Drand ==
    /\ now < MaxRound /\ ~Urgent /\ now' = now + 1
    /\ UNCHANGED hostVars /\ UNCHANGED <<relay, signed, pend, ever>> /\ UNCHANGED jVars

\* The swarm moves to a new host by an exit at base b, from the tenure's host.exit on: entries after b are cut, and
\* their authors' bridges carry them. The new host logs its host.exit, reads the relay whole in its order (drainForced)
\* and retries what it holds (tickUp's drain). J rebuilds its replica at the base and takes the new host.exit.
Exit ==
    /\ exits < MaxExits
    /\ \E b \in IF Cut THEN TB(log)..Len(log) ELSE {Len(log)} :
        LET L0 == Append(SubSeq(log, 1, b), Ex(exits + 1))
            d == ReadFrom(1, L0, {}, {}, TRUE)
            r == RetryIf(d.log, d.held, {})
            cut == MsgsIn(SubSeq(log, b + 1, Len(log)))
        IN /\ log' = r.log /\ held' = r.held /\ files' = {} /\ hNext' = Len(relay) + 1 /\ exits' = exits + 1 /\ up' = TRUE
           /\ pend' = pend \cup (cut \ MsgsIn(r.log)) /\ ever' = ever \cup MsgsIn(r.log)
           /\ jl' = b + 1 /\ jSize' = 0 /\ jUnread' = TRUE /\ jCk' = [l |-> 0, r |-> 0]
           /\ jStatus' = [m \in Msgs |-> IF ~KeepLogged /\ jStatus[m] = "logged" /\ jAt[m] > b THEN "waiting"
                                          ELSE IF Supersede = "passed" /\ jStatus[m] = "superseded" THEN "waiting"
                                          ELSE jStatus[m]]
    /\ UNCHANGED <<now, relay, signed, jAt, jFrom>>

----------------------------------------------------------------------------
(* The host: honest. *)

\* DrainRelay: the relay's new entries, then the held ones again (the fix).
Drain ==
    /\ up
    /\ hNext <= Len(relay) \/ \E m \in held : HostTakes(log, m, files)
    /\ LET d == ReadFrom(hNext, log, held, files, FALSE)
           r == RetryIf(d.log, d.held, files)
       IN log' = r.log /\ held' = r.held /\ ever' = ever \cup MsgsIn(r.log)
    /\ hNext' = Len(relay) + 1
    /\ UNCHANGED <<files, exits, up, now, relay, signed, pend>> /\ UNCHANGED jVars

\* A tick at drand's round, once a round: DrainRelay, then under the tick's lock the held ones again (the fix).
Tick ==
    /\ up /\ LastTick(log) < now
    /\ LET d == ReadFrom(hNext, log, held, files, FALSE)
           r == RetryIf(d.log, d.held, files)
       IN log' = Append(r.log, Tk(now)) /\ held' = r.held /\ ever' = ever \cup MsgsIn(r.log)
    /\ hNext' = Len(relay) + 1
    /\ UNCHANGED <<files, exits, up, now, relay, signed, pend>> /\ UNCHANGED jVars

----------------------------------------------------------------------------
(* The judging bridge J. *)

JL == SubSeq(log, 1, jl)
\* The host answers and J's replica holds all its newest checkpoint covers.
CaughtUp == up /\ jSize > 0 /\ jl >= jSize
Pos(L, m) == CHOOSE i \in 1..Len(L) : L[i] = E(m)

\* With GraceRule "tick", the bridge applying tick j finds a waiting message omitted when the rules take it right before
\* the tick, it names no file, and the tick is past its grace.
TickOmits(m, j) ==
    LET P == SubSeq(log, 1, j - 1) IN
    Takes(P, m) /\ ~File(m) /\ log[j].v >= Max(relay[RIdx(m)].r, jFrom) + Grace
\* It applies entries j..l in order: a host.exit starts the tenure's clock unread, and with GraceRule "tick" each tick
\* is checked against the waiting messages.
RECURSIVE Apply(_, _, _, _)
Apply(j, l, st, unread) ==
    IF j > l THEN [st |-> st, unread |-> unread]
    ELSE IF log[j].k = "x" THEN Apply(j + 1, l, st, TRUE)
    ELSE IF log[j].k = "t" /\ GraceRule = "tick" /\ ~unread
         THEN Apply(j + 1, l, [m \in Msgs |-> IF st[m] \in {"waiting", "refused"} /\ TickOmits(m, j) THEN "omitted"
                                               ELSE st[m]], unread)
    ELSE Apply(j + 1, l, st, unread)
\* It reads the host's checkpoint, then fetches the entries it covers, any number of them, and applies them.
Fetch ==
    /\ up /\ (jl < Len(log) \/ jSize < Len(log))
    /\ jSize' = Len(log)
    /\ \E l \in jl..Len(log) :
        LET a == Apply(jl + 1, l, jStatus, jUnread) IN
        /\ jl' = l /\ jStatus' = a.st /\ jUnread' = a.unread
    /\ UNCHANGED hostVars /\ UNCHANGED envVars /\ UNCHANGED <<jAt, jCk, jFrom>>

\* pollDrand: its first read in the tenure starts the tenure's clock (tenureFrom).
ReadDrand ==
    /\ jUnread /\ jUnread' = FALSE /\ jFrom' = now
    /\ UNCHANGED hostVars /\ UNCHANGED envVars /\ UNCHANGED <<jl, jSize, jStatus, jAt, jCk>>

\* checkRelayedLocked: the status of the message of relay entry i at J's replica.
Status(i) ==
    LET m == relay[i].m
        st == jStatus[m]
    IN IF st \in {"logged", "superseded", "omitted"} THEN st
       ELSE IF InLog(JL, m) THEN "logged"
       ELSE IF ChainN(JL, Auth(m)) < Num(m) - 1 THEN "waiting"   \* a gap: it can't judge it yet
       ELSE IF OldFiles /\ File(m) THEN "waiting"                \* before 2cc1c79c: set aside before the rules
       ELSE IF ~Takes(JL, m) THEN
            CASE Supersede = "always" -> "superseded"
              [] Supersede = "caughtup" -> IF CaughtUp THEN "superseded" ELSE "waiting"
              [] OTHER -> IF Passed(JL, m) THEN "superseded" ELSE "refused"
       ELSE IF File(m) THEN "waiting"                            \* the host may lack its file: never an omission
       ELSE IF jUnread \/ GraceRule = "tick" THEN "waiting"
       ELSE IF \E t \in TicksIn(JL) : t >= Max(relay[i].r, jFrom) + Grace THEN "omitted"
       ELSE "waiting"

\* ReadRelay: it reads the relay's new entries, then checks every one it read.
Check ==
    /\ LET st == [m \in Msgs |-> IF Relayed(m) THEN Status(RIdx(m)) ELSE "none"] IN
        /\ jStatus' = st
        /\ jAt' = [m \in Msgs |-> IF jStatus[m] # "logged" /\ st[m] = "logged" THEN Pos(JL, m) ELSE jAt[m]]
        /\ jCk' = [l |-> jl, r |-> Len(relay)]
    /\ jCk # [l |-> jl, r |-> Len(relay)] \/ jStatus' # jStatus
    /\ UNCHANGED hostVars /\ UNCHANGED envVars /\ UNCHANGED <<jl, jSize, jFrom, jUnread>>

Next ==
    \/ \E m \in Msgs : Sign(m) \/ Upload(m) \/ Send(m) \/ RelayIt(m) \/ Drop(m)
    \/ Die \/ Drand \/ Exit \/ Drain \/ Tick \/ Fetch \/ ReadDrand \/ Check

Spec == Init /\ [][Next]_vars
\* J's relay passes and drand reads go on.
LiveSpec == Spec /\ WF_vars(Check) /\ WF_vars(ReadDrand)

----------------------------------------------------------------------------
(* Properties. *)

\* No bridge holds an honest host as a censor.
NeverCensor == \A m \in Msgs : jStatus[m] # "omitted"

\* failureLocked's "waiting": a status waiting, unless GapStall is off and it waits on a gap in its author's chain, or it
\* names a file and FileStall says it doesn't count (with "served", while the host doesn't serve the file); or (rules
\* 5) a status logged at an index no final checkpoint covers, kept from before an exit with the index the old host
\* logged it at.
Gap(m) == ChainN(JL, Auth(m)) < Num(m) - 1
CountsWaiting(m) ==
    \/ /\ jStatus[m] = "waiting"
       /\ IF Gap(m) THEN GapStall = "always" \/ (GapStall = "behind" /\ ~CaughtUp)
          ELSE File(m) => \/ FileStall = "always"
                          \/ FileStall = "served" /\ up /\ m \in files
                          \/ FileStall = "answered" /\ (~up \/ m \in files)
    \/ jStatus[m] = "refused" /\ ~CaughtUp
    \/ jStatus[m] = "logged" /\ jAt[m] > Len(log)
\* The host's next drain would log nothing, and no author whose bridge is up has a message to send.
HostIdle ==
    /\ ~\E i \in hNext..Len(relay) : HostTakes(log, relay[i].m, files)
    /\ ~\E m \in held : HostTakes(log, m, files)
\* J holds the host's whole log and checked the relay at it, the host has nothing left to log, and J counts a message
\* as waiting: if the swarm stays quiet (no entry for stall_after), J finds the host stalled.
StallFound ==
    /\ up /\ jl = Len(log) /\ jSize = Len(log) /\ jCk = [l |-> jl, r |-> Len(relay)] /\ HostIdle /\ ~Urgent
    /\ \E m \in Msgs : CountsWaiting(m)
\* No bridge leaves an honest host for a stall.
NeverStalled == ~StallFound

Safety == TypeOK /\ NeverCensor /\ NeverStalled

\* A dead host owes a relayed message: the rules take it at its log, which lacks it.
Owed == ~up /\ \E m \in Msgs : Relayed(m) /\ Takes(log, m)
\* J finds the dead host failed: by the stall (a message it counts as waiting, while the checkpoint can't grow), or with
\* TermEnd at the term's end while its replica holds all the host's checkpoint covers.
FindsFailed == ~up /\ jCk = [l |-> jl, r |-> Len(relay)] /\ ((TermEnd /\ jl >= jSize) \/ \E m \in Msgs : CountsWaiting(m))
\* A dead host that owes a message is left: every member finds it failed and signs the exit, unless the swarm moved.
LeavesDead == [](Owed => <>(FindsFailed \/ up))

=============================================================================
