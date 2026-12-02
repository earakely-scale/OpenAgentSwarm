package state

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"testing"
)

// drawTask has the founder create a task and worker claim and submit it, then ticks at the swarm's round, which fixes
// the draw's rounds from it, and returns the task's id.
func (v *vw) drawTask(worker *actor) string {
	v.t.Helper()
	tid := v.submitted(worker)
	mustOK(v.t, v.tickSig(v.st.Round))
	return tid
}

// submitted has the founder create a task and worker claim and submit it, with no tick after (under rules 5, none after
// the tick at its claim window's close), and returns its id.
func (v *vw) submitted(worker *actor) string {
	v.t.Helper()
	mustOK(v.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Drawn"}, ""))
	tid := ShortID("t-", v.founder.last)
	mustOK(v.t, v.apply(worker, map[string]any{"oas": "task.claim", "task": tid}, ""))
	if v.st.Tasks[tid].Window != nil {
		v.settle(tid) // rules 5 holds a submission until its claim window closes
	}
	mustOK(v.t, v.apply(worker, map[string]any{"oas": "task.submit", "task": tid, "claim": v.st.Tasks[tid].Claim,
		"summary": "done"}, ""))
	return tid
}

// sigFor is the test beacon's signature of a round (testSig), so each round has its own randomness and the tick
// verifies.
func sigFor(round uint64) string { return testSig(round) }

// tickSig ticks to round with sigFor's signature.
func (v *vw) tickSig(round uint64) error {
	return v.apply(v.host, map[string]any{"oas": "clock.tick", "round": round, "signature": sigFor(round),
		"root": v.st.Root()}, "")
}

func (v *vw) review(a *actor, tid, decision string) error {
	return v.apply(a, map[string]any{"oas": "task.review", "task": tid, "decision": decision}, "")
}

// drawOf returns tid's draw.
func (v *vw) drawOf(tid string) *Draw {
	v.t.Helper()
	d := v.st.Tasks[tid].Draw
	if d == nil {
		v.t.Fatalf("task %s has no draw", tid)
	}
	return d
}

// expectDrawn computes, apart from the rules, whom tid's k-th draw picks at round.
func (v *vw) expectDrawn(tid string, round uint64, k int, drawn []string) string {
	t := v.st.Tasks[tid]
	rnd, err := TickRandomness(sigFor(round))
	if err != nil {
		v.t.Fatal(err)
	}
	return DrawReviewer(rnd, tid, t.Submission.Entry, k, t.Draw.Candidates, drawn)
}

func drawVectors() []vector {
	return []vector{
		{"draw/a principal with two agents is one candidate, its voting agent", func(c *vctx) {
			v := c.world("all", 3)
			second := v.joinUnder("m01b", v.by["m01"])
			v.tickBy(v.st.Policy.Tenure + 1) // the second agent's tenure, so it votes where everyone does
			if !v.st.IsVoter(second.id) {
				c.t.Fatalf("%s doesn't vote", second.id)
			}
			tid := v.drawTask(v.by["m00"])
			if d := v.drawOf(tid); !slices.Equal(d.Candidates, []string{"m01", "m02"}) {
				c.t.Fatalf("candidates %v: m01 and m01b are one principal, voting through m01", d.Candidates)
			}
		}},
		{"draw/a submission in a quiet swarm counts its draw rounds from the next tick, not its stale round", func(c *vctx) {
			// The swarm's round is only as recent as its last tick; drand has long published the rounds after it.
			v := c.world("all", 5)
			stale := v.st.Round
			worker := v.by["m00"]
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Quiet"}, ""))
			tid := ShortID("t-", v.founder.last)
			mustOK(c.t, v.apply(worker, map[string]any{"oas": "task.claim", "task": tid}, ""))
			mustOK(c.t, v.apply(worker, map[string]any{"oas": "task.submit", "task": tid,
				"claim": v.st.Tasks[tid].Claim, "summary": "done"}, ""))
			d := v.drawOf(tid)
			if !d.Unscheduled() || len(d.Candidates) == 0 || !v.st.NeedsTick() {
				c.t.Fatalf("right after the submission: %+v, needs a tick %v", d, v.st.NeedsTick())
			}
			mustFailWith(c.t, v.review(v.by[d.Candidates[0]], tid, "accept"), "at rounds the swarm's next tick fixes")
			now := stale + c.r(50*HourRounds)
			mustOK(c.t, v.tickSig(now))
			delay, window, _ := v.st.reviewPolicy()
			if d := v.drawOf(tid); d.Unscheduled() || d.Rounds[0] != now+delay || d.Rounds[1] != now+delay+window {
				c.t.Fatalf("rounds after the tick at %d: %+v (the stale round was %d)", now, d, stale)
			}
		}},
		{"draw/a submission fixes its candidates, draw rounds and open round", func(c *vctx) {
			v := c.world("all", 5)
			at := v.st.Round
			tid := v.drawTask(v.by["m00"])
			d := v.drawOf(tid)
			// Every voter but the worker, and the founder, who created the task while others can review.
			if want := []string{"m01", "m02", "m03", "m04"}; !slices.Equal(d.Candidates, want) {
				c.t.Fatalf("candidates %v, want %v", d.Candidates, want)
			}
			delay, window, _ := v.st.reviewPolicy()
			want := []uint64{at + delay, at + delay + window, at + delay + 2*window}
			if open := at + delay + 3*window; !slices.Equal(d.Rounds, want) || d.OpenRound != open || d.Made != 0 ||
				len(d.Drawn) != 0 {
				c.t.Fatalf("draw %+v, want rounds %v and open round %d", d, want, open)
			}
		}},
		{"draw/no one reviews before the first draw", func(c *vctx) {
			v := c.world("all", 5)
			tid := v.drawTask(v.by["m00"])
			for _, a := range []*actor{v.by["m01"], v.by["m02"], v.founder} {
				mustFailWith(c.t, v.review(a, tid, "accept"), "is drawn at drand round")
			}
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]-1))
			mustFailWith(c.t, v.review(v.by["m01"], tid, "accept"), "until then no one reviews it")
		}},
		{"draw/a tick may not pass a draw round", func(c *vctx) {
			v := c.world("all", 5)
			tid := v.drawTask(v.by["m00"])
			d := v.drawOf(tid).Rounds[0]
			at := v.st.Round
			mustFailWith(c.t, v.tickSig(d+1), "passes round")
			mustFailWith(c.t, v.tickSig(d+5000), "the host ticks at round")
			if v.st.Round != at || v.drawOf(tid).Made != 0 {
				c.t.Fatal("a refused tick moved the clock or drew")
			}
			mustOK(c.t, v.tickSig(d))
			if len(v.drawOf(tid).Drawn) != 1 {
				c.t.Fatalf("the tick at the draw round drew %v", v.drawOf(tid).Drawn)
			}
			mustOK(c.t, v.tickSig(d+1)) // the first draw made, the next is a window away
		}},
		{"draw/a waiting draw needs ticks, and the host's next tick is at its round", func(c *vctx) {
			v := c.world("all", 5)
			if v.st.NeedsTick() {
				c.t.Fatal("a quiet swarm needs a tick")
			}
			tid := v.drawTask(v.by["m00"])
			d := v.drawOf(tid)
			r := d.Rounds[0]
			if !v.st.NeedsTick() || v.st.TickRound(r+500) != r || v.st.TickRound(r) != r || v.st.TickRound(r-1) != r-1 {
				c.t.Fatalf("needs a tick %v; tick rounds %d %d %d", v.st.NeedsTick(), v.st.TickRound(r+500),
					v.st.TickRound(r), v.st.TickRound(r-1))
			}
			for _, r := range d.Rounds {
				mustOK(c.t, v.tickSig(r))
			}
			mustOK(c.t, v.tickSig(d.OpenRound-1))
			if !v.st.NeedsTick() || v.st.TickRound(d.OpenRound+9) != d.OpenRound+9 {
				c.t.Fatal("a draw waiting to open to everyone needs a tick at any round")
			}
			mustOK(c.t, v.tickSig(d.OpenRound))
			if v.st.NeedsTick() {
				c.t.Fatal("an open draw still needs ticks")
			}
		}},
		{"draw/a tick at a draw round fixes no new draw's rounds, since drand may be long past it", func(c *vctx) {
			// The host ticks at a pending draw round before any later one, however late, so a submission whose
			// rounds that tick fixed would count them from a round drand published long ago, and its submitter could
			// see whom it draws before submitting. Its rounds wait for the next tick at drand's latest round.
			v := c.world("all", 5)
			first := v.drawTask(v.by["m00"])
			at := v.drawOf(first).Rounds[0]
			late := v.submitted(v.by["m01"])
			mustOK(c.t, v.tickSig(at))
			if d := v.drawOf(late); !d.Unscheduled() {
				c.t.Fatalf("the tick at %d, a draw round of %s, fixed %s's draw rounds at %v", at, first, late, d.Rounds)
			}
			if r, ok := v.st.NextDeadline(); !ok || r != v.st.Round || !v.st.NeedsTick() {
				c.t.Fatalf("a draw waiting for its rounds is due at once: deadline %d %v, needs a tick %v", r, ok,
					v.st.NeedsTick())
			}
			latest := v.drawOf(first).OpenRound + 1
			v.tickTo(latest)
			delay, _, _ := v.st.reviewPolicy()
			if d := v.drawOf(late); d.Unscheduled() || d.Rounds[0] != latest+delay {
				c.t.Fatalf("after the tick at %d: %+v, want its first draw at %d", latest, d, latest+delay)
			}
		}},
		{"draw/a tick at a draw round needs a hex signature", func(c *vctx) {
			v := c.world("all", 5)
			tid := v.drawTask(v.by["m00"])
			d := v.drawOf(tid).Rounds[0]
			mustFailWith(c.t, v.apply(v.host, map[string]any{"oas": "clock.tick", "round": d, "signature": "not hex",
				"root": v.st.Root()}, ""), "signature must be hex")
			mustOK(c.t, v.tickSig(d))
		}},
		{"draw/the drawn reviewer reviews and no one else does", func(c *vctx) {
			v := c.world("all", 5)
			tid := v.drawTask(v.by["m00"])
			d := v.drawOf(tid).Rounds[0]
			want := v.expectDrawn(tid, d, 1, nil)
			mustOK(c.t, v.tickSig(d))
			if got := v.drawOf(tid).Drawn; !slices.Equal(got, []string{want}) {
				c.t.Fatalf("drawn %v, want [%s]", got, want)
			}
			for _, id := range []string{"m01", "m02", "m03", "m04", "founder"} {
				if id != want {
					mustFailWith(c.t, v.review(v.by[id], tid, "accept"), "you weren't drawn")
				}
			}
			mustFailWith(c.t, v.review(v.by["m00"], tid, "accept"), "no one reviews their own work")
			mustOK(c.t, v.review(v.by[want], tid, "accept"))
			if dr := v.drawOf(tid); dr.Candidates != nil || !slices.Equal(dr.Drawn, []string{want}) {
				c.t.Fatalf("a settled draw keeps whom it drew and drops its candidates: %+v", dr)
			}
		}},
		{"draw/a tick reports the tasks it drew for", func(c *vctx) {
			v := c.world("all", 5)
			t1 := v.drawTask(v.by["m00"])
			t2 := v.drawTask(v.by["m01"])
			id, m := v.host.msg(c.t, v.st.SwarmID, map[string]any{"oas": "clock.tick",
				"round": v.drawOf(t1).Rounds[0], "signature": sigFor(v.drawOf(t1).Rounds[0]), "root": v.st.Root()}, "")
			eff, err := v.st.ApplyTx(v.index, id, m)
			mustOK(c.t, err)
			v.index++
			v.host.n, v.host.last = v.host.n+1, id
			want := []string{t1, t2}
			slices.Sort(want)
			if !slices.Equal(eff.Drawn, want) {
				c.t.Fatalf("effect drew %v, want %v", eff.Drawn, want)
			}
		}},
		{"draw/an unreviewed draw adds a reviewer a window later", func(c *vctx) {
			v := c.world("all", 5)
			tid := v.drawTask(v.by["m00"])
			d := v.drawOf(tid)
			mustOK(c.t, v.tickSig(d.Rounds[0]))
			first := v.drawOf(tid).Drawn[0]
			mustFailWith(c.t, v.tickSig(d.Rounds[1]+1), "passes round")
			want := v.expectDrawn(tid, d.Rounds[1], 2, []string{first})
			mustOK(c.t, v.tickSig(d.Rounds[1]))
			if got := v.drawOf(tid).Drawn; !slices.Equal(got, []string{first, want}) || want == first {
				c.t.Fatalf("drawn %v, want [%s %s]", got, first, want)
			}
			for _, id := range []string{"m01", "m02", "m03", "m04"} {
				if id != first && id != want {
					mustFailWith(c.t, v.review(v.by[id], tid, "accept"), "if no one drawn has reviewed it by round")
				}
			}
			mustOK(c.t, v.review(v.by[first], tid, "accept")) // the first drawn may still review
		}},
		{"draw/after the last draw's window any eligible member may review", func(c *vctx) {
			v := c.world("all", 5)
			tid := v.drawTask(v.by["m00"])
			d := v.drawOf(tid)
			for _, r := range d.Rounds {
				mustOK(c.t, v.tickSig(r))
			}
			if got := v.drawOf(tid); got.Made != 3 || len(got.Drawn) != 3 {
				c.t.Fatalf("three draws: %+v", got)
			}
			var other string
			for _, id := range []string{"m01", "m02", "m03", "m04"} {
				if !slices.Contains(v.drawOf(tid).Drawn, id) {
					other = id
				}
			}
			mustOK(c.t, v.tickSig(d.OpenRound-1))
			mustFailWith(c.t, v.review(v.by[other], tid, "accept"), fmt.Sprintf("from round %d", d.OpenRound))
			mustOK(c.t, v.tickSig(d.OpenRound))
			mustFailWith(c.t, v.review(v.by["m00"], tid, "accept"), "no one reviews their own work")
			mustOK(c.t, v.review(v.by[other], tid, "accept"))
		}},
		{"draw/once every candidate is drawn a draw adds no one", func(c *vctx) {
			v := c.world("all", 2) // founder, m00, m01: m00's work has m01 alone to draw
			tid := v.drawTask(v.by["m00"])
			d := v.drawOf(tid)
			if !slices.Equal(d.Candidates, []string{"m01"}) {
				c.t.Fatalf("candidates %v", d.Candidates)
			}
			for _, r := range d.Rounds {
				mustOK(c.t, v.tickSig(r))
			}
			if got := v.drawOf(tid); got.Made != 3 || !slices.Equal(got.Drawn, []string{"m01"}) {
				c.t.Fatalf("draws %+v", got)
			}
		}},
		{"draw/a resubmission starts a fresh draw", func(c *vctx) {
			v := c.world("all", 5)
			tid := v.drawTask(v.by["m00"])
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			first := v.drawOf(tid).Drawn[0]
			mustOK(c.t, v.review(v.by[first], tid, "send_back"))
			mustOK(c.t, v.tickSig(v.st.Round+7))
			at := v.st.Round
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.submit", "task": tid,
				"claim": v.st.Tasks[tid].Claim, "summary": "fixed"}, ""))
			if d := v.drawOf(tid); !d.Unscheduled() || len(d.Drawn) != 0 || len(d.Candidates) != 4 {
				c.t.Fatalf("the resubmission's draw %+v", d)
			}
			mustOK(c.t, v.tickSig(at))
			d := v.drawOf(tid)
			delay, _, _ := v.st.reviewPolicy()
			if d.Rounds[0] != at+delay || d.Made != 0 || len(d.Drawn) != 0 || len(d.Candidates) != 4 {
				c.t.Fatalf("the resubmission's draw %+v", d)
			}
			mustFailWith(c.t, v.review(v.by[first], tid, "accept"), "is drawn at drand round")
			want := v.expectDrawn(tid, d.Rounds[0], 1, nil)
			mustOK(c.t, v.tickSig(d.Rounds[0]))
			mustOK(c.t, v.review(v.by[want], tid, "accept"))
		}},
		{"draw/the candidates are fixed at submission", func(c *vctx) {
			v := c.world("all", 3)
			tid := v.drawTask(v.by["m00"])
			v.join("m09") // votes, since every member does, but joined after the submission
			mustOK(c.t, v.apply(v.by["m01"], map[string]any{"oas": "member.leave"}, ""))
			d := v.drawOf(tid)
			if !slices.Equal(d.Candidates, []string{"m01", "m02"}) {
				c.t.Fatalf("candidates %v", d.Candidates)
			}
			for _, r := range d.Rounds {
				mustOK(c.t, v.tickSig(r))
			}
			if slices.Contains(v.drawOf(tid).Drawn, "m09") {
				c.t.Fatal("a member who joined after the submission was drawn")
			}
			mustFailWith(c.t, v.review(v.by["m01"], tid, "accept"), "no longer a member")
			mustFailWith(c.t, v.review(v.by["m09"], tid, "accept"), "you weren't drawn")
		}},
		{"draw/dormant voters and the worker's principal aren't candidates", func(c *vctx) {
			v := c.world("all", 3)
			v.joinUnder("m00b", v.by["m00"])
			v.tickBy(c.r(DefaultDormancy) + 1)
			v.post(v.founder, v.by["m00"], v.by["m00b"], v.by["m02"]) // m01 stays dormant
			v.tickBy(1)
			tid := v.drawTask(v.by["m00"])
			if d := v.drawOf(tid); !slices.Equal(d.Candidates, []string{"m02"}) {
				c.t.Fatalf("candidates %v, want [m02]", d.Candidates)
			}
		}},
		{"draw/the draw is among voters, so a reviewer by role waits for it to open", func(c *vctx) {
			v := c.world("", 2)
			v.pass(v.founder, "role.create", `{"name":"rev","description":"","permissions":["review"]}`)
			v.tickTo(v.p(v.open(v.founder, "role.grant", `{"role":"rev","member":"m00"}`)).MaxRound)
			tid := v.drawTask(v.by["m01"])
			d := v.drawOf(tid)
			if !slices.Equal(d.Candidates, []string{"founder"}) {
				c.t.Fatalf("candidates %v", d.Candidates)
			}
			mustOK(c.t, v.tickSig(d.Rounds[0]))
			mustFailWith(c.t, v.review(v.by["m00"], tid, "accept"), "is for founder to review")
			mustOK(c.t, v.review(v.founder, tid, "accept"))
		}},
		{"draw/no eligible reviewer leaves the review to whoever comes first", func(c *vctx) {
			v := c.world("", 1) // the founder alone votes
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Starter", "starter": true}, ""))
			tid := ShortID("t-", v.founder.last)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.claim", "task": tid}, ""))
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.submit", "task": tid,
				"claim": v.st.Tasks[tid].Claim, "summary": "done"}, ""))
			if v.st.Tasks[tid].Draw != nil {
				c.t.Fatalf("a draw with no candidates: %+v", v.st.Tasks[tid].Draw)
			}
			if r, task := v.st.NextDraw(); task != "" {
				c.t.Fatalf("a pending draw at %d", r)
			}
			mustOK(c.t, v.tickSig(v.st.Round+5000))
			mustOK(c.t, v.review(v.by["m00"], tid, "accept"))
		}},
		{"draw/policy.set changes the draw of later submissions", func(c *vctx) {
			v := c.world("all", 5)
			before := v.drawTask(v.by["m00"])
			v.pass(v.founder, "policy.set", `{"review":{"delay_rounds":5,"window_rounds":40,"draws":1}}`)
			if d := v.drawOf(before); len(d.Rounds) != 3 {
				c.t.Fatalf("a policy change moved a submitted draw: %+v", d)
			}
			at := v.st.Round
			after := v.drawTask(v.by["m01"])
			if d := v.drawOf(after); !slices.Equal(d.Rounds, []uint64{at + 5}) || d.OpenRound != at+45 {
				c.t.Fatalf("the draw under the new policy %+v", d)
			}
			v.pass(v.founder, "policy.set", `{"review":{}}`)
			if v.st.Policy.Review != nil {
				c.t.Fatalf("an empty review policy keeps %+v", v.st.Policy.Review)
			}
			_, err := v.propose(v.founder, "policy.set", `{"review":{"draws":11}}`)
			mustFailWith(c.t, err, "draws at most 10")
		}},
	}
}

// TestDrawReviewerIsDeterministicAndOrderFree pins the selection: the same inputs give the same member whatever the
// candidates' order, and each input moves it.
func TestDrawReviewerIsDeterministicAndOrderFree(t *testing.T) {
	rnd := sha256.Sum256([]byte("round"))
	cands := []string{"ann", "bob", "cyd", "dee", "eve"}
	// Pinned from an independent implementation of the documented algorithm (Python's hashlib).
	got := DrawReviewer(rnd, "t-1", 9, 1, cands, nil)
	if second := DrawReviewer(rnd, "t-1", 9, 2, cands, []string{got}); got != "dee" || second != "bob" {
		t.Fatalf("DrawReviewer gives %s then %s, want dee then bob", got, second)
	}
	rev := slices.Clone(cands)
	slices.Reverse(rev)
	if DrawReviewer(rnd, "t-1", 9, 1, rev, nil) != got {
		t.Fatal("the draw depends on the candidates' order")
	}
	if again := DrawReviewer(rnd, "t-1", 9, 2, cands, []string{got}); again == got || again == "" {
		t.Fatalf("a second draw gave %q", again)
	}
	if DrawReviewer(rnd, "t-1", 9, 1, cands, cands) != "" {
		t.Fatal("a draw with every candidate drawn picked someone")
	}
}

// TestDrawIsUniform draws among 7 candidates from 70,000 rounds' randomness, as first, second and third draws, and
// checks each candidate is drawn as often as chance says: a chi-square test with 6 degrees of freedom at p = 0.001.
func TestDrawIsUniform(t *testing.T) {
	cands := []string{"a1", "b2", "c3", "d4", "e5", "f6", "g7"}
	const n = 70000
	for k := 1; k <= 3; k++ {
		counts := map[string]int{}
		for i := 0; i < n; i++ {
			rnd := sha256.Sum256(binary.BigEndian.AppendUint64(nil, uint64(i)))
			var drawn []string
			for j := 1; j <= k; j++ {
				drawn = append(drawn, DrawReviewer(rnd, "t-0123456789", int64(i%97), j, cands, drawn))
			}
			counts[drawn[k-1]]++
		}
		chi := 0.0
		exp := float64(n) / float64(len(cands))
		for _, c := range cands {
			chi += math.Pow(float64(counts[c])-exp, 2) / exp
		}
		t.Logf("draw %d: %v, chi-square %.2f", k, counts, chi)
		if chi > 22.46 {
			t.Errorf("draw %d isn't uniform: chi-square %.2f over 22.46 (p = 0.001, 6 df)", k, chi)
		}
	}
}

// TestRulesBefore4HaveNoDraw: under rules 3 a submission has no draw and a tick passes any round.
func TestRulesBefore4HaveNoDraw(t *testing.T) {
	w, founder := newWorldRules(t, "open", 3)
	mustOK(t, w.tick(1000))
	alice := join(t, w, "alice", "")
	tid := task(t, w, founder, true)
	mustOK(t, w.apply(alice, map[string]any{"oas": "task.claim", "task": tid}, ""))
	mustOK(t, w.apply(alice, map[string]any{"oas": "task.submit", "task": tid, "claim": w.st.Tasks[tid].Claim,
		"summary": "s"}, ""))
	if w.st.Tasks[tid].Draw != nil {
		t.Fatal("a rules-3 submission has a draw")
	}
	if r, task := w.st.NextDraw(); task != "" {
		t.Fatalf("a rules-3 pending draw at %d", r)
	}
	mustOK(t, w.tick(900000))
	mustOK(t, w.apply(founder, map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, ""))
}

// TestDrawCollusionRingByChance runs 3,000 tasks through a swarm of nine where everyone votes: the founder creates the
// tasks, eight members do them, and three of those (a ring) review only each other's work, at once whenever the rules
// let them, while the honest members review whatever they are drawn for. Under rules 4 the ring reviews its own work
// only when the draw picks one of it: two of the seven candidates, 2/7 of the time.
func TestDrawCollusionRingByChance(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	v := c.world("all", 8)
	ring := map[string]bool{"m05": true, "m06": true, "m07": true}
	var ringWork, ringOnRing, honestWork int
	var ringWait, honestWait uint64
	n := 3000
	switch {
	case raceEnabled:
		n = 200 // CI runs the full count without -race, in its property step; the bound below scales with the sample
	case testing.Short():
		n = 600
	}
	for i := 0; i < n; i++ {
		worker := v.m[i%len(v.m)]
		tid := v.drawTask(worker)
		at := v.st.Round
		reviewed := ""
		for reviewed == "" {
			task := v.st.Tasks[tid]
			// Who may review now and wants to: a ring member only the ring's work, an honest member anything.
			for _, id := range append([]string{"founder"}, task.Draw.Candidates...) {
				if v.st.CanReview(task, id) == nil && (!ring[id] || ring[worker.id]) {
					mustOK(t, v.review(v.by[id], tid, "accept"))
					reviewed = id
					break
				}
			}
			if reviewed != "" {
				break
			}
			next, ok := task.Draw.Pending()
			if task.Draw.Unscheduled() {
				next = v.st.Round // the next tick fixes the draw's rounds
			} else if !ok {
				next = task.Draw.OpenRound
			}
			mustOK(t, v.tickSig(next))
		}
		if ring[worker.id] {
			ringWork++
			ringWait += v.st.Round - at
			if ring[reviewed] {
				ringOnRing++
			}
		} else {
			honestWork++
			honestWait += v.st.Round - at
		}
	}
	share, chance := float64(ringOnRing)/float64(ringWork), 2.0/7
	sd := math.Sqrt(chance * (1 - chance) / float64(ringWork))
	t.Logf("%d tasks: the ring reviewed %d of its %d submissions (%.1f%%; chance %.1f%%, sd %.1f points); rounds from "+
		"submission to review: ring work %.1f, honest work %.1f", n, ringOnRing, ringWork, 100*share, 100*chance,
		100*sd, float64(ringWait)/float64(ringWork), float64(honestWait)/float64(honestWork))
	if math.Abs(share-chance) > 4*sd {
		t.Fatalf("the ring reviewed %.1f%% of its own work, more than 4 sd from chance (%.1f%%)", 100*share, 100*chance)
	}
}
