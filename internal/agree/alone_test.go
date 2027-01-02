package agree

import (
	"bytes"
	"crypto/ed25519"
	"slices"
	"testing"
	"time"
)

// duo is one of two seats, with the other and someone outside played by hand.
type duo struct {
	*bench
	other int
	seen  int // how many of the messages it sent have been looked at
}

func newDuo(t *testing.T, i int) *duo {
	s := newSim(t, 1, toyOptions{seats: 2})
	d := &duo{bench: &bench{T: t, s: s, seat: s.seats[i], pings: map[string]ID{}, clock: true}, other: 1 - i}
	d.start()
	d.hearAnswer(d.other, d.answer(d.other, d.asks[0]))
	return d
}

// pass lets time go by. Someone outside answers each question, and says what it knows.
func (d *duo) pass(t time.Duration, outside bool, says ...Message) {
	for end := d.now + t; d.now < end; {
		d.wait(second)
		d.reply(outside, says...)
	}
}

// reply has someone outside answer what was asked since the last time, or nobody.
func (d *duo) reply(outside bool, says ...Message) {
	sent := d.sent[d.seen:]
	d.seen = len(d.sent)
	for _, m := range sent {
		if m.Seek != nil && outside {
			out := Message{}
			if len(says) > 0 {
				out = says[0]
			}
			out.Sought = m.Seek
			d.hear(Event{From: "helper", Message: &out})
		}
	}
}

// answers lets time go by while the other seat answers too.
func (d *duo) answers(t time.Duration) {
	for end := d.now + t; d.now < end; {
		d.pass(second, true)
		if d.pings[d.s.names[d.other]] != (ID{}) {
			d.there(d.other)
		}
	}
}

func (d *duo) alone() bool { return d.core.rec.went() }

// lone is the other seat's start, from the epoch's beginning.
func (d *duo) lone() Message { return d.from(d.core.base.id) }

func (d *duo) from(batch ID) Message {
	n := d.core.base
	o := Onward{EpochName: d.s.cfg.Epoch, Batch: batch, Head: n.log.Head(), Seats: d.core.among(n, []string{d.s.names[d.other]}), Alone: &Beacon{Round: 1001, Signature: "s"}}
	return Message{On: []Onward{o}, Signed: []Signed{d.by(d.other, Signed{Kind: Alone, Batch: o.ID()})}}
}

const toyDropFor = toyDrop * aRound

// One of two goes on alone only once the other has been silent for long enough, while its own connection worked, and nobody it
// reaches knows of the other's start.
func TestGoingOnAlone(t *testing.T) {
	long := 3 * toyDropFor
	for name, c := range map[string]struct {
		run  func(d *duo)
		goes bool
	}{
		"silent":            {func(d *duo) { d.pass(long, true) }, true},
		"not for long":      {func(d *duo) { d.pass(toyDropFor-second, true) }, false},
		"it answers":        {func(d *duo) { d.answers(long) }, false},
		"nobody outside":    {func(d *duo) { d.pass(long, false) }, false},
		"outside for a bit": {func(d *duo) { d.pass(toyDropFor/2, true); d.pass(long, false) }, false},
		"outside for a bit, and at the end": {func(d *duo) {
			d.pass(toyDropFor/2, true)
			d.pass(long, false)
			d.pass(3*time.Minute, true)
		}, false},
		"silent but for a moment now and then": {func(d *duo) {
			d.hear(Event{Entry: &anEntry})
			for range 3 * toyDropFor / (4 * time.Minute) {
				d.answers(pingEvery + 5*second)
				d.pass(3*time.Minute, true)
			}
		}, false},
		"no rounds": {func(d *duo) { d.dark = true; d.pass(long, true) }, false},
		"no rounds at first": {func(d *duo) {
			d.dark = true
			d.pass(toyDropFor, true)
			d.dark = false
			d.pass(toyDropFor/2, true)
		}, false},
		"it may not": {func(d *duo) {
			d.core.final.log.(*toyLog).pauses = true
			d.pass(long, true)
		}, false},
		"back in between": {func(d *duo) {
			d.pass(toyDropFor-time.Minute, true)
			d.answers(2 * time.Minute)
			d.pass(toyDropFor-time.Minute, true)
		}, false},
		"the other went":                     {func(d *duo) { d.pass(long, true, d.lone()) }, false},
		"the other went, from what it lacks": {func(d *duo) { d.pass(long, true, d.from(ID{7})) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDuo(t, 0)
			if c.run(d); d.alone() != c.goes {
				t.Fatalf("it goes on alone: %v", d.alone())
			}
			if c.goes && (!d.core.Over() || len(d.core.finality.Log.Seats()) != 1 || d.core.finality.End.On.Idle) {
				t.Fatal("it doesn't go on, or says that the other answered")
			}
		})
	}
}

// What someone outside said before counts for the time, and not for the last question: only an answer to that can tell of a
// start that the other made meanwhile. And someone has to have its own start before it goes on.
func TestGoingOnAloneAsksAtTheEnd(t *testing.T) {
	d := newDuo(t, 1)
	for d.wait(second); d.core.lone.last == (ID{}); d.wait(second) {
		d.reply(true)
	}
	d.pass(toldFor/2, false)
	if d.alone() {
		t.Fatal("it goes without an answer to its last question")
	}
	d.pass(onItsWay+seekEvery+5*second, true)
	if !d.alone() {
		t.Fatal("it doesn't go after the answer")
	}
	if d.core.lone.nonces == nil {
		t.Fatal("it asks nobody with its start")
	}

	for _, late := range []bool{false, true} {
		d = newDuo(t, 1)
		for d.wait(second); d.core.lone.last == (ID{}); d.wait(second) {
			d.reply(true)
		}
		asked := d.now
		for d.reply(true); d.now < asked+onItsWay-second; d.reply(true) {
			d.wait(second)
		}
		if d.alone() {
			t.Fatal("it goes before what is on its way can have come")
		}
		for range 10 {
			if late {
				d.core.blind, d.core.blindAt = true, d.now
			}
			d.pass(second, true)
		}
		if d.alone() == late {
			t.Fatalf("its count may be behind: %v, and it goes: %v", late, !late)
		}
	}

	d = newDuo(t, 1)
	var early ID
	for d.wait(second); !d.alone(); d.wait(second) {
		early = d.core.lone.last
		d.reply(true)
	}
	d.hear(Event{From: "helper", Message: &Message{Sought: &early}})
	if !slices.ContainsFunc(d.sent[d.seen:], func(m Message) bool { return m.Seek != nil && len(m.On) == 1 && len(m.Signed) > 0 }) {
		t.Fatal("it doesn't show its start")
	}
	if d.core.Over() {
		t.Fatal("it goes on before someone has its start")
	}
	d.pass(5*time.Minute, false)
	if d.core.Over() {
		t.Fatal("it goes on though nobody answered")
	}
	signed := len(d.signed)
	d.hear(Event{Entry: &anEntry})
	d.answers(time.Minute)
	if len(d.signed) != signed {
		t.Fatalf("it signs %+v after its start", d.signed[signed:])
	}
	if !d.core.Over() {
		t.Fatal("it doesn't go on once someone has it")
	}
}

// Whoever hears of the other's start follows it.
func TestFollowingWhoWentAlone(t *testing.T) {
	d := newDuo(t, 0)
	m := d.lone()
	d.pass(time.Minute, true, m)
	if d.hear(Event{From: "helper", Message: &m}); !d.core.Over() || d.alone() {
		t.Fatal("it doesn't follow")
	}
	if on := d.core.finality.End.On; on == nil || on.ID() != m.On[0].ID() {
		t.Fatalf("it follows %+v", on)
	}
	if d.seat.disk[loneFile+m.On[0].ID().String()] == nil {
		t.Fatal("it doesn't keep the start")
	}
	for what, change := range map[string]func(d *duo, o *Onward){
		"with two seats":    func(d *duo, o *Onward) { o.Seats = d.core.seats },
		"with this seat":    func(d *duo, o *Onward) { o.Seats = d.core.seats[:1] },
		"with an old round": func(d *duo, o *Onward) { o.Alone = &Beacon{Round: 1} },
		"with another key": func(d *duo, o *Onward) {
			o.Seats = slices.Clone(o.Seats)
			o.Seats[0].Key = []byte("a key that the log doesn't have")
		},
		"from another state":                         func(d *duo, o *Onward) { o.Head.Size++ },
		"that says idle, by the one who came second": func(d *duo, o *Onward) { o.Idle = true },
		"where neither may":                          func(d *duo, _ *Onward) { d.core.base.log.(*toyLog).pauses = true },
	} {
		d := newDuo(t, 0)
		m := d.lone()
		change(d, &m.On[0])
		m.Signed = []Signed{d.by(1, Signed{Kind: Alone, Batch: m.On[0].ID()})}
		if d.hear(Event{From: "helper", Message: &m}); d.core.Over() {
			t.Errorf("it follows a start %s", what)
		}
	}
	// With both seats, and signed by the one that it names first.
	d = newDuo(t, 1)
	m = d.lone()
	m.On[0].Seats = d.core.seats
	m.Signed = []Signed{d.by(0, Signed{Kind: Alone, Batch: m.On[0].ID()})}
	if d.hear(Event{From: "helper", Message: &m}); d.core.Over() {
		t.Error("it follows one seat's start of both")
	}
}

// The one who came first may say of the other that it did nothing, and then an answer doesn't bring that one back.
func TestFollowingWhoPutItOutForIdling(t *testing.T) {
	for _, idle := range []bool{true, false} {
		d := newDuo(t, 1)
		m := d.lone()
		m.On[0].Idle = idle
		m.Signed = []Signed{d.by(0, Signed{Kind: Alone, Batch: m.On[0].ID()})}
		if d.hear(Event{From: "helper", Message: &m}); !d.core.Over() {
			t.Fatal("it doesn't follow")
		}
		l := d.core.finality.Log
		i := slices.IndexFunc(l.Spots(), func(s Spot) bool { return s.Person == d.core.c.Me })
		if s := l.Spots()[i]; s.Seated || (s.ReadyDue > 0) != idle {
			t.Errorf("idle %v: %+v", idle, s)
		}
	}
	c := newBench(t, 0).core
	o := Onward{EpochName: c.c.Epoch, Batch: c.base.id, Head: c.base.log.Head(), Seats: c.among(c.base, persons(c.seats)[:3])}
	for _, o.Idle = range []bool{false, true} {
		if c.fits(o, c.base) == o.Idle {
			t.Errorf("three go on without the fourth, as idle %v, and that fits is %v", o.Idle, !o.Idle)
		}
	}
}

// A computer that leaves one log for another takes its key along. What the key signs in the two never makes a proof that it
// signed twice, since each signature names its epoch by where that began. In the epoch that both have it signs nothing more.
func TestOneKeyInTwoLogs(t *testing.T) {
	key, swarm := []byte("key"), "a swarm"
	verify := func(key ed25519.PublicKey, text, sig []byte) bool { return bytes.Equal(toySign(key, text), sig) }
	parted := EpochName{Swarm: swarm, Number: 4, Start: ID{4}}
	logs := []EpochName{{swarm, 5, ID{5}}, {swarm, 5, ID{6}}}
	var signed []Signed
	var leads []Led
	for i, e := range logs {
		for _, k := range []Kind{Vote, Final} {
			x := Signed{Kind: k, View: 3, Batch: ID{byte(10 + i)}}
			x.Sig = toySign(key, x.Statement(e))
			signed = append(signed, x)
		}
		h := Header{V: 1, EpochName: e, View: 3, Parent: e.Start}
		leads = append(leads, Led{h, toySign(key, h.Statement())})
	}
	for _, e := range append(logs, parted) {
		for _, p := range []Twice{{Signed: []Signed{signed[0], signed[2]}}, {Signed: []Signed{signed[1], signed[3]}}, {Led: leads}} {
			if p.Epoch = e; p.Check(swarm, key, verify) == nil {
				t.Errorf("%+v proves that the key signed twice", p)
			}
		}
	}

	r := record{Number: 7, EpochName: logs[0], Signed: signed[:2], Led: map[uint64]ID{}}
	old := r.bytes()
	data, err := Moved(old, parted)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(old, r.bytes()) {
		t.Error("the other log's record is changed")
	}
	load := func(data []byte, e EpochName) (record, error) {
		return loadRecord(e, map[string][]byte{recordFile: data}, 7)
	}
	vote := Signed{Kind: Vote, View: 3, Batch: ID{11}}
	if r, err := load(data, logs[1]); err != nil || !r.allows(vote) || r.Number != 7 {
		t.Errorf("in the log it went to it has %+v, %v", r, err)
	}
	if r, err := load(data, parted); err != nil || r.allows(vote) || r.allows(Signed{Kind: Skip, View: 9}) {
		t.Errorf("it signs in the epoch that both logs have: %+v, %v", r, err)
	}
	if _, err := load(old, logs[1]); err == nil {
		t.Error("the old log's record serves in the new one")
	}
	// Whoever is still in the epoch where the logs part, or never got there, keeps what it signed.
	for _, e := range []EpochName{parted, {swarm, 3, ID{3}}} {
		r.EpochName = e
		if data, err := Moved(r.bytes(), parted); err != nil || !bytes.Equal(data, r.bytes()) {
			t.Errorf("from epoch %d it has %s, %v", e.Number, data, err)
		}
	}
}

// Each may see the other as idle, so only the first may put the other out for that.
func TestOnlyTheFirstPutsTheOtherOutForIdling(t *testing.T) {
	for i, goes := range []bool{true, false} {
		d := newDuo(t, i)
		d.hear(Event{Entry: &anEntry})
		if d.answers(2 * toyDropFor); d.alone() != goes {
			t.Errorf("seat %d goes on alone: %v", i, !goes)
		}
		if goes && !d.core.finality.End.On.Idle {
			t.Error("its start doesn't say that the other did nothing")
		}
		if d.has(Joins) {
			t.Errorf("seat %d gives the epoch up to sign on with the other", i)
		}
		d = newDuo(t, i)
		if d.answers(2 * toyDropFor); d.alone() {
			t.Errorf("seat %d goes on alone though nothing waits", i)
		}
		d = newDuo(t, i)
		d.hear(Event{Entry: &anEntry})
		for range 2 * toyDropFor / time.Minute {
			d.answers(time.Minute)
			d.core.lone.worked = d.now // it signed something
		}
		if d.alone() {
			t.Errorf("seat %d goes on alone though the other works", i)
		}
	}
}

// Whoever has no seat follows the start of whoever had a vote first, if both went on alone, and says that there is another.
func TestWhomOthersFollow(t *testing.T) {
	for first := range 2 {
		d := newDuo(t, 0)
		c := d.s.config(d.seat)
		c.Me = "reader"
		if first == 1 { // the log goes by the names, and the seats by their order here
			c.Seats = slices.Clone(c.Seats)
			slices.Reverse(c.Seats)
		}
		r, _ := New(c)
		var m Message
		for i := range 2 {
			o := d.lone().On[0]
			o.Seats = r.among(r.base, []string{d.s.names[i]})
			m.On, m.Signed = append(m.On, o), append(m.Signed, d.by(i, Signed{Kind: Alone, Batch: o.ID()}))
		}
		want := r.final.log.First(d.s.names[:2])
		told := 0
		for _, e := range r.Handle(Event{From: "helper", Message: &m}) {
			if e.Apart != nil {
				told++
			}
		}
		if !r.Over() || r.finality.End.On.Seats[0].Person != want || told != 1 {
			t.Errorf("seats %v: it follows %v, not %s, and tells of %d other logs", c.Seats, r.Over(), want, told)
		}
	}
}

// Only an answer to its own question by someone without a seat is one.
func TestWhoAnswersALoneSeat(t *testing.T) {
	d := newDuo(t, 1)
	for d.wait(second); len(d.core.lone.nonces) == 0; d.wait(second) {
	}
	asked := d.core.lone.nonces[0]
	for _, x := range []struct {
		from  string
		nonce ID
	}{{d.s.names[d.other], asked}, {"", asked}, {"helper", ID{5}}} {
		if d.hear(Event{From: x.from, Message: &Message{Sought: &x.nonce}}); d.core.lone.told >= 0 {
			t.Errorf("%q answers %.4s, and that counts", x.from, x.nonce)
		}
	}
	if d.hear(Event{From: "helper", Message: &Message{Sought: &asked}}); d.core.lone.told < 0 {
		t.Error("an answer doesn't count")
	}
}

// Once one of two went on alone, the other signs nothing more in the epoch, and doesn't leave it as the log has it. Nor does
// whoever went say any more that it holds the epoch's end: others could begin the next epoch with that.
func TestNothingIsSignedBesideAStart(t *testing.T) {
	d := newDuo(t, 0)
	m := d.from(ID{7})
	d.hear(Event{From: "helper", Message: &m})
	signed := len(d.signed)
	d.hear(Event{Entry: &anEntry})
	if d.answers(5 * time.Minute); len(d.signed) != signed {
		t.Fatalf("it signs %+v", d.signed[signed:])
	}

	for _, went := range []bool{false, true} {
		for _, own := range []bool{false, true} {
			d := newDuo(t, 0)
			end := Batch{Header: Header{EpochName: d.s.cfg.Epoch, View: 1}}
			d.core.end = &Start{Epoch: d.s.cfg.Epoch, Batch: end}
			d.core.last = &node{id: end.Header.ID(), view: 1, log: d.core.base.log}
			if went && !own {
				s := d.from(ID{7})
				d.core.lone.starts[1] = s.Signed[0]
			}
			d.core.leave()
			if _, moves := d.core.rec.at(Moves, 0); moves == (went && !own) {
				t.Errorf("the other went on alone: %v, and it moves: %v", went, moves)
			}
			if !own {
				continue
			}
			if went {
				d.core.rec.add(Signed{Kind: Alone, Batch: ID{8}})
			}
			for _, m := range []Message{d.core.latest(), d.core.lones()} {
				if says := slices.ContainsFunc(m.Signed, func(s Signed) bool { return s.Kind == Moves }); says == went {
					t.Errorf("it went on alone: %v, and says that it moved: %v", went, says)
				}
			}
		}
	}
}

// A seat that stops between its start and going on does so when it is back.
func TestGoingOnAloneAfterAStop(t *testing.T) {
	d := newDuo(t, 1)
	for d.wait(second); !d.alone(); d.wait(second) {
		d.reply(true)
	}
	d.start()
	if d.hear(Event{}); !d.alone() || d.core.Over() {
		t.Fatal("it forgot its start, or goes on before someone has it")
	}
	if d.pass(time.Minute, true); !d.core.Over() {
		t.Fatal("it doesn't go on")
	}
}

// solo is a single seat without its record.
func newSolo(t *testing.T) *duo {
	s := newSim(t, 1, toyOptions{seats: 1})
	d := &duo{bench: &bench{T: t, s: s, seat: s.seats[0], pings: map[string]ID{}, clock: true}}
	d.kept().data = nil
	d.start()
	return d
}

// Until it has asked, a single seat doesn't join with its new key either, whose start would leave out what the others have of it.
func TestASingleSeatRenewsOnceItAsked(t *testing.T) {
	d := newSolo(t)
	key := d.seat.newKey(d.s.names[0])
	e := toyEntry{Author: d.s.names[0], N: 1, Seat: "key", Holds: key}.entry()
	d.hear(Event{Entry: &e})
	if d.pass(handOver, true); d.core.askedAround() || d.core.renewed() || d.has(Joins) {
		t.Fatal("it joins with the new key before it has asked around")
	}
	if d.pass(10*second, true); !d.core.askedAround() || !d.core.renewed() {
		t.Fatal("it asked, and doesn't join with the new key")
	}
}

// Its person may have to name the new key, once the machine's own key is gone too. With others that waits for the log.
func TestASingleSeatTakesAKeyThatItsPersonNames(t *testing.T) {
	d := newSolo(t)
	key := d.seat.newKey(d.s.names[0])
	e := toyEntry{Author: d.s.names[0], N: 1, Seat: "machine", Holds: key}.entry()
	d.hear(Event{Entry: &e})
	if d.pass(handOver+10*second, true); !d.core.renewed() {
		t.Error("it doesn't join with the new key")
	}
	f := newForgot(t, 2)
	e = toyEntry{Author: f.s.names[0], N: 1, Seat: "machine", Holds: f.key}.entry()
	f.pass(time.Minute, 1)
	f.hear(Event{Entry: &e})
	if f.hear(Event{}); f.core.renewed() {
		t.Error("one of two joins with a key that only the log can give it")
	}
}

// A single seat that lost its record asks everyone first, for a minute after the first answer, or for as long as a seat may
// be silent if nobody answers. It doesn't go on while it knows of a batch of its own that it lacks.
func TestASingleSeatAsksFirst(t *testing.T) {
	d := newSolo(t)
	d.wait(second)
	if !slices.ContainsFunc(d.sent, func(m Message) bool { return m.Seek != nil && m.Ask != nil && m.Ask.Nonce == *m.Seek }) {
		t.Error("it doesn't ask for what it signed")
	}
	if d.pass(handOver, true); d.core.askedAround() {
		t.Error("it doesn't wait after the first answer")
	}
	if d.pass(5*second, true); !d.core.askedAround() {
		t.Error("it still waits")
	}
	d = newSolo(t)
	if d.pass(toyDropFor-5*second, false); d.core.askedAround() {
		t.Error("nobody answers, and it goes on")
	}
	if d.pass(10*second, false); !d.core.askedAround() {
		t.Error("nobody answers, and it waits for ever")
	}
	d = newSolo(t)
	d.dark = true
	if d.pass(2*toyDropFor, false); d.core.askedAround() {
		t.Error("it goes on though it is cut off itself")
	}
	for _, k := range []Kind{Vote, Final} {
		d = newSolo(t)
		missing := 0
		x := d.by(0, Signed{Kind: k, View: 3, Batch: ID{9}})
		d.pass(3*toyDropFor, true, Message{Signed: []Signed{x}})
		if id, lacks := d.core.lacks(); !lacks || id != x.Batch || d.core.askedAround() {
			t.Errorf("it heard of a batch by its %s, and would go on without", k)
		}
		if missing = d.missing; missing != 1 {
			t.Errorf("it says %d times that a batch is missing", missing)
		}
	}
}
