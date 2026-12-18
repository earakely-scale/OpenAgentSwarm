package bridge

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// otherForm writes m's swarm metadata another way its signature still covers, one of three by k: with a key the
// metadata doesn't have, with a field named in another case, or with a field written twice, the later copy read.
func otherForm(k int64, m proto.Message) proto.Message {
	raw := string(m.Metadata[proto.ExtURI])
	switch k % 3 {
	case 0:
		raw = `{"x":0,` + raw[1:]
	case 1:
		raw = strings.Replace(raw, `"author":`, `"Author":`, 1)
	default:
		raw = strings.Replace(raw, `"n":`, `"N":0,"n":`, 1)
	}
	c := m
	c.Metadata = maps.Clone(m.Metadata)
	c.Metadata[proto.ExtURI] = json.RawMessage(raw)
	return c
}

// A log whose host logged half its members' messages with their swarm metadata in other forms than their bridges signed
// replays on this build to the state the log's writer computed, byte for byte, before and after a restart, on every
// rules version that takes it: each entry keeps the id its bytes give, as do the chains, proposals and tasks built on
// those ids. The bridge finds each such entry by its message's normalized id too, the id a relay entry or a pending
// message is looked up by. Rules 6 refuses such an entry, as it reads every entry exactly
// (internal/state/exact6_test.go), so the log is written on rules 1 to 5.
func TestALogWithOtherFormsReplaysAsWritten(t *testing.T) {
	for rules := 1; rules <= 5; rules++ {
		t.Run(fmt.Sprintf("rules %d", rules), func(t *testing.T) { otherFormsReplay(t, rules) })
	}
}

func otherFormsReplay(t *testing.T, rules int) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 3)
	g.rules = rules
	g.form = func(n int64, m proto.Message) proto.Message {
		if n%2 == 1 {
			return m
		}
		return otherForm(n/2, m)
	}
	g.genesis(5)
	g.grow(400, 0.4)
	log := readLog(t, path)
	match := map[int64]string{}
	made := 0
	for _, e := range log {
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			t.Fatal(err)
		}
		id, err := proto.MatchID(m)
		if err != nil {
			t.Fatal(err)
		}
		if id == e.ID {
			continue
		}
		match[e.Index] = id
		meta, _ := m.SwarmMeta()
		if mem := g.st.Members[meta.Author]; mem != nil && mem.N == meta.N && mem.Last != e.ID {
			t.Fatalf("%s's chain ends at %s, not at entry %d's id %s", meta.Author, mem.Last, e.Index, e.ID)
		}
		switch a, _ := m.Action(); a.Kind {
		case "proposal.create":
			if g.st.Proposals[state.ShortID("p-", e.ID)] == nil {
				t.Fatalf("entry %d made no proposal under its own id", e.Index)
			}
			made++
		case "task.create":
			if g.st.Tasks[state.ShortID("t-", e.ID)] == nil {
				t.Fatalf("entry %d made no task under its own id", e.Index)
			}
			made++
		}
	}
	if len(match) < 100 || made == 0 {
		t.Fatalf("%d entries in another form, %d of them proposals or tasks", len(match), made)
	}
	want, err := json.Marshal(g.st)
	if err != nil {
		t.Fatal(err)
	}
	check := func(b *Bridge) {
		t.Helper()
		b.mu.Lock()
		defer b.mu.Unlock()
		if got, _ := json.Marshal(b.st); string(got) != string(want) || b.st.Root() != g.st.Root() {
			t.Fatalf("the replica's state isn't the writer's: root %s, want %s", b.st.Root(), g.st.Root())
		}
		for i, id := range match {
			var from int64
			if at, ok := b.loggedMatchLocked(id, &from); !ok || at != i {
				t.Fatalf("entry %d isn't found by its message's normalized id: %d, %v", i, at, ok)
			}
			if at, ok := b.loggedMatchLocked(log[i].ID, new(int64)); !ok || at != i {
				t.Fatalf("entry %d isn't found by its own id", i)
			}
		}
	}
	dir := loadMembership(t, path, g, 300)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range log[300:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	check(b)
	b.Close()
	b2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b2.Close()
	check(b2)
	t.Logf("%d of %d entries in another form, %d of them proposals or tasks", len(match), len(log), made)
}
