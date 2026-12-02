--------------------------- MODULE CommitteeTrace ---------------------------
(***************************************************************************)
(* Committee.tla's behaviors as the Go code takes them, for trace          *)
(* validation (internal/e2e/committee_trace_test.go). Each state records   *)
(* in step the action that led to it, with its arguments, so a replay      *)
(* needn't infer them. The Go members act at once, so the environment's    *)
(* steps (drand's next epoch, a member's message) come only once the       *)
(* model is quiet: no step but a tick of a member that behaves (an         *)
(* honest one, or a silent or late one) and no exit is enabled.            *)
(* A tick stays optional, since a Go host ticks only with something to     *)
(* tick for. Time stops at MaxEpoch: Late stands for no epoch in           *)
(* particular, which a replay can't set drand to.                          *)
(***************************************************************************)
EXTENDS Committee

VARIABLE step

\* Every step but a tick of a member that behaves, and the members' exits: what the Go code does on its own, at once.
Busy ==
    \/ PostExit
    \/ \E m \in Msgs : Behaves(st.host) /\ Log(m)
    \/ \E h \in Members : Behaves(h) /\ (Witness(h) \/ \E x \in Epochs : EndEpoch(h, x))
    \/ \E m \in Members : Behaves(m) /\ (Claim(m) \/ \E i \in 1..Len(notices) : Import(m, i))

Quiet == ~ENABLED Busy

TInit == Init /\ step = [a |-> "Init"]

TNext ==
    \/ Advance /\ now < MaxEpoch /\ Quiet /\ step' = [a |-> "Advance"]
    \/ \E m \in Msgs : Send(m) /\ Quiet /\ step' = [a |-> "Send", m |-> m]
    \/ PostExit /\ step' = [a |-> "PostExit"]
    \/ \E m \in Msgs : Behaves(st.host) /\ Log(m) /\ step' = [a |-> "Log", m |-> m]
    \/ \E h \in Members : Behaves(h) /\ Tick(h) /\ step' = [a |-> "Tick", h |-> h]
    \/ \E h \in Members : Behaves(h) /\ Witness(h) /\ step' = [a |-> "Witness", h |-> h]
    \/ \E h \in Members, x \in Epochs : Behaves(h) /\ EndEpoch(h, x) /\ step' = [a |-> "EndEpoch", h |-> h, x |-> x]
    \/ \E m \in Members : Behaves(m) /\ Claim(m) /\ step' = [a |-> "Claim", h |-> m]
    \/ \E m \in Members, i \in 1..Len(notices) : Behaves(m) /\ Import(m, i) /\ step' = [a |-> "Import", h |-> m, i |-> i]

TSpec == TInit /\ [][TNext]_<<vars, step>>
=============================================================================
