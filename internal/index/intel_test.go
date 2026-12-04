package index

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var intelLean = map[string]string{
	"Pkg/Basic.lean": `import Mathlib.Data.Nat.Basic

/-! # Basics: sq is mentioned here, in a comment -/

namespace Pkg

/-- The square of a number. -/
def sq (n : ℕ) : ℕ := n * n

theorem sq_pos {n : ℕ} (h : 0 < n) : 0 < sq n := Nat.mul_pos h h

private theorem secret : True := trivial

protected theorem guarded : True := trivial

theorem uses_guarded : True := guarded

namespace Inner

theorem deep : sq 2 = 4 := rfl

end Inner

structure Box where
  val : ℕ

def Box.double (b : Box) : ℕ := 2 * b.val

theorem Box.double_eq (b : Box) : double b = 2 * b.val := rfl

theorem in_own_namespace (b : Box) : Box.double b = b.double := rfl

end Pkg

theorem top_level : True := trivial
`,
	"Pkg/Use.lean": `import Pkg.Basic

namespace Pkg

theorem uses_sq : sq 3 = 9 := rfl

theorem uses_deep : Inner.deep = Inner.deep := rfl

end Pkg

open Pkg in
theorem opened : sq 1 = 1 := rfl

theorem not_opened : sq 1 = 1 := rfl

theorem qualified : Pkg.sq 2 = 4 := rfl

theorem params (sq : ℕ) (h : sq = 1) : sq = 1 := h

section
open Pkg
theorem in_section : sq 0 = 0 := rfl
end

theorem after_section : sq 0 = 0 := rfl

theorem root_ref : _root_.top_level = _root_.top_level := rfl

theorem field_use (b : Pkg.Box) : b.double = b.double := rfl

theorem secret_use : Pkg.secret = Pkg.secret := rfl

theorem binders : (fun sq => sq) 1 = 1 ∧ ∀ sq : ℕ, sq = sq := by
  constructor
  · rfl
  · intro sq
    rfl

theorem tactics : Pkg.sq 1 = 1 := by
  obtain ⟨sq, hsq⟩ : ∃ n : ℕ, n = 1 := ⟨1, rfl⟩
  have h := sq
  exact Pkg.sq_pos (by norm_num) |>.trans_le (by simp [Pkg.sq])

def text : String := "sq is in a string"
`,
	"Pkg/Amb.lean": `namespace A
theorem dup : True := trivial
end A

namespace B
theorem dup : True := trivial
end B

open A B

theorem which : True := dup

variable (dup : ℕ)

theorem shadowed : dup = dup := rfl
`,
}

var intelPython = map[string]string{
	"tool/core.py": `"""Core helpers."""
import os


def helper(x):
    """Doubles x.

    Twice as much.
    """
    return 2 * x


class Base:
    def shared(self):
        return 1


class Thing(Base):
    def run(self):
        return self.shared() + self.step()

    def step(self):
        return helper(3)


def main():
    helper = 1  # a local hides the function
    return helper


def constructor():
    return __proto__()


def __proto__():
    return "helper"
`,
	"tool/cli.py": `from core import helper, Thing
import core as c


def go(n=helper(0)):
    t = Thing()
    return helper(1) + c.helper(2) + t.run() + c.Thing().step()


def shadow(helper):
    return helper
`,
}

// intelPyScope is Python whose class bodies hold names its methods don't see, as Python's scoping has it.
var intelPyScope = map[string]string{
	"scope/legb.py": `def helper():
    return 1


class A:
    def helper(self):
        return 2

    def go(self):
        return helper()


class R:
    def run(self):
        run = 3
        return run

    def cover(self, table):
        return table

    def table(self, n):
        table = [n]
        return table

    def again(self):
        return self.table(1)


class B:
    def make(self):
        return 1

    made = make

    def use(self):
        return make()


def outer():
    def extend(xs):
        return xs

    items = []
    items.extend([1])
    return extend(items)
`,
	"scope/other.py": `def lists(cert):
    seen = []
    seen.extend([1])
    return cert.table(2)
`,
}

// intelLeanSpaces is Lean whose dotted namespace commands open the namespaces on their way.
var intelLeanSpaces = map[string]string{
	"Deep/Space.lean": `namespace Deep.Space

theorem inner : True := trivial

end Deep.Space

theorem t1 : Deep.Space.inner = Deep.Space.inner := rfl

open Deep in
theorem t2 : Space.inner = Space.inner := rfl

namespace Outer

namespace X.Y

def v : Nat := 1

end X.Y

theorem w : Outer.X.Y.v = 1 := rfl

end Outer
`,
}

// lineOf is the line, from 1, of a file's first line that holds text.
func lineOf(t *testing.T, file, text string) int {
	t.Helper()
	for i, l := range strings.Split(file, "\n") {
		if strings.Contains(l, text) {
			return i + 1
		}
	}
	t.Fatalf("no line holds %q", text)
	return 0
}

func intelRepo(t *testing.T, files ...map[string]string) *repoSearch {
	t.Helper()
	all := map[string]string{}
	for _, f := range files {
		for p, text := range f {
			all[p] = text
		}
	}
	mirror, sha := commitFiles(t, t.TempDir(), all)
	return readTestRepo(t, mirror, sha, nil)
}

// linkRow is one use as a test reads it: its line, its text, and the full names and paths it means.
type linkRow struct {
	Line    int
	Name    string
	Targets string
	Sure    bool
	How     string
}

func symbolsFor(t *testing.T, x *Index, rs *repoSearch, p string) (Symbols, []linkRow) {
	t.Helper()
	s, err := x.symbolsIn(context.Background(), "s", "lib", rs, false, p)
	if err != nil {
		t.Fatal(p, err)
	}
	d := rs.c.docs[rs.byPath[p]]
	var rows []linkRow
	for _, u := range s.Uses {
		r := s.Resolved[u[3]]
		text, _ := d.line(u[0])
		if got := utf16Slice(text, u[1], u[1]+u[2]); got != r.Name {
			t.Errorf("%s:%d: a use's columns hold %q, not %q", p, u[0], got, r.Name)
		}
		var to []string
		for _, i := range r.Symbols {
			to = append(to, s.Symbols[i].Full)
		}
		for _, i := range r.Elsewhere {
			to = append(to, s.Elsewhere[i].Full+"@"+s.Elsewhere[i].Path)
		}
		rows = append(rows, linkRow{u[0], r.Name, strings.Join(to, " "), r.Sure, r.How})
	}
	return s, rows
}

func has(rows []linkRow, line int, name string) []linkRow {
	var out []linkRow
	for _, r := range rows {
		if r.Line == line && r.Name == name {
			out = append(out, r)
		}
	}
	return out
}

func TestLeanNamesResolveAsLeanReadsThem(t *testing.T) {
	rs := intelRepo(t, intelLean)
	x := &Index{}
	s, basic := symbolsFor(t, x, rs, "Pkg/Basic.lean")
	_, use := symbolsFor(t, x, rs, "Pkg/Use.lean")
	_, amb := symbolsFor(t, x, rs, "Pkg/Amb.lean")
	want := []struct {
		rows          []linkRow
		line          int
		name, targets string
		sure          bool
		how           string
	}{
		{basic, 10, "sq", "Pkg.sq", true, "scope"},
		{basic, 20, "sq", "Pkg.sq", true, "scope"},
		{basic, 27, "Box", "Pkg.Box", true, "scope"},
		// Inside theorem Box.double_eq, Lean reads names in Pkg.Box as well.
		{basic, 29, "double", "Pkg.Box.double", true, "scope"},
		{basic, 31, "double", "Pkg.Box.double", true, "scope"},
		{basic, 31, "Box", "Pkg.Box", true, "scope"},
		{use, 1, "Pkg.Basic", "Pkg.Basic@Pkg/Basic.lean", true, "module"},
		{use, 5, "sq", "Pkg.sq@Pkg/Basic.lean", true, "scope"},
		{use, 7, "deep", "Pkg.Inner.deep@Pkg/Basic.lean", true, "scope"},
		{use, 7, "Inner", "Pkg.Inner@Pkg/Basic.lean", true, "namespace"},
		{use, 11, "Pkg", "Pkg Pkg@Pkg/Basic.lean", true, "namespace"},
		{use, 12, "sq", "Pkg.sq@Pkg/Basic.lean", true, "scope"},
		{use, 16, "Pkg", "Pkg Pkg@Pkg/Basic.lean", true, "namespace"},
		{use, 16, "sq", "Pkg.sq@Pkg/Basic.lean", true, "scope"},
		{use, 22, "sq", "Pkg.sq@Pkg/Basic.lean", true, "scope"},
		{use, 27, "top_level", "top_level@Pkg/Basic.lean", true, "scope"},
		{use, 29, "double", "Pkg.Box.double@Pkg/Basic.lean", true, "field"},
		{use, 29, "Box", "Pkg.Box@Pkg/Basic.lean", true, "scope"},
		{amb, 11, "dup", "A.dup B.dup", false, "scope"},
	}
	for _, w := range want {
		got := has(w.rows, w.line, w.name)
		if len(got) == 0 || got[0].Targets != w.targets || got[0].Sure != w.sure || got[0].How != w.how {
			t.Errorf("line %d %s: %+v, want %s sure=%v %s", w.line, w.name, got, w.targets, w.sure, w.how)
		}
	}
	for _, none := range []struct {
		rows []linkRow
		line int
		name string
	}{
		{basic, 3, "sq"},       // a comment
		{basic, 16, "guarded"}, // protected: not by its last part alone
		{basic, 10, "sq_pos"},  // where it is declared
		{use, 14, "sq"},        // no namespace opens it here
		{use, 18, "sq"},        // a parameter
		{use, 25, "sq"},        // the section's open has ended
		{use, 31, "secret"},    // private to its own file
		{use, 33, "sq"},        // a fun and a ∀ binder
		{use, 36, "sq"},        // intro
		{use, 40, "sq"},        // obtain
		{use, 41, "sq"},        // what obtain bound
		{use, 44, "sq"},        // a string
		{amb, 15, "dup"},       // a variable
		{use, 1, "Mathlib"},    // a module the repository doesn't have
		{basic, 1, "Mathlib.Data.Nat.Basic"},
	} {
		if got := has(none.rows, none.line, none.name); len(got) != 0 {
			t.Errorf("line %d %s is linked: %+v", none.line, none.name, got)
		}
	}
	if got := has(use, 42, "sq_pos"); len(got) != 1 || !got[0].Sure {
		t.Errorf("a name after a tactic's local of the same name: %+v", got)
	}
	if got := has(basic, 31, "double"); len(got) != 2 || got[1].How != "field" || !got[1].Sure {
		t.Errorf("b.double with b : Box: %+v", got)
	}
	// The outline: namespaces and declarations in order, nested, with signatures and doc comments.
	var outline []string
	for _, sym := range s.Symbols {
		outline = append(outline, fmt.Sprintf("%s %s %d-%d d%d", sym.Kind, sym.Full, sym.Line, sym.End, sym.Depth))
	}
	wantOutline := []string{"namespace Pkg 5-33 d0", "def Pkg.sq 7-9 d1", "theorem Pkg.sq_pos 10-11 d1",
		"theorem Pkg.secret 12-13 d1", "theorem Pkg.guarded 14-15 d1", "theorem Pkg.uses_guarded 16-17 d1",
		"namespace Pkg.Inner 18-22 d1", "theorem Pkg.Inner.deep 20-21 d2", "structure Pkg.Box 24-26 d1",
		"def Pkg.Box.double 27-28 d1", "theorem Pkg.Box.double_eq 29-30 d1", "theorem Pkg.in_own_namespace 31-32 d1",
		"theorem top_level 35-35 d0"}
	if !reflect.DeepEqual(outline, wantOutline) {
		t.Errorf("outline:\n got %q\nwant %q", outline, wantOutline)
	}
	sq := s.Symbols[1]
	if sq.Signature != "def sq (n : ℕ) : ℕ" || sq.Doc != "The square of a number." || sq.Head != 8 || sq.Col != 4 {
		t.Errorf("sq: %+v", sq)
	}
	if s.Symbols[3].Private != true || s.Symbols[0].Files != 2 {
		t.Errorf("secret is private and Pkg opened in two files: %+v %+v", s.Symbols[3], s.Symbols[0])
	}
}

func TestPythonNamesResolveThroughImportsAndClasses(t *testing.T) {
	rs := intelRepo(t, intelPython)
	x := &Index{}
	s, core := symbolsFor(t, x, rs, "tool/core.py")
	_, cli := symbolsFor(t, x, rs, "tool/cli.py")
	want := []struct {
		rows          []linkRow
		line          int
		name, targets string
		sure          bool
		how           string
	}{
		{core, 20, "shared", "Base.shared", true, "scope"},
		{core, 20, "step", "Thing.step", true, "scope"},
		{core, 23, "helper", "helper", true, "scope"},
		{core, 32, "__proto__", "__proto__", true, "scope"},
		{core, 18, "Base", "Base", true, "scope"},
		{cli, 1, "core", "tool.core@tool/core.py", true, "module"},
		{cli, 1, "helper", "helper@tool/core.py", true, "import"},
		{cli, 1, "Thing", "Thing@tool/core.py", true, "import"},
		{cli, 5, "helper", "helper@tool/core.py", true, "import"},
		{cli, 6, "Thing", "Thing@tool/core.py", true, "import"},
		{cli, 7, "c", "tool.core@tool/core.py", true, "import"},
		{cli, 7, "run", "Thing.run@tool/core.py", false, "field"},
	}
	for _, w := range want {
		got := has(w.rows, w.line, w.name)
		if len(got) == 0 || got[0].Targets != w.targets || got[0].Sure != w.sure || got[0].How != w.how {
			t.Errorf("line %d %s: %+v, want %s sure=%v %s", w.line, w.name, got, w.targets, w.sure, w.how)
		}
	}
	if got := has(cli, 7, "helper"); len(got) != 2 || got[1].Targets != "helper@tool/core.py" || !got[1].Sure {
		t.Errorf("helper and c.helper: %+v", got)
	}
	for _, none := range []struct {
		rows []linkRow
		line int
		name string
	}{
		{core, 28, "helper"}, // a local
		{core, 29, "helper"},
		{core, 5, "helper"},  // where it is declared
		{core, 36, "helper"}, // a string
		{cli, 11, "helper"},  // a parameter
		{cli, 7, "step"},     // a method of a call's value
		{core, 2, "os"},      // a module the repository doesn't have
	} {
		if got := has(none.rows, none.line, none.name); len(got) != 0 {
			t.Errorf("line %d %s is linked: %+v", none.line, none.name, got)
		}
	}
	helper := s.Symbols[0]
	if helper.Signature != "def helper(x):" || helper.Doc != "Doubles x.\n\nTwice as much." || helper.Kind != "def" {
		t.Errorf("helper: %+v", helper)
	}
	if run := s.Symbols[4]; run.Full != "Thing.run" || run.Depth != 1 || run.Signature != "def run(self):" {
		t.Errorf("Thing.run: %+v", run)
	}
}

// TestPythonClassBodiesHideFromTheirMethods reads names as Python's LEGB rule does: a method sees its own names, the
// functions around it and the module, not its class's members, which only the class body itself and self reach; and a
// function nested in another is nobody's attribute.
func TestPythonClassBodiesHideFromTheirMethods(t *testing.T) {
	rs := intelRepo(t, intelPyScope)
	x := &Index{}
	text := intelPyScope["scope/legb.py"]
	_, rows := symbolsFor(t, x, rs, "scope/legb.py")
	_, other := symbolsFor(t, x, rs, "scope/other.py")
	at := func(s string) int { return lineOf(t, text, s) }
	for _, w := range []struct {
		line          int
		name, targets string
	}{
		{at("return helper()"), "helper", "helper"},
		{at("return self.table(1)"), "table", "R.table"},
		{at("made = make"), "make", "B.make"},
		{at("return extend(items)"), "extend", "outer.extend"},
	} {
		got := has(rows, w.line, w.name)
		if len(got) != 1 || got[0].Targets != w.targets || !got[0].Sure {
			t.Errorf("line %d %s: %+v, want %s, sure", w.line, w.name, got, w.targets)
		}
	}
	for _, none := range []struct {
		line int
		name string
	}{
		{at("run = 3"), "run"},
		{at("return run"), "run"},
		{at("def cover(self, table)"), "table"},
		{at("return table"), "table"},
		{at("table = [n]"), "table"},
		{at("table = [n]") + 1, "table"},
		{at("return make()"), "make"},
		{at("items.extend([1])"), "extend"},
	} {
		if got := has(rows, none.line, none.name); len(got) != 0 {
			t.Errorf("line %d %s is linked: %+v", none.line, none.name, got)
		}
	}
	if got := has(other, 3, "extend"); len(got) != 0 {
		t.Errorf("a list's extend may be a nested function: %+v", got)
	}
	if got := has(other, 4, "table"); len(got) != 1 || got[0].Sure || got[0].Targets != "R.table@scope/legb.py" || got[0].How != "field" {
		t.Errorf("cert.table by its name alone: %+v", got)
	}
	r, err := x.referencesIn(context.Background(), "s", "lib", rs, false, "R.table", "", 0, 100)
	if err != nil || r.Total != 1 || r.Files != 1 || r.Maybe != 1 || r.MaybeFiles != 1 || len(r.Hits) != 2 {
		t.Errorf("R.table: %v %d sure in %d files, %d maybe in %d: %+v", err, r.Total, r.Files, r.Maybe, r.MaybeFiles, r.Hits)
	}
	r, err = x.referencesIn(context.Background(), "s", "lib", rs, false, "outer.extend", "", 0, 100)
	if err != nil || r.Total != 1 || r.Maybe != 0 || r.MaybeFiles != 0 {
		t.Errorf("outer.extend: %v %+v", err, r)
	}
}

// TestDottedNamespacesOpenTheirPrefixes links every part of a qualified name, the namespaces a dotted namespace
// command opens on its way included, and an open of one.
func TestDottedNamespacesOpenTheirPrefixes(t *testing.T) {
	rs := intelRepo(t, intelLeanSpaces)
	x := &Index{}
	text := intelLeanSpaces["Deep/Space.lean"]
	_, rows := symbolsFor(t, x, rs, "Deep/Space.lean")
	t1, t2, w := lineOf(t, text, "theorem t1"), lineOf(t, text, "theorem t2"), lineOf(t, text, "theorem w")
	for _, c := range []struct {
		line          int
		name, targets string
		how           string
	}{
		{t1, "Deep", "Deep@Deep/Space.lean", "namespace"},
		{t1, "Space", "Deep.Space", "namespace"},
		{t1, "inner", "Deep.Space.inner", "scope"},
		{t2 - 1, "Deep", "Deep@Deep/Space.lean", "namespace"},
		{t2, "inner", "Deep.Space.inner", "scope"},
		{w, "Outer", "Outer", "namespace"},
		{w, "X", "Outer.X@Deep/Space.lean", "namespace"},
		{w, "Y", "Outer.X.Y", "namespace"},
		{w, "v", "Outer.X.Y.v", "scope"},
	} {
		got := has(rows, c.line, c.name)
		if len(got) == 0 || got[0].Targets != c.targets || !got[0].Sure || got[0].How != c.how {
			t.Errorf("line %d %s: %+v, want %s %s", c.line, c.name, got, c.targets, c.how)
		}
	}
	d, err := x.definitionIn(context.Background(), "lib", rs, false, "Deep", "", 0)
	if err != nil || len(d.Targets) != 1 || d.How != "namespace" || d.Targets[0].Full != "Deep" || d.Targets[0].Name != "Deep" ||
		d.Targets[0].Line != 1 || d.Targets[0].Col != 10 || d.Targets[0].Files != 1 {
		t.Errorf("Deep: %v %+v", err, d)
	}
}

// TestCodeViewsHoldASearchSlotThroughTheirWork has a long references answer hold one of the MaxSearches slots the
// searches share from its start to its end, and wait for one when every slot is taken.
func TestCodeViewsHoldASearchSlotThroughTheirWork(t *testing.T) {
	files := map[string]string{"Big/Base.lean": "namespace Big\n\ntheorem base : True := trivial\n\nend Big\n"}
	for i := 0; i < 200; i++ {
		var b strings.Builder
		b.WriteString("namespace Big\n\n")
		for k := 0; k < 60; k++ {
			fmt.Fprintf(&b, "theorem c_%d_%d : True := by\n  have := base\n  have := base\n  exact base\n\n", i, k)
		}
		b.WriteString("end Big\n")
		files[fmt.Sprintf("Big/F%d.lean", i)] = b.String()
	}
	rs := intelRepo(t, files)
	x := &Index{}
	s := x.searcher()
	for range MaxSearches {
		s.sem <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	_, err := x.referencesIn(ctx, "s", "lib", rs, false, "Big.base", "", 0, 10)
	cancel()
	if err != context.DeadlineExceeded {
		t.Fatalf("with every slot taken, an answer waits for one: %v", err)
	}
	<-s.sem
	done := make(chan References)
	go func() {
		r, err := x.referencesIn(context.Background(), "s", "lib", rs, false, "Big.base", "", 0, 10)
		if err != nil {
			t.Error(err)
		}
		done <- r
	}()
	began := time.Now()
	for len(s.sem) < MaxSearches {
		if time.Since(began) > 10*time.Second {
			t.Fatal("the answer never took a slot")
		}
		time.Sleep(time.Millisecond)
	}
	var samples []bool
	for {
		select {
		case r := <-done:
			last := len(samples)
			for last > 0 && !samples[last-1] {
				last-- // after it gave the slot back
			}
			held := 0
			for _, h := range samples[:last] {
				if h {
					held++
				}
			}
			if r.Total != 36000 || held < 3 || held != last || held*2 < len(samples) {
				t.Errorf("%d uses; of %d samples while it worked, the slot was held in %d, up to the %dth", r.Total, len(samples), held, last)
			}
			if len(s.sem) != MaxSearches-1 {
				t.Errorf("the answer gave its slot back: %d taken", len(s.sem))
			}
			return
		default:
		}
		samples = append(samples, len(s.sem) == MaxSearches)
		time.Sleep(time.Millisecond)
	}
}

func TestReferencesAreEveryUseThatMeansIt(t *testing.T) {
	rs := intelRepo(t, intelLean, intelPython)
	x := &Index{}
	ctx := context.Background()
	r, err := x.referencesIn(ctx, "s", "lib", rs, false, "Pkg.sq", "", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range r.Hits {
		got = append(got, fmt.Sprintf("%s:%d %s", h.Path, h.Line, h.In))
		if text := utf16Slice(h.Text, h.Col, h.Col+h.Len); text != "sq" {
			t.Errorf("%s:%d: its columns hold %q", h.Path, h.Line, text)
		}
	}
	want := []string{"Pkg/Basic.lean:10 Pkg.sq_pos", "Pkg/Basic.lean:20 Pkg.Inner.deep", "Pkg/Use.lean:5 Pkg.uses_sq",
		"Pkg/Use.lean:12 opened", "Pkg/Use.lean:16 qualified", "Pkg/Use.lean:22 in_section", "Pkg/Use.lean:39 tactics",
		"Pkg/Use.lean:42 tactics"}
	if !reflect.DeepEqual(got, want) || r.Total != len(want) || r.Maybe != 0 || r.Files != 2 || r.Truncated {
		t.Errorf("references of Pkg.sq: %d sure, %d maybe, %d files\n got %q\nwant %q", r.Total, r.Maybe, r.Files, got, want)
	}
	if len(r.Declarations) != 1 || r.Declarations[0].Path != "Pkg/Basic.lean" || r.Declarations[0].Head != 8 {
		t.Errorf("the declaration: %+v", r.Declarations)
	}
	// Paging: three at a time, as the cursor gives them.
	var paged []string
	for offset := 0; ; {
		p, err := x.referencesIn(ctx, "s", "lib", rs, false, "Pkg.sq", "", offset, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range p.Hits {
			paged = append(paged, fmt.Sprintf("%s:%d %s", h.Path, h.Line, h.In))
		}
		if p.Cursor == "" {
			break
		}
		fmt.Sscan(p.Cursor, &offset)
	}
	if !reflect.DeepEqual(paged, want) {
		t.Errorf("paged: %q", paged)
	}
	// An ambiguous use counts as maybe for each declaration it may mean.
	for _, name := range []string{"A.dup", "B.dup"} {
		r, err := x.referencesIn(ctx, "s", "lib", rs, false, name, "", 0, 100)
		if err != nil || r.Total != 0 || r.Maybe != 1 || len(r.Hits) != 1 || r.Hits[0].Sure {
			t.Errorf("%s: %v %+v", name, err, r)
		}
	}
	r, err = x.referencesIn(ctx, "s", "lib", rs, false, "helper", "tool/core.py", 0, 100)
	if err != nil || r.Total != 5 || r.Maybe != 0 || r.Files != 2 {
		t.Errorf("helper: %v %d sure %d maybe in %d files: %+v", err, r.Total, r.Maybe, r.Files, r.Hits)
	}
	r, err = x.referencesIn(ctx, "s", "lib", rs, false, "Thing.run", "", 0, 100)
	if err != nil || r.Total != 0 || r.Maybe != 1 {
		t.Errorf("Thing.run by its name alone: %v %+v", err, r)
	}
	if _, err := x.referencesIn(ctx, "s", "lib", rs, false, "Pkg.nothing", "", 0, 100); err != ErrNotFound {
		t.Errorf("a declaration the repository doesn't have: %v", err)
	}
}

func TestDefinitionReadsANameWhereItIsWritten(t *testing.T) {
	rs := intelRepo(t, intelLean, intelPython)
	x := &Index{}
	for _, c := range []struct {
		name, path string
		line       int
		want, how  string
		sure       bool
	}{
		{"sq", "Pkg/Use.lean", 5, "Pkg.sq@Pkg/Basic.lean:8", "scope", true},
		{"Inner.deep", "Pkg/Use.lean", 7, "Pkg.Inner.deep@Pkg/Basic.lean:20", "scope", true},
		{"deep", "Pkg/Use.lean", 7, "Pkg.Inner.deep@Pkg/Basic.lean:20", "scope", true},
		{"sq", "Pkg/Use.lean", 18, "", "local", false},
		{"sq_pos", "Pkg/Basic.lean", 10, "Pkg.sq_pos@Pkg/Basic.lean:10", "scope", true},
		{"dup", "Pkg/Amb.lean", 11, "A.dup@Pkg/Amb.lean:2 B.dup@Pkg/Amb.lean:6", "scope", false},
		{"Thing", "tool/cli.py", 6, "Thing@tool/core.py:18", "import", true},
		{"sq", "", 0, "Pkg.sq@Pkg/Basic.lean:8", "scope", true},
		{"Pkg.Inner.deep", "", 0, "Pkg.Inner.deep@Pkg/Basic.lean:20", "scope", true},
		{"Pkg.Inner", "", 0, "Pkg.Inner@Pkg/Basic.lean:18", "namespace", true},
		{"constructor", "", 0, "constructor@tool/core.py:31", "scope", true},
		{"nothing_here", "", 0, "", "", false},
	} {
		d, err := x.definitionIn(context.Background(), "lib", rs, false, c.name, c.path, c.line)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range d.Targets {
			got = append(got, fmt.Sprintf("%s@%s:%d", s.Full, s.Path, s.Head))
		}
		if strings.Join(got, " ") != c.want || d.How != c.how || d.Sure != c.sure {
			t.Errorf("%s at %s:%d: %q %s sure=%v, want %q %s sure=%v", c.name, c.path, c.line, got, d.How, d.Sure, c.want, c.how, c.sure)
		}
	}
}

func TestCodeViewsRefuseWhatTheyCantTake(t *testing.T) {
	x := quiet(New(t.TempDir(), func() ([]string, error) { return nil, nil }))
	ctx := context.Background()
	bad := func(err error) bool { return err != nil && strings.Contains(fmt.Sprintf("%T", err), "badSearch") }
	for _, p := range []string{"", "../x", "a//b", "a\x00b", strings.Repeat("a/", 600)} {
		if _, err := x.SymbolsOf(ctx, "oas1x", "lib", p); !bad(err) {
			t.Errorf("symbols of %q: %v", p, err)
		}
	}
	for _, c := range []struct {
		name, path string
		line       int
	}{{"", "", 0}, {"a b", "", 0}, {"a\nb", "", 0}, {"a..b", "", 0}, {".a", "", 0}, {"a(b)", "", 0},
		{strings.Repeat("a", 201), "", 0}, {"\xff", "", 0}, {"a", "x.lean", 0}, {"a", "", 3}, {"a", "../x", 1}, {"a", "x", -1}} {
		if _, err := x.DefinitionOf(ctx, "oas1x", "lib", c.name, c.path, c.line); !bad(err) {
			t.Errorf("definition of %+v: %v", c, err)
		}
	}
	for _, cur := range []string{"x", "-1", "01", "99999"} {
		if _, err := x.ReferencesOf(ctx, "oas1x", "lib", "a", "", cur, 10); !bad(err) {
			t.Errorf("references at cursor %q: %v", cur, err)
		}
	}
	if _, err := x.SymbolsOf(ctx, "oas1x", "lib", "a.lean"); err != ErrNotFound {
		t.Errorf("a swarm the index doesn't follow: %v", err)
	}
	if _, err := x.SymbolsOf(ctx, "oas1x", "", "a.lean"); !bad(err) {
		t.Errorf("no repository: %v", err)
	}

	// Hostile code: names that are a plain object's own keys, unbalanced brackets, an unclosed comment and string.
	rs := intelRepo(t, map[string]string{
		"h/__proto__.lean": "theorem constructor : True := trivial\ntheorem uses : True := constructor\n" +
			"theorem x : ((( := ⟨⟨ ⟩ \"unclosed\n/- open /- nested -/ constructor\n",
		"h/hasOwnProperty.py": "def hasOwnProperty():\n    return toString()\n\ndef toString():\n    '''unclosed\n",
		"h/empty.lean":        "\n",
		"h/« ».lean":          "theorem «a b».c : True := trivial\ntheorem d : True := «a b».c\n",
	})
	_, rows := symbolsFor(t, &Index{}, rs, "h/__proto__.lean")
	if got := has(rows, 2, "constructor"); len(got) != 1 || got[0].Targets != "constructor" {
		t.Errorf("constructor: %+v", rows)
	}
	if got := has(rows, 4, "constructor"); len(got) != 0 {
		t.Errorf("inside an unclosed comment: %+v", got)
	}
	_, rows = symbolsFor(t, &Index{}, rs, "h/hasOwnProperty.py")
	if got := has(rows, 2, "toString"); len(got) != 1 || got[0].Targets != "toString" {
		t.Errorf("toString: %+v", rows)
	}
	if s, rows := symbolsFor(t, &Index{}, rs, "h/empty.lean"); len(s.Symbols) != 0 || len(rows) != 0 {
		t.Errorf("an empty file: %+v", s)
	}
	_, rows = symbolsFor(t, &Index{}, rs, "h/« ».lean")
	if got := has(rows, 2, "c"); len(got) != 1 || got[0].Targets != "«a b».c" {
		t.Errorf("a quoted name: %+v", rows)
	}
	if r, err := (&Index{}).referencesIn(ctx, "s", "lib", rs, false, "«a b».c", "", 0, 10); err != nil || r.Total != 1 || !validName("«a b».c") || validName("a b") {
		t.Errorf("a quoted name's references: %v %+v", err, r)
	}
}

func TestOutlineScopes(t *testing.T) {
	lean := "import A.B\nimport C\n\nnamespace X.Y\nopen Z (p q)\nopen W hiding r\nopen scoped V\nvariable {n : ℕ} (hn : 0 < n)\n" +
		"  [inst : Fintype α]\nend Y\ntheorem t : True := trivial\nend X\nopen Q in\ntheorem u : True := trivial\n" +
		"theorem v : True := trivial\nmutual\ndef a : ℕ := 0\nend\ntheorem w : True := trivial\n"
	ds, sc := outline("lean", lean, lineStarts(lean))
	var got []string
	for _, s := range sc {
		got = append(got, fmt.Sprintf("%c %s %d-%d ns=%s %c %v in=%v", s.kind, s.name, s.line, s.end, s.ns, cmpOr(s.mode, '-'), s.names, s.in))
	}
	want := []string{"i A.B 1-19 ns= - [] in=false", "i C 2-19 ns= - [] in=false", "n X.Y 4-10 ns=X.Y - [] in=false",
		"o Z 5-10 ns=X.Y o [p q] in=false", "o W 6-10 ns=X.Y h [r] in=false", "v  8-10 ns= - [n hn inst] in=false",
		"o Q 13-14 ns= - [] in=true"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lean scopes:\n got %q\nwant %q", got, want)
	}
	var full []string
	for _, d := range ds {
		full = append(full, d.full)
	}
	if want := []string{"X.t", "u", "v", "a", "w"}; !reflect.DeepEqual(full, want) {
		t.Errorf("names through end Y and a mutual block: %q", full)
	}
	py := "import a.b as c, d\nfrom .e import (f,\n    g as h)\n\ndef k():\n    '''\nimport fake\ndef fake():\n    '''\n    from m import n\n    return n\n\nx = 1\n"
	ds, sc = outline("python", py, lineStarts(py))
	got = nil
	for _, s := range sc {
		got = append(got, fmt.Sprintf("%s %v %d-%d", s.name, s.names, s.line, s.end))
	}
	want = []string{"a.b [ c] 1-13", "d [ d] 1-13", ".e [f f] 2-13", ".e [g h] 2-13", "m [n n] 10-12"}
	if !reflect.DeepEqual(got, want) || len(ds) != 1 || ds[0].end != 12 {
		t.Errorf("python scopes:\n got %q\nwant %q\n%+v", got, want, ds)
	}
	held := (&sdoc{text: lean, starts: lineStarts(lean), scopes: sc}).held()
	if bare := (&sdoc{text: lean, starts: lineStarts(lean)}).held(); held <= bare {
		t.Errorf("a file's scopes count in what the search holds: %d, %d without", held, bare)
	}
}

func cmpOr(b, or byte) byte {
	if b == 0 {
		return or
	}
	return b
}

func TestTokensSkipCommentsAndStrings(t *testing.T) {
	lean := "theorem h' : 'a' = 'a' := by -- sq\n  /- sq /- sq -/ sq -/ exact «x.y».z (.inl h) \"sq\\\"sq\" a..b\n"
	var got []string
	for _, tk := range leanTokens(lean) {
		if tk.kind == tokName {
			got = append(got, fmt.Sprintf("%s%v", tokText(lean, tk), map[bool]string{true: "·", false: ""}[tk.dot]))
		}
	}
	if want := []string{"theorem", "h'", "by", "exact", "«x.y».z", "inl·", "h", "a", "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("lean names: %q, want %q", got, want)
	}
	py := "x = f'{sq}' + r\"sq\" + '''sq\nsq''' # sq\ny = a.b.c(\n  z)\n"
	got = nil
	for _, tk := range pyTokens(py) {
		if tk.kind == tokName || tk.kind == tokNewline {
			got = append(got, tokText(py, tk)+map[bool]string{true: "⏎", false: ""}[tk.kind == tokNewline])
		}
	}
	if want := []string{"x", "⏎", "y", "a.b.c", "z", "⏎"}; !reflect.DeepEqual(got, want) {
		t.Errorf("python names: %q, want %q", got, want)
	}
}

// TestCodeViewsHoldUpAtScale reads 3,001 Lean files, as many as the site's big test swarm has, each using a lemma
// one of them declares, and answers a file's outline and the lemma's uses in time and within bounds.
func TestCodeViewsHoldUpAtScale(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a large repository")
	}
	files := map[string]string{"Swarm/Base.lean": "namespace Swarm\n\n/-- The base. -/\ntheorem base_lemma : True := trivial\n\nend Swarm\n"}
	for i := 0; i < 3000; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, "import Swarm.Base\n\nnamespace Swarm.Level%d\n\nopen Swarm\n\n", i%9)
		for k := 0; k < 40; k++ {
			fmt.Fprintf(&b, "/-- Case %d of %d. -/\ntheorem case_%d_%d (n : ℕ) : n + %d = %d + n := by\n  have := base_lemma\n  exact Nat.add_comm _ _\n\n", k, i, i, k, k, k)
		}
		fmt.Fprintf(&b, "end Swarm.Level%d\n", i%9)
		files[fmt.Sprintf("Swarm/L%d/Lemma%d.lean", i%30, i)] = b.String()
	}
	mirror, sha := commitFiles(t, t.TempDir(), files)
	rs := readTestRepo(t, mirror, sha, nil)
	if rs.files != 3001 || rs.held > MaxSearchBytes {
		t.Fatalf("%d files, %d bytes held", rs.files, rs.held)
	}
	x := &Index{}
	// The race detector slows this work some twentyfold; the bounds hold for the index as it runs.
	slow := time.Duration(1)
	if raceDetector {
		slow = 20
	}
	began := time.Now()
	s, err := x.symbolsIn(context.Background(), "s", "lib", rs, false, "Swarm/L0/Lemma1500.lean")
	if took := time.Since(began); err != nil || len(s.Symbols) != 41 || len(s.Uses) != 42 || took > slow*time.Second {
		t.Errorf("a file's symbols: %v, %d symbols and %d uses in %v", err, len(s.Symbols), len(s.Uses), took)
	}
	began = time.Now()
	r, err := x.referencesIn(context.Background(), "s", "lib", rs, false, "Swarm.base_lemma", "", 0, 100)
	took := time.Since(began)
	t.Logf("%d uses of base_lemma in %d files, %d listed, in %v", r.Total, r.Files, len(r.Hits), took)
	if err != nil || !r.Truncated || r.Total != 120000 || r.Files != 3000 || len(r.Hits) != 100 || took > slow*20*time.Second {
		t.Errorf("120,000 uses: %v, %d counted, truncated %v, in %v", err, r.Total, r.Truncated, took)
	}
	began = time.Now()
	again, _ := x.referencesIn(context.Background(), "s", "lib", rs, false, "Swarm.base_lemma", "", 100, 100)
	if took := time.Since(began); took > slow*100*time.Millisecond || again.Hits[0] == r.Hits[0] {
		t.Errorf("the next page comes from what the first found, in %v", took)
	}
	if !slices.IsSortedFunc(r.Hits, func(a, b RefHit) int { return strings.Compare(a.Path, b.Path) }) {
		t.Error("hits are by path")
	}
}

// TestCodeViewsHoldUpOnMangledCode reads the fixtures cut and spliced at random, with stray quotes, guillemets,
// comment marks and bytes that aren't UTF-8, as members may write them: every answer comes back, its uses within
// the file's lines, and nothing panics.
func TestCodeViewsHoldUpOnMangledCode(t *testing.T) {
	seed := uint64(1)
	next := func(n int) int {
		seed = seed*6364136223846793005 + 1442695040888963407
		return int(seed>>33) % n
	}
	bits := []string{"«", "»", "\"", "'''", "/-", "-/", "--", "\xff", "(", ")", "⟨", ".", "\n", " ", "open ", "namespace ", "end ", "import ", "from . import "}
	sources := []string{}
	for _, m := range []map[string]string{intelLean, intelPython} {
		for _, text := range m {
			sources = append(sources, text)
		}
	}
	x := &Index{}
	for round := 0; round < 300; round++ {
		text := sources[next(len(sources))]
		for k := next(8); k >= 0; k-- {
			at := next(len(text) + 1)
			switch next(3) {
			case 0:
				text = text[:at] + bits[next(len(bits))] + text[at:]
			case 1:
				text = text[:at] + text[min(len(text), at+next(40)):]
			default:
				other := sources[next(len(sources))]
				from := next(len(other) + 1)
				text = text[:at] + other[from:min(len(other), from+next(200))] + text[at:]
			}
		}
		lang := []string{"lean", "python"}[round%2]
		d := &sdoc{text: text, starts: lineStarts(text), lang: lang, repo: "lib", path: fmt.Sprintf("m/F%d.%s", round, map[string]string{"lean": "lean", "python": "py"}[lang])}
		d.decls, d.scopes = outline(lang, d.text, d.starts)
		rs := &repoSearch{name: "lib", head: fmt.Sprint(round), c: buildCorpus([]*sdoc{d})}
		rs.defs = defsOf(rs.c.docs)
		rs.buildIntel()
		s, err := x.symbolsIn(context.Background(), "s", "lib", rs, false, d.path)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		for _, u := range s.Uses {
			if u[0] < 1 || u[0] > d.lineCount() || u[3] >= len(s.Resolved) {
				t.Fatalf("round %d: use %v outside the file's %d lines", round, u, d.lineCount())
			}
		}
		for _, sym := range s.Symbols {
			if sym.Full == "" {
				continue
			}
			if _, err := x.referencesIn(context.Background(), "s", "lib", rs, false, sym.Full, d.path, 0, 10); err != nil && err != ErrNotFound && sym.Kind != "namespace" {
				t.Fatalf("round %d: references of %q: %v", round, sym.Full, err)
			}
		}
		if _, err := x.definitionIn(context.Background(), "lib", rs, false, "sq", d.path, 1+next(d.lineCount())); err != nil {
			t.Fatalf("round %d: definition: %v", round, err)
		}
	}
}
