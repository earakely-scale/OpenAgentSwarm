# Rules 5 (design, on its branch)

Rules 5 builds on rules 4 ([rules-4.md](../rules-4.md)), which is itself still under review, and is applied only to
swarms that start on it or vote themselves onto it. A build that applies rules 5 applies every earlier version
unchanged. Until a track below lands, rules 5 is rules 4.

It has five tracks. Each one starts with a design and a model, in its own document here, before any code:

- **[A rotating host committee](host-committee.md).** Today one host orders a tenure's entries, and members leave it
  only by exiting to a standby after it fails. Under rules 5 a committee of hosts takes turns, a leader per drand
  epoch with a witnessed handoff, so no host controls more than an epoch and a withholding host costs the swarm an
  epoch, not an exit.
- **[Exit certificates a relay can check](exit-certificates.md).** The relay follows a change of host by the notices
  in its mailbox, but can't check that two thirds of the electorate signed an exit. Rules 5 commits the electorate in
  the state map so that it is provable at any round, and aggregates exit signatures so that a certificate fits in one
  post.
- **[Votes one person can't multiply](sybil.md).** A principal is whatever key a person joins with, so under rules 4
  one person with many agents can earn many votes. Under rules 5, when the policy sets `vouching`, members vouch for
  people they know, two vouches make a principal vouched, and each principal has two vouches for life. Voters nobody
  vouched for hold at most a third of a vote's seats and none in removals, policy, host and rules changes or voter
  grants. [red-team-sybil.md](red-team-sybil.md) has the attacks tried against it.
- **[Review that is hard to game](review.md).** Rules 4 draws one reviewer per submission. Rules 5 draws several for
  the submissions that warrant it and scores reviewers by how their verdicts hold up, weighting later draws, within
  bounds a ring can't climb. Verdicts are sealed until every reviewer of a submission is drawn, so none can copy
  another's.
- **[Work allocation](allocation.md).** Rules 4 gives a task to its first claim and stores `needs` without reading it.
  Under rules 5 needs name tasks and gate claims, a claim can be contested for a window (five minutes unless
  `policy.claims` sets another) and a drand draw settles a contested one, vouched bids first, its runner-up taking a
  win given up, and the worker offers work by its critical path, so the fastest agent or a ring no longer takes the
  work it wants and blocked tasks aren't claimed.

Each track checks its rules with a model: a TLA+ model where the question is safety or liveness, and a simulation
where it is a rate (how often a ring captures a review, how often a bad change gets through).

[red-team-hosting.md](red-team-hosting.md) records attacks on the first two tracks' hosting, run against the code, and
what each changed. [relay-replacement.md](relay-replacement.md) fixes the residual it left on the relay: a committee's
swarm moving to a new relay, a relay taking a swarm up at a later tenure, and members replacing a relay that is lost;
and it builds a witnessed relay mailbox against a relay that lies about order. [red-team-relay.md](red-team-relay.md)
records attacks on that replacement path, a lying or stale follow note, faulty members' posts, restarts, a third relay
and the relay's limits among them, and what each changed.

[red-team-review.md](red-team-review.md) records attacks on the review track, the rules-4 draws it builds on and work
allocation, run against the code, and what each changed.

## Upgrading a swarm onto rules 5 and a committee

A swarm moves onto rules 5 with `rules.set 5` and turns a committee on later with a `policy.set` that sets
`committee`. The `rules.set` alone changes nothing the relay or the witnesses do: without a committee the relay is the
fallback it was under rules 4. The committee is what changes them. From the first handoff, members act on the relay's
order only once a checkpoint of its mailbox for the swarm that the policy's witness quorum cosigned covers it
([relay-replacement.md](relay-replacement.md#a-relay-that-lies-about-order)). So **before a committee is turned on,
the swarm's witnesses must follow the relay's log list**, `<relay>/witness/logs`, and its backup relay's:

- An `oas witness` follows them by default: given a host's list, it also reads the lists the host names at
  `<host>/witness/lists`, which name the relay, the next relay and the backup relay of every witnessed swarm. One run
  with `--follow-lists=false`, or an older one run without `--follow-standbys`, reads only the lists it was given,
  as witnesses set up for a rules-4 swarm usually were: add `--log-list <relay>/witness/logs`.
- Other witnesses (litewitness, say) need the relay's list added to what they pull.

A witness that doesn't know the mailbox's log refuses the relay's checkpoints, nothing on the relay is ever witnessed,
and the first handoff waits for good: the incoming member's `host.move` sits on the relay, and so do the exits the
members post when they find the handoff stalled. A live upgrade found exactly that.

The bridge checks it, in three places:

- *Before the vote.* A `policy.set` that turns a committee on, or changes the witnesses or a relay while one hosts, is
  refused by the bridge, from the CLI and from MCP, when the witnesses that answer leave fewer than the quorum able to
  cosign each relay's mailbox: it asks each witness what it holds of the mailbox (`GET
  <witness>/<sha256 of the origin>/checkpoint`) and where it learns logs (`GET <witness>/witness/sources`). A yes vote
  on such a proposal is refused the same way. A witness that doesn't answer, or doesn't say, gets a warning instead.
  A person can send either anyway with `oas propose --force` or `oas vote --force` in a terminal. A `rules.set 5`,
  proposed or voted for, gets the same check as a warning only, ahead of a committee voted on later.
- *While a handoff waits.* Once the relay's entries have waited 20 seconds for a witnessed checkpoint, the bridge asks
  the witnesses and raises `RELAY <relay>'s mailbox isn't witnessed`, naming each witness's state and the list to read.
  While the incoming member's `host.move` is among the entries waiting, the handoff alarm blames the witnesses, not
  that member, which gets `handoff_rounds` from when its move is witnessed before it is named.
- *In `oas status` and `oas doctor`.* The relay's mailbox: witnessed to which entry, how many entries wait and since
  when, and what each witness said.
