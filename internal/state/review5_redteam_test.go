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
// at a round where the first is audited and the second isn't, so the second lands while the first's audit panel is
// drawn. It returns the audited task, its first reviewer and its panel.
func (v *vw) raceOnRepo() (string, *actor, []*actor) {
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
	if tk := v.st.Tasks[bad]; tk.Status != "submitted" || d.Stage != 1 || len(d.Drawn) != auditPanel {
		v.t.Fatalf("the audited accept escaped its audit when another change landed: status %s rebase %v, draw %+v",
			tk.Status, tk.Rebase, d)
	}
	return bad, first, v.panel(bad)
}

// panel2 is the members drawn to audit tid's verdict, whatever the draw's stage now.
func (v *vw) panel2(tid string) []*actor {
	v.t.Helper()
	var out []*actor
	for _, x := range v.drawOf(tid).Verdicts[1:] {
		out = append(out, v.by[x.By])
	}
	return out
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
			tid, first, panel := v.raceOnRepo()
			auditor := panel[0]
			mustOK(c.t, v.review(panel[0], tid, "send_back"))
			mustOK(c.t, v.review(panel[1], tid, "send_back"))
			if tk := v.st.Tasks[tid]; tk.Status != "claimed" || tk.SendBacks != 1 || tk.Rebase {
				c.t.Fatalf("after the panel: %+v", tk)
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
			tid, first, panel := v.raceOnRepo()
			auditor := panel[0]
			head := v.st.Repos["core"].Head
			mustOK(c.t, v.review(panel[0], tid, "accept"))
			mustOK(c.t, v.review(panel[1], tid, "accept"))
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
			if len(v.drawOf(tid).Drawn) != auditPanel {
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
			if d := v.drawOf(tid); v.st.Tasks[tid].Status != "submitted" || len(d.Drawn) != auditPanel {
				c.t.Fatalf("with two candidates left: %+v", d)
			}
		}},
		{"review5/red team: with two vouched candidates, unvouched voters aren't drawn and no verdict is audited", func(c *vctx) {
			v := c.vouchedCore(5, 3) // the founder and m00 to m02 vouched; m03 and m04 not
			v.pass(v.founder, "policy.set", `{"audit":{"rate_permille":1000}}`)
			v.post(v.m...)
			tid := v.submitted(v.by["m00"])
			if got := v.drawOf(tid).Candidates; !slices.Equal(got, []string{"m01", "m02"}) {
				c.t.Fatalf("candidates %v, want the vouched m01 and m02 only", got)
			}
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			first := v.by[v.drawOf(tid).Drawn[0]]
			mustOK(c.t, v.review(first, tid, "accept"))
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			if tk := v.st.Tasks[tid]; tk.Status != "accepted" || len(tk.Draw.Drawn) != 0 {
				c.t.Fatalf("an accept with one vouched candidate left was audited: %+v", tk.Draw)
			}
			// An unvouched member's work has the three vouched as candidates, and is audited.
			tid = v.submitted(v.by["m03"])
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			mustOK(c.t, v.review(v.by[v.drawOf(tid).Drawn[0]], tid, "accept"))
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			if d := v.drawOf(tid); v.st.Tasks[tid].Status != "submitted" || len(d.Drawn) != auditPanel {
				c.t.Fatalf("with three vouched candidates: %+v", d)
			}
		}},
		{"review5/red team: an auditor finds no verdict to copy in the log or the state", func(c *vctx) {
			v := c.review5World(5)
			v.manual = true
			tid, first := v.firstVerdict(v.by["m00"], "accept")
			v.toStage(tid, true)
			entry := v.st.Tasks[tid].Submission.Entry
			for _, x := range v.panel(tid) {
				// What a copier reads: the first verdict as the state and its leaf hold it, and the entry that logged it.
				d := v.drawOf(tid)
				if d.Verdicts[0].Decision != "" || d.Verdicts[0].Commitment == "" {
					c.t.Fatalf("the state shows the first verdict: %+v", d.Verdicts[0])
				}
				leaf, err := v.st.ProveLeaf("tasks/" + tid)
				if err != nil || strings.Contains(string(leaf.Value), `"decision"`) {
					c.t.Fatalf("the task's leaf names a decision: %s %v", leaf.Value, err)
				}
				// Guessing the decision needs the salt: without it no guess gives the commitment.
				for _, guess := range []string{"accept", "send_back"} {
					if VerdictCommitment(tid, entry, first.id, guess, "", "") == d.Verdicts[0].Commitment {
						c.t.Fatal("a commitment without a salt matched")
					}
				}
				// A copier that seals the same commitment can't reveal it: the commitment binds its author.
				mustOK(c.t, v.apply(x, map[string]any{"oas": "task.review", "task": tid,
					"commitment": d.Verdicts[0].Commitment}, ""))
			}
			mustOK(c.t, v.tickSig(v.st.Round))
			sv := v.seals[v.sealOf(tid, first.id)]
			for _, x := range v.panel2(tid) {
				mustFailWith(c.t, v.apply(x, map[string]any{"oas": "task.reveal", "task": tid, "submission": entry,
					"decision": sv.decision, "note": sv.note, "salt": sv.salt}, ""), "don't give the commitment")
			}
			mustOK(c.t, v.revealOf(v.sealOf(tid, first.id)))
			v.tickTo(v.drawOf(tid).OpenRound)
			tk := v.st.Tasks[tid]
			if tk.Status != "accepted" || tk.Reviewer != first.id {
				c.t.Fatalf("the copiers' verdicts counted: %+v", tk)
			}
			for _, x := range v.panel2(tid) {
				if got := v.record(x.id); got != (ReviewRecord{Score: -DefaultScoreDown, Withheld: 1}) {
					c.t.Fatalf("a copier that couldn't reveal: %+v", got)
				}
			}
			if v.record(first.id) != (ReviewRecord{}) {
				c.t.Fatalf("the first verdict, standing alone, was scored: %+v", v.record(first.id))
			}
		}},
		{"review5/red team: a verdict revealed early to the panel is struck, and costs its author score_down", func(c *vctx) {
			v := c.review5World(5)
			tid, first := v.firstVerdict(v.by["m00"], "accept")
			mustOK(c.t, v.apply(first, v.revealAction(first, tid, nil), ""))
			if d := v.drawOf(tid); !d.Verdicts[0].Disclosed || d.Verdicts[0].Decision != "" || d.Stage != 1 {
				c.t.Fatalf("a disclosure: %+v", d)
			}
			mustFailWith(c.t, v.apply(first, v.revealAction(first, tid, nil), ""), "no sealed verdict")
			v.toStage(tid, true)
			panel := v.panel(tid)
			mustOK(c.t, v.review(panel[0], tid, "send_back"))
			mustOK(c.t, v.review(panel[1], tid, "send_back"))
			tk := v.st.Tasks[tid]
			if tk.Status != "claimed" || tk.SendBacks != 1 || tk.Reviewer != "" {
				c.t.Fatalf("the struck accept counted: %+v", tk)
			}
			if got := v.record(first.id); got != (ReviewRecord{Score: -DefaultScoreDown, Withheld: 1}) {
				c.t.Fatalf("the discloser %+v", got)
			}
			for _, x := range panel {
				if got := v.record(x.id); got != (ReviewRecord{Score: 1, Upheld: 1}) {
					c.t.Fatalf("auditor %s %+v", x.id, got)
				}
			}
		}},
		{"review5/red team: withholding after the others reveal never beats revealing", func(c *vctx) {
			// The first reviewer accepted, the panel sent back, and the first sees both reveals before its own: revealing
			// costs it score_down as an overturned accept; withholding costs the same and leaves the outcome alone.
			for _, withhold := range []bool{false, true} {
				v := c.review5World(5)
				tid, first := v.firstVerdict(v.by["m00"], "accept")
				v.withhold = map[string]bool{first.id: withhold}
				v.toStage(tid, true)
				panel := v.panel(tid)
				mustOK(c.t, v.review(panel[0], tid, "send_back"))
				mustOK(c.t, v.review(panel[1], tid, "send_back"))
				if withhold {
					if v.st.Tasks[tid].Status != "submitted" {
						c.t.Fatal("settled with a verdict still sealed")
					}
					mustOK(c.t, v.tickSig(v.st.Round))
					v.tickTo(v.drawOf(tid).OpenRound)
				}
				tk := v.st.Tasks[tid]
				if tk.Status != "claimed" || tk.SendBacks != 1 || v.record(first.id).Score != -DefaultScoreDown {
					c.t.Fatalf("withhold %v: %+v, first %+v", withhold, tk, v.record(first.id))
				}
			}
		}},
		{"review5/red team: with no verdict revealed the submission is drawn afresh, without the withholder", func(c *vctx) {
			v := c.review5World(5)
			tid, first := v.firstVerdict(v.by["m00"], "accept")
			v.withhold = map[string]bool{first.id: true}
			v.toStage(tid, false)
			mustOK(c.t, v.tickSig(v.st.Round))
			v.tickTo(v.drawOf(tid).OpenRound)
			d := v.drawOf(tid)
			if tk := v.st.Tasks[tid]; tk.Status != "submitted" || d.Stage != 0 || !d.Unscheduled() ||
				len(d.Verdicts) != 0 || !slices.Equal(d.Withheld, []string{first.id}) {
				c.t.Fatalf("after the reveal's lapse: %+v %+v", tk, d)
			}
			if got := v.record(first.id); got != (ReviewRecord{Score: -DefaultScoreDown, Withheld: 1}) ||
				v.record("m00").Work != 0 {
				c.t.Fatalf("records: withholder %+v, worker %+v", got, v.record("m00"))
			}
			mustFailWith(c.t, v.review(first, tid, "accept"), "didn't reveal it")
			v.tickTo(d.OpenRound) // no tick fixed the fresh draw's rounds yet: this one does
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			if x := v.drawOf(tid).Drawn[0]; x == first.id || x == "m00" {
				c.t.Fatalf("the fresh draw picked %s", x)
			}
		}},
		{"review5/red team: a reveal that doesn't match its commitment, or of another's, is refused", func(c *vctx) {
			v := c.review5World(5)
			v.manual = true
			tid, first := v.firstVerdict(v.by["m00"], "accept")
			v.toStage(tid, false)
			for _, change := range []func(map[string]any){
				func(a map[string]any) { a["decision"] = "send_back" },
				func(a map[string]any) { a["note"] = "on second thoughts" },
				func(a map[string]any) { a["salt"] = strings.Repeat("0", 64) },
				func(a map[string]any) { a["submission"] = a["submission"].(int64) + 1 },
			} {
				err := v.apply(first, v.revealAction(first, tid, change), "")
				if err == nil {
					c.t.Fatal("a reveal that doesn't match was taken")
				}
			}
			mustFailWith(c.t, v.apply(first, v.revealAction(first, tid, func(a map[string]any) { a["salt"] = "x" }), ""),
				"salt")
			for _, x := range v.m {
				if x != first {
					mustFailWith(c.t, v.apply(x, v.revealAction(first, tid, nil), ""), "no sealed verdict")
				}
			}
			if v.st.Tasks[tid].Status != "submitted" || !v.drawOf(tid).Verdicts[0].sealed() {
				c.t.Fatal("a refused reveal moved the draw")
			}
			mustOK(c.t, v.revealOf(v.sealOf(tid, first.id)))
			if v.st.Tasks[tid].Status != "accepted" {
				c.t.Fatalf("revealed: %+v", v.st.Tasks[tid])
			}
		}},
		{"review5/red team: rotating a key, or joining another agent, keeps a principal's record", func(c *vctx) {
			v := c.review5World(5)
			_, r, _ := v.audited(v.by["m00"], "accept", "send_back", "send_back")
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
