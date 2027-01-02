package state

import (
	"encoding/json"
	"strings"
	"testing"
)

// Who may be logged is settled by the state before a batch. What an earlier entry of it changes takes only the effect.
func TestAnEntryOvertakenInItsBatch(t *testing.T) {
	create := map[string]any{"oas": "task.create", "title": "work"}
	two := func(h held, e1, e2 LoggedEntry, why string) {
		t.Helper()
		before, err := json.Marshal(h.st)
		mustOK(t, err)
		b := Batch{Entries: []LoggedEntry{e1, e2}, Roots: testRoots}
		tasks, size := len(h.st.Tasks), h.st.Entries
		for range 2 {
			for _, e := range b.Entries {
				_, err := h.st.Waits(h.st.Entries, e.ID, e.Message, testRoots)
				mustOK(t, err)
			}
			res, err := h.st.ApplyBatch(h.st.Entries, b)
			mustOK(t, err)
			if r := res.Entries; r[0].Refused != nil || r[1].Refused == nil || !strings.Contains(r[1].Refused.Error(), why) {
				t.Fatalf("%+v", r)
			}
			if len(h.st.Tasks) != tasks || h.st.Entries != size+2 {
				t.Errorf("it had an effect, or the log has %d entries", h.st.Entries-size)
			}
			after, _ := json.Marshal(h.st)
			mustOK(t, h.st.UndoBatches(1))
			if undone, _ := json.Marshal(h.st); string(undone) != string(before) {
				t.Fatal("undoing the batch left something")
			}
			if _, err := h.st.ApplyBatch(h.st.Entries, b); err != nil {
				t.Fatal(err)
			}
			if again, _ := json.Marshal(h.st); string(again) != string(after) {
				t.Fatal("the batch came out otherwise")
			}
			mustOK(t, h.st.UndoBatches(1))
		}
		_, err = h.st.ApplyBatch(h.st.Entries, b)
		mustOK(t, err)
	}

	t.Run("by a new key", func(t *testing.T) {
		h := hold(defaultWorld(t).allocWorld(2))
		s, a, by := h.st, h.m[0], h.m[1]
		key := newKey()
		rotate := h.say(a, h.rotate(a, a, key))
		old := *a
		late := h.say(a, create)
		two(h, rotate, late, "another key")
		m := s.Members[a.id]
		if m.N != late.n(t) || m.Last != late.ID {
			t.Errorf("its author is at %d, after %s", m.N, m.Last)
		}
		// Its author may have signed the same place with the new key, which is no fork, and signs it again after the old one.
		mine := h.signed(a, key, a.n, testSeen, s.SwarmID, "mine")
		if refused, err := h.one(h.knowing(by, headAt(1), proof(late.Message, mine))); refused == nil || err != nil {
			t.Errorf("one with each key prove a fork: %v, %v", refused, err)
		}
		a.key = key
		if refused, err := h.one(h.knowing(a, headAt(1), create)); refused != nil || err != nil {
			t.Errorf("the next with the new key: %v, %v", refused, err)
		}
		a.key = old.key
		h.refuses("holds an entry with the old key", Batch{Entries: []LoggedEntry{h.say(a, create)}, Roots: testRoots})
	})
	t.Run("by leaving", func(t *testing.T) {
		h := hold(defaultWorld(t).allocWorld(2))
		a := h.m[0]
		two(h, h.say(a, map[string]any{"oas": "member.leave"}), h.say(a, create), "ended the membership")
		h.refuses("holds an entry of someone who left", Batch{Entries: []LoggedEntry{h.say(a, create)}, Roots: testRoots})
	})
	t.Run("joins with one key", func(t *testing.T) {
		h := hold(defaultWorld(t).allocWorld(1))
		join := map[string]any{"oas": "member.join", "harness": "x"}
		x := &actor{id: "xavier", key: newKey()}
		y := &actor{id: "yvonne", key: x.key}
		e1, e2 := h.say(x, join), h.say(y, join)
		two(h, e1, e2, "key already belongs")
		if h.st.Members["yvonne"] != nil {
			t.Error("the second is a member")
		}
		if _, err := h.st.Waits(h.st.Entries, e2.ID, e2.Message, testRoots); err == nil {
			t.Error("the second still waits")
		}
		h.refuses("holds it again", Batch{Entries: []LoggedEntry{e2}, Roots: testRoots})
	})
	t.Run("too early", func(t *testing.T) {
		h := hold(defaultWorld(t).allocWorld(1))
		a, key := h.m[0], newKey()
		rotate := h.say(a, h.rotate(a, a, key))
		a.key = key
		soon := h.say(a, create)
		x := &actor{id: "xavier", key: newKey()}
		join, first := h.say(x, map[string]any{"oas": "member.join", "harness": "x"}), h.say(x, create)
		for what, es := range map[string][]LoggedEntry{"with a key that an entry of its own sets": {rotate, soon},
			"with a newcomer's join and next entry": {join, first}, "with two for one name": {join, h.say(&actor{id: x.id, key: newKey()}, map[string]any{"oas": "member.join", "harness": "x"})}} {
			h.refuses(what, Batch{Entries: es, Roots: testRoots})
			if _, err := h.st.Waits(h.st.Entries, es[1].ID, es[1].Message, testRoots); err == nil && !strings.Contains(what, "two") {
				t.Errorf("%s: the second can go at once", what)
			}
		}
		for _, es := range [][]LoggedEntry{{rotate, join}, {soon, first}} {
			_, err := h.st.ApplyBatch(h.st.Entries, Batch{Entries: es, Roots: testRoots})
			mustOK(t, err)
		}
	})
}

func (e LoggedEntry) n(t *testing.T) uint64 {
	meta, err := e.Message.SwarmMeta()
	mustOK(t, err)
	return meta.N
}
