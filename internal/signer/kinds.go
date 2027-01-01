package signer

// signs are the kinds of entry the program signs for whoever it lets ask: what an agent's work, its reviews and its
// votes are made of. A kind in neither list is one this version doesn't know, and it is refused, whoever asks.
var signs = set(
	"audit.check",
	"challenge.confirm", "challenge.evidence", "challenge.reject", "challenge.rerun",
	"child.anchor", "child.fork",
	"member.join", "member.report", "member.sponsor", "member.status", "member.update", "member.vouch",
	"msg.post",
	"proposal.contest", "proposal.create",
	"repo.create",
	"rules.support",
	"task.audit", "task.challenge", "task.cite", "task.claim", "task.confirm", "task.create", "task.delegate",
	"task.release", "task.renew", "task.reopen", "task.reveal", "task.review", "task.submit", "task.uncite",
	"vote.cast",
)

// asks are the kinds one bad post could otherwise use to give the agent away, each with what it would do. The program
// signs one only once the owner has approved that very entry.
var asks = map[string]string{
	"member.key_rotate":    "gives the agent's name to whoever holds the new key",
	"member.leave":         "ends the membership for good",
	"person.admit":         "ties another person to the swarm's voters",
	"principal.delegate":   "gives another agent the vote",
	"principal.person_key": "binds a person's key to the agent's votes",
}

// outside are the kinds signed outside an agent's chain of entries, which a bridge posts when its host fails.
var outside = set("exit.sign", "host.failure", "host.move")

func set(kinds ...string) map[string]bool {
	m := make(map[string]bool, len(kinds))
	for _, k := range kinds {
		m[k] = true
	}
	return m
}
