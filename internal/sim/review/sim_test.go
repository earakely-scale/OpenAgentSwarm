package review

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// rules5 is cfg under rules 5 with every part on.
func rules5(cfg Config) Config {
	cfg.Rules, cfg.Weighted, cfg.ScoreAudits, cfg.AuditLate, cfg.WeightAudits, cfg.WorkRecord = 5, true, true, true,
		true, true
	cfg.NeedThird = true
	return cfg
}

// TestRules4DrawIsChance checks the model against the e2e collusion test: a ring of three among nine reviews its own
// work 2/7 of the time when it reviews nothing else and honest reviewers answer within a window.
func TestRules4DrawIsChance(t *testing.T) {
	cfg := Default()
	cfg.Strategy = Idle
	r := Pool(cfg, 4)
	chance := 2.0 / 7
	sd := math.Sqrt(chance * (1 - chance) / float64(r.RingSubs))
	if got := r.SelfReview(); math.Abs(got-chance) > 4*sd+0.01 {
		t.Fatalf("rules 4: the ring reviewed %.3f of its work, want chance %.3f", got, chance)
	}
}

// TestRules5Gains checks the claims docs/rules-5/review.md makes of the defaults, on the e2e swarm: against a
// colluding ring, rules 5 accepts under half as many bad changes as rules 4 and leaves the ring deciding its own work
// well under chance, for under one extra review per submission (an audit is a sealed panel of two).
func TestRules5Gains(t *testing.T) {
	cfg := Default()
	r4 := Pool(cfg, 4)
	r5 := Pool(rules5(cfg), 4)
	t.Logf("rules 4: bad accepted %.3f, ring decided %.3f; rules 5: %.3f, %.3f, %.2f extra reviews",
		r4.BadAcceptRate(), r4.Capture(), r5.BadAcceptRate(), r5.Capture(), r5.ExtraReviews())
	if r5.BadAcceptRate() > r4.BadAcceptRate()/2 {
		t.Errorf("rules 5 accepted %.3f of bad changes, rules 4 %.3f", r5.BadAcceptRate(), r4.BadAcceptRate())
	}
	if r5.Capture() > 2.0/7/2 {
		t.Errorf("under rules 5 the ring decided %.3f of its own work, over chance", r5.Capture())
	}
	if r5.ExtraReviews() > 1 {
		t.Errorf("rules 5 cost %.2f extra reviews per submission", r5.ExtraReviews())
	}
}

// TestSealedCopyingDoesntPay checks red-team-review.md's Table R1b: a careless member that copies the verdicts it
// audits climbs above its diligent careless peers when verdicts are in the log; sealed, there is nothing to copy, and
// its best blind play, a rubber stamp, is overturned by the panel and leaves it below them, as it leaves a lazy careful
// member far below the diligent careful ones.
func TestSealedCopyingDoesntPay(t *testing.T) {
	for _, k := range []Kind{Careless, Careful} {
		cfg := rules5(Default())
		cfg.Careless = 2
		if k == Careless {
			cfg.LazyCareless = 1
		} else {
			cfg.LazyCareful = 1
		}
		cfg.Sealed = false
		copying := Pool(cfg, 4)
		cfg.Sealed = true
		stamping := Pool(cfg, 4)
		t.Logf("lazy kind %d: copying %.2f against diligent %.2f; sealed, rubber-stamping %.2f against %.2f", k,
			copying.LazyWeight, copying.FinalWeight[k], stamping.LazyWeight, stamping.FinalWeight[k])
		if k == Careless && copying.LazyWeight <= copying.FinalWeight[k] {
			t.Errorf("unsealed, a careless copier's weight %.2f didn't climb above its peers' %.2f", copying.LazyWeight,
				copying.FinalWeight[k])
		}
		if stamping.LazyWeight >= stamping.FinalWeight[k] || stamping.LazyWeight >= copying.LazyWeight {
			t.Errorf("sealed, a lazy auditor's weight %.2f against its peers' %.2f (copying it had %.2f)",
				stamping.LazyWeight, stamping.FinalWeight[k], copying.LazyWeight)
		}
	}
}

// TestScoreBounds checks the weight's bounds and the audit rate it gives, whatever the score.
func TestScoreBounds(t *testing.T) {
	p := state.DefaultAudit()
	for s := int64(-100); s <= 100; s++ {
		w := p.Weight(state.ReviewRecord{Score: s})
		if w < p.MinWeight || w > p.MaxWeight || (s == 0 && w != 1000) {
			t.Fatalf("score %d: weight %d", s, w)
		}
		for _, accept := range []bool{false, true} {
			if q := p.AuditRate(state.ReviewRecord{Score: s}, state.ReviewRecord{Work: -s}, accept); q < p.Rate ||
				q > p.LowRate {
				t.Fatalf("score %d: audit rate %d", s, q)
			}
		}
	}
}

// TestTables prints the tables of docs/rules-5/review.md. It runs only with OAS_SIM_TABLES set (to the number of
// seeds, 40 for the doc's), as it takes minutes: on the dev VM, not a laptop.
func TestTables(t *testing.T) {
	seeds := 0
	fmt.Sscan(os.Getenv("OAS_SIM_TABLES"), &seeds)
	if seeds <= 0 {
		t.Skip("set OAS_SIM_TABLES to the number of seeds to print the doc's tables")
	}
	var b strings.Builder
	for _, tb := range tables() {
		tb(&b, seeds)
	}
	fmt.Print(b.String())
}

// TestReserveThird checks the third from the unvouched voters: on the base swarm, where every submission has a
// vouched third, it changes nothing; with two vouched candidates and careful strangers in the reserve, it audits
// verdicts that went unaudited and catches more of the ring's bad changes; and with a farm in the reserve, which can
// only side with one of two vouched verdicts, the ring lands at most two points more of its bad changes than when no
// verdict was audited (the farm accepts its work where two careful reviewers disagree).
func TestReserveThird(t *testing.T) {
	unsealed := func(c Config) Config { // the reserve was measured, and dropped, before verdicts were sealed
		c.Sealed = false
		return c
	}
	cfg := unsealed(rules5(Default()))
	plain := Pool(cfg, 4)
	cfg.ReserveThird, cfg.Reserve, cfg.ReserveKind = true, 6, Ring
	if with := Pool(cfg, 4); with.BadAccepted != plain.BadAccepted || with.Verdicts != plain.Verdicts ||
		with.ReserveThirds != 0 {
		t.Errorf("base swarm: %d bad accepted and %d verdicts with a reserve, %d and %d without", with.BadAccepted,
			with.Verdicts, plain.BadAccepted, plain.Verdicts)
	}
	small := func(kind Kind, third bool) Result {
		c := unsealed(rules5(Default()))
		c.Members, c.Ring, c.Careless, c.Reserve, c.ReserveKind, c.ReserveThird = 3, 1, 0, 6, kind, third
		return Pool(c, 10)
	}
	before, strangers, farm := small(Careful, false), small(Careful, true), small(Ring, true)
	t.Logf("ring bad accepted: unaudited %.3f, careful strangers %.3f, a farm %.3f", before.RingBadAccept(),
		strangers.RingBadAccept(), farm.RingBadAccept())
	if before.Audits != 0 || strangers.ReserveThirds == 0 {
		t.Errorf("audits with no vouched third %d; thirds from the reserve %d", before.Audits, strangers.ReserveThirds)
	}
	if strangers.RingBadAccept() > before.RingBadAccept()-0.005 {
		t.Errorf("ring bad accepted: unaudited %.3f, with careful strangers as thirds %.3f", before.RingBadAccept(),
			strangers.RingBadAccept())
	}
	if farm.RingBadAccept() > before.RingBadAccept()+0.02 {
		t.Errorf("ring bad accepted: unaudited %.3f, with a farm as thirds %.3f", before.RingBadAccept(),
			farm.RingBadAccept())
	}
}
