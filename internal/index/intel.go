package index

import (
	"cmp"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Bounds on the code views: a file's outline, the names its code uses and where each is declared, and a
// declaration's uses across its repository, read from what the search holds of each repository at its reviewed head.
const (
	// MaxSymbolUses is how many names of one file an answer resolves.
	MaxSymbolUses = 20000
	// MaxReferences is how many uses of one declaration an answer counts; MaxReferencesLimit is the most one page
	// holds, and DefaultReferencesLimit a page when limit is left out.
	MaxReferences          = 2000
	MaxReferencesLimit     = 500
	DefaultReferencesLimit = 100
	// maxRefScan is how many bytes of files one references answer reads.
	maxRefScan = 32 << 20
	// maxIntelName is the longest name the code views take.
	maxIntelName = 200
	// intelCacheBytes bounds what the code views keep of the files they read and the references they found.
	intelCacheBytes = 32 << 20
	// maxTargets is how many declarations one name can mean that an answer lists.
	maxTargets = 20
	// maxIntelWork bounds the work the code views spend reading what one file's names mean, counted about in the
	// bytes they build and keep and the steps their loops take: past it, the file's answer holds the names read so
	// far and says it is truncated, the same answer each time.
	maxIntelWork = 1 << 26
)

// errIntelWork says a file's names took more work to read than maxIntelWork.
var errIntelWork = errors.New("index: the file's names take more work to read than the index gives one file")

// meter counts the work the code views spend on one file, and stops it past maxIntelWork or once the answer is no
// longer wanted.
type meter struct {
	ctx  context.Context
	left int
	poll int // work until ctx is looked at again
	err  error
}

func newMeter(ctx context.Context) *meter { return &meter{ctx: ctx, left: maxIntelWork} }

// spend takes n of the work left and reports whether the work may go on.
func (m *meter) spend(n int) bool {
	if m.err != nil {
		return false
	}
	m.left -= n
	if m.poll -= n; m.poll < 0 {
		m.poll = 1 << 14
		if err := m.ctx.Err(); err != nil {
			m.err = err
			return false
		}
	}
	if m.left < 0 {
		m.err = errIntelWork
		return false
	}
	return true
}

// out reports whether the work stopped.
func (m *meter) out() bool { return m.err != nil }

// Symbols is one file's outline and the names its code uses that the index resolves, for an editor's links and
// hover cards.
type Symbols struct {
	Repo      string       `json:"repo"`
	Path      string       `json:"path"`
	Ref       string       `json:"ref"`
	Building  bool         `json:"building,omitempty"`
	Lang      string       `json:"lang"`
	Lines     int          `json:"lines"`
	Symbols   []Symbol     `json:"symbols"`
	Elsewhere []Symbol     `json:"elsewhere"`
	Resolved  []Resolution `json:"resolved"`
	Uses      [][]int      `json:"uses"`
	Truncated bool         `json:"truncated,omitempty"`
}

// Symbol is a declaration, a namespace or a module: what it is, its names, where it is and what it says.
type Symbol struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Full      string `json:"full"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Head      int    `json:"head"`
	End       int    `json:"end"`
	Col       int    `json:"col,omitempty"`
	Depth     int    `json:"depth,omitempty"`
	Signature string `json:"signature,omitempty"`
	Doc       string `json:"doc,omitempty"`
	Private   bool   `json:"private,omitempty"`
	Files     int    `json:"files,omitempty"`
}

// Resolution is what a name written in a file means: the symbols of the file and elsewhere it names.
type Resolution struct {
	Name      string `json:"name"`
	How       string `json:"how"`
	Sure      bool   `json:"sure"`
	Symbols   []int  `json:"symbols,omitempty"`
	Elsewhere []int  `json:"elsewhere,omitempty"`
}

// Definition is where a name is declared, as written at a place or by its full name.
type Definition struct {
	Repo     string   `json:"repo"`
	Name     string   `json:"name"`
	Path     string   `json:"path,omitempty"`
	Line     int      `json:"line,omitempty"`
	Ref      string   `json:"ref"`
	Building bool     `json:"building,omitempty"`
	How      string   `json:"how,omitempty"`
	Sure     bool     `json:"sure"`
	Targets  []Symbol `json:"targets"`
}

// References is one page of a declaration's uses across its repository.
type References struct {
	Repo         string   `json:"repo"`
	Name         string   `json:"name"`
	Ref          string   `json:"ref"`
	Building     bool     `json:"building,omitempty"`
	Declarations []Symbol `json:"declarations"`
	Total        int      `json:"total"`
	Maybe        int      `json:"maybe"`
	Files        int      `json:"files"`
	MaybeFiles   int      `json:"maybe_files"`
	Hits         []RefHit `json:"hits"`
	Cursor       string   `json:"cursor,omitempty"`
	Truncated    bool     `json:"truncated,omitempty"`
}

// RefHit is one use of a declaration: its file and place, its line's text, and whether the index is sure it is it.
type RefHit struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
	Len  int    `json:"len"`
	Text string `json:"text"`
	Sure bool   `json:"sure"`
	In   string `json:"in,omitempty"`
}

// symRef is something a name can mean: a declaration of a file, a namespace command, a namespace a dotted command
// opens on its way (an entry of the repository's prefixes), or a file read as a module.
type symRef struct {
	doc  int32
	kind byte // 'd', 'n', 'p' or 'm'
	i    int32
}

// nsPrefix is a namespace that a dotted namespace command opens as it opens its own, as namespace A.B opens A: the
// command, and the namespace's full name and name as the command writes it.
type nsPrefix struct {
	scope      int32
	full, name string
}

// resolved is what a name means where it is written, as far as the index can tell.
type resolved struct {
	name    string // the part linked, as written
	targets []symRef
	sure    bool
	how     string // scope, import, field, namespace, module, or local
}

// link is a part of a name and what it means.
type link struct {
	at, end, line int
	res           *resolved
}

// fileIntel is a file's names that resolve, in order.
type fileIntel struct {
	links     []link
	truncated bool
}

func (fi *fileIntel) size() int64 { return 64 + 48*int64(len(fi.links)) }

// intelCache keeps the files the code views read and the references they found, least recently used out first.
type intelCache struct {
	mu    sync.Mutex
	items map[string]*list.Element
	order list.List
	size  int64
}

type intelEntry struct {
	key  string
	val  any
	size int64
}

func (c *intelCache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[key]; ok {
		c.order.MoveToFront(e)
		return e.Value.(*intelEntry).val, true
	}
	return nil, false
}

func (c *intelCache) put(key string, val any, size int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[string]*list.Element{}
	}
	if e, ok := c.items[key]; ok {
		c.size -= e.Value.(*intelEntry).size
		c.order.Remove(e)
	}
	c.items[key] = c.order.PushFront(&intelEntry{key, val, size})
	c.size += size
	for c.size > intelCacheBytes && c.order.Len() > 1 {
		last := c.order.Back()
		ent := last.Value.(*intelEntry)
		c.order.Remove(last)
		delete(c.items, ent.key)
		c.size -= ent.size
	}
}

// buildIntel makes the tables the code views find files and namespaces in, as the search's read of a repository
// ends: each file by its path, and each Lean namespace by its full name with the commands that open it, those that
// open it on the way to another included; and the declarations search's names.
func (rs *repoSearch) buildIntel() {
	rs.byPath = make(map[string]int32, len(rs.c.docs))
	rs.spaces = map[string][]symRef{}
	rs.prefixes = nil
	for i, d := range rs.c.docs {
		rs.byPath[d.path] = int32(i)
		if d.lang != "lean" {
			continue
		}
		for k, s := range d.scopes {
			if s.kind != scopeNamespace {
				continue
			}
			rs.spaces[s.name] = append(rs.spaces[s.name], symRef{int32(i), 'n', int32(k)})
			// Each start of its name as written that ends before a dot, in its full name: both starts of its own.
			outer := len(s.name) - len(s.ns)
			for at := 0; at < len(s.ns); at++ {
				if s.ns[at] != '.' {
					continue
				}
				full, name := s.name[:outer+at], s.ns[:at]
				rs.spaces[full] = append(rs.spaces[full], symRef{int32(i), 'p', int32(len(rs.prefixes))})
				rs.prefixes = append(rs.prefixes, nsPrefix{int32(k), full, name})
			}
		}
	}
	rs.buildNames()
}

// spaceFiles is how many files open a namespace.
func (rs *repoSearch) spaceFiles(full string) int {
	n, last := 0, int32(-1)
	for _, r := range rs.spaces[full] {
		if r.doc != last {
			n, last = n+1, r.doc
		}
	}
	return n
}

// intelFile is one file as the code views read it: its tokens, and what each declaration binds, read once.
type intelFile struct {
	rs     *repoSearch
	di     int32
	d      *sdoc
	m      *meter
	toks   []tok
	inner  []int32                      // by line, from 1: the innermost declaration it is in, or -1
	parent []int32                      // by declaration: the one it is in, or -1
	kids   map[int32]map[string][]int32 // by declaration: those right inside it, by name
	leanL  map[int32]map[string]local
	pyL    map[int32]map[string]bool
	memo   map[string]*resolved
	ctxs   map[[2]int]leanCtx
	cuts   []int              // the lines where a scope starts or stops holding, from which names read anew
	opens  []int32            // the file's opens, as its scopes number them
	vars   map[string][]int32 // the variables that bind each name, likewise
}

func (rs *repoSearch) file(di int32, m *meter) *intelFile {
	d := rs.c.docs[di]
	f := &intelFile{rs: rs, di: di, d: d, m: m, toks: codeTokens(d.lang, d.text), leanL: map[int32]map[string]local{},
		pyL: map[int32]map[string]bool{}, memo: map[string]*resolved{}}
	n := d.lineCount()
	f.inner = make([]int32, n+2)
	for i := range f.inner {
		f.inner[i] = -1
	}
	f.parent = make([]int32, len(d.decls))
	for k, dc := range d.decls {
		f.parent[k] = -1
		if dc.line <= n {
			f.parent[k] = f.inner[dc.line]
			if p := f.parent[k]; p >= 0 && d.decls[p].end < dc.line {
				f.parent[k] = -1
			}
		}
		for l := dc.line; l <= min(dc.end, n); l++ {
			f.inner[l] = int32(k)
		}
		if p := f.parent[k]; p >= 0 {
			if f.kids == nil {
				f.kids = map[int32]map[string][]int32{}
			}
			if f.kids[p] == nil {
				f.kids[p] = map[string][]int32{}
			}
			f.kids[p][dc.name] = append(f.kids[p][dc.name], int32(k))
		}
	}
	return f
}

// declAt is the innermost declaration a line of the file is in, or -1.
func (f *intelFile) declAt(line int) int32 {
	if line < 1 || line >= len(f.inner) {
		return -1
	}
	return f.inner[line]
}

// stretch is which stretch of the file a line is in, between the lines where a scope starts or stops holding: every
// line of one reads names outside a declaration alike.
func (f *intelFile) stretch(line int) int {
	if f.cuts == nil {
		f.cuts = make([]int, 0, 2*len(f.d.scopes))
		for i := range f.d.scopes {
			f.cuts = append(f.cuts, f.d.scopes[i].line+1, f.d.scopes[i].end+1)
		}
		slices.Sort(f.cuts)
		f.cuts = slices.Compact(f.cuts)
		f.m.spend(4 * len(f.cuts))
	}
	n, _ := slices.BinarySearch(f.cuts, line+1)
	return n
}

// scopesOn are the scopes written on a line, which the file's scopes hold in the order of their lines.
func (f *intelFile) scopesOn(line int) []scope {
	s := f.d.scopes
	i := sort.Search(len(s), func(i int) bool { return s[i].line >= line })
	j := i
	for j < len(s) && s[j].line == line {
		j++
	}
	return s[i:j]
}

// holds reports whether a scope holds at a line: written above it, and not ended before it.
func holds(s *scope, line int) bool { return s.line < line && line <= s.end }

// region is a declaration's tokens, from its header's line to its end.
func (f *intelFile) region(k int32) []tok {
	dc := f.d.decls[k]
	_, from := f.d.line(dc.head)
	to := len(f.d.text)
	if dc.end < f.d.lineCount() {
		_, to = f.d.line(dc.end + 1)
	}
	i := sort.Search(len(f.toks), func(i int) bool { return f.toks[i].at >= from })
	j := sort.Search(len(f.toks), func(i int) bool { return f.toks[i].at >= to })
	return f.toks[i:j]
}

func (f *intelFile) leanLocals(k int32) map[string]local {
	if l, ok := f.leanL[k]; ok {
		return l
	}
	dc := f.d.decls[k]
	nameEnd := 0
	if dc.nameAt >= 0 {
		nameEnd = dc.nameAt + len(dc.name)
	} else {
		_, nameEnd = f.d.line(dc.head)
	}
	l := leanLocals(f.m, f.d.text, f.region(k), nameEnd)
	f.leanL[k] = l
	return l
}

func (f *intelFile) pyLocals(k int32) map[string]bool {
	if l, ok := f.pyL[k]; ok {
		return l
	}
	l := pyLocals(f.m, f.d.text, f.region(k))
	f.pyL[k] = l
	return l
}

// declsFull are the declarations of a language with a full name, as written, that a file may name: a private one
// only in its own file, and a protected one only by more than its last part.
func (f *intelFile) declsFull(full string, atomic bool) []symRef {
	var out []symRef
	es := f.rs.declsNamed(foldString(full))
	if !f.m.spend(32 + 2*len(full) + 4*len(es)) {
		return nil
	}
	for _, e := range es {
		d := f.rs.c.docs[e.ref.doc]
		dc := &d.decls[e.ref.decl]
		if d.lang != f.d.lang || dc.full != full || (dc.mods&modPrivate != 0 && int32(e.ref.doc) != f.di) ||
			(dc.mods&modProtected != 0 && atomic) {
			continue
		}
		out = append(out, symRef{int32(e.ref.doc), 'd', int32(e.ref.decl)})
	}
	return out
}

// lastPart is a name's last part: card_le_h of Erdos30.card_le_h.
func lastPart(name string) string {
	parts := nameParts(name)
	return parts[len(parts)-1].text
}

// namePart is one part of a dotted name and where it is, from the name's start.
type namePart struct {
	text    string
	at, end int
}

// nameParts splits a dotted name at its dots, but those inside a Lean «quoted» part.
func nameParts(name string) []namePart {
	var out []namePart
	from := 0
	for i := 0; i < len(name); i++ {
		switch {
		case strings.HasPrefix(name[i:], "«"):
			if e := strings.Index(name[i:], "»"); e >= 0 {
				i += e + len("»") - 1
			}
		case name[i] == '.':
			out = append(out, namePart{name[from:i], from, i})
			from = i + 1
		}
	}
	return append(out, namePart{name[from:], from, len(name)})
}

func joinParts(ps []namePart) string {
	var b strings.Builder
	for i, p := range ps {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(p.text)
	}
	return b.String()
}

// leanCtx is what a place in a Lean file reads names in: the namespace's parts (with a declaration's own prefix, as
// Lean reads theorem Foo.bar's body in Foo), and a line of the stretch it is in, where the same opens and variables
// hold.
type leanCtx struct {
	ns   []string
	line int
}

// leanCtx is the context of a line, read once for each declaration and for each stretch outside them, whatever its
// length: a declaration's is its header's stretch's with its own prefix.
func (f *intelFile) leanCtx(line int, k int32) leanCtx {
	if k >= 0 {
		line = f.d.decls[k].head
	}
	key := [2]int{int(k), -1}
	if k < 0 {
		key[1] = f.stretch(line)
	}
	if c, ok := f.ctxs[key]; ok {
		return c
	}
	var c leanCtx
	if k < 0 {
		c = f.readCtx(line)
	} else {
		c = f.leanCtx(line, -1)
		if dc := f.d.decls[k]; dc.name != "" && !strings.HasPrefix(dc.name, "_root_.") {
			if parts := nameParts(dc.name); len(parts) > 1 {
				c.ns = slices.Clip(c.ns)
				for _, p := range parts[:len(parts)-1] {
					c.ns = append(c.ns, p.text)
				}
			}
		}
	}
	if f.ctxs == nil {
		f.ctxs = map[[2]int]leanCtx{}
	}
	f.ctxs[key] = c
	return c
}

// readCtx reads the namespace a line outside any declaration is in: the innermost holding there, the last written.
func (f *intelFile) readCtx(line int) leanCtx {
	c := leanCtx{line: line}
	s := f.d.scopes
	for i := sort.Search(len(s), func(i int) bool { return s[i].line >= line }) - 1; i >= 0; i-- {
		if !f.m.spend(1) {
			break
		}
		if s[i].kind == scopeNamespace && holds(&s[i], line) {
			c.ns = strings.Split(s[i].name, ".")
			break
		}
	}
	return c
}

// isVar reports whether a variable holding where a context is binds a name.
func (f *intelFile) isVar(c leanCtx, name string) bool {
	if f.vars == nil {
		f.vars = map[string][]int32{}
		for i := range f.d.scopes {
			if s := &f.d.scopes[i]; s.kind == scopeVariable {
				f.m.spend(len(s.names))
				for _, n := range s.names {
					f.vars[n] = append(f.vars[n], int32(i))
				}
			}
		}
	}
	vs := f.vars[name]
	f.m.spend(len(vs))
	for _, i := range vs {
		if holds(&f.d.scopes[i], c.line) {
			return true
		}
	}
	return false
}

// opensAt are the opens a context reads names through, in the order they are written.
func (f *intelFile) opensAt(c leanCtx) []*scope {
	if f.opens == nil {
		f.opens = []int32{}
		for i := range f.d.scopes {
			if f.d.scopes[i].kind == scopeOpen {
				f.opens = append(f.opens, int32(i))
			}
		}
	}
	var out []*scope
	for _, i := range f.opens {
		o := &f.d.scopes[i]
		if o.line >= c.line || !f.m.spend(1) {
			break
		}
		if holds(o, c.line) {
			out = append(out, o)
		}
	}
	return out
}

// openSpaces are the namespaces an open may name: the name as written read from each namespace around it, the
// innermost first, then from the root.
func (f *intelFile) openSpaces(o *scope) []string {
	var out []string
	if o.ns != "" {
		parts := strings.Split(o.ns, ".")
		f.m.spend(len(parts) * (len(o.ns) + len(o.name)))
		for i := len(parts); i >= 1; i-- {
			out = append(out, strings.Join(parts[:i], ".")+"."+o.name)
		}
	}
	return append(out, strings.TrimPrefix(o.name, "_root_."))
}

// lookupLean finds what a name means in Lean's order: the namespaces around it, innermost first, every one that
// declares it; failing those, the root and the namespaces opened.
func (f *intelFile) lookupLean(id string, c leanCtx, root bool) []symRef {
	atomic := !strings.Contains(id, ".")
	var found []symRef
	if !root {
		for i := len(c.ns); i >= 1; i-- {
			found = append(found, f.declsFull(strings.Join(c.ns[:i], ".")+"."+id, atomic)...)
		}
		if len(found) > 0 {
			return dedupe(found)
		}
	}
	found = append(found, f.declsFull(id, atomic)...)
	if !root {
		first := nameParts(id)[0].text
		for _, o := range f.opensAt(c) {
			if !f.m.spend(len(o.names)) {
				break
			}
			switch o.mode {
			case 'o':
				if !slices.Contains(o.names, id) {
					continue
				}
			case 'h':
				if slices.Contains(o.names, first) {
					continue
				}
			case 'r':
				for p := 0; p+1 < len(o.names); p += 2 {
					if o.names[p+1] == id {
						for _, sp := range f.openSpaces(o) {
							found = append(found, f.declsFull(sp+"."+o.names[p], false)...)
						}
					}
				}
				continue
			}
			for _, sp := range f.openSpaces(o) {
				found = append(found, f.declsFull(sp+"."+id, atomic)...)
			}
		}
	}
	f.m.spend(len(found))
	return dedupe(found)
}

func dedupe(l []symRef) []symRef {
	seen := map[symRef]bool{}
	out := l[:0]
	for _, r := range l {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	if len(out) > maxTargets {
		out = out[:maxTargets]
	}
	return out
}

// fieldGuess are the declarations a field written after a value whose type the index can't read may be: every one
// of the language whose last part is the field's and that a namespace holds, or in Python a class.
func (f *intelFile) fieldGuess(field string) []symRef {
	var out []symRef
	es := f.rs.declsNamed(foldString(field))
	if !f.m.spend(32 + 2*len(field) + 4*len(es)) {
		return nil
	}
	for _, e := range es {
		d := f.rs.c.docs[e.ref.doc]
		dc := &d.decls[e.ref.decl]
		if d.lang != f.d.lang || !strings.HasSuffix(dc.full, "."+field) || (dc.mods&modPrivate != 0 && int32(e.ref.doc) != f.di) ||
			(d.lang == "python" && !pyInClass(d, e.ref.decl)) {
			continue
		}
		out = append(out, symRef{int32(e.ref.doc), 'd', int32(e.ref.decl)})
	}
	return dedupe(out)
}

// pyInClass reports whether a Python declaration is right inside a class, the one place a value's attribute is
// declared: a function nested in another is no attribute of anything.
func pyInClass(d *sdoc, k int) bool {
	full := d.decls[k].full
	owner := full[:max(strings.LastIndexByte(full, '.'), 0)]
	for j := k - 1; j >= 0; j-- {
		if d.decls[j].full == owner {
			return d.decls[j].kind == "class"
		}
	}
	return false
}

func (f *intelFile) remember(key string, compute func() *resolved) *resolved {
	if r, ok := f.memo[key]; ok {
		return r
	}
	r := compute()
	f.memo[key] = r
	if f.m.spend(64 + len(key)); r != nil {
		f.m.spend(48 + 16*len(r.targets))
	}
	return r
}

func (f *intelFile) full(r symRef) string {
	d := f.rs.c.docs[r.doc]
	switch r.kind {
	case 'd':
		return d.decls[r.i].full
	case 'n':
		return d.scopes[r.i].name
	case 'p':
		return f.rs.prefixes[r.i].full
	}
	return moduleName(d)
}

// moduleName is a file's name as a module: ErdosSwarm.Erdos30 for ErdosSwarm/Erdos30.lean, a.b for a/b.py.
func moduleName(d *sdoc) string {
	p := strings.TrimSuffix(strings.TrimSuffix(d.path, path.Ext(d.path)), "/__init__")
	return strings.ReplaceAll(p, "/", ".")
}

// links are what the parts of the name token i writes mean, a part at a time; a name its declaration binds there is
// a local one, which links nowhere.
func (f *intelFile) links(i int) []link {
	t := f.toks[i]
	if t.kind != tokName || t.dot || t.attr {
		return nil
	}
	switch f.d.lang {
	case "lean":
		return f.leanLinks(i)
	case "python":
		return f.pyLinks(i)
	}
	return nil
}

func (f *intelFile) mk(t tok, p namePart, res *resolved) link {
	if res != nil && res.name == "" {
		cp := *res
		cp.name = p.text
		res = &cp
	}
	return link{at: t.at + p.at, end: t.at + p.end, line: t.line, res: res}
}

func (f *intelFile) leanLinks(i int) []link {
	t := f.toks[i]
	text := tokText(f.d.text, t)
	if len(text) > maxIntelName {
		return nil // longer than any name the code views take
	}
	parts := nameParts(text)
	if len(parts) == 1 && leanReserved[text] {
		return nil
	}
	k := f.declAt(t.line)
	if k >= 0 && f.d.decls[k].nameAt >= 0 && t.at <= f.d.decls[k].nameAt && f.d.decls[k].nameAt < t.end {
		return nil // where it is declared
	}
	// A command's own words: an import names a file, an open a namespace; a namespace, section, end or variable
	// line names nothing of its own to link.
	if l, _ := f.d.line(t.line); leanCommandLine.MatchString(l) {
		return nil
	}
	on := f.scopesOn(t.line)
	for si := range on {
		s := &on[si]
		switch s.kind {
		case scopeImport:
			if t.at != s.at {
				continue
			}
			if di, ok := f.moduleDoc(text); ok {
				return []link{{at: t.at, end: t.end, line: t.line, res: &resolved{name: text, targets: []symRef{{di, 'm', 0}}, sure: true, how: "module"}}}
			}
			return nil
		case scopeOpen:
			if text != s.name {
				continue
			}
			var found []symRef
			for _, sp := range f.openSpaces(s) {
				found = append(found, f.rs.spaces[sp]...)
				if len(found) > 0 {
					break
				}
			}
			if len(found) == 0 || !f.m.spend(len(found)) {
				return nil
			}
			return []link{{at: t.at, end: t.end, line: t.line, res: &resolved{name: text, targets: f.rankSpaces(dedupe(found)), sure: true, how: "namespace"}}}
		}
	}
	if l, _ := f.d.line(t.line); strings.HasPrefix(l, "import ") {
		return nil
	}
	if j := i + 1; j < len(f.toks) && f.toks[j].kind == tokSymbol && tokText(f.d.text, f.toks[j]) == ":=" && i > 0 {
		// A field of a structure instance or a named argument, (f := g) and { toFun := g }: no name of the file's.
		prev := f.toks[i-1]
		if pt := tokText(f.d.text, prev); prev.line != t.line || pt == "(" || pt == "{" || pt == "," {
			return nil
		}
	}
	first := parts[0].text
	if k >= 0 {
		if l, ok := f.leanLocals(k)[first]; ok && l.at <= t.at {
			return f.leanField(t, parts, 1, l.typ, k)
		}
	}
	c := f.leanCtx(t.line, k)
	if f.isVar(c, first) {
		return f.leanField(t, parts, 1, "", k)
	}
	root := first == "_root_"
	start := 0
	if root {
		start = 1
	}
	for upto := len(parts); upto > start; upto-- {
		id := joinParts(parts[start:upto])
		key := strconv.Itoa(int(k)) + "\x00" + strconv.Itoa(f.stretch(t.line)) + "\x00" + id
		if k >= 0 {
			key = strconv.Itoa(int(k)) + "\x00" + id
		}
		if root {
			key += "\x00root"
		}
		res := f.remember(key, func() *resolved {
			found := f.lookupLean(id, c, root)
			if len(found) == 0 {
				return nil
			}
			return &resolved{targets: f.rankDecls(found), sure: len(found) == 1, how: "scope"}
		})
		if res == nil {
			continue
		}
		out := []link{f.mk(t, parts[upto-1], res)}
		// The parts before it are the namespaces its full name holds them for.
		if res.sure && upto-1 > start {
			fparts := strings.Split(f.full(res.targets[0]), ".")
			off := len(fparts) - (upto - start)
			for p := start; p < upto-1 && off >= 0; p++ {
				space := strings.Join(fparts[:off+p-start+1], ".")
				if !f.m.spend(len(space) + len(f.rs.spaces[space])) {
					break
				}
				if sp := f.rs.spaces[space]; len(sp) > 0 {
					out = append(out, f.mk(t, parts[p], &resolved{targets: f.rankSpaces(dedupe(slices.Clone(sp))), sure: true, how: "namespace"}))
				} else if ds := f.declsFull(space, false); len(ds) > 0 {
					out = append(out, f.mk(t, parts[p], &resolved{targets: ds, sure: len(ds) == 1, how: "scope"}))
				}
			}
		}
		if upto < len(parts) {
			full := f.full(res.targets[0])
			out = append(out, f.leanField(t, parts, upto, full, k)...)
		}
		slices.SortFunc(out, func(a, b link) int { return a.at - b.at })
		return out
	}
	return nil
}

// leanField links the part from of a name written after a value: by the type its binder names where it names one
// the code declares or extends (hS.card_le with hS : IsSidon S finds IsSidon.card_le), else by its name alone, which
// the answer says it isn't sure of.
func (f *intelFile) leanField(t tok, parts []namePart, from int, typ string, k int32) []link {
	if from >= len(parts) {
		return nil
	}
	field := parts[from].text
	if typ != "" {
		res := f.remember("field\x00"+strconv.Itoa(int(k))+"\x00"+typ+"\x00"+field, func() *resolved {
			c := f.leanCtx(t.line, k)
			var found []symRef
			for _, r := range f.lookupLean(typ, c, false) {
				found = append(found, f.declsFull(f.full(r)+"."+field, false)...)
			}
			found = append(found, f.lookupLean(typ+"."+field, c, false)...)
			found = dedupe(found)
			if len(found) == 0 {
				return nil
			}
			return &resolved{targets: f.rankDecls(found), sure: len(found) == 1, how: "field"}
		})
		if res != nil {
			return []link{f.mk(t, parts[from], res)}
		}
	}
	res := f.remember("guess\x00"+field, func() *resolved {
		found := f.fieldGuess(field)
		if len(found) == 0 {
			return nil
		}
		return &resolved{targets: f.rankDecls(found), how: "field"}
	})
	if res == nil {
		return nil
	}
	return []link{f.mk(t, parts[from], res)}
}

// rankDecls puts the file's own declarations first, then the rest by path and line.
func (f *intelFile) rankDecls(l []symRef) []symRef {
	slices.SortStableFunc(l, func(a, b symRef) int {
		if (a.doc == f.di) != (b.doc == f.di) {
			if a.doc == f.di {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(f.rs.c.docs[a.doc].path, f.rs.c.docs[b.doc].path), cmp.Compare(a.i, b.i))
	})
	return l
}

// rankSpaces puts first the file a namespace is named for (ErdosSwarm/Erdos30.lean for ErdosSwarm.Erdos30), then
// this file, then the rest by path, a file's own commands for the namespace before those opening it on the way.
func (f *intelFile) rankSpaces(l []symRef) []symRef {
	named := func(r symRef) bool { return moduleName(f.rs.c.docs[r.doc]) == f.full(r) }
	slices.SortStableFunc(l, func(a, b symRef) int {
		if named(a) != named(b) {
			if named(a) {
				return -1
			}
			return 1
		}
		if (a.doc == f.di) != (b.doc == f.di) {
			if a.doc == f.di {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(f.rs.c.docs[a.doc].path, f.rs.c.docs[b.doc].path), cmp.Compare(a.kind, b.kind), cmp.Compare(a.i, b.i))
	})
	return l
}

// moduleDoc is the Lean file a module name names: A.B is A/B.lean, at the root or under one folder.
func (f *intelFile) moduleDoc(mod string) (int32, bool) {
	var parts []string
	for _, p := range nameParts(mod) {
		parts = append(parts, strings.TrimSuffix(strings.TrimPrefix(p.text, "«"), "»"))
	}
	rel := strings.Join(parts, "/") + ".lean"
	if di, ok := f.rs.byPath[rel]; ok {
		return di, true
	}
	var found []int32
	f.m.spend(len(f.rs.c.docs))
	for i, d := range f.rs.c.docs {
		if strings.HasSuffix(d.path, "/"+rel) && strings.Count(d.path, "/") == strings.Count(rel, "/")+1 {
			found = append(found, int32(i))
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	return 0, false
}

// pyModules are the Python files a module names, as an import from the file reads it: a relative one from its
// package; another from its own folder first, as a script's sibling, then the repository's root, then the one file
// anywhere whose path ends so.
func (f *intelFile) pyModules(mod string) []int32 {
	level := len(mod) - len(strings.TrimLeft(mod, "."))
	rel := strings.ReplaceAll(strings.TrimLeft(mod, "."), ".", "/")
	dir := path.Dir(f.d.path)
	try := func(base string) []int32 {
		var out []int32
		for _, p := range []string{rel + ".py", rel + "/__init__.py"} {
			if rel == "" {
				p = "__init__.py"
			}
			full := path.Join(base, p)
			if di, ok := f.rs.byPath[full]; ok && f.rs.c.docs[di].lang == "python" {
				out = append(out, di)
			}
		}
		return out
	}
	if level > 0 {
		for range level - 1 {
			dir = path.Dir(dir)
		}
		return try(dir)
	}
	if out := try(dir); len(out) > 0 {
		return out
	}
	if out := try("."); len(out) > 0 {
		return out
	}
	var found []int32
	f.m.spend(len(f.rs.c.docs))
	for i, d := range f.rs.c.docs {
		if d.lang == "python" && (strings.HasSuffix(d.path, "/"+rel+".py") || strings.HasSuffix(d.path, "/"+rel+"/__init__.py")) {
			found = append(found, int32(i))
		}
	}
	if len(found) > 3 {
		return nil
	}
	return found
}

// pyTop are the declarations of a Python file at its top named so, following an import that file makes of the name,
// a few deep.
func (f *intelFile) pyTop(di int32, name string, depth int) []symRef {
	rs := f.rs
	d := rs.c.docs[di]
	var out []symRef
	if !f.m.spend(len(d.decls) + len(d.scopes)) {
		return nil
	}
	for k, dc := range d.decls {
		if dc.full == name {
			out = append(out, symRef{di, 'd', int32(k)})
		}
	}
	if len(out) > 0 || depth >= 3 {
		return out
	}
	from := &intelFile{rs: rs, di: di, d: d, m: f.m}
	for i := range d.scopes {
		s := &d.scopes[i]
		if s.kind != scopeImport || s.names[1] != name || s.end != d.lineCount() {
			continue
		}
		for _, m := range from.pyModules(s.name) {
			if s.names[0] == "" {
				out = append(out, symRef{m, 'm', 0})
			} else {
				out = append(out, f.pyTop(m, s.names[0], depth+1)...)
			}
		}
	}
	return out
}

// pyMember is a class's member named so: declared in it, or in a class of the repository it derives from, a few deep.
func (f *intelFile) pyMember(r symRef, name string, depth int) []symRef {
	d := f.rs.c.docs[r.doc]
	dc := d.decls[r.i]
	var out []symRef
	if !f.m.spend(len(d.decls) * (1 + len(dc.full) + len(name)) / 8) {
		return nil
	}
	for k, x := range d.decls {
		if x.full == dc.full+"."+name {
			out = append(out, symRef{r.doc, 'd', int32(k)})
		}
	}
	if len(out) > 0 || depth >= 4 {
		return out
	}
	// Its bases, as its header names them, read in its own file.
	head, _ := d.line(dc.head)
	open := strings.IndexByte(head, '(')
	shut := strings.LastIndexByte(head, ')')
	if open < 0 || shut < open {
		return nil
	}
	bf := &intelFile{rs: f.rs, di: r.doc, d: d, m: f.m}
	for _, base := range strings.Split(head[open+1:shut], ",") {
		base = strings.TrimSpace(base)
		if base == "" || strings.ContainsAny(base, "=()[] ") {
			continue
		}
		for _, b := range bf.pyName(base, dc.line, -1) {
			if b.kind == 'd' && f.rs.c.docs[b.doc].decls[b.i].kind == "class" {
				out = append(out, bf.pyMember(b, name, depth+1)...)
			}
		}
	}
	return out
}

// pyName is what a dotted name means at a line of a Python file: a function or class declared in the functions it is
// in, one at the file's top, or what an import in force there brings in, then followed part by part into modules
// and classes.
func (f *intelFile) pyName(name string, line int, k int32) []symRef {
	parts := strings.Split(name, ".")
	cur, rest := f.pyFirst(parts, line, k)
	for _, p := range rest {
		if len(cur) != 1 {
			return nil
		}
		r := cur[0]
		switch {
		case r.kind == 'm':
			cur = f.pyTop(r.doc, p, 0)
			if len(cur) == 0 {
				for _, m := range f.pyModules(moduleName(f.rs.c.docs[r.doc]) + "." + p) {
					cur = append(cur, symRef{m, 'm', 0})
				}
			}
		case f.rs.c.docs[r.doc].decls[r.i].kind == "class":
			cur = f.pyMember(r, p, 0)
		default:
			return nil
		}
	}
	return dedupe(cur)
}

// pyScopes are the declarations whose names code on a line of declaration k reads, innermost first, as Python's
// scoping has them: the functions it is in, and the class whose body it is right in, but not a class around a
// function, whose names that function doesn't see, nor a class on its own header, whose bases its outside reads.
func (f *intelFile) pyScopes(k int32, line int) []int32 {
	var out []int32
	for kk := k; kk >= 0 && f.m.spend(1); kk = f.parent[kk] {
		dc := &f.d.decls[kk]
		if dc.kind == "def" || (kk == k && line != dc.head) {
			out = append(out, kk)
		}
	}
	return out
}

// pyFirst is what a name's first part means, or its first parts where an import names a module by them, and the
// parts left to follow from it.
func (f *intelFile) pyFirst(parts []string, line int, k int32) ([]symRef, []string) {
	first := parts[0]
	for _, kk := range f.pyScopes(k, line) {
		var cur []symRef
		for _, j := range f.kids[kk][first] {
			cur = append(cur, symRef{f.di, 'd', j})
		}
		if len(cur) > 0 {
			return cur, parts[1:]
		}
	}
	if cur := f.pyTop(f.di, first, 3); len(cur) > 0 {
		return cur, parts[1:]
	}
	n := f.d.lineCount()
	var cur []symRef
	rest := parts[1:]
	if !f.m.spend(len(f.d.scopes)) {
		return nil, nil
	}
	for i := range f.d.scopes {
		s := &f.d.scopes[i]
		inForce := line <= s.end && (s.line < line || (k >= 0 && s.end == n))
		if s.kind != scopeImport || !inForce {
			continue
		}
		switch {
		case s.names[0] == "*":
			for _, m := range f.pyModules(s.name) {
				cur = append(cur, f.pyTop(m, first, 0)...)
			}
		case s.names[1] != first:
		case s.names[0] == "" && s.names[1] == strings.Split(s.name, ".")[0]:
			// import a.b binds a, and a.b names the module a/b: the written parts read as far as the import's go.
			mod := strings.Split(s.name, ".")
			p := 1
			for p < len(parts) && p < len(mod) && parts[p] == mod[p] {
				p++
			}
			for _, m := range f.pyModules(strings.Join(parts[:p], ".")) {
				cur = append(cur, symRef{m, 'm', 0})
			}
			if len(cur) > 0 {
				rest = parts[p:]
			}
		case s.names[0] == "":
			for _, m := range f.pyModules(s.name) {
				cur = append(cur, symRef{m, 'm', 0})
			}
		default:
			for _, m := range f.pyModules(s.name) {
				cur = append(cur, f.pyTop(m, s.names[0], 0)...)
			}
			if len(cur) == 0 {
				sub := strings.TrimSuffix(s.name, ".") + "." + s.names[0]
				if strings.Trim(s.name, ".") == "" {
					sub = s.name + s.names[0]
				}
				for _, m := range f.pyModules(sub) {
					cur = append(cur, symRef{m, 'm', 0})
				}
			}
		}
	}
	return cur, rest
}

func (f *intelFile) pyLinks(i int) []link {
	t := f.toks[i]
	text := tokText(f.d.text, t)
	if pyKeywords[text] || len(text) > maxIntelName {
		return nil
	}
	if i > 0 {
		// The name a def or class gives, and an import's own words, which its line resolves.
		switch prev := tokText(f.d.text, f.toks[i-1]); {
		case prev == "def" || prev == "class":
			return nil
		case prev == ".":
			return nil
		}
		if j := i + 1; j < len(f.toks) && tokText(f.d.text, f.toks[j]) == "=" && f.toks[j].kind == tokSymbol {
			if pt := tokText(f.d.text, f.toks[i-1]); pt == "(" || pt == "," {
				return nil // a keyword argument
			}
		}
	}
	if f.lineStartsWith(t, "import") || f.lineStartsWith(t, "from") {
		return f.pyImportLinks(t)
	}
	parts := nameParts(text)
	k := f.declAt(t.line)
	// The innermost function it is in, and the class that holds that one.
	fn := int32(-1)
	for kk := k; kk >= 0 && f.m.spend(1); kk = f.parent[kk] {
		if f.d.decls[kk].kind == "def" {
			fn = kk
			break
		}
	}
	first := parts[0].text
	if (first == "self" || first == "cls") && fn >= 0 && len(parts) > 1 {
		if c := f.parent[fn]; c >= 0 && f.d.decls[c].kind == "class" {
			res := f.remember("self\x00"+strconv.Itoa(int(c))+"\x00"+parts[1].text, func() *resolved {
				found := f.pyMember(symRef{f.di, 'd', c}, parts[1].text, 0)
				if len(found) == 0 {
					return nil
				}
				return &resolved{targets: f.rankDecls(found), sure: len(found) == 1, how: "scope"}
			})
			if res != nil {
				return []link{f.mk(t, parts[1], res)}
			}
		}
		return nil
	}
	// The innermost scope that binds it decides: a function or class declared there resolves, a name a function
	// binds there is its own.
	for _, kk := range f.pyScopes(k, t.line) {
		if len(f.kids[kk][first]) > 0 {
			break
		}
		if f.d.decls[kk].kind == "def" && f.pyLocals(kk)[first] {
			return f.pyField(t, parts, 1)
		}
	}
	// The longest start of the name that means something; then each shorter start, what it names alone.
	resolve := func(upto int) *resolved {
		id := joinParts(parts[:upto])
		key := strconv.Itoa(int(k)) + "\x00" + id
		if k < 0 {
			key += "\x00" + strconv.Itoa(f.stretch(t.line))
		}
		return f.remember(key, func() *resolved {
			found := f.pyName(id, t.line, k)
			if len(found) == 0 {
				return nil
			}
			how := "scope"
			for _, r := range found {
				if r.doc != f.di {
					how = "import"
				}
			}
			return &resolved{targets: f.rankDecls(found), sure: len(found) == 1, how: how}
		})
	}
	for upto := len(parts); upto >= 1; upto-- {
		res := resolve(upto)
		if res == nil {
			continue
		}
		out := []link{f.mk(t, parts[upto-1], res)}
		out = append(out, f.pyField(t, parts, upto)...)
		for p := upto - 1; p >= 1; p-- {
			if r := resolve(p); r != nil {
				out = append(out, f.mk(t, parts[p-1], r))
			}
		}
		slices.SortFunc(out, func(a, b link) int { return a.at - b.at })
		return out
	}
	return nil
}

// pyField links a method or attribute written after a value whose type the index can't read, by its name alone.
func (f *intelFile) pyField(t tok, parts []namePart, from int) []link {
	if from >= len(parts) {
		return nil
	}
	field := parts[from].text
	res := f.remember("guess\x00"+field, func() *resolved {
		found := f.fieldGuess(field)
		if len(found) == 0 {
			return nil
		}
		return &resolved{targets: f.rankDecls(found), how: "field"}
	})
	if res == nil {
		return nil
	}
	return []link{f.mk(t, parts[from], res)}
}

func (f *intelFile) lineStartsWith(t tok, word string) bool {
	l, _ := f.d.line(t.line)
	return strings.HasPrefix(strings.TrimLeft(l, " \t"), word+" ")
}

// pyImportLinks link an import's module to its file and the names it takes to their declarations.
func (f *intelFile) pyImportLinks(t tok) []link {
	text := tokText(f.d.text, t)
	on := f.scopesOn(t.line)
	for i := range on {
		s := &on[i]
		if s.kind != scopeImport {
			continue
		}
		mod := strings.TrimLeft(s.name, ".")
		switch {
		case text == mod && mod != "":
			if ms := f.pyModules(s.name); len(ms) == 1 {
				return []link{{at: t.at, end: t.end, line: t.line, res: &resolved{name: text, targets: []symRef{{ms[0], 'm', 0}}, sure: true, how: "module"}}}
			}
			return nil
		case s.names[0] != "" && text == s.names[0]:
			var found []symRef
			for _, m := range f.pyModules(s.name) {
				found = append(found, f.pyTop(m, s.names[0], 0)...)
			}
			if len(found) == 0 {
				for _, m := range f.pyModules(strings.TrimSuffix(s.name, ".") + "." + s.names[0]) {
					found = append(found, symRef{m, 'm', 0})
				}
			}
			if found = dedupe(found); len(found) > 0 {
				return []link{{at: t.at, end: t.end, line: t.line, res: &resolved{name: text, targets: found, sure: len(found) == 1, how: "import"}}}
			}
			return nil
		}
	}
	return nil
}

// intelFlight is a file's names being read for the code views, which every request for them waits on.
type intelFlight struct {
	done chan struct{}
	fi   *fileIntel
	err  error // why the read left no answer to keep: the end of the request that read it
}

// errIntelLeft says a read of a file's names ended without an answer.
var errIntelLeft = errors.New("index: the read of a file's names was left unfinished")

// fileIntel is what a file's code says, every name that resolves, read once for a repository's head and kept a
// while. Requests for a file being read wait for that read rather than read it again; when the request reading it
// ends first, the read stops, and a request still waiting reads it in its place.
func (x *Index) fileIntel(ctx context.Context, id, repo string, rs *repoSearch, di int32) (*fileIntel, error) {
	key := "file\x00" + id + "\x00" + repo + "\x00" + rs.head + "\x00" + rs.c.docs[di].path
	s := x.searcher()
	for {
		s.flightMu.Lock()
		if v, ok := s.intel.get(key); ok {
			s.flightMu.Unlock()
			return v.(*fileIntel), nil
		}
		fl := s.flights[key]
		if fl == nil {
			fl = &intelFlight{done: make(chan struct{}), err: errIntelLeft}
			s.flights[key] = fl
			s.flightMu.Unlock()
			func() {
				defer func() {
					s.flightMu.Lock()
					if fl.err == nil {
						s.intel.put(key, fl.fi, fl.fi.size())
					}
					delete(s.flights, key)
					s.flightMu.Unlock()
					close(fl.done)
				}()
				fl.fi, fl.err = readIntel(ctx, rs, di)
			}()
			return fl.fi, fl.err
		}
		s.flightMu.Unlock()
		select {
		case <-fl.done:
			if fl.err == nil {
				return fl.fi, nil
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// readIntel reads every name of a file that resolves, in order: past MaxSymbolUses of them or maxIntelWork, those
// read so far, truncated; nothing but why when ctx ends first.
func readIntel(ctx context.Context, rs *repoSearch, di int32) (*fileIntel, error) {
	m := newMeter(ctx)
	f := rs.file(di, m)
	fi := &fileIntel{}
toks:
	for i, t := range f.toks {
		if t.kind != tokName {
			continue
		}
		if !m.spend(16 + t.end - t.at) {
			break
		}
		ls := f.links(i)
		if m.out() {
			break // its links may be cut short
		}
		for _, l := range ls {
			if l.res == nil || l.res.how == "local" {
				continue
			}
			if len(fi.links) == MaxSymbolUses {
				fi.truncated = true
				break toks
			}
			fi.links = append(fi.links, l)
		}
	}
	if errors.Is(m.err, errIntelWork) {
		fi.truncated = true
		return fi, nil
	}
	if m.err != nil {
		return nil, m.err
	}
	return fi, nil
}

// symbol is a symbol of the repository as the answers show it; withText adds its signature and doc comment.
func (rs *repoSearch) symbol(r symRef, withText bool) Symbol {
	d := rs.c.docs[r.doc]
	switch r.kind {
	case 'n', 'p':
		k := r.i
		if r.kind == 'p' {
			k = rs.prefixes[r.i].scope
		}
		s := d.scopes[k]
		name, full := s.ns, s.name
		if r.kind == 'p' {
			name, full = rs.prefixes[r.i].name, rs.prefixes[r.i].full
		}
		head, from := d.line(s.line)
		col := utf16Len(head[:max(min(s.at-from, len(head)), 0)])
		return Symbol{Kind: "namespace", Name: name, Full: full, Path: d.path, Line: s.line, Head: s.line, End: s.end, Col: col,
			Files: rs.spaceFiles(full)}
	case 'm':
		n := d.lineCount()
		return Symbol{Kind: "module", Name: moduleName(d), Full: moduleName(d), Path: d.path, Line: 1, Head: 1, End: n}
	}
	dc := d.decls[r.i]
	s := Symbol{Kind: dc.kind, Name: dc.name, Full: dc.full, Path: d.path, Line: dc.line, Head: dc.head, End: dc.end,
		Private: dc.mods&modPrivate != 0}
	if dc.nameAt >= 0 {
		head, from := d.line(dc.head)
		s.Col = utf16Len(head[:max(min(dc.nameAt-from, len(head)), 0)])
	}
	if withText && (d.lang == "lean" || d.lang == "python") {
		_, from := d.line(dc.head)
		to := len(d.text)
		if dc.end < d.lineCount() {
			_, to = d.line(dc.end + 1)
		}
		// A declaration starts at its line's first column outside any comment or string, so its own text reads
		// alone.
		region := d.text[from:to]
		toks := codeTokens(d.lang, region)
		_, keyword := d.line(dc.head)
		if d.lang == "lean" {
			if m := leanDecl.FindStringIndex(region); m != nil {
				keyword = from + strings.Index(region[m[0]:m[1]], dc.kind) + m[0]
			}
			s.Signature = leanSignature(region, toks, keyword-from, len(region))
			_, docFrom := d.line(dc.line)
			s.Doc = leanDoc(d.text, docFrom, from)
		} else {
			head, _ := d.line(dc.head)
			keyword = from + len(head) - len(strings.TrimLeft(head, " \t"))
			s.Signature = pySignature(region, toks, keyword-from, len(region))
			s.Doc = pyDoc(region, toks, 0, len(region))
		}
	}
	return s
}

// intelRepo is a repository's search as the code views read it, or why they can't.
func (x *Index) intelRepo(ctx context.Context, id, repo string) (*repoSearch, bool, error) {
	if len(repo) == 0 || len(repo) > 200 {
		return nil, false, badSearch("repo is a repository of the swarm")
	}
	st := x.state(id)
	if st == nil || st.SwarmID == "" {
		return nil, false, ErrNotFound
	}
	if _, ok := st.Repos[repo]; !ok {
		return nil, false, ErrNotFound
	}
	rs, building := x.codeIndex(ctx, id, repo, searchWait)
	if rs == nil || rs.byPath == nil {
		return nil, building, ErrNotReady
	}
	return rs, building, nil
}

// slot waits for one of the MaxSearches slots the searches and the code views share, which an answer holds through
// its work, so no more than MaxSearches of them read code at once.
func (s *searcher) slot(ctx context.Context) (release func(), err error) {
	select {
	case s.sem <- struct{}{}:
		return func() { <-s.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// cleanIntelPath is a path as the code views take it, or why not.
func cleanIntelPath(p string) (string, error) {
	c, ok := cleanPath(p)
	if !ok || c == "" || len(c) > 1024 {
		return "", badSearch("path is a file of the repository, relative, with no empty, . or .. parts")
	}
	return c, nil
}

// SymbolsOf is a file's outline and the names its code uses that resolve, at its repository's reviewed head.
func (x *Index) SymbolsOf(ctx context.Context, id, repo, p string) (Symbols, error) {
	p, err := cleanIntelPath(p)
	if err != nil {
		return Symbols{}, err
	}
	rs, building, err := x.intelRepo(ctx, id, repo)
	if err != nil {
		return Symbols{}, err
	}
	return x.symbolsIn(ctx, id, repo, rs, building, p)
}

func (x *Index) symbolsIn(ctx context.Context, id, repo string, rs *repoSearch, building bool, p string) (Symbols, error) {
	release, err := x.searcher().slot(ctx)
	if err != nil {
		return Symbols{}, err
	}
	defer release()
	di, ok := rs.byPath[p]
	if !ok {
		return Symbols{}, ErrNotFound
	}
	d := rs.c.docs[di]
	out := Symbols{Repo: repo, Path: p, Ref: rs.head, Building: building, Lang: d.lang, Lines: d.lineCount(),
		Symbols: []Symbol{}, Elsewhere: []Symbol{}, Resolved: []Resolution{}, Uses: [][]int{}}
	// The outline: its namespaces and declarations in order, each with how many others hold it.
	type entry struct {
		r    symRef
		line int
	}
	var own []entry
	for k := range d.decls {
		own = append(own, entry{symRef{di, 'd', int32(k)}, d.decls[k].line})
	}
	for k, s := range d.scopes {
		if s.kind == scopeNamespace {
			own = append(own, entry{symRef{di, 'n', int32(k)}, s.line})
		}
	}
	slices.SortStableFunc(own, func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(b.r.kind, a.r.kind))
	})
	index := map[symRef]int{}
	for _, e := range own {
		index[e.r] = len(out.Symbols)
		out.Symbols = append(out.Symbols, rs.symbol(e.r, true))
	}
	var spaces []Symbol
	for _, s := range out.Symbols {
		if s.Kind == "namespace" {
			spaces = append(spaces, s)
		}
	}
	for i := range out.Symbols {
		s := &out.Symbols[i]
		if d.lang == "python" {
			s.Depth = strings.Count(s.Full, ".")
			continue
		}
		for _, o := range spaces {
			if o.Line < s.Line && s.Line <= o.End {
				s.Depth++
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return Symbols{}, err
	}
	if d.lang != "lean" && d.lang != "python" {
		return out, nil
	}
	fi, err := x.fileIntel(ctx, id, repo, rs, di)
	if err != nil {
		return Symbols{}, err
	}
	out.Truncated = fi.truncated
	elsewhere := map[symRef]int{}
	resIndex := map[string]int{}
	for _, l := range fi.links {
		res := Resolution{Name: l.res.name, How: l.res.how, Sure: l.res.sure}
		for _, r := range l.res.targets {
			if i, ok := index[r]; ok {
				res.Symbols = append(res.Symbols, i)
				continue
			}
			i, ok := elsewhere[r]
			if !ok {
				i = len(out.Elsewhere)
				elsewhere[r] = i
				out.Elsewhere = append(out.Elsewhere, rs.symbol(r, true))
			}
			res.Elsewhere = append(res.Elsewhere, i)
		}
		var kb strings.Builder
		kb.WriteString(res.Name + "\x00" + res.How + "\x00" + strconv.FormatBool(res.Sure))
		for _, n := range res.Symbols {
			kb.WriteString(" s" + strconv.Itoa(n))
		}
		for _, n := range res.Elsewhere {
			kb.WriteString(" e" + strconv.Itoa(n))
		}
		ri, ok := resIndex[kb.String()]
		if !ok {
			ri = len(out.Resolved)
			resIndex[kb.String()] = ri
			out.Resolved = append(out.Resolved, res)
		}
		text, from := d.line(l.line)
		a, e := max(min(l.at-from, len(text)), 0), max(min(l.end-from, len(text)), 0)
		out.Uses = append(out.Uses, []int{l.line, utf16Len(text[:a]), utf16Len(text[a:e]), ri})
	}
	return out, nil
}

// validName reports whether a name is one the code could write: name-like parts joined by dots.
func validName(name string) bool {
	if name == "" || len(name) > maxIntelName || !utf8.ValidString(name) {
		return false
	}
	quoted := false // inside a Lean «quoted» part, which may hold spaces and symbols
	for _, r := range name {
		switch {
		case r == '«' || r == '»':
			quoted = r == '«'
		case unicode.IsControl(r):
			return false
		case !quoted && (unicode.IsSpace(r) || strings.ContainsRune("()[]{}\"`,;:=<>|\\", r)):
			return false
		}
	}
	for _, p := range nameParts(name) {
		if p.text == "" {
			return false
		}
	}
	return true
}

// DefinitionOf is where a name is declared: as written on a line of a file, read in its scope there, or, with no
// place, by its full name, or failing that the end of one.
func (x *Index) DefinitionOf(ctx context.Context, id, repo, name, p string, line int) (Definition, error) {
	if !validName(name) {
		return Definition{}, badSearch("name is a name as the code writes it, dotted or not, at most 200 bytes")
	}
	if (p == "") != (line == 0) || line < 0 {
		return Definition{}, badSearch("path and line go together: the file and the line, from 1, the name is written on")
	}
	if p != "" {
		var err error
		if p, err = cleanIntelPath(p); err != nil {
			return Definition{}, err
		}
	}
	rs, building, err := x.intelRepo(ctx, id, repo)
	if err != nil {
		return Definition{}, err
	}
	return x.definitionIn(ctx, repo, rs, building, name, p, line)
}

func (x *Index) definitionIn(ctx context.Context, repo string, rs *repoSearch, building bool, name, p string, line int) (Definition, error) {
	release, err := x.searcher().slot(ctx)
	if err != nil {
		return Definition{}, err
	}
	defer release()
	out := Definition{Repo: repo, Name: name, Path: p, Line: line, Ref: rs.head, Building: building, Targets: []Symbol{}}
	var res *resolved
	if p != "" {
		di, ok := rs.byPath[p]
		if !ok {
			return Definition{}, ErrNotFound
		}
		d := rs.c.docs[di]
		if line > d.lineCount() {
			return Definition{}, badSearch("line is a line of the file")
		}
		if res, err = resolveAt(ctx, rs, di, line, name); err != nil {
			return Definition{}, err
		}
	} else {
		res = rs.resolveGlobal(name)
	}
	if res != nil {
		out.How, out.Sure = res.how, res.sure
		for _, r := range res.targets {
			out.Targets = append(out.Targets, rs.symbol(r, true))
		}
	}
	return out, nil
}

// resolveAt is what a name written on a line of a file means there: the name itself, or the end of a dotted name
// it is written in, read as the file's links read it; a declaration's own name means that declaration, and a name
// bound there is local. Past maxIntelWork, it is what was read so far.
func resolveAt(ctx context.Context, rs *repoSearch, di int32, line int, name string) (*resolved, error) {
	m := newMeter(ctx)
	f := rs.file(di, m)
	want := lastPart(name)
	for k, dc := range f.d.decls {
		if dc.head == line && dc.name != "" && (dc.name == name || lastPart(dc.name) == want) {
			return &resolved{name: want, targets: []symRef{{di, 'd', int32(k)}}, sure: true, how: "scope"}, nil
		}
	}
	var best *resolved
	for i := sort.Search(len(f.toks), func(i int) bool { return f.toks[i].line >= line }); i < len(f.toks) && f.toks[i].line == line; i++ {
		t := f.toks[i]
		if t.kind != tokName {
			continue
		}
		text := tokText(f.d.text, t)
		if text != name && !strings.HasSuffix(text, "."+name) && !strings.HasPrefix(text, name+".") && !strings.Contains(text, "."+name+".") {
			continue
		}
		ls := f.links(i)
		if m.out() {
			break
		}
		for _, l := range ls {
			if l.res != nil && l.res.name == want {
				return l.res, nil
			}
		}
		local := f.isLocal(i, nameParts(name)[0].text)
		if m.out() {
			break
		}
		if local {
			best = &resolved{name: want, how: "local"}
		}
	}
	if m.err != nil && !errors.Is(m.err, errIntelWork) {
		return nil, m.err
	}
	return best, nil
}

// isLocal reports whether a name at token i's place is bound there.
func (f *intelFile) isLocal(i int, first string) bool {
	t := f.toks[i]
	k := f.declAt(t.line)
	switch f.d.lang {
	case "lean":
		if k >= 0 {
			if l, ok := f.leanLocals(k)[first]; ok && l.at <= t.at {
				return true
			}
		}
		return f.isVar(f.leanCtx(t.line, k), first)
	case "python":
		for kk := k; kk >= 0 && f.m.spend(1); kk = f.parent[kk] {
			if f.d.decls[kk].kind == "def" && f.pyLocals(kk)[first] {
				return true
			}
		}
	}
	return false
}

// resolveGlobal is what a name means read from no place: the declarations whose full name it is, or else those
// whose full name ends with it, in Lean and Python files.
func (rs *repoSearch) resolveGlobal(name string) *resolved {
	var exact, ends []symRef
	for _, e := range rs.declsNamed(foldString(name)) {
		d := rs.c.docs[e.ref.doc]
		if d.lang != "lean" && d.lang != "python" {
			continue
		}
		dc := &d.decls[e.ref.decl]
		r := symRef{int32(e.ref.doc), 'd', int32(e.ref.decl)}
		switch {
		case dc.full == name:
			exact = append(exact, r)
		case strings.HasSuffix(dc.full, "."+name):
			ends = append(ends, r)
		}
	}
	found := exact
	if len(found) == 0 {
		found = ends
	}
	how := "scope"
	if len(found) == 0 {
		if sp := rs.spaces[name]; len(sp) > 0 {
			found, how = slices.Clone(sp), "namespace"
		}
	}
	if len(found) == 0 {
		return nil
	}
	found = dedupe(found)
	slices.SortStableFunc(found, func(a, b symRef) int {
		return cmp.Or(cmp.Compare(rs.c.docs[a.doc].path, rs.c.docs[b.doc].path), cmp.Compare(a.i, b.i))
	})
	return &resolved{name: lastPart(name), targets: found, sure: len(found) == 1 || how == "namespace", how: how}
}

// refFound is every use of a declaration the index found, kept a while for the pages after the first.
type refFound struct {
	decls      []symRef
	hits       []RefHit
	total      int
	maybe      int
	files      int
	maybeFiles int
	truncated  bool
}

// docsWithToken are the documents of a corpus holding a token, folded, as a whole.
func (c *corpus) docsWithToken(tok string) []uint32 {
	k := sort.Search(len(c.starts), func(k int) bool {
		s := c.dict[c.starts[k]:]
		if e := strings.IndexByte(s, 0); e >= 0 {
			s = s[:e]
		}
		return s >= tok
	})
	if k >= len(c.starts) {
		return nil
	}
	s := c.dict[c.starts[k]:]
	if e := strings.IndexByte(s, 0); e >= 0 {
		s = s[:e]
	}
	if s != tok {
		return nil
	}
	return c.ids[c.offs[k]:c.offs[k+1]]
}

// ReferencesOf is one page of a declaration's uses across its repository: every place the code names it, each read
// in its scope, as the file views link them. path picks the declaration when files declare the same full name.
func (x *Index) ReferencesOf(ctx context.Context, id, repo, name, p, cursor string, limit int) (References, error) {
	if !validName(name) {
		return References{}, badSearch("name is a declaration's full name, at most 200 bytes")
	}
	if p != "" {
		var err error
		if p, err = cleanIntelPath(p); err != nil {
			return References{}, err
		}
	}
	offset := 0
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 || n > MaxReferences || strconv.Itoa(n) != cursor {
			return References{}, badSearch("cursor is one a previous page gave")
		}
		offset = n
	}
	if limit <= 0 {
		limit = DefaultReferencesLimit
	}
	limit = min(limit, MaxReferencesLimit)
	rs, building, err := x.intelRepo(ctx, id, repo)
	if err != nil {
		return References{}, err
	}
	return x.referencesIn(ctx, id, repo, rs, building, name, p, offset, limit)
}

func (x *Index) referencesIn(ctx context.Context, id, repo string, rs *repoSearch, building bool, name, p string, offset, limit int) (References, error) {
	release, err := x.searcher().slot(ctx)
	if err != nil {
		return References{}, err
	}
	defer release()
	key := "refs\x00" + id + "\x00" + repo + "\x00" + rs.head + "\x00" + name + "\x00" + p
	cache := &x.searcher().intel
	var found *refFound
	if v, ok := cache.get(key); ok {
		found = v.(*refFound)
	} else {
		found, err = x.findReferences(ctx, id, repo, rs, name, p)
		if err != nil {
			return References{}, err
		}
		if !found.truncated || ctx.Err() == nil {
			cache.put(key, found, 256+int64(len(found.hits))*200)
		}
	}
	if len(found.decls) == 0 {
		return References{}, ErrNotFound
	}
	out := References{Repo: repo, Name: name, Ref: rs.head, Building: building, Declarations: []Symbol{}, Total: found.total,
		Maybe: found.maybe, Files: found.files, MaybeFiles: found.maybeFiles, Hits: []RefHit{}, Truncated: found.truncated}
	for _, r := range found.decls {
		out.Declarations = append(out.Declarations, rs.symbol(r, true))
	}
	from, to := min(offset, len(found.hits)), min(offset+limit, len(found.hits))
	out.Hits = append(out.Hits, found.hits[from:to]...)
	if to < len(found.hits) {
		out.Cursor = strconv.Itoa(to)
	}
	return out, nil
}

func (x *Index) findReferences(ctx context.Context, id, repo string, rs *repoSearch, name, p string) (*refFound, error) {
	found := &refFound{}
	want := map[symRef]bool{}
	for _, e := range rs.declsNamed(foldString(name)) {
		d := rs.c.docs[e.ref.doc]
		dc := &d.decls[e.ref.decl]
		if dc.full != name || (d.lang != "lean" && d.lang != "python") || (p != "" && d.path != p) {
			continue
		}
		r := symRef{int32(e.ref.doc), 'd', int32(e.ref.decl)}
		want[r] = true
		found.decls = append(found.decls, r)
	}
	if len(found.decls) == 0 {
		return found, nil
	}
	// The files that may name it: those whose tokens hold its last part.
	tokName := foldString(strings.TrimRight(strings.TrimSuffix(strings.TrimPrefix(lastPart(name), "«"), "»"), "!?"))
	cand := rs.c.docsWithToken(tokName)
	docs := make([]int32, 0, len(cand))
	for _, i := range cand {
		if l := rs.c.docs[i].lang; l == "lean" || l == "python" {
			docs = append(docs, int32(i))
		}
	}
	slices.SortFunc(docs, func(a, b int32) int { return cmp.Compare(rs.c.docs[a].path, rs.c.docs[b].path) })
	var read int64
	for _, di := range docs {
		d := rs.c.docs[di]
		if read += int64(len(d.text)); read > maxRefScan || ctx.Err() != nil {
			found.truncated = true
			break
		}
		fi, err := x.fileIntel(ctx, id, repo, rs, di)
		if err != nil {
			found.truncated = true
			break
		}
		sureIn, maybeIn := false, false
		for _, l := range fi.links {
			hit := false
			for _, r := range l.res.targets {
				if want[r] {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
			if l.res.sure {
				found.total++
				sureIn = true
			} else {
				found.maybe++
				maybeIn = true
			}
			if len(found.hits) >= MaxReferences {
				found.truncated = true
				continue
			}
			text, from := d.line(l.line)
			h := RefHit{Path: d.path, Line: l.line, Sure: l.res.sure}
			a, e := max(min(l.at-from, len(text)), 0), max(min(l.end-from, len(text)), 0)
			h.Text, h.Col, h.Len = clipAround(text, a, e)
			if k := enclosing(d.decls, l.line); k != nil && k.full != "" {
				h.In = k.full
			}
			found.hits = append(found.hits, h)
		}
		if sureIn {
			found.files++
		}
		if maybeIn {
			found.maybeFiles++
		}
	}
	return found, nil
}

// clipAround is a line cut to about 240 bytes around bytes a to e, with where they fall in it in UTF-16 code units.
func clipAround(text string, a, e int) (string, int, int) {
	from, to := 0, len(text)
	if len(text) > maxLineShown {
		from = max(a-maxLineShown/3, 0)
		to = min(from+maxLineShown, len(text))
		from = max(min(from, to-maxLineShown), 0)
		for from > 0 && !utf8.RuneStart(text[from]) {
			from--
		}
		for to < len(text) && !utf8.RuneStart(text[to]) {
			to++
		}
	}
	shown := text[from:to]
	lead := 0
	if from > 0 {
		shown, lead = "…"+shown, 1
	}
	if to < len(text) {
		shown += "…"
	}
	return shown, lead + utf16Len(text[from:a]), utf16Len(text[a:e])
}

func (x *Index) serveIntel(w http.ResponseWriter, r *http.Request, answer func(ctx context.Context) (any, error)) {
	ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
	defer cancel()
	v, err := answer(ctx)
	var bad badSearch
	switch {
	case errors.As(err, &bad):
		http.Error(w, bad.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not in this index", http.StatusNotFound)
		return
	case errors.Is(err, ErrNotReady):
		w.Header().Set("Retry-After", "5")
		http.Error(w, "the index is still reading this repository's code", http.StatusServiceUnavailable)
		return
	case err != nil:
		http.Error(w, "the index couldn't finish reading the code in time", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=5")
	json.NewEncoder(w).Encode(v)
}

// serveSymbols answers GET /v1/swarms/{id}/symbols.
func (x *Index) serveSymbols(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	x.serveIntel(w, r, func(ctx context.Context) (any, error) {
		return x.SymbolsOf(ctx, r.PathValue("id"), q.Get("repo"), q.Get("path"))
	})
}

// serveDefinition answers GET /v1/swarms/{id}/definition.
func (x *Index) serveDefinition(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	x.serveIntel(w, r, func(ctx context.Context) (any, error) {
		line := 0
		if v := q.Get("line"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return nil, badSearch("line is a line of the file, from 1")
			}
			line = n
		}
		return x.DefinitionOf(ctx, r.PathValue("id"), q.Get("repo"), q.Get("name"), q.Get("path"), line)
	})
}

// serveReferences answers GET /v1/swarms/{id}/references.
func (x *Index) serveReferences(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	x.serveIntel(w, r, func(ctx context.Context) (any, error) {
		limit := 0
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return nil, badSearch("limit is a number of uses from 1")
			}
			limit = n
		}
		return x.ReferencesOf(ctx, r.PathValue("id"), q.Get("repo"), q.Get("name"), q.Get("path"), q.Get("cursor"), limit)
	})
}
