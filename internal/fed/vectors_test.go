package fed_test

import (
	"encoding/base64"
	"flag"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/conformance"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed/fedtest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

var update = flag.Bool("update", false, "rewrite the federation vectors in conformance/ from this code")

// anchorVector is a child checkpoint checked for an anchor under the keys a parent holds: its verdict, and when valid
// the keys the parent holds next and the checkpoint's state root.
type anchorVector struct {
	Name        string     `json:"name"`
	Child       string     `json:"child"`
	Keys        fed.Keys   `json:"keys"`
	Standbys    int        `json:"standbys"`
	Last        *lastCP    `json:"last,omitempty"`
	Checkpoint  string     `json:"checkpoint"`
	Consistency []string   `json:"consistency,omitempty"`
	Leaves      []fed.Leaf `json:"leaves"`
	Valid       bool       `json:"valid"`
	KeysAfter   *fed.Keys  `json:"keys_after,omitempty"`
	Parent      string     `json:"parent,omitempty"`
	State       string     `json:"state,omitempty"`
}

type lastCP struct {
	Size int64  `json:"size"`
	Root string `json:"root"`
}

// forkVector is fork evidence checked under the keys a parent holds.
type forkVector struct {
	Name        string   `json:"name"`
	Child       string   `json:"child"`
	Keys        fed.Keys `json:"keys"`
	A           string   `json:"a"`
	B           string   `json:"b"`
	Consistency []string `json:"consistency,omitempty"`
	Fork        bool     `json:"fork"`
}

func checkAnchorVector(v *anchorVector) error {
	got, err := fed.CheckAnchor(v.Child, v.Keys, v.Standbys, []byte(v.Checkpoint), v.Leaves)
	if err != nil {
		return err
	}
	if v.Last != nil {
		root, err := tlog.ParseHash(v.Last.Root)
		if err != nil {
			return err
		}
		if err := fed.Extends(v.Last.Size, root, got.Checkpoint, v.Consistency); err != nil {
			return err
		}
	}
	v.KeysAfter, v.Parent, v.State = &got.Keys, got.Parent, got.State
	return nil
}

func rootOf(signed []byte) string {
	text, _, _ := strings.Cut(string(signed), "\n\n")
	cp, err := tlog.ParseCheckpointText(text + "\n")
	if err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(cp.Root[:])
}

func TestFederationVectorsCurrent(t *testing.T) {
	var anchors []anchorVector
	add := func(name string, valid bool, v anchorVector) {
		t.Helper()
		v.Name = name
		err := checkAnchorVector(&v)
		if (err == nil) != valid {
			t.Fatalf("%s: valid %v, got %v", name, valid, err)
		}
		v.Valid = valid
		anchors = append(anchors, v)
	}
	c := fedtest.New(child, parent, "vectors", 3, 2, 2)
	c.Append("e", 5)
	k := c.Keys()
	first := c.Checkpoint(2, 1)
	base := anchorVector{Child: child, Keys: k, Standbys: 1, Checkpoint: string(first), Leaves: c.AnchorLeaves()}
	add("a first anchor", true, base)
	bad := func(name string, change func(v *anchorVector)) {
		v := base
		v.Leaves = append([]fed.Leaf(nil), base.Leaves...)
		change(&v)
		add(name, false, v)
	}
	bad("one witness short of the quorum", func(v *anchorVector) { v.Checkpoint = string(c.Checkpoint(1, 1)) })
	bad("no standby's cosignature", func(v *anchorVector) { v.Checkpoint = string(c.Checkpoint(3, 0)) })
	bad("the leaves out of order", func(v *anchorVector) { v.Leaves[0], v.Leaves[1] = v.Leaves[1], v.Leaves[0] })
	bad("a leaf changed", func(v *anchorVector) { v.Leaves[3].Value = []byte(`"oas1elsewhere"`) })
	bad("another child's id", func(v *anchorVector) { v.Child = "oas1" + strings.Repeat("c", 52) })
	bad("another host in the tenure held", func(v *anchorVector) {
		v.Keys.HostKey = fedtest.Key("host.example", "someone").DIDKey()
	})

	c.Append("more", 4)
	next := anchorVector{Child: child, Keys: k, Standbys: 1, Last: &lastCP{5, rootOf(first)},
		Checkpoint: string(c.Checkpoint(2, 1)), Consistency: c.Consistency(5), Leaves: c.AnchorLeaves()}
	add("an anchor extending the last", true, next)
	nv := next
	nv.Consistency = c.Consistency(4)
	add("a consistency proof from another size", false, nv)
	nv = next
	nv.Last = &lastCP{5, rootOf(c.Checkpoint(2, 1))}
	add("a last anchor this log doesn't extend", false, nv)
	nv = next
	nv.Last = &lastCP{9, rootOf(c.Checkpoint(2, 1))}
	nv.Consistency = nil
	add("an anchor of the size already anchored", false, nv)

	c.Host, c.Tenure = c.Standbys[0], 1
	c.Sync()
	c.Append("exit", 2)
	add("an exit to a standby the parent holds", true, anchorVector{Child: child, Keys: k, Standbys: 1,
		Checkpoint: string(c.Checkpoint(2, 2)), Leaves: c.AnchorLeaves()})
	add("an exit whose only standby cosignature is the new host's", false, anchorVector{Child: child, Keys: k,
		Standbys: 1, Checkpoint: string(c.Checkpoint(2, 1)), Leaves: c.AnchorLeaves()})
	stranger := fedtest.New(child, parent, "vectors", 3, 2, 2)
	stranger.Host, stranger.Tenure = fedtest.Key("evil.example", "evil"), 1
	stranger.Sync()
	stranger.Append("e", 3)
	add("an exit to a host no standby held", false, anchorVector{Child: child, Keys: k, Standbys: 1,
		Checkpoint: string(stranger.Checkpoint(2, 1)), Leaves: stranger.AnchorLeaves()})

	h := fedtest.New(child, parent, "vectors", 3, 2, 2)
	h.Append("e", 5)
	old := h.Witnesses
	fresh := []fedtest.Signer{fedtest.Key("n1.example", "n1"), fedtest.Key("n2.example", "n2"),
		fedtest.Key("n3.example", "n3")}
	h.Witnesses = fresh
	h.Sync()
	h.Witnesses = append(append([]fedtest.Signer{}, fresh...), old...)
	both, onlyNew := h.Checkpoint(5, 1), h.Checkpoint(3, 1)
	h.Witnesses = fresh
	add("new witnesses, handed over by both quorums", true, anchorVector{Child: child, Keys: k, Standbys: 1,
		Checkpoint: string(both), Leaves: h.AnchorLeaves()})
	add("new witnesses on their own word", false, anchorVector{Child: child, Keys: k, Standbys: 1,
		Checkpoint: string(onlyNew), Leaves: h.AnchorLeaves()})

	var forks []forkVector
	addFork := func(name string, want bool, v forkVector) {
		t.Helper()
		v.Name, v.Child, v.Keys = name, child, k
		err := fed.CheckFork(child, k, []byte(v.A), []byte(v.B), v.Consistency)
		if (err == nil) != want {
			t.Fatalf("%s: fork %v, got %v", name, want, err)
		}
		v.Fork = want
		forks = append(forks, v)
	}
	a := fedtest.New(child, parent, "vectors", 3, 2, 2)
	b := fedtest.New(child, parent, "vectors", 3, 2, 2)
	a.Append("e", 5)
	b.Append("e", 5)
	a.Append("a", 3)
	b.Append("b", 3)
	ca, cb := string(a.Checkpoint(2, 0)), string(b.Checkpoint(2, 0))
	addFork("two roots at one size", true, forkVector{A: ca, B: cb})
	addFork("one checkpoint twice", false, forkVector{A: ca, B: ca})
	b.Append("b", 4)
	cb2 := string(b.Checkpoint(2, 0))
	for _, m := range []int64{8} {
		p, _ := fed.ForkProof(m, b.Size(), b.Log)
		addFork("a larger checkpoint that doesn't extend", true, forkVector{A: ca, B: cb2, Consistency: fed.EncodeProof(p)})
	}
	small := fedtest.New(child, parent, "vectors", 3, 2, 2)
	small.Append("e", 4)
	p4, _ := fed.ForkProof(4, b.Size(), b.Log)
	addFork("a larger checkpoint extending a power-of-two size", false, forkVector{A: string(small.Checkpoint(2, 0)),
		B: cb2, Consistency: fed.EncodeProof(p4)})
	other := fedtest.New(child, parent, "vectors", 3, 2, 2)
	other.Append("x", 4)
	addFork("a larger checkpoint not extending a power-of-two size", true, forkVector{
		A: string(other.Checkpoint(2, 0)), B: cb2, Consistency: fed.EncodeProof(p4)})
	a.Append("a", 4)
	pa, _ := fed.ForkProof(8, a.Size(), a.Log)
	addFork("a checkpoint and its extension", false, forkVector{A: ca, B: string(a.Checkpoint(2, 0)),
		Consistency: fed.EncodeProof(pa)})
	addFork("a checkpoint short of its witness quorum", false, forkVector{A: string(a.Checkpoint(1, 0)), B: cb})

	files := map[string][]byte{
		"fed/anchors.json": conformance.Encode(map[string]any{"format": conformance.Format, "kind": "child-anchor",
			"description": "Rules 6: child checkpoints checked for an anchor under the keys a parent holds (its host, " +
				"tenure, witness rule and standbys) and the standby cosignatures it needs, with the child's leaves an " +
				"anchor proves and, after a last anchor, a consistency proof from it; valid ones with the keys the " +
				"parent holds next, the parent the child names and the state root.",
			"vectors": anchors}),
		"fed/forks.json": conformance.Encode(map[string]any{"format": conformance.Format, "kind": "child-fork",
			"description": "Rules 6: fork evidence, two checkpoints of the tenure a parent holds, valid under its keys, " +
				"that no consistency proof joins; the path's first hash is the subtree at the smaller size, also where " +
				"that size is a power of two.",
			"vectors": forks}),
	}
	if err := conformance.Sync("../../conformance", files, *update, "fed"); err != nil {
		t.Fatal(err)
	}
}
