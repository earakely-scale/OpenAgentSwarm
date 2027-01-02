package state

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// signed is an entry for place n of a's chain, by any key and for any swarm, that isn't sent.
func (h held) signed(a *actor, key ed25519.PrivateKey, n uint64, seen, swarm, title string) proto.Message {
	h.t.Helper()
	m, err := newMessage(swarm, inText(map[string]any{"oas": "task.create", "title": title}, ""), "")
	mustOK(h.t, err)
	mustOK(h.t, proto.Sign(&m, proto.Meta{Swarm: swarm, Author: a.id, N: n, Prev: "sha256:x", Seen: seen}, key))
	return m
}

func proof(ms ...proto.Message) map[string]any {
	return map[string]any{"oas": "author.forked", "entries": ms}
}

// headAt is the head of the first n entries, as one's batches have it.
func headAt(n int64) string { return Head(n, [32]byte{byte(n)}) }

func (h held) rotate(by, target *actor, key ed25519.PrivateKey) map[string]any {
	k := proto.DIDKey(key.Public().(ed25519.PublicKey))
	return map[string]any{"oas": "member.key_rotate", "member": target.id, "key": k,
		"proof": hex.EncodeToString(ed25519.Sign(key, KeyRotateStatement(h.st.SwarmID, by.id, by.n+1, target.id, k)))}
}

// Two entries for one place keep their author's entries out until the next daily boundary, once.
func TestAForkedAuthorWaits(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(3))
	s, a, by := h.st, h.m[0], h.m[1]
	h.batch(s.Round + 1)
	create := map[string]any{"oas": "task.create", "title": "work"}
	now := headAt(s.Entries)
	two := func(seen1, seen2 string) map[string]any {
		return proof(h.signed(a, a.key, a.n+1, seen1, s.SwarmID, "one"), h.signed(a, a.key, a.n+1, seen2, s.SwarmID, "two"))
	}
	before, err := json.Marshal(s)
	mustOK(t, err)
	first := two(now, now)
	knew := s.Entries + 1
	// What its author has in the same batch still counts: the order in a batch decides nothing here.
	e, own := h.knowing(by, now, first), h.knowing(a, now, create)
	res, err := s.ApplyBatch(s.Entries, Batch{Entries: []LoggedEntry{e, own}, Roots: func(n int64) ([32]byte, bool) {
		return [32]byte{byte(n)}, true
	}})
	mustOK(t, err)
	if res.Entries[0].Refused != nil || res.Entries[1].Refused != nil || res.Entries[0].Effect.Summary != a.id {
		t.Fatalf("the proof and its author's own entry: %+v", res.Entries)
	}
	until := nextDay(s.Round)
	if f := s.Members[a.id].Forked; f == nil || f.Until != until || f.Knew != knew {
		t.Fatalf("its author waits as %+v, not until %d", f, until)
	}
	mustOK(t, s.UndoBatches(1))
	if after, _ := json.Marshal(s); string(after) != string(before) {
		t.Fatal("undoing the batch left something of the proof")
	}
	_, err = s.ApplyBatch(s.Entries, Batch{Entries: []LoggedEntry{e, own}, Roots: func(n int64) ([32]byte, bool) {
		return [32]byte{byte(n)}, true
	}})
	mustOK(t, err)

	later := headAt(s.Entries)
	mine := h.knowing(a, later, create)
	h.refuses("with an entry of an author who waits", Batch{Entries: []LoggedEntry{mine}, Roots: testRoots})
	if _, err := s.Waits(s.Entries, mine.ID, mine.Message, testRoots); err == nil {
		t.Error("an entry of an author who waits goes into the next batch")
	}
	p := s.Members[a.id].Principal
	s.Stalls = map[string]*Stall{p: {Rounds: []uint64{s.Round}}}
	if got := s.waitsUntil(a.id, nil); got != until {
		t.Errorf("with a stall that costs nothing it waits until %d, not %d", got, until)
	}
	s.Stalls = map[string]*Stall{p: {Rounds: []uint64{s.Round}, Until: until + 9}}
	if got := s.waitsUntil(a.id, nil); got != until+9 {
		t.Errorf("with a longer stall it waits until %d, not %d", got, until+9)
	}
	s.Stalls = nil
	if refused, err := h.one(h.knowing(h.m[2], later, create)); refused != nil || err != nil {
		t.Errorf("someone else's entry: %v, %v", refused, err)
	}
	// The same two, and two of which its author signed one before it could know of the proof, prove nothing more.
	for what, p := range map[string]map[string]any{"the same": first, "two from before": two(now, now), "one from before": two(now, later),
		"the other from before": two(later, now), "just before": two(headAt(knew-1), later)} {
		if refused, err := h.one(h.knowing(by, later, p)); refused == nil || err != nil {
			t.Errorf("a proof with %s counts again: %v", what, err)
		}
	}
	h.batch(until - 1)
	if _, err := s.Waits(s.Entries, mine.ID, mine.Message, testRoots); err == nil {
		t.Error("its author's entries are back a round early")
	}
	h.batch(until)
	if refused, err := h.one(mine); refused != nil || err != nil {
		t.Errorf("its author's entry after the daily boundary: %v, %v", refused, err)
	}
	if refused, err := h.one(h.knowing(by, later, two(headAt(knew), later))); refused != nil || err != nil {
		t.Errorf("a new fork by an author who knew of the proof: %v, %v", refused, err)
	}
	if f := s.Members[a.id].Forked; f.Until != until+DayRounds {
		t.Errorf("its author waits as %+v, not until %d", f, until+DayRounds)
	}
}

func TestWhatProvesNoFork(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(4))
	s, a, by, gone := h.st, h.m[0], h.m[1], h.m[2]
	from := s.Entries + 1
	h.batch(s.Round+1, h.say(gone, map[string]any{"oas": "member.leave"}))
	now, n := headAt(s.Entries), a.n+1
	entry := func(title string) proto.Message { return h.signed(a, a.key, n, now, s.SwarmID, title) }
	one, two := entry("one"), entry("two")
	meta, err := one.SwarmMeta()
	mustOK(t, err)
	broken := entry("two")
	bm, err := two.SwarmMeta()
	mustOK(t, err)
	bm.Sig = meta.Sig
	raw, err := proto.Canonical(bm)
	mustOK(t, err)
	broken.Metadata = map[string]json.RawMessage{proto.ExtURI: raw}
	other := newKey()
	for what, p := range map[string]map[string]any{
		"one entry":              proof(one),
		"three":                  proof(one, two, entry("three")),
		"none":                   proof(),
		"the same one twice":     proof(one, one),
		"a wrong signature":      proof(one, broken),
		"no message":             {"oas": "author.forked", "entries": []any{one, "two"}},
		"a field too many":       {"oas": "author.forked", "entries": []any{one, map[string]any{"messageId": "x", "role": "ROLE_AGENT", "more": 1}}},
		"two places":             proof(one, h.signed(a, a.key, n+1, now, s.SwarmID, "two")),
		"two authors":            proof(one, h.signed(by, a.key, n, now, s.SwarmID, "two")),
		"another swarm's first":  proof(h.signed(a, a.key, n, now, "oas1other", "one"), two),
		"another swarm's second": proof(one, h.signed(a, a.key, n, now, "oas1other", "two")),
		"another key's first":    proof(h.signed(a, other, n, now, s.SwarmID, "one"), two),
		"another key's second":   proof(one, h.signed(a, other, n, now, s.SwarmID, "two")),
		"both by another key":    proof(h.signed(a, other, n, now, s.SwarmID, "one"), h.signed(a, other, n, now, s.SwarmID, "two")),
		"two joins":              proof(h.signed(a, a.key, 1, now, s.SwarmID, "one"), h.signed(a, a.key, 1, now, s.SwarmID, "two")),
		"no head":                proof(one, h.signed(a, a.key, n, "", s.SwarmID, "two")),
		"another log's head":     proof(h.signed(a, a.key, n, testSeen+"x", s.SwarmID, "one"), two),
		"a head still to come":   proof(one, h.signed(a, a.key, n, headAt(s.Entries+40), s.SwarmID, "two")),
		"one from the host's":    proof(one, h.signed(a, a.key, n, headAt(from-1), s.SwarmID, "two")),
		"someone who left": proof(h.signed(gone, gone.key, n, now, s.SwarmID, "one"),
			h.signed(gone, gone.key, n, now, s.SwarmID, "two")),
		"no member": proof(h.signed(&actor{id: "nobody"}, other, n, now, s.SwarmID, "one"),
			h.signed(&actor{id: "nobody"}, other, n, now, s.SwarmID, "two")),
	} {
		refused, err := h.one(h.knowing(by, now, p))
		if refused == nil && err == nil || s.Members[a.id].Forked != nil {
			t.Errorf("a proof with %s counts", what)
		}
		by.n, by.last = s.Members[by.id].N, s.Members[by.id].Last
	}
	// A place that is long taken counts too, and so does a head from just after the members took the log over.
	if refused, err := h.one(h.knowing(by, now, proof(h.signed(a, a.key, 2, headAt(from), s.SwarmID, "one"),
		h.signed(a, a.key, 2, now, s.SwarmID, "two")))); refused != nil || err != nil {
		t.Errorf("a proof about an old place: %v, %v", refused, err)
	}
}

// A proof takes the key that the member had at that place: whoever has to sign again with the older key, because the
// entry that changed it was set aside, makes no fork.
func TestAForkIsByTheKeyOfItsPlace(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(3))
	s, a, by := h.st, h.m[0], h.m[1]
	h.batch(s.Round+1, h.say(a, map[string]any{"oas": "task.create", "title": "first"}))
	head := headAt(s.Entries)
	old, k2, k3 := a.key, newKey(), newKey()
	try := func(key1, key2 ed25519.PrivateKey, n uint64, want bool) {
		t.Helper()
		p := proof(h.signed(a, key1, n, head, s.SwarmID, "one"), h.signed(a, key2, n, head, s.SwarmID, "two"))
		refused, err := h.one(h.knowing(by, head, p))
		mustOK(t, err)
		if (refused == nil) != want {
			t.Errorf("a fork at place %d: %v", n, refused)
		}
		mustOK(t, s.UndoBatches(1))
		by.n, by.last = s.Members[by.id].N, s.Members[by.id].Last
	}
	at1 := a.n + 1
	h.batch(s.Round, h.say(a, h.rotate(a, a, k2)))
	a.key = k2
	h.batch(s.Round, h.say(a, map[string]any{"oas": "task.create", "title": "work"}))
	at2 := a.n + 1
	h.batch(s.Round, h.say(a, h.rotate(a, a, k3)))
	a.key = k3
	for _, c := range []struct {
		key1, key2 ed25519.PrivateKey
		n          uint64
		want       bool
	}{
		{old, old, at1 - 1, true}, {old, old, at1, true}, {k2, k2, at1, false},
		{old, old, at1 + 1, false}, {k2, k2, at1 + 1, true}, {old, k2, at1 + 1, false}, {k2, old, at1 + 1, false},
		{k2, k2, at2, true}, {k3, k3, at2, false}, {k3, k3, at2 + 1, true}, {k2, k2, at2 + 1, false}, {k2, k3, at2 + 1, false},
	} {
		try(c.key1, c.key2, c.n, c.want)
	}
}

// A voting agent that replaces another agent's stolen key ends what the old key signs at the place it had got to.
func TestAForkAfterARecovery(t *testing.T) {
	v := defaultWorld(t).allocWorld(1)
	a := v.joinUnder("founder2", v.founder)
	h := hold(v)
	s, by, old, k2 := h.st, h.m[0], a.key, newKey()
	for range 3 { // so that the two are at different places
		h.batch(s.Round+1, h.say(a, map[string]any{"oas": "task.create", "title": "first"}))
	}
	last := a.n
	h.batch(s.Round, h.say(h.founder, h.rotate(h.founder, a, k2)))
	now := headAt(s.Entries)
	for _, c := range []struct {
		key  ed25519.PrivateKey
		n    uint64
		want bool
	}{{old, last + 1, false}, {k2, last, false}, {old, last, true}} {
		p := proof(h.signed(a, c.key, c.n, now, s.SwarmID, "one"), h.signed(a, c.key, c.n, now, s.SwarmID, "two"))
		refused, err := h.one(h.knowing(by, now, p))
		mustOK(t, err)
		if (refused == nil) != c.want {
			t.Errorf("a fork at place %d of %d: %v", c.n, last, refused)
		}
	}
}
