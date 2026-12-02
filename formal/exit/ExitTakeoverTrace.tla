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
(*    the first standby in the policy's order (FirstSB), as postNotice     *)
(*    does while each answers;                                             *)
(*  - once one member found the failure, every member does: a Go member   *)
(*    finds it through the message it relayed, which every bridge reads in *)
(*    the relay and counts as waiting, so only the first Detect is the     *)
(*    replay's;                                                            *)
(*  - a member restarts only before it found the failure: a Go bridge      *)
(*    keeps the message the host didn't log across a restart (pending.json)*)
(*    and finds the failure again from it, which the model's restart, that *)
(*    loses the finding, doesn't show;                                     *)
(*  - the host fails by going down (HostFault, a host that answers while   *)
(*    faulty, needs the test bed's fault modes), and no move is voted.     *)
(***************************************************************************)
EXTENDS ExitTakeover

CONSTANT FirstSB \* the first standby in the policy's order

VARIABLE step

Found == \E n \in Members : mFind[n]

\* What the Go members' bridges, the standbys' copies and the standbys do on their own.
Auto ==
    \/ \E m \in Members :
        \/ Found /\ Detect(m)
        \/ notices = <<>> /\ PostNotice(m, FirstSB)
        \/ RecordSig(m) \/ PostSig(m) \/ FetchCarried(m) \/ RepointExit(m) \/ RepointMove(m)
    \/ \E s \in Standbys :
        \/ CopyFetch(s) \/ CopyTally(s) \/ CopyFetchCarried(s) \/ CopyRepoint(s) \/ PostMove(s) \/ Import(s)
        \/ Finish(s)

Quiet == ~ENABLED Auto

TInit == Init /\ step = [a |-> "Init"]

TNext ==
    \/ HostAppend /\ Quiet /\ step' = [a |-> "HostAppend"]
    \/ HostDown /\ Quiet /\ step' = [a |-> "HostDown"]
    \/ \E m \in Members : Fetch(m) /\ Quiet /\ step' = [a |-> "Fetch", m |-> m]
    \/ \E m \in Members : Detect(m) /\ ~Found /\ Quiet /\ step' = [a |-> "Detect", m |-> m]
    \/ \E m \in Members : Detect(m) /\ Found /\ step' = [a |-> "Found", m |-> m]
    \/ \E m \in Members : RestartMember(m) /\ ~mFind[m] /\ Quiet /\ step' = [a |-> "RestartMember", m |-> m]
    \/ \E s \in Standbys : RestartStandby(s) /\ Quiet /\ step' = [a |-> "RestartStandby", s |-> s]
    \/ \E m \in Members :
        \/ notices = <<>> /\ PostNotice(m, FirstSB) /\ step' = [a |-> "PostNotice", m |-> m, s |-> FirstSB]
        \/ RecordSig(m) /\ step' = [a |-> "RecordSig", m |-> m]
        \/ PostSig(m) /\ step' = [a |-> "PostSig", m |-> m]
        \/ FetchCarried(m) /\ step' = [a |-> "FetchCarried", m |-> m]
        \/ RepointExit(m) /\ step' = [a |-> "RepointExit", m |-> m]
        \/ RepointMove(m) /\ step' = [a |-> "RepointMove", m |-> m]
    \/ \E s \in Standbys :
        \/ CopyFetch(s) /\ step' = [a |-> "CopyFetch", s |-> s]
        \/ CopyTally(s) /\ step' = [a |-> "CopyTally", s |-> s]
        \/ CopyFetchCarried(s) /\ step' = [a |-> "CopyFetchCarried", s |-> s]
        \/ CopyRepoint(s) /\ step' = [a |-> "CopyRepoint", s |-> s]
        \/ PostMove(s) /\ step' = [a |-> "PostMove", s |-> s]
        \/ Import(s) /\ step' = [a |-> "Import", s |-> s]
        \/ Finish(s) /\ step' = [a |-> "Finish", s |-> s]

TSpec == TInit /\ [][TNext]_<<vars, step>>
=============================================================================
