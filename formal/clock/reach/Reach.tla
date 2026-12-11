---- MODULE Reach ----
(* The negations of paths the rules-5 configs reach; reach/run.sh checks each is violated, so each path is reached. *)
EXTENDS ClockDraw
R_Panel == \A t \in Tasks : ~(InAudit(t) /\ Cardinality(task[t].a.drawn) >= 2)
R_PanelVerdict == \A t \in Tasks : ~(InReveal(t) /\ Cardinality(task[t].verdicts) = 3)
R_Lapse == \A t \in Tasks : ~(InReveal(t) /\ Cardinality(task[t].verdicts) = 2)
R_Fallback == \A t \in Tasks : ~(InAudit(t) /\ task[t].a.made >= 2)
R_RevSched == \A t \in Tasks : ~RevSched(t)
R_Settled == \A t \in Tasks : ~(task[t].st = "reviewed" /\ task[t].rev # {})
R_Fresh == \A t \in Tasks : task[t].wh = {}
R_Exhausted == \A t \in Tasks : ~(Exhausted(t) /\ Sub(t))
R_Disclosed == \A t \in Tasks : task[t].struck = {}
R_Partial == \A t \in Tasks : ~(task[t].st = "reviewed" /\ task[t].rev # {} /\ task[t].verdicts \ task[t].rev # {})
R_Coin == \A t \in Tasks : ~(InReveal(t) /\ Cardinality(task[t].verdicts) = 1)
R_TwoStages == ~(\A t \in Tasks : InStage(t))
R_RevealBesideDraw == ~(\E t, u \in Tasks : InReveal(t) /\ Pending(u))
R_AuditBesideDraw == ~(\E t, u \in Tasks : InAudit(t) /\ StageSched(t) /\ Pending(u))
====
