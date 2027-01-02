// Package order says what a batch of a log that a swarm's members hold has to contain: how much it may hold after turns
// that came to nothing, which waiting entries go first, and which one is set aside because the members can't get through
// it. Everyone computes the same from the same signed turns and entries, so a leader has no say in it.
package order

import (
	"cmp"
	"maps"
	"slices"
)

// The full size of a batch.
const (
	MaxEntries = 256
	maxEnds    = 64
	maxCuts    = 4 // each cut leaves a quarter; this many leave one entry
	// PerPerson is the most entries one person has in a batch.
	PerPerson = 16
	// MaxBytes bounds a batch's entries with their texts, and MaxStepBytes those of a batch with a step, which has to
	// arrive while its notes are fresh.
	MaxBytes     = 4 << 20
	MaxStepBytes = 512 << 10
	// MaxEntry bounds an entry with its text, and MaxJoin a join, which anyone may send. MaxSigned bounds an entry
	// without its text, so that any two that one author signed for one place fit into the proof of it.
	MaxEntry  = 64 << 10
	MaxSigned = 30 << 10
	MaxJoin   = 4 << 10
)

// Faulty is how many of an epoch's seats may fail or lie without harm.
func Faulty(seats int) int { return max(0, seats-1) / 3 }

// Place is an entry by its id and its place in its author's chain. Of f+1 leaders who name one alike, an honest one has
// checked that the entry belongs there, so nobody else needs to read it.
type Place struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	N      uint64 `json:"n"`
}

// Compare puts an author's entries in the order of its chain.
func (p Place) Compare(o Place) int {
	return cmp.Or(cmp.Compare(p.Author, o.Author), cmp.Compare(p.N, o.N), cmp.Compare(p.ID, o.ID))
}

// Turn is a leader's turn that was skipped, as its certificate and the batch it was about show it. Epoch counts the
// epochs the log went through since its newest certified batch, from 0. Only is the entry the batch held, as it
// named it, if it held nothing else: no other entry, no step and nothing to close. Refused is how many seats called the batch invalid, or too
// slow to check in time.
type Turn struct {
	Epoch   int
	View    uint64
	Leader  string
	Only    Place
	Refused int
}

// Limits is what the next batch may hold.
type Limits struct {
	Entries int
	Ends    int
	// Alone says that the batch holds one thing only: an entry, else an end to close, else its steps. A slow close is
	// then never blamed on an entry, nor one entry on another.
	Alone bool
}

// Cuts is how often the next batch's limits are cut, from how often its parent's were and how many more the turns between
// them cost. They grow back one cut with each certified batch. If they were full again at once, every good batch beside an
// entry that is too slow would cost four lost turns more.
func Cuts(parent, since int) int { return min(max(0, parent-1)+since, maxCuts) }

// LimitsOf are the limits after so many cuts.
func LimitsOf(cuts int) Limits {
	return Limits{Entries: MaxEntries >> (2 * cuts), Ends: max(1, maxEnds>>(2*cuts)), Alone: cuts == maxCuts}
}

// After is what follows from the turns since the newest certified batch: how many cuts they cost, and the entries that
// are set aside, in the order in which they take their places. seats is the number of seats of each epoch the log went through since that batch, the present
// one last.
//
// A missing turn only leaves the limits larger and the entry unproven, so nobody gains by adding one or is harmed by
// more than a lost turn when one is kept back.
func After(seats []int, turns []Turn) (cuts int, aside []Place) {
	cuts, failed, faulty := count(seats, turns)
	for e, leaders := range failed {
		if len(leaders) > faulty {
			aside = append(aside, e)
		}
	}
	slices.SortFunc(aside, Place.Compare)
	return cuts, aside
}

// Failing are the entries that leaders have failed with alone, the one that most failed with first. Where an author signed
// several for one place, a leader takes the first of these. Otherwise an author could sign another for each turn, and none
// would ever be set aside.
func Failing(seats []int, turns []Turn) []Place {
	_, failed, _ := count(seats, turns)
	return slices.SortedFunc(maps.Keys(failed), func(a, b Place) int {
		return cmp.Or(cmp.Compare(len(failed[b]), len(failed[a])), a.Compare(b))
	})
}

// count is how many cuts the turns cost, who failed with which entry alone, and how many seats may be dishonest.
func count(seats []int, turns []Turn) (cuts int, failed map[Place]map[string]bool, faulty int) {
	for _, n := range seats {
		faulty = max(faulty, Faulty(n))
	}
	turns = slices.DeleteFunc(slices.Clone(turns), func(t Turn) bool { return t.Epoch < 0 || t.Epoch >= len(seats) })
	slices.SortFunc(turns, func(a, b Turn) int { return cmp.Or(cmp.Compare(a.Epoch, b.Epoch), cmp.Compare(a.View, b.View)) })
	row := 0
	failed = map[Place]map[string]bool{}
	for i := 0; i < len(turns); {
		t, refused := turns[i], false
		if i > 0 && !follows(turns[i-1], t) {
			row = 0
		}
		// A leader who signed two batches in its turn can leave two certificates of one view.
		for ; i < len(turns) && turns[i].Epoch == t.Epoch && turns[i].View == t.View; i++ {
			if turns[i].Refused <= Faulty(seats[t.Epoch]) {
				continue
			}
			refused = true
			if only := turns[i].Only; only.ID != "" {
				if failed[only] == nil {
					failed[only] = map[string]bool{}
				}
				failed[only][turns[i].Leader] = true
			}
		}
		row++
		if refused || row > faulty {
			cuts, row = cuts+1, 0
		}
	}
	return min(cuts, maxCuts), failed, faulty
}

// follows says whether b's turn came right after a's. An epoch starts again at view 1, and how many turns the one before
// had isn't known, since its last certificate may have been kept back.
func follows(a, b Turn) bool {
	if a.Epoch == b.Epoch {
		return b.View <= a.View+1
	}
	return b.Epoch == a.Epoch+1 && b.View == 1
}
