package order

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// turns makes a turn for each word of says, from view 1 of epoch on: "-" a turn nobody refused, a number that many seats
// who did, with entry e alone in the batch, led by a new leader each time.
func turns(epoch int, e string, refused ...int) (out []Turn) {
	for i, n := range refused {
		out = append(out, Turn{Epoch: epoch, View: uint64(i + 1), Leader: fmt.Sprint("p", i), Only: lone(e), Refused: n})
	}
	return out
}

func TestLimitsFall(t *testing.T) {
	full := Limits{Entries: 256, Ends: 64}
	for _, c := range []struct {
		name  string
		seats []int
		turns []Turn
		want  Limits
	}{
		{"none", []int{4}, nil, full},
		{"one silent leader of four", []int{4}, turns(0, "", 0), full},
		{"two in a row", []int{4}, turns(0, "", 0, 0), Limits{Entries: 64, Ends: 16}},
		{"one refused", []int{4}, turns(0, "", 2), Limits{Entries: 64, Ends: 16}},
		{"one liar refuses", []int{4}, turns(0, "", 1), full},
		{"a refusal starts the row again", []int{4}, turns(0, "", 0, 2, 0), Limits{Entries: 64, Ends: 16}},
		{"two refused", []int{4}, turns(0, "", 2, 2), Limits{Entries: 16, Ends: 4}},
		{"three refused", []int{4}, turns(0, "", 2, 2, 2), Limits{Entries: 4, Ends: 1}},
		{"four refused", []int{4}, turns(0, "", 2, 2, 2, 2), Limits{Entries: 1, Ends: 1, Alone: true}},
		{"no less than one", []int{4}, turns(0, "", 2, 2, 2, 2, 2, 2), Limits{Entries: 1, Ends: 1, Alone: true}},
		{"a gap breaks the row", []int{4}, []Turn{{View: 1}, {View: 3}}, full},
		{"two certificates of one view are one turn", []int{4}, []Turn{{View: 1}, {View: 1}}, full},
		{"a row goes on in the next epoch", []int{4, 4}, []Turn{{View: 5}, {Epoch: 1, View: 1}}, Limits{Entries: 64, Ends: 16}},
		{"three seats, one turn", []int{3}, turns(0, "", 0), Limits{Entries: 64, Ends: 16}},
		{"four seats became three", []int{4, 3}, turns(1, "", 0), full},
		{"three seats refuse by their own number", []int{4, 3}, turns(1, "", 1), Limits{Entries: 64, Ends: 16}},
		{"a turn of no epoch of this log", []int{4}, turns(1, "", 2, 2), full},
	} {
		if cuts, _ := After(c.seats, c.turns); LimitsOf(cuts) != c.want {
			got := LimitsOf(cuts)
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestSetAside(t *testing.T) {
	by := func(epoch int, view uint64, leader, only string, refused int) Turn {
		return Turn{Epoch: epoch, View: view, Leader: leader, Only: lone(only), Refused: refused}
	}
	for _, c := range []struct {
		name  string
		seats []int
		turns []Turn
		want  []string
	}{
		{"one leader", []int{4}, []Turn{by(0, 1, "a", "x", 2)}, nil},
		{"two leaders", []int{4}, []Turn{by(0, 1, "a", "x", 2), by(0, 2, "b", "x", 2)}, []string{"x"}},
		{"one leader twice", []int{4}, []Turn{by(0, 1, "a", "x", 2), by(0, 5, "a", "x", 2)}, nil},
		{"different entries", []int{4}, []Turn{by(0, 1, "a", "x", 2), by(0, 2, "b", "y", 2)}, nil},
		{"too few say so", []int{4}, []Turn{by(0, 1, "a", "x", 2), by(0, 2, "b", "x", 1)}, nil},
		{"lost turns between", []int{4}, []Turn{by(0, 1, "a", "x", 2), by(0, 2, "c", "", 0), by(0, 3, "b", "x", 2)}, []string{"x"}},
		{"across a continuation", []int{4, 4}, []Turn{by(0, 9, "a", "x", 2), by(1, 1, "b", "x", 2)}, []string{"x"}},
		{"four seats became three: one leader isn't enough", []int{4, 3}, []Turn{by(1, 1, "a", "x", 1)}, nil},
		{"four seats became three: two are", []int{4, 3}, []Turn{by(0, 3, "a", "x", 2), by(1, 1, "b", "x", 1)}, []string{"x"}},
		{"another log's epoch", []int{4}, []Turn{by(0, 1, "a", "x", 2), by(1, 1, "b", "x", 2)}, nil},
		{"two at once", []int{1}, []Turn{by(0, 1, "a", "y", 1), by(0, 2, "a", "x", 1)}, []string{"x", "y"}},
	} {
		if _, aside := After(c.seats, c.turns); !slices.Equal(names(aside), c.want) {
			t.Errorf("%s: %v, want %v", c.name, aside, c.want)
		}
	}
	liar := by(0, 2, "b", "x", 2)
	liar.Only.N++
	if _, aside := After([]int{4}, []Turn{by(0, 1, "a", "x", 2), liar}); aside != nil {
		t.Errorf("leaders who name its place differently: %v", aside)
	}
}

// A certificate more never makes a limit larger or takes an entry back, in whatever order they come.
// The entry that most leaders failed with alone comes first. One that failed with others, or wasn't refused, isn't there.
func TestFailing(t *testing.T) {
	x, y, z := Place{ID: "x", Author: "a", N: 2}, Place{ID: "y", Author: "a", N: 2}, Place{ID: "z", Author: "a", N: 2}
	turns := []Turn{{View: 1, Leader: "p", Only: y, Refused: 3}, {View: 2, Leader: "q", Only: x, Refused: 3}, {View: 3, Leader: "r", Only: y, Refused: 3},
		{View: 4, Leader: "s", Refused: 4}, {View: 5, Leader: "s", Only: z, Refused: 2}, {View: 6, Leader: "q", Only: x, Refused: 3}}
	if got := Failing([]int{7}, turns); !slices.Equal(got, []Place{y, x}) {
		t.Errorf("failing are %v", got)
	}
}

func TestMoreTurnsNeverRaiseALimit(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		seats := make([]int, 1+r.IntN(3))
		for i := range seats {
			seats[i] = 1 + r.IntN(10)
		}
		var all []Turn
		for e, n := range seats {
			for v := range r.IntN(8) {
				all = append(all, Turn{Epoch: e, View: uint64(v + 1), Leader: fmt.Sprint(r.IntN(n)),
					Only: lone([]string{"", "x", "y"}[r.IntN(3)]), Refused: r.IntN(n + 1)})
			}
		}
		r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		most, aside := After(seats, all)
		least := LimitsOf(most)
		for i := range all {
			cuts, fewer := After(seats, all[i+1:])
			some := LimitsOf(cuts)
			if some.Entries < least.Entries || some.Ends < least.Ends || some.Alone && !least.Alone {
				t.Fatalf("seats %v, turns %+v: %+v, and with fewer %+v", seats, all, least, some)
			}
			for _, id := range fewer {
				if !slices.Contains(aside, id) {
					t.Fatalf("seats %v, turns %+v: %v is set aside only with fewer", seats, all, id)
				}
			}
		}
	}
}

func TestLimitsGrowBackOneByOne(t *testing.T) {
	for _, c := range [][3]int{{0, 0, 0}, {0, 2, 2}, {4, 0, 3}, {1, 0, 0}, {4, 1, 4}, {3, 1, 3}, {2, 4, 4}} {
		if got := Cuts(c[0], c[1]); got != c[2] {
			t.Errorf("after %d and %d more: %d, want %d", c[0], c[1], got, c[2])
		}
	}
}

func lone(id string) Place {
	if id == "" {
		return Place{}
	}
	return Place{ID: id, Author: id, N: 2}
}

func names(aside []Place) (out []string) {
	for _, e := range aside {
		out = append(out, e.ID)
	}
	return out
}
