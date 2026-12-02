------------------------------ MODULE ClockDraw ------------------------------
(* Rules 4's clock and drawn reviewers: drand rounds, the host's ticks (honest, possibly late, or adversarial within
   the rules), submissions whose draws the next tick schedules, the draws and fallback draws, the open round, reviews,
   a lazy proposal with an objection and finality, and one bridge that applies the log and raises FROZEN CLOCK and
   TICKS LAG; with Audit, rules 5's audit stages, whose rounds the next tick schedules as a submission's draws.
   README.md maps each action to the Go code. *)
EXTENDS Naturals, FiniteSets

CONSTANTS
    Members,        \* members, each a voter and its own principal
    Worker,         \* the member who submits every task
    Tasks,          \* tasks, each submitted at most once
    MaxDrand,       \* drand stops publishing here
    SendBy,         \* the last drand round at which a member sends a submission or opens the proposal
    MaxLog,         \* bound on log entries (the genesis is entry 1)
    Delay, Window, Draws,           \* policy.review
    Slack,          \* bridge.lagSlack
    Stall,          \* stall_after, in rounds
    TickEvery,      \* the host's interval, in rounds
    FreshLag,       \* how stale the round may be when an honest host logs a member's entry (the fix)
    LazyMin, LazyMax, ObjMin, ObjMax,   \* the lazy window and the objected window
    HostLag,        \* an honest host acts on what it owes within this many rounds
    Adversary,      \* the host ticks at any round the rules accept, holds entries and withholds events
    Witnesses,      \* passed proposals wait for a checkpoint.final
    Lazy,           \* a member opens the lazy proposal
    Leaves,         \* how many members other than the worker may leave
    PreFixSchedule, \* a tick that makes a draw also fixes new draws' rounds
    PreFixMeasure,  \* the bridge measures only a tick that is the host's newest entry when it applies it
    PreFixSlack,    \* TICKS LAG only for a lag past the delay plus lagSlack
    PreFixFresh,    \* the host logs a member's entry against however stale a round
    PreFixPassed,   \* a proposal waiting for finality doesn't need ticks
    SeenRound,      \* a task.submit carries seen_round, and its draws count from the later of it and the tick's round
    LieLow,         \* the author may name any round it has read as seen_round, not only drand's latest
    Audit           \* rules 5: a drawn reviewer's verdict opens an audit stage, and a disagreeing audit a third

ASSUME Worker \in Members /\ Delay >= 1 /\ Window >= 1 /\ Draws >= 1 /\ LazyMin <= LazyMax /\ ObjMin <= ObjMax

Cands0 == Members \ {Worker}
Max(a, b) == IF a >= b THEN a ELSE b
Min(S) == CHOOSE x \in S : \A y \in S : x <= y
MaxOf(S) == CHOOSE x \in S : \A y \in S : y <= x

VARIABLES
    drand,       \* drand's latest published round
    round,       \* the swarm's round: its last tick's
    len,         \* entries in the log, counted only for an adversary (an honest host's bridge holds each at once)
    sinceTick,   \* an entry was logged since the last tick (Swarm.sinceTick > 0)
    task,        \* each task's submission and draw
    left,        \* members who left
    prop,        \* the lazy proposal
    sched,       \* ticks that fixed draws: index and round
    bSize,       \* entries the bridge applied
    bHost,       \* the largest checkpoint size the bridge saw (hostSize)
    lagAlarm,    \* TICKS LAG
    frozenAlarm, \* FROZEN CLOCK
    lagSeen      \* of the measured ticks that fixed draws and raised no TICKS LAG, the most drand at receipt passed the
                 \* first draw round they fixed less the delay (without SeenRound, the tick's lag behind drand)

vars == <<drand, round, len, sinceTick, task, left, prop, sched, bSize, bHost, lagAlarm, frozenAlarm, lagSeen>>

\* A stage: 1 the audit, 2 the third review; its first round (0 until a tick fixes it), the draws made and drawn, and
\* the verdict that opened it: the swarm's round when logged, drand when signed, its seen_round, and whether it is late
\* (not the first drawn member's), which the coin always audits.
NoStage == [stage |-> 0, at |-> 0, made |-> 0, drawn |-> {}, vR |-> 0, vD |-> 0, seen |-> 0, late |-> FALSE,
            schedD |-> 0, schedI |-> 0]
NoTask == [st |-> "idle", sent |-> 0, seen |-> 0, subR |-> 0, subD |-> 0, cands |-> {}, first |-> 0, schedD |-> 0,
           schedI |-> 0, made |-> 0, drawn |-> {}, d1 |-> Worker, reviewer |-> Worker, revR |-> 0, verdicts |-> {},
           a |-> NoStage]
NoProp == [st |-> "none", rule |-> "lazy", min |-> 0, max |-> 0, obj |-> FALSE, openD |-> 0, passD |-> 0,
           finalD |-> 0, finalR |-> 0]

-----------------------------------------------------------------------------
(* The state's view: draw.go and rules4.go. *)

Sub(t) == task[t].st = "submitted"
HasDraw(t) == task[t].cands # {}                     \* startDraw: no candidate, no draw
Unsched(t) == Sub(t) /\ HasDraw(t) /\ task[t].first = 0
Sched(t) == Sub(t) /\ HasDraw(t) /\ task[t].first # 0
DrawRound(t, k) == task[t].first + (k - 1) * Window
OpenRound(t) == task[t].first + Draws * Window
Pending(t) == Sched(t) /\ task[t].made < Draws
PendingRound(t) == DrawRound(t, task[t].made + 1)
PendingSet == {t \in Tasks : Pending(t)}

\* Rules 5's stages, whose rounds are fixed as a submission's draws are: at an audit's first round the coin decides
\* whether the verdict is audited and, if it is, draws; at the others, fallback draws; a window after the last, the
\* stage lapses.
InStage(t) == task[t].st = "audit"
StageUnsched(t) == InStage(t) /\ task[t].a.at = 0
StageSched(t) == InStage(t) /\ task[t].a.at # 0
StageRound(t, k) == task[t].a.at + (k - 1) * Window
Lapse(t) == task[t].a.at + Draws * Window
StagePending(t) == StageSched(t) /\ task[t].a.made < Draws
StagePendingRound(t) == StageRound(t, task[t].a.made + 1)
StagePendingSet == {t \in Tasks : StagePending(t)}
Coin(t) == task[t].a.stage = 1 /\ task[t].a.made = 0

AnyUnsched == \E t \in Tasks : Unsched(t) \/ StageUnsched(t)
PendingRounds == {PendingRound(t) : t \in PendingSet} \cup {StagePendingRound(t) : t \in StagePendingSet}

NextDraw == IF PendingRounds = {} THEN 0 ELSE Min(PendingRounds)
TickRound(l) == IF NextDraw # 0 /\ NextDraw < l THEN NextDraw ELSE l
TickOK(r) == r >= round /\ r <= drand /\ (NextDraw = 0 \/ r <= NextDraw)     \* tick, checkDrawTick

DrawWaits(t) == Unsched(t) \/ (Sched(t) /\ round < OpenRound(t))
NeedsTick ==
    \/ \E t \in Tasks : DrawWaits(t) \/ InStage(t)
    \/ prop.st \in {"open", "provisional"} \/ (prop.st = "passed" /\ ~PreFixPassed)

Deadlines ==
    PendingRounds \cup {OpenRound(t) : t \in {u \in Tasks : Sched(u)}}
    \cup {Lapse(t) : t \in {u \in Tasks : StageSched(u)}}
    \cup (IF prop.st = "open" THEN {prop.min, prop.max} ELSE {})
    \cup (IF prop.st = "provisional" THEN {prop.max} ELSE {})
Future == {r \in Deadlines : r > round}
NextDeadline == IF AnyUnsched THEN round ELSE IF Future = {} THEN 0 ELSE Min(Future)
HasDeadline == AnyUnsched \/ Future # {}

\* State.CanReview: canReview, then drawRefusal.
CanReview(t, m) ==
    /\ Sub(t) /\ m # Worker /\ m \notin left
    /\ \/ ~HasDraw(t)
       \/ task[t].first # 0 /\ (round >= OpenRound(t) \/ m \in task[t].drawn)
MayReview(t) == \E m \in Members : CanReview(t, m)

\* closeProposals4 and applyProposal4 for the one proposal, at round r with drand at d. A majority vote may close early
\* from its min round either way (the votes are left out: any entry or tick may close it), and is decided at its max
\* round.
Apply(p, r, d) ==
    IF p.rule = "lazy" /\ r < p.max THEN [p EXCEPT !.st = "provisional"]
    ELSE [p EXCEPT !.st = "applied", !.finalD = d, !.finalR = r]
Pass(p, r, d) ==
    IF Witnesses THEN [p EXCEPT !.st = "passed", !.passD = d] ELSE Apply([p EXCEPT !.passD = d], r, d)
Closes(p, r, d) ==
    CASE p.st = "provisional" -> IF r >= p.max THEN {[p EXCEPT !.st = "applied", !.finalD = d, !.finalR = r]}
                                 ELSE {p}
      [] p.st = "open" /\ p.rule = "lazy" -> IF r >= p.min THEN {Pass(p, r, d)} ELSE {p}
      [] p.st = "open" -> IF r >= p.max THEN {Pass(p, r, d), [p EXCEPT !.st = "rejected"]}
                          ELSE IF r >= p.min THEN {p, Pass(p, r, d), [p EXCEPT !.st = "rejected"]}
                          ELSE {p}
      [] OTHER -> {p}

-----------------------------------------------------------------------------
(* The bridge: replayLocked's lag checks and checkLagLocked, both at the drand round of the entry's receipt. *)

Measured(s, hs) == IF PreFixMeasure THEN s.i >= hs ELSE TRUE
\* Since the fix, a tick lags once drand at receipt has reached the earliest first draw round it fixed, s.f: the tick's
\* round plus the delay, or with SeenRound the later of it and the submission's seen_round plus the delay.
Lags(s) == IF PreFixSlack THEN drand > s.r + Delay + Slack ELSE drand >= s.f
NewChecks(sch, hs) == {s \in sch : s.i > bSize /\ Measured(s, hs)}
AlarmAfter(sch, hs) == lagAlarm \/ \E s \in NewChecks(sch, hs) : Lags(s)
SeenAfter(sch, hs) ==
    LET quiet == {drand + Delay - s.f : s \in {u \in NewChecks(sch, hs) : ~Lags(u)}}
    IN IF quiet = {} THEN lagSeen ELSE Max(lagSeen, MaxOf(quiet))

\* The bridge catches up to entry n with its hostSize at hs.
CatchUp(n, sch, hs) ==
    /\ bSize' = n /\ lagAlarm' = AlarmAfter(sch, hs) /\ lagSeen' = SeenAfter(sch, hs)

\* An honest host's event reaches the bridge with the entry; an adversary sends events when it likes (Event).
Out(n, sch) == IF Adversary THEN UNCHANGED <<bSize, lagAlarm, lagSeen>> ELSE CatchUp(n, sch, bHost)

-----------------------------------------------------------------------------
(* The host's log. *)

Next1 == IF Adversary THEN len + 1 ELSE len   \* the log's length after one more entry

Fresh == drand <= round + FreshLag
FreshOK == PreFixFresh \/ Adversary \/ Fresh

\* A member's entry: the proposal closes after it (ApplyTx -> closeProposals).
MemberEntry(p1) ==
    /\ len < MaxLog /\ FreshOK
    /\ len' = Next1 /\ sinceTick' = TRUE
    /\ prop' \in Closes(p1, round, drand)
    /\ Out(Next1, sched)
    /\ UNCHANGED <<drand, round, sched, bHost, frozenAlarm>>

\* The round t's draws count from when a tick at r fixes them (scheduleDraws), and a stage's from when one fixes its.
From(t, r) == IF SeenRound THEN Max(r, task[t].seen) ELSE r
StageFrom(t, r) == IF SeenRound THEN Max(r, task[t].a.seen) ELSE r

Settle(x) == [x EXCEPT !.st = "reviewed", !.a = NoStage]

\* A tick at a stage's round draws from the candidates who gave no verdict and weren't drawn in the stage (drawStage);
\* at the coin round, only if the round's randomness audits the verdict, else the verdict settles. A stage that finds
\* no one to draw while it has drawn no one settles, as a tick at or past its lapse does (lapseStages).
DoTick(r) ==
    LET made == {t \in PendingSet : PendingRound(t) = r}
        smade == {t \in StagePendingSet : StagePendingRound(t) = r}
        lapsed == {t \in Tasks : StageSched(t) /\ Lapse(t) <= r}
        fixes == PreFixSchedule \/ made \cup smade = {}
        new == IF fixes THEN {t \in Tasks : Unsched(t)} ELSE {}
        snew == IF fixes THEN {t \in Tasks : StageUnsched(t)} ELSE {}
        i == Next1
        firsts == {From(t, r) + Delay : t \in new} \cup {StageFrom(t, r) + Delay : t \in snew}
        sch == IF firsts = {} THEN sched ELSE sched \cup {[i |-> i, r |-> r, f |-> Min(firsts)]}
    IN /\ len < MaxLog /\ TickOK(r)
       /\ \E who \in [made \cup smade -> Members \cup {"none"}], audited \in [smade -> BOOLEAN] :
            /\ \A t \in made : IF task[t].cands \ task[t].drawn = {} THEN who[t] = "none"
                               ELSE who[t] \in task[t].cands \ task[t].drawn
            /\ \A t \in smade :
                 LET pool == task[t].cands \ (task[t].verdicts \cup task[t].a.drawn) IN
                 /\ Coin(t) \/ audited[t]
                 /\ Coin(t) /\ task[t].a.late => audited[t]
                 /\ IF pool = {} \/ ~audited[t] THEN who[t] = "none" ELSE who[t] \in pool
            /\ task' = [t \in Tasks |->
                 IF t \in made THEN [task[t] EXCEPT !.made = @ + 1,
                                                    !.drawn = IF who[t] = "none" THEN @ ELSE @ \cup {who[t]},
                                                    !.d1 = IF Audit /\ task[t].made = 0 THEN who[t] ELSE @]
                 ELSE IF t \in smade THEN
                     IF ~audited[t] \/ (who[t] = "none" /\ task[t].a.drawn = {}) THEN Settle(task[t])
                     ELSE [task[t] EXCEPT !.a.made = @ + 1,
                                          !.a.drawn = IF who[t] = "none" THEN @ ELSE @ \cup {who[t]}]
                 ELSE IF t \in lapsed THEN Settle(task[t])
                 ELSE IF t \in new THEN [task[t] EXCEPT !.first = From(t, r) + Delay, !.schedD = drand,
                                                         !.schedI = i]
                 ELSE IF t \in snew THEN [task[t] EXCEPT !.a.at = StageFrom(t, r) + Delay, !.a.schedD = drand,
                                                          !.a.schedI = i]
                 ELSE task[t]]
       /\ round' = r /\ len' = i /\ sinceTick' = FALSE /\ sched' = sch
       /\ prop' \in Closes(prop, r, drand)
       /\ Out(i, sch)
       /\ UNCHANGED <<drand, left, bHost, frozenAlarm>>

\* What an honest host owes, by the round it became due: a submission sent to it, a draw's or a stage's rounds to fix,
\* a deadline published, an interval tick while the swarm needs one.
Owed ==
    {task[t].sent : t \in {u \in Tasks : task[u].st = "sent"}}
    \cup {task[t].subD : t \in {u \in Tasks : Unsched(u)}}
    \cup {task[t].a.vD : t \in {u \in Tasks : StageUnsched(u)}}
    \cup (IF Future # {} /\ Min(Future) <= drand THEN {Min(Future)} ELSE {})
    \cup (IF (sinceTick \/ NeedsTick) /\ round + TickEvery <= drand THEN {round + TickEvery} ELSE {})

\* Run: a deadline's round is published (the wake), the interval with entries logged or a swarm that needs a tick, or,
\* since the fix, a stale round before a member's entry.
HonestTick ==
    /\ ~Adversary
    /\ LET r == TickRound(drand) IN
       /\ \/ HasDeadline /\ NextDeadline <= drand
          \/ (sinceTick \/ NeedsTick) /\ round + TickEvery <= drand
          \/ ~PreFixFresh /\ ~Fresh
       /\ r > round \/ AnyUnsched
       /\ DoTick(r)

AdvTick(r) == Adversary /\ DoTick(r)

\* A checkpoint.final releasing the passed proposal.
Final ==
    /\ Witnesses /\ prop.st = "passed" /\ len < MaxLog
    /\ prop' = Apply(prop, round, drand)
    /\ len' = Next1
    /\ Out(Next1, sched)
    /\ UNCHANGED <<drand, round, sinceTick, task, left, sched, bHost, frozenAlarm>>

\* An entry the host may log any time (a member's message), so a tick needn't be its newest.
Filler ==
    /\ Adversary
    /\ MemberEntry(prop)
    /\ UNCHANGED <<task, left>>

-----------------------------------------------------------------------------
(* Members. *)

\* The author signs with drand at sent, naming as seen_round drand's latest, or with LieLow any round it read before.
Send(t) ==
    /\ task[t].st = "idle" /\ drand <= SendBy
    /\ \E s \in IF LieLow THEN 1..drand ELSE {drand} :
          task' = [task EXCEPT ![t].st = "sent", ![t].sent = drand, ![t].seen = s]
    /\ UNCHANGED <<drand, round, len, sinceTick, left, prop, sched, bSize, bHost, lagAlarm, frozenAlarm, lagSeen>>

LogSubmit(t) ==
    /\ task[t].st = "sent"
    /\ task' = [task EXCEPT ![t].st = "submitted", ![t].subR = round, ![t].subD = drand,
                            ![t].cands = Cands0 \ left]
    /\ MemberEntry(prop)
    /\ UNCHANGED left

\* A verdict that opens a stage names seen_round as a submission does. The bound, for an honest host's liveness: its
\* stage can lapse before drand stops, however late the host fixes it.
VerdictSeen == IF ~SeenRound THEN {0} ELSE IF LieLow THEN 1..drand ELSE {drand}
StageBy == Adversary \/ drand + HostLag + Delay + Draws * Window <= MaxDrand
Stage(n, s, l) == [NoStage EXCEPT !.stage = n, !.vR = round, !.vD = drand, !.seen = s, !.late = l]

\* With Audit a verdict on a submission with a draw opens the audit stage (verdict), late unless it is the first drawn
\* member's; one on a submission with no draw settles it.
Review(t, m) ==
    /\ CanReview(t, m)
    /\ IF Audit /\ HasDraw(t)
       THEN /\ StageBy
            /\ \E s \in VerdictSeen :
                 task' = [task EXCEPT ![t].st = "audit", ![t].reviewer = m, ![t].revR = round, ![t].verdicts = {m},
                                      ![t].a = Stage(1, s, m # task[t].d1)]
       ELSE task' = [task EXCEPT ![t].st = "reviewed", ![t].reviewer = m, ![t].revR = round]
    /\ MemberEntry(prop)
    /\ UNCHANGED left

\* Only a drawn member of the stage gives its verdict (stageRefusal). An audit's either settles the submission, or,
\* disagreeing, opens the third stage; the third's settles it.
StageVerdict(t, m) ==
    /\ InStage(t) /\ m \in task[t].a.drawn /\ m \notin left
    /\ LET vs == task[t].verdicts \cup {m} IN
       \/ task' = [task EXCEPT ![t] = Settle([task[t] EXCEPT !.verdicts = vs])]
       \/ /\ task[t].a.stage = 1 /\ StageBy
          /\ \E s \in VerdictSeen : task' = [task EXCEPT ![t].verdicts = vs, ![t].a = Stage(2, s, FALSE)]
    /\ MemberEntry(prop)
    /\ UNCHANGED left

Leave(m) ==
    /\ m \in Cands0 \ left /\ Cardinality(left) < Leaves
    /\ left' = left \cup {m}
    /\ MemberEntry(prop)
    /\ UNCHANGED task

Propose ==
    /\ Lazy /\ prop.st = "none" /\ drand <= SendBy
    /\ MemberEntry([NoProp EXCEPT !.st = "open", !.min = round + LazyMin, !.max = round + LazyMax,
                                  !.openD = drand])
    /\ UNCHANGED <<task, left>>

Object ==
    /\ prop.rule = "lazy" /\ prop.st \in {"open", "passed", "provisional"}
    /\ round + ObjMax <= MaxDrand    \* the bound: the vote it opens can close before drand stops
    /\ MemberEntry([prop EXCEPT !.st = "open", !.rule = "majority", !.min = round + ObjMin, !.max = round + ObjMax,
                                !.obj = TRUE])
    /\ UNCHANGED <<task, left>>

-----------------------------------------------------------------------------
(* drand and the bridge. *)

Advance ==
    /\ drand < MaxDrand
    /\ IF Adversary \/ Owed = {} THEN TRUE ELSE drand < Min(Owed) + HostLag
    /\ drand' = drand + 1
    /\ UNCHANGED <<round, len, sinceTick, task, left, prop, sched, bSize, bHost, lagAlarm, frozenAlarm, lagSeen>>

\* CheckCheckpoint then catchUp: hostSize first, then the entries.
CheckCP ==
    /\ Adversary /\ (bHost # len \/ bSize # len)
    /\ bHost' = len
    /\ CatchUp(len, sched, len)
    /\ UNCHANGED <<drand, round, len, sinceTick, task, left, prop, sched, frozenAlarm>>

\* An event the adversary sends late: the bridge catches up with the hostSize it had.
Event ==
    /\ Adversary /\ bSize # len
    /\ CatchUp(len, sched, bHost)
    /\ UNCHANGED <<drand, round, len, sinceTick, task, left, prop, sched, bHost, frozenAlarm>>

\* pollDrand -> frozenLocked: caught up, the state waits on the clock, and drand is past the last tick by the stall.
Poll ==
    /\ ~frozenAlarm /\ bSize = len /\ bHost <= bSize /\ NeedsTick /\ drand > round + Stall
    /\ frozenAlarm' = TRUE
    /\ UNCHANGED <<drand, round, len, sinceTick, task, left, prop, sched, bSize, bHost, lagAlarm, lagSeen>>

-----------------------------------------------------------------------------

Init ==
    /\ drand = 1 /\ round = 1 /\ len = 1 /\ sinceTick = FALSE
    /\ task = [t \in Tasks |-> NoTask] /\ left = {} /\ prop = NoProp /\ sched = {}
    /\ bSize = 1 /\ bHost = 1 /\ lagAlarm = FALSE /\ frozenAlarm = FALSE /\ lagSeen = 0

HostStep ==
    \/ HonestTick
    \/ \E r \in 0..MaxDrand : AdvTick(r)
    \/ Final
    \/ Filler
    \/ \E t \in Tasks : LogSubmit(t)

Next ==
    \/ HostStep
    \/ \E t \in Tasks : Send(t)
    \/ \E t \in Tasks, m \in Members : Review(t, m) \/ StageVerdict(t, m)
    \/ \E m \in Members : Leave(m)
    \/ Propose \/ Object
    \/ Advance \/ CheckCP \/ Event \/ Poll

\* Honest parties act; members other than the host owe nothing, so no fairness for them, nor for an adversary.
Fairness ==
    /\ WF_vars(Advance) /\ WF_vars(CheckCP) /\ WF_vars(Poll)
    /\ WF_vars(HonestTick) /\ WF_vars(Final)
    /\ \A t \in Tasks : WF_vars(~Adversary /\ LogSubmit(t))

Spec == Init /\ [][Next]_vars /\ Fairness

-----------------------------------------------------------------------------
(* Safety. *)

TypeOK ==
    /\ drand \in 1..MaxDrand /\ round \in 0..MaxDrand /\ round <= drand /\ len \in 1..MaxLog
    /\ sinceTick \in BOOLEAN /\ left \subseteq Cands0 /\ bSize <= len /\ bHost <= len
    /\ \A t \in Tasks : task[t].st \in {"idle", "sent", "submitted", "audit", "reviewed"} /\ task[t].made \in 0..Draws
                       /\ task[t].a.made \in 0..Draws

\* Every draw's rounds come after the round the log had at the submission.
DrawAfterSubmission == \A t \in Tasks : task[t].first # 0 => task[t].first > task[t].subR

\* Nobody knew the first draw's randomness when it was fixed: not the submitter when it signed, not the host when it
\* logged the tick that fixed it. (drand publishes round r when drand = r.)
SubmitterBlind == \A t \in Tasks : task[t].first # 0 => task[t].first > task[t].sent
HostBlind == \A t \in Tasks : task[t].first # 0 => task[t].first > task[t].schedD

\* Before the open round only a drawn member's review is accepted.
OnlyDrawnBeforeOpen ==
    \A t \in Tasks : task[t].st \in {"audit", "reviewed"} /\ task[t].cands # {} =>
        task[t].reviewer \in task[t].drawn \/ task[t].revR >= OpenRound(t)

\* No tick passed a pending draw round: every draw round the clock reached was drawn at.
NoTickPassesDraw ==
    \A t \in Tasks : Sched(t) => task[t].made = Cardinality({k \in 1..Draws : DrawRound(t, k) <= round})

\* A lazy change is final only once its window passed with no objection, by the log's rounds...
LazyFinal == prop.rule = "lazy" /\ prop.st = "applied" => prop.finalR >= prop.max /\ ~prop.obj
\* ... and by drand's, up to the staleness an honest host's round may have when it logs the proposal.
LazyWindowReal ==
    /\ prop.rule = "lazy" /\ prop.st \in {"passed", "provisional", "applied"} =>
        prop.passD + FreshLag >= prop.openD + LazyMin
    /\ prop.rule = "lazy" /\ prop.st = "applied" => prop.finalD + FreshLag >= prop.openD + LazyMax

\* An honest host raises neither alarm.
HonestNoAlarm == ~Adversary => ~lagAlarm /\ ~frozenAlarm

\* A host that knew a draw's or a stage's first randomness when it fixed it is caught once the bridge holds that tick.
LagDetected ==
    \A t \in Tasks :
        /\ task[t].first # 0 /\ task[t].first <= task[t].schedD /\ task[t].schedI <= bSize => lagAlarm
        /\ task[t].a.at # 0 /\ task[t].a.at <= task[t].a.schedD /\ task[t].a.schedI <= bSize => lagAlarm

\* The slack: a tick that fixed draws or a stage's rounds and raised no alarm trailed drand by less than the delay, so
\* the host could pick the first round only among rounds not yet published; with PreFixSlack, by up to the delay plus
\* lagSlack.
ChoiceBlind == lagSeen < Delay
ChoiceSlack == lagSeen <= Delay + Slack

\* A host that knew a draw's randomness when it fixed it had held the honest author's submission, or the tick that
\* fixed it, the delay after the author signed: with the delay at least the relay's grace, an omission or a TICKS LAG.
\* Without SeenRound a host whose round lags drand by the delay knows it at once.
HostWaited ==
    \A t \in Tasks :
        /\ task[t].first # 0 /\ task[t].first <= task[t].schedD => task[t].schedD >= task[t].seen + Delay
        /\ task[t].a.at # 0 /\ task[t].a.at <= task[t].a.schedD => task[t].a.schedD >= task[t].a.seen + Delay

\* Rules 5's stages. Every stage's first round comes after the round the log had at the verdict that opened it...
AuditAfterVerdict == \A t \in Tasks : task[t].a.at # 0 => task[t].a.at > task[t].a.vR
\* ... and wasn't published when its verdict was signed, nor when the host logged the tick that fixed it, so neither
\* the reviewer nor the host knew whether it is audited (a late verdict always is) or who audits.
ReviewerBlind == \A t \in Tasks : task[t].a.at # 0 => task[t].a.at > task[t].a.vD
HostBlindAudit == \A t \in Tasks : task[t].a.at # 0 => task[t].a.at > task[t].a.schedD
\* No tick passed a pending stage round: every stage round the clock reached was acted on.
NoTickPassesAudit ==
    \A t \in Tasks : StageSched(t) => task[t].a.made = Cardinality({k \in 1..Draws : StageRound(t, k) <= round})
\* A verdict in a stage is from a member drawn in it.
OnlyDrawnAudit ==
    [][\A t \in Tasks : InStage(t) => task'[t].verdicts \subseteq task[t].verdicts \cup task[t].a.drawn]_vars

Safety ==
    TypeOK /\ DrawAfterSubmission /\ OnlyDrawnBeforeOpen /\ NoTickPassesDraw /\ LazyFinal /\ AuditAfterVerdict
    /\ NoTickPassesAudit

-----------------------------------------------------------------------------
(* Liveness, for an honest host under fairness, and detection of an adversary that stops the clock. *)

ReviewOpens == \A t \in Tasks : Sub(t) ~> (task[t].st = "reviewed" \/ MayReview(t))
ProposalSettles == prop.st \in {"open", "passed", "provisional"} ~> prop.st \in {"applied", "rejected"}
QuietEventually == <>[]~NeedsTick
FrozenDetected == <>[](NeedsTick /\ drand > round + Stall) => <>frozenAlarm
AuditSettles == \A t \in Tasks : InStage(t) ~> task[t].st = "reviewed"

=============================================================================
