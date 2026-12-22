package state

// Rules 5 audits a share of reviews with a second drawn reviewer, keeps each member's record of how its audited
// verdicts held up and how its own work fared, and weights the draws by it (docs/rules-5/review.md). These are the
// pure parts, the same in the state machine and in the simulation that chose the defaults (internal/sim/review).

// Audit defaults: a fifth of reviews audited, rising to three fifths for a reviewer or a worker at the bottom of the
// scale; a score that rises by 1 for each audited verdict the outcome bore out and falls by 24 for an accept it
// overturned, within ±48; draw weights from half to twice a new member's.
const (
	DefaultAuditRate     = 200
	DefaultAuditLowRate  = 600
	DefaultScoreDown     = 24
	DefaultScoreBound    = 48
	DefaultMinDrawWeight = 500
	DefaultMaxDrawWeight = 2000

	// A verdict the outcome bore out raises a score by scoreUp; an overturned send back costs sendBackDown, since
	// it lets no bad change in; a worker's record rises by scoreUp per accepted submission and falls by workDown per
	// one sent back.
	scoreUp      = 1
	sendBackDown = 2
	workDown     = 4

	newMemberWeight = 1000
	maxAuditRate    = 1000
	maxScoreBound   = 1000
	maxDrawWeight   = 10000
)

// AuditPolicy is a rules-5 swarm's audits and scores, policy.audit; a field left at 0 takes its default. Rates and
// weights are per mille, and a weight of 1000 is a new member's: the draws pick each candidate with a chance in
// proportion to its weight.
type AuditPolicy struct {
	Rate      uint64 `json:"rate_permille,omitempty"`
	LowRate   uint64 `json:"low_rate_permille,omitempty"`
	Down      uint64 `json:"score_down,omitempty"`
	Bound     uint64 `json:"score_bound,omitempty"`
	MinWeight uint64 `json:"min_weight_permille,omitempty"`
	MaxWeight uint64 `json:"max_weight_permille,omitempty"`
}

// DefaultAudit is the audit policy with every default filled in.
func DefaultAudit() AuditPolicy { return AuditPolicy{}.Filled() }

// Filled is p with each field left at 0 at its default.
func (p AuditPolicy) Filled() AuditPolicy {
	return AuditPolicy{Rate: orDefault(p.Rate, DefaultAuditRate), LowRate: orDefault(p.LowRate, DefaultAuditLowRate),
		Down: orDefault(p.Down, DefaultScoreDown), Bound: orDefault(p.Bound, DefaultScoreBound),
		MinWeight: orDefault(p.MinWeight, DefaultMinDrawWeight), MaxWeight: orDefault(p.MaxWeight, DefaultMaxDrawWeight)}
}

// ReviewRecord is a member's record under rules 5: as a reviewer, its score and how many of its audited verdicts the
// outcome upheld and overturned, and how many it sealed and never revealed; as a worker, its record of submissions
// accepted and sent back. Both are within ±Bound.
type ReviewRecord struct {
	Score      int64  `json:"score,omitempty"`
	Upheld     uint64 `json:"upheld,omitempty"`
	Overturned uint64 `json:"overturned,omitempty"`
	Withheld   uint64 `json:"withheld,omitempty"`
	Work       int64  `json:"work,omitempty"`
	// Audits and AuditsMissed count a rules-7 auditor's answered and lapsed post-accept audits (auditors7.go).
	Audits       uint64 `json:"audits,omitempty"`
	AuditsMissed uint64 `json:"audits_missed,omitempty"`
}

// Scored is s after one audited verdict, an accept or a send back, that the settled outcome upheld or overturned: up
// by 1 if upheld, down by Down for an overturned accept (a bad change let in) and by 2 for an overturned send back,
// within ±Bound. The bound is the score's memory: however long a member's good record, two overturned accepts take it
// from the top back to a new member's weight.
func (p AuditPolicy) Scored(s ReviewRecord, accept, upheld bool) ReviewRecord {
	f := p.Filled()
	switch {
	case upheld:
		s.Upheld++
		s.Score = p.bounded(s.Score + scoreUp)
	case accept:
		s.Overturned++
		s.Score = p.bounded(s.Score - int64(f.Down))
	default:
		s.Overturned++
		s.Score = p.bounded(s.Score - sendBackDown)
	}
	return s
}

// Unrevealed is s after a sealed verdict its author didn't reveal in time: down by Down, as for an overturned accept,
// the most any revealed verdict can cost, so revealing is never worse than withholding.
func (p AuditPolicy) Unrevealed(s ReviewRecord) ReviewRecord {
	s.Withheld++
	s.Score = p.bounded(s.Score - int64(p.Filled().Down))
	return s
}

// Worked is s after one of the member's submissions settled: up by 1 if accepted, down by 4 if sent back.
func (p AuditPolicy) Worked(s ReviewRecord, accepted bool) ReviewRecord {
	if accepted {
		s.Work = p.bounded(s.Work + scoreUp)
	} else {
		s.Work = p.bounded(s.Work - workDown)
	}
	return s
}

func (p AuditPolicy) bounded(v int64) int64 {
	b := int64(p.Filled().Bound)
	return max(min(v, b), -b)
}

// Weight is a member's draw weight, per mille: a new member's at score 0, rising linearly to MaxWeight at +Bound and
// falling to MinWeight at -Bound, so it is never 0 and never more than MaxWeight.
func (p AuditPolicy) Weight(s ReviewRecord) uint64 { return p.scale(s.Score) }

func (p AuditPolicy) scale(v int64) uint64 {
	f := p.Filled()
	b := int64(f.Bound)
	v = p.bounded(v)
	if v >= 0 {
		return uint64(newMemberWeight + (int64(f.MaxWeight)-newMemberWeight)*v/b)
	}
	return uint64(newMemberWeight - (newMemberWeight-int64(f.MinWeight))*(-v)/b)
}

// rateAt is the audit rate, per mille, for a record whose scale is weight: Rate from a new member's weight up, rising
// linearly to LowRate at MinWeight.
func (p AuditPolicy) rateAt(weight uint64) uint64 {
	f := p.Filled()
	if weight >= newMemberWeight || f.LowRate <= f.Rate || f.MinWeight >= newMemberWeight {
		return f.Rate
	}
	return f.Rate + (f.LowRate-f.Rate)*(newMemberWeight-weight)/(newMemberWeight-f.MinWeight)
}

// AuditRate is the chance, per mille, that a verdict is audited: the reviewer's rate by its score, and for an accept
// the worker's by its record if higher, so the less a reviewer's verdicts or a worker's submissions have held up, the
// more of them are checked, up to LowRate.
func (p AuditPolicy) AuditRate(reviewer, worker ReviewRecord, accept bool) uint64 {
	q := p.rateAt(p.scale(reviewer.Score))
	if accept {
		q = max(q, p.rateAt(p.scale(worker.Work)))
	}
	return q
}
