// Package smt is the sparse Merkle map a rules-4 swarm's state root commits to, and the proofs a light client checks
// against that root: that a key holds a value, or that it holds nothing. The verifier (Verify, the hashes and the proof
// format) needs nothing but this file, so a relay, an index or a client in another language can follow it from
// docs/protocol.md alone.
//
// A key's path is the SHA-256 of the key, 256 bits read from the most significant bit of its first byte, 0 going
// left. A subtree with no key is Empty, one with a single key is that key's leaf, wherever its path would end below,
// and one with two or more is an inner node over its two halves. So the tree is as deep as it takes to tell its
// keys apart, about log2 of their number, and one set of keys and values has exactly one root.
package smt

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// RootPrefix starts a map root's text form, so it reads apart from the "sha256:" flat roots of rules 1 to 3.
const RootPrefix = "smt-sha256:"

// MaxDepth is the most siblings a proof can carry: one per bit of a path.
const MaxDepth = 256

// Hash is a SHA-256 digest.
type Hash [32]byte

// Empty is the hash of a subtree that holds no key: 32 zero bytes.
var Empty Hash

// KeyHash is the path of a key.
func KeyHash(key string) Hash { return sha256.Sum256([]byte(key)) }

// ValueHash is the hash of a value's bytes (a state leaf's JCS form).
func ValueHash(value []byte) Hash { return sha256.Sum256(value) }

// LeafHash is a leaf's hash, SHA-256(0x00 ‖ key hash ‖ value hash): it binds the value to its whole path, so a leaf
// standing for a subtree higher up can't be moved to another key.
func LeafHash(key, value Hash) Hash {
	var b [65]byte
	b[0] = 0x00
	copy(b[1:], key[:])
	copy(b[33:], value[:])
	return sha256.Sum256(b[:])
}

// NodeHash is an inner node's hash, SHA-256(0x01 ‖ left ‖ right).
func NodeHash(left, right Hash) Hash {
	var b [65]byte
	b[0] = 0x01
	copy(b[1:], left[:])
	copy(b[33:], right[:])
	return sha256.Sum256(b[:])
}

// Bit is the i-th bit of a path, from the most significant bit of its first byte.
func Bit(h Hash, i int) int { return int(h[i/8]>>(7-uint(i%8))) & 1 }

func (h Hash) String() string { return hex.EncodeToString(h[:]) }

// MarshalText writes the hash as 64 hex digits.
func (h Hash) MarshalText() ([]byte, error) { return []byte(h.String()), nil }

// UnmarshalText reads 64 hex digits.
func (h *Hash) UnmarshalText(b []byte) error {
	if len(b) != 64 {
		return fmt.Errorf("smt: a hash is 64 hex digits, not %d", len(b))
	}
	_, err := hex.Decode(h[:], b)
	return err
}

// FormatRoot is a root's text form: RootPrefix and 64 hex digits.
func FormatRoot(h Hash) string { return RootPrefix + h.String() }

// ParseRoot reads a root's text form.
func ParseRoot(s string) (Hash, error) {
	var h Hash
	rest, ok := strings.CutPrefix(s, RootPrefix)
	if !ok {
		return h, fmt.Errorf("smt: %q is not a map root (%s…)", s, RootPrefix)
	}
	err := h.UnmarshalText([]byte(rest))
	return h, err
}

// Proof shows where a key's path ends in a tree: the hashes beside the path from the root down, and, when the path
// ends at another key's leaf (so the key isn't there), that leaf.
type Proof struct {
	// Siblings[i] is the hash of the subtree beside the path at depth i+1: Siblings[0] is the root's other child.
	Siblings []Hash `json:"siblings"`
	// Other is the leaf the path ends at when it belongs to another key; absent in an inclusion proof and when the
	// path ends in an empty subtree.
	Other *OtherLeaf `json:"other,omitempty"`
}

// OtherLeaf is the leaf of another key that a non-inclusion proof ends at.
type OtherLeaf struct {
	KeyHash   Hash `json:"key_hash"`
	ValueHash Hash `json:"value_hash"`
}

// Verify checks a proof against a root: with found, that key holds exactly value; without, that key holds nothing.
// value is the leaf's exact bytes (its JCS form), and is ignored without found.
func Verify(root Hash, key string, found bool, value []byte, p Proof) error {
	if len(p.Siblings) > MaxDepth {
		return errors.New("smt: proof longer than a path")
	}
	kh, depth := KeyHash(key), len(p.Siblings)
	var h Hash
	switch {
	case found && p.Other != nil:
		return errors.New("smt: an inclusion proof names another leaf")
	case found:
		h = LeafHash(kh, ValueHash(value))
	case p.Other == nil:
		h = Empty
	default:
		if p.Other.KeyHash == kh {
			return errors.New("smt: the proof's leaf is the key's own: it is there")
		}
		for i := 0; i < depth; i++ {
			if Bit(p.Other.KeyHash, i) != Bit(kh, i) {
				return errors.New("smt: the proof's leaf is off the key's path")
			}
		}
		h = LeafHash(p.Other.KeyHash, p.Other.ValueHash)
	}
	for i := depth - 1; i >= 0; i-- {
		if Bit(kh, i) == 0 {
			h = NodeHash(h, p.Siblings[i])
		} else {
			h = NodeHash(p.Siblings[i], h)
		}
	}
	if h != root {
		return fmt.Errorf("smt: the proof gives root %s, not %s", h, root)
	}
	return nil
}

// MultiProof shows several keys' values at once: for each key, in the order of their paths, how deep its leaf sits,
// and the hashes of the subtrees beside the paths that hold none of the keys, in depth-first order, left first. Where
// paths share a stretch the hashes beside it are carried once, and where the keys are most of a subtree's few hashes
// are left, so it grows about with the keys, not with the keys times the depth.
type MultiProof struct {
	Depths []int  `json:"depths"`
	Hashes []Hash `json:"hashes"`
}

// KV is a key and the exact bytes of its value.
type KV struct {
	Key   string
	Value []byte
}

// VerifyMulti checks that each key in leaves holds exactly its value under root. The keys must be distinct; their
// order doesn't matter.
func VerifyMulti(root Hash, leaves []KV, p MultiProof) error {
	if len(leaves) == 0 {
		return errors.New("smt: a multiproof of no keys")
	}
	if len(p.Depths) != len(leaves) {
		return fmt.Errorf("smt: the multiproof gives %d depths for %d keys", len(p.Depths), len(leaves))
	}
	type leaf struct{ k, h Hash }
	ls := make([]leaf, len(leaves))
	for i, kv := range leaves {
		k := KeyHash(kv.Key)
		ls[i] = leaf{k, LeafHash(k, ValueHash(kv.Value))}
	}
	slices.SortFunc(ls, func(a, b leaf) int { return bytes.Compare(a.k[:], b.k[:]) })
	for i := 1; i < len(ls); i++ {
		if ls[i].k == ls[i-1].k {
			return errors.New("smt: the multiproof names a key twice")
		}
	}
	next := 0
	sibling := func() (Hash, error) {
		if next == len(p.Hashes) {
			return Empty, errors.New("smt: the multiproof runs out of hashes")
		}
		next++
		return p.Hashes[next-1], nil
	}
	var walk func(lo, hi, depth int) (Hash, error)
	walk = func(lo, hi, depth int) (Hash, error) {
		if hi-lo == 1 {
			d := p.Depths[lo]
			if d < depth || d > MaxDepth {
				return Empty, fmt.Errorf("smt: the multiproof puts a leaf at depth %d, off its path", d)
			}
			if d == depth {
				return ls[lo].h, nil
			}
		} else if depth == MaxDepth {
			return Empty, errors.New("smt: the multiproof's keys share a whole path")
		}
		mid := lo
		for mid < hi && Bit(ls[mid].k, depth) == 0 {
			mid++
		}
		var l, r Hash
		var err error
		if mid > lo {
			l, err = walk(lo, mid, depth+1)
		} else {
			l, err = sibling()
		}
		if err != nil {
			return Empty, err
		}
		if mid < hi {
			r, err = walk(mid, hi, depth+1)
		} else {
			r, err = sibling()
		}
		if err != nil {
			return Empty, err
		}
		return NodeHash(l, r), nil
	}
	h, err := walk(0, len(ls), 0)
	if err != nil {
		return err
	}
	if next != len(p.Hashes) {
		return fmt.Errorf("smt: the multiproof has %d hashes left over", len(p.Hashes)-next)
	}
	if h != root {
		return fmt.Errorf("smt: the multiproof gives root %s, not %s", h, root)
	}
	return nil
}
