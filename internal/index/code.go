package index

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Bounds on what one read of a repository returns.
const (
	MaxBlob      = 512 << 10 // bytes of a file's text
	MaxPatch     = 400 << 10 // bytes of a diff
	MaxTree      = 2000      // entries of a folder
	codeCacheMax = 64 << 20  // bytes of cached reads
)

// Files is a repository path at a commit: a folder's entries (and its README), or a file.
type Files struct {
	Repo    string      `json:"repo"`
	Ref     string      `json:"ref"`
	Head    string      `json:"head"`
	Path    string      `json:"path"`
	Type    string      `json:"type"` // tree or blob
	Entries []TreeEntry `json:"entries,omitempty"`
	Readme  *Blob       `json:"readme,omitempty"`
	Blob    *Blob       `json:"blob,omitempty"`
}

// TreeEntry is one name in a folder.
type TreeEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"` // tree, blob or commit (a submodule)
	Size int64  `json:"size,omitempty"`
}

// Blob is a file's contents, as text when it is text.
type Blob struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Text      string `json:"text,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Diff is what changed between two commits of a repository.
type Diff struct {
	Repo      string     `json:"repo"`
	From      string     `json:"from,omitempty"`
	To        string     `json:"to"`
	Files     []FileStat `json:"files"`
	Patch     string     `json:"patch"`
	Truncated bool       `json:"truncated,omitempty"`
}

// FileStat is one file's lines added and removed.
type FileStat struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary,omitempty"`
}

var (
	refRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	// ErrNotFound is a repository, commit or path the index doesn't have, or a commit no accepted change holds.
	ErrNotFound = errors.New("not found")
	// ErrBadRequest is a ref or path that isn't one.
	ErrBadRequest = errors.New("bad request")
	// ErrNotReady is a repository whose logged head the index's mirror hasn't rebuilt yet.
	ErrNotReady = errors.New("not ready")
)

// repoRef is a followed swarm's repository as the code views read it: its mirror, its logged head, and the heads
// of every change reviewers accepted, those a reset dropped included.
type repoRef struct {
	mirror string
	head   string
	heads  []string
}

// codeReader reads repositories from the index's bare mirrors. What it reads is named by commit and so never goes
// stale; it keeps recent reads, and runs few git processes at once.
type codeReader struct {
	sem   chan struct{}
	mu    sync.Mutex
	cache map[string][]byte
	order []string
	size  int
}

func (x *Index) code() *codeReader {
	x.codeOnce.Do(func() { x.codeR = &codeReader{sem: make(chan struct{}, 4), cache: map[string][]byte{}} })
	return x.codeR
}

func (c *codeReader) get(key string, v any) bool {
	c.mu.Lock()
	raw, ok := c.cache[key]
	c.mu.Unlock()
	return ok && json.Unmarshal(raw, v) == nil
}

func (c *codeReader) put(key string, v any) {
	raw, err := json.Marshal(v)
	if err != nil || len(raw) > codeCacheMax/8 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.cache[key]; ok {
		return
	}
	c.cache[key], c.order, c.size = raw, append(c.order, key), c.size+len(key)+len(raw)
	for c.size > codeCacheMax && len(c.order) > 0 {
		old := c.order[0]
		c.order = c.order[1:]
		c.size -= len(old) + len(c.cache[old])
		delete(c.cache, old)
	}
}

// capped keeps the first n bytes written to it and refuses the rest, which ends the git process writing.
type capped struct {
	buf  bytes.Buffer
	n    int
	over bool
}

func (w *capped) Write(p []byte) (int, error) {
	if room := w.n - w.buf.Len(); len(p) > room {
		w.buf.Write(p[:max(room, 0)])
		w.over = true
		return max(room, 0), errors.New("output limit")
	}
	return w.buf.Write(p)
}

// gitNice is the niceness git runs at where the system has one: below a host's own work, never above it.
const gitNice = 10

// git runs git on a mirror with no configuration but the mirror's own, keeping at most n bytes of its output.
func (c *codeReader) git(ctx context.Context, mirror string, n int, args ...string) ([]byte, bool, error) {
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	defer func() { <-c.sem }()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--git-dir=" + mirror, "-c", "core.hooksPath=/dev/null",
		"-c", "core.quotePath=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_LITERAL_PATHSPECS=1")
	out := &capped{n: n}
	cmd.Stdout = out
	err := runLow(cmd)
	if out.over {
		return out.buf.Bytes(), true, nil
	}
	return out.buf.Bytes(), false, err
}

// gitIn runs git on a folder with stdin, as git does, keeping a little of its output.
func (c *codeReader) gitIn(ctx context.Context, dir, stdin string, args ...string) error {
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-c.sem }()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--git-dir=" + dir, "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout = &capped{n: 4096}
	return runLow(cmd)
}

// cleanPath checks a repository path: relative, with no empty, '.' or '..' part.
func cleanPath(p string) (string, bool) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", true
	}
	if len(p) > 1024 || strings.ContainsAny(p, "\x00\n") {
		return "", false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
	}
	return p, true
}

// resolve names a commit by its full id: ref, or the repository's head when ref is empty. Only a commit an accepted
// change holds resolves: a step's head or one of its ancestors. A submitter's bundle may carry other objects into
// the mirror, which no reviewer saw and which the index doesn't show.
func (c *codeReader) resolve(ctx context.Context, r repoRef, ref string) (string, error) {
	if ref == "" {
		ref = r.head
		if ref == "" {
			return "", nil
		}
	}
	if !refRe.MatchString(ref) {
		return "", ErrBadRequest
	}
	key := "rev\x00" + r.mirror + "\x00" + ref
	var full string
	if c.get(key, &full) {
		return full, nil
	}
	out, _, err := c.git(ctx, r.mirror, 200, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		if ref == r.head {
			return "", ErrNotReady
		}
		return "", ErrNotFound
	}
	full = strings.TrimSpace(string(out))
	reviewed := false
	for _, h := range r.heads {
		if full == h {
			reviewed = true
			break
		}
	}
	for _, h := range r.heads {
		if reviewed {
			break
		}
		if _, _, err := c.git(ctx, r.mirror, 100, "merge-base", "--is-ancestor", full, h); err == nil {
			reviewed = true
		}
	}
	if !reviewed {
		return "", ErrNotFound
	}
	c.put(key, full)
	return full, nil
}

// state is a followed swarm's state, or nil.
func (x *Index) state(id string) *state.State {
	x.mu.Lock()
	t := x.swarms[id]
	x.mu.Unlock()
	if t == nil || t.b == nil {
		return nil
	}
	return t.b.State()
}

// repo finds a followed swarm's repository.
func (x *Index) repo(id, name string) (repoRef, bool) {
	x.mu.Lock()
	t := x.swarms[id]
	x.mu.Unlock()
	if t == nil || t.b == nil {
		return repoRef{}, false
	}
	r := t.b.State().Repos[name]
	if r == nil {
		return repoRef{}, false
	}
	ref := repoRef{mirror: filepath.Join(t.b.Dir, "repos", r.Name+".git"), head: r.Head}
	for _, s := range r.Steps {
		ref.heads = append(ref.heads, s.Head)
	}
	for _, reset := range r.Resets {
		for _, s := range reset.Dropped {
			ref.heads = append(ref.heads, s.Head)
		}
	}
	return ref, true
}

// Files reads a folder or a file of a swarm's repository at a commit (its head by default).
func (x *Index) Files(ctx context.Context, id, repo, ref, path string) (Files, error) {
	r, ok := x.repo(id, repo)
	if !ok {
		return Files{}, ErrNotFound
	}
	path, ok = cleanPath(path)
	if !ok {
		return Files{}, ErrBadRequest
	}
	c := x.code()
	sha, err := c.resolve(ctx, r, ref)
	if err != nil {
		return Files{}, err
	}
	mirror, head := r.mirror, r.head
	f := Files{Repo: repo, Ref: sha, Head: head, Path: path, Type: "tree"}
	if sha == "" {
		if path != "" {
			return Files{}, ErrNotFound
		}
		return f, nil // no change accepted yet
	}
	key := "files\x00" + mirror + "\x00" + sha + "\x00" + path
	if c.get(key, &f) {
		f.Head = head
		return f, nil
	}
	obj := sha + ":" + path // the commit's root tree when path is empty
	kind, _, err := c.git(ctx, mirror, 100, "cat-file", "-t", obj)
	if err != nil {
		return Files{}, ErrNotFound
	}
	switch strings.TrimSpace(string(kind)) {
	case "tree":
		out, _, err := c.git(ctx, mirror, 4<<20, "ls-tree", "-z", "-l", obj)
		if err != nil {
			return Files{}, err
		}
		f.Entries = parseTree(out, path)
		for _, e := range f.Entries {
			if e.Type == "blob" && strings.HasPrefix(strings.ToLower(e.Name), "readme") {
				if b, err := c.blob(ctx, mirror, sha, e.Path); err == nil && !b.Binary {
					f.Readme = &b
				}
				break
			}
		}
	case "blob":
		b, err := c.blob(ctx, mirror, sha, path)
		if err != nil {
			return Files{}, err
		}
		f.Type, f.Blob = "blob", &b
	default:
		return Files{}, ErrNotFound
	}
	c.put(key, f)
	return f, nil
}

func parseTree(out []byte, dir string) []TreeEntry {
	var list []TreeEntry
	for _, rec := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		meta, name, ok := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) < 4 {
			continue
		}
		e := TreeEntry{Name: name, Path: name, Type: f[1]}
		if dir != "" {
			e.Path = dir + "/" + name
		}
		e.Size, _ = strconv.ParseInt(f[3], 10, 64)
		list = append(list, e)
		if len(list) >= MaxTree {
			break
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if (list[i].Type == "tree") != (list[j].Type == "tree") {
			return list[i].Type == "tree"
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	return list
}

func (c *codeReader) blob(ctx context.Context, mirror, sha, path string) (Blob, error) {
	b := Blob{Path: path}
	size, _, err := c.git(ctx, mirror, 100, "cat-file", "-s", sha+":"+path)
	if err != nil {
		return b, ErrNotFound
	}
	b.Size, _ = strconv.ParseInt(strings.TrimSpace(string(size)), 10, 64)
	out, cut, err := c.git(ctx, mirror, MaxBlob, "cat-file", "blob", sha+":"+path)
	if err != nil {
		return b, err
	}
	head := out[:min(len(out), 8000)]
	if bytes.IndexByte(head, 0) >= 0 || (!cut && !utf8.Valid(out)) {
		b.Binary = true
		return b, nil
	}
	if cut {
		var ok bool
		if out, ok = cutAtRune(out); !ok {
			b.Binary = true
			return b, nil
		}
	}
	b.Text, b.Truncated = string(out), cut
	return b, nil
}

// cutAtRune drops the bytes of a character a read's limit cut in two, at most three, and says whether what is left
// is valid UTF-8; it reads the text a few times at most, however far in an invalid byte is.
func cutAtRune(b []byte) ([]byte, bool) {
	for k := 0; k < utf8.UTFMax; k++ {
		if utf8.Valid(b) {
			return b, true
		}
		if len(b) == 0 {
			break
		}
		b = b[:len(b)-1]
	}
	return b, false
}

// emptyTree is the id of the empty tree in the mirror's object format, the base of a repository's first change.
func (c *codeReader) emptyTree(ctx context.Context, mirror string) (string, error) {
	key := "empty\x00" + mirror
	var id string
	if c.get(key, &id) {
		return id, nil
	}
	out, _, err := c.git(ctx, mirror, 200, "hash-object", "-t", "tree", os.DevNull)
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(string(out))
	c.put(key, id)
	return id, nil
}

// Diff is what changed in a swarm's repository from one commit to another; an empty from means from nothing.
func (x *Index) Diff(ctx context.Context, id, repo, from, to string) (Diff, error) {
	r, ok := x.repo(id, repo)
	if !ok || to == "" {
		return Diff{}, ErrNotFound
	}
	c := x.code()
	toSHA, err := c.resolve(ctx, r, to)
	if err != nil {
		return Diff{}, err
	}
	fromSHA := ""
	if from != "" {
		if fromSHA, err = c.resolve(ctx, r, from); err != nil {
			return Diff{}, err
		}
	}
	return c.diff(ctx, r.mirror, repo, fromSHA, toSHA)
}

// diff is what changed in a repository folder from one commit to another, both already checked.
func (c *codeReader) diff(ctx context.Context, dir, repo, fromSHA, toSHA string) (Diff, error) {
	d := Diff{Repo: repo, From: fromSHA, To: toSHA}
	key := "diff\x00" + dir + "\x00" + fromSHA + "\x00" + toSHA
	if c.get(key, &d) {
		return d, nil
	}
	base := fromSHA
	if base == "" {
		var err error
		if base, err = c.emptyTree(ctx, dir); err != nil {
			return Diff{}, err
		}
	}
	var err error
	if d.Files, err = c.numstat(ctx, dir, base, toSHA); err != nil {
		return Diff{}, err
	}
	out, cut, err := c.git(ctx, dir, MaxPatch, "diff", "--no-color", "--no-ext-diff", "--no-textconv",
		"--no-renames", base, toSHA)
	if err != nil {
		return Diff{}, err
	}
	if cut {
		if trimmed, ok := cutAtRune(out); ok {
			out = trimmed
		}
	}
	d.Patch, d.Truncated = string(out), cut
	c.put(key, d)
	return d, nil
}

func (c *codeReader) numstat(ctx context.Context, mirror, base, head string) ([]FileStat, error) {
	out, _, err := c.git(ctx, mirror, 1<<20, "diff", "--numstat", "-z", "--no-renames", base, head)
	if err != nil {
		return nil, err
	}
	files := []FileStat{}
	for _, rec := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			continue
		}
		s := FileStat{Path: f[2]}
		if f[0] == "-" {
			s.Binary = true
		} else {
			s.Added, _ = strconv.Atoi(f[0])
			s.Removed, _ = strconv.Atoi(f[1])
		}
		files = append(files, s)
	}
	return files, nil
}

// fillChange reads a task's change from the mirror: the files it touched and its commits.
func (c *codeReader) fillChange(ctx context.Context, mirror string, ch *Change) error {
	base := ch.Base
	if base == "" {
		var err error
		if base, err = c.emptyTree(ctx, mirror); err != nil {
			return err
		}
	}
	key := "change\x00" + mirror + "\x00" + ch.Base + "\x00" + ch.Head
	var cached Change
	if c.get(key, &cached) {
		ch.Files, ch.Commits, ch.Added, ch.Removed = cached.Files, cached.Commits, cached.Added, cached.Removed
		return nil
	}
	files, err := c.numstat(ctx, mirror, base, ch.Head)
	if err != nil {
		return err
	}
	ch.Files = files
	for _, f := range files {
		ch.Added += f.Added
		ch.Removed += f.Removed
	}
	rng := ch.Head
	if ch.Base != "" {
		rng = ch.Base + ".." + ch.Head
	}
	out, _, err := c.git(ctx, mirror, 1<<20, "log", "-z", "-n", "50",
		"--format=%H%x00%s%x00%(trailers:key=Assisted-by,valueonly,separator=%x2C)", rng)
	if err != nil {
		return err
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	for i := 0; i+2 < len(fields); i += 3 {
		ch.Commits = append(ch.Commits, Commit{SHA: strings.TrimSpace(fields[i]), Subject: clip(fields[i+1], 200),
			AssistedBy: clip(strings.TrimSpace(fields[i+2]), 100)})
	}
	c.put(key, ch)
	return nil
}

// CommitView is one commit of a repository: what it says and what it changed from its first parent.
type CommitView struct {
	Repo       string `json:"repo"`
	SHA        string `json:"sha"`
	Parent     string `json:"parent,omitempty"`
	Subject    string `json:"subject"`
	Body       string `json:"body,omitempty"`
	AssistedBy string `json:"assisted_by,omitempty"`
	Time       string `json:"time,omitempty"`
	Diff       Diff   `json:"diff"`
}

// Commit reads one commit an accepted change holds, with its change from its first parent.
func (x *Index) Commit(ctx context.Context, id, repo, ref string) (CommitView, error) {
	r, ok := x.repo(id, repo)
	if !ok || ref == "" {
		return CommitView{}, ErrNotFound
	}
	c := x.code()
	sha, err := c.resolve(ctx, r, ref)
	if err != nil {
		return CommitView{}, err
	}
	key := "commit\x00" + r.mirror + "\x00" + sha
	var v CommitView
	if c.get(key, &v) {
		return v, nil
	}
	out, _, err := c.git(ctx, r.mirror, 64<<10, "show", "-s", "--format=%P%x00%s%x00%b%x00%(trailers:key=Assisted-by,valueonly,separator=%x2C)%x00%cI", sha)
	if err != nil {
		return CommitView{}, err
	}
	f := strings.SplitN(string(out), "\x00", 5)
	if len(f) < 5 {
		return CommitView{}, ErrNotFound
	}
	v = CommitView{Repo: repo, SHA: sha, Subject: clip(f[1], 300), Body: clip(strings.TrimSpace(f[2]), 8000),
		AssistedBy: clip(strings.TrimSpace(f[3]), 100), Time: strings.TrimSpace(f[4])}
	if parents := strings.Fields(f[0]); len(parents) > 0 {
		v.Parent = parents[0]
	}
	if v.Diff, err = c.diff(ctx, r.mirror, repo, v.Parent, sha); err != nil {
		return CommitView{}, err
	}
	c.put(key, v)
	return v, nil
}

// MaxPaths is how many file paths the index lists for a repository's head.
const MaxPaths = 5000

// Paths lists the files of a repository at its head, so a swarm's text can link the paths it names.
func (x *Index) Paths(ctx context.Context, id, repo string) ([]string, error) {
	r, ok := x.repo(id, repo)
	if !ok {
		return nil, ErrNotFound
	}
	c := x.code()
	sha, err := c.resolve(ctx, r, "")
	if err != nil || sha == "" {
		return []string{}, err
	}
	key := "paths\x00" + r.mirror + "\x00" + sha
	var out []string
	if c.get(key, &out) {
		return out, nil
	}
	raw, _, err := c.git(ctx, r.mirror, 4<<20, "ls-tree", "-r", "-z", "--name-only", sha)
	if err != nil {
		return nil, err
	}
	out = []string{}
	for _, p := range strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		if p != "" && len(out) < MaxPaths {
			out = append(out, p)
		}
	}
	c.put(key, out)
	return out, nil
}

// FileCommit is one commit that changed a file, credited to its task when it is an accepted change's head.
type FileCommit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
	Time    string `json:"time,omitempty"`
	Task    string `json:"task,omitempty"`
	Author  string `json:"author,omitempty"`
}

// MaxFileLog is how many commits a file's history lists, newest first.
const MaxFileLog = 30

// FileLog lists the commits on a repository's head that changed a path, newest first.
func (x *Index) FileLog(ctx context.Context, id, repo, path string) ([]FileCommit, error) {
	r, ok := x.repo(id, repo)
	if !ok {
		return nil, ErrNotFound
	}
	path, ok = cleanPath(path)
	if !ok || path == "" {
		return nil, ErrBadRequest
	}
	c := x.code()
	sha, err := c.resolve(ctx, r, "")
	if err != nil || sha == "" {
		return []FileCommit{}, err
	}
	key := "filelog\x00" + r.mirror + "\x00" + sha + "\x00" + path
	var out []FileCommit
	if c.get(key, &out) {
		return out, nil
	}
	// Only a file the head has gets a history: anything else would run git and fill the cache for nothing.
	paths, err := x.Paths(ctx, id, repo)
	if err != nil {
		return nil, err
	}
	known := false
	for _, p := range paths {
		if p == path {
			known = true
			break
		}
	}
	if !known {
		return nil, ErrNotFound
	}
	raw, _, err := c.git(ctx, r.mirror, 1<<20, "log", "-z", "-n", strconv.Itoa(MaxFileLog), "--format=%H%x00%s%x00%cI",
		sha, "--", path)
	if err != nil {
		return nil, err
	}
	st := x.state(id)
	byHead := map[string]string{}
	if st != nil {
		if rr := st.Repos[repo]; rr != nil {
			for _, s := range rr.Steps {
				byHead[s.Head] = s.Task
			}
		}
	}
	out = []FileCommit{}
	f := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	for i := 0; i+2 < len(f); i += 3 {
		fc := FileCommit{SHA: strings.TrimSpace(f[i]), Subject: clip(f[i+1], 200), Time: strings.TrimSpace(f[i+2])}
		if task := byHead[fc.SHA]; task != "" {
			fc.Task = task
			if tk := st.Tasks[task]; tk != nil && tk.Submission != nil {
				fc.Author = tk.Submission.By
			}
		}
		out = append(out, fc)
	}
	if len(out) > 0 {
		c.put(key, out)
	}
	return out, nil
}
