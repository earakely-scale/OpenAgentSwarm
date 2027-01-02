package index

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// commitFiles writes files into a repository at dir (made the first time) and commits them, a "" file deleting its
// path; it answers the repository's git folder and the commit.
func commitFiles(t *testing.T, dir string, files map[string]string) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		run(t, dir, "init", "-q")
	}
	for p, text := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if text == "" {
			os.Remove(full)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(t, dir, "add", "-A")
	run(t, dir, "-c", "user.name=t", "-c", "user.email=t@t.example", "commit", "-q", "--allow-empty", "-m", "c")
	return filepath.Join(dir, ".git"), strings.TrimSpace(run(t, dir, "rev-parse", "HEAD"))
}

func readTestRepo(t *testing.T, mirror, sha string, prev *repoSearch) *repoSearch {
	t.Helper()
	c := newCodeReader()
	rs, err := c.readRepo(context.Background(), mirror, "lib", sha, prev, MaxSearchBytes)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// codeHits ranks a query over one repository as Search does, best first.
func codeHits(rs *repoSearch, q, prefix string) []docMatch {
	return sortMatches(rankCode(context.Background(), rs, parseQuery(q), prefix, nil), func(a, b docMatch) int {
		return strings.Compare(a.doc.path, b.doc.path)
	})
}

func paths(l []docMatch) []string {
	var out []string
	for _, m := range l {
		out = append(out, m.doc.path)
	}
	return out
}

func TestFoldMapsBackToTheOriginal(t *testing.T) {
	s := "Erdős ERDŐS Straße İstanbul"
	var f folded
	f.fold(s)
	if string(f.b) != "erdos erdos strasse istanbul" {
		t.Fatalf("fold = %q", f.b)
	}
	at := strings.Index(string(f.b[1:]), "erdos") + 1
	if i, j := f.orig(s, at, at+5); s[i:j] != "ERDŐS" {
		t.Errorf("the second erdos maps back to %q", s[i:j])
	}
	at = strings.Index(string(f.b), "ss")
	if i, j := f.orig(s, at, at+2); s[i:j] != "ß" {
		t.Errorf("ss maps back to %q", s[i:j])
	}
	f.fold("Plain ASCII and ℕ → ⟨x⟩")
	if string(f.b) != "plain ascii and ℕ → ⟨x⟩" || len(f.marks) != 0 {
		t.Errorf("text whose characters fold to as many bytes needs no marks: %q %v", f.b, f.marks)
	}
	s = "ⱥⱥ Ⱥ x" // Ⱥ folds to ⱥ, a byte longer
	f.fold(s)
	at = strings.LastIndex(string(f.b), "x")
	if i, j := f.orig(s, at, at+1); s[i:j] != "x" {
		t.Errorf("past a character that folds longer: %q", s[i:j])
	}
}

func TestTokensAreNames(t *testing.T) {
	var got []string
	tokens([]byte(foldString("theorem isSidon_erdosTuran (p : Nat) h' Erdos30.card_le_h x₁ := by")), func(tok []byte) {
		got = append(got, string(tok))
	})
	want := []string{"theorem", "issidon_erdosturan", "p", "nat", "h'", "erdos30", "card_le_h", "x₁", "by"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tokens = %q, want %q", got, want)
	}
}

func TestClassify(t *testing.T) {
	text := "theorem isSidon_card (hS : IsSidon S) : Erdos30.h N ≤ h' -- x = 'sidon'"
	cases := []struct {
		lang, find string
		nth        int
		want       int
	}{
		{"lean", "isSidon_card", 0, matchExact},
		{"lean", "Sidon", 0, matchWord},  // isSidon|_card
		{"lean", "card", 0, matchWord},   // _card
		{"lean", "Sidon", 1, matchWord},  // Is|Sidon
		{"lean", "ido", 0, matchPartial}, // inside a part
		{"lean", "h", 2, matchExact},     // Erdos30.h: a dotted part is a name
		{"lean", "Erdos", 0, matchWord},  // Erdos|30
		{"lean", "h", 4, matchPartial},   // h' is another name than h in Lean
		{"python", "sidon", 0, matchExact},
		{"lean", "≤", 0, matchExact},
	}
	for _, c := range cases {
		i := -1
		for k := 0; k <= c.nth; k++ {
			i = strings.Index(text[i+1:], c.find) + i + 1
		}
		at := i
		if c.lang == "python" {
			at = strings.LastIndex(text, c.find)
		}
		if got := classify(c.lang, text, at, at+len(c.find)); got != c.want {
			t.Errorf("%s %q #%d at %d: %s, want %s", c.lang, c.find, c.nth, at, matchNames[got], matchNames[c.want])
		}
	}
}

const leanFile = `import Mathlib

/-!
# Module doc
theorem not_a_decl : True := trivial
-/

namespace ErdosSwarm.Erdos30

local notation "h" => _root_.Erdos30.h

/-- The bound,
over two lines. -/
theorem card_le_h {F : Finset ℕ} : F.card ≤ h N := by
  exact foo

@[simp]
private lemma helper (n : ℕ) : n = n := rfl

instance : Inhabited Foo := ⟨⟩

section
noncomputable def sidonSet : Set ℕ := ∅
end

end ErdosSwarm.Erdos30

theorem _root_.Top.level : True := trivial
def outside : ℕ :=
  1
termination_by 1
`

func TestLeanDeclarations(t *testing.T) {
	ds := declarations("lean", leanFile, lineStarts(leanFile))
	type row struct {
		Kind, Name, Full       string
		Line, Head, End, Name0 int
	}
	var got []row
	for _, d := range ds {
		r := row{d.kind, d.name, d.full, d.line, d.head, d.end, -1}
		if d.nameAt >= 0 {
			r.Name0 = strings.Count(leanFile[:d.nameAt], "\n") + 1
		}
		got = append(got, r)
	}
	want := []row{
		{"theorem", "card_le_h", "ErdosSwarm.Erdos30.card_le_h", 12, 14, 16, 14},
		{"lemma", "helper", "ErdosSwarm.Erdos30.helper", 17, 18, 19, 18},
		{"instance", "", "", 20, 20, 21, -1},
		{"def", "sidonSet", "ErdosSwarm.Erdos30.sidonSet", 23, 23, 23, 23},
		{"theorem", "_root_.Top.level", "Top.level", 28, 28, 28, 28},
		{"def", "outside", "outside", 29, 29, 31, 29},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("declarations:\n got %+v\nwant %+v", got, want)
	}
	if d := enclosing(ds, 15); d == nil || d.name != "card_le_h" {
		t.Errorf("line 15 is in card_le_h: %+v", d)
	}
	if d := enclosing(ds, 12); d == nil || d.name != "card_le_h" {
		t.Errorf("a doc comment belongs to the declaration under it: %+v", d)
	}
	if d := enclosing(ds, 5); d != nil {
		t.Errorf("a theorem inside a comment isn't one: %+v", d)
	}
}

func TestPythonAndMarkdownDeclarations(t *testing.T) {
	py := "import os\n\nclass Checker:\n    def run(self):\n        def inner():\n            pass\n        return 1\n\n    async def stop(self):\n        pass\n\ndef main():\n    pass\n"
	var got []string
	for _, d := range declarations("python", py, lineStarts(py)) {
		got = append(got, fmt.Sprintf("%s %s %d-%d", d.kind, d.full, d.line, d.end))
	}
	want := []string{"class Checker 3-11", "def Checker.run 4-8", "def Checker.run.inner 5-6", "def Checker.stop 9-11", "def main 12-13"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("python: %q, want %q", got, want)
	}
	md := "# Title\n\nIntro\n\n## Part one\n\n```sh\n# not a heading\n```\n\n## Part two\ntext\n# Next\n"
	got = nil
	for _, d := range declarations("markdown", md, lineStarts(md)) {
		got = append(got, fmt.Sprintf("%s %d-%d", d.name, d.line, d.end))
	}
	want = []string{"Title 1-12", "Part one 5-10", "Part two 11-12", "Next 13-13"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("markdown: %q, want %q", got, want)
	}
}

func TestALineOfAnySpaceGoesOnTheDeclarationAboveIt(t *testing.T) {
	for _, sp := range []string{"\u00a0", "\f", "\v", "\u3000", "\u0085", "\u2028", "\u00a0namespace X"} {
		text := "theorem a : True := trivial\n" + sp + "\ntheorem b : True := trivial\n"
		var got []string
		for _, d := range declarations("lean", text, lineStarts(text)) {
			got = append(got, fmt.Sprintf("%s %d-%d", d.name, d.line, d.end))
		}
		if want := []string{"a 1-2", "b 3-3"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q, want %q", sp, got, want)
		}
	}
}

func TestDeclarationsStopAtTheirCap(t *testing.T) {
	for lang, line := range map[string]string{"lean": "def a%d := 1\n", "python": "def a%d(): pass\n", "markdown": "# a%d\n"} {
		var b strings.Builder
		for i := 0; i < 3*maxDecls; i++ {
			fmt.Fprintf(&b, line, i)
		}
		text := b.String()
		ds := declarations(lang, text, lineStarts(text))
		if len(ds) != maxDecls || ds[len(ds)-1].end != maxDecls {
			t.Errorf("%s: %d declarations, the last ending on %d", lang, len(ds), ds[len(ds)-1].end)
		}
	}
	md := "# A\n## B\n### C\n## D\ntext\n# E\n"
	var got []string
	for _, d := range declarations("markdown", md, lineStarts(md)) {
		got = append(got, fmt.Sprintf("%s %d-%d", d.name, d.line, d.end))
	}
	if want := []string{"A 1-5", "B 2-3", "C 3-3", "D 4-5", "E 6-6"}; !reflect.DeepEqual(got, want) {
		t.Errorf("markdown sections: %q, want %q", got, want)
	}
}

func TestACutFileIsTextOnlyIfItsCutAlonePartsACharacter(t *testing.T) {
	split := []byte(strings.Repeat("a", 100) + "é")
	if d := textDoc(split[:len(split)-1], true); d == nil || d.text != strings.Repeat("a", 100) {
		t.Error("a character the cut parts is dropped")
	}
	bad := []byte(strings.Repeat("a", 600<<10))
	bad[300<<10] = 0xff
	if textDoc(bad[:MaxBlob], true) != nil {
		t.Error("a cut file with a bad byte inside is binary, as an uncut one is")
	}
	// The cut looks back a character's length for where one ends, not byte by byte to the bad byte: reading the file
	// takes about as long as reading one of the same size with none, on any machine, where a search back to it would
	// take thousands of times longer.
	fastest := func(data []byte) time.Duration {
		best := time.Duration(math.MaxInt64)
		for range 5 {
			began := time.Now()
			textDoc(data, true)
			best = min(best, time.Since(began))
		}
		return best
	}
	good := []byte(strings.Repeat("a", MaxBlob))
	if took, clean := fastest(bad[:MaxBlob]), fastest(good); took > 20*clean+time.Millisecond {
		t.Errorf("reading it took %v, and one with no bad byte %v", took, clean)
	}
}

func TestTheBudgetBoundsWhatTheSearchHolds(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 5; i++ {
		files[fmt.Sprintf("a/%d.bin", i)] = fmt.Sprintf("\x00%d", i) + strings.Repeat("b", 100_000)
	}
	for i := 0; i < 20; i++ {
		files[fmt.Sprintf("b/%02d.md", i)] = fmt.Sprintf("%02d", i) + strings.Repeat("sidon words\n", 4_000)
	}
	mirror, sha := commitFiles(t, t.TempDir(), files)
	const budget = 400_000
	c := newCodeReader()
	rs, err := c.readRepo(context.Background(), mirror, "lib", sha, nil, budget)
	if err != nil {
		t.Fatal(err)
	}
	var text, binary int
	for _, d := range rs.blobs {
		if d == nil {
			binary++
		} else {
			text++
		}
	}
	// Each file holds 48,000 bytes of text and 16,000 of line starts: six fit, read in rounds as the binary files
	// ahead of them give their room back.
	if rs.held > budget || rs.files != 6 || rs.skipped != 14 || text != 6 || binary != 5 {
		t.Errorf("held %d of %d, %d files, %d skipped; kept %d texts and %d binary marks", rs.held, budget, rs.files,
			rs.skipped, text, binary)
	}
	again, err := c.readRepo(context.Background(), mirror, "lib", sha, rs, budget)
	if err != nil || again.files != 6 || again.held != rs.held {
		t.Errorf("read again from the last: %v, %d files, %d held", err, again.files, again.held)
	}
}

func TestSnippetsShowEachLineOnceUnderItsOwnDeclaration(t *testing.T) {
	py := "import x\n\ndef sidon(a):\n    return sidon2(a)\n\n\ndef sidon2(b):\n    pass\n"
	d := &sdoc{text: py, starts: lineStarts(py), lang: "python"}
	d.decls = declarations("python", d.text, d.starts)
	type shown struct {
		Decl     string
		From, To int
	}
	read := func(d *sdoc, q string) []shown {
		best, _, top := d.scan(parseQuery(q), &folded{})
		h := docMatch{doc: d, top: top, best: slices.Max(best)}.hit("code", parseQuery(q), nil, nil, &folded{})
		var out []shown
		for _, sn := range h.Snippets {
			name := ""
			if sn.Decl != nil {
				name = sn.Decl.Name
			}
			out = append(out, shown{name, sn.Line, sn.Line + len(sn.Lines) - 1})
		}
		return out
	}
	if got, want := read(d, "sidon2"), []shown{{"sidon2", 7, 8}, {"sidon", 3, 5}}; !reflect.DeepEqual(got, want) {
		t.Errorf("a definition first, each under its own: %+v, want %+v", got, want)
	}
	var b strings.Builder
	for i := 1; i <= 20; i++ {
		if i == 10 || i == 12 || i == 14 {
			fmt.Fprintf(&b, "foo %d\n", i)
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	plain := &sdoc{text: b.String(), starts: lineStarts(b.String()), lang: "text"}
	if got, want := read(plain, "foo"), []shown{{"", 9, 15}}; !reflect.DeepEqual(got, want) {
		t.Errorf("matches whose lines meet show once: %+v, want %+v", got, want)
	}
}

func TestDefinitionFirstThenExactWordPartial(t *testing.T) {
	dir := t.TempDir()
	mirror, sha := commitFiles(t, dir, map[string]string{
		"Erdos/Bound.lean": "namespace Erdos30\n\n/-- The Sidon bound. -/\ntheorem sidon_bound (n : ℕ) : n ≤ n := le_rfl\n\nend Erdos30\n",
		"Erdos/Use.lean":   "import Erdos.Bound\n\nexample : 1 ≤ 1 := Erdos30.sidon_bound 1\ntheorem sidon_bound_of : True := trivial\n",
		"a/exact.lean":     "theorem foo : Sidon := x\n",
		"a/word.lean":      "theorem bar : IsSidon x := y\n",
		"a/partial.lean":   "theorem baz : Sidonish x := y\n",
	})
	rs := readTestRepo(t, mirror, sha, nil)
	got := codeHits(rs, "sidon_bound", "")
	if len(got) != 2 || got[0].doc.path != "Erdos/Bound.lean" || matchNames[got[0].best] != "definition" {
		t.Fatalf("a declaration's name finds its definition first: %v", paths(got))
	}
	h := got[0].hit("code", parseQuery("sidon_bound"), &state.State{}, nil, &folded{})
	if len(h.Snippets) == 0 || h.Snippets[0].Decl == nil || h.Snippets[0].Decl.Full != "Erdos30.sidon_bound" ||
		h.Snippets[0].Decl.Line != 4 || h.Snippets[0].Line != 3 || h.Snippets[0].Lines[1].Text != "theorem sidon_bound (n : ℕ) : n ≤ n := le_rfl" ||
		!reflect.DeepEqual(h.Snippets[0].Lines[1].Ranges, [][]int{{8, 19}}) {
		t.Fatalf("the definition's snippet: %+v", h.Snippets)
	}
	// Qualified with its namespace, where the file spells it unqualified: the name it declares is marked.
	got = codeHits(rs, "Erdos30.sidon_bound", "")
	if len(got) != 2 || got[0].doc.path != "Erdos/Bound.lean" {
		t.Fatalf("a full name finds where it's declared, then where it's written: %v", paths(got))
	}
	h = got[0].hit("code", parseQuery("Erdos30.sidon_bound"), &state.State{}, nil, &folded{})
	if h.Matches != 1 || len(h.Snippets) == 0 || !reflect.DeepEqual(h.Snippets[0].Lines[1].Ranges, [][]int{{8, 19}}) {
		t.Errorf("the declared name is marked where its full name matched: %+v", h.Snippets)
	}
	if got := paths(codeHits(rs, "sidon", "a/")); !reflect.DeepEqual(got, []string{"a/exact.lean", "a/word.lean", "a/partial.lean"}) {
		t.Errorf("exact, then word, then partial: %v", got)
	}
	if got := paths(codeHits(rs, `"sidon bound"`, "")); !reflect.DeepEqual(got, []string{"Erdos/Bound.lean"}) {
		t.Errorf("a phrase matches as written, not across an underscore: %v", got)
	}
	if got := paths(codeHits(rs, "bound sidon", "")); len(got) != 2 {
		t.Errorf("every term must match, in any order: %v", got)
	}
	if got := paths(codeHits(rs, "SIDON nowhere", "")); len(got) != 0 {
		t.Errorf("a term nothing holds matches nothing: %v", got)
	}
	if got := paths(codeHits(rs, "use", "")); len(got) != 1 || got[0] != "Erdos/Use.lean" {
		t.Errorf("a file is found by its path: %v", got)
	}
}

func TestTheSwarmsLanguageFirstWithinAClass(t *testing.T) {
	mirror, sha := commitFiles(t, t.TempDir(), map[string]string{
		"x/Sidon.lean":   "-- notes\n",
		"tools/check.py": "def sidon(s):\n    return s\n",
		"x/Ex.lean":      "-- a Sidon set\n",
		"x/Use.lean":     "theorem t : IsSidon s := h\n",
		"notes/ex.md":    "A Sidon set.\n",
	})
	rs := readTestRepo(t, mirror, sha, nil)
	own := swarmLangs([]string{"math", "Lean4"})
	got := paths(sortMatches(rankCode(context.Background(), rs, parseQuery("Sidon"), "", own), func(a, b docMatch) int {
		return strings.Compare(a.doc.path, b.doc.path)
	}))
	if want := []string{"x/Sidon.lean", "tools/check.py", "x/Ex.lean", "notes/ex.md", "x/Use.lean"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a file named for the term, a definition, then Lean before the rest within each class: %v, want %v", got, want)
	}
}

func TestPagingAndCursor(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 45; i++ {
		files[fmt.Sprintf("f/n%02d.py", i)] = fmt.Sprintf("needle = %d\n", i)
	}
	mirror, sha := commitFiles(t, t.TempDir(), files)
	list := codeHits(readTestRepo(t, mirror, sha, nil), "needle", "")
	if len(list) != 45 {
		t.Fatalf("hits: %d", len(list))
	}
	seen := map[string]bool{}
	cursor, pages := 0, 0
	for {
		page, next := pageOf(list, cursor, 20)
		pages++
		for _, m := range page {
			if seen[m.doc.path] {
				t.Fatalf("%s on two pages", m.doc.path)
			}
			seen[m.doc.path] = true
		}
		if next == "" {
			break
		}
		fmt.Sscan(next, &cursor)
	}
	if len(seen) != 45 || pages != 3 {
		t.Errorf("pages %d hold %d hits", pages, len(seen))
	}
	if page, next := pageOf(list, 45, 20); len(page) != 0 || next != "" {
		t.Errorf("past the end: %d %q", len(page), next)
	}
}

func TestANewHeadReadsOnlyWhatChanged(t *testing.T) {
	dir := t.TempDir()
	mirror, first := commitFiles(t, dir, map[string]string{"keep.lean": "theorem kept : True := trivial\n",
		"change.lean": "theorem before : True := trivial\n", "gone.md": "# Gone sidon\n", "bin.dat": "a\x00b"})
	rs1 := readTestRepo(t, mirror, first, nil)
	_, second := commitFiles(t, dir, map[string]string{"change.lean": "theorem after : True := trivial\n", "gone.md": "",
		"new.py": "def fresh():\n    return 'sidon'\n"})
	rs2 := readTestRepo(t, mirror, second, rs1)
	keep := strings.TrimSpace(run(t, dir, "rev-parse", second+":keep.lean"))
	if rs2.blobs[keep] == nil || rs2.blobs[keep] != rs1.blobs[keep] {
		t.Error("a file the new head didn't change is kept, not read again")
	}
	bin := strings.TrimSpace(run(t, dir, "rev-parse", second+":bin.dat"))
	if d, ok := rs2.blobs[bin]; !ok || d != nil {
		t.Error("a binary file stays known as one, and isn't searched")
	}
	if rs2.head != second || rs2.files != 3 {
		t.Errorf("the new head: %s, %d files", rs2.head, rs2.files)
	}
	for q, want := range map[string]string{"kept": "keep.lean", "after": "change.lean", "fresh": "new.py", "before": "", "gone": ""} {
		got := paths(codeHits(rs2, q, ""))
		if (want == "" && len(got) != 0) || (want != "" && (len(got) != 1 || got[0] != want)) {
			t.Errorf("%q at the new head: %v, want %q", q, got, want)
		}
	}
}

func TestHostileQueries(t *testing.T) {
	for _, q := range []string{"", "   ", "\x00\x01\x02", `""`, `" "`} {
		if got := parseQuery(q); len(got) != 0 {
			t.Errorf("parseQuery(%q) = %+v, want no terms", q, got)
		}
	}
	if got := parseQuery(strings.Repeat("é", 500)); len(got) != 1 || len(got[0].text) > maxQuery {
		t.Errorf("a long query is cut to %d bytes at a character: %d", maxQuery, len(got[0].text))
	}
	if got := parseQuery(strings.Repeat("w ", 30)); len(got) != 1 {
		t.Errorf("a word given many times is one term: %d", len(got))
	}
	var many []string
	for i := 0; i < 30; i++ {
		many = append(many, fmt.Sprint("w", i))
	}
	if got := parseQuery(strings.Join(many, " ")); len(got) != maxTerms {
		t.Errorf("at most %d terms: %d", maxTerms, len(got))
	}
	got := parseQuery("\xff\xfe a\x00b \"unclosed phrase")
	if len(got) != 4 || got[0].text != "�" || got[1].text != "a" || got[2].text != "b" || got[3].text != "unclosed phrase" {
		t.Errorf("invalid UTF-8, a NUL and an open quote: %+v", got)
	}

	dir := t.TempDir()
	mirror, sha := commitFiles(t, dir, map[string]string{
		"__proto__.lean":                  "theorem constructor : True := trivial -- __proto__\n",
		"docs/<img src=x onerror=a>.md":   "# <script>alert(1)</script>\n",
		"docs/a \"quoted\" name.md":       "a quote \" and a backslash \\ here\n",
		"docs/ünïcødé/файл.md":            "Доказательство гипотезы Эрдёша 😀 sidon\n",
		"docs/rtl/مقدمة.md":               "إثبات sidon\n",
		strings.Repeat("deep/", 40) + "x": strings.Repeat("y", 300) + " sidon " + strings.Repeat("z", 300) + "\n",
	})
	rs := readTestRepo(t, mirror, sha, nil)
	for q, want := range map[string]string{
		"__proto__": "__proto__.lean", "constructor": "__proto__.lean", "<script>": "docs/<img src=x onerror=a>.md",
		`\`: "docs/a \"quoted\" name.md", `"quoted"`: "docs/a \"quoted\" name.md", "эрдёша": "docs/ünïcødé/файл.md",
		".*+?[](){}|^$": "", "😀": "docs/ünïcødé/файл.md",
	} {
		got := paths(codeHits(rs, q, ""))
		if (want == "" && len(got) != 0) || (want != "" && (len(got) != 1 || got[0] != want)) {
			t.Errorf("%q: %v, want %q", q, got, want)
		}
	}
	list := codeHits(rs, "sidon", "")
	if len(list) != 3 {
		t.Fatalf("sidon: %v", paths(list))
	}
	for _, m := range list {
		h := m.hit("code", parseQuery("sidon"), &state.State{}, nil, &folded{})
		for _, sn := range h.Snippets {
			for _, l := range sn.Lines {
				if len(l.Text) > maxLineShown+8 {
					t.Errorf("%s: a line shown is cut: %d bytes", m.doc.path, len(l.Text))
				}
				for _, r := range l.Ranges {
					if got := string([]rune(utf16Slice(l.Text, r[0], r[1]))); foldString(got) != "sidon" {
						t.Errorf("%s: range %v of %q is %q", m.doc.path, r, l.Text, got)
					}
				}
			}
		}
	}
}

// utf16Slice is s[i:j] in UTF-16 code units, as a browser slices it.
func utf16Slice(s string, i, j int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if n >= i && n+w <= j {
			b.WriteRune(r)
		}
		n += w
	}
	return b.String()
}

func TestSearchRefusesWhatItCantTake(t *testing.T) {
	x := quiet(New(t.TempDir(), func() ([]string, error) { return nil, nil }))
	for _, sq := range []SearchQuery{{Q: "a", Kind: "files"}, {Q: "a", Lang: "klingon"}, {Q: "a", Cursor: "x"},
		{Q: "a", Cursor: "-1"}, {Q: "a", Cursor: "01"}, {Q: "a", Cursor: "99999"}, {Q: "\x00"}, {Q: "a", Path: "a\x00b"},
		{Q: "a", Kind: "decls", DeclKind: "heading"}, {Q: "a", Kind: "decls", DeclKind: "__proto__"},
		{Q: "a", Kind: "decls", Holder: strings.Repeat("a", 201)}, {Q: "a", Kind: "decls", Holder: "a\x00b"},
		{Q: "a", Kind: "decls", Holder: "\xff"}} {
		if _, err := x.Search(context.Background(), "oas1x", sq); err == nil || !strings.Contains(fmt.Sprintf("%T", err), "badSearch") {
			t.Errorf("%+v: %v, want a bad search", sq, err)
		}
	}
	if _, err := x.Search(context.Background(), "oas1x", SearchQuery{Q: "a"}); err != ErrNotFound {
		t.Errorf("a swarm the index doesn't follow: %v", err)
	}
}

func textFixture() (*state.State, []*postDocText) {
	st := &state.State{SwarmID: "oas1x", Entries: 1000, Round: 50, Policy: state.Policy{MinOpen: 100},
		Tasks: map[string]*state.Task{
			"t-old-accepted": {ID: "t-old-accepted", Title: "Bound the gaps", Body: "Uses the lemma.", Status: "accepted", CreatedAt: 10},
			"t-new-open":     {ID: "t-new-open", Title: "Tidy up", Body: "Another lemma.", Status: "open", CreatedAt: 900},
			"t-old-open":     {ID: "t-old-open", Title: "Rename", Body: "A lemma too.", Status: "open", CreatedAt: 20},
			"t-titled":       {ID: "t-titled", Title: "Prove the lemma", Status: "open", CreatedAt: 30},
		},
		Proposals: map[string]*state.Proposal{"p-young": {ID: "p-young", Status: "open", OpenedAt: 10}}}
	posts := []*postDocText{
		{text: "My secret reason for voting", post: postDoc{index: 50, kind: "vote.cast", proposal: "p-young"}},
		{text: "The lemma holds; accepted.", post: postDoc{index: 60, kind: "task.review", task: "t-old-accepted", decision: "accept"}},
		{text: "Starting on the lemma now", post: postDoc{index: 800, kind: "msg.post", task: "t-new-open"}},
	}
	return st, posts
}

func TestTasksRankTitlesThenAcceptedThenRecent(t *testing.T) {
	st, posts := textFixture()
	ti := buildText(1, st, posts)
	list := sortMatches(rankTasks(context.Background(), ti.tasks, st, parseQuery("lemma")), func(a, b docMatch) int { return 0 })
	var got []string
	for _, m := range list {
		got = append(got, m.doc.task)
	}
	if want := []string{"t-titled", "t-old-accepted", "t-new-open", "t-old-open"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tasks: %v, want %v", got, want)
	}
	h := list[1].hit("tasks", parseQuery("lemma"), st, nil, &folded{})
	if h.Title != "Bound the gaps" || h.Status != "accepted" || len(h.Snippets) != 1 || h.Snippets[0].Field != "body" ||
		h.Snippets[0].Lines[0].Text != "Uses the lemma." {
		t.Errorf("a task hit: %+v", h)
	}
	if h := list[0].hit("tasks", parseQuery("lemma"), st, nil, &folded{}); !reflect.DeepEqual(h.TitleRanges, [][]int{{10, 15}}) {
		t.Errorf("the title's match: %+v", h.TitleRanges)
	}
}

func TestTalkHidesAVoteWhileItsTallyIs(t *testing.T) {
	st, posts := textFixture()
	ti := buildText(1, st, posts)
	if got := rankTalk(context.Background(), ti.talk, st, parseQuery("secret")); len(got) != 0 {
		t.Fatal("a vote's reason is found while its proposal's tally is hidden")
	}
	st.Round = 200
	if got := rankTalk(context.Background(), ti.talk, st, parseQuery("secret")); len(got) != 1 {
		t.Fatal("a vote's reason is found once the tally shows")
	}
	list := sortMatches(rankTalk(context.Background(), ti.talk, st, parseQuery("lemma")), func(a, b docMatch) int { return 0 })
	if len(list) != 2 || list[0].doc.post.index != 800 {
		t.Fatalf("the newest post first: %+v", list)
	}
	h := list[1].hit("talk", parseQuery("lemma"), st, ticks{{index: 70, round: 1000}}, &folded{})
	if h.Post != 60 || h.Decision != "accept" || h.Title != "Bound the gaps" || h.Time == "" || len(h.Snippets) != 1 {
		t.Errorf("a review hit: %+v", h)
	}
}

func TestShownLineCutsAroundItsMatch(t *testing.T) {
	text := "😀😀 " + strings.Repeat("x", 400) + " Sidon " + strings.Repeat("y", 400)
	shown, ranges := shownLine(text, parseQuery("sidon"), &folded{}, maxLineShown, nil)
	if !strings.HasPrefix(shown, "…") || !strings.HasSuffix(shown, "…") || len(ranges) != 1 ||
		utf16Slice(shown, ranges[0][0], ranges[0][1]) != "Sidon" {
		t.Errorf("shown %q ranges %v", shown, ranges)
	}
	shown, ranges = shownLine("😀 sidon", parseQuery("sidon"), &folded{}, maxLineShown, nil)
	if shown != "😀 sidon" || !reflect.DeepEqual(ranges, [][]int{{3, 8}}) {
		t.Errorf("an emoji before the match counts two units: %v", ranges)
	}
	prose := strings.Repeat("word ", 60) + "the Sidon set " + strings.Repeat("more ", 60)
	shown, ranges = shownLine(prose, parseQuery("sidon"), &folded{}, maxLineShown, nil)
	if !strings.HasPrefix(shown, "…word") || !strings.HasSuffix(shown, "more…") || len(ranges) != 1 ||
		utf16Slice(shown, ranges[0][0], ranges[0][1]) != "Sidon" {
		t.Errorf("a cut falls between words: %q %v", shown, ranges)
	}
}

// TestSearchHoldsUpAtScale reads 3,001 files, as many as the site's big test swarm has, and answers a query over
// them in time.
func TestSearchHoldsUpAtScale(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a large repository")
	}
	files := map[string]string{}
	for i := 0; i < 3001; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, "namespace Swarm.Level%d\n\n", i%9)
		for k := 0; k < 40; k++ {
			fmt.Fprintf(&b, "/-- Case %d of %d. -/\ntheorem case_%d_%d (n : ℕ) : n + %d = %d + n := Nat.add_comm _ _\n\n", k, i, i, k, k, k)
		}
		if i%100 == 0 {
			b.WriteString("theorem sidon_bound : IsSidon S := trivial\n")
		}
		b.WriteString("end Swarm.Level" + fmt.Sprint(i%9) + "\n")
		files[fmt.Sprintf("Swarm/L%d/Lemma%d.lean", i%30, i)] = b.String()
	}
	mirror, sha := commitFiles(t, t.TempDir(), files)
	began := time.Now()
	rs := readTestRepo(t, mirror, sha, nil)
	built := time.Since(began)
	if rs.files != 3001 || rs.held > MaxSearchBytes {
		t.Fatalf("%d files, %d bytes held", rs.files, rs.held)
	}
	for _, q := range []string{"sidon", "theorem", "case_1500_7", "Swarm.Level6.case_1500_7", "n"} {
		began = time.Now()
		list := codeHits(rs, q, "")
		page, _ := pageOf(list, 0, 20)
		for _, m := range page {
			m.hit("code", parseQuery(q), &state.State{}, nil, &folded{})
		}
		took := time.Since(began)
		t.Logf("%q: %d hits in %v (index built in %v)", q, len(list), took, built)
		if took > 3*time.Second {
			t.Errorf("%q took %v", q, took)
		}
		if q == "case_1500_7" && (len(list) != 1 || list[0].doc.path != "Swarm/L0/Lemma1500.lean" || list[0].best != matchDefinition) {
			t.Errorf("a declaration among 120,000: %v", paths(list))
		}
		if q == "Swarm.Level6.case_1500_7" && (len(list) == 0 || list[0].best != matchDefinition) {
			t.Errorf("a declaration by its full name: %v", paths(list))
		}
	}
}
