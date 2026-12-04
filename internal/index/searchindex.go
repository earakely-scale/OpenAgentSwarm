package index

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"os"
	"os/exec"
	"runtime/debug"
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
	// MaxSearchBytes is how many bytes of files the search holds for one swarm, across its repositories: their text,
	// line tables, declarations and tokens, as held and the corpus count them, which a build's heap stays within.
	// Past it, files are left out, and the answer counts them as skipped. Erdos holds 4.6 MB (2.5 MB of text), so ten
	// times it fits.
	MaxSearchBytes = 64 << 20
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
	scopes []scope // the commands that scope its names, for the code views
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
	out := make([]uint32, 0, strings.Count(strings.TrimSuffix(text, "\n"), "\n"))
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
	var b corpusBuilder
	for _, d := range docs {
		b.add(d, math.MaxInt64)
	}
	return b.build()
}

// corpusBuilder gathers documents for a corpus: each document's distinct tokens, copied back to back into one
// arena, with a record of each, so a build holds about a few bytes for each token of each document, and no map.
type corpusBuilder struct {
	docs  []*sdoc
	arena []byte
	recs  []tokenRec
	used  int64 // what the documents cost to hold, as add counts it
	f     folded
	toks  [][]byte
}

// tokenRec is one token of one document: where it is in the arena, its length, and the document.
type tokenRec struct{ at, n, doc uint32 }

// add adds a document unless what it costs to hold would take the builder past budget: what held counts, and for
// each of its distinct tokens a posting and, at most, its own entry in the dictionary.
func (b *corpusBuilder) add(d *sdoc, budget int64) bool {
	b.f.fold(d.text)
	b.toks = b.toks[:0]
	tokens(b.f.b, func(tok []byte) { b.toks = append(b.toks, tok) })
	slices.SortFunc(b.toks, bytes.Compare)
	b.toks = slices.CompactFunc(b.toks, bytes.Equal)
	cost := d.held()
	for _, tok := range b.toks {
		cost += int64(len(tok)) + 13
	}
	if b.used+cost > budget {
		return false
	}
	b.used += cost
	id := uint32(len(b.docs))
	for _, tok := range b.toks {
		b.recs = append(b.recs, tokenRec{uint32(len(b.arena)), uint32(len(tok)), id})
		b.arena = append(b.arena, tok...)
	}
	b.docs = append(b.docs, d)
	return true
}

func (b *corpusBuilder) build() *corpus {
	tok := func(r tokenRec) []byte { return b.arena[r.at : r.at+r.n] }
	slices.SortFunc(b.recs, func(x, y tokenRec) int { return cmp.Or(bytes.Compare(tok(x), tok(y)), cmp.Compare(x.doc, y.doc)) })
	n, size := 0, 0
	for i, r := range b.recs {
		if i == 0 || !bytes.Equal(tok(r), tok(b.recs[i-1])) {
			n, size = n+1, size+int(r.n)+1
		}
	}
	c := &corpus{docs: b.docs, starts: make([]uint32, 0, n), offs: make([]uint32, 0, n+1), ids: make([]uint32, 0, len(b.recs))}
	var dict strings.Builder
	dict.Grow(size + 1)
	for i, r := range b.recs {
		if i == 0 || !bytes.Equal(tok(r), tok(b.recs[i-1])) {
			dict.WriteByte(0)
			c.starts = append(c.starts, uint32(dict.Len()))
			dict.Write(tok(r))
			c.offs = append(c.offs, uint32(len(c.ids)))
		}
		c.ids = append(c.ids, r.doc)
	}
	dict.WriteByte(0)
	c.offs = append(c.offs, uint32(len(c.ids)))
	c.dict = dict.String()
	for _, d := range b.docs {
		c.bytes += int64(len(d.text))
	}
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
	defs       []defEntry
	byPath     map[string]int32    // each file by its path, for the code views
	spaces     map[string][]symRef // each Lean namespace by its full name, with the commands that open it
	prefixes   []nsPrefix          // the namespaces dotted commands open on the way, as spaces' 'p' entries name them
	names      []nameRow           // each named declaration and namespace, for the declarations search
	files      int
	skipped    int
	held       int64 // of the swarm's MaxSearchBytes
}

// defRef is a declaration in a corpus.
type defRef struct{ doc, decl int }

// defEntry is a declaration under one of the names it is found by.
type defEntry struct {
	name string
	ref  defRef
}

// maxSameName is how many declarations one name finds.
const maxSameName = 20

// defsOf lists each declaration under its full name, folded, and every dotted end of it, sorted by name, so a query
// for Erdos30.card_le_h finds card_le_h declared in namespace ErdosSwarm.Erdos30.
func defsOf(docs []*sdoc) []defEntry {
	n := 0
	for _, d := range docs {
		for _, dc := range d.decls {
			if dc.full != "" && d.lang != "markdown" {
				n += 1 + strings.Count(dc.full, ".")
			}
		}
	}
	out := make([]defEntry, 0, n)
	for i, d := range docs {
		if d.lang == "markdown" {
			continue
		}
		for k, dc := range d.decls {
			if dc.full == "" {
				continue
			}
			for full := foldString(dc.full); ; {
				out = append(out, defEntry{full, defRef{i, k}})
				dot := strings.IndexByte(full, '.')
				if dot < 0 {
					break
				}
				full = full[dot+1:]
			}
		}
	}
	slices.SortStableFunc(out, func(a, b defEntry) int { return strings.Compare(a.name, b.name) })
	kept, run := out[:0], 0
	for i, e := range out {
		if i > 0 && e.name == kept[len(kept)-1].name {
			if run++; run >= maxSameName {
				continue
			}
		} else {
			run = 0
		}
		kept = append(kept, e)
	}
	return kept
}

// declsNamed are the declarations a name, folded, finds.
func (rs *repoSearch) declsNamed(name string) []defEntry {
	i, _ := slices.BinarySearchFunc(rs.defs, name, func(e defEntry, n string) int { return strings.Compare(e.name, n) })
	j := i
	for j < len(rs.defs) && rs.defs[j].name == name {
		j++
	}
	return rs.defs[i:j]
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
		var ok bool
		if data, ok = cutAtRune(data); !ok {
			return nil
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

// held is about how many bytes the search keeps for a file: its text, where its lines start, its declarations with
// their names, folded, in the table of names and the declarations search's, and the commands that scope its names.
// corpusBuilder.add adds what its tokens cost.
func (d *sdoc) held() int64 {
	n := int64(len(d.text)) + 4*int64(len(d.starts)) + 48 + int64(len(d.path))
	named := d.lang == "lean" || d.lang == "python"
	for _, dc := range d.decls {
		n += 80 + 2*int64(len(dc.full)) + 32*int64(1+strings.Count(dc.full, "."))
		if named && dc.name != "" {
			n += 64 + int64(len(dc.full))
		}
	}
	for i := range d.scopes {
		n += d.scopes[i].held()
		if d.scopes[i].kind == scopeNamespace {
			n += 64 + 2*int64(len(d.scopes[i].name))
		}
	}
	return n
}

// readRepo reads a mirror's tree at sha, a commit already checked, into a repoSearch that holds at most budget bytes
// (as held counts them) and MaxSearchFiles files. A round reads the files that fit in what is left, by their size, and
// a file that turns out binary gives its room back to the next round; the rest are counted as skipped.
func (c *codeReader) readRepo(ctx context.Context, mirror, name, sha string, prev *repoSearch, budget int64) (*repoSearch, error) {
	rs := &repoSearch{name: name, head: sha, blobs: map[string]*sdoc{}}
	if sha == "" {
		rs.c = buildCorpus(nil)
		rs.buildIntel()
		return rs, nil
	}
	raw, _, err := c.git(ctx, mirror, 16<<20, "ls-tree", "-r", "-l", "-z", sha)
	if err != nil {
		return nil, err
	}
	entries := lsTree(raw)
	read := map[string]*sdoc{} // what this build read, nil for a binary file
	known := func(blob string) (*sdoc, bool) {
		if d, ok := rs.blobs[blob]; ok {
			return d, true
		}
		if d, ok := read[blob]; ok {
			return d, true
		}
		if prev != nil {
			d, ok := prev.blobs[blob]
			return d, ok
		}
		return nil, false
	}
	decided := make([]bool, len(entries))
	refused := map[string]bool{} // blobs this build read that didn't fit
	var cb corpusBuilder
	// take decides an entry a round planned: searched, binary, not in the mirror, or left out for the budget, which a
	// file's text and line table are checked against before its declarations are read.
	take := func(i int) {
		e := entries[i]
		decided[i] = true
		b, ok := known(e.blob)
		switch {
		case refused[e.blob]:
			rs.skipped++
			return
		case !ok:
			return
		case b == nil:
			rs.blobs[e.blob] = nil // binary
			return
		}
		fits := len(cb.docs) < MaxSearchFiles && cb.used+int64(len(b.text))+4*int64(len(b.starts)) <= budget
		if fits {
			if lang := langOf(e.path); b.lang != lang {
				// The same blob under another name is read as that name's language.
				b = &sdoc{text: b.text, starts: b.starts, lang: lang}
				b.decls, b.scopes = outline(lang, b.text, b.starts)
			}
			d := *b
			d.repo, d.path, d.fpath = name, e.path, foldString(e.path)
			fits = cb.add(&d, budget)
		}
		switch _, held := rs.blobs[e.blob]; {
		case fits && !held:
			rs.blobs[e.blob] = b
		case !fits:
			rs.skipped++
			if _, ok := read[e.blob]; ok && !held {
				delete(read, e.blob)
				refused[e.blob] = true
			}
		}
	}
	for round := 0; round < 4; round++ {
		var plan, firstAt []int
		var need []string
		pos := map[string]int{}
		room, slots := budget-cb.used, MaxSearchFiles-len(cb.docs)
		for i, e := range entries {
			if decided[i] {
				continue
			}
			d, ok := known(e.blob)
			switch {
			case e.size > maxSearchFile:
				decided[i] = true
				rs.skipped++
				continue
			case ok && d == nil:
				decided[i] = true
				rs.blobs[e.blob] = nil // binary
				continue
			}
			est := min(e.size, MaxBlob)
			if ok {
				est = d.held()
			}
			if est > room || slots == 0 {
				continue
			}
			room, slots = room-est, slots-1
			plan = append(plan, i)
			if _, asked := pos[e.blob]; !ok && !asked {
				pos[e.blob] = len(need)
				need = append(need, e.blob)
				firstAt = append(firstAt, len(plan)-1)
			}
		}
		if len(plan) == 0 {
			break
		}
		// Each file is decided as soon as it is read, so one that doesn't fit is let go at once.
		next := 0
		settle := func(upto int) {
			for ; next < upto && ctx.Err() == nil; next++ {
				take(plan[next])
			}
		}
		err := c.catBlobs(ctx, mirror, need, MaxBlob, func(oid string, data []byte, cut bool) {
			read[oid] = textDoc(data, cut)
			if j := pos[oid] + 1; j < len(need) {
				settle(firstAt[j])
			}
		})
		if err != nil {
			return nil, err
		}
		settle(len(plan))
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	for i := range entries {
		if !decided[i] {
			rs.skipped++
		}
	}
	rs.files, rs.held = len(cb.docs), cb.used
	rs.c = cb.build()
	rs.defs = defsOf(rs.c.docs)
	rs.buildIntel()
	return rs, nil
}

// swarmSearch is one swarm's search index: its code by repository, and its tasks and talk.
type swarmSearch struct {
	mu       sync.Mutex
	repos    map[string]*repoSearch
	building map[string]chan struct{}
	failed   map[string]time.Time
	// readMu is held while one of the swarm's repositories is read, so each read's budget is what the others hold.
	readMu sync.Mutex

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
	reads  chan struct{}
	intel  intelCache
	// flightMu guards flights, the files whose names are being read for the code views, by their key in intel.
	flightMu sync.Mutex
	flights  map[string]*intelFlight
}

// MaxSearches is how many searches the index runs at once; more wait. MaxSearchReads is how many repositories it
// reads into its search at once, across swarms.
const (
	MaxSearches    = 8
	MaxSearchReads = 2
)

func (x *Index) searcher() *searcher {
	x.searchOnce.Do(func() {
		x.searchR = &searcher{swarms: map[string]*swarmSearch{}, sem: make(chan struct{}, MaxSearches),
			reads: make(chan struct{}, MaxSearchReads), flights: map[string]*intelFlight{}}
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
		go func(prev *repoSearch) {
			rs, err := x.readSearched(ss, id, name, prev)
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
		}(cur)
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

// readSearched reads a repository into a swarm's search, one of the swarm's repositories at a time and a few across
// swarms, with what the swarm's other repositories leave of MaxSearchBytes. A file that breaks the reading fails this
// read alone, which is tried again after searchRetry, rather than the index.
func (x *Index) readSearched(ss *swarmSearch, id, name string, prev *repoSearch) (rs *repoSearch, err error) {
	ss.readMu.Lock()
	defer ss.readMu.Unlock()
	s := x.searcher()
	s.reads <- struct{}{}
	defer func() { <-s.reads }()
	defer func() {
		if p := recover(); p != nil {
			rs, err = nil, fmt.Errorf("reading it broke: %v\n%s", p, debug.Stack())
		}
	}()
	ss.mu.Lock()
	var others int64
	for n, o := range ss.repos {
		if n != name {
			others += o.held
		}
	}
	ss.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return x.buildRepo(ctx, id, name, prev, max(MaxSearchBytes-others, 0))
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

// refreshSearch starts reading each followed swarm's repositories whose heads moved into its search index, without
// waiting for them, and drops the indexes of swarms the index no longer follows.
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
		x.codeIndex(ctx, w.id, w.repo, 0)
	}
}
