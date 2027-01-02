package agree

import (
	"bytes"
	"slices"
	"testing"
	"time"
)

// forgot is a seat without its record. Its machine has made a new key, and named it in the entry.
type forgot struct {
	*quiet
	key   []byte
	names Entry
}

func newForgot(t *testing.T, seats int) *forgot {
	s := newSim(t, 1, toyOptions{seats: seats})
	f := &forgot{quiet: &quiet{lead: Leaders(s.cfg.Epoch, s.cfg.Seats, s.cfg.Order)}}
	f.bench = &bench{T: t, s: s, seat: s.seats[0], pings: map[string]ID{}}
	f.kept().data = nil
	f.key = f.seat.newKey(s.names[0])
	f.names = toyEntry{Author: s.names[0], N: 1, Seat: "key", Holds: f.key}.entry()
	f.open()
	return f
}

func (f *forgot) open() {
	f.start()
	for _, i := range f.rest() {
		f.hearAnswer(i, f.answer(i, f.asks[0]))
	}
}

// renewed is its join with the new key, if it made one.
func (f *forgot) renewed() (Signed, bool) {
	i := slices.IndexFunc(f.signed, func(x Signed) bool { return x.Kind == Joins && x.Seat == f.s.names[0] && x.New != nil })
	if i < 0 {
		return Signed{}, false
	}
	return f.signed[i], true
}

// A seat that lost its record joins with the new key only if the others can't go on without it and everyone is there.
func TestWhenASeatRenews(t *testing.T) {
	for name, c := range map[string]struct {
		seats int
		run   func(f *forgot)
		joins bool
	}{
		"one of two": {2, func(f *forgot) { f.hear(Event{Entry: &f.names}) }, true},
		"it has its record": {2, func(f *forgot) {
			f.core.retired = ""
			f.hear(Event{Entry: &f.names})
		}, false},
		"the log is split": {2, func(f *forgot) {
			f.core.split = true
			f.hear(Event{Entry: &f.names})
		}, false},
		"the other is gone": {2, func(f *forgot) {
			f.pass(3 * time.Minute)
			f.hear(Event{Entry: &f.names})
		}, false},
		"two of three have theirs": {3, func(f *forgot) { f.hear(Event{Entry: &f.names}) }, false},
		"no record for the key": {2, func(f *forgot) {
			delete(f.seat.records, string(f.key))
			f.hear(Event{Entry: &f.names})
		}, false},
		"another's entry": {2, func(f *forgot) {
			e := toyEntry{Author: f.s.names[1], N: 1, Seat: "key", Holds: f.key}.entry()
			f.hear(Event{Entry: &e})
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newForgot(t, c.seats)
			f.pass(time.Minute, f.rest()...)
			if _, ok := f.renewed(); ok {
				t.Fatal("it joins before its machine has named a key")
			}
			c.run(f)
			f.hear(Event{})
			s, ok := f.renewed()
			if ok != c.joins || f.core.renewed() != c.joins {
				t.Fatalf("it joins with the new key: %v, and would sign with it: %v", ok, f.core.renewed())
			}
			if !ok {
				return
			}
			if rec := parseRecord(f.seat.records[string(f.key)].data); !bytes.Equal(s.Sig, toySign(f.key, s.Statement(f.s.cfg.Epoch))) || !rec.joined() {
				t.Fatal("the new key didn't sign it, or its record doesn't have it")
			}
			f.sent = nil // the first may be lost
			f.pass(2 * shareAgain)
			if !slices.ContainsFunc(f.sent, func(m Message) bool {
				return slices.ContainsFunc(m.Signed, func(x Signed) bool { return x.Kind == Joins && x.New != nil })
			}) {
				t.Error("it says only once that it joins")
			}
		})
	}
}

// At the end of an epoch one of two seats lost its record, and the other holds the end and said so. That one votes for nothing
// but the next epoch as the log has it, and so does the one with the new key: they begin it together, as a release does.
func TestWhoLostItsRecordLeavesWithWhoMoved(t *testing.T) {
	f := newForgot(t, 2)
	b := Batch{Header: Header{V: 1, EpochName: f.s.cfg.Epoch, View: 1, Parent: f.s.cfg.Epoch.Start, Head: f.core.base.log.Head()}}
	last := &node{id: b.Header.ID(), view: 1, batch: &b, parent: f.core.base, status: valid, log: f.core.base.log, ends: true, closed: true, whole: true}
	f.core.nodes[last.id] = last
	f.core.finish(last, []Signed{f.by(0, Signed{Kind: Final, View: 1, Batch: last.id}), f.by(1, Signed{Kind: Final, View: 1, Batch: last.id})})
	f.tell(1, Signed{Kind: Moves, Batch: last.id})
	f.pass(time.Minute, 1)
	f.hear(Event{Entry: &f.names})
	f.hear(Event{})
	if _, ok := f.renewed(); !ok || f.has(Moves) || f.core.Over() {
		t.Fatalf("it joins: %v, it says that it moved: %v, and the epoch is over: %v", ok, f.has(Moves), f.core.Over())
	}
	f.tell(1, Signed{Kind: Joins})
	plain := f.core.plain()
	for i := 0; !f.core.Over(); i++ {
		if i > 600 {
			t.Fatalf("it doesn't get out; attempt %d, and it signed %+v", f.core.on.at, f.signed)
		}
		f.pass(second, 1)
		at := f.core.on.at
		for _, k := range []Kind{Starts, Vote, Holds, Final} {
			if at > 0 && (k != Starts || f.core.leads(at) == 1) {
				f.hear(Event{From: f.s.names[1], Message: &Message{On: []Onward{plain}, Signed: []Signed{f.by(1, Signed{Kind: k, Attempt: at, Batch: plain.ID()})}}})
			}
		}
	}
	signed := 0
	for _, x := range f.signed {
		if x.Seat == f.s.names[0] && x.Attempt > 0 && (x.Kind == Vote || x.Kind == Final) {
			signed++
			if x.Batch != plain.ID() || !bytes.Equal(x.Sig, toySign(f.key, x.Statement(f.s.cfg.Epoch))) {
				t.Errorf("it signs %+v, for something else or with the lost key", x)
			}
		}
	}
	if signed < 2 {
		t.Errorf("it signs %d times in the attempts", signed)
	}
	if end := f.core.finality.End; end.On != nil || len(signers(end.Released)) != 2 {
		t.Errorf("it isn't a release by both: %+v", end)
	} else if !slices.ContainsFunc(end.Released, func(x Signed) bool { return x.New != nil && x.New.ID == f.names.ID }) {
		t.Error("the release doesn't show whose the new key is")
	}
}

// Started again, it goes on with the key that it joined with, which the others show it. If that key's record doesn't say so,
// that is lost too.
func TestASeatRenewsOnce(t *testing.T) {
	for _, lost := range []bool{false, true} {
		f := newForgot(t, 2)
		f.pass(time.Minute, 1)
		f.hear(Event{Entry: &f.names})
		f.hear(Event{})
		s, ok := f.renewed()
		if !ok {
			t.Fatal("it doesn't join")
		}
		if f.retired = ""; lost {
			_, fresh := NewRecord()
			f.seat.records[string(f.key)] = &toyRecord{data: fresh}
		}
		f.open()
		f.hear(Event{From: f.s.names[1], Message: &Message{Signed: []Signed{s}}})
		f.hear(Event{})
		if went := f.core.renewed(); went == lost {
			t.Errorf("the new key's record is lost: %v, and it goes on with it: %v", lost, went)
		}
	}
}

// A computer that went back has an older copy of the new key's record, which still says that the seat joined. It doesn't say
// all that the key signed since, so the seat doesn't go on with it.
func TestAnOlderRecordOfTheNewKey(t *testing.T) {
	for _, old := range []bool{false, true} {
		f := newForgot(t, 2)
		f.pass(time.Minute, 1)
		f.hear(Event{Entry: &f.names})
		f.hear(Event{})
		joined, ok := f.renewed()
		if !ok {
			t.Fatal("it doesn't join")
		}
		if f.retired = ""; old {
			f.seat.records[string(f.key)].raised++ // the number beside it, which doesn't go back with it
		}
		f.open()
		f.hear(Event{From: f.s.names[1], Message: &Message{Signed: []Signed{joined}}})
		f.hear(Event{})
		if went := f.core.renewed(); went == old {
			t.Errorf("the record is an older one: %v, and it goes on with the key: %v", old, went)
		}
	}
}

// A batch that the lost key signed says nothing of the new one. What the new one signed and its record doesn't have does:
// then that key is lost too, at once, whoever shows its join again in the same message.
func TestWhatTheNewKeysRecordDoesntHave(t *testing.T) {
	f := newForgot(t, 2)
	f.pass(time.Minute, 1)
	f.hear(Event{Entry: &f.names})
	f.hear(Event{})
	joined, ok := f.renewed()
	if !ok {
		t.Fatal("it doesn't join")
	}
	view := uint64(1)
	for f.core.leader(view) != f.seat.i {
		view++
	}
	b := Batch{Header: Header{V: 1, EpochName: f.s.cfg.Epoch, View: view, Parent: f.s.cfg.Epoch.Start}}
	b.Header.Body, b.Header.Proof = hashOf("body", b.Body), hashOf("proof", b.Proof)
	b.Sig = toySign(f.s.cfg.Seats[f.seat.i].Key, b.Header.Statement())
	f.hear(Event{From: f.s.names[1], Message: &Message{Batches: []Batch{b}}})
	if f.core.nodes[b.Header.ID()] == nil {
		t.Fatal("it doesn't take the batch")
	}
	if !f.core.renewed() || f.seat.records[string(f.key)].data == nil {
		t.Fatal("it drops the new key for what the old one signed")
	}

	x := Signed{Kind: Vote, Attempt: 3, Batch: ID{3}, Seat: f.s.names[f.seat.i]}
	x.Sig = toySign(f.key, x.Statement(f.s.cfg.Epoch))
	f.hear(Event{From: f.s.names[1], Message: &Message{Signed: []Signed{joined, x}}})
	f.hear(Event{From: f.s.names[1], Message: &Message{Signed: []Signed{joined}}})
	if f.core.renewed() || f.seat.records[string(f.key)].data != nil {
		t.Fatal("it signs on with a key whose record isn't the newest")
	}
}

// What ends a new key may be something that the seat doesn't keep: the lost key signed the same in that attempt, and the new one
// a later one. So it remembers the key itself, which others go on showing.
func TestADroppedKeyStaysDropped(t *testing.T) {
	f := newForgot(t, 2)
	f.pass(time.Minute, 1)
	f.hear(Event{Entry: &f.names})
	f.hear(Event{})
	joined, ok := f.renewed()
	if !ok {
		t.Fatal("it doesn't join")
	}
	x := Signed{Kind: Vote, Attempt: 1, Batch: ID{3}, Seat: f.s.names[f.seat.i]}
	lost := x
	lost.Sig = toySign(f.s.cfg.Seats[f.seat.i].Key, x.Statement(f.s.cfg.Epoch))
	x.Sig = toySign(f.key, x.Statement(f.s.cfg.Epoch))
	f.hear(Event{From: f.s.names[1], Message: &Message{Signed: []Signed{lost}}})
	if !f.core.sign(Signed{Kind: Vote, Attempt: 2, Batch: ID{4}}) || !f.core.renewed() {
		t.Fatal("it doesn't sign with the new key")
	}
	later, _ := f.core.rec.in(Vote, 2)
	f.hear(Event{From: f.s.names[1], Message: &Message{Signed: []Signed{later}}})
	f.hear(Event{From: f.s.names[1], Message: &Message{Signed: []Signed{joined, x}}})
	if f.core.renewed() {
		t.Fatal("it takes up a key again that it dropped")
	}
}

func TestNewKeysKept(t *testing.T) {
	l := newLost(t, 7)
	l.run(2*time.Minute, l.rest()...)
	i := l.losers[0]
	for n := range maxRenewals + 2 {
		l.one(l.again(i, n+1))
	}
	if got := len(l.core.on.news[i]); got != maxRenewals {
		t.Errorf("it keeps %d new keys of one seat", got)
	}
}

// A new key signs about going on, and nothing in the views.
func TestANewKeySignsInNoView(t *testing.T) {
	l := newLost(t, 7)
	l.run(2*time.Minute, l.rest()...)
	l.join(l.losers...)
	for _, k := range []Kind{Vote, Final, Skip} {
		x := Signed{Kind: k, View: 1, Batch: ID{3}}
		if k == Skip {
			x.Batch = ID{}
		}
		l.one(l.by(l.losers[0], x))
	}
	if l.one(l.by(l.losers[0], Signed{Kind: Moves, Batch: ID{3}})); len(l.core.on.moved[ID{3}]) > 0 {
		t.Error("it counts that a seat moved which had joined")
	}
	if v := l.core.turns[1]; v != nil {
		if _, skips := v.skips[l.losers[0]]; skips || len(v.votes)+len(v.finals) > 0 {
			t.Errorf("it counts %+v", v)
		}
	}
	e := l.names(l.losers[0])
	if (Signed{Kind: Vote, Seat: l.s.names[0], View: 1, Batch: ID{3}, New: &e}).wellFormed() {
		t.Error("a vote may name a new key")
	}
}

// More than half with their records aren't enough for a start that leaves nobody out.
func TestHowManyAreEnough(t *testing.T) {
	p := panel{n: 5}
	five := func(news, whole int) map[int]Signed {
		by := map[int]Signed{}
		for i := range news + whole {
			if by[i] = (Signed{}); i < news {
				by[i] = Signed{by: "new"}
			}
		}
		return by
	}
	for _, c := range []struct {
		news, whole int
		all, want   bool
	}{{0, 3, false, true}, {0, 2, false, false}, {2, 2, false, false}, {3, 2, false, true}, {0, 3, true, false}, {0, 4, true, false}, {3, 2, true, true}} {
		if got := p.enough(Onward{All: c.all}, five(c.news, c.whole)); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

// The start names the newest key of each, and none that the log has by now.
func TestWhichKeysAStartNames(t *testing.T) {
	l := newLost(t, 1)
	l.run(2*time.Minute, l.rest()...)
	a, b := l.losers[0], l.losers[1]
	l.one(l.again(a, 1))
	newest := l.again(a, 2)
	l.one(newest)
	l.join(l.losers[1:]...)
	places := l.core.final.log.(*toyLog).places
	p := places[l.s.names[b]]
	p.Key, p.Signs = l.fresh(b), l.fresh(b)
	places[l.s.names[b]] = p
	l.run(5*second, l.rest()...)
	o, ok := l.core.together(l.core.final)
	if !ok || len(o.Keys) != len(l.losers)-1 {
		t.Fatalf("a start: %v, with %d keys", ok, len(o.Keys))
	}
	if !slices.ContainsFunc(o.Keys, func(e Entry) bool { return e.hash() == newest.Batch }) {
		t.Error("it names a key that the seat has lost too")
	}
}

// A seat's own key there is the one that it has the record of, though it joined with another later and lost that too.
func TestASeatNamesTheKeyItHas(t *testing.T) {
	f := newForgot(t, 2)
	f.pass(time.Minute, 1)
	f.hear(Event{Entry: &f.names})
	f.hear(Event{})
	lost := f.seat.newKey(f.s.names[0])
	delete(f.seat.records, string(lost))
	e := toyEntry{Author: f.s.names[0], N: 2, Seat: "key", Holds: lost}.entry()
	x := Signed{Kind: Joins, Batch: e.hash(), New: &e, Seat: f.s.names[0]}
	x.Sig = toySign(lost, x.Statement(f.s.cfg.Epoch))
	f.hear(Event{From: f.s.names[1], Message: &Message{Signed: []Signed{x}}})
	if n := len(f.core.on.news[0]); n != 2 || !bytes.Equal(f.core.key, f.key) {
		t.Fatalf("it knows %d new keys of its own, and signs with %s", n, f.core.key)
	}
	f.pass(5*second, 1)
	if o, ok := f.core.together(f.core.final); !ok || len(o.Keys) != 1 || o.Keys[0].ID != f.names.ID {
		t.Errorf("it would start with %+v", o.Keys)
	}
}

// Whoever heard nothing of the new keys can check the end of the epoch by itself.
func TestTheEndShowsWhoseTheNewKeysAre(t *testing.T) {
	l := newLost(t, 1)
	l.begin()
	l.run(time.Minute, l.rest()...)
	o := l.start(l.losers...)
	l.says(Vote, 1, o, l.rest()...)
	l.says(Final, 1, o, l.rest()...)
	if !l.core.Over() {
		t.Fatal("the epoch isn't over")
	}
	end := l.core.finality.End
	m := Message{On: []Onward{*end.On}, Signed: end.Finals}
	q := newQuietOf(t, 7, 3)
	if q.hear(Event{Message: &m}); !q.core.Over() {
		t.Fatal("someone who was behind doesn't follow")
	}

	// One that went on with others from the same batch, and has nothing final since, follows too.
	s := newSim(t, 1, toyOptions{seats: 7})
	p, _ := NewProgram(s.computer(s.seats[0]))
	log, err := s.cfg.Base.GoOn(Onward{Seats: s.cfg.Seats[:4]})
	if err != nil {
		t.Fatal(err)
	}
	batch := Batch{Header: Header{EpochName: s.cfg.Epoch, View: 1}}
	was := &Finality{Epoch: s.cfg.Epoch, Log: s.cfg.Base, End: &Start{Epoch: s.cfg.Epoch, Batch: batch, Seats: s.cfg.Seats, Released: []Signed{{Kind: Moves}}}}
	p.c.Past = func(EpochName) (*Finality, bool) { return was, true }
	p.c.Epoch = EpochName{Swarm: "test", Number: 2, Start: batch.Header.ID()}
	p.core.c.Epoch, p.core.finality = p.c.Epoch, nil
	on := *end.On
	on.Batch, on.Head = batch.Header.ID(), log.Head()
	finals := slices.Clone(m.Signed)
	for i, x := range finals {
		if x.Kind != Final {
			continue
		}
		x.Batch = on.ID()
		key := s.cfg.Seats[slices.Index(s.names, x.Seat)].Key
		if x.by != "" {
			key = []byte(x.by)
		}
		x.by, x.Sig = "", toySign(key, x.Statement(s.cfg.Epoch))
		finals[i] = x
	}
	f := p.overtaken(s.cfg.Epoch, &Message{On: []Onward{on}, Signed: finals})
	if f == nil || p.split {
		t.Fatalf("it doesn't follow those who all went on: %+v, split %v", f, p.split)
	}
	if n := len(f.End.Finals); n != 7+len(l.losers) {
		t.Errorf("its proof has %d signatures", n)
	}
}

// Nothing answers with the old key only once the machine has answered without it for a minute.
func TestWhenAKeyIsGone(t *testing.T) {
	w := &Watch{me: "me", people: map[string]*watched{"x": {up: 0, heard: 0, keyUp: -1}}}
	for _, c := range []struct {
		now  time.Duration
		want bool
	}{{20 * second, false}, {pingEvery - second, false}, {pingEvery, true}} {
		w.people["x"].heard = c.now
		if got := w.gone(c.now, "x"); got != c.want {
			t.Errorf("after %v: %v", c.now, got)
		}
	}
}
