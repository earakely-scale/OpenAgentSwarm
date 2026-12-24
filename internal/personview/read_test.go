package personview

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestCitedEntries checks the entries a proposal cites as the device reads them: each must be the checkpoint's log's
// entry at the index cited, in the order cited, by its inclusion proof; one the host changed, moved, left out or
// served from past the checkpoint is refused, and those that check are read as data, kind, author and text.
func TestCitedEntries(t *testing.T) {
	priv := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	var tree tlog.Tree
	var msgs []json.RawMessage
	for i := range 9 {
		var act any
		if i%3 != 2 {
			act = map[string]any{"oas": "msg.post"}
		}
		m, err := proto.NewMessage(testSwarm, act, fmt.Sprintf("post %d", i))
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: testSwarm, Author: fmt.Sprintf("cx-%d", i), N: 1}, priv); err != nil {
			t.Fatal(err)
		}
		c, err := proto.Canonical(m)
		if err != nil {
			t.Fatal(err)
		}
		msgs = append(msgs, c)
		if err := tree.Add(tlog.LeafFor(c)); err != nil {
			t.Fatal(err)
		}
	}
	const size = 8 // the checkpoint covers the first 8; entry 8 is logged after it
	root, err := tree.Root(size)
	if err != nil {
		t.Fatal(err)
	}
	cp := &tlog.Checkpoint{Size: size, Root: root}
	served := func(n int64, i int64) host.ProvedEntry {
		proof, err := tree.InclusionProof(n, i)
		if err != nil {
			t.Fatal(err)
		}
		return host.ProvedEntry{Entry: host.Entry{Index: i, Message: msgs[i]}, Inclusion: proof}
	}
	got, err := cited([]host.ProvedEntry{served(size, 5), served(size, 0)}, cp, []int64{5, 0})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprintf("[{5 sha256:%x  cx-5 post 5} {0 sha256:%x msg.post cx-0 post 0}]",
		tlog.LeafFor(msgs[5]), tlog.LeafFor(msgs[0])) {
		t.Fatalf("the entries cited: %v", got)
	}
	if got, err := cited(nil, cp, nil); err != nil || got != nil {
		t.Fatalf("no evidence: %v, %v", got, err)
	}
	changed := served(size, 4)
	changed.Message = json.RawMessage(strings.Replace(string(changed.Message), "post 4", "post 9", 1))
	moved := served(size, 4)
	moved.Index = 3
	for _, c := range []struct {
		name string
		es   []host.ProvedEntry
		want []int64
		why  string
	}{
		{"one left out", []host.ProvedEntry{served(size, 5)}, []int64{5, 0}, "served 1 entries for the 2"},
		{"in another order", []host.ProvedEntry{served(size, 0), served(size, 5)}, []int64{5, 0},
			"doesn't prove is its log's entry 5"},
		{"changed", []host.ProvedEntry{changed}, []int64{4}, "doesn't prove is its log's entry 4"},
		{"moved", []host.ProvedEntry{moved}, []int64{3}, "doesn't prove is its log's entry 3"},
		{"proved in a larger tree", []host.ProvedEntry{served(9, 4)}, []int64{4}, "doesn't prove"},
		{"past the checkpoint", []host.ProvedEntry{served(9, 8)}, []int64{8},
			"entry 8 isn't in the log the swarm's checkpoint covers, entries 0 to 7"},
		{"not JSON", []host.ProvedEntry{{Entry: host.Entry{Index: 1, Message: json.RawMessage("{")}}}, []int64{1},
			"entry 1 the host served"},
	} {
		if _, err := cited(c.es, cp, c.want); err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: %v, want %q", c.name, err, c.why)
		}
	}
}
