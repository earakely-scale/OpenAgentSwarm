package agree

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// record is everything this seat has signed in the epoch since its floor. Each signature is in it, on the disk, before
// anyone gets it, so the seat never signs two different things after a crash.
type record struct {
	// Number counts the signatures. The same number beside the record shows when a backup brought an old record back.
	Number uint64 `json:"number"`
	EpochName
	// Floor is the newest final view it knew. It signs nothing in that view or below any more.
	Floor  uint64        `json:"floor"`
	Signed []Signed      `json:"signed"`
	Led    map[uint64]ID `json:"led"`
	// Soon says that it joined since everyone was there, and not since the log had stood still for long enough.
	Soon bool `json:"soon,omitempty"`
}

const recordFile = "record"

// NewRecord is the empty record of a key, under its name on the disk. It is saved when the key is made, before anyone hears of
// the key. So a key without a record has lost it, and signs nothing any more.
func NewRecord() (name string, data []byte) {
	r := record{}
	return recordFile, r.bytes()
}

// errOld says that the record isn't the newest.
var errOld = errors.New("its signing record is older than what it has signed")

// loadRecord reads the record.
func loadRecord(e EpochName, disk map[string][]byte, raised uint64) (record, error) {
	r := record{EpochName: e, Led: map[uint64]ID{}}
	b, ok := disk[recordFile]
	if !ok {
		return r, errors.New("its signing record is gone")
	}
	r.EpochName = EpochName{}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("its signing record can't be read: %w", err)
	}
	switch {
	case r.EpochName == (EpochName{}) && r.Number == 0:
		r.EpochName = e
	case r.EpochName.Swarm == e.Swarm && r.EpochName.Number < e.Number: // that epoch is over, with all it signed there
		r = record{EpochName: e, Number: r.Number}
	}
	if r.EpochName != e {
		return r, errors.New("its signing record is of another epoch")
	}
	if r.Led == nil {
		r.Led = map[uint64]ID{}
	}
	if r.Number < raised {
		return r, errOld
	}
	return r, nil
}

// at is what it signed of a kind in a view.
func (r *record) at(k Kind, view uint64) (Signed, bool) { return r.find(k, view, 0) }

// in is what it signed of a kind in an attempt to go on without the rest.
func (r *record) in(k Kind, attempt uint64) (Signed, bool) { return r.find(k, 0, attempt) }

func (r *record) find(k Kind, view, attempt uint64) (Signed, bool) {
	i := slices.IndexFunc(r.Signed, func(s Signed) bool { return s.Kind == k && s.View == view && s.Attempt == attempt })
	if i < 0 {
		return Signed{}, false
	}
	return r.Signed[i], true
}

// joined says whether it gave the epoch up, to go on without the rest. That can't be undone.
func (r *record) joined() bool {
	_, ok := r.at(Joins, 0)
	return ok
}

// attempt is the newest it signed anything in.
func (r *record) attempt() (a uint64) {
	for _, s := range r.Signed {
		a = max(a, s.Attempt)
	}
	return a
}

// highest is the newest view it signed anything in.
func (r *record) highest() uint64 {
	v := r.Floor
	for _, s := range r.Signed {
		v = max(v, s.View)
	}
	for w := range r.Led {
		v = max(v, w)
	}
	return v
}

// allows is the heart of the agreement: one vote and one final in a view, never both a final and a skip, and no vote or
// skip in a view below one it has signed in.
func (r *record) allows(s Signed) bool {
	if r.went() {
		return false
	}
	if s.onward() {
		return r.allowsOn(s)
	}
	if s.View <= r.Floor || r.joined() {
		return false
	}
	had, ok := r.at(s.Kind, s.View)
	switch s.Kind {
	case Vote:
		return !ok && s.View >= r.highestVoteOrSkip()
	case Final:
		_, skipped := r.at(Skip, s.View)
		return !ok && !skipped
	case Skip:
		// A seat that saw nothing may say so again once it has seen the batch.
		_, final := r.at(Final, s.View)
		return !final && (!ok || had.Saw == Nothing && s.Saw != Nothing) && s.View >= r.highestVoteOrSkip()
	case Here:
		_, skipped := r.at(Skip, s.View)
		return !skipped && (!ok || s.Round > had.Round)
	}
	return false
}

// allowsOn is the same for attempts, and for a seat that goes on alone: one of each kind, all for one start, nothing but a vote after a skip, and a final only
// for what it said that it holds.
func (r *record) allowsOn(s Signed) bool {
	if s.Kind == Alone {
		return true
	}
	if s.Kind == Joins || s.Kind == Moves {
		_, had := r.at(s.Kind, 0)
		return !had && !r.joined()
	}
	if _, had := r.in(s.Kind, s.Attempt); had || !r.joined() {
		return false
	}
	_, skipped := r.in(Skip, s.Attempt)
	voted, votes := r.in(Vote, s.Attempt)
	held, holds := r.in(Holds, s.Attempt)
	switch s.Kind {
	case Starts:
		return s.Attempt >= r.attempt()
	case Vote, Skip:
		newest := uint64(0)
		for _, t := range r.Signed {
			if t.Kind == Vote || t.Kind == Skip {
				newest = max(newest, t.Attempt)
			}
		}
		return s.Attempt >= newest && !holds
	case Holds:
		return !skipped && (!votes || voted.Batch == s.Batch)
	case Final:
		return holds && held.Batch == s.Batch
	}
	return false
}

func (r *record) highestVoteOrSkip() (v uint64) {
	for _, s := range r.Signed {
		if s.Kind == Vote || s.Kind == Skip {
			v = max(v, s.View)
		}
	}
	return v
}

// add puts a signature into the record. A seat's newest skip and note of a view stand for the ones before.
func (r *record) add(s Signed) {
	if i := slices.IndexFunc(r.Signed, func(t Signed) bool { return s.Kind == t.Kind && s.View == t.View && s.Attempt == t.Attempt }); i >= 0 {
		r.Signed[i] = s
	} else {
		r.Signed = append(r.Signed, s)
	}
	r.Number++
}

// knows says whether the record accounts for a signature that someone shows as this seat's.
func (r *record) knows(s Signed) bool {
	if s.onward() {
		had, ok := r.in(s.Kind, s.Attempt)
		return ok && had.same(s)
	}
	if s.View <= r.Floor {
		return true
	}
	had, ok := r.at(s.Kind, s.View)
	switch s.Kind {
	case Skip:
		return ok && (had.same(s) || s.Saw == Nothing)
	case Here:
		return ok && s.Round <= had.Round
	}
	return ok && had.same(s)
}

// raise forgets what a final view has settled. What it signed in that view stays, so that others can still be given it.
func (r *record) raise(view uint64) {
	r.Floor = view
	r.Signed = slices.DeleteFunc(r.Signed, func(s Signed) bool { return s.View < view && !s.onward() })
	for v := range r.Led {
		if v <= view {
			delete(r.Led, v)
		}
	}
}

func (r *record) bytes() []byte {
	b, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	return b
}

// Moved is a seat key's record for a computer that left one log for another: nothing that it signed since the two parted, in
// the epoch given, counts in the other one. Every signature names its epoch by where that began, so the key may sign in the
// later epochs of both. What it signed in the epoch that both have it no longer knows, so it signs nothing more in that one.
// It mustn't sign in the log it left any more, whose record the program keeps beside this one.
func Moved(data []byte, parted EpochName) ([]byte, error) {
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("its signing record can't be read: %w", err)
	}
	if r.EpochName.Number <= parted.Number {
		return data, nil
	}
	m := record{EpochName: parted, Number: r.Number, Signed: []Signed{{Kind: Alone}}, Led: map[uint64]ID{}}
	return m.bytes(), nil
}
