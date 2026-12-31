package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func sample() Finding {
	return Finding{Version: 1, Kind: "lemma", Claim: "Every interval contains a square", Conditions: "Integer endpoints", Method: "Enumeration", License: "unknown", Tags: []string{"arithmetic"}, Split: "research", Evidence: []string{"trace.txt"}}
}

func TestDraftChain(t *testing.T) {
	s := Store(t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "finding.json")
	trace := filepath.Join(dir, "trace.txt")
	add := func(f Finding, text string) string {
		t.Helper()
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		write(t, path, b)
		write(t, trace, []byte(text))
		id, err := s.Add(path)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	f := sample()
	id := add(f, "[3,4]")
	if add(f, "[3,4]") != id || add(f, "[4,5]") == id {
		t.Fatal("IDs must pin evidence bytes")
	}
	f.Claim = "A proposed consequence"
	f.Depends = []string{id}
	child := add(f, "proof draft")
	f.Depends = nil
	f.Kind = "counterexample"
	f.Claim = "Two and three both fail"
	f.Contradicts = id
	objection := add(f, "[2,3]")
	f.Contradicts = ""
	f.Supersedes = id
	f.Claim = "A restricted statement"
	f.Kind = "lemma"
	update := add(f, "[3,4]")
	matches, err := s.Search(id)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, d := range matches {
		ids = append(ids, d.ID)
	}
	if len(ids) != 3 || !slices.IsSorted(ids) || !slices.Contains(ids, id) || !slices.Contains(ids, objection) || !slices.Contains(ids, update) {
		t.Fatalf("missing context %v", ids)
	}
	if hits, err := s.Search("SQUARE arithmetic"); err != nil || len(hits) != 4 {
		t.Fatalf("keyword matches %v, %v", hits, err)
	}
	if err := s.Verify(child); err != nil {
		t.Fatal(err)
	}
	r, err := s.record(id)
	if err != nil {
		t.Fatal(err)
	}
	write(t, s.path("objects", r.Files["trace.txt"]), []byte("edited"))
	if err := s.Verify(child); err == nil {
		t.Fatal("missed altered premise evidence")
	}
	write(t, s.path("records", id+".json"), []byte("{}"))
	if _, err := s.Search(""); err == nil {
		t.Fatal("missed altered record")
	}
}

func TestRejectInvalidDraft(t *testing.T) {
	s := Store(t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "finding.json")
	f := sample()
	for _, name := range []string{"../trace", "finding.json", "missing", "sub/file", ".", "sub\\file"} {
		f.Evidence = []string{name}
		b, _ := json.Marshal(f)
		write(t, path, b)
		if _, err := s.Add(path); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	f = sample()
	write(t, filepath.Join(dir, "trace.txt"), []byte("trace"))
	f.Depends = []string{strings.Repeat("0", 64)}
	b, _ := json.Marshal(f)
	write(t, path, b)
	if _, err := s.Add(path); err == nil {
		t.Fatal("unknown dependency accepted")
	}
	if hits, err := s.Search(""); err != nil || len(hits) != 0 {
		t.Fatal("failed add published a record")
	}
	if _, err := Parse([]byte(`{"source":{"task":"fake"}}`)); err == nil {
		t.Fatal("imported provenance")
	}
}

func TestSiblingEvidence(t *testing.T) {
	s := Store(t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "finding.json")
	b, _ := json.Marshal(sample())
	write(t, path, b)
	trace := filepath.Join(dir, "trace.txt")
	write(t, trace, []byte("trace"))
	if err := os.Truncate(trace, maxEvidence+1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(path); err == nil {
		t.Fatal("accepted oversized evidence")
	}
	if err := os.Remove(trace); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, trace); err != nil {
		t.Skip(err)
	}
	if _, err := s.Add(path); err == nil {
		t.Fatal("followed evidence symlink")
	}
}

func TestDraftCannotServeAsEvidence(t *testing.T) {
	s := Store(t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "draft.json")
	f := sample()
	for _, name := range []string{"draft.json", "alias.txt"} {
		f.Evidence = []string{name}
		b, _ := json.Marshal(f)
		write(t, path, b)
		if name == "alias.txt" {
			if err := os.Link(path, filepath.Join(dir, name)); err != nil {
				t.Skip(err)
			}
		}
		if _, err := s.Add(path); err == nil {
			t.Errorf("accepted the draft as evidence through %s", name)
		}
	}
}
