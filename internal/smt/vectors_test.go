package smt

import (
	"flag"
	"fmt"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/conformance"
)

var update = flag.Bool("update", false, "rewrite the state-map vectors in conformance/ from this code")

type mapLeaf struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type mapVector struct {
	Name   string    `json:"name"`
	Type   string    `json:"type"`
	Leaves []mapLeaf `json:"leaves,omitempty"`
	Key    string    `json:"key,omitempty"`
	Found  bool      `json:"found,omitempty"`
	Value  *string   `json:"value,omitempty"`
	Proof  *Proof    `json:"proof,omitempty"`
	Root   string    `json:"root"`
	Valid  *bool     `json:"valid,omitempty"`
}

// TestMapVectorsCurrent writes conformance/map/state-map.json, the state map's roots and proofs, valid and
// tampered, and fails when the file differs; -update rewrites it.
func TestMapVectorsCurrent(t *testing.T) {
	sets := map[string][]mapLeaf{"empty": nil, "one leaf": {{"goal", `"Map the tide pools"`}}}
	var two, many []mapLeaf
	two = []mapLeaf{{"members/alice", `{"id":"alice"}`}, {"members/bob", `{"id":"bob"}`}}
	for i := 0; i < 40; i++ {
		many = append(many, mapLeaf{fmt.Sprintf("tasks/t-%02d", i), fmt.Sprintf(`{"id":"t-%02d","status":"open"}`, i)})
	}
	many = append(many, mapLeaf{"round", "1000"}, mapLeaf{"accepted_log", "null"},
		mapLeaf{"keys/did:key:z6MkhaXgBZDvotDkL5257faiztiGiC2QtKLGpbnnEGta2doK", `"alice"`})
	sets["two leaves"], sets["many leaves"] = two, many
	var out []mapVector
	yes, no := true, false
	for _, name := range []string{"empty", "one leaf", "two leaves", "many leaves"} {
		leaves := sets[name]
		var tree Tree
		m := map[string][]byte{}
		for _, l := range leaves {
			tree.Set(l.Key, []byte(l.Value))
			m[l.Key] = []byte(l.Value)
		}
		root := tree.Root()
		if root != RootOf(m) {
			t.Fatalf("%s: the tree and the rebuild disagree", name)
		}
		out = append(out, mapVector{Name: name, Type: "root", Leaves: leaves, Root: FormatRoot(root)})
		keys := []string{"members/nobody", "tasks/t-99"}
		for i, l := range leaves {
			if i < 4 || i%9 == 0 {
				keys = append(keys, l.Key)
			}
		}
		for _, k := range keys {
			v, found, p := tree.Prove(k)
			if err := Verify(root, k, found, v, p); err != nil {
				t.Fatalf("%s %s: %v", name, k, err)
			}
			vec := mapVector{Name: name + ": " + k, Type: "proof", Key: k, Found: found, Proof: &p, Root: FormatRoot(root),
				Valid: &yes}
			if found {
				s := string(v)
				vec.Value = &s
			}
			out = append(out, vec)
			bad := func(why string, change func(*mapVector)) {
				b := vec
				pp := Proof{Siblings: append([]Hash{}, p.Siblings...), Other: p.Other}
				b.Proof, b.Name, b.Valid = &pp, vec.Name+": "+why, &no
				change(&b)
				var val []byte
				if b.Value != nil {
					val = []byte(*b.Value)
				}
				if Verify(root, b.Key, b.Found, val, *b.Proof) == nil {
					t.Fatalf("%s verified", b.Name)
				}
				out = append(out, b)
			}
			if found {
				bad("another value", func(b *mapVector) { s := *vec.Value + " "; b.Value = &s })
				bad("claimed absent", func(b *mapVector) { b.Found, b.Value = false, nil })
			} else {
				bad("claimed present", func(b *mapVector) { s := "null"; b.Found, b.Value = true, &s })
			}
			if len(p.Siblings) > 0 {
				bad("a sibling changed", func(b *mapVector) { b.Proof.Siblings[len(p.Siblings)-1][0] ^= 1 })
				bad("a sibling dropped", func(b *mapVector) { b.Proof.Siblings = b.Proof.Siblings[1:] })
			}
			if found { // an absence proof holds for every key whose path ends where this one's does
				bad("another key", func(b *mapVector) { b.Key = k + "/" })
			}
			if p.Other != nil {
				bad("another leaf's value", func(b *mapVector) {
					o := *p.Other
					o.ValueHash[0] ^= 1
					b.Proof.Other = &o
				})
			}
		}
	}
	files := map[string][]byte{"map/state-map.json": conformance.Encode(map[string]any{"format": conformance.Format,
		"kind": "state-map", "description": "Rules 4's sparse Merkle map: the roots of sets of leaves (key and value " +
			"bytes, the value a leaf's JCS form), and proofs that a key holds a value or nothing, valid and tampered.",
		"vectors": out})}
	if err := conformance.Sync("../../conformance", files, *update, "map"); err != nil {
		t.Fatal(err)
	}
}
