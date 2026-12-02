package bridge

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// A relay entry the host hasn't logged is looked for again on every relay poll. The first look walks the log; each
// later one walks only what was logged since, where it used to walk the whole log every time, with b.mu held.
func TestRelayEntriesAreLookedForInWhatWasLoggedSince(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 300)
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

// A relayed message whose author's chain is past this replica's, which lacks the author's earlier messages (the host
// didn't serve them, or didn't log them), waits until the replica catches up: it counts toward the host's stall, and
// once the replica holds the earlier messages it is checked as any other. It used to count as superseded for good, so
// a member short of the log never found a dead host failed from another member's relayed message, never signed the
// exit, and an exit that needed its signature never completed (trace validation of formal/exit, internal/e2e).
func TestARelayedMessageAheadOfTheReplicaWaits(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 300)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var r *RelayedEntry
	at := 0
	for i := 300; i < len(log) && r == nil; i++ {
		var m proto.Message
		if json.Unmarshal(log[i].Message, &m) != nil {
			continue
		}
		meta, err := m.SwarmMeta()
		if mem := b.State().Members[meta.Author]; err == nil && mem != nil && meta.N > mem.N+1 {
			// Received after every tick in the log, so no grace has passed.
			r = &RelayedEntry{ID: log[i].ID, Author: meta.Author, Round: 1 << 40, Status: "waiting", m: m, n: meta.N}
			at = i
		}
	}
	if r == nil {
		t.Fatal("no message past 300 whose author has an earlier one past 300")
	}
	check := func() string {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.relayed = []*RelayedEntry{r}
		b.checkRelayedLocked("relay-1")
		return r.Status
	}
	if s := check(); s != "waiting" {
		t.Fatalf("entry %d's message, its author's earlier ones not held: %s", at, s)
	}
	b.mu.Lock()
	b.lastAdvance, b.waitingSince = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
	finding := b.failureLocked()
	b.mu.Unlock()
	if finding != "stall" {
		t.Fatalf("a replica behind a relayed message that has waited an hour finds %q", finding)
	}
	for _, e := range log[300:at] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if s := check(); s != "waiting" {
		t.Fatalf("entry %d's message, the replica just short of it: %s", at, s)
	}
	if err := b.applyEntry(log[at], 0); err != nil {
		t.Fatal(err)
	}
	if s := check(); s != "logged" {
		t.Fatalf("entry %d's message once logged: %s", at, s)
	}
}
