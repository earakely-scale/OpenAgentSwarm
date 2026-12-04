package index

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Bounds on one search.
const (
	// MaxSearchHits is how many hits of each kind a search ranks; past it the answer counts no more.
	MaxSearchHits = 1000
	// MaxSearchLimit is the most hits one page answers; DefaultSearchLimit is a page when limit is left out.
	MaxSearchLimit     = 50
	DefaultSearchLimit = 20
	maxQuery           = 200 // bytes of q read
	maxTerms           = 8
	maxOccur           = 500 // matches of one term counted in one text
	maxAnchors         = 3   // places shown in one hit
	maxLineShown       = 240 // bytes of a line shown, around its first match
	searchWait         = 1500 * time.Millisecond
	searchCacheSize    = 16
	searchCacheTTL     = 30 * time.Second
)

// SearchResults is one page of a swarm search's hits of one kind, ranked best first, with how many there are of each kind.
type SearchResults struct {
	Query     string         `json:"query"`
	Kind      string         `json:"kind"`
	Terms     []string       `json:"terms"`
	Hits      []SearchHit    `json:"hits"`
	Total     int            `json:"total"`
	Cursor    string         `json:"cursor,omitempty"`
	Counts    SearchCounts   `json:"counts"`
	Langs     map[string]int `json:"langs"`
	DeclKinds map[string]int `json:"decl_kinds,omitempty"`
	Holders   []HolderCount  `json:"holders,omitempty"`
	UsesLeft  int            `json:"uses_left,omitempty"`
	Repos     []SearchedRepo `json:"repos"`
	Tasks     int            `json:"tasks"`
	Posts     int            `json:"posts"`
	TookUS    int64          `json:"took_us"`
}

// SearchCounts is how many hits a query has of each kind, at most MaxSearchHits each.
type SearchCounts struct {
	Code  int `json:"code"`
	Tasks int `json:"tasks"`
	Talk  int `json:"talk"`
	Decls int `json:"decls"`
}

// SearchedRepo is one repository as the search read it.
type SearchedRepo struct {
	Name     string `json:"name"`
	Ref      string `json:"ref,omitempty"`
	Head     string `json:"head,omitempty"`
	Files    int    `json:"files"`
	Skipped  int    `json:"skipped,omitempty"`
	Building bool   `json:"building,omitempty"`
	Hits     int    `json:"hits"`
	Holders  string `json:"holders,omitempty"`
}

// SearchHit is one file, task or post that matches every term.
type SearchHit struct {
	Kind        string    `json:"kind"`
	Score       int       `json:"score"`
	Match       string    `json:"match"`
	Matches     int       `json:"matches"`
	Repo        string    `json:"repo,omitempty"`
	Path        string    `json:"path,omitempty"`
	PathRanges  [][]int   `json:"path_ranges,omitempty"`
	Lang        string    `json:"lang,omitempty"`
	LineCount   int       `json:"line_count,omitempty"`
	Task        string    `json:"task,omitempty"`
	Title       string    `json:"title,omitempty"`
	TitleRanges [][]int   `json:"title_ranges,omitempty"`
	Status      string    `json:"status,omitempty"`
	Post        int64     `json:"post,omitempty"`
	PostKind    string    `json:"post_kind,omitempty"`
	Actor       string    `json:"actor,omitempty"`
	Harness     string    `json:"harness,omitempty"`
	Decision    string    `json:"decision,omitempty"`
	Proposal    string    `json:"proposal,omitempty"`
	Time        string    `json:"time,omitempty"`
	Snippets    []Snippet `json:"snippets,omitempty"`
	Symbol      *Symbol   `json:"symbol,omitempty"`
	FullRanges  [][]int   `json:"full_ranges,omitempty"`
	Uses        *DeclUses `json:"uses,omitempty"`
	Holder      *Holder   `json:"holder,omitempty"`
}

// Snippet is a few lines of a hit around its matches.
type Snippet struct {
	Line  int           `json:"line"`
	Field string        `json:"field,omitempty"`
	Lines []SnippetLine `json:"lines"`
	Decl  *Declaration  `json:"decl,omitempty"`
}

// SnippetLine is one line of a snippet, cut to about 240 bytes around its first match, with where the terms match.
type SnippetLine struct {
	Text   string  `json:"text"`
	Ranges [][]int `json:"ranges,omitempty"`
}

// Declaration is the declaration a snippet's match is in: a Lean theorem, definition or the like, a Python function
// or class, or a Markdown section.
type Declaration struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
	Full string `json:"full,omitempty"`
	Line int    `json:"line"`
}

// SearchQuery is what a search asks: DeclKind and Holder narrow the declarations.
type SearchQuery struct {
	Q, Kind, Repo, Path, Lang, Cursor string
	DeclKind, Holder                  string
	Limit                             int
}

// badSearch is a query the search can't take, and why.
type badSearch string

func (e badSearch) Error() string { return string(e) }

// term is one word or quoted phrase of a query, folded; runs are its name-like parts, which narrow the documents to
// read; ident is a name, maybe dotted, which a declaration's full name may match.
type term struct {
	text  string
	runs  []string
	ident bool
}

// parseQuery reads a query's terms: words, and phrases in double quotes matched as written. Control characters
// separate words, invalid UTF-8 reads as U+FFFD, and only the first maxQuery bytes and maxTerms terms count.
func parseQuery(q string) []term {
	q = strings.ToValidUTF8(q, "�")
	if len(q) > maxQuery {
		q = q[:maxQuery]
		for len(q) > 0 && !utf8.ValidString(q) {
			q = q[:len(q)-1]
		}
	}
	q = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, q)
	var raw []string
	for q != "" {
		q = strings.TrimLeft(q, "  　")
		if q == "" {
			break
		}
		if q[0] == '"' {
			end := strings.IndexByte(q[1:], '"')
			if end < 0 {
				end = len(q) - 1
			}
			raw = append(raw, strings.Join(strings.Fields(q[1:1+end]), " "))
			q = q[min(len(q), end+2):]
			continue
		}
		end := strings.IndexAny(q, " \" 　")
		if end < 0 {
			end = len(q)
		}
		raw = append(raw, q[:end])
		q = q[end:]
	}
	var out []term
	seen := map[string]bool{}
	for _, w := range raw {
		f := foldString(w)
		if f == "" || seen[f] || len(out) >= maxTerms {
			continue
		}
		seen[f] = true
		t := term{text: f, ident: strings.IndexFunc(f, unicode.IsLetter) >= 0}
		for _, r := range f {
			if !isIdent(r) && r != '.' {
				t.ident = false
			}
		}
		tokens([]byte(f), func(tok []byte) { t.runs = append(t.runs, string(tok)) })
		out = append(out, t)
	}
	return out
}

// anchor is a place in a text a hit shows: its line, its best match there, and where that match starts.
type anchor struct{ line, class, at int }

// addAnchor keeps the best few places, best match first and earliest after, one per line.
func addAnchor(top []anchor, a anchor) []anchor {
	for i := range top {
		if top[i].line == a.line {
			if a.class > top[i].class {
				top[i].class, top[i].at = a.class, a.at
			}
			return sortAnchors(top)
		}
	}
	if len(top) < maxAnchors {
		return sortAnchors(append(top, a))
	}
	if last := top[len(top)-1]; a.class > last.class {
		top[len(top)-1] = a
		return sortAnchors(top)
	}
	return top
}

func sortAnchors(top []anchor) []anchor {
	slices.SortFunc(top, func(a, b anchor) int {
		if a.class != b.class {
			return b.class - a.class
		}
		return a.line - b.line
	})
	return top
}

// declNamed is the declaration whose name a match at text[i:j] on line ends, as Erdos30.card_le_h's match of
// card_le_h does, or nil.
func (d *sdoc) declNamed(line, i, j int) *decl {
	k := sort.Search(len(d.decls), func(k int) bool { return d.decls[k].head >= line })
	for ; k < len(d.decls) && d.decls[k].head == line; k++ {
		dc := &d.decls[k]
		if dc.nameAt >= 0 && dc.nameAt <= i && j == dc.nameAt+len(dc.name) && (i == dc.nameAt || d.text[i-1] == '.') {
			return dc
		}
	}
	return nil
}

// docMatch is a document that matches every term: how well, the places to show, and the names of declarations that
// matched a term by their full name, which the text doesn't spell as the term does.
type docMatch struct {
	rs    *repoSearch
	doc   *sdoc
	score int
	best  int
	count int
	top   []anchor
	names [][2]int
}

// scan finds every term in a document: each term's best match class (0 where the text has none), how many matches
// there are, and the best places.
func (d *sdoc) scan(terms []term, f *folded) ([]int, int, []anchor) {
	f.fold(d.text)
	best := make([]int, len(terms))
	count := 0
	var top []anchor
	for ti, t := range terms {
		needle := []byte(t.text)
		for i, n := 0, 0; n < maxOccur && i <= len(f.b); n++ {
			k := bytes.Index(f.b[i:], needle)
			if k < 0 {
				break
			}
			s := i + k
			oi, oj := f.orig(d.text, s, s+len(needle))
			cls := classify(d.lang, d.text, oi, oj)
			line := d.lineOf(oi)
			if cls == matchExact && d.declNamed(line, oi, oj) != nil {
				cls = matchDefinition
			}
			best[ti] = max(best[ti], cls)
			count++
			top = addAnchor(top, anchor{line, cls, oi})
			i = s + len(needle)
		}
	}
	return best, count, top
}

var langBonus = map[string]int{"lean": 60, "python": 50, "go": 50, "rust": 50, "typescript": 50, "javascript": 50,
	"c": 50, "cpp": 50, "haskell": 50, "ocaml": 50, "julia": 50, "java": 50, "ruby": 50, "shell": 40, "tex": 40,
	"markdown": 30, "toml": 20, "yaml": 20}

// swarmLangs are the languages a swarm's tags name, as erdos's lean: its code is in them, the rest is tooling.
func swarmLangs(tags []string) map[string]bool {
	out := map[string]bool{}
	for _, t := range tags {
		k := strings.ToLower(t)
		switch {
		case k == "lean4" || k == "mathlib":
			k = "lean"
		case k == "golang":
			k = "go"
		case languages[k] != "":
			k = languages[k]
		}
		if langNames[k] && k != "other" {
			out[k] = true
		}
	}
	return out
}

// rankCode finds the files of a repository under prefix that match every term, by their path or a declaration's
// name too, in any language. Each term's best match counts twice its class, and a file in one of the swarm's own
// languages one more, so its code comes first among matches of a class and never past a better class.
func rankCode(ctx context.Context, rs *repoSearch, terms []term, prefix string, own map[string]bool) []docMatch {
	if rs == nil || rs.c == nil || len(rs.c.docs) == 0 {
		return nil
	}
	// A declaration found by its full name matches its term even where the text doesn't spell it so.
	defs := make([]map[*sdoc][]int, len(terms))
	for ti, t := range terms {
		if !t.ident {
			continue
		}
		for _, e := range rs.declsNamed(t.text) {
			if defs[ti] == nil {
				defs[ti] = map[*sdoc][]int{}
			}
			d := rs.c.docs[e.ref.doc]
			defs[ti][d] = append(defs[ti][d], e.ref.decl)
		}
	}
	cand := rs.c.candidates(terms, func(ti int, into bitset) {
		for i, d := range rs.c.docs {
			if strings.Contains(d.fpath, terms[ti].text) || defs[ti][d] != nil {
				into.set(uint32(i))
			}
		}
	})
	var out []docMatch
	var f folded
	n := 0
	cand.each(func(i uint32) bool {
		if n++; n%64 == 0 && ctx.Err() != nil {
			return false
		}
		d := rs.c.docs[i]
		if prefix != "" && !strings.HasPrefix(d.path, prefix) {
			return true
		}
		best, count, top := d.scan(terms, &f)
		base := path.Base(d.fpath)
		inBase, inPath := 0, 0
		var names [][2]int
		for ti, t := range terms {
			for _, k := range defs[ti][d] {
				dc := d.decls[k]
				best[ti] = matchDefinition
				top = addAnchor(top, anchor{dc.head, matchDefinition, dc.nameAt})
				names = append(names, [2]int{dc.nameAt, dc.nameAt + len(dc.name)})
				count++
			}
			if strings.Contains(base, t.text) {
				inBase++
				// A file named for the term defines it, as Lean's ErdosSwarm/Sidon.lean is the module ErdosSwarm.Sidon.
				if strings.TrimSuffix(base, path.Ext(base)) == t.text {
					best[ti] = matchDefinition
				}
			}
			if at := strings.Index(d.fpath, t.text); at >= 0 {
				inPath++
				if best[ti] == 0 {
					best[ti] = classify(d.lang, d.fpath, at, at+len(t.text))
				}
			}
		}
		m := docMatch{rs: rs, doc: d, count: count, top: top, names: names}
		primary := 0
		for _, b := range best {
			if b == 0 {
				return true
			}
			primary += 2 * b
			m.best = max(m.best, b)
		}
		if own[d.lang] {
			primary++
		}
		sec := min(count, 50)*3 + langBonus[d.lang] + max(30-3*strings.Count(d.path, "/"), 0)
		switch {
		case inBase == len(terms):
			sec += 200
		case inBase > 0:
			sec += 120
		case inPath > 0:
			sec += 50
		}
		m.score = primary*1000 + sec
		out = append(out, m)
		return true
	})
	return out
}

var statusBonus = map[string]int{"accepted": 300, "submitted": 200, "claimed": 150, "open": 100, "needs-human": 50}

// rankTasks finds the tasks that match every term: the best matches first, then those whose title has one, then
// accepted work, then the newest.
func rankTasks(ctx context.Context, c *corpus, st *state.State, terms []term) []docMatch {
	var out []docMatch
	var f folded
	c.candidates(terms, nil).each(func(i uint32) bool {
		if i%64 == 0 && ctx.Err() != nil {
			return false
		}
		d := c.docs[i]
		tk := st.Tasks[d.task]
		if tk == nil {
			return true
		}
		best, count, top := d.scan(terms, &f)
		m := docMatch{doc: d, count: count, top: top}
		primary := 0
		for _, b := range best {
			if b == 0 {
				return true
			}
			primary += b
			m.best = max(m.best, b)
		}
		sec := statusBonus[tk.Status] + int(99*tk.CreatedAt/max(st.Entries, 1))
		title := foldString(d.text[:d.fields[0]-1])
		for _, t := range terms {
			if strings.Contains(title, t.text) {
				sec += 500
				break
			}
		}
		m.score = primary*1000 + sec
		out = append(out, m)
		return true
	})
	return out
}

var postBonus = map[string]int{"task.review": 100, "proposal.create": 100, "msg.post": 80, "task.submit": 60, "vote.cast": 40}

// rankTalk finds the posts that match every term, the best matches first and the newest after. A vote's reason
// stays out while its proposal's tally is hidden, as members' bridges hide it.
func rankTalk(ctx context.Context, c *corpus, st *state.State, terms []term) []docMatch {
	var out []docMatch
	var f folded
	c.candidates(terms, nil).each(func(i uint32) bool {
		if i%64 == 0 && ctx.Err() != nil {
			return false
		}
		d := c.docs[i]
		if p := d.post; p.kind == "vote.cast" {
			if pr := st.Proposals[p.proposal]; pr == nil || tallyHiddenUntil(st, pr) > 0 {
				return true
			}
		}
		best, count, top := d.scan(terms, &f)
		m := docMatch{doc: d, count: count, top: top}
		primary := 0
		for _, b := range best {
			if b == 0 {
				return true
			}
			primary += b
			m.best = max(m.best, b)
		}
		m.score = primary*1000 + postBonus[d.post.kind] + int(599*d.post.index/max(st.Entries, 1))
		out = append(out, m)
		return true
	})
	return out
}

func sortMatches(l []docMatch, tie func(a, b docMatch) int) []docMatch {
	slices.SortFunc(l, func(a, b docMatch) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return tie(a, b)
	})
	if len(l) > MaxSearchHits {
		l = l[:MaxSearchHits]
	}
	return l
}

// pageOf is the hits from offset, at most limit of them, and the cursor of the page after, "" when there is none.
func pageOf[T any](list []T, offset, limit int) ([]T, string) {
	page := list[min(offset, len(list)):min(offset+limit, len(list))]
	if offset+limit < len(list) {
		return page, strconv.Itoa(offset + limit)
	}
	return page, ""
}

// ranked is a query's hits of every kind, kept a while for its next page: the declarations of the kind and holder it
// asks, and as many as match before those filters, with the counts a reader filters by.
type ranked struct {
	key               string
	at                time.Time
	code, tasks, talk []docMatch
	langs             map[string]int
	repoHits          map[string]int
	decls             []nameMatch
	declTotal         int
	declKinds         map[string]int
	holders           []HolderCount
	held              map[string]string
}

func (ss *swarmSearch) cachedRank(key string) *ranked {
	ss.cacheMu.Lock()
	defer ss.cacheMu.Unlock()
	for _, r := range ss.cache {
		if r.key == key && time.Since(r.at) < searchCacheTTL {
			return r
		}
	}
	return nil
}

func (ss *swarmSearch) keep(r *ranked) {
	ss.cacheMu.Lock()
	defer ss.cacheMu.Unlock()
	ss.cache = append(ss.cache, r)
	if len(ss.cache) > searchCacheSize {
		ss.cache = ss.cache[len(ss.cache)-searchCacheSize:]
	}
}

// Search finds a query's terms in a swarm: its repositories' files at their reviewed heads, its tasks, and what its
// members wrote. Every term must match, case and accents aside.
func (x *Index) Search(ctx context.Context, id string, sq SearchQuery) (SearchResults, error) {
	began := time.Now()
	kind := cmp.Or(sq.Kind, "code")
	if kind != "code" && kind != "tasks" && kind != "talk" && kind != "decls" {
		return SearchResults{}, badSearch("kind is code, tasks, talk or decls")
	}
	if sq.DeclKind != "" && !declKinds[sq.DeclKind] {
		return SearchResults{}, badSearch("decl_kind is a kind of declaration: theorem, lemma, def, abbrev, instance, structure, class, inductive, axiom, opaque, example, irreducible_def, alias or namespace")
	}
	if len(sq.Holder) > maxHolder || !utf8.ValidString(sq.Holder) || strings.IndexFunc(sq.Holder, unicode.IsControl) >= 0 {
		return SearchResults{}, badSearch("holder is an agent's id, at most 200 bytes")
	}
	if sq.Lang != "" && !langNames[sq.Lang] {
		return SearchResults{}, badSearch("lang is a language the search knows, as an answer's langs name them")
	}
	prefix := strings.TrimLeft(sq.Path, "/")
	if len(prefix) > 1024 || strings.ContainsAny(prefix, "\x00\n") {
		return SearchResults{}, badSearch("path is the start of a path in the repository")
	}
	offset := 0
	if sq.Cursor != "" {
		n, err := strconv.Atoi(sq.Cursor)
		if err != nil || n < 0 || n > MaxSearchHits || strconv.Itoa(n) != sq.Cursor {
			return SearchResults{}, badSearch("cursor is one a previous page gave")
		}
		offset = n
	}
	limit := sq.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	limit = min(limit, MaxSearchLimit)
	terms := parseQuery(sq.Q)
	if len(terms) == 0 {
		return SearchResults{}, badSearch("q needs a word to find")
	}
	st := x.state(id)
	if st == nil || st.SwarmID == "" {
		return SearchResults{}, ErrNotFound
	}
	names := make([]string, 0, len(st.Repos))
	for n := range st.Repos {
		if sq.Repo == "" || n == sq.Repo {
			names = append(names, n)
		}
	}
	if sq.Repo != "" && len(names) == 0 {
		return SearchResults{}, ErrNotFound
	}
	sort.Strings(names)
	s := x.searcher()
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		return SearchResults{}, ctx.Err()
	}
	defer func() { <-s.sem }()

	out := SearchResults{Query: sq.Q, Kind: kind, Hits: []SearchHit{}, Repos: []SearchedRepo{}, Langs: map[string]int{}}
	for _, t := range terms {
		out.Terms = append(out.Terms, t.text)
	}
	repos := make([]*repoSearch, len(names))
	nts := nameTerms(sq.Q)
	key := strings.Join(out.Terms, "\x00") + "\x01" + sq.Repo + "\x01" + prefix + "\x01" + sq.Lang + "\x01" + sq.DeclKind +
		"\x01" + sq.Holder
	for i, n := range names {
		rs, building := x.codeIndex(ctx, id, n, searchWait)
		repos[i] = rs
		r := SearchedRepo{Name: n, Head: st.Repos[n].Head, Building: building}
		if rs != nil {
			r.Ref, r.Files, r.Skipped = rs.head, rs.files, rs.skipped
			key += "\x01" + rs.head + "\x01" + x.heldState(id, n)
		}
		out.Repos = append(out.Repos, r)
	}
	ti, tst, tk, ok := x.textIndexOf(id)
	if !ok {
		return SearchResults{}, ErrNotFound
	}
	st = tst
	key += "\x01" + strconv.FormatInt(ti.version, 10)
	ss := s.of(id)
	rk := ss.cachedRank(key)
	if rk == nil {
		rk = &ranked{key: key, at: time.Now(), langs: map[string]int{}, repoHits: map[string]int{}, held: map[string]string{}}
		own := swarmLangs(st.Tags)
		// The languages count every file that matches, so a page filtered to one still offers the others.
		var decls []nameMatch
		for i, rs := range repos {
			for _, m := range rankCode(ctx, rs, terms, prefix, own) {
				rk.langs[m.doc.lang]++
				if sq.Lang == "" || m.doc.lang == sq.Lang {
					rk.code = append(rk.code, m)
				}
			}
			ms := rankNames(ctx, rs, nts, prefix, sq.Lang, own)
			if rs != nil {
				rk.held[names[i]] = x.heldNames(id, names[i], rs, ms)
			}
			decls = append(decls, ms...)
		}
		rk.declTotal = min(len(decls), MaxSearchHits)
		decls, rk.declKinds, rk.holders = filterNames(decls, sq.DeclKind, sq.Holder)
		rk.decls = sortNames(decls)
		rk.code = sortMatches(rk.code, func(a, b docMatch) int {
			return cmp.Or(cmp.Compare(a.doc.repo, b.doc.repo), cmp.Compare(a.doc.path, b.doc.path))
		})
		rk.tasks = sortMatches(rankTasks(ctx, ti.tasks, st, terms), func(a, b docMatch) int {
			return cmp.Compare(st.Tasks[b.doc.task].CreatedAt, st.Tasks[a.doc.task].CreatedAt)
		})
		rk.talk = sortMatches(rankTalk(ctx, ti.talk, st, terms), func(a, b docMatch) int {
			return cmp.Compare(b.doc.post.index, a.doc.post.index)
		})
		for _, m := range rk.code {
			rk.repoHits[m.doc.repo]++
		}
		if err := ctx.Err(); err != nil {
			return SearchResults{}, err
		}
		ss.keep(rk)
	}
	for i := range out.Repos {
		out.Repos[i].Hits = rk.repoHits[out.Repos[i].Name]
	}
	out.Langs = rk.langs
	out.Counts = SearchCounts{Code: len(rk.code), Tasks: len(rk.tasks), Talk: len(rk.talk), Decls: rk.declTotal}
	out.Tasks, out.Posts = len(ti.tasks.docs), len(ti.talk.docs)
	if kind == "decls" {
		out.DeclKinds, out.Holders = rk.declKinds, rk.holders
		for i := range out.Repos {
			out.Repos[i].Holders = rk.held[out.Repos[i].Name]
		}
		out.Total = len(rk.decls)
		page, next := pageOf(rk.decls, offset, limit)
		// Each declaration's uses, as long as the search may spend on them: the rest are left to the next ask.
		uctx, cancel := context.WithDeadline(ctx, began.Add(usesWait))
		defer cancel()
		for _, m := range page {
			h := m.hit()
			if r := &m.rs.names[m.row]; r.decl >= 0 {
				if h.Uses = x.declUses(uctx, id, m.rs, r.full, h.Path); h.Uses == nil {
					out.UsesLeft++
				}
			}
			out.Hits = append(out.Hits, h)
		}
		out.Cursor = next
		out.TookUS = time.Since(began).Microseconds()
		return out, nil
	}
	list := map[string][]docMatch{"code": rk.code, "tasks": rk.tasks, "talk": rk.talk}[kind]
	out.Total = len(list)
	page, next := pageOf(list, offset, limit)
	var f folded
	for _, m := range page {
		out.Hits = append(out.Hits, m.hit(kind, terms, st, tk, &f))
	}
	out.Cursor = next
	out.TookUS = time.Since(began).Microseconds()
	return out, nil
}

// hit is a match as the answer shows it.
func (m docMatch) hit(kind string, terms []term, st *state.State, tk ticks, f *folded) SearchHit {
	d := m.doc
	h := SearchHit{Kind: map[string]string{"code": "code", "tasks": "task", "talk": "talk"}[kind], Score: m.score,
		Match: matchNames[m.best], Matches: m.count}
	switch kind {
	case "code":
		h.Repo, h.Lang, h.LineCount = d.repo, d.lang, d.lineCount()
		h.Path, h.PathRanges = shownLine(d.path, terms, f, len(d.path), nil)
		for _, sp := range d.spans(m.top) {
			var dc *Declaration
			if e := sp.decl; e != nil {
				dc = &Declaration{Kind: e.kind, Name: e.name, Full: e.full, Line: e.head}
			}
			h.Snippets = append(h.Snippets, d.snippet(sp.from, sp.to, terms, f, dc, m.names))
		}
	case "tasks":
		tk := st.Tasks[d.task]
		h.Task, h.Status = d.task, tk.Status
		h.Title, h.TitleRanges = shownLine(d.text[:d.fields[0]-1], terms, f, maxLineShown, nil)
		for _, a := range m.top {
			if a.at < d.fields[0] {
				continue
			}
			field, start := "body", d.fields[0]
			if a.at >= d.fields[2] {
				field, start = "summary", d.fields[2]
			} else if a.at >= d.fields[1] {
				field, start = "criteria", d.fields[1]
			}
			sn := d.snippet(a.line, a.line, terms, f, nil, nil)
			sn.Field, sn.Line = field, a.line-d.lineOf(start)+1
			h.Snippets = append(h.Snippets, sn)
			if len(h.Snippets) == 2 {
				break
			}
		}
	case "talk":
		p := d.post
		h.Post, h.PostKind, h.Actor, h.Harness, h.Task, h.Proposal, h.Time = p.index, p.kind, p.actor, p.harness, p.task,
			p.proposal, tk.at(p.index)
		if p.kind == "task.review" {
			h.Decision = p.decision
		}
		if t := st.Tasks[p.task]; t != nil {
			h.Title, h.Status = clip(t.Title, 200), t.Status
		}
		for _, a := range m.top {
			h.Snippets = append(h.Snippets, d.snippet(a.line, a.line, terms, f, nil, nil))
			if len(h.Snippets) == 2 {
				break
			}
		}
		slices.SortFunc(h.Snippets, func(a, b Snippet) int { return a.Line - b.Line })
	}
	return h
}

// span is lines from to to of a file that a hit shows, all in one declaration or none, around anchors on lines line to
// last; rank is its best anchor's place among the hit's.
type span struct {
	from, to, line, last, rank int
	decl                       *decl
}

// spans are the lines a hit shows around its anchors, a line either side of each kept within the declaration the
// anchor is in: anchors in one declaration whose lines meet show as one span, and no line shows twice. They come in
// the order of their best anchors.
func (d *sdoc) spans(top []anchor) []span {
	var out []span
	for rank, a := range top {
		sp := span{from: max(a.line-1, 1), to: min(a.line+1, d.lineCount()), line: a.line, last: a.line, rank: rank,
			decl: enclosing(d.decls, a.line)}
		if e := sp.decl; e != nil {
			sp.from, sp.to = max(sp.from, e.line), min(sp.to, e.end)
		}
		out = append(out, sp)
	}
	slices.SortFunc(out, func(a, b span) int { return a.line - b.line })
	var merged []span
	for _, sp := range out {
		n := len(merged)
		if n > 0 && sp.decl == merged[n-1].decl && sp.from <= merged[n-1].to+1 {
			cur := &merged[n-1]
			cur.to, cur.last, cur.rank = max(cur.to, sp.to), sp.last, min(cur.rank, sp.rank)
			continue
		}
		if n > 0 && sp.from <= merged[n-1].to {
			cur := &merged[n-1]
			cur.to = min(cur.to, max(cur.last, sp.from-1))
			sp.from = max(sp.from, cur.to+1)
		}
		merged = append(merged, sp)
	}
	slices.SortFunc(merged, func(a, b span) int { return a.rank - b.rank })
	return merged
}

// snippet is lines from to to of a document, each with where the terms match in it and where names, spans of the
// document's bytes, fall in it.
func (d *sdoc) snippet(from, to int, terms []term, f *folded, dc *Declaration, names [][2]int) Snippet {
	sn := Snippet{Line: from, Decl: dc}
	for n := from; n <= to; n++ {
		text, at := d.line(n)
		var extra [][2]int
		for _, nm := range names {
			if nm[0] >= at && nm[1] <= at+len(text) {
				extra = append(extra, [2]int{nm[0] - at, nm[1] - at})
			}
		}
		shown, ranges := shownLine(text, terms, f, maxLineShown, extra)
		sn.Lines = append(sn.Lines, SnippetLine{Text: shown, Ranges: ranges})
	}
	return sn
}

// shownLine is a line as a hit shows it, cut to about room bytes around its first match at words where it can be, and
// where each term matches in it, and the extra spans, in UTF-16 code units as JavaScript counts them.
func shownLine(text string, terms []term, f *folded, room int, extra [][2]int) (string, [][]int) {
	f.fold(text)
	type span struct{ i, j int }
	var spans []span
	for _, e := range extra {
		spans = append(spans, span{e[0], e[1]})
	}
	for _, t := range terms {
		needle := []byte(t.text)
		for i, n := 0, 0; n < 64 && i <= len(f.b); n++ {
			k := bytes.Index(f.b[i:], needle)
			if k < 0 {
				break
			}
			oi, oj := f.orig(text, i+k, i+k+len(needle))
			spans = append(spans, span{oi, oj})
			i += k + max(len(needle), 1)
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return cmp.Or(a.i-b.i, a.j-b.j) })
	var merged []span
	for _, s := range spans {
		if n := len(merged); n > 0 && s.i <= merged[n-1].j {
			merged[n-1].j = max(merged[n-1].j, s.j)
			continue
		}
		merged = append(merged, s)
	}
	from, to := 0, len(text)
	if len(text) > room {
		if len(merged) > 0 {
			from = max(merged[0].i-room/4, 0)
		}
		to = min(from+room, len(text))
		from = max(min(from, to-room), 0)
		for from > 0 && !utf8.RuneStart(text[from]) {
			from--
		}
		for to < len(text) && !utf8.RuneStart(text[to]) {
			to++
		}
		// At a word where one ends near the cut, and never past the first match.
		if sp := strings.IndexByte(text[from:min(from+16, len(text))], ' '); from > 0 && sp >= 0 &&
			(len(merged) == 0 || from+sp+1 <= merged[0].i) {
			from += sp + 1
		}
		if sp := strings.LastIndexByte(text[max(to-16, from):to], ' '); to < len(text) && sp >= 0 {
			to = max(to-16, from) + sp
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
	var ranges [][]int
	for _, s := range merged {
		i, j := max(s.i, from), min(s.j, to)
		if i >= j {
			continue
		}
		a := lead + utf16Len(text[from:i])
		ranges = append(ranges, []int{a, a + utf16Len(text[i:j])})
	}
	return shown, ranges
}

// serveSearch answers GET /v1/swarms/{id}/search.
func (x *Index) serveSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			http.Error(w, "limit is a number of hits from 1", http.StatusBadRequest)
			return
		}
		limit = n
	}
	ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
	defer cancel()
	res, err := x.Search(ctx, r.PathValue("id"), SearchQuery{Q: q.Get("q"), Kind: q.Get("kind"), Repo: q.Get("repo"),
		Path: q.Get("path"), Lang: q.Get("lang"), Cursor: q.Get("cursor"), DeclKind: q.Get("decl_kind"),
		Holder: q.Get("holder"), Limit: limit})
	var bad badSearch
	switch {
	case errors.As(err, &bad):
		http.Error(w, bad.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not in this index", http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, "the index couldn't finish the search in time", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=5")
	if res.UsesLeft > 0 {
		w.Header().Set("Cache-Control", "public, max-age=1")
	}
	w.Header().Set("Server-Timing", "search;dur="+strconv.FormatFloat(float64(res.TookUS)/1000, 'f', 2, 64))
	json.NewEncoder(w).Encode(res)
}
