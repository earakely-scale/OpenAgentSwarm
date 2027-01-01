package state

import "errors"

// A replica that applies entries before their batch is final may have to take back several batches, newest first. Each
// open batch holds one undo log for all its entries: a kept entry's own undo log (change.go) is folded into it, and the
// oldest copy of an object is the one that counts.

// ErrNoBatch is the error for undoing or settling more batches than are open.
var ErrNoBatch = errors.New("no such open batch")

// OpenBatch starts a batch. The entries applied with ApplyTx, or Tentative and Keep, from here to the next OpenBatch
// belong to it. Apply alone records nothing, so it must not be used while a batch is open.
func (s *State) OpenBatch() {
	u := &undo{fields: *s, saved: map[any]bool{}}
	u.fields.batches = nil // or each batch would keep every one before it, settled or not, in memory
	s.batches = append(s.batches, u)
}

// OpenBatches is how many batches can still be undone.
func (s *State) OpenBatches() int { return len(s.batches) }

// UndoBatches takes back the newest n open batches, leaving the state exactly as it was when the oldest of them opened.
func (s *State) UndoBatches(n int) error {
	if n < 0 || n > len(s.batches) || s.undo != nil {
		return ErrNoBatch
	}
	for ; n > 0; n-- {
		last := len(s.batches) - 1
		open, u := s.batches[:last], s.batches[last]
		s.restore(u)
		open[:last+1][last] = nil
		s.batches = open
	}
	return nil
}

// SettleBatches makes the oldest n open batches final: they can't be undone any more.
func (s *State) SettleBatches(n int) error {
	if n < 0 || n > len(s.batches) {
		return ErrNoBatch
	}
	s.batches = append([]*undo(nil), s.batches[n:]...)
	return nil
}

// fold adds a kept entry's undo log to the batch's.
func (u *undo) fold(e *undo) {
	for _, x := range e.members {
		if u.first(x.p) {
			u.members = append(u.members, x)
		}
	}
	for _, x := range e.tasks {
		if u.first(x.p) {
			u.tasks = append(u.tasks, x)
		}
	}
	for _, x := range e.proposals {
		if u.first(x.p) {
			u.proposals = append(u.proposals, x)
		}
	}
	for _, x := range e.repos {
		if u.first(x.p) {
			u.repos = append(u.repos, x)
		}
	}
	for _, x := range e.records {
		if u.first(x.p) {
			u.records = append(u.records, x)
		}
	}
	u.keys = append(u.keys, e.keys...)
}
