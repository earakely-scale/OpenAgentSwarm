--------------------------- MODULE RelayCertTrace ---------------------------
(***************************************************************************)
(* RelayCert.tla's behaviors as a replay drives the Go code through them   *)
(* (internal/e2e/exit_trace_test.go). Each state records in step the      *)
(* action that led to it, with its arguments. An honest bridge's notice    *)
(* names the first standby in the policy's order, as postNotice tries      *)
(* them while each answers (FirstSB); every other step is RelayCert's.     *)
(***************************************************************************)
EXTENDS RelayCert

CONSTANT FirstSB \* the first standby in the policy's order

VARIABLE step

TInit == Init /\ step = [a |-> "Init"]

TNext ==
    \/ \E m \in Members : HonestNotice(m, FirstSB) /\ step' = [a |-> "HonestNotice", m |-> m, t |-> FirstSB]
    \/ \E m \in Members, n \in Notice :
        FaultyNotice(m, n) /\ step' = [a |-> "FaultyNotice", m |-> m, t |-> n.target, root |-> n.root, leaf |-> n.leaf]
    \/ \E m \in Members : HonestSign(m) /\ step' = [a |-> "HonestSign", m |-> m]
    \/ \E m \in Members, t \in Standbys : FaultySign(m, t) /\ step' = [a |-> "FaultySign", m |-> m, t |-> t]
    \/ \E s \in Standbys : HonestServe(s) /\ step' = [a |-> "HonestServe", s |-> s]
    \/ \E s \in Standbys : FaultyServe(s) /\ step' = [a |-> "FaultyServe", s |-> s]
    \/ BridgesFollow /\ step' = [a |-> "BridgesFollow"]
    \/ RelayFollow /\ step' = [a |-> "RelayFollow"]

TSpec == TInit /\ [][TNext]_<<vars, step>>
=============================================================================
