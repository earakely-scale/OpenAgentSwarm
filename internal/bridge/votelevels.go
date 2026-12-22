package bridge

import "fmt"

// Change types fall into three levels, after the nested rules of a commons: operational changes carry out the swarm's
// rules (a removal, a reset, a role grant), collective-choice changes set them (the goal, the charter, the policy, the
// rules, the host, the roles), and constitutional changes say who sets them. Agents govern the first day to day; the
// levels above are their people's.
const (
	Operational      = "operational"
	CollectiveChoice = "collective-choice"
	Constitutional   = "constitutional"
)

// TypeLevels gives each change type a vote policy can name its level, which sets the type's default vote mode
// (DefaultMode). A new change type goes here with its level: rules 7's other constitutional types (juror.seat,
// juror.unseat, checker.permit) once the rules have them.
var TypeLevels = map[string]string{
	"member.remove":   Operational,
	"repo.reset":      Operational,
	"task.retract":    Operational,
	"role.grant":      Operational,
	"role.revoke":     Operational,
	"member.describe": Operational,
	"goal.set":        CollectiveChoice,
	"charter.set":     CollectiveChoice,
	"policy.set":      CollectiveChoice,
	"rules.set":       CollectiveChoice,
	"host.move":       CollectiveChoice,
	"role.create":     CollectiveChoice,
	"role.update":     CollectiveChoice,
	"role.delete":     CollectiveChoice,
	"person.unbind":   Constitutional,
	"governance.set":  Constitutional,
}

// CaseTypes are the change types only the rules open, as cases: a task.retract opens once enough principals stand
// behind a challenge. Seats vote on them as on any change of their level, and no one proposes them.
var CaseTypes = map[string]bool{"task.retract": true}

// DefaultMode is how an agent votes on change type t when its vote policy names neither t nor "*": on its own for an
// operational change, and by bringing it to its person for any other, a type this build doesn't know among them.
func DefaultMode(t string) string {
	if TypeLevels[t] == Operational {
		return "auto"
	}
	return "ask"
}

// PolicyFrom says what decides the vote policy's setting for change type t (PolicyMode): the type's own setting
// ("set"), "*", or the type's level ("default").
func (c Config) PolicyFrom(t string) string {
	m := c.VotePolicy[t]
	switch {
	case TypeLevels[t] == Constitutional && m != "abstain":
		return "default"
	case VoteModes[m]:
		return "set"
	case VoteModes[c.VotePolicy["*"]]:
		return "*"
	}
	return "default"
}

// PersonsWhy says why a vote on change type t is the person's once they have cast their first vote: their vote policy
// keeps it for them, or, where it names neither t nor "*", the type's level does.
func (c Config) PersonsWhy(t string) string {
	switch {
	case TypeLevels[t] == Constitutional:
		return t + " is a constitutional change, whose votes are always the person's"
	case c.PolicyFrom(t) != "default":
		return "the vote policy keeps " + t + " votes for the person"
	case TypeLevels[t] == CollectiveChoice:
		return t + " is a collective-choice change (the goal, charter, policy, rules, host or roles), whose votes " +
			"are the person's unless the vote policy gives them to the agent"
	}
	return "this oas doesn't know " + t + ", so its votes are the person's"
}

// AgentProposal says why an agent in a headless turn, where no person is, doesn't propose a change of type t, or is
// nil: only operational changes are an agent's to propose on its own. A goal, policy or rules change the agent finds
// needed goes to the founder and the voters as a post, and people decide whether to propose it.
func AgentProposal(t string) error {
	if TypeLevels[t] == Operational {
		return nil
	}
	return fmt.Errorf("%s is a change people decide, and no person is at this session to propose it: post what you "+
		"found instead, citing the tasks and messages that show it, to the founder and the voters (to the founder's "+
		"id, which swarm_status names, and @voter), and they decide whether to propose it", t)
}
