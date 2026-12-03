package bridge

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// A relay entry the host hasn't logged is looked for again on every relay poll. The first look walks the log; each
// later one walks only what was logged since, where it used to walk the whole log every time, with b.mu held.
func TestRelayEntriesAreLookedForInWhatWasLoggedSince(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g.st.SwarmID, 300)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	later, early := &RelayedEntry{ID: log[350].ID}, &RelayedEntry{ID: log[120].ID}
	look := func(r *RelayedEntry) (int64, bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.loggedLocked(r.ID, &r.searched)
	}
	if _, ok := look(later); ok || later.searched != 300 {
		t.Fatalf("found entry 350 in a log of 300, or looked through %d", later.searched)
	}
	if i, ok := look(early); !ok || i != 120 {
		t.Fatalf("the first look found entry 120 at %d, %v", i, ok)
	}
	for _, e := range log[300:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if i, ok := look(later); !ok || i != 350 || later.searched != 400 {
		t.Fatalf("entry 350, logged since the last look, found at %d, %v; looked through %d", i, ok, later.searched)
	}
	if _, ok := look(early); ok {
		t.Fatal("a later look walked the entries an earlier one had")
	}
	// An exit's rewind drops the entries past the base: they are looked through again as the new host logs them.
	b.mu.Lock()
	b.relayed = []*RelayedEntry{later}
	b.mu.Unlock()
	b.truncate(250)
	if later.searched != 250 {
		t.Fatalf("after a rewind to 250 the entry counts %d entries looked through", later.searched)
	}
	for _, e := range log[250:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if i, ok := look(later); !ok || i != 350 {
		t.Fatalf("after the rewind, entry 350 found at %d, %v", i, ok)
	}
}

// TestARelayedMessageNamingAFileIsNoOmission: a relayed message that names a file is never an omission. The relay
// carries no files, so a host that took the swarm over, or any host its author didn't upload the file to, can't log
// it from the relay, and leaving it out proves nothing against that host. A message naming no file is still omitted
// once the grace has passed.
func TestARelayedMessageNamingAFileIsNoOmission(t *testing.T) {
	// Rules 3, whose tasks are submitted as soon as they are claimed, without rules 5's claim windows.
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 7)
	founder := &loadActor{id: "founder", key: g.key()}
	if !g.send(founder, state.Genesis{Kind: "swarm.genesis", Name: "load", Goal: "Carry a load",
		Join: state.Join{Mode: "open"}, HostKey: proto.DIDKey(g.host.key.Public().(ed25519.PublicKey)), Rules: 3,
		Policy: state.Policy{Voting: "all", MinOpen: 1, MaxOpen: 20}}, "", nil) {
		t.Fatal("genesis refused")
	}
	g.members, g.byID[founder.id] = append(g.members, founder), founder
	for i := 0; i < 5; i++ {
		a := &loadActor{id: fmt.Sprintf("load-%d", i), key: g.key()}
		if !g.send(a, map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
			t.Fatalf("join of %s refused", a.id)
		}
		g.members, g.byID[a.id] = append(g.members, a), a
	}
	g.grow(400, 0.3)
	log := readLog(t, path)
	check := func(kind string, files bool) string {
		t.Helper()
		for i := 150; i < len(log); i++ {
			var m proto.Message
			if json.Unmarshal(log[i].Message, &m) != nil {
				continue
			}
			a, _ := m.Action()
			meta, _ := m.SwarmMeta()
			if a.Kind != kind || (len(state.NamedFiles(m)) > 0) != files {
				continue
			}
			b, err := Open(loadMembership(t, path, g.st.SwarmID, int64(i)))
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			b.mu.Lock()
			defer b.mu.Unlock()
			// Received at round 0, so the grace has long passed at the log's last tick.
			r := &RelayedEntry{ID: log[i].ID, Author: meta.Author, Kind: kind, Status: "waiting", m: m}
			b.relayed = []*RelayedEntry{r}
			b.tickRounds = []tickAt{{index: int64(i - 1), round: b.st.Round}}
			b.checkRelayedLocked("relay-1")
			return r.Status
		}
		kinds := map[string]int{}
		for _, e := range log {
			var m proto.Message
			json.Unmarshal(e.Message, &m)
			a, _ := m.Action()
			kinds[a.Kind]++
		}
		t.Fatalf("no %s past entry 150 (naming files: %v): %v", kind, files, kinds)
		return ""
	}
	if s := check("task.submit", true); s != "waiting" {
		t.Fatalf("a relayed task.submit naming a file, past the grace: %s", s)
	}
	if s := check("msg.post", false); s != "omitted" {
		t.Fatalf("a relayed post, past the grace: %s", s)
	}
}
