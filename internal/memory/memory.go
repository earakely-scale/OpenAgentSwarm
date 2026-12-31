// Package memory indexes research findings outside replicated protocol state.
package memory

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Finding is the portable finding.json submitted beside evidence files.
type Finding struct {
	Version     int      `json:"version"`
	Kind        string   `json:"kind"`
	Claim       string   `json:"claim"`
	Conditions  string   `json:"conditions"`
	Method      string   `json:"method"`
	Tags        []string `json:"tags"`
	Evidence    []string `json:"evidence"`
	Depends     []string `json:"depends_on,omitempty"`
	Contradicts string   `json:"contradicts,omitempty"`
	Supersedes  string   `json:"supersedes,omitempty"`
	License     string   `json:"license"`
	Split       string   `json:"split"`
}

// A local draft has no swarm provenance. The empty source participates in its ID.
type Source struct{}

// Record binds a portable claim to the exact evidence bytes.
type Record struct {
	Finding
	Source Source            `json:"source"`
	Files  map[string]string `json:"files"`
}

// ID pins a version including provenance.
func (r Record) ID() string { b, _ := json.Marshal(r); return proto.Digest(b)[7:] }

// Store names one private local catalog.
type Store string

func (s Store) path(sub, id string) string { return filepath.Join(string(s), sub, id) }

// Parse reads a single versioned draft.
func Parse(data []byte) (Finding, error) {
	var f Finding
	if len(data) > 32768 {
		return f, errors.New("finding exceeds 32 KiB")
	}
	if !utf8.Valid(data) {
		return f, errors.New("expected UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return f, err
	}
	if d.Decode(new(any)) != io.EOF {
		return f, errors.New("expected one JSON object")
	}
	return f, f.validate()
}

func (f Finding) validate() error {
	switch f.Kind {
	case "observation", "lemma", "method", "hypothesis", "counterexample", "negative", "question", "verifier":
	default:
		return errors.New("unknown kind")
	}
	switch f.Split {
	case "research", "train", "holdout":
	default:
		return errors.New("choose research, train or holdout")
	}
	if f.Version != 1 || len(f.Evidence) == 0 || len(f.Evidence) > 16 || len(f.Tags) == 0 || len(f.Depends) > 32 {
		return errors.New("expected version 1, tags, 1–16 evidence files and at most 32 dependencies")
	}
	for _, v := range []string{f.Claim, f.Conditions, f.Method, f.License} {
		if strings.TrimSpace(v) == "" {
			return errors.New("missing claim, conditions, method or license")
		}
	}
	seen := map[string]bool{}
	for _, name := range f.Evidence {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, "/:\\") || name == "." || name == "finding.json" || seen[name] {
			return fmt.Errorf("invalid or duplicate evidence filename %q", name)
		}
		seen[name] = true
	}
	return nil
}

const maxEvidence = 8 << 20

// read bounds the allocation before reading, including when the file grows.
func read(root *os.Root, name string, limit int64, draft os.FileInfo) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
		return nil, fmt.Errorf("expected regular file %q of 1 to %d bytes", name, limit)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if draft != nil {
		actual, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if os.SameFile(actual, draft) {
			return nil, errors.New("a draft cannot be its own evidence")
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != info.Size() {
		return nil, fmt.Errorf("size changed while reading %q", name)
	}
	return b, nil
}

// Add copies sibling evidence files without running them. Publish the record last.
func (s Store) Add(path string) (string, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer root.Close()
	draft, err := root.Lstat(filepath.Base(path))
	if err != nil {
		return "", err
	}
	data, err := read(root, filepath.Base(path), 32768, nil)
	if err != nil {
		return "", err
	}
	f, err := Parse(data)
	if err != nil {
		return "", err
	}
	refs := slices.Clone(f.Depends)
	if f.Supersedes != "" {
		refs = append(refs, f.Supersedes)
	}
	if f.Contradicts != "" {
		refs = append(refs, f.Contradicts)
	}
	for _, id := range refs {
		if _, err := s.record(id); err != nil {
			return "", fmt.Errorf("reference %q: %w", id, err)
		}
	}
	for _, dir := range []string{"objects", "records"} {
		if err := os.MkdirAll(s.path(dir, ""), 0700); err != nil {
			return "", err
		}
	}
	r := Record{Finding: f, Files: map[string]string{}}
	for _, name := range f.Evidence {
		b, err := read(root, name, maxEvidence, draft)
		if err != nil {
			return "", err
		}
		hash := proto.Digest(b)[7:]
		if err := durable.WriteFile(s.path("objects", hash), b, 0600); err != nil {
			return "", err
		}
		r.Files[name] = hash
	}
	b, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	id := r.ID()
	return id, durable.WriteFile(s.path("records", id+".json"), b, 0600)
}

func digest(id string) bool {
	if len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && id == strings.ToLower(id)
}

func (s Store) record(id string) (Record, error) {
	var r Record
	if !digest(id) {
		return r, errors.New("expected a full finding ID")
	}
	root, err := os.OpenRoot(s.path("records", ""))
	if err != nil {
		return r, err
	}
	defer root.Close()
	b, err := read(root, id+".json", 256<<10, nil)
	if err != nil {
		return r, err
	}
	if proto.Digest(b)[7:] != id || json.Unmarshal(b, &r) != nil || r.ID() != id || len(r.Files) != len(r.Evidence) {
		return r, fmt.Errorf("corrupt research record %s", id)
	}
	return r, r.validate()
}

// Verify checks the entire premise chain once, including shared ancestors.
func (s Store) Verify(id string) error {
	root, err := os.OpenRoot(s.path("objects", ""))
	if err != nil {
		return err
	}
	defer root.Close()
	seen := map[string]bool{}
	queue := []string{id}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		if seen[next] {
			continue
		}
		seen[next] = true
		r, err := s.record(next)
		if err != nil {
			return err
		}
		for _, name := range r.Evidence {
			hash := r.Files[name]
			if !digest(hash) {
				return fmt.Errorf("invalid digest for %q", name)
			}
			b, err := read(root, hash, maxEvidence, nil)
			if err != nil {
				return err
			}
			if proto.Digest(b)[7:] != hash {
				return fmt.Errorf("evidence mismatch for %s in %s", name, next)
			}
		}
		queue = append(queue, r.Depends...)
	}
	return nil
}

type Draft struct {
	ID string `json:"id"`
	Record
}

// Search returns matches and their direct objections and replacements in ID order.
// Only metadata is read. Use Verify before relying on the underlying evidence.
func (s Store) Search(query string) ([]Draft, error) {
	entries, err := os.ReadDir(s.path("records", ""))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	drafts := []Draft{}
	matched := map[string]bool{}
	terms := strings.Fields(strings.ToLower(query))
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		r, err := s.record(id)
		if err != nil {
			return nil, err
		}
		drafts = append(drafts, Draft{id, r})
		text := strings.ToLower(strings.Join([]string{id, r.Kind, r.Claim, r.Method, r.Conditions, strings.Join(r.Tags, " ")}, " "))
		matched[id] = !slices.ContainsFunc(terms, func(term string) bool { return !strings.Contains(text, term) })
	}
	return slices.DeleteFunc(drafts, func(d Draft) bool {
		return !matched[d.ID] && !matched[d.Contradicts] && !matched[d.Supersedes]
	}), nil
}
