package govern

import (
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestPeopleRuleAtMaxRound checks the people rule against constitutional.md's table of what passes at 7 days: one
// seat its yes, three two yes or with one dormant both others, six four yes or with two dormant three, ten seven yes.
func TestPeopleRuleAtMaxRound(t *testing.T) {
	for _, c := range []struct{ n, dormant, yes int }{{1, 0, 1}, {3, 0, 2}, {3, 1, 2}, {6, 0, 4}, {6, 2, 3}, {10, 0, 7}} {
		p := People{N: c.n, D: c.dormant, Rule: PeopleRule}
		if !p.passes(c.yes, 0) || p.passes(c.yes-1, 0) {
			t.Errorf("%d seats, %d dormant: passes with %d yes, want %d", c.n, c.dormant, minYes(p), c.yes)
		}
	}
	if (People{N: 4, D: 4, Rule: PeopleRule}).passes(0, 0) || (People{Rule: PeopleRule}).passes(0, 0) {
		t.Error("N = 0 passed")
	}
}

func minYes(p People) int {
	for y := 0; y <= p.N; y++ {
		if p.passes(y, 0) {
			return y
		}
	}
	return -1
}

// TestPeopleLines checks the capture lines the design argues: under rules 4's rule, with no honest seat answering, a
// faction of max(Q(N), N/3) seats passes its change; under the people rule it needs two-thirds of the seats not
// dormant, whatever the others' turnout.
func TestPeopleLines(t *testing.T) {
	for n := 1; n <= 30; n++ {
		for _, d := range []int{0, n / 5} {
			c := People{N: n, D: d, Rule: Rules4TwoThirds}
			if f, ok := PeopleLine(c); !ok || f != max(state.Quorum(n-d), (n-d+2)/3) {
				t.Errorf("rules 4, %d seats, %d dormant, no turnout: line %d %v", n, d, f, ok)
			}
			for _, turnout := range []float64{0, 0.4, 0.7, 1} {
				c := People{N: n, D: d, Turnout: turnout, Rule: PeopleRule}
				if f, ok := PeopleLine(c); !ok || f != (2*(n-d)+2)/3 {
					t.Errorf("people, %d seats, %d dormant, turnout %.1f: line %d %v", n, d, turnout, f, ok)
				}
			}
		}
	}
}

// TestPeopleLapses checks that an honest change never lapses at full turnout and always at none, lapses more often
// as turnout falls, and lapses at least as often under the people rule as under rules 4's: the price of a missing
// vote never helping a change.
func TestPeopleLapses(t *testing.T) {
	for n := 1; n <= 30; n++ {
		for _, f := range []int{0, n / 4} {
			c := People{N: n, F: f, Rule: PeopleRule}
			c.Turnout = 1
			if f == 0 && c.Lapses() != 0 {
				t.Errorf("%d seats at full turnout: lapses %.3f", n, c.Lapses())
			}
			c.Turnout = 0
			if c.Lapses() != 1 {
				t.Errorf("%d seats at no turnout: lapses %.3f", n, c.Lapses())
			}
			last := 1.0
			for _, turnout := range []float64{0.2, 0.4, 0.6, 0.8, 1} {
				c.Turnout = turnout
				people := c.Lapses()
				r4 := c
				r4.Rule = Rules4TwoThirds
				if people > last+1e-12 || people+1e-12 < r4.Lapses() {
					t.Errorf("%d seats, faction %d, turnout %.1f: lapses %.3f (rules 4 %.3f, at lower turnout %.3f)",
						n, f, turnout, people, r4.Lapses(), last)
				}
				last = people
			}
		}
	}
}
