package index

import (
	"fmt"
	"reflect"
	"testing"
)

// heldFixture is namesLean read by the search, with its owners counted: in Erdos30.lean, lines 1-6 and 11-12 alice's,
// 7-8 and the next bob's, 9-10 no change's, 13-22 __proto__'s; tools/check.py bob's whole.
func heldFixture(t *testing.T) heldIn {
	rs := intelRepo(t, namesLean)
	return heldIn{name: "lib", head: rs.head, counted: rs.head, done: true, rs: rs,
		byHead: map[string]BlameChange{"h1": {Author: "alice", Head: "h1"}, "h2": {Author: "bob", Head: "h2"},
			"h3": {Author: "__proto__", Head: "h3"}},
		files: map[string]*fileCount{
			"ErdosSwarm/Erdos30.lean": {lines: map[string]int{"h1": 8, "h2": 2, "": 2, "h3": 10},
				runs: []heldRun{{1, 6, "h1"}, {7, 2, "h2"}, {9, 2, ""}, {11, 2, "h1"}, {13, 10, "h3"}}},
			"tools/check.py": {lines: map[string]int{"h2": 14}, runs: []heldRun{{1, 14, "h2"}}},
			"README.md":      {lines: map[string]int{"h1": 3}, runs: []heldRun{{1, 3, "h1"}}},
			"logo.png":       {skip: "binary"},
		}}
}

func TestHoldsCountLinesLeadsAndDeclarations(t *testing.T) {
	in := heldFixture(t)
	a := holdsOf("alice", []heldIn{in})
	if len(a.Repos) != 1 || a.Repos[0] != (HeldRepo{Name: "lib", Head: in.head, Counted: in.head, Decls: "counted", Lines: 11,
		Files: 2, Leads: 1, Of: 39, Declared: 2}) {
		t.Errorf("alice's repository: %+v", a.Repos)
	}
	// Her private theorem is hers to count, not to name.
	if f := a.Files[0]; f.Path != "ErdosSwarm/Erdos30.lean" || f.Lines != 8 || f.Of != 22 || f.Lead || f.Decls != 2 ||
		!reflect.DeepEqual(f.Kinds, map[string]int{"theorem": 2}) || !reflect.DeepEqual(f.Names, []string{"ErdosSwarm.Erdos30.card_le_h"}) {
		t.Errorf("alice's Lean file: %+v", f)
	}
	if f := a.Files[1]; f.Path != "README.md" || f.Lang != "markdown" || !f.Lead || f.Decls != 0 {
		t.Errorf("a heading is no declaration, but the lines are hers: %+v", f)
	}
	if want := []HeldLang{{"lean", 8, 1}, {"markdown", 3, 1}}; !reflect.DeepEqual(a.Langs, want) {
		t.Errorf("alice's languages: %+v", a.Langs)
	}
	if want := []HeldFolder{{"lib", "ErdosSwarm", 8, 1, 22, 2}}; !reflect.DeepEqual(a.Folders, want) {
		t.Errorf("alice's folders, the root's files in none: %+v", a.Folders)
	}

	p := holdsOf("__proto__", []heldIn{in})
	if f := p.Files[0]; !f.Lead || f.Decls != 2 || !reflect.DeepEqual(f.Kinds, map[string]int{"def": 1, "theorem": 1}) ||
		!reflect.DeepEqual(f.Names, []string{"ErdosSwarm.Erdos30.IsSidon.card_le", "ErdosSwarm.Erdos30.isSidon_card"}) {
		t.Errorf("a member named __proto__ is counted as any other: %+v", f)
	}

	b := holdsOf("bob", []heldIn{in})
	if f := b.Files[0]; f.Path != "tools/check.py" || f.Lang != "python" || f.Decls != 5 ||
		!reflect.DeepEqual(f.Kinds, map[string]int{"def": 4, "class": 1}) || len(f.Names) != 3 || f.Names[0] != "Checker" {
		t.Errorf("bob's Python, its private and nested functions counted but not named, its class first: %+v", f)
	}
	if !reflect.DeepEqual(b.Kinds, map[string]int{"def": 4, "class": 1, "theorem": 1}) || b.Repos[0].Declared != 6 {
		t.Errorf("bob's kinds: %v, %d declared", b.Kinds, b.Repos[0].Declared)
	}

	none := holdsOf("carol", []heldIn{in})
	if len(none.Files) != 0 || len(none.Langs) != 0 || len(none.Folders) != 0 || len(none.Kinds) != 0 ||
		none.Repos[0].Lines != 0 || none.Repos[0].Of != 39 {
		t.Errorf("one who holds nothing: %+v", none)
	}
}

func TestHoldsSayHowFarTheirCountsAre(t *testing.T) {
	base := heldFixture(t)
	for _, c := range []struct {
		name     string
		change   func(*heldIn)
		decls    string
		building bool
		declared int
	}{
		{"a count still going", func(in *heldIn) { in.done = false }, "counting", true, 2},
		{"a count of an older head", func(in *heldIn) { in.head = "newer" }, "counted", true, 2},
		{"a search still reading", func(in *heldIn) { in.rs, in.reading = nil, true }, "counting", false, 0},
		{"a search of another commit, stopped", func(in *heldIn) { in.counted = "older" }, "", true, 0},
		{"no count yet", func(in *heldIn) { in.counted, in.files = "", nil }, "", true, 0},
	} {
		in := base
		c.change(&in)
		r := holdsOf("alice", []heldIn{in}).Repos[0]
		if r.Decls != c.decls || r.Building != c.building || r.Declared != c.declared {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

func TestHoldsListTheFilesHeldMostAndCountTheRest(t *testing.T) {
	in := heldIn{name: "lib", head: "h", counted: "h", done: true, byHead: map[string]BlameChange{"h1": {Author: "alice", Head: "h1"}},
		files: map[string]*fileCount{}}
	for i := range MaxHeldFiles + 5 {
		in.files[fmt.Sprintf("d%d/e/f/%03d.txt", i%30, i)] = &fileCount{lines: map[string]int{"h1": i + 1}}
	}
	h := holdsOf("alice", []heldIn{in})
	if len(h.Files) != MaxHeldFiles || h.More != 5 || h.Files[0].Lines != MaxHeldFiles+5 || len(h.Folders) != MaxHeldFolders ||
		h.Folders[0].Path != "d14" || h.Folders[1].Path != "d14/e" {
		t.Errorf("%d files and %d more, the first %+v; %d folders, the first %+v", len(h.Files), h.More, h.Files[0], len(h.Folders), h.Folders[:2])
	}
}

// A folder's count is of everything under it, so a folder one level deep is never less than one below it, and lists
// ahead of it.
func TestHoldsCountAFolderWithEverythingUnderIt(t *testing.T) {
	in := heldIn{name: "lib", head: "h", counted: "h", done: true,
		byHead: map[string]BlameChange{"h1": {Author: "alice", Head: "h1"}, "h2": {Author: "bob", Head: "h2"}},
		files: map[string]*fileCount{
			"A/top.lean":      {lines: map[string]int{"h1": 5, "h2": 5}},
			"A/B/mid.lean":    {lines: map[string]int{"h1": 7}},
			"A/B/C/deep.lean": {lines: map[string]int{"h1": 2, "h2": 8}},
			"A/D/other.lean":  {lines: map[string]int{"h2": 4}},
			"top.lean":        {lines: map[string]int{"h1": 1}},
			"Z/only-bob.lean": {lines: map[string]int{"h2": 9}},
		}}
	h := holdsOf("alice", []heldIn{in})
	want := []HeldFolder{{"lib", "A", 14, 3, 31, 0}, {"lib", "A/B", 9, 2, 17, 0}}
	if !reflect.DeepEqual(h.Folders, want) {
		t.Errorf("alice's folders: %+v", h.Folders)
	}
}
