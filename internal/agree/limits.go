package agree

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
)

// How much a batch may hold goes by the turns since the newest batch that came to nothing, also those of the epochs that
// were given up since. Seats keep those turns until a later batch is final.

const failedFile = "failed-"

func (f Failed) view() uint64 {
	if len(f.Skips) == 0 {
		return 0
	}
	return f.Skips[0].View
}

// file is its name on the disk. In the order of their names they are in the order of their turns.
func (f Failed) file() string {
	return fmt.Sprintf("%s%020d-%s-%020d", failedFile, f.Epoch.Number, f.Epoch.Start, f.view())
}

// gone are the epochs given up since the newest batch before p's next one.
func (a *Core) gone(p *node) []Gone {
	if p.batch == nil && a.c.From != nil {
		return a.c.From.Gone
	}
	return nil
}

// given are the turns of those epochs that this seat holds.
func (a *Core) given() (out []Failed) {
	for _, name := range slices.Sorted(maps.Keys(a.fails)) {
		if f := a.fails[name]; slices.ContainsFunc(a.gone(a.final), func(g Gone) bool { return g.Epoch == f.Epoch }) {
			out = append(out, f)
		}
	}
	return out
}

// keepFailed puts a skipped turn on the disk.
func (a *Core) keepFailed(f Failed) {
	name := f.file()
	if _, ok := a.fails[name]; ok || a.me < 0 {
		return
	}
	data, err := json.Marshal(f)
	if err != nil {
		panic(err)
	}
	a.fails[name] = f
	a.out = append(a.out, Effect{Save: name, Data: data})
}

// dropFailed forgets the turns before a batch that is final.
func (a *Core) dropFailed(view uint64) {
	for _, name := range slices.Sorted(maps.Keys(a.fails)) {
		if f := a.fails[name]; f.Epoch != a.c.Epoch || f.view() <= view {
			delete(a.fails, name)
			a.out = append(a.out, Effect{Save: name})
		}
	}
}

// takeFailed keeps turns of given-up epochs that someone shows.
func (a *Core) takeFailed(list []Failed) {
	for _, f := range list {
		if _, ok := a.fails[f.file()]; ok {
			continue
		}
		for _, g := range a.gone(a.final) {
			if g.Epoch == f.Epoch && a.checkFailed(g, f) == nil {
				a.keepFailed(f)
			}
		}
	}
}

func (a *Core) checkFailed(g Gone, f Failed) error {
	if f.view() <= g.After {
		return errors.New("a turn is from before the batch that the log goes on from")
	}
	if err := a.checkCert(newPanel(g.Epoch, g.Seats), f.Skips, Skip, f.view(), ID{}); err != nil {
		return err
	}
	if _, used := turnsOf(f.Skips, f.Tried, 0, "", order.Faulty(len(g.Seats))); used != len(f.Tried) {
		return errors.New("a turn brings a batch that nobody refused")
	}
	return nil
}

// checkBefore refuses turns of given-up epochs that are wrong, out of order, or of another history.
func (a *Core) checkBefore(list []Failed, p *node) error {
	gone := a.gone(p)
	at, view := 0, uint64(0)
	for _, f := range list {
		i := slices.IndexFunc(gone, func(g Gone) bool { return g.Epoch == f.Epoch })
		if i < at || i == at && f.view() <= view {
			return errors.New("it brings turns of other epochs, or out of order")
		}
		at, view = i, f.view()
		if had, ok := a.fails[f.file()]; ok && reflect.DeepEqual(had, f) {
			continue
		}
		if err := a.checkFailed(gone[i], f); err != nil {
			return err
		}
	}
	return nil
}

// turnsOf is what a skipped turn says about the batches in it, for the limits of the next one, and how many of those shown
// it uses.
func turnsOf(c []Signed, tried []Tried, epoch int, leader string, f int) (turns []order.Turn, used int) {
	if len(c) == 0 {
		return nil, 0
	}
	t := order.Turn{Epoch: epoch, View: c[0].View, Leader: leader}
	turns = append(turns, t)
	for _, id := range refused(c, f) {
		t.Refused, t.Only = refusals(c, id), order.Place{}
		if i := slices.IndexFunc(tried, func(x Tried) bool { return x.Header.ID() == id && x.Header.Body == hashOf("body", x.Body) }); i >= 0 {
			used++
			if b := tried[i].Body; len(b.Entries) == 1 && b.Only != nil && b.Only.ID == b.Entries[0] && len(b.Steps) == 0 && b.Ends == 0 {
				t.Only = *b.Only
			}
		}
		turns = append(turns, t)
	}
	return turns, used
}

// failures are the turns since the newest batch that came to nothing, oldest first, with the seats of each epoch.
type failures struct {
	seats []int
	turns []order.Turn
}

// failed reads a proof's skipped turns, for a batch after p. used is how many of the proof's own batches they are about.
func (a *Core) failed(p *node, proof Proof) (f failures, used int) {
	gone := a.gone(p)
	for i, g := range gone {
		f.seats = append(f.seats, len(g.Seats))
		leaders := Leaders(g.Epoch, g.Seats, g.Order)
		for _, x := range proof.Before {
			if x.Epoch == g.Epoch {
				turns, _ := turnsOf(x.Skips, x.Tried, i, g.Seats[leaders[(x.view()-1)%uint64(len(leaders))]].Person, order.Faulty(len(g.Seats)))
				f.turns = append(f.turns, turns...)
			}
		}
	}
	f.seats = append(f.seats, a.n)
	for _, c := range proof.Skips {
		if len(c) > 0 {
			turns, n := turnsOf(c, proof.Tried, len(gone), a.seats[a.leader(c[0].View)].Person, a.f)
			f.turns, used = append(f.turns, turns...), used+n
		}
	}
	return f, used
}

// needed leaves out those turns of given-up epochs that make no difference.
func (a *Core) needed(p *node, proof Proof) []Failed {
	says := func(before []Failed) (int, []order.Place, []order.Place) {
		proof.Before = before
		f, _ := a.failed(p, proof)
		cuts, aside := order.After(f.seats, f.turns)
		return cuts, aside, order.Failing(f.seats, f.turns)
	}
	out := a.given()
	cuts, aside, failing := says(out)
	for i := 0; i < len(out); {
		less := slices.Delete(slices.Clone(out), i, i+1)
		if c, x, y := says(less); c == cuts && slices.Equal(x, aside) && slices.Equal(y, failing) {
			out = less
		} else {
			i++
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
