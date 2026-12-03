package state

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The rules-5 review vectors (docs/rules-5/review.md): a verdict waits for its audit draw, an audit, a third review,
// lapses, records, weighted draws and the policy. Every vector runs under both profiles, as the rules-4 vectors do.

func onRules5(g *Genesis) { g.Rules = 5 }

// review5World is a rules-5 swarm of the founder and n members, every one a voter.
func (c *vctx) review5World(n int, mutate ...func(*Genesis)) *vw {
	return c.world("all", n, append([]func(*Genesis){onRules5}, mutate...)...)
}

// firstVerdict submits a task by worker, ticks to its first draw and has the member drawn give decision; it returns
// the task and the reviewer.
func (v *vw) firstVerdict(worker *actor, decision string) (string, *actor) {
	v.t.Helper()
	tid := v.drawTask(worker)
	mustOK(v.t, v.tickSig(v.drawOf(tid).Rounds[0]))
	r := v.by[v.drawOf(tid).Drawn[0]]
	mustOK(v.t, v.review(r, tid, decision))
	return tid, r
}

// toStage ticks so that the next stage of tid's draw is scheduled, then to its first round; for an audit stage it
// picks the scheduling tick's round so that the audit decision there comes out as audit says.
func (v *vw) toStage(tid string, audit bool) {
	v.t.Helper()
	d := v.drawOf(tid)
	if !d.Unscheduled() {
		v.t.Fatalf("%s's stage %d is scheduled already: %+v", tid, d.Stage, d)
	}
	delay, _, _ := v.st.reviewPolicy()
	entry := v.st.Tasks[tid].Submission.Entry
	at := v.st.Round
	for d.Stage == 1 {
		rnd, _ := TickRandomness(sigFor(max(at, d.from()) + delay))
		if (AuditCoin(rnd, tid, entry) < d.AuditRate) == audit {
			break
		}
		at++
	}
	mustOK(v.t, v.tickSig(at))
	if d := v.drawOf(tid); d.Unscheduled() || d.Rounds[0] != max(at, d.from())+delay {
		v.t.Fatalf("the tick at %d didn't schedule %s's stage: %+v", at, tid, d)
	}
	mustOK(v.t, v.tickSig(v.drawOf(tid).Rounds[0]))
}

// record is the record of id's principal.
func (v *vw) record(id string) ReviewRecord { return v.st.Record(v.st.Members[id].Principal) }

// panel is the members drawn to audit tid's verdict.
func (v *vw) panel(tid string) []*actor {
	v.t.Helper()
	d := v.drawOf(tid)
	if d.Stage != 1 || len(d.Drawn) < auditPanel {
		v.t.Fatalf("%s has no audit panel: %+v", tid, d)
	}
	return []*actor{v.by[d.Drawn[0]], v.by[d.Drawn[1]]}
}

// audited has the first verdict on a submission by worker be decision, audited by a panel giving audits, in order;
// it returns the task, the first reviewer and the panel.
func (v *vw) audited(worker *actor, decision string, audits ...string) (string, *actor, []*actor) {
	v.t.Helper()
	tid, r := v.firstVerdict(worker, decision)
	v.toStage(tid, true)
	panel := v.panel(tid)
	for i, d := range audits {
		mustOK(v.t, v.review(panel[i], tid, d))
	}
	return tid, r, panel
}

// sealOf is the commitment of id's verdict on tid.
func (v *vw) sealOf(tid, id string) string {
	v.t.Helper()
	for _, x := range v.drawOf(tid).Verdicts {
		if x.By == id {
			return x.Commitment
		}
	}
	v.t.Fatalf("%s gave no verdict on %s", id, tid)
	return ""
}

// revealAction is the task.reveal of a's sealed verdict on tid, with decision, note and salt as its bridge keeps them
// unless change alters them.
func (v *vw) revealAction(a *actor, tid string, change func(map[string]any)) map[string]any {
	v.t.Helper()
	sv := v.seals[v.sealOf(tid, a.id)]
	act := map[string]any{"oas": "task.reveal", "task": tid, "submission": sv.entry, "decision": sv.decision,
		"note": sv.note, "salt": sv.salt}
	if change != nil {
		change(act)
	}
	return act
}

func review5Vectors() []vector {
	return []vector{
		{"review5/a verdict is sealed, waits for its audit draw, and nobody reviews meanwhile", func(c *vctx) {
			v := c.review5World(5)
			tid, r := v.firstVerdict(v.by["m00"], "accept")
			tk := v.st.Tasks[tid]
			d := v.drawOf(tid)
			sv := v.seals[d.Verdicts[0].Commitment]
			if tk.Status != "submitted" || d.Stage != 1 || !d.Unscheduled() || len(d.Verdicts) != 1 || sv == nil ||
				d.Verdicts[0] != (Verdict{By: r.id, Commitment: VerdictCommitment(tid, tk.Submission.Entry, r.id,
					"accept", sv.salt, "")}) || !v.st.NeedsTick() {
				c.t.Fatalf("after the verdict: status %s, draw %+v", tk.Status, d)
			}
			if d.AuditRate != DefaultAuditRate {
				c.t.Fatalf("a new member's verdict on a new member's work is audited at %d, want %d", d.AuditRate,
					DefaultAuditRate)
			}
			if at, ok := v.st.NextDeadline(); !ok || at != v.st.Round {
				c.t.Fatalf("an unscheduled audit is due at once, not %d %v", at, ok)
			}
			mustFailWith(c.t, v.review(r, tid, "send_back"), "you gave your verdict")
			for _, a := range v.m {
				if a != r && a.id != "m00" {
					mustFailWith(c.t, v.review(a, tid, "accept"), "waits for the drand round")
				}
			}
			if v.record(r.id) != (ReviewRecord{}) || v.record("m00") != (ReviewRecord{}) || r.id == "" {
				c.t.Fatal("a verdict waiting for its audit moved a record")
			}
		}},
		{"review5/a drawn review that names its decision or note, or no commitment, is refused", func(c *vctx) {
			v := c.review5World(5)
			tid := v.drawTask(v.by["m00"])
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			r := v.by[v.drawOf(tid).Drawn[0]]
			good := VerdictCommitment(tid, v.st.Tasks[tid].Submission.Entry, r.id, "accept", strings.Repeat("ab", 32), "")
			for _, act := range []map[string]any{
				{"oas": "task.review", "task": tid, "decision": "accept", "commitment": good},
				{"oas": "task.review", "task": tid, "note": "looks fine", "commitment": good},
				{"oas": "task.review", "task": tid},
				{"oas": "task.review", "task": tid, "commitment": strings.ToUpper(good)},
				{"oas": "task.review", "task": tid, "commitment": good[:62]},
			} {
				mustFailWith(c.t, v.apply(r, act, ""), "sealed")
			}
			if d := v.drawOf(tid); d.Stage != 0 || len(d.Verdicts) != 0 {
				c.t.Fatalf("a refused review moved the draw: %+v", d)
			}
			mustOK(c.t, v.apply(r, map[string]any{"oas": "task.review", "task": tid, "commitment": good}, ""))
		}},
		{"review5/the next tick fixes the audit round a delay ahead, from the verdict's seen_round if later", func(c *vctx) {
			v := c.review5World(5)
			tid := v.drawTask(v.by["m00"])
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			r := v.by[v.drawOf(tid).Drawn[0]]
			later := v.st.Round + c.r(600)
			mustOK(c.t, v.apply(r, map[string]any{"oas": "task.review", "task": tid, "decision": "accept",
				"seen_round": later, "seen_signature": testSig(later)}, ""))
			if d := v.drawOf(tid); d.Verdicts[0].Seen != later {
				c.t.Fatalf("the verdict's seen round: %+v", d.Verdicts[0])
			}
			mustOK(c.t, v.tickSig(v.st.Round))
			delay, window, draws := v.st.reviewPolicy()
			d := v.drawOf(tid)
			want := []uint64{later + delay}
			for len(want) < int(draws) {
				want = append(want, want[len(want)-1]+window)
			}
			if !slices.Equal(d.Rounds, want) || d.OpenRound != want[len(want)-1]+window || d.Made != 0 {
				c.t.Fatalf("audit rounds %+v, want %v", d, want)
			}
		}},
		{"review5/a review's seen_round must be a round drand signed", func(c *vctx) {
			v := c.review5World(5)
			tid := v.drawTask(v.by["m00"])
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			r := v.by[v.drawOf(tid).Drawn[0]]
			mustFailWith(c.t, v.apply(r, map[string]any{"oas": "task.review", "task": tid, "decision": "accept",
				"seen_round": v.st.Round + 5, "seen_signature": testSig(v.st.Round + 6)}, ""), "seen_signature")
			mustFailWith(c.t, v.apply(r, map[string]any{"oas": "task.review", "task": tid, "decision": "accept",
				"seen_round": v.st.Round + 5}, ""), "or neither")
		}},
		{"review5/no tick passes an audit round", func(c *vctx) {
			v := c.review5World(5)
			tid, _ := v.firstVerdict(v.by["m00"], "accept")
			mustOK(c.t, v.tickSig(v.st.Round))
			at := v.drawOf(tid).Rounds[0]
			mustFailWith(c.t, v.tickSig(at+1), "passes round")
			if v.drawOf(tid).Made != 0 || v.st.Tasks[tid].Status != "submitted" {
				c.t.Fatal("a refused tick moved the audit")
			}
		}},
		{"review5/a verdict not audited is revealed, and settles when it is", func(c *vctx) {
			v := c.review5World(5)
			v.manual = true
			worker := v.by["m00"]
			tid, r := v.firstVerdict(worker, "accept")
			v.toStage(tid, false)
			d := v.drawOf(tid)
			if v.st.Tasks[tid].Status != "submitted" || d.Stage != 2 || !d.Unscheduled() || len(d.Drawn) != 0 {
				c.t.Fatalf("not audited: %+v", d)
			}
			for _, a := range v.m {
				if a.id != "m00" && a != r {
					mustFailWith(c.t, v.review(a, tid, "accept"), "being revealed")
				}
			}
			mustOK(c.t, v.revealOf(v.sealOf(tid, r.id)))
			tk := v.st.Tasks[tid]
			if tk.Status != "accepted" || tk.Reviewer != r.id || tk.Draw.Verdicts[0].Decision != "accept" ||
				tk.Draw.Candidates != nil || tk.Draw.Weights != nil {
				c.t.Fatalf("revealed: status %s, reviewer %s, draw %+v", tk.Status, tk.Reviewer, tk.Draw)
			}
			if got := v.st.Members[worker.id].Credits; len(got) != 1 || got[0].Reviewer != r.id {
				c.t.Fatalf("credits %+v", got)
			}
			if v.record(worker.id) != (ReviewRecord{Work: 1}) || v.record(r.id) != (ReviewRecord{}) {
				c.t.Fatalf("records: worker %+v, reviewer %+v (an unaudited verdict moves no score)",
					v.record(worker.id), v.record(r.id))
			}
		}},
		{"review5/a send back not audited sends the work back once revealed", func(c *vctx) {
			v := c.review5World(5)
			worker := v.by["m00"]
			tid, _ := v.firstVerdict(worker, "send_back")
			v.toStage(tid, false)
			if tk := v.st.Tasks[tid]; tk.Status != "claimed" || tk.SendBacks != 1 || tk.Claimant != worker.id {
				c.t.Fatalf("sent back: %+v", tk)
			}
			if v.record(worker.id) != (ReviewRecord{Work: -4}) {
				c.t.Fatalf("worker's record %+v", v.record(worker.id))
			}
		}},
		{"review5/the reveal is due a window after the next tick, from the verdicts' seen_round if later", func(c *vctx) {
			v := c.review5World(5)
			v.manual = true
			tid, _, panel := v.audited(v.by["m00"], "accept", "accept")
			later := v.st.Round + c.r(1200)
			mustOK(c.t, v.apply(panel[1], map[string]any{"oas": "task.review", "task": tid, "decision": "accept",
				"seen_round": later, "seen_signature": testSig(later)}, ""))
			if d := v.drawOf(tid); d.Stage != 2 || !d.Unscheduled() {
				c.t.Fatalf("the panel's second verdict: %+v", d)
			}
			mustOK(c.t, v.tickSig(v.st.Round))
			_, window, _ := v.st.reviewPolicy()
			d := v.drawOf(tid)
			if d.Stage != 2 || d.Rounds == nil || len(d.Rounds) != 0 || d.OpenRound != later+window {
				c.t.Fatalf("reveal due %+v, want %d", d, later+window)
			}
			if at, ok := v.st.NextDeadline(); !ok || at != d.OpenRound {
				c.t.Fatalf("the reveal's round isn't a deadline: %d %v", at, ok)
			}
			mustOK(c.t, v.tickSig(d.OpenRound-1))
			if v.st.Tasks[tid].Status != "submitted" {
				c.t.Fatal("settled before its reveal round")
			}
		}},
		{"review5/a tick at an audit round fixes no reveal round, and the next tick counts from its own round", func(c *vctx) {
			v := c.review5World(5)
			v.manual = true
			tid, _ := v.firstVerdict(v.by["m00"], "accept")
			v.toStage(tid, false)
			if d := v.drawOf(tid); d.Stage != 2 || !d.Unscheduled() {
				c.t.Fatalf("the tick at the audit round fixed the reveal's round: %+v", d)
			}
			at := v.st.Round + c.r(300)
			mustOK(c.t, v.tickSig(at))
			_, window, _ := v.st.reviewPolicy()
			if d := v.drawOf(tid); d.OpenRound != at+window {
				c.t.Fatalf("reveal due %+v, want %d", d, at+window)
			}
		}},
		{"review5/an audited verdict draws a panel of two at the audit round, from the others by weight", func(c *vctx) {
			v := c.review5World(5)
			tid, r := v.firstVerdict(v.by["m00"], "accept")
			v.toStage(tid, true)
			d := v.drawOf(tid)
			rnd, _ := TickRandomness(sigFor(d.Rounds[0]))
			entry := v.st.Tasks[tid].Submission.Entry
			a := DrawReviewer5(rnd, tid, entry, 1, 1, d.Candidates, d.Weights, []string{r.id})
			b := DrawReviewer5(rnd, tid, entry, 1, 2, d.Candidates, d.Weights, []string{a, r.id})
			if d.Made != 1 || !slices.Equal(d.Drawn, []string{a, b}) || a == r.id || b == r.id || a == b {
				c.t.Fatalf("panel %v, want %s and %s", d.Drawn, a, b)
			}
			for _, x := range v.m {
				if x.id != a && x.id != b {
					mustFailWith(c.t, v.review(x, tid, "accept"), "")
				}
			}
			mustOK(c.t, v.review(v.by[a], tid, "accept"))
			if d := v.drawOf(tid); d.Stage != 1 || len(d.Verdicts) != 2 {
				c.t.Fatalf("one of the panel's verdicts closed the audit: %+v", d)
			}
		}},
		{"review5/a panel that agrees settles the submission and upholds all three verdicts", func(c *vctx) {
			v := c.review5World(5)
			worker := v.by["m00"]
			tid, r, panel := v.audited(worker, "accept", "accept", "accept")
			tk := v.st.Tasks[tid]
			if tk.Status != "accepted" || tk.Reviewer != r.id || tk.Draw.Stage != 2 {
				c.t.Fatalf("status %s reviewer %s draw %+v", tk.Status, tk.Reviewer, tk.Draw)
			}
			for _, x := range append([]*actor{r}, panel...) {
				if got := v.record(x.id); got != (ReviewRecord{Score: 1, Upheld: 1}) {
					c.t.Fatalf("%s's record %+v", x.id, got)
				}
				if v.st.Members[x.id].Reviews != 1 {
					c.t.Fatalf("%s's reviews counted wrong", x.id)
				}
			}
			if v.record(worker.id).Work != 1 {
				c.t.Fatal("work counted wrong")
			}
		}},
		{"review5/a split panel's majority decides, and the overturned accept costs its reviewer score_down", func(c *vctx) {
			v := c.review5World(5)
			worker := v.by["m00"]
			tid, r, panel := v.audited(worker, "accept", "send_back", "send_back")
			if tk := v.st.Tasks[tid]; tk.Status != "claimed" || tk.SendBacks != 1 || tk.Reviewer != "" {
				c.t.Fatalf("after the panel: %+v", tk)
			}
			if got := v.record(r.id); got != (ReviewRecord{Score: -DefaultScoreDown, Overturned: 1}) {
				c.t.Fatalf("first reviewer %+v", got)
			}
			for _, x := range panel {
				if got := v.record(x.id); got != (ReviewRecord{Score: 1, Upheld: 1}) {
					c.t.Fatalf("auditor %s %+v (the panel's second verdict is blind, and scored)", x.id, got)
				}
			}
			if v.record(worker.id).Work != -4 {
				c.t.Fatalf("worker %+v", v.record(worker.id))
			}
		}},
		{"review5/an overturned send back costs 2, and the accept stands with its first reviewer's credit", func(c *vctx) {
			v := c.review5World(5)
			worker := v.by["m00"]
			tid, r, panel := v.audited(worker, "accept", "send_back", "accept")
			if tk := v.st.Tasks[tid]; tk.Status != "accepted" || tk.Reviewer != r.id {
				c.t.Fatalf("accepted by %s: %+v", tk.Reviewer, tk)
			}
			if got := v.record(panel[0].id); got != (ReviewRecord{Score: -2, Overturned: 1}) {
				c.t.Fatalf("auditor %+v", got)
			}
			for _, x := range []*actor{r, panel[1]} {
				if got := v.record(x.id); got != (ReviewRecord{Score: 1, Upheld: 1}) {
					c.t.Fatalf("%s %+v", x.id, got)
				}
			}
		}},
		{"review5/a panel member slow to give its verdict is joined by one more at the next round", func(c *vctx) {
			v := c.review5World(6)
			tid, r, panel := v.audited(v.by["m00"], "accept", "accept")
			d := v.drawOf(tid)
			mustOK(c.t, v.tickSig(d.Rounds[1]))
			d = v.drawOf(tid)
			rnd, _ := TickRandomness(sigFor(d.Rounds[1]))
			want := DrawReviewer5(rnd, tid, v.st.Tasks[tid].Submission.Entry, 1, 3, d.Candidates, d.Weights,
				[]string{panel[0].id, panel[1].id, r.id})
			if d.Made != 2 || len(d.Drawn) != 3 || d.Drawn[2] != want {
				c.t.Fatalf("after the second round: %+v, want %s drawn", d, want)
			}
			mustOK(c.t, v.review(v.by[want], tid, "accept"))
			if tk := v.st.Tasks[tid]; tk.Status != "accepted" || len(tk.Draw.Verdicts) != 3 {
				c.t.Fatalf("settled %+v", tk)
			}
			if v.record(panel[1].id) != (ReviewRecord{}) {
				c.t.Fatalf("a drawn member who gave nothing: %+v", v.record(panel[1].id))
			}
		}},
		{"review5/an audit no one gives lets the verdict stand at its lapse, and moves no score", func(c *vctx) {
			v := c.review5World(5)
			worker := v.by["m00"]
			tid, r := v.firstVerdict(worker, "accept")
			v.toStage(tid, true)
			v.tickTo(v.drawOf(tid).OpenRound)
			if d := v.drawOf(tid); d.Stage != 2 || len(d.Verdicts) != 1 {
				c.t.Fatalf("after the lapse: %+v", d)
			}
			mustOK(c.t, v.tickSig(v.st.Round)) // the reveal's round is fixed; the verdict was revealed at once
			tk := v.st.Tasks[tid]
			if tk.Status != "accepted" || tk.Reviewer != r.id {
				c.t.Fatalf("after the lapse: %+v", tk)
			}
			if v.record(r.id) != (ReviewRecord{}) || v.record(worker.id).Work != 1 {
				c.t.Fatalf("records %+v %+v", v.record(r.id), v.record(worker.id))
			}
		}},
		{"review5/a disagreement the panel's lapse leaves tied sends the work back, unscored", func(c *vctx) {
			v := c.review5World(5)
			worker := v.by["m00"]
			tid, r, panel := v.audited(worker, "accept", "send_back")
			v.tickTo(v.drawOf(tid).OpenRound)
			if tk := v.st.Tasks[tid]; tk.Status != "claimed" || tk.SendBacks != 1 {
				c.t.Fatalf("after the panel's lapse: %+v", tk)
			}
			if v.record(r.id) != (ReviewRecord{}) || v.record(panel[0].id) != (ReviewRecord{}) ||
				v.record(worker.id).Work != -4 {
				c.t.Fatal("a tie moved a score")
			}
		}},
		{"review5/a verdict not by the first member drawn is always audited", func(c *vctx) {
			v := c.review5World(5)
			tid := v.drawTask(v.by["m00"])
			d := v.drawOf(tid)
			v.tickTo(d.Rounds[1])
			second := v.by[v.drawOf(tid).Drawn[1]]
			mustOK(c.t, v.review(second, tid, "accept"))
			if d := v.drawOf(tid); !d.Verdicts[0].Late || d.AuditRate != 1000 {
				c.t.Fatalf("a fallback verdict: %+v", d)
			}
			v.toStage(tid, true)
			if len(v.drawOf(tid).Drawn) != auditPanel {
				c.t.Fatal("the late verdict wasn't audited")
			}
		}},
		{"review5/the open round's verdict is late, and audited", func(c *vctx) {
			v := c.review5World(5)
			tid := v.drawTask(v.by["m00"])
			v.tickTo(v.drawOf(tid).OpenRound)
			d := v.drawOf(tid)
			var anyone *actor
			for _, a := range v.m {
				if a.id != "m00" && !slices.Contains(d.Drawn, a.id) {
					anyone = a
				}
			}
			mustOK(c.t, v.review(anyone, tid, "accept"))
			if d := v.drawOf(tid); !d.Verdicts[0].Late || d.AuditRate != 1000 {
				c.t.Fatalf("an open verdict: %+v", d)
			}
		}},
		{"review5/the audit rate rises for an overturned reviewer, and for a sent-back worker whatever the decision", func(c *vctx) {
			v := c.review5World(5)
			tid, r, _ := v.audited(v.by["m00"], "accept", "send_back", "send_back")
			p := v.st.auditPolicy()
			low := v.record(r.id)
			if got, want := p.AuditRate(low, ReviewRecord{}, true), uint64(DefaultAuditRate+
				(DefaultAuditLowRate-DefaultAuditRate)*(1000-p.Weight(low))/(1000-DefaultMinDrawWeight)); got != want ||
				got <= DefaultAuditRate {
				c.t.Fatalf("audit rate %d, want %d", got, want)
			}
			// The sealed verdict's decision is unknown when its audit rate is fixed, so a send back of the sent-back
			// worker's work is audited at the worker's rate too.
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.submit", "task": tid,
				"claim": v.st.Tasks[tid].Claim, "summary": "again"}, ""))
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			x := v.by[v.drawOf(tid).Drawn[0]]
			mustOK(c.t, v.review(x, tid, "send_back"))
			want := p.AuditRate(v.record(x.id), v.record("m00"), true)
			if got := v.drawOf(tid).AuditRate; got != want || got <= DefaultAuditRate {
				c.t.Fatalf("a sealed send back of a sent-back worker's work: audit rate %d, want %d", got, want)
			}
		}},
		{"review5/candidates' weights are their records' at the submission", func(c *vctx) {
			v := c.review5World(5)
			_, r, _ := v.audited(v.by["m00"], "accept", "send_back", "send_back")
			var other *actor
			for _, a := range v.m {
				if a != r && a.id != "m00" {
					other = a
					break
				}
			}
			next := v.drawTask(other)
			d := v.drawOf(next)
			for i, cand := range d.Candidates {
				if want := v.st.auditPolicy().Weight(v.record(cand)); d.Weights[i] != want {
					c.t.Fatalf("%s's weight %d, want %d", cand, d.Weights[i], want)
				}
			}
			i := slices.Index(d.Candidates, r.id)
			if i < 0 || d.Weights[i] >= 1000 {
				c.t.Fatalf("the overturned reviewer %s: candidates %v weights %v", r.id, d.Candidates, d.Weights)
			}
		}},
		{"review5/a principal's agents share its record, and delegating keeps it", func(c *vctx) {
			v := c.review5World(4)
			second := v.joinUnder("m01b", v.by["m01"])
			worker := v.by["m00"]
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Shared"}, ""))
			tid := ShortID("t-", v.founder.last)
			mustOK(c.t, v.apply(second, map[string]any{"oas": "task.claim", "task": tid}, ""))
			v.settle(tid) // rules 5 holds a submission until its claim window closes
			mustOK(c.t, v.apply(second, map[string]any{"oas": "task.submit", "task": tid,
				"claim": v.st.Tasks[tid].Claim, "summary": "done"}, ""))
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(tid).Rounds[0]))
			mustOK(c.t, v.review(v.by[v.drawOf(tid).Drawn[0]], tid, "send_back"))
			v.toStage(tid, false)
			if v.record("m01") != (ReviewRecord{Work: -4}) || v.record("m01b") != v.record("m01") ||
				v.record(worker.id) != (ReviewRecord{}) {
				c.t.Fatalf("records m01 %+v m01b %+v", v.record("m01"), v.record("m01b"))
			}
		}},
		{"review5/records are the state map's leaves records/<principal>", func(c *vctx) {
			v := c.review5World(5)
			tid, _ := v.firstVerdict(v.by["m00"], "accept")
			v.toStage(tid, false)
			p := v.st.Members["m00"].Principal
			mustOK(c.t, v.tickSig(v.st.Round))
			pr, err := v.st.ProveLeaf("records/" + p)
			if err != nil {
				c.t.Fatal(err)
			}
			if !pr.Found || string(pr.Value) != `{"work":1}` || pr.Verify() != nil {
				c.t.Fatalf("proof %+v", pr)
			}
		}},
		{"review5/a reset counts its first dropped step as an overturned accept", func(c *vctx) {
			v := c.review5World(5)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			worker := v.by["m00"]
			tid, r := v.codeVerdict("core", worker, 'a')
			v.toStage(tid, false)
			if v.st.Tasks[tid].Status != "accepted" {
				c.t.Fatalf("not accepted: %+v", v.st.Tasks[tid])
			}
			v.pass(v.founder, "repo.reset", "core@0")
			if got := v.record(r.id); got != (ReviewRecord{Score: -DefaultScoreDown, Overturned: 1}) {
				c.t.Fatalf("the accepting reviewer's record %+v", got)
			}
			if got := v.record(worker.id); got.Work != 1-4 {
				c.t.Fatalf("the worker's record %+v", got)
			}
		}},
		{"review5/a held verdict on a code change settles though another lands, and an accept on an old head goes back to rebase", func(c *vctx) {
			v := c.review5World(6)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			held, other := v.codeClaim("core", v.by["m00"], 'a'), v.codeClaim("core", v.by["m01"], 'b')
			v.settle(held) // both claim windows open and close together
			v.settle(other)
			v.codeSubmitClaimed("core", held, v.by["m00"], 'a')
			v.codeSubmitClaimed("core", other, v.by["m01"], 'b')
			mustOK(c.t, v.tickSig(v.st.Round))
			mustOK(c.t, v.tickSig(v.drawOf(held).Rounds[0]))
			var reviewers []*actor
			for _, tid := range []string{held, other} {
				r := v.by[v.drawOf(tid).Drawn[0]]
				mustOK(c.t, v.review(r, tid, "accept"))
				reviewers = append(reviewers, r)
			}
			// A round at which the held accept isn't audited and the other is, so the held one lands first.
			delay, _, _ := v.st.reviewPolicy()
			coin := func(tid string, at uint64) bool {
				rnd, _ := TickRandomness(sigFor(at + delay))
				return AuditCoin(rnd, tid, v.st.Tasks[tid].Submission.Entry) < v.drawOf(tid).AuditRate
			}
			at := v.st.Round
			for coin(held, at) || !coin(other, at) {
				at++
			}
			mustOK(c.t, v.tickSig(at))
			mustOK(c.t, v.tickSig(at+delay))
			if v.st.Tasks[held].Status != "accepted" {
				c.t.Fatalf("held: %+v", v.st.Tasks[held])
			}
			d := v.drawOf(other)
			if tk := v.st.Tasks[other]; tk.Status != "submitted" || tk.Rebase || d.Stage != 1 ||
				len(d.Drawn) != auditPanel {
				c.t.Fatalf("the other, under audit, isn't sent back to rebase: %+v %+v", tk, d)
			}
			panel := v.panel(other)
			mustOK(c.t, v.review(panel[0], other, "accept"))
			mustOK(c.t, v.review(panel[1], other, "accept"))
			if tk := v.st.Tasks[other]; tk.Status != "claimed" || !tk.Rebase || tk.SendBacks != 0 ||
				tk.Draw.Candidates != nil || tk.Claimant != "m01" {
				c.t.Fatalf("the other, accepted on an old head: %+v", tk)
			}
			if v.record("m01").Work != 0 || v.record(reviewers[1].id).Score != 1 || v.record(panel[0].id).Score != 1 ||
				v.record(panel[1].id).Score != 1 {
				c.t.Fatalf("records: worker %+v, first %+v, panel %+v %+v", v.record("m01"), v.record(reviewers[1].id),
					v.record(panel[0].id), v.record(panel[1].id))
			}
		}},
		{"review5/a submission no one can be drawn for is reviewed first come, at once", func(c *vctx) {
			v := c.review5World(0)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Starter", "starter": true}, ""))
			tid := ShortID("t-", v.founder.last)
			w := v.join("newcomer")
			mustOK(c.t, v.apply(w, map[string]any{"oas": "task.claim", "task": tid}, ""))
			v.settle(tid)
			mustOK(c.t, v.apply(w, map[string]any{"oas": "task.submit", "task": tid, "claim": v.st.Tasks[tid].Claim,
				"summary": "done"}, ""))
			if v.st.Tasks[tid].Draw != nil {
				c.t.Fatalf("draw %+v", v.st.Tasks[tid].Draw)
			}
			mustOK(c.t, v.review(v.founder, tid, "accept"))
			if v.st.Tasks[tid].Status != "accepted" || v.record("newcomer").Work != 1 {
				c.t.Fatalf("first come: %+v, record %+v", v.st.Tasks[tid], v.record("newcomer"))
			}
		}},
		{"review5/the auditor is never of the first reviewer's principal", func(c *vctx) {
			v := c.review5World(2)
			v.joinUnder("m01b", v.by["m01"])
			v.tickBy(v.st.Policy.Tenure + 1)
			for range 6 {
				v.post(v.by["m01"]) // its principal's voting agent, kept from dormancy as claim windows move the clock
				tid := v.drawTask(v.by["m00"])
				v.tickTo(v.drawOf(tid).OpenRound)
				mustOK(c.t, v.review(v.by["m01b"], tid, "accept"))
				v.toStage(tid, true)
				d := v.drawOf(tid)
				for _, a := range d.Drawn {
					if v.st.Members[a].Principal == v.st.Members["m01"].Principal {
						c.t.Fatalf("auditor %s shares the first reviewer's principal", a)
					}
				}
				v.tickTo(d.OpenRound)
			}
		}},
		{"review5/policy.audit is set, checked and reset by policy.set", func(c *vctx) {
			v := c.review5World(3)
			v.pass(v.founder, "policy.set", `{"audit":{"rate_permille":300,"score_bound":30,"score_down":10}}`)
			if p := v.st.auditPolicy(); p.Rate != 300 || p.Bound != 30 || p.Down != 10 || p.LowRate != DefaultAuditLowRate {
				c.t.Fatalf("policy %+v", p)
			}
			for _, bad := range []string{`{"audit":{"rate_permille":1001}}`, `{"audit":{"score_down":49}}`,
				`{"audit":{"min_weight_permille":1001}}`, `{"audit":{"max_weight_permille":999}}`,
				`{"audit":{"max_weight_permille":10001}}`, `{"audit":{"score_bound":1001}}`, `{"audit":{"rate":5}}`} {
				if _, err := v.propose(v.founder, "policy.set", bad); err == nil {
					c.t.Fatalf("%s opened", bad)
				}
			}
			v.pass(v.founder, "policy.set", `{"audit":{}}`)
			if v.st.Policy.Audit != nil {
				c.t.Fatalf("{} kept %+v", v.st.Policy.Audit)
			}
		}},
		{"review5/a genesis on rules 5 takes policy.audit, checked", func(c *vctx) {
			v := c.review5World(1, func(g *Genesis) { g.Policy.Audit = &AuditPolicy{Rate: 500} })
			if v.st.auditPolicy().Rate != 500 {
				c.t.Fatalf("policy %+v", v.st.Policy.Audit)
			}
		}},
	}
}

// codeVerdict has worker submit a change on repo's head (codeSubmit), the swarm draw its reviewer, and the reviewer
// accept it; it returns the task and the reviewer.
func (v *vw) codeVerdict(repo string, worker *actor, c byte) (string, *actor) {
	v.t.Helper()
	tid := v.codeSubmit(repo, worker, c)
	mustOK(v.t, v.tickSig(v.st.Round))
	mustOK(v.t, v.tickSig(v.drawOf(tid).Rounds[0]))
	r := v.by[v.drawOf(tid).Drawn[0]]
	mustOK(v.t, v.review(r, tid, "accept"))
	return tid, r
}

// codeSubmit has the founder create a task on repo and worker claim it, and once its claim window has closed submit a
// change on the head, with no tick after; it returns the task.
func (v *vw) codeSubmit(repo string, worker *actor, c byte) string {
	v.t.Helper()
	tid := v.codeClaim(repo, worker, c)
	v.settle(tid)
	v.codeSubmitClaimed(repo, tid, worker, c)
	return tid
}

// codeClaim has the founder create a task on repo and worker claim it; it returns the task.
func (v *vw) codeClaim(repo string, worker *actor, c byte) string {
	v.t.Helper()
	mustOK(v.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Code " + string(c), "repo": repo}, ""))
	tid := ShortID("t-", v.founder.last)
	mustOK(v.t, v.apply(worker, map[string]any{"oas": "task.claim", "task": tid}, ""))
	return tid
}

// codeSubmitClaimed has worker submit change c on repo's head for tid, which it holds.
func (v *vw) codeSubmitClaimed(repo, tid string, worker *actor, c byte) {
	v.t.Helper()
	head := v.st.Repos[repo].Head
	commit := fmt.Sprintf("%040x", c)
	bundle := "sha256:" + hex.EncodeToString(sha256.New().Sum([]byte{c}))[:64]
	mustOK(v.t, v.apply(worker, map[string]any{"oas": "task.submit", "task": tid, "claim": v.st.Tasks[tid].Claim,
		"summary": "change", "artifacts": []map[string]any{{"name": "b.bundle", "digest": bundle}},
		"git": map[string]any{"base": head, "head": commit, "bundle": bundle}}, ""))
}

// TestRules5ReviewVectors runs every rules-5 review vector under the default and the test profile.
func TestRules5ReviewVectors(t *testing.T) {
	vs := review5Vectors()
	seen := map[string]bool{}
	for _, v := range vs {
		if seen[v.name] {
			t.Fatalf("two vectors named %q", v.name)
		}
		seen[v.name] = true
	}
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestRules4ReadsNoAuditPolicy checks that rules 4 reads neither policy.audit nor a review's seen_round, as software
// before rules 5 didn't: a rules-4 genesis naming it, of any type, is the same swarm, and a rules-4 policy.set naming
// it is refused as a field the policy doesn't have.
func TestRules4ReadsNoAuditPolicy(t *testing.T) {
	defer capRules(4)()
	for _, p := range profiles() {
		c := &vctx{t: t, p: p}
		plain := c.world("all", 1)
		for _, audit := range []any{map[string]any{"rate_permille": 999}, "any", 7} {
			g := map[string]any{"oas": "swarm.genesis", "name": "v4", "goal": "Start", "rules": 4,
				"join": map[string]any{"mode": "open"}, "host_key": did(plain.host.key),
				"policy": map[string]any{"listed": true, "audit": audit}}
			_, m := plain.founder.msg(t, "", g, "")
			act, ok := m.Action()
			if !ok {
				t.Fatal("no action")
			}
			dec, err := DecodeGenesis(act)
			if err != nil || dec.Policy.Audit != nil {
				t.Fatalf("a rules-4 genesis read policy.audit %v: %v %+v", audit, err, dec.Policy.Audit)
			}
		}
		if _, err := plain.propose(plain.founder, "policy.set", `{"audit":{"rate_permille":300}}`); err == nil {
			t.Fatal("rules 4 opened a policy.set of audit")
		}
	}
}

// TestRules4ReadsNoSealedReview checks that sealing is rules 5's alone: under rules 4 a review that carries only a
// commitment is refused for its missing decision, a review's commitment is ignored beside its decision, and a
// task.reveal is an unknown kind, kept and not interpreted.
func TestRules4ReadsNoSealedReview(t *testing.T) {
	defer capRules(4)()
	for _, p := range profiles() {
		c := &vctx{t: t, p: p}
		v := c.world("all", 4)
		tid := v.drawTask(v.by["m00"])
		mustOK(t, v.tickSig(v.drawOf(tid).Rounds[0]))
		r := v.by[v.drawOf(tid).Drawn[0]]
		commitment := strings.Repeat("ab", 32)
		mustFailWith(t, v.apply(r, map[string]any{"oas": "task.review", "task": tid, "commitment": commitment}, ""),
			"decision must be accept or send_back")
		before := v.st.Root()
		mustOK(t, v.apply(r, map[string]any{"oas": "task.reveal", "task": tid, "decision": "accept",
			"salt": commitment}, ""))
		if tk := v.st.Tasks[tid]; tk.Status != "submitted" || v.st.Root() == before {
			t.Fatalf("a rules-4 task.reveal: %+v", tk)
		}
		mustOK(t, v.apply(r, map[string]any{"oas": "task.review", "task": tid, "decision": "accept",
			"commitment": commitment}, ""))
		if tk := v.st.Tasks[tid]; tk.Status != "accepted" || len(tk.Draw.Verdicts) != 0 {
			t.Fatalf("a rules-4 review with a commitment: %+v %+v", tk, tk.Draw)
		}
	}
}

// TestDrawReviewer5Pinned pins rules 5's weighted draw and audit decision to answers computed apart from this code,
// by a few lines of Python over hashlib.
func TestDrawReviewer5Pinned(t *testing.T) {
	var rnd [32]byte
	for i := range rnd {
		rnd[i] = byte(i)
	}
	cands := []string{"alice", "bob", "carol", "dave"}
	even, uneven := []uint64{1000, 1000, 1000, 1000}, []uint64{500, 2000, 1000, 1500}
	for _, c := range []struct {
		stage, k int
		weights  []uint64
		out      []string
		want     string
	}{{0, 1, even, nil, "alice"}, {0, 1, uneven, nil, "carol"}, {1, 1, uneven, []string{"bob"}, "dave"},
		{2, 2, uneven, []string{"bob", "dave"}, "carol"}, {0, 3, even, []string{"alice", "carol"}, "bob"},
		{0, 1, nil, nil, "alice"}} {
		if got := DrawReviewer5(rnd, "t-1234abcd", 42, c.stage, c.k, cands, c.weights, c.out); got != c.want {
			t.Errorf("stage %d draw %d weights %v out %v: %s, want %s", c.stage, c.k, c.weights, c.out, got, c.want)
		}
	}
	if got := DrawReviewer5(rnd, "t-1234abcd", 42, 0, 1, cands, even, cands); got != "" {
		t.Errorf("every candidate out: %q", got)
	}
	for _, c := range []struct {
		task  string
		entry int64
		want  uint64
	}{{"t-1234abcd", 42, 36}, {"t-1234abcd", 43, 427}, {"t-ffff0000", 7, 366}} {
		if got := AuditCoin(rnd, c.task, c.entry); got != c.want {
			t.Errorf("audit coin of %s at %d: %d, want %d", c.task, c.entry, got, c.want)
		}
	}
}

// TestDrawReviewer5IsWeighted draws 60,000 times over candidates weighted 500, 1000, 1500 and 2000 and checks each is
// drawn in proportion to its weight, within 4.5 standard deviations.
func TestDrawReviewer5IsWeighted(t *testing.T) {
	cands := []string{"a", "b", "c", "d"}
	weights := []uint64{500, 1000, 1500, 2000}
	counts := map[string]int{}
	const n = 60000
	for i := range n {
		var rnd [32]byte
		binary.BigEndian.PutUint64(rnd[:], uint64(i))
		rnd = sha256.Sum256(rnd[:])
		counts[DrawReviewer5(rnd, "t-"+strconv.Itoa(i%7), int64(i%11), 0, 1, cands, weights, nil)]++
	}
	for i, c := range cands {
		p := float64(weights[i]) / 5000
		sd := math.Sqrt(n * p * (1 - p))
		if got := float64(counts[c]); math.Abs(got-n*p) > 4.5*sd {
			t.Errorf("%s drawn %v times, want %.0f ± %.0f", c, got, n*p, sd)
		}
	}
}

// ringRun is what a ring did in ringByChance: its tasks, how many first verdicts on them were its own, how many of its
// bad versions were accepted, the verdicts given, and the rounds from submission to settled outcome.
type ringRun struct {
	tasks, ringTasks, ringFirst, ringBad, verdicts int
	wait                                           uint64
}

// ringByChance drives n tasks through the state machine of a swarm of the founder and eight workers, three of them a
// ring that submits a bad first version of each of its tasks, accepts its own work at once and never reviews honest
// work, while honest members send back every bad version and accept the rest whenever the rules let them.
func ringByChance(t *testing.T, rules, n int) ringRun {
	c := &vctx{t: t, p: profiles()[0]}
	v := c.world("all", 8, func(g *Genesis) { g.Rules = rules })
	ring := map[string]bool{"m05": true, "m06": true, "m07": true}
	var r ringRun
	for i := 0; i < n; i++ {
		worker := v.m[i%len(v.m)]
		mustOK(t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Ring"}, ""))
		tid := ShortID("t-", v.founder.last)
		mustOK(t, v.apply(worker, map[string]any{"oas": "task.claim", "task": tid}, ""))
		if v.st.Tasks[tid].Window != nil {
			v.settle(tid) // rules 5 holds the submission until its claim window closes
		}
		at := v.st.Round
		bad := ring[worker.id]
		first := true
		for v.st.Tasks[tid].Status != "accepted" {
			task := v.st.Tasks[tid]
			if task.Status == "claimed" {
				summary := "done"
				if bad {
					summary = "bad"
				}
				mustOK(t, v.apply(worker, map[string]any{"oas": "task.submit", "task": tid, "claim": task.Claim,
					"summary": summary}, ""))
				continue
			}
			acted := false
			for _, a := range append([]*actor{v.founder}, v.m...) {
				if v.st.CanReview(task, a.id) != nil || (ring[a.id] && !ring[worker.id]) {
					continue
				}
				decision := "accept"
				if !ring[a.id] && task.Submission.Summary == "bad" {
					decision = "send_back"
				}
				if first && ring[worker.id] {
					r.ringTasks++
					if ring[a.id] {
						r.ringFirst++
					}
				}
				first = false
				mustOK(t, v.review(a, tid, decision))
				r.verdicts++
				acted = true
				break
			}
			if acted {
				if tk := v.st.Tasks[tid]; tk.Status == "claimed" {
					bad = false
				}
				continue
			}
			d := task.Draw
			next, ok := d.Pending()
			if d.Unscheduled() {
				next = v.st.Round
			} else if !ok {
				next = d.OpenRound
			}
			mustOK(t, v.tickSig(next))
			if tk := v.st.Tasks[tid]; tk.Status == "claimed" {
				bad = false
			}
		}
		r.tasks++
		r.wait += v.st.Round - at
		if ring[worker.id] && v.st.Tasks[tid].Submission.Summary == "bad" {
			r.ringBad++
		}
	}
	return r
}

// TestRules5CollusionRingByChance runs ringByChance's ring on rules 4 and on rules 5 with the default audit policy.
// On rules 4 the ring is drawn first for its own work 2/7 of the time and lands its bad version as often. On rules 5
// the audits overturn its accepts, which lowers its members' draw weights, so it is drawn for its own work less often
// than chance and lands far fewer bad versions.
func TestRules5CollusionRingByChance(t *testing.T) {
	if raceEnabled {
		t.Skip("drives thousands of tasks through two swarms: CI runs it without -race, in its property step")
	}
	n := 1200
	if testing.Short() {
		n = 600
	}
	r4, r5 := ringByChance(t, 4, n), ringByChance(t, 5, n)
	chance := 2.0 / 7
	for _, x := range []struct {
		rules int
		r     ringRun
	}{{4, r4}, {5, r5}} {
		t.Logf("rules %d, %d tasks: the ring gave the first verdict on %d of its %d tasks (%.1f%%) and landed the bad "+
			"version of %d (%.1f%%); %.2f verdicts per submission; %.0f rounds on average from the first submission "+
			"to the accept", x.rules, x.r.tasks, x.r.ringFirst, x.r.ringTasks, 100*rate(x.r.ringFirst, x.r.ringTasks),
			x.r.ringBad, 100*rate(x.r.ringBad, x.r.ringTasks), float64(x.r.verdicts)/float64(x.r.tasks),
			float64(x.r.wait)/float64(x.r.tasks))
	}
	sd := math.Sqrt(chance * (1 - chance) / float64(r5.ringTasks))
	if got := rate(r5.ringBad, r5.ringTasks); got > chance-4*sd {
		t.Errorf("on rules 5 the ring landed %.1f%% of its bad versions, not more than 4 sd under rules 4's chance "+
			"(%.1f%%)", 100*got, 100*chance)
	}
	if got := rate(r5.ringFirst, r5.ringTasks); got > chance {
		t.Errorf("on rules 5 the ring gave the first verdict on %.1f%% of its work, over chance", 100*got)
	}
}

// rate is a share, 0 when the whole is 0.
func rate(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole)
}
