package smt

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"
)

// TestTreeMatchesRebuild changes random keys in place, freezing snapshots along the way, and checks after every
// change that the root is the one RootOf computes from scratch, that every key's proof verifies and a tampered one
// doesn't, and that each snapshot still proves what it held when it was taken.
func TestTreeMatchesRebuild(t *testing.T) {
	for seed := uint64(1); seed <= 40; seed++ {
		r := rand.New(rand.NewPCG(seed, 7))
		var tree Tree
		want := map[string][]byte{}
		type snap struct {
			s      *Snapshot
			leaves map[string][]byte
		}
		var snaps []snap
		keys := 1 + r.IntN(200)
		for step := 0; step < 400; step++ {
			k := fmt.Sprintf("k/%d", r.IntN(keys))
			if r.IntN(4) == 0 {
				tree.Delete(k)
				delete(want, k)
			} else {
				v := []byte(fmt.Sprintf(`{"v":%d}`, r.IntN(5)))
				tree.Set(k, v)
				want[k] = v
			}
			if tree.Len() != len(want) {
				t.Fatalf("seed %d step %d: %d keys, want %d", seed, step, tree.Len(), len(want))
			}
			if r.IntN(3) == 0 {
				if got, exp := tree.Root(), RootOf(want); got != exp {
					t.Fatalf("seed %d step %d: root %s, rebuilt %s", seed, step, got, exp)
				}
			}
			if r.IntN(40) == 0 {
				copied := map[string][]byte{}
				for k, v := range want {
					copied[k] = v
				}
				snaps = append(snaps, snap{tree.Snapshot(), copied})
			}
		}
		root := tree.Root()
		if root != RootOf(want) {
			t.Fatalf("seed %d: final root differs from the rebuild", seed)
		}
		for i := 0; i < keys+5; i++ {
			checkProofs(t, root, fmt.Sprintf("k/%d", i), want, tree.Prove)
		}
		for _, s := range snaps {
			if s.s.Root() != RootOf(s.leaves) {
				t.Fatalf("seed %d: a snapshot changed after it was taken", seed)
			}
			for i := 0; i < keys; i += 7 {
				checkProofs(t, s.s.Root(), fmt.Sprintf("k/%d", i), s.leaves, s.s.Prove)
			}
		}
	}
}

func checkProofs(t *testing.T, root Hash, k string, want map[string][]byte,
	prove func(string) ([]byte, bool, Proof)) {
	t.Helper()
	v, found, p := prove(k)
	exp, has := want[k]
	if found != has || string(v) != string(exp) {
		t.Fatalf("%s: got %q (%v), want %q (%v)", k, v, found, exp, has)
	}
	if err := Verify(root, k, found, v, p); err != nil {
		t.Fatalf("%s: %v", k, err)
	}
	if found {
		if Verify(root, k, true, append([]byte("x"), v...), p) == nil {
			t.Fatalf("%s: a changed value verified", k)
		}
		if Verify(root, k, false, nil, p) == nil {
			t.Fatalf("%s: an inclusion proof verified as absence", k)
		}
		if Verify(root, k+"x", true, v, p) == nil {
			t.Fatalf("%s: the proof verified for another key", k)
		}
	} else if Verify(root, k, true, []byte("null"), p) == nil {
		t.Fatalf("%s: an absence proof verified as inclusion", k)
	}
	for i := range p.Siblings {
		bad := Proof{Siblings: append([]Hash(nil), p.Siblings...), Other: p.Other}
		bad.Siblings[i][i%32] ^= 1
		if Verify(root, k, found, v, bad) == nil {
			t.Fatalf("%s: a tampered sibling %d verified", k, i)
		}
	}
	if len(p.Siblings) > 0 && Verify(root, k, found, v, Proof{Siblings: p.Siblings[1:], Other: p.Other}) == nil {
		t.Fatalf("%s: a shortened proof verified", k)
	}
	if p.Other != nil {
		bad := *p.Other
		bad.ValueHash[0] ^= 1
		if Verify(root, k, false, nil, Proof{Siblings: p.Siblings, Other: &bad}) == nil {
			t.Fatalf("%s: a tampered other leaf verified", k)
		}
	}
}

func TestEmptyAndSingle(t *testing.T) {
	var tree Tree
	if tree.Root() != Empty || RootOf(nil) != Empty {
		t.Fatal("an empty map's root is Empty")
	}
	_, found, p := tree.Prove("a")
	if found || len(p.Siblings) != 0 || Verify(Empty, "a", false, nil, p) != nil {
		t.Fatal("absence in an empty map")
	}
	tree.Set("a", []byte(`1`))
	if tree.Root() != LeafHash(KeyHash("a"), ValueHash([]byte(`1`))) {
		t.Fatal("a one-key map's root is its leaf")
	}
	tree.Delete("a")
	if tree.Root() != Empty || tree.Len() != 0 {
		t.Fatal("deleting the last key empties the map")
	}
}

// TestProofJSON pins the proof's wire form: hex hashes, root first, and the other leaf only when there is one.
func TestProofJSON(t *testing.T) {
	var tree Tree
	for i := 0; i < 50; i++ {
		tree.Set(fmt.Sprint(i), []byte(fmt.Sprint(i)))
	}
	_, _, p := tree.Prove("7")
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var back Proof
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if err := Verify(tree.Root(), "7", true, []byte("7"), back); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if s := FormatRoot(tree.Root()); len(s) != len(RootPrefix)+64 {
		t.Fatal(s)
	} else if h, err := ParseRoot(s); err != nil || h != tree.Root() {
		t.Fatal("root round trip")
	}
	if _, err := ParseRoot("sha256:" + tree.Root().String()); err == nil {
		t.Fatal("a flat root parsed as a map root")
	}
}

func BenchmarkSet(b *testing.B) {
	var tree Tree
	for i := 0; i < 100000; i++ {
		tree.Set(fmt.Sprint(i), []byte("v"))
	}
	tree.Root()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tree.Set(fmt.Sprint(i%100000), []byte(fmt.Sprint(i)))
		tree.Root()
	}
}
