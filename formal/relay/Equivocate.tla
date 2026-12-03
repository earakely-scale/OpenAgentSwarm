---------------------------- MODULE Equivocate ----------------------------
(***************************************************************************)
(* A relay that lies about order, at one handoff of a rules-5 committee.  *)
(* Host A froze tenure t's log for In. In posts its host.move to the      *)
(* relay; a faulty member posts an exit notice of t+1 to C ahead of it,  *)
(* from the same frozen log. Every party acts on the first notice of t+1 *)
(* it is shown: In takes t+1 over unsigned when that is its move; a      *)
(* member shown the exit finds the handoff stalled and signs it, and C   *)
(* takes over once two-thirds signed. With Lie the relay may show each   *)
(* party its own order. With Witnessed the relay's mailbox is a log      *)
(* whose checkpoints the witnesses cosign, each honest witness only a    *)
(* checkpoint that extends the last it cosigned; a party acts on a first *)
(* notice only once a checkpoint the witness quorum cosigned covers it,  *)
(* so it acts on the first entry of a witnessed history. Faulty          *)
(* witnesses cosign anything. With Outage, each honest witness may go    *)
(* down once, cosigning nothing while down; with Ends, it comes back.    *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, Sequences

CONSTANTS
    Members,    \* the exit electorate at the frozen log, one principal each
    Faulty,     \* faulty members: they post the exit ahead of In's move and sign anything
    Witnesses,  \* the witnesses of the relay's mailbox log
    FaultyW,    \* the faulty ones among them
    WQ,         \* how many cosignatures make a checkpoint witnessed
    Lie,        \* the relay may show each party its own order
    Witnessed,  \* parties act only on a first notice a witnessed checkpoint covers
    Outage,     \* each honest witness may go down once
    Ends        \* a witness that went down comes back

ASSUME Faulty \subseteq Members /\ 3 * Cardinality(Faulty) < Cardinality(Members)
ASSUME FaultyW \subseteq Witnesses /\ WQ \in 1..Cardinality(Witnesses) /\ Cardinality(FaultyW) < WQ
ASSUME {Lie, Witnessed, Outage, Ends} \subseteq BOOLEAN

Honest == Members \ Faulty
HonestW == Witnesses \ FaultyW
Copies == {"In", "C"}
Parties == Honest \cup Copies
\* In's host.move, and the faulty member's exit to C; each names the host it gives t+1 to.
Host == [move |-> "In", exit |-> "C"]
Logs == {<<>>, <<"move">>, <<"exit">>, <<"move", "exit">>, <<"exit", "move">>}

VARIABLES
    q,       \* the relay's mailbox in the order it received the notices
    last,    \* the last checkpoint each honest witness cosigned
    first,   \* the first notice each party acted on, or "none"
    sig,     \* the honest members that signed the exit
    served,  \* the committee members that took t+1 over
    fol,     \* the host each honest member follows, or "none"
    down,    \* the honest witnesses that are down
    outs     \* the honest witnesses that have gone down

vars == <<q, last, first, sig, served, fol, down, outs>>
wvars == <<down, outs>>

IsPrefix(a, b) == Len(a) <= Len(b) /\ SubSeq(b, 1, Len(a)) = a
Posted(n) == \E i \in 1..Len(q) : q[i] = n
\* A checkpoint the relay can show: of notices it holds, and, unless it lies, of its mailbox as received.
Showable(c) == (\A i \in 1..Len(c) : Posted(c[i])) /\ (Lie \/ IsPrefix(c, q))
\* An honest witness that cosigned c' cosigned every checkpoint before it on the way; a faulty one cosigns anything.
IsWitnessed(c) == Cardinality({w \in HonestW : IsPrefix(c, last[w])}) + Cardinality(FaultyW) >= WQ
Cert == 3 * (Cardinality(sig) + Cardinality(Faulty)) >= 2 * Cardinality(Members)

TypeOK ==
    /\ q \in Seq({"move", "exit"}) /\ Len(q) <= 2 /\ last \in [HonestW -> Logs]
    /\ first \in [Parties -> {"none", "move", "exit"}] /\ sig \subseteq Honest /\ served \subseteq Copies
    /\ fol \in [Honest -> {"none"} \cup Copies] /\ down \subseteq outs /\ outs \subseteq HonestW

Init ==
    /\ q = <<>> /\ last = [w \in HonestW |-> <<>>] /\ first = [x \in Parties |-> "none"]
    /\ sig = {} /\ served = {} /\ fol = [m \in Honest |-> "none"] /\ down = {} /\ outs = {}

PostMove == ~Posted("move") /\ q' = Append(q, "move") /\ UNCHANGED <<last, first, sig, served, fol, down, outs>>
PostExit == Faulty # {} /\ ~Posted("exit") /\ q' = Append(q, "exit") /\
    UNCHANGED <<last, first, sig, served, fol, down, outs>>

\* An honest witness goes down, once, and comes back.
Down(w) == Outage /\ w \notin outs /\ down' = down \cup {w} /\ outs' = outs \cup {w} /\
    UNCHANGED <<q, last, first, sig, served, fol>>
Up(w) == w \in down /\ down' = down \ {w} /\ UNCHANGED <<q, last, first, sig, served, fol, outs>>

\* An honest witness that is up cosigns a checkpoint the relay shows it that extends the last it cosigned.
Cosign(w, c) == Witnessed /\ w \notin down /\ c \in Logs /\ Showable(c) /\ IsPrefix(last[w], c) /\ c # last[w] /\
    last' = [last EXCEPT ![w] = c] /\ UNCHANGED <<q, first, sig, served, fol, down, outs>>

\* A party acts on the first notice of a checkpoint it is shown, witnessed when Witnessed.
Act(x) == first[x] = "none" /\
    \E c \in Logs : Len(c) >= 1 /\ Showable(c) /\ (Witnessed => IsWitnessed(c)) /\ first' = [first EXCEPT ![x] = c[1]]
    /\ UNCHANGED <<q, last, sig, served, fol, down, outs>>

\* A member whose first notice is the exit finds the handoff stalled and signs it.
Sign(m) == first[m] = "exit" /\ m \notin sig /\ sig' = sig \cup {m} /\
    UNCHANGED <<q, last, first, served, fol, down, outs>>

\* In takes over by its move when that is its first notice; C by the exit with its certificate.
TakeIn == first["In"] = "move" /\ "In" \notin served /\ served' = served \cup {"In"} /\
    UNCHANGED <<q, last, first, sig, fol, down, outs>>
TakeC == first["C"] = "exit" /\ Cert /\ "C" \notin served /\ served' = served \cup {"C"} /\
    UNCHANGED <<q, last, first, sig, fol, down, outs>>

\* A member follows the host its first notice names once that host serves.
Follow(m) == fol[m] = "none" /\ first[m] # "none" /\ Host[first[m]] \in served /\
    fol' = [fol EXCEPT ![m] = Host[first[m]]] /\ UNCHANGED <<q, last, first, sig, served, down, outs>>

Next ==
    \/ PostMove \/ PostExit \/ TakeIn \/ TakeC
    \/ \E w \in HonestW, c \in Logs : Cosign(w, c)
    \/ \E w \in HonestW : Down(w) \/ Up(w)
    \/ \E x \in Parties : Act(x)
    \/ \E m \in Honest : Sign(m) \/ Follow(m)

\* An honest relay has its whole mailbox witnessed: each honest witness that is up eventually cosigns it, and with
\* Ends a witness that went down comes back.
Fairness ==
    /\ WF_vars(PostMove) /\ WF_vars(TakeIn) /\ WF_vars(TakeC)
    /\ \A w \in HonestW : WF_vars(Cosign(w, q)) /\ (Ends => WF_vars(Up(w)))
    /\ \A x \in Parties : WF_vars(Act(x))
    /\ \A m \in Honest : WF_vars(Sign(m)) /\ WF_vars(Follow(m))

Spec == Init /\ [][Next]_vars /\ Fairness

\* One committee member takes t+1 over, and every member follows the same host.
OneHostPerTenure ==
    /\ Cardinality(served) <= 1
    /\ \A x, y \in Honest : fol[x] # "none" /\ fol[y] # "none" => fol[x] = fol[y]

\* With an honest relay, every member follows a host of t+1.
Settles == <>(\A m \in Honest : fol[m] # "none")
=============================================================================
