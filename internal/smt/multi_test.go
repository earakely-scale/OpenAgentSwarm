package smt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"
)

// TestMultiProof proves random subsets of random trees at once, and checks that every proof verifies against the
// tree's root and against RootOf's, and that every tampering fails: a changed value, a key added, dropped or named
// twice, a depth moved, a hash changed, dropped, added or swapped, and a proof against another root.
func TestMultiProof(t *testing.T) {
	cases := 0
	for seed := uint64(1); seed <= 300; seed++ {
		r := rand.New(rand.NewPCG(seed, 11))
		var tree Tree
		leaves := map[string][]byte{}
		n := 1 + r.IntN(300)
		if seed%10 == 0 {
			n = 1 + r.IntN(3)
		}
		var names []string
		for i := 0; i < n; i++ {
			k := fmt.Sprintf("anon:%016x", r.Uint64())
			v := []byte(fmt.Sprintf(`{"agents":[{"id":"a%d","key":"k%d"}]}`, i, r.IntN(1000)))
			tree.Set(k, v)
			leaves[k] = v
			names = append(names, k)
		}
		root := tree.Root()
		if root != RootOf(leaves) {
			t.Fatalf("seed %d: the tree's root isn't RootOf's", seed)
		}
		snap := tree.Snapshot()
		for trial := 0; trial < 12; trial++ {
			cases++
			pick := subset(r, names)
			got, p, err := snap.ProveMulti(pick)
			if err != nil {
				t.Fatalf("seed %d: proving %d of %d keys: %v", seed, len(pick), n, err)
			}
			if len(got) != len(pick) {
				t.Fatalf("seed %d: %d values for %d keys", seed, len(got), len(pick))
			}
			for _, kv := range got {
				if !bytes.Equal(kv.Value, leaves[kv.Key]) {
					t.Fatalf("seed %d: %s proved holding %s, not %s", seed, kv.Key, kv.Value, leaves[kv.Key])
				}
			}
			shuffled := append([]KV(nil), got...)
			r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			if err := VerifyMulti(root, shuffled, p); err != nil {
				t.Fatalf("seed %d: a proof of %d of %d keys doesn't verify: %v", seed, len(pick), n, err)
			}
			raw, _ := json.Marshal(p)
			var back MultiProof
			if json.Unmarshal(raw, &back) != nil || VerifyMulti(root, got, back) != nil {
				t.Fatalf("seed %d: a proof doesn't survive JSON", seed)
			}
			for _, tamper := range tamperings(r, got, p, names, leaves) {
				if VerifyMulti(root, tamper.leaves, tamper.p) == nil {
					t.Fatalf("seed %d: a proof %s still verifies", seed, tamper.what)
				}
			}
			var other Hash
			other[r.IntN(32)] = 1
			if VerifyMulti(other, got, p) == nil {
				t.Fatalf("seed %d: a proof verifies against another root", seed)
			}
		}
		if _, _, err := snap.ProveMulti([]string{"anon:absent"}); err == nil {
			t.Fatalf("seed %d: proved a key the tree doesn't hold", seed)
		}
		if _, _, err := snap.ProveMulti([]string{names[0], names[0]}); err == nil {
			t.Fatalf("seed %d: proved a key twice", seed)
		}
	}
	if VerifyMulti(Empty, nil, MultiProof{}) == nil {
		t.Fatal("a proof of no keys verifies")
	}
	t.Logf("%d multiproofs, each with its tamperings", cases)
}

func subset(r *rand.Rand, names []string) []string {
	var out []string
	share := r.Float64()
	for _, k := range names {
		if r.Float64() < share {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		out = append(out, names[r.IntN(len(names))])
	}
	return out
}

type tampered struct {
	what   string
	leaves []KV
	p      MultiProof
}

func tamperings(r *rand.Rand, got []KV, p MultiProof, names []string, leaves map[string][]byte) []tampered {
	cp := func() ([]KV, MultiProof) {
		return append([]KV(nil), got...), MultiProof{Depths: append([]int(nil), p.Depths...),
			Hashes: append([]Hash(nil), p.Hashes...)}
	}
	var out []tampered
	{
		l, q := cp()
		i := r.IntN(len(l))
		l[i].Value = append(append([]byte(nil), l[i].Value...), ' ')
		out = append(out, tampered{"with a value changed", l, q})
	}
	if len(got) < len(names) {
		l, q := cp()
		for _, k := range names {
			if !containsKey(l, k) {
				l = append(l, KV{k, leaves[k]})
				q.Depths = append(q.Depths, q.Depths[0])
				break
			}
		}
		out = append(out, tampered{"with a key added", l, q})
	}
	if len(got) > 1 {
		l, q := cp()
		i := r.IntN(len(l))
		l = append(l[:i], l[i+1:]...)
		q.Depths = append(q.Depths[:i], q.Depths[i+1:]...)
		out = append(out, tampered{"with a key dropped", l, q})
		l, q = cp()
		l[0] = l[1]
		out = append(out, tampered{"naming a key twice", l, q})
	}
	{
		l, q := cp()
		i := r.IntN(len(q.Depths))
		q.Depths[i] += 1 + r.IntN(3)
		out = append(out, tampered{"with a leaf deeper", l, q})
		if p.Depths[i] > 0 {
			l, q = cp()
			q.Depths[i]--
			out = append(out, tampered{"with a leaf higher", l, q})
		}
	}
	if len(p.Hashes) > 0 {
		l, q := cp()
		i := r.IntN(len(q.Hashes))
		q.Hashes[i][r.IntN(32)] ^= 1 << r.IntN(8)
		out = append(out, tampered{"with a hash changed", l, q})
		l, q = cp()
		q.Hashes = q.Hashes[:len(q.Hashes)-1]
		out = append(out, tampered{"with a hash dropped", l, q})
		if len(p.Hashes) > 1 && p.Hashes[0] != p.Hashes[len(p.Hashes)-1] {
			l, q = cp()
			q.Hashes[0], q.Hashes[len(q.Hashes)-1] = q.Hashes[len(q.Hashes)-1], q.Hashes[0]
			out = append(out, tampered{"with hashes swapped", l, q})
		}
	}
	{
		l, q := cp()
		q.Hashes = append(q.Hashes, Empty)
		out = append(out, tampered{"with a hash added", l, q})
	}
	return out
}

func containsKey(l []KV, k string) bool {
	for _, kv := range l {
		if kv.Key == k {
			return true
		}
	}
	return false
}

// TestMultiProofSize reports the hashes a multiproof of two-thirds of a map carries, against single proofs: about
// one per key, where single proofs carry about log2 of the leaves each.
func TestMultiProofSize(t *testing.T) {
	for _, n := range []int{10, 100, 1000, 10000} {
		var tree Tree
		var names []string
		r := rand.New(rand.NewPCG(uint64(n), 3))
		for i := 0; i < n; i++ {
			k := fmt.Sprintf("anon:%016x", r.Uint64())
			tree.Set(k, []byte(`{}`))
			names = append(names, k)
		}
		r.Shuffle(n, func(i, j int) { names[i], names[j] = names[j], names[i] })
		k := (2*n + 2) / 3
		_, p, err := tree.ProveMulti(names[:k])
		if err != nil {
			t.Fatal(err)
		}
		single := 0
		for _, name := range names[:k] {
			_, _, sp := tree.Prove(name)
			single += len(sp.Siblings)
		}
		t.Logf("%5d leaves, %5d proved: %5d hashes in one multiproof, %6d in %d single proofs", n, k, len(p.Hashes),
			single, k)
		if 4*len(p.Hashes) > 5*k || 5*len(p.Hashes) > single {
			t.Errorf("%d leaves: a multiproof of %d carries %d hashes, against %d in single proofs", n, k,
				len(p.Hashes), single)
		}
	}
}
