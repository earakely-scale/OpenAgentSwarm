package index

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Bounds on the declarations search.
const (
	// usesWait is how long into a search its page of declarations may spend counting their uses: what isn't counted
	// by then is left to the next ask, which goes on from the files the code views already read.
	usesWait = 700 * time.Millisecond
	// maxNameParts is how many parts of one term a fuzzy match reads, and maxNameTries how many places of one name
	// a term is tried at as a part.
	maxNameParts = 16
	maxNameTries = 32
	// maxHolder is the longest agent id holder takes.
	maxHolder = 200
)

// How a term matches a declaration's name, the higher the better: the whole name or a dotted end of it, its start or a dotted
// part's, the start of a part (split at dots, underscores, case and digits), or the starts of parts in order.
const (
	fuzzyName = iota + 1
	partName
	prefixName
	exactName
)

var nameMatchNames = [...]string{"", "fuzzy", "part", "prefix", "exact"}

// declKinds are what the declarations search finds, as decl_kind takes them: Lean's declarations and namespaces, and
// Python's functions and classes as def and class.
var declKinds = map[string]bool{"theorem": true, "lemma": true, "def": true, "abbrev": true, "instance": true,
	"structure": true, "class": true, "inductive": true, "axiom": true, "opaque": true, "example": true,
	"irreducible_def": true, "alias": true, "namespace": true}

// classScore is what each term's class counts. A declaration in a language the swarm's tags don't name is its
// tooling's: each of its terms counts a class lower, and at equal classes ownName puts the swarm's own first.
const (
	classScore = 100_000
	ownName    = 20_000
)

// kindBonus puts the kinds a reader looks for by name ahead within a class.
var kindBonus = map[string]int{"theorem": 20, "lemma": 20, "def": 20, "structure": 20, "class": 20, "inductive": 20,
	"abbrev": 15, "namespace": 10, "instance": 5}

// Holder is the worker who holds a declaration's lines at the head searched: more of them than any other worker
// holds and than no task brought.
type Holder struct {
	Agent   string `json:"agent"`
	Harness string `json:"harness,omitempty"`
	Lines   int    `json:"lines"`
	Of      int    `json:"of"`
}

// HolderCount is one worker's share of the declarations a query matches.
type HolderCount struct {
	Agent   string `json:"agent"`
	Harness string `json:"harness,omitempty"`
	Decls   int    `json:"decls"`
}

// DeclUses is where a declaration is used across its repository, as the code views' references count it.
type DeclUses struct {
	Files      int  `json:"files"`
	Total      int  `json:"total"`
	MaybeFiles int  `json:"maybe_files,omitempty"`
	Maybe      int  `json:"maybe,omitempty"`
	Truncated  bool `json:"truncated,omitempty"`
}

// nameRow is a declaration or a namespace as the declarations search reads it: its full name and that folded, where
// its own name starts in the fold, and where it is: a declaration of a document, or a namespace's first command.
type nameRow struct {
	full, fold string
	nameAt     int32
	doc        int32
	decl       int32 // the declaration in doc, or -1 for a namespace
	space      symRef
	ascii      bool // full is ASCII, so its fold runs byte for byte with it
	// hidden is a declaration others can't name as it is: private in Lean, and in Python one whose name starts with an
	// underscore or a function inside a function.
	hidden bool
	// nested is a Python declaration inside a function, which nothing outside that function can name.
	nested bool
}

// isASCII reports whether s is ASCII alone.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// buildNames lists a repository's named Lean and Python declarations and its Lean namespaces, each once, for the
// declarations search.
func (rs *repoSearch) buildNames() {
	rs.names = nil
	row := func(full, name string, doc, decl int32, space symRef) nameRow {
		r := nameRow{full: full, fold: foldString(full), doc: doc, decl: decl, space: space, ascii: isASCII(full)}
		if at := len(full) - len(name); at > 0 && strings.HasSuffix(full, name) {
			r.nameAt = int32(len(foldString(full[:at])))
			if r.ascii {
				r.nameAt = int32(at)
			}
		}
		return r
	}
	for i, d := range rs.c.docs {
		if d.lang != "lean" && d.lang != "python" {
			continue
		}
		// A Python declaration's owner is the latest one before it of the full name it is in, as pyInClass reads it.
		latest := map[string]int{}
		for k := range d.decls {
			dc := &d.decls[k]
			if dc.name != "" && dc.full != "" {
				r := row(dc.full, dc.name, int32(i), int32(k), symRef{})
				r.hidden = dc.mods&modPrivate != 0
				if d.lang == "python" {
					owner, inner := "", false
					if dot := strings.LastIndexByte(dc.full, '.'); dot >= 0 {
						owner, inner = dc.full[:dot], true
					}
					j, known := latest[owner]
					r.nested = inner && !(known && d.decls[j].kind == "class")
					r.hidden = strings.HasPrefix(dc.name, "_") || r.nested
				}
				rs.names = append(rs.names, r)
			}
			if d.lang == "python" {
				latest[dc.full] = k
			}
		}
	}
	for _, full := range slices.Sorted(maps.Keys(rs.spaces)) {
		first := slices.MinFunc(rs.spaces[full], func(a, b symRef) int {
			pa, la := rs.spaceAt(a)
			pb, lb := rs.spaceAt(b)
			return cmp.Or(cmp.Compare(pa, pb), la-lb)
		})
		name := full[strings.LastIndexByte(full, '.')+1:]
		rs.names = append(rs.names, row(full, name, first.doc, -1, first))
	}
}

// spaceAt is the file and line of a namespace command.
func (rs *repoSearch) spaceAt(r symRef) (string, int) {
	k := r.i
	if r.kind == 'p' {
		k = rs.prefixes[r.i].scope
	}
	d := rs.c.docs[r.doc]
	return d.path, d.scopes[k].line
}

// kindOf is what a row is: its declaration's kind, or namespace.
func (rs *repoSearch) kindOf(r *nameRow) string {
	if r.decl < 0 {
		return "namespace"
	}
	return rs.c.docs[r.doc].decls[r.decl].kind
}

// nameTerm is one word of a declarations query, folded, and the parts it breaks into at dots, underscores, case and
// digits, folded, for a fuzzy match of their starts.
type nameTerm struct {
	text   string
	parts  []string
	dotted bool
}

// splitParts calls f with each part of s: the runs between dots, underscores and what no name holds, broken where
// lower case meets upper and letters meet digits.
func splitParts(s string, f func(a, b int)) {
	start := -1
	var prev rune = -1
	for i, r := range s {
		if r == '.' || r == '_' || !isIdent(r) {
			if start >= 0 {
				f(start, i)
			}
			start, prev = -1, -1
			continue
		}
		if start >= 0 && partBreak(prev, r) {
			f(start, i)
			start = -1
		}
		if start < 0 {
			start = i
		}
		prev = r
	}
	if start >= 0 {
		f(start, len(s))
	}
}

// nameTerms reads a declarations query: its words, a leading # dropped, each with a letter or digit; quotes and
// commas separate words, invalid UTF-8 reads as U+FFFD, and only the first maxQuery bytes and maxTerms words count.
func nameTerms(q string) []nameTerm {
	q = strings.ToValidUTF8(q, "�")
	if len(q) > maxQuery {
		q = q[:maxQuery]
		for len(q) > 0 && !utf8.ValidString(q) {
			q = q[:len(q)-1]
		}
	}
	var out []nameTerm
	for _, w := range strings.FieldsFunc(q, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '"' || r == ',' }) {
		w = strings.TrimLeft(w, "#")
		if strings.IndexFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
			continue
		}
		t := nameTerm{text: foldString(w), dotted: strings.Contains(w, ".")}
		if slices.ContainsFunc(out, func(o nameTerm) bool { return o.text == t.text }) {
			continue
		}
		if len(out) == maxTerms {
			break
		}
		splitParts(w, func(a, b int) {
			if len(t.parts) < maxNameParts {
				t.parts = append(t.parts, foldString(w[a:b]))
			}
		})
		out = append(out, t)
	}
	return out
}

// orig is where byte i of a row's fold falls in its full name; f holds the fold of a row that isn't ASCII.
func (r *nameRow) orig(i int, f *folded) int {
	if r.ascii {
		return i
	}
	return f.at(i)
}

// partStart reports whether byte i of a row's fold starts a part of its name.
func (r *nameRow) partStart(i int, f *folded) bool {
	if i == 0 {
		return true
	}
	o := r.orig(i, f)
	prev, cur := runeBefore(r.full, o), runeAt(r.full, o)
	return !isIdent(prev) || prev == '_' || cur == '_' || partBreak(prev, cur)
}

// match says how a term matches a row: its class, where in the row's fold it matches, and how much of the name it
// covers, from 0 to 1. A term without a dot is matched in the declaration's own name, one with a dot in its full name.
func (t *nameTerm) match(r *nameRow, f *folded) (int, [][2]int, float64) {
	from := 0
	if !t.dotted {
		from = int(r.nameAt)
	}
	region := r.fold[from:]
	first := t.text
	if len(t.parts) > 0 {
		first = t.parts[0]
	}
	if !strings.Contains(region, first) {
		return 0, nil, 0
	}
	if !r.ascii {
		f.fold(r.full)
	}
	n := len(t.text)
	cover := float64(n) / float64(max(len(region), 1))
	switch {
	case region == t.text:
		return exactName, [][2]int{{from, from + n}}, 1
	case strings.HasSuffix(region, "."+t.text):
		return exactName, [][2]int{{len(r.fold) - n, len(r.fold)}}, 1
	case strings.HasPrefix(region, t.text):
		return prefixName, [][2]int{{from, from + n}}, cover
	}
	if i := strings.Index(region, "."+t.text); i >= 0 {
		at := from + i + 1
		return prefixName, [][2]int{{at, at + n}}, float64(n) / float64(len(r.fold)-at)
	}
	for i, tries := 0, 0; tries < maxNameTries; tries++ {
		j := strings.Index(region[i:], t.text)
		if j < 0 {
			break
		}
		if at := from + i + j; r.partStart(at, f) {
			return partName, [][2]int{{at, at + n}}, cover
		}
		i += j + 1
	}
	if len(t.parts) >= 2 {
		if spans := r.fuzzy(from, t.parts, f); spans != nil {
			return fuzzyName, spans, cover / 2
		}
	}
	return 0, nil, 0
}

// fuzzy is where each of a term's parts starts a part of a row's name from byte from of its fold, in order, parts
// between them skipped (card_h in card_le_h), or nil.
func (r *nameRow) fuzzy(from int, parts []string, f *folded) [][2]int {
	o := r.orig(from, f)
	var spans [][2]int
	k := 0
	splitParts(r.full[o:], func(a, b int) {
		if k == len(parts) {
			return
		}
		fa, fb := o+a, o+b
		if !r.ascii {
			fa, fb = f.from(o+a), f.from(o+b)
		}
		if strings.HasPrefix(r.fold[fa:fb], parts[k]) {
			spans = append(spans, [2]int{fa, fa + len(parts[k])})
			k++
		}
	})
	if k < len(parts) {
		return nil
	}
	return spans
}

// nameMatch is a row that matches every term: how well, where, and who holds its lines.
type nameMatch struct {
	rs     *repoSearch
	row    int32
	score  int
	class  int
	spans  [][2]int
	holder *Holder
}

// rankNames finds the rows of a repository under prefix, in lang when it names one, whose names match every term.
// Each term's class leads, a class lower for a declaration in a language the swarm's tags don't name (its tooling's:
// every language is the swarm's own when its tags name none), so an exact name of its tooling's comes after the
// swarm's own prefixes and before their parts; then the swarm's own, how much of the name the terms cover, one others
// can name, and the kinds a reader looks for by name.
func rankNames(ctx context.Context, rs *repoSearch, terms []nameTerm, prefix, lang string, own map[string]bool) []nameMatch {
	if rs == nil || len(terms) == 0 {
		return nil
	}
	var out []nameMatch
	var f folded
	for i := range rs.names {
		if i%1024 == 0 && ctx.Err() != nil {
			return out
		}
		r := &rs.names[i]
		d := rs.c.docs[r.doc]
		if (prefix != "" && !strings.HasPrefix(d.path, prefix)) || (lang != "" && d.lang != lang) {
			continue
		}
		m := nameMatch{rs: rs, row: int32(i), class: exactName}
		primary, cover := 0, 0.0
		for ti := range terms {
			cls, spans, cov := terms[ti].match(r, &f)
			if cls == 0 {
				primary = 0
				break
			}
			primary += cls
			cover += cov
			m.class = min(m.class, cls)
			m.spans = append(m.spans, spans...)
		}
		if primary == 0 {
			continue
		}
		m.score = int(400 * cover / float64(len(terms)))
		if len(own) == 0 || own[d.lang] {
			m.score += primary*classScore + ownName
		} else {
			m.score += (primary - len(terms)) * classScore
		}
		if !r.hidden {
			m.score += 30
		}
		m.score += kindBonus[rs.kindOf(r)]
		out = append(out, m)
	}
	return out
}

// sortNames orders matches best first, by full name, repository and place after, at most MaxSearchHits of them.
func sortNames(l []nameMatch) []nameMatch {
	slices.SortFunc(l, func(a, b nameMatch) int {
		ra, rb := &a.rs.names[a.row], &b.rs.names[b.row]
		return cmp.Or(b.score-a.score, cmp.Compare(ra.full, rb.full), cmp.Compare(a.rs.name, b.rs.name),
			cmp.Compare(a.rs.c.docs[ra.doc].path, b.rs.c.docs[rb.doc].path), cmp.Compare(a.row, b.row))
	})
	if len(l) > MaxSearchHits {
		l = l[:MaxSearchHits]
	}
	return l
}

// holder is who holds lines from through to of a file as its count keeps them, and how many of those lines it counted:
// the worker whose changes brought more of them than any other's and than no change did; none on a tie, or when the
// count keeps no runs of the file.
func (fc *fileCount) holder(from, to int, byHead map[string]BlameChange) (*Holder, int) {
	if fc == nil || len(fc.runs) == 0 {
		return nil, 0
	}
	type share struct {
		ch *BlameChange
		n  int
	}
	var per []share
	none, of := 0, 0
	k := sort.Search(len(fc.runs), func(k int) bool { return int(fc.runs[k].from+fc.runs[k].n) > from })
	for ; k < len(fc.runs) && int(fc.runs[k].from) <= to; k++ {
		rn := fc.runs[k]
		n := min(int(rn.from+rn.n)-1, to) - max(int(rn.from), from) + 1
		of += n
		ch, ok := byHead[rn.head]
		if !ok || ch.Author == "" {
			none += n
			continue
		}
		at := slices.IndexFunc(per, func(s share) bool { return s.ch.Author == ch.Author })
		if at < 0 {
			per = append(per, share{&ch, 0})
			at = len(per) - 1
		}
		per[at].n += n
	}
	var lead *share
	next := none
	for i := range per {
		if lead == nil || per[i].n > lead.n {
			if lead != nil {
				next = max(next, lead.n)
			}
			lead = &per[i]
		} else {
			next = max(next, per[i].n)
		}
	}
	if lead == nil || lead.n <= next {
		return nil, of
	}
	return &Holder{Agent: lead.ch.Author, Harness: lead.ch.Harness, Lines: lead.n, Of: of}, of
}

// holdNames gives each declaration among matches the worker holding its lines, from a repository's count of its
// owners when that is of the head searched. It says how far the count is: counted, counting (also while the count
// is of another head but going on, or the search is still reading the head the count is of), or "" for a count of
// another head that has stopped, or none.
func holdNames(ms []nameMatch, run *ownersRun, head string, building bool, byHead map[string]BlameChange) string {
	run.mu.Lock()
	if run.head != head || head == "" {
		going := head != "" && (run.running || building)
		run.mu.Unlock()
		if going {
			return "counting"
		}
		return ""
	}
	state := "counting"
	if run.done {
		state = "counted"
	}
	files := make([]*fileCount, len(ms))
	for i, m := range ms {
		if r := &m.rs.names[m.row]; r.decl >= 0 {
			files[i] = run.files[m.rs.c.docs[r.doc].path]
		}
	}
	run.mu.Unlock()
	for i := range ms {
		if files[i] == nil {
			continue
		}
		r := &ms[i].rs.names[ms[i].row]
		dc := &ms[i].rs.c.docs[r.doc].decls[r.decl]
		ms[i].holder, _ = files[i].holder(dc.line, dc.end, byHead)
	}
	return state
}

// heldNames gives matches their holders from the repository's count of its owners, starting the count when there is
// none, and says how far the count is, as holdNames does.
func (x *Index) heldNames(id, repo string, rs *repoSearch, building bool, ms []nameMatch) string {
	run := x.ownersRun(id, repo)
	x.countOwners(id, repo, run)
	changes, _ := x.changes(id, repo)
	byHead := map[string]BlameChange{}
	for _, ch := range changes {
		if _, seen := byHead[ch.Head]; !seen {
			byHead[ch.Head] = ch
		}
	}
	return holdNames(ms, run, rs.head, building, byHead)
}

// heldState names how far a repository's count of its owners is, for the cache key of a search's holders.
func (x *Index) heldState(id, repo string) string {
	run := x.ownersRun(id, repo)
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.head + "/" + strconv.Itoa(len(run.files)) + "/" + strconv.FormatBool(run.done) + "/" +
		strconv.FormatBool(run.running)
}

// heldDecls is a ranked query's declarations of a kind and holder, the best MaxSearchHits of them, with who holds each
// and the counts a reader filters by, as the repositories' owners counts stood when it was read.
type heldDecls struct {
	key     string
	decls   []nameMatch
	kinds   map[string]int
	holders []HolderCount
	state   map[string]string
}

// maxHeldDecls is how many readings of its holders a ranked query keeps.
const maxHeldDecls = 4

// declQuery is what a declarations search ranks names by, and each repository's matches when this search ranked them.
type declQuery struct {
	terms        []nameTerm
	prefix, lang string
	own          map[string]bool
	ranked       map[string][]nameMatch
}

// heldOf is a ranked query's declarations of kind and holder, read once for each state of the repositories' owners
// counts, the names ranked again for a reading the search didn't rank them for: a ranked query keeps no more of them
// than a page of each reading needs, and the code, tasks and talk it finds don't wait on who holds their lines.
func (x *Index) heldOf(ctx context.Context, rk *ranked, id string, names []string, repos []*repoSearch, building []bool,
	q declQuery, kind, holder string) (*heldDecls, error) {
	key := kind + "\x00" + holder
	for i, n := range names {
		if repos[i] != nil {
			key += "\x00" + x.heldState(id, n)
		}
	}
	rk.mu.Lock()
	defer rk.mu.Unlock()
	for _, h := range rk.held {
		if h.key == key {
			return h, nil
		}
	}
	hd := &heldDecls{key: key, state: map[string]string{}}
	var all []nameMatch
	for i, n := range names {
		if repos[i] == nil {
			continue
		}
		ms, ok := q.ranked[n]
		if !ok {
			ms = rankNames(ctx, repos[i], q.terms, q.prefix, q.lang, q.own)
		}
		hd.state[n] = x.heldNames(id, n, repos[i], building[i], ms)
		all = append(all, ms...)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	all, hd.kinds, hd.holders = filterNames(all, kind, holder)
	hd.decls = slices.Clone(sortNames(all))
	rk.held = append(rk.held, hd)
	if len(rk.held) > maxHeldDecls {
		rk.held = rk.held[1:]
	}
	return hd, nil
}

// filterNames is the matches of a kind, held by holder, when either names one, and the counts a reader filters by:
// each kind's matches held by holder, and each worker's matches of the kind.
func filterNames(all []nameMatch, kind, holder string) ([]nameMatch, map[string]int, []HolderCount) {
	kinds := map[string]int{}
	by := map[string]*HolderCount{}
	var out []nameMatch
	for _, m := range all {
		k := m.rs.kindOf(&m.rs.names[m.row])
		held := holder == "" || (m.holder != nil && m.holder.Agent == holder)
		if held {
			kinds[k]++
		}
		if kind != "" && k != kind {
			continue
		}
		if m.holder != nil {
			c := by[m.holder.Agent]
			if c == nil {
				c = &HolderCount{Agent: m.holder.Agent, Harness: m.holder.Harness}
				by[m.holder.Agent] = c
			}
			c.Decls++
		}
		if held {
			out = append(out, m)
		}
	}
	holders := make([]HolderCount, 0, len(by))
	for _, c := range by {
		holders = append(holders, *c)
	}
	slices.SortFunc(holders, func(a, b HolderCount) int { return cmp.Or(b.Decls-a.Decls, cmp.Compare(a.Agent, b.Agent)) })
	return out, kinds, holders
}

// declUses is where a declaration is used, from the code views' references of it: kept from an answer before, or
// counted now unless ctx ends first, when it is nil.
func (x *Index) declUses(ctx context.Context, id string, rs *repoSearch, full, path string) *DeclUses {
	key := "refs\x00" + id + "\x00" + rs.name + "\x00" + rs.head + "\x00" + full + "\x00" + path
	cache := &x.searcher().intel
	var found *refFound
	if v, ok := cache.get(key); ok {
		found = v.(*refFound)
	} else {
		if ctx.Err() != nil {
			return nil
		}
		var err error
		if found, err = x.findReferences(ctx, id, rs.name, rs, full, path); err != nil || (found.truncated && ctx.Err() != nil) {
			return nil
		}
		cache.put(key, found, 256+int64(len(found.hits))*200)
	}
	return &DeclUses{Files: found.files, Total: found.total, MaybeFiles: found.maybeFiles, Maybe: found.maybe,
		Truncated: found.truncated}
}

// hit is a declaration match as the answer shows it, its uses left for the search to count.
func (m nameMatch) hit() SearchHit {
	rs := m.rs
	r := &rs.names[m.row]
	d := rs.c.docs[r.doc]
	h := SearchHit{Kind: "decl", Score: m.score, Match: nameMatchNames[m.class], Matches: len(m.spans), Repo: rs.name,
		Path: d.path, Lang: d.lang, LineCount: d.lineCount(), Holder: m.holder}
	var sym Symbol
	if r.decl < 0 {
		sym = rs.symbol(r.space, false)
	} else {
		sym = rs.symbol(symRef{r.doc, 'd', r.decl}, true)
	}
	h.Symbol = &sym
	if r.nested {
		h.Inside = r.full[:strings.LastIndexByte(r.full, '.')]
	}
	var f folded
	if !r.ascii {
		f.fold(r.full)
	}
	spans := slices.Clone(m.spans)
	slices.SortFunc(spans, func(a, b [2]int) int { return cmp.Or(a[0]-b[0], a[1]-b[1]) })
	for _, s := range spans {
		i, j := r.orig(s[0], &f), r.orig(s[1], &f)
		a, b := utf16Len(r.full[:i]), utf16Len(r.full[:min(j, len(r.full))])
		if n := len(h.FullRanges); n > 0 && a <= h.FullRanges[n-1][1] {
			h.FullRanges[n-1][1] = max(h.FullRanges[n-1][1], b)
			continue
		}
		h.FullRanges = append(h.FullRanges, []int{a, b})
	}
	return h
}
