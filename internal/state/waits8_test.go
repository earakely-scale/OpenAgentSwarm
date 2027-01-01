package state

import (
	"bytes"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// place is where an entry that was just signed stands in a's chain.
func place(a *actor, e LoggedEntry) order.Place { return order.Place{ID: e.ID, Author: a.id, N: a.n} }

func (h held) aside(ps ...order.Place) {
	h.t.Helper()
	_, err := h.st.ApplyBatch(h.st.Entries, Batch{Aside: ps})
	mustOK(h.t, err)
}

func (h held) refuses(what string, b Batch) {
	h.t.Helper()
	if _, err := h.st.ApplyBatch(h.st.Entries, b); err == nil {
		h.t.Errorf("a batch %s", what)
		mustOK(h.t, h.st.UndoBatches(1))
	}
}

func TestBatchSetsAnEntryAside(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(2))
	s, a := h.st, h.founder
	h.batch(s.Round + 1)
	h.batch(s.Round + 9)
	tid, e := h.task()
	at := place(a, e)
	next, e2 := h.task()
	before, err := json.Marshal(s)
	mustOK(t, err)
	active := s.Members[a.id].LastActive
	h.aside(at)
	if m := s.Members[a.id]; m.N != at.N || m.Last != at.ID || m.LastActive != active {
		t.Fatalf("set aside, its author is at %+v", m)
	}
	mustOK(t, s.UndoBatches(1))
	after, err := json.Marshal(s)
	mustOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("undone, the batch that set it aside leaves something")
	}
	h.refuses("holds the entry it sets aside", Batch{Roots: testRoots, Entries: []LoggedEntry{e}, Aside: []order.Place{at}})
	h.refuses("names a place after the next", Batch{Aside: []order.Place{{ID: at.ID, Author: a.id, N: at.N + 1}}})
	h.refuses("names a later place of someone who isn't a member", Batch{Aside: []order.Place{{ID: "x", Author: "x", N: 2}}})
	other := at
	other.ID += "0"
	h.refuses("names two out of order", Batch{Aside: []order.Place{other, at}})
	h.refuses("names one twice", Batch{Aside: []order.Place{at, at}})
	res, err := s.ApplyBatch(s.Entries, Batch{Roots: testRoots, Entries: []LoggedEntry{e2}, Aside: []order.Place{at, other}})
	mustOK(t, err)
	if res.Entries[0].Refused != nil || s.Tasks[next] == nil || s.Tasks[tid] != nil {
		t.Fatalf("its author's next entry: %+v", res.Entries[0])
	}
	if k := s.Stalls[s.Members[a.id].Principal]; len(k.Rounds) != 1 || k.Until != 0 {
		t.Fatalf("of two entries for one place, only one could be logged: %+v", k)
	}
	h.refuses("holds one that was set aside before", Batch{Roots: testRoots, Entries: []LoggedEntry{e}})
}

// The second entry of one person that is set aside within a day costs an hour, whichever of its agents sent it, and the
// third a day.
func TestEntriesSetAsideCount(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(3))
	s, a, b := h.st, h.m[0], h.m[1]
	h.batch(s.Round + 1)
	h.batch(s.Round + 1)
	who := s.Members[a.id].Principal
	s.Members[b.id].Principal = who
	post := func(a *actor) LoggedEntry { return h.say(a, map[string]any{"oas": "msg.post"}) }
	bad := func(a *actor) {
		t.Helper()
		h.aside(place(a, post(a)))
	}
	waits := func(until uint64) {
		t.Helper()
		if got := s.Stalls[who].Until; got != until {
			t.Fatalf("its entries wait until %d, not %d", got, until)
		}
		for _, x := range []*actor{a, b} {
			was := *x
			e := h.on(x, "task.create", "")
			*x = was
			h.refuses("holds an entry of someone whose entries wait", Batch{Roots: testRoots, Entries: []LoggedEntry{e}})
			if _, err := s.Waits(e.ID, e.Message); err == nil {
				t.Error("it waits to be logged")
			}
		}
	}
	first := s.Round
	bad(a)
	_, e := h.task()
	h.batch(0, e)
	bad(b)
	waits(first + HourRounds)
	h.batch(0, func() LoggedEntry { _, e := h.task(); return e }())
	h.batch(first + HourRounds - 1)
	waits(first + HourRounds)
	h.batch(first + HourRounds)
	h.batch(0, h.say(a, map[string]any{"oas": "member.status"}))
	bad(a)
	waits(first + HourRounds + DayRounds)
	h.batch(first + HourRounds + DayRounds)
	if s.Stalls != nil {
		t.Fatalf("a day after the last one %+v is left", s.Stalls)
	}
	bad(b)
	if k := s.Stalls[who]; k.Until != 0 {
		t.Fatalf("the count didn't start anew: %+v", k)
	}
}

func TestStallsOfMoreThanADayAgoDontCount(t *testing.T) {
	var k *Stall
	for _, c := range []struct{ round, until uint64 }{{100, 0}, {100 + DayRounds, 0}, {99 + 2*DayRounds, 99 + 2*DayRounds + HourRounds}} {
		if k = k.again(c.round, false); k.Until != c.until {
			t.Errorf("at round %d: %+v, not until %d", c.round, k, c.until)
		}
	}
}

// Joins count together, since anyone can send them, and never wait longer than an hour.
func TestJoinsSetAside(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(1))
	s := h.st
	h.batch(s.Round + 1)
	h.batch(s.Round + 1)
	joiner := func(name string) *actor {
		k, _ := testKey(name)
		return &actor{id: name, key: k}
	}
	join := func(a *actor, harness string) LoggedEntry {
		return h.say(a, map[string]any{"oas": "member.join", "harness": harness, "profile": map[string]any{}})
	}
	first := s.Round
	x, y := joiner("xavier"), joiner("yvonne")
	e, e2 := join(x, ""), join(y, "")
	h.aside(place(x, e))
	h.refuses("holds a join that is set aside", Batch{Roots: testRoots, Entries: []LoggedEntry{e}})
	h.refuses("sets a join aside twice", Batch{Aside: []order.Place{place(x, e)}})
	if _, err := s.Waits(e.ID, e.Message); err == nil {
		t.Error("a join set aside waits to be logged")
	}
	x.n, x.last = 0, ""
	h.batch(0, join(x, "again"))
	h.aside(place(y, e2))
	z := joiner("zoe")
	ez := join(z, "")
	h.refuses("holds a join while they wait", Batch{Roots: testRoots, Entries: []LoggedEntry{ez}})
	_, work := h.task()
	h.batch(first+HourRounds, work)
	h.batch(0, ez)
	late := joiner("late")
	e3 := join(late, "")
	h.aside(place(late, e3))
	if k := s.JoinStall; len(k.Rounds) != 3 || k.Until != s.Round+HourRounds {
		t.Fatalf("after the third join %+v", k)
	}
	h.batch(first + DayRounds - 1)
	h.refuses("holds the join before its day is over", Batch{Roots: testRoots, Entries: []LoggedEntry{e2}})
	h.batch(first + DayRounds)
	h.batch(0, e2)
	h.batch(first + HourRounds + DayRounds)
	if s.JoinStall != nil || s.Shelved != nil {
		t.Fatalf("a day after the last one %+v and %v are left", s.JoinStall, s.Shelved)
	}
}

// What is set aside may be a ballot, so nothing closes until its author has had the time to sign it again.
func TestClosingWaitsAfterAnEntryIsSetAside(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(3))
	s := h.st
	s.Policy.Voting = "earned"
	tid, e := h.task()
	h.batch(0, e, h.on(h.m[0], "task.claim", tid))
	h.batch(s.Round + 1)
	h.batch(s.Tasks[tid].Window.Close)
	h.aside(place(h.m[1], h.on(h.m[1], "member.status", "")))
	if s.CloseFrom != 0 || s.Tasks[tid].Window != nil {
		t.Fatal("closing waits for an entry of someone without a vote")
	}
	mustOK(t, s.UndoBatches(1))
	h.aside(place(h.founder, h.on(h.founder, "vote.cast", "")))
	from := s.Round + resign
	if s.Tasks[tid].Window == nil || s.CloseDue() {
		t.Fatal("the batch that set it aside closed something, or wants the next to")
	}
	h.due(from)
	h.batch(from - 1)
	h.batch(0, h.say(h.founder, map[string]any{"oas": "member.status"}))
	if s.Tasks[tid].Window == nil || s.CloseDue() {
		t.Fatal("it closed before its time")
	}
	h.batch(from)
	if s.Tasks[tid].Window == nil || !s.CloseDue() {
		t.Fatal("the step that reached the time closed something, or nothing is due")
	}
	h.batch(0)
	if s.Tasks[tid].Window != nil || s.CloseDue() {
		t.Fatal("it didn't close after its time")
	}
}

func TestEntriesHaveALimit(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(1))
	k, _ := testKey("x")
	for _, c := range []struct {
		a    *actor
		kind string
		most int
	}{{h.founder, "msg.post", order.MaxEntry}, {&actor{id: "xavier", key: k}, "member.join", order.MaxJoin}} {
		was := *c.a
		of := func(size int) LoggedEntry {
			*c.a = was
			return h.say(c.a, map[string]any{"oas": c.kind, "text": words("a", size)})
		}
		raw, err := proto.Canonical(of(c.most / 2).Message)
		mustOK(t, err)
		over := of(c.most - len(raw) + 1)
		h.refuses("holds a "+c.kind+" that is too large", Batch{Roots: testRoots, Entries: []LoggedEntry{over}})
		if _, err := h.st.Waits(over.ID, over.Message); err == nil {
			t.Errorf("a %s that is too large waits", c.kind)
		}
		e := of(c.most - len(raw))
		w, err := h.st.Waits(e.ID, e.Message)
		mustOK(t, err)
		if w.Size != c.most {
			t.Errorf("a %s of %d bytes has size %d", c.kind, c.most, w.Size)
		}
		h.batch(0, e)
	}
}

// Without its text an entry is short enough that the proof of a fork holds any two.
func TestTwoEntriesFitTheirProof(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(1))
	a := h.m[0]
	of := func(kind string, more map[string]any) proto.Message {
		act := map[string]any{"oas": kind}
		maps.Copy(act, more)
		m, err := newMessage(h.st.SwarmID, act, "")
		mustOK(t, err)
		mustOK(t, proto.Sign(&m, proto.Meta{Swarm: h.st.SwarmID, Author: a.id, N: a.n + 1, Prev: a.last, Seen: testSeen}, a.key))
		return m
	}
	empty, err := entrySize(of("x.note", map[string]any{"pad": ""}))
	mustOK(t, err)
	pad := func(n int) proto.Message {
		return of("x.note", map[string]any{"pad": strings.Repeat("x", n-empty)})
	}
	if _, err := entrySize(pad(order.MaxSigned + 1)); err == nil {
		t.Error("an entry may be a byte too long")
	}
	largest := pad(order.MaxSigned)
	_, err = entrySize(largest)
	mustOK(t, err)
	_, err = entrySize(of(authorForked, map[string]any{"entries": []any{largest, largest}}))
	mustOK(t, err)
}

func TestWaits(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(2))
	s := h.st
	s.Policy.Voting = "earned"
	for _, c := range []struct {
		by     *actor
		kind   string
		class  order.Class
		urgent bool
	}{
		{h.founder, "task.create", order.Voters, false},
		{h.founder, "vote.cast", order.Voters, true},
		{h.m[0], "task.claim", order.Members, false},
		{h.m[0], "task.renew", order.Members, true},
		{h.m[0], "vote.cast", order.Members, false},
	} {
		e := h.say(c.by, map[string]any{"oas": c.kind})
		w, err := s.Waits(e.ID, e.Message)
		mustOK(t, err)
		if w.ID != e.ID || w.Author != c.by.id || w.Person != s.Members[c.by.id].Principal || w.N != c.by.n || w.Class != c.class ||
			w.Urgent != c.urgent {
			t.Errorf("%s's %s: %+v", c.by.id, c.kind, w)
		}
	}
	e := h.say(h.m[0], map[string]any{"oas": "vote.cast", "proposal": "p-1"})
	s.Proposals["p-1"] = &Proposal{ID: "p-1", Seats: &SeatVote{Held: []string{s.Members[h.m[0].id].Principal}}}
	if w, err := s.Waits(e.ID, e.Message); err != nil || !w.Urgent {
		t.Errorf("a ballot in a seat vote: %+v, %v", w, err)
	}
	delete(s.Proposals, "p-1")
	if n := s.NextN(h.m[1].id); n != h.m[1].n+1 {
		t.Errorf("the next place of %s is %d", h.m[1].id, n)
	}
	n, stranger := s.NextN("stranger"), &actor{id: "stranger", key: h.m[0].key}
	if n != 1 {
		t.Errorf("a stranger's first place is %d", n)
	}
	if e := h.on(stranger, "task.claim", "t-1"); true {
		if _, err := s.Waits(e.ID, e.Message); err == nil {
			t.Error("a stranger's claim waits")
		}
	}
	h.batch(0, h.on(h.m[1], "member.leave", ""))
	if e := h.on(h.m[1], "task.claim", "t-1"); true {
		if _, err := s.Waits(e.ID, e.Message); err == nil {
			t.Error("an entry of someone who left waits")
		}
	}
}
