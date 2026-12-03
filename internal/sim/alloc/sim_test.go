package alloc

import "testing"

// TestRules5Gains checks the claims docs/rules-5/allocation.md makes of rules 5 against rules 4 on the base swarm,
// with tasks planned and arriving: no claim of a blocked task, a makespan no longer, and the ring's share of the
// high-value tasks down by at least five points.
func TestRules5Gains(t *testing.T) {
	for _, base := range []Config{Default(), func() Config { c := Default(); c.Batch, c.Arrive = 3, 600; return c }()} {
		r4, r5 := Pool(Rules4(base), 40), Pool(Rules5(base), 40)
		t.Logf("batch %d: rules 4 %.1f h, %.1f blocked / 100, ring %.3f; rules 5 %.1f h, %.1f, %.3f", base.Batch,
			r4.Hours(), r4.BlockedPer100(), r4.RingShare(), r5.Hours(), r5.BlockedPer100(), r5.RingShare())
		if r5.Blocked != 0 || r4.Blocked == 0 {
			t.Errorf("blocked claims: rules 4 %d, rules 5 %d", r4.Blocked, r5.Blocked)
		}
		if r5.Hours() > r4.Hours() {
			t.Errorf("makespan: rules 4 %.1f h, rules 5 %.1f h", r4.Hours(), r5.Hours())
		}
		if r5.RingShare() > r4.RingShare()-0.05 {
			t.Errorf("the ring's share of high-value tasks: rules 4 %.3f, rules 5 %.3f", r4.RingShare(), r5.RingShare())
		}
		if r4.Unfinished || r5.Unfinished {
			t.Error("a run didn't finish")
		}
	}
}

// TestHostGrinds checks that a host allied with the ring gains it high-value tasks when the next tick's randomness
// draws claims, which is why rules 5 draws at a round fixed before the claims close.
func TestHostGrinds(t *testing.T) {
	c := Rules5(Default())
	c.Rule = NextTick
	honest := Pool(c, 40)
	c.HostAlly = true
	ally := Pool(c, 40)
	if ally.RingShare() < honest.RingShare()+0.02 {
		t.Errorf("the ring's host: %.3f of high-value tasks, an honest host %.3f", ally.RingShare(), honest.RingShare())
	}
}

// TestCriticalPathOffers checks that offering the longest chain first shortens a spine's makespan where members are
// few.
func TestCriticalPathOffers(t *testing.T) {
	c := Default()
	c.Shape, c.Members, c.Ring = Spine, 4, 1
	c = Rules4(c)
	c.Deps = true
	without := Pool(c, 40)
	c.Offers = true
	with := Pool(c, 40)
	if with.Hours() > 0.95*without.Hours() {
		t.Errorf("critical-path offers: %.1f h, without %.1f h", with.Hours(), without.Hours())
	}
}

// TestRunnerUpEndsTheGriefLoop checks that handing a released win to the runner-up of its draw takes the griefing
// ring's gain away: honest members lose less work to contests than when the task reopens, and the ring keeps no more
// of the high-value tasks; and that handing a lapsed one on too does the same against a ring that squats.
func TestRunnerUpEndsTheGriefLoop(t *testing.T) {
	c := Rules5(Default())
	c.Grief = true
	reopen := Pool(c, 40)
	c.RunnerUp = true
	runnerUp := Pool(c, 40)
	t.Logf("griefing ring: reopen %.1f min lost / task, %.1f h; runner-up %.1f min, %.1f h", reopen.LostPerTask(),
		reopen.Hours(), runnerUp.LostPerTask(), runnerUp.Hours())
	if runnerUp.LostPerTask() > 0.8*reopen.LostPerTask() {
		t.Errorf("minutes lost per task: reopen %.1f, runner-up %.1f", reopen.LostPerTask(), runnerUp.LostPerTask())
	}
	if runnerUp.Hours() > reopen.Hours() {
		t.Errorf("makespan: reopen %.1f h, runner-up %.1f h", reopen.Hours(), runnerUp.Hours())
	}
	// A ring that holds what it wins until the lease lapses loses less of the honest members' work once a lapse hands
	// the claim on too.
	c.Squat = true
	squat := Pool(c, 40)
	c.LapseHandOn = true
	lapse := Pool(c, 40)
	t.Logf("squatting ring: lapse reopens %.1f min, %.1f h; lapse hands on %.1f min, %.1f h", squat.LostPerTask(),
		squat.Hours(), lapse.LostPerTask(), lapse.Hours())
	if lapse.LostPerTask() > 0.9*squat.LostPerTask() || lapse.Hours() > squat.Hours() {
		t.Errorf("squatting: a lapse that reopens %.1f min, %.1f h; one that hands on %.1f min, %.1f h",
			squat.LostPerTask(), squat.Hours(), lapse.LostPerTask(), lapse.Hours())
	}
}

// TestVouchedBidsFirst checks that a farm nobody vouched for takes a high-value task only when no vouched member
// contests it: its share falls by at least ten points against the uniform draw.
func TestVouchedBidsFirst(t *testing.T) {
	c := Rules5(Default())
	uniform := Pool(c, 40)
	c.Vouching = true
	first := Pool(c, 40)
	t.Logf("ring's share of high-value tasks: uniform %.3f, vouched first %.3f", uniform.RingShare(), first.RingShare())
	if first.RingShare() > uniform.RingShare()-0.1 {
		t.Errorf("the farm's share of high-value tasks: uniform %.3f, vouched first %.3f", uniform.RingShare(),
			first.RingShare())
	}
}
