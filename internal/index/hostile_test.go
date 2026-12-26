package index

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// hostileSlow is how much longer the bounds are under the race detector, which makes the slowest of this work some 100
// times slower on a slow runner, inside the bounds' own room; hostileFat is how much more it allocates, as its
// sync.Pool drops what regexp keeps there. The bounds hold for the index as it runs.
func hostileSlow() time.Duration {
	if raceDetector {
		return 40
	}
	return 1
}

// hostileView bounds one code view of a hostile file: about nine times what the slowest takes on a fast machine, so a
// slow runner passes, and under the 5 s and more that the quadratic reads it guards against took.
const hostileView = 3 * time.Second

func hostileFat() uint64 {
	if raceDetector {
		return 32
	}
	return 1
}

// fill is head, then line again and again up to the most of a file the index reads, then tail.
func fill(head, line, tail string) string {
	var b strings.Builder
	b.WriteString(head)
	for b.Len()+len(line)+len(tail) <= MaxBlob {
		b.WriteString(line)
	}
	b.WriteString(tail)
	return b.String()
}

// measured runs f and says how long it took and how many bytes it allocated.
func measured(f func()) (time.Duration, uint64) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	began := time.Now()
	f()
	took := time.Since(began)
	runtime.ReadMemStats(&after)
	return took, after.TotalAlloc - before.TotalAlloc
}

// hostileOutlines are files a member could get accepted that cost the old outline quadratic time: Lean namespaces
// nested a part a line, namespaces of 250 parts a line, the two with declarations inside, and Python imports whose
// brackets or backslashes never close.
func hostileOutlines() map[string]struct{ lang, text string } {
	deep := "namespace " + strings.Repeat("a.", 249) + "a\n"
	var decls strings.Builder
	for range 4 {
		decls.WriteString(deep)
	}
	for i := 0; decls.Len() < MaxBlob-200; i++ {
		fmt.Fprintf(&decls, "theorem t%d : a%d := b%d\n", i, i, i)
	}
	var nestedDecls strings.Builder
	for nestedDecls.Len() < MaxBlob/2 {
		nestedDecls.WriteString("namespace a\n")
	}
	for i := 0; nestedDecls.Len() < MaxBlob-200; i++ {
		fmt.Fprintf(&nestedDecls, "theorem t%d : True := trivial\n", i)
	}
	return map[string]struct{ lang, text string }{
		"namespaces a part a line":     {"lean", fill("", "namespace a\n", "")},
		"namespaces of 250 parts":      {"lean", fill("", deep, "")},
		"declarations 1,000 parts in":  {"lean", decls.String()},
		"declarations 20,000 parts in": {"lean", nestedDecls.String()},
		"sections of 250 parts":        {"lean", fill("", "section "+strings.Repeat("a.", 249)+"a\nopen B\n", "")},
		"imports a bracket opens":      {"python", fill("", "from a import (\n", "")},
		"imports a backslash carries":  {"python", fill("", "import a \\\n", "")},
		"imports past the most read":   {"python", fill("", "import a\n", "")},
		"opens on one long line":       {"lean", fill("", "open ", "\n")},
		"functions nested 700 deep": {"python", func() string {
			var b strings.Builder
			b.WriteString("def " + strings.Repeat("f", 100000) + "():\n")
			for i := 1; b.Len() < MaxBlob/2; i++ {
				b.WriteString(strings.Repeat(" ", i) + "def g():\n")
			}
			return b.String()
		}()},
	}
}

// TestOutlinesHoldUpOnHostileFiles reads each hostile file at the most the index reads of one: each outline takes
// milliseconds, allocates a few times the file, and holds a few times the file, so the search keeps it rather than
// reading it again at every head.
func TestOutlinesHoldUpOnHostileFiles(t *testing.T) {
	for name, c := range hostileOutlines() {
		starts := lineStarts(c.text)
		var d sdoc
		took, alloc := measured(func() { d.decls, d.scopes = outline(c.lang, c.text, starts) })
		d.text, d.starts = c.text, starts
		t.Logf("%s: %d bytes in %v, %d KiB allocated, %d KiB held, %d scopes, %d declarations", name, len(c.text), took,
			alloc>>10, d.held()>>10, len(d.scopes), len(d.decls))
		if took > hostileSlow()*200*time.Millisecond || alloc > hostileFat()*32<<20 || d.held() > 16*int64(len(c.text)) {
			t.Errorf("%s: %v, %d bytes allocated, %d held", name, took, alloc, d.held())
		}
	}
}

// TestSearchReadsHostileFilesInTime reads a repository of hostile files as the search's background read does: it
// keeps every one, in seconds.
func TestSearchReadsHostileFilesInTime(t *testing.T) {
	files := map[string]string{}
	for i, c := range []string{fill("", "namespace a\n", ""), fill("", "namespace "+strings.Repeat("a.", 249)+"a\n", "")} {
		for k := range 4 {
			files[fmt.Sprintf("H%d_%d.lean", i, k)] = c + strings.Repeat("\n", k)
		}
	}
	files["I.py"] = fill("", "from a import (\n", "")
	mirror, sha := commitFiles(t, t.TempDir(), files)
	var rs *repoSearch
	took, _ := measured(func() { rs = readTestRepo(t, mirror, sha, nil) })
	if rs.files != len(files) || rs.skipped != 0 || took > hostileSlow()*5*time.Second {
		t.Errorf("%d of %d files kept, %d skipped, in %v", rs.files, len(files), rs.skipped, took)
	}
}

// TestOutlineReadsNamespacesWithinBounds reads names nested deeper than maxNesting, or under a namespace whose full
// name passes maxSpaceName, in the namespace around them, while every end still closes its namespace.
func TestOutlineReadsNamespacesWithinBounds(t *testing.T) {
	var b strings.Builder
	for i := range 40 {
		fmt.Fprintf(&b, "namespace N%d\n", i)
	}
	b.WriteString("theorem deep : True := trivial\n")
	for i := 39; i >= 0; i-- {
		fmt.Fprintf(&b, "end N%d\n", i)
	}
	b.WriteString("namespace Long" + strings.Repeat("x", maxSpaceName) + "\ntheorem inLong : True := trivial\nend Long\n")
	b.WriteString("namespace A.B\nsection " + strings.Repeat("s.", 99) + "s\nopen C\ntheorem inSection : True := trivial\n")
	b.WriteString("end " + strings.Repeat("s.", 99) + "s\ntheorem afterSection : True := trivial\nend A.B\ntheorem top : True := trivial\n")
	text := b.String()
	decls, scopes := outline("lean", text, lineStarts(text))
	full := map[string]string{}
	for _, d := range decls {
		full[d.name] = d.full
	}
	var parts []string
	for i := range maxNesting {
		parts = append(parts, fmt.Sprintf("N%d", i))
	}
	want := map[string]string{"deep": strings.Join(parts, ".") + ".deep", "inLong": "inLong", "inSection": "A.B.inSection",
		"afterSection": "A.B.afterSection", "top": "top"}
	if !reflect.DeepEqual(full, want) {
		t.Errorf("full names %v, want %v", full, want)
	}
	spaces := 0
	for _, s := range scopes {
		switch s.kind {
		case scopeNamespace:
			spaces++
			if s.line > maxNesting+1 && s.name != "A.B" {
				t.Errorf("namespace %q read past the bounds", s.name)
			}
		case scopeOpen:
			if s.ns != "A.B" || s.end != strings.Count(text[:strings.Index(text, "end s.")], "\n")+1 {
				t.Errorf("open C in %q holds through line %d, not its section's end", s.ns, s.end)
			}
		}
	}
	if spaces != maxNesting+1 {
		t.Errorf("%d namespaces read, want %d", spaces, maxNesting+1)
	}
	py := "def " + strings.Repeat("a", 300) + "():\n  def " + strings.Repeat("b", 300) + "():\n    def c():\n      pass\n" +
		"import os  # (for paths\nimport sys\n"
	pd, ps := outline("python", py, lineStarts(py))
	if len(pd) != 3 || len(pd[2].full) > maxSpaceName+len("…") || !strings.HasPrefix(pd[2].full, pd[1].full[:maxSpaceName]) {
		t.Errorf("python full names %q", []string{pd[0].full, pd[1].full, pd[2].full})
	}
	if len(ps) != 2 || ps[1].name != "sys" {
		t.Errorf("an import after one whose comment opens a bracket: %+v", ps)
	}
}

// hostileCode are files whose code views cost the old index seconds to minutes and gigabytes: names read under 2,000
// opens or a 20,000-name variable, declarations under 2,000 opens or 1,000 namespace parts deep, binders that never
// close, a dotted name of 128,000 parts, quoted parts that never close, and Python's like of them.
var hostileCode = sync.OnceValue(func() map[string]struct{ lang, text string } {
	var opens strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&opens, "open N%d\n", i)
	}
	var names strings.Builder
	names.WriteString(opens.String())
	for i := 0; names.Len() < MaxBlob-20; i++ {
		fmt.Fprintf(&names, "x%d\n", i)
	}
	check := "namespace Foo\ntheorem bar : True := trivial\nend Foo\n" + strings.Repeat("open Foo\n", 2000)
	check = fill(check, "#check bar\n", "")
	var decls strings.Builder
	decls.WriteString(opens.String())
	for i := 0; decls.Len() < MaxBlob-200; i++ {
		fmt.Fprintf(&decls, "theorem t%d : a%d b%d c%d := d%d\n", i, i, i, i, i)
	}
	var deep strings.Builder
	for range 4 {
		deep.WriteString("namespace " + strings.Repeat("a.", 249) + "a\n")
	}
	for i := 0; deep.Len() < MaxBlob-200; i++ {
		fmt.Fprintf(&deep, "theorem t%d : a%d b%d := c%d\n", i, i, i, i)
	}
	var vars strings.Builder
	vars.WriteString("variable (" + strings.Repeat("v ", 20000) + ": Nat)\n")
	for i := 0; vars.Len() < MaxBlob-20; i++ {
		fmt.Fprintf(&vars, "open X in\ny%d\n", i)
	}
	var py strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&py, "import m%d\n", i)
	}
	for i := range 5000 {
		fmt.Fprintf(&py, "def f%d(): pass\n", i)
	}
	for i := 0; py.Len() < MaxBlob-20; i++ {
		fmt.Fprintf(&py, "x%d\n", i)
	}
	by := "theorem t : True := by\n  "
	return map[string]struct{ lang, text string }{
		"names under 2,000 opens":          {"lean", names.String()},
		"uses under 2,000 opens":           {"lean", check},
		"declarations under 2,000 opens":   {"lean", decls.String()},
		"declarations 1,000 parts deep":    {"lean", deep.String()},
		"names under a 20,000-name binder": {"lean", vars.String()},
		"fun binders that never close":     {"lean", fill(by+"exact ", "fun ", "\n")},
		"intro on one long line":           {"lean", fill(by, "intro ", "\n")},
		"obtain on one long line":          {"lean", fill(by, "obtain ", "\n")},
		"let binders that never close":     {"lean", fill(by, "let f ( ", "\n")},
		"a name of 128,000 parts":          {"lean", fill("theorem t : True := ", "a.", "b\n")},
		"quoted parts that never close":    {"lean", fill("theorem t : True := ", "«a ", "")},
		"python names under 2,000 imports": {"python", py.String()},
		"python for loops that never end":  {"python", fill("def f():\n  x = [", "for ", "]\n")},
	}
})

func hostileRepo(name, lang, text string) (*repoSearch, string) {
	p := strings.NewReplacer(" ", "_", ",", "").Replace(name) + map[string]string{"lean": ".lean", "python": ".py"}[lang]
	d := &sdoc{text: text, starts: lineStarts(text), lang: lang, repo: "lib", path: p}
	d.decls, d.scopes = outline(lang, d.text, d.starts)
	rs := &repoSearch{name: "lib", head: "h", c: buildCorpus([]*sdoc{d})}
	rs.defs = defsOf(rs.c.docs)
	rs.buildIntel()
	return rs, p
}

// TestCodeViewsHoldUpOnHostileFiles answers each hostile file's outline and links, a definition on its longest line
// and its first declaration's references, each within hostileView and a bounded allocation, and the file's
// answer a second time from what the first kept.
func TestCodeViewsHoldUpOnHostileFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("reads a dozen large files")
	}
	for name, c := range hostileCode() {
		rs, p := hostileRepo(name, c.lang, c.text)
		x := &Index{}
		var s Symbols
		var err error
		took, alloc := measured(func() { s, err = x.symbolsIn(context.Background(), "s", "lib", rs, false, p) })
		t.Logf("%s: %v, %d MiB allocated, %d uses, truncated %v", name, took, alloc>>20, len(s.Uses), s.Truncated)
		if err != nil || took > hostileSlow()*hostileView || alloc > hostileFat()*512<<20 {
			t.Errorf("%s: %v in %v, %d bytes allocated", name, err, took, alloc)
		}
		again, err := x.symbolsIn(context.Background(), "s", "lib", rs, false, p)
		if err != nil || !reflect.DeepEqual(again, s) {
			t.Errorf("%s: the second answer differs: %v", name, err)
		}
		d := rs.c.docs[0]
		longest, at := 0, 1
		for k := 1; k <= d.lineCount(); k++ {
			if l, _ := d.line(k); len(l) > longest {
				longest, at = len(l), k
			}
		}
		took, alloc = measured(func() {
			_, err = x.definitionIn(context.Background(), "lib", rs, false, "a", p, at)
		})
		if err != nil || took > hostileSlow()*hostileView || alloc > hostileFat()*512<<20 {
			t.Errorf("%s: a definition on line %d: %v in %v, %d bytes allocated", name, at, err, took, alloc)
		}
		if len(d.decls) > 0 && d.decls[0].full != "" {
			took, alloc = measured(func() {
				_, err = x.referencesIn(context.Background(), "s", "lib", rs, false, d.decls[0].full, "", 0, 10)
			})
			if err != nil || took > hostileSlow()*hostileView || alloc > hostileFat()*512<<20 {
				t.Errorf("%s: references of %s: %v in %v, %d bytes allocated", name, d.decls[0].full, err, took, alloc)
			}
		}
	}
}

// TestSymbolsGiveUpAtTheirDeadline stops reading a file's names as soon as the request ends, keeps nothing of what it
// read, and answers in full the next request that waits long enough.
func TestSymbolsGiveUpAtTheirDeadline(t *testing.T) {
	c := hostileCode()["intro on one long line"]
	rs, p := hostileRepo("intro", c.lang, c.text)
	x := &Index{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := x.symbolsIn(ctx, "s", "lib", rs, false, p)
		done <- err
	}()
	time.Sleep(hostileSlow() * 50 * time.Millisecond) // into its read, which takes some six times that
	cancel()
	ended := time.Now()
	if err := <-done; !errors.Is(err, context.Canceled) || time.Since(ended) > hostileSlow()*100*time.Millisecond {
		t.Fatalf("a request that ends: %v %v after", err, time.Since(ended))
	}
	if n := len(x.searcher().intel.items); n != 0 {
		t.Errorf("%d answers kept from a read its request gave up", n)
	}
	s, err := x.symbolsIn(context.Background(), "s", "lib", rs, false, p)
	if err != nil || !s.Truncated {
		t.Errorf("the next request: %v, truncated %v", err, s.Truncated)
	}
}

// TestSymbolsShareOneRead answers requests for a file being read from that one read: six at once allocate about what
// one does. A request still waiting when the one reading gives up reads the file itself.
func TestSymbolsShareOneRead(t *testing.T) {
	c := hostileCode()["names under 2,000 opens"]
	rs, p := hostileRepo("names", c.lang, c.text)
	var one Symbols
	_, alone := measured(func() { one, _ = (&Index{}).symbolsIn(context.Background(), "s", "lib", rs, false, p) })
	x := &Index{}
	answers := make([]Symbols, 6)
	errs := make([]error, 6)
	_, together := measured(func() {
		var wg sync.WaitGroup
		for i := range answers {
			wg.Go(func() { answers[i], errs[i] = x.symbolsIn(context.Background(), "s", "lib", rs, false, p) })
		}
		wg.Wait()
	})
	t.Logf("one request allocates %d MiB, six at once %d MiB", alone>>20, together>>20)
	for i := range answers {
		if errs[i] != nil || !reflect.DeepEqual(answers[i], one) {
			t.Fatalf("request %d: %v", i, errs[i])
		}
	}
	if together > 2*alone {
		t.Errorf("six requests at once allocate %d bytes, one alone %d", together, alone)
	}

	x = &Index{}
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := x.symbolsIn(short, "s", "lib", rs, false, p)
		done <- err
	}()
	s := x.searcher()
	for waited := 0; ; waited++ {
		s.flightMu.Lock()
		n := len(s.flights)
		s.flightMu.Unlock()
		if n > 0 || waited > 1000 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	got, err := x.symbolsIn(context.Background(), "s", "lib", rs, false, p)
	if err != nil || !reflect.DeepEqual(got, one) {
		t.Errorf("the request left waiting: %v", err)
	}
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the request that gave up: %v", err)
	}
}

// TestRankingsKeepNoMoreThanTheyRank: a query that matches every post ranks many thousands of them, each with the
// places it shows. The ranking the search caches for its next pages holds the best MaxSearchHits alone: a slice of the
// sorted matches kept the rest, and their places, as long as the cache kept the ranking (67 MB after a crawl of
// erdos's searches), and the cache kept a ranking past its time until 16 newer ones pushed it out.
func TestRankingsKeepNoMoreThanTheyRank(t *testing.T) {
	var posts []*postDocText
	for i := range 3 * MaxSearchHits {
		posts = append(posts, &postDocText{text: fmt.Sprintf("the lemma %d and the bound", i),
			post: postDoc{index: int64(i), kind: "msg.post", actor: "a"}})
	}
	st := &state.State{SwarmID: "s", Entries: int64(len(posts))}
	ti := buildText(1, st, posts)
	terms := parseQuery("the")
	all := rankTalk(context.Background(), ti.talk, st, terms)
	if len(all) != len(posts) {
		t.Fatalf("ranked %d posts of %d", len(all), len(posts))
	}
	kept := sortMatches(all, func(a, b docMatch) int { return 0 })
	if len(kept) != MaxSearchHits || cap(kept) > MaxSearchHits*5/4 {
		t.Errorf("a ranking keeps %d matches and holds room for %d of the %d ranked", len(kept), cap(kept), len(all))
	}
	names := make([]nameMatch, 3*MaxSearchHits)
	rs := &repoSearch{c: &corpus{docs: []*sdoc{{path: "a.lean"}}}, names: []nameRow{{full: "a"}}}
	for i := range names {
		names[i] = nameMatch{rs: rs, spans: [][2]int{{0, 1}}}
	}
	if got := sortNames(names); len(got) != MaxSearchHits || cap(got) > MaxSearchHits*5/4 {
		t.Errorf("a declarations ranking holds room for %d of the %d ranked", cap(got), len(names))
	}

	ss := &swarmSearch{}
	old := &ranked{key: "old", at: time.Now().Add(-searchCacheTTL)}
	ss.keep(old)
	ss.keep(&ranked{key: "new", at: time.Now()})
	if len(ss.cache) != 1 || ss.cache[0].key != "new" {
		t.Errorf("a ranking past its time stays cached: %d kept", len(ss.cache))
	}
	for i := range 2 * searchCacheSize {
		ss.keep(&ranked{key: fmt.Sprint(i), at: time.Now()})
	}
	if len(ss.cache) != searchCacheSize {
		t.Errorf("%d rankings cached", len(ss.cache))
	}
}

// TestNamespaceLinksShareTheirTargets reads a file naming Root.Sub.g again and again, where every file of the
// repository opens namespace Root: each use links Root to every command that opens it. That list was copied for each
// use, 160 MB for one file, all of it kept with the file's answer in a cache that counted 48 bytes a link. A file reads
// each namespace's list once, and the cache counts what the answer holds.
func TestNamespaceLinksShareTheirTargets(t *testing.T) {
	var docs []*sdoc
	add := func(path, text string) {
		d := &sdoc{text: text, starts: lineStarts(text), lang: "lean", repo: "lib", path: path}
		d.decls, d.scopes = outline("lean", d.text, d.starts)
		docs = append(docs, d)
	}
	for i := range 2000 {
		add(fmt.Sprintf("Root/F%d.lean", i), fmt.Sprintf("namespace Root\ntheorem f%d : True := trivial\nend Root\n", i))
	}
	add("Root/Sub.lean", "namespace Root.Sub\ntheorem g : True := trivial\nend Root.Sub\n")
	add("Uses.lean", fill("", "example : True := Root.Sub.g\n", ""))
	rs := &repoSearch{name: "lib", head: "h", c: buildCorpus(docs)}
	rs.defs = defsOf(rs.c.docs)
	rs.buildIntel()
	di := int32(len(docs) - 1)

	var fi *fileIntel
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	took, alloc := measured(func() {
		var err error
		if fi, err = readIntel(context.Background(), rs, di); err != nil {
			t.Fatal(err)
		}
	})
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	kept := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	runtime.KeepAlive(fi)
	runtime.KeepAlive(rs)
	t.Logf("%d links in %v, %d KiB allocated, %d KiB kept, %d KiB counted", len(fi.links), took, alloc>>10, kept>>10,
		fi.size()>>10)
	if len(fi.links) < MaxSymbolUses/2 || took > hostileSlow()*2*time.Second {
		t.Errorf("%d links in %v", len(fi.links), took)
	}
	if !raceDetector && (alloc > 64<<20 || kept > 8<<20 || fi.size() < kept/2) {
		t.Errorf("%d bytes allocated, %d kept, %d counted", alloc, kept, fi.size())
	}
}

// TestViewsShareTheReplicasState: every view reads a swarm's state from its bridge's shared copy, made once per change
// (bridge.Shared). State copies the whole replica through JSON, 45 MB of allocations for erdos's 1,400 tasks, and the
// views took one per read, two or three for a code view: a crawl of erdos's pages allocated 200 GB and held the heap
// near 570 MB beside the 230 MB it keeps.
func TestViewsShareTheReplicasState(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.Contains(line, ".State()") {
				t.Errorf("%s:%d copies a replica's state for a read: %s", name, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// TestHostileAcceptEncoding reads an Accept-Encoding as large as a request's headers may be, its codings and
// parameters made to cost the most, in time and without allocating as it goes: any request may send one.
func TestHostileAcceptEncoding(t *testing.T) {
	for name, part := range map[string]string{
		"codings":     "BR;q=0.5, X-GZIP;q=0, ",
		"parameters":  "gzip;q=0.1;q=0;q=1e308;a=b;c;d=;=e",
		"separators":  ",;=;;,",
		"numbers":     "*;q=" + strings.Repeat("9", 300) + ",",
		"not numbers": "gzip;q=x, gzip;q=NaN, ",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Encoding", strings.Repeat(part, http.DefaultMaxHeaderBytes/len(part)))
		took, alloc := measured(func() { acceptsGzip(r) })
		if took > hostileSlow()*100*time.Millisecond || alloc > hostileFat()*(64<<10) {
			t.Errorf("%s: %v and %d bytes allocated for a %d-byte header", name, took, alloc, len(r.Header.Get("Accept-Encoding")))
		}
	}
}
