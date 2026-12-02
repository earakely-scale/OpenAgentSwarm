package state

import (
	"slices"
	"strings"
	"testing"
)

// Rules 5's claim windows (alloc.go) and audited review (audit.go) meet wherever a task needs another: a need is
// accepted only when its verdicts settle, at an audit's round or its lapse, and both kinds of rounds are ones no tick
// passes. These tests run under the default profile, where a review's draw delay, a claim window and an audit stage
// have the lengths the design gives them, so the rounds can be lined up.

// interactionWorld is a rules-5 swarm of the founder and n voting members under the default profile.
func interactionWorld(t *testing.T, n int, mutate ...func(*Genesis)) (*vctx, *vw) {
	c := &vctx{t: t, p: profiles()[0]}
	return c, c.allocWorld(n, mutate...)
}

// firstReview ticks tid's fresh submission to its first draw and has the member drawn give decision; it returns the
// reviewer.
func (v *vw) firstReview(tid, decision string) *actor {
	v.t.Helper()
	if v.drawOf(tid).Unscheduled() {
		v.forced(v.st.Round)
	}
	r, _ := v.drawOf(tid).Pending()
	v.forced(r)
	rev := v.by[v.drawOf(tid).Drawn[0]]
	mustOK(v.t, v.review(rev, tid, decision))
	return rev
}

// submitFresh has worker claim tid, waits out its claim window and submits it.
func (v *vw) submitFresh(worker *actor, tid string) {
	v.t.Helper()
	mustOK(v.t, v.claimBy(worker, tid))
	v.settle(tid)
	mustOK(v.t, v.submitBy(worker, tid))
}

// TestADependentWaitsForItsNeedsVerdictsToSettle checks that a task is claimable only once the accept of each task it
// needs has settled: not while the first verdict waits for its audit draw, not while an audit that disagrees waits for
// a third reviewer, and not after the third sends the need back; then, once a resubmission's accept settles unaudited,
// at once.
func TestADependentWaitsForItsNeedsVerdictsToSettle(t *testing.T) {
	_, v := interactionWorld(t, 6)
	a := v.newTask()
	b := v.newTask(a)
	v.submitFresh(v.by["m00"], a)
	v.firstReview(a, "accept")
	v.wantRefused(v.claimBy(v.by["m05"], b), a+" (submitted)")
	v.toStage(a, true)
	auditor := v.by[v.drawOf(a).Drawn[0]]
	mustOK(t, v.review(auditor, a, "send_back"))
	v.wantRefused(v.claimBy(v.by["m05"], b), a+" (submitted)")
	v.toStage(a, false)
	mustOK(t, v.review(v.by[v.drawOf(a).Drawn[0]], a, "send_back"))
	if tk := v.st.Tasks[a]; tk.Status != "claimed" || tk.Claimant != "m00" {
		t.Fatalf("the third reviewer sent it back: %+v", tk)
	}
	v.wantRefused(v.claimBy(v.by["m05"], b), a+" (claimed)")
	mustOK(t, v.submitBy(v.by["m00"], a))
	v.firstReview(a, "accept")
	v.wantRefused(v.claimBy(v.by["m05"], b), a+" (submitted)")
	v.toStage(a, false)
	if v.st.Tasks[a].Status != "accepted" {
		t.Fatalf("an unaudited accept at its audit round: %+v", v.st.Tasks[a])
	}
	mustOK(t, v.claimBy(v.by["m05"], b))
}

// TestAWindowAndAnAuditOnOneTick lines a claim window's close up with an audit stage's first round, and another
// window's close with an audited verdict's lapse: each tick settles both, and, being at forced rounds, fixes no
// waiting window's rounds.
func TestAWindowAndAnAuditOnOneTick(t *testing.T) {
	_, v := interactionWorld(t, 6)
	delay, window, _ := v.st.reviewPolicy()
	x, cw := v.newTask(), v.newTask()
	v.submitFresh(v.by["m00"], x)
	if v.drawOf(x).Unscheduled() {
		v.forced(v.st.Round)
	}
	first, _ := v.drawOf(x).Pending()
	v.forced(first)
	rev := v.by[v.drawOf(x).Drawn[0]]

	// cw's window closes at C; x's audit stage, fixed at C - delay, decides at C.
	mustOK(t, v.claimBy(v.by["m01"], cw))
	mustOK(t, v.tickSig(v.st.Round+1))
	closeAt := v.st.Tasks[cw].Window.Close
	mustOK(t, v.review(rev, x, "accept"))
	mustOK(t, v.tickSig(closeAt-delay))
	if r, _ := v.drawOf(x).Pending(); v.drawOf(x).Stage != 1 || r != closeAt {
		t.Fatalf("x's audit stage %+v, want its first round at the window's close %d", v.drawOf(x), closeAt)
	}
	waiting := v.newTask()
	mustOK(t, v.claimBy(v.by["m02"], waiting))
	eff, err := v.tickEff(closeAt)
	mustOK(t, err)
	if v.st.Tasks[cw].Window != nil || v.st.Tasks[cw].Claimant != "m01" {
		t.Fatalf("cw at its close: %+v", v.st.Tasks[cw])
	}
	if d := v.drawOf(x); !slices.Contains(eff.Settled, x) && (d.Made != 1 || !slices.Contains(eff.Drawn, x)) {
		t.Fatalf("x's audit decision at the same tick: %+v, effects %+v", d, eff)
	}
	if !v.st.Tasks[waiting].Window.Unscheduled() || len(eff.Windows) != 0 {
		t.Fatal("a tick at a window's close and an audit's round fixed a waiting window's rounds")
	}

	// An audited verdict lapses at its open round, which a window's close lines up with.
	y := v.newTask()
	v.submitFresh(v.by["m03"], y)
	v.firstReview(y, "accept")
	v.toStage(y, true)
	lapse := v.drawOf(y).OpenRound
	if lapse != v.drawOf(y).Rounds[len(v.drawOf(y).Rounds)-1]+window {
		t.Fatalf("y's audit stage %+v", v.drawOf(y))
	}
	late, z := v.newTask(), v.newTask()
	v.submitFresh(v.by["m05"], z)
	v.forced(lapse - ClaimWindowRounds - 1)
	mustOK(t, v.claimBy(v.by["m04"], late))
	mustOK(t, v.tickSig(lapse-ClaimWindowRounds))
	if v.st.Tasks[late].Window.Close != lapse {
		t.Fatalf("late's window %+v, want its close at y's lapse %d", v.st.Tasks[late].Window, lapse)
	}
	if r, ok := v.drawOf(z).Pending(); !ok || r >= lapse {
		t.Fatalf("z's first draw isn't before y's lapse: %+v", v.drawOf(z))
	} else if len(v.drawOf(z).Drawn) == 0 {
		v.forced(r)
	}
	// z's verdict waits for its audit stage's rounds, which the forced tick at late's close doesn't fix.
	mustOK(t, v.review(v.by[v.drawOf(z).Drawn[0]], z, "accept"))
	eff, err = v.tickEff(lapse)
	mustOK(t, err)
	if d := v.drawOf(z); d.Stage != 1 || !d.Unscheduled() || slices.Contains(eff.Scheduled, z) {
		t.Fatalf("the tick at a window's close fixed z's audit stage: %+v", d)
	}
	if v.st.Tasks[y].Status != "accepted" || !slices.Contains(eff.Settled, y) {
		t.Fatalf("y at its lapse: %+v", v.st.Tasks[y])
	}
	if v.st.Tasks[late].Window != nil || v.st.Tasks[late].Claimant != "m04" {
		t.Fatalf("late at its close: %+v", v.st.Tasks[late])
	}
}

// TestAResetDropsADependentsPendingAudit undoes a need while a dependent's accept waits on its audit: the dependent
// goes back to its worker, its verdicts settle nothing and move no record, and once the need is accepted again the
// resubmission is reviewed from a fresh draw.
func TestAResetDropsADependentsPendingAudit(t *testing.T) {
	_, v := interactionWorld(t, 6, func(g *Genesis) { g.Policy.Lease = 10 * HourRounds })
	mustOK(t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
	a := v.codeTask("core", v.by["m00"], 'a')
	v.acceptNow(a)
	b := v.newTask(a)
	v.submitFresh(v.by["m01"], b)
	pid := v.open(v.founder, "repo.reset", "core@0")
	v.allVote(pid, "yes")
	rev := v.firstReview(b, "accept")
	v.toStage(b, true)
	if v.drawOf(b).OpenRound <= v.p(pid).MinRound {
		t.Fatalf("b's audit lapses at %d, before the reset applies at %d", v.drawOf(b).OpenRound, v.p(pid).MinRound)
	}
	v.forced(v.p(pid).MinRound - 1)
	eff, err := v.tickEff(v.p(pid).MinRound)
	mustOK(t, err)
	v.want(pid, "applied")
	tb := v.st.Tasks[b]
	if tb.Status != "claimed" || tb.Claimant != "m01" || tb.Draw.Candidates != nil || !slices.Contains(eff.Blocked, b) {
		t.Fatalf("b after the reset: %+v, blocked %v", tb, eff.Blocked)
	}
	if next, task := v.st.NextDraw(); task == b {
		t.Fatalf("b's dropped audit still holds the clock at %d", next)
	}
	before := v.record(rev.id) // the reset itself moves the records of a's reviewer and worker, as review5 says
	v.forced(v.st.Round + 2*HourRounds)
	if v.st.Tasks[b].Status != "claimed" || v.record(rev.id) != before {
		t.Fatalf("b's dropped audit settled: %+v, %s's record %+v (was %+v)", v.st.Tasks[b], rev.id,
			v.record(rev.id), before)
	}
	v.wantRefused(v.submitBy(v.by["m01"], b), a+" (open)")
	mustOK(t, v.claimBy(v.by["m03"], a))
	v.settle(a)
	digest := "sha256:" + strings.Repeat("d", 64)
	mustOK(t, v.apply(v.by["m03"], map[string]any{"oas": "task.submit", "task": a, "claim": v.st.Tasks[a].Claim,
		"summary": "s", "artifacts": []Artifact{{Name: "b", Digest: digest}},
		"git": GitChange{Base: v.st.Repos["core"].Head, Head: hexOf('d'), Bundle: digest}}, ""))
	v.acceptNow(a)
	mustOK(t, v.submitBy(v.by["m01"], b))
	if d := v.drawOf(b); d.Stage != 0 || len(d.Verdicts) != 0 {
		t.Fatalf("b's resubmission kept the dropped verdicts: %+v", d)
	}
}
