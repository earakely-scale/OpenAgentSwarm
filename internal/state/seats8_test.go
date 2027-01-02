package state

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/agree"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// heldSeats are n seats of nobody in the swarm, for a test of something else: they stay, since the last ones can't go.
func heldSeats(n int) map[string]*Seat {
	out := map[string]*Seat{}
	for i := range n {
		k := fmt.Sprintf("none-%02d", i)
		out[k] = &Seat{Machine: k, Key: k, Number: 1, Seated: true, Signs: k}
	}
	return out
}

// until is an end round that no test reaches, for a statement about a seat.
const until = uint64(1) << 40

func testKey(name string) (ed25519.PrivateKey, string) {
	k := ed25519.NewKeyFromSeed(persontest.Seed(name))
	return k, proto.DIDKey(k.Public().(ed25519.PublicKey))
}

// seated is a swarm whose members hold its log, each of them a voter with a person key, and the first n with a seat.
type seated struct {
	held
	by   map[string]*actor // by place
	at   []string          // the places, in the members' order
	ends uint64            // the end round of what is signed
}

func seat(t *testing.T, members, n int) seated {
	v := defaultWorld(t).allocWorld(members)
	v.st.Policy.Voting = "all"
	w := seated{held: held{v}, by: map[string]*actor{}, ends: until}
	v.st.People = map[string]*Person{}
	first := map[string]*Seat{}
	for i, a := range append([]*actor{v.founder}, v.m...) {
		p := v.st.Members[a.id].Principal
		w.by[p], w.at = a, append(w.at, p)
		v.st.People[p] = &Person{Key: w.person(p).Key.String()}
		if i < n {
			_, m := testKey(p + "/machine-1")
			_, k := testKey(p + "/seat-1")
			first[p] = &Seat{Machine: m, Key: k, Number: 1, Seated: true, Signs: k}
		}
	}
	v.st.Rules, v.st.supports = 8, 8
	v.st.holdByMembers(first)
	return w
}

func (w seated) person(p string) persontest.Signer {
	return persontest.Ed25519(persontest.Seed(p + "/person"))
}

// entry is an entry about place p, signed by its person, or by its machine number m if that isn't 0. The seat key it
// names, if any, is number key, and for seat.machine the machine is number key too.
func (w seated) entry(kind, p string, m, key int) LoggedEntry {
	return w.say(w.founder, w.signed(kind, p, m, key))
}

// signed is the action of such an entry, which anyone may send and send again.
func (w seated) signed(kind, p string, m, key int) map[string]any {
	n := uint64(1)
	if c := w.st.Seats[p]; c != nil && m != 0 {
		n = c.Used + 1
	} else if c != nil {
		n = c.Number + 1
	}
	return w.action(kind, p, m, key, n)
}

// hold has the keys that an action names sign it, each in its field.
func (w seated) hold(a map[string]any, signers map[string]string, machine, key string) {
	p := a["place"].(string)
	for field, name := range signers {
		k, _ := testKey(name)
		a[field] = hex.EncodeToString(ed25519.Sign(k, SeatKeyStatement(w.st.SwarmID, a["oas"].(string), p, w.named(p),
			a["number"].(uint64), a["until"].(uint64), machine, key, testSeen)))
	}
}

func (w seated) named(p string) uint64 {
	if c := w.st.Seats[p]; c != nil {
		return c.Number
	}
	return 0
}

func (w seated) numbered(kind, p string, m, key int, n uint64) LoggedEntry {
	return w.say(w.founder, w.action(kind, p, m, key, n))
}

func (w seated) action(kind, p string, m, key int, n uint64) map[string]any {
	a := map[string]any{"oas": kind, "place": p, "number": n, "until": w.ends, "seen": testSeen}
	machine, text := "", ""
	if key != 0 {
		_, text = testKey(fmt.Sprintf("%s/seat-%d", p, key))
		a["key"] = text
	}
	if kind == seatMachine {
		_, machine = testKey(fmt.Sprintf("%s/machine-%d", p, key))
		a["machine"] = machine
	}
	if key != 0 {
		named, signers := machine, map[string]string{"key_sig": fmt.Sprintf("%s/seat-%d", p, key)}
		if kind == seatMachine {
			signers["machine_sig"] = fmt.Sprintf("%s/machine-%d", p, key)
		} else if c := w.st.Seats[p]; c != nil {
			named = c.Machine
		}
		w.hold(a, signers, named, text)
	}
	if m != 0 {
		k, _ := testKey(fmt.Sprintf("%s/machine-%d", p, m))
		a["sig"] = hex.EncodeToString(ed25519.Sign(k, SeatStatement(w.st.SwarmID, kind, p, w.named(p), n, w.ends, text, testSeen)))
	} else {
		a["person_sig"] = w.person(p).SignStatement(person.SeatStatement(kind, w.st.SwarmID, p, n, w.ends, machine, text, testSeen))
	}
	return a
}

// noted is a batch with a step to now, with notes.
func (w seated) noted(now uint64, n SeatNotes, es ...LoggedEntry) (BatchResult, error) {
	w.t.Helper()
	w.st.keyGone = n.KeyGone
	_, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Entries: es})
	mustOK(w.t, err)
	b := Batch{Roots: testRoots, Entries: es, Notes: n, Steps: signedRounds(w.st, now)}
	mustOK(w.t, w.st.UndoBatches(1))
	before := viewOf(w.st)
	res, err := w.st.ApplyBatch(w.st.Entries, b)
	if err != nil {
		if d := before.diff(viewOf(w.st)); d != "" {
			w.t.Fatalf("after a refused batch %s", d)
		}
	}
	return res, err
}

func (w seated) ok(now uint64, n SeatNotes, es ...LoggedEntry) BatchResult {
	w.t.Helper()
	res, err := w.noted(now, n, es...)
	mustOK(w.t, err)
	for i, o := range res.Entries {
		if o.Refused != nil {
			w.t.Fatalf("entry %d has no effect: %v", i, o.Refused)
		}
	}
	return res
}

// bad wants the batch refused with an error that holds text.
func (w seated) bad(text string, now uint64, n SeatNotes, es ...LoggedEntry) {
	w.t.Helper()
	if _, err := w.noted(now, n, es...); err == nil || !strings.Contains(err.Error(), text) {
		w.t.Fatalf("the batch gives %v, not an error with %q", err, text)
	}
}

// none wants the entry logged with no effect, for a reason that holds text.
func (w seated) none(text string, e LoggedEntry) {
	w.t.Helper()
	res, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{e}})
	mustOK(w.t, err)
	if r := res.Entries[0].Refused; r == nil || !strings.Contains(r.Error(), text) {
		w.t.Fatalf("the entry gives %v, not a reason with %q", r, text)
	}
}

// holders wants these places to hold the seats, by the members' order.
func (w seated) holders(want ...int) {
	w.t.Helper()
	var ps, got []string
	for _, i := range want {
		ps = append(ps, w.at[i])
	}
	slices.Sort(ps)
	for _, h := range w.st.SeatHolders() {
		got = append(got, h.Place)
	}
	if !slices.Equal(got, ps) {
		w.t.Fatalf("the seats are %v, not %v", got, ps)
	}
}

func (w seated) epoch(want uint64) {
	w.t.Helper()
	if w.st.Epoch.Number != want {
		w.t.Fatalf("epoch %d, not %d", w.st.Epoch.Number, want)
	}
}

func (w seated) places(is ...int) []string {
	var out []string
	for _, i := range is {
		out = append(out, w.at[i])
	}
	slices.Sort(out)
	return out
}

// twice is a proof that place p's seat key number key signed both of these in one view: two kinds, or "batch" and "empty"
// for what a leader signs.
func (w seated) twice(p string, key int, x, y agree.Kind) map[string]any {
	k, _ := testKey(fmt.Sprintf("%s/seat-%d", p, key))
	e := agree.EpochName{Swarm: w.st.SwarmID, Number: 3, Start: agree.ID{1}}
	proof := agree.Twice{Epoch: e}
	for i, kind := range []agree.Kind{x, y} {
		if kind == "batch" || kind == "empty" {
			h := agree.Header{V: 1, EpochName: e, View: 5, Body: agree.ID{byte(i)}}
			if kind == "batch" {
				h.Head = agree.Head{Round: 9, Size: 7, Root: agree.ID{2}, State: agree.ID{3}}
			}
			proof.Led = append(proof.Led, agree.Led{Header: h, Sig: ed25519.Sign(k, h.Statement())})
			continue
		}
		s := agree.Signed{Kind: kind, Seat: p, View: 5}
		if kind != agree.Skip {
			s.Batch = agree.ID{byte(7 + i)}
		}
		s.Sig = ed25519.Sign(k, s.Statement(e))
		proof.Signed = append(proof.Signed, s)
	}
	return map[string]any{"oas": seatTwice, "place": p, "proof": proof}
}

func (w seated) in(rounds uint64) uint64 { return w.st.Round + rounds }

// A seat.leave or seat.cancel that had no effect can't be sent again once it would have one. One out of time never has
// one, so it leaves its number to the next.
func TestSeatEntriesCountOnce(t *testing.T) {
	w := seat(t, 3, 1)
	w.ok(w.in(5), SeatNotes{})
	for _, c := range []struct {
		kind string
		by   int // 0 the person, 1 the machine
	}{{seatLeave, 0}, {seatLeave, 1}, {seatCancel, 0}} {
		e := w.signed(c.kind, w.at[0], c.by, 0)
		w.none("nobody to sign", w.say(w.founder, e))
		if err := w.applyAgain(e); err == nil || !strings.Contains(err.Error(), "the next of") {
			t.Fatalf("a %s without effect sent again: %v", c.kind, err)
		}
	}
	// It is undone with its batch.
	was, founder := w.st.Root(), *w.founder
	w.none("nobody to sign", w.entry(seatLeave, w.at[0], 1, 0))
	mustOK(t, w.st.UndoBatches(1))
	if w.st.Root() != was {
		t.Fatal("the number stays used after the undo")
	}
	*w.founder = founder

	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[1], 0, 1))
	early := w.signed(seatLeave, w.at[1], 1, 0)
	w.none("holds no seat", w.say(w.founder, early))
	w.ok(w.in(5), SeatNotes{Back: w.places(1)})
	if w.applyAgain(early) == nil {
		t.Fatal("a seat.leave from before the seat takes it away")
	}
	w.ok(w.in(5), SeatNotes{})
	w.holders(0, 1)

	soon := w
	soon.ends = w.in(50)
	late := soon.signed(seatLeave, w.at[1], 1, 0)
	w.ok(w.in(50), SeatNotes{})
	w.none("had an effect until", w.say(w.founder, late))
	w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[1], 1, 0))
	w.holders(0)

	// It counts only in the log that its person knew.
	n := w.st.Seats[w.at[1]].Number + 1
	for _, seen := range []string{Head(1, [32]byte{2}), Head(1<<30, [32]byte{1})} {
		w.none("its author knew", w.say(w.founder, map[string]any{"oas": seatCancel, "place": w.at[1], "number": n, "until": until,
			"seen": seen, "person_sig": w.person(w.at[1]).SignStatement(
				person.SeatStatement(seatCancel, w.st.SwarmID, w.at[1], n, until, "", "", seen))}))
	}
	// Every signature of a seat entry covers it.
	for _, c := range []struct {
		kind, sig string
		key       int
	}{
		{seatCancel, "person_sig", 0}, {seatLeave, "sig", 0}, {seatMachine, "person_sig", 2},
		{seatKey, "sig", 2},
	} {
		m := 0
		if c.sig == "sig" {
			m = 1
		}
		e := w.signed(c.kind, w.at[1], m, c.key)
		e["seen"] = Head(2, [32]byte{1})
		w.none(c.sig, w.say(w.founder, e))
	}
	// And so does that of a key that the entry names.
	e := w.signed(seatKey, w.at[1], 1, 2)
	mine := Head(2, [32]byte{1})
	e["seen"] = mine
	machine, _ := testKey(w.at[1] + "/machine-1")
	e["sig"] = hex.EncodeToString(ed25519.Sign(machine, SeatStatement(w.st.SwarmID, seatKey, w.at[1], w.named(w.at[1]),
		e["number"].(uint64), e["until"].(uint64), e["key"].(string), mine)))
	w.none("key_sig", w.say(w.founder, e))

	w.none("holds no seat", w.entry(seatLeave, w.at[2], 0, 0)) // without a place yet
	if w.st.Seats[w.at[2]] != nil {
		t.Fatal("a seat.leave makes a place")
	}
}

// Someone with a vote and a person key gets a seat once their machine is named and answers, and loses it when it is
// silent, when they leave, and with the vote.
func TestSeatsComeAndGo(t *testing.T) {
	w := seat(t, 5, 3)
	w.holders(0, 1, 2)
	w.bad("has no machine", w.in(5), SeatNotes{Back: w.places(3)})
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[3], 0, 1))
	w.holders(0, 1, 2)
	w.epoch(2) // the first step gives the day, and with it a new order of leaders
	if !w.ok(w.in(5), SeatNotes{Back: w.places(3)}).Ended {
		t.Fatal("a new seat doesn't end the epoch")
	}
	w.holders(0, 1, 2, 3)
	w.epoch(3)
	w.bad("has a seat", w.in(5), SeatNotes{Back: w.places(3)})
	w.ok(w.in(5), SeatNotes{Silent: w.places(1, 3)})
	w.holders(0, 2)
	w.bad("holds no seat", w.in(5), SeatNotes{Silent: w.places(1)})
	w.ok(w.in(5), SeatNotes{Back: w.places(1)})
	w.holders(0, 1, 2)
	w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[1], 1, 0))
	w.holders(0, 2)
	m := w.st.Members[w.by[w.at[2]].id]
	w.st.touchMember(m)
	m.Removed = true
	w.ok(w.in(5), SeatNotes{})
	w.holders(0)
	w.bad("may have none", w.in(5), SeatNotes{Back: w.places(2)})
	if w.ok(w.in(5), SeatNotes{}).Ended {
		t.Fatal("an epoch ended with nothing changed")
	}
	if !w.ok(nextDay(w.st.Round)+3, SeatNotes{}).Ended {
		t.Fatal("the daily boundary didn't end the epoch")
	}
	if !w.st.maySit()(w.at[3]) {
		t.Fatal("someone with a vote, a key and a machine may have no seat")
	}
	if w.st.People[w.at[3]].Key = ""; w.st.maySit()(w.at[3]) {
		t.Fatal("a seat without a person key")
	}
}

// Notes need a step, in one order, and say nothing that can't be.
func TestSeatNotes(t *testing.T) {
	w := seat(t, 4, 4)
	if _, err := w.st.ApplyBatch(w.st.Entries, Batch{Notes: SeatNotes{Silent: w.places(1)}}); err == nil {
		t.Fatal("a batch without a step put a seat out")
	}
	two := w.places(1, 2)
	w.bad("out of order", w.in(3), SeatNotes{Silent: []string{two[1], two[0]}})
	w.bad("out of order", w.in(3), SeatNotes{Silent: []string{two[0], two[0]}})
	w.bad("named twice", w.in(3), SeatNotes{Silent: two, Idle: two[:1]})
	w.bad("don't seat it", w.in(3), SeatNotes{Ready: two[:1]})
	w.bad("no fewer than 1", w.in(3), SeatNotes{Silent: w.places(0, 1, 2, 3)})
}

// Someone idle comes back only once they sign that they are ready, and the second time in a day not before the next.
func TestSeatsIdle(t *testing.T) {
	w := seat(t, 4, 4)
	w.ok(2*DayRounds+5, SeatNotes{})
	one := w.places(1)
	w.ok(w.in(5), SeatNotes{Idle: one})
	w.holders(0, 2, 3)
	w.bad("hasn't signed", w.in(5), SeatNotes{Back: one})
	if c := w.st.Seats[one[0]]; c.ReadyDue != w.st.Entries {
		t.Fatalf("it has to sign a log of %d entries or more, and the batch that put it out ends at %d", c.ReadyDue, w.st.Entries)
	}
	w.ok(w.in(5), SeatNotes{Back: one, Ready: one})
	w.ok(w.in(5), SeatNotes{Silent: one})
	w.ok(w.in(5), SeatNotes{Back: one}) // silent, not idle, so an answer is enough
	w.ok(w.in(5), SeatNotes{Idle: one})
	w.bad("may have none", w.in(5), SeatNotes{Back: one, Ready: one})
	w.bad("may have none", 3*DayRounds-1, SeatNotes{Back: one, Ready: one})
	w.ok(3*DayRounds, SeatNotes{Back: one, Ready: one})
	w.holders(0, 1, 2, 3)
}

// The third seat.leave in a day keeps the person out until the next, and the last seat can't be given up.
func TestSeatsLeave(t *testing.T) {
	w := seat(t, 3, 2)
	w.ok(2*DayRounds+5, SeatNotes{})
	one := w.places(1)
	for i := range 3 {
		w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[1], i%2, 0)) // by the person or the machine
		w.holders(0)
		w.none("holds no seat", w.entry(seatLeave, w.at[1], 1, 0))
		if i < 2 {
			w.ok(w.in(5), SeatNotes{Back: one})
		}
	}
	w.bad("may have none", w.in(5), SeatNotes{Back: one})
	w.none("nobody to sign", w.entry(seatLeave, w.at[0], 1, 0))
	if err := w.applyAgain(w.signed(seatCancel, w.at[0], 0, 0)); !errors.Is(err, ErrLastSeat) {
		t.Fatalf("the last seat's cancel: %v", err)
	}
	w.none("nobody to sign", w.entry(seatCancel, w.at[0], 0, 0))
	w.ok(3*DayRounds, SeatNotes{Back: one})
	// Of two that leave in one batch the second stays.
	res, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{
		w.entry(seatLeave, w.at[0], 1, 0), w.entry(seatLeave, w.at[1], 1, 0)}})
	mustOK(t, err)
	if res.Entries[0].Refused != nil || res.Entries[1].Refused == nil {
		t.Fatalf("two that leave together: %+v", res.Entries)
	}
	w.holders(1)
}

// Who gave a seat up by a seat.leave, and by nothing else, still signs how the epoch ends. The place says so until it has a
// seat again.
func TestWhoLeftByThemselves(t *testing.T) {
	for what, c := range map[string]struct {
		run  func(w seated)
		went bool
	}{
		"leaves":               {func(w seated) { w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[1], 1, 0)) }, true},
		"leaves by the person": {func(w seated) { w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[1], 0, 0)) }, true},
		"cancels the key":      {func(w seated) { w.ok(w.in(5), SeatNotes{}, w.entry(seatCancel, w.at[1], 0, 0)) }, false},
		"leaves and cancels the key": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[1], 1, 0), w.entry(seatCancel, w.at[1], 0, 0))
		}, false},
		"signs twice": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.say(w.founder, w.twice(w.at[1], 1, agree.Vote, agree.Vote)))
		}, false},
		"leaves and signs twice": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[1], 1, 0),
				w.say(w.founder, w.twice(w.at[1], 1, agree.Vote, agree.Vote)))
		}, false},
		"is silent":            {func(w seated) { w.ok(w.in(5), SeatNotes{Silent: w.places(1)}) }, false},
		"leaves and is silent": {func(w seated) { w.ok(w.in(5), SeatNotes{Silent: w.places(1)}, w.entry(seatLeave, w.at[1], 1, 0)) }, false},
		"leaves and is idle":   {func(w seated) { w.ok(w.in(5), SeatNotes{Idle: w.places(1)}, w.entry(seatLeave, w.at[1], 1, 0)) }, false},
		"leaves and comes back": {func(w seated) {
			w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[1], 1, 0))
			w.ok(w.in(5), SeatNotes{Back: w.places(1)})
		}, false},
	} {
		t.Run(what, func(t *testing.T) {
			w := seat(t, 4, 4)
			w.ok(w.in(5), SeatNotes{})
			c.run(w)
			for _, p := range w.st.Spots() {
				if want := c.went && p.Place == w.at[1]; p.Went != want || w.st.Seats[p.Place].Went != want {
					t.Errorf("%s went by itself: %v", p.Place, p.Went)
				}
			}
		})
	}
}

// A machine replaces a key only while enough seats find that one silent, each statement counts once, and the second new
// key in a week puts the person out for the rest of it, whoever named it.
func TestSeatKeys(t *testing.T) {
	w := seat(t, 4, 4)
	w.ok(2*DayRounds+5, SeatNotes{})
	p, one := w.at[1], w.places(1)
	w.none("answers, or not enough", w.entry(seatKey, p, 1, 2))
	w.none("not by the place's machine", w.entry(seatKey, p, 2, 2))
	w.none("the next of", w.numbered(seatMachine, p, 0, 2, 3))
	start := w.in(5)
	epoch := w.st.Epoch.Number
	res := w.ok(start, SeatNotes{KeyGone: one}, w.entry(seatKey, p, 1, 2))
	_, want := testKey(p + "/seat-2")
	if c := w.st.Seats[p]; !res.Ended || c.Signs != want || w.st.Epoch.Number != epoch+1 {
		t.Fatalf("after a new key the place is %+v", c)
	}
	w.none("the next of", w.numbered(seatKey, p, 1, 3, 1))
	w.ok(w.in(50), SeatNotes{}, w.entry(seatMachine, p, 0, 3))
	w.holders(0, 2, 3)
	w.bad("may have none", w.in(5), SeatNotes{Back: one})
	first := w.st.Seats[p].Renewed[0]
	w.bad("may have none", first+WeekRounds-1, SeatNotes{Back: one})
	w.ok(first+WeekRounds, SeatNotes{Back: one})
	w.holders(0, 1, 2, 3)
	if c := w.st.Seats[p]; c.Lost || c.Signs != c.Key {
		t.Fatalf("back after its week, the place is %+v", c)
	}
	w.ok(w.in(5), SeatNotes{}, w.entry(seatCancel, p, 0, 0))
	w.holders(0, 2, 3)
	w.none("has no machine", w.entry(seatKey, p, 3, 4))
	w.bad("may have none", w.in(5), SeatNotes{Back: one})
	w.ok(w.in(WeekRounds), SeatNotes{}, w.entry(seatMachine, p, 0, 5))
	w.ok(w.in(5), SeatNotes{Back: one})
	w.holders(0, 1, 2, 3)
}

// No key is anyone else's, or of two kinds.
func TestSeatKeysAreNobodyElses(t *testing.T) {
	w := seat(t, 4, 2)
	p := w.at[3]
	try := func(text string, machine, key ed25519.PrivateKey) {
		t.Helper()
		did := func(k ed25519.PrivateKey) string { return proto.DIDKey(k.Public().(ed25519.PublicKey)) }
		st := person.SeatStatement(seatMachine, w.st.SwarmID, p, 1, until, did(machine), did(key), testSeen)
		held := SeatKeyStatement(w.st.SwarmID, seatMachine, p, 0, 1, until, did(machine), did(key), testSeen)
		w.none(text, w.say(w.founder, map[string]any{"oas": seatMachine, "place": p, "number": 1, "until": until, "seen": testSeen,
			"machine": did(machine),
			"key":     did(key), "person_sig": w.person(p).SignStatement(st), "key_sig": hex.EncodeToString(ed25519.Sign(key, held)),
			"machine_sig": hex.EncodeToString(ed25519.Sign(machine, held))}))
	}
	a, _ := testKey("a")
	b, _ := testKey("b")
	theirs, _ := testKey(w.at[0] + "/machine-1")
	signs, _ := testKey(w.at[0] + "/seat-1")
	try("none that the place has", a, a)
	try("member's key", w.m[0].key, b)
	try("member's key", a, w.m[0].key)
	try(w.at[0]+"'s", a, theirs)
	try(w.at[0]+"'s", signs, b)
	try("person key", a, ed25519.NewKeyFromSeed(persontest.Seed(w.at[0]+"/person")))

	// Nor is one named that didn't sign for this place and number: a key seen in someone else's entry doesn't count.
	full := w.signed(seatMachine, p, 0, 2)
	for field, text := range map[string]string{"key_sig": "key_sig", "machine_sig": "machine_sig"} {
		for _, sig := range []any{"x", w.signed(seatMachine, w.at[2], 0, 2)[field], full["person_sig"]} {
			x := maps.Clone(full)
			x[field] = sig
			w.none(text, w.say(w.founder, x))
		}
	}
	x := maps.Clone(full)
	x["key_sig"], x["machine_sig"] = full["machine_sig"], full["key_sig"]
	w.none("key_sig", w.say(w.founder, x))
	w.ok(w.in(5), SeatNotes{}, w.say(w.founder, full))
}

// Above 67 seats two changes of the seats are ten minutes apart and need a step; a new key isn't held to that, and a
// cancelled one stops counting at once.
func TestManySeats(t *testing.T) {
	w := seat(t, 72, 70)
	var all []int
	for i := range 70 {
		all = append(all, i)
	}
	start := w.st.Epoch.Changed
	w.bad("rounds apart", w.in(seatChangeGap-1), SeatNotes{Silent: w.places(5)})
	leave := w.entry(seatLeave, w.at[6], 1, 0)
	w.ok(w.in(3), SeatNotes{}, leave)
	w.holders(all...)
	w.ok(w.in(3), SeatNotes{}, w.entry(seatMachine, w.at[7], 0, 2))
	w.epoch(3)
	if w.st.Epoch.Changed != start {
		t.Fatal("a new key counts as a change of who holds the seats")
	}
	res := w.batch(0, w.entry(seatCancel, w.at[8], 0, 0)) // no step
	if c := w.st.Seats[w.at[8]]; !res.Ended || !c.Seated || c.Signs != "" {
		t.Fatalf("after its key was cancelled the place is %+v", c)
	}
	w.holders(all...)
	w.ok(w.st.Epoch.Changed+seatChangeGap, SeatNotes{Silent: w.places(5)})
	w.holders(slices.DeleteFunc(slices.Clone(all), func(i int) bool { return i == 5 || i == 6 || i == 8 })...)
	if got := w.st.DropAfter(); got != 1017 {
		t.Fatalf("drop.after with 67 seats is %d rounds", got)
	}
}

// Once it has had seats_min, the swarm goes on with no fewer: who leaves waits for someone else to come.
func TestSeatsMin(t *testing.T) {
	w := seat(t, 4, 3)
	c := DefaultSeatSettings()
	c.SeatsMin = 3
	w.st.Seating = &c
	w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[1], 1, 0), w.entry(seatMachine, w.at[3], 0, 1))
	w.holders(0, 1, 2)
	w.bad("no fewer than 3", w.in(5), SeatNotes{Silent: w.places(2)})
	w.ok(w.in(5), SeatNotes{Back: w.places(3)})
	w.holders(0, 2, 3)
}

// What a place's record counts: a first key isn't a new one, a leave counts once and on its day, a new key for a week.
func TestSeatCounts(t *testing.T) {
	w := seat(t, 4, 3)
	w.ok(2*DayRounds+5, SeatNotes{})
	p, one := w.at[1], w.places(1)
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[3], 0, 1))
	if c := w.st.Seats[w.at[3]]; len(c.Renewed) != 0 {
		t.Fatalf("a first key counts as a new one: %+v", c)
	}
	n := w.st.Seats[p].Used
	res, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{
		w.numbered(seatLeave, p, 1, 0, n+1), w.numbered(seatLeave, p, 1, 0, n+2)}})
	mustOK(t, err)
	if c := w.st.Seats[p]; res.Entries[1].Refused == nil || c.Left.Times != 1 {
		t.Fatalf("one leave counts twice: %+v", c)
	}
	w.ok(w.in(5), SeatNotes{Back: one})
	for range 2 { // three in three days
		w.ok(w.in(DayRounds), SeatNotes{})
		w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, p, 1, 0))
		w.ok(w.in(5), SeatNotes{Back: one})
	}
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, p, 0, 2))
	w.ok(w.in(WeekRounds), SeatNotes{})
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, p, 0, 3))
	w.holders(0, 1, 2)
	if c := w.st.Seats[p]; len(c.Renewed) != 1 || c.Lost {
		t.Fatalf("a key of more than a week ago still counts: %+v", c)
	}
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, p, 0, 4))
	if !w.st.Seats[p].Lost {
		t.Fatal("two new keys in a week don't put the person out")
	}
	w.ok(w.in(WeekRounds), SeatNotes{})
	if w.st.Seats[p].Lost {
		t.Fatal("the week is over and the key still counts as lost")
	}
}

// Whoever has the machine's key can't keep the person from naming another machine, and what it signed ends with that.
func TestThePersonOverrulesTheMachine(t *testing.T) {
	w := seat(t, 4, 4)
	p, one := w.at[1], w.places(1)
	cancel := w.signed(seatCancel, p, 0, 0)
	w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, p, 1, 0))
	w.ok(w.in(5), SeatNotes{Back: one})
	late := w.signed(seatKey, p, 1, 7)
	w.ok(w.in(5), SeatNotes{}, w.say(w.founder, cancel))
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, p, 0, 2))

	// The same machine, named again with another key: what it signed before doesn't count, whatever its number.
	_, m := testKey(p + "/machine-2")
	_, k := testKey(p + "/seat-9")
	early := w.signed(seatKey, p, 2, 8)
	n := w.st.Seats[p].Number + 1
	w.ok(w.in(WeekRounds+5), SeatNotes{})
	same := map[string]any{"oas": seatMachine, "place": p, "number": n, "until": until, "seen": testSeen, "machine": m, "key": k,
		"person_sig": w.person(p).SignStatement(person.SeatStatement(seatMachine, w.st.SwarmID, p, n, until, m, k, testSeen))}
	w.hold(same, map[string]string{"machine_sig": p + "/machine-2", "key_sig": p + "/seat-9"}, m, k)
	w.ok(w.in(5), SeatNotes{}, w.say(w.founder, same))
	for _, a := range []map[string]any{late, early} {
		res, err := w.noted(w.in(5), SeatNotes{KeyGone: one}, w.say(w.founder, a))
		mustOK(t, err)
		if res.Entries[0].Refused == nil || w.st.Seats[p].Key != k {
			t.Fatal("what a machine signed before its person named one counts after it")
		}
	}

	// A key that whoever has the machine's put there first is the person's to name all the same.
	w.ok(w.in(WeekRounds+5), SeatNotes{})
	w.ok(w.in(5), SeatNotes{KeyGone: one}, w.entry(seatKey, p, 2, 3))
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, p, 0, 3))
	if c := w.st.Seats[p]; c.Lost || len(c.Renewed) != 1 {
		t.Fatalf("naming the key that is there counts as a new one: %+v", c)
	}
}

// A new key that came too early costs nothing: the same statement counts once the notes are there.
func TestAnEarlySeatKeyCountsLater(t *testing.T) {
	w := seat(t, 4, 4)
	p := w.at[1]
	e := w.signed(seatKey, p, 1, 2)
	w.none("answers, or not enough", w.say(w.founder, e))
	w.ok(w.in(5), SeatNotes{KeyGone: w.places(1)}, w.say(w.founder, e))
	if _, k := testKey(p + "/seat-2"); w.st.Seats[p].Signs != k {
		t.Fatal("the statement didn't count the second time")
	}
}

// What is signed about a place ends at the round it names, which nobody else can move.
func TestSeatStatementsEnd(t *testing.T) {
	w := seat(t, 4, 4)
	p, end := w.at[1], w.in(10)
	w.ends = end
	late := []map[string]any{w.signed(seatKey, p, 1, 2), w.signed(seatLeave, p, 1, 0), w.signed(seatLeave, p, 0, 0),
		w.signed(seatCancel, p, 0, 0), w.signed(seatMachine, p, 0, 2)}
	try := func(a map[string]any) error {
		was := *w.founder
		defer func() { *w.founder = was }()
		res, err := w.noted(w.in(1), SeatNotes{KeyGone: w.places(1)}, w.say(w.founder, a))
		mustOK(t, err)
		mustOK(t, w.st.UndoBatches(1))
		return res.Entries[0].Refused
	}
	w.ok(end-1, SeatNotes{})
	for _, a := range late {
		if err := try(a); err != nil {
			t.Fatalf("a round before its end, %s: %v", a["oas"], err)
		}
		longer := maps.Clone(a)
		longer["until"] = end + 1
		if err := try(longer); err == nil {
			t.Fatalf("%s has an end that nobody signed", a["oas"])
		}
	}
	w.ok(end, SeatNotes{})
	for _, a := range late {
		if err := try(a); err == nil || !strings.Contains(err.Error(), "had an effect until") {
			t.Fatalf("at its end, %s: %v", a["oas"], err)
		}
	}
}

// A cancelled key and the second new one in a week stop counting at once at seats_min too, and the seat stays empty. The
// last key that signs can only be replaced, as often as its person wants.
func TestSeatsMinKeepsNoKey(t *testing.T) {
	w := seat(t, 3, 3)
	c := DefaultSeatSettings()
	c.SeatsMin = 3
	w.st.Seating = &c
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[2], 0, 2))
	for i, e := range []map[string]any{w.signed(seatCancel, w.at[1], 0, 0), w.signed(seatMachine, w.at[2], 0, 3)} {
		if !w.ok(w.in(5), SeatNotes{}, w.say(w.founder, e)).Ended {
			t.Fatal("an emptied seat doesn't end the epoch")
		}
		w.holders(0, 1, 2)
		if c := w.st.Seats[w.at[i+1]]; c.Signs != "" {
			t.Fatalf("its key still signs: %+v", c)
		}
	}
	w.none("nobody to sign", w.entry(seatCancel, w.at[0], 0, 0))

	w = seat(t, 2, 1)
	for k := 2; k < 6; k++ {
		if !w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[0], 0, k)).Ended {
			t.Fatal("a new key doesn't end the epoch")
		}
		w.holders(0)
		if _, want := testKey(fmt.Sprintf("%s/seat-%d", w.at[0], k)); w.st.Seats[w.at[0]].Signs != want {
			t.Fatalf("the only seat signs with %+v", w.st.Seats[w.at[0]])
		}
	}
}

// A seat entry carries one signature, and names nothing that it doesn't set.
func TestSeatEntriesSayNoMore(t *testing.T) {
	w := seat(t, 3, 3)
	p := w.at[1]
	_, key := testKey("other")
	n := w.st.Seats[p].Number + 1
	by := func(kind, machine, key string) string {
		return w.person(p).SignStatement(person.SeatStatement(kind, w.st.SwarmID, p, n, until, machine, key, testSeen))
	}
	k, _ := testKey(p + "/machine-1")
	sig := hex.EncodeToString(ed25519.Sign(k, SeatStatement(w.st.SwarmID, seatLeave, p, n-1, n, until, "", testSeen)))
	for _, x := range []struct {
		text string
		a    map[string]any
	}{
		{"no others", map[string]any{"oas": seatLeave, "key_sig": sig, "person_sig": by(seatLeave, "", "")}},
		{"no others", map[string]any{"oas": seatCancel, "machine_sig": sig, "person_sig": by(seatCancel, "", "")}},
		{"no others", map[string]any{"oas": seatLeave, "sig": sig, "person_sig": by(seatLeave, "", "")}},
		{"no others", map[string]any{"oas": seatCancel, "sig": sig, "person_sig": by(seatCancel, "", "")}},
		{"names no machine or key", map[string]any{"oas": seatLeave, "key": key, "person_sig": by(seatLeave, "", key)}},
		{"names no machine or key", map[string]any{"oas": seatCancel, "machine": key, "person_sig": by(seatCancel, key, "")}},
	} {
		x.a["place"], x.a["number"], x.a["until"], x.a["seen"] = p, n, until, testSeen
		w.none(x.text, w.say(w.founder, x.a))
	}
	w.ok(w.in(5), SeatNotes{}, w.entry(seatCancel, p, 0, 0))
	w.none("has no seat key", w.entry(seatCancel, p, 0, 0))

	// The key a place signs with until the batch ends is still its own.
	q := w.at[2]
	old := w.st.Seats[w.at[0]].Signs
	_, machine := testKey("machine")
	take := map[string]any{"oas": seatMachine, "place": q, "number": uint64(2), "until": until, "seen": testSeen,
		"machine": machine, "key": old,
		"person_sig": w.person(q).SignStatement(person.SeatStatement(seatMachine, w.st.SwarmID, q, 2, until, machine, old, testSeen))}
	w.hold(take, map[string]string{"machine_sig": "machine", "key_sig": w.at[0] + "/seat-1"}, machine, old)
	res, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{w.entry(seatMachine, w.at[0], 0, 2),
		w.say(w.founder, take)}})
	mustOK(t, err)
	if res.Entries[0].Refused != nil || res.Entries[1].Refused == nil {
		t.Fatalf("a place took the key another signs with: %+v", res.Entries)
	}
}

// Who signed two things that no honest seat does loses the key with the batch that holds the proof, without a step, and the
// seat for a week. The empty batch of a leader beside a real one counts like any two.
func TestSeatsThatSignTwice(t *testing.T) {
	for _, c := range [][2]agree.Kind{{agree.Vote, agree.Vote}, {agree.Final, agree.Final}, {agree.Final, agree.Skip}, {"batch", "empty"},
		{"batch", "batch"}} {
		w := seat(t, 3, 3)
		w.ok(w.in(5), SeatNotes{})
		p, round := w.at[1], w.st.Round
		w.none("another swarm", w.say(w.founder, func() map[string]any {
			a := w.twice(p, 1, c[0], c[1])
			x := a["proof"].(agree.Twice)
			x.Epoch.Swarm = "oas1other"
			a["proof"] = x
			return a
		}()))
		w.none("the key didn't sign both", w.say(w.founder, w.twice(p, 2, c[0], c[1])))
		a := w.twice(p, 1, c[0], c[1])
		n := w.st.Epoch.Number
		res, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{w.say(w.founder, a)}})
		mustOK(t, err)
		if res.Entries[0].Refused != nil || !res.Ended || w.st.Epoch.Number != n+1 {
			t.Fatalf("%v: %+v, epoch %d", c, res, w.st.Epoch.Number)
		}
		w.holders(0, 2)
		if s := w.st.Seats[p]; s.Key != "" || s.Signs != "" || s.Machine == "" || s.Out != round+WeekRounds {
			t.Fatalf("%v: its place is %+v", c, s)
		}
		w.none("has no seat key", w.say(w.founder, a))
		// Its machine may name a new key, which nobody has to find silent first, and waits out the week.
		w.ok(w.in(5), SeatNotes{}, w.entry(seatKey, p, 1, 2))
		w.bad("may have none now", w.in(5), SeatNotes{Back: []string{p}})
		w.none("the key didn't sign both", w.say(w.founder, a))
		w.ok(round+WeekRounds, SeatNotes{})
		w.ok(w.in(5), SeatNotes{Back: []string{p}})
		w.holders(0, 1, 2)
	}
}

func TestTheLastSeatThatSignsTwice(t *testing.T) {
	w := seat(t, 3, 1)
	w.ok(w.in(5), SeatNotes{})
	a := w.twice(w.at[0], 1, agree.Vote, agree.Vote)
	w.none("nobody to sign", w.say(w.founder, a))
	w.holders(0)
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[1], 0, 1))
	w.none("nobody to sign", w.say(w.founder, a))
	w.ok(w.in(5), SeatNotes{Back: w.places(1)})
	if err := w.applyAgain(a); err != nil {
		t.Fatalf("once another seat signs it still does nothing: %v", err)
	}
	w.holders(1)
}

// With fewer seats than the swarm has to have, who signed twice keeps the place, and nothing signs for it.
func TestSeatsMinAndSigningTwice(t *testing.T) {
	w := seat(t, 3, 3)
	set := DefaultSeatSettings()
	set.SeatsMin = 3
	w.st.Seating = &set
	w.ok(w.in(5), SeatNotes{}, w.say(w.founder, w.twice(w.at[1], 1, agree.Final, agree.Skip)))
	w.holders(0, 1, 2)
	if c := w.st.Seats[w.at[1]]; c.Signs != "" {
		t.Fatalf("its key still signs: %+v", c)
	}
}

// Until the week is over no other key of such a seat signs, where the seat itself has to wait for others: below seats.min, and
// above 67 seats.
func TestNoNewKeyAfterSigningTwice(t *testing.T) {
	for _, n := range []int{3, 70} {
		w := seat(t, n, n)
		if set := DefaultSeatSettings(); n == 3 {
			set.SeatsMin = 3
			w.st.Seating = &set
		} else {
			w.ok(w.in(300), SeatNotes{Silent: w.places(5)})
		}
		p := w.at[1]
		w.ok(w.in(5), SeatNotes{}, w.say(w.founder, w.twice(p, 1, agree.Final, agree.Skip)))
		w.ok(w.in(5), SeatNotes{}, w.entry(seatKey, p, 1, 2))
		c := *w.st.Seats[p]
		if !c.Seated || c.Key == "" || c.Signs != "" {
			t.Fatalf("of %d seats, one that signed twice has a new key and %+v", n, c)
		}
		if n == 3 {
			if w.ok(c.Out, SeatNotes{}); w.st.Seats[p].Signs != c.Key {
				t.Fatalf("its week is over, and it has %+v", *w.st.Seats[p])
			}
		}
	}
}

// A return that is due is in the next batch with a step, if the person may have a seat then.
func TestReturnsAreDue(t *testing.T) {
	w := seat(t, 5, 5)
	w.ok(w.in(5), SeatNotes{Idle: w.places(1)})
	w.ok(w.in(5), SeatNotes{Silent: w.places(2)})
	try := func(due SeatNotes, n SeatNotes, es ...LoggedEntry) error {
		t.Helper()
		_, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Entries: es, Due: due, Notes: n, Steps: signedRounds(w.st, w.in(5))})
		if err == nil {
			mustOK(t, w.st.UndoBatches(1))
		}
		return err
	}
	due := SeatNotes{Back: w.places(1, 2)}
	if err := try(due, SeatNotes{}); err == nil || !strings.Contains(err.Error(), "which was due") {
		t.Fatalf("a batch leaves out who is back: %v", err)
	}
	mustOK(t, try(due, SeatNotes{Back: w.places(2)})) // the other hasn't signed that it is ready
	due.Ready = w.places(1)
	if try(due, SeatNotes{Back: w.places(2)}) == nil {
		t.Fatal("a batch leaves out who is back and ready")
	}
	mustOK(t, try(due, SeatNotes{Back: w.places(1, 2), Ready: w.places(1)}))
	mustOK(t, try(SeatNotes{Back: w.places(0, 1, 3)}, SeatNotes{}))
	mustOK(t, try(due, SeatNotes{Back: w.places(1), Ready: w.places(1)}, w.entry(seatCancel, w.at[2], 0, 0)))
	*w.founder = actor{id: w.founder.id, key: w.founder.key, n: w.st.Members[w.founder.id].N, last: w.st.Members[w.founder.id].Last}
	_, err := w.st.ApplyBatch(w.st.Entries, Batch{Due: due})
	mustOK(t, err) // it has no step
}

// A leader's draft leaves out what it may not say, and what is left is a batch that everyone takes.
func TestDraftNotes(t *testing.T) {
	w := seat(t, 6, 4)
	w.ok(w.in(5), SeatNotes{Idle: w.places(3)}, w.entry(seatMachine, w.at[4], 0, 1))
	draft := func(n SeatNotes) SeatNotes {
		t.Helper()
		b := Batch{Notes: n, Draft: true, Steps: signedRounds(w.st, w.in(5))}
		res, err := w.st.ApplyBatch(w.st.Entries, b)
		mustOK(t, err)
		after := w.st.Root()
		mustOK(t, w.st.UndoBatches(1))
		b.Draft, b.Notes = false, res.Notes
		again, err := w.st.ApplyBatch(w.st.Entries, b)
		mustOK(t, err)
		if w.st.Root() != after || !reflect.DeepEqual(res, again) {
			t.Fatal("the batch does something else than its draft")
		}
		mustOK(t, w.st.UndoBatches(1))
		return res.Notes
	}
	all := w.places(0, 1, 2, 3, 4)
	got := draft(SeatNotes{Silent: w.places(1, 4), Idle: w.places(1, 2), KeyGone: append(w.places(3), "zz"), Back: all, Ready: w.places(0, 4)})
	if want := (SeatNotes{Silent: w.places(1), Idle: w.places(2), KeyGone: w.places(3), Back: w.places(4), Ready: w.places(4)}); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, not %+v", got, want)
	}
	set := DefaultSeatSettings()
	set.SeatsMin = 3
	w.st.Seating = &set
	if got := draft(SeatNotes{Silent: w.places(1)}); got.Silent != nil {
		t.Fatal("it puts out more than the swarm can miss")
	}
	if got := draft(SeatNotes{Silent: w.places(1), Back: w.places(4)}); got.Silent == nil || got.Back == nil {
		t.Fatalf("one comes as another goes: %+v", got)
	}
	res, err := w.st.ApplyBatch(w.st.Entries, Batch{Notes: SeatNotes{Silent: w.places(1)}, Draft: true})
	if mustOK(t, err); !reflect.DeepEqual(res.Notes, SeatNotes{}) {
		t.Fatalf("without a step: %+v", res.Notes)
	}
}

// The founder is first, then whoever has had a vote from an earlier round, then who joined first.
func TestVotedFirst(t *testing.T) {
	w := seat(t, 4, 4)
	member := func(i int) *Member {
		for _, m := range w.st.Members {
			if m.Principal == w.at[i] {
				return m
			}
		}
		t.Fatalf("nobody at place %d", i)
		return nil
	}
	among := w.at
	first := func(want int) {
		t.Helper()
		if got := w.st.VotedFirst(among); got != w.at[want] {
			t.Fatalf("%s is first, want place %d", got, want)
		}
	}
	vote := func(i int, since uint64, joined int64) {
		m := member(i)
		w.st.Policy.Voting = "earned"
		m.Roles, m.Voter, m.VoterSince, m.JoinedAt = nil, true, since, joined
	}
	w.st.Founder = ""
	vote(0, 40, 1)
	vote(1, 30, 9)
	vote(2, 30, 7)
	vote(3, 50, 2)
	first(2)
	vote(2, 30, 10)
	first(1)
	member(1).Left = true
	first(2)
	among = w.places(0, 1, 3)
	first(0)
	among = w.places(1)
	first(1)
	among = w.at
	w.st.Founder = member(3).ID
	first(3)
}

func TestMayBeAlone(t *testing.T) {
	c := DefaultSeatSettings()
	c.SeatsMin = 2
	for had, want := range map[int]bool{1: true, 2: false} {
		w := seat(t, 3, had)
		if !w.st.MayBeAlone() {
			t.Fatal("one seat may not be enough though nobody asked for more")
		}
		w.st.Seating = &c
		if got := w.st.MayBeAlone(); got != want {
			t.Fatalf("after %d seats at most: %v", had, got)
		}
	}
}

// Those who go on without the rest begin an epoch of their own.
func TestGoOn(t *testing.T) {
	w := seat(t, 5, 5)
	w.ok(w.in(5), SeatNotes{})
	w.ok(w.in(5), SeatNotes{Silent: w.places(4)})
	was := w.st.Root()
	for _, bad := range [][]string{nil, w.places(0, 1, 4), {"nobody"}} {
		if w.st.GoOn(bad, nil, nil, 0, nil) == nil || w.st.Root() != was {
			t.Fatalf("%v go on", bad)
		}
	}
	e := *w.st.Epoch
	mustOK(t, w.st.GoOn(w.places(0, 1, 2), nil, nil, 0, nil))
	w.holders(0, 1, 2)
	if got := *w.st.Epoch; got.Number != e.Number+1 || got.Changed != w.st.Round || got.Most != e.Most {
		t.Fatalf("epoch %+v after %+v", got, e)
	}
	w.ok(w.in(5), SeatNotes{Back: w.places(3, 4)})
	w.holders(0, 1, 2, 3, 4)
}

// A swarm that set itself a least number of seats pauses rather than go on with fewer.
func TestGoOnWithEnough(t *testing.T) {
	w := seat(t, 4, 4)
	set := DefaultSeatSettings()
	set.SeatsMin = 4
	w.st.Seating = &set
	w.ok(w.in(5), SeatNotes{})
	w.bad("no fewer than 4", w.in(5), SeatNotes{Silent: w.places(3)})
	if w.st.GoOn(w.places(0, 1, 2), nil, nil, w.st.Entries, testRoots) == nil {
		t.Fatal("three go on")
	}
	if n := w.st.CountNotes(SeatNotes{Silent: w.places(3)}, w.in(5)); len(n.Silent) > 0 {
		t.Error("notes count that would leave three")
	}
	res, err := w.st.ApplyBatch(w.st.Entries, Batch{Notes: SeatNotes{Silent: w.places(3)}, Draft: true, Steps: signedRounds(w.st, w.in(5))})
	if mustOK(t, err); len(res.Notes.Silent) > 0 {
		t.Error("a draft leaves three")
	}
	w.st.UndoBatches(1)
	set.SeatsMin = 3
	mustOK(t, w.st.GoOn(w.places(0, 1, 2), nil, nil, w.st.Entries, testRoots))
}

// A swarm that has fewer seats than it set itself still replaces one of them.
func TestReplacesOneOfTooFew(t *testing.T) {
	w := seat(t, 3, 2)
	w.ok(w.in(5), SeatNotes{}, w.entry(seatMachine, w.at[2], 0, 1))
	set := DefaultSeatSettings()
	set.SeatsMin = 3
	w.st.Seating = &set
	e := *w.st.Epoch
	e.Most = 3
	w.st.Epoch = &e
	w.ok(w.in(5), SeatNotes{Silent: w.places(1), Back: w.places(2)})
	w.holders(0, 2)
}

// Everyone may go on together with new keys for those who lost theirs, as if a batch had logged the entries.
func TestGoOnWithNewKeys(t *testing.T) {
	act := func(w seated, a map[string]any) proto.Action {
		e := w.say(w.founder, a)
		out, ok := e.Message.Action()
		if !ok {
			t.Fatal("no action")
		}
		return out
	}
	key := func(w seated, i, n int) proto.Action { return act(w, w.signed(seatKey, w.at[i], 1, n)) }

	w := seat(t, 4, 4)
	w.ok(w.in(5), SeatNotes{})
	was := w.st.Root()
	other := w.signed(seatKey, w.at[1], 1, 2)
	other["place"] = w.at[2]
	for name, bad := range map[string][]proto.Action{
		"another machine's":  {act(w, w.signed(seatKey, w.at[1], 2, 2))},
		"another place":      {act(w, other)},
		"a used number":      {act(w, w.action(seatKey, w.at[1], 1, 2, 2))},
		"the key it has":     {key(w, 1, 1)},
		"one place twice":    {key(w, 1, 2), key(w, 1, 3)},
		"someone who leaves": {act(w, w.signed(seatLeave, w.at[1], 1, 0))},
	} {
		if w.st.GoOn(w.places(0, 1, 2, 3), bad, nil, w.st.Entries, testRoots) == nil || w.st.Root() != was || w.st.keyGone != nil {
			t.Fatalf("%s: they go on", name)
		}
		if _, _, err := w.st.NewKey(bad[len(bad)-1], w.st.Entries, testRoots); (err == nil) != (name == "one place twice") {
			t.Fatalf("%s: a new key gives %v", name, err)
		}
	}
	p, k, err := w.st.NewKey(key(w, 1, 2), w.st.Entries, testRoots)
	if _, want := testKey(w.at[1] + "/seat-2"); err != nil || p != w.at[1] || k != want || w.st.Root() != was || w.st.keyGone != nil {
		t.Fatalf("the new key is %s of %s: %v", k, p, err)
	}

	mustOK(t, w.st.GoOn(w.places(0, 1, 2, 3), []proto.Action{key(w, 1, 2), key(w, 2, 2), key(w, 3, 2)}, nil, w.st.Entries, testRoots))
	w.holders(0, 1, 2, 3)
	if w.st.keyGone != nil || w.st.together {
		t.Fatal("what comes after is read as if everyone went on")
	}
	for i, h := range w.at[1:4] {
		c := w.st.Seats[h]
		if _, want := testKey(h + "/seat-2"); c.Key != want || c.Signs != want || c.Used != 1 || len(c.Renewed) != 1 {
			t.Fatalf("seat %d is %+v", i, *c)
		}
	}

	// A second loss within the week takes the seat, though everyone goes on.
	w.ok(w.in(5), SeatNotes{})
	mustOK(t, w.st.GoOn(w.places(0, 1, 2, 3), []proto.Action{key(w, 1, 3), key(w, 0, 2)}, nil, w.st.Entries, testRoots))
	w.holders(0, 2, 3)
	if c := w.st.Seats[w.at[1]]; c.Signs != "" || c.Out <= w.st.Round {
		t.Fatalf("after a second loss the seat is %+v", *c)
	}

	// The last of them stays, and from then on only its person replaces its key, as often as need be: the machine's second
	// one in a week does nothing.
	two := seat(t, 2, 2)
	for n := range 2 {
		two.ok(two.in(5), SeatNotes{})
		if err := two.st.GoOn(two.places(0, 1), []proto.Action{act(two, two.signed(seatMachine, two.at[0], 0, 2))}, nil, two.st.Entries, testRoots); err == nil {
			t.Fatal("a person names a machine in a start, though another seat could log it")
		}
		mustOK(t, two.st.GoOn(nil, []proto.Action{key(two, 0, n+2), key(two, 1, n+2)}, nil, two.st.Entries, testRoots))
		if got := len(two.st.SeatHolders()); got != 2-n {
			t.Fatalf("after loss %d there are %d seats", n+1, got)
		}
	}
	last := slices.Index(two.at, two.st.SeatHolders()[0].Place)
	if _, _, err := two.st.NewKey(key(two, last, 4), two.st.Entries, testRoots); !errors.Is(err, ErrLastSeat) {
		t.Fatalf("the machine replaces the last key again: %v", err)
	}
	for n := range 3 {
		e := act(two, two.signed(seatMachine, two.at[last], 0, n+4))
		_, k, err := two.st.NewKey(e, two.st.Entries, testRoots)
		mustOK(t, err)
		mustOK(t, two.st.GoOn(nil, []proto.Action{e}, nil, two.st.Entries, testRoots))
		if c := two.st.Seats[two.at[last]]; !c.Seated || c.Signs != k {
			t.Fatalf("with the person's key %d the last seat is %+v", n+1, *c)
		}
	}

	// Without the place's seat there is nothing to go on with.
	if _, _, err := w.st.NewKey(key(w, 1, 4), w.st.Entries, testRoots); err == nil {
		t.Fatal("a place without a seat gets a new key")
	}
}

// Above 67 seats nobody leaves in a batch without a step, however long ago the seats last changed.
func TestManySeatsNeedAStep(t *testing.T) {
	w := seat(t, 70, 68)
	w.ok(w.in(seatChangeGap+5), SeatNotes{})
	w.batch(0, w.entry(seatLeave, w.at[6], 1, 0))
	if len(w.st.SeatHolders()) != 68 {
		t.Fatal("a seat left in a batch without a step")
	}
	w.ok(w.in(1), SeatNotes{})
	if len(w.st.SeatHolders()) != 67 {
		t.Fatal("a seat didn't leave with the next step")
	}
}

// seats_min holds once the swarm has had as many, even if it has fewer now, and not before.
func TestSeatsMinOnceHad(t *testing.T) {
	c := DefaultSeatSettings()
	c.SeatsMin = 3
	w := seat(t, 4, 2)
	w.st.Seating = &c
	w.ok(w.in(5), SeatNotes{Silent: w.places(1)})
	w.holders(0)

	w = seat(t, 4, 4)
	w.ok(w.in(5), SeatNotes{Silent: w.places(2, 3)})
	w.st.Seating = &c
	w.bad("no fewer than 3", w.in(5), SeatNotes{Silent: w.places(1)})
}

func TestSeatSettings(t *testing.T) {
	d := DefaultSeatSettings()
	mustOK(t, d.Check())
	for i, change := range []func(*SeatSettings){
		func(c *SeatSettings) { c.DropAfter = 299 }, func(c *SeatSettings) { c.AwayAfter = 39 },
		func(c *SeatSettings) { c.AwayAfter = 301 }, func(c *SeatSettings) { c.RestartAfter = 1199 },
		func(c *SeatSettings) { c.SeatsMin = 0 }, func(c *SeatSettings) { c.KeyLosses = 1 },
	} {
		c := d
		if change(&c); c.Check() == nil {
			t.Errorf("settings %d under the floor pass", i)
		}
	}
	// The design's table, in minutes, rounded.
	for n, want := range map[int]uint64{1: 15, 21: 15, 22: 16, 31: 22, 40: 29, 52: 40, 61: 51, 537: 51, 700: 65, 1000: 90} {
		s := New()
		s.Seats = heldSeats(n)
		if got := (s.DropAfter() + 10) / 20; got < want-1 || got > want+1 {
			t.Errorf("with %d seats drop.after is %d minutes, not %d", n, got, want)
		}
	}
}

// On random batches of seat entries and notes, an undo gives back the state, a replay gives the same one, the seats stay
// sound, and no statement counts twice.
func TestSeatsOnRandomLogs(t *testing.T) {
	for seed := range uint64(envInt("OAS_PROPERTY_LOGSG", 40)) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			seatsOn(t, rand.New(rand.NewPCG(seed, 8)), seed)
		})
	}
}

func seatsOn(t *testing.T, r *rand.Rand, seed uint64) {
	members := []int{3, 6, 12, 75}[seed%4]
	n := 1 + r.IntN(members)
	if members > manySeats {
		n = manySeats + r.IntN(5)
	}
	w := seat(t, members, n)
	w.st.tickMap, w.st.tickMaps = nil, nil // the host's, which a copy doesn't have
	twin := w.st.Clone()
	next, at := map[string]int{}, map[string]int{} // the number of each place's newest key, and of its machine
	for _, p := range w.at {
		at[p] = 1
	}
	var sent []LoggedEntry
	refused, did := 0, map[string]int{}
	for range 60 {
		var es []LoggedEntry
		var lost []string
		pick := func() string { return w.at[r.IntN(len(w.at))] }
		for range r.IntN(4) {
			p, kind := pick(), []string{seatMachine, seatMachine, seatKey, seatKey, seatKey, seatLeave, seatLeave,
				seatCancel, seatTwice}[r.IntN(9)]
			if kind == seatTwice {
				es = append(es, w.say(w.founder, w.twice(p, 1+r.IntN(next[p]+1), agree.Vote, agree.Vote)))
				continue
			}
			key, machine := 0, 0
			if kind == seatMachine || kind == seatKey {
				next[p]++
				key = next[p] + 1
			}
			if kind == seatKey || kind == seatLeave && r.IntN(2) == 0 {
				machine = at[p]
				if r.IntN(5) == 0 {
					machine = 1 + r.IntN(next[p]+1)
				}
			}
			if kind == seatKey && r.IntN(4) > 0 {
				lost = append(lost, p)
			}
			es = append(es, w.entry(kind, p, machine, key))
		}
		var notes SeatNotes
		now := uint64(0)
		if r.IntN(3) > 0 {
			now = w.in(1 + r.Uint64N([]uint64{20, 400, DayRounds, WeekRounds}[r.IntN(4)]))
			for _, l := range []*[]string{&notes.Silent, &notes.Idle, &notes.KeyGone, &notes.Back} {
				for range r.IntN(3) {
					*l = append(*l, pick())
				}
				slices.Sort(*l)
				*l = slices.Compact(*l)
			}
			notes.KeyGone = append(notes.KeyGone, lost...)
			slices.Sort(notes.KeyGone)
			notes.KeyGone = slices.Compact(notes.KeyGone)
			if r.IntN(2) == 0 {
				notes.Ready = notes.Back
			}
			if r.IntN(4) > 0 { // mostly notes that can count
				notes.Silent = slices.DeleteFunc(notes.Silent, func(p string) bool {
					c := w.st.Seats[p]
					return c == nil || !c.Seated || slices.Contains(notes.Idle, p)
				})
				notes.Idle = slices.DeleteFunc(notes.Idle, func(p string) bool { return w.st.Seats[p] == nil || !w.st.Seats[p].Seated })
				notes.KeyGone = slices.DeleteFunc(notes.KeyGone, func(p string) bool { return w.st.Seats[p] == nil })
				may := w.st.maySit()
				for _, p := range w.at {
					if r.IntN(3) == 0 {
						notes.Back = append(notes.Back, p)
					}
				}
				slices.Sort(notes.Back)
				notes.Back = slices.Compact(notes.Back)
				notes.Back = slices.DeleteFunc(notes.Back, func(p string) bool { return !may(p) || w.st.Seats[p].Seated })
				notes.Ready = notes.Back
			}
		}
		b := Batch{Roots: testRoots, Entries: es, Notes: notes}
		if now > 0 {
			b.Steps = signedRounds(w.st, now)
		}
		before, was := viewOf(w.st), maps.Clone(w.st.Seats)
		epoch := *w.st.Epoch
		res, err := w.st.ApplyBatch(w.st.Entries, b)
		if err != nil {
			refused++
			if d := before.diff(viewOf(w.st)); d != "" {
				t.Fatalf("after a refused batch (%v) %s", err, d)
			}
			w.founder.n -= uint64(len(es)) // none of them was logged
			w.founder.last = w.st.Members[w.founder.id].Last
			continue
		}
		mustOK(t, w.st.UndoBatches(1))
		if d := before.diff(viewOf(w.st)); d != "" {
			t.Fatalf("after an undo %s", d)
		}
		again, err := w.st.ApplyBatch(w.st.Entries, b)
		if err != nil || !reflect.DeepEqual(res, again) {
			t.Fatalf("applied again it does something else: %v", err)
		}
		if _, err := twin.ApplyBatch(twin.Entries, b); err != nil {
			t.Fatalf("a replay refuses it: %v", err)
		}
		if d := viewOf(twin).diff(viewOf(w.st)); d != "" {
			t.Fatalf("in a replay %s", d)
		}
		mustOK(t, w.st.SettleBatches(1))
		mustOK(t, twin.SettleBatches(1))
		for i, o := range res.Entries {
			if o.Refused == nil {
				did[kindOf(genEntry{id: es[i].ID, m: es[i].Message})]++
				sent = append(sent, es[i])
				act, _ := es[i].Message.Action()
				var e seatEntry
				mustOK(t, act.Decode(&e))
				if act.Kind == seatMachine {
					for k := 1; k <= next[e.Place]+1; k++ {
						if _, m := testKey(fmt.Sprintf("%s/machine-%d", e.Place, k)); m == e.Machine {
							at[e.Place] = k
						}
					}
				}
			}
		}
		checkSeats(t, w.st, was, epoch, res.Ended, now > 0)
	}
	t.Logf("%d members, %d seats at first, %d at last: %v, %d batches refused, epoch %d", members, n,
		len(w.st.SeatHolders()), did, refused, w.st.Epoch.Number)
	for _, e := range sent { // the same statement, sent again by someone else
		act, _ := e.Message.Action()
		var again map[string]any
		mustOK(t, act.Decode(&again))
		if err := w.applyAgain(again); err == nil {
			t.Fatalf("%v counts twice", again)
		}
	}
}

func (w seated) applyAgain(action map[string]any) error {
	res, err := w.st.ApplyBatch(w.st.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{w.say(w.m[0], action)}})
	mustOK(w.t, err)
	return res.Entries[0].Refused
}

// checkSeats checks what always holds after a batch.
func checkSeats(t *testing.T, s *State, was map[string]*Seat, epoch SeatEpoch, ended, stepped bool) {
	t.Helper()
	signing, changed, rekeyed, before := 0, false, false, 0
	keys := map[string]bool{}
	for p, c := range s.Seats {
		o := Seat{}
		if was[p] != nil {
			o = *was[p]
		}
		if o.Seated {
			before++
		}
		changed = changed || o.Seated != c.Seated
		rekeyed = rekeyed || o.Signs != c.Signs
		if c.Signs != "" {
			signing++
			if !c.Seated || c.Signs != c.Key || c.Lost {
				t.Fatalf("%s signs with a key that doesn't count: %+v", p, c)
			}
		}
		for _, k := range []string{c.Machine, c.Key} {
			if k != "" && keys[k] {
				t.Fatalf("two places have the key %s", k)
			}
			keys[k] = true
		}
		if c.Number < o.Number || c.Used < o.Used {
			t.Fatalf("%s went back from number %d to %d", p, o.Number, c.Number)
		}
		if c.Seated && !o.Seated && s.Round < c.Out {
			t.Fatalf("%s is out until %d and got a seat at %d", p, c.Out, s.Round)
		}
	}
	if signing == 0 {
		t.Fatal("nobody signs")
	}
	if (changed || rekeyed) && !ended || ended != (s.Epoch.Number == epoch.Number+1) {
		t.Fatalf("the seats changed (%t, %t) and the epoch ended: %t", changed, rekeyed, ended)
	}
	if changed && before > manySeats && (!stepped || s.Round < epoch.Changed+seatChangeGap) {
		t.Fatalf("%d seats changed at %d, after %d", before, s.Round, epoch.Changed)
	}
}

// Whoever holds votes back can decide late whether a batch that changes the seats or a key stays. So its step sets no draw,
// and the next one does. Periods begin all the same, and the end of a day changes nothing about it.
func TestABatchThatChangesSeatsSetsNoDraw(t *testing.T) {
	w := seat(t, 4, 4)
	w.ok(2*DayRounds+5, SeatNotes{})
	s := w.st
	s.Tasks["t-review"] = &Task{ID: "t-review", Status: "submitted", Submission: &Submitted{}, Draw: &Draw{Candidates: []string{w.m[0].id}}}
	s.Tasks["t-claim"] = &Task{ID: "t-claim", Status: "open", Window: &ClaimWindow{Close: s.ClosedRound}}
	s.Tasks["t-audit"] = &Task{ID: "t-audit", Status: "accepted", Submission: &Submitted{}, Audit: &TaskAudit{}}
	s.Tasks["t-window"] = &Task{ID: "t-window", Status: "open", Window: &ClaimWindow{}}
	s.Proposals["p-panel"] = &Proposal{ID: "p-panel", Status: "open", Rule: ruleLazy, MinRound: until, MaxRound: until, Votes: map[string]string{},
		Electorate: []string{w.founder.id, w.m[0].id, w.m[1].id, w.m[2].id}, Panel: &CasePanel{Seats: 1, Candidates: []string{w.m[0].id}}}
	draws := func() (n int) {
		if len(s.Tasks["t-review"].Draw.Rounds) > 0 {
			n++
		}
		if s.Tasks["t-claim"].Window.Draw != 0 {
			n++
		}
		if s.Tasks["t-audit"].Audit.Round != 0 {
			n++
		}
		if s.Proposals["p-panel"].Panel.Round != 0 {
			n++
		}
		return n
	}
	for _, c := range []struct {
		what  string
		notes SeatNotes
		es    []LoggedEntry
	}{
		{"a new key", SeatNotes{KeyGone: w.places(1)}, []LoggedEntry{w.entry(seatKey, w.at[1], 1, 2)}},
		{"a key that the person names", SeatNotes{}, []LoggedEntry{w.entry(seatMachine, w.at[2], 0, 2)}},
		{"someone who leaves", SeatNotes{}, []LoggedEntry{w.entry(seatLeave, w.at[3], 1, 0)}},
		{"someone who comes back", SeatNotes{Back: w.places(3)}, nil},
		{"someone silent", SeatNotes{Silent: w.places(3)}, nil},
	} {
		res := w.ok(w.in(5), c.notes, c.es...)
		if !res.Ended || draws() != 0 || len(res.Stepped.Scheduled)+len(res.Stepped.Audits)+len(res.Stepped.Panels) > 0 {
			t.Fatalf("%s: it sets %d draws, and its effects are %+v", c.what, draws(), res.Stepped)
		}
		if s.Tasks["t-window"].Window.Close == 0 {
			t.Fatalf("%s: a claim window doesn't begin", c.what)
		}
		if due, ok := s.StepDue(); !ok || due > s.Round {
			t.Fatalf("%s: no step is due at once", c.what)
		}
	}
	if res := w.ok(3*DayRounds, SeatNotes{}); !res.Ended || draws() != 4 || len(res.Stepped.Scheduled) != 1 {
		t.Fatalf("the next batch, at the end of a day, sets %d draws: %+v", draws(), res.Stepped)
	}
}

// The last stage of a review has no draw: it opens to everyone when its time begins, so a change of the seats doesn't hold
// it up.
func TestALastStageBeginsWithAChangeOfSeats(t *testing.T) {
	w := seat(t, 4, 4)
	w.ok(w.in(5), SeatNotes{})
	w.st.Tasks["t-last"] = &Task{ID: "t-last", Status: "submitted", Submission: &Submitted{}, Draw: &Draw{Stage: 2, Candidates: []string{w.m[0].id}}}
	res := w.ok(w.in(5), SeatNotes{}, w.entry(seatLeave, w.at[3], 1, 0))
	if d := w.st.Tasks["t-last"].Draw; !res.Ended || d == nil || d.OpenRound == 0 {
		t.Fatalf("the seats change: %v, and the last stage is %+v", res.Ended, d)
	}
}
