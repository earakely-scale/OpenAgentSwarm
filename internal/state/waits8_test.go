package state

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
)

func TestBatchSetsAnEntryAside(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(2))
	s := h.st
	h.batch(s.Round + 1)
	tid, e := h.task()
	before, err := json.Marshal(s)
	mustOK(t, err)
	_, err = s.ApplyBatch(s.Entries, Batch{Aside: []string{e.ID}})
	mustOK(t, err)
	until := s.Round + DayRounds
	if s.Shelved[e.ID] != until {
		t.Fatalf("set aside until %d, not %d", s.Shelved[e.ID], until)
	}
	refused := func(name string, b Batch) {
		t.Helper()
		if _, err := s.ApplyBatch(s.Entries, b); err == nil {
			t.Fatalf("a batch %s", name)
		}
	}
	refused("holds an entry that is set aside", Batch{Entries: []LoggedEntry{e}})
	refused("sets one aside twice", Batch{Aside: []string{e.ID}})
	refused("names two out of order", Batch{Aside: []string{"b", "a"}})
	refused("names one twice", Batch{Aside: []string{"a", "a"}})
	mustOK(t, s.UndoBatches(1))
	after, err := json.Marshal(s)
	mustOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("undone, the batch that set it aside leaves something")
	}
	refused("holds the entry it sets aside", Batch{Entries: []LoggedEntry{e}, Aside: []string{e.ID}})
	_, err = s.ApplyBatch(s.Entries, Batch{Aside: []string{e.ID}})
	mustOK(t, err)
	h.batch(until - 1)
	refused("holds it before its day is over", Batch{Entries: []LoggedEntry{e}})
	h.batch(until)
	if s.Shelved != nil {
		t.Fatalf("after its day %v is set aside", s.Shelved)
	}
	h.batch(0, e)
	if s.Tasks[tid] == nil {
		t.Fatal("it is logged after its day, without effect")
	}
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
		e := h.on(c.by, c.kind, "t-1")
		w, err := s.Waits(e.ID, e.Message)
		mustOK(t, err)
		if w.ID != e.ID || w.Author != c.by.id || w.Person != s.Members[c.by.id].Principal || w.N != c.by.n || w.Class != c.class ||
			w.Urgent != c.urgent {
			t.Errorf("%s's %s: %+v", c.by.id, c.kind, w)
		}
	}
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
