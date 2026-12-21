package index

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// codeSeeds are the files the code fuzz targets start from: the tests' fixtures, a few erdos files, and lines that
// cost an older index dearly.
func codeSeeds(f *testing.F) []struct {
	lang byte
	text string
} {
	var out []struct {
		lang byte
		text string
	}
	add := func(lang byte, text string) {
		out = append(out, struct {
			lang byte
			text string
		}{lang, text})
	}
	seeds := erdosSeeds(f)
	for _, text := range seeds["lean"] {
		add(0, text)
	}
	for _, text := range seeds["python"] {
		add(1, text)
	}
	for _, m := range []map[string]string{intelLean, intelPython, namesLean} {
		for p, text := range m {
			lang, _ := map[string]byte{"lean": 0, "python": 1, "markdown": 2}[langOf(p)]
			add(lang, text)
		}
	}
	for _, text := range []string{"namespace a\n", "namespace " + strings.Repeat("a.", 40) + "a\ntheorem t : a := b\nend a\n",
		"section s\nopen B in\ntheorem x : True := trivial\nend s\n", "variable (" + strings.Repeat("v ", 40) + ": Nat)\n",
		"theorem t : True := by\n  intro intro intro\n  obtain ⟨a, b⟩ := h\n  exact fun x => «a b».c\n",
		"/-- doc -/\n@[simp] private theorem «weird name» : True := trivial\n#check «weird name»\n",
		"theorem t : True := '\\'' |>.x\n/- unclosed\n"} {
		add(0, text)
	}
	for _, text := range []string{"from a import (\n", "import a \\\n", "def f():\n  def g():\n    def h(): pass\n",
		"class C:\n  x = [y for y in z]\n  def m(self): return self.x\n", "s = '''\ndef not_one(): pass\n'''\n",
		"from . import x as y\nimport os.path as p, sys\n", "def f(a, *b, c=lambda d: d, **e): return a.b.c\n"} {
		add(1, text)
	}
	add(2, "# Title\n\n## Part ##\n```\n# not one\n```\n### Deep\n")
	return out
}

// checkOutline checks what outline read of a file: declarations in order of their header, each within the file and
// its name where it says, and scopes within the file.
func checkOutline(t *testing.T, d *sdoc) {
	t.Helper()
	n := d.lineCount()
	if len(d.decls) > maxDecls || len(d.scopes) > maxScopes+maxNesting {
		t.Fatalf("%d declarations, %d scopes", len(d.decls), len(d.scopes))
	}
	for k, dc := range d.decls {
		if dc.line < 1 || dc.line > dc.head || dc.head > dc.end || dc.end > n {
			t.Fatalf("declaration %+v outside the file's %d lines", dc, n)
		}
		if k > 0 && d.decls[k-1].head > dc.head {
			t.Fatalf("declarations out of order: %+v before %+v", d.decls[k-1], dc)
		}
		if dc.nameAt >= 0 {
			head, from := d.line(dc.head)
			if dc.nameAt < from || dc.nameAt > from+len(head) {
				t.Fatalf("declaration %+v named off its header line %q", dc, head)
			}
			if d.lang != "markdown" && !strings.HasPrefix(d.text[dc.nameAt:], strings.TrimSuffix(dc.name, "…")) {
				t.Fatalf("declaration %+v: the text there is %q", dc, d.text[dc.nameAt:min(len(d.text), dc.nameAt+40)])
			}
		}
		if d.lang != "markdown" && !declKinds[dc.kind] && dc.kind != "def" && dc.kind != "class" {
			t.Fatalf("declaration %+v of no kind the search takes", dc)
		}
		if len(dc.full) > maxSpaceName+len(dc.name)+len("…")+1 && d.lang == "lean" {
			t.Fatalf("a full name of %d bytes", len(dc.full))
		}
	}
	for _, s := range d.scopes {
		if s.line < 1 || s.line > n || s.end < s.line || s.end > n {
			t.Fatalf("scope %+v outside the file's %d lines", s, n)
		}
	}
}

// FuzzOutline reads any file's outline as the search does, twice alike.
func FuzzOutline(f *testing.F) {
	for _, s := range codeSeeds(f) {
		f.Add(s.lang, s.text)
	}
	f.Fuzz(func(t *testing.T, lb byte, text string) {
		lang, _ := fuzzLang(lb)
		d := textDoc([]byte(text), false)
		if d == nil {
			return
		}
		d.lang = lang
		d.decls, d.scopes = outline(lang, d.text, d.starts)
		checkOutline(t, d)
		again, scopes := outline(lang, d.text, d.starts)
		if !reflect.DeepEqual(again, d.decls) || !reflect.DeepEqual(scopes, d.scopes) {
			t.Fatal("a second read differs")
		}
	})
}

// allocWithin reports whether an allocation is within its bound, which only a run without the race detector can say:
// under it regexp drops its machines from its pool, and a file read line by line allocates tens of times as much.
func allocWithin(alloc, bound uint64) bool { return raceDetector || alloc <= bound }

// quickest measures f, again up to twice while it takes longer than most, and says its quickest time and what its last
// run allocated: a machine busy with other work slows one run, while a cost the input brings slows every one.
func quickest(most time.Duration, f func()) (time.Duration, uint64) {
	took, alloc := measured(f)
	for i := 1; i < 3 && took > most; i++ {
		var tk time.Duration
		tk, alloc = measured(f)
		took = min(took, tk)
	}
	return took, alloc
}

// atScale is unit written again and again up to n bytes, at a line's end: a file of the shape the fuzzer found, at
// a size where work that grows faster than the file shows.
func atScale(unit string, n int) string {
	if unit == "" {
		return ""
	}
	var b strings.Builder
	for b.Len()+len(unit) <= n {
		b.WriteString(unit)
	}
	if !strings.HasSuffix(b.String(), "\n") {
		b.WriteString("\n")
	}
	return b.String()
}

// FuzzOutlineAtScale reads a file of 64 KiB made of one fuzzed piece written again and again: its outline takes a
// fraction of a second and allocates and holds a bounded multiple of the file, so no shape of file costs more than its
// size.
func FuzzOutlineAtScale(f *testing.F) {
	for _, u := range []string{"namespace a\n", "namespace a.b.c\n", "end a\n", "section\nopen B\n", "from a import (\n",
		"import a \\\n", " def g():\n", "theorem t : a := b\n", "@[simp]\n", "/-- d -/\n", "\"\"\"\n", "# h\n", "```\n"} {
		f.Add(byte(0), u)
		f.Add(byte(1), u)
	}
	f.Fuzz(func(t *testing.T, lb byte, unit string) {
		lang, _ := fuzzLang(lb)
		d := textDoc([]byte(atScale(unit, 64<<10)), false)
		if d == nil || len(d.text) == 0 {
			return
		}
		d.lang = lang
		most := hostileSlow() * 250 * time.Millisecond
		took, alloc := quickest(most, func() { d.decls, d.scopes = outline(lang, d.text, d.starts) })
		if took > most || !allocWithin(alloc, uint64(64*len(d.text)+(1<<20))) {
			t.Fatalf("%q at %d bytes: %v, %d bytes allocated", unit, len(d.text), took, alloc)
		}
		if held := d.held(); held > 24*int64(len(d.text))+4096 {
			t.Fatalf("%q at %d bytes holds %d", unit, len(d.text), held)
		}
		checkOutline(t, d)
	})
}

// checkSymbols checks a file's symbols: each use where the file writes its name, naming a resolution, each
// resolution's symbols there, and each symbol within its file.
func checkSymbols(t *testing.T, d *sdoc, s Symbols) {
	t.Helper()
	// Each line in UTF-16 once: a long line holds thousands of uses, and slicing it from its start for each is the
	// fuzzer's time, not the index's.
	units := map[int][]uint16{}
	for _, u := range s.Uses {
		if len(u) != 4 || u[0] < 1 || u[0] > d.lineCount() || u[3] < 0 || u[3] >= len(s.Resolved) {
			t.Fatalf("use %v of %d lines and %d resolutions", u, d.lineCount(), len(s.Resolved))
		}
		line, ok := units[u[0]]
		if !ok {
			text, _ := d.line(u[0])
			line = utf16.Encode([]rune(text))
			units[u[0]] = line
		}
		if u[1] < 0 || u[2] < 1 || u[1]+u[2] > len(line) || string(utf16.Decode(line[u[1]:u[1]+u[2]])) != s.Resolved[u[3]].Name {
			text, _ := d.line(u[0])
			t.Fatalf("use %v on line %q holds %q, not %q", u, text, utf16Slice(text, u[1], u[1]+u[2]), s.Resolved[u[3]].Name)
		}
	}
	for _, r := range s.Resolved {
		if n := len(r.Symbols) + len(r.Elsewhere); n > maxTargets {
			t.Fatalf("resolution of %q names %d symbols", r.Name, n)
		}
		for _, i := range r.Symbols {
			if i < 0 || i >= len(s.Symbols) {
				t.Fatalf("resolution %+v of %d symbols", r, len(s.Symbols))
			}
		}
		for _, i := range r.Elsewhere {
			if i < 0 || i >= len(s.Elsewhere) {
				t.Fatalf("resolution %+v of %d elsewhere", r, len(s.Elsewhere))
			}
		}
	}
	for _, sym := range append(append([]Symbol{}, s.Symbols...), s.Elsewhere...) {
		checkSymbol(t, d, sym)
	}
}

func checkSymbol(t *testing.T, d *sdoc, sym Symbol) {
	t.Helper()
	if sym.Line < 1 || sym.Line > sym.Head || sym.Head > sym.End || sym.End > d.lineCount() {
		t.Fatalf("symbol %+v outside the file's %d lines", sym, d.lineCount())
	}
	if head, _ := d.line(sym.Head); sym.Col < 0 || sym.Col > utf16Len(head) {
		t.Fatalf("symbol %+v at column %d of %q", sym, sym.Col, head)
	}
}

// FuzzCodeViews reads any Lean or Python file as the code views do: its outline and links, a definition of a fuzzed
// name on a line of it, and the references of each of its declarations, each answer within the file, and the same a
// second time.
func FuzzCodeViews(f *testing.F) {
	for _, s := range codeSeeds(f) {
		if s.lang < 2 {
			f.Add(s.lang, s.text, "card_le", 3)
		}
	}
	f.Fuzz(func(t *testing.T, lb byte, text, name string, line int) {
		lang, ext := fuzzLang(lb % 2)
		path := "Pkg/F." + ext
		rs := oneFileRepo(lang, path, text)
		if rs == nil {
			return
		}
		d := rs.c.docs[0]
		x := &Index{}
		ctx := context.Background()
		s, err := x.symbolsIn(ctx, "s", "lib", rs, false, path)
		if err != nil {
			t.Fatal(err)
		}
		checkSymbols(t, d, s)
		again, err := x.symbolsIn(ctx, "s", "lib", rs, false, path)
		if err != nil || !reflect.DeepEqual(again, s) {
			t.Fatalf("a second answer differs: %v", err)
		}
		if validName(name) {
			line = 1 + abs(line)%d.lineCount()
			def, err := x.definitionIn(ctx, "lib", rs, false, name, path, line)
			if err != nil {
				t.Fatalf("a definition of %q on line %d: %v", name, line, err)
			}
			if len(def.Targets) > maxTargets {
				t.Fatalf("a definition of %q on line %d names %d symbols", name, line, len(def.Targets))
			}
			for _, sym := range def.Targets {
				checkSymbol(t, d, sym)
			}
			if def, err := x.definitionIn(ctx, "lib", rs, false, name, "", 0); err != nil || len(def.Targets) > maxTargets {
				t.Fatalf("a definition of %q: %v, %d symbols", name, err, len(def.Targets))
			}
		}
		for _, sym := range s.Symbols {
			if sym.Full == "" || !validName(sym.Full) {
				continue
			}
			refs, err := x.referencesIn(ctx, "s", "lib", rs, false, sym.Full, "", 0, 50)
			if errors.Is(err, ErrNotFound) && sym.Kind == "namespace" {
				continue
			}
			if err != nil {
				t.Fatalf("references of %s %q: %v", sym.Kind, sym.Full, err)
			}
			for _, h := range refs.Hits {
				text, _ := d.line(h.Line)
				if h.Path != path || h.Line < 1 || h.Line > d.lineCount() || h.Col < 0 || h.Len < 1 ||
					h.Col+h.Len > utf16Len(text) {
					t.Fatalf("a reference %+v on %q", h, text)
				}
			}
		}
	})
}

func abs(n int) int {
	if n < 0 {
		return -(n + 1)
	}
	return n
}

// FuzzCodeViewsAtScale reads a file of 64 KiB made of one fuzzed piece written again and again as the code views
// do: each answer in a fraction of a second, within the work they may do, allocating a bounded multiple of the file.
func FuzzCodeViewsAtScale(f *testing.F) {
	for _, u := range []string{"open N\n", "x\n", "#check bar\n", "theorem t : a b c := d\n", "fun ", "intro ", "obtain ",
		"let f ( ", "a.", "«a ", "variable (v w : Nat)\nopen X in\ny\n", "namespace a\nend a\n"} {
		f.Add(byte(0), u)
	}
	for _, u := range []string{"import m\n", "def f(): pass\n", "x\n", "for ", "class C:\n  def m(self): self.x.y\n",
		"from . import a\n"} {
		f.Add(byte(1), u)
	}
	f.Fuzz(func(t *testing.T, lb byte, unit string) {
		lang, ext := fuzzLang(lb % 2)
		path := "Pkg/F." + ext
		rs := oneFileRepo(lang, path, atScale(unit, 64<<10))
		if rs == nil || len(rs.c.docs[0].text) == 0 {
			return
		}
		d := rs.c.docs[0]
		ctx := context.Background()
		var s Symbols
		var err error
		// Each run on an index of its own, which keeps nothing a run before it read.
		bound, most := uint64(256*len(d.text)+32<<20), hostileSlow()*time.Second
		took, alloc := quickest(most, func() { s, err = (&Index{}).symbolsIn(ctx, "s", "lib", rs, false, path) })
		if err != nil || took > most || !allocWithin(alloc, bound) {
			t.Fatalf("%q at %d bytes: %v in %v, %d bytes allocated", unit, len(d.text), err, took, alloc)
		}
		checkSymbols(t, d, s)
		longest, at := 0, 1
		for k := 1; k <= d.lineCount(); k++ {
			if l, _ := d.line(k); len(l) > longest {
				longest, at = len(l), k
			}
		}
		var def Definition
		took, alloc = quickest(most, func() { def, err = (&Index{}).definitionIn(ctx, "lib", rs, false, "a", path, at) })
		if err != nil || took > most || !allocWithin(alloc, bound) || len(def.Targets) > maxTargets {
			t.Fatalf("%q: a definition on line %d: %v in %v, %d bytes allocated, %d symbols", unit, at, err, took, alloc,
				len(def.Targets))
		}
		if len(d.decls) > 0 && validName(d.decls[0].full) {
			took, alloc = quickest(most, func() {
				_, err = (&Index{}).referencesIn(ctx, "s", "lib", rs, false, d.decls[0].full, "", 0, 10)
			})
			if (err != nil && !errors.Is(err, ErrNotFound)) || took > most || !allocWithin(alloc, bound) {
				t.Fatalf("%q: references of %q: %v in %v, %d bytes allocated", unit, d.decls[0].full, err, took, alloc)
			}
		}
	})
}

// TestCodeViewsReadLongLinesImportsAndOpensOnce reads files the fuzzer found costing the code views far more than
// their size, each at the most the index reads of a file: uses on one long line, whose columns were each counted from
// the line's start; Python imports of one module, each of which read the module's paths afresh at every use; Lean
// opens, each of which listed the opens before it and joined its namespaces afresh at every use; Python classes of
// one name, each of which every use listed though an answer names 20 at most; and a class's members read through
// self, each of which listed every member of its name in the file, its own class's or a base's.
func TestCodeViewsReadLongLinesImportsAndOpensOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("reads large files")
	}
	for _, c := range []struct {
		lang, unit string
		most       time.Duration
		fat        uint64 // the most allocated, in MiB
	}{
		{"lean", "def A", 100 * time.Millisecond, 64},
		{"python", "def A", 100 * time.Millisecond, 64},
		{"python", "from a import (b,\n c)\n", time.Second, 64},
		{"python", "import a\na.b\n", time.Second, 64},
		{"python", "from . import a\na\n", time.Second, 64},
		{"lean", "open 0!A\n", time.Second, 96},
		{"python", "   C 000\n class C 000000000000000", time.Second, 128},
		{"python", "class C:\n def m(self): self.m\n", time.Second, 64},
		{"python", "class C:\n def m(self): self.m; self.m; self.m\n", time.Second, 64},
		{"python", "class C(B):\n def n(self): self.m\nclass B:\n def m(self): pass\n", time.Second, 96},
	} {
		ext := map[string]string{"lean": "lean", "python": "py"}[c.lang]
		rs := oneFileRepo(c.lang, "F."+ext, atScale(c.unit, MaxBlob))
		took, alloc := time.Duration(1<<62), uint64(0)
		for range 3 {
			var err error
			x := &Index{}
			tk, a := measured(func() { _, err = x.symbolsIn(context.Background(), "s", "lib", rs, false, "F."+ext) })
			if err != nil {
				t.Fatal(err)
			}
			took, alloc = min(took, tk), a
		}
		t.Logf("%s %q: %v, %d MiB allocated", c.lang, c.unit, took, alloc>>20)
		if took > hostileSlow()*c.most || alloc > hostileFat()*c.fat<<20 {
			t.Errorf("%s %q: %v, %d bytes allocated", c.lang, c.unit, took, alloc)
		}
	}
}

// TestSelfMembersNameTwentyAtMost reads members through self: in a file of many classes of one name, each use and a
// definition asked for on its line name the 20 symbols an answer lists at most, and a base named twice names its
// member once.
func TestSelfMembersNameTwentyAtMost(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		text string
		line int
		want int
	}{
		{atScale("class C:\n def m(self):\n  self.m\n", 16<<10), 3, maxTargets},
		{atScale("class C(B):\n def n(self):\n  self.m\nclass B:\n def m(self): pass\n", 16<<10), 3, maxTargets},
		{"class B:\n def m(self): pass\nclass C(B, B):\n def n(self):\n  self.m\n", 5, 1},
	} {
		rs := oneFileRepo("python", "F.py", c.text)
		x := &Index{}
		s, err := x.symbolsIn(ctx, "s", "lib", rs, false, "F.py")
		if err != nil {
			t.Fatal(err)
		}
		checkSymbols(t, rs.c.docs[0], s)
		def, err := x.definitionIn(ctx, "lib", rs, false, "self.m", "F.py", c.line)
		if err != nil || len(def.Targets) != c.want || def.Sure != (c.want == 1) {
			t.Errorf("%.40q: a definition of self.m on line %d: %v, %d symbols, sure %v", c.text, c.line, err,
				len(def.Targets), def.Sure)
		}
	}
}

// TestBasesThatNameTheirClass reads Python classes whose bases name the class itself or each other through a dotted
// name, which a member's lookup followed until the stack ran out and the index died; each now answers within the work
// a file may cost, and a base named both ways still gives its member.
func TestBasesThatNameTheirClass(t *testing.T) {
	ctx := context.Background()
	many := "class A(" + strings.Repeat("A.A, ", 2000) + "A.A):\n def f(self):\n  self.x\n"
	for _, c := range []struct {
		text string
		line int
		name string
		want int
	}{
		{"class A(A.A):\n    pass\n", 1, "A", 1},
		{"class A(A.A)A.A.A", 1, "A", 1},
		{"class A(B.A):\n pass\nclass B(A.B):\n def f(self):\n  self.A\n", 5, "self.A", 0},
		{many, 3, "self.x", 0},
		{atScale(many, 64<<10), 3, "self.x", 0},
		{"class X:\n class N:\n  pass\nclass C(X.N, X):\n def f(self):\n  self.N\n", 6, "self.N", 1},
		{"class X:\n class N:\n  class A:\n   pass\n  class B:\n   def b(self): pass\nclass C(X.N.A, X.N.B):\n def f(self):\n  self.b\n",
			9, "self.b", 1},
		{"class A:\n def m(self): pass\nclass B(A):\n pass\nclass C(A):\n pass\nclass D(B, C):\n def f(self):\n  self.m\n", 9,
			"self.m", 1},
	} {
		rs := oneFileRepo("python", "F.py", c.text)
		x := &Index{}
		var s Symbols
		var def Definition
		var err, derr error
		took, _ := measured(func() {
			s, err = x.symbolsIn(ctx, "s", "lib", rs, false, "F.py")
			def, derr = x.definitionIn(ctx, "lib", rs, false, c.name, "F.py", c.line)
		})
		if err != nil || derr != nil || took > hostileSlow()*time.Second {
			t.Fatalf("%.40q: %v, %v in %v", c.text, err, derr, took)
		}
		checkSymbols(t, rs.c.docs[0], s)
		if len(def.Targets) != c.want {
			t.Errorf("%.40q: a definition of %s on line %d names %d symbols", c.text, c.name, c.line, len(def.Targets))
		}
	}
}
