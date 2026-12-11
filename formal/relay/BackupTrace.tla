--------------------------- MODULE BackupTrace ---------------------------
(***************************************************************************)
(* Backup.tla's behaviors as a replay drives the Go relay through them     *)
(* (internal/relay/backup_trace_test.go). Each state records in step the   *)
(* action that led to it, with its arguments, and in acc whether Rp would  *)
(* take a post with a proof of the log of each tenure the swarm took, as   *)
(* the replay asks the Go relay at each state. A crash between saving the  *)
(* trust and appending a notice isn't replayed: the Go relay has no way to *)
(* stop there.                                                             *)
(***************************************************************************)
EXTENDS Backup

VARIABLES step, acc

Acc == <<View(LogOf(0)).ok, Latest >= 1 /\ View(LogOf(1)).ok, Latest >= 2 /\ View(LogOf(2)).ok>>

\* A post, labelled with its notice (NoN for a plain post), the tenure of the log its proof is of (the log before the
\* one asked for, when Rp refused that and the member sent a proof under the host before), and whether it carried the
\* bootstrap.
Sent(n, j) == step' = [a |-> "Send", n |-> n, j |-> fly'[Len(fly')].p.t, boot |-> fly'[Len(fly')].boot]

TInit == Init /\ step = [a |-> "Init"] /\ acc = Acc

TNext ==
    /\ \/ \E j \in 0..2 : Plain(j) /\ Sent(NoN, j)
       \/ \E a \in {"alice", "bob"} : PostRepl1(a) /\ Sent(Notice(Repl1, a), 0)
       \/ \E a \in {"alice", "bob"} : PostRepl2(a) /\ Sent(Repl2(a), 1)
       \/ PostMove1 /\ Sent(Notice(Move1, "In"), 0)
       \/ PostRFirst /\ Sent(RFirstN, 0)
       \/ PostMove2 /\ Sent(Move2, 1)
       \/ PostExit2 /\ Sent(Exit2, 1)
       \/ PostLie /\ step' = [a |-> "Lie"]
       \/ \E i \in 1..MaxFly : Apply(i) /\ step' = [a |-> "Apply", i |-> i]
       \/ Restart /\ step' = [a |-> "Restart"]
       \/ TakeRepl /\ step' = [a |-> "Take", s |-> Repl1]
       \/ TakeCarried /\ step' = [a |-> "Take", s |-> rfirst]
       \/ InMove /\ step' = [a |-> "Take", s |-> Move1]
       \/ Take2 /\ step' = [a |-> "Take", s |-> took'[2]]
    /\ acc' = Acc'

TSpec == TInit /\ [][TNext]_<<vars, step, acc>>

\* Targets for a behavior TLC draws rarely: the replay takes the counterexample to each (trace/then.cfg) as one more
\* behavior. A Then the backup follows: a decision of the tenure after the next, made while a post's proof didn't move
\* the backup, kept once the backup follows the next.
NoThenFollowed == ~(rp.on /\ rp.dec # NoDec /\ rp.dec.from # NoO)
=============================================================================
