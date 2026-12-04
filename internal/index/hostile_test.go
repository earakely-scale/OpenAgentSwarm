package index

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// hostileSlow is how much slower the race detector makes this work, and hostileFat how much more it allocates, as its
// sync.Pool drops what regexp keeps there; the bounds hold for the index as it runs.
func hostileSlow() time.Duration {
	if raceDetector {
		return 20
	}
	return 1
}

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
