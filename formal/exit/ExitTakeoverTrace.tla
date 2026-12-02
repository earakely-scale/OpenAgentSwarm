------------------------- MODULE ExitTakeoverTrace -------------------------
(***************************************************************************)
(* ExitTakeover.tla's behaviors as a replay drives the Go code through     *)
(* them (internal/e2e/exit_trace_test.go). Each state records in step the  *)
(* action that led to it, with its arguments. The Go bridges, copies and   *)
(* standbys act on their own and at once, so the replay's steps (the old   *)
(* host appending or going down, a member's replica fetching or finding    *)
(* the failure, a restart) come only once the model is quiet: no step of   *)
(* a bridge, copy or standby is enabled. Restarts then fall between a      *)
(* process's steps, not inside them. Within that:                          *)
(*  - a bridge posts a notice only when the relay holds none, and names    *)
(*    the first standby in the policy's order (SBOrder) it may, as         *)
(*    postNotice tries them;                                               *)
(*  - with CopiesHeld, the copies fetch at the replay's pace too (each     *)
(*    standby reaches the host through a withholder), and a behavior       *)
(*    starts once every copy and replica has fetched the genesis, a state  *)
(*    Init reaches by CopyFetch and Fetch steps;                           *)
(*  - once one member found the failure, every member does: a Go member   *)
(*    finds it through the message it relayed, which every bridge reads in *)
(*    the relay and counts as waiting, so only the first Detect is the     *)
(*    replay's;                                                            *)
(*  - a member restarts only before it found the failure: a Go bridge      *)
(*    keeps the message the host didn't log across a restart (pending.json)*)
(*    and finds the failure again from it, which the model's restart, that *)
(*    loses the finding, doesn't show;                                     *)
(*  - with Censor, the host may also turn faulty and keep answering        *)
(*    (HostFault), which the replay does with the test bed's fault modes   *)
(*    (go test -tags faults): it refuses every member's messages.          *)
(***************************************************************************)
EXTENDS ExitTakeover

CONSTANTS
    SBOrder,    \* the standbys in the policy's order
    CopiesHeld, \* the copies fetch at the replay's pace
    Censor      \* the host may turn faulty and keep answering

VARIABLE step

\* The policy's orders of the trace configs' standbys (a config names one: SBOrder <- OneStandby).
OneStandby == <<"s1">>
TwoStandbys == <<"s1", "s2">>

Found == \E n \in Members : mFind[n]

\* postNotice's target: the first standby in the policy's order whose cosigned checkpoint makes a notice this replica
\* takes.
NoticeTo(m, s) ==
    /\ notices = <<>> /\ PostNotice(m, s)
    /\ \A j \in 1..Len(SBOrder) : SBOrder[j] = s => \A k \in 1..(j - 1) : ~ENABLED PostNotice(m, SBOrder[k])

\* What the Go members' bridges, the standbys' copies and the standbys do on their own.
Auto ==
    \/ \E m \in Members :
        \/ Found /\ Detect(m)
        \/ \E s \in Standbys : NoticeTo(m, s)
        \/ RecordSig(m) \/ PostSig(m) \/ FetchCarried(m) \/ RepointExit(m) \/ RepointMove(m)
    \/ \E s \in Standbys :
        \/ ~CopiesHeld /\ CopyFetch(s)
        \/ CopyTally(s) \/ CopyFetchCarried(s) \/ CopyRepoint(s) \/ PostMove(s) \/ Import(s)
        \/ Finish(s)

Quiet == ~ENABLED Auto

\* Init after every copy and replica fetched the genesis (CopyFetch, Fetch), where the replay's rig starts.
TInit ==
    /\ hostMode = "ok" /\ oldLen = 1 /\ moveAt = 0 /\ moveTo = Old
    /\ notices = <<>> /\ sigs = {}
    /\ mHost = [m \in Members |-> Old] /\ mLen = [m \in Members |-> 1]
    /\ mSigned = [m \in Members |-> NoStmt]
    /\ mFind = [m \in Members |-> FALSE] /\ mCp = [m \in Members |-> TRUE]
    /\ cHost = [s \in Standbys |-> Old] /\ cLen = [s \in Standbys |-> 1]
    /\ cCert = [s \in Standbys |-> NoStmt] /\ cFinal = [s \in Standbys |-> TRUE]
    /\ sbCos = [s \in Standbys |-> 1] /\ sbBase = [s \in Standbys |-> 0]
    /\ sbPromoted = [s \in Standbys |-> FALSE] /\ inPromote = [s \in Standbys |-> FALSE]
    /\ restarts = 0
    /\ step = [a |-> "Init"]

TNext ==
    \/ HostAppend /\ Quiet /\ step' = [a |-> "HostAppend"]
    \/ \E s \in Standbys : HostMove(s) /\ Quiet /\ step' = [a |-> "HostMove", s |-> s]
    \/ \E s \in Standbys : CopiesHeld /\ CopyFetch(s) /\ Quiet /\ step' = [a |-> "CopyFetch", s |-> s]
    \/ Censor /\ HostFault /\ Quiet /\ step' = [a |-> "HostFault"]
    \/ HostDown /\ Quiet /\ step' = [a |-> "HostDown"]
    \/ \E m \in Members : Fetch(m) /\ Quiet /\ step' = [a |-> "Fetch", m |-> m]
    \/ \E m \in Members : Detect(m) /\ ~Found /\ Quiet /\ step' = [a |-> "Detect", m |-> m]
    \/ \E m \in Members : Detect(m) /\ Found /\ step' = [a |-> "Found", m |-> m]
    \/ \E m \in Members : RestartMember(m) /\ ~mFind[m] /\ Quiet /\ step' = [a |-> "RestartMember", m |-> m]
    \/ \E s \in Standbys : RestartStandby(s) /\ Quiet /\ step' = [a |-> "RestartStandby", s |-> s]
    \/ \E m \in Members :
        \/ \E s \in Standbys : NoticeTo(m, s) /\ step' = [a |-> "PostNotice", m |-> m, s |-> s]
        \/ RecordSig(m) /\ step' = [a |-> "RecordSig", m |-> m]
        \/ PostSig(m) /\ step' = [a |-> "PostSig", m |-> m]
        \/ FetchCarried(m) /\ step' = [a |-> "FetchCarried", m |-> m]
        \/ RepointExit(m) /\ step' = [a |-> "RepointExit", m |-> m]
        \/ RepointMove(m) /\ step' = [a |-> "RepointMove", m |-> m]
    \/ \E s \in Standbys :
        \/ ~CopiesHeld /\ CopyFetch(s) /\ step' = [a |-> "CopyFetch", s |-> s]
        \/ CopyTally(s) /\ step' = [a |-> "CopyTally", s |-> s]
        \/ CopyFetchCarried(s) /\ step' = [a |-> "CopyFetchCarried", s |-> s]
        \/ CopyRepoint(s) /\ step' = [a |-> "CopyRepoint", s |-> s]
        \/ PostMove(s) /\ step' = [a |-> "PostMove", s |-> s]
        \/ Import(s) /\ step' = [a |-> "Import", s |-> s]
        \/ Finish(s) /\ step' = [a |-> "Finish", s |-> s]

TSpec == TInit /\ [][TNext]_<<vars, step>>
=============================================================================
