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
it also designs a witnessed relay mailbox against a relay that lies about order.

[red-team-review.md](red-team-review.md) records attacks on the review track, the rules-4 draws it builds on and work
allocation, run against the code, and what each changed.
