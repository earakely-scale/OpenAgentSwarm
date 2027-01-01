package state

import (
	"maps"
	"slices"
)

// Apply changes the state in place. Every write to a member, task, proposal or repository goes through one of the
// touch functions below first, and every new map entry through an insert function. That is what lets ApplyTx undo a
// rejected entry without copying the whole state (it keeps the state's fields and a copy of each object before its
// first change), and lets Root re-encode only the objects that changed since it last ran.
//
// The copy of an object gets copies of its slices and maps, so nothing the entry does to the object afterwards (an
// append into spare capacity after a cut, a vote) can reach it. The state's own slices are kept as they were: Apply
// only appends to them, cuts them from the front, or replaces them, none of which writes inside what they were. The
// state's own maps under rules 4 (Roles, Delegates, the policy's Windows) are replaced with changed copies, never
// changed in place, so the copy of the state's fields keeps the old ones.

// undo is what ApplyTx needs to put the state back as it was before an entry.
type undo struct {
	fields    State
	saved     map[any]bool
	members   []savedMember
	tasks     []savedTask
	proposals []savedProposal
	repos     []savedRepo
	records   []savedRecord
	keys      []string
}

type savedMember struct {
	p     *Member
	was   Member
	added bool
}

type savedTask struct {
	p     *Task
	was   Task
	added bool
}

type savedProposal struct {
	p     *Proposal
	was   Proposal
	added bool
}

type savedRepo struct {
	p     *Repo
	was   Repo
	added bool
}

type savedRecord struct {
	principal string
	p         *ReviewRecord
	was       ReviewRecord
	added     bool
}

// first reports whether p is changed for the first time in this entry (and so must be saved).
func (u *undo) first(p any) bool {
	if u == nil || u.saved[p] {
		return false
	}
	u.saved[p] = true
	return true
}

func (s *State) touchMember(m *Member) {
	s.cache.changed(byMember, m.ID)
	if s.undo.first(m) {
		was := *m
		was.Roles, was.Credits, was.Vouchers = slices.Clone(m.Roles), slices.Clone(m.Credits), slices.Clone(m.Vouchers)
		was.Profile.Skills = slices.Clone(m.Profile.Skills)
		s.undo.members = append(s.undo.members, savedMember{p: m, was: was})
	}
}

func (s *State) touchTask(t *Task) {
	s.cache.changed(byTask, t.ID)
	if s.undo.first(t) {
		was := *t
		was.Needs, was.Retractions = slices.Clone(t.Needs), slices.Clone(t.Retractions)
		s.undo.tasks = append(s.undo.tasks, savedTask{p: t, was: was})
	}
}

func (s *State) touchProposal(p *Proposal) {
	s.cache.changed(byProposal, p.ID)
	if s.undo.first(p) {
		was := *p
		was.Votes, was.Electorate = maps.Clone(p.Votes), slices.Clone(p.Electorate)
		was.Dormant, was.Objections = slices.Clone(p.Dormant), slices.Clone(p.Objections)
		was.Third, was.PersonSeats = slices.Clone(p.Third), slices.Clone(p.PersonSeats)
		was.Preconditions, was.Signed = maps.Clone(p.Preconditions), maps.Clone(p.Signed)
		was.Parties, was.Evidence = slices.Clone(p.Parties), slices.Clone(p.Evidence)
		s.undo.proposals = append(s.undo.proposals, savedProposal{p: p, was: was})
	}
}

func (s *State) touchRepo(r *Repo) {
	s.cache.changed(byRepo, r.Name)
	if s.undo.first(r) {
		was := *r
		was.Steps, was.Resets, was.Owes = slices.Clone(r.Steps), slices.Clone(r.Resets), slices.Clone(r.Owes)
		was.Permits = slices.Clone(r.Permits)
		s.undo.repos = append(s.undo.repos, savedRepo{p: r, was: was})
	}
}

// touchRecord marks a principal's rules-5 record, which holds no slices or maps, before a change.
func (s *State) touchRecord(principal string, r *ReviewRecord) {
	s.cache.changed(byRecord, principal)
	if s.undo.first(r) {
		s.undo.records = append(s.undo.records, savedRecord{principal: principal, p: r, was: *r})
	}
}

// The insert functions add a new entry; undoing it deletes the entry again.

func (s *State) insertMember(m *Member) {
	s.Members[m.ID] = m
	s.cache.added(byMember, m.ID)
	if s.undo.first(m) {
		s.undo.members = append(s.undo.members, savedMember{p: m, added: true})
	}
}

func (s *State) insertKey(key, member string) {
	s.Keys[key] = member
	s.cache.keysChanged()
	if s.undo != nil {
		s.undo.keys = append(s.undo.keys, key)
	}
}

func (s *State) insertTask(t *Task) {
	s.Tasks[t.ID] = t
	s.cache.added(byTask, t.ID)
	if s.undo.first(t) {
		s.undo.tasks = append(s.undo.tasks, savedTask{p: t, added: true})
	}
}

func (s *State) insertProposal(p *Proposal) {
	s.Proposals[p.ID] = p
	s.cache.added(byProposal, p.ID)
	if s.undo.first(p) {
		s.undo.proposals = append(s.undo.proposals, savedProposal{p: p, added: true})
	}
}

func (s *State) insertRepo(r *Repo) {
	if s.Repos == nil {
		s.Repos = map[string]*Repo{}
	}
	s.Repos[r.Name] = r
	s.cache.added(byRepo, r.Name)
	if s.undo.first(r) {
		s.undo.repos = append(s.undo.repos, savedRepo{p: r, added: true})
	}
}

func (s *State) insertRecord(principal string, r *ReviewRecord) {
	if s.Records == nil {
		s.Records = map[string]*ReviewRecord{}
	}
	s.Records[principal] = r
	s.cache.added(byRecord, principal)
	if s.undo.first(r) {
		s.undo.records = append(s.undo.records, savedRecord{principal: principal, p: r, added: true})
	}
}

// begin starts recording an entry's changes.
func (s *State) begin() {
	s.undo = &undo{fields: *s, saved: map[any]bool{}}
}

// commit keeps the entry's changes, and hands its undo log to the open batch, if there is one (batches.go).
func (s *State) commit() {
	if n := len(s.batches); n > 0 && s.undo != nil {
		s.batches[n-1].fold(s.undo)
	}
	s.undo = nil
}

// rollback puts back the state's fields and every object the entry changed, and deletes what it added, marking each
// for Root to encode again.
func (s *State) rollback() { s.restore(s.undo) }

func (s *State) restore(u *undo) {
	*s = u.fields // the maps are the same maps; the slices and pointers are the ones the state had
	for _, x := range u.members {
		if x.added {
			delete(s.Members, x.p.ID)
			s.cache.added(byMember, x.p.ID)
		} else {
			*x.p = x.was
			s.cache.changed(byMember, x.p.ID)
		}
	}
	for _, x := range u.tasks {
		if x.added {
			delete(s.Tasks, x.p.ID)
			s.cache.added(byTask, x.p.ID)
		} else {
			*x.p = x.was
			s.cache.changed(byTask, x.p.ID)
		}
	}
	for _, x := range u.proposals {
		if x.added {
			delete(s.Proposals, x.p.ID)
			s.cache.added(byProposal, x.p.ID)
		} else {
			*x.p = x.was
			s.cache.changed(byProposal, x.p.ID)
		}
	}
	for _, x := range u.repos {
		if x.added {
			delete(s.Repos, x.p.Name)
			s.cache.added(byRepo, x.p.Name)
		} else {
			*x.p = x.was
			s.cache.changed(byRepo, x.p.Name)
		}
	}
	for _, x := range u.records {
		if x.added {
			delete(s.Records, x.principal)
			s.cache.added(byRecord, x.principal)
		} else {
			*x.p = x.was
			s.cache.changed(byRecord, x.principal)
		}
	}
	for _, k := range u.keys {
		delete(s.Keys, k)
	}
	if len(u.keys) > 0 {
		s.cache.keysChanged()
	}
}
