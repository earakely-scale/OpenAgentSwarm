package state

import (
	"fmt"
	"maps"
	"slices"
)

// What a bridge reads of rules 7's auditors before it offers work or sends an audit: who audits, through which role,
// the checks task.audit makes that don't need the entry, in the rules' words, and the audits its views show.

// Auditors are the current agents holding, finally, a role whose permissions include audit, sorted: rules 7's
// auditors.
func (s *State) Auditors() []string { return s.auditors() }

// AuditRole is the first role, by name, that makes principal an auditor's, and the agent of principal holding it; ""
// for none. While it names one, the rules refuse a claim or a submission from any of principal's agents.
func (s *State) AuditRole(principal string) (role, agent string) { return s.auditRole(principal) }

// AuditorRole is the first role, by name, whose permissions include audit that agent holds finally; "" for none.
func (s *State) AuditorRole(agent string) string {
	if s.RulesIn() < 7 {
		return ""
	}
	for _, name := range slices.Sorted(maps.Keys(s.Roles)) {
		r := s.Roles[name]
		if !slices.Contains(r.Permissions, auditPermission) {
			continue
		}
		for _, h := range r.Holders {
			if p := s.Proposals[h.Proposal]; h.Member == agent && p != nil && p.Status == "applied" {
				return name
			}
		}
	}
	return ""
}

// Open says whether audit a is drawn and not yet answered or lapsed.
func (a *TaskAudit) Open() bool { return a.open() }

// CanAudit says why the state wouldn't apply a task.audit of task that member sends now, or nil, leaving out its
// result and evidence: rules before 7, a member gone, a juror's or a held principal's agent, a task with no open
// audit, and an audit drawn to another agent, checked in that order as Apply checks them.
func (s *State) CanAudit(member, task string) error {
	if s.RulesIn() < 7 {
		return fmt.Errorf("rules %d reads no task.audit; rules 7 does", s.RulesIn())
	}
	mem := s.Members[member]
	if mem == nil || mem.Left || mem.Removed {
		return fmt.Errorf("%s isn't a current member", member)
	}
	if err := s.SendRefusal(member, "task.audit"); err != nil {
		return err
	}
	t := s.Tasks[task]
	if t == nil {
		return fmt.Errorf("no task %q", task)
	}
	switch au := t.Audit; {
	case !au.open():
		return fmt.Errorf("task %s has no open audit", t.ID)
	case au.Auditor != mem.ID:
		return fmt.Errorf("task %s's audit was drawn to %s, not %s", t.ID, au.Auditor, mem.ID)
	}
	return nil
}
