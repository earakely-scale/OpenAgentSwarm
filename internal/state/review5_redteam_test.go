package state

import (
	"slices"
	"strings"
	"testing"
)

// The red team's vectors against rules 5's review (docs/rules-5/red-team-review.md): each attack that broke a bound
// the design claims, with the rule that now stops it, and the attacks that held, kept as evidence. Every vector runs
// under both profiles, as the review vectors do.

// coinAt says whether tid's verdict would be audited if the tick that schedules its audit stage were at round at.
func (v *vw) coinAt(tid string, at uint64) bool {
	delay, _, _ := v.st.reviewPolicy()
	d := v.drawOf(tid)
	rnd, _ := TickRandomness(sigFor(max(at, d.from()) + delay))
	return AuditCoin(rnd, tid, v.st.Tasks[tid].Submission.Entry) < d.AuditRate
}

// raceOnRepo has two workers submit changes on core's head, the members drawn first accept both, and the swarm tick
// at a round where the first is audited and the second isn't, so the second lands while the first's auditor is
// drawn. It returns the audited task, its first reviewer and its auditor.
func (v *vw) raceOnRepo() (string, *actor, *actor) {
	v.t.Helper()
	mustOK(v.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
	bad, good := v.codeClaim("core", v.by["m00"], 'a'), v.codeClaim("core", v.by["m01"], 'b')
	v.settle(bad) // both claim windows open and close together
	v.settle(good)
	v.codeSubmitClaimed("core", bad, v.by["m00"], 'a')
	v.codeSubmitClaimed("core", good, v.by["m01"], 'b')
	mustOK(v.t, v.tickSig(v.st.Round))
	mustOK(v.t, v.tickSig(v.drawOf(bad).Rounds[0]))
	first := v.by[v.drawOf(bad).Drawn[0]]
	mustOK(v.t, v.review(first, bad, "accept"))
	mustOK(v.t, v.review(v.by[v.drawOf(good).Drawn[0]], good, "accept"))
	at := v.st.Round
	for !v.coinAt(bad, at) || v.coinAt(good, at) {
		at++
	}
	delay, _, _ := v.st.reviewPolicy()
	mustOK(v.t, v.tickSig(at))
	mustOK(v.t, v.tickSig(at+delay))
	if v.st.Tasks[good].Status != "accepted" || v.st.Repos["core"].Head == "" {
		v.t.Fatalf("the unaudited change didn't land: %+v", v.st.Tasks[good])
	}
	d := v.drawOf(bad)
	if tk := v.st.Tasks[bad]; tk.Status != "submitted" || d.Stage != 1 || len(d.Drawn) != 1 {
		v.t.Fatalf("the audited accept escaped its audit when another change landed: status %s rebase %v, draw %+v",
			tk.Status, tk.Rebase, d)
	}
	return bad, first, v.by[d.Drawn[0]]
}

// scoreOf is a record as a reviewer, without its work.
func scoreOf(r ReviewRecord) ReviewRecord {
	r.Work = 0
	return r
}

func review5RedTeamVectors() []vector {
	return []vector{
		{"review5/red team: another change landing doesn't save an audited accept from its audit", func(c *vctx) {
			v := c.review5World(6)
			tid, first, auditor := v.raceOnRepo()
			mustOK(c.t, v.review(auditor, tid, "send_back"))
			v.toStage(tid, false)
			mustOK(c.t, v.review(v.by[v.drawOf(tid).Drawn[0]], tid, "send_back"))
			if tk := v.st.Tasks[tid]; tk.Status != "claimed" || tk.SendBacks != 1 || tk.Rebase {
				c.t.Fatalf("after the third: %+v", tk)
			}
			if got := scoreOf(v.record(first.id)); got != (ReviewRecord{Score: -DefaultScoreDown, Overturned: 1}) {
				c.t.Fatalf("the overturned accept escaped its score: %+v", got)
			}
			if got := scoreOf(v.record(auditor.id)); got != (ReviewRecord{Score: 1, Upheld: 1}) {
				c.t.Fatalf("auditor %+v", got)
			}
			if v.record("m00").Work != -4 {
				c.t.Fatalf("worker %+v", v.record("m00"))
			}
		}},
		{"review5/red team: an accept upheld on a head that moved goes back to rebase, its verdicts scored", func(c *vctx) {
			v := c.review5World(6)
			tid, first, auditor := v.raceOnRepo()
			head := v.st.Repos["core"].Head
			mustOK(c.t, v.review(auditor, tid, "accept"))
			tk := v.st.Tasks[tid]
			if tk.Status != "claimed" || !tk.Rebase || tk.SendBacks != 0 || tk.Claimant != "m00" ||
				v.st.Repos["core"].Head != head || len(v.st.Repos["core"].Steps) != 1 {
				c.t.Fatalf("an accept on an old head: %+v, head %s", tk, v.st.Repos["core"].Head)
			}
			for _, x := range []*actor{first, auditor} {
				if got := scoreOf(v.record(x.id)); got != (ReviewRecord{Score: 1, Upheld: 1}) {
					c.t.Fatalf("%s's record %+v", x.id, got)
				}
			}
			if v.record("m00").Work != 0 || v.st.Members["m00"].Accepted != 0 || len(v.st.Members["m00"].Credits) != 0 {
				c.t.Fatalf("an accept that didn't land counted as one: %+v %+v", v.record("m00"), v.st.Members["m00"])
			}
		}},
		{"review5/red team: a submission no one has given a verdict on still goes back to rebase at once", func(c *vctx) {
			v := c.review5World(6)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			landing, waiting := v.codeClaim("core", v.by["m01"], 'b'), v.codeClaim("core", v.by["m00"], 'a')
			v.settle(landing) // both claim windows open and close together
			v.settle(waiting)
			v.codeSubmitClaimed("core", landing, v.by["m01"], 'b')
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(landing).Rounds[0]))
			mustOK(c.t, v.review(v.by[v.drawOf(landing).Drawn[0]], landing, "accept"))
			v.codeSubmitClaimed("core", waiting, v.by["m00"], 'a')
			v.toStage(landing, false)
			if tk := v.st.Tasks[waiting]; tk.Status != "claimed" || !tk.Rebase || v.st.Tasks[landing].Status != "accepted" {
				c.t.Fatalf("waiting %+v landing %+v", tk, v.st.Tasks[landing])
			}
		}},
		{"review5/red team: a worker can't withdraw or resubmit work whose verdict waits", func(c *vctx) {
			v := c.review5World(5)
			tid, _ := v.firstVerdict(v.by["m00"], "accept")
			v.toStage(tid, true)
			w := v.by["m00"]
			mustFailWith(c.t, v.apply(w, map[string]any{"oas": "task.release", "task": tid}, ""), "not your claim")
			mustFailWith(c.t, v.apply(w, map[string]any{"oas": "task.submit", "task": tid,
				"claim": v.st.Tasks[tid].Claim, "summary": "again"}, ""), "live claim")
			mustFailWith(c.t, v.apply(w, map[string]any{"oas": "task.claim", "task": tid}, ""), "submitted")
		}},
		{"review5/red team: a refusal shows no verdict to a member who may be drawn to audit it", func(c *vctx) {
			v := c.review5World(5)
			tid, r := v.firstVerdict(v.by["m00"], "accept")
			refusals := func(when string) {
				c.t.Helper()
				d := v.drawOf(tid)
				for _, a := range v.m {
					if a == r || a.id == "m00" || slices.Contains(d.Drawn, a.id) {
						continue
					}
					if err := v.st.CanReview(v.st.Tasks[tid], a.id); err == nil || strings.Contains(err.Error(), "accept") {
						c.t.Fatalf("%s, refusal to %s: %v", when, a.id, err)
					}
				}
			}
			refusals("before the audit round is fixed")
			at := v.st.Round
			for !v.coinAt(tid, at) {
				at++
			}
			mustOK(c.t, v.tickSig(at))
			refusals("before the audit round")
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			if len(v.drawOf(tid).Drawn) != 1 {
				c.t.Fatalf("not audited: %+v", v.drawOf(tid))
			}
			refusals("while audited")
		}},
		{"review5/red team: a verdict is audited only if a third reviewer could be drawn after its auditor", func(c *vctx) {
			// The founder creates the task and m00 works it, so m01 and m02 are its only candidates: an auditor's
			// objection to the other's accept would send the work back with no third to check it.
			v := c.review5World(3, func(g *Genesis) { g.Policy.Audit = &AuditPolicy{Rate: 1000} })
			tid, first := v.firstVerdict(v.by["m00"], "accept")
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			if tk := v.st.Tasks[tid]; tk.Status != "accepted" || tk.Reviewer != first.id || len(tk.Draw.Drawn) != 0 {
				c.t.Fatalf("with one candidate left after the first verdict: %+v %+v", tk, tk.Draw)
			}
			if v.record(first.id) != (ReviewRecord{}) || v.record("m00").Work != 1 {
				c.t.Fatalf("records: first %+v worker %+v", v.record(first.id), v.record("m00"))
			}
			// With a third candidate, the same verdict is audited.
			v.join("m03")
			v.tickBy(c.r(DefaultTenure))
			tid, _ = v.firstVerdict(v.by["m00"], "accept")
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			if d := v.drawOf(tid); v.st.Tasks[tid].Status != "submitted" || len(d.Drawn) != 1 {
				c.t.Fatalf("with two candidates left: %+v", d)
			}
		}},
		{"review5/red team: with two vouched candidates the audit is the other's, and a third is drawn from the unvouched", func(c *vctx) {
			v := c.vouchedCore(5, 3) // the founder and m00 to m02 vouched; m03 and m04 not
			v.pass(v.founder, "policy.set", `{"audit":{"rate_permille":1000}}`)
			v.post(v.m...)
			tid := v.submitted(v.by["m00"])
			d := v.drawOf(tid)
			if !slices.Equal(d.Candidates, []string{"m01", "m02"}) || !slices.Equal(d.Reserve, []string{"m03", "m04"}) ||
				len(d.ReserveWeights) != 2 {
				c.t.Fatalf("candidates %v, reserve %v: want the vouched m01 and m02, and m03 and m04 in reserve",
					d.Candidates, d.Reserve)
			}
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			first := v.by[v.drawOf(tid).Drawn[0]]
			mustOK(c.t, v.review(first, tid, "accept"))
			v.toStage(tid, true)
			auditor := v.by[v.drawOf(tid).Drawn[0]]
			if auditor.id != map[string]string{"m01": "m02", "m02": "m01"}[first.id] {
				c.t.Fatalf("auditor %s, want the other vouched candidate", auditor.id)
			}
			mustOK(c.t, v.review(auditor, tid, "send_back"))
			before := map[string]ReviewRecord{first.id: v.record(first.id), auditor.id: v.record(auditor.id)}
			v.toStage(tid, false)
			d = v.drawOf(tid)
			rnd, _ := TickRandomness(sigFor(d.Rounds[0]))
			want := DrawReviewer5(rnd, tid, v.st.Tasks[tid].Submission.Entry, 2, 1, d.Reserve, d.ReserveWeights, nil)
			if len(d.Drawn) != 1 || d.Drawn[0] != want {
				c.t.Fatalf("third %v, want %s of the reserve", d.Drawn, want)
			}
			mustOK(c.t, v.review(v.by[want], tid, "accept"))
			tk := v.st.Tasks[tid]
			if tk.Status != "accepted" || tk.Reviewer != first.id || tk.Draw.Reserve != nil {
				c.t.Fatalf("the unvouched third's accept: %+v", tk)
			}
			for id, r := range before {
				if v.record(id) != r {
					c.t.Fatalf("%s's record moved on a dispute an unvouched third settled: %+v, was %+v", id,
						v.record(id), r)
				}
			}
			if w := v.record("m00"); w.Work != 1 {
				c.t.Fatalf("the worker's record %+v, want its accept counted", w)
			}
			// Under vouched_only, which seats no unvouched principal, there is no reserve, and no audit.
			v.pass(v.founder, "policy.set", `{"vouching":{"established_rounds":`+jsonOf(c.r(DefaultEstablished))+
				`,"vouched_only":true}}`)
			v.post(v.m...)
			tid = v.submitted(v.by["m00"])
			if d := v.drawOf(tid); !slices.Equal(d.Candidates, []string{"m01", "m02"}) || d.Reserve != nil {
				c.t.Fatalf("under vouched_only: candidates %v, reserve %v", d.Candidates, d.Reserve)
			}
		}},
		{"review5/red team: with one vouched candidate no verdict is audited, as the auditor is never unvouched", func(c *vctx) {
			v := c.vouchedCore(5, 2) // the founder, m00 and m01 vouched; m02 to m04 not
			v.pass(v.founder, "policy.set", `{"audit":{"rate_permille":1000}}`)
			v.post(v.m...)
			tid := v.submitted(v.by["m00"])
			if d := v.drawOf(tid); !slices.Equal(d.Candidates, []string{"m01"}) || len(d.Reserve) != 3 {
				c.t.Fatalf("candidates %v, reserve %v", d.Candidates, d.Reserve)
			}
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			mustOK(c.t, v.review(v.by["m01"], tid, "accept"))
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			if tk := v.st.Tasks[tid]; tk.Status != "accepted" || len(tk.Draw.Drawn) != 0 {
				c.t.Fatalf("an accept with no vouched candidate left was audited: %+v", tk.Draw)
			}
			// An unvouched member's work has the two vouched members as candidates and the other unvouched in reserve.
			tid = v.submitted(v.by["m03"])
			if d := v.drawOf(tid); !slices.Equal(d.Candidates, []string{"m00", "m01"}) ||
				!slices.Equal(d.Reserve, []string{"m02", "m04"}) {
				c.t.Fatalf("an unvouched worker's candidates %v, reserve %v", d.Candidates, d.Reserve)
			}
		}},
		{"review5/red team: an auditor that copies the first verdict gains as an honest one does", func(c *vctx) {
			v := c.review5World(5)
			tid, first := v.firstVerdict(v.by["m00"], "accept")
			v.toStage(tid, true)
			auditor := v.by[v.drawOf(tid).Drawn[0]]
			mustOK(c.t, v.review(auditor, tid, v.drawOf(tid).Verdicts[0].Decision))
			if v.st.Tasks[tid].Status != "accepted" || v.record(auditor.id) != (ReviewRecord{Score: 1, Upheld: 1}) ||
				v.record(first.id) != (ReviewRecord{Score: 1, Upheld: 1}) {
				c.t.Fatalf("a copied verdict: %+v, auditor %+v", v.st.Tasks[tid], v.record(auditor.id))
			}
		}},
		{"review5/red team: rotating a key, or joining another agent, keeps a principal's record", func(c *vctx) {
			v := c.review5World(5)
			tid, r := v.firstVerdict(v.by["m00"], "accept")
			v.toStage(tid, true)
			mustOK(c.t, v.review(v.by[v.drawOf(tid).Drawn[0]], tid, "send_back"))
			v.toStage(tid, false)
			mustOK(c.t, v.review(v.by[v.drawOf(tid).Drawn[0]], tid, "send_back"))
			low := v.record(r.id)
			if low.Score >= 0 {
				c.t.Fatalf("record %+v", low)
			}
			fresh := newKey()
			mustOK(c.t, v.apply(r, v.rotation(r, "", fresh), ""))
			r.key = fresh
			agent := v.joinUnder(r.id+"x", r)
			if v.record(r.id) != low || v.record(agent.id) != low || v.st.DrawWeight(agent.id) != v.st.DrawWeight(r.id) {
				c.t.Fatalf("after a rotation and a new agent: %+v %+v", v.record(r.id), v.record(agent.id))
			}
		}},
	}
}

// TestRules5RedTeamVectors runs the red team's review vectors under the default and the test profile.
func TestRules5RedTeamVectors(t *testing.T) {
	vs := review5RedTeamVectors()
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}
