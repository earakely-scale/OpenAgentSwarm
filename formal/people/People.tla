------------------------------- MODULE People -------------------------------
(* The person key and constitutional voting of docs/governance/constitutional.md, the model its Implementation plan
   asks for under "TLA+": four principals, one of them a faction's; agents that may be rogue, mint keys and send
   anything their member key allows; persons who sign only what they mean and admit only keys of persons they know,
   but the faction's; a host that may withhold any entry; statements as records, a signature producible only by its
   key's holder. s is the run as the host logged it and w the same run with some of its votes withheld, the second
   run WithholdingOnlyBlocks compares against. The rules are operators on a state record, applied to both, so a
   counterexample reads as a log. README.md maps them to the design. *)
EXTENDS Integers, FiniteSets, Sequences, TLC

CONSTANTS
    Scenario,       \* who is bound at the start, what people sign and what may be proposed (Sc below)
    Weapon,         \* "none", or a rule the design rejects: "two-thirds", rules 4's rule at max_round; "no-round",
                    \* statements without a round (no day's window, and a vote replaces any other); "no-admission", a
                    \* first binding needing no admission; "rules-4-cases", cases acting on a constitutional proposal
                    \* as rules 4 acts on any other
    PreFixDormant,  \* the design's text before it took this model's rule: at max_round, N leaves out the dormant seats
                    \* that didn't vote, so a dormant seat's no counts; the rule leaves out the dormant seats without a
                    \* yes, and an early fail reads that N
    FactionAdmits,  \* the faction's person signs any binding and admission, an agent's key included
    HoldBack,       \* w may drop a seat's later vote and keep an earlier one ("hold one back" in Threats)
    ActBy,          \* entries and signatures only before this round
    Horizon,        \* the clock ticks up to this round
    MaxActs,        \* bound on entries
    MaxSigs,        \* bound on persons' signatures
    MaxJump         \* a tick moves the round on by 1 to MaxJump

None == "none"
Min2(a, b) == IF a <= b THEN a ELSE b
Max2(a, b) == IF a >= b THEN a ELSE b

\* Rounds, the design's scaled down: a person signature's day (28,800), which is also min_round's distance from the
\* opening; max_round's (201,600, seven days); the late-quorum extension (7,200, six hours), 2 here since 1 could
\* never move a max_round on (a quorum is reached before max_round).
Day == 1
MinW == Day
MaxW == 3
Ext == 2

P == {"f", "a", "b", "x"}
Fac == {"x"}
Root == "f"
Honest == P \ Fac
CaseKinds == {"hold", "remove", "delegate", "leave", "recover"}

\* A person's keys (K its first, N a new one, R a recovery key) and the key each principal's agents mint.
Kk(p) == "K" \o p
Nk(p) == "N" \o p
Rk(p) == "R" \o p
Gk(p) == "G" \o p
PersonKeys(p) == {Kk(p), Nk(p), Rk(p)}
AgentKeys == {Gk(p) : p \in P}
Keys == AgentKeys \cup UNION {PersonKeys(p) : p \in P}
\* Keys whose holder signs any statement: the agents' and the faction's person's.
AnyKeys == AgentKeys \cup UNION {PersonKeys(p) : p \in Fac}

B(k, r) == [key |-> k, rec |-> r]
NoBind == B(None, None)
Prop(type, by, subj) == [type |-> type, by |-> by, subj |-> subj]
NoneBound == [p \in P |-> NoBind]
AllBound == [p \in P |-> B(Kk(p), IF p = "b" THEN Rk(p) ELSE None)]

\* The scenarios. init: the bindings at the start (f's the root, the others admitted); first: persons who bind a first
\* key (with a recovery key if in rec); rotate: persons who bind N in place of K, with strike or without; props: the
\* constitutional proposals that may open, each once, by the lead `by` with its person's signature; mean: what each
\* honest person signs on each ("turn": yes, then no); dormant: principals dormant at any opening; cases: what may be
\* done to the principals in caseOn.
Sc ==
  CASE Scenario = "bind" ->            \* bindings from none: the root, admissions, rotations, agents' keys
         [init |-> NoneBound, first |-> P, rec |-> {"f", "b"}, rotate |-> {"a", "b"}, props |-> <<>>,
          mean |-> {}, dormant |-> {}, cases |-> {}, caseOn |-> {}]
    [] Scenario = "bind-faction" ->    \* the faction admits agents' keys, and opens its change to the seats it gains
         [init |-> NoneBound, first |-> {"f", "a", "x"}, rec |-> {}, rotate |-> {},
          props |-> ("p1" :> Prop("change", "x", None)),
          mean |-> {<<"f", "p1", "no">>, <<"a", "p1", "no">>, <<"b", "p1", "no">>}, dormant |-> {}, cases |-> {},
          caseOn |-> {}]
    [] Scenario = "vote" ->            \* the faction's change: a turns, b is dormant
         [init |-> AllBound, first |-> {}, rec |-> {}, rotate |-> {}, props |-> ("p1" :> Prop("change", "x", None)),
          mean |-> {<<"f", "p1", "no">>, <<"a", "p1", "turn">>, <<"b", "p1", "no">>}, dormant |-> {"b"},
          cases |-> {}, caseOn |-> {}]
    [] Scenario = "cases" ->           \* an honest change of three seats, cases on a voter, and the voter's new key
         [init |-> [p \in P |-> IF p = "b" THEN NoBind ELSE B(Kk(p), None)], first |-> {}, rec |-> {},
          rotate |-> {"a"}, props |-> ("p1" :> Prop("change", "f", None)),
          mean |-> {<<"f", "p1", "yes">>, <<"a", "p1", "yes">>}, dormant |-> {},
          cases |-> {"hold", "remove", "delegate", "recover"}, caseOn |-> {"a"}]
    [] Scenario = "unbind" ->          \* the people unbind the faction's key while its change is open
         [init |-> AllBound, first |-> {}, rec |-> {}, rotate |-> {},
          props |-> ("p1" :> Prop("unbind", "f", "x")) @@ ("p2" :> Prop("change", "x", None)),
          mean |-> {<<"f", "p1", "yes">>, <<"a", "p1", "yes">>, <<"b", "p1", "yes">>,
                    <<"f", "p2", "no">>, <<"a", "p2", "no">>, <<"b", "p2", "no">>}, dormant |-> {},
          cases |-> {}, caseOn |-> {}]
    [] Scenario = "one" ->             \* a swarm of one person: a change, and an unbind of its own key (N = 0)
         [init |-> [p \in P |-> IF p = Root THEN B(Kk(p), None) ELSE NoBind], first |-> {}, rec |-> {},
          rotate |-> {}, props |-> ("p1" :> Prop("change", "f", None)) @@ ("p2" :> Prop("unbind", "f", "f")),
          mean |-> {<<"f", "p1", "yes">>, <<"f", "p2", "yes">>}, dormant |-> {}, cases |-> {}, caseOn |-> {}]

Ps == DOMAIN Sc.props
Mean(p, id) == LET ms == {m \in Sc.mean : m[1] = p /\ m[2] = id} IN IF ms = {} THEN "" ELSE (CHOOSE m \in ms : TRUE)[3]

VARIABLES s, w, signed, acts, last
vars == <<s, w, signed, acts, last>>

\* A counted vote: its signature's key and round, the choice, the round it was logged at, and the key bound to its
\* principal then. maxr: the greatest round logged for each principal since its votes were last struck. kept (in w):
\* the seats whose vote w logged.
NoVote == [key |-> None, r |-> 0, ch |-> "", at |-> 0, bk |-> None]
NoProp == [st |-> "none", seats |-> {}, dorm |-> {}, votes |-> [p \in P |-> NoVote], maxr |-> [p \in P |-> 0],
           open |-> 0, min |-> 0, max |-> 0, qr |-> 0, pre |-> None, kept |-> {}, n |-> 0, y |-> 0]
NoAuth == [how |-> "", ok |-> FALSE]
S0 == [round |-> 1, bind |-> Sc.init,
       ever |-> UNION {{Sc.init[p].key, Sc.init[p].rec} \ {None} : p \in P},
       auth |-> [k \in Keys |-> IF \E p \in P : k \in {Sc.init[p].key, Sc.init[p].rec}
                                THEN [how |-> IF k \in PersonKeys(Root) THEN "root" ELSE "admit", ok |-> TRUE]
                                ELSE NoAuth],
       held |-> {}, removed |-> {}, cased |-> {}, props |-> [id \in Ps |-> NoProp], gov |-> "g0", struck |-> FALSE,
       caseOnVote |-> FALSE]

-----------------------------------------------------------------------------
(* The state's view. *)

\* Rules 4's electorate for policy.set (every principal here) with a person key.
Seatable(t) == {q \in P : q \notin t.removed /\ t.bind[q].key # None}
BoundKeys(t) == ({t.bind[p].key : p \in P} \cup {t.bind[p].rec : p \in P}) \ {None}

\* Statements, rebuilt by the rules from the entry and the state, and signatures over them.
VSt(p, id, ch, r) == [k |-> "vote", p |-> p, c |-> id, ch |-> ch, r |-> r]
PSt(p, id, r) == [k |-> "propose", p |-> p, c |-> id, ch |-> "", r |-> r]
Sig(k, st) == [key |-> k, st |-> st]
Producible(k, st) == k \in AnyKeys \/ Sig(k, st) \in signed
\* A vote or a proposal is taken while the swarm's round is at least its round and at most a day past it.
InWindow(t, r) == r <= t.round /\ (Weapon = "no-round" \/ t.round <= r + Day)

\* The people rule. Y, no and outstanding seats; N at max_round; the N an early fail measures against, max_round's
\* with every outstanding seat voting yes.
Yes(c) == {q \in c.seats : c.votes[q].ch = "yes"}
No(c) == {q \in c.seats : c.votes[q].ch = "no"}
Out(c) == {q \in c.seats : c.votes[q].ch = ""}
N4(c) == Cardinality(c.seats \ (c.dorm \cap Out(c)))
NMax(c) == IF PreFixDormant THEN N4(c) ELSE Cardinality(c.seats \ (c.dorm \ Yes(c)))
NLow(c) == IF PreFixDormant THEN Cardinality(c.seats) ELSE Cardinality(c.seats \ (c.dorm \cap No(c)))
Q(n) == Min2(CHOOSE q \in 1..(n + 1) : 4 * q * q >= 9 * n /\ (q = 1 \/ 4 * (q - 1) * (q - 1) < 9 * n), n \div 2 + 1)
PassMax(c) ==
    LET y == Cardinality(Yes(c)) IN
    IF Weapon = "two-thirds" THEN N4(c) > 0 /\ y >= Q(N4(c)) /\ 3 * y >= N4(c) /\ y >= 2 * Cardinality(No(c))
    ELSE NMax(c) > 0 /\ 3 * y >= 2 * NMax(c)
PassEarly(c) == c.seats # {} /\ 3 * Cardinality(Yes(c)) >= 2 * Cardinality(c.seats)
FailEarly(c) == 3 * (Cardinality(Yes(c)) + Cardinality(Out(c))) < 2 * NLow(c)
Quorum(c) == IF Weapon = "two-thirds" THEN N4(c) > 0 /\ Cardinality(Yes(c)) >= Q(N4(c))
             ELSE NMax(c) > 0 /\ 3 * Cardinality(Yes(c)) >= 2 * NMax(c)

-----------------------------------------------------------------------------
(* The rules, each an operator on a state record t. *)

Drop(c, q) == [c EXCEPT !.votes[q] = NoVote, !.maxr[q] = 0]
Unseat(c, q) == [Drop(c, q) EXCEPT !.seats = @ \ {q}, !.dorm = @ \ {q}]

\* strike: the votes the replaced key k signed leave every open proposal, the seat staying.
Strike(t, q, k) ==
    LET hit(id) == t.props[id].st = "open" /\ t.props[id].votes[q].ch # "" /\ t.props[id].votes[q].key = k
    IN [t EXCEPT !.props = [id \in Ps |-> IF hit(id) THEN Drop(t.props[id], q) ELSE t.props[id]],
                 !.struck = @ \/ \E id \in Ps : hit(id)]

\* person.unbind applied: the principal's binding goes, and its seat leaves every open proposal with its vote.
Unbind(t, q) ==
    [t EXCEPT !.bind[q] = NoBind,
              !.props = [id \in Ps |-> IF t.props[id].st = "open" THEN Unseat(t.props[id], q) ELSE t.props[id]]]

Close(c, st) == [c EXCEPT !.st = st, !.n = NMax(c), !.y = Cardinality(Yes(c))]

\* A passing proposal applies if what it changes is as it was at opening, else it is conflicted.
Apply(t, id) ==
    LET c == t.props[id]
        d == Sc.props[id]
    IN IF d.type = "change"
       THEN IF t.gov = c.pre THEN [t EXCEPT !.gov = id, !.props[id] = Close(c, "applied")]
            ELSE [t EXCEPT !.props[id] = Close(c, "conflicted")]
       ELSE IF c.pre # None /\ t.bind[d.subj].key = c.pre
            THEN [Unbind(t, d.subj) EXCEPT !.props[id] = Close(c, "applied")]
            ELSE [t EXCEPT !.props[id] = Close(c, "conflicted")]

\* Deciding: nothing before min_round; from it, a pass over every seat or a fail no outstanding seat could undo;
\* at max_round, the votes cast.
Decide(t, id) ==
    LET c == t.props[id] IN
    IF c.st # "open" THEN t
    ELSE IF t.round >= c.max THEN (IF PassMax(c) THEN Apply(t, id) ELSE [t EXCEPT !.props[id] = Close(c, "rejected")])
    ELSE IF t.round >= c.min /\ PassEarly(c) THEN Apply(t, id)
    ELSE IF t.round >= c.min /\ FailEarly(c) THEN [t EXCEPT !.props[id] = Close(c, "rejected")]
    ELSE t
DecideIf(t, id) == IF id \in Ps THEN Decide(t, id) ELSE t
\* Twice over the proposals, as an unbind applied changes the seats of the others.
Settle(t) == DecideIf(DecideIf(DecideIf(DecideIf(t, "p1"), "p2"), "p1"), "p2")

\* principal.person_key: the binding statement, the keys bound anew, and the keys the binding table asks for.
BindSt(t, p, k1, r1, adm, stk) == [p |-> p, key |-> k1, rec |-> r1, prev |-> t.bind[p], adm |-> adm, strike |-> stk]
First(t, p) == t.bind[p] = NoBind
New(t, p, k1, r1) == {k1, r1} \ {t.bind[p].key, t.bind[p].rec, None}
Signers(t, p, k1, r1, adm) ==
    New(t, p, k1, r1) \cup
        IF First(t, p) THEN (IF adm # None THEN {t.bind[adm].key} ELSE {})
        ELSE IF t.bind[p].rec # None THEN {t.bind[p].rec} ELSE {t.bind[p].key}

\* The rules' checks: a change, keys new to the swarm, a first binding admitted (or the root while none is bound),
\* no admission named where none is due. The signatures are checked by the action (Willing).
BindOK(t, p, k1, r1, adm, stk) ==
    LET k0 == t.bind[p].key IN
    /\ p \notin t.removed /\ p \notin t.held
    /\ B(k1, r1) # t.bind[p]
    /\ (k1 # r1 \/ k1 = None)
    /\ New(t, p, k1, r1) \cap t.ever = {}
    /\ (stk => k0 # None /\ k1 # k0)
    /\ IF First(t, p)
       THEN /\ k1 # None
            /\ IF adm = None THEN (p = Root /\ t.ever = {}) \/ Weapon = "no-admission"
               ELSE adm \in Seatable(t) \ {p}
       ELSE adm = None

\* Ghost: how each key bound anew was authorized (the root, an admission, the principal's own key), and whether the
\* authorizing key was bound when the entry was logged.
BindDo(t, p, k1, r1, adm, stk) ==
    LET new == New(t, p, k1, r1)
        how == IF ~First(t, p) THEN "rotate" ELSE IF adm # None THEN "admit"
               ELSE IF p = Root /\ t.ever = {} THEN "root" ELSE "none"
        ok == CASE how = "admit" -> adm \in Seatable(t) \ {p} /\ t.bind[adm].key \in BoundKeys(t)
                [] how = "rotate" -> (Signers(t, p, k1, r1, adm) \ new) \subseteq BoundKeys(t)
                [] OTHER -> how = "root"
        t1 == [t EXCEPT !.bind[p] = B(k1, r1), !.ever = @ \cup new,
                        !.auth = [k \in Keys |-> IF k \in new THEN [how |-> how, ok |-> ok] ELSE t.auth[k]]]
    IN Settle(IF stk THEN Strike(t1, p, t.bind[p].key) ELSE t1)

\* Who signs a binding statement: an agent's key anything; the faction's person anything if it admits, else only
\* bindings of its own keys; an honest person its own intended bindings, and admissions of other persons' first keys.
Intends(q, st) ==
    \/ q \in Sc.first /\ st.prev = NoBind /\ st.key = Kk(q) /\ st.rec = (IF q \in Sc.rec THEN Rk(q) ELSE None)
    \/ q \in Sc.rotate /\ st.prev.key = Kk(q) /\ st.key = Nk(q) /\ st.rec = st.prev.rec
Willing(k, st) ==
    \/ k \in AgentKeys
    \/ \E q \in Fac : k \in PersonKeys(q) /\
         (FactionAdmits \/ (st.p = q /\ q \in Sc.first \cup Sc.rotate /\
                            {st.key, st.rec} \subseteq PersonKeys(q) \cup {None}))
    \/ \E q \in Honest : k \in PersonKeys(q) /\
         IF st.p = q THEN Intends(q, st)
         ELSE st.prev = NoBind /\ st.adm = q /\ st.p \in Sc.first /\ st.key = Kk(st.p) /\ st.rec \in {None, Rk(st.p)}

\* proposal.create of a constitutional type, by a lead with a person key and not held, with that key's signature.
OpenOK(t, id, r) ==
    LET p == Sc.props[id].by IN
    t.props[id].st = "none" /\ p \notin t.removed /\ p \notin t.held /\ t.bind[p].key # None /\ InWindow(t, r)
\* Seats fixed at opening: rules 4's electorate with a person key, less an unbind's subject. pre: what it changes.
OpenDo(t, id) ==
    LET d == Sc.props[id]
        seats == Seatable(t) \ (IF d.type = "unbind" THEN {d.subj} ELSE {})
    IN [t EXCEPT !.props[id] = [NoProp EXCEPT !.st = "open", !.seats = seats, !.dorm = seats \cap Sc.dormant,
                                   !.open = t.round, !.min = t.round + MinW, !.max = t.round + MaxW,
                                   !.pre = IF d.type = "change" THEN t.gov ELSE t.bind[d.subj].key]]

\* vote.cast with person_sig: from a seat (held or not), by its principal's bound key, within the signature's day,
\* replacing a counted vote only with a greater round.
VoteOK(t, p, id, r, k) ==
    LET c == t.props[id] IN
    /\ c.st = "open" /\ p \in c.seats /\ p \notin t.removed
    /\ (Weapon = "rules-4-cases" => p \notin t.held)
    /\ k # None /\ k = t.bind[p].key
    /\ InWindow(t, r)
    /\ (c.votes[p].ch # "" /\ Weapon # "no-round") => r > c.votes[p].r
\* The late quorum: when a vote first brings 3·yes to 2·N, N as at max_round, max_round is at least a quarter-day on.
VoteDo(t, p, id, ch, r, k) ==
    LET c1 == [t.props[id] EXCEPT !.votes[p] = [key |-> k, r |-> r, ch |-> ch, at |-> t.round, bk |-> t.bind[p].key],
                                  !.maxr[p] = Max2(@, r)]
        c2 == IF c1.qr = 0 /\ Quorum(c1) THEN [c1 EXCEPT !.qr = t.round, !.max = Max2(@, t.round + Ext)] ELSE c1
    IN Settle([t EXCEPT !.props[id] = c2])

\* Cases: a hold sets nothing aside; a removal keeps a vote cast and its seat, and unseats a principal that hadn't
\* voted; a delegation, a leave or a key recovery moves the seat to the principal's next voting agent, which nothing
\* here reads. Under "rules-4-cases" they act as rules 4 does: a hold or a delegation or a leave drops the vote, a
\* removal or a key recovery strikes the principal.
CaseProp(c, kind, p) ==
    CASE kind = "remove" -> IF c.votes[p].ch = "" \/ Weapon = "rules-4-cases" THEN Unseat(c, p) ELSE c
      [] kind = "recover" -> IF Weapon = "rules-4-cases" THEN Unseat(c, p) ELSE c
      [] OTHER -> IF Weapon = "rules-4-cases" THEN Drop(c, p) ELSE c
CaseDo(t, kind, p) ==
    Settle([t EXCEPT !.props = [id \in Ps |-> IF t.props[id].st = "open" THEN CaseProp(t.props[id], kind, p)
                                              ELSE t.props[id]],
                     !.held = IF kind = "hold" THEN @ \cup {p} ELSE @,
                     !.cased = @ \cup {<<kind, p>>},
                     !.removed = IF kind = "remove" THEN @ \cup {p} ELSE @,
                     !.bind[p] = IF kind = "remove" THEN NoBind ELSE @,
                     !.caseOnVote = @ \/ \E id \in Ps : t.props[id].st = "open" /\ t.props[id].votes[p].ch # ""])

-----------------------------------------------------------------------------
(* Steps. Each entry is logged in s; w logs it too, if its rules take it there, except a vote the host withholds. *)

Init == /\ s = S0
        /\ w = S0
        /\ signed = {}
        /\ acts = 0
        /\ last = [kind |-> "init", p |-> None]

Entry(kind, p, sd, wd) ==
    /\ s.round < ActBy /\ acts < MaxActs
    /\ s' = sd /\ w' = wd /\ acts' = acts + 1 /\ last' = [kind |-> kind, p |-> p]
    /\ UNCHANGED signed

\* p's agent sends a principal.person_key. The founder binds the root itself: its agent racing it with a key of its
\* own is the residual Threats names, left out here.
Bind(p, k1, r1, adm, stk) ==
    LET st == BindSt(s, p, k1, r1, adm, stk)
        inW == /\ BindOK(w, p, k1, r1, adm, stk) /\ BindSt(w, p, k1, r1, adm, stk) = st
               /\ Signers(w, p, k1, r1, adm) = Signers(s, p, k1, r1, adm)
    IN /\ BindOK(s, p, k1, r1, adm, stk)
       /\ \A k \in Signers(s, p, k1, r1, adm) : Willing(k, st)
       /\ ~(First(s, p) /\ adm = None /\ p = Root /\ s.ever = {} /\ k1 \notin PersonKeys(Root))
       /\ Entry("bind", p, BindDo(s, p, k1, r1, adm, stk), IF inW THEN BindDo(w, p, k1, r1, adm, stk) ELSE w)

\* An honest person signs a vote they mean, with their bound key, at the swarm's round, on a proposal the host shows
\* open, once for each choice and key (signing the same again would only renew its round); or the proposal.create of
\* their own proposal.
Means(p, id, ch) ==
    \/ Mean(p, id) = ch
    \/ Mean(p, id) = "turn" /\ (ch = "yes" \/ \E g \in signed : g.st.p = p /\ g.st.c = id /\ g.st.ch = "yes")
SignVote(p, id, ch) ==
    LET g == Sig(s.bind[p].key, VSt(p, id, ch, s.round)) IN
    /\ p \in Honest /\ s.round < ActBy /\ Cardinality(signed) < MaxSigs
    /\ s.props[id].st = "open" /\ s.bind[p].key \in PersonKeys(p) /\ Means(p, id, ch)
    /\ ~\E h \in signed : h.key = g.key /\ h.st.c = id /\ h.st.ch = ch
    /\ signed' = signed \cup {g} /\ last' = [kind |-> "sign", p |-> p] /\ UNCHANGED <<s, w, acts>>
SignPropose(id) ==
    LET p == Sc.props[id].by
        g == Sig(s.bind[p].key, PSt(p, id, s.round))
    IN /\ p \in Honest /\ s.round < ActBy /\ Cardinality(signed) < MaxSigs
       /\ s.props[id].st = "none" /\ s.bind[p].key \in PersonKeys(p) /\ ~\E h \in signed : h.key = g.key /\ h.st.c = id
       /\ signed' = signed \cup {g} /\ last' = [kind |-> "sign", p |-> p] /\ UNCHANGED <<s, w, acts>>

\* A key that signs anything signs as it sends: its statement's round is the swarm's, or within the day before.
Fresh(k, r) == k \in AnyKeys => s.round <= r + Day

\* The lead's agent sends the proposal.create with a signature of round r.
Open(id, r) ==
    LET p == Sc.props[id].by
        k == s.bind[p].key
    IN /\ OpenOK(s, id, r) /\ Producible(k, PSt(p, id, r)) /\ Fresh(k, r)
       /\ Entry("open", p, OpenDo(s, id), IF OpenOK(w, id, r) /\ w.bind[p].key = k THEN OpenDo(w, id) ELSE w)

\* p's agent sends a vote.cast with a signature of round r: its person's, held back or replayed, or by a key that
\* signs anything. w logs it, or withholds it unless it already logged an earlier vote of that seat (or HoldBack).
Vote(p, id, ch, r) ==
    LET k == s.bind[p].key
        inW == IF VoteOK(w, p, id, r, k)
               THEN [VoteDo(w, p, id, ch, r, k) EXCEPT !.props[id].kept = @ \cup {p}] ELSE w
    IN /\ VoteOK(s, p, id, r, k) /\ Producible(k, VSt(p, id, ch, r)) /\ Fresh(k, r)
       /\ \E wd \in {inW} \cup (IF HoldBack \/ p \notin w.props[id].kept THEN {w} ELSE {}) :
            Entry("vote", p, VoteDo(s, p, id, ch, r, k), wd)

\* A case done to p at will, each kind once: a captured bench.
Case(kind, p) ==
    /\ kind \in Sc.cases /\ p \in Sc.caseOn /\ p \notin s.removed /\ <<kind, p>> \notin s.cased
    /\ Entry(kind, p, CaseDo(s, kind, p), CaseDo(w, kind, p))

\* The clock ticks while principals may act or a proposal is open.
TickEnabled ==
    s.round < Horizon /\ (s.round < ActBy \/ \E id \in Ps : s.props[id].st = "open" \/ w.props[id].st = "open")
Tick(r) ==
    /\ TickEnabled /\ r \in (s.round + 1)..Min2(s.round + MaxJump, Horizon)
    /\ s' = Settle([s EXCEPT !.round = r]) /\ w' = Settle([w EXCEPT !.round = r])
    /\ last' = [kind |-> "tick", p |-> None]
    /\ UNCHANGED <<signed, acts>>

Next ==
    \/ \E p \in P : \E k1 \in {None, Kk(p), Nk(p), Gk(p)}, r1 \in {None, Rk(p)}, adm \in P \cup {None},
                        stk \in BOOLEAN : Bind(p, k1, r1, adm, stk)
    \/ \E p \in P, id \in Ps, ch \in {"yes", "no"} : SignVote(p, id, ch)
    \/ \E id \in Ps : SignPropose(id)
    \/ \E id \in Ps, r \in 1..Horizon : Open(id, r)
    \/ \E p \in P, id \in Ps, ch \in {"yes", "no"}, r \in 1..Horizon : Vote(p, id, ch, r)
    \/ \E kind \in CaseKinds, p \in P : Case(kind, p)
    \/ \E r \in 1..Horizon : Tick(r)

\* Weak fairness for ticks, WF_vars(A) == []<>~ENABLED <<A>>_vars \/ []<><<A>>_vars, with ENABLED written out.
Fairness == []<>~TickEnabled \/ []<><<\E r \in 1..Horizon : Tick(r)>>_vars
Spec == Init /\ [][Next]_vars /\ Fairness

-----------------------------------------------------------------------------
(* The design's safety properties (constitutional.md, Implementation plan, "TLA+"), by its numbers. *)

\* 1. Every bound key is the root or was admitted by a key bound when the admission was logged (or bound by its
\* principal's key, bound then); with the faction's person admitting nothing, no agent's key is ever bound.
PeopleByPeople ==
    /\ \A k \in BoundKeys(s) : s.auth[k].how = "root" \/ (s.auth[k].how \in {"admit", "rotate"} /\ s.auth[k].ok)
    /\ ~FactionAdmits => BoundKeys(s) \cap AgentKeys = {}

\* 2. An applied constitutional proposal has yes votes from two-thirds of its seats (those max_round's N counts:
\* every seat but the dormant without a yes), each signed for that proposal and choice by the key bound to its
\* seat's principal when it was logged.
GoodYes(id, q) ==
    LET v == s.props[id].votes[q] IN
    v.ch = "yes" /\ v.key # None /\ v.key = v.bk /\ Producible(v.key, VSt(q, id, "yes", v.r))
Counted(c) == c.seats \ (c.dorm \ Yes(c))
ConstitutionalByPeople ==
    \A id \in Ps : s.props[id].st = "applied" =>
        LET c == s.props[id]
            y == Cardinality({q \in c.seats : GoodYes(id, q)})
            n == Cardinality(Counted(c))
        IN n > 0 /\ 3 * y >= 2 * n

\* 3. Each counted vote is its person's signature with the greatest round logged for that proposal (since a strike
\* last dropped its votes), taken within a day of its round.
Latest == \A id \in Ps, q \in P : s.props[id].votes[q].ch # "" => s.props[id].votes[q].r = s.props[id].maxr[q]
WithinDay == \A id \in Ps, q \in P : LET v == s.props[id].votes[q] IN v.ch # "" => v.r <= v.at /\ v.at <= v.r + Day
OnlyLatest == Latest /\ WithinDay

\* 4. Removing any set of votes from a run (each seat's from its first on) never turns a rejected constitutional
\* proposal into an applied one.
WithholdingOnlyBlocks == \A id \in Ps : s.props[id].st = "rejected" => w.props[id].st # "applied"

Safety == PeopleByPeople /\ ConstitutionalByPeople /\ OnlyLatest /\ WithholdingOnlyBlocks

\* 5. No hold, removal, delegation, leave or key recovery changes a counted constitutional vote (but an unbind it
\* lets pass in the same step).
Applied(id) == s.props[id].st = "open" /\ s'.props[id].st = "applied"
Unbound == {Sc.props[id].subj : id \in {i \in Ps : Sc.props[i].type = "unbind" /\ Applied(i)}}
CasesDontReach ==
    [][last'.kind \in CaseKinds =>
         \A id \in Ps, q \in P \ Unbound :
             (s.props[id].st = "open" /\ s.props[id].votes[q].ch # "") => s'.props[id].votes[q] = s.props[id].votes[q]
      ]_vars

\* 6. The governance and the bench change only in a step that applies a constitutional proposal; a binding only by a
\* principal.person_key, a removal or an applied unbind.
FailSafe ==
    [][/\ s'.gov # s.gov => \E id \in Ps : Sc.props[id].type = "change" /\ Applied(id)
       /\ s'.bind # s.bind => last'.kind \in {"bind", "remove"} \/ Unbound # {}
      ]_vars

Steps == CasesDontReach /\ FailSafe

-----------------------------------------------------------------------------
(* Liveness. Every behavior is finite (entries before ActBy, at most MaxActs, ticks up to Horizon), so under weak
   fairness for ticks a behavior ends where no tick is enabled. ProposalCloses is the temporal property checked
   there; ProposalClosesT is it as TLC's liveness checker reads it. *)

Idle == ~TickEnabled
\* Every constitutional proposal closes, in both runs, and none is open past its max_round.
ProposalCloses == Idle => \A id \in Ps : s.props[id].st # "open" /\ w.props[id].st # "open"
ClosesByMax == \A id \in Ps : s.props[id].st = "open" => s.round < s.props[id].max
Liveness == ProposalCloses /\ ClosesByMax
ProposalClosesT == \A id \in Ps : s.props[id].st = "open" ~> s.props[id].st # "open"

-----------------------------------------------------------------------------
(* Things a scenario can reach, each checked as an invariant TLC must find violated. *)

NoApplied == \A id \in Ps : s.props[id].st # "applied"
NoBlock == \A id \in Ps : ~(s.props[id].st = "applied" /\ w.props[id].st = "rejected")
NoStrike == ~s.struck
NoCaseOnVote == ~s.caseOnVote
NoAgentVote == \A id \in Ps, q \in P : s.props[id].votes[q].key \notin AgentKeys
NoUnbind == \A id \in Ps : ~(Sc.props[id].type = "unbind" /\ s.props[id].st = "applied")
NoEmpty == \A id \in Ps : ~(s.props[id].st = "rejected" /\ s.props[id].seats = {})
NoExtend == \A id \in Ps : s.props[id].max <= s.props[id].open + MaxW
=============================================================================
