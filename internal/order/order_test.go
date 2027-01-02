package order

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func first(string) (uint64, string) { return 1, "" }

// by makes entries of author, whose person has the same name, one for each letter: "u" an urgent one, "." another.
func by(author string, class Class, kinds string) (out []Waiting) {
	for i, k := range kinds {
		out = append(out, Waiting{ID: fmt.Sprint(author, i+1), Author: author, Person: author, N: uint64(i + 1), Class: class,
			Urgent: k == 'u', Size: 100})
		if i > 0 {
			out[i].Prev = out[i-1].ID
		}
	}
	return out
}

func ids(ws []Waiting) string {
	var out []string
	for _, w := range ws {
		out = append(out, w.ID)
	}
	return strings.Join(out, " ")
}

func TestOrder(t *testing.T) {
	// The tie between two people goes by the hash, so each case has one person in a class or counts.
	for _, c := range []struct {
		name    string
		waiting [][]Waiting
		entries int
		want    string
	}{
		{"classes", [][]Waiting{by("j", Joins, "."), by("m", Members, ".."), by("v", Voters, "."), by("w", Members, "u")}, 256, "w1 v1 m1 m2 j1"},
		{"an urgent one brings those before it", [][]Waiting{by("m", Members, ".u."), by("v", Voters, ".")}, 256, "m1 m2 v1 m3"},
		{"places are kept", [][]Waiting{by("v", Voters, "....."), by("m", Members, ".")}, 4, "v1 v2 v3 m1"},
		{"for joins too", [][]Waiting{by("v", Voters, "....."), by("j", Joins, ".")}, 4, "v1 v2 v3 j1"},
		{"and used if nobody needs them", [][]Waiting{by("v", Voters, ".....")}, 4, "v1 v2 v3 v4"},
		{"one place keeps none", [][]Waiting{by("v", Voters, "."), by("m", Members, ".")}, 1, "v1"},
		{"an urgent one that doesn't fit with its own", [][]Waiting{by("v", Voters, ".u"), by("w", Members, "u")}, 1, "w1"},
		{"goes step by step", [][]Waiting{by("v", Voters, ".u"), by("w", Members, ".")}, 1, "v1"},
		{"sixteen for each person", [][]Waiting{by("v", Voters, strings.Repeat(".", 20)), by("j", Joins, ".")}, 256,
			"v1 v2 v3 v4 v5 v6 v7 v8 v9 v10 v11 v12 v13 v14 v15 v16 j1"},
		{"a gap ends a chain", [][]Waiting{by("v", Voters, "...")[1:], by("j", Joins, ".")}, 256, "j1"},
	} {
		for seed := range 5 {
			ws := slices.Concat(c.waiting...)
			rand.New(rand.NewPCG(uint64(seed), 0)).Shuffle(len(ws), func(i, j int) { ws[i], ws[j] = ws[j], ws[i] })
			if got := ids(Select([32]byte{}, first, ws, c.entries, MaxBytes, PerPerson)); got != c.want {
				t.Errorf("%s: %s, want %s", c.name, got, c.want)
			}
		}
	}
}

func TestEveryoneGoesOnceBeforeAnyoneGoesTwice(t *testing.T) {
	ws := slices.Concat(by("a", Voters, "..."), by("b", Voters, "..."), by("c", Voters, "."))
	// Two agents of one person share its turns.
	for i := range ws[:6] {
		if ws[i].Author == "b" {
			ws[i].Person = "a"
		}
	}
	orders := map[string]bool{}
	for i := range 50 {
		got := Select(sha256.Sum256([]byte{byte(i)}), first, ws, 3, MaxBytes, PerPerson)
		of := map[string]int{}
		for _, w := range got {
			of[w.Person]++
		}
		if of["a"] != 2 || of["c"] != 1 || got[2].Person != "a" {
			t.Fatalf("parent %d: %s", i, ids(got))
		}
		orders[got[0].Person] = true
	}
	if len(orders) != 2 {
		t.Error("the same person is always first")
	}
}

func TestSizes(t *testing.T) {
	ws := slices.Concat(by("a", Voters, "..."), by("m", Members, "."))
	ws[0].Size, ws[3].Size = MaxStepBytes/2, MaxStepBytes/2
	n := Need{Next: first, Limits: Limits{Entries: 256, Ends: 64}}
	if got := n.Fill(ws, nil, true); ids(got.Entries) != "a1 a2 a3" || !got.Steps {
		t.Errorf("with steps: %s", ids(got.Entries))
	}
	if got := n.Fill(ws, nil, false); ids(got.Entries) != "a1 a2 a3 m1" {
		t.Errorf("without: %s", ids(got.Entries))
	}
}

func TestSmallestBatch(t *testing.T) {
	n := Need{Next: first, Limits: Limits{Entries: 1, Ends: 1, Alone: true}, CloseDue: true}
	ws := by("v", Voters, "..")
	entry, end := Contents{Entries: ws[:1]}, Contents{Ends: 1}
	check := func(name string, n Need, c Contents, owed []Waiting, ok bool) {
		t.Helper()
		if err := n.Check(c, owed); (err == nil) != ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := n.Fill(ws, nil, true); ids(got.Entries) != "v1" || got.Ends != 0 || got.Steps {
		t.Errorf("with an entry waiting: %+v", got)
	}
	if got := n.Fill(nil, nil, true); len(got.Entries) != 0 || got.Ends != 1 || got.Steps {
		t.Errorf("with something to close: %+v", got)
	}
	check("an entry", n, entry, ws, true)
	check("an entry and a step", n, Contents{Entries: ws[:1], Steps: true}, ws, false)
	check("an entry, and it closes", n, Contents{Entries: ws[:1], Ends: 1}, ws, false)
	check("two entries", n, Contents{Entries: ws}, ws, false)
	check("it closes though an entry is owed", n, end, ws, false)
	check("it closes", n, end, nil, true)
	check("it closes, and has a step", n, Contents{Ends: 1, Steps: true}, nil, false)
	check("it closes two", n, Contents{Ends: 2}, nil, false)
	check("a step while something is to be closed", n, Contents{Steps: true}, nil, false)
	n.Aside = []Place{{ID: "v1", Author: "nobody", N: 2}}
	check("it closes, since the entry is set aside", n, end, ws, true)
	check("an entry that is set aside", n, entry, nil, false)
	n.CloseDue = false
	check("a step", n, Contents{Ends: 1, Steps: true}, nil, true)
}

func TestTwoEntriesAtOnePlace(t *testing.T) {
	a, b := by("v", Voters, "."), by("v", Voters, ".")
	a[0].ID, b[0].ID = "1", "2"
	n := Need{Next: first, Limits: Limits{Entries: 256, Ends: 64}}
	for _, c := range [][2][]Waiting{{a, b}, {b, a}} {
		if err := n.Check(Contents{Entries: c[0], Ends: 64}, c[1]); err != nil {
			t.Errorf("%s in, %s owed: %v", ids(c[0]), ids(c[1]), err)
		}
	}
	if err := n.Check(Contents{Entries: slices.Concat(a, b), Ends: 64}, nil); err == nil {
		t.Error("a batch held both")
	}
}

// random makes the entries of a few people who each have some agents. With forks, some sign two entries for one place,
// and go on from either.
func random(r *rand.Rand, forks bool) (ws []Waiting, next Tail) {
	starts := map[string]uint64{}
	for p := range 1 + r.IntN(8) {
		for a := range 1 + r.IntN(3) {
			author, class := fmt.Sprintf("a%d.%d", p, a), Class(r.IntN(3))
			starts[author] = uint64(1 + r.IntN(5))
			before := []string{""}
			for i := range r.IntN(7) {
				var here []string
				for _, twin := range []string{"", "x"}[:1+r.IntN(2)] {
					if twin != "" && (!forks || r.IntN(3) > 0) {
						continue
					}
					w := Waiting{ID: fmt.Sprintf("%s%s-%d", author, twin, i), Author: author, Person: fmt.Sprint("p", p),
						N: starts[author] + uint64(i), Prev: before[r.IntN(len(before))], Class: class, Urgent: r.IntN(4) == 0, Size: 1 + r.IntN(40)}
					ws, here = append(ws, w), append(here, w.ID)
				}
				before = here
			}
		}
	}
	return ws, func(a string) (uint64, string) { return starts[a], "" }
}

// Whoever holds a batch's entries and some of the others its leader held selects the same. So a seat finds an honest
// leader's batch right without knowing what else was waiting, and a batch without an entry owed to it wrong.
func TestSelectingAgainGivesTheSame(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	left := 0
	for i := range 30000 {
		ws, next := random(r, false)
		parent := sha256.Sum256(fmt.Append(nil, i))
		entries, bytes, per := 1+r.IntN(20), 20+r.IntN(300), 1+r.IntN(6)
		got := Select(parent, next, ws, entries, bytes, per)
		if len(got) > entries || size(got) > bytes {
			t.Fatalf("run %d: %d entries of %d bytes, over %d and %d", i, len(got), size(got), entries, bytes)
		}
		at, of := map[string]uint64{}, map[string]int{}
		in := map[string]bool{}
		for _, w := range got {
			if at[w.Author] == 0 {
				at[w.Author], _ = next(w.Author)
			}
			if w.N != at[w.Author] {
				t.Fatalf("run %d: %s is out of its chain in %s", i, w.ID, ids(got))
			}
			at[w.Author]++
			of[w.Person]++
			in[w.ID] = true
		}
		for p, n := range of {
			if n > per {
				t.Fatalf("run %d: %s has %d entries of %d", i, p, n, per)
			}
		}
		some := slices.DeleteFunc(slices.Clone(ws), func(w Waiting) bool { return !in[w.ID] && r.IntN(2) == 0 })
		r.Shuffle(len(some), func(i, j int) { some[i], some[j] = some[j], some[i] })
		if again := Select(parent, next, some, entries, bytes, per); ids(again) != ids(got) {
			t.Fatalf("run %d: %s, and from fewer %s", i, ids(got), ids(again))
		}
		if len(got) < len(ws) {
			left++
		}
	}
	if left < 10000 {
		t.Errorf("only %d runs left something out", left)
	}
}

func TestCheckFindsWhatALeaderChanged(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	found := 0
	for i := range 20000 {
		ws, next := random(r, true)
		for k := range ws {
			ws[k].Size *= MaxStepBytes / 150
		}
		cuts, aside := After([]int{4}, turns(0, "", slices.Repeat([]int{2}, r.IntN(5))...))
		if len(ws) > 0 && r.IntN(3) == 0 {
			w := ws[r.IntN(len(ws))]
			aside = append(aside, Place{ID: w.ID, Author: w.Author, N: w.N})
		}
		n := Need{Parent: sha256.Sum256(fmt.Append(nil, i)), Next: next, Limits: LimitsOf(cuts), Aside: aside, CloseDue: r.IntN(2) == 0}
		owed := slices.DeleteFunc(slices.Clone(ws), func(Waiting) bool { return r.IntN(2) == 0 })
		c := n.Fill(ws, owed, r.IntN(2) == 0)
		if err := n.Check(c, owed); err != nil {
			t.Fatalf("run %d: an honest leader's batch: %v", i, err)
		}
		if len(c.Entries) == 0 {
			continue
		}
		k := r.IntN(len(c.Entries))
		less := c
		less.Entries = slices.Delete(slices.Clone(c.Entries), k, k+1)
		if err := n.Check(less, append(slices.Clone(owed), c.Entries[k])); err == nil {
			t.Fatalf("run %d: %s without %s, which was owed", i, ids(c.Entries), c.Entries[k].ID)
		}
		if j := r.IntN(len(c.Entries)); j != k {
			swapped := c
			swapped.Entries = slices.Clone(c.Entries)
			swapped.Entries[j], swapped.Entries[k] = swapped.Entries[k], swapped.Entries[j]
			if err := n.Check(swapped, nil); err == nil {
				t.Fatalf("run %d: %s in another order", i, ids(c.Entries))
			}
			found++
		}
	}
	if found < 5000 {
		t.Errorf("only %d batches in another order", found)
	}
}

func TestOwed(t *testing.T) {
	x, y := []string{"x", "x"}, []string{"y"}
	for _, c := range []struct {
		seats int
		lists [][]string
		want  string
	}{
		{1, [][]string{x}, "x"},
		{2, [][]string{x, y}, "x y"},
		{3, [][]string{x, y}, ""},
		{3, [][]string{x, y, y}, "y"},
		{4, [][]string{x, y}, ""},
		{4, [][]string{x, x, y}, "x"},
		{7, [][]string{x, x, y, y, y}, "y"},
	} {
		if got := strings.Join(Owed(c.seats, c.lists), " "); got != c.want {
			t.Errorf("%d seats, %v: %q, want %q", c.seats, c.lists, got, c.want)
		}
	}
}

func TestList(t *testing.T) {
	var ws []Waiting
	for i := range 40 {
		ws = append(ws, by(fmt.Sprint("v", i), Voters, "......")...)
		ws = append(ws, by(fmt.Sprint("m", i), Members, "......")...)
	}
	of, class := map[string]int{}, map[byte]int{}
	for _, id := range List([32]byte{1}, first, ws) {
		class[id[0]]++
		of[id[:len(id)-1]]++
	}
	if class['v'] != 48 || class['m'] != 16 {
		t.Errorf("listed %v", class)
	}
	if got := List([32]byte{1}, first, by("v", Voters, "......")); len(got) != 4 {
		t.Errorf("%d entries of one person", len(got))
	}
	if most := slices.Max(slices.Collect(maps.Values(of))); most > 4 {
		t.Errorf("%d entries of one person", most)
	}
}

// What an author signed after an entry goes only with that entry, and of two for one place the one that is owed goes.
func TestForks(t *testing.T) {
	a, b := by("v", Voters, ".."), by("v", Voters, "..")
	b[0].ID, b[1].ID, b[1].Prev = "w1", "w2", "w1"
	both := slices.Concat(b, a)
	n := Need{Next: first, Limits: Limits{Entries: 256, Ends: 64}}
	if got := n.Fill(both, nil, false); ids(got.Entries) != "v1 v2" {
		t.Errorf("with two chains: %s", ids(got.Entries))
	}
	if got := n.Fill(slices.Concat(a[:1], b), nil, false); ids(got.Entries) != "v1" {
		t.Errorf("with the next of the other: %s", ids(got.Entries))
	}
	if got := n.Fill(both, b, false); ids(got.Entries) != "w1 w2" {
		t.Errorf("with the other chain owed: %s", ids(got.Entries))
	}
	// One that leaders failed with goes before all others for its place, if the leader holds it.
	n.Failing = []Place{{ID: "gone", Author: "v", N: 1}, {ID: "w1", Author: "v", N: 1}, {ID: "v1", Author: "v", N: 1}}
	if got := n.Fill(both, a[:1], false); ids(got.Entries) != "w1 w2" {
		t.Errorf("with the other one failing: %s", ids(got.Entries))
	}
	// An entry that can't go next, or a place that isn't its own, keeps no other out.
	later, broken := b[0], b[0]
	later.ID, later.N = "x2", 2
	broken.ID, broken.Prev = "x1", "gone"
	for what, p := range map[string]Place{
		"a later place":             {ID: "x2", Author: "v", N: 2},
		"another's place":           {ID: "v2", Author: "v", N: 1},
		"one after another history": {ID: "x1", Author: "v", N: 1},
	} {
		n.Failing = []Place{p}
		if got := n.Fill(slices.Concat(a, []Waiting{later, broken}), nil, false); ids(got.Entries) != "v1 v2" {
			t.Errorf("with %s failing: %s", what, ids(got.Entries))
		}
	}
	n.Failing = nil
	// A leader who holds one that is too large for any batch still puts in the one that the others listed.
	a[0].Size = MaxBytes + 1
	c := n.Fill(both, b[:1], false)
	if err := n.Check(c, b[:1]); err != nil || len(c.Entries) == 0 {
		t.Errorf("an honest leader's %s: %v", ids(c.Entries), err)
	}
	if err := n.Check(Contents{Entries: []Waiting{a[0], b[1]}, Ends: 64}, nil); err == nil {
		t.Error("a batch goes on from an entry that it doesn't hold")
	}
}

// The author's next entry can be in the batch that sets the one before it aside. A join set aside leaves its place free.
func TestTheNextAfterOneSetAside(t *testing.T) {
	ws := by("v", Voters, "...")
	n := Need{Next: func(string) (uint64, string) { return 5, "" }, Limits: Limits{Entries: 256, Ends: 64}}
	for i := range ws {
		ws[i].N = uint64(5 + i)
	}
	n.Aside = []Place{{ID: ws[0].ID, Author: ws[0].Author, N: 5}}
	if got := n.Fill(ws, nil, false); ids(got.Entries) != "v2 v3" {
		t.Errorf("after the first is set aside: %s", ids(got.Entries))
	}
	j := by("j", Joins, "..")
	j[1].N, j[1].Prev = 1, ""
	n.Next, n.Aside = first, []Place{{ID: j[0].ID, Author: j[0].Author, N: 1}}
	if got := n.Fill(j, nil, false); ids(got.Entries) != "j2" {
		t.Errorf("after a join is set aside: %s", ids(got.Entries))
	}
}

// Two entries of one author in a row can be set aside at once, whatever their ids are. The one after them is next.
func TestTwoInARowSetAside(t *testing.T) {
	next := func(author string) (uint64, string) {
		if author == "new" {
			return 1, ""
		}
		return 5, "z"
	}
	turn := func(view uint64, e Place) Turn { return Turn{View: view, Leader: "a", Only: e, Refused: 1} }
	first, second, other := Place{"y", "ann", 5}, Place{"x", "ann", 6}, Place{"w", "bob", 5}
	_, aside := After([]int{1}, []Turn{turn(1, first), turn(2, second), turn(3, other)})
	if want := []Place{first, second, other}; !slices.Equal(aside, want) || !slices.Equal(Fits(next, aside), want) {
		t.Fatalf("set aside: %v", aside)
	}
	if n, prev := (Need{Next: next, Aside: aside}).next("ann"); n != 7 || prev != "x" {
		t.Fatalf("the author's next is %d after %s", n, prev)
	}
	for _, c := range []struct{ in, out []Place }{
		{[]Place{second}, nil},
		{[]Place{{"x", "ann", 5}, first, second}, []Place{{"x", "ann", 5}, second}},
		{[]Place{{"z", "ann", 4}, other}, []Place{other}},
		{[]Place{{"j1", "new", 1}, {"j2", "new", 1}, {"j3", "new", 2}}, []Place{{"j1", "new", 1}, {"j2", "new", 1}}},
	} {
		if got := Fits(next, c.in); !slices.Equal(got, c.out) {
			t.Errorf("of %v there fit %v", c.in, got)
		}
	}
}
