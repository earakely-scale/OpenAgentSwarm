package index

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"math/bits"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Bounds on what the search keeps of a swarm.
const (
	// MaxSearchText is how many bytes of file text the search holds for one swarm, across its repositories: past it,
	// files are left out, and the answer counts them as skipped. Ten times erdos's 2.2 MB fits in it.
	MaxSearchText = 32 << 20
	// MaxSearchFiles is how many files of one repository the search reads.
	MaxSearchFiles = 20000
	// maxSearchFile is the largest file the search reads; a file is searched as far as the files view shows it,
	// MaxBlob bytes.
	maxSearchFile = 2 << 20
)

// sdoc is one text the search finds things in: a file at a repository's head, a task, or a post.
type sdoc struct {
	text   string
	lang   string
	starts []uint32 // where each line after the first begins
	decls  []decl
	// a file
	repo, path, fpath string
	// a task: its id, and where its body, criteria and summary start in text, its title running up to the first
	task   string
	fields [3]int
	// a post
	post *postDoc
}

// postDoc is what the search keeps of a post, beside its text.
type postDoc struct {
	index                                          int64
	kind, actor, harness, task, proposal, decision string
}

// lineOf is the line, from 1, holding byte i.
func (d *sdoc) lineOf(i int) int {
	if d.starts == nil {
		return strings.Count(d.text[:i], "\n") + 1
	}
	return sort.Search(len(d.starts), func(k int) bool { return int(d.starts[k]) > i }) + 1
}

// line is the text of line n, from 1, and where it starts.
func (d *sdoc) line(n int) (string, int) {
	if d.starts == nil {
		from := 0
		for k := 1; k < n; k++ {
			at := strings.IndexByte(d.text[from:], '\n')
			if at < 0 {
				return "", len(d.text)
			}
			from += at + 1
		}
		to := strings.IndexByte(d.text[from:], '\n')
		if to < 0 {
			to = len(d.text) - from
		}
		return strings.TrimSuffix(d.text[from:from+to], "\r"), from
	}
	from := 0
	if n > 1 {
		from = int(d.starts[n-2])
	}
	to := len(d.text)
	if n-1 < len(d.starts) {
		to = int(d.starts[n-1]) - 1
	}
	return strings.TrimSuffix(d.text[from:to], "\r"), from
}

func (d *sdoc) lineCount() int {
	if d.starts != nil {
		return len(d.starts) + 1
	}
	return strings.Count(strings.TrimSuffix(d.text, "\n"), "\n") + 1
}

// lineStarts is where each line after the first begins; a newline that ends the text starts no line, as the files
// view shows it.
func lineStarts(text string) []uint32 {
	out := []uint32{}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' && i+1 < len(text) {
			out = append(out, uint32(i+1))
		}
	}
	return out
}

// corpus is a token index over documents: every name-like run of their folded text in a dictionary that a query's
// runs are found in as substrings, so isSidon_card is found by sidon, Sidon or card, and each token's documents.
// A query narrows to the documents holding its runs, then reads those.
type corpus struct {
	docs   []*sdoc
	dict   string   // every token, sorted, each after a NUL, with a NUL at the end
	starts []uint32 // where token k starts in dict
	offs   []uint32 // token k's documents are ids[offs[k]:offs[k+1]]
	ids    []uint32
	bytes  int64
}

func buildCorpus(docs []*sdoc) *corpus {
	post := map[string][]uint32{}
	var f folded
	var size int64
	for i, d := range docs {
		size += int64(len(d.text))
		f.fold(d.text)
		id := uint32(i)
		tokens(f.b, func(tok []byte) {
			l, ok := post[string(tok)]
			if !ok {
				post[string(tok)] = []uint32{id}
			} else if l[len(l)-1] != id {
				post[string(tok)] = append(l, id)
			}
		})
	}
	keys := make([]string, 0, len(post))
	n := 0
	for k, l := range post {
		keys = append(keys, k)
		n += len(l)
	}
	sort.Strings(keys)
	c := &corpus{docs: docs, starts: make([]uint32, len(keys)), offs: make([]uint32, len(keys)+1), ids: make([]uint32, 0, n),
		bytes: size}
	var dict strings.Builder
	for k, key := range keys {
		dict.WriteByte(0)
		c.starts[k] = uint32(dict.Len())
		dict.WriteString(key)
		c.offs[k] = uint32(len(c.ids))
		c.ids = append(c.ids, post[key]...)
	}
	dict.WriteByte(0)
	c.offs[len(keys)] = uint32(len(c.ids))
	c.dict = dict.String()
	return c
}

// bitset marks documents.
type bitset []uint64

func newBitset(n int) bitset { return make(bitset, (n+63)/64) }

func fullBitset(n int) bitset {
	b := newBitset(n)
	for i := range b {
		b[i] = ^uint64(0)
	}
	if r := n % 64; r != 0 {
		b[len(b)-1] = 1<<r - 1
	}
	return b
}

func (b bitset) set(i uint32) { b[i/64] |= 1 << (i % 64) }

func (b bitset) has(i uint32) bool { return b[i/64]&(1<<(i%64)) != 0 }

func (b bitset) and(o bitset) {
	for i := range b {
		b[i] &= o[i]
	}
}

func (b bitset) each(f func(uint32) bool) {
	for w, x := range b {
		for x != 0 {
			if !f(uint32(w*64 + bits.TrailingZeros64(x))) {
				return
			}
			x &= x - 1
		}
	}
}

// having marks the documents holding a token that has run in it.
func (c *corpus) having(run string, into bitset) {
	for from := 0; from < len(c.dict); {
		i := strings.Index(c.dict[from:], run)
		if i < 0 {
			return
		}
		at := uint32(from + i)
		k := sort.Search(len(c.starts), func(k int) bool { return c.starts[k] > at }) - 1
		for _, id := range c.ids[c.offs[k]:c.offs[k+1]] {
			into.set(id)
		}
		from = len(c.dict)
		if k+1 < len(c.starts) {
			from = int(c.starts[k+1])
		}
	}
}

// candidates are the documents that may hold every term: those holding each of its name-like runs, or, for a term
// with none, every document; extra may add documents that match a term another way (its path, a declaration).
func (c *corpus) candidates(terms []term, extra func(ti int, into bitset)) bitset {
	all := fullBitset(len(c.docs))
	for ti, t := range terms {
		var b bitset
		if len(t.runs) == 0 {
			b = fullBitset(len(c.docs))
		} else {
			for k, r := range t.runs {
				br := newBitset(len(c.docs))
				c.having(r, br)
				if k == 0 {
					b = br
				} else {
					b.and(br)
				}
			}
		}
		if extra != nil {
			extra(ti, b)
		}
		all.and(b)
	}
	return all
}

// repoSearch is one repository's code as the search holds it, at a reviewed commit.
type repoSearch struct {
	name, head string
	c          *corpus
	blobs      map[string]*sdoc // by blob id, for the next build to keep
	defs       map[string][]defRef
	files      int
	skipped    int
}

// defRef is a declaration in a corpus.
type defRef struct{ doc, decl int }

// defsOf maps each declaration's full name, folded, and every dotted end of it to the declaration, so a query for
// Erdos30.card_le_h finds card_le_h declared in namespace ErdosSwarm.Erdos30.
func defsOf(docs []*sdoc) map[string][]defRef {
	out := map[string][]defRef{}
	for i, d := range docs {
		for k, dc := range d.decls {
			if dc.full == "" || d.lang == "markdown" {
				continue
			}
			full := foldString(dc.full)
			for {
				if len(out[full]) < 20 {
					out[full] = append(out[full], defRef{i, k})
				}
				dot := strings.IndexByte(full, '.')
				if dot < 0 {
					break
				}
				full = full[dot+1:]
			}
		}
	}
	return out
}

// treeEntry is one file of a commit's tree.
type treeEntry struct {
	path, blob string
	size       int64
}

func lsTree(raw []byte) []treeEntry {
	var out []treeEntry
	for _, rec := range strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		meta, p, ok := strings.Cut(rec, "\t")
		f := strings.Fields(meta) // mode type object size
		if !ok || len(f) != 4 || f[1] != "blob" {
			continue
		}
		size, _ := strconv.ParseInt(f[3], 10, 64)
		out = append(out, treeEntry{path: p, blob: f[2], size: size})
	}
	return out
}

// textDoc is a file's contents as the search reads them, or nil for a binary file: no NUL in its first 8,000 bytes,
// valid UTF-8, and cut to MaxBlob bytes at a character, as the files view shows it.
func textDoc(data []byte, cut bool) *sdoc {
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 || (!cut && !utf8.Valid(data)) {
		return nil
	}
	if cut {
		for len(data) > 0 && !utf8.Valid(data) {
			data = data[:len(data)-1]
		}
	}
	text := string(data)
	return &sdoc{text: text, starts: lineStarts(text)}
}

// catBlobs reads blobs from a mirror through one git cat-file --batch, keeping at most keep bytes of each.
func (c *codeReader) catBlobs(ctx context.Context, mirror string, oids []string, keep int, f func(oid string, data []byte, cut bool)) error {
	if len(oids) == 0 {
		return nil
	}
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-c.sem }()
	cmd := exec.CommandContext(ctx, "git", "--git-dir="+mirror, "-c", "core.hooksPath=/dev/null", "cat-file", "--batch")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = strings.NewReader(strings.Join(oids, "\n") + "\n")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	r := bufio.NewReaderSize(out, 64<<10)
	buf := make([]byte, keep)
	var rerr error
	for range oids {
		head, err := r.ReadString('\n')
		if err != nil {
			rerr = err
			break
		}
		hd := strings.Fields(head) // oid type size, or oid missing
		if len(hd) != 3 {
			continue
		}
		size, err := strconv.ParseInt(hd[2], 10, 64)
		if err != nil {
			rerr = err
			break
		}
		n := int(min(size, int64(keep)))
		if _, err := io.ReadFull(r, buf[:n]); err != nil {
			rerr = err
			break
		}
		if _, err := io.CopyN(io.Discard, r, size-int64(n)+1); err != nil {
			rerr = err
			break
		}
		if hd[1] == "blob" {
			f(hd[0], buf[:n], int64(n) < size)
		}
	}
	io.Copy(io.Discard, r)
	if err := cmd.Wait(); err != nil && rerr == nil {
		rerr = err
	}
	return rerr
}

// buildRepo reads a repository at its reviewed head into a repoSearch. Files whose blobs prev already read are kept
// from it, so a new head reads only what changed; budget bounds the bytes of text it holds.
func (x *Index) buildRepo(ctx context.Context, id, name string, prev *repoSearch, budget int64) (*repoSearch, error) {
	r, ok := x.repo(id, name)
	if !ok {
		return nil, ErrNotFound
	}
	c := x.code()
	sha, err := c.resolve(ctx, r, "")
	if err != nil {
		return nil, err
	}
	return c.readRepo(ctx, r.mirror, name, sha, prev, budget)
}

// readRepo reads a mirror's tree at sha, a commit already checked, into a repoSearch.
func (c *codeReader) readRepo(ctx context.Context, mirror, name, sha string, prev *repoSearch, budget int64) (*repoSearch, error) {
	rs := &repoSearch{name: name, head: sha, blobs: map[string]*sdoc{}}
	if sha == "" {
		rs.c = buildCorpus(nil)
		return rs, nil
	}
	raw, _, err := c.git(ctx, mirror, 16<<20, "ls-tree", "-r", "-l", "-z", sha)
	if err != nil {
		return nil, err
	}
	entries := lsTree(raw)
	var need []string
	wanted := map[string]bool{}
	for _, e := range entries {
		if e.size > maxSearchFile || wanted[e.blob] {
			continue
		}
		if prev != nil {
			if d, ok := prev.blobs[e.blob]; ok {
				rs.blobs[e.blob] = d // nil for a binary file
				continue
			}
		}
		wanted[e.blob] = true
		need = append(need, e.blob)
	}
	err = c.catBlobs(ctx, mirror, need, MaxBlob, func(oid string, data []byte, cut bool) {
		rs.blobs[oid] = textDoc(data, cut)
	})
	if err != nil {
		return nil, err
	}
	var docs []*sdoc
	var used int64
	for _, e := range entries {
		b, ok := rs.blobs[e.blob]
		switch {
		case e.size > maxSearchFile:
			rs.skipped++
			continue
		case !ok || b == nil:
			continue // binary
		case len(docs) >= MaxSearchFiles || used+int64(len(b.text)) > budget:
			rs.skipped++
			continue
		}
		used += int64(len(b.text))
		lang := langOf(e.path)
		if b.lang != lang {
			// The same blob under another name is read as that name's language.
			b = &sdoc{text: b.text, starts: b.starts, lang: lang, decls: declarations(lang, b.text, b.starts)}
			if rs.blobs[e.blob].lang == "" {
				rs.blobs[e.blob] = b
			}
		}
		d := *b
		d.repo, d.path, d.fpath = name, e.path, foldString(e.path)
		docs = append(docs, &d)
	}
	rs.files = len(docs)
	rs.c = buildCorpus(docs)
	rs.defs = defsOf(docs)
	return rs, nil
}

// swarmSearch is one swarm's search index: its code by repository, and its tasks and talk.
type swarmSearch struct {
	mu       sync.Mutex
	repos    map[string]*repoSearch
	building map[string]chan struct{}
	failed   map[string]time.Time

	textMu  sync.Mutex // held while tasks and talk are rebuilt
	text    *textIndex
	cache   []*ranked
	cacheMu sync.Mutex
}

// textIndex is a swarm's tasks and posts, as its log stood after version entries.
type textIndex struct {
	version     int64
	built       time.Time
	tasks, talk *corpus
}

// searcher holds every followed swarm's search index.
type searcher struct {
	mu     sync.Mutex
	swarms map[string]*swarmSearch
	sem    chan struct{}
}

// MaxSearches is how many searches the index runs at once; more wait.
const MaxSearches = 8

func (x *Index) searcher() *searcher {
	x.searchOnce.Do(func() {
		x.searchR = &searcher{swarms: map[string]*swarmSearch{}, sem: make(chan struct{}, MaxSearches)}
	})
	return x.searchR
}

func (s *searcher) of(id string) *swarmSearch {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss := s.swarms[id]
	if ss == nil {
		ss = &swarmSearch{repos: map[string]*repoSearch{}, building: map[string]chan struct{}{}, failed: map[string]time.Time{}}
		s.swarms[id] = ss
	}
	return ss
}

// searchRetry is how long a repository whose build failed waits before the next.
const searchRetry = 15 * time.Second

// codeIndex is a repository's code at its reviewed head, building it when the head moved: it waits up to wait for the
// build and meanwhile answers the last one built, or nil. building says a newer head is still being read.
func (x *Index) codeIndex(ctx context.Context, id, name string, wait time.Duration) (*repoSearch, bool) {
	r, ok := x.repo(id, name)
	if !ok {
		return nil, false
	}
	ss := x.searcher().of(id)
	ss.mu.Lock()
	cur := ss.repos[name]
	if cur != nil && cur.head == r.head {
		ss.mu.Unlock()
		return cur, false
	}
	ch := ss.building[name]
	if ch == nil {
		if at, ok := ss.failed[name]; ok && time.Since(at) < searchRetry {
			ss.mu.Unlock()
			return cur, true
		}
		ch = make(chan struct{})
		ss.building[name] = ch
		var others int64
		for n, o := range ss.repos {
			if n != name && o.c != nil {
				others += o.c.bytes
			}
		}
		go func() {
			bctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			rs, err := x.buildRepo(bctx, id, name, cur, max(MaxSearchText-others, 0))
			ss.mu.Lock()
			if err == nil {
				ss.repos[name] = rs
				delete(ss.failed, name)
			} else {
				ss.failed[name] = time.Now()
				if !errors.Is(err, ErrNotReady) {
					x.Log.Printf("swarm %s repository %s: search index: %v", id, name, err)
				}
			}
			delete(ss.building, name)
			ss.mu.Unlock()
			close(ch)
		}()
	}
	ss.mu.Unlock()
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-ch:
		case <-t.C:
		case <-ctx.Done():
		}
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	cur = ss.repos[name]
	return cur, cur == nil || cur.head != r.head
}

// textEvery is how often a swarm's tasks and talk are read again while its log grows.
const textEvery = 5 * time.Second

// textIndexOf is a swarm's tasks and talk, read again when its log has grown and the last read is older than
// textEvery; with it, the swarm's state and the log's ticks.
func (x *Index) textIndexOf(id string) (*textIndex, *state.State, ticks, bool) {
	var version int64
	var tk ticks
	st, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		version, tk = t.scanned, l.ticks
		return true
	})
	if !ok {
		return nil, nil, nil, false
	}
	ss := x.searcher().of(id)
	ss.textMu.Lock()
	defer ss.textMu.Unlock()
	if ti := ss.text; ti != nil && (ti.version == version || time.Since(ti.built) < textEvery) {
		return ti, st, tk, true
	}
	var posts []*postDocText
	st, ok = x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		version, tk = t.scanned, l.ticks
		for _, th := range l.threads {
			for _, p := range th {
				text := p.Text
				if p.Summary != "" {
					text = strings.TrimSpace(p.Summary + "\n" + p.Text)
				}
				if text == "" {
					continue
				}
				posts = append(posts, &postDocText{text: text, post: postDoc{index: p.Index, kind: p.Kind, actor: p.Actor,
					harness: p.Harness, task: p.Task, proposal: p.Proposal, decision: p.Decision}})
			}
		}
		return true
	})
	if !ok {
		return nil, nil, nil, false
	}
	ss.text = buildText(version, st, posts)
	return ss.text, st, tk, true
}

// buildText indexes a swarm's tasks, as st holds them, and its posts.
func buildText(version int64, st *state.State, posts []*postDocText) *textIndex {
	slices.SortFunc(posts, func(a, b *postDocText) int { return cmp.Compare(a.post.index, b.post.index) })
	talk := make([]*sdoc, 0, len(posts))
	for _, p := range posts {
		talk = append(talk, &sdoc{text: p.text, lang: "text", post: &p.post})
	}
	var tasks []*sdoc
	for _, t := range st.SortedTasks() {
		d := &sdoc{lang: "text", task: t.ID}
		var b strings.Builder
		b.WriteString(clip(t.Title, 200))
		for k, f := range []string{t.Body, t.Criteria, summaryOf(t)} {
			b.WriteByte('\n')
			d.fields[k] = b.Len()
			b.WriteString(f)
		}
		d.text = b.String()
		tasks = append(tasks, d)
	}
	return &textIndex{version: version, built: time.Now(), tasks: buildCorpus(tasks), talk: buildCorpus(talk)}
}

type postDocText struct {
	text string
	post postDoc
}

func summaryOf(t *state.Task) string {
	if t.Submission == nil {
		return ""
	}
	return t.Submission.Summary
}

// refreshSearch reads each followed swarm's repositories whose heads moved into its search index, and drops the
// indexes of swarms the index no longer follows.
func (x *Index) refreshSearch(ctx context.Context) {
	s := x.searcher()
	x.mu.Lock()
	type want struct{ id, repo string }
	var list []want
	live := map[string]bool{}
	for id, t := range x.swarms {
		if t.b == nil {
			continue
		}
		live[id] = true
		for name := range t.b.State().Repos {
			list = append(list, want{id, name})
		}
	}
	x.mu.Unlock()
	s.mu.Lock()
	for id := range s.swarms {
		if !live[id] {
			delete(s.swarms, id)
		}
	}
	s.mu.Unlock()
	for _, w := range list {
		if ctx.Err() != nil {
			return
		}
		x.codeIndex(ctx, w.id, w.repo, 2*time.Minute)
	}
}
