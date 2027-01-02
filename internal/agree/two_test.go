package agree

import (
	"fmt"
	"math/bits"
	"slices"
	"strings"
	"testing"
)

// step is a link of a small history: "alone" with who goes on, "seat" with who gets one from a seat alone, "X" and "Y" with a
// batch that one of the two can't know to be certified, "E" with a batch that ends an epoch, in which someone may come or go,
// and "released" after it. A second version of one is marked.
type step struct {
	what, who string
	second    bool
}

type history []step

// seats are who signs at its end, and everyone who ever had a vote, the first in front.
func (h history) seats() (now, voted []string) {
	now, voted = []string{"A", "B"}, []string{"A", "B"}
	for _, s := range h {
		switch s.what {
		case "alone":
			now = []string{s.who}
		case "E-":
			now = slices.DeleteFunc(slices.Clone(now), func(p string) bool { return p == s.who })
		case "E+", "seat":
			now = append(slices.Clone(now), s.who)
			if !slices.Contains(voted, s.who) {
				voted = append(voted, s.who)
			}
		}
	}
	return now, voted
}

func (h history) path() (p Path) {
	id := ID{}
	for i, s := range h {
		id = hashOf("test", fmt.Sprint(id, s))
		l := Link{ID: id}
		switch s.what {
		case "alone":
			l.Alone = s.who
			l.Old, _ = h[:i].seats()
			if h[max(0, i-1)].what[0] == 'E' { // it still is the epoch before
				l.Old, _ = h[:i-1].seats()
			}
		case "released":
			l.Old, _ = h[:i-1].seats()
		}
		p = append(p, l)
	}
	return p
}

func (h history) with(s ...step) history { return append(slices.Clone(h), s...) }

// histories are all up to a length: with batches in flight, and with epochs that end.
func histories(length int, flight, ends bool) (all []history) {
	next := []history{nil}
	for len(next) > 0 {
		all = append(all, next...)
		var more []history
		for _, h := range next {
			now, _ := h.seats()
			switch len(now) {
			case 1:
				for _, p := range []string{"A", "B", "C", "D"} {
					if !slices.Contains(now, p) {
						more = append(more, h.with(step{what: "seat", who: p}))
					}
				}
			case 2:
				for _, p := range now {
					more = append(more, h.with(step{what: "alone", who: p}))
					if flight {
						more = append(more, h.with(step{what: "X"}, step{what: "alone", who: p}), h.with(step{what: "Y"}, step{what: "alone", who: p}))
					}
				}
				if !ends {
					break
				}
				last := []step{{what: "E"}, {what: "E-", who: now[0]}, {what: "E-", who: now[1]}}
				for _, p := range []string{"C", "D"} {
					if !slices.Contains(now, p) {
						last = append(last, step{what: "E+", who: p})
					}
				}
				for _, e := range last {
					more = append(more, h.with(e, step{what: "released"}))
					left, _ := h.with(e).seats()
					for _, p := range now {
						if slices.Contains(left, p) {
							more = append(more, h.with(e, step{what: "alone", who: p}))
						}
					}
				}
			}
		}
		next = slices.DeleteFunc(more, func(h history) bool { return len(h) > length })
	}
	return all
}

// distinct are these histories once each, and with seconds also with each link in a second version.
func distinct(hs []history, seconds bool) (out []history) {
	had := map[string]bool{}
	for _, h := range hs {
		n := 1
		if seconds {
			n = 1 << len(h)
		}
		for m := range n {
			g := slices.Clone(h)
			for i := range g {
				g[i].second = m>>i&1 == 1
			}
			if k := fmt.Sprint(g); !had[k] {
				had[k], out = true, append(out, g)
			}
		}
	}
	return out
}

// canMeet says whether two histories can come from two honest seats: after the last common batch each has at most one that
// isn't final and then a start, and not both by one. Or one went on alone, and the other had both signatures for the next epoch.
func canMeet(x, y history) bool {
	i := 0
	for i < min(len(x), len(y)) && x[i] == y[i] {
		i++
	}
	if i == min(len(x), len(y)) {
		return true
	}
	if k := []string{x[i].what, y[i].what}; slices.Contains(k, "alone") && slices.Contains(k, "released") {
		return true
	}
	start := func(h history) string {
		if h[i].what == "alone" {
			return h[i].who
		}
		if strings.Contains("XY", h[i].what) && i+1 < len(h) && h[i+1].what == "alone" {
			return h[i+1].who
		}
		return ""
	}
	return start(x) != "" && start(y) != "" && start(x) != start(y)
}

// TestTheRuleForTwoLogs tries small histories of two seats against each other. The rule names one log for each pair, never
// three in a ring, so whichever two meet first, everyone ends with the same one.
func TestTheRuleForTwoLogs(t *testing.T) {
	for _, c := range []struct {
		name string
		all  []history
		meet func(x, y history) bool
	}{
		{"both honest", distinct(append(histories(5, false, true), histories(5, true, true)...), false), canMeet},
		{"anything", distinct(append(histories(3, true, true), histories(4, false, true)...), true), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			n := len(c.all)
			paths := make([]Path, n)
			for i, h := range c.all {
				paths[i] = h.path()
			}
			wins, loses := make([][]uint64, n), make([][]uint64, n)
			for i := range n {
				wins[i], loses[i] = make([]uint64, n/64+1), make([]uint64, n/64+1)
			}
			pairs, same := 0, 0
			for i := range n {
				for j := range i {
					if c.meet != nil && !c.meet(c.all[i], c.all[j]) {
						continue
					}
					at, apart := Apart(paths[i], paths[j])
					if !apart {
						continue
					}
					_, voted := c.all[i][:at].seats()
					x, y := Known{Path: paths[i]}, Known{Path: paths[j]}
					a, _ := Choose([2]Known{x, y}, voted)
					if b, _ := Choose([2]Known{y, x}, voted); b.Keep != 1-a.Keep || b.Bar != a.Bar {
						t.Fatalf("%v and %v: %v, and the other way round %v", c.all[i], c.all[j], a, b)
					}
					pairs++
					if a.Bar == SameClaim {
						same++
					}
					w, l := i, j
					if a.Keep == 1 {
						w, l = j, i
					}
					wins[w][l/64] |= 1 << (l % 64)
					loses[l][w/64] |= 1 << (w % 64)
				}
			}
			if pairs == 0 || c.meet != nil && same > 0 || c.meet == nil && same == 0 {
				t.Errorf("%d pairs, in %d of them the same claim", pairs, same)
			}
			for i := range n {
				for w, of := range wins[i] {
					for ; of != 0; of &= of - 1 {
						j := w*64 + bits.TrailingZeros64(of)
						for v := range wins[j] {
							if both := wins[j][v] & loses[i][v]; both != 0 {
								t.Fatalf("a ring: %v, %v, %v", c.all[i], c.all[j], c.all[v*64+bits.TrailingZeros64(both)])
							}
						}
					}
				}
			}
		})
	}
}

// TestWhoseLogStays has the cases that the design names.
func TestWhoseLogStays(t *testing.T) {
	alone := func(p string) step { return step{what: "alone", who: p} }
	e, released := step{what: "E"}, step{what: "released"}
	grown := history{alone("B"), {what: "seat", who: "C"}, alone("C"), {what: "seat", who: "D"}}
	for _, c := range []struct {
		keep, other history
		bar         Bar
	}{
		{history{alone("A")}, history{alone("B")}, NoBar},
		{history{alone("A")}, grown, NoBar},
		{history{{what: "X"}, alone("A")}, history{alone("B")}, NoBar},
		{history{e, alone("A")}, history{e, released}, WasReleased},
		{history{e, released}, history{e, alone("B")}, WasReleased},
		{history{{what: "X"}, alone("A")}, history{{what: "Y"}}, NoStart},
	} {
		at, _ := Apart(c.keep.path(), c.other.path())
		_, voted := c.keep[:at].seats()
		x, y := Known{Path: c.keep.path(), Seen: 5}, Known{Path: c.other.path(), Seen: 5}
		if got, apart := Choose([2]Known{x, y}, voted); !apart || got != (Choice{0, c.bar}) {
			t.Errorf("%v and %v: %+v, %v", c.keep, c.other, got, apart)
		}
	}
	if _, apart := Choose([2]Known{{Path: grown.path()}, {Path: grown[:2].path()}}, []string{"A", "B"}); apart {
		t.Error("a log and its beginning are two logs")
	}
}

// TestWhatBarsADrop goes through what keeps software from dropping the second seat's log by itself.
func TestWhatBarsADrop(t *testing.T) {
	id := func(s string) ID { return hashOf("test", s) }
	two := []string{"A", "B"}
	logs := func() [2]Known {
		start := func(p string) Link { return Link{ID: id(p), Alone: p, At: 1000, Old: two, By: []string{p}} }
		return [2]Known{
			{Path: Path{{ID: id("both"), Final: true, By: two}, {ID: id("x")}, start("A"), {ID: id("a"), Final: true, By: []string{"A"}}}, Clock: 1000 + dayRounds, Seen: 1010},
			{Path: Path{{ID: id("both"), Final: true, By: two}, {ID: id("y")}, start("B"), {ID: id("b"), Final: true, By: []string{"B", "C"}}}, Clock: 1000 + dayRounds, Seen: 1010 + dayRounds},
		}
	}
	for _, c := range []struct {
		name string
		with func(l *[2]Known)
		bar  Bar
	}{
		{"nothing", func(*[2]Known) {}, NoBar},
		{"the first one not seen", func(l *[2]Known) { l[0].Seen = 0 }, NotSeen},
		{"the second one not seen", func(l *[2]Known) { l[1].Seen = 0 }, NotSeen},
		{"the second one seen late", func(l *[2]Known) { l[1].Seen++ }, NotSeen},
		{"the first one seen late", func(l *[2]Known) { l[0].Seen, l[1].Seen = l[1].Seen+1, l[0].Seen }, NotSeen},
		{"the first one settled", func(l *[2]Known) { l[0].Settled = true }, IsSettled},
		{"the second one settled", func(l *[2]Known) { l[1].Settled = true }, IsSettled},
		{"the first one old", func(l *[2]Known) { l[0].Clock++ }, IsOld},
		{"the second one old", func(l *[2]Known) { l[1].Clock++ }, IsOld},
		{"something final before the second one's start", func(l *[2]Known) { l[1].Path[1].Final = true }, HadFinal},
		{"something final before the first one's start", func(l *[2]Known) { l[0].Path[1].Final = true }, NoBar},
		{"the first seat signed in the second one", func(l *[2]Known) { l[1].Path[3].By = two }, BothSigned},
		{"the second seat signed in the first one", func(l *[2]Known) { l[0].Path[3].By = two }, NoBar},
	} {
		l := logs()
		c.with(&l)
		if got, _ := Choose(l, two); got != (Choice{0, c.bar}) {
			t.Errorf("%s: %+v, want %q", c.name, got, c.bar)
		}
		l[0], l[1] = l[1], l[0]
		if got, _ := Choose(l, two); got != (Choice{1, c.bar}) {
			t.Errorf("%s, the other way round: %+v, want %q", c.name, got, c.bar)
		}
	}
}

// What the entry says that gives a log up is the same later, when both logs have gone on.
func TestWhatGivesALogUp(t *testing.T) {
	id := func(s string) ID { return hashOf("test", s) }
	two := []string{"A", "B"}
	by := func(who string, epoch uint64) *Onward {
		o := &Onward{EpochName: EpochName{Number: epoch, Start: id("before")}, Seats: []Seat{{Person: who}}, Alone: &Beacon{Round: 5}}
		if who == "" {
			o.Seats, o.Alone, o.All = []Seat{{Person: "A"}, {Person: "B"}}, nil, true
		}
		return o
	}
	log := func(p string, epoch uint64) Path {
		on := by(p, epoch)
		return Path{{ID: by("B", 2).ID(), On: by("B", 2), Alone: "B", Old: two, Epoch: 2, Ends: true}, {ID: id("both"), Epoch: epoch}, {ID: id("x" + p), Epoch: epoch},
			{ID: on.ID(), On: on, Alone: p, Old: two, Epoch: epoch, Ends: true}, {ID: id("of " + p), Epoch: epoch + 1}}
	}
	says := func(e End) string {
		return fmt.Sprint(e.Since, e.Before, e.Own, e.Start.named(), e.Kept, e.Last)
	}
	before := by("B", 2).ID()
	kept, goes := log("A", 4), log("B", 4)
	e, ok := EndOf(goes, kept, two)
	if want := (End{5, before, by("B", 4).ID(), by("A", 4), id("of A"), id("of B")}); !ok || says(e) != says(want) {
		t.Fatalf("it says %+v, %v", e, ok)
	}
	if _, ok := EndOf(kept, goes, two); ok {
		t.Error("the log that stays can be given up")
	}
	if _, ok := EndOf(goes[:3], goes, two); ok {
		t.Error("a log can be given up for its own beginning")
	}
	more := func(p Path, name string) Path { return append(slices.Clone(p), Link{ID: id(name), Epoch: 5}) }
	if !e.Fits(more(goes, "b2"), more(kept, "a2"), two) {
		t.Error("it doesn't fit once both logs went on")
	}
	if e.Fits(kept, goes, two) {
		t.Error("it fits the log that stays")
	}
	for what, change := range map[string]func(e *End){
		"an older epoch":                    func(e *End) { e.Since-- },
		"a later epoch":                     func(e *End) { e.Since++ },
		"no start that both have":           func(e *End) { e.Before = ID{} },
		"no start of its own":               func(e *End) { e.Own = ID{} },
		"no start of the other":             func(e *End) { e.Start = nil },
		"its own start":                     func(e *End) { e.Start = by("B", 4) },
		"a last batch of the kept log":      func(e *End) { e.Last = id("of A") },
		"a last batch that both have":       func(e *End) { e.Last = id("both") },
		"a start as its last batch":         func(e *End) { e.Last = by("B", 4).ID() },
		"a kept batch that both have":       func(e *End) { e.Kept = id("both") },
		"a kept batch that the log has not": func(e *End) { e.Kept = id("of B") },
	} {
		f := e
		if change(&f); f.Fits(goes, kept, two) {
			t.Errorf("it fits with %s", what)
		}
	}
	// The state of a released log doesn't know of that, so the entry names no start of its own there. A start of both it knows.
	freed, joint := log("B", 4), log("", 4)
	freed[3] = Link{ID: id("freed"), Old: two, Epoch: 4, Ends: true, By: two}
	for what, c := range map[string]struct {
		goes, kept Path
		own        ID
		start      *Onward
	}{
		"a released one for the first seat's":   {freed, kept, ID{}, by("A", 4)},
		"the second seat's for a released one":  {goes, freed, by("B", 4).ID(), nil},
		"that of both for the first seat's":     {joint, kept, by("", 4).ID(), by("A", 4)},
		"the second seat's for that of both":    {goes, joint, by("B", 4).ID(), by("", 4)},
		"one still in that epoch for the other": {log("B", 4)[:3], kept, ID{}, by("A", 4)},
	} {
		want := End{5, before, c.own, c.start, c.kept.newest(), c.goes.newest()}
		if e, ok := EndOf(c.goes, c.kept, two); !ok || says(e) != says(want) {
			t.Errorf("%s: it says %+v, %v", what, e, ok)
		}
		if _, ok := EndOf(c.kept, c.goes, two); ok {
			t.Errorf("%s: the other can be given up too", what)
		}
	}
	// Of a released log and one that both began, the hash of where they part decides, and one of them can be given up.
	_, one := EndOf(freed, joint, two)
	if _, other := EndOf(joint, freed, two); one == other {
		t.Errorf("a released log can be given up for one that both began: %v, and the other way round: %v", one, other)
	}
	// Two versions of a log in neither of which the epoch began with a start can't be told apart by it.
	a, b := Path{{ID: id("both"), Epoch: 4}, {ID: ID{1}, Epoch: 4}}, Path{{ID: id("both"), Epoch: 4}, {ID: ID{2}, Epoch: 4}, {ID: ID{3}, Epoch: 4}}
	if e, ok := EndOf(b, a, two); ok {
		t.Errorf("for another version it says %+v", e)
	}
}

// A start that everyone signed since a record was lost is a step of the log that the rule for two logs knows.
func TestAStartOfBothIsAStart(t *testing.T) {
	two := []Seat{{Person: "A"}, {Person: "B"}}
	for _, n := range []int{1, 2, 3} {
		old := append(slices.Clone(two), Seat{Person: "C"})[:n]
		o := Onward{EpochName: EpochName{Number: 7}, Seats: old, All: true}
		p := Path{}.Add(&Finality{Epoch: o.EpochName, End: &Start{Epoch: o.EpochName, Seats: old, On: &o}})
		if l := p[0]; l.ID != o.ID() || l.On == nil || l.Alone != "" || l.parts() != (n == 2) {
			t.Errorf("of %d: %+v", n, l)
		}
	}
}

// Where a batch ended an epoch, someone may go on from it instead of the release, which then is no step of their log. Who goes
// on alone later, before the next epoch has a batch, names the same batch, and the release stays: otherwise the log would part
// from another one in another way the longer it gets.
func TestAReleaseStaysInItsLog(t *testing.T) {
	two := []Seat{{Person: "A"}, {Person: "B"}}
	end := Batch{Header: Header{V: 1, EpochName: EpochName{Swarm: "s", Number: 5}, View: 3}}
	x := end.Header.ID()
	release := &Finality{Epoch: end.Header.EpochName, Batches: []Full{{Batch: end}},
		End: &Start{Epoch: end.Header.EpochName, Batch: end, Seats: two, Released: []Signed{{Kind: Final, Seat: "A"}}}}
	alone := func(who string, e EpochName) *Finality {
		o := Onward{EpochName: e, Batch: x, Seats: []Seat{{Person: who}}, Alone: &Beacon{Round: 9}}
		return &Finality{Epoch: e, End: &Start{Epoch: e, Seats: two, On: &o}}
	}
	next := EpochName{Swarm: "s", Number: 6, Start: release.End.id()}
	freed := Path{}.Add(release)
	instead := freed.Add(alone("B", end.Header.EpochName))
	if len(instead) != 2 || instead[1].Alone != "B" {
		t.Errorf("instead of the release: %+v", instead)
	}
	voted := []string{"A", "B"}
	for _, who := range voted {
		longer := slices.Clone(freed).Add(alone(who, next))
		if len(longer) != 3 || longer[1].ID != released(x) || longer[2].Alone != who {
			t.Errorf("after the release: %+v", longer)
		}
		for _, other := range []Path{instead, slices.Clone(freed[:1]).Add(alone("A", end.Header.EpochName))} {
			was, _ := Choose([2]Known{{Path: freed}, {Path: other}}, voted)
			if is, _ := Choose([2]Known{{Path: longer}, {Path: other}}, voted); is != was {
				t.Errorf("%s goes on alone after the release, against the start of %s: %+v, and it was %+v", who, other[1].Alone, is, was)
			}
		}
	}
}

// An entry names a start in the one way that there is to write it.
func TestReadOnward(t *testing.T) {
	alone := Onward{EpochName: EpochName{Swarm: "s", Number: 3}, Seats: []Seat{{Person: "A"}}, Alone: &Beacon{Round: 9, Signature: "s"}}
	all := Onward{EpochName: EpochName{Swarm: "s", Number: 3}, Seats: []Seat{{Person: "A"}, {Person: "B"}}, All: true, Keys: []Entry{{ID: "x", Raw: []byte("y")}}}
	for _, o := range []Onward{alone, all} {
		if got, err := ReadOnward(o.Text()); err != nil || got.ID() != o.ID() {
			t.Errorf("%s: %v", o.Text(), err)
		}
	}
	both, neither, pair := alone, alone, alone
	both.All, neither.Alone, pair.Seats = true, nil, all.Seats
	for _, text := range []string{"", "{}", "1", " " + alone.Text(), strings.Replace(alone.Text(), "{", `{"a":1,`, 1), both.Text(), neither.Text(), pair.Text()} {
		if _, err := ReadOnward(text); err == nil {
			t.Errorf("it reads %q", text)
		}
	}
}
