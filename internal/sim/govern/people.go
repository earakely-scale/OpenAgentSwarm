package govern

// A constitutional change before a swarm's people (docs/governance/constitutional.md, "Deciding" and the plan's
// "Simulation"), under rules 4's two-thirds rule and under rules 7's people rule. Each rule's early decisions agree
// with its decision at max_round here, a pass early being a pass there and a fail early a fail, so only max_round is
// counted.

// ConstitutionalRule is what decides a constitutional change.
type ConstitutionalRule int

const (
	// Rules4TwoThirds is rules 4's two-thirds rule over the seats, as rules 7's person.unbind was decided before the
	// people rule: at max_round yes ≥ Q(n), 3·yes ≥ n and yes ≥ 2·no, n every seat but the dormant ones that didn't
	// vote.
	Rules4TwoThirds ConstitutionalRule = iota
	// PeopleRule is rules 7's: at max_round 3·yes ≥ 2·n and n > 0, n every seat but the dormant ones that didn't vote
	// yes, so a no counts no more than silence.
	PeopleRule
)

func (r ConstitutionalRule) String() string { return [...]string{"rules 4's two-thirds", "people"}[r] }

// People is one constitutional change before N seats, one per principal with a person key: F of them a faction's,
// which always votes for its own change and against any other; D of the others dormant at opening, never voting; and
// each other seat voting within the window with chance Turnout, against the faction's change and for an honest one.
type People struct {
	N, F, D int
	Turnout float64
	Rule    ConstitutionalRule
}

// passes decides the change at max_round, the dormant seats not having voted.
func (c People) passes(yes, no int) bool {
	n := c.N - c.D
	if c.Rule == PeopleRule {
		return n > 0 && 3*yes >= 2*n
	}
	return passes(TwoThirds, yes, no, n)
}

// honest is the seats neither the faction's nor dormant.
func (c People) honest() int { return max(c.N-c.F-c.D, 0) }

// Captures is the chance the faction's change passes.
func (c People) Captures() float64 {
	p := 0.0
	for no, q := range binom(c.honest(), c.Turnout) {
		p += q * b2f(c.passes(c.F, no))
	}
	return min(p, 1)
}

// Lapses is the chance an honest change fails, the faction voting against it.
func (c People) Lapses() float64 {
	p := 0.0
	for yes, q := range binom(c.honest(), c.Turnout) {
		p += q * b2f(!c.passes(yes, c.F))
	}
	return min(p, 1)
}

// PeopleLine is the capture line: the smallest faction, in seats, that passes its change with a chance of at least
// one half, and false if none of the seats not dormant does.
func PeopleLine(c People) (int, bool) {
	for f := 1; f <= c.N-c.D; f++ {
		c.F = f
		if c.Captures() >= 0.5 {
			return f, true
		}
	}
	return 0, false
}
