// Package order says what a batch of a log that a swarm's members hold has to contain: how much it may hold after turns
// that came to nothing, which waiting entries go first, and which one is set aside because the members can't get through
// it. Everyone computes the same from the same signed turns and entries, so a leader has no say in it.
package order

import (
	"cmp"
	"slices"
)

// The full size of a batch.
const (
	maxEntries = 256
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

// After is what follows from the turns since the newest certified batch: the next batch's limits, and the entries that
// are set aside, sorted by id. seats is the number of seats of each epoch the log went through since that batch, the present
// one last.
//
// A missing turn only leaves the limits larger and the entry unproven, so nobody gains by adding one or is harmed by
// more than a lost turn when one is kept back.
func After(seats []int, turns []Turn) (Limits, []Place) {
	faulty := 0
	for _, n := range seats {
		faulty = max(faulty, Faulty(n))
	}
	turns = slices.DeleteFunc(slices.Clone(turns), func(t Turn) bool { return t.Epoch < 0 || t.Epoch >= len(seats) })
	slices.SortFunc(turns, func(a, b Turn) int { return cmp.Or(cmp.Compare(a.Epoch, b.Epoch), cmp.Compare(a.View, b.View)) })
	cuts, row := 0, 0
	failed := map[Place]map[string]bool{}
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
	var aside []Place
	for e, leaders := range failed {
		if len(leaders) > faulty {
			aside = append(aside, e)
		}
	}
	slices.SortFunc(aside, func(a, b Place) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Author, b.Author), cmp.Compare(a.N, b.N))
	})
	cuts = min(cuts, maxCuts)
	return Limits{Entries: maxEntries >> (2 * cuts), Ends: max(1, maxEnds>>(2*cuts)), Alone: cuts == maxCuts}, aside
}

// follows says whether b's turn came right after a's. An epoch starts again at view 1, and how many turns the one before
// had isn't known, since its last certificate may have been kept back.
func follows(a, b Turn) bool {
	if a.Epoch == b.Epoch {
		return b.View <= a.View+1
	}
	return b.Epoch == a.Epoch+1 && b.View == 1
}
