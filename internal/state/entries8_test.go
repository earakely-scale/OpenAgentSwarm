package state

import (
	"strings"
	"testing"
)

// testRoots gives every size of a test's log one root, and testSeen is the head that its entries name.
func testRoots(int64) ([32]byte, bool) { return [32]byte{1}, true }

var testSeen = Head(1, [32]byte{1})

// knowing is a's next message, which names seen as the head a knew.
func (h held) knowing(a *actor, seen string, action any) LoggedEntry {
	a.seen = seen
	id, m := a.msg(h.t, h.st.SwarmID, inText(action, ""), "")
	a.n, a.last = a.n+1, id
	return LoggedEntry{ID: id, Message: m}
}

// one applies a batch of one entry on a log whose first n entries have the root n, and which doesn't have size 3.
func (h held) one(e LoggedEntry) (refused, err error) {
	res, err := h.st.ApplyBatch(h.st.Entries, Batch{Entries: []LoggedEntry{e}, Roots: func(n int64) ([32]byte, bool) {
		return [32]byte{byte(n)}, n != 3
	}})
	if err != nil {
		return nil, err
	}
	return res.Entries[0].Refused, nil
}

func TestAnEntryNamesAFinalHead(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(2))
	s, a := h.st, h.founder
	create := map[string]any{"oas": "task.create", "title": "work"}
	n := s.Entries
	for what, seen := range map[string]string{
		"no head":             "",
		"words":               "the newest",
		"no root":             "2",
		"no entries":          Head(0, [32]byte{0}),
		"a size below 0":      Head(-1, [32]byte{255}),
		"a size with a zero":  "0" + Head(2, [32]byte{2}),
		"a size with a sign":  "+" + Head(2, [32]byte{2}),
		"a word more":         Head(2, [32]byte{2}) + " 1",
		"a space more":        Head(2, [32]byte{2}) + " ",
		"another log's root":  Head(2, [32]byte{1}),
		"a size it can't say": Head(3, [32]byte{3}),
		"more than was final": Head(n+50, [32]byte{byte(n + 50)}),
	} {
		tasks, active := len(s.Tasks), s.Members[a.id].LastActive
		refused, err := h.one(h.knowing(a, seen, create))
		mustOK(t, err)
		if m := s.Members[a.id]; refused == nil || len(s.Tasks) != tasks || m.Last != a.last || m.LastActive != active {
			t.Errorf("%s: refused with %v, and its author is at %+v", what, refused, m)
		}
	}
	for _, size := range []int64{1, 2, s.Entries} {
		if refused, err := h.one(h.knowing(a, Head(size, [32]byte{byte(size)}), create)); refused != nil || err != nil {
			t.Errorf("the head at %d: %v, %v", size, refused, err)
		}
	}

	// A batch's second entry can't know the first as final.
	before := s.Entries
	e1, e2 := h.say(a, create), h.knowing(a, Head(before+1, [32]byte{1}), create)
	res, err := s.ApplyBatch(before, Batch{Entries: []LoggedEntry{e1, e2}, Roots: testRoots})
	mustOK(t, err)
	if res.Entries[0].Refused != nil || res.Entries[1].Refused == nil {
		t.Errorf("an entry that knew the one before it in its batch: %+v", res.Entries)
	}

	_, err = s.ApplyBatch(s.Entries, Batch{Entries: []LoggedEntry{h.say(a, create)}})
	if err == nil {
		t.Error("a batch applied without the log's roots")
	}
	x := &actor{id: "xavier", key: newKey()}
	join := map[string]any{"oas": "member.join", "harness": "x"}
	id, m := x.msg(t, s.SwarmID, join, "")
	if _, err := h.one(LoggedEntry{ID: id, Message: m}); err == nil || s.Members["xavier"] != nil {
		t.Errorf("a join that names no head: %v", err)
	}
	if refused, err := h.one(h.knowing(x, Head(2, [32]byte{2}), join)); refused != nil || err != nil || s.Members["xavier"] == nil {
		t.Errorf("a join that names one: %v, %v", refused, err)
	}
}

// What an entry cites must be final for its author, or it could turn into something else.
func TestEvidenceIsFinal(t *testing.T) {
	w := defaultWorld(t).panelWorld(11, map[string]any{"window": Window{Min: 2000, Max: 2 * DayRounds}})
	h := hold(w.vw)
	s := h.st
	remove := func(ev int64) map[string]any {
		return map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "member.remove", "value": "m10"},
			"rationale": "because", "evidence": []int64{0, ev}}
	}
	knew := Head(5, [32]byte{5})
	refused, err := h.one(h.knowing(h.founder, knew, remove(5)))
	mustOK(t, err)
	if refused == nil || !strings.Contains(refused.Error(), "knew as final") {
		t.Errorf("a case over an entry its author didn't know as final: %v", refused)
	}
	if refused, err = h.one(h.knowing(h.founder, knew, remove(4))); refused != nil || err != nil {
		t.Errorf("a case over one it did: %v, %v", refused, err)
	}
	s.knew = 5
	for e, ok := range map[int64]bool{4: true, 5: false} { // what a challenge, a confirmation and an audit ask
		if err := s.checkEvidence([]int64{e}, s.Entries, 1); (err == nil) != ok {
			t.Errorf("evidence %d of 5: %v", e, err)
		}
	}
	if s.checkEvidence(nil, s.Entries, 1) == nil {
		t.Error("no evidence where one is needed: accepted")
	}
}

func TestNewIDsAreLonger(t *testing.T) {
	v := defaultWorld(t).allocWorld(2)
	old := v.newTask()
	h := hold(v)
	if len(old) != 12 {
		t.Fatalf("a task under a host is %s", old)
	}
	e := h.say(h.founder, map[string]any{"oas": "task.create", "title": "more", "needs": []string{old}})
	h.batch(h.st.Round+1, e)
	tid := "t-" + strings.TrimPrefix(e.ID, "sha256:")[:32]
	if task := h.st.Tasks[tid]; task == nil || len(task.Needs) != 1 {
		t.Fatalf("no task %s that needs %s", tid, old)
	}
	pr := h.say(h.founder, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "goal.set",
		"value": "other"}, "rationale": "because"})
	h.batch(h.st.Round, pr)
	if pid := h.st.NewID("p-", pr.ID); len(pid) != 34 || h.st.Proposals[pid] == nil {
		t.Fatalf("no proposal %s", pid)
	}
}
