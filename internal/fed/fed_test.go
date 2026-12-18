package fed_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed/fedtest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

const (
	child  = "oas1childaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	parent = "oas1parentaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func newChild(t *testing.T) *fedtest.Child {
	t.Helper()
	c := fedtest.New(child, parent, t.Name(), 3, 2, 2)
	c.Append("e", 5)
	return c
}

func TestAnchorChecks(t *testing.T) {
	c := newChild(t)
	k := c.Keys()
	got, err := fed.CheckAnchor(child, k, 1, c.Checkpoint(2, 1), c.AnchorLeaves())
	if err != nil {
		t.Fatal(err)
	}
	if got.Checkpoint.Size != 5 || got.State != c.StateRoot() || got.Parent != parent || got.Keys.HostKey != k.HostKey {
		t.Fatalf("checked %+v", got)
	}
	refuse := func(why string, k fed.Keys, standbys int, signed []byte, leaves []fed.Leaf, want string) {
		t.Helper()
		_, err := fed.CheckAnchor(child, k, standbys, signed, leaves)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", why, err, want)
		}
	}
	refuse("one witness", k, 1, c.Checkpoint(1, 1), c.AnchorLeaves(), "1 of the 2 witness")
	refuse("no standby", k, 1, c.Checkpoint(3, 0), c.AnchorLeaves(), "0 of the 1 standby")
	refuse("leaves out of order", k, 1, c.Checkpoint(2, 1), c.Leaves("tenure", "host_key", "policy", "parent"), "in order")
	other := newChild(t)
	other.State.Set("tasks/t-0000000000", []byte(`{}`))
	refuse("another state's leaves", k, 1, c.Checkpoint(2, 1), other.AnchorLeaves(), "leaf")
	wrong := k
	wrong.HostKey = fedtest.Key("host.example", "someone else").DIDKey()
	refuse("another host", wrong, 1, c.Checkpoint(2, 1), c.AnchorLeaves(), "another host")
	if _, err := fed.CheckAnchor("oas1other", k, 1, c.Checkpoint(2, 1), c.AnchorLeaves()); err == nil {
		t.Error("an anchor of one swarm passed as another's")
	}
}

// laterPolicy writes the child's policy leaf as a later rules version's state would: its own, with a governance
// object and a federation floor rules 6 doesn't read.
func laterPolicy(c *fedtest.Child) {
	var p map[string]any
	if err := json.Unmarshal(c.Policy(), &p); err != nil {
		panic(err)
	}
	p["governance"] = map[string]any{"preset": "open public", "jurors": 5}
	p["federation"] = map[string]any{"floor": map[string]any{"adjudicator": "jurors"}}
	v, err := proto.Canonical(p)
	if err != nil {
		panic(err)
	}
	c.State.Set("policy", v)
}

// readPolicy is a policy leaf's value cut to the fields rules 6 reads of it: the proof of a part of the leaf, which an
// anchor never is.
func readPolicy(k fed.Keys) []byte {
	v, err := proto.Canonical(map[string]any{"witnesses": k.Witnesses, "witness_quorum": k.WitnessQuorum,
		"standbys": k.Standbys})
	if err != nil {
		panic(err)
	}
	return v
}

// An anchor carries the child's whole policy leaf, whatever rules the child is on: the parent reads the keys from it
// and leaves the rest unread, and a leaf cut to the fields it reads doesn't verify.
func TestAnchorReadsTheWholePolicyLeaf(t *testing.T) {
	c := newChild(t)
	k := c.Keys()
	laterPolicy(c)
	got, err := fed.CheckAnchor(child, k, 1, c.Checkpoint(2, 1), c.AnchorLeaves())
	if err != nil {
		t.Fatal(err)
	}
	if a, b := mustJSON(t, got.Keys), mustJSON(t, k); a != b {
		t.Fatalf("keys %s, want %s", a, b)
	}
	cut := c.AnchorLeaves()
	cut[2].Value = readPolicy(k)
	if _, err := fed.CheckAnchor(child, k, 1, c.Checkpoint(2, 1), cut); err == nil ||
		!strings.Contains(err.Error(), "leaf policy") {
		t.Errorf("an anchor of part of the policy leaf: %v", err)
	}
	if _, err := fed.ProvedKeys(c.Checkpoint(2, 1), cut); err == nil {
		t.Error("keys proved from part of the policy leaf")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// An exit takes the child to one of its standbys; the parent takes the new host only if it is one it recorded.
func TestAnchorAcrossAnExit(t *testing.T) {
	c := newChild(t)
	k := c.Keys()
	c.Host, c.Tenure = c.Standbys[0], 1
	c.Sync()
	c.Append("after", 2)
	got, err := fed.CheckAnchor(child, k, 1, c.Checkpoint(2, 2), c.AnchorLeaves())
	if err != nil {
		t.Fatal(err)
	}
	if got.Keys.Tenure != 1 || got.Keys.HostKey != c.Standbys[0].DIDKey() {
		t.Fatalf("keys %+v", got.Keys)
	}
	// The new host's own line doesn't count as a standby's.
	if _, err := fed.CheckAnchor(child, k, 2, c.Checkpoint(2, 2), c.AnchorLeaves()); err == nil {
		t.Error("the new host counted as its own standby")
	}
	stranger := newChild(t)
	stranger.Host, stranger.Tenure = fedtest.Key("evil.example", "evil"), 1
	stranger.Sync()
	if _, err := fed.CheckAnchor(child, k, 1, stranger.Checkpoint(2, 1), stranger.AnchorLeaves()); err == nil ||
		!strings.Contains(err.Error(), "isn't one of the standbys") {
		t.Errorf("a host that no standby recorded took over: %v", err)
	}
}

// New witnesses are taken only from a checkpoint both the old and the new quorum cosigned.
func TestWitnessHandover(t *testing.T) {
	c := newChild(t)
	k := c.Keys()
	old := c.Witnesses
	fresh := []fedtest.Signer{fedtest.Key("n1.example", "n1"), fedtest.Key("n2.example", "n2"),
		fedtest.Key("n3.example", "n3")}
	c.Witnesses = fresh
	c.Sync()
	c.Witnesses = append(append([]fedtest.Signer{}, fresh...), old...)
	both := c.Checkpoint(5, 1)
	onlyNew := c.Checkpoint(3, 1)
	c.Witnesses = append(append([]fedtest.Signer{}, old...), fresh...)
	onlyOld := c.Checkpoint(2, 1)
	c.Witnesses = fresh
	got, err := fed.CheckAnchor(child, k, 1, both, c.AnchorLeaves())
	if err != nil {
		t.Fatal(err)
	}
	if got.Keys.Witnesses[0].Name != "n1.example" {
		t.Fatalf("keys %+v", got.Keys)
	}
	if _, err := fed.CheckAnchor(child, k, 1, onlyNew, c.AnchorLeaves()); err == nil ||
		!strings.Contains(err.Error(), "0 of the 2 witness") {
		t.Errorf("new witnesses alone handed over: %v", err)
	}
	if _, err := fed.CheckAnchor(child, k, 1, onlyOld, c.AnchorLeaves()); err == nil ||
		!strings.Contains(err.Error(), "handover") {
		t.Errorf("old witnesses alone handed over: %v", err)
	}
}

func TestExtends(t *testing.T) {
	c := newChild(t)
	first := c.Checkpoint(2, 1)
	cp1, _ := tlog.ParseCheckpointText(strings.SplitN(string(first), "\n\n", 2)[0] + "\n")
	c.Append("more", 4)
	cp2, _ := tlog.ParseCheckpointText(strings.SplitN(string(c.Checkpoint(2, 1)), "\n\n", 2)[0] + "\n")
	if err := fed.Extends(cp1.Size, cp1.Root, cp2, c.Consistency(cp1.Size)); err != nil {
		t.Fatal(err)
	}
	if err := fed.Extends(cp1.Size, c.Root(3), cp2, c.Consistency(cp1.Size)); err == nil {
		t.Error("a checkpoint extended a root it doesn't hold")
	}
	if err := fed.Extends(cp2.Size, cp2.Root, cp2, nil); err == nil {
		t.Error("an anchor of the same size passed")
	}
}

// The roots CheckFork computes from a path are the tree's roots at both sizes, for every pair of sizes.
func TestForkPathRoots(t *testing.T) {
	c := newChild(t)
	c.Append("t", 35)
	for n := int64(2); n <= c.Size(); n++ {
		for m := int64(1); m < n; m++ {
			p, err := fed.ForkProof(m, n, c.Log)
			if err != nil {
				t.Fatal(err)
			}
			old, root, err := fed.RootsForTest(p, m, n)
			if err != nil {
				t.Fatalf("%d→%d: %v", m, n, err)
			}
			if old != c.Root(m) || root != c.Root(n) {
				t.Fatalf("%d→%d: wrong roots", m, n)
			}
		}
	}
}

func TestForkEvidence(t *testing.T) {
	a := newChild(t)
	b := newChild(t) // the same keys and the same first five entries
	k := a.Keys()
	a.Append("a", 3)
	b.Append("b", 3)
	ca, cb := a.Checkpoint(2, 0), b.Checkpoint(2, 0)
	if err := fed.CheckFork(child, k, ca, cb, nil); err != nil {
		t.Fatalf("same size, two roots: %v", err)
	}
	b.Append("b", 4)
	cb = b.Checkpoint(2, 0)
	for _, m := range []int64{8} {
		p, err := fed.ForkProof(m, b.Size(), b.Log)
		if err != nil {
			t.Fatal(err)
		}
		if err := fed.CheckFork(child, k, ca, cb, fed.EncodeProof(p)); err != nil {
			t.Fatalf("a larger checkpoint that doesn't extend: %v", err)
		}
	}
	// A checkpoint and its own extension are no fork, whatever path is offered.
	a2 := a.Checkpoint(2, 0)
	a.Append("a", 4)
	p, _ := fed.ForkProof(8, a.Size(), a.Log)
	if err := fed.CheckFork(child, k, a2, a.Checkpoint(2, 0), fed.EncodeProof(p)); err == nil {
		t.Error("an extension passed as a fork")
	}
	// Nor is a pair one of whose checkpoints lacks the witness quorum.
	if err := fed.CheckFork(child, k, a.Checkpoint(1, 0), cb, nil); err == nil {
		t.Error("an unwitnessed checkpoint made a fork")
	}
	var bogus sumtlog.TreeProof
	bogus = append(bogus, sumtlog.Hash{1}, sumtlog.Hash{2})
	if err := fed.CheckFork(child, k, a2, cb, fed.EncodeProof(bogus)); err == nil {
		t.Error("a made-up path made a fork")
	}
}

// A replica that holds another history than the anchored checkpoint's makes fork evidence of it, at the same size or
// past it; of its own history, or below the anchor, it makes none.
func TestBuildFork(t *testing.T) {
	a, b := newChild(t), newChild(t)
	k := a.Keys()
	a.Append("a", 3)
	anchored := a.Checkpoint(2, 0)
	b.Append("b", 3)
	f, err := fed.BuildFork(child, k, anchored, b.Checkpoint(2, 0), b.Log)
	if err != nil || f.Consistency != nil {
		t.Fatalf("same size: %+v, %v", f, err)
	}
	b.Append("b", 6)
	f, err = fed.BuildFork(child, k, anchored, b.Checkpoint(2, 0), b.Log)
	if err != nil {
		t.Fatal(err)
	}
	if err := fed.CheckFork(f.Child, k, []byte(f.A), []byte(f.B), f.Consistency); err != nil {
		t.Fatal(err)
	}
	a.Append("a", 6)
	if _, err := fed.BuildFork(child, k, anchored, a.Checkpoint(2, 0), a.Log); err == nil {
		t.Error("an extension of the anchored checkpoint made fork evidence")
	}
	small := newChild(t)
	if _, err := fed.BuildFork(child, k, anchored, small.Checkpoint(2, 0), small.Log); err == nil {
		t.Error("a checkpoint below the anchored one made fork evidence")
	}
}

// A standby's copy of a checkpoint and a member's, whose lines differ, merge into one that carries both.
func TestMergeLines(t *testing.T) {
	c := newChild(t)
	witnessed, standby := c.Checkpoint(2, 0), c.Checkpoint(0, 1)
	if _, err := fed.CheckAnchor(child, c.Keys(), 1, witnessed, c.AnchorLeaves()); err == nil {
		t.Fatal("a checkpoint without a standby's line passed")
	}
	c.Append("later", 1)
	merged := fed.MergeLines(witnessed, standby, c.Checkpoint(3, 2))
	if _, err := fed.CheckAnchor(child, c.Keys(), 1, merged, newChild(t).AnchorLeaves()); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(merged), "\n— "); n != 4 {
		t.Fatalf("%d signature lines, want the host's, two witnesses' and a standby's:\n%s", n, merged)
	}
}

// A reference checks under the parent's host key and witness rule alone, and fails once any part of it is changed.
func TestVerifyReference(t *testing.T) {
	p := fedtest.New(parent, "", "parent", 3, 2, 1)
	c := fedtest.New(child, parent, "child", 3, 2, 1)
	c.State.Set("tasks/t-c000000001", []byte(`{"id":"t-c000000001","origin":{"swarm":"`+parent+`","task":"t-p000000001"},"status":"accepted"}`))
	c.State.Set("tasks/t-c000000002", []byte(`{"id":"t-c000000002","origin":{"swarm":"`+parent+`","task":"t-p000000009"},"status":"accepted"}`))
	p.State.Set("children/"+child, []byte(`{"id":"`+child+`","status":"active"}`))
	p.State.Set("tasks/t-p000000001", []byte(`{"citation":{"child":"`+child+`","size":5,"state":"`+c.StateRoot()+
		`","task":"t-c000000001"},"id":"t-p000000001","status":"accepted"}`))
	p.State.Set("tasks/t-p000000002", []byte(`{"id":"t-p000000002","status":"open"}`))
	p.Append("e", 7)
	ref := fed.Reference{
		Parent: fed.ParentSide{Checkpoint: string(p.Checkpoint(2, 0)), Leaves: p.Leaves("children/"+child, "tasks/t-p000000001")},
		Child:  fed.ChildSide{Swarm: child, Task: "t-c000000001", Leaf: c.Leaves("tasks/t-c000000001")[0]},
	}
	k := p.Keys()
	vkeys, q := k.WitnessRule()
	found, err := fed.VerifyReference(ref, k.HostKey, vkeys, q)
	if err != nil {
		t.Fatal(err)
	}
	if found.Parent != parent || found.Task != "t-p000000001" || found.ChildStatus != "active" || found.ChildSize != 5 {
		t.Fatalf("found %+v", found)
	}
	// A reference a JSON tool reformatted, its leaves' values indented, still checks.
	raw, _ := json.Marshal(ref)
	var pretty bytes.Buffer
	json.Indent(&pretty, raw, "", "  ")
	var reformatted fed.Reference
	if err := json.Unmarshal(pretty.Bytes(), &reformatted); err != nil {
		t.Fatal(err)
	}
	if string(reformatted.Parent.Leaves[0].Value) == string(ref.Parent.Leaves[0].Value) {
		t.Fatal("the reformatted reference holds the same bytes")
	}
	if _, err := fed.VerifyReference(reformatted, k.HostKey, vkeys, q); err != nil {
		t.Fatalf("a reformatted reference: %v", err)
	}
	bad := func(why string, change func(r *fed.Reference), host string, quorum int) {
		t.Helper()
		r := ref
		r.Parent.Leaves = append([]fed.Leaf(nil), ref.Parent.Leaves...)
		change(&r)
		if _, err := fed.VerifyReference(r, host, vkeys, quorum); err == nil {
			t.Errorf("%s: the reference checked", why)
		}
	}
	bad("another host", func(*fed.Reference) {}, fedtest.Key("x.example", "x").DIDKey(), q)
	bad("short of the witness quorum", func(r *fed.Reference) { r.Parent.Checkpoint = string(p.Checkpoint(1, 0)) }, k.HostKey, q)
	bad("a parent task not cited", func(r *fed.Reference) { r.Parent.Leaves[1] = p.Leaves("tasks/t-p000000002")[0] },
		k.HostKey, q)
	bad("a child task done for another task", func(r *fed.Reference) {
		r.Child.Task, r.Child.Leaf = "t-c000000002", c.Leaves("tasks/t-c000000002")[0]
	}, k.HostKey, q)
	bad("a child task of another state", func(r *fed.Reference) {
		c.State.Set("tasks/t-c000000003", []byte(`{}`))
		r.Child.Leaf = c.Leaves("tasks/t-c000000001")[0]
	}, k.HostKey, q)
	bad("another child", func(r *fed.Reference) { r.Child.Swarm = "oas1other" }, k.HostKey, q)
}

// A reference reads its leaves by their fields' exact names, as the state machine reads a cited child task and the
// Python checker reads every leaf: a key that names status, origin, citation or a citation's child only up to case is
// no such field. (A leaf's value is canonical, so it can't hold a field twice.)
func TestVerifyReferenceReadsFieldsByExactName(t *testing.T) {
	const (
		childLeaf  = `{"id":"` + child + `","status":"active"}`
		citation   = `{"child":"` + child + `","size":5,"state":"%s","task":"t-c000000001"}`
		parentTask = `{"citation":` + citation + `,"id":"t-p000000001","status":"accepted"}`
		origin     = `{"swarm":"` + parent + `","task":"t-p000000001"}`
		childTask  = `{"id":"t-c000000001","origin":` + origin + `,"status":"accepted"}`
	)
	cases := []struct{ why, parentTask, childTask string }{
		{"a child task accepted only up to case", parentTask,
			`{"Status":"accepted","id":"t-c000000001","origin":` + origin + `}`},
		{"a child task's origin only up to case", parentTask,
			`{"Origin":` + origin + `,"id":"t-c000000001","status":"accepted"}`},
		{"a parent task accepted only up to case", `{"STATUS":"accepted","citation":` + citation + `,"id":"t-p000000001"}`,
			childTask},
		{"a parent task's citation only up to case", `{"Citation":` + citation + `,"id":"t-p000000001","status":"accepted"}`,
			childTask},
		{"a citation naming its child only up to case",
			`{"citation":{"Child":"` + child + `","size":5,"state":"%s","task":"t-c000000001"},"id":"t-p000000001","status":"accepted"}`,
			childTask},
		{"", parentTask, childTask},
	}
	for _, tc := range cases {
		p := fedtest.New(parent, "", "parent", 3, 2, 1)
		c := fedtest.New(child, parent, "child", 3, 2, 1)
		c.State.Set("tasks/t-c000000001", []byte(tc.childTask))
		p.State.Set("children/"+child, []byte(childLeaf))
		p.State.Set("tasks/t-p000000001", []byte(fmt.Sprintf(tc.parentTask, c.StateRoot())))
		p.Append("e", 7)
		ref := fed.Reference{
			Parent: fed.ParentSide{Checkpoint: string(p.Checkpoint(2, 0)), Leaves: p.Leaves("children/"+child, "tasks/t-p000000001")},
			Child:  fed.ChildSide{Swarm: child, Task: "t-c000000001", Leaf: c.Leaves("tasks/t-c000000001")[0]},
		}
		k := p.Keys()
		vkeys, q := k.WitnessRule()
		found, err := fed.VerifyReference(ref, k.HostKey, vkeys, q)
		switch {
		case tc.why == "" && err != nil:
			t.Errorf("the same reference with every field named exactly: %v", err)
		case tc.why != "" && err == nil:
			t.Errorf("%s: the reference checked: %+v", tc.why, found)
		case tc.why != "" && strings.Contains(err.Error(), "the proof gives root"):
			t.Errorf("%s: refused before its fields were read: %v", tc.why, err)
		}
	}
}

// TestCheckOwn checks a swarm's checkpoint as its own light client does: under witnesses, as an anchor with no
// standbys; with none, on its host's signature alone, a later witness rule's quorum still needed.
func TestCheckOwn(t *testing.T) {
	c := newChild(t)
	k := c.Keys()
	if _, err := fed.CheckOwn(child, k, c.Checkpoint(2, 0), c.AnchorLeaves()); err != nil {
		t.Fatal(err)
	}
	if _, err := fed.CheckOwn(child, k, c.Checkpoint(1, 0), c.AnchorLeaves()); err == nil ||
		!strings.Contains(err.Error(), "1 of the 2 witness") {
		t.Fatalf("one witness of two: %v", err)
	}

	bare := fedtest.New(child, "", t.Name()+"/bare", 0, 0, 1)
	bare.Append("e", 3)
	bk := bare.Keys()
	got, err := fed.CheckOwn(child, bk, bare.Checkpoint(0, 0), bare.AnchorLeaves())
	if err != nil {
		t.Fatal(err)
	}
	if got.Checkpoint.Size != 3 || got.State != bare.StateRoot() || len(got.Keys.Witnesses) != 0 {
		t.Fatalf("checked %+v", got)
	}
	if _, err := fed.CheckAnchor(child, bk, 0, bare.Checkpoint(0, 0), bare.AnchorLeaves()); err == nil {
		t.Fatal("an anchor of a swarm with no witnesses passed")
	}
	wrong := bk
	wrong.HostKey = fedtest.Key("host.example", "someone else").DIDKey()
	if _, err := fed.CheckOwn(child, wrong, bare.Checkpoint(0, 0), bare.AnchorLeaves()); err == nil ||
		!strings.Contains(err.Error(), "another host") {
		t.Fatalf("another host: %v", err)
	}
	if _, err := fed.CheckOwn("oas1other", bk, bare.Checkpoint(0, 0), bare.AnchorLeaves()); err == nil {
		t.Fatal("one swarm's checkpoint passed as another's")
	}
	text, _, _ := strings.Cut(string(bare.Checkpoint(0, 0)), "\n\n")
	if _, err := fed.CheckOwn(child, bk, []byte(text+"\n\n"), bare.AnchorLeaves()); err == nil {
		t.Fatal("a checkpoint without its host's signature passed")
	}
	bare.Witnesses = []fedtest.Signer{fedtest.Key("w1.example", t.Name()+"/later")}
	bare.Quorum = 1
	bare.Sync()
	if _, err := fed.CheckOwn(child, bk, bare.Checkpoint(0, 0), bare.AnchorLeaves()); err == nil ||
		!strings.Contains(err.Error(), "0 of the 1 cosignatures") {
		t.Fatalf("witnesses named since, not cosigning: %v", err)
	}
	if _, err := fed.CheckOwn(child, bk, bare.Checkpoint(1, 0), bare.AnchorLeaves()); err != nil {
		t.Fatalf("witnesses named since, cosigning: %v", err)
	}
}
