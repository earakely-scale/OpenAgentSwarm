package bridge

import "testing"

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
