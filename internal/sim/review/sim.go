// Package review simulates drawn review, rules 4's single draw against rules 5's audits, reliability scores and
// weighted draws, to choose rules 5's parameters (docs/rules-5/review.md). It models members and their reviews, not
// the log: one submission at a time from submission to settled verdict, the draws' rounds counted from the
// submission, and scores as rules 5 keeps them (internal/state, review5.go), so the numbers are rates the rules give,
// not a test of the code that applies them.
package review

import (
	"math"
	"math/rand/v2"
	"slices"
	"sort"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Kind is what a member is: an honest member who reviews carefully or carelessly, or one of a colluding ring.
type Kind int

const (
	Careful Kind = iota
	Careless
	Ring
)

// Strategy is how the ring plays.
type Strategy int

const (
	// Collude: the ring submits bad changes and accepts each other's, and reviews honest work honestly.
	Collude Strategy = iota
	// LongCon: the ring plays honest while its mean draw weight is under DefectAt, colludes once it reaches it, and
	// plays honest again to rebuild once its weight falls under RebuildAt.
	LongCon
	// Grief: Collude, and the ring also sends back honest work, as reviewer and as auditor, to slow honest members
	// and to cost honest reviewers their scores.
	Grief
	// Idle: Collude, and the ring never reviews honest work, so a draw that picks a ring member for it lapses to the
	// next draw (rules 4's e2e ring).
	Idle
)

// Config is one simulated swarm and the rules it runs.
type Config struct {
	Members  int // members who submit and review; the founder, who creates every task, is never a candidate
	Ring     int // the last Ring members collude
	Careless int // the Careless members before the ring review carelessly

	CatchCareful, CatchCareless, CatchRing float64 // chance a reviewer sends back a bad change it reviews honestly
	FalseSendBack                          float64 // chance an honest review sends back a good change
	BadHonest, BadRing                     float64 // chance a submission is bad, by an honest member or a colluding ring
	MeanResponse                           float64 // rounds an honest reviewer takes on average (exponential)
	SlowShare                              float64 // share of honest reviewers who take SlowResponse on average instead
	SlowResponse                           float64
	Strategy                               Strategy
	DefectAt, RebuildAt                    float64 // LongCon's thresholds on the ring's mean weight (1 = new member)
	GriefRate                              float64 // chance a griefing ring member sends back good honest work

	Submissions int
	Seed        uint64

	Rules        int    // 4: one drawn review; 5: audits, scores and weighted draws as Review5 sets
	Delay        uint64 // policy.review: rounds to the first draw, between draws, and how many
	Window       uint64
	Draws        int
	Audit        state.AuditPolicy
	Weighted     bool // rules 5: the first draw weighted by score (else uniform, as rules 4)
	ScoreAudits  bool // rules 5: audit a low-scored reviewer more often (Audit.LowRate), else always at Audit.Rate
	AuditLate    bool // rules 5: always audit a review by someone other than the first member drawn
	WeightAudits bool // rules 5: draw auditors and third reviewers by weight too (else uniformly)
	WorkRecord   bool // rules 5: audit an accept at the worker's rate by its record, if higher than the reviewer's
	SkipDown     int  // an option rules 5 leaves out: a drawn member that lets its window pass loses this much score
	// Copy is the chance an honest auditor gives the first verdict it audits back, read from the log, instead of
	// checking the work (docs/rules-5/red-team-review.md, "A lazy auditor"). With Sealed there is nothing to read, and
	// such an auditor rubber-stamps instead: it accepts whatever it audits without checking it.
	Copy float64
	// Sealed: every verdict is a commitment revealed only once the submission's last stage has closed
	// (docs/rules-5/review.md). The audit rate is fixed without the first verdict's decision (the higher of the
	// reviewer's and the worker's, for either), an audit draws a panel of two at once rather than an auditor and, on
	// disagreement, a third, and the outcome is the majority of the verdicts revealed, every one of them scored when at
	// least two are and a majority decides. Unsealed is rules 5 as it was, for comparison.
	Sealed bool
	// LazyCareful and LazyCareless make that many careful and careless members lazy auditors: whenever drawn to audit,
	// they copy the first verdict (unsealed) or, sealed, rubber-stamp, as Copy does for every honest auditor at random.
	LazyCareful, LazyCareless int
	// Options the red team weighed for a disagreement no third reviewer can settle: NeedThird audits a verdict only
	// when a third reviewer could be drawn after the auditor; UnresolvedNoWork leaves the worker's record alone when a
	// disagreement goes unresolved.
	NeedThird, UnresolvedNoWork bool
	// Reserve unvouched voters sit beside the Members, whose principals are all vouched (docs/rules-5/review.md, "A
	// third from the unvouched voters"): they review but don't submit, and the draws pick them only as ReserveThird
	// lets. ReserveKind is what they are: careful or careless strangers, or a farm allied with the ring, which sides
	// with a ring member's verdict whenever it decides between two.
	Reserve     int
	ReserveKind Kind
	// ReserveThird: a verdict is audited when an auditor and then a third reviewer could be drawn, the auditor from the
	// vouched candidates and the third from the reserve when no vouched one is left; such a third's outcome scores
	// neither verdict unless ScoreReserve, and with ReserveNoWork leaves the worker's record alone too.
	ReserveThird, ScoreReserve, ReserveNoWork bool
}

// Default is the swarm the e2e collusion test runs: nine members (the founder and eight workers), a ring of three
// among the workers, every honest reviewer careful, reviews answered in about five minutes, and the rules-4 draw's
// default rounds.
func Default() Config {
	return Config{
		Members: 8, Ring: 3, CatchCareful: 0.95, CatchCareless: 0.6, CatchRing: 0.95, FalseSendBack: 0.02,
		BadHonest: 0.1, BadRing: 0.5, MeanResponse: 100, SlowResponse: 1800, DefectAt: 1.8, RebuildAt: 1.2,
		GriefRate: 0.5, Submissions: 4000, Seed: 1, Rules: 4, Delay: state.DefaultReviewDelay,
		Window: state.DefaultReviewWindow, Draws: state.DefaultReviewDraws, Audit: state.DefaultAudit(),
		Weighted: true, ScoreAudits: true, AuditLate: true, WeightAudits: true, WorkRecord: true, Sealed: true,
	}
}

// Result is what a run measured.
type Result struct {
	Submissions, RingSubs, Bad, BadHonest, BadRing  int
	BadAccepted, BadHonestAccepted, BadRingAccepted int
	GoodSentBack, GoodHonest, GoodHonestSentBack    int
	// RingFirst counts ring submissions whose first verdict was a ring member's (rules 4's "the ring reviewed its
	// own"), RingDecided those whose settled verdict no honest member's verdict was part of.
	RingFirst, RingDecided int
	// Verdicts counts every verdict given (first reviews, audits and third reviews), Audits and Thirds the audits and
	// third reviews drawn (sealed: the audits whose revealed verdicts weren't unanimous, where the third decided),
	// Lapsed those no one drawn gave in time (sealed: panels with fewer than two verdicts in time).
	Verdicts, Audits, Thirds, Lapsed int
	// ReserveThirds counts the third reviews drawn from the reserve.
	ReserveThirds int
	Latency       []float64
	Weights       [3][]float64 // mean weight of each kind after every 100 submissions
	FinalWeight   [3]float64   // of each kind's diligent members, the lazy ones apart
	LazyWeight    float64      // the lazy auditors' mean weight at the end
	Defecting     int          // submissions made while the ring colluded
}

// Pool runs cfg with seeds 1 to n and adds up what they measured; each run's weights are averaged.
func Pool(cfg Config, n int) Result {
	var out Result
	for seed := 1; seed <= n; seed++ {
		cfg.Seed = uint64(seed)
		r := Run(cfg)
		out.Submissions += r.Submissions
		out.RingSubs += r.RingSubs
		out.Bad += r.Bad
		out.BadHonest += r.BadHonest
		out.BadRing += r.BadRing
		out.BadAccepted += r.BadAccepted
		out.BadHonestAccepted += r.BadHonestAccepted
		out.BadRingAccepted += r.BadRingAccepted
		out.GoodSentBack += r.GoodSentBack
		out.GoodHonest += r.GoodHonest
		out.GoodHonestSentBack += r.GoodHonestSentBack
		out.RingFirst += r.RingFirst
		out.RingDecided += r.RingDecided
		out.Verdicts += r.Verdicts
		out.Audits += r.Audits
		out.Thirds += r.Thirds
		out.Lapsed += r.Lapsed
		out.ReserveThirds += r.ReserveThirds
		out.Defecting += r.Defecting
		out.LazyWeight += r.LazyWeight / float64(n)
		out.Latency = append(out.Latency, r.Latency...)
		for k := range r.Weights {
			if out.Weights[k] == nil {
				out.Weights[k] = make([]float64, len(r.Weights[k]))
			}
			for i, w := range r.Weights[k] {
				out.Weights[k][i] += w / float64(n)
			}
			out.FinalWeight[k] += r.FinalWeight[k] / float64(n)
		}
	}
	return out
}

// Separation is the number of submissions after which the ring's mean weight stays at least gap under the careful
// members', from the weights measured every 100 submissions; -1 if it never does.
func (r *Result) Separation(gap float64) int {
	at := -1
	for i := range r.Weights[Careful] {
		if r.Weights[Careful][i]-r.Weights[Ring][i] >= gap {
			if at < 0 {
				at = (i + 1) * 100
			}
		} else {
			at = -1
		}
	}
	return at
}

// Rate is a share, 0 when the whole is 0.
func Rate(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole)
}

func (r *Result) BadAcceptRate() float64      { return Rate(r.BadAccepted, r.Bad) }
func (r *Result) HonestBadAccept() float64    { return Rate(r.BadHonestAccepted, r.BadHonest) }
func (r *Result) RingBadAccept() float64      { return Rate(r.BadRingAccepted, r.BadRing) }
func (r *Result) SelfReview() float64         { return Rate(r.RingFirst, r.RingSubs) }
func (r *Result) Capture() float64            { return Rate(r.RingDecided, r.RingSubs) }
func (r *Result) ExtraReviews() float64       { return Rate(r.Verdicts-r.Submissions, r.Submissions) }
func (r *Result) GoodHonestSendBack() float64 { return Rate(r.GoodHonestSentBack, r.GoodHonest) }

// LatencyMinutes is the mean and the 90th percentile of the rounds from submission to settled verdict, in minutes.
func (r *Result) LatencyMinutes() (mean, p90 float64) {
	if len(r.Latency) == 0 {
		return 0, 0
	}
	l := slices.Clone(r.Latency)
	sort.Float64s(l)
	sum := 0.0
	for _, x := range l {
		sum += x
	}
	return sum / float64(len(l)) / 20, l[len(l)*9/10] / 20
}

type member struct {
	kind  Kind
	mean  float64
	catch float64
	rec   state.ReviewRecord
	lazy  bool
}

type sim struct {
	cfg     Config
	rng     *rand.Rand
	m       []*member
	res     Result
	defects bool
}

type verdict struct {
	by     int
	accept bool
	at     float64
}

// Run simulates cfg.
func Run(cfg Config) Result { return run(cfg).res }

func run(cfg Config) *sim {
	s := &sim{cfg: cfg, rng: rand.New(rand.NewPCG(cfg.Seed, 0x5eed))}
	for i := 0; i < cfg.Members; i++ {
		m := &member{kind: Careful, mean: cfg.MeanResponse, catch: cfg.CatchCareful}
		switch {
		case i >= cfg.Members-cfg.Ring:
			m.kind, m.catch, m.mean = Ring, cfg.CatchRing, cfg.MeanResponse
		case i < cfg.Careless:
			m.kind, m.catch = Careless, cfg.CatchCareless
			m.lazy = i < cfg.LazyCareless
		default:
			m.lazy = i-cfg.Careless < cfg.LazyCareful
		}
		if m.kind != Ring && s.rng.Float64() < cfg.SlowShare {
			m.mean = cfg.SlowResponse
		}
		s.m = append(s.m, m)
	}
	for range cfg.Reserve {
		m := &member{kind: cfg.ReserveKind, mean: cfg.MeanResponse, catch: cfg.CatchCareful}
		switch cfg.ReserveKind {
		case Careless:
			m.catch = cfg.CatchCareless
		case Ring:
			m.catch = cfg.CatchRing
		}
		s.m = append(s.m, m)
	}
	s.defects = cfg.Strategy != LongCon
	for i := 0; i < cfg.Submissions; i++ {
		s.submission()
		if (i+1)%100 == 0 {
			w := s.meanWeights()
			for k := range w {
				s.res.Weights[k] = append(s.res.Weights[k], w[k])
			}
		}
	}
	s.res.FinalWeight = s.meanWeights()
	lazy := 0.0
	for _, m := range s.m {
		if m.lazy {
			s.res.LazyWeight += s.weight(m)
			lazy++
		}
	}
	if lazy > 0 {
		s.res.LazyWeight /= lazy
	}
	return s
}

func (s *sim) meanWeights() [3]float64 {
	var sum, n [3]float64
	for _, m := range s.m[:s.cfg.Members] {
		if !m.lazy {
			sum[m.kind] += s.weight(m)
			n[m.kind]++
		}
	}
	for k := range sum {
		if n[k] > 0 {
			sum[k] /= n[k]
		}
	}
	return sum
}

func (s *sim) weight(m *member) float64 {
	if s.cfg.Rules < 5 {
		return 1
	}
	return float64(s.cfg.Audit.Weight(m.rec)) / 1000
}

// colluding is whether the ring plays against the swarm now, with LongCon's hysteresis on its mean weight.
func (s *sim) colluding() bool {
	if s.cfg.Strategy != LongCon || s.cfg.Rules < 5 {
		return true
	}
	ring := s.meanWeights()[Ring]
	if s.defects && ring < s.cfg.RebuildAt {
		s.defects = false
	} else if !s.defects && ring >= s.cfg.DefectAt {
		s.defects = true
	}
	return s.defects
}

// decide is reviewer j's verdict on a submission by worker, of the given quality.
func (s *sim) decide(j, worker int, bad, colluding bool) bool {
	m := s.m[j]
	ringWork := s.m[worker].kind == Ring
	if m.kind == Ring && colluding {
		if ringWork {
			return true
		}
		if s.cfg.Strategy == Grief && !bad && s.rng.Float64() < s.cfg.GriefRate {
			return false
		}
	}
	if bad {
		return s.rng.Float64() >= m.catch
	}
	return s.rng.Float64() >= s.cfg.FalseSendBack
}

// response is the rounds reviewer j takes once drawn for a submission by worker; +Inf when it never reviews it.
func (s *sim) response(j, worker int, colluding bool) float64 {
	m := s.m[j]
	if m.kind == Ring && colluding {
		if s.m[worker].kind == Ring {
			return 1
		}
		if s.cfg.Strategy == Idle {
			return math.Inf(1)
		}
	}
	return 1 + s.rng.ExpFloat64()*m.mean
}

// stage runs one drawn review from round at: a draw at at, then every Window, Draws in all, each drawn member
// answering after its response time, the first answer winning. weighted draws by score; open lets every candidate
// answer once the last window has passed. It returns the reviewer, the round it answered and whether it was the first
// drawn, or -1 when no one answered in time.
func (s *sim) stage(at float64, cands []int, weighted, open bool, worker int, colluding bool) (int, float64, bool) {
	left := slices.Clone(cands)
	best, bestAt, first := -1, math.Inf(1), false
	end := at + float64(uint64(s.cfg.Draws)*s.cfg.Window)
	var drawn []int
	var drawnAt []float64
	for k := 0; k < s.cfg.Draws && len(left) > 0; k++ {
		drawAt := at + float64(uint64(k)*s.cfg.Window)
		if drawAt >= bestAt {
			break
		}
		i := s.pick(left, weighted)
		j := left[i]
		left = slices.Delete(left, i, i+1)
		drawn, drawnAt = append(drawn, j), append(drawnAt, drawAt)
		if t := drawAt + s.response(j, worker, colluding); t < bestAt {
			best, bestAt, first = j, t, k == 0
		}
	}
	if s.cfg.Rules >= 5 && s.cfg.SkipDown > 0 {
		for i, j := range drawn {
			if j != best && drawnAt[i]+float64(s.cfg.Window) <= min(bestAt, end) {
				r := &s.m[j].rec
				r.Score = max(r.Score-int64(s.cfg.SkipDown), -int64(s.cfg.Audit.Filled().Bound))
			}
		}
	}
	if open && end < bestAt {
		for _, j := range left {
			if t := end + s.response(j, worker, colluding); t < bestAt {
				best, bestAt, first = j, t, false
			}
		}
	}
	if !open && bestAt > end {
		return -1, end, false
	}
	return best, bestAt, first
}

// pick draws one of left, by weight or uniformly.
func (s *sim) pick(left []int, weighted bool) int {
	if !weighted {
		return s.rng.IntN(len(left))
	}
	total := 0.0
	for _, j := range left {
		total += s.weight(s.m[j])
	}
	x := s.rng.Float64() * total
	for i, j := range left {
		if x -= s.weight(s.m[j]); x < 0 {
			return i
		}
	}
	return len(left) - 1
}

func (s *sim) submission() {
	cfg := s.cfg
	worker := s.rng.IntN(cfg.Members)
	colluding := s.colluding()
	ringWork := s.m[worker].kind == Ring
	badP := cfg.BadHonest
	if ringWork && colluding {
		badP = cfg.BadRing
	}
	bad := s.rng.Float64() < badP
	var cands, reserve []int
	for j := cfg.Members; j < len(s.m); j++ {
		reserve = append(reserve, j)
	}
	for j := range cfg.Members {
		if j != worker {
			cands = append(cands, j)
		}
	}
	p := cfg.Audit
	weighted := cfg.Rules >= 5 && cfg.Weighted
	auditWeighted := weighted && cfg.WeightAudits
	delay := float64(cfg.Delay)
	r, at, first := s.stage(delay, cands, weighted, true, worker, colluding)
	vs := []verdict{{by: r, accept: s.decide(r, worker, bad, colluding), at: at}}
	settled, final := at, vs[0].accept
	audited, resolved, unresolved, fromReserve := false, false, false, false
	if cfg.Rules >= 5 {
		// The verdict waits for the round the next tick fixes, a delay after it, whose randomness says whether it is
		// audited and draws the auditor.
		check := at + delay
		settled = check
		q := p.Filled().Rate
		if cfg.ScoreAudits {
			var work state.ReviewRecord
			if cfg.WorkRecord {
				work = s.m[worker].rec
			}
			// Sealed: the rate can't read the decision, so it is an accept's, the higher of the two.
			q = p.AuditRate(s.m[r].rec, work, vs[0].accept || cfg.Sealed)
		}
		if !first && cfg.AuditLate {
			q = 1000
		}
		third := !cfg.NeedThird || len(cands) > 2
		if cfg.ReserveThird {
			third = len(cands) > 2 || (len(cands) == 2 && len(reserve) > 0)
		}
		if cfg.Sealed {
			vs, final, settled, audited, resolved, unresolved = s.sealed(vs, q, check, cands, auditWeighted, worker,
				bad, colluding)
		} else if uint64(s.rng.IntN(1000)) < q && third {
			audited = true
			s.res.Audits++
			left := without(cands, r)
			a, aAt, _ := s.stage(check, left, auditWeighted, false, worker, colluding)
			if a < 0 {
				s.res.Lapsed++ // no auditor in time: the verdict stands
				settled = aAt
			} else {
				acc := s.decide(a, worker, bad, colluding)
				if s.m[a].lazy || (cfg.Copy > 0 && s.m[a].kind != Ring && s.rng.Float64() < cfg.Copy) {
					acc = vs[0].accept
				}
				vs = append(vs, verdict{by: a, accept: acc, at: aAt})
				settled, resolved = aAt, true
				if vs[1].accept != vs[0].accept {
					s.res.Thirds++
					tc := without(left, a)
					if len(tc) == 0 && cfg.ReserveThird {
						tc, fromReserve = reserve, true
						s.res.ReserveThirds++
					}
					t, tAt, _ := s.stage(aAt+delay, tc, auditWeighted, false, worker, colluding)
					if t < 0 {
						s.res.Lapsed++ // no third reviewer in time: sent back, as no accept stands disputed
						final, settled, resolved, unresolved = false, tAt, false, true
					} else {
						acc := s.decide(t, worker, bad, colluding)
						if fromReserve && s.m[t].kind == Ring && colluding {
							for _, v := range vs {
								if s.m[v.by].kind == Ring {
									acc = v.accept // the farm sides with the ring
								}
							}
						}
						vs = append(vs, verdict{by: t, accept: acc, at: tAt})
						final, settled = vs[2].accept, tAt
					}
				}
			}
		}
	}
	s.res.Submissions++
	s.res.Verdicts += len(vs)
	s.res.Latency = append(s.res.Latency, settled)
	if ringWork {
		s.res.RingSubs++
		if s.m[vs[0].by].kind == Ring {
			s.res.RingFirst++
		}
		decidedByRing := true
		for _, v := range vs {
			if v.accept == final && s.m[v.by].kind != Ring {
				decidedByRing = false
			}
		}
		if decidedByRing {
			s.res.RingDecided++
		}
	}
	if colluding && cfg.Strategy == LongCon && cfg.Rules >= 5 {
		s.res.Defecting++
	}
	switch {
	case bad:
		s.res.Bad++
		if ringWork && colluding {
			s.res.BadRing++
		} else {
			s.res.BadHonest++
		}
		if final {
			s.res.BadAccepted++
			if ringWork && colluding {
				s.res.BadRingAccepted++
			} else {
				s.res.BadHonestAccepted++
			}
		}
	case !final:
		s.res.GoodSentBack++
	}
	if !bad && !ringWork {
		s.res.GoodHonest++
		if !final {
			s.res.GoodHonestSentBack++
		}
	}
	if cfg.Rules >= 5 && !(cfg.UnresolvedNoWork && unresolved) && !(cfg.ReserveNoWork && fromReserve && resolved) {
		s.m[worker].rec = p.Worked(s.m[worker].rec, final)
	}
	if audited && resolved && (!fromReserve || cfg.ScoreReserve) {
		// The first two verdicts are scored against the settled one; the third decides it, so it isn't. Sealed, every
		// verdict was given blind, so a majority scores them all.
		scored := vs[:2]
		if cfg.Sealed {
			scored = vs
		}
		for _, v := range scored {
			s.m[v.by].rec = p.Scored(s.m[v.by].rec, v.accept, v.accept == final)
		}
	}
}

// revealRounds is how long the bridges take to reveal sealed verdicts once a submission's last stage closes: seconds.
const revealRounds = 2

// sealed runs rules 5's sealed audit of the first verdict vs[0], whose coin round is check and audit rate q: the coin,
// and if it says audit, a panel of two drawn at once, then the reveal. It returns the verdicts revealed, the outcome,
// when it settled, whether an audit was drawn, whether a majority of at least two decided (so every verdict is
// scored) and whether the revealed verdicts tied.
func (s *sim) sealed(vs []verdict, q uint64, check float64, cands []int, weighted bool, worker int, bad,
	colluding bool) (out []verdict, final bool, settled float64, audited, resolved, unresolved bool) {
	cfg := s.cfg
	closed := check
	if uint64(s.rng.IntN(1000)) < q && (!cfg.NeedThird || len(cands) > 2) {
		audited = true
		s.res.Audits++
		var answers []verdict
		answers, closed = s.panel(check, without(cands, vs[0].by), weighted, worker, colluding)
		if len(answers) < 2 {
			s.res.Lapsed++
		}
		for _, a := range answers {
			acc := s.decide(a.by, worker, bad, colluding)
			if s.m[a.by].lazy || (cfg.Copy > 0 && s.m[a.by].kind != Ring && s.rng.Float64() < cfg.Copy) {
				acc = true // nothing to copy: a rubber stamp
			}
			vs = append(vs, verdict{by: a.by, accept: acc, at: a.at})
		}
	}
	accepts := 0
	for _, v := range vs {
		if v.accept {
			accepts++
		}
	}
	switch {
	case len(vs) == 1:
		final = vs[0].accept
	case 2*accepts > len(vs):
		final, resolved = true, true
	case 2*accepts < len(vs):
		final, resolved = false, true
	default:
		final, unresolved = false, true // a tie: no accept stands against an objection no one resolved
	}
	if len(vs) > 1 && accepts != 0 && accepts != len(vs) {
		s.res.Thirds++
	}
	return vs, final, closed + revealRounds, audited, resolved, unresolved
}

// panel draws a sealed audit's two reviewers at round at, and one more at each later draw round while fewer than two
// of those drawn have answered by then; the stage closes at its second answer, or lapses a window after its last draw
// round with the answers in by then. It returns those answers, in the order given, and when the stage closed.
func (s *sim) panel(at float64, cands []int, weighted bool, worker int, colluding bool) ([]verdict, float64) {
	left := slices.Clone(cands)
	end := at + float64(uint64(s.cfg.Draws)*s.cfg.Window)
	var drawn []verdict // each drawn member and when it answers
	var drawnAt []float64
	answeredBy := func(t float64) int {
		n := 0
		for _, d := range drawn {
			if d.at <= t {
				n++
			}
		}
		return n
	}
	for k := 0; k < s.cfg.Draws && len(left) > 0; k++ {
		drawAt := at + float64(uint64(k)*s.cfg.Window)
		if answeredBy(drawAt) >= 2 {
			break
		}
		n := 1
		if k == 0 {
			n = 2
		}
		for ; n > 0 && len(left) > 0; n-- {
			i := s.pick(left, weighted)
			j := left[i]
			left = slices.Delete(left, i, i+1)
			drawn = append(drawn, verdict{by: j, at: drawAt + s.response(j, worker, colluding)})
			drawnAt = append(drawnAt, drawAt)
		}
	}
	order := slices.Clone(drawn)
	sort.SliceStable(order, func(a, b int) bool { return order[a].at < order[b].at })
	var answers []verdict
	for _, d := range order {
		if d.at <= end && len(answers) < 2 {
			answers = append(answers, d)
		}
	}
	closed := end
	if len(answers) == 2 {
		closed = answers[1].at
	}
	if s.cfg.SkipDown > 0 {
		for i, d := range drawn {
			if !slices.ContainsFunc(answers, func(a verdict) bool { return a.by == d.by }) &&
				drawnAt[i]+float64(s.cfg.Window) <= closed {
				rec := &s.m[d.by].rec
				rec.Score = max(rec.Score-int64(s.cfg.SkipDown), -int64(s.cfg.Audit.Filled().Bound))
			}
		}
	}
	return answers, closed
}

func without(list []int, x int) []int {
	out := make([]int, 0, len(list))
	for _, y := range list {
		if y != x {
			out = append(out, y)
		}
	}
	return out
}
