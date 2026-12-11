package smt

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"slices"
)

// Tree is a sparse Merkle map that changes in place and hashes again only what changed since its last Root. Snapshot
// freezes it: the snapshot keeps the nodes it saw, and later changes copy a frozen node before changing it, so a
// snapshot costs nothing until the tree changes and then one copy per node on a changed path.
type Tree struct {
	root *node
	gen  uint64 // nodes made in this generation may change in place; older ones belong to a snapshot
	size int
}

type node struct {
	child  [2]*node // inner nodes; a nil child is an empty half
	leaf   bool
	key    Hash   // leaves: the key's path
	name   string // leaves: the key itself, so a snapshot can be read out whole
	vhash  Hash
	value  []byte
	hash   Hash
	hashed bool
	gen    uint64
}

// Len is how many keys the tree holds.
func (t *Tree) Len() int { return t.size }

// Root is the tree's root hash, hashing only nodes changed since it last ran.
func (t *Tree) Root() Hash { return t.root.sum() }

func (n *node) sum() Hash {
	if n == nil {
		return Empty
	}
	if !n.hashed {
		if n.leaf {
			n.hash = LeafHash(n.key, n.vhash)
		} else {
			n.hash = NodeHash(n.child[0].sum(), n.child[1].sum())
		}
		n.hashed = true
	}
	return n.hash
}

// own returns n if this generation made it, else a copy to change; either way it is to be hashed again.
func (t *Tree) own(n *node) *node {
	if n.gen != t.gen {
		c := *n
		c.gen = t.gen
		n = &c
	}
	n.hashed = false
	return n
}

// Set makes key hold value (its exact bytes, which the tree keeps for proofs).
func (t *Tree) Set(key string, value []byte) {
	if t.gen == 0 {
		t.gen = 1
	}
	kh, vh := KeyHash(key), ValueHash(value)
	t.root, _ = t.set(t.root, 0, kh, vh, key, value)
}

// set returns the subtree with key set, and whether it changed (it may be the same node, changed in place).
func (t *Tree) set(n *node, depth int, kh, vh Hash, name string, value []byte) (*node, bool) {
	if n == nil {
		t.size++
		return &node{leaf: true, key: kh, name: name, vhash: vh, value: value, gen: t.gen}, true
	}
	if n.leaf {
		if n.key != kh {
			t.size++
			return t.split(n, &node{leaf: true, key: kh, name: name, vhash: vh, value: value, gen: t.gen}, depth), true
		}
		if n.vhash == vh {
			return n, false
		}
		n = t.own(n)
		n.vhash, n.value = vh, value
		return n, true
	}
	b := Bit(kh, depth)
	c, changed := t.set(n.child[b], depth+1, kh, vh, name, value)
	if !changed {
		return n, false
	}
	n = t.own(n)
	n.child[b] = c
	return n, true
}

// split builds the inner nodes above two leaves from depth down to the first bit their paths differ at.
func (t *Tree) split(a, b *node, depth int) *node {
	n := &node{gen: t.gen}
	x, y := Bit(a.key, depth), Bit(b.key, depth)
	if x != y {
		n.child[x], n.child[y] = a, b
	} else {
		n.child[x] = t.split(a, b, depth+1)
	}
	return n
}

// Delete removes key, if the tree holds it.
func (t *Tree) Delete(key string) {
	if t.gen == 0 {
		t.gen = 1
	}
	t.root, _ = t.del(t.root, 0, KeyHash(key))
}

func (t *Tree) del(n *node, depth int, kh Hash) (*node, bool) {
	if n == nil {
		return nil, false
	}
	if n.leaf {
		if n.key == kh {
			t.size--
			return nil, true
		}
		return n, false
	}
	b := Bit(kh, depth)
	c, changed := t.del(n.child[b], depth+1, kh)
	if !changed {
		return n, false
	}
	// A subtree left with one key is that key's leaf: an inner node always holds two keys or more.
	other := n.child[1-b]
	if c == nil && other.leaf {
		return other, true
	}
	if other == nil && c.leaf {
		return c, true
	}
	n = t.own(n)
	n.child[b] = c
	return n, true
}

// Get returns the value key holds.
func (t *Tree) Get(key string) ([]byte, bool) {
	v, found, _ := t.root.prove(KeyHash(key), false)
	return v, found
}

// Prove returns the value key holds, if any, and the proof of it against Root.
func (t *Tree) Prove(key string) (value []byte, found bool, p Proof) {
	return t.root.prove(KeyHash(key), true)
}

func (n *node) prove(kh Hash, withProof bool) (value []byte, found bool, p Proof) {
	p.Siblings = []Hash{}
	for depth := 0; n != nil && !n.leaf; depth++ {
		b := Bit(kh, depth)
		if withProof {
			p.Siblings = append(p.Siblings, n.child[1-b].sum())
		}
		n = n.child[b]
	}
	switch {
	case n == nil:
	case n.key == kh:
		return n.value, true, p
	default:
		p.Other = &OtherLeaf{KeyHash: n.key, ValueHash: n.vhash}
	}
	return nil, false, p
}

// Snapshot is a frozen view of a tree, for proofs against the root it had.
type Snapshot struct{ root *node }

// Snapshot hashes the tree and freezes it as it is now.
func (t *Tree) Snapshot() *Snapshot {
	t.Root()
	t.gen++
	return &Snapshot{root: t.root}
}

// Root is the snapshot's root hash.
func (s *Snapshot) Root() Hash { return s.root.sum() }

// Prove returns the value key held, if any, and the proof of it against the snapshot's root.
func (s *Snapshot) Prove(key string) (value []byte, found bool, p Proof) {
	return s.root.prove(KeyHash(key), true)
}

// Len is how many keys the snapshot holds.
func (s *Snapshot) Len() int { return s.root.count() }

func (n *node) count() int {
	switch {
	case n == nil:
		return 0
	case n.leaf:
		return 1
	}
	return n.child[0].count() + n.child[1].count()
}

// Leaves yields every key the snapshot holds with its value, in the order of their paths. A snapshot never changes,
// so it can be read while the tree goes on changing.
func (s *Snapshot) Leaves() iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) { s.root.walk(yield) }
}

func (n *node) walk(yield func(string, []byte) bool) bool {
	switch {
	case n == nil:
		return true
	case n.leaf:
		return yield(n.name, n.value)
	}
	return n.child[0].walk(yield) && n.child[1].walk(yield)
}

// RootOf computes the root of a set of keys and values from scratch, without a tree: the reference that Tree's
// incremental root is checked against.
func RootOf(leaves map[string][]byte) Hash {
	type kv struct{ k, v Hash }
	list := make([]kv, 0, len(leaves))
	for k, v := range leaves {
		list = append(list, kv{KeyHash(k), ValueHash(v)})
	}
	var build func(l []kv, depth int) Hash
	build = func(l []kv, depth int) Hash {
		switch len(l) {
		case 0:
			return Empty
		case 1:
			return LeafHash(l[0].k, l[0].v)
		}
		var left, right []kv
		for _, x := range l {
			if Bit(x.k, depth) == 0 {
				left = append(left, x)
			} else {
				right = append(right, x)
			}
		}
		return NodeHash(build(left, depth+1), build(right, depth+1))
	}
	return build(list, 0)
}

// ProveMulti returns the values keys hold and one proof of them all against Root. Every key must be in the tree.
func (t *Tree) ProveMulti(keys []string) ([]KV, MultiProof, error) { return t.root.proveMulti(keys) }

// ProveMulti returns the values keys held and one proof of them all against the snapshot's root. Every key must be in
// it.
func (s *Snapshot) ProveMulti(keys []string) ([]KV, MultiProof, error) {
	return s.root.proveMulti(keys)
}

func (n *node) proveMulti(keys []string) ([]KV, MultiProof, error) {
	type key struct {
		h    Hash
		name string
	}
	ks := make([]key, len(keys))
	for i, k := range keys {
		ks[i] = key{KeyHash(k), k}
	}
	slices.SortFunc(ks, func(a, b key) int { return bytes.Compare(a.h[:], b.h[:]) })
	p := MultiProof{Depths: make([]int, 0, len(ks)), Hashes: []Hash{}}
	out := make([]KV, 0, len(ks))
	var walk func(n *node, lo, hi, depth int) error
	walk = func(n *node, lo, hi, depth int) error {
		switch {
		case n == nil:
			return fmt.Errorf("smt: %q isn't in the tree", ks[lo].name)
		case n.leaf:
			if hi-lo > 1 || n.key != ks[lo].h {
				return fmt.Errorf("smt: %q isn't in the tree", ks[lo].name)
			}
			p.Depths = append(p.Depths, depth)
			out = append(out, KV{Key: ks[lo].name, Value: n.value})
			return nil
		}
		mid := lo
		for mid < hi && Bit(ks[mid].h, depth) == 0 {
			mid++
		}
		for b, r := range [2][2]int{{lo, mid}, {mid, hi}} {
			if r[0] == r[1] {
				p.Hashes = append(p.Hashes, n.child[b].sum())
			} else if err := walk(n.child[b], r[0], r[1], depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if len(ks) == 0 {
		return nil, p, errors.New("smt: a multiproof of no keys")
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].h == ks[i-1].h {
			return nil, p, fmt.Errorf("smt: %q named twice", ks[i].name)
		}
	}
	if err := walk(n, 0, len(ks), 0); err != nil {
		return nil, MultiProof{}, err
	}
	return out, p, nil
}
