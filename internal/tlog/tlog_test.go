package tlog

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sumtlog "golang.org/x/mod/sumdb/tlog"
)

func signer(t *testing.T, name string) *Signer {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	s, err := NewSigner(name, priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCosignersCountsKeysNotNames(t *testing.T) {
	host, w1, w2 := signer(t, "host"), signer(t, "w1"), signer(t, "w2")
	impostor := signer(t, "w2") // takes w2's name with another key
	cp, err := host.Checkpoint("origin", 3, sumtlog.Hash{1})
	if err != nil {
		t.Fatal(err)
	}
	by1, _ := w1.Cosign(cp)
	by2, _ := w2.Cosign(cp)
	fake, _ := impostor.Cosign(cp)
	vkeys := []string{w1.VKey, w2.VKey}
	merged := MergeCosignatures(cp, by1, by2, by1)
	if n := Cosigners(merged, vkeys); n != 2 {
		t.Fatalf("both witnesses cosigned; counted %d", n)
	}
	if n := Cosigners(MergeCosignatures(cp, by1, fake), vkeys); n != 1 {
		t.Fatalf("a signature under w2's name with another key counted: %d", n)
	}
	other, _ := host.Checkpoint("origin", 4, sumtlog.Hash{2})
	stray, _ := w2.Cosign(other)
	if n := Cosigners(MergeCosignatures(cp, stray), vkeys); n != 0 {
		t.Fatalf("a cosignature of another checkpoint was merged in: %d", n)
	}
	if _, err := ParseCheckpoint(merged, host.VKey); err != nil {
		t.Fatalf("the merged note doesn't parse: %v", err)
	}
}

func TestTreeMatchesTreeRoot(t *testing.T) {
	var tree Tree
	var leaves [][]byte
	for i := 0; i < 70; i++ {
		leaf := LeafFor([]byte{byte(i), byte(i >> 8)})
		leaves = append(leaves, leaf)
		if err := tree.Add(leaf); err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{0, 1, i / 2, i + 1} {
			want, _ := TreeRoot(leaves[:n])
			got, err := tree.Root(int64(n))
			if err != nil || got != want {
				t.Fatalf("size %d after %d leaves: %v %x, want %x", n, i+1, err, got, want)
			}
		}
	}
	if _, err := tree.Root(71); err == nil {
		t.Fatal("a root past the leaves held")
	}
}

// A log proves each entry it holds in a tree of any size up to its own, against that size's root, as a Tree does.
func TestLogInclusionProof(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var leaves [][]byte
	for i := 0; i < 21; i++ {
		leaf := LeafFor([]byte{byte(i)})
		leaves = append(leaves, leaf)
		if _, err := l.Append(leaf); err != nil {
			t.Fatal(err)
		}
	}
	for n := int64(1); n <= 21; n += 4 {
		root, _ := TreeRoot(leaves[:n])
		for i := int64(0); i < n; i++ {
			proof, err := l.InclusionProof(n, i)
			if err != nil || CheckInclusion(proof, n, root, i, leaves[i]) != nil {
				t.Fatalf("entry %d in size %d: %v", i, n, err)
			}
			if CheckInclusion(proof, n, root, i, leaves[(i+1)%n]) == nil && n > 1 {
				t.Fatalf("entry %d's proof in size %d proves another leaf", i, n)
			}
		}
		if _, err := l.InclusionProof(n, n); err == nil {
			t.Fatalf("an entry past size %d proved", n)
		}
	}
	if _, err := l.InclusionProof(22, 0); err == nil {
		t.Fatal("a size past the log's proved")
	}
}

// RootAfter is the root a tree would have with more leaves, without keeping them.
func TestTreeRootAfter(t *testing.T) {
	var leaves [][]byte
	for i := 0; i < 40; i++ {
		leaves = append(leaves, LeafFor([]byte{byte(i)}))
	}
	for held := 0; held <= 20; held += 3 {
		var tree Tree
		for _, l := range leaves[:held] {
			tree.Add(l)
		}
		for more := 0; held+more <= len(leaves); more += 5 {
			want, _ := TreeRoot(leaves[:held+more])
			got, err := tree.RootAfter(leaves[held : held+more])
			if err != nil || got != want {
				t.Fatalf("%d held, %d more: %v %x, want %x", held, more, err, got, want)
			}
		}
		if tree.Size() != int64(held) {
			t.Fatalf("RootAfter kept leaves: %d", tree.Size())
		}
	}
}

// An append that fails and can't be taken back out may have left part of a leaf in the file, so the log refuses
// every append until it is reopened, even once the file takes writes again; the reopened log holds only the entries
// that were appended whole.
func TestFailedAppendLeavesWholeEntries(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	leaf := func(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }
	if _, err := l.Append(leaf(1)); err != nil {
		t.Fatal(err)
	}
	// A file that takes no writes, as a disk that has failed.
	ro, err := os.Open(filepath.Join(dir, "leaves"))
	if err != nil {
		t.Fatal(err)
	}
	l.f.Close()
	l.f = ro
	if _, err := l.Append(leaf(2)); err == nil {
		t.Fatal("an append to a file that takes no writes succeeded")
	}
	ro.Close()
	if l.f, err = os.OpenFile(filepath.Join(dir, "leaves"), os.O_WRONLY|os.O_APPEND, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(leaf(3)); err == nil {
		t.Fatal("an append after an append that couldn't be undone succeeded")
	}
	if l.Size() != 1 {
		t.Fatalf("the log holds %d entries, want 1", l.Size())
	}
	l.Close()
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.Size() != 1 || !bytes.Equal(again.Leaf(0), leaf(1)) {
		t.Fatalf("reopened, the log holds %d entries", again.Size())
	}
	if _, err := again.Append(leaf(4)); err != nil || again.Size() != 2 {
		t.Fatalf("the reopened log doesn't take entries: %v", err)
	}
}

// A replica keeps no leaves, only the tree: Holds and Index answer from the record hashes, and Log keeps its leaves
// packed, so both must agree with the leaves they were given, at every size.
func TestTreeFindsLeavesByTheirRecordHash(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var tree Tree
	var leaves [][]byte
	for i := 0; i < 300; i++ {
		leaf := LeafFor([]byte{byte(i), byte(i >> 8)})
		if i == 250 {
			leaf = leaves[7] // a leaf logged twice is found at its newest index
		}
		leaves = append(leaves, leaf)
		tree.Add(leaf)
		if _, err := l.Append(leaf); err != nil {
			t.Fatal(err)
		}
		for j := 0; j <= i; j++ {
			if !tree.Holds(int64(j), leaves[j]) || tree.Holds(int64(j), LeafFor([]byte("other"))) {
				t.Fatalf("at size %d, Holds is wrong about leaf %d", i+1, j)
			}
			want := int64(j)
			if j == 7 && i >= 250 {
				want = 250
			}
			if got := tree.Index(leaves[j]); got != want {
				t.Fatalf("at size %d, leaf %d found at %d, want %d", i+1, j, got, want)
			}
			if got := tree.IndexFrom(leaves[j], want); got != want {
				t.Fatalf("at size %d, leaf %d found from %d at %d", i+1, j, want, got)
			}
			if got := tree.IndexFrom(leaves[j], want+1); got != -1 {
				t.Fatalf("at size %d, leaf %d found from %d at %d", i+1, j, want+1, got)
			}
			if !bytes.Equal(l.Leaf(int64(j)), leaves[j]) {
				t.Fatalf("at size %d, the log's leaf %d changed", i+1, j)
			}
		}
		lr, _ := l.Root(int64(i + 1))
		if tr, _ := tree.Root(int64(i + 1)); tr != lr {
			t.Fatalf("at size %d the tree's root and the log's differ", i+1)
		}
	}
	if tree.Index(LeafFor([]byte("other"))) != -1 || tree.Holds(300, leaves[0]) || tree.Holds(-1, leaves[0]) {
		t.Fatal("found a leaf the tree doesn't hold")
	}
	if tree.IndexFrom(leaves[299], 300) != -1 || tree.IndexFrom(leaves[299], -5) != 299 {
		t.Fatal("IndexFrom past the tree or before its start")
	}
	if (&Tree{}).Index(leaves[0]) != -1 {
		t.Fatal("an empty tree holds a leaf")
	}
	reopened, err := Open(l.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.Size() != 300 || !bytes.Equal(reopened.Leaf(299), leaves[299]) {
		t.Fatalf("reopened at size %d", reopened.Size())
	}
}

// A checkpoint with a state line keeps it as an extension after the root, which the host's signature and a witness's
// cosignature both cover; one without is byte for byte the checkpoint Checkpoint has always signed.
func TestCheckpointStateLine(t *testing.T) {
	host := signer(t, "host")
	w, err := NewCosigner("witness.example/w1", host.priv)
	if err != nil {
		t.Fatal(err)
	}
	root := "smt-sha256:" + strings.Repeat("ab", 32)
	cp, err := host.CheckpointWith("origin", 3, sumtlog.Hash{1}, []string{StateLine(root)})
	if err != nil {
		t.Fatal(err)
	}
	if want := "origin\n3\nAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\noas-state " + root + "\n\n"; !bytes.HasPrefix(cp,
		[]byte(want)) {
		t.Fatalf("the note reads %q", cp)
	}
	cosigned, err := w.Cosign(cp)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseCheckpoint(cosigned, host.VKey, w.VKey)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := got.StateRoot(); err != nil || r != root || got.Size != 3 || len(got.Extensions) != 1 {
		t.Fatalf("parsed %+v, state root %q (%v)", got, r, err)
	}
	if n := Cosigners(cosigned, []string{w.VKey}); n != 1 {
		t.Fatalf("the witness's cosignature counted %d times", n)
	}
	changed := bytes.Replace(cosigned, []byte("abab"), []byte("abac"), 1)
	if _, err := ParseCheckpoint(changed, host.VKey); err == nil {
		t.Fatal("the host's signature doesn't cover the state line")
	}
	if n := Cosigners(changed, []string{w.VKey}); n != 0 {
		t.Fatal("the witness's cosignature doesn't cover the state line")
	}

	plain, _ := host.Checkpoint("origin", 3, sumtlog.Hash{1})
	none, _ := host.CheckpointWith("origin", 3, sumtlog.Hash{1}, nil)
	if !bytes.Equal(plain, none) || !bytes.HasPrefix(plain, []byte("origin\n3\nAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n\n— host ")) {
		t.Fatalf("a checkpoint without extensions reads %q", plain)
	}
	if p, err := ParseCheckpoint(plain, host.VKey); err != nil || p.Extensions != nil {
		t.Fatalf("%v %+v", err, p)
	}
	if r, err := (&Checkpoint{}).StateRoot(); r != "" || err != nil {
		t.Fatalf("no state line: %q %v", r, err)
	}
	two, _ := ParseCheckpointText("o\n1\nAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\noas-state a\nother\noas-state b\n")
	if _, err := two.StateRoot(); err == nil {
		t.Fatal("two state lines")
	}
	for _, bad := range [][]string{{""}, {"a\nb"}} {
		if _, err := host.CheckpointWith("origin", 3, sumtlog.Hash{1}, bad); err == nil {
			t.Errorf("signed the extension %q", bad)
		}
	}
}
