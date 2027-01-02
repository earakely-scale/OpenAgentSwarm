package agree

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
)

// bench is one seat of four with everyone else played by hand.
type bench struct {
	*testing.T
	s       *sim
	seat    *toySeat
	core    *Core
	now     time.Duration
	signed  []Signed
	asks    []ID          // the questions it asked, oldest first
	pings   map[string]ID // whom it asked last whether they are there
	batches []Batch
	retired string
	dropped bool // its record was deleted
	sent    []Message
	led     [][]Led
	hangs   bool // what it runs never ends
	hung    []*Work
	clock   bool // the beacon goes on with the time; else it stays at round 1000 for good
	dark    bool // no rounds come
	missing int  // how often it said that a batch is missing
	given   []ID // what its record says it signed from the start, without the batches
}

// newBench starts seat i as a new one.
func newBench(t *testing.T, i int) *bench {
	s := newSim(t, 1, toyOptions{seats: 4})
	b := &bench{T: t, s: s, seat: s.seats[i], pings: map[string]ID{}}
	b.start()
	return b
}

func (b *bench) start() {
	b.asks = nil
	core, out := New(b.s.config(b.seat))
	b.core = core
	b.take(out)
}

func (b *bench) take(out []Effect) {
	var runs []*Work // what comes of them is heard only once everything else is done
	defer func() {
		for _, w := range runs {
			_, r := w.On.(*toyLog).run(*w)
			b.hear(Event{Ran: &r})
		}
	}()
	for _, e := range out {
		switch {
		case e.Save == recordFile && string(e.Key) != string(b.s.cfg.Seats[b.seat.i].Key):
			b.recordOf(e.Key).data = e.Data
		case e.Save == recordFile && e.Data == nil: // the last one is looked at below
			b.dropped = true
		case e.Save == recordFile && b.dropped:
			b.Fatal("a retired seat makes a new record, which will look whole the next time")
		case e.Save == recordFile:
			b.kept().data = e.Data
		case e.Save != "" && e.Data == nil:
			delete(b.seat.disk, e.Save)
		case e.Save != "":
			var full Full
			if strings.HasPrefix(e.Save, batchFile) && json.Unmarshal(e.Data, &full) == nil {
				if h := full.Batch.Header; b.core.leader(h.View) == b.seat.i && b.record().Led[h.View] != h.ID() {
					b.Fatal("a batch of its own is on the disk before the record has it")
				}
			}
			b.seat.disk[e.Save] = e.Data
		case e.Raise > 0 && string(e.Key) != string(b.s.cfg.Seats[b.seat.i].Key):
			b.recordOf(e.Key).raised = e.Raise
		case e.Raise > 0:
			if r := b.record(); r.Number != e.Raise {
				b.Fatalf("the number goes up to %d, and the record on the disk has %d", e.Raise, r.Number)
			}
			b.kept().raised = e.Raise
		case e.Missing != ID{}:
			b.missing++
		case e.Retired != "":
			b.retired = e.Retired
		case e.Twice != nil && e.Twice.Led != nil:
			b.led = append(b.led, e.Twice.Led)
		case e.Run != nil:
			if b.hangs {
				b.hung = append(b.hung, e.Run)
			} else {
				runs = append(runs, e.Run)
			}
		case e.Send != nil:
			r := b.record()
			for _, x := range e.Send.Signed {
				if x.Seat == b.s.names[b.seat.i] && b.retired == "" && (!r.knows(x) || b.kept().raised != r.Number) {
					b.Fatalf("it sends what isn't on the disk: %+v", x)
				}
				if x.Seat == b.s.names[b.seat.i] && b.retired == "" && x.Kind == Vote && x.View > r.Floor && !slices.Contains(b.given, x.Batch) && b.seat.disk[batchFile+x.Batch.String()] == nil {
					b.Fatal("it votes for a batch that isn't on the disk")
				}
				if x.Seat == b.s.names[b.seat.i] && x.Attempt > 0 && x.Batch != (ID{}) && b.seat.disk[onwardFile+x.Batch.String()] == nil {
					b.Fatal("it signs for a start that isn't on the disk")
				}
				if x.Seat == b.s.names[b.seat.i] && !slices.ContainsFunc(b.signed, func(y Signed) bool { return y.same(x) }) {
					b.signed = append(b.signed, x)
				}
			}
			if e.Send.Ask != nil && !slices.Contains(b.asks, e.Send.Ask.Nonce) {
				b.asks = append(b.asks, e.Send.Ask.Nonce)
			}
			for _, x := range e.Send.Batches {
				if id := x.Header.ID(); b.core != nil && x.Header.View > b.core.final.view && b.core.leader(x.Header.View) == b.seat.i && (r.Led[x.Header.View] != id || b.seat.disk[batchFile+id.String()] == nil) {
					b.Fatal("it sends a batch of its own that isn't on the disk")
				}
			}
			if e.Send.Ping != nil {
				b.pings[e.To] = e.Send.Ping.Nonce
			}
			b.batches = append(b.batches, e.Send.Batches...)
			b.sent = append(b.sent, *e.Send)
		}
	}
}

// kept is the seat's record and the number beside it.
func (b *bench) kept() *toyRecord { return b.recordOf(b.s.cfg.Seats[b.seat.i].Key) }

func (b *bench) recordOf(key []byte) *toyRecord {
	r := b.seat.records[string(key)]
	if r == nil {
		r = &toyRecord{}
		b.seat.records[string(key)] = r
	}
	return r
}

func (b *bench) record() (r record) {
	if b.kept().data == nil {
		return r
	}
	if err := json.Unmarshal(b.kept().data, &r); err != nil {
		b.Fatal(err)
	}
	return r
}

func (b *bench) hear(e Event) {
	e.Now, e.Round = b.now, 1000
	if b.clock {
		e.Round += uint64(b.now / aRound)
	}
	if c := b.core; !b.dark && e.Round > c.beacon.Round {
		c.clock = clock{beacon: Beacon{Round: e.Round, Signature: "s"}, counted: e.Round, sure: true, wall: c.wall}
	}
	if !b.dark {
		b.core.beaconAt, b.core.countedAt = b.now, b.now/aRound*aRound
		if !b.clock {
			b.core.countedAt = b.now
		}
	}
	b.take(b.core.Handle(e))
}

func (b *bench) wait(d time.Duration) {
	for end := b.now + d; b.now < end; {
		b.now += second
		b.hear(Event{})
	}
}

// by signs something as another seat.
func (b *bench) by(i int, x Signed) Signed {
	x.Seat = b.s.names[i]
	if x.Kind == Vote || x.Kind == Skip {
		x.Owed = x.lists()
	}
	x.Sig = toySign(b.s.cfg.Seats[i].Key, x.Statement(b.s.cfg.Epoch))
	return x
}

func (b *bench) tell(i int, x Signed) {
	b.hear(Event{From: b.s.names[i], Message: &Message{Signed: []Signed{b.by(i, x)}}})
}

// answer has seat i answer a question, with what it holds of this seat's.
func (b *bench) answer(i int, nonce ID, yours ...Signed) Answer {
	a := Answer{Nonce: nonce, To: b.s.names[b.seat.i], Yours: append([]Signed{}, yours...), Mine: []Signed{}}
	a.Sig = toySign(b.s.cfg.Seats[i].Machine, a.statement(b.s.cfg.Epoch, b.s.names[i]))
	return a
}

// hearAnswer has seat i answer, and say that it is there.
func (b *bench) hearAnswer(i int, a Answer) {
	b.there(i)
	b.hear(Event{From: b.s.names[i], Message: &Message{Answer: &a}})
}

func (b *bench) there(i int) {
	name := b.s.names[i]
	p := Pong{Nonce: b.pings[name], To: b.s.names[b.seat.i], Person: name, Key: b.s.cfg.Seats[i].Key, At: At{Epoch: b.s.cfg.Epoch}, Worked: b.s.cfg.Epoch}
	p.Sig = toySign(b.s.cfg.Seats[i].Machine, p.statement(b.s.cfg.Epoch.Swarm))
	b.hear(Event{From: name, Message: &Message{Pong: &p}})
}

func (b *bench) has(k Kind) bool {
	return slices.ContainsFunc(b.signed, func(x Signed) bool { return x.Kind == k })
}

// places is who leads the first view and who doesn't.
func places(t *testing.T) (leader int, others []int) {
	s := newSim(t, 1, toyOptions{seats: 4})
	l := Leaders(s.cfg.Epoch, s.cfg.Seats, s.cfg.Order)
	return l[0], l[1:]
}

var anEntry = toyEntry{Author: "ann", N: 1}.entry()

// proposed is the batch that the first view's leader makes of anEntry.
func proposed(t *testing.T) Batch {
	leader, others := places(t)
	b := newBench(t, leader)
	for _, i := range others[:2] {
		b.hearAnswer(i, b.answer(i, b.asks[0]))
	}
	b.hear(Event{Entry: &anEntry})
	if len(b.batches) == 0 {
		t.Fatal("the leader made no batch")
	}
	return b.batches[0]
}

// A seat that starts signs nothing until more than f others have told it, with its own new question, what they hold of it.
func TestASeatAsksBeforeItSigns(t *testing.T) {
	leader, others := places(t)
	batch := proposed(t)
	me, x, y := others[0], others[1], others[2]
	b := newBench(t, me)
	b.hear(Event{Entry: &anEntry})
	b.hear(Event{From: b.s.names[leader], Message: &Message{Batches: []Batch{batch}, Entries: []Entry{anEntry}}})
	quiet := func(after string) {
		t.Helper()
		b.wait(2 * time.Minute)
		if len(b.signed) > 0 {
			t.Fatalf("after %s it signs %+v", after, b.signed)
		}
	}
	quiet("nothing")
	first := b.asks[0]
	b.hearAnswer(x, b.answer(x, first))
	quiet("one answer")
	b.hearAnswer(x, b.answer(x, first))
	quiet("the same seat's answer again")
	b.hearAnswer(y, b.answer(y, ID{7}))
	quiet("an answer to another question")
	wrong := b.answer(y, first)
	wrong.To = b.s.names[x]
	wrong.Sig = toySign(b.s.cfg.Seats[y].Machine, wrong.statement(b.s.cfg.Epoch, b.s.names[y]))
	b.hearAnswer(y, wrong)
	quiet("an answer for another seat")
	forged := b.answer(y, first)
	forged.Sig = toySign(b.s.cfg.Seats[y].Key, forged.statement(b.s.cfg.Epoch, b.s.names[y]))
	b.hearAnswer(y, forged)
	quiet("an answer that the seat's machine didn't sign")
	b.hearAnswer(y, b.answer(y, first))
	if !b.has(Vote) && !b.has(Skip) {
		t.Fatal("after two answers it signs nothing")
	}
}

// A computer that came back with an old copy of its disk hears of what it signed since, and never signs again.
func TestASeatWithAnOldRecordStops(t *testing.T) {
	leader, others := places(t)
	me, x := others[0], others[1]
	b := newBench(t, me)
	later := b.by(me, Signed{Kind: Vote, View: 1, Batch: ID{9}})
	b.hearAnswer(x, b.answer(x, b.asks[0], later))
	if b.retired == "" || !b.dropped {
		t.Fatal("it doesn't notice, or keeps the record")
	}
	b.hearAnswer(leader, b.answer(leader, b.asks[0]))
	b.hear(Event{Entry: &anEntry})
	b.wait(5 * time.Minute)
	if slices.ContainsFunc(b.signed, func(x Signed) bool { return !x.same(later) }) { // it may pass that one on
		t.Fatalf("it signs %+v", b.signed)
	}
}

// A seat without its record follows, signs nothing and makes no other record, whatever becomes final.
func TestASeatWithoutARecord(t *testing.T) {
	leader, others := places(t)
	batch := proposed(t)
	s := newSim(t, 1, toyOptions{seats: 4})
	b := &bench{T: t, s: s, seat: s.seats[others[0]], pings: map[string]ID{}}
	b.kept().data = nil
	b.start()
	if b.retired == "" {
		t.Fatal("it doesn't notice")
	}
	b.hear(Event{Entry: &anEntry})
	for _, i := range []int{leader, others[1], others[2]} {
		b.hearAnswer(i, b.answer(i, b.asks[0]))
		b.hear(Event{From: b.s.names[i], Message: &Message{Batches: []Batch{batch}}})
		b.tell(i, Signed{Kind: Vote, View: 1, Batch: batch.Header.ID()})
		b.tell(i, Signed{Kind: Final, View: 1, Batch: batch.Header.ID()})
	}
	if b.core.final.id != batch.Header.ID() {
		t.Fatal("it doesn't follow")
	}
	for _, x := range b.signed {
		if x.Seat == b.s.names[others[0]] {
			t.Fatalf("it signs %+v", x)
		}
	}
}

// Who voted for a batch gives its view up only when the batch can't get its votes any more.
func TestWhoVotedWaits(t *testing.T) {
	leader, others := places(t)
	batch := proposed(t)
	id := batch.Header.ID()
	me, x, y := others[0], others[1], others[2]
	voted := func(t *testing.T) *bench {
		b := newBench(t, me)
		b.hearAnswer(x, b.answer(x, b.asks[0]))
		b.hearAnswer(y, b.answer(y, b.asks[0]))
		b.hear(Event{From: b.s.names[leader], Message: &Message{Batches: []Batch{batch}, Entries: []Entry{anEntry}}})
		if !b.has(Vote) {
			t.Fatal("it doesn't vote")
		}
		return b
	}
	never := func(t *testing.T, b *bench) {
		t.Helper()
		b.wait(20 * time.Minute)
		if b.has(Skip) {
			t.Fatal("it skips")
		}
	}
	// answers has others answer whatever it asks from now on.
	answers := func(b *bench, from ...int) {
		for range 30 {
			asked := len(b.asks)
			b.wait(10 * second)
			for _, n := range b.asks[max(0, asked-2):] {
				for _, i := range from {
					b.hearAnswer(i, b.answer(i, n))
				}
			}
		}
	}
	late := Signed{Kind: Skip, View: 1, Saw: Late, Batch: id}
	t.Run("alone", func(t *testing.T) { never(t, voted(t)) })
	t.Run("one calls it invalid", func(t *testing.T) {
		b := voted(t)
		b.tell(x, Signed{Kind: Skip, View: 1, Saw: Invalid, Batch: id})
		never(t, b)
	})
	t.Run("two call it invalid", func(t *testing.T) {
		b := voted(t)
		b.tell(x, Signed{Kind: Skip, View: 1, Saw: Invalid, Batch: id})
		b.tell(y, Signed{Kind: Skip, View: 1, Saw: Invalid, Batch: id})
		if !b.has(Skip) {
			t.Fatal("it doesn't skip")
		}
	})
	t.Run("its leader signed two", func(t *testing.T) {
		b := voted(t)
		other := batch
		other.Header.State = ID{5}
		other.Sig = toySign(b.s.cfg.Seats[leader].Key, other.Header.Statement())
		b.hear(Event{Message: &Message{Batches: []Batch{other}}})
		if !b.has(Skip) {
			t.Fatal("it doesn't skip")
		}
	})
	t.Run("two saw nothing", func(t *testing.T) {
		b := voted(t)
		b.tell(x, Signed{Kind: Skip, View: 1})
		b.tell(y, Signed{Kind: Skip, View: 1})
		answers(b, x, y)
		if b.has(Skip) {
			t.Fatal("it skips")
		}
	})
	t.Run("two are late and nobody answers", func(t *testing.T) {
		b := voted(t)
		b.tell(x, late)
		b.tell(y, late)
		never(t, b)
	})
	t.Run("two are late and another voted", func(t *testing.T) {
		b := voted(t)
		b.tell(leader, Signed{Kind: Vote, View: 1, Batch: id})
		b.tell(x, late)
		b.tell(y, late)
		answers(b, x, y)
		if b.has(Skip) {
			t.Fatal("it skips")
		}
	})
	t.Run("two are late and answer slowly", func(t *testing.T) {
		b := voted(t)
		b.tell(x, late)
		b.tell(y, late)
		asked := b.asks[len(b.asks)-1]
		b.wait(askAgain + askAgain/2)
		b.hearAnswer(x, b.answer(x, asked))
		b.hearAnswer(y, b.answer(y, asked))
		if b.wait(2 * second); !b.has(Skip) {
			t.Fatal("it takes no answer that took fifteen seconds")
		}
	})
	t.Run("the question is lost", func(t *testing.T) {
		b := voted(t)
		b.tell(x, late)
		b.tell(y, late)
		first := b.asks[len(b.asks)-1]
		again := func() bool {
			return slices.ContainsFunc(b.sent, func(m Message) bool { return m.Ask != nil && m.Ask.Nonce == first })
		}
		b.sent = nil
		if b.wait(askAgain + 2*second); !again() {
			t.Error("it doesn't ask again")
		}
		b.wait(2 * askAgain)
		if b.asks[len(b.asks)-1] == first {
			t.Error("it never asks anew")
		}
		b.hearAnswer(x, b.answer(x, first))
		b.hearAnswer(y, b.answer(y, first))
		if b.wait(2 * second); b.has(Skip) {
			t.Error("it takes answers that are too old")
		}
	})
	t.Run("two are late and answer", func(t *testing.T) {
		b := voted(t)
		b.tell(x, late)
		b.tell(y, late)
		answers(b, x, y)
		if !b.has(Skip) {
			t.Fatal("it doesn't skip")
		}
	})
}

// awake is a bench whose seat has its answers, and holds these batches with their entries.
func awake(t *testing.T, i int, entries []Entry, batches ...Batch) *bench {
	b := newBench(t, i)
	r := record{EpochName: b.s.cfg.Epoch}
	for _, x := range batches { // what it signed itself of their proofs is in its record
		for _, c := range append(x.Proof.Skips, x.Proof.Parent, x.Proof.Here) {
			for _, y := range c {
				if y.Seat == b.s.names[i] && !r.knows(y) {
					r.add(y)
				}
			}
		}
	}
	for _, y := range r.Signed {
		b.given = append(b.given, y.Batch)
	}
	if r.Number > 0 {
		*b.kept() = toyRecord{r.bytes(), r.Number}
		b.start()
	}
	for j := range 4 {
		if j != i {
			b.hearAnswer(j, b.answer(j, b.asks[0]))
		}
	}
	b.hear(Event{Message: &Message{Batches: batches, Entries: entries}})
	return b
}

// fixture is what three honest leaders make: the first batch, whose entry opens something, so that a step is due; the
// second, with that step; and one after a first view that was skipped.
type fixture struct {
	s                      *sim
	lead                   []int
	opens, next, more      Entry
	first, second, skipped Batch
}

// made is the batch that the bench's seat led.
func (b *bench) made() Batch {
	b.Helper()
	for _, x := range b.batches {
		if b.core.leader(x.Header.View) == b.seat.i {
			return x
		}
	}
	b.Fatal("the leader made no batch")
	return Batch{}
}

// follower is the second view's leader, with the first batch and two entries for the next.
func (f *fixture) follower(t *testing.T) *bench {
	b := awake(t, f.lead[1], []Entry{f.opens}, f.first)
	b.hear(Event{Entry: &f.next})
	b.hear(Event{Entry: &f.more})
	return b
}

// others has the first and the last leader sign.
func (f *fixture) others(b *bench, x Signed) {
	b.tell(f.lead[0], x)
	b.tell(f.lead[3], x)
}

func newFixture(t *testing.T) *fixture {
	s := newSim(t, 1, toyOptions{seats: 4})
	f := &fixture{s: s, lead: Leaders(s.cfg.Epoch, s.cfg.Seats, s.cfg.Order), opens: toyEntry{Author: "ann", N: 1, Opens: 50}.entry(),
		next: toyEntry{Author: "bob", N: 1}.entry(), more: toyEntry{Author: "cat", N: 1}.entry()}
	a := awake(t, f.lead[0], nil)
	a.hear(Event{Entry: &f.opens})
	f.first = a.made()

	a = f.follower(t)
	f.others(a, Signed{Kind: Here, View: 2, Round: 1000})
	a.hear(Event{Beacon: &Beacon{Round: 1000}})
	f.others(a, Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID()})
	f.second = a.made()
	if len(f.second.Body.Steps) != 1 || len(f.second.Body.Entries) != 2 || len(f.second.Proof.Parent) < 3 {
		t.Fatalf("the second batch is %+v", f.second)
	}

	a = awake(t, f.lead[1], nil)
	a.hear(Event{Entry: &f.next})
	f.others(a, Signed{Kind: Skip, View: 1})
	a.wait(12 * second)
	f.skipped = a.made()
	if len(f.skipped.Proof.Skips) != 1 || len(f.skipped.Body.Entries) != 1 {
		t.Fatalf("the batch after a skip is %+v", f.skipped)
	}
	return f
}

// forge is a batch as its dishonest leader would sign it after an edit.
func (f *fixture) forge(t *testing.T, x Batch, edit func(b *bench, x *Batch)) Batch {
	raw, _ := json.Marshal(x)
	var y Batch
	if err := json.Unmarshal(raw, &y); err != nil {
		t.Fatal(err)
	}
	edit(&bench{T: t, s: f.s}, &y)
	y.Header.Body, y.Header.Proof = hashOf("body", y.Body), hashOf("proof", y.Proof)
	y.Sig = toySign(f.s.cfg.Seats[f.lead[(y.Header.View-1)%4]].Key, y.Header.Statement())
	return y
}

// A dishonest leader's batch gets no vote, whatever is wrong with it.
func TestABatchThatBreaksARule(t *testing.T) {
	f := newFixture(t)
	first, second, skipped, next := f.first, f.second, f.skipped, f.next
	id := first.Header.ID()
	votes := func(ok bool, x Batch) bool {
		b := awake(t, f.lead[2], []Entry{f.opens, next, f.more}, first, x)
		b.wait(5 * time.Second)
		n := b.core.nodes[x.Header.ID()]
		return slices.ContainsFunc(b.signed, func(y Signed) bool { return y.Kind == Vote && y.Batch == x.Header.ID() }) == ok &&
			(n == nil || (n.status == valid) == ok)
	}
	same := func(*bench, *Batch) {}
	for name, x := range map[string]Batch{"first": first, "second": second, "after a skip": skipped} {
		if !votes(true, x) || !votes(true, f.forge(t, x, same)) {
			t.Errorf("the %s batch gets no vote", name)
		}
	}
	for name, c := range map[string]struct {
		x    Batch
		edit func(*bench, *Batch)
	}{
		"limits cut without a reason":      {first, func(_ *bench, x *Batch) { x.Body.Cuts = 1 }},
		"another state":                    {first, func(_ *bench, x *Batch) { x.Header.State = ID{5} }},
		"no head":                          {first, func(_ *bench, x *Batch) { x.Header.Head = Head{} }},
		"half a head":                      {first, func(_ *bench, x *Batch) { x.Header.State = ID{} }},
		"no name for its only entry":       {first, func(_ *bench, x *Batch) { x.Body.Only = nil }},
		"an only entry beside another":     {second, func(_ *bench, x *Batch) { x.Body.Only = &order.Place{ID: next.ID, Author: "bob", N: 1} }},
		"an entry twice":                   {second, func(_ *bench, x *Batch) { x.Body.Entries[1] = x.Body.Entries[0] }},
		"another order":                    {second, func(_ *bench, x *Batch) { slices.Reverse(x.Body.Entries) }},
		"an entry set aside":               {second, func(_ *bench, x *Batch) { x.Body.LeftOut = []order.Place{{ID: next.ID, Author: "bob", N: 1}} }},
		"closing that isn't due":           {second, func(_ *bench, x *Batch) { x.Body.Ends = 1 }},
		"closing that waits for nothing":   {second, func(_ *bench, x *Batch) { x.Body.Unclosed = !x.Body.Unclosed }},
		"other seats":                      {second, func(_ *bench, x *Batch) { x.Header.Seats = ID{5} }},
		"other seats next":                 {second, func(_ *bench, x *Batch) { x.Header.NextSeats = ID{5} }},
		"too few votes for its parent":     {second, func(_ *bench, x *Batch) { x.Proof.Parent = x.Proof.Parent[:2] }},
		"a vote for its parent twice":      {second, func(_ *bench, x *Batch) { x.Proof.Parent = append(x.Proof.Parent[:2:2], x.Proof.Parent[0]) }},
		"a vote for its parent twice over": {second, func(_ *bench, x *Batch) { x.Proof.Parent = append(x.Proof.Parent, x.Proof.Parent[0]) }},
		"votes for another batch":          {second, func(b *bench, x *Batch) { x.Proof.Parent = b.some(Signed{Kind: Vote, View: 1, Batch: ID{5}}) }},
		"votes of another view":            {second, func(b *bench, x *Batch) { x.Proof.Parent = b.some(Signed{Kind: Vote, View: 9, Batch: id}) }},
		"skips for votes":                  {second, func(b *bench, x *Batch) { x.Proof.Parent = b.some(Signed{Kind: Skip, View: 1}) }},
		"forged votes":                     {second, func(_ *bench, x *Batch) { x.Proof.Parent[0].Sig = []byte("no") }},
		"no votes":                         {second, func(_ *bench, x *Batch) { x.Proof.Parent = nil }},
		"a step without notes":             {second, func(_ *bench, x *Batch) { x.Proof.Here = nil }},
		"a step with too few notes":        {second, func(_ *bench, x *Batch) { x.Proof.Here = x.Proof.Here[:2] }},
		"a step with an old note": {second, func(b *bench, x *Batch) {
			x.Proof.Here = b.some(Signed{Kind: Here, View: 2, Round: 1000 - noteFresh - 1})
		}},
		"a step with notes of another view":   {second, func(b *bench, x *Batch) { x.Proof.Here = b.some(Signed{Kind: Here, View: 3, Round: 1000}) }},
		"a step back":                         {second, func(_ *bench, x *Batch) { x.Body.Steps[0].Round = 999 }},
		"notes and no step":                   {second, func(_ *bench, x *Batch) { x.Body.Steps = nil }},
		"no skip certificate":                 {skipped, func(_ *bench, x *Batch) { x.Proof.Skips = nil }},
		"an empty skip certificate":           {skipped, func(_ *bench, x *Batch) { x.Proof.Skips = [][]Signed{nil} }},
		"too few skips":                       {skipped, func(_ *bench, x *Batch) { x.Proof.Skips[0] = x.Proof.Skips[0][:2] }},
		"a skip twice":                        {skipped, func(_ *bench, x *Batch) { x.Proof.Skips[0] = append(x.Proof.Skips[0][:2:2], x.Proof.Skips[0][0]) }},
		"skips of another view":               {skipped, func(b *bench, x *Batch) { x.Proof.Skips[0] = b.some(Signed{Kind: Skip, View: 3}) }},
		"one skip certificate too many":       {skipped, func(b *bench, x *Batch) { x.Proof.Skips = append(x.Proof.Skips, b.some(Signed{Kind: Skip, View: 2})) }},
		"a refused batch that nobody refused": {skipped, func(_ *bench, x *Batch) { x.Proof.Tried = []Tried{{first.Header, first.Body}} }},
	} {
		if !votes(false, f.forge(t, c.x, c.edit)) {
			t.Errorf("a batch with %s gets a vote", name)
		}
	}
}

// some has all but the third leader, whom the batches are for, sign the same.
func (b *bench) some(x Signed) (out []Signed) {
	for i, seat := range Leaders(b.s.cfg.Epoch, b.s.cfg.Seats, b.s.cfg.Order) {
		if i != 2 {
			out = append(out, b.by(seat, x))
		}
	}
	return out
}

// A seat that said it is there gives a view up only long after, so that the leader can't get a step made again by waiting
// for its draw and then falling silent. A batch without a head ends the promise: nobody can vote for it.
func TestAPromiseHolds(t *testing.T) {
	f := newFixture(t)
	promised := func(t *testing.T) *bench {
		b := awake(t, f.lead[2], []Entry{f.opens}, f.first)
		b.clock = true
		f.others(b, Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID()})
		if !b.has(Here) {
			t.Fatal("it sends no note")
		}
		return b
	}
	b := promised(t)
	b.wait(85 * second)
	if b.has(Skip) {
		t.Fatal("it skips though it promised not to")
	}
	b.wait(3 * time.Minute)
	if !b.has(Skip) {
		t.Fatal("it never skips")
	}
	b = promised(t)
	b.hear(Event{Message: &Message{Batches: []Batch{f.forge(t, f.second, func(_ *bench, x *Batch) { x.Header.Head = Head{} })}, Entries: []Entry{f.next, f.more}}})
	b.wait(2 * second)
	if !b.has(Skip) {
		t.Fatal("a batch without a head doesn't free it")
	}
}

// How old a step may be grows with the votes that others gave it.
func TestAStepsAge(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct {
		age, others int
		ok          bool
	}{{9, 0, true}, {12, 0, false}, {12, 1, true}, {17, 1, false}, {17, 2, true}, {500, 2, true}} {
		b := awake(t, f.lead[2], []Entry{f.opens}, f.first)
		b.clock = true
		b.wait(time.Duration(c.age) * 3 * second)
		id := f.second.Header.ID()
		for _, i := range []int{1, 0}[:c.others] {
			b.tell(f.lead[i], Signed{Kind: Vote, View: 2, Batch: id})
		}
		b.signed = nil
		b.hear(Event{Message: &Message{Batches: []Batch{f.second}, Entries: []Entry{f.next, f.more}}})
		if got := slices.ContainsFunc(b.signed, func(x Signed) bool { return x.Kind == Vote && x.Batch == id }); got != c.ok {
			t.Errorf("a step %d rounds old with %d votes: it votes is %v", c.age, c.others, got)
		}
	}
}

// A leader takes a step only with fresh notes of a quorum, and goes on without one when they don't come.
func TestAStepNeedsNotes(t *testing.T) {
	f := newFixture(t)
	for name, round := range map[string]uint64{"no notes": 0, "old notes": 1000 - noteFresh - 1} {
		b := f.follower(t)
		if round > 0 {
			f.others(b, Signed{Kind: Here, View: 2, Round: round})
		}
		b.hear(Event{Beacon: &Beacon{Round: 1000}})
		f.others(b, Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID()})
		b.wait(4 * second)
		if x := b.made(); len(x.Body.Steps) != 0 || len(x.Body.Entries) != 2 {
			t.Errorf("with %s the leader makes %+v", name, x.Body)
		}
	}
}

// A seat answers others while it waits for answers itself, or all that start at once would wait for good; and it hands out
// what has been final for long.
func TestASeatHelpsOthers(t *testing.T) {
	f := newFixture(t)
	b := newBench(t, f.lead[2])
	b.sent = nil
	b.hear(Event{From: b.s.names[f.lead[0]], Message: &Message{Ask: &Ask{Nonce: ID{8}, View: 1}}})
	if !slices.ContainsFunc(b.sent, func(m Message) bool { return m.Answer != nil && m.Answer.Nonce == ID{8} }) {
		t.Error("it doesn't answer before it has its own answers")
	}
	id := f.first.Header.ID()
	b.seat.old[id] = Full{f.first, []Entry{f.opens}}
	b.sent = nil
	b.hear(Event{From: b.s.names[f.lead[0]], Message: &Message{Want: &Want{Batches: []ID{id}}}})
	if !slices.ContainsFunc(b.sent, func(m Message) bool { return len(m.Batches) == 1 && len(m.Entries) == 1 }) {
		t.Error("it doesn't hand out an old batch")
	}
}

// Junk sent under the id of an entry that a batch names isn't taken for it, or an honest batch would look invalid.
func TestJunkUnderAnEntrysName(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[2], nil, f.first)
	b.hear(Event{From: b.s.names[f.lead[3]], Message: &Message{Entries: []Entry{{ID: f.opens.ID, Raw: f.next.Raw}}}})
	if b.hear(Event{Message: &Message{Entries: []Entry{f.opens}}}); !b.has(Vote) {
		t.Fatal("it doesn't vote for the batch once it has the entry")
	}
}

// Two batches of one view prove that its leader is dishonest, also when one is without a head, which frees who promised to
// wait and so could let a draw be made again.
func TestTwoBatchesOfAView(t *testing.T) {
	f := newFixture(t)
	empty := f.forge(t, f.second, func(_ *bench, x *Batch) { x.Header.Head = Head{} })
	other := f.forge(t, f.second, func(_ *bench, x *Batch) { x.Header.State = ID{5} })
	third := f.forge(t, f.second, func(_ *bench, x *Batch) { x.Header.State = ID{6} })
	for name, pair := range map[string][2]Batch{"real, empty": {f.second, empty}, "empty, real": {empty, f.second},
		"real, real": {f.second, other}, "empty, invalid": {empty, other}} {
		b := awake(t, f.lead[2], []Entry{f.opens, f.next, f.more}, f.first, pair[0])
		if len(b.led) != 0 {
			t.Fatalf("%s: one batch is taken for two", name)
		}
		b.sent = nil
		b.hear(Event{Message: &Message{Batches: []Batch{pair[1], pair[0], pair[1]}}})
		b.hear(Event{Message: &Message{Batches: []Batch{f.first, pair[1]}}})
		if len(b.led) != 1 || len(b.led[0]) != 2 {
			t.Fatalf("%s: it reports %+v", name, b.led)
		}
		x, y := b.led[0][0], b.led[0][1]
		if f.twice(pair[0], pair[1]) != nil || x.Header != pair[0].Header || y.Header != pair[1].Header {
			t.Errorf("%s: what it reports proves nothing: %+v", name, b.led[0])
		}
		if promised := name == "real, real"; b.has(Skip) == promised {
			t.Errorf("%s: whether it skips at once is %v", name, !promised)
		}
		b.clock = true
		b.wait(2 * time.Minute)
		if !b.has(Skip) {
			t.Errorf("%s: it never skips", name)
		}
		if !slices.ContainsFunc(b.sent, func(m Message) bool {
			has := func(x Batch) bool {
				return slices.ContainsFunc(m.Batches, func(y Batch) bool { return y.Header == x.Header })
			}
			return has(pair[0]) && has(pair[1])
		}) {
			t.Errorf("%s: it doesn't pass both on", name)
		}
		if b.hear(Event{Message: &Message{Batches: []Batch{third}}}); b.core.nodes[third.Header.ID()] != nil || len(b.led) != 1 {
			t.Errorf("%s: it keeps a third batch: %v, and reports %d times", name, b.core.nodes[third.Header.ID()] != nil, len(b.led))
		}
	}
	unsigned, elsewhere := led(empty), led(empty)
	unsigned.Sig = f.second.Sig
	elsewhere.Header.Number++
	elsewhere.Sig = toySign(f.s.cfg.Seats[f.lead[1]].Key, elsewhere.Header.Statement())
	for name, pair := range map[string][2]Led{"one batch": {led(empty), led(empty)}, "two views": {led(f.first), led(empty)},
		"a wrong signature": {led(f.second), unsigned}, "a wrong signature first": {unsigned, led(f.second)},
		"another epoch": {led(f.second), elsewhere}} {
		if f.proof(Twice{Led: pair[:]}) == nil {
			t.Errorf("%s: that proves nothing", name)
		}
	}
}

func led(x Batch) Led { return Led{x.Header, x.Sig} }

// proof checks a proof against the key of the second view's leader.
func (f *fixture) proof(p Twice) error {
	if p.Epoch == (EpochName{}) {
		p.Epoch = f.s.cfg.Epoch
	}
	return p.Check(f.s.cfg.Epoch.Swarm, f.s.cfg.Seats[f.lead[1]].Key, f.s.cfg.Verify)
}

func (f *fixture) twice(x, y Batch) error { return f.proof(Twice{Led: []Led{led(x), led(y)}}) }

// What proves that a key signed what no honest seat does, and what doesn't.
func TestTwice(t *testing.T) {
	f := newFixture(t)
	seat := f.s.cfg.Seats[f.lead[1]]
	sign := func(x Signed) Signed {
		x.Seat = seat.Person
		x.Sig = toySign(seat.Key, x.Statement(f.s.cfg.Epoch))
		return x
	}
	vote, other, older := sign(Signed{Kind: Vote, View: 3, Batch: ID{1}}), sign(Signed{Kind: Vote, View: 3, Batch: ID{2}}), sign(Signed{Kind: Vote, View: 2, Batch: ID{2}})
	final, final2, skip := sign(Signed{Kind: Final, View: 3, Batch: ID{1}}), sign(Signed{Kind: Final, View: 3, Batch: ID{2}}), sign(Signed{Kind: Skip, View: 3})
	skip2 := sign(Signed{Kind: Skip, View: 3, Saw: Late, Batch: ID{1}})
	forged, listed := other, other
	forged.Sig, listed.List = vote.Sig, []string{"x"}
	for name, c := range map[string]struct {
		p  Twice
		ok bool
	}{
		"two votes": {Twice{Signed: []Signed{vote, other}}, true}, "two finals": {Twice{Signed: []Signed{final, final2}}, true},
		"final, skip": {Twice{Signed: []Signed{final, skip}}, true}, "skip, final": {Twice{Signed: []Signed{skip, final}}, true},
		"one vote": {Twice{Signed: []Signed{vote, vote}}, false}, "two views": {Twice{Signed: []Signed{vote, older}}, false},
		"vote, final": {Twice{Signed: []Signed{vote, final}}, false}, "vote, skip": {Twice{Signed: []Signed{vote, skip}}, false},
		"two skips": {Twice{Signed: []Signed{skip, skip2}}, false}, "forged": {Twice{Signed: []Signed{vote, forged}}, false},
		"forged first": {Twice{Signed: []Signed{forged, vote}}, false}, "with a list": {Twice{Signed: []Signed{vote, listed}}, false},
		"three": {Twice{Signed: []Signed{vote, other, final}}, false}, "nothing": {Twice{}, false},
		"votes and batches": {Twice{Signed: []Signed{vote, other}, Led: []Led{led(f.second), led(f.second)}}, false},
		"another epoch":     {Twice{Epoch: EpochName{Swarm: f.s.cfg.Epoch.Swarm, Number: 9}, Signed: []Signed{vote, other}}, false},
		"another swarm":     {Twice{Epoch: EpochName{Swarm: "other"}, Signed: []Signed{vote, other}}, false},
	} {
		if err := f.proof(c.p); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A leader that lacks an entry owed to its batch asks for it and waits, since everyone would refuse the batch.
func TestALeaderGetsWhatIsOwed(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[1], []Entry{f.opens}, f.first)
	b.hear(Event{Entry: &f.more})
	b.hear(Event{Beacon: &Beacon{Round: 1000}})
	b.sent = nil
	f.others(b, Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID(), List: []string{f.next.ID}})
	b.wait(6 * second)
	if slices.ContainsFunc(b.batches, func(x Batch) bool { return x.Header.View == 2 }) {
		t.Fatal("it leads without an entry that is owed")
	}
	if !slices.ContainsFunc(b.sent, func(m Message) bool { return m.Want != nil && slices.Contains(m.Want.Entries, f.next.ID) }) {
		t.Error("it doesn't ask for the entry")
	}
	b.hear(Event{Message: &Message{Entries: []Entry{f.next}}})
	if x := b.made(); !slices.Contains(x.Body.Entries, f.next.ID) {
		t.Errorf("its batch lacks what was owed: %+v", x.Body)
	}
}

// A seat that comes back in a later view leads there only once it has the signatures that gave up the views before.
func TestALeaderNeedsTheSkips(t *testing.T) {
	f := newFixture(t)
	b := newBench(t, f.lead[1])
	note := b.by(f.lead[1], Signed{Kind: Here, View: 2, Round: 900})
	r := record{Number: 1, EpochName: f.s.cfg.Epoch, Signed: []Signed{note}}
	*b.kept() = toyRecord{r.bytes(), 1}
	b.start()
	for _, i := range []int{f.lead[0], f.lead[3]} {
		b.hearAnswer(i, b.answer(i, b.asks[0]))
	}
	b.hear(Event{Entry: &f.next})
	b.wait(8 * second)
	if len(b.batches) != 0 {
		t.Fatalf("it leads with %+v", b.batches[0].Proof)
	}
	for _, i := range []int{f.lead[0], f.lead[2], f.lead[3]} {
		b.tell(i, Signed{Kind: Skip, View: 1})
	}
	if x := b.made(); x.Header.View != 2 || len(x.Proof.Skips) != 1 {
		t.Errorf("once it has them it leads with %+v", x)
	}
}

// An entry that can't be logged gives nobody anything to do. One whose place is taken isn't kept or passed on either, and one
// that comes too early waits for the one before it.
func TestEntriesThatCantBeLogged(t *testing.T) {
	f := newFixture(t)
	for name, x := range map[string]struct {
		e    toyEntry
		kept bool
	}{"after a gap": {toyEntry{Author: "bob", N: 2, Prev: "?"}, true}, "after another entry": {toyEntry{Author: "bob", N: 1, Prev: "?"}, false}} {
		b := awake(t, f.lead[0], nil)
		b.sent = nil
		e := x.e.entry()
		b.hear(Event{Entry: &e})
		passedOn := slices.ContainsFunc(b.sent, func(m Message) bool { return len(m.Entries) > 0 })
		if _, kept := b.core.entries[e.ID]; kept != x.kept || passedOn != x.kept {
			t.Errorf("%s: kept is %v, and passed on %v", name, kept, passedOn)
		}
		b.wait(5 * time.Minute)
		if b.core.busy() || len(b.signed) > 0 || len(b.batches) > 0 {
			t.Errorf("%s: it has signed %+v", name, b.signed)
		}
	}
}

// A leader that doesn't get through its own batch says so with one without a head, before its turn is over.
func TestALeaderThatIsTooSlow(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[0], nil)
	b.hangs = true
	b.hear(Event{Entry: &f.opens})
	b.wait(3 * second)
	if len(b.batches) != 0 {
		t.Fatal("it gives up at once")
	}
	b.wait(4 * second)
	if x := b.made(); x.Header.Head != (Head{}) || !slices.Equal(x.Body.Entries, []string{f.opens.ID}) || x.Body.Only == nil {
		t.Fatalf("it sends %+v", x)
	}
}

// An entry that two leaders failed with is set aside, if each had tried it alone. One that was
// tried beside another isn't to blame.
func TestAnEntryIsSetAside(t *testing.T) {
	f := newFixture(t)
	after := toyEntry{Author: "ann", N: 2, Prev: f.opens.ID}.entry()
	entries := []Entry{f.opens, after}
	slow := func(b *bench, x Batch) {
		for _, i := range f.lead {
			if i != b.seat.i {
				b.tell(i, Signed{Kind: Skip, View: x.Header.View, Saw: Slow, Batch: x.Header.ID()})
			}
		}
	}
	// Only what may hold one thing closes nothing beside its entry.
	only := func(_ *bench, x *Batch) { x.Body.Ends, x.Body.Unclosed = 0, true }
	first := f.forge(t, f.first, only)
	b := awake(t, f.lead[1], []Entry{f.opens}, first)
	b.hear(Event{Entry: &f.opens})
	slow(b, first)
	b.wait(8 * second)
	second := b.made()
	if second.Header.View != 2 || !slices.Equal(second.Body.Entries, []string{f.opens.ID}) {
		t.Fatalf("the second leader makes %+v", second)
	}
	second = f.forge(t, second, only)
	lead := func(x Batch) Batch {
		b := awake(t, f.lead[2], entries, first, x)
		for _, e := range entries {
			b.hear(Event{Entry: &e})
		}
		slow(b, first)
		slow(b, x)
		b.wait(12 * time.Second)
		return b.made()
	}
	third := lead(second)
	if len(third.Body.LeftOut) != 1 || third.Body.LeftOut[0].ID != f.opens.ID || slices.Contains(third.Body.Entries, f.opens.ID) {
		t.Fatalf("the third leader makes %+v", third.Body)
	}
	b = awake(t, f.lead[3], entries, first, second, third)
	slow(b, first)
	slow(b, second)
	if !slices.ContainsFunc(b.signed, func(x Signed) bool { return x.Kind == Vote && x.Batch == third.Header.ID() }) {
		t.Fatalf("nobody votes for it: %v", b.core.nodes[third.Header.ID()].why)
	}
	beside := f.forge(t, second, func(_ *bench, x *Batch) { x.Body.Entries = []string{f.opens.ID, after.ID} })
	if x := lead(beside); len(x.Body.LeftOut) != 0 {
		t.Fatalf("an entry is set aside that was tried beside another: %+v", x.Body)
	}
}

// Where a batch may hold one thing only, an entry goes before the step. Until then nobody promises to wait for a step.
func TestNoNotesWhileOneThingGoesAtATime(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct {
		slow    int
		waiting bool
		notes   bool
	}{{4, true, false}, {4, false, true}, {3, true, true}} {
		b := awake(t, f.lead[1], []Entry{f.opens}, f.first)
		if c.waiting {
			b.hear(Event{Entry: &f.next})
		}
		f.others(b, Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID()})
		b.tell(f.lead[2], Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID()})
		last := uint64(6)
		for view := uint64(2); view < last; view++ {
			x := Signed{Kind: Skip, View: view}
			if view < 2+uint64(c.slow) {
				x.Batch, x.Saw = ID{9, byte(view)}, Slow
			}
			f.others(b, x)
			b.tell(f.lead[2], x)
		}
		b.hear(Event{Beacon: &Beacon{Round: 1000}})
		b.wait(2 * second)
		if b.core.view != last {
			t.Fatalf("it is in view %d", b.core.view)
		}
		if got := slices.ContainsFunc(b.signed, func(x Signed) bool { return x.Kind == Here && x.View == last }); got != c.notes {
			t.Errorf("after %d slow batches, with an entry waiting: %v, it gives a note: %v", c.slow, c.waiting, got)
		}
	}
}

// A leader gives its batch up for the time that its own work on it takes, and not for a parent that it was slow with.
func TestALeaderTimesItsOwnWork(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[1], nil)
	b.hangs = true
	b.hear(Event{Message: &Message{Batches: []Batch{f.first}, Entries: []Entry{f.opens}}})
	b.hear(Event{Entry: &f.next})
	f.others(b, Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID()})
	b.tell(f.lead[2], Signed{Kind: Vote, View: 1, Batch: f.first.Header.ID()})
	b.wait(firstTimer/2 + second)
	if b.core.view != 2 || len(b.hung) != 1 {
		t.Fatalf("it is in view %d, with %d things to run", b.core.view, len(b.hung))
	}
	_, r := b.hung[0].On.(*toyLog).run(*b.hung[0])
	b.hear(Event{Ran: &r})
	own := func() bool { return slices.ContainsFunc(b.batches, func(x Batch) bool { return x.Header.View == 2 }) }
	if b.wait(2 * second); len(b.hung) != 2 || own() {
		t.Fatalf("it ran %d things, and gives its batch up at once: %v", len(b.hung), own())
	}
	if b.wait(firstTimer / 2); !own() {
		t.Fatal("it never gives its batch up")
	}
}

// Nobody works on a batch whose leader didn't get through it.
func TestNobodyRunsAnUnfinishedBatch(t *testing.T) {
	f := newFixture(t)
	x := f.forge(t, f.first, func(_ *bench, x *Batch) { x.Header.Head = Head{} })
	b := awake(t, f.lead[1], nil)
	b.hangs = true
	b.hear(Event{Message: &Message{Batches: []Batch{x}, Entries: []Entry{f.opens}}})
	if n := b.core.nodes[x.Header.ID()]; n == nil || n.status != invalid {
		t.Fatalf("it holds it as %+v", n)
	}
}

// A seat holds its vote back from a batch whose notes it knows to be wrong, until more than f others voted: they skip no more.
func TestASeatGivesIn(t *testing.T) {
	f := newFixture(t)
	b := f.follower(t)
	n := *b.core.nodes[f.first.Header.ID()]
	said := *n.batch
	said.Body.Notes.Silent = []string{b.s.names[f.lead[0]]}
	n.batch = &said
	b.wait(second)
	b.wait(pingFast)
	b.there(f.lead[0])
	n.view, n.id = 9, ID{9}
	b.core.turn(9).votes[n.id] = map[int]Signed{f.lead[2]: {}}
	if !b.core.objects(&n) {
		t.Fatal("it votes for a batch that puts out someone who answers")
	}
	if b.core.turn(9).votes[n.id][f.lead[3]] = (Signed{}); b.core.objects(&n) {
		t.Fatal("it holds its vote back for good")
	}
}

// The first batch of an epoch brings the empty ones that came after the end of the one before, as its leader holds them.
func TestAFirstBatchBringsTheClosingOnes(t *testing.T) {
	f := newFixture(t)
	b := awake(t, f.lead[0], nil)
	b.core.c.From = &Start{Closing: []Closing{{Header: Header{View: 7}}}}
	b.hear(Event{Entry: &f.opens})
	if c := b.made().Proof.Closing; len(c) != 1 || c[0].Header.View != 7 {
		t.Fatalf("it brings %+v", c)
	}
}
