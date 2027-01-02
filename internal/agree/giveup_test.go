package agree

import (
	"slices"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
)

// quiet is one seat whose log stands still: an entry waits, and nobody signs anything in the views.
type quiet struct {
	*bench
	lead []int // who leads the attempts
}

// newQuiet takes the seat of seven that leads this attempt.
func newQuiet(t *testing.T, leads int) *quiet { return newQuietOf(t, 7, leads) }

func newQuietOf(t *testing.T, seats, leads int) *quiet {
	s := newSim(t, 1, toyOptions{seats: seats})
	q := &quiet{lead: Leaders(s.cfg.Epoch, s.cfg.Seats, s.cfg.Order)}
	q.bench = &bench{T: t, s: s, seat: s.seats[q.lead[leads-1]], pings: map[string]ID{}}
	q.start()
	for _, i := range q.rest() {
		q.hearAnswer(i, q.answer(i, q.asks[0]))
	}
	q.hear(Event{Entry: &anEntry})
	return q
}

// rest are the other seats, in the order in which they lead.
func (q *quiet) rest() []int {
	return slices.DeleteFunc(slices.Clone(q.lead), func(i int) bool { return i == q.seat.i })
}

// pass lets time go by while these seats answer.
func (q *quiet) pass(d time.Duration, there ...int) {
	for end := q.now + d; q.now < end; {
		q.now += second
		q.hear(Event{})
		for _, i := range there {
			if q.pings[q.s.names[i]] != (ID{}) {
				q.there(i)
			}
		}
	}
}

func (q *quiet) joined() bool { return q.core.rec.joined() }

// gone has this seat and these others give the epoch up, and lets the first attempt begin.
func (q *quiet) gone(others ...int) {
	q.Helper()
	for i := 0; !q.joined(); i++ {
		if i > 3000 {
			q.Fatal("it never gives the epoch up")
		}
		q.pass(second, q.rest()...)
	}
	for _, i := range others {
		q.tell(i, Signed{Kind: Joins})
	}
	for i := 0; q.core.on.at == 0; i++ {
		if i > 120 {
			q.Fatal("no attempt begins")
		}
		q.pass(second, q.rest()...)
	}
}

// on is a start from the epoch's beginning with these seats.
func (q *quiet) on(seats ...int) Onward {
	var people []string
	for _, i := range seats {
		people = append(people, q.s.names[i])
	}
	n := q.core.final
	return Onward{EpochName: q.s.cfg.Epoch, Batch: n.id, Head: n.log.Head(), Seats: q.core.among(n, people)}
}

// says has these seats sign something about a start.
func (q *quiet) says(k Kind, attempt uint64, o Onward, seats ...int) {
	for _, i := range seats {
		if k == Joins {
			q.tell(i, Signed{Kind: Joins})
			continue
		}
		q.hear(Event{From: q.s.names[i], Message: &Message{On: []Onward{o}, Signed: []Signed{q.by(i, Signed{Kind: k, Attempt: attempt, Batch: o.ID()})}}})
	}
}

// did is what this seat signed of a kind in an attempt.
func (q *quiet) did(k Kind, attempt uint64) ID {
	s, _ := q.core.rec.in(k, attempt)
	return s.Batch
}

func (q *quiet) skipped(attempt uint64) bool {
	_, ok := q.core.rec.in(Skip, attempt)
	return ok
}

// A seat gives its epoch up only once the log has stood still for as long as a seat may be silent.
func TestWhenASeatGivesTheEpochUp(t *testing.T) {
	q := newQuiet(t, 7)
	drop := q.core.dropFor()
	q.pass(drop-time.Minute, q.rest()...)
	if !q.core.on.stuck || q.joined() {
		t.Fatalf("a minute too early, stuck is %v and joined %v", q.core.on.stuck, q.joined())
	}
	q.pass(2*time.Minute, q.rest()...)
	if !q.joined() {
		t.Fatal("it doesn't give the epoch up")
	}
}

// If more than f others have just gone, this may be a cut whose other side goes on as well.
func TestNobodyJoinsAtTheBeginningOfACut(t *testing.T) {
	for cut, joins := range map[int]bool{2: true, 3: false} {
		q := newQuiet(t, 7)
		drop, rest := q.core.dropFor(), q.rest()
		q.pass(drop-time.Minute, rest...)
		q.pass(5*time.Minute, rest[cut:]...)
		if q.joined() != joins {
			t.Errorf("with %d of them just gone, it joined: %v", cut, q.joined())
		}
		q.pass(drop, rest[cut:]...)
		if !q.joined() {
			t.Errorf("with %d of them gone for long, it doesn't join", cut)
		}
	}
	q := newQuiet(t, 7)
	if q.pass(2*q.core.dropFor(), q.rest()[4:]...); q.joined() {
		t.Error("it joins though fewer than half are there")
	}
}

// The last to join has to be heard for a while before an attempt begins.
func TestWhenTheFirstAttemptBegins(t *testing.T) {
	q := newQuiet(t, 7)
	for !q.joined() {
		q.pass(second, q.rest()...)
	}
	for _, i := range q.rest()[:3] {
		q.tell(i, Signed{Kind: Joins})
	}
	q.pass(heldFor-5*second, q.rest()...)
	if q.core.on.at != 0 {
		t.Fatal("an attempt begins at once")
	}
	q.pass(10*second, q.rest()...)
	if q.core.on.at != 1 {
		t.Fatalf("it is in attempt %d", q.core.on.at)
	}
}

// A final needs the certificate held for a while, and all but f of the others to say that they hold it.
func TestAFinalForAStart(t *testing.T) {
	begin := func(t *testing.T) (*quiet, []int, Onward) {
		q := newQuiet(t, 7)
		rest := q.rest()
		q.gone(rest...)
		o := q.on(q.lead...)
		q.says(Starts, 1, o, rest[0])
		if q.did(Vote, 1) != o.ID() {
			t.Fatal("it doesn't vote for the start")
		}
		return q, rest, o
	}
	t.Run("in time", func(t *testing.T) {
		q, rest, o := begin(t)
		q.says(Vote, 1, o, rest[:3]...)
		if q.did(Holds, 1) != o.ID() {
			t.Fatal("it doesn't say that it holds the certificate")
		}
		q.says(Holds, 1, o, rest...)
		q.pass(heldFor-5*second, rest...)
		if q.did(Final, 1) != (ID{}) {
			t.Fatal("it signs a final too early")
		}
		q.pass(10*second, rest...)
		if q.did(Final, 1) != o.ID() {
			t.Fatal("it signs no final")
		}
	})
	t.Run("without the others", func(t *testing.T) {
		q, rest, o := begin(t)
		q.says(Vote, 1, o, rest[:3]...)
		q.says(Holds, 1, o, rest[:3]...)
		q.pass(heldFor+20*second, rest...)
		if q.did(Final, 1) != (ID{}) {
			t.Fatal("it signs a final while three others haven't said that they hold it")
		}
		q.says(Holds, 1, o, rest[3])
		if q.did(Final, 1) != o.ID() {
			t.Fatal("it signs no final though all but two said so")
		}
	})
	t.Run("late", func(t *testing.T) {
		q, rest, o := begin(t)
		q.pass(tryFor(1)-heldFor+5*second, rest...)
		q.says(Vote, 1, o, rest[:3]...)
		q.says(Holds, 1, o, rest...)
		q.pass(2*heldFor, rest...)
		if q.did(Holds, 1) != o.ID() || q.did(Final, 1) != (ID{}) {
			t.Fatal("it signs a final for a certificate that came late")
		}
	})
	t.Run("at the beginning of a cut", func(t *testing.T) {
		q, rest, o := begin(t)
		q.says(Vote, 1, o, rest[:3]...)
		q.pass(second, rest...)
		q.says(Holds, 1, o, rest...)
		q.pass(heldFor+20*second, rest[3:]...)
		if q.did(Final, 1) != (ID{}) {
			t.Fatal("it signs a final though three others have just gone")
		}
		q.pass(20*second, rest...)
		if q.did(Final, 1) != o.ID() {
			t.Fatal("it signs no final though they are back")
		}
	})
	t.Run("two starts", func(t *testing.T) {
		q, rest, o := begin(t)
		q.says(Starts, 1, q.on(q.lead[1:]...), rest[0])
		q.says(Vote, 1, o, rest[:3]...)
		q.says(Holds, 1, o, rest...)
		q.pass(tryFor(1)+5*second, rest...)
		if q.did(Holds, 1) != (ID{}) || q.did(Final, 1) != (ID{}) {
			t.Fatal("it goes along with a leader that showed two starts")
		}
		if q.skipped(1) {
			t.Fatal("it skips an attempt whose certificate it has")
		}
	})
}

// An attempt that got its votes and no finals binds the next ones.
func TestAStartIsCarriedOver(t *testing.T) {
	q := newQuiet(t, 7)
	rest := q.rest()
	q.gone(rest...)
	o, other := q.on(q.lead...), q.on(append(rest[:5:5], q.seat.i)...)
	q.says(Starts, 1, o, rest[0])
	q.says(Vote, 1, o, rest[:3]...)
	if q.pass(passOn-5*second, rest...); q.core.on.at != 1 {
		t.Fatal("it passes the start on too early")
	}
	if q.pass(10*second, rest...); q.core.on.at != 2 {
		t.Fatalf("it is in attempt %d", q.core.on.at)
	}
	q.says(Starts, 2, other, rest[1])
	if q.did(Vote, 2) != (ID{}) {
		t.Fatal("it votes for another start than the one before")
	}
	q.says(Starts, 2, o, rest[1])
	if q.did(Vote, 2) != o.ID() {
		t.Fatal("it doesn't vote for the one it has to take over")
	}
}

// A start has to say what is so after its batch, and a seat that is there doesn't vote to leave itself out.
func TestStartsThatDontFit(t *testing.T) {
	for name, edit := range map[string]func(q *quiet, o *Onward){
		"none":                   func(*quiet, *Onward) {},
		"another key":            func(q *quiet, o *Onward) { o.Seats[1].Key = []byte("another") },
		"someone without a seat": func(q *quiet, o *Onward) { o.Seats[1].Person = "stranger" },
		"another head":           func(q *quiet, o *Onward) { o.Head.Size++ },
		"another state":          func(q *quiet, o *Onward) { o.Head.State = ID{5} },
		"half of them":           func(q *quiet, o *Onward) { *o = q.on(q.seat.i, q.rest()[0], q.rest()[1]) },
		"itself left out":        func(q *quiet, o *Onward) { *o = q.on(q.rest()...) },
		"a new key for someone": func(q *quiet, o *Onward) {
			o.Keys = []Entry{toyEntry{Author: q.s.names[q.rest()[0]], N: 1, Seat: "key", Holds: []byte("new")}.entry()}
		},
	} {
		t.Run(name, func(t *testing.T) {
			q := newQuiet(t, 7)
			q.gone(q.rest()...)
			o := q.on(q.lead...)
			edit(q, &o)
			q.says(Starts, 1, o, q.lead[0])
			if voted := q.did(Vote, 1) != (ID{}); q.core.on.at != 1 || voted != (name == "none") {
				t.Errorf("it votes for it: %v", voted)
			}
		})
	}
}

// A seat that said it holds the end of its epoch votes for nothing but the next one as the log has it.
func TestASeatThatMovedVotesForNoOtherStart(t *testing.T) {
	q := newQuiet(t, 7)
	q.core.rec.add(Signed{Seat: q.s.names[q.seat.i], Kind: Moves, Batch: ID{9}})
	q.gone(q.rest()...)
	q.says(Starts, 1, q.on(q.lead...), q.lead[0])
	if q.did(Vote, 1) != (ID{}) {
		t.Fatal("it votes for another start")
	}
}

// But it goes along with a start that an earlier attempt's votes chose, or else nobody might get out.
func TestASeatThatMovedFollowsAnEarlierCertificate(t *testing.T) {
	q := newQuiet(t, 7)
	rest := q.rest()
	q.core.rec.add(Signed{Seat: q.s.names[q.seat.i], Kind: Moves, Batch: ID{9}})
	q.gone(rest...)
	o := q.on(q.lead...)
	q.says(Starts, 1, o, rest[0])
	q.says(Vote, 1, o, rest[:4]...)
	q.pass(passOn+5*second, rest...)
	if q.core.on.at != 2 || q.did(Vote, 1) != (ID{}) {
		t.Fatalf("in attempt %d, having voted for %s in the first", q.core.on.at, q.did(Vote, 1))
	}
	q.says(Starts, 2, o, rest[1])
	if q.did(Vote, 2) != o.ID() {
		t.Fatal("it doesn't vote for what the first attempt chose")
	}
}

// Half of the seats can't stop a program by leaving out what is final there. More than half do.
func TestFinalsOfHalfTheSeats(t *testing.T) {
	q := newQuiet(t, 7)
	rest := q.rest()
	before := ID{7}
	q.core.c.Old = func(id ID) (Full, bool) { return Full{}, id == before }
	o := q.on(rest...)
	o.Batch = before
	q.says(Final, 1, o, rest[:3]...)
	if q.core.split {
		t.Fatal("three of seven seats stop it")
	}
	q.says(Final, 1, o, rest[3])
	if !q.core.split {
		t.Fatal("it doesn't stop")
	}
}

// Where to go on from is the newest batch that more than f seats voted for, or that has its certificate.
func TestWhereToGoOnFrom(t *testing.T) {
	f := newFixture(t)
	for name, c := range map[string]struct {
		votes int // of others, for the second batch
		want  ID
	}{
		"its own vote alone":  {0, f.first.Header.ID()},
		"more than f of them": {1, f.second.Header.ID()},
	} {
		b := awake(t, f.lead[2], []Entry{f.opens, f.next, f.more}, f.first, f.second)
		for _, i := range []int{f.lead[0], f.lead[3]}[:c.votes] {
			b.tell(i, Signed{Kind: Vote, View: 2, Batch: f.second.Header.ID()})
		}
		if v, ok := b.core.rec.at(Vote, 2); !ok || v.Batch != f.second.Header.ID() {
			t.Fatal("it didn't vote for the second batch")
		}
		if n, known := b.core.pick(); !known || n.id != c.want {
			t.Errorf("%s: it goes on from view %d", name, n.view)
		}
	}
}

// A seat refuses a start from below the batch that it would go on from itself.
func TestAStartFromTooFarBack(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[2], []Entry{f.opens, f.next, f.more}, f.first, f.second)
	b.tell(f.lead[0], Signed{Kind: Vote, View: 2, Batch: f.second.Header.ID()})
	b.core.rec.add(Signed{Seat: b.s.names[b.seat.i], Kind: Joins})
	b.core.on.at = 1
	from := func(x Batch) Onward {
		n := b.core.nodes[x.Header.ID()]
		return Onward{EpochName: b.s.cfg.Epoch, Batch: n.id, Head: n.log.Head(), Seats: b.core.among(n, b.s.names)}
	}
	for _, c := range []struct {
		x  Batch
		ok bool
	}{{f.first, false}, {f.second, true}} {
		o := from(c.x)
		x := b.by(f.lead[0], Signed{Kind: Starts, Attempt: 1, Batch: o.ID()})
		b.core.on.tries = map[uint64]*try{}
		b.hear(Event{From: x.Seat, Message: &Message{On: []Onward{o}, Signed: []Signed{x}}})
		if _, ok := b.core.rec.in(Vote, 1); ok != c.ok {
			t.Errorf("for a start from view %d, it votes: %v", c.x.Header.View, ok)
		}
	}
}

func TestNobodySignsInALogGivenUp(t *testing.T) {
	for _, over := range []bool{false, true} {
		b := &bench{T: t, s: newSim(t, 1, toyOptions{seats: 1}), pings: map[string]ID{}}
		b.seat = b.s.seats[0]
		b.s.cfg.Base.(*toyLog).over = over
		b.start()
		b.hear(Event{Entry: &anEntry})
		if b.wait(time.Hour); (len(b.signed) == 0) != over {
			t.Errorf("the log is given up: %v, and its seat signs %d times", over, len(b.signed))
		}
	}
}

// The turns of an epoch that was given up count only with the skips of a quorum of it.
func TestTurnsOfAnEpochGivenUp(t *testing.T) {
	q := newQuiet(t, 7)
	g := Gone{Epoch: q.s.cfg.Epoch, Seats: q.s.cfg.Seats, Order: q.s.cfg.Order, After: 1}
	turn := func(view uint64, seats int) (f Failed) {
		f.Epoch = g.Epoch
		for _, i := range q.lead[:seats] {
			f.Skips = append(f.Skips, q.by(i, Signed{Kind: Skip, View: view}))
		}
		return f
	}
	if err := q.core.checkFailed(g, turn(2, 5)); err != nil {
		t.Fatal(err)
	}
	if q.core.checkFailed(g, turn(2, 4)) == nil || q.core.checkFailed(g, turn(1, 5)) == nil {
		t.Error("it takes a turn without a quorum, or one from before")
	}
	forged := turn(2, 5)
	forged.Skips[2].Sig = []byte("forged")
	if q.core.checkFailed(g, forged) == nil {
		t.Error("it takes a forged skip")
	}
	// A leader brings those that its limits go by.
	var slow Failed
	slow.Epoch = g.Epoch
	for _, i := range q.lead[:5] {
		slow.Skips = append(slow.Skips, q.by(i, Signed{Kind: Skip, View: 2, Saw: Slow, Batch: ID{3}}))
	}
	q.core.c.From = &Start{Gone: []Gone{g}}
	q.core.takeFailed([]Failed{slow})
	p := q.core.final
	proof := Proof{Before: q.core.needed(p, Proof{})}
	if x, _ := q.core.failed(p, proof); len(proof.Before) != 1 {
		t.Errorf("it leaves out a turn that cuts its limits: %v", proof.Before)
	} else if cuts, _ := order.After(x.seats, x.turns); cuts != 1 {
		t.Errorf("the limits are cut %d times", cuts)
	}
}

// Someone who lost their seat by the batch that a start names counts neither for its votes nor for its finals.
func TestThoseLeftOutDontCount(t *testing.T) {
	q := newQuiet(t, 7)
	rest := q.rest()
	q.gone(rest...)
	gone := rest[1]
	places := q.core.final.log.(*toyLog).places
	p := places[q.s.names[gone]]
	p.Seated = false
	places[q.s.names[gone]] = p
	o := q.on(q.lead...)
	if len(o.Seats) != 6 {
		t.Fatalf("it names %d seats", len(o.Seats))
	}
	q.says(Starts, 1, o, rest[0])
	q.says(Vote, 1, o, gone, rest[2], rest[3])
	if q.did(Vote, 1) != o.ID() || q.did(Holds, 1) != (ID{}) {
		t.Error("it counts the vote of someone who has no seat there")
	}
	q.says(Final, 1, o, gone, rest[2], rest[3], rest[4])
	if q.core.Over() {
		t.Error("it counts the final of someone who has no seat there")
	}
	if q.says(Final, 1, o, rest[5]); !q.core.Over() {
		t.Error("it doesn't go on")
	}
}

// What the next epoch's limits go by comes along: the cuts at the batch that it starts from, and every epoch given up since.
func TestLimitsGoOnWithTheLog(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[2], []Entry{f.opens, f.next, f.more}, f.first, f.second)
	n := b.core.nodes[f.second.Header.ID()]
	n.batch.Body.Cuts = 2
	o := Onward{EpochName: b.s.cfg.Epoch, Batch: n.id, Head: n.log.Head(), Seats: b.core.among(n, b.s.names)}
	m := &Message{On: []Onward{o}}
	for _, i := range []int{f.lead[0], f.lead[1], f.lead[3]} {
		m.Signed = append(m.Signed, b.by(i, Signed{Kind: Final, Attempt: 1, Batch: o.ID()}))
	}
	if b.hear(Event{Message: m}); !b.core.Over() {
		t.Fatal("it doesn't go on")
	}
	if end := b.core.finality.End; end.Cuts != 2 || len(end.Gone) != 1 || end.Gone[0].After != 2 || end.Gone[0].Epoch != b.s.cfg.Epoch {
		t.Errorf("after a batch, it takes %d cuts along, and %+v", end.Cuts, end.Gone)
	}

	q := newQuiet(t, 7)
	q.gone(q.rest()...)
	before := Gone{Epoch: EpochName{Swarm: "before"}}
	q.core.c.From = &Start{Cuts: 3, Gone: []Gone{before}, On: &Onward{}}
	o = q.on(q.lead...)
	if q.says(Final, 1, o, q.rest()...); !q.core.Over() {
		t.Fatal("it doesn't go on")
	}
	if end := q.core.finality.End; end.Cuts != 3 || len(end.Gone) != 2 || end.Gone[0].Epoch != before.Epoch || end.Gone[1].Epoch != q.s.cfg.Epoch {
		t.Errorf("without a batch, it takes %d cuts along, and %+v", end.Cuts, end.Gone)
	}
}

// An entry that waited in the epoch before counts from when this one began.
func TestWaitsBeginWithTheEpoch(t *testing.T) {
	q := newQuiet(t, 7)
	stop := time.Duration(q.core.final.log.StopLimit()) * aRound
	if q.pass(stop+10*second, q.rest()...); !q.core.on.stuck {
		t.Fatal("nothing is stuck")
	}
	q.core.on.from = q.now
	if q.pass(stop-10*second, q.rest()...); q.core.on.stuck {
		t.Error("it counts the time before the epoch")
	}
	if q.pass(20*second, q.rest()...); !q.core.on.stuck {
		t.Error("it doesn't count the time since")
	}
}

// The leader shows the turns that cut its limits, so that the others can check them.
func TestALeaderShowsTheTurnsOfEpochsGivenUp(t *testing.T) {
	s := newSim(t, 1, toyOptions{seats: 7})
	lead := Leaders(s.cfg.Epoch, s.cfg.Seats, s.cfg.Order)
	b := &bench{T: t, s: s, seat: s.seats[lead[0]], pings: map[string]ID{}}
	b.start()
	g := Gone{Epoch: s.cfg.Epoch, Seats: s.cfg.Seats, Order: s.cfg.Order, After: 1}
	b.core.c.From = &Start{Gone: []Gone{g}, On: &Onward{}}
	slow := Failed{Epoch: g.Epoch}
	for _, i := range lead[1:6] {
		slow.Skips = append(slow.Skips, b.by(i, Signed{Kind: Skip, View: 2, Saw: Slow, Batch: ID{3}}))
	}
	b.hear(Event{Message: &Message{Failed: []Failed{slow}}})
	for _, i := range lead[1:] {
		b.hearAnswer(i, b.answer(i, b.asks[0]))
	}
	b.hear(Event{Entry: &anEntry})
	if x := b.made(); len(x.Proof.Before) != 1 || x.Body.Cuts != 1 {
		t.Errorf("it shows %d turns for %d cuts", len(x.Proof.Before), x.Body.Cuts)
	}
}

// begin is an attempt whose leader showed a start.
func (q *quiet) begin(seats ...int) Onward {
	o := q.on(seats...)
	q.says(Starts, 1, o, q.rest()[0])
	return o
}

// all has everyone vote for a start, and say that they hold its certificate, and waits for longer than a final takes.
func (q *quiet) all(o Onward) {
	q.says(Vote, 1, o, q.rest()...)
	q.says(Holds, 1, o, q.rest()...)
	q.pass(heldFor+5*second, q.rest()...)
}

// sleep has the computer sleep for a minute.
func (q *quiet) sleep() {
	q.take(q.core.Handle(Event{Now: q.now, Round: 1020}))
}

// A seat that wasn't there all the while since shortly before an attempt began signs no final in it.
func TestNoFinalForWhoWasAway(t *testing.T) {
	for name, c := range map[string]struct {
		run   func(q *quiet)
		final bool
	}{
		"there all the while": {func(q *quiet) {
			q.gone(q.rest()...)
			q.all(q.begin(q.lead...))
		}, true},
		"asleep with the certificate": {func(q *quiet) {
			q.gone(q.rest()...)
			o := q.begin(q.lead...)
			q.says(Vote, 1, o, q.rest()...)
			q.sleep()
			q.all(o)
		}, false},
		"asleep in the attempt, before the certificate": {func(q *quiet) {
			q.gone(q.rest()...)
			o := q.begin(q.lead...)
			q.sleep()
			q.all(o)
		}, false},
		"asleep in the attempt, some time before the certificate": {func(q *quiet) {
			q.gone(q.rest()...)
			o := q.begin(q.lead...)
			q.sleep()
			q.pass(2*second, q.rest()...)
			q.all(o)
		}, false},
		"asleep before the attempt": {func(q *quiet) {
			for !q.joined() {
				q.pass(second, q.rest()...)
			}
			q.says(Joins, 0, Onward{}, q.rest()...)
			q.pass(heldFor-5*second, q.rest()...)
			q.sleep()
			q.pass(10*second, q.rest()...)
			q.all(q.begin(q.lead...))
		}, false},
		"started again": {func(q *quiet) {
			q.gone(q.rest()...)
			o := q.begin(q.lead...)
			q.start()
			for _, i := range q.rest() {
				q.hearAnswer(i, q.answer(i, q.asks[0]))
				q.tell(i, Signed{Kind: Joins})
			}
			q.says(Starts, 1, o, q.rest()[0])
			q.all(o)
		}, false},
		"the last to join": {func(q *quiet) {
			q.says(Joins, 0, Onward{}, q.rest()...)
			for !q.joined() {
				q.pass(second, q.rest()...)
			}
			q.all(q.begin(q.lead...))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			q := newQuiet(t, 7)
			c.run(q)
			if q.core.on.at != 1 || q.did(Holds, 1) == (ID{}) {
				t.Fatalf("in attempt %d, it holds %s", q.core.on.at, q.did(Holds, 1))
			}
			if final := q.did(Final, 1) != (ID{}); final != c.final {
				t.Errorf("it signs a final: %v", final)
			}
		})
	}
}

// An attempt ends without a start once more than half of the seats skipped it. Who doesn't know how the ones before ended
// votes for nothing.
func TestSkippedAttempts(t *testing.T) {
	q := newQuiet(t, 7)
	rest := q.rest()
	q.gone(rest...)
	skip := func(seats ...int) {
		for _, i := range seats {
			q.tell(i, Signed{Kind: Skip, Attempt: 1})
		}
	}
	if skip(rest[:3]...); q.core.on.at != 1 {
		t.Fatal("three of seven seats end an attempt")
	}
	if skip(rest[3]); q.core.on.at != 2 {
		t.Fatal("four of seven seats don't")
	}

	q.core.rec.add(Signed{Seat: q.s.names[q.seat.i], Kind: Skip, Attempt: 2})
	q.core.save()
	q.take(q.core.flush())
	q.start()
	for _, i := range rest {
		q.hearAnswer(i, q.answer(i, q.asks[0]))
		q.tell(i, Signed{Kind: Joins})
	}
	o := q.on(q.lead...)
	if q.says(Starts, 2, o, rest[1]); q.core.on.at != 2 || q.did(Vote, 2) != (ID{}) {
		t.Fatalf("in attempt %d, it votes without knowing what the first one came to", q.core.on.at)
	}
	if skip(rest[:4]...); q.did(Vote, 2) != o.ID() {
		t.Fatal("it doesn't vote once it knows")
	}
}

// Skips of an attempt name no start, so they count from every seat of the epoch, whatever a seat knows of who lost it since.
func TestSkipsOfThoseWhoLostTheSeat(t *testing.T) {
	for _, knows := range []bool{false, true} {
		q := newQuiet(t, 7)
		rest := q.rest()
		lost := rest[2:5]
		if knows {
			places := q.core.final.log.(*toyLog).places
			for k, i := range lost {
				p := places[q.s.names[i]]
				p.Seated, p.Went = false, k == 0
				places[q.s.names[i]] = p
			}
		}
		q.gone(rest...)
		for k, i := range append(slices.Clone(lost), rest[0]) {
			if q.core.on.at != 1 {
				t.Fatalf("who knows of it (%v) ends the attempt with %d skips", knows, k)
			}
			q.tell(i, Signed{Kind: Skip, Attempt: 1})
		}
		if q.core.on.at != 2 {
			t.Fatalf("who knows of it (%v) doesn't end the attempt with four skips", knows)
		}
		o := q.on(q.seat.i, rest[0], rest[1], rest[5])
		if q.says(Starts, 2, o, rest[1]); q.did(Vote, 2) != o.ID() {
			t.Fatalf("who knows of it (%v) doesn't vote in the next", knows)
		}
	}
}

// The empty batches after an epoch's last one aren't in the log, so nobody goes on from them.
func TestNoStartFromAnEmptyBatch(t *testing.T) {
	q := newQuiet(t, 7)
	o, n := q.on(q.lead...), *q.core.final
	for _, c := range []struct{ closed, ends, ok bool }{{false, false, true}, {true, true, true}, {true, false, false}} {
		if n.closed, n.ends = c.closed, c.ends; q.core.fits(o, &n) != c.ok {
			t.Errorf("after the end: %v, the end: %v, it fits: %v", c.closed, c.ends, !c.ok)
		}
	}
}

// A swarm that set itself a least number of seats doesn't go on with fewer, whoever signed for it.
func TestNoStartWithTooFewSeats(t *testing.T) {
	for least, ok := range map[int]bool{4: true, 5: true, 6: false} {
		q := newQuiet(t, 7)
		q.core.final.log.(*toyLog).fewest = least
		o, by := q.on(q.lead[:5]...), map[int]Signed{}
		for _, i := range q.lead[:5] {
			by[i] = Signed{}
		}
		if q.core.fits(o, q.core.final) != ok || q.core.backed(o, q.core.final.log, by) != ok {
			t.Errorf("five of seven go on where %d have to: %v", least, !ok)
		}
	}
}

// Others agree to go on from a batch that left out one that is final here.
func TestAStartBesideTheFinalBatch(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[2], []Entry{f.opens, f.next}, f.first, f.skipped)
	n := b.core.nodes[f.skipped.Header.ID()]
	if n == nil || n.status != valid {
		t.Fatal("it doesn't hold the other batch")
	}
	o := Onward{EpochName: b.s.cfg.Epoch, Batch: n.id, Head: n.log.Head(), Seats: b.core.among(n, b.s.names)}
	for _, k := range []Kind{Vote, Final} {
		f.others(b, Signed{Kind: k, View: 1, Batch: f.first.Header.ID()})
		b.tell(f.lead[1], Signed{Kind: k, View: 1, Batch: f.first.Header.ID()})
	}
	if b.core.final.id != f.first.Header.ID() {
		t.Fatal("the first batch isn't final")
	}
	for _, k := range []Kind{Vote, Final} {
		for _, i := range []int{f.lead[0], f.lead[1], f.lead[3]} {
			b.tell(i, Signed{Kind: k, View: 2, Batch: n.id})
		}
	}
	if b.core.final.id != f.first.Header.ID() {
		t.Fatal("it takes a second final batch beside the first")
	}
	m := &Message{On: []Onward{o}}
	for _, i := range []int{f.lead[0], f.lead[1], f.lead[3]} {
		m.Signed = append(m.Signed, b.by(i, Signed{Kind: Final, Attempt: 1, Batch: o.ID()}))
	}
	if b.hear(Event{Message: m}); !b.core.split || b.core.Over() {
		t.Errorf("it stops: %v, and goes on: %v", b.core.split, b.core.Over())
	}
}

// The next epoch as the log has it is a start only for who holds the end of this one.
func TestNoPlainStartWithoutTheEnd(t *testing.T) {
	q := newQuiet(t, 7)
	q.gone(q.rest()...)
	o := Onward{EpochName: q.s.cfg.Epoch, Batch: q.core.final.id, Head: q.core.final.log.Head()}
	q.says(Starts, 1, o, q.rest()[0])
	q.says(Final, 1, o, q.rest()...)
	if q.did(Vote, 1) != (ID{}) || q.core.Over() {
		t.Errorf("it votes for it: %v, and goes on: %v", q.did(Vote, 1) != (ID{}), q.core.Over())
	}
}

// An epoch's last batch becomes final through an empty one after it. The log ends with the last one. Until enough seats moved,
// this seat passes on what others said about that, and the wait for it counts.
func TestTheEndOfAnEpoch(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[2], []Entry{f.opens, f.next, f.more}, f.first, f.second)
	last, empty := b.core.nodes[f.first.Header.ID()], b.core.nodes[f.second.Header.ID()]
	last.ends, last.closed, empty.closed = true, true, true
	b.core.finish(empty, nil)
	fin := b.core.finality
	if fin == nil || fin.Log != last.log || len(fin.Batches) != 1 || len(fin.Tail) != 1 || fin.Batches[0].Batch.Header.ID() != last.id || fin.End == nil || fin.End.id() != last.id {
		t.Fatalf("what is final is %+v", fin)
	}
	b.hear(Event{})
	b.tell(f.lead[0], Signed{Kind: Moves, Batch: last.id})
	if b.core.Over() || !b.has(Moves) {
		t.Fatalf("after two of four moved, it is over: %v, and it says so itself: %v", b.core.Over(), b.has(Moves))
	}
	if !slices.ContainsFunc(b.core.latest().Signed, func(x Signed) bool { return x.Kind == Moves && x.Seat == b.s.names[f.lead[0]] }) {
		t.Error("it doesn't pass on that another seat moved")
	}
	if b.wait(time.Duration(last.log.StopLimit())*aRound + 10*second); !b.core.on.stuck {
		t.Error("the wait for the others doesn't count")
	}
	if b.tell(f.lead[1], Signed{Kind: Moves, Batch: last.id}); !b.core.Over() || b.core.finality.Log != last.log {
		t.Error("three of four moved, and it doesn't go on from the last batch")
	}
}

// A leader that holds the end of its epoch leaves out those who aren't there, unless someone moved: then only the next epoch as
// the log has it can get enough votes.
func TestWhatALeaderShowsAtTheEnd(t *testing.T) {
	for _, moved := range []bool{false, true} {
		f := newFixture(t)
		b := awake(t, f.lead[2], []Entry{f.opens, f.next, f.more}, f.first, f.second)
		last, empty := b.core.nodes[f.first.Header.ID()], b.core.nodes[f.second.Header.ID()]
		last.ends, last.closed, empty.closed = true, true, true
		b.core.sign(Signed{Kind: Joins})
		b.take(b.core.flush())
		b.core.finish(empty, nil)
		if moved {
			b.tell(f.lead[3], Signed{Kind: Moves, Batch: last.id})
		}
		b.now += time.Hour
		for _, i := range []int{f.lead[0], f.lead[1]} {
			b.tell(i, Signed{Kind: Joins})
		}
		for at := uint64(1); at < 3; at++ {
			for _, i := range []int{f.lead[0], f.lead[1], f.lead[3]} {
				b.tell(i, Signed{Kind: Skip, Attempt: at})
			}
		}
		b.core.on.at = 3
		for range int(leadAfter/second) + 30 {
			b.wait(second)
			b.there(f.lead[0])
			b.there(f.lead[1])
		}
		x, ok := b.core.rec.in(Starts, 3)
		if o := b.core.on.known[x.Batch]; !ok || o.Batch != last.id || o.plain() != moved {
			t.Errorf("someone moved: %v, and it shows %+v", moved, o)
		}
	}
}

// Without new rounds no step can come, so what only waits for one doesn't count.
func TestNoStallWithoutTheBeacon(t *testing.T) {
	for _, beacon := range []bool{false, true} {
		q := newQuiet(t, 7)
		q.dark = true
		clear(q.core.entries)
		for end := q.now + 2*time.Duration(q.core.final.log.StopLimit())*aRound; q.now < end; {
			if beacon {
				q.hear(Event{Beacon: &Beacon{Round: 1000 + uint64(q.now/aRound), Signature: "s"}})
			}
			q.pass(30 * second)
		}
		if q.core.on.stuck != beacon {
			t.Errorf("nobody else is there, the beacon is up: %v, and the log is stuck: %v", beacon, q.core.on.stuck)
		}
	}
}

// Whoever left by themselves with the batch that a start names signs for it all the same, and gets no seat there. Without
// that, a batch with which many leave could never be gone on from. Who lost the seat in another way doesn't count.
func TestThoseWhoLeaveSignToo(t *testing.T) {
	for what, c := range map[string]struct {
		seats, leave, lose, away int
		left                     bool // this seat is one of those who leave
		goes                     bool
	}{
		"three of five leave":              {seats: 5, leave: 3, away: 1, goes: true},
		"three of five lose it":            {seats: 5, lose: 3, away: 1},
		"two of five leave, two are away":  {seats: 5, leave: 2, away: 2},
		"two of six leave, two are away":   {seats: 6, leave: 2, away: 2},
		"two of six leave, one is away":    {seats: 6, leave: 2, away: 1, goes: true},
		"four leave":                       {seats: 7, leave: 4, away: 1, goes: true},
		"four leave, this seat among them": {seats: 7, leave: 4, left: true, away: 1, goes: true},
		"three leave and one loses it":     {seats: 7, leave: 3, lose: 1, away: 1, goes: true},
		"two leave and two lose it":        {seats: 7, leave: 2, lose: 2, away: 1, goes: true},
		"one leaves and three lose it":     {seats: 7, leave: 1, lose: 3, away: 1},
		"four lose it":                     {seats: 7, lose: 4, away: 1},
		"everyone leaves":                  {seats: 7, leave: 7, left: true, away: 1},
	} {
		t.Run(what, func(t *testing.T) {
			q := newQuietOf(t, c.seats, 1)
			rest := q.rest()
			places := q.core.final.log.(*toyLog).places
			out := slices.Clone(rest)
			if c.left {
				out = append([]int{q.seat.i}, out...)
			}
			for k, i := range out[:c.leave+c.lose] {
				p := places[q.s.names[i]]
				p.Seated, p.Went = false, k < c.leave
				places[q.s.names[i]] = p
			}
			q.pass(time.Minute, rest...)
			there := rest[:len(rest)-c.away]
			q.gone(there...)
			if c.leave == c.seats {
				if q.pass(time.Minute, there...); q.did(Starts, 1) != (ID{}) {
					t.Fatal("it goes on with nobody")
				}
				return
			}
			var stay []int
			by := map[int]Signed{}
			for _, i := range append([]int{q.seat.i}, there...) {
				by[i] = Signed{}
				if places[q.s.names[i]].Seated {
					stay = append(stay, i)
				}
			}
			o := q.on(stay...)
			if q.core.fits(o, q.core.final) != c.goes {
				t.Fatalf("a start with %d seats fits: %v", len(o.Seats), !c.goes)
			}
			if len(by) < c.seats && q.core.backed(o, q.core.final.log, by) != c.goes {
				t.Fatalf("%d signatures are enough: %v", len(by), !c.goes)
			}
			q.pass(time.Minute, there...)
			id := q.did(Starts, 1)
			if !c.goes {
				if id != (ID{}) {
					t.Fatal("it shows a start")
				}
				return
			}
			if id == (ID{}) || q.did(Vote, 1) != id {
				t.Fatalf("it shows %s and votes for %s", id, q.did(Vote, 1))
			}
			o = q.core.on.known[id]
			q.says(Vote, 1, o, there...)
			q.says(Holds, 1, o, there...)
			q.pass(heldFor+5*second, there...)
			if q.did(Final, 1) != id {
				t.Fatal("it signs no final")
			}
			if q.says(Final, 1, o, there...); !q.core.Over() {
				t.Fatal("it doesn't go on")
			}
			if len(o.Seats) != len(stay) || len(q.core.finality.Log.Seats()) != len(stay) {
				t.Errorf("%d go on, not %d", len(o.Seats), len(stay))
			}
		})
	}
}
