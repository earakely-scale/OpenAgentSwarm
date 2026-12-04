------------------------------ MODULE Governance ------------------------------
(* Rules 4's governance: proposals opening for their type's window, votes, early close by exact count, the late-quorum
   extension, lazy changes and objections, provisional changes and finality, preconditions and conflicts, re-confirms,
   scheduled upgrades with support, activation and the lapse, and an electorate that changes while proposals are open
   (joins, leaving, removal, key recovery, delegation, dormancy, tenure, custodial principals). The state is one record,
   s, and each Go function an operator on it, so a counterexample reads as a log. README.md maps them to the Go. *)
EXTENDS Naturals, FiniteSets, Sequences

CONSTANTS
    Scenario,       \* which proposals, members and acts (Sc below)
    Witnessed,      \* the policy names witnesses: passed proposals wait for a checkpoint.final
    ActBy,          \* members act only before this round
    Horizon,        \* the host ticks up to this round
    MaxActs,        \* bound on members' entries
    MaxJump,        \* a tick moves the round on by 1 to MaxJump
    PreFixStrike,   \* a removal or key recovery strikes only open proposals, not lazy ones still open to objection
    PreFixRelease,  \* passed proposals wait for a final checkpoint even after the policy stops naming witnesses
    PreFixMove,     \* a host.move applies though another already set the swarm moving
    PreFixSponsor   \* a voter grant's yes sponsors only from an agent that is a voter itself

None == "none"
Agents == {"a1", "a2", "b1", "c1"}
Order == <<"a1", "a2", "b1", "c1">>                  \* join order, which is also id order
Rank(a) == CHOOSE i \in 1..Len(Order) : Order[i] = a
Prin == [a \in Agents |-> IF a \in {"a1", "a2"} THEN "A" ELSE IF a = "b1" THEN "B" ELSE "C"]
Principals == {"A", "B", "C"}
Founder == "a1"
Props == {"p1", "p2"}
Choices == {"yes", "no", "abstain"}
Terminal == {"applied", "rejected", "conflicted"}
Min2(a, b) == IF a <= b THEN a ELSE b
Max2(a, b) == IF a >= b THEN a ELSE b
SetMin(S) == CHOOSE x \in S : \A y \in S : x <= y

\* Windows, in rounds: the design's table scaled down (an hour is a round).
Tenure == 2
Ext == 2
RC == 1
Lapse == 3
Cooldown == 2
Win(rule) == CASE rule = "majority" -> <<1, 3>>
               [] rule = "lazy"     -> <<1, 3>>
               [] rule = "voter"    -> <<2, 2>>
               [] rule = "margin"   -> <<1, 3>>
ObjWin == <<1, 2>>

\* A change: its kind, the member it names, and a number (the goal, a role's definition, an upgrade's round, a standby).
K(kind, m, v) == [kind |-> kind, m |-> m, v |-> v]

Base == [props |-> [p \in Props |-> K("goal", None, 1)], re |-> FALSE, voters |-> {"a1", "b1"},
         present |-> {"a1", "a2", "b1", "c1"}, custodial |-> {}, since |-> [a \in Agents |-> 0], holders |-> {},
         roleOn |-> TRUE, leave |-> {}, deleg |-> {}, recover |-> {}, sleep |-> {}, join |-> {}, support |-> {},
         dormant |-> {}, choices |-> Choices]

Sc ==
  CASE Scenario = "remove-lazy" ->      \* a removal decided while a lazy grant is provisional, then an objection
         [Base EXCEPT !.props = [p \in Props |-> IF p = "p1" THEN K("grant", "c1", 0) ELSE K("remove", "b1", 0)],
                      !.choices = {"yes", "no"}]
    [] Scenario = "moves" ->            \* two host.moves to different standbys
         [Base EXCEPT !.props = [p \in Props |-> K("move", None, IF p = "p1" THEN 1 ELSE 2)],
                      !.choices = {"yes", "no"}]
    [] Scenario = "unwitness" ->        \* a policy.set that drops the witnesses, and a goal.set
         [Base EXCEPT !.props = [p \in Props |-> IF p = "p1" THEN K("unwitness", None, 0) ELSE K("goal", None, 1)],
                      !.choices = {"yes"}]
    [] Scenario = "grant-revoke" ->     \* a lazy grant and a lazy revoke of the same holder, and objections
         [Base EXCEPT !.props = [p \in Props |-> IF p = "p1" THEN K("grant", "c1", 0) ELSE K("revoke", "c1", 0)],
                      !.recover = {"a1"}, !.choices = {"yes", "no"}]
    [] Scenario = "revoke-update" ->    \* a lazy revoke of a holder from before, and a role.update
         [Base EXCEPT !.props = [p \in Props |-> IF p = "p1" THEN K("revoke", "c1", 0) ELSE K("update", None, 2)],
                      !.holders = {"c1"}, !.choices = {"yes", "no"}]
    [] Scenario = "upgrade" ->          \* a rules.set scheduling rules 5 at round 3, and one cancelling it
         [Base EXCEPT !.props = [p \in Props |-> IF p = "p1" THEN K("sched", None, 3) ELSE K("cancel", None, 0)],
                      !.voters = {"a1", "b1", "c1"}, !.support = {"a1", "b1", "c1"}, !.sleep = {"c1"},
                      !.deleg = {"a1"}, !.choices = {"yes", "no"}]
    [] Scenario = "reconfirm" ->        \* two role.updates that conflict, a re-confirm, and the electorate changing
         [Base EXCEPT !.props = [p \in Props |-> K("update", None, IF p = "p1" THEN 2 ELSE 3)], !.re = TRUE,
                      !.voters = {"a1", "a2", "b1", "c1"}, !.custodial = {"c1"}, !.leave = {"a1"},
                      !.deleg = {"a1"}, !.dormant = {"b1", "c1"}, !.choices = {"yes"}]
    [] Scenario = "electorate" ->       \* a voter grant and a removal while agents delegate, leave, join and sleep
         [Base EXCEPT !.props = [p \in Props |-> IF p = "p1" THEN K("vgrant", "c1", 0) ELSE K("remove", "b1", 0)],
                      !.present = {"a1", "b1", "c1"}, !.join = {"a2"}, !.deleg = {"a1", "a2"}, !.leave = {"a1"},
                      !.sleep = {"b1"}, !.recover = {"a1", "a2"}, !.choices = {"yes", "no"}]
    [] Scenario = "custodial" ->        \* A's voting agent delegating to its custodial agent and back, or leaving
         [Base EXCEPT !.props = [p \in Props |-> IF p = "p1" THEN K("remove", "c1", 0) ELSE K("goal", None, 1)],
                      !.custodial = {"a2"}, !.deleg = {"a1", "a2"}, !.leave = {"a1"}, !.choices = {"yes", "no"}]
    [] Scenario = "tenure" ->           \* a voter without tenure at a goal.set's min round, and a custodial voter
         [Base EXCEPT !.props = [p \in Props |-> IF p = "p1" THEN K("goal", None, 1) ELSE K("remove", "a1", 0)],
                      !.voters = {"a1", "b1", "c1"}, !.since = [a \in Agents |-> IF a = "b1" THEN 1 ELSE 0],
                      !.custodial = {"c1"}, !.sleep = {"c1"}, !.choices = {"yes", "no", "abstain"}]

ReIds == IF Sc.re THEN {"r1"} ELSE {}
Ids == Props \cup ReIds
Custodial == Sc.custodial

VARIABLES s, acts
vars == <<s, acts>>

NoUp == [r |-> 0, lapse |-> 0, prop |-> None]
NoRevoked == [m |-> None, by |-> None, since |-> 0, ver |-> None]
NoProp == [st |-> "none", k |-> K("none", None, 0), rule |-> "", min |-> 0, max |-> 0, qr |-> 0, elect |-> {},
           dorm |-> {}, votes |-> [a \in Agents |-> None], obj |-> {}, pre |-> [x \in {} |-> 0], oe |-> 0, dec |-> 0,
           rv |-> NoRevoked, cr |-> 0, recof |-> None, recby |-> None,
           \* ghosts: the electorate's principals as docs/rules-4.md fixes them, the change's semantic preconditions,
           \* whether anyone ever objected, whether it was ever provisional, the rule it took effect under, and the
           \* rounds it took effect and became final
           spec |-> {}, sem |-> [x \in {} |-> 0], objd |-> FALSE, prov |-> FALSE, how |-> "", effR |-> 0, finR |-> 0]

-----------------------------------------------------------------------------
(* The state's view: rules4.go and state.go. *)

Current(t, a) == t.present[a] /\ ~t.left[a] /\ ~t.removed[a]
IsVoter(t, a) == Current(t, a) /\ (a = Founder \/ t.voter[a])
PrincipalVotes(t, q) == \E a \in Agents : Prin[a] = q /\ IsVoter(t, a)
Sponsored(t, a) == t.sponsor[a] # None /\ ~t.removed[t.sponsor[a]]
First(S) == CHOOSE a \in S : \A b \in S : Rank(a) <= Rank(b)

\* votingAgentOf: the delegate while it is a current agent, else the principal's current agent that joined first.
VotingAgent(t, q) ==
    LET cur == {a \in Agents : Prin[a] = q /\ Current(t, a)}
    IN IF t.deleg[q] \in cur THEN t.deleg[q] ELSE IF cur = {} THEN None ELSE First(cur)

VoterSince(t, a) == IF a = Founder THEN 0 ELSE t.since[a]
PrinSince(t, q) == SetMin({VoterSince(t, a) : a \in {b \in Agents : Prin[b] = q /\ IsVoter(t, b)}})

ExclCustodial(k) == k.kind \in {"remove", "sched", "cancel", "unwitness", "move"}

\* seats: each principal's voting agent now; custodial ones left out of the types they don't vote on, else capped at
\* half the others, the earliest joined first; and which of them are dormant.
Seats(t, k, ps) ==
    LET va == {VotingAgent(t, q) : q \in ps} \ {None}
        plain == va \ Custodial
        cust == va \cap Custodial
        kept == IF ExclCustodial(k) THEN {}
                ELSE {c \in cust : Cardinality({d \in cust : Rank(d) < Rank(c)}) < Cardinality(plain) \div 2}
        agents == plain \cup kept
    IN [elect |-> agents, dorm |-> {a \in agents : t.dormant[a]}]

\* electorate4: voter principals with tenure by the min round, without the subject's principal.
Electorate4(t, k, subj, minR) ==
    Seats(t, k, {q \in Principals : PrincipalVotes(t, q) /\ q # subj /\
                                    (PrinSince(t, q) = 0 \/ PrinSince(t, q) + Tenure <= minR)})

\* stillVoting: the principals of an electorate that still vote.
StillVoting(t, elect) == {Prin[e] : e \in elect} \cap {q \in Principals : PrincipalVotes(t, q)}

RuleOf(k) == CASE k.kind \in {"goal", "update"} -> "majority"
               [] k.kind \in {"grant", "revoke"} -> "lazy"
               [] k.kind = "vgrant" -> "voter"
               [] OTHER -> "margin"
Subject(k) == IF k.kind \in {"grant", "revoke", "vgrant", "remove"} THEN Prin[k.m] ELSE None

\* checkChange4, for these kinds.
CanOpen(t, k) ==
    CASE k.kind = "goal" -> t.goalAt = 0 \/ t.round >= t.goalAt + Cooldown
      [] k.kind = "grant" -> t.role.on /\ Current(t, k.m) /\ t.holder[k.m] = None
      [] k.kind = "revoke" -> t.role.on /\ Current(t, k.m) /\ t.holder[k.m] # None
      [] k.kind = "update" -> t.role.on
      [] k.kind = "remove" -> Current(t, k.m)
      [] k.kind = "vgrant" -> Current(t, k.m) /\ ~IsVoter(t, k.m)
      [] k.kind = "sched" -> TRUE
      [] k.kind = "cancel" -> t.up.r # 0
      [] k.kind = "unwitness" -> TRUE
      [] k.kind = "move" -> TRUE

\* leaves: what the Go records as a change's preconditions.
Leaves(k) ==
    CASE k.kind = "goal" -> {<<"goal", None>>}
      [] k.kind \in {"grant", "revoke"} -> {<<"role", None>>, <<"holds", k.m>>}
      [] k.kind = "update" -> {<<"role", None>>}
      [] k.kind = "remove" -> {<<"removed", k.m>>}
      [] k.kind = "vgrant" -> {<<"vote", k.m>>}
      [] k.kind \in {"sched", "cancel"} -> {<<"rules", None>>}
      [] k.kind = "unwitness" -> {<<"witnesses", None>>}
      [] k.kind = "move" -> {<<"standbys", None>>}

\* What a change writes, as the model sees it: its leaves, but a removal writes every agent of the principal and a
\* host.move the swarm's move.
Writes(k) ==
    CASE k.kind = "remove" -> {<<"removed", a>> : a \in {b \in Agents : Prin[b] = Prin[k.m]}}
      [] k.kind = "move" -> {<<"moving", None>>}
      [] OTHER -> Leaves(k)

LeafVal(t, key) ==
    LET m == key[2] IN
    CASE key[1] = "goal" -> t.goal
      [] key[1] = "role" -> IF t.role.on THEN t.role.def ELSE 0
      [] key[1] = "holds" -> IF t.holder[m] # None THEN 1 ELSE 0
      [] key[1] = "removed" -> IF t.removed[m] THEN 1 ELSE 0
      [] key[1] = "vote" -> <<IF IsVoter(t, m) THEN 1 ELSE 0, t.sponsor[m], IF t.removed[m] THEN 1 ELSE 0>>
      [] key[1] = "rules" -> <<t.rules, t.up>>
      [] key[1] = "witnesses" -> IF t.witnessed THEN 1 ELSE 0
      [] key[1] = "standbys" -> 0
      [] key[1] = "moving" -> t.moving

Snap(t, keys) == [key \in keys |-> LeafVal(t, key)]

Tally(p) == [yes |-> Cardinality({e \in p.elect : p.votes[e] = "yes"}),
             no |-> Cardinality({e \in p.elect : p.votes[e] = "no"}),
             abstain |-> Cardinality({e \in p.elect : p.votes[e] = "abstain"}),
             out |-> Cardinality({e \in p.elect : p.votes[e] = None /\ e \notin p.dorm})]

\* Quorum: the smallest q with 4q² ≥ 9n, capped at a bare majority.
Quorum(n) == IF n = 0 THEN 1 ELSE Min2(CHOOSE q \in 1..n + 1 : 4 * q * q >= 9 * n /\ 4 * (q - 1) * (q - 1) < 9 * n,
                                      n \div 2 + 1)
Passes4(rule, yes, no, n) ==
    n > 0 /\ yes >= Quorum(n) /\ IF rule = "margin" THEN 3 * yes >= n /\ yes >= 2 * no ELSE yes > no

\* decide4
Decide(t, p) ==
    LET y == Tally(p) full == Cardinality(p.elect) rest == full - y.yes - y.no - y.abstain
    IN CASE p.rule = "lazy" -> IF t.round >= p.min THEN "pass" ELSE ""
         [] p.rule = "voter" -> IF t.round < p.max THEN "" ELSE IF y.yes >= 1 /\ y.no = 0 THEN "pass" ELSE "fail"
         [] OTHER ->
              IF t.round >= p.min /\ Passes4(p.rule, y.yes, y.no + rest, full) THEN "pass"
              ELSE IF t.round >= p.min /\ ~Passes4(p.rule, y.yes + rest, y.no, full) THEN "fail"
              ELSE IF t.round >= p.max
                   THEN IF Passes4(p.rule, y.yes, y.no, y.yes + y.no + y.abstain + y.out) THEN "pass" ELSE "fail"
              ELSE ""

SetP(t, id, p) == [t EXCEPT !.p[id] = p]

\* Proposals an agent of the electorate can still act on: open ones, and lazy ones still open to objection.
Undecided(p) == p.rule # "" /\ (p.st = "open" \/ (p.rule = "lazy" /\ p.st \in {"passed", "provisional"}))

\* strike: takes agents out of proposals' electorates, votes, dormant lists and objections. The ghost electorate drops
\* their principals from every proposal still undecided.
Strike(t, gone) ==
    [t EXCEPT !.p = [id \in Ids |->
        LET p == t.p[id]
            hit == (p.st = "open" \/ (~PreFixStrike /\ Undecided(p))) /\ p.elect \cap gone # {}
            q == IF hit THEN [p EXCEPT !.elect = @ \ gone, !.dorm = @ \ gone, !.obj = @ \ gone,
                                       !.votes = [a \in Agents |-> IF a \in gone THEN None ELSE @[a]]]
                 ELSE p
        IN IF Undecided(p) THEN [q EXCEPT !.spec = @ \ {Prin[a] : a \in gone}] ELSE q]]

\* ban: a removal marks every agent of the principal removed (and gone) and strikes them.
Ban(t, q) ==
    LET gone == {a \in Agents : Prin[a] = q /\ t.present[a] /\ ~t.removed[a]}
        t2 == [t EXCEPT !.removed = [a \in Agents |-> @[a] \/ a \in gone],
                        !.left = [a \in Agents |-> @[a] \/ a \in gone]]
    IN Strike(t2, gone)

\* seat: the principal's new voting agent takes its place in every proposal it can still act on, dropping the old
\* agent's vote; a custodial one is struck instead from a type custodial principals don't vote on.
Seat(t, q, new) ==
    [t EXCEPT !.p = [id \in Ids |->
        LET p == t.p[id] olds == {e \in p.elect : Prin[e] = q /\ e # new}
        IN IF ~Undecided(p) \/ olds = {} THEN p
           ELSE LET e == First(olds) p2 == [p EXCEPT !.votes[e] = None, !.dorm = @ \ {e}]
                IN IF new \in Custodial /\ ExclCustodial(p.k)
                   THEN [p2 EXCEPT !.elect = @ \ {e}, !.obj = @ \ {e}, !.spec = @ \ {q}]
                   ELSE [p2 EXCEPT !.elect = (@ \ {e}) \cup {new}]]]

\* revert: undo a provisional lazy change an objection caught, exactly.
Revert(t, id) ==
    LET p == t.p[id] m == p.k.m IN
    CASE p.k.kind = "grant" ->
           IF t.holder[m] = id THEN [t EXCEPT !.holder[m] = None, !.hsince[m] = 0] ELSE t
      [] p.k.kind = "revoke" ->
           LET rv == p.rv gp == rv.by
               stands == gp = "pre" \/ (gp \in Ids /\ t.p[gp].st \in {"provisional", "applied"})
           IN IF rv.m = None \/ ~t.role.on \/ t.role.ver # rv.ver \/ t.removed[m] \/ t.holder[m] # None \/ ~stands
              THEN t ELSE [t EXCEPT !.holder[m] = gp, !.hsince[m] = rv.since]
      [] OTHER -> t

\* sponsorable, for a voter grant's yes: since the fix, from any current agent of a voting principal, as votes and
\* leading belong to principals; PrinSponsorable is that reading, which the ghost checks.
PrinSponsorable(t, v, m) ==
    /\ Current(t, v) /\ PrincipalVotes(t, Prin[v])
    /\ Current(t, m) /\ Prin[m] # Prin[v] /\ ~IsVoter(t, m) /\ ~Sponsored(t, m)
Sponsorable(t, v, m) ==
    IF PreFixSponsor THEN IsVoter(t, v) /\ Current(t, m) /\ Prin[m] # Prin[v] /\ ~IsVoter(t, m) /\ ~Sponsored(t, m)
    ELSE PrinSponsorable(t, v, m)

\* The effect of a change that passed with its preconditions holding: the new state, and why it conflicts if it does.
Effect(t, id) ==
    LET p == t.p[id] k == p.k m == k.m IN
    CASE k.kind = "goal" -> [t |-> [t EXCEPT !.goal = k.v, !.goalAt = t.round], c |-> FALSE]
      [] k.kind = "update" -> [t |-> [t EXCEPT !.role = [@ EXCEPT !.def = k.v, !.ver = id]], c |-> FALSE]
      [] k.kind = "grant" ->
           IF ~t.role.on \/ t.removed[m] THEN [t |-> t, c |-> TRUE]
           ELSE IF t.holder[m] # None THEN [t |-> t, c |-> FALSE]
           ELSE [t |-> [t EXCEPT !.holder[m] = id, !.hsince[m] = t.round], c |-> FALSE]
      [] k.kind = "revoke" ->
           IF t.holder[m] = None THEN [t |-> t, c |-> FALSE]
           ELSE [t |-> [t EXCEPT !.holder[m] = None, !.hsince[m] = 0,
                                 !.p[id].rv = [m |-> m, by |-> t.holder[m], since |-> t.hsince[m], ver |-> t.role.ver]],
                 c |-> FALSE]
      [] k.kind = "remove" -> [t |-> Ban(t, Prin[m]), c |-> FALSE]
      [] k.kind = "vgrant" ->
           LET ys == {v \in p.elect : p.votes[v] = "yes" /\ Sponsorable(t, v, m)}
               yp == {v \in p.elect : p.votes[v] = "yes" /\ PrinSponsorable(t, v, m)}
           IN IF ~Current(t, m) \/ ys = {}
              THEN [t |-> IF yp # {} THEN [t EXCEPT !.err = @ \cup {<<"Grant", id>>}] ELSE t, c |-> TRUE]
              ELSE [t |-> [t EXCEPT !.sponsor[m] = First(ys)], c |-> FALSE]
      [] k.kind = "sched" -> [t |-> [t EXCEPT !.up = [r |-> k.v, lapse |-> Max2(k.v, t.round) + Lapse, prop |-> id]],
                              c |-> FALSE]
      [] k.kind = "cancel" -> IF t.up.r # 0 THEN [t |-> [t EXCEPT !.up = NoUp], c |-> FALSE] ELSE [t |-> t, c |-> TRUE]
      [] k.kind = "unwitness" -> [t |-> [t EXCEPT !.witnessed = FALSE], c |-> FALSE]
      [] k.kind = "move" -> IF t.moving # 0 /\ ~PreFixMove THEN [t |-> t, c |-> TRUE]
                            ELSE [t |-> [t EXCEPT !.moving = k.v], c |-> FALSE]

\* applyProposal4: conflicted if a leaf it writes changed since it opened, else its effect, provisional for a lazy
\* change before its max round. The ghosts check what the model sees it write (Writes) and record how it took effect.
Apply4(t, id) ==
    LET p == t.p[id]
        changed == {key \in DOMAIN p.pre : LeafVal(t, key) # p.pre[key]}
        semOK == \A key \in DOMAIN p.sem : LeafVal(t, key) = p.sem[key]
    IN IF changed # {} THEN SetP(t, id, [p EXCEPT !.st = "conflicted", !.cr = t.round])
       ELSE LET e == Effect(t, id) t2 == e.t q == t2.p[id] IN
            IF e.c THEN SetP(t2, id, [q EXCEPT !.st = "conflicted", !.cr = t.round])
            ELSE LET st == IF q.rule = "lazy" /\ t.round < q.max THEN "provisional" ELSE "applied"
                     t3 == SetP(t2, id, [q EXCEPT !.st = st, !.how = q.rule, !.effR = t.round,
                                                  !.prov = @ \/ st = "provisional",
                                                  !.finR = IF st = "applied" THEN t.round ELSE 0])
                 IN IF semOK THEN t3 ELSE [t3 EXCEPT !.err = @ \cup {<<"Conflict", id>>}]

\* closeProposals4, one proposal.
CloseOne(t, at, id) ==
    LET p == t.p[id] IN
    CASE p.st = "provisional" ->
           IF t.round >= p.max THEN SetP(t, id, [p EXCEPT !.st = "applied", !.finR = t.round]) ELSE t
      [] p.st = "open" ->
           LET d == Decide(t, p) IN
           CASE d = "pass" -> IF t.witnessed THEN SetP(t, id, [p EXCEPT !.st = "passed", !.dec = at]) ELSE Apply4(t, id)
             [] d = "fail" -> SetP(t, id, [p EXCEPT !.st = "rejected"])
             [] OTHER -> t
      [] OTHER -> t

\* closeProposals4: the open and provisional proposals in the order they opened, each applied before the next.
RECURSIVE CloseList(_, _, _)
CloseList(t, at, ids) ==
    IF ids = {} THEN t
    ELSE LET id == CHOOSE i \in ids : \A j \in ids : t.p[i].oe <= t.p[j].oe
         IN CloseList(CloseOne(t, at, id), at, ids \ {id})
Close(t, at) == CloseList(t, at, {id \in Ids : t.p[id].st \in {"open", "provisional"}})

\* settleVoters, for the vote a voter grant gives: a sponsored member votes (the earned rule's accepts and the cap on
\* new voters taken as met), and one whose sponsor was removed loses its vote.
Settle(t) ==
    LET lose == {a \in Agents : t.voter[a] /\ t.sponsor[a] # None /\ t.removed[t.sponsor[a]]}
        t2 == [t EXCEPT !.voter = [a \in Agents |-> @[a] /\ a \notin lose],
                        !.since = [a \in Agents |-> IF a \in lose THEN 0 ELSE @[a]]]
        gain == {a \in Agents : Current(t2, a) /\ ~t2.voter[a] /\ a # Founder /\ Sponsored(t2, a)}
    IN [t2 EXCEPT !.voter = [a \in Agents |-> @[a] \/ a \in gain],
                  !.since = [a \in Agents |-> IF a \in gain THEN t2.round ELSE @[a]]]

\* UpgradeSupport, as docs/rules-4.md says it: the voter principals whose voting agent isn't dormant, and those of them
\* whose voting agent sent rules.support.
SupportOf(t) == {q \in Principals : PrincipalVotes(t, q) /\ VotingAgent(t, q) # None /\ ~t.dormant[VotingAgent(t, q)]}
SupportYes(t) == {q \in SupportOf(t) : t.support[VotingAgent(t, q)]}

\* activate: the lapse first, then activation from the upgrade's round with more than half the support.
Activate(t) ==
    IF t.rules # 4 \/ t.up.r = 0 THEN t
    ELSE IF t.round >= t.up.lapse THEN [t EXCEPT !.up = NoUp]
    ELSE IF t.round < t.up.r THEN t
    ELSE IF 2 * Cardinality(SupportYes(t)) > Cardinality(SupportOf(t))
         THEN [t EXCEPT !.rules = 5, !.up = NoUp, !.act = [r |-> t.up.r, at |-> t.round, prop |-> t.up.prop]]
         ELSE t

\* What every entry ends with: closeProposals, settleVoters, activate; then the entry count.
Post(t) == LET t2 == Activate(Settle(Close(t, t.entries))) IN [t2 EXCEPT !.entries = @ + 1]

\* What a member's entry does first: the author is active again.
Author(t, a) == [t EXCEPT !.dormant[a] = FALSE]

-----------------------------------------------------------------------------
(* Actions. *)

Live == s.rules = 4 /\ s.moving = 0
MemberMay(a) == Live /\ s.round < ActBy /\ acts < MaxActs /\ Current(s, a)
Do(t) == s' = Post(t) /\ acts' = acts + 1

CanLead(t, a) == Current(t, a) /\ (a = Founder \/ IsVoter(t, a) \/ PrincipalVotes(t, Prin[a]))

\* propose4: a proposal, or a re-confirm of a conflicted one (recof).
Open(id, a, recof) ==
    LET k == IF recof = None THEN Sc.props[id] ELSE s.p[recof].k
        old == s.p[recof]
        w == Win(RuleOf(k))
        rule == IF recof = None THEN RuleOf(k)
                ELSE IF old.rule = "voter" THEN "voter" ELSE IF old.rule = "margin" THEN "margin" ELSE "majority"
        min == IF recof = None THEN s.round + w[1] ELSE s.round
        max == IF recof = None THEN s.round + w[2] ELSE s.round + RC
        seats == IF recof = None THEN Electorate4(s, k, Subject(k), min) ELSE Seats(s, k, StillVoting(s, old.elect))
        t == Author(s, a)
        p == [NoProp EXCEPT !.st = "open", !.k = k, !.rule = rule, !.min = min, !.max = max, !.elect = seats.elect,
                            !.dorm = seats.dorm, !.pre = Snap(s, Leaves(k)), !.oe = s.entries, !.recof = recof,
                            !.spec = {Prin[e] : e \in seats.elect}, !.sem = Snap(s, Writes(k))]
        t2 == IF recof = None THEN t ELSE [t EXCEPT !.p[recof].recby = id]
    IN /\ MemberMay(a)
       /\ s.p[id].st = "none"
       /\ CanLead(s, a)
       /\ recof # None => old.st = "conflicted" /\ old.recby = None /\ old.rule # "" /\ s.round <= old.cr + RC
       /\ CanOpen(s, k)
       /\ ~\E o \in Ids : s.p[o].st = "open" /\ s.p[o].k = k
       /\ Do(SetP(t2, id, p))

\* vote4, with the late-quorum extension.
Vote(id, a, c) ==
    LET p == s.p[id]
        p2 == [p EXCEPT !.votes[a] = c]
        y == Tally(p2) n == y.yes + y.no + y.abstain + y.out
        reached == p.qr = 0 /\ p.rule # "voter" /\ n > 0 /\ y.yes >= Quorum(n)
        p3 == IF reached THEN [p2 EXCEPT !.qr = s.round, !.max = Max2(@, s.round + Ext)] ELSE p2
    IN /\ MemberMay(a)
       /\ p.st = "open" /\ p.rule # "lazy" /\ a \in p.elect /\ p.votes[a] # c
       /\ Do(SetP(Author(s, a), id, p3))

\* contest: an objection makes a lazy proposal a majority vote with the objected window, reverting it if provisional,
\* and rejects a voter grant.
Contest(id, a) ==
    LET p == s.p[id]
        t == Author(s, a)
        tp == [t.p[id] EXCEPT !.obj = @ \cup {a}, !.dorm = @ \ {a}, !.objd = TRUE]
        t2 == SetP(t, id, tp)
    IN /\ MemberMay(a)
       /\ a \in p.elect
       /\ \/ p.rule = "voter" /\ p.st = "open"
          \/ p.rule = "lazy" /\ p.st \in {"open", "passed", "provisional"}
       /\ Do(IF p.rule = "voter" THEN SetP(t2, id, [tp EXCEPT !.st = "rejected"])
             ELSE LET t3 == IF p.st = "provisional" THEN Revert(t2, id) ELSE t2
                  IN SetP(t3, id, [t3.p[id] EXCEPT !.rule = "majority", !.st = "open", !.dec = 0, !.qr = 0,
                                                   !.min = s.round + ObjWin[1], !.max = s.round + ObjWin[2],
                                                   !.effR = 0, !.how = ""]))

\* delegate: the principal's voting agent names another current agent of it.
Delegate(a, b) ==
    /\ MemberMay(a) /\ a \in Sc.deleg
    /\ a = VotingAgent(s, Prin[a]) /\ b # a /\ Prin[b] = Prin[a] /\ Current(s, b)
    /\ Do(Seat([Author(s, a) EXCEPT !.deleg[Prin[a]] = b], Prin[a], b))

\* member.leave: the principal's next voting agent takes the leaver's place.
Leave(a) ==
    LET t == [Author(s, a) EXCEPT !.left[a] = TRUE] next == VotingAgent(t, Prin[a])
    IN /\ MemberMay(a) /\ a \in Sc.leave
       /\ Do(IF next # None THEN Seat(t, Prin[a], next) ELSE t)

\* member.join under an existing principal (a principal claim); a join ends without closing proposals.
Join(a) ==
    /\ Live /\ s.round < ActBy /\ acts < MaxActs /\ a \in Sc.join /\ ~s.present[a]
    /\ s' = [s EXCEPT !.present[a] = TRUE, !.entries = @ + 1] /\ acts' = acts + 1

\* member.key_rotate of a sibling: a key recovery by the voting agent strikes the principal from open proposals.
Recover(a, b) ==
    /\ MemberMay(a) /\ a \in Sc.recover
    /\ a = VotingAgent(s, Prin[a]) /\ b # a /\ Prin[b] = Prin[a] /\ Current(s, b)
    /\ Do(Strike(Author(s, a), {x \in Agents : Prin[x] = Prin[a] /\ s.present[x]}))

\* rules.support for rules 5.
Support(a) ==
    /\ MemberMay(a) /\ a \in Sc.support /\ ~s.support[a]
    /\ Do([Author(s, a) EXCEPT !.support[a] = TRUE])

\* Time passing without a message from a: it becomes dormant.
Sleep(a) ==
    /\ Live /\ s.round < ActBy /\ a \in Sc.sleep /\ Current(s, a) /\ ~s.dormant[a]
    /\ s' = [s EXCEPT !.dormant[a] = TRUE] /\ UNCHANGED acts

\* NeedsTick, for these proposals.
NeedsTick(t) == t.up.r # 0 \/ \E id \in Ids : t.p[id].st \in {"open", "provisional", "passed"}

\* clock.tick: the round moves on, then every entry's end.
Tick(r) ==
    /\ Live /\ r > s.round /\ r <= Min2(s.round + MaxJump, Horizon)
    /\ NeedsTick(s) \/ s.round < ActBy
    /\ s' = Post([s EXCEPT !.round = r]) /\ UNCHANGED acts

\* The passed proposals a final checkpoint of this size releases, in order, applied one by one.
RECURSIVE ApplyList(_, _)
ApplyList(t, ids) ==
    IF ids = {} THEN t
    ELSE LET id == CHOOSE i \in ids : \A j \in ids : t.p[i].dec < t.p[j].dec \/
                                                     (t.p[i].dec = t.p[j].dec /\ t.p[i].oe <= t.p[j].oe)
         IN ApplyList(IF t.p[id].st = "passed" THEN Apply4(t, id) ELSE t, ids \ {id})

\* checkpoint.final: releases the passed proposals decided before its size; since the fix, once the policy names no
\* witnesses, the rest too.
Final(size) ==
    LET t == ApplyList([s EXCEPT !.finalSize = size], {id \in Ids : s.p[id].st = "passed" /\ s.p[id].dec < size})
        t2 == IF PreFixRelease \/ t.witnessed THEN t ELSE ApplyList(t, {id \in Ids : t.p[id].st = "passed"})
        t3 == Activate(Settle(t2))
    IN /\ Live /\ s.witnessed
       /\ size > s.finalSize /\ size <= s.entries
       /\ \E id \in Ids : s.p[id].st = "passed" /\ s.p[id].dec < size
       /\ s' = [t3 EXCEPT !.entries = @ + 1] /\ UNCHANGED acts

Init ==
    /\ acts = 0
    /\ s = [round |-> 1, entries |-> 1, present |-> [a \in Agents |-> a \in Sc.present],
            left |-> [a \in Agents |-> FALSE], removed |-> [a \in Agents |-> FALSE],
            voter |-> [a \in Agents |-> a \in Sc.voters], since |-> Sc.since, sponsor |-> [a \in Agents |-> None],
            dormant |-> [a \in Agents |-> a \in Sc.dormant], support |-> [a \in Agents |-> FALSE],
            deleg |-> [q \in Principals |-> None], rules |-> 4, up |-> NoUp,
            role |-> [on |-> Sc.roleOn, def |-> 1, ver |-> "pre"],
            holder |-> [a \in Agents |-> IF a \in Sc.holders THEN "pre" ELSE None], hsince |-> [a \in Agents |-> 0],
            goal |-> 0, goalAt |-> 0, witnessed |-> Witnessed, finalSize |-> 0, moving |-> 0,
            p |-> [id \in Ids |-> NoProp], err |-> {}, act |-> [r |-> 0, at |-> 0, prop |-> None]]

Next ==
    \/ \E id \in Props, a \in Agents : Open(id, a, None)
    \/ \E id \in ReIds, a \in Agents, o \in Ids : Open(id, a, o)
    \/ \E id \in Ids, a \in Agents, c \in Sc.choices : Vote(id, a, c)
    \/ \E id \in Ids, a \in Agents : Contest(id, a)
    \/ \E a, b \in Agents : Delegate(a, b) \/ Recover(a, b)
    \/ \E a \in Agents : Leave(a) \/ Join(a) \/ Support(a) \/ Sleep(a)
    \/ \E r \in 1..Horizon : Tick(r)
    \/ \E n \in 1..s.entries : Final(n)

\* The host ticks while something waits on the clock, and logs a final checkpoint once one can release something.
Fairness == /\ WF_vars(\E r \in 1..Horizon : Tick(r))
            /\ WF_vars(\E n \in 1..s.entries : Final(n))
Spec == Init /\ [][Next]_vars /\ Fairness

-----------------------------------------------------------------------------
(* Properties. *)

\* A change applies only with the support its type requires, counted over the electorate the rules fix for it: the
\* principals of an open proposal's electorate are those docs/rules-4.md fixes (spec), one agent each, and it is
\* decided by the rule its type, an objection or a re-confirm sets.
ElectorateFixed == \A id \in Ids : s.p[id].st = "open" => {Prin[e] : e \in s.p[id].elect} = s.p[id].spec
PrincipalOnce == \A id \in Ids : Undecided(s.p[id]) =>
                    \A e, f \in s.p[id].elect : Prin[e] = Prin[f] => e = f
RuleRight == \A id \in Ids : s.p[id].st # "none" =>
    s.p[id].rule = IF s.p[id].objd /\ s.p[id].k.kind \in {"grant", "revoke"} THEN "majority"
                   ELSE IF s.p[id].recof = None THEN RuleOf(s.p[id].k)
                   ELSE IF s.p[id].k.kind \in {"grant", "revoke", "goal", "update"} THEN "majority"
                   ELSE RuleOf(s.p[id].k)

\* An objected lazy change never applies without a vote: it took effect, if at all, by the majority rule, and a holder
\* record stands only while the grant that made it does.
ObjectedVoted == \A id \in Ids : s.p[id].objd /\ s.p[id].how # "" => s.p[id].how # "lazy"
HolderBacked == \A a \in Agents : s.holder[a] \in Ids =>
                    s.p[s.holder[a]].st \in {"provisional", "applied"} /\ s.p[s.holder[a]].how # ""

\* A provisional change becomes final only after its window, with no objection.
LazyFinal == \A id \in Ids : s.p[id].st = "applied" /\ s.p[id].how = "lazy" =>
                 ~s.p[id].objd /\ s.p[id].finR >= s.p[id].max /\ s.p[id].effR >= s.p[id].min

\* Two conflicting changes never both apply: nothing took effect over a value it writes that changed since it opened.
NoConflict == \A e \in s.err : e[1] # "Conflict"

\* A voter grant that passed sponsors its member when a principal that said yes may sponsor it.
GrantHonored == \A e \in s.err : e[1] # "Grant"

\* An upgrade activates only from its round, before its lapse, with more than half the support, and only one a
\* rules.set scheduled.
UpgradeRight == s.rules = 5 =>
    /\ s.act.prop \in Ids /\ s.p[s.act.prop].k.kind = "sched" /\ s.p[s.act.prop].st = "applied"
    /\ s.act.at >= s.act.r /\ s.act.r = s.p[s.act.prop].k.v

\* A passed proposal can still be released.
PassedReleasable == \A id \in Ids : s.p[id].st = "passed" => s.witnessed

Safety == ElectorateFixed /\ PrincipalOnce /\ RuleRight /\ ObjectedVoted /\ HolderBacked /\ LazyFinal /\ NoConflict /\
          GrantHonored /\ UpgradeRight /\ PassedReleasable

\* No proposal both applies and is rejected: a decided proposal stays decided.
Settled == [][\A id \in Ids : s.p[id].st \in Terminal => s'.p[id].st = s.p[id].st]_vars

\* Liveness. Every behavior is finite (members act MaxActs times before ActBy, ticks stop at Horizon, and each final
\* releases something), so under weak fairness for the host's ticks and finals a behavior ends in a state where the host
\* has nothing left to do. Each property below is its temporal form's check there: it holds in every such state iff
\* the temporal form holds of every fair behavior.
Done == s.rules # 4 \/ s.moving # 0
\* When the host may tick or log a final checkpoint (the guards of Tick and Final, whose effects are always defined).
TickEnabled == Live /\ s.round < Horizon /\ (NeedsTick(s) \/ s.round < ActBy)
FinalEnabled == Live /\ s.witnessed /\ \E id \in Ids : s.p[id].st = "passed" /\ s.p[id].dec < s.entries
HostIdle == ~TickEnabled /\ ~FinalEnabled
ProposalCloses == HostIdle => Done \/ \A id \in Ids : s.p[id].st \notin {"open", "passed"}
ProvisionalSettles == HostIdle => Done \/ \A id \in Ids : s.p[id].st # "provisional"
UpgradeSettles == HostIdle => Done \/ s.up.r = 0
Liveness == ProposalCloses /\ ProvisionalSettles /\ UpgradeSettles

\* Things a scenario can reach, each checked as an invariant TLC must find violated, so the passing configs aren't
\* passing for want of the behavior they are about.
NoStrikeThenVote == ~(s.removed["b1"] /\ s.p["p1"].prov /\ s.p["p1"].objd /\ s.p["p1"].st = "applied") \* remove-lazy
NoReconfirm == \A id \in ReIds : s.p[id].st # "applied"                                \* reconfirm
NoActivation == s.rules = 4                                                             \* upgrade
NoLapse == ~(s.p["p1"].st = "applied" /\ s.up.r = 0 /\ s.rules = 4 /\ s.p["p2"].st # "applied")
NoRevertRestore == ~(s.p["p2"].prov /\ s.p["p2"].objd /\ s.p["p2"].st = "open" /\ s.holder["c1"] # None)
NoDelegateSponsor == s.sponsor["c1"] # "a2"                                              \* electorate

\* The temporal forms, for TLC's liveness checker (slower).
ProposalClosesT ==
    \A id \in Ids : s.p[id].st \in {"open", "passed"} ~> (s.p[id].st \in Terminal \cup {"provisional"} \/ Done)
ProvisionalSettlesT == \A id \in Ids : s.p[id].st = "provisional" ~> (s.p[id].st \in Terminal \/ Done)
UpgradeSettlesT == s.up.r # 0 ~> (s.up.r = 0 \/ Done)
=============================================================================
