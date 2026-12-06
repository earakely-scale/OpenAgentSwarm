package index

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var namesLean = map[string]string{
	"ErdosSwarm/Erdos30.lean": `namespace ErdosSwarm.Erdos30

/-- The Sidon bound: a Sidon set in [1, N] has at most h N elements. -/
theorem card_le_h {F : Finset ℕ} (hS : IsSidon F) : F.card ≤ h N := by
  exact hS.bound

theorem card_le_h_of_translate (S : Finset ℕ) : S.card ≤ h N := card_le_h hS

theorem min_card_le : True := trivial

private theorem card_le_secret : True := trivial

def isSidon_card : ℕ := 0

theorem IsSidon.card_le (h : True) : True := h

end ErdosSwarm.Erdos30
`,
	"ErdosSwarm/Other.lean": `namespace ErdosSwarm.Other

def card_le : ℕ := 1

theorem uses : card_le = 1 := rfl

theorem uses_h : Erdos30.card_le_h = Erdos30.card_le_h := rfl

instance : Inhabited ℕ := ⟨0⟩

theorem Ⱥcard_lemma : True := trivial

end ErdosSwarm.Other
`,
	"tools/check.py": `def card_le(xs):
    def inner(x):
        return x
    return inner(xs)


def _private_helper():
    pass


class Checker:
    def card_le_run(self):
        return card_le([])
`,
	"README.md": "# card_le\n\nA heading is no declaration.\n",
}

// declHits ranks a declarations query over one repository as Search does, best first, as full@kind.
func declHits(rs *repoSearch, q string, own map[string]bool) []string {
	var out []string
	for _, m := range sortNames(rankNames(context.Background(), rs, nameTerms(q), "", "", own)) {
		r := &rs.names[m.row]
		out = append(out, fmt.Sprintf("%s %s@%s", nameMatchNames[m.class], r.full, rs.kindOf(r)))
	}
	return out
}

func TestDeclarationsRankExactThenPrefixThenPartThenFuzzy(t *testing.T) {
	rs := intelRepo(t, namesLean)
	lean := swarmLangs([]string{"lean4"})
	cases := []struct {
		q    string
		want []string
	}{
		// The whole name, then its start (the shorter name first), then a part's start; a private one after those
		// others can name; a heading or a part's inside never. The tooling's Python counts a class lower: its exact
		// name after the swarm's own prefixes, before their parts.
		{"card_le", []string{"exact ErdosSwarm.Erdos30.IsSidon.card_le@theorem", "exact ErdosSwarm.Other.card_le@def",
			"prefix ErdosSwarm.Erdos30.card_le_h@theorem", "prefix ErdosSwarm.Erdos30.card_le_secret@theorem",
			"prefix ErdosSwarm.Erdos30.card_le_h_of_translate@theorem", "exact card_le@def",
			"part ErdosSwarm.Erdos30.min_card_le@theorem", "prefix Checker.card_le_run@def"}},
		{"Erdos30.card_le_h", []string{"exact ErdosSwarm.Erdos30.card_le_h@theorem", "prefix ErdosSwarm.Erdos30.card_le_h_of_translate@theorem"}},
		{"erdos30.card_le_h_of", []string{"prefix ErdosSwarm.Erdos30.card_le_h_of_translate@theorem"}},
		// Parts at case changes, and their starts in order with parts skipped.
		{"sidon", []string{"part ErdosSwarm.Erdos30.isSidon_card@def", "part ErdosSwarm.Erdos30.IsSidon.card_le@theorem"}},
		{"cardLeH", []string{"fuzzy ErdosSwarm.Erdos30.card_le_h@theorem", "fuzzy ErdosSwarm.Erdos30.card_le_h_of_translate@theorem"}},
		{"card_h", []string{"fuzzy ErdosSwarm.Erdos30.card_le_h@theorem", "fuzzy ErdosSwarm.Erdos30.card_le_h_of_translate@theorem"}},
		{"idon", nil},
		// A namespace by its own name; its declarations by a dotted name alone.
		{"Erdos30", []string{"exact ErdosSwarm.Erdos30@namespace"}},
		{"#other", []string{"exact ErdosSwarm.Other@namespace"}},
		{"ErdosSwarm.", []string{"prefix ErdosSwarm.Other@namespace", "prefix ErdosSwarm.Erdos30@namespace"}},
		// Every word must match, the better matched first.
		{"card sidon", []string{"part ErdosSwarm.Erdos30.IsSidon.card_le@theorem", "part ErdosSwarm.Erdos30.isSidon_card@def"}},
		// Folding: case and accents aside, and a name that isn't ASCII.
		{"ȺCARD", []string{"prefix ErdosSwarm.Other.Ⱥcard_lemma@theorem"}},
		{"inner", []string{"exact card_le.inner@def"}},
	}
	for _, c := range cases {
		got := declHits(rs, c.q, lean)
		if c.q == "ErdosSwarm." {
			got = got[:min(len(got), 2)]
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got %q\nwant %q", c.q, got, c.want)
		}
	}
}

func TestDeclarationHitsSayWhatTheyAre(t *testing.T) {
	rs := intelRepo(t, namesLean)
	ms := sortNames(rankNames(context.Background(), rs, nameTerms("card_le_h"), "", "", nil))
	h := ms[0].hit()
	s := h.Symbol
	if h.Kind != "decl" || h.Match != "exact" || h.Path != "ErdosSwarm/Erdos30.lean" || h.Lang != "lean" || s == nil ||
		s.Full != "ErdosSwarm.Erdos30.card_le_h" || s.Kind != "theorem" || s.Head != 4 || s.Line != 3 ||
		!strings.HasPrefix(s.Signature, "theorem card_le_h {F : Finset ℕ}") || !strings.Contains(s.Doc, "Sidon bound") {
		t.Fatalf("the hit: %+v %+v", h, s)
	}
	if len(h.FullRanges) != 1 || utf16Slice(s.Full, h.FullRanges[0][0], h.FullRanges[0][1]) != "card_le_h" {
		t.Errorf("full_ranges %v of %q", h.FullRanges, s.Full)
	}
	x := &Index{}
	u := x.declUses(context.Background(), "s", rs, s.Full, h.Path)
	if u == nil || u.Files != 2 || u.Total != 3 {
		t.Errorf("used in: %+v", u)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if u := x.declUses(ctx, "s", rs, "ErdosSwarm.Erdos30.min_card_le", h.Path); u != nil {
		t.Errorf("past the search's time a declaration's uses are left to the next ask: %+v", u)
	}
	if u := x.declUses(ctx, "s", rs, s.Full, h.Path); u == nil || u.Files != 2 {
		t.Errorf("uses counted before are kept: %+v", u)
	}
	ns := sortNames(rankNames(context.Background(), rs, nameTerms("Erdos30"), "", "", nil))[0].hit()
	if ns.Symbol.Kind != "namespace" || ns.Symbol.Full != "ErdosSwarm.Erdos30" || ns.Symbol.Files != 1 || ns.Symbol.Line != 1 ||
		ns.Path != "ErdosSwarm/Erdos30.lean" {
		t.Errorf("a namespace: %+v", ns.Symbol)
	}
	odd := sortNames(rankNames(context.Background(), rs, nameTerms("lemma"), "", "", nil))[0].hit()
	if r := odd.FullRanges; len(r) != 1 || utf16Slice(odd.Symbol.Full, r[0][0], r[0][1]) != "lemma" {
		t.Errorf("a range past a character that folds longer: %v of %q", r, odd.Symbol.Full)
	}
	fz := sortNames(rankNames(context.Background(), rs, nameTerms("cardLeH"), "", "", nil))[0].hit()
	var parts []string
	for _, r := range fz.FullRanges {
		parts = append(parts, utf16Slice(fz.Symbol.Full, r[0], r[1]))
	}
	if !reflect.DeepEqual(parts, []string{"card", "le", "h"}) {
		t.Errorf("a fuzzy match marks each part's start: %q", parts)
	}
}

func TestDeclarationsByKindAndHolder(t *testing.T) {
	rs := intelRepo(t, namesLean)
	changes := map[string]BlameChange{"h1": {Author: "alice", Harness: "claude-code", Head: "h1"},
		"h2": {Author: "bob", Harness: "codex", Head: "h2"}, "h3": {Author: "__proto__", Head: "h3"}}
	run := &ownersRun{head: rs.head, done: true, files: map[string]*fileCount{
		// Lines 1-6 alice's, 7-8 bob's, 9-10 no task's, 11-12 alice's and bob's alike, 13 on __proto__'s.
		"ErdosSwarm/Erdos30.lean": {runs: []heldRun{{1, 6, "h1"}, {7, 2, "h2"}, {9, 2, ""}, {11, 1, "h1"}, {12, 1, "h2"},
			{13, 10, "h3"}}},
	}}
	ms := rankNames(context.Background(), rs, nameTerms("card"), "", "", nil)
	if got := holdNames(ms, run, rs.head, false, changes); got != "counted" {
		t.Fatalf("a count of the head searched: %q", got)
	}
	held := map[string]string{}
	for _, m := range ms {
		r := &rs.names[m.row]
		if m.holder != nil {
			held[r.full] = fmt.Sprintf("%s %d/%d", m.holder.Agent, m.holder.Lines, m.holder.Of)
		}
	}
	want := map[string]string{
		"ErdosSwarm.Erdos30.card_le_h":              "alice 4/4", // lines 3-6: its doc comment and its header on
		"ErdosSwarm.Erdos30.card_le_h_of_translate": "bob 2/2",
		"ErdosSwarm.Erdos30.isSidon_card":           "__proto__ 2/2",
		"ErdosSwarm.Erdos30.IsSidon.card_le":        "__proto__ 2/2",
	}
	if !reflect.DeepEqual(held, want) {
		t.Errorf("holders:\n got %v\nwant %v", held, want)
	}
	// Each filter counts what the other leaves.
	out, kinds, holders := filterNames(ms, "theorem", "")
	if len(out) != 5 || kinds["theorem"] != 5 || kinds["def"] != 4 {
		t.Errorf("theorems: %d of them, kinds %v", len(out), kinds)
	}
	if want := []HolderCount{{"__proto__", "", 1}, {"alice", "claude-code", 1}, {"bob", "codex", 1}}; !reflect.DeepEqual(holders, want) {
		t.Errorf("the theorems' holders: %+v", holders)
	}
	out, kinds, holders = filterNames(ms, "", "__proto__")
	if len(out) != 2 || kinds["def"] != 1 || kinds["theorem"] != 1 || len(holders) != 3 || holders[0].Decls != 2 {
		t.Errorf("held by __proto__: %d, kinds %v, holders %+v", len(out), kinds, holders)
	}
	if got := holdNames(ms, &ownersRun{head: rs.head, files: map[string]*fileCount{}}, rs.head, false, changes); got != "counting" {
		t.Errorf("a count still going: %q", got)
	}
	// A count of another head holds nothing, and says it is counting while that count goes on, or the search is still
	// reading the head the count is of, as just after a restart or while the head moves.
	for _, c := range []struct {
		run      *ownersRun
		building bool
		want     string
	}{
		{&ownersRun{head: "another", done: true}, false, ""},
		{&ownersRun{head: "another", running: true}, false, "counting"},
		{&ownersRun{running: true}, false, "counting"},
		{&ownersRun{head: "newer", done: true}, true, "counting"},
		{&ownersRun{}, false, ""},
	} {
		held := rankNames(context.Background(), rs, nameTerms("card"), "", "", nil)
		if got := holdNames(held, c.run, rs.head, c.building, changes); got != c.want ||
			slices.ContainsFunc(held, func(m nameMatch) bool { return m.holder != nil }) {
			t.Errorf("a count of %q (running %v, building %v): %q, want %q", c.run.head, c.run.running, c.building, got, c.want)
		}
	}
}

// TestDeclarationsHoldersAreReadOncePerCount reads a query's holders once for each state of the owners count, ranking
// its names again for a reading the search didn't rank them for, so the code, tasks and talk the query finds never
// wait on them, and a ranked query keeps a page's worth of each reading.
func TestDeclarationsHoldersAreReadOncePerCount(t *testing.T) {
	rs := intelRepo(t, namesLean)
	x := &Index{}
	rk := &ranked{}
	run := x.ownersRun("s", "r")
	run.head, run.files = rs.head, map[string]*fileCount{}
	q := declQuery{terms: nameTerms("card")}
	read := func(kind string, ranked map[string][]nameMatch) *heldDecls {
		q.ranked = ranked
		hd, err := x.heldOf(context.Background(), rk, "s", []string{"r"}, []*repoSearch{rs}, []bool{false}, q, kind, "")
		if err != nil {
			t.Fatal(err)
		}
		return hd
	}
	all := len(rankNames(context.Background(), rs, q.terms, "", "", nil))
	first := read("", map[string][]nameMatch{"r": rankNames(context.Background(), rs, q.terms, "", "", nil)})
	if first.state["r"] != "counting" || len(first.decls) != all || first.kinds["theorem"] != 5 {
		t.Fatalf("while counting: %+v", first)
	}
	if again := read("", nil); again != first {
		t.Errorf("the same count's holders are read once")
	}
	if defs := read("def", nil); defs == first || len(defs.decls) != 4 {
		t.Errorf("each kind asked is its own reading, its names ranked again: %d", len(defs.decls))
	}
	run.mu.Lock()
	run.done = true
	run.mu.Unlock()
	if done := read("", nil); done == first || done.state["r"] != "counted" || len(done.decls) != all {
		t.Errorf("a count that moved is read again: %q", done.state["r"])
	}
	if len(rk.held) > maxHeldDecls {
		t.Errorf("%d readings kept", len(rk.held))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := x.heldOf(ctx, rk, "s", []string{"r"}, []*repoSearch{rs}, []bool{false}, q, "lemma", ""); err == nil {
		t.Errorf("a search that ended keeps no reading")
	}
}

func TestOwnersKeepEachFilesRunsWithinBounds(t *testing.T) {
	p, s, c := history(t)
	x := &Index{}
	r := repoRef{mirror: p.mirror(), head: c[3]}
	for _, st := range s.st.Repos["lib"].Steps {
		r.heads = append(r.heads, st.Head)
	}
	run := &ownersRun{files: map[string]*fileCount{}}
	if err := x.countHead(context.Background(), "s", r, s.changes(), run); err != nil {
		t.Fatal(err)
	}
	f := run.files["Pkg/New.lean"]
	if f == nil || len(f.runs) == 0 || run.runs == 0 {
		t.Fatalf("New.lean keeps no runs: %+v", f)
	}
	next, lines := int32(1), 0
	for _, rn := range f.runs {
		if rn.from != next || rn.n < 1 {
			t.Fatalf("runs cover the file in order: %+v", f.runs)
		}
		next += rn.n
		lines += int(rn.n)
	}
	total := 0
	for _, n := range f.lines {
		total += n
	}
	if lines != total {
		t.Errorf("the runs hold %d lines, the count %d", lines, total)
	}
	byHead := map[string]BlameChange{}
	for _, ch := range s.changes() {
		byHead[ch.Head] = ch
	}
	// one TWO THREE four FIVE six: alice's three lines, bob's two, carol's one.
	if h, of := f.holder(1, 100, byHead); h == nil || h.Agent != "alice" || h.Harness != "claude-code" || h.Lines != 3 || of != 6 {
		t.Errorf("the file's holder: %+v of %d", h, of)
	}
	if h, of := f.holder(2, 3, byHead); h == nil || h.Agent != "bob" || h.Lines != 2 || of != 2 {
		t.Errorf("lines two and three: %+v of %d", h, of)
	}
	if h, of := f.holder(4, 5, byHead); h != nil || of != 2 {
		t.Errorf("a tie holds for no one: %+v of %d", h, of)
	}
}

func TestDeclarationQueriesHoldUp(t *testing.T) {
	for _, q := range []string{"", "   ", "\x00\x01", `""`, "#", "## ...", "_ . _", ",,,"} {
		if got := nameTerms(q); len(got) != 0 {
			t.Errorf("nameTerms(%q) = %+v, want none", q, got)
		}
	}
	if got := nameTerms(strings.Repeat("é", 500)); len(got) != 1 || len(got[0].text) > maxQuery {
		t.Errorf("a long query is cut at a character: %+v", got)
	}
	var many []string
	for i := range 30 {
		many = append(many, fmt.Sprint("w", i))
	}
	if got := nameTerms(strings.Join(many, " ")); len(got) != maxTerms {
		t.Errorf("at most %d terms: %d", maxTerms, len(got))
	}
	if got := nameTerms(strings.Repeat("a_", 100)); len(got) != 1 || len(got[0].parts) != maxNameParts {
		t.Errorf("at most %d parts: %+v", maxNameParts, got)
	}
	got := nameTerms("\xff #Sidon,card \"x.y\" __proto__")
	var texts []string
	for _, t := range got {
		texts = append(texts, t.text)
	}
	// U+FFFD is no letter: a word of it alone is none.
	if want := []string{"sidon", "card", "x.y", "__proto__"}; !reflect.DeepEqual(texts, want) || !got[2].dotted ||
		!reflect.DeepEqual(got[3].parts, []string{"proto"}) {
		t.Errorf("hostile words: %q %+v", texts, got)
	}
	rs := intelRepo(t, map[string]string{"H.lean": "theorem «a b».c : True := trivial\ntheorem __proto__ : True := trivial\n" +
		"theorem constructor : True := trivial\ntheorem " + strings.Repeat("ő", 90) + "_x : True := trivial\n"})
	for q, want := range map[string]string{"__proto__": "exact __proto__@theorem", "constructor": "exact constructor@theorem",
		"c": "exact «a b».c@theorem", "OOOO": "prefix " + strings.Repeat("ő", 90) + "_x@theorem", "x": "part " + strings.Repeat("ő", 90) + "_x@theorem"} {
		if got := declHits(rs, q, nil); len(got) == 0 || got[0] != want {
			t.Errorf("%q: %q, want %q", q, got, want)
		}
	}
	for _, m := range rankNames(context.Background(), rs, nameTerms("x"), "", "", nil) {
		h := m.hit()
		if r := h.FullRanges; len(r) != 1 || utf16Slice(h.Symbol.Full, r[0][0], r[0][1]) != "x" {
			t.Errorf("x in %q: %v", h.Symbol.Full, r)
		}
	}
}

// TestDeclarationsHoldUpAtScale ranks 120,000 declarations, as many as the site's big test swarm has, in time for
// the queries that read every name: a short word, a fuzzy one, and one that matches none.
func TestDeclarationsHoldUpAtScale(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a large repository")
	}
	files := map[string]string{}
	for i := range 3000 {
		var b strings.Builder
		fmt.Fprintf(&b, "namespace Swarm.Level%d\n\n", i%9)
		for k := range 40 {
			fmt.Fprintf(&b, "theorem case_%d_%d (n : ℕ) : n = n := rfl\n", i, k)
		}
		fmt.Fprintf(&b, "end Swarm.Level%d\n", i%9)
		files[fmt.Sprintf("Swarm/L%d/Lemma%d.lean", i%30, i)] = b.String()
	}
	rs := intelRepo(t, files)
	if len(rs.names) != 120000+10 {
		t.Fatalf("%d names", len(rs.names))
	}
	for _, q := range []string{"c", "case_1500_7", "c_15_7", "Level6.case_1", "zzz", "a b c d e f g h"} {
		began := time.Now()
		list := sortNames(rankNames(context.Background(), rs, nameTerms(q), "", "", nil))
		page, _ := pageOf(list, 0, 20)
		for _, m := range page {
			m.hit()
		}
		took := time.Since(began)
		t.Logf("%q: %d hits in %v", q, len(list), took)
		if took > hostileSlow()*time.Second {
			t.Errorf("%q took %v", q, took)
		}
		if q == "case_1500_7" && (len(list) != 1 || nameMatchNames[list[0].class] != "exact") {
			t.Errorf("one declaration among 120,000: %d", len(list))
		}
	}
}

// TestDeclarationNamesReadInTimeOnHostileFiles lists the names of files as many declarations deep as the index reads
// of one, a Python function holding five thousand and Lean names a namespace and part a line, in milliseconds.
func TestDeclarationNamesReadInTimeOnHostileFiles(t *testing.T) {
	var py strings.Builder
	py.WriteString("def outer():\n")
	for i := range maxDecls {
		fmt.Fprintf(&py, "    def inner_%d():\n        pass\n", i)
	}
	lean := fill("", "namespace a\ntheorem t : True := trivial\n", "")
	for name, c := range map[string]struct{ lang, text string }{"nested.py": {"python", py.String()}, "deep.lean": {"lean", lean}} {
		rs, _ := hostileRepo(name, c.lang, c.text)
		took, _ := measured(rs.buildNames)
		t.Logf("%s: %d names in %v", name, len(rs.names), took)
		if took > hostileSlow()*200*time.Millisecond || len(rs.names) == 0 {
			t.Errorf("%s: %d names in %v", name, len(rs.names), took)
		}
	}
	rs, _ := hostileRepo("nested", "python", py.String())
	hidden := 0
	for _, r := range rs.names {
		if r.hidden {
			hidden++
		}
	}
	if hidden != maxDecls-1 {
		t.Errorf("the functions inside a function are its own: %d of %d hidden", hidden, len(rs.names))
	}
}

func TestPythonDeclarationHitsNameTheFunctionTheyAreInside(t *testing.T) {
	rs := intelRepo(t, map[string]string{"check.py": `def check_plane(points):
    def is_sidon(xs):
        return True

    class Local:
        pass

    return is_sidon(points)


class Plane:
    def check(self):
        def step():
            return 1

        return step()

    def _norm(self):
        return 0
`})
	want := map[string]string{"check_plane": "", "check_plane.is_sidon": "check_plane", "check_plane.Local": "check_plane",
		"Plane": "", "Plane.check": "", "Plane.check.step": "Plane.check", "Plane._norm": ""}
	got := map[string]string{}
	for _, q := range []string{"check_plane", "is_sidon", "Local", "Plane", "check", "step", "_norm"} {
		for _, m := range rankNames(context.Background(), rs, nameTerms(q), "", "", nil) {
			h := m.hit()
			got[h.Symbol.Full] = h.Inside
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inside:\n got %q\nwant %q", got, want)
	}
	for _, m := range rankNames(context.Background(), rs, nameTerms("is_sidon"), "", "", nil) {
		b, err := json.Marshal(m.hit())
		if err != nil || !strings.Contains(string(b), `"inside":"check_plane"`) {
			t.Errorf("the hit's JSON names the function it is inside: %s %v", b, err)
		}
	}
	for _, m := range rankNames(context.Background(), rs, nameTerms("_norm"), "", "", nil) {
		if b, _ := json.Marshal(m.hit()); strings.Contains(string(b), `"inside"`) {
			t.Errorf("a method is inside no function: %s", b)
		}
	}
}
