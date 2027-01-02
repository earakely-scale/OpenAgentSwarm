package agree

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"testing"
	"time"
)

// These tests have a computer come back with an old copy of its disk, and look at who tells it what it signed since.

// A new key's record is checked against what others hold of that key, as the first key's is.
func TestAnOldRecordOfANewKey(t *testing.T) {
	for _, newest := range []bool{true, false} {
		t.Run(fmt.Sprint("shown its newest ", newest), func(t *testing.T) {
			f := newForgot(t, 2)
			f.pass(time.Minute, 1)
			f.hear(Event{Entry: &f.names})
			f.hear(Event{})
			joined, ok := f.renewed()
			if !ok {
				t.Fatal("no join")
			}
			old := toyRecord{bytes.Clone(f.recordOf(f.key).data), f.recordOf(f.key).raised}
			f.tell(1, Signed{Kind: Joins})
			for i := 0; i < 1200 && len(f.core.rec.Signed) < 2; i++ {
				f.pass(second, 1)
			}
			x := f.core.rec.Signed[len(f.core.rec.Signed)-1]
			if x.Attempt == 0 || x.Seat != f.s.names[0] {
				t.Fatalf("not what the test needs: %+v", x)
			}
			*f.recordOf(f.key) = old
			f.retired = ""
			f.start()
			shows := []Signed{joined}
			if newest {
				shows = append(shows, x)
			}
			f.hearAnswer(1, f.answer(1, f.asks[0], shows...))
			f.hear(Event{})
			if signs := f.core.renewed(); signs == newest {
				t.Errorf("it signs on with the new key: %v, %q", signs, f.retired)
			}
		})
	}
}

// So is a record that has what the key signed about the newest attempt, and lacks something about one before. A seat may say late
// that it holds a start.
func TestAnOldRecordOfAnEarlierAttempt(t *testing.T) {
	for _, lacks := range []bool{true, false} {
		f := newForgot(t, 2)
		f.pass(time.Minute, 1)
		f.hear(Event{Entry: &f.names})
		f.hear(Event{})
		joined, ok := f.renewed()
		if !ok {
			t.Fatal("no join")
		}
		shows := []Signed{joined}
		for _, at := range []uint64{9, 8} {
			x := Signed{Kind: Holds, Attempt: at, Batch: ID{byte(at)}, Seat: f.s.names[0]}
			x.Sig = toySign(f.key, x.Statement(f.s.cfg.Epoch))
			shows = append(shows, x)
			f.seat.disk[onwardFile+x.Batch.String()] = []byte("{}")
		}
		r := f.core.rec
		r.add(shows[1])
		if !r.allows(shows[2]) {
			t.Fatal("it can't have signed that")
		}
		if !lacks {
			r.add(shows[2])
		}
		r.Number += 2
		*f.recordOf(f.key) = toyRecord{r.bytes(), r.Number}
		f.start()
		f.hearAnswer(1, f.answer(1, f.asks[0], shows...))
		f.hear(Event{})
		if signs := f.core.renewed(); signs == lacks {
			t.Errorf("with a record that lacks something: %v, it signs on: %v, %q", lacks, signs, f.retired)
		}
	}
}

// Someone shows a seat its own join with a new key while it signs with the old one. So it lost that one once, and stops.
func TestAnOldKeyAfterANewOne(t *testing.T) {
	l := newLost(t, 7)
	l.one(l.again(l.seat.i, 1))
	l.hear(Event{})
	if l.retired == "" {
		t.Error("it signs on with a key that it replaced")
	}
}

// What a new key signs twice is proof as well.
func TestANewKeyThatSignsTwice(t *testing.T) {
	l := newLost(t, 7)
	l.run(2*time.Minute, l.rest()...)
	i := l.losers[0]
	l.join(i)
	var found *Twice
	for _, id := range []ID{{3}, {4}} {
		x := l.by(i, Signed{Kind: Vote, Attempt: 1, Batch: id})
		for _, e := range l.core.Handle(Event{Now: l.now, From: x.Seat, Message: &Message{Signed: []Signed{x}}}) {
			if e.Caught != "" {
				found = e.Twice
			}
		}
	}
	if found == nil {
		t.Fatal("nobody says so")
	}
	if err := found.Check(l.s.cfg.Epoch.Swarm, l.fresh(i), l.s.cfg.Verify); err != nil {
		t.Errorf("the proof doesn't hold: %v", err)
	}
}

// A leader that lost the record of a batch is told of it by those who have the batch, also when they can't vote for it yet.
func TestAnswersNameTheBatchLed(t *testing.T) {
	leader, others := places(t)
	batch := proposed(t)
	b := newBench(t, others[0])
	b.hearAnswer(others[1], b.answer(others[1], b.asks[0]))
	b.hearAnswer(leader, b.answer(leader, b.asks[0]))
	b.hear(Event{From: b.s.names[leader], Message: &Message{Batches: []Batch{batch}}}) // without its entry
	b.sent = nil
	r := newBench(t, leader) // its record is empty again
	b.hear(Event{From: b.s.names[leader], Message: &Message{Ask: &Ask{Nonce: r.asks[0], View: 1}}})
	for _, m := range b.sent {
		if m.Answer == nil {
			continue
		}
		if m.Answer.Led == nil || m.Answer.Led.Header.ID() != batch.Header.ID() {
			t.Error("the answer hides the batch that the asker signed")
		}
		r.hear(Event{From: b.s.names[others[0]], Message: &m})
	}
	r.hearAnswer(others[1], r.answer(others[1], r.asks[0]))
	e := toyEntry{Author: "bob", N: 1}.entry()
	r.hear(Event{Entry: &e})
	if r.retired == "" || len(r.batches) > 0 && r.batches[0].Header.ID() != batch.Header.ID() {
		t.Errorf("it retired %q, and leads the view again with %d batches", r.retired, len(r.batches))
	}
}

// Only this seat's own signature on a batch of this epoch counts as a batch that it led. Otherwise one of the others could make it
// stop.
func TestAFalseWordOfABatchLed(t *testing.T) {
	leader, others := places(t)
	batch := proposed(t)
	for name, edit := range map[string]func(l *Led){
		"its own":                func(*Led) {},
		"nobody's":               func(l *Led) { l.Sig = []byte("x") },
		"of the epoch before":    func(l *Led) { l.Header.EpochName.Number-- },
		"another seat's view":    func(l *Led) { l.Header.View++ },
		"signed by another seat": func(l *Led) { l.Sig = nil },
	} {
		b := newBench(t, leader)
		l := Led{batch.Header, nil}
		edit(&l)
		if l.Sig == nil {
			l.Sig = toySign(b.s.cfg.Seats[leader].Key, l.Header.Statement())
		}
		if name == "signed by another seat" {
			l.Sig = toySign(b.s.cfg.Seats[others[0]].Key, l.Header.Statement())
		}
		a := Answer{Nonce: b.asks[0], To: b.s.names[leader], Yours: []Signed{}, Mine: []Signed{}, Led: &l}
		a.Sig = toySign(b.s.cfg.Seats[others[0]].Machine, a.statement(b.s.cfg.Epoch, b.s.names[others[0]]))
		b.hearAnswer(others[0], a)
		if stops := b.retired != ""; stops != (name == "its own") {
			t.Errorf("%s: it stops: %v", name, stops)
		}
	}
}

// So is a leader whose batch came too late, and one whose batch was the last before the program started again.
func TestAnswersNameOlderBatches(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[2], []Entry{f.next}, f.skipped)
	for _, k := range []Kind{Vote, Final} {
		for _, i := range []int{f.lead[0], f.lead[1], f.lead[3]} {
			b.tell(i, Signed{Kind: k, View: 2, Batch: f.skipped.Header.ID()})
		}
	}
	if b.core.final.view != 2 {
		t.Fatal("the second view's batch isn't final")
	}
	led := func(i int) (id ID) {
		b.sent = nil
		b.hear(Event{From: b.s.names[i], Message: &Message{Ask: &Ask{Nonce: ID{1}, View: 1}}})
		for _, m := range b.sent {
			if m.Answer != nil && m.Answer.Led != nil {
				id = m.Answer.Led.Header.ID()
			}
		}
		return id
	}
	if led(f.lead[1]) != f.skipped.Header.ID() || led(f.lead[0]) != (ID{}) {
		t.Error("it names another batch than the one it has")
	}
	b.hear(Event{From: b.s.names[f.lead[0]], Message: &Message{Batches: []Batch{f.first}}})
	if led(f.lead[0]) != f.first.Header.ID() {
		t.Error("it doesn't name one that came too late")
	}
	if b.core.nodes[f.first.Header.ID()] != nil {
		t.Error("it keeps one that came too late")
	}
	b.seat.final = b.core.finality
	b.start()
	if b.core.final.view != 2 || led(f.lead[1]) != f.skipped.Header.ID() {
		t.Error("once it started again it doesn't name the last one")
	}
}

// A seat whose batch still runs when it joins those who go on, or goes on alone, doesn't sign the batch any more.
func TestNoBatchAfterJoining(t *testing.T) {
	for _, k := range []Kind{Joins, Alone} {
		t.Run(string(k), func(t *testing.T) { noBatchAfter(t, k) })
	}
}

func noBatchAfter(t *testing.T, k Kind) {
	s := newSim(t, 1, toyOptions{seats: 7})
	q := &quiet{lead: Leaders(s.cfg.Epoch, s.cfg.Seats, s.cfg.Order)}
	q.bench = &bench{T: t, s: s, seat: s.seats[q.lead[0]], pings: map[string]ID{}, hangs: true}
	q.start()
	for _, i := range q.rest() {
		q.hearAnswer(i, q.answer(i, q.asks[0]))
	}
	q.hear(Event{Entry: &anEntry})
	if len(q.hung) == 0 {
		t.Fatal("nothing runs")
	}
	q.core.rec.add(Signed{Kind: k})
	q.core.save()
	q.take(q.core.flush())
	_, r := q.hung[0].On.(*toyLog).run(*q.hung[0])
	q.hear(Event{Ran: &r})
	if len(q.batches) > 0 {
		t.Error("it signs a batch in a view after it said that it signs nothing more there")
	}
}

// A seat can be empty and have no keys, after its machine was cancelled. What claims to be from it isn't checked with them.
func TestASeatWithoutKeys(t *testing.T) {
	s := newSim(t, 1, toyOptions{seats: 4})
	verify := s.cfg.Verify
	s.cfg.Verify = func(key ed25519.PublicKey, data, sig []byte) bool {
		if len(key) == 0 {
			t.Error("it checks with no key") // where ed25519 panics
		}
		return verify(key, data, sig)
	}
	s.cfg.Seats[1].Machine, s.cfg.Seats[1].Key = nil, nil
	b := &bench{T: t, s: s, seat: s.seats[0], pings: map[string]ID{}}
	b.start()
	sig := make([]byte, 64)
	for _, m := range []Message{
		{Answer: &Answer{Nonce: b.asks[0], To: s.names[0], Yours: []Signed{}, Mine: []Signed{}, Sig: sig}},
		{Signed: []Signed{{Seat: s.names[1], Kind: Here, View: 2, Sig: sig}, {Seat: s.names[1], Kind: Joins, Sig: sig}}},
		{Notes: []Note{{Seat: s.names[1], About: s.names[2], What: IsSilent, Watched: 400, Round: 1000, Sig: sig}}},
		{Pong: &Pong{Nonce: b.pings[s.names[1]], To: s.names[0], Person: s.names[1], Sig: sig}},
	} {
		b.hear(Event{From: s.names[1], Message: &m})
	}
	if b.core.start == nil || len(b.core.turn(2).heres) > 0 {
		t.Error("it takes what nobody signed for an answer")
	}
}

// A computer that went back twice may have named two new keys at one place of its chain. The one whose record is gone doesn't keep
// the seat from joining with the other.
func TestTwoNewKeysAtOnePlace(t *testing.T) {
	for _, first := range []bool{true, false} { // in the order by name
		f := newForgot(t, 2)
		gone := f.names
		for salt := 1; gone.ID == f.names.ID || gone.ID < f.names.ID != first; salt++ {
			gone = toyEntry{Author: f.s.names[0], N: 1, Seat: "key", Holds: []byte("a key without a record"), Salt: salt}.entry()
		}
		f.hear(Event{Entry: &gone})
		if _, ok := f.renewed(); ok {
			t.Fatal("it joined with a key whose record it doesn't have")
		}
		f.hear(Event{Entry: &f.names})
		f.hear(Event{})
		if _, ok := f.renewed(); !ok {
			t.Errorf("no join, and the key without a record comes first: %v", first)
		}
	}
}

// Whole computers go back by seconds or minutes, records and all, and ask the others what they signed since. A single seat has
// nobody to ask.
func TestSimulationsOfOldImages(t *testing.T) {
	for _, n := range []int{2, 3, 4, 7} {
		for name, o := range map[string]toyOptions{
			"plain":  {until: time.Hour},
			"days":   {until: time.Hour, day: 200, joiners: 1},
			"losers": {until: time.Hour, day: 200, joiners: 1, losers: max(1, n/2)},
			"half":   {until: 3 * time.Hour, gone: n - n/2 - 1},
		} {
			t.Run(fmt.Sprintf("%d %s", n, name), func(t *testing.T) {
				t.Parallel()
				o.seats, o.images, o.entries = n, 12, 60
				simulate(t, o)
			})
		}
	}
}
