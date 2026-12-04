---------------------------- MODULE RelayCert ----------------------------
(***************************************************************************)
(* The relay following an exit under rules 5. The old host has failed.    *)
(* Bridges take the first notice in the relay they can check, sign its     *)
(* statement once, and follow its target once two-thirds of the exit       *)
(* electorate signed it and the target serves. The relay decides by the    *)
(* first notice it can check too, and with Certify follows the decided     *)
(* target only with a certificate: two-thirds of the electorate that the   *)
(* base checkpoint's state root commits to signing that exact statement.   *)
(* Faulty members sign anything and post notices of their own, with or     *)
(* without the electorate leaf; a faulty standby serves a log it made up   *)
(* extending the base, with no exit taken. With FalseRoot the old host     *)
(* also signs a checkpoint whose state root commits to an electorate of    *)
(* the faulty members alone, which bridges catch (FORK) and the relay      *)
(* can't. One change of host, tenure 0 to 1; restarts and the takeover's   *)
(* own steps are ExitTakeover.tla's.                                       *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, Sequences, TLC

CONSTANTS
    Members,    \* the exit electorate at the base, one principal each
    Faulty,     \* the faulty members among them
    Standbys,   \* the standbys the policy names
    FaultySB,   \* faulty standbys: each may serve a made-up log extending the base
    MaxNotices, \* bound on notices in the relay
    Certify,    \* the relay follows an exit only with its certificate (rules 5); off, as under rules 4
    LeafMode,   \* a notice without the electorate leaf is "refuse"d (not kept), kept but "skip"ped, or taken "open" as rules 4
    FalseRoot   \* the old host signs a checkpoint naming a false state root, whose electorate is the faulty members

ASSUME Faulty \subseteq Members /\ FaultySB \subseteq Standbys /\ MaxNotices >= 1
ASSUME 3 * Cardinality(Faulty) < Cardinality(Members)
ASSUME Certify \in BOOLEAN /\ FalseRoot \in BOOLEAN /\ LeafMode \in {"refuse", "skip", "open"}

Honest == Members \ Faulty
None == "none"
\* A notice: its statement's target, whether its base note's state root is the true one, and whether its post proves the
\* electorate leaf of the state at the base.
Notice == [target : Standbys, root : {"true", "false"}, leaf : BOOLEAN]

VARIABLES
    notices,    \* the relay's notices of tenure 1, in order
    sigs,       \* exit signatures in the relay: <<member, target>> (the base is the same in every statement)
    signedBy,   \* honest members that signed (exit-signed.json): once a tenure
    serving,    \* standbys serving tenure 1
    bridgeHost, \* the host the bridges follow at tenure 1
    relayHost   \* the host the relay follows at tenure 1

vars == <<notices, sigs, signedBy, serving, bridgeHost, relayHost>>

Min(S) == CHOOSE i \in S : \A j \in S : i <= j
Signers(t) == {m \in Members : <<m, t>> \in sigs}
TwoThirds(E, t) == E # {} /\ 3 * Cardinality(Signers(t) \cap E) >= 2 * Cardinality(E)
\* What a certificate of target t shows against a base note's state root: the true electorate's two-thirds, or under a
\* false root the faulty members'.
CertValid(t, root) == IF root = "true" THEN TwoThirds(Members, t) ELSE TwoThirds(Faulty, t)

\* Bridges check a base note's state root against their replicas; the relay can't, and with LeafMode "skip" passes over
\* a notice whose post doesn't prove the electorate leaf.
BridgeIdx == {i \in 1..Len(notices) : notices[i].root = "true"}
RelayIdx == {i \in 1..Len(notices) : LeafMode # "skip" \/ notices[i].leaf}
BridgeFirst == notices[Min(BridgeIdx)]
RelayFirst == notices[Min(RelayIdx)]
\* The relay needs a certificate for its decided notice when the notice proves the base runs rules 5.
RelayCertifies == Certify /\ RelayFirst.leaf

TypeOK ==
    /\ notices \in Seq(Notice) /\ Len(notices) <= MaxNotices
    /\ sigs \subseteq Members \X Standbys /\ signedBy \subseteq Honest
    /\ serving \subseteq Standbys
    /\ bridgeHost \in Standbys \cup {None} /\ relayHost \in Standbys \cup {None}

Init ==
    /\ notices = <<>> /\ sigs = {} /\ signedBy = {} /\ serving = {}
    /\ bridgeHost = None /\ relayHost = None

\* An honest bridge with no notice to take posts one: the true base note, its leaves proved.
HonestNotice(m, t) ==
    /\ m \in Honest /\ BridgeIdx = {} /\ Len(notices) < MaxNotices
    /\ notices' = Append(notices, [target |-> t, root |-> "true", leaf |-> TRUE])
    /\ UNCHANGED <<sigs, signedBy, serving, bridgeHost, relayHost>>

\* A faulty member posts any notice the relay keeps.
FaultyNotice(m, n) ==
    /\ m \in Faulty /\ Len(notices) < MaxNotices
    /\ n.root = "false" => FalseRoot
    /\ ~n.leaf => LeafMode # "refuse"
    /\ notices' = Append(notices, n)
    /\ UNCHANGED <<sigs, signedBy, serving, bridgeHost, relayHost>>

\* An honest member signs the statement of the first notice its bridge can check, once.
HonestSign(m) ==
    /\ m \in Honest /\ m \notin signedBy /\ BridgeIdx # {}
    /\ sigs' = sigs \cup {<<m, BridgeFirst.target>>}
    /\ signedBy' = signedBy \cup {m}
    /\ UNCHANGED <<notices, serving, bridgeHost, relayHost>>

FaultySign(m, t) ==
    /\ m \in Faulty /\ <<m, t>> \notin sigs
    /\ sigs' = sigs \cup {<<m, t>>}
    /\ UNCHANGED <<notices, signedBy, serving, bridgeHost, relayHost>>

\* An honest standby takes over on the bridges' first notice once two-thirds signed it (its copy is a bridge).
HonestServe(s) ==
    /\ s \notin FaultySB /\ s \notin serving /\ BridgeIdx # {}
    /\ BridgeFirst.target = s /\ TwoThirds(Members, s)
    /\ serving' = serving \cup {s}
    /\ UNCHANGED <<notices, sigs, signedBy, bridgeHost, relayHost>>

\* A faulty standby serves a log it made up, extending the base, with or without an exit taken.
FaultyServe(s) ==
    /\ s \in FaultySB /\ s \notin serving
    /\ serving' = serving \cup {s}
    /\ UNCHANGED <<notices, sigs, signedBy, bridgeHost, relayHost>>

\* Bridges follow the first notice's target once it serves the host.exit their replicas accept.
BridgesFollow ==
    /\ bridgeHost = None /\ BridgeIdx # {}
    /\ BridgeFirst.target \in serving /\ TwoThirds(Members, BridgeFirst.target)
    /\ bridgeHost' = BridgeFirst.target
    /\ UNCHANGED <<notices, sigs, signedBy, serving, relayHost>>

\* The relay follows its decided target on a proof of the target's log, which with RelayCertifies carries a certificate
\* that checks against the decided base note's state root.
RelayFollow ==
    /\ relayHost = None /\ RelayIdx # {}
    /\ RelayFirst.target \in serving
    /\ RelayCertifies => CertValid(RelayFirst.target, RelayFirst.root)
    /\ relayHost' = RelayFirst.target
    /\ UNCHANGED <<notices, sigs, signedBy, serving, bridgeHost>>

Next ==
    \/ \E m \in Members, t \in Standbys : HonestNotice(m, t)
    \/ \E m \in Members, n \in Notice : FaultyNotice(m, n)
    \/ \E m \in Members : HonestSign(m)
    \/ \E m \in Members, t \in Standbys : FaultySign(m, t)
    \/ \E s \in Standbys : HonestServe(s) \/ FaultyServe(s)
    \/ BridgesFollow
    \/ RelayFollow

Fairness ==
    /\ \A m \in Honest : WF_vars(\E t \in Standbys : HonestNotice(m, t)) /\ WF_vars(HonestSign(m))
    /\ \A s \in Standbys : WF_vars(HonestServe(s))
    /\ WF_vars(BridgesFollow) /\ WF_vars(RelayFollow)

Spec == Init /\ [][Next]_vars /\ Fairness

\* The relay follows only a target two-thirds of the true exit electorate signed for.
RelayCertified == relayHost # None => TwoThirds(Members, relayHost)
\* The relay and the bridges never follow different hosts for the tenure, and no two honest standbys serve it.
OneHostPerTenure ==
    /\ (relayHost # None /\ bridgeHost # None) => relayHost = bridgeHost
    /\ Cardinality(serving \ FaultySB) <= 1
Safety == TypeOK /\ RelayCertified /\ OneHostPerTenure

\* With honest standbys, the bridges leave the failed host, and the relay follows them there.
BridgesExit == <>(bridgeHost # None)
RelayFollows == <>(relayHost # None /\ relayHost = bridgeHost)

Symmetry == Permutations(Honest)
=============================================================================
