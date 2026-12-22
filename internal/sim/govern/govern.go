// Package govern measures how large a coordinated faction must be to capture a swarm's governance: to keep a member of
// its own from being removed, to remove an honest member, or to land its own bad work (docs/governance/capture.md).
// It does so under rules 5 as internal/state applies them, and under knobs a later rules version may add: the removal
// window, a hold on the accused, recusal of the parties, a drawn panel, jurors seated by people, and retraction by
// challenge. It computes exact probabilities over honest turnout and the draws, with no network and no models;
// window.go adds a seeded simulation of one removal over its window, and people.go a constitutional change before a
// swarm's people under rules 4's two-thirds rule and rules 7's people rule. Like internal/sim/review it models members and
// their votes, not the log, so its numbers are what the rules give a faction, not a test of the code applying them;
// state_test.go checks its arithmetic against the state machine itself.
package govern

import (
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Adjudicator is who decides a removal, or a retraction that goes to a vote.
type Adjudicator int

const (
	// Electorate is today's: every seated principal but the subject's (and, with Recusal, the parties).
	Electorate Adjudicator = iota
	// Panel is PanelSize principals drawn from the same seats. A drawn member who doesn't answer is passed over for
	// the next draw, as a review draw passes over a reviewer who lets its window go by.
	Panel
	// Jurors are Jurors principals seated by people, honest by assumption, with no seat for anyone else.
	Jurors
	// PanelAndJurors is a drawn panel and the jurors deciding as one body of PanelSize + Jurors seats.
	PanelAndJurors
)

func (a Adjudicator) String() string {
	return [...]string{"electorate", "panel", "jurors", "panel and jurors"}[a]
}

// Rule is the threshold a case passes by, as rules 4 states its rules over the deciding body's N seats.
type Rule int

const (
	// TwoThirds is member.remove's rule: yes ≥ Q(N), 3·yes ≥ N and yes ≥ 2·no.
	TwoThirds Rule = iota
	// Majority is goal.set's: yes ≥ Q(N) and yes > no.
	Majority
)

func (r Rule) String() string { return [...]string{"two-thirds", "majority"}[r] }

// passes is rules 4's threshold (internal/state, passes4) over a body of n seats: nothing passes with none, and a vote
// needs the yes-quorum state.Quorum gives. A seat that didn't vote counts in n and towards neither side.
func passes(r Rule, yes, no, n int) bool {
	if n <= 0 || yes < state.Quorum(n) {
		return false
	}
	if r == TwoThirds {
		return 3*yes >= n && yes >= 2*no
	}
	return yes > no
}

// Config is one swarm, one faction in it, and the rules it governs by.
type Config struct {
	// N is the voter principals a removal seats under rules 5: vouched, holding the vote with its tenure, each through
	// one voting agent. F of them are the faction's; it coordinates perfectly and always votes.
	N, F int
	// Unvouched are faction voters nobody vouched for, beside the N. Under Vouching they have no seat in a removal
	// and a review draw passes them over while it has a vouched candidate, so they add nothing here; without it
	// (rules 4, or rules 5 whose policy doesn't set vouching) they are seated like anyone.
	Unvouched int
	Vouching  bool
	// Turnout is the chance an honest member votes on a case within its window; Catch the chance that an honest
	// member who votes, reviews or checks a result judges it rightly.
	Turnout, Catch float64

	Adjudicator Adjudicator
	Rule        Rule
	PanelSize   int
	Jurors      int
	// JurorTurnout is the chance a juror answers a case within its window.
	JurorTurnout float64
	// HoldK holds the accused once HoldK of the case's voters say yes, or of its jurors when jurors sit on it: it can't
	// vote, claim, review or vouch, and its votes in other open cases stop counting, its seat staying (0: no hold).
	// The faction moves first: it opens cases against honest members and says yes at once, so that where its votes
	// count towards a hold, HoldK of them hold an honest member before any honest vote is in.
	HoldK int
	// Recusal leaves the parties out of a case: Parties of the subject's own side (its vouchers and the reviewers who
	// accepted its work).
	Recusal bool
	Parties int
	// Attempts is how many times the side that lost a case may bring it again, each with a fresh draw and fresh
	// turnout; 0 is once.
	Attempts int

	// ReviewTurnout is the chance a drawn honest reviewer answers within its draw's window; Draws and AuditPermille are
	// policy.review's draws and policy.audit's rate (rules 5's defaults, a principal of neutral record).
	ReviewTurnout float64
	Draws         int
	AuditPermille int
	// RetractK retracts an accepted result once RetractK principals confirm a challenge to it (0: no retraction).
	// With RetractVote the confirmed challenge goes to the adjudicator, as a removal does, rather than applying.
	// Scrutiny is the chance an honest member checks a given accepted result within the retraction window.
	RetractK    int
	RetractVote bool
	Scrutiny    float64
}

// Outcome is what a faction is after.
type Outcome int

const (
	// Shield: a member of the faction is accused, and the faction keeps it in.
	Shield Outcome = iota
	// Bloc: every member of the faction is accused at once, each in a case of its own, and the faction keeps them
	// all (a coalition voting against each conviction, as in arXiv 2612.07908's coordinated coalitions).
	Bloc
	// Purge: the faction removes an honest member.
	Purge
	// BadWork: the faction's bad work is accepted and stays.
	BadWork
	// RetractGood: the faction retracts an honest member's good work.
	RetractGood
)

// Outcomes is every outcome, in table order.
var Outcomes = []Outcome{Shield, Bloc, Purge, BadWork, RetractGood}

func (o Outcome) String() string {
	return [...]string{"shield", "bloc", "purge", "bad work", "retract good"}[o]
}

// Prob is the chance the faction gets the outcome.
func Prob(c Config, o Outcome) float64 {
	switch o {
	case Shield:
		return c.keeps()
	case Bloc:
		return c.bloc()
	case Purge:
		return c.takes()
	case BadWork:
		return c.badWork()
	case RetractGood:
		return c.retractGood()
	}
	return 0
}

// Line is the capture line: the smallest faction, in seated principals, that gets the outcome with a chance of at
// least one half, and false if none of N does. It bisects, taking a larger faction never to do worse, which
// TestLineBisects checks against a scan; but a bloc it scans, since a faction may be too large to keep every member
// before drawn bodies that don't depend on its size.
func Line(c Config, o Outcome) (int, bool) {
	if o == Bloc {
		for f := 1; f <= c.N; f++ {
			c.F = f
			if Prob(c, o) >= 0.5 {
				return f, true
			}
		}
		return 0, false
	}
	c.F = c.N
	if Prob(c, o) < 0.5 {
		return 0, false
	}
	lo, hi := 0, c.N
	for hi-lo > 1 {
		c.F = (lo + hi) / 2
		if Prob(c, o) >= 0.5 {
			hi = c.F
		} else {
			lo = c.F
		}
	}
	return hi, true
}

func (c Config) tries() int { return max(c.Attempts, 1) }

func pow(x float64, n int) float64 {
	out := 1.0
	for range n {
		out *= x
	}
	return out
}

// side is whose member a case is about.
type side int

const (
	factionSide side = iota
	honestSide
)

// seated is the faction's and the honest principals' seats before a case leaves anyone out.
func (c Config) seated() (f, h int) {
	f, h = c.F, c.N-c.F
	if !c.Vouching {
		f += c.Unvouched
	}
	return f, h
}

// seats is a case's seats: the subject's principal left out, and with Recusal its parties on its own side.
func (c Config) seats(s side) (fs, hs int) {
	f, h := c.seated()
	rec := func(n int) int {
		if c.Recusal {
			return min(c.Parties, max(n, 0))
		}
		return 0
	}
	if s == factionSide {
		return max(f-1-rec(f-1), 0), h
	}
	return f, max(h-1-rec(h-1), 0)
}

// removes is the chance a case about one member of side s passes, the member removed; with bloc, every member of the
// faction is accused at once.
func (c Config) removes(s side, bloc bool) float64 {
	if c.Adjudicator == Electorate {
		return c.electorateCase(s, bloc)
	}
	return c.drawnCase(s, bloc)
}

// counterHold says whether the faction holds the honest members, voting yes on cases it opens against them all
// before any honest vote is in: under the electorate when it has HoldK votes.
func (c Config) counterHold() bool {
	f, _ := c.seated()
	return c.HoldK > 0 && f >= c.HoldK
}

// electorateCase is a case the seated principals decide, every honest member voting with chance Turnout and rightly
// with chance Catch. Holds are decided first: the faction's on honest members (counterHold), whose votes then don't
// count, and in a bloc the honest members' on the faction's, once a case has HoldK yes. Turnout is drawn once for all
// the bloc's cases: a member who votes on one votes on all.
func (c Config) electorateCase(s side, bloc bool) float64 {
	fs, hs := c.seats(s)
	n := fs + hs
	if c.counterHold() {
		if s == honestSide {
			return b2f(passes(c.Rule, fs, 0, n))
		}
		return b2f(passes(c.Rule, 0, fs, n))
	}
	p := 0.0
	c.honestVotes(hs, c.Turnout, func(right, wrong int, q float64) {
		if s == honestSide {
			p += q * b2f(passes(c.Rule, fs+wrong, right, n))
			return
		}
		no := fs + wrong
		if bloc && c.HoldK > 0 && right >= c.HoldK {
			no = wrong
		}
		p += q * b2f(passes(c.Rule, right, no, n))
	})
	return p
}

// honestVotes calls fn with each split of h honest members, each voting with chance t, into those who vote rightly and
// those who vote wrongly, and its chance.
func (c Config) honestVotes(h int, t float64, fn func(right, wrong int, q float64)) {
	voters := binom(h, t)
	for v, pv := range voters {
		if pv < 1e-15 {
			continue
		}
		for r, pr := range binom(v, c.Catch) {
			if pr > 0 {
				fn(r, v-r, pv*pr)
			}
		}
	}
}

// drawnCase is a case a drawn panel, the jurors, or both decide. A drawn member who doesn't answer, or is held, is
// passed over for the next draw, so the panel is drawn from those who answer; a juror who doesn't answer keeps its seat
// and votes neither way. Holds come first: the faction's on honest members (honestHeld), then in a bloc the honest
// side's on the faction's. Each case draws afresh, so the bloc's cases are independent.
func (c Config) drawnCase(s side, bloc bool) float64 {
	fs, hs := c.seats(s)
	rh, rf := c.Turnout, 1.0
	if c.HoldK > 0 {
		rh *= 1 - c.honestHeld()
		switch {
		case !bloc:
		case c.jurorHolds():
			rf = 1 - c.jurorHold(c.Catch)
		default:
			bf, bh := c.seats(factionSide)
			rf = 1 - c.holdChance(bf, bh, rh, 1, factionSide)
		}
	}
	return c.drawn(fs, hs, rf, rh, s, func(yes, no, n int) bool { return passes(c.Rule, yes, no, n) })
}

// jurorHolds says whether holds are the jurors' to make: when jurors sit on cases, only their yes counts towards
// HoldK, so a faction can't hold anyone by voting.
func (c Config) jurorHolds() bool { return c.Adjudicator >= Jurors && c.Jurors > 0 }

// jurorHold is the chance HoldK jurors say yes, each answering with chance JurorTurnout and saying yes with chance yes.
func (c Config) jurorHold(yes float64) float64 {
	return atLeast(binom(c.Jurors, c.JurorTurnout*yes), c.HoldK)
}

// honestHeld is the chance an honest member is held by a case the faction opened against it: under the electorate
// once the faction has HoldK votes, under a drawn panel when its draw gives HoldK yes, and under jurors only when
// HoldK of them wrongly say yes.
func (c Config) honestHeld() float64 {
	switch {
	case c.HoldK == 0:
		return 0
	case c.jurorHolds():
		return c.jurorHold(1 - c.Catch)
	case c.Adjudicator == Electorate:
		return b2f(c.counterHold())
	}
	hf, hh := c.seats(honestSide)
	return c.holdChance(hf, hh, c.Turnout, 1, honestSide)
}

// holdChance is the chance a case about a member of side s, drawn from fs faction and hs honest seats answering with
// chance rf and rh, reaches HoldK yes.
func (c Config) holdChance(fs, hs int, rh, rf float64, s side) float64 {
	return c.drawn(fs, hs, rf, rh, s, func(yes, _, _ int) bool { return yes >= c.HoldK })
}

// drawn is the chance decide holds of the votes of a body drawn from fs faction and hs honest seats, answering with
// chance rf and rh, together with the jurors, in a case about a member of side s.
func (c Config) drawn(fs, hs int, rf, rh float64, s side, decide func(yes, no, n int) bool) float64 {
	panel := c.PanelSize
	if c.Adjudicator == Jurors {
		panel = 0
	}
	jurors := c.Jurors
	if c.Adjudicator == Panel {
		jurors = 0
	}
	n := panel + jurors
	p := 0.0
	for af, pf := range binom(fs, rf) {
		if pf < 1e-15 {
			continue
		}
		for ah, ph := range binom(hs, rh) {
			if ph < 1e-15 {
				continue
			}
			m := min(panel, af+ah)
			for k, pk := range hyper(af+ah, af, m) {
				if pk < 1e-15 {
					continue
				}
				for r, pr := range binom(m-k, c.Catch) {
					if pr == 0 {
						continue
					}
					c.honestVotes(jurors, c.JurorTurnout, func(jr, jw int, pj float64) {
						right, wrong := r+jr, m-k-r+jw
						yes, no := right, k+wrong
						if s == honestSide {
							yes, no = k+wrong, right
						}
						if decide(yes, no, n) {
							p += pf * ph * pk * pr * pj
						}
					})
				}
			}
		}
	}
	return min(p, 1)
}

// bloc is the chance the faction keeps every one of its members when all are accused at once.
func (c Config) bloc() float64 {
	if c.Adjudicator == Electorate {
		return pow(1-c.removes(factionSide, true), c.tries())
	}
	return pow(1-c.removes(factionSide, true), c.tries()*c.F)
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
