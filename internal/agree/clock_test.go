package agree

import (
	"slices"
	"testing"
	"time"
)

// round gives a seat one of the beacon's rounds, which it asked for just now.
func (b *bench) round(n uint64) { b.asked(n, b.now) }

func (b *bench) asked(n uint64, at time.Duration) {
	b.hear(Event{Beacon: &Beacon{Round: n, Signature: "s"}, Asked: at})
}

// shown has another seat show one.
func (b *bench) shown(i int, n uint64, newest bool) {
	b.hear(Event{From: b.s.names[i], Message: &Message{Beacon: &Beacon{Round: n, Signature: "s"}, Newest: newest}})
}

// sleep has the computer sleep: its clock goes on, and its time awake doesn't.
func (b *bench) sleep(rounds uint64) {
	b.take(b.core.Handle(Event{Now: b.now, Round: b.core.wall + rounds}))
}

// reaches has a seat that holds the first batch get to view 2, where a step is due.
func (f *fixture) reaches(b *bench) {
	for _, i := range f.lead {
		if i != b.seat.i && b.core.view == 1 {
			b.tell(i, Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID()})
		}
	}
}

func (f *fixture) dark(t *testing.T) *bench {
	b := awake(t, f.lead[2], []Entry{f.opens}, f.first)
	b.dark, b.clock = true, true
	return b
}

func (b *bench) notes() (out []uint64) {
	for _, x := range b.signed {
		if x.Kind == Here {
			out = append(out, x.Round)
		}
	}
	return out
}

// Who gets the beacon's rounds late promises nothing, until a new one comes.
func TestNoNoteWithoutRounds(t *testing.T) {
	f := newFixture(t)
	for name, c := range map[string]struct {
		before func(b *bench)
		note   bool
	}{
		"just had one":         {func(b *bench) {}, true},
		"four rounds ago":      {func(b *bench) { b.wait(12 * second) }, true},
		"longer ago":           {func(b *bench) { b.wait(13 * second) }, false},
		"a new one came":       {func(b *bench) { b.wait(13 * second); b.round(1001) }, true},
		"the same came":        {func(b *bench) { b.wait(13 * second); b.round(1000) }, false},
		"slept for 3 rounds":   {func(b *bench) { b.sleep(3) }, false},
		"its clock was set":    {func(b *bench) { b.sleep(1 << 20) }, false},
		"one on its way":       {func(b *bench) { b.sleep(200); b.wait(second); b.asked(1001, b.now-2*second) }, false},
		"one from after it":    {func(b *bench) { b.sleep(200); b.wait(second); b.round(1200) }, true},
		"again, and its clock": {func(b *bench) { b.sleep(200); b.wait(15 * second); b.round(1200); b.sleep(200) }, false},
		"asleep, and set back": {func(b *bench) {
			b.core.wall += 1 << 20
			b.hear(Event{})
			b.take(b.core.Handle(Event{Now: b.now, Round: 1200}))
		}, false},
	} {
		b := f.dark(t)
		c.before(b)
		b.signed = nil
		f.reaches(b)
		if got := len(b.notes()) > 0; got != c.note {
			t.Errorf("%s: it gives a note is %v", name, got)
		}
	}
}

// A note names the newest round that its seat holds, even when its count is further.
func TestANoteNamesWhatItHolds(t *testing.T) {
	f := newFixture(t)
	b := f.dark(t)
	b.wait(10 * second)
	f.reaches(b)
	if got := b.notes(); !slices.Equal(got, []uint64{1000}) || b.core.round() != 1003 {
		t.Fatalf("at round %d it gives notes at %v", b.core.round(), got)
	}
}

// A seat notes a round that much later again, and none of those between.
func TestNotesAreFewAndFresh(t *testing.T) {
	f := newFixture(t)
	b := f.dark(t)
	f.reaches(b)
	for n := range uint64(2 * noteEvery) {
		b.round(1001 + n)
	}
	if got := b.notes(); !slices.Equal(got, []uint64{1000, 1000 + noteEvery, 1000 + 2*noteEvery}) {
		t.Fatalf("it gives notes at %v", got)
	}
}

// So does a vote or a skip that says who is back.
func TestAListNamesWhatItHolds(t *testing.T) {
	f := newFixture(t)
	b := f.dark(t)
	b.wait(70 * second)
	b.core.final.log.(*toyLog).places["zed"] = toyPlace{}
	b.core.watch.people["zed"] = &watched{keyUp: b.now - time.Minute, keyHeard: b.now}
	s := b.core.listing(Signed{Kind: Skip}, b.core.final)
	if len(s.Back) != 1 || s.Back[0].Person != "zed" || s.At != 1000 || b.core.round() == 1000 {
		t.Fatalf("at round %d it says that %+v are back at %d", b.core.round(), s.Back, s.At)
	}
}

// The next epoch goes on with the count and the beacon's round of the one before, and doesn't wait as after a start.
func TestTheNextEpochKeepsTheClock(t *testing.T) {
	s := newSim(t, 1, toyOptions{seats: 4})
	p, _ := NewProgram(s.computer(s.seats[0]))
	p.Handle(Event{Now: second, Round: 1000, Beacon: &Beacon{Round: 1000, Signature: "s"}, Asked: second})
	old, b := p.core, &bench{T: t, s: s}
	batch := Batch{Header: Header{V: 1, EpochName: s.cfg.Epoch, View: 1, Parent: s.cfg.Epoch.Start, Head: old.base.log.Head()}}
	last := &node{id: batch.Header.ID(), view: 1, batch: &batch, parent: old.base, status: valid, log: old.base.log, ends: true, closed: true, whole: true}
	old.nodes[last.id] = last
	var finals, moved []Signed
	for i := 1; i < 4; i++ {
		finals = append(finals, b.by(i, Signed{Kind: Final, View: 1, Batch: last.id}))
		moved = append(moved, b.by(i, Signed{Kind: Moves, Batch: last.id}))
	}
	old.finish(last, finals)
	p.Handle(Event{Now: 10 * second, Round: 1003, From: s.names[1], Message: &Message{Signed: moved}})
	if p.core == old {
		t.Fatal("the epoch isn't over")
	}
	if c := p.core; c.round() != 1003 || c.beacon.Round != 1000 || c.late() {
		t.Errorf("its count is %d, it holds round %d, and it waits: %v", c.round(), c.beacon.Round, c.late())
	}
}

// A seat counts on by its timer, whatever its computer's clock says. An old round never turns its count back.
func TestTheCount(t *testing.T) {
	f := newFixture(t)
	b := f.dark(t)
	from := b.now
	at := func(want uint64) {
		t.Helper()
		if got := b.core.round(); got != want {
			t.Fatalf("after %v its count is %d, not %d", b.now-from, got, want)
		}
	}
	at(1000)
	b.wait(30 * second)
	at(1010)
	b.sleep(500)
	at(1010)
	b.round(1005)
	at(1010)
	b.wait(3 * second)
	at(1011)
	b.round(1020)
	at(1020)
	b.wait(2 * second)
	b.round(1020)
	b.wait(second)
	at(1021)
}

// How old a step is depends on the seat's count, not on the computer's clock. Who may be behind isn't the first to vote.
func TestAStepsAgeByTheCount(t *testing.T) {
	f := newFixture(t)
	for name, c := range map[string]struct {
		before func(b *bench)
		others int
		ok     bool
	}{
		"its clock runs ahead":     {func(b *bench) { b.sleep(1000); b.core.blind = false }, 0, true},
		"no rounds for a while":    {func(b *bench) { b.wait(13 * second) }, 0, false},
		"and one vote":             {func(b *bench) { b.wait(13 * second) }, 1, false},
		"and two votes":            {func(b *bench) { b.wait(13 * second) }, 2, true},
		"behind what came":         {func(b *bench) { b.round(1011) }, 0, false},
		"its timer went on":        {func(b *bench) { b.wait(24 * second); b.round(1001); b.wait(9 * second) }, 0, false},
		"it just woke":             {func(b *bench) { b.sleep(1000) }, 0, false},
		"it just woke, two votes":  {func(b *bench) { b.sleep(1000) }, 2, true},
		"it woke, an old round":    {func(b *bench) { b.sleep(1000); b.asked(1001, b.now) }, 0, false},
		"it woke a while ago":      {func(b *bench) { b.sleep(8); b.wait(second); b.round(1008) }, 0, true},
		"woke a while ago, no new": {func(b *bench) { b.sleep(8); b.wait(5 * second) }, 0, false},
	} {
		b := f.dark(t)
		c.before(b)
		id := f.second.Header.ID()
		for _, i := range []int{1, 0}[:c.others] {
			b.tell(f.lead[i], Signed{Kind: Vote, View: 2, Batch: id})
		}
		b.signed = nil
		b.hear(Event{Message: &Message{Batches: []Batch{f.second}, Entries: []Entry{f.next, f.more}}})
		if got := slices.ContainsFunc(b.signed, func(x Signed) bool { return x.Kind == Vote && x.Batch == id }); got != c.ok {
			t.Errorf("%s: it votes is %v", name, got)
		}
	}
}

// Who gave a note answers by its count, also when rounds stop coming, and after a new start.
func TestAPromiseEndsWithoutRounds(t *testing.T) {
	f := newFixture(t)
	for _, again := range []bool{false, true} {
		b := f.dark(t)
		f.reaches(b)
		if len(b.notes()) != 1 {
			t.Fatal("it gives no note")
		}
		b.wait(30 * second)
		left := 60 * second // the promise is for 30 rounds
		if again {
			b.s.now = b.now
			b.start()
			for j := range 4 {
				if j != b.seat.i {
					b.hearAnswer(j, b.answer(j, b.asks[0]))
				}
			}
			b.hear(Event{Message: &Message{Batches: []Batch{f.first}, Entries: []Entry{f.opens}}})
			if left = 90 * second; !b.core.late() {
				t.Error("a program that just started thinks that its count is right")
			}
		}
		b.wait(left - 5*second)
		if b.has(Skip) {
			t.Errorf("started again %v: it skips before its promise is over", again)
		}
		b.wait(time.Minute)
		if !b.has(Skip) {
			t.Errorf("started again %v: it never skips", again)
		}
	}
}

// What a seat noticed of the others is signed with a round that it holds, or not at all.
func TestNoticesNameWhatItHolds(t *testing.T) {
	for _, held := range []uint64{0, 1000} {
		b := newBench(t, 0)
		b.dark = true
		if held > 0 {
			b.round(held)
		}
		for j := 1; j < 4; j++ {
			b.hearAnswer(j, b.answer(j, b.asks[0]))
		}
		b.sent = nil
		b.wait(2 * time.Hour)
		var rounds []uint64
		for _, m := range b.sent {
			for _, n := range m.Notes {
				rounds = append(rounds, n.Round)
			}
		}
		if held == 0 && len(rounds) > 0 || held > 0 && (len(rounds) == 0 || slices.ContainsFunc(rounds, func(r uint64) bool { return r != held })) {
			t.Errorf("with round %d it signs what it noticed at %v", held, rounds)
		}
	}
}

// run lets time pass while a seat gets each round. It got round 1000 at from.
func (b *bench) run(from, to time.Duration) {
	for b.now < to {
		b.now += second
		if out := b.now - from; out%aRound == 0 {
			b.round(1000 + uint64(out/aRound))
		} else {
			b.hear(Event{})
		}
	}
}

// A leader shows its batch to one seat at the last moment at which that one is the first to vote. The others who promised
// vote too, if the way of that vote and how late the first seat gets its rounds are 15 s together at most. Beyond that they
// don't, and one who only comes back once the draw's result is known votes or skips as the dishonest like.
func TestTheWayAndTheLag(t *testing.T) {
	f := newFixture(t)
	id, view := f.second.Header.ID(), f.second.Header.View
	batch := &Message{Batches: []Batch{f.second}, Entries: []Entry{f.next, f.more}}
	votes := func(b *bench) bool {
		return slices.ContainsFunc(b.signed, func(x Signed) bool { return x.Kind == Vote && x.Batch == id })
	}
	skips := func(b *bench) bool {
		return slices.ContainsFunc(b.signed, func(x Signed) bool { return x.Kind == Skip && x.View == view })
	}
	seat := func(i int) *bench {
		b := awake(t, f.lead[i], nil)
		if i == 0 { // it made the first batch
			b.hear(Event{Entry: &f.opens})
		} else {
			b.hear(Event{Message: &Message{Batches: []Batch{f.first}, Entries: []Entry{f.opens}}})
		}
		b.dark, b.clock = true, true
		f.reaches(b)
		return b
	}
	for _, c := range []struct {
		way, lag time.Duration
		ok       bool
	}{{0, 15 * second, true}, {5 * second, 10 * second, true}, {15 * second, 0, true}, {16 * second, 0, false}, {10 * second, 10 * second, false}} {
		last := 11*aRound - second // its count is still 10 rounds on
		a := seat(0)
		from := a.now
		a.run(from, from+last)
		if a.hear(Event{Message: batch}); !votes(a) {
			t.Fatalf("%+v: the first doesn't vote", c)
		}
		late := seat(0)
		late.run(from, from+last+second)
		if late.hear(Event{Message: batch}); votes(late) {
			t.Fatalf("%+v: that wasn't the last moment", c)
		}
		b := seat(3)
		b.run(from, from+c.lag+last+c.way) // it got round 1000 that much earlier than the first
		b.tell(f.lead[0], Signed{Kind: Vote, View: view, Batch: id})
		b.hear(Event{Message: batch})
		if votes(b) != c.ok {
			t.Errorf("%+v: the second votes is %v", c, votes(b))
		}
		if c.ok {
			continue
		}
		b.run(from, from+4*time.Minute)
		if !skips(b) {
			t.Errorf("%+v: the second never skips", c)
		}
		for _, stays := range []bool{false, true} { // the draw's result has been out for a while
			x := awake(t, f.lead[2], []Entry{f.opens}, f.first) // the batch carries no note of its
			x.dark, x.clock = true, true
			x.sleep(100)
			f.reaches(x)
			if stays {
				x.tell(f.lead[1], Signed{Kind: Vote, View: view, Batch: id})
				x.tell(f.lead[0], Signed{Kind: Vote, View: view, Batch: id})
				x.hear(Event{Message: batch})
			}
			x.run(x.now, x.now+5*time.Minute)
			if votes(x) != stays || skips(x) == stays {
				t.Errorf("%+v: the last votes is %v, and skips is %v, and was shown the votes: %v", c, votes(x), skips(x), stays)
			}
		}
	}
}

// Who woke, or just started, waits for a round that it asked for since, or for more than f others who call theirs the newest
// by a count that they trust.
func TestWhoTellsASeatThatWoke(t *testing.T) {
	f := newFixture(t)
	liar, one, two := f.lead[1], f.lead[0], f.lead[3]
	for name, c := range map[string]struct {
		after func(b *bench)
		ends  bool
	}{
		"an old round on purpose":     {func(b *bench) { b.wait(16 * second); b.shown(liar, 1001, true) }, false},
		"again and again":             {func(b *bench) { b.wait(16 * second); b.shown(liar, 1001, true); b.shown(liar, 1002, true) }, false},
		"and another who woke too":    {func(b *bench) { b.wait(16 * second); b.shown(liar, 1001, true); b.shown(one, 1002, false) }, false},
		"and both others":             {func(b *bench) { b.wait(16 * second); b.shown(one, 1002, false); b.shown(two, 1002, false) }, false},
		"one who knows, and the liar": {func(b *bench) { b.wait(16 * second); b.shown(one, 1200, true); b.shown(liar, 1001, true) }, true},
		"two who know":                {func(b *bench) { b.wait(15 * second); b.shown(one, 1200, true); b.shown(two, 1200, true) }, true},
		"the second too soon": {func(b *bench) {
			b.wait(14 * second)
			b.shown(one, 1200, true)
			b.wait(second)
			b.shown(two, 1200, true)
		}, false},
		"someone without a seat": {func(b *bench) {
			b.wait(15 * second)
			b.shown(one, 1200, true)
			b.hear(Event{From: "zed", Message: &Message{Beacon: &Beacon{Round: 1201}, Newest: true}})
		}, false},
		"in its own name": {func(b *bench) { b.wait(15 * second); b.shown(one, 1200, true); b.shown(b.seat.i, 1201, true) }, false},
		"without a round": {func(b *bench) {
			b.wait(15 * second)
			b.shown(one, 1200, true)
			b.hear(Event{From: b.s.names[two], Message: &Message{Newest: true}})
		}, false},
		"one before it slept again": {func(b *bench) {
			b.wait(15 * second)
			b.shown(one, 1200, true)
			b.sleep(200)
			b.wait(15 * second)
			b.shown(two, 1400, true)
		}, false},
		"its own, asked for just then": {func(b *bench) { b.asked(1200, b.now) }, false},
		"its own":                      {func(b *bench) { b.wait(second); b.round(1200) }, true},
	} {
		b := f.dark(t)
		b.sleep(200)
		c.after(b)
		if b.core.blind == c.ends {
			t.Errorf("%s: it waits is %v", name, b.core.blind)
		}
		b.signed = nil
		if f.reaches(b); c.ends != (len(b.notes()) > 0) {
			t.Errorf("%s: it gives a note is %v", name, !c.ends)
		}
	}
}

// What a seat sends says whether its round is the newest by its count, and whether it trusts that.
func TestWhoCallsItsRoundTheNewest(t *testing.T) {
	f := newFixture(t)
	for name, c := range map[string]struct {
		before func(b *bench)
		newest bool
	}{
		"just had one":      {func(b *bench) {}, true},
		"one is due":        {func(b *bench) { b.wait(5 * second) }, true},
		"two are due":       {func(b *bench) { b.wait(6 * second) }, false},
		"woke":              {func(b *bench) { b.sleep(200) }, false},
		"woke, and has one": {func(b *bench) { b.sleep(200); b.wait(second); b.round(1200) }, true},
		"told by others": {func(b *bench) {
			b.sleep(200)
			b.wait(15 * second)
			b.shown(f.lead[3], 1200, true)
			b.shown(f.lead[1], 1201, true)
		}, false},
		"told by others, and asks": {func(b *bench) {
			b.sleep(200)
			b.wait(15 * second)
			b.shown(f.lead[3], 1200, true)
			b.shown(f.lead[1], 1201, true)
			b.wait(second)
			b.round(1202)
		}, true},
		"behind, has an old": {func(b *bench) { b.wait(30 * second); b.round(1005) }, false},
	} {
		b := f.dark(t)
		c.before(b)
		b.sent = nil
		b.hear(Event{From: b.s.names[f.lead[0]], Message: &Message{Ping: &Ping{Nonce: ID{7}}}})
		if len(b.sent) == 0 || b.sent[0].Pong == nil || b.sent[0].Beacon == nil || b.sent[0].Beacon.Round != b.core.beacon.Round || b.sent[0].Newest != c.newest {
			t.Errorf("%s: it answers %+v", name, b.sent)
		}
	}
}

// A seat that can't ask the beacon itself gets going again by what the others show it.
func TestASeatWithoutTheBeacon(t *testing.T) {
	for seed := range int64(8) {
		// For half of them rounds come later than the count, which follows the fastest that ever came.
		// Then this seat's count may be four behind: two for that, one since others may show the round before, and one on the way.
		s := newSim(t, seed, toyOptions{seats: 4, liars: 1, until: 30 * time.Minute, entries: 20, jitter: time.Duration(seed%2) * 4 * second})
		p := s.seats[3]
		p.dry = 100 * time.Hour
		s.at(10*time.Minute, func() { s.nap(p) })
		s.at(s.o.until+15*time.Minute, func() {
			if c := p.core.core; c.blind || c.beacon.Round == 0 || c.round()+4 < s.round() {
				t.Errorf("seed %d: at round %d it waits is %v, and its count is %d", seed, s.round(), c.blind, c.round())
			}
		})
		if errs := s.run(); len(errs) > 0 {
			t.Errorf("seed %d: %v", seed, errs)
		}
	}
}

// A program that just started may have been off for long, so it waits like one that woke.
func TestAStartIsLikeWaking(t *testing.T) {
	b := newBench(t, 0)
	b.s.now, b.now, b.dark = time.Minute, time.Minute, true
	b.start()
	if b.asked(1000, b.now); !b.core.late() {
		t.Error("a round that it asked for before is enough")
	}
	b.wait(second)
	if b.round(1001); b.core.late() {
		t.Error("it still waits though it asked for a round since")
	}
}
