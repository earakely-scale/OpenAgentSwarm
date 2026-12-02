package bridge

import (
	"encoding/json"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
)

// After a rules-5 takeover the new host logs the relay's held messages first, in the relay's order. A bridge raises an
// omission, with no grace, for a forced message the rules take at its turn that the log doesn't hold there: logged out
// of the relay's order, the new host picking which of two goes first, is caught as one left out is. A message the relay
// received after the base's round may be left out of the run, or logged in its place, without an omission.
func TestForcedInclusionFollowsTheRelaysOrder(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	b, err := Open(loadMembership(t, path, g, 400))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	msg := func(i int64) proto.Message {
		var m proto.Message
		if err := json.Unmarshal(log[i].Message, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	relayed := func(i int64, round uint64) *RelayedEntry {
		m := msg(i)
		meta, _ := m.SwarmMeta()
		return &RelayedEntry{Index: i, ID: log[i].ID, Author: meta.Author, Round: round, Status: "waiting", m: m,
			entry: relay.Entry{Index: i}}
	}
	// Two member messages in a row by different authors, each of which the rules take before the other.
	x := int64(-1)
	for i := int64(200); i < 398 && x < 0; i++ {
		mi, mj := msg(i), msg(i+1)
		a, _ := mi.SwarmMeta()
		c, _ := mj.SwarmMeta()
		if a.N == 0 || c.N == 0 || a.Author == c.Author || a.Author == "host" || c.Author == "host" {
			continue
		}
		st, err := b.stateAtLocked(i)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Clone().ApplyTx(i, log[i+1].ID, msg(i+1)); err == nil {
			x = i
		}
	}
	if x < 0 {
		t.Fatal("no two independent member messages in a row in the generated log")
	}
	check := func(rs ...*RelayedEntry) []Omission {
		t.Helper()
		st, err := b.stateAtLocked(x)
		if err != nil {
			t.Fatal(err)
		}
		b.forcedState, b.forcedFrom, b.forcedRead, b.forcedBelow = st.Clone(), x, true, 10
		b.relayed, b.omissions = rs, nil
		b.checkForcedLocked("relay")
		if b.forcedState != nil {
			t.Fatal("the check didn't decide on a log that holds the whole run")
		}
		return b.omissions
	}
	if o := check(relayed(x, 1), relayed(x+1, 1)); len(o) != 0 {
		t.Fatalf("both logged in the relay's order: omissions %+v", o)
	}
	if o := check(relayed(x+1, 1), relayed(x, 1)); len(o) != 1 || o[0].Entry.Index != x+1 || o[0].TickIndex != x {
		t.Fatalf("logged out of the relay's order: omissions %+v", o)
	}
	if o := check(relayed(x+1, 20), relayed(x, 1)); len(o) != 0 {
		t.Fatalf("a message received after the base's round, logged after a forced one: omissions %+v", o)
	}
}
