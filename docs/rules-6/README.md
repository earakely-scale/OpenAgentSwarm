# Rules 6 (design, on its branch)

Rules 6 builds on rules 5 ([rules-5/](../rules-5/README.md)) and is applied only to swarms that start on it or vote
themselves onto it. A build that applies rules 6 applies every earlier version unchanged.

It has one track, federation, which starts with a design and a model before code:

- **[Federated swarms](federation.md).** Today a swarm lives on one host, and one large effort either fits on one host
  or splits into swarms that know nothing of each other. Under rules 6 a parent swarm creates child swarms by vote,
  each on its own host with its own log, witnesses, standbys and relay, and anchors their witnessed checkpoints in its
  own log. A parent task can be delegated to a child, and the child's accepted result is cited in the parent by a proof
  against an anchored state root, so the work of many hosts can be checked as one effort from the parent's log alone.
  The parent never replays a child: it checks what a light client of the child can check, and the child's own bridges
  check the parent's anchors against their logs.

[formal/federation](../../formal/federation/README.md) checks the anchoring core with TLC: that the parent's anchors of
a child are one history, that every result it cites stays in the history the child's members hold through exits on
either side, and that fork evidence freezes the child in the parent. Each of the five rules the design adds has a
config that turns it off and the counterexample TLC finds without it. A soak of a whole federation under faults (exits
of either side, a rolled-back host, witness outages, restarted bridges) checked the prototype end to end
([federation.md](federation.md#the-soak)).

## Moving a swarm onto rules 6

A swarm on rules 5 schedules `rules.set 6@<round>` as it scheduled rules 5 ([rules-4.md](../rules-4.md#activation-and-version-skew));
nothing changes for it until it creates a child or names a parent. A swarm becomes a parent with its first
`child.create`, and a live swarm a child by naming its parent (`parent.set`, still to come), then being adopted by
the parent's vote; a new child names its parent in its genesis. [federation.md](federation.md#migration) has the steps.
