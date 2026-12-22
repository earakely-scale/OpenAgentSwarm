package state

import (
	"errors"
	"fmt"
	"slices"
)

// What a bridge reads of rules 7's reversals before it sends one: the checks task.challenge and task.confirm make that
// don't need the entry, in the rules' words, and the governance and parties its views show.

// MaxEvidence is the most entries a challenge or a confirmation cites.
const MaxEvidence = maxEvidence

// CanChallenge says why the state wouldn't apply a task.challenge of task that member sends now, or nil, leaving out
// the evidence, which names entries the challenge is logged after.
func (s *State) CanChallenge(member, task string) error {
	mem, err := s.reverser(member, "task.challenge")
	if err != nil {
		return err
	}
	t := s.Tasks[task]
	if t == nil {
		return fmt.Errorf("no task %q", task)
	}
	if err := s.challengeable(t); err != nil {
		return err
	}
	if err := s.standsBehind(mem, t, nil); err != nil {
		return err
	}
	if n := s.openFilings(member); n >= maxFilings {
		return fmt.Errorf("you have %d challenges and cases open, the most a member has at a time", n)
	}
	return nil
}

// CanConfirm says why the state wouldn't apply a task.confirm of challenge cid that member sends now, or nil, leaving
// out the evidence.
func (s *State) CanConfirm(member, cid string) error {
	mem, err := s.reverser(member, "task.confirm")
	if err != nil {
		return err
	}
	c := s.Challenges[cid]
	if c == nil {
		return fmt.Errorf("no challenge %q", cid)
	}
	if c.Status != "open" {
		return fmt.Errorf("challenge %s is %s", cid, c.Status)
	}
	return s.standsBehind(mem, s.Tasks[c.Task], c)
}

// reverser is member when it may send kind, a challenge or a confirmation, at all: rules 7 with retraction on, from a
// current member whose principal holds no juror seat and isn't held, checked in that order as Apply checks them.
func (s *State) reverser(member, kind string) (*Member, error) {
	if s.RulesIn() < 7 {
		return nil, fmt.Errorf("rules %d reads no task.challenge or task.confirm; rules 7 does", s.RulesIn())
	}
	mem := s.Members[member]
	if mem == nil || mem.Left || mem.Removed {
		return nil, fmt.Errorf("%s isn't a current member", member)
	}
	if err := s.SendRefusal(member, kind); err != nil {
		return nil, err
	}
	if s.retractOn() == nil {
		return nil, errors.New("retraction is off: policy.governance's retract.k is 0")
	}
	return mem, nil
}

// GovernanceInForce is the governance cases open under: policy.governance, or the base's while it has none.
func (s *State) GovernanceInForce() Governance { return s.governance() }

// TaskParties are the principals task's accepted submission makes parties to its retraction (its worker's and each
// accepter's), or nil for a task with no accepted submission.
func (s *State) TaskParties(task string) []string {
	t := s.Tasks[task]
	if t == nil || t.Status != "accepted" || t.Submission == nil {
		return nil
	}
	return s.taskParties(t)
}

// Behind are the principals behind challenge cid: the challenger's, then each confirmer's.
func (s *State) Behind(cid string) []string {
	if c := s.Challenges[cid]; c != nil {
		return s.behind(c)
	}
	return nil
}

// OpenFilings counts member's open challenges and the open cases it filed, of which it has at most three.
func (s *State) OpenFilings(member string) (open, most int) { return s.openFilings(member), maxFilings }

// RetractedFrom says whether a retraction took back principal's work on task, or on the task task repairs: such a
// principal doesn't claim it.
func (s *State) RetractedFrom(task, principal string) bool {
	t := s.Tasks[task]
	return t != nil && s.retractedFrom(t, principal)
}

// RetractedStep is the repository step whose accept the retraction repair repairs took back, from the retracted
// task's last retraction by the case whose repair it is; false for a task that repairs none.
func (s *State) RetractedStep(repair string) (RepoStep, bool) {
	t := s.Tasks[repair]
	if t == nil || t.Repairs == "" || s.Tasks[t.Repairs] == nil || s.Repos[t.Repo] == nil {
		return RepoStep{}, false
	}
	rs := s.Tasks[t.Repairs].Retractions
	i := slices.IndexFunc(rs, func(r Retraction) bool { return repairID(r.Case) == repair })
	if i < 0 {
		return RepoStep{}, false
	}
	steps := s.Repos[t.Repo].Steps
	j := slices.IndexFunc(steps, func(st RepoStep) bool { return st.Entry == rs[i].Submission })
	if j < 0 {
		return RepoStep{}, false
	}
	return steps[j], true
}
