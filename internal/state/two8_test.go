package state

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/agree"
)

// alone is a swarm of two whose log names directories, in which the founder's seat may go on alone.
type alone struct {
	seated
	keys map[string]string // of directories, by name
}

func newAlone(t *testing.T) alone {
	a := alone{seat(t, 3, 2), map[string]string{}}
	a.st.Founding = &Founding{Directories: a.directories("one.example", "two.example")}
	a.ok(a.in(5), SeatNotes{})
	a.ok(a.in(5), SeatNotes{})
	return a
}

func (a alone) directories(names ...string) (out []Directory) {
	for _, name := range names {
		skey, vkey, err := note.GenerateKey(nil, name)
		mustOK(a.t, err)
		a.keys[name] = skey
		out = append(out, Directory{Name: name, VKey: vkey, Operator: "someone"})
	}
	return out
}

func startID(n int) string { return fmt.Sprintf("%064x", n) }

// goes has member i's seat go on alone, and returns the round in its start.
func (a alone) goes(i, start int) uint64 {
	a.t.Helper()
	round := a.in(3)
	mustOK(a.t, a.st.GoOn(a.places(i), nil, &Went{From: a.st.Epoch.Number, ID: startID(start), After: startID(60), By: a.at[i], Round: round}, a.st.Entries, testRoots))
	return round
}

func (a alone) noteBy(name, text string) string {
	signer, err := note.NewSigner(a.keys[name])
	mustOK(a.t, err)
	out, err := note.Sign(&note.Note{Text: text}, signer)
	mustOK(a.t, err)
	return string(out)
}

func (a alone) receipt(name string, start int, round uint64) string {
	return a.noteBy(name, SeenText(name, a.st.SwarmID, "start", startID(start), round))
}

func (a alone) brings(receipt string) LoggedEntry {
	return a.say(a.m[1], map[string]any{"oas": logSeen, "receipt": receipt, "others": []string{startID(99)}})
}

// A start can't be undone any more from the first step a day after a directory saw it, and that step is due then.
func TestAStartSettles(t *testing.T) {
	a := newAlone(t)
	epoch := a.st.Epoch.Number + 1
	round := a.goes(0, 7)
	if s := a.st.Starts; len(s) != 1 || s[0].Epoch != epoch || s[0].ID != startID(7) || s[0].Round != round || a.st.Settled(epoch) {
		t.Fatalf("the log says %+v of the start", s)
	}
	a.ok(a.in(5), SeatNotes{})
	good := a.receipt("one.example", 7, round+40)
	a.directories("one.example")
	for why, receipt := range map[string]string{
		"has this receipt":        a.receipt("one.example", 7, round+40), // by another key of that name
		"this receipt from":       a.receipt("two.example", 8, round+40),
		"older than the start":    a.receipt("two.example", 7, round-1),
		"no start that can still": a.noteBy("two.example", SeenText("two.example", "oas1x", "start", startID(7), round+40)),
	} {
		a.none(why, a.brings(receipt))
	}
	if a.st.Starts[0].Seen != 0 {
		t.Fatal("a bad receipt counts")
	}
	later := a.receipt("two.example", 7, round+60)
	a.ok(a.in(5), SeatNotes{}, a.brings(later))
	a.ok(a.in(5), SeatNotes{}, a.brings(good)) // the earliest counts
	a.none("a receipt from round", a.brings(later))
	at := round + 40 + DayRounds
	if got := a.st.Starts[0].Seen; got != round+40 {
		t.Fatalf("seen at %d, not %d", got, round+40)
	}
	for a.st.Round < at-1 {
		due, ok := a.st.StepDue()
		if !ok || due > at {
			t.Fatalf("at round %d the next step is due at %d, %v: after the start settles at %d", a.st.Round, due, ok, at)
		}
		a.ok(min(due, at-1), SeatNotes{})
	}
	if a.st.Settled(epoch) {
		t.Fatal("it settles early")
	}
	if due, _ := a.st.StepDue(); due != at {
		t.Fatalf("the step is due at %d, not %d", due, at)
	}
	a.ok(at, SeatNotes{})
	if !a.st.Settled(epoch) || a.st.Settled(epoch+2) || a.st.Starts != nil {
		t.Fatalf("it doesn't settle: %+v, up to %d", a.st.Starts, a.st.SettledTo)
	}
	a.none("no start that can still", a.brings(good))
	if due, ok := a.st.StepDue(); ok && due <= a.st.Round {
		t.Fatal("a step stays due")
	}
}

// Where the receipt is more than a day old by the time the log has it, the step is due at once. What settles covers the starts
// before it.
func TestAReceiptThatComesLate(t *testing.T) {
	a := newAlone(t)
	first := a.st.Epoch.Number + 1
	a.goes(0, 1)
	a.ok(a.in(5), SeatNotes{})
	a.ok(a.in(5), SeatNotes{Back: a.places(1)})
	second := a.st.Epoch.Number + 1
	round := a.goes(0, 2)
	a.run(DayRounds + 100)
	a.ok(a.in(5), SeatNotes{Back: a.places(1)})
	third := a.st.Epoch.Number + 1
	a.goes(1, 3)
	_, err := a.st.ApplyBatch(a.st.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{a.brings(a.receipt("one.example", 2, round+1))}})
	mustOK(t, err)
	if due, ok := a.st.StepDue(); !ok || due != a.st.Round || a.st.Settled(first) {
		t.Fatalf("the step is due at %d, %v, and the clock is at %d", due, ok, a.st.Round)
	}
	a.ok(a.in(1), SeatNotes{})
	if !a.st.Settled(first) || !a.st.Settled(second) || a.st.Settled(third) || len(a.st.Starts) != 1 {
		t.Fatalf("settled up to %d with %+v left", a.st.SettledTo, a.st.Starts)
	}
}

// Only so many starts may come one after the other that no directory saw. None is forgotten: after that a seat waits until
// the log has a receipt for one.
func TestStartsThatNobodySees(t *testing.T) {
	a := newAlone(t)
	var rounds []uint64
	goes := func(n int) {
		rounds = append(rounds, a.goes(n%2, n))
		a.ok(a.in(5), SeatNotes{})
		a.ok(a.in(5), SeatNotes{Back: a.places(1 - n%2)})
	}
	waits := func() {
		t.Helper()
		was := a.st.Root()
		if err := a.st.GoOn(a.places(0), nil, &Went{From: a.st.Epoch.Number, ID: startID(99), By: a.at[0], Round: a.in(3)}, a.st.Entries, testRoots); err == nil || a.st.MayBeAlone() || a.st.Root() != was {
			t.Fatalf("with starts %+v a seat goes on alone: %v", a.st.Starts, err)
		}
	}
	for n := range unseenStarts {
		goes(n)
	}
	waits()
	a.ok(a.in(5), SeatNotes{}, a.brings(a.receipt("one.example", 1, rounds[1]))) // covers two of them
	goes(unseenStarts)
	goes(unseenStarts + 1)
	waits()
	if len(a.st.Starts) != unseenStarts+2 || len(a.st.Alone) != unseenStarts+2 {
		t.Fatalf("it keeps %+v, %+v", a.st.Starts, a.st.Alone)
	}
	// Those who go on without the rest otherwise aren't held to that.
	mustOK(t, a.st.GoOn(a.places(0), nil, nil, a.st.Entries, testRoots))
}

// Whoever lost the seat to a start for doing none of its work comes back like anyone found idle; one who was silent needs
// only to answer.
func TestIdleAsTheOtherGoesOnAlone(t *testing.T) {
	a := newAlone(t)
	a.run(2*DayRounds - a.st.Round)
	a.ok(a.in(5), SeatNotes{})
	one := a.places(1)
	leaves := func(start int, idle bool) {
		t.Helper()
		mustOK(t, a.st.GoOn(a.places(0), nil, &Went{From: a.st.Epoch.Number, ID: startID(start), By: a.at[0], Round: a.in(3), Idle: idle}, a.st.Entries, testRoots))
		a.holders(0)
	}
	leaves(1, true)
	if c := a.st.Seats[one[0]]; c.ReadyDue != a.st.Entries {
		t.Fatalf("it has to sign a log of %d entries, and the log has %d", c.ReadyDue, a.st.Entries)
	}
	a.bad("hasn't signed", a.in(5), SeatNotes{Back: one})
	a.ok(a.in(5), SeatNotes{Back: one, Ready: one})
	leaves(2, false)
	a.ok(a.in(5), SeatNotes{Back: one})
	leaves(3, true)
	next := nextDay(a.st.Round)
	a.bad("may have none", next-1, SeatNotes{Back: one, Ready: one})
	a.ok(next, SeatNotes{Back: one, Ready: one})
	a.holders(0, 1)
}

// The directories that count are the log's before the start: whoever goes on alone can't bring its own.
func TestWhichDirectoriesCount(t *testing.T) {
	a := newAlone(t)
	mine := a.directories("mine.example")
	a.st.Planned = &SeatsChange{Directories: &mine}
	round := a.goes(0, 1)
	if a.st.Founding.Directories[0].Name != "mine.example" {
		t.Fatal("the next epoch doesn't have what was decided")
	}
	a.ok(a.in(5), SeatNotes{})
	a.none("no start that can still", a.brings(a.receipt("mine.example", 1, round)))
	a.ok(a.in(5), SeatNotes{}, a.brings(a.receipt("two.example", 1, round)))
}

// end gives the log up for one in which the first member went on alone.
func (a alone) end(since uint64) LogEnd {
	e := LogEnd{Since: since, Start: a.other(since, 0), Kept: startID(51), Last: startID(52)}
	for _, x := range a.st.Alone {
		if x.From+1 == since {
			e.Own = x.ID
		} else if x.From+1 < since {
			e.Before = x.ID
		}
	}
	return e
}

// other is another log's start for an epoch, by member i's seat alone, or by both.
func (a alone) other(since uint64, i int) string {
	o := agree.Onward{EpochName: agree.EpochName{Swarm: a.st.SwarmID, Number: since - 1}, All: true}
	for _, x := range a.st.Alone {
		if x.Epoch+1 == since {
			mustOK(a.t, o.Start.UnmarshalText([]byte(x.ID)))
		}
	}
	for j, p := range a.at[:2] {
		if i < 0 || i == j {
			o.Seats = append(o.Seats, agree.Seat{Person: p})
		}
	}
	if i >= 0 {
		o.All, o.Alone = false, &agree.Beacon{Round: 5, Signature: "s"}
	}
	return o.Text()
}

func startOf(t *testing.T, text string) string {
	o, err := agree.ReadOnward(text)
	mustOK(t, err)
	return o.ID().String()
}

// presses is member i's entry that gives the log up, signed by a person over what says.
func (a alone) presses(i int, by string, e, says LogEnd) LoggedEntry {
	p := a.at[i]
	sig := personSig(a.person(by), a.st.EndSigStatement(p, says, testSeen, a.st.Round))
	sig["seen"] = testSeen
	return a.say(a.by[p], map[string]any{"oas": logEnd, "since": e.Since, "before": e.Before, "own": e.Own, "start": e.Start, "kept": e.Kept, "last": e.Last, "person_sig": sig})
}

// The only person who held a seat since the log went its own way gives it up at once, and nothing comes after that.
func TestALogIsGivenUp(t *testing.T) {
	a := newAlone(t)
	since := a.st.Epoch.Number + 1
	a.goes(0, 1)
	a.ok(a.in(5), SeatNotes{})
	a.ok(a.in(5), SeatNotes{})
	e, other := a.end(since), a.end(since)
	other.Kept = startID(53)
	a.none("never had an epoch", a.presses(0, a.at[0], a.end(1), a.end(1)))
	a.none("never had an epoch", a.presses(0, a.at[0], a.end(since+2), a.end(since+2)))
	a.none("held a seat since", a.presses(1, a.at[1], e, e))
	a.none("person_sig", a.presses(0, a.at[1], e, e))
	a.none("person_sig", a.presses(0, a.at[0], e, other))
	elsewhere := Head(1, [32]byte{2})
	sig := personSig(a.person(a.at[0]), a.st.EndSigStatement(a.at[0], e, elsewhere, a.st.Round))
	sig["seen"] = elsewhere
	a.none("person_sig", a.say(a.by[a.at[0]], map[string]any{"oas": logEnd, "since": e.Since, "before": e.Before, "own": e.Own, "start": e.Start, "kept": e.Kept, "last": e.Last, "person_sig": sig}))
	unsigned := map[string]any{"oas": logEnd, "since": e.Since, "before": e.Before, "own": e.Own, "start": e.Start, "kept": e.Kept, "last": e.Last}
	a.none("only with a person's signature", a.say(a.founder, unsigned))
	if a.st.GivenUp != nil {
		t.Fatal("it is given up")
	}

	number := a.st.Epoch.Number
	press, late := a.presses(0, a.at[0], e, e), a.say(a.m[0], map[string]any{"oas": "msg.post", "text": words("a", 4)})
	res, err := a.st.ApplyBatch(a.st.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{press, late}})
	mustOK(t, err)
	if res.Entries[0].Refused != nil || res.Entries[1].Refused == nil || !res.Ended || a.st.Epoch.Number != number+1 {
		t.Fatalf("the batch gives %+v", res)
	}
	if got := a.st.GivenUp; got == nil || *got != e {
		t.Fatalf("the log says %+v", got)
	}
	if _, due := a.st.StepDue(); due || a.st.CloseDue() {
		t.Fatal("something is due after the end")
	}
	if _, err := a.st.ApplyBatch(a.st.Entries, Batch{Roots: testRoots, Steps: signedRounds(a.st, a.in(5))}); err == nil {
		t.Fatal("a batch comes after the end")
	}
}

// Two logs that parted may be alike until something is logged after that, so the entry that gives one up has to say which.
func TestAnotherLogIsGivenUp(t *testing.T) {
	a := newAlone(t)
	a.goes(1, 1)
	a.ok(a.in(5), SeatNotes{Back: a.places(0)})
	a.goes(1, 2)
	a.ok(a.in(5), SeatNotes{Back: a.places(0)})
	since := a.st.Epoch.Number + 1
	a.goes(1, 3)
	a.ok(a.in(5), SeatNotes{})
	good := a.end(since)
	with := func(change func(o *agree.Onward)) string {
		o, err := agree.ReadOnward(good.Start)
		mustOK(t, err)
		change(&o)
		return o.Text()
	}
	for what, c := range map[string]struct {
		change func(e *LogEnd)
		says   string
	}{
		"one that another seat went on alone in":        {func(e *LogEnd) { e.Own = startID(9) }, "another log is given up"},
		"one that says nothing of its own start":        {func(e *LogEnd) { e.Own = "" }, "another log is given up"},
		"one that parted from another start":            {func(e *LogEnd) { e.Before = startID(9) }, "parted from the other before"},
		"one that parted without a start before":        {func(e *LogEnd) { e.Before = "" }, "parted from the other before"},
		"for a start in another epoch of that no.":      {func(e *LogEnd) { e.Start = with(func(o *agree.Onward) { o.Start[0]++ }) }, ""},
		"for a start of another swarm":                  {func(e *LogEnd) { e.Start = with(func(o *agree.Onward) { o.Swarm = "other" }) }, "isn't one of this swarm's"},
		"for a start of a later epoch":                  {func(e *LogEnd) { e.Start = with(func(o *agree.Onward) { o.Number++ }) }, "isn't one of this swarm's"},
		"for a start of an earlier epoch":               {func(e *LogEnd) { e.Start = with(func(o *agree.Onward) { o.Number-- }) }, "isn't one of this swarm's"},
		"for a log that has no batch of its own":        {func(e *LogEnd) { e.Kept = e.Last }, "has no batch yet"},
		"for the batch that its own start goes on from": {func(e *LogEnd) { e.Kept = startID(60) }, "has no batch yet"},
		"for the batch that the other's goes on from": {func(e *LogEnd) {
			e.Start = with(func(o *agree.Onward) { mustOK(t, o.Batch.UnmarshalText([]byte(e.Kept))) })
		}, "has no batch yet"},
		"a later epoch, which has no start": {func(e *LogEnd) {
			*e = a.end(since + 1)
			e.Start = ""
		}, "neither went on with a start"},
	} {
		t.Run(what, func(t *testing.T) {
			e := good
			if c.change(&e); c.says == "" { // the epoch before began without a start, so the log can't tell
				mustOK(t, e.check(a.st))
				return
			}
			a.none(c.says, a.presses(1, a.at[1], e, e))
			a.none(c.says, a.proposing(a.by[a.at[1]], a.at[1], logEnd, e.value()))
		})
	}
	// It still tells them apart once its start is settled, which the log then forgets.
	a.st.SettledTo = since
	a.ok(a.in(5), SeatNotes{})
	if e := a.end(since); len(a.st.Starts) > 0 || e.Own != startID(3) {
		t.Fatalf("starts %+v, its own %q", a.st.Starts, e.Own)
	}
	a.ok(a.in(5), SeatNotes{}, a.presses(1, a.at[1], good, good))
}

// The entry names the epoch in which the logs parted by the start that began it, where it began with one.
func TestTheEpochInWhichTheLogsParted(t *testing.T) {
	a := newAlone(t)
	a.goes(1, 1)
	e := a.end(a.st.Epoch.Number + 1) // the other went on while this one is still in that epoch
	mustOK(t, e.check(a.st))
	o, err := agree.ReadOnward(e.Start)
	mustOK(t, err)
	o.Start[0]++
	e.Start = o.Text()
	if err := e.check(a.st); err == nil || !strings.Contains(err.Error(), "parted from the other before") {
		t.Fatalf("it takes a start of another epoch: %v", err)
	}
}

// The log that the rule for two logs keeps isn't given up, as far as it can tell. Of two seats the first is who had a vote first.
func TestTheKeptLogIsNotGivenUp(t *testing.T) {
	const both, released = -1, -2
	names := map[int]string{0: "the first", 1: "the second", both: "both", released: "a release"}
	for own, others := range map[int]map[int]bool{
		0:        {0: true, 1: false, both: false, released: false},
		1:        {0: true, 1: true, both: true, released: true},
		both:     {0: true, 1: false, both: true, released: true},
		released: {0: true, 1: true, both: true}, // it doesn't know of its own
	} {
		for other, may := range others {
			t.Run(names[own]+" for "+names[other], func(t *testing.T) {
				a := newAlone(t)
				since := a.st.Epoch.Number + 1
				switch own {
				case both:
					mustOK(t, a.st.GoOn(a.places(0, 1), nil, &Went{From: a.st.Epoch.Number, ID: startID(1)}, a.st.Entries, testRoots))
				case released:
					if !a.ok(nextDay(a.st.Round), SeatNotes{}).Ended {
						t.Fatal("no new day")
					}
				default:
					a.goes(own, 1)
				}
				e := a.end(since)
				if e.Start = ""; other != released {
					e.Start = a.other(since, other)
				}
				if err := e.check(a.st); (err == nil) != may || err != nil && !strings.Contains(err.Error(), "claim to stay") {
					t.Fatalf("it may be given up: %v, want %v", err, may)
				}
			})
		}
	}
}

// A log never ends for one that goes on from a start of its own.
func TestALogIsNotGivenUpForItself(t *testing.T) {
	a := newAlone(t)
	since := a.st.Epoch.Number + 1
	text := a.other(since, 1)
	mustOK(t, a.st.GoOn(a.places(1), nil, &Went{From: a.st.Epoch.Number, ID: startOf(t, text), By: a.at[1], Round: a.in(3)}, a.st.Entries, testRoots))
	a.ok(a.in(5), SeatNotes{})
	for _, own := range []string{"", startOf(t, text), startID(9)} {
		e := LogEnd{Since: since, Own: own, Start: text, Kept: startID(51), Last: startID(52)}
		a.none("is kept", a.presses(1, a.at[1], e, e))
		a.none("is kept", a.proposing(a.by[a.at[1]], a.at[1], logEnd, e.value()))
	}
}

// What the log keeps of a start: who went on alone, and who of the two had a vote first. One of both can't be undone, so no
// receipt is asked for it.
func TestWhatIsKeptOfAStart(t *testing.T) {
	a := newAlone(t)
	a.goes(1, 1)
	a.ok(a.in(5), SeatNotes{Back: a.places(0)})
	a.ok(a.in(5), SeatNotes{})
	mustOK(t, a.st.GoOn(a.places(0, 1), nil, &Went{From: a.st.Epoch.Number, ID: startID(2)}, a.st.Entries, testRoots))
	first := a.st.Alone[0].From
	want := []EpochStart{{first + 1, first, startID(1), startID(60), a.at[1], a.at[0]}, {first + 3, first + 2, startID(2), "", "", a.at[0]}}
	if !slices.Equal(a.st.Alone, want) || len(a.st.Starts) != 1 {
		t.Fatalf("it keeps %+v, and %d wait for a receipt", a.st.Alone, len(a.st.Starts))
	}
	w := seat(t, 3, 3)
	mustOK(t, w.st.GoOn(w.places(0, 1, 2), nil, &Went{From: w.st.Epoch.Number, ID: startID(1)}, w.st.Entries, testRoots))
	if got := w.st.Alone[0]; got.First != "" {
		t.Fatalf("of three seats %q is the first of two", got.First)
	}
}

// A start may follow a batch that ended its epoch. Then the epoch after that is left out, and who got a seat in that batch
// wasn't one of the two.
func TestAStartAfterTheLastBatch(t *testing.T) {
	a := newAlone(t)
	a.ok(a.in(5), SeatNotes{})
	from, newcomer := a.st.Epoch.Number, a.at[2]
	a.st.Seats[newcomer] = &Seat{Machine: "m", Key: "k", Number: 1}
	if !a.ok(nextDay(a.st.Round), SeatNotes{}).Ended {
		t.Fatal("no new day")
	}
	c := *a.st.Seats[newcomer]
	c.Seated, c.Signs = true, c.Key
	a.st.Seats[newcomer] = &c
	round := a.in(3)
	mustOK(t, a.st.GoOn(a.places(1), nil, &Went{From: from, ID: startID(1), By: a.at[1], Round: round}, a.st.Entries, testRoots))
	if got, want := a.st.Alone[0], (EpochStart{from + 2, from, startID(1), "", a.at[1], a.at[0]}); got != want {
		t.Fatalf("it keeps %+v, want %+v", got, want)
	}
	a.ok(a.in(5), SeatNotes{})
	later := a.end(from + 2)
	later.Own = startID(1)
	a.none("another log is given up", a.presses(1, a.at[1], later, later))
	a.ok(a.in(5), SeatNotes{}, a.presses(1, a.at[1], a.end(from+1), a.end(from+1)))
}

// Whoever had a seat and signed nothing with it doesn't count: after both released an epoch, one of them never came.
func TestWhoHeldASeatSince(t *testing.T) {
	for _, came := range []bool{false, true} {
		a := newAlone(t)
		if !a.ok(nextDay(a.st.Round), SeatNotes{}).Ended {
			t.Fatal("no new day")
		}
		since := a.st.Epoch.Number
		if came {
			a.ok(a.in(5), SeatNotes{})
		}
		a.goes(1, 1)
		a.ok(a.in(5), SeatNotes{})
		if press := a.presses(1, a.at[1], a.end(since), a.end(since)); came {
			a.none("2 people held a seat", press)
		} else {
			a.ok(a.in(5), SeatNotes{}, press)
		}
	}
}

// With more than one person's seat the log is given up by the seat vote, as its settings change.
func TestALogIsVotedAway(t *testing.T) {
	for _, yes := range []bool{false, true} {
		a := newAlone(t)
		since := a.st.Epoch.Number + 1
		a.goes(0, 1)
		a.ok(a.in(5), SeatNotes{})
		a.ok(a.in(5), SeatNotes{Back: a.places(1)})
		a.ok(a.in(5), SeatNotes{})
		a.none("never had an epoch", a.proposing(a.founder, a.at[0], logEnd, a.end(a.st.Epoch.Number+2).value()))
		p := a.notice(0, logEnd, a.end(since).value())
		if a.yes(p, 0); yes {
			a.yes(p, 1)
		}
		a.run(p.MaxRound - a.st.Round)
		if a.st.GivenUp != nil || p.Status != "open" {
			t.Fatal("it is decided early")
		}
		res, err := a.st.ApplyBatch(a.st.Entries, Batch{Roots: testRoots})
		mustOK(t, err)
		if got := a.st.GivenUp != nil; got != yes || got && (*a.st.GivenUp != a.end(since) || !res.Ended) {
			t.Fatalf("both agree: %v, and the log is given up: %v", yes, got)
		}
	}
}

func TestEndsAndReceiptsInForm(t *testing.T) {
	value := LogEnd{2, startID(4), "", newAlone(t).other(2, 0), startID(2), startID(3)}.value()
	if none := (LogEnd{2, "", startID(4), "", startID(2), startID(3)}).value(); !endValue(none) {
		t.Errorf("not in form: %s", none)
	}
	for what, v := range map[string]string{
		"without one":     `{"before":"","kept":"` + startID(2) + `","last":"` + startID(3) + `","own":"","since":2}`,
		"with words":      LogEnd{2, "", "", "the other one", startID(2), startID(3)}.value(),
		"with a hash":     LogEnd{2, "", "", startID(1), startID(2), startID(3)}.value(),
		"with a field":    strings.Replace(value, `{`, `{"a":1,`, 1),
		"without its own": strings.Replace(value, `"own":"",`, "", 1),
		"another order":   `{"own":"","since":2,"start":"","before":"","kept":"` + startID(2) + `","last":"` + startID(3) + `"}`,
	} {
		if endValue(v) {
			t.Errorf("%s: %s", what, v)
		}
	}
	if !endValue(value) || endValue(1) {
		t.Errorf("not in form: %s", value)
	}
	a := newAlone(t)
	r := a.receipt("one.example", 1, 5)
	got, err := ReadSeen(a.st.Founding.Directories, a.st.SwarmID, r)
	if want := (SeenReceipt{"one.example", "start", startID(1), 5}); err != nil || got != want || !aSeen(r) {
		t.Fatalf("read %+v, %v", got, err)
	}
	for _, text := range []string{
		SeenText("two.example", a.st.SwarmID, "start", startID(1), 5),
		SeenText("one.example", a.st.SwarmID, "day", startID(1), 5),
		SeenText("one.example", a.st.SwarmID, "start", "x", 5),
		strings.Replace(SeenText("one.example", a.st.SwarmID, "start", startID(1), 5), "round 5", "round 05", 1),
		SeenText("one.example", a.st.SwarmID, "start", startID(1), 5) + "more\n",
	} {
		if got, err := ReadSeen(a.st.Founding.Directories, a.st.SwarmID, a.noteBy("one.example", text)); err == nil {
			t.Errorf("%q is read as %+v", text, got)
		}
	}
	post := func(act map[string]any) error { return a.raw(a.founder, act, nil) }
	mustOK(t, post(map[string]any{"oas": logDrop, "start": startID(1), "kept": startID(2), "last": startID(3), "receipts": []string{r, r}}))
	if post(map[string]any{"oas": logDrop, "start": startID(1), "why": "no"}) == nil || post(map[string]any{"oas": logSeen, "receipt": "I saw it"}) == nil {
		t.Error("an entry with words is logged")
	}
}
