package agree

import (
	"fmt"
	"testing"
	"time"
)

// lost is one seat of seven that has its record, while four others have lost theirs and have made new keys.
type lost struct {
	*quiet
	whole, losers []int
	late          map[int]bool // whose old key answers still
}

func newLost(t *testing.T, leads int) *lost {
	l := &lost{quiet: newQuiet(t, leads), late: map[int]bool{}}
	rest := l.rest()
	l.whole, l.losers = rest[:2], rest[2:]
	return l
}

func (l *lost) fresh(i int) []byte { return []byte("new key of " + l.s.names[i]) }

// run lets time go by while these seats answer, those who lost their record with a new key.
func (l *lost) run(d time.Duration, there ...int) {
	for end := l.now + d; l.now < end; {
		l.now += second
		l.hear(Event{})
		for _, i := range there {
			name := l.s.names[i]
			if l.pings[name] == (ID{}) {
				continue
			}
			key := l.s.cfg.Seats[i].Key
			for _, x := range l.losers {
				if x == i && !l.late[i] {
					key = l.fresh(i)
				}
			}
			p := Pong{Nonce: l.pings[name], To: l.s.names[l.seat.i], Person: name, Key: key, At: At{Epoch: l.s.cfg.Epoch}, Worked: l.s.cfg.Epoch}
			p.Sig = toySign(l.s.cfg.Seats[i].Machine, p.statement(l.s.cfg.Epoch.Swarm))
			l.hear(Event{From: name, Message: &Message{Pong: &p}})
		}
	}
}

func (l *lost) names(i int) Entry {
	return toyEntry{Author: l.s.names[i], N: 1, Seat: "key", Holds: l.fresh(i)}.entry()
}

// by signs as a seat does that lost its record, with its new key.
func (l *lost) by(i int, x Signed) Signed {
	x.Seat = l.s.names[i]
	x.Sig = toySign(l.fresh(i), x.Statement(l.s.cfg.Epoch))
	return x
}

func (l *lost) join(seats ...int) {
	for _, i := range seats {
		e := l.names(i)
		l.hear(Event{From: l.s.names[i], Message: &Message{Signed: []Signed{l.by(i, Signed{Kind: Joins, Batch: e.hash(), New: &e})}}})
	}
}

// says has these seats sign something about a start, each with the key that it has.
func (l *lost) says(k Kind, attempt uint64, o Onward, seats ...int) {
	for _, i := range seats {
		x := Signed{Kind: k, Attempt: attempt, Batch: o.ID()}
		if s := l.quiet.by(i, x); i != l.whole[0] && i != l.whole[1] {
			s = l.by(i, x)
			l.hear(Event{From: s.Seat, Message: &Message{On: []Onward{o}, Signed: []Signed{s}}})
		} else {
			l.hear(Event{From: s.Seat, Message: &Message{On: []Onward{o}, Signed: []Signed{s}}})
		}
	}
}

// start leaves nobody out, and gives these seats their new keys.
func (l *lost) start(renamed ...int) Onward {
	n := l.core.final
	o := Onward{EpochName: l.s.cfg.Epoch, Batch: n.id, Head: n.log.Head(), All: true}
	for i := range l.s.cfg.Seats {
		for _, x := range renamed {
			if x == i {
				o.Keys = append(o.Keys, l.names(i))
			}
		}
	}
	next, err := n.log.GoOn(Onward{Seats: l.core.among(n, persons(l.core.seats)), Keys: o.Keys})
	if err != nil {
		l.Fatal(err)
	}
	o.Seats = next.Seats()
	return o
}

// begin has everyone join, and lets the first attempt begin.
func (l *lost) begin() {
	l.Helper()
	l.run(2*time.Minute, l.rest()...)
	l.join(l.losers...)
	for i := 0; l.core.on.at == 0; i++ {
		if i > 300 {
			l.Fatal("no attempt begins")
		}
		l.run(second, l.rest()...)
		for _, w := range l.whole {
			l.tell(w, Signed{Kind: Joins})
		}
	}
}

// Nobody waits to go on once everyone is there, if too few have their records to do it without the rest.
func TestWhenEveryoneIsThere(t *testing.T) {
	for name, c := range map[string]struct {
		edit  func(l *lost)
		joins bool
	}{
		"everyone":                 {func(l *lost) { l.join(l.losers...) }, true},
		"one hasn't a new key yet": {func(l *lost) { l.join(l.losers[1:]...) }, false},
		"one has gone": {func(l *lost) {
			l.run(2*time.Minute, l.rest()[:5]...)
			l.join(l.losers...)
		}, false},
		"one that has its record is gone": {func(l *lost) {
			l.run(2*time.Minute, l.rest()[1:]...)
			l.join(l.losers...)
		}, false},
		"enough have their records": {func(l *lost) {
			l.late[l.losers[0]] = true
			l.run(time.Minute, l.rest()...)
			l.join(l.losers[1:]...)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLost(t, 7)
			l.run(2*time.Minute, l.rest()...)
			if l.joined() {
				t.Fatal("it joins before anyone has a new key")
			}
			c.edit(l)
			l.hear(Event{})
			if l.joined() != c.joins || l.record().Soon != c.joins {
				t.Fatalf("it joined: %v, and early: %v", l.joined(), l.record().Soon)
			}
		})
	}
}

// A start that leaves nobody out takes everyone's signature, and nothing else than that.
func TestEveryoneGoesOn(t *testing.T) {
	l := newLost(t, 1)
	l.begin()
	l.run(time.Minute, l.rest()...)
	o := l.start(l.losers...)
	if l.did(Starts, 1) != o.ID() || l.did(Vote, 1) != o.ID() {
		t.Fatalf("it shows %s and votes for %s, not %s", l.did(Starts, 1), l.did(Vote, 1), o.ID())
	}
	rest := l.rest()
	l.says(Vote, 1, o, rest[:5]...)
	if l.did(Holds, 1) != (ID{}) {
		t.Fatal("six of seven votes are enough")
	}
	l.says(Vote, 1, o, rest[5])
	if l.did(Final, 1) != o.ID() {
		t.Fatal("it waits before its final, though nobody is missing")
	}
	l.says(Final, 1, o, rest[:5]...)
	if l.core.Over() {
		t.Fatal("six of seven finals are enough")
	}
	l.says(Final, 1, o, rest[5])
	if !l.core.Over() {
		t.Fatal("the epoch isn't over")
	}
}

func TestStartsThatLeaveNobodyOut(t *testing.T) {
	for name, c := range map[string]struct {
		start func(l *lost) Onward
		votes bool
	}{
		"as it should be": {func(l *lost) Onward { return l.start(l.losers...) }, true},
		"a key that answered just now": {func(l *lost) Onward {
			l.late[l.losers[0]] = true
			l.run(15*second, l.rest()...)
			l.late[l.losers[0]] = false
			l.run(20*second, l.rest()...)
			return l.start(l.losers...)
		}, false},
		"a new key for who has its record": {func(l *lost) Onward { return l.start(append(l.losers[:4:4], l.whole[0])...) }, false},
		"a new key for this seat":          {func(l *lost) Onward { return l.start(append(l.losers[:4:4], l.seat.i)...) }, false},
		"other seats than it says": {func(l *lost) Onward {
			o := l.start(l.losers...)
			o.Seats = o.Seats[1:]
			return o
		}, false},
		"another head": {func(l *lost) Onward {
			o := l.start(l.losers...)
			o.Head.Size++
			return o
		}, false},
		"only some, by who came early": {func(l *lost) Onward { return l.on(l.lead...) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLost(t, 7)
			l.begin()
			l.says(Starts, 1, c.start(l), l.lead[0])
			if voted := l.did(Vote, 1) != (ID{}); l.core.on.at != 1 || voted != c.votes {
				t.Errorf("in attempt %d it votes for it: %v", l.core.on.at, voted)
			}
		})
	}
}

// Who came early because everyone was there has to wait as long as anyone before it goes on without some.
func TestWhoCameEarlyWaitsToo(t *testing.T) {
	l := newLost(t, 7)
	l.begin()
	l.losers = l.losers[:0] // their records are found again
	l.run(5*time.Minute, l.rest()...)
	if !l.record().Soon {
		t.Fatal("it may go on without some too early")
	}
	l.run(l.core.dropFor(), l.rest()...)
	if l.record().Soon {
		t.Fatal("it may never go on without some")
	}
}

// Signatures with new keys don't make up for those of the seats that have their records.
func TestNewKeysDontCountAlone(t *testing.T) {
	l := newLost(t, 7)
	l.begin()
	o := l.on(l.lead...)
	rest := l.rest()
	l.says(Vote, 1, o, rest[:5]...)
	if l.core.on.try(1).got != (ID{}) {
		t.Fatal("two votes with the epoch's keys and three with new ones are enough")
	}
}

// A new key counts only if its machine named it in an entry that the log would take.
func TestJoiningWithANewKey(t *testing.T) {
	for name, edit := range map[string]func(l *lost, i int, e *Entry, s *Signed){
		"none":              func(*lost, int, *Entry, *Signed) {},
		"a wrong signature": func(l *lost, i int, e *Entry, s *Signed) { s.Sig = []byte("junk") },
		"another's entry, signed with the key it names": func(l *lost, i int, e *Entry, s *Signed) {
			*e = l.names(l.losers[1])
			s.Batch, s.Seat = e.hash(), l.s.names[i]
			s.Sig = toySign(l.fresh(l.losers[1]), s.Statement(l.s.cfg.Epoch))
		},
		"another's entry": func(l *lost, i int, e *Entry, s *Signed) {
			*e = l.names(l.losers[1])
			s.Batch = e.hash()
		},
		"another entry than it signed": func(l *lost, i int, e *Entry, s *Signed) { s.Batch = ID{1} },
		"an entry about something else": func(l *lost, i int, e *Entry, s *Signed) {
			*e = anEntry
			s.Batch = e.hash()
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLost(t, 7)
			l.run(2*time.Minute, l.rest()...)
			i := l.losers[0]
			e := l.names(i)
			s := Signed{Kind: Joins, Batch: e.hash()}
			edit(l, i, &e, &s)
			if s.New = &e; s.Sig == nil {
				s = l.by(i, s)
			}
			s.Seat = l.s.names[i]
			l.hear(Event{From: s.Seat, Message: &Message{Signed: []Signed{s}}})
			if _, ok := l.core.on.joins[l.core.seat[s.Seat]]; ok != (name == "none") || ok != (len(l.core.on.news[i]) == 1) {
				t.Fatalf("it takes the join: %v, and keeps %d new keys", ok, len(l.core.on.news[i]))
			}
			if name != "none" {
				return
			}
			l.says(Vote, 1, l.start(), i)
			s = l.by(i, Signed{Kind: Vote, Attempt: 1, Batch: ID{3}})
			s.Sig = toySign([]byte("a third key"), s.Statement(l.s.cfg.Epoch))
			l.hear(Event{From: s.Seat, Message: &Message{Signed: []Signed{s}}})
			if by := l.core.on.try(1).by[Vote]; len(by) != 1 {
				t.Fatalf("it has votes for %d starts, not 1", len(by))
			}
		})
	}
}

// again is the entry and the join of a seat that made yet another key.
func (l *lost) again(i, number int) Signed {
	key := fmt.Appendf(nil, "key %d of %s", number, l.s.names[i])
	e := toyEntry{Author: l.s.names[i], N: uint64(number), Seat: "key", Holds: key}.entry()
	s := Signed{Kind: Joins, Batch: e.hash(), New: &e, Seat: l.s.names[i]}
	s.Sig = toySign(key, s.Statement(l.s.cfg.Epoch))
	return s
}

func (l *lost) one(s Signed) {
	l.hear(Event{From: s.Seat, Message: &Message{Signed: []Signed{s}}})
}

// A seat's newest join counts. One that comes again pushes no other out, and an old one doesn't come back.
func TestASeatJoinsWithAnotherKey(t *testing.T) {
	l := newLost(t, 7)
	l.run(2*time.Minute, l.rest()...)
	i := l.losers[0]
	first, second := l.again(i, 1), l.again(i, 2)
	l.one(first)
	l.one(second)
	for range maxRenewals + 1 {
		l.one(second)
	}
	if got := l.core.on.joins[i]; got.Batch != second.Batch || len(l.core.on.news[i]) != 2 {
		t.Fatalf("it holds %d new keys, and the second join: %v", len(l.core.on.news[i]), got.Batch == second.Batch)
	}
	if l.one(first); l.core.on.joins[i].Batch != second.Batch {
		t.Fatal("an old join comes back")
	}
}

// What a seat signed with the key that it began the epoch with counts for more than what it signs with a new one, and only
// two things by that key prove that it is dishonest: a new one knows nothing of what the lost one signed.
func TestTwoKeysOfASeat(t *testing.T) {
	l := newLost(t, 7)
	l.run(2*time.Minute, l.rest()...)
	i := l.losers[0]
	l.join(i)
	caught := func(x Signed) (found bool) {
		for _, e := range l.core.Handle(Event{Now: l.now, From: x.Seat, Message: &Message{Signed: []Signed{x}}}) {
			found = found || e.Caught != ""
		}
		return found
	}
	vote := func(id ID) Signed { return Signed{Kind: Vote, Attempt: 1, Batch: id} }
	held := func(id ID) (string, bool) {
		x, ok := l.core.on.try(1).by[Vote][id][i]
		return x.by, ok
	}
	if caught(l.by(i, vote(ID{3}))) || caught(l.quiet.by(i, vote(ID{4}))) {
		t.Fatal("a seat that lost its record is caught for what its new key couldn't know")
	}
	caught(l.quiet.by(i, vote(ID{3})))
	if by, ok := held(ID{3}); !ok || by != "" {
		t.Fatalf("its new key's vote stands in the way of the old one's: %v, %q", ok, by)
	}
	caught(l.by(i, vote(ID{4})))
	if by, ok := held(ID{4}); !ok || by != "" {
		t.Fatalf("its new key's vote took the place of the old one's: %v, %q", ok, by)
	}
	caught(l.quiet.by(i, Signed{Kind: Vote, Attempt: 2, Batch: ID{3}}))
	if top := l.core.top[i][vote(ID{}).slot()]; top.by == "" || top.Attempt != 1 {
		t.Fatalf("it would tell the seat of its vote in attempt %d by %q as the newest", top.Attempt, top.by)
	}
	w := l.whole[0]
	if caught(l.quiet.by(w, vote(ID{3}))) || !caught(l.quiet.by(w, vote(ID{4}))) {
		t.Fatal("a seat that votes twice with its one key isn't caught")
	}
}

// Skips with new keys don't end an attempt, as those who have their records could go on in it.
func TestSkipsWithNewKeys(t *testing.T) {
	l := newLost(t, 7)
	l.begin()
	for _, i := range l.losers {
		l.one(l.by(i, Signed{Kind: Skip, Attempt: 1}))
	}
	l.tell(l.whole[0], Signed{Kind: Skip, Attempt: 1})
	if l.hear(Event{}); l.core.on.at != 1 {
		t.Fatal("one skip with the epoch's key and four with new ones end the attempt")
	}
}

// A seat signs with a new key only for a start that leaves nobody out: it doesn't know what it signed before.
func TestANewKeyGoesOnOnlyWithEveryone(t *testing.T) {
	renew := func(q *quiet) { q.core.retired, q.retired, q.core.key = "lost", "lost", []byte("its new key") }
	t.Run("joins", func(t *testing.T) {
		q := newQuiet(t, 7)
		renew(q)
		if q.pass(40*time.Minute, q.rest()...); q.joined() {
			t.Fatal("it joins by itself")
		}
	})
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprintf("leads, lost %v", lost), func(t *testing.T) {
			q := newQuiet(t, 1)
			if q.gone(q.rest()...); lost {
				renew(q)
			}
			q.pass(time.Minute, q.rest()...)
			if led := q.did(Starts, 1) != (ID{}); led == lost {
				t.Fatalf("it shows a start: %v", led)
			}
		})
		t.Run(fmt.Sprintf("votes, lost %v", lost), func(t *testing.T) {
			q := newQuiet(t, 7)
			if q.gone(q.rest()...); lost {
				renew(q)
			}
			q.says(Starts, 1, q.on(q.lead...), q.lead[0])
			if voted := q.did(Vote, 1) != (ID{}); voted == lost {
				t.Fatalf("it votes: %v", voted)
			}
		})
	}
}

// Nor does one lead such a start that came early, because everyone was there.
func TestWhoCameEarlyLeadsNoOtherStart(t *testing.T) {
	l := newLost(t, 1)
	l.begin()
	l.losers = l.losers[:0] // their records are found again
	if l.run(time.Minute, l.rest()...); !l.record().Soon || l.did(Starts, 1) != (ID{}) {
		t.Fatal("it shows a start that leaves some out")
	}
}

// With its new keys, a start that leaves some out isn't signed by more than half of those who stay.
func TestNewKeysDontMakeUpForWhoLeft(t *testing.T) {
	q := newQuiet(t, 7)
	places := q.core.final.log.(*toyLog).places
	gone := places[q.s.names[6]]
	gone.Seated = false
	places[q.s.names[6]] = gone
	o, l := q.on(0, 1, 2, 3, 4, 5), q.core.final.log
	by := map[int]Signed{0: {}, 1: {}, 2: {}, 6: {}, 3: {by: "new"}}
	if q.core.backed(o, l, by) {
		t.Fatal("three who stay, one who left and one with a new key are enough")
	}
	if by[3] = (Signed{}); !q.core.backed(o, l, by) {
		t.Fatal("four who stay aren't enough")
	}
}

// Where someone has to join, a seat asks the others often whether they are there.
func TestASeatHurriesForNewKeys(t *testing.T) {
	l := newLost(t, 7)
	l.run(time.Minute, l.rest()...)
	if l.core.watch.hurry {
		t.Fatal("it hurries from the start")
	}
	l.join(l.losers[0])
	if l.run(second); !l.core.watch.hurry {
		t.Fatal("it doesn't hurry")
	}
}
