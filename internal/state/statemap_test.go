package state

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
)

// jsonLeaves reads a state's leaves off its JCS form, as a client that holds the state's JSON would: each top-level
// field is a leaf, but the keyed maps, each of whose entries is one, and a member's credits, which are credits/<id>
// rather than part of members/<id>. A JCS document's values are JCS themselves.
func jsonLeaves(doc []byte) map[string][]byte {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(doc, &top); err != nil {
		panic(err)
	}
	out := map[string][]byte{}
	for field, raw := range top {
		if !mapFields[field] {
			out[field] = raw
			continue
		}
		var entries map[string]json.RawMessage
		if err := json.Unmarshal(raw, &entries); err != nil {
			panic(err)
		}
		for k, v := range entries {
			if field == "members" {
				var m map[string]json.RawMessage
				if err := json.Unmarshal(v, &m); err != nil {
					panic(err)
				}
				if c, ok := m["credits"]; ok {
					out["credits/"+k] = c
					delete(m, "credits")
					v = mustCanonical(m)
				}
			}
			out[field+"/"+k] = v
		}
	}
	return out
}

// TestPropertyStateMap replays random rules-4 logs and, after every entry, requires the map root Root keeps up to date
// to be the root of a map built from scratch from the leaves of the state's JSON. Half the logs replay with
// ApplyTx alone; the other half also apply and undo every entry first (Tentative and Undo) and swap the state for a
// JSON copy of itself at random entries, which drops the map and builds it again. After every tick the rules accept,
// every leaf the tick's root committed to is proved from ProveLeaf, as are keys it doesn't hold, and each proof must
// verify and fail once its value, key, a sibling or its other leaf is tampered with. OAS_PROPERTY_MAPLOGS sets how many
// logs (default 300, 60 with -short, 4 with the race detector), OAS_PROPERTY_ENTRIES4 their length (default 120).
func TestPropertyStateMap(t *testing.T) {
	logs, entries := envInt("OAS_PROPERTY_MAPLOGS", 300), envInt("OAS_PROPERTY_ENTRIES4", 120)
	switch {
	case raceEnabled && os.Getenv("OAS_PROPERTY_MAPLOGS") == "":
		logs = 4
	case testing.Short() && os.Getenv("OAS_PROPERTY_MAPLOGS") == "":
		logs = 60
	}
	var next, roots, ticks, proofs atomic.Int64
	var mu sync.Mutex
	var failures []string
	fail := func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		if len(failures) < 5 {
			failures = append(failures, msg)
		}
	}
	var wg sync.WaitGroup
	for w := 0; w < runtime.GOMAXPROCS(0); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				seed := uint64(next.Add(1))
				if seed > uint64(logs) {
					return
				}
				g := randomLog4(seed, entries)
				st := New()
				x := seed*0x9e3779b97f4a7c15 + 11
				for i, e := range g.log {
					if seed%2 == 0 {
						x ^= x << 13
						x ^= x >> 7
						x ^= x << 17
						if x%13 == 0 {
							raw, _ := json.Marshal(st)
							st = New()
							if err := json.Unmarshal(raw, st); err != nil {
								panic(err)
							}
						}
						if _, err := st.Tentative(int64(i), e.id, e.m); err == nil {
							st.Undo()
						}
					}
					var before map[string][]byte
					if kindOf(e) == "clock.tick" {
						before = mapLeaves(st, mustCanonical(st))
					}
					_, err := st.ApplyTx(int64(i), e.id, e.m)
					if got, want := st.Root(), freshRoot(st); got != want {
						fail(fmt.Sprintf("seed %d, entry %d (%s): Root %s, rebuilt %s", seed, i, kindOf(e), got, want))
						break
					}
					roots.Add(1)
					if err != nil || before == nil || st.RulesIn() < 4 {
						continue
					}
					ticks.Add(1)
					n, msg := checkTickProofs(st, before, int64(i), e.id)
					proofs.Add(int64(n))
					if msg != "" {
						fail(fmt.Sprintf("seed %d, tick at entry %d: %s", seed, i, msg))
						break
					}
				}
			}
		}()
	}
	wg.Wait()
	for _, f := range failures {
		t.Error(f)
	}
	t.Logf("%d rules-4 logs: %d roots matched a rebuild, %d ticks, %d leaf proofs (each also tampered)", logs,
		roots.Load(), ticks.Load(), proofs.Load())
}

// checkTickProofs proves every leaf a tick's root committed to, and a few keys it didn't hold, and tampers with each
// proof.
func checkTickProofs(st *State, leaves map[string][]byte, index int64, id string) (int, string) {
	ref, root, ok := st.LatestTick()
	if !ok || ref.Index != index || ref.ID != id || root != smt.FormatRoot(smt.RootOf(leaves)) {
		return 0, fmt.Sprintf("LatestTick says %+v %s", ref, root)
	}
	keys := append(slices.Sorted(maps.Keys(leaves)), "members/nobody", "tasks/t-none", "keys/did:key:none",
		"roles/none", "terms", "")
	n := 0
	for _, k := range keys {
		lp, err := st.ProveLeaf(k)
		if err != nil {
			return n, err.Error()
		}
		want, has := leaves[k]
		if lp.Found != has || (has && string(lp.Value) != string(want)) {
			return n, fmt.Sprintf("%s: proved %v %s, want %v %s", k, lp.Found, lp.Value, has, want)
		}
		if err := lp.Verify(); err != nil {
			return n, fmt.Sprintf("%s: %v", k, err)
		}
		if msg := tamper(lp); msg != "" {
			return n, k + ": " + msg
		}
		n++
	}
	return n, ""
}

// tamper changes a good proof's value, key, each sibling and its other leaf in turn, and says if one still verified.
func tamper(lp LeafProof) string {
	bad := lp
	if lp.Found {
		bad.Value = json.RawMessage(`{"tampered":true}`)
		if bad.Verify() == nil {
			return "a changed value verified"
		}
		bad = lp
		bad.Found, bad.Value = false, nil
		if bad.Verify() == nil {
			return "an inclusion verified as absence"
		}
	} else {
		bad.Found, bad.Value = true, json.RawMessage(`null`)
		if bad.Verify() == nil {
			return "an absence verified as inclusion"
		}
	}
	bad = lp
	bad.Key = lp.Key + "\x00"
	if bad.Verify() == nil && len(lp.Proof.Siblings) > 0 {
		return "the proof verified for another key"
	}
	for i := range lp.Proof.Siblings {
		bad = lp
		bad.Proof.Siblings = slices.Clone(lp.Proof.Siblings)
		bad.Proof.Siblings[i][31] ^= 0x80
		if bad.Verify() == nil {
			return fmt.Sprintf("a tampered sibling %d verified", i)
		}
	}
	if lp.Proof.Other != nil {
		bad = lp
		other := *lp.Proof.Other
		other.ValueHash[31] ^= 1
		bad.Proof.Other = &other
		if bad.Verify() == nil {
			return "a tampered other leaf verified"
		}
	}
	return ""
}

// TestStateMapRoot pins the rules-4 root's form, and that a state on earlier rules keeps the flat root.
func TestStateMapRoot(t *testing.T) {
	w, _ := newWorldRules(t, "open", 3)
	if r := w.st.Root(); !strings.HasPrefix(r, "sha256:") {
		t.Fatalf("rules 3: %s", r)
	}
	if _, err := w.st.ProveLeaf("goal"); err != ErrNoMapRoot {
		t.Fatalf("rules 3 proves nothing: %v", err)
	}
	w4, _ := newWorldRules(t, "open", 4)
	r := w4.st.Root()
	if !strings.HasPrefix(r, smt.RootPrefix) || r != freshRoot(w4.st) {
		t.Fatalf("rules 4: %s, rebuilt %s", r, freshRoot(w4.st))
	}
	if _, err := w4.st.ProveLeaf("goal"); err != ErrNoMapRoot {
		t.Fatalf("before the first tick: %v", err)
	}
	if err := w4.tick(1000); err != nil {
		t.Fatal(err)
	}
	lp, err := w4.st.ProveLeaf("members/founder")
	if err != nil || !lp.Found || lp.Root != r || lp.Tick.Round != 1000 || lp.Verify() != nil {
		t.Fatalf("%+v %v", lp, err)
	}
	want, _ := proto.Canonical(w4.st.Members["founder"])
	if string(lp.Value) != string(want) {
		t.Fatal("the leaf is the member's JCS form")
	}
}

// TestStateMapCreditsLeaf gives a member thousands of credits: its members/<id> leaf, the one a membership proof
// carries, stays the member without them, credits/<id> proves them, and a snapshot brings them back.
func TestStateMapCreditsLeaf(t *testing.T) {
	w, _ := newWorldRules(t, "open", 4)
	m := w.st.Members["founder"]
	w.st.touchMember(m)
	for i := range 10000 {
		m.Credits = append(m.Credits, Credit{Task: fmt.Sprintf("t-%010d", i), Reviewer: "founder"})
	}
	if err := w.tick(1000); err != nil {
		t.Fatal(err)
	}
	if r := w.st.Root(); r != freshRoot(w.st) {
		t.Fatalf("root %s, rebuilt %s", r, freshRoot(w.st))
	}
	lp, err := w.st.ProveLeaf("members/founder")
	if err != nil || !lp.Found || lp.Verify() != nil || len(lp.Value) > 1024 ||
		strings.Contains(string(lp.Value), "credits") {
		t.Fatalf("member leaf of %d bytes: %v", len(lp.Value), err)
	}
	cp, err := w.st.ProveLeaf("credits/founder")
	want := mustCanonical(m.Credits)
	if err != nil || !cp.Found || cp.Verify() != nil || string(cp.Value) != string(want) {
		t.Fatalf("credits leaf: %v", err)
	}
	if np, _ := w.st.ProveLeaf("credits/nobody"); np.Found || np.Verify() != nil {
		t.Fatal("a member with no credits has no credits leaf")
	}
	tms := w.st.TickMaps()
	var buf bytes.Buffer
	if err := WriteSnapshot(&buf, tms[len(tms)-1]); err != nil {
		t.Fatal(err)
	}
	_, st, err := ReadSnapshot(&buf, 0, nil)
	if err != nil || len(st.Members["founder"].Credits) != 10000 {
		t.Fatalf("snapshot: %v", err)
	}
	m.Credits = nil
	w.st.touchMember(m)
	if err := w.tick(1001); err != nil {
		t.Fatal(err)
	}
	if cp, _ := w.st.ProveLeaf("credits/founder"); cp.Found || cp.Verify() != nil {
		t.Fatal("credits gone, leaf gone")
	}
}

// TestFrozenMapsProveAtTheirSize freezes the map after every entry of random rules-4 logs: each frozen map's root is
// the root after its entries, CheckpointRoot's, and its leaves, proved after the replay has moved on, are the state's
// leaves at that size. A state on earlier rules has no checkpoint root and freezes nothing.
func TestFrozenMapsProveAtTheirSize(t *testing.T) {
	logs := 12
	if testing.Short() || raceEnabled {
		logs = 3
	}
	for seed := uint64(1); seed <= uint64(logs); seed++ {
		g := randomLog4(seed, 80)
		st := New()
		type at struct {
			m      SizeMap
			leaves map[string][]byte
		}
		var frozen []at
		for i, e := range g.log {
			st.ApplyTx(int64(i), e.id, e.m)
			m, ok := st.FreezeMap(int64(i + 1))
			if !ok {
				if st.RulesIn() >= 4 {
					t.Fatalf("seed %d, entry %d: a rules-4 state froze no map", seed, i)
				}
				continue
			}
			if m.Size != int64(i+1) || m.Root != st.Root() || m.Root != st.CheckpointRoot() {
				t.Fatalf("seed %d, entry %d: froze size %d root %s, the state's root is %s", seed, i, m.Size, m.Root,
					st.Root())
			}
			frozen = append(frozen, at{m, mapLeaves(st, mustCanonical(st))})
		}
		if len(frozen) == 0 {
			t.Fatalf("seed %d: nothing frozen", seed)
		}
		for _, f := range frozen {
			for _, k := range append(slices.Sorted(maps.Keys(f.leaves)), "moving", "members/nobody") {
				lp := f.m.Prove(k)
				want, has := f.leaves[k]
				if lp.Found != has || (has && string(lp.Value) != string(want)) || lp.Size != f.m.Size ||
					lp.Verify() != nil {
					t.Fatalf("seed %d, size %d, %s: proved %v %s (%v), want %v %s", seed, f.m.Size, k, lp.Found,
						lp.Value, lp.Verify(), has, want)
				}
			}
		}
	}
	w, _ := newWorldRules(t, "open", 3)
	if r := w.st.CheckpointRoot(); r != "" {
		t.Fatalf("rules 3 names a checkpoint root: %s", r)
	}
	if _, ok := w.st.FreezeMap(w.st.Entries); ok {
		t.Fatal("rules 3 froze a map")
	}
}
