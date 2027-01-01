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
)

// Faulty is how many of an epoch's seats may fail or lie without harm.
func Faulty(seats int) int { return max(0, seats-1) / 3 }

// Turn is a leader's turn that was skipped, as its certificate and the batch it was about show it. Epoch counts the
// epochs the log went through since its newest certified batch, from 0. Only is the entry the batch held if it held
// nothing else: no other entry, no step and nothing to close. Refused is how many seats called the batch invalid, or too
// slow to check in time.
type Turn struct {
	Epoch   int
	View    uint64
	Leader  string
	Only    string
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
// are set aside, sorted. seats is the number of seats of each epoch the log went through since that batch, the present
// one last.
//
// A missing turn only leaves the limits larger and the entry unproven, so nobody gains by adding one or is harmed by
// more than a lost turn when one is kept back.
func After(seats []int, turns []Turn) (Limits, []string) {
	faulty := 0
	for _, n := range seats {
		faulty = max(faulty, Faulty(n))
	}
	turns = slices.DeleteFunc(slices.Clone(turns), func(t Turn) bool { return t.Epoch < 0 || t.Epoch >= len(seats) })
	slices.SortFunc(turns, func(a, b Turn) int { return cmp.Or(cmp.Compare(a.Epoch, b.Epoch), cmp.Compare(a.View, b.View)) })
	cuts, row := 0, 0
	failed := map[string]map[string]bool{}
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
			if only := turns[i].Only; only != "" {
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
	var aside []string
	for id, leaders := range failed {
		if len(leaders) > faulty {
			aside = append(aside, id)
		}
	}
	slices.Sort(aside)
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
