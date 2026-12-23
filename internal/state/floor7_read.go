package state

import (
	"encoding/json"
	"fmt"
	"slices"
)

// What a bridge reads of rules 7's checker floor before it sends an accept or checks a step: the paths
// policy.governance.protected names for a repository, the permit a task holds, and whether a checker.permit would open.

// Floor is the paths policy.governance.protected names for repo under rules 7, as given; nil before rules 7 and for a
// repository it names none of. A repository's floor is these and the paths its base's check declaration protects.
func (s *State) Floor(repo string) []string {
	if s.RulesIn() < 7 {
		return nil
	}
	return slices.Clone(s.governance().Protected[repo])
}

// StepFloor is the checker floor a bridge judges repo's accepted step against: the floor now, or none for a step
// submitted before a governance.set last changed the repository's floor (floor_at). That step may have been accepted,
// and judged by the bridges up then, under another floor, so one rebuilding later judges it against its declaration
// alone.
func (s *State) StepFloor(repo string, step RepoStep) []string {
	if r := s.Repos[repo]; r != nil && step.Entry < r.FloorAt {
		return nil
	}
	return s.Floor(repo)
}

// PermitOf is the checker.permit whose permit task holds on repo, which its next accepted step uses; "" for none.
func (s *State) PermitOf(repo, task string) string {
	if r := s.Repos[repo]; r != nil {
		if p := r.permit(task); p != nil {
			return p.Proposal
		}
	}
	return ""
}

// PermitValue is a checker.permit's value for task on repo.
func PermitValue(repo, task string) string {
	raw, _ := json.Marshal(checkerPermit{Repo: repo, Task: task})
	return string(raw)
}

// CanPermit says why the state wouldn't open a checker.permit of task on repo now, or nil, leaving out who proposes it
// and their person's signature: rules before 7, then the value's checks in the order Apply makes them.
func (s *State) CanPermit(repo, task string) error {
	if s.RulesIn() < 7 {
		return fmt.Errorf("change type %q is not supported", "checker.permit")
	}
	return s.checkPermit(PermitValue(repo, task))
}

// PermitTarget is the repository and task a checker.permit's value names, read as the rules read it; "", "" for a
// value they would refuse the shape of.
func PermitTarget(value string) (repo, task string) {
	var v checkerPermit
	if readValue(value, &v) != nil {
		return "", ""
	}
	return v.Repo, v.Task
}
