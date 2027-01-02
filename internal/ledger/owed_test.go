package ledger

import (
	"testing"
	"testing/cryptotest"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/agree"
)

// A batch that leaves out some of what it is owed says that the rounds it reaches aren't closed yet. Its limits may still give
// it a number of ends.
func TestUnclosedWithEnds(t *testing.T) {
	s := newSim(t, 1, options{seats: 1}, first(t))
	for _, w := range []agree.Work{{On: s.base, Ends: 64}, {On: s.base, Unclosed: true}, {On: s.base, Ends: 64, Unclosed: true}, {On: s.base, Ends: 64, Unclosed: true, Build: true}} {
		if r := Run(w, beacons); r.Err != nil {
			t.Errorf("ends %d, unclosed %v, build %v: %v", w.Ends, w.Unclosed, w.Build, r.Err)
		}
	}
}

// For five minutes no batch gets through in time, while reviews keep coming. So a batch may hold less and less, and the leaders
// owe more than one holds. Once batches get through again, all of it is logged within minutes.
func TestReviewsOwedAfterABadNetwork(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 1)
	m := first(t)
	for seed := range int64(3) {
		s := newSim(t, seed, options{seats: 4, from: start}, m)
		for _, p := range s.seats {
			s.start(p)
		}
		var beat func()
		beat = func() {
			b, _ := beacons([]uint64{s.round()})
			for _, p := range s.seats {
				s.handle(p, agree.Event{Beacon: &agree.Beacon{Round: b[0].Round, Signature: b[0].Signature}})
			}
			s.at(3*second, beat)
		}
		s.at(0, beat)
		s.calm = true
		s.advance(time.Minute)
		var all []agree.Entry
		left := func() (n int) {
			for _, e := range all {
				if !s.seats[0].logged[e.ID] {
					n++
				}
			}
			return n
		}
		pass := func() {
			s.advance(s.now + 5*second)
			for _, e := range all {
				for _, p := range s.seats {
					if !p.logged[e.ID] {
						s.handle(p, agree.Event{Entry: &e})
					}
				}
			}
		}
		s.late = true
		for i := range 60 {
			if i%4 == 0 {
				for _, a := range s.authors {
					all = append(all, s.sign(a, s.base, map[string]any{"oas": "task.review", "task": "t-1", "decision": "accept"}, `{"note":"x"}`))
				}
			}
			pass()
		}
		s.late = false
		for from := s.now; left() > 0 && s.now < from+5*time.Minute; {
			pass()
		}
		if left() > 0 || len(s.errs) > 0 {
			t.Errorf("seed %d: %d of %d aren't logged after five minutes; %q", seed, left(), len(all), s.errs)
		}
	}
}

func TestFewestSeats(t *testing.T) {
	s := newSim(t, 1, options{seats: 4}, first(t))
	l := s.base
	if l.Fewest() != l.st.Fewest() || l.Fewest() < 1 {
		t.Errorf("the log says %d seats, and the state %d", l.Fewest(), l.st.Fewest())
	}
}
