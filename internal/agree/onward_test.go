package agree

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

// later runs a swarm until its first seat is in the second epoch, with or without something final there, and gives it a
// start that these seats signed: they went on from the batch that ended the first one.
func later(t *testing.T, final bool, signers int) (*Program, []Effect) {
	s := newSim(t, 1, toyOptions{seats: 4, day: 100, entries: 1, until: time.Hour})
	for _, p := range s.seats {
		s.start(p)
	}
	p := s.seats[0]
	for d := time.Duration(0); p.core.c.Epoch.Number < 2 || final == (p.core.core.final == p.core.core.base); d += 100 * time.Millisecond {
		if d > time.Hour {
			t.Fatal("it never got there")
		}
		if d%(3*second) == 0 {
			e := toyEntry{Author: "a", N: s.newest(p).tail("a").N, Prev: s.newest(p).tail("a").Prev, Opens: 20}.entry()
			for _, q := range s.seats {
				s.handle(q, Event{Entry: &e})
				s.handle(q, Event{Beacon: &Beacon{Round: s.round(), Signature: "s"}})
			}
		}
		s.advance(d)
	}
	if from := p.core.core.on.from; from == 0 {
		t.Error("its waits don't begin with the epoch")
	}
	at := s.cfg.Epoch
	end := p.past[at].End
	if !bytes.Equal(end.Order, s.cfg.Order) {
		t.Error("the end doesn't say by what order its seats led")
	}
	l := p.past[at].Log
	o := Onward{EpochName: at, Batch: end.Batch.Header.ID(), Head: l.Head(), Seats: l.Seats()[1:]}
	m := &Message{Epoch: at, On: []Onward{o}}
	for _, seat := range end.Seats[1 : 1+signers] {
		x := Signed{Seat: seat.Person, Kind: Final, Attempt: 2, Batch: o.ID()}
		x.Sig = toySign(seat.Key, x.Statement(at))
		m.Signed = append(m.Signed, x, x)
	}
	return p.core, p.core.Handle(Event{Now: s.now, Round: s.round(), From: "p01", Message: m})
}

func split(out []Effect) bool {
	for _, e := range out {
		if e.Split != nil {
			return true
		}
	}
	return false
}

func TestASeatFollowsThoseWhoWentOnFromWhereItIs(t *testing.T) {
	p, out := later(t, false, 3)
	if c := p.Epoch(); c.Epoch.Number != 3 || c.From == nil || c.From.On == nil || len(c.Seats) != 3 || split(out) {
		t.Fatalf("it is in epoch %d with %d seats", c.Epoch.Number, len(c.Seats))
	}
	if p.core.me >= 0 {
		t.Fatal("it has a seat that the others left out")
	}
}

func TestASeatStopsWhenOthersLeaveOutWhatIsFinal(t *testing.T) {
	p, out := later(t, true, 3)
	if !split(out) || p.core.signs() || p.Epoch().Epoch.Number != 2 {
		t.Fatalf("it goes on, in epoch %d", p.Epoch().Epoch.Number)
	}
}

func TestHalfTheSeatsCantTakeAnyoneAlong(t *testing.T) {
	for _, final := range []bool{false, true} {
		if p, out := later(t, final, 2); split(out) || p.Epoch().Epoch.Number != 2 || !p.core.signs() {
			t.Fatal("two of four seats moved it")
		}
	}
}

// The batch that ends an epoch may seat so many newcomers that they are a quorum of the next one with a single old seat. Of
// the old seats only that one has the batch's finals, and then it and the newcomers are cut off from the rest.
func TestNewcomersDontSplitTheLog(t *testing.T) {
	for _, c := range []struct{ old, added, away int }{{3, 4, 0}, {5, 7, 1}, {3, 2, 0}} {
		for seed := range int64(3) {
			s := newSim(t, seed, toyOptions{seats: c.old, joiners: c.added, entries: 1, until: time.Hour})
			s.cfg.Base.(*toyLog).waiting = []uint64{20}
			for _, p := range s.seats[c.old:] {
				for key := range p.records {
					s.cfg.Base.(*toyLog).places[s.names[p.i]] = toyPlace{Key: []byte(key)}
				}
			}
			alone := func(i int) bool { return i > 0 && i < c.old }
			s.cuts = func(from, to int, m *Message) *Message {
				p := s.seats[0].core
				if (p.c.Epoch.Number > 1 || p.core.end != nil) && alone(from) != alone(to) {
					return nil
				}
				if !alone(to) || m.Epoch != s.cfg.Epoch || !p.core.tipCloses() {
					return m
				}
				n := *m
				n.Signed = nil
				for _, x := range m.Signed {
					if x.Kind != Final || x.Attempt > 0 {
						n.Signed = append(n.Signed, x)
					}
				}
				return &n
			}
			for _, p := range s.seats {
				if p.i < c.old-c.away || p.i >= c.old {
					s.start(p)
				}
			}
			for d := time.Duration(0); d < 2*time.Hour; d += 3 * second {
				s.at(d-s.now, func() {
					for _, p := range s.seats {
						s.handle(p, Event{Beacon: &Beacon{Round: s.round(), Signature: fmt.Sprint(s.round())}})
					}
					if d%(5*time.Minute) == 0 {
						e := toyEntry{Author: fmt.Sprint("a", d), N: 1, Opens: 20}.entry()
						for _, p := range s.seats {
							s.handle(p, Event{Entry: &e})
						}
					}
				})
			}
			s.advance(time.Hour)
			t.Logf("%d and %d, seed %d: first epoch seats %d, then %d; went on %d, epochs %d", c.old, c.added, seed, c.old, s.seats[0].core.core.n, s.count["went on"], s.count["epochs"])
			s.cuts = nil
			s.advance(2 * time.Hour)
			if s.count["went on"] == 0 {
				t.Errorf("%d and %d, seed %d: those who were cut off didn't go on", c.old, c.added, seed)
			}
			for _, p := range s.seats {
				if p.up && p.core.c.Epoch != s.seats[1].core.c.Epoch {
					t.Errorf("%d and %d, seed %d: seat %d is in epoch %d, and seat 1 in %d", c.old, c.added, seed, p.i, p.core.c.Epoch.Number, s.seats[1].core.c.Epoch.Number)
				}
			}
			for _, e := range s.errs {
				t.Error(e)
			}
		}
	}
}

// tipCloses says whether the epoch's last batch has its votes.
func (a *Core) tipCloses() bool {
	n, ok := a.tip()
	return ok && n.closed
}

// Two old seats hold the end of the epoch and say that they moved. Two others hear of neither, and give the epoch up. Then
// neither side is more than half, and all have to get out of it together, with the next epoch as the log has it.
func TestMovedAndJoinedSeatsGetOutTogether(t *testing.T) {
	for _, old := range []int{4, 5} {
		for seed := range int64(4) {
			s := newSim(t, seed, toyOptions{seats: old, joiners: 2, entries: 1, until: time.Hour})
			s.cfg.Base.(*toyLog).waiting = []uint64{20}
			for _, p := range s.seats[old:] {
				for key := range p.records {
					s.cfg.Base.(*toyLog).places[s.names[p.i]] = toyPlace{Key: []byte(key)}
				}
			}
			state := func(i int) (moved, joined bool) {
				r := &s.seats[i].core.core.rec
				_, moved = r.at(Moves, 0)
				return moved, r.joined()
			}
			healed := false
			s.cuts = func(_, to int, m *Message) *Message {
				if healed || to != 2 && to != 3 || m.Epoch != s.cfg.Epoch || !slices.ContainsFunc(s.seats[:4], func(p *toySeat) bool { return p.core != nil && (p.core.core.tipCloses() || p.core.core.end != nil) }) {
					return m
				}
				n := *m
				n.Signed = nil
				for _, x := range m.Signed {
					if x.Kind != Moves && (x.Kind != Final || x.Attempt > 0) {
						n.Signed = append(n.Signed, x)
					}
				}
				return &n
			}
			for _, p := range s.seats {
				if p.i < 4 || p.i >= old {
					s.start(p)
				}
			}
			for d := time.Duration(0); d < 4*time.Hour; d += 3 * second {
				s.at(d, func() {
					for _, p := range s.seats {
						s.handle(p, Event{Beacon: &Beacon{Round: s.round(), Signature: fmt.Sprint(s.round())}})
					}
					_, j2 := state(2)
					_, j3 := state(3)
					if !healed && j2 && j3 {
						m0, _ := state(0)
						m1, _ := state(1)
						m2, _ := state(2)
						m3, _ := state(3)
						healed = true
						if !m0 || !m1 || m2 || m3 {
							t.Errorf("%d seats, seed %d: moved are %v %v %v %v", old, seed, m0, m1, m2, m3)
						}
						t.Logf("%d seats, seed %d: healed at %v", old, seed, s.now)
					}
				})
			}
			s.advance(3 * time.Hour)
			at := uint64(0)
			for i := range 4 {
				at = max(at, s.seats[i].core.c.Epoch.Number)
			}
			t.Logf("%d seats, seed %d: epoch %d, by moves %d, by finals %d, went on %d", old, seed, at, s.count["released by moved"], s.count["released by final"], s.count["went on"])
			if !healed || s.count["released by final"] == 0 {
				t.Errorf("%d seats, seed %d: nobody got out of it", old, seed)
			}
			for _, e := range s.errs {
				t.Error(e)
			}
		}
	}
}

// The next epoch has three newcomers among its seven seats, and they are gone by the time it can begin. It is stalled from its
// first moment, and the swarm has to give up a second epoch.
func TestAStartIntoAnEpochWithoutAQuorum(t *testing.T) {
	s := newSim(t, 1, toyOptions{seats: 4, joiners: 3, entries: 1, until: time.Hour})
	s.cfg.Base.(*toyLog).waiting = []uint64{20}
	for _, p := range s.seats[4:] {
		for key := range p.records {
			s.cfg.Base.(*toyLog).places[s.names[p.i]] = toyPlace{Key: []byte(key)}
		}
	}
	joined := func(i int) bool { return s.seats[i].core.core.rec.joined() }
	healed, released, again := false, time.Duration(0), time.Duration(0)
	s.cuts = func(_, to int, m *Message) *Message {
		if healed || to != 2 && to != 3 || m.Epoch != s.cfg.Epoch {
			return m
		}
		n := *m
		n.Signed = slices.DeleteFunc(slices.Clone(m.Signed), func(x Signed) bool {
			return x.Kind == Moves || x.Kind == Final && x.Attempt == 0 && s.seats[0].core != nil && s.seats[0].core.core.tipCloses()
		})
		return &n
	}
	for _, p := range s.seats {
		s.start(p)
	}
	for d := time.Duration(0); d < 3*time.Hour; d += 3 * second {
		s.at(d, func() {
			for _, p := range s.seats {
				if p.up {
					s.handle(p, Event{Beacon: &Beacon{Round: s.round(), Signature: fmt.Sprint(s.round())}})
				}
			}
			if !healed && joined(2) && joined(3) {
				healed = true
				for _, p := range s.seats[4:] {
					s.stop(p)
				}
			}
			switch c := s.seats[0].core.c; {
			case c.Epoch.Number == 2 && released == 0:
				released = s.now
				t.Logf("epoch 2 with %d seats at %v", len(c.Seats), s.now)
			case c.Epoch.Number >= 3 && again == 0:
				again = s.now
				t.Logf("epoch %d with %d seats at %v", c.Epoch.Number, len(c.Seats), s.now)
			}
		})
	}
	s.advance(3 * time.Hour)
	if again == 0 {
		t.Fatal("it never went on")
	}
	if took := again - released; took < s.seats[0].core.core.dropFor() {
		t.Errorf("it gives the new epoch up after %v", took)
	}
	t.Logf("the second took %v, and drop.after is %v", again-released, s.seats[0].core.core.dropFor())
	for _, e := range s.errs {
		t.Error(e)
	}
}

// Any empty batch after the one that ends an epoch proves that one final, and a leader may bring any quorum's votes for it. Seats
// that hold different ones begin the next epoch in the same place, and take the same first batch there.
func TestTheNextEpochIsTheSameForAll(t *testing.T) {
	s := newSim(t, 1, toyOptions{seats: 4, day: 100, entries: 1, until: time.Hour})
	var first *Batch
	var entries []Entry
	s.cuts = func(_, _ int, m *Message) *Message {
		for _, b := range m.Batches {
			if m.Epoch.Number == 2 && b.Header.View == 1 && first == nil {
				first = &b
			}
		}
		return m
	}
	for _, p := range s.seats {
		s.start(p)
	}
	for d := time.Duration(0); first == nil; d += 100 * time.Millisecond {
		if d > time.Hour {
			t.Fatal("it never got there")
		}
		if d%(3*second) == 0 {
			e := toyEntry{Author: "a", N: s.newest(s.seats[0]).tail("a").N, Prev: s.newest(s.seats[0]).tail("a").Prev, Opens: 20}.entry()
			entries = append(entries, e)
			for _, q := range s.seats {
				s.handle(q, Event{Entry: &e})
				s.handle(q, Event{Beacon: &Beacon{Round: s.round(), Signature: "s"}})
			}
		}
		s.advance(d)
	}
	at := s.cfg.Epoch
	var f *Finality
	for _, p := range s.seats {
		if f = p.past[at]; f != nil {
			break
		}
	}
	end := f.End.Batch.Header
	var votes []Signed
	for _, seat := range f.End.Seats {
		x := Signed{Seat: seat.Person, Kind: Vote, View: end.View, Batch: end.ID()}
		x.Owed = x.lists()
		x.Sig = toySign(seat.Key, x.Statement(at))
		votes = append(votes, x)
	}
	empty := func(view uint64) []Full {
		return []Full{{Batch: Batch{Header: Header{EpochName: at, View: view, Parent: end.ID(), Head: end.Head}, Body: Body{Unclosed: true}}}}
	}
	for name, tail := range map[string][]Full{"its own finals": nil, "an empty batch": empty(end.View + 1), "another": empty(end.View + 2)} {
		for lacks := range votes {
			g, e := *f, *f.End
			e.Votes, e.Released = without(votes, lacks), slices.Clone(f.End.Released)
			g.Tail, g.Votes, g.End = tail, e.Votes, &e
			c := s.computer(s.seats[1])
			c.Config.Epoch, c.Config.Seats, c.Config.Order, c.Config.Base, c.Config.From = at, s.cfg.Seats, s.cfg.Order, s.cfg.Base, nil
			c.Final = &g
			p, _ := NewProgram(c)
			for _, e := range append(entries[:len(entries):len(entries)], anEntry) {
				p.Handle(Event{Entry: &e})
			}
			if p.Epoch().Epoch != (EpochName{Swarm: at.Swarm, Number: 2, Start: end.ID()}) || p.core.base.log.Head() != f.Log.Head() {
				t.Errorf("with %s: it begins %+v at %+v", name, p.Epoch().Epoch, p.core.base.log.Head())
			}
			for brings := range votes {
				b := *first
				b.Proof.Parent = without(votes, brings)
				if err := p.core.check(&b, p.core.base); err != nil {
					t.Errorf("with %s, and the votes without %d: it refuses the first batch with those without %d: %v", name, lacks, brings, err)
				}
			}
			b := *first
			if b.Proof.Parent = votes[:2]; p.core.check(&b, p.core.base) == nil {
				t.Error("it takes a first batch without a quorum's votes")
			}
			for brings, c := range closing(end, votes, f.End.Seats) {
				b := *first
				b.Proof.Parent, b.Proof.Closing = votes, c.list
				if err := p.core.check(&b, p.core.base); (err == nil) != c.ok {
					t.Errorf("with %s: a first batch that brings %s gives %v", name, brings, err)
				}
			}
		}
	}
}

type brought struct {
	list []Closing
	ok   bool
}

// closing is what a first batch may bring of the empty batches after the end of the epoch before, and what it may not.
func closing(end Header, votes []Signed, seats []Seat) map[string]brought {
	named := func(epoch EpochName, after Header, view uint64, lists ...string) Closing {
		h := Header{EpochName: epoch, View: view, Parent: after.ID(), Head: end.Head}
		c := Closing{Header: h}
		for _, seat := range seats {
			x := Signed{Seat: seat.Person, Kind: Vote, View: view, Batch: h.ID(), List: lists}
			x.Owed = x.lists()
			x.Sig = toySign(seat.Key, x.Statement(end.EpochName))
			c.Votes = append(c.Votes, x)
		}
		return c
	}
	one := func(after Header, view uint64, lists ...string) Closing {
		return named(end.EpochName, after, view, lists...)
	}
	c1 := one(end, end.View+1)
	c2 := one(c1.Header, end.View+3)
	few := c1
	few.Votes = few.Votes[:2]
	next := end.EpochName
	next.Number++
	var many []Closing
	for last := end; len(many) <= maxClosing; last = many[len(many)-1].Header {
		many = append(many, one(last, last.View+1))
	}
	return map[string]brought{
		"one":                           {[]Closing{c1}, true},
		"two":                           {[]Closing{c1, c2}, true},
		"the most it may":               {many[:maxClosing], true},
		"too many":                      {many, false},
		"the second alone":              {[]Closing{c2}, false},
		"them in another order":         {[]Closing{c2, c1}, false},
		"one without a quorum's votes":  {[]Closing{few}, false},
		"one of another epoch":          {[]Closing{named(next, end, end.View+1)}, false},
		"one from before the end":       {[]Closing{one(end, end.View)}, false},
		"an entry that it doesn't hold": {[]Closing{one(end, end.View+1, anEntry.ID)}, false},
	}
}

func without(x []Signed, i int) []Signed { return slices.Delete(slices.Clone(x), i, i+1) }

// A program that stopped in an epoch with nothing final yet has the end of the one before as its newest finality. It finds
// what it saved since, and nothing that it finds has waited for longer than it runs.
func TestAProgramStartsAgainInANewEpoch(t *testing.T) {
	p, _ := later(t, false, 0)
	s := newSim(t, 1, toyOptions{seats: 4, day: 100, entries: 1, until: time.Hour})
	seat := s.seats[0]
	c := p.Epoch()
	f := p.c.Final
	if f == nil || !f.Over() || f.Epoch.Number+1 != c.Epoch.Number {
		f, _ = p.c.Past(EpochName{Swarm: c.Epoch.Swarm, Number: c.Epoch.Number - 1, Start: s.cfg.Epoch.Start})
	}
	o := Onward{EpochName: c.Epoch, Batch: c.Epoch.Start, Head: c.Base.Head(), Seats: c.Base.Seats()}
	o.Batch = ID{9}
	data, _ := json.Marshal(o)
	entry, _ := json.Marshal(Full{Batch: Batch{Header: Header{EpochName: c.Epoch, View: 1}}, Entries: []Entry{anEntry}})
	computer := s.computer(seat)
	computer.Final, computer.Now = f, 50*time.Minute
	computer.Disk = map[string][]byte{onwardFile + o.ID().String(): data, batchFile + "x": entry}
	again, _ := NewProgram(computer)
	if again.core.c.Epoch != c.Epoch {
		t.Fatalf("it starts in epoch %d, not %d", again.core.c.Epoch.Number, c.Epoch.Number)
	}
	if _, ok := again.core.on.known[o.ID()]; !ok {
		t.Error("it forgot a start that it saved in this epoch")
	}
	again.Handle(Event{Now: 50*time.Minute + 2*second, Round: s.round()})
	if e, ok := again.core.entries[anEntry.ID]; !ok || e.at != 50*time.Minute || again.core.on.stuck || again.core.on.waited > 0 {
		t.Errorf("what it found has waited since %v, and the log stood still for %v", e.at, again.core.on.waited)
	}
}

// Wherever a seat stops after it signed something, at the end of an epoch above all, it signs nothing afterwards that
// contradicts it. The simulation looks at each signature as it gets to the disk and as it is sent.
func TestSeatsThatStopAfterTheySigned(t *testing.T) {
	var mu sync.Mutex
	total := map[string]int{}
	t.Run("runs", func(t *testing.T) {
		for _, n := range []int{2, 3, 7} {
			for name, o := range map[string]toyOptions{
				"torn": {torn: true, joiners: 2, leavers: 1, day: 150},
				"half": {gone: n - n/2 - 1, joiners: 1, day: 150},
				"cut":  {cut: true, leavers: 1, day: 150},
				"lost": {losers: n/2 + 1, joiners: 1, day: 150},
			} {
				o.seats, o.loss, o.until, o.entries, o.halts, o.mixed = n, .02, time.Hour, 40, 12, true
				o = o.pair()
				for seed := range int64(2) {
					t.Run(fmt.Sprintf("%d %s %d", n, name, seed), func(t *testing.T) {
						t.Parallel()
						s := newSim(t, seed, o)
						if errs := s.run(); len(errs) > 0 {
							t.Error(errs[0])
						}
						mu.Lock()
						defer mu.Unlock()
						for k, v := range s.count {
							total[k] += v
						}
					})
				}
			}
		}
	})
	for _, k := range []Kind{Vote, Final, Skip, Here, Moves, Joins} {
		if total["stops after "+string(k)] < 5 {
			t.Errorf("only %d stops after %s", total["stops after "+string(k)], k)
		}
	}
	for _, k := range []Kind{Starts, Vote, Holds, Final, Skip} {
		if what := "stops after " + string(k) + " in an attempt"; total[what] < 5 {
			t.Errorf("only %d %s", total[what], what)
		}
	}
	t.Log(total)
}

// A program keeps what others send of the next epoch until it is there itself. Nobody fills the room for it alone, or with
// epochs that are far away.
func TestMessagesOfLaterEpochs(t *testing.T) {
	p, _ := later(t, false, 0)
	p.later = nil
	at := p.Epoch().Epoch
	send := func(who string, number uint64, n int) int {
		before := len(p.later)
		for range n {
			p.Handle(Event{Now: p.core.now, From: who, Message: &Message{Epoch: EpochName{Swarm: at.Swarm, Number: number, Start: ID{9}}}})
		}
		return len(p.later) - before
	}
	if n := send("p01", at.Number+3, 1); n != 0 {
		t.Error("it keeps what is three epochs ahead")
	}
	if n := send("p01", at.Number+1, 2*laterEach); n != laterEach {
		t.Errorf("it keeps %d messages of one sender", n)
	}
	if n := send("p02", at.Number+2, 1); n != 1 {
		t.Error("another's message is lost")
	}
}

// Only where others have told a seat what it signed since its program started does the next epoch go without asking.
func TestWhoHasBeenAsked(t *testing.T) {
	b := newBench(t, 0)
	if b.core.heard() {
		t.Error("it waits for answers still")
	}
	for i := 1; i < 4; i++ {
		b.hearAnswer(i, b.answer(i, b.asks[0]))
	}
	if !b.core.heard() {
		t.Error("it has its answers")
	}
	s := newSim(t, 1, toyOptions{seats: 1})
	c := s.computer(s.seats[0])
	c.Asked = true // of a program that ran before
	p, _ := NewProgram(c)
	if p.core.heard() {
		t.Error("an only seat had nobody to ask")
	}
	s = newSim(t, 1, toyOptions{seats: 1, day: 100, until: 20 * time.Minute, entries: 20})
	if errs := s.run(); len(errs) > 0 {
		t.Fatal(errs)
	}
	if c := s.seats[0].core.core.c; c.Epoch.Number < 3 || c.Asked {
		t.Errorf("in epoch %d an only seat has asked someone: %v", c.Epoch.Number, c.Asked)
	}
}
