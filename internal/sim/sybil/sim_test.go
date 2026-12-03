package sybil

import "testing"

// TestRules5BoundsAFarm checks the claims docs/rules-5/sybil.md makes of a farm behind one insider in a swarm of 100:
// under rules 4 it takes over a third of the seats in a year, under rules 5 no vouched seat but the insider's, and
// in all at most the third rules 5 leaves to voters nobody vouched for.
func TestRules5BoundsAFarm(t *testing.T) {
	cfg := base(100)
	attacks()[0].set(&cfg)
	cfg.Rules = Rules4()
	r4 := Pool(cfg, 4)
	cfg.Rules = Rules5()
	r5 := Pool(cfg, 4)
	t.Logf("a year: rules 4 %.3f; rules 5 %.3f of all seats, %.3f of vouched", r4.Share[3], r5.Share[3], r5.Core[3])
	if r4.Share[3] < 0.33 {
		t.Errorf("rules 4: the farm took %.3f of the seats", r4.Share[3])
	}
	if r5.Core[3] > 0.01 {
		t.Errorf("rules 5: the farm took %.3f of the vouched seats", r5.Core[3])
	}
	if r5.Share[3] > 1.0/3 {
		t.Errorf("rules 5: the farm took %.3f of all seats", r5.Share[3])
	}
}

// TestLifetimeVouchesKeepARingLinear checks that a ring of two insiders gains vouched seats at a bounded rate when
// vouches are for life, and compounds when a vouch comes back.
func TestLifetimeVouchesKeepARingLinear(t *testing.T) {
	cfg := base(100)
	attacks()[1].set(&cfg)
	life := Pool(cfg, 4)
	cfg.Rules.RefundDays = 30
	back := Pool(cfg, 4)
	t.Logf("vouched seats after a year: %.3f for life, %.3f returned after 30 days", life.Core[3], back.Core[3])
	if life.Core[3] > 0.2 {
		t.Errorf("vouches for life: the ring took %.3f of the vouched seats", life.Core[3])
	}
	if back.Core[3] < 2*life.Core[3] {
		t.Errorf("returned vouches: the ring took %.3f of the vouched seats, for life %.3f", back.Core[3], life.Core[3])
	}
}

// TestHonestNewcomersUnderRules5 checks that with no attacker rules 5 seats honest newcomers who know members as
// fast as rules 4 does, and seats nearly all of them within 90 days.
func TestHonestNewcomersUnderRules5(t *testing.T) {
	cfg := base(100)
	cfg.Rules = Rules4()
	r4 := Pool(cfg, 4)
	cfg.Rules = Rules5()
	r5 := Pool(cfg, 4)
	t.Logf("median days to a seat for a known newcomer: rules 4 %d, rules 5 %d; late %d of %d", r4.KnownWait,
		r5.KnownWait, r5.KnownUnseated, r5.Known)
	if r5.KnownWait > r4.KnownWait+1 {
		t.Errorf("rules 5 seats a known newcomer in %d days, rules 4 in %d", r5.KnownWait, r4.KnownWait)
	}
	if float64(r5.KnownUnseated) > 0.02*float64(r5.Known) {
		t.Errorf("rules 5 left %d of %d known newcomers without a seat after 90 days", r5.KnownUnseated, r5.Known)
	}
}

// TestRunIsDeterministic checks that a seed gives one run.
func TestRunIsDeterministic(t *testing.T) {
	cfg := base(30)
	attacks()[1].set(&cfg)
	cfg.Seed = 7
	a, b := Run(cfg), Run(cfg)
	for i := range a.Share {
		if a.Share[i] != b.Share[i] || a.Core[i] != b.Core[i] {
			t.Fatalf("checkpoint %d: %v then %v", i, a.Share, b.Share)
		}
	}
}

// TestReserveThirdKeepsTheBounds checks that drawing a third reviewer from the voters nobody vouched for, when no
// vouched one is left, leaves a farm's seats where rules 5's review leaves them: no vouched seat but the insider's,
// and at most a third in all.
func TestReserveThirdKeepsTheBounds(t *testing.T) {
	for _, n := range []int{10, 100} {
		cfg := base(n)
		attacks()[0].set(&cfg)
		cfg.Busywork = true
		cfg.Rules.Review5 = true
		before := Pool(cfg, 4)
		cfg.Rules.ReserveThird = true
		after := Pool(cfg, 4)
		t.Logf("%d voters: seats %.3f / %.3f before, %.3f / %.3f after; %.1f thirds from the unvouched a run", n,
			before.Share[3], before.Core[3], after.Share[3], after.Core[3], after.UnvouchedThirds)
		if after.Core[3] > before.Core[3]+0.01 || after.Share[3] > 1.0/3 || after.Share[3] > before.Share[3]+0.02 {
			t.Errorf("%d voters: the farm took %.3f / %.3f of the seats, %.3f / %.3f before", n, after.Share[3],
				after.Core[3], before.Share[3], before.Core[3])
		}
	}
}
