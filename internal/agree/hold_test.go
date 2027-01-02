package agree

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
)

// These tests have a dishonest seat or author make the others hold, want or owe entries that get in the way of others'.

// three runs the programs of three seats. The leader of the first view does only what a test has it send.
func three(t *testing.T, f *fixture) *sim {
	s := newSim(t, 1, toyOptions{seats: 4})
	s.calm = true
	for _, i := range f.lead[1:] {
		s.start(s.seats[i])
	}
	s.rounds()
	return s
}

// rounds has every seat get the beacon's rounds.
func (s *sim) rounds() {
	for _, p := range s.seats {
		s.handle(p, Event{Beacon: &Beacon{Round: s.round(), Signature: fmt.Sprint(s.round())}})
	}
	s.at(3*second, s.rounds)
}

// gives has the first leader send the three a message.
func (s *sim) gives(at time.Duration, f *fixture, m Message) {
	m.Epoch = s.cfg.Epoch
	s.at(at, func() {
		for _, i := range f.lead[1:] {
			s.handle(s.seats[i], Event{From: s.names[f.lead[0]], Message: &m})
		}
	})
}

// A batch names as the place that failed one that none of its entries has. The others don't take it for someone else's, and
// wait for nobody's sake.
func TestABatchThatSaysAPlaceFailed(t *testing.T) {
	f := newFixture(t)
	for name, tool := range map[string]Entry{
		"someone else's entry":               f.more,
		"someone else's, which can't follow": toyEntry{Author: "cat", N: 5, Prev: "nowhere"}.entry(),
		"another entry for the place":        toyEntry{Author: "bob", N: 1, Prev: "nowhere"}.entry(),
	} {
		t.Run(name, func(t *testing.T) {
			s := three(t, f)
			other := toyEntry{Author: "dan", N: 1}.entry()
			for _, e := range []Entry{f.next, other, tool} {
				s.at(2*second, func() { s.submit(e, 1<<30) })
			}
			s.gives(8*second, f, Message{Entries: []Entry{tool}, Batches: []Batch{f.forge(t, f.first, func(_ *bench, x *Batch) {
				x.Body.Ends, x.Body.Entries, x.Body.Only = 0, []string{tool.ID}, &order.Place{ID: tool.ID, Author: "bob", N: 1}
			})}})
			s.advance(2 * time.Minute)
			for _, i := range f.lead[1:] {
				if p := s.seats[i]; !p.logged[f.next.ID] || !p.logged[other.ID] {
					t.Errorf("seat %d is in view %d after two minutes, and has bob's entry %v, dan's %v", i, p.core.core.view, p.logged[f.next.ID], p.logged[other.ID])
				}
			}
			if len(s.errs) > 0 {
				t.Error(s.errs)
			}
		})
	}
}

// One author signs more entries that can't follow yet than a seat holds at all. Another's still gets in.
func TestOneAuthorCantFillASeat(t *testing.T) {
	f := newFixture(t)
	for name, n := range map[string]func(k int) uint64{
		"far ahead":     func(k int) uint64 { return uint64(k + 1000) },
		"close":         func(k int) uint64 { return uint64(k%200 + 2) },
		"for one place": func(int) uint64 { return 2 },
	} {
		t.Run(name, func(t *testing.T) {
			s := three(t, f)
			s.at(second, func() {
				for k := range maxHeld {
					e := toyEntry{Author: "eve", N: n(k), Prev: fmt.Sprint("nowhere ", k)}.entry()
					for _, i := range f.lead[1:] {
						s.handle(s.seats[i], Event{From: s.names[f.lead[0]], Message: &Message{Epoch: s.cfg.Epoch, Entries: []Entry{e}}})
					}
				}
			})
			s.at(10*second, func() { s.submit(f.next, 1<<30) })
			s.advance(3 * time.Minute)
			for _, i := range f.lead[1:] {
				p := s.seats[i]
				if !p.logged[f.next.ID] {
					t.Errorf("seat %d holds %d entries, and bob's isn't logged after three minutes", i, len(p.core.core.entries))
				}
				if held := len(p.core.core.entries); held > 2*maxAhead+10 {
					t.Errorf("seat %d holds %d entries of one author", i, held)
				}
			}
		})
	}
}

// The only seat stops once it signed that it is owed entries, and their author is away. It still has them afterwards.
func TestOwedEntriesSurviveAStop(t *testing.T) {
	s := newSim(t, 1, toyOptions{seats: 1})
	s.calm = true
	p := s.seats[0]
	s.start(p)
	s.rounds()
	prev := ""
	var all []Entry // more than one batch takes of one person, and a slow first one, so that the rest is held for over 5 s
	for n := range 40 {
		e := toyEntry{Author: "ann", N: uint64(n + 1), Prev: prev, Takes: second / 2}.entry()
		prev = e.ID
		all = append(all, e)
	}
	s.at(10*second, func() {
		for _, e := range all {
			s.handle(p, Event{Entry: &e})
		}
	})
	last := all[len(all)-1].ID
	for range 1200 {
		s.advance(s.now + 100*time.Millisecond)
		if f := p.core.core.finality; f != nil && len(f.Votes) > 0 && len(f.Votes[0].List) > 0 && !p.logged[last] {
			break
		}
	}
	if p.logged[last] || p.core.core.final.view == 0 {
		t.Fatal("it is owed nothing")
	}
	owed := p.core.core.finality.Votes[0].List
	s.stop(p)
	s.at(second, func() { s.start(p) })
	s.advance(s.now + 2*second)
	other := toyEntry{Author: "bob", N: 1}.entry()
	s.submit(other, 1<<30)
	s.advance(s.now + 10*time.Minute)
	if !p.logged[other.ID] {
		t.Errorf("bob's entry isn't logged after ten minutes, and it wants %d entries", len(p.core.core.wanted))
	}
	for _, id := range owed {
		if !p.logged[id] {
			t.Error("an entry that it is owed isn't logged")
		}
	}
	for name := range p.disk {
		if strings.HasPrefix(name, entryFile) {
			t.Errorf("%s is still on the disk", name)
		}
	}
}

// A slow seat holds the newest batch and its entry when an older batch becomes final. The entry is signed with a key that a
// batch between them brings, so it can't be logged yet, and is kept all the same.
func TestKeepsAnEntryOfALaterBatch(t *testing.T) {
	f := newFixture(t)
	rotate := toyEntry{Author: "bob", N: 1, Rotate: true}.entry()
	after := toyEntry{Author: "bob", N: 2, Prev: rotate.ID, Key: 1}.entry()
	sign := func(b *bench, k Kind, v uint64, x Batch) {
		for _, i := range f.lead {
			if i != b.seat.i {
				b.tell(i, Signed{Kind: k, View: v, Batch: x.Header.ID()})
			}
		}
	}
	a := awake(t, f.lead[1], []Entry{f.opens}, f.first)
	a.hear(Event{Entry: &rotate})
	sign(a, Vote, 1, f.first)
	a.wait(4 * second)
	next := a.made()
	a = awake(t, f.lead[2], []Entry{f.opens, rotate}, f.first, next)
	for v, x := range []Batch{f.first, next} {
		sign(a, Vote, uint64(v+1), x)
		sign(a, Final, uint64(v+1), x)
	}
	a.hear(Event{Entry: &after})
	a.wait(4 * second)
	third := a.made()
	if len(third.Body.Entries) != 1 || third.Body.Entries[0] != after.ID {
		t.Fatalf("the third batch is %+v", third.Body)
	}

	b := awake(t, f.lead[3], []Entry{f.opens}, f.first)
	sign(b, Vote, 1, f.first)
	b.hangs = true // it is still running the second one
	b.hear(Event{Message: &Message{Batches: []Batch{next}, Entries: []Entry{rotate}}})
	sign(b, Vote, 2, next)
	b.hear(Event{Message: &Message{Batches: []Batch{third}, Entries: []Entry{after}}})
	sign(b, Final, 1, f.first)
	b.hangs = false
	for _, w := range b.hung {
		_, r := w.On.(*toyLog).run(*w)
		b.hear(Event{Ran: &r})
	}
	sign(b, Final, 2, next)
	sign(b, Vote, 3, third)
	sign(b, Final, 3, third)
	b.wait(second)
	if b.core.final.view != 3 {
		t.Errorf("three seats made the third batch final, and it is at view %d: %v", b.core.final.view, b.core.nodes[third.Header.ID()].why)
	}
}

// f+1 seats voted for a batch that a seat doesn't hold or can't run yet. It asks for it, and names nothing below it as the
// batch to go on from, for five minutes at most.
func TestLooksForABatchWithEnoughVotes(t *testing.T) {
	f := newFixture(t)
	for _, c := range []string{"runs", "without its entries", "not held"} {
		t.Run(c, func(t *testing.T) {
			b := awake(t, f.lead[3], []Entry{f.opens}, f.first)
			for _, i := range f.lead[:3] {
				b.tell(i, Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID()})
			}
			m := Message{Batches: []Batch{f.second}}
			if c == "runs" {
				m.Entries = []Entry{f.next, f.more}
			}
			if c != "not held" {
				b.hear(Event{Message: &m})
			}
			for _, i := range f.lead[:2] {
				b.tell(i, Signed{Kind: Vote, View: 2, Batch: f.second.Header.ID()})
			}
			n, known := b.core.pick()
			if c == "runs" {
				if !known || n.view != 2 {
					t.Error("it doesn't start from the batch")
				}
				return
			}
			if known {
				t.Errorf("it starts from view %d", n.view)
			}
			if c == "not held" {
				b.core.asked, b.core.out = map[string]time.Duration{}, nil
				b.core.pick()
				if !slices.ContainsFunc(b.core.out, func(e Effect) bool {
					return e.Send != nil && e.Send.Want != nil && slices.Contains(e.Send.Want.Batches, f.second.Header.ID())
				}) {
					t.Error("it doesn't ask for the batch")
				}
			}
			b.core.now += lacksFor - second
			if _, known := b.core.pick(); known {
				t.Error("it waits for less than five minutes")
			}
			b.core.now += 2 * second
			if n, known := b.core.pick(); !known || n.view != 1 {
				t.Error("it waits for more than five minutes")
			}
		})
	}
}

// Nobody can make a seat keep, pass on or look for long lists of entries.
func TestLongListsAreRefused(t *testing.T) {
	f := newFixture(t)
	ids := make([]string, order.MaxEntries+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("%064x", i)
	}
	b := awake(t, f.lead[3], nil)
	b.tell(f.lead[0], Signed{Kind: Skip, View: 1, List: ids[:order.MaxListed+1]})
	if n := len(b.core.turn(1).skips); n > 0 {
		t.Error("it keeps a skip that lists too many")
	}
	b.tell(f.lead[0], Signed{Kind: Skip, View: 1, List: ids[:order.MaxListed]})
	if n := len(b.core.turn(1).skips); n != 1 {
		t.Error("it refuses a skip that lists as many as it may")
	}
	b.tell(f.lead[1], Signed{Kind: Skip, View: 1, Back: make([]Return, maxBack+1)})
	if n := len(b.core.turn(1).skips); n != 1 {
		t.Error("it keeps a skip that lists too many who are back")
	}
	b.hear(Event{From: b.s.names[f.lead[0]], Message: &Message{Batches: []Batch{f.forge(t, f.first, func(_ *bench, x *Batch) { x.Body.Entries = ids })}}})
	if len(b.core.wanted) > 0 {
		t.Errorf("it wants %d entries of a batch with too many", len(b.core.wanted))
	}
}

// Nor does a seat sign such a list itself when many come back at once, and what it is owed it puts on the disk once.
func TestItsOwnListsAreShort(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[3], []Entry{f.next})
	l := *b.core.final.log.(*toyLog)
	l.places = maps.Clone(l.places)
	for i := range maxBack + 50 {
		name := fmt.Sprint("back ", i)
		l.places[name] = toyPlace{Key: []byte(name)}
		b.core.watch.people[name] = &watched{keyHeard: b.now, keyUp: 0}
	}
	n := node{log: &l}
	b.core.now = time.Hour
	for _, p := range b.core.watch.people {
		p.keyHeard = b.core.now
	}
	x := b.core.listing(Signed{Kind: Vote, View: 1, Batch: ID{1}, Seat: b.s.names[f.lead[3]]}, &n)
	if len(x.Back) != maxBack {
		t.Errorf("it lists %d who are back", len(x.Back))
	}
	b.core.out = nil
	b.core.keepOwed([]string{f.next.ID})
	b.core.keepOwed([]string{f.next.ID})
	if len(b.core.out) != 1 {
		t.Errorf("it saves the entry %d times", len(b.core.out))
	}
}

// Someone who says over and over that it is behind gets what it lacks once in two seconds.
func TestWhoIsBehindGetsItOnce(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[3], []Entry{f.next}, f.skipped)
	sent := func() (n int) {
		b.sent = nil
		for range 5 {
			b.hear(Event{From: b.s.names[f.lead[0]], Message: &Message{Ask: &Ask{Nonce: ID{1}}}})
		}
		for _, m := range b.sent {
			if m.Answer == nil {
				n++
			}
		}
		return n
	}
	for range 2 {
		b.now += pastAgain + second
		if n := sent(); n != 1 {
			t.Errorf("it sends that %d times", n)
		}
	}
}

// Once a seat holds as many entries as it can, whoever has most of them makes room for the others. Joins count as one person's.
func TestWhoMakesRoom(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[3], nil)
	put := func(author string, n uint64, class order.Class) bool {
		w := order.Waiting{ID: fmt.Sprint(author, " ", n), Author: author, Person: author, N: n, Class: class}
		if !b.core.room(w) {
			return false
		}
		b.core.entries[w.ID] = held{Entry: Entry{ID: w.ID}, w: w}
		return true
	}
	ordinary := order.Waiting{}.Class
	for i := 0; len(b.core.entries) < maxHeld-2; i++ {
		if !put(fmt.Sprint("many ", i/200), uint64(i%200+1), ordinary) {
			t.Fatal("there is no room")
		}
	}
	e := b.core.entries["many 0 200"]
	e.named = true
	b.core.entries["many 0 200"] = e
	if !put("few", 1, ordinary) || !put("few", 2, ordinary) || !put("few", 3, ordinary) || len(b.core.entries) != maxHeld {
		t.Errorf("there is no room for who has few, and it holds %d", len(b.core.entries))
	}
	if _, ok := b.core.entries["many 0 200"]; !ok {
		t.Error("one that a batch names made room")
	}
	if _, ok := b.core.entries["many 1 200"]; ok {
		t.Error("who has most keeps the last of them")
	}
	if put("many 2", 201, ordinary) {
		t.Error("who has most gets more")
	}
	joins := 0
	for i := range 2 * maxAhead {
		if put(fmt.Sprint("new ", i), 1, order.Joins) {
			joins++
		}
	}
	if joins < 150 || joins > 200 {
		t.Errorf("%d joins get in where who has most has 200 entries", joins)
	}
}

// What a batch names is kept, also if it came before the batch did. What was put on the disk goes once it isn't needed.
func TestWhatABatchNamesIsKept(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[3], nil)
	b.hear(Event{Entry: &f.next})
	if b.core.entries[f.next.ID].named {
		t.Error("no batch names it yet")
	}
	b.hear(Event{Message: &Message{Batches: []Batch{f.skipped}, Entries: []Entry{f.next}}})
	if !b.core.entries[f.next.ID].named {
		t.Error("it may make room, though a batch names it")
	}
	// Another batch of the view becomes final, so nothing names the first one's entries any more. One after it is still wanted.
	dan, eve := toyEntry{Author: "dan", N: 1}.entry(), toyEntry{Author: "eve", N: 1}.entry()
	names := func(x Batch, view uint64, parent ID, id ...string) Batch {
		return f.forge(t, x, func(_ *bench, y *Batch) { y.Header.View, y.Header.Parent, y.Body.Entries = view, parent, id })
	}
	b = awake(t, f.lead[3], []Entry{f.opens, f.next, f.more}, f.first, f.second)
	b.hear(Event{Entry: &dan})
	b.hear(Event{Message: &Message{Batches: []Batch{
		names(f.skipped, 2, f.skipped.Header.Parent, dan.ID, "gone"), names(f.skipped, 3, f.second.Header.ID(), eve.ID)}}})
	if w := b.core.wanted; !b.core.entries[dan.ID].named || !w["gone"] || !w[eve.ID] {
		t.Fatalf("not what the test needs: it wants %v", w)
	}
	for _, k := range []Kind{Vote, Final} {
		for _, i := range f.lead[:3] {
			b.tell(i, Signed{Kind: k, View: 2, Batch: f.second.Header.ID()})
		}
	}
	if b.core.final.view != 2 {
		t.Fatal("the second batch isn't final")
	}
	if b.core.entries[dan.ID].named {
		t.Error("it can't make room, though no batch names it")
	}
	if w := b.core.wanted; w["gone"] || !w[eve.ID] {
		t.Errorf("it wants %v", w)
	}
	far := toyEntry{Author: "bob", N: maxAhead + 100}.entry()
	name := entryFile + far.ID
	b.seat.disk = map[string][]byte{name: mustJSON(t, far)}
	b.start()
	if b.seat.disk[name] != nil {
		t.Error("an entry that the seat can't hold stays on the disk")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
