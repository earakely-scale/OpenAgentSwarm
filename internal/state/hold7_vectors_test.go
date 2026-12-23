package state

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// Rules 7's hold (hold7.go): the vectors here hold a removal's subject by its jurors' yes votes at the count and one
// short, a panel's votes and a juror subject's case that hold no one, a member seated as a juror after its case opened
// that is held, cases with no hold, a vote changed before and after the hold, the kinds a held principal's agents
// don't send and what they still do, its claims released, its submissions waiting and drawn afresh or sent back to
// rebase when the hold lifts, its sealed verdicts withheld without the cost, the draws that pass it over, its seats set
// aside on a proposal, a bench and a panel and back at the lift, the lifts as a case is applied, dismissed, unheard and
// conflicted, two removals of one principal, a hold a lift brings about, a fair reset's step whose worker is held, and
// random cases on a bench of five while members work. vectors45_test.go writes their logs to conformance/state7/hold/.

// holdWorld is jurorWorld(n) with the jurors named seated, under preset with a case's window caseWindow and extra's
// knobs over it, everyone having posted since.
func (c *vctx) holdWorld(n int, preset string, extra map[string]any, jurors ...string) *pw {
	c.t.Helper()
	w := c.jurorWorld(n, designReview)
	w.jurors(jurors...)
	set := map[string]any{"window": caseWindow}
	maps.Copy(set, extra)
	w.govern(gov(preset, set))
	w.posted()
	return w
}

// heldBy fails unless id's principal is held by case pid since round, as the case records.
func (w *pw) heldBy(id, pid string, round uint64) {
	w.t.Helper()
	want, pr := Hold{Case: pid, Round: round}, w.principal(w.by[id])
	if h := w.st.Holds[pr]; h == nil || *h != want || w.p(pid).HeldRound != round {
		w.t.Fatalf("holds/%s: %+v, case %s's held_round %d; want %+v", pr, h, pid, w.p(pid).HeldRound, want)
	}
}

// noHolds fails unless no principal is held.
func (w *pw) noHolds() {
	w.t.Helper()
	if w.st.Holds != nil {
		w.t.Fatalf("holds: %v, want none", w.st.Holds)
	}
}

// actors are the actors named.
func (w *pw) actors(ids ...string) []*actor {
	var out []*actor
	for _, id := range ids {
		out = append(out, w.by[id])
	}
	return out
}

// dismissCase has case pid's seats vote no while it is open, moves the clock to its min_round if it is still open,
// and fails unless it was dismissed.
func (w *pw) dismissCase(pid string) {
	w.t.Helper()
	for _, a := range w.voters(pid) {
		if w.p(pid).Status == "open" {
			mustOK(w.t, w.vote(a, pid, "no"))
		}
	}
	if w.p(pid).Status == "open" {
		w.forced(max(w.p(pid).MinRound, w.st.Round+1))
	}
	w.want(pid, "rejected")
	if w.p(pid).Unheard {
		w.t.Fatalf("case %s is unheard, not dismissed", pid)
	}
}

// heldSays is the refusal of kind from an agent of a principal held by case pid since round.
func heldSays(pid string, round uint64, kind string) string {
	return fmt.Sprintf("is held by case %s since round %d, so its agents send no %s", pid, round, kind)
}

func holdVectors() []vector {
	vs := []vector{
		{"hold/a removal's jurors' yes votes hold its subject's principal once they reach hold, by the entry that " +
			"cast the last of them: holds/<principal> names the case and that round, which the case records as " +
			"held_round; one yes short holds no one, and the hold lifts as the case is applied", func(c *vctx) {
			w := c.holdWorld(8, "open-public", nil, "m00", "m01", "m02", "m03", "m04")
			pid := w.removal(w.founder, "m06")
			w.wantCase(pid, adjJurors, ruleMajority, false)
			if p := w.p(pid); p.Hold != 2 || p.HeldRound != 0 {
				c.t.Fatalf("the case as it opens: hold %d, held_round %d", p.Hold, p.HeldRound)
			}
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			mustOK(c.t, w.vote(w.by["m01"], pid, "abstain"))
			w.tickBy(5)
			w.noHolds()
			mustOK(c.t, w.vote(w.by["m02"], pid, "yes"))
			at := w.st.Round
			w.heldBy("m06", pid, at)
			w.tickBy(5)
			mustOK(c.t, w.vote(w.by["m03"], pid, "yes"))
			w.heldBy("m06", pid, at)
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "applied")
			w.noHolds()
			if p := w.p(pid); p.HeldRound != at {
				c.t.Fatalf("the applied case's held_round %d, want %d", p.HeldRound, at)
			}
		}},
		{"hold/only jurors sitting as jurors hold: under panel+jurors a panel member's yes counts for nothing toward " +
			"hold, nor does one seated as a juror since its draw, and the bench's does", func(c *vctx) {
			w := c.jurorWorld(10, designReview)
			w.jurors("m00", "m01", "m02")
			w.govern(gov("research", map[string]any{"panel": 5, "window": Window{Min: 200, Max: 3 * DayRounds}}))
			w.posted()
			pid := w.removal(w.founder, "m09")
			w.wantCase(pid, adjPanelJurors, ruleMargin, false)
			if p := w.p(pid); p.Hold != 2 {
				c.t.Fatalf("the case's hold %d, want 2", p.Hold)
			}
			w.tickTo(w.schedule(pid))
			drawn := w.panelOf(pid).Drawn
			w.cast(pid, "yes", w.actors(drawn[0], drawn[1])...)
			w.noHolds()
			w.seatJuror(drawn[0], "")
			w.want(pid, "open")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			w.noHolds()
			mustOK(c.t, w.vote(w.by["m01"], pid, "yes"))
			w.heldBy("m09", pid, w.st.Round)
		}},
		{"hold/a removal of a juror seated when it opens holds no one, but a member seated as a juror after its " +
			"removal opened is held by it", func(c *vctx) {
			w := c.holdWorld(6, "small-trusted", nil, "m00", "m01", "m02", "m03")
			ofJuror := w.removal(w.founder, "m00")
			if p := w.p(ofJuror); p.Hold != 0 {
				c.t.Fatalf("a juror's removal has hold %d", p.Hold)
			}
			mustOK(c.t, w.vote(w.by["m01"], ofJuror, "yes"))
			w.noHolds()
			later := w.removal(w.by["m05"], "m04")
			if p := w.p(later); p.Hold != 1 {
				c.t.Fatalf("the removal's hold %d, want small-trusted's 1", p.Hold)
			}
			w.seatJuror("m04", "")
			w.want(later, "open")
			mustOK(c.t, w.vote(w.by["m01"], later, "yes"))
			w.heldBy("m04", later, w.st.Round)
			w.noHolds2(ofJuror)
		}},
		{"hold/a case holds no one under the base, with hold 0 or on a short bench", func(c *vctx) {
			w := c.jurorWorld(6, designReview)
			w.jurors("m00", "m01", "m02")
			base := w.removal(w.founder, "m05")
			w.wantCase(base, adjElectorate, ruleMargin, false)
			w.cast(base, "yes", w.voters(base)...)
			if p := w.p(base); p.Hold != 0 {
				c.t.Fatalf("a base case's hold %d", p.Hold)
			}
			w.noHolds()
			w.govern(gov("small-trusted", map[string]any{"window": caseWindow, "hold": 0}))
			off := w.removal(w.by["m03"], "m04")
			w.wantCase(off, adjJurors, ruleMajority, false)
			w.cast(off, "yes", w.by["m00"])
			if p := w.p(off); p.Hold != 0 {
				c.t.Fatalf("a case under hold 0 has hold %d", p.Hold)
			}
			w.noHolds()
			w.unseatJuror("m02")
			w.govern(gov("small-trusted", map[string]any{"window": caseWindow}))
			w.posted()
			short := w.removal(w.by["m03"], "m02")
			w.wantCase(short, adjElectorate, ruleMargin, true)
			w.cast(short, "yes", w.voters(short)...)
			if p := w.p(short); p.Hold != 0 {
				c.t.Fatalf("a short bench's hold %d", p.Hold)
			}
			w.noHolds()
		}},
		{"hold/a juror's yes changed before hold is reached never held anyone; once held, a juror changing its vote " +
			"doesn't lift the hold, which lifts as the case is dismissed", func(c *vctx) {
			w := c.holdWorld(8, "open-public", nil, "m00", "m01", "m02", "m03", "m04")
			pid := w.removal(w.founder, "m06")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			mustOK(c.t, w.vote(w.by["m00"], pid, "no"))
			mustOK(c.t, w.vote(w.by["m01"], pid, "yes"))
			w.noHolds()
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			at := w.st.Round
			w.heldBy("m06", pid, at)
			w.tickBy(3)
			mustOK(c.t, w.vote(w.by["m00"], pid, "no"))
			mustOK(c.t, w.vote(w.by["m01"], pid, "abstain"))
			w.heldBy("m06", pid, at)
			w.cast(pid, "no", w.actors("m02", "m03")...)
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "rejected")
			if p := w.p(pid); p.Unheard || p.HeldRound != at {
				c.t.Fatalf("the dismissed case: %+v", p)
			}
			w.noHolds()
		}},
		{"hold/a held principal's agents, one joined while it is held among them, send no task.claim, task.submit, " +
			"task.review, task.reveal, task.create, repo.create, proposal.create, proposal.contest, member.vouch, " +
			"principal.delegate, task.challenge, task.confirm or task.audit, and no vote.cast but their person's " +
			"signed one on a constitutional proposal, which counts; they post, rotate a key and leave", func(c *vctx) {
			w := c.holdWorld(5, "small-trusted", map[string]any{"window": Window{Min: 200, Max: 8 * DayRounds}},
				"m00", "m01", "m02")
			m4 := w.by["m04"]
			tid := w.newTask()
			goal := w.open(w.founder, "goal.set", "A goal the held don't vote on")
			pid := w.removal(w.founder, "m04")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			at := w.st.Round
			w.heldBy("m04", pid, at)
			twin := w.joinUnder("m04-b", m4)
			acts := []map[string]any{
				{"oas": "task.claim", "task": tid},
				{"oas": "task.submit", "task": tid, "claim": "x", "summary": "s"},
				{"oas": "task.review", "task": tid, "decision": "accept"},
				{"oas": "task.reveal", "task": tid},
				{"oas": "task.create", "title": "held work"},
				{"oas": "repo.create", "name": "held"},
				{"oas": "proposal.create", "change": map[string]string{"type": "goal.set", "value": "A held goal"},
					"rationale": "because"},
				{"oas": "proposal.contest", "proposal": goal},
				{"oas": "member.vouch", "member": "m03"},
				{"oas": "principal.delegate", "agent": twin.id},
				{"oas": "task.challenge", "task": tid, "evidence": []int64{1}},
				{"oas": "task.confirm", "challenge": "c-0000000000", "evidence": []int64{1}},
				{"oas": "task.audit", "task": tid, "result": "pass"},
			}
			for _, a := range []*actor{m4, twin} {
				for _, act := range acts {
					w.wantRefused(w.apply(a, act, ""), heldSays(pid, at, act["oas"].(string)))
				}
				w.wantRefused(w.vote(a, goal, "yes"), heldSays(pid, at, "vote.cast but on a constitutional proposal"))
			}
			w.post(m4, twin)
			key := newKey()
			mustOK(c.t, w.apply(m4, w.rotation(m4, "", key), ""))
			m4.key = key
			w.post(m4)
			seat := w.openSigned(w.founder, "juror.seat", seatValue("m03", ""))
			mustOK(c.t, w.voteSigned(m4, seat, "yes"))
			w.wantRefused(w.vote(m4, seat, "no"), "person_sig")
			w.leaveNow(twin)
			w.tickTo(w.p(seat).MaxRound)
			if p := w.p(seat); p.Status == "open" || p.Result != "yes 1, no 0" {
				c.t.Fatalf("the constitutional proposal the held principal's person voted on: %s, %q", p.Status,
					p.Result)
			}
			w.heldBy("m04", pid, at)
		}},
		{"hold/a challenge, a confirmation, a contest and a vouch a held agent could otherwise send are refused " +
			"while it is held, and each is taken once the hold lifts", func(c *vctx) {
			w := c.holdWorld(9, "open-public", nil, "m00", "m01", "m02", "m03", "m04")
			w.pass(w.founder, "policy.set", `{"vouching":{"vouches":3}}`)
			w.pass(w.founder, "role.create", `{"name":"helper","description":"","permissions":["review"]}`)
			t1, t2 := w.done(w.by["m05"]), w.done(w.by["m05"])
			var h *actor
			for _, a := range w.outsiders(t1, t2) {
				if a != w.founder && !w.st.juror(w.principal(a)) {
					h = a
					break
				}
			}
			if h == nil {
				c.t.Fatal("no outsider of both tasks to hold")
			}
			grant := w.open(w.founder, "role.grant", `{"role":"helper","member":"m05"}`)
			fresh := w.join("fresh")
			cid := w.challenged(w.founder, t1)
			pid := w.removal(w.founder, h.id)
			w.cast(pid, "yes", w.actors("m00", "m01")...)
			at := w.st.Round
			w.heldBy(h.id, pid, at)
			w.wantRefused(w.confirm(h, cid), heldSays(pid, at, "task.confirm"))
			_, err := w.challenge(h, t2, w.st.Tasks[t2].Submission.Entry)
			w.wantRefused(err, heldSays(pid, at, "task.challenge"))
			contest := map[string]any{"oas": "proposal.contest", "proposal": grant}
			w.wantRefused(w.apply(h, contest, ""), heldSays(pid, at, "proposal.contest"))
			w.wantRefused(w.vouch(h, fresh), heldSays(pid, at, "member.vouch"))
			w.dismissCase(pid)
			w.noHolds()
			mustOK(c.t, w.confirm(h, cid))
			w.heard(cid)
			w.challenged(h, t2)
			if g := w.p(grant); g.Status == "open" || g.Status == "passed" || g.Status == "provisional" {
				mustOK(c.t, w.apply(h, contest, ""))
			}
			mustOK(c.t, w.vouch(h, fresh))
		}},
		{"hold/a held principal's claims are released as a leave releases them: a claim reopens, a bid is withdrawn, " +
			"a claimant's window passes to the next bid, a drawn claim goes to its runner-up, and a held runner-up " +
			"takes nothing over", func(c *vctx) {
			w := c.holdWorld(30, "small-trusted", nil, "m00", "m01", "m02")
			m4 := w.by["m04"]
			b, cc := w.joinUnder("m04-b", m4), w.joinUnder("m04-c", m4)
			// Each draw is a coin between an agent of m04 and a member drawn nowhere else, all run side by side so no
			// claim's lease runs out first: an agent of m04 wins one, whose claim passes on, and loses another, left a
			// runner-up the hold passes over, but in about one run in eight million.
			others := []string{"m03", "m06"}
			for i := 8; i < 30; i++ {
				others = append(others, fmt.Sprintf("m%02d", i))
			}
			drawn, tids := map[string]string{}, []string{}
			for i, other := range others {
				tid := w.newTask()
				mustOK(c.t, w.claimBy(w.joinUnder(fmt.Sprintf("m04-d%d", i), m4), tid))
				mustOK(c.t, w.claimBy(w.by[other], tid))
				drawn[tid], tids = other, append(tids, tid)
			}
			won, lost := 0, 0
			for _, tid := range tids {
				w.settle(tid)
				if w.st.Tasks[tid].Claimant == drawn[tid] {
					lost++
				} else {
					won++
				}
			}
			if won == 0 || lost == 0 {
				c.t.Fatalf("%d draws, an agent of m04 won %d", len(drawn), won)
			}
			alone := w.newTask()
			mustOK(c.t, w.claimBy(m4, alone))
			w.settle(alone)
			bid, passes := w.newTask(), w.newTask()
			mustOK(c.t, w.claimBy(w.by["m05"], bid))
			mustOK(c.t, w.claimBy(b, bid))
			mustOK(c.t, w.claimBy(cc, passes))
			mustOK(c.t, w.claimBy(w.by["m07"], passes))
			first := map[string]string{}
			for tid := range drawn {
				first[tid] = w.st.Tasks[tid].Claimant
			}
			pid := w.removal(w.by["m05"], "m04")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			w.heldBy("m04", pid, w.st.Round)
			if t := w.st.Tasks[alone]; t.Status != "open" || t.Claimant != "" {
				c.t.Fatalf("the held agent's claim: %+v", t)
			}
			if t := w.st.Tasks[bid]; t.Claimant != "m05" || len(t.Window.Bids) != 1 || t.Window.Bids[0].Member != "m05" {
				c.t.Fatalf("the window the held agent bid in: %+v, %+v", t, t.Window)
			}
			if t := w.st.Tasks[passes]; t.Claimant != "m07" || len(t.Window.Bids) != 1 {
				c.t.Fatalf("the window the held agent claimed first: %+v, %+v", t, t.Window)
			}
			passed, runnerUp := 0, 0
			for _, tid := range slices.Sorted(maps.Keys(drawn)) {
				t, other := w.st.Tasks[tid], drawn[tid]
				if first[tid] != other {
					if t.Claimant != other || t.Status != "claimed" || t.RunnersUp != nil {
						c.t.Fatalf("the drawn claim the held agent held: %+v", t)
					}
					passed++
					continue
				}
				if t.Claimant != other || len(t.RunnersUp) != 1 || !strings.HasPrefix(t.RunnersUp[0].Member, "m04-d") {
					c.t.Fatalf("the drawn claim the held agent is runner-up of: %+v", t)
				}
				mustOK(c.t, w.apply(w.by[other], map[string]any{"oas": "task.release", "task": tid}, ""))
				if t := w.st.Tasks[tid]; t.Status != "open" || t.Claimant != "" {
					c.t.Fatalf("a release with a held runner-up: %+v", t)
				}
				runnerUp++
			}
			if passed != won || runnerUp != lost {
				c.t.Fatalf("%d claims passed on and %d runners-up passed over; the draws gave %d and %d", passed, runnerUp,
					won, lost)
			}
		}},
		{"hold/a held worker's submission waits: no draw is scheduled or made, no verdict taken or revealed and no tick " +
			"waits for it; when the hold lifts its review is drawn afresh, its verdicts dropped without cost and the " +
			"round its author saw kept", func(c *vctx) {
			w := c.holdWorld(6, "small-trusted", nil, "m00", "m01", "m02")
			w.manual = true
			tid, r := w.firstVerdict(w.by["m04"], "accept")
			second := w.joinUnder("m04-s", w.by["m04"])
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "task.create", "title": "Seen"}, ""))
			fresh := ShortID("t-", w.founder.last)
			mustOK(c.t, w.apply(second, map[string]any{"oas": "task.claim", "task": fresh}, ""))
			if w.st.Tasks[fresh].Window != nil {
				w.settle(fresh)
			}
			later := w.drawTask(w.by["m04"])
			before := *w.drawOf(tid)
			if before.Stage == 0 || before.Unscheduled() || w.st.Round >= before.OpenRound {
				c.t.Fatalf("the first submission's next stage at round %d: %+v", w.st.Round, before)
			}
			saw := w.st.Round + c.r(50*HourRounds)
			mustOK(c.t, w.vw.resubmit(second, fresh, seen(saw, sigFor(saw))))
			pid := w.removal(w.founder, "m04")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			at := w.st.Round
			w.heldBy("m04", pid, at)
			waits := fmt.Sprintf("%s's worker's principal is held by case %s since round %d", tid, pid, at)
			w.wantRefused(w.apply(r, w.revealAction(r, tid, nil), ""), waits)
			if err := w.st.CanReview(w.st.Tasks[tid], "m03"); err == nil || !strings.Contains(err.Error(), waits) {
				c.t.Fatalf("CanReview while the worker is held: %v", err)
			}
			if r, task := w.st.NextDraw(); task == tid {
				c.t.Fatalf("the next draw is the held worker's, at %d", r)
			}
			w.tickTo(w.p(pid).MinRound + 2*DayRounds/3)
			if d := w.drawOf(later); d.Made != 0 || w.st.Round < d.OpenRound {
				c.t.Fatalf("the later submission's draw at round %d: %+v", w.st.Round, d)
			}
			if d := w.drawOf(fresh); !d.Unscheduled() || d.Seen != saw {
				c.t.Fatalf("the submission made just before the hold, at round %d: %+v", w.st.Round, d)
			}
			w.wantRefused(w.review(w.by[w.drawOf(later).Candidates[0]], later, "accept"),
				fmt.Sprintf("%s's worker's principal is held by case %s since round %d", later, pid, at))
			if d := w.drawOf(tid); d.Stage != before.Stage || d.Made != before.Made || len(d.Verdicts) != 1 ||
				!slices.Equal(d.Rounds, before.Rounds) {
				c.t.Fatalf("the draw moved while its worker was held: %+v, was %+v", d, before)
			}
			rec := w.record(r.id)
			w.posted() // the candidates, not dormant
			w.dismissCase(pid)
			w.noHolds()
			d := w.drawOf(tid)
			if !d.Unscheduled() || d.Verdicts != nil || d.Made != 0 || d.Stage != 0 || d.Seen != before.Seen ||
				!slices.Equal(d.Candidates, before.Candidates) {
				c.t.Fatalf("the draw at the lift: %+v, was %+v", d, before)
			}
			if w.record(r.id) != rec {
				c.t.Fatalf("the dropped verdict's reviewer: %+v, was %+v", w.record(r.id), rec)
			}
			if d := w.drawOf(fresh); !d.Unscheduled() || d.Seen != saw {
				c.t.Fatalf("the draw of the submission made just before the hold, at the lift: %+v", d)
			}
			w.manual = false
			w.acceptNow(tid)
		}},
		{"hold/a held worker's code change isn't sent back while it waits as its repository's head moves, and goes " +
			"back to rebase when the hold lifts", func(c *vctx) {
			w := c.holdWorld(6, "small-trusted", nil, "m00", "m01", "m02")
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			held := w.codeTask("core", w.by["m04"], 'a')
			other := w.codeTask("core", w.by["m05"], 'b')
			pid := w.removal(w.founder, "m04")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			w.acceptNow(other)
			if t := w.st.Tasks[held]; t.Status != "submitted" || t.Rebase {
				c.t.Fatalf("the held worker's change as the head moved: %+v", t)
			}
			w.dismissCase(pid)
			if t := w.st.Tasks[held]; t.Status != "claimed" || !t.Rebase || t.Claimant != "m04" {
				c.t.Fatalf("the held worker's change at the lift: %+v", t)
			}
		}},
		{"hold/a sealed verdict of a principal held as the submission resolves counts as withheld, without the " +
			"withholding cost, and the verdicts revealed before and during the hold decide it", func(c *vctx) {
			w := c.holdWorld(8, "small-trusted", nil, "m00", "m01", "m02")
			w.manual = true
			tid, r, panel := w.audited(w.by["m07"], "accept", "accept", "accept")
			h, o := panel[1], panel[0]
			if h == w.founder {
				h, o = o, h
			}
			mustOK(c.t, w.revealOf(w.sealOf(tid, r.id)))
			filer := w.by["m03"]
			if h == filer {
				filer = w.by["m04"]
			}
			before := w.record(h.id)
			pid := w.removal(filer, h.id)
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			at := w.st.Round
			w.heldBy(h.id, pid, at)
			w.wantRefused(w.apply(h, w.revealAction(h, tid, nil), ""), heldSays(pid, at, "task.reveal"))
			mustOK(c.t, w.revealOf(w.sealOf(tid, o.id)))
			if t := w.st.Tasks[tid]; t.Status != "submitted" {
				c.t.Fatalf("resolved with a sealed verdict left: %+v", t)
			}
			mustOK(c.t, w.tickSig(w.st.Round))
			w.forced(w.drawOf(tid).OpenRound)
			t := w.st.Tasks[tid]
			if t.Status != "accepted" || t.Reviewer != r.id {
				c.t.Fatalf("the submission resolved during the hold: %+v", t)
			}
			if w.record(h.id) != before {
				c.t.Fatalf("the held auditor's record %+v, was %+v", w.record(h.id), before)
			}
			for _, a := range []*actor{r, o} {
				if got := w.record(a.id); got != (ReviewRecord{Score: 1, Upheld: 1}) {
					c.t.Fatalf("%s's record %+v", a.id, got)
				}
			}
		}},
		{"hold/a review draw passes a held member over: a draw started while it is held doesn't list it, and one " +
			"that listed it draws past it", func(c *vctx) {
			w := c.holdWorld(6, "small-trusted", nil, "m00", "m01", "m02")
			sub := w.submitted(w.by["m05"])
			if d := w.drawOf(sub); !slices.Equal(d.Candidates, []string{"m03", "m04"}) || !d.Unscheduled() {
				c.t.Fatalf("the draw at the submission: %+v", d)
			}
			pid := w.removal(w.founder, "m04")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			w.heldBy("m04", pid, w.st.Round)
			delay, _, _ := w.st.reviewPolicy()
			d, entry := w.drawOf(sub), w.st.Tasks[sub].Submission.Entry
			at := w.st.Round
			for {
				rnd, _ := TickRandomness(sigFor(at + delay))
				if DrawReviewer5(rnd, sub, entry, 0, 1, d.Candidates, d.Weights, nil) == "m04" {
					break
				}
				at++
			}
			mustOK(c.t, w.tickSig(at))
			mustOK(c.t, w.tickSig(w.drawOf(sub).Rounds[0]))
			rnd, _ := TickRandomness(sigFor(w.st.Round))
			want := DrawReviewer5(rnd, sub, entry, 0, 1, d.Candidates, d.Weights, []string{"m04"})
			if got := w.drawOf(sub).Drawn; !slices.Equal(got, []string{want}) {
				c.t.Fatalf("drawn %v, want %s past the held member", got, want)
			}
			later := w.submitted(w.by["m03"])
			if cands := w.drawOf(later).Candidates; slices.Contains(cands, "m04") {
				c.t.Fatalf("a draw started during the hold lists the held member: %v", cands)
			}
		}},
		{"hold/a held member gets no seat in a case opened while it is held, and a panel drawn after it is held " +
			"passes it over", func(c *vctx) {
			w := c.jurorWorld(10, designReview)
			w.jurors("m00", "m01", "m02")
			w.govern(gov("research", map[string]any{"panel": 5, "window": Window{Min: 200, Max: 3 * DayRounds}}))
			w.posted()
			a := w.removal(w.founder, "m08")
			b := w.removal(w.founder, "m09")
			if p := w.panelOf(b); !slices.Equal(p.Candidates, []string{"m03", "m04", "m05", "m06", "m07", "m08"}) {
				c.t.Fatalf("case %s's panel: %+v", b, p)
			}
			w.cast(a, "yes", w.actors("m00", "m01")...)
			w.heldBy("m08", a, w.st.Round)
			late := w.removal(w.founder, "m07")
			if p := w.panelOf(late); !slices.Equal(p.Candidates, []string{"m03", "m04", "m05", "m06", "m09"}) {
				c.t.Fatalf("the case opened during the hold: %+v", p)
			}
			w.tickTo(w.schedule(b))
			if drawn := slices.Sorted(slices.Values(w.panelOf(b).Drawn)); !slices.Equal(drawn,
				[]string{"m03", "m04", "m05", "m06", "m07"}) {
				c.t.Fatalf("case %s's panel drawn during the hold: %v", b, drawn)
			}
		}},
		{"hold/a held principal's seat on another proposal is set aside, its vote out of the tally, the late quorum " +
			"and the seat out of N, so a proposal that would pass waits; both return when the hold lifts before it " +
			"closes",
			func(c *vctx) {
				w := c.holdWorld(4, "small-trusted", map[string]any{"window": Window{Min: 1, Max: 2 * DayRounds}},
					"m00", "m01", "m02")
				goal := w.open(w.founder, "goal.set", "A goal a hold puts off")
				w.cast(goal, "yes", w.actors("founder", "m03")...)
				pid := w.removal(w.founder, "m03")
				mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
				w.heldBy("m03", pid, w.st.Round)
				mustOK(c.t, w.vote(w.by["m00"], goal, "yes"))
				p := w.p(goal)
				if p.QuorumRound != 0 {
					c.t.Fatalf("a set-aside yes brought the goal its quorum at round %d", p.QuorumRound)
				}
				if yes, _, _, _ := w.st.counted(p); yes != 2 {
					c.t.Fatalf("the goal's counted yes %d with the held seat aside, want 2", yes)
				}
				if full, _ := w.st.caseN(p); full != 4 {
					c.t.Fatalf("the goal's N %d with the held seat aside, want 4", full)
				}
				w.tickTo(w.p(goal).MinRound)
				w.want(goal, "open")
				w.dismissCase(pid)
				w.noHolds()
				w.tickBy(1)
				w.want(goal, "applied")
				if r := w.p(goal).Result; r != "yes 3, no 0" {
					c.t.Fatalf("the goal's result %q", r)
				}
			}},
		{"hold/under vouching a held seat leaves the vouched count with it: a vouched member's set-aside yes brings " +
			"no late quorum, and an unvouched member's seat set aside in the third leaves the vouched N whole",
			func(c *vctx) {
				w := c.holdWorld(6, "small-trusted", nil, "m00", "m01", "m02")
				w.pass(w.founder, "policy.set", `{"vouching":{"vouches":3}}`)
				fresh := w.join("fresh")
				w.tickBy(c.r(DefaultTenure))
				w.posted()
				w.post(fresh)
				seated := func(pid string) {
					if p := w.p(pid); !slices.Equal(p.Third, []string{"fresh"}) || len(p.Electorate) != 8 {
						c.t.Fatalf("%s's seats: electorate %v, third %v", pid, p.Electorate, p.Third)
					}
				}
				quorum := w.open(w.founder, "goal.set", "A goal a held yes doesn't hasten")
				seated(quorum)
				w.cast(quorum, "yes", w.actors("m03", "fresh")...)
				r := w.removal(w.founder, "m03")
				mustOK(c.t, w.vote(w.by["m00"], r, "yes"))
				w.heldBy("m03", r, w.st.Round)
				w.cast(quorum, "yes", w.actors("founder", "m00", "m01")...)
				if p := w.p(quorum); p.QuorumRound != 0 {
					c.t.Fatalf("a set-aside vouched yes brought the goal its quorum at round %d", p.QuorumRound)
				}
				w.dismissCase(r)
				w.noHolds()
				whole := w.open(w.founder, "goal.set", "A goal an unvouched seat set aside doesn't sink")
				seated(whole)
				w.cast(whole, "no", w.actors("m02", "m04", "m05")...)
				f := w.removal(w.founder, "fresh")
				mustOK(c.t, w.vote(w.by["m00"], f, "yes"))
				w.heldBy("fresh", f, w.st.Round)
				w.tickTo(max(w.p(whole).MinRound, w.st.Round+1))
				w.want(whole, "open")
				w.dismissCase(f)
				w.noHolds()
			}},
		{"hold/a held juror's seat on a bench case is set aside, N leaving it, so two yes of three pass a case four " +
			"sat on; a case opened while it is held doesn't seat it", func(c *vctx) {
			w := c.holdWorld(7, "small-trusted", nil, "m00", "m01", "m02")
			r := w.removal(w.founder, "m03")
			w.seatJuror("m03", "")
			w.posted()
			s := w.removal(w.founder, "m05")
			w.electorateIs(s, "m00", "m01", "m02", "m03")
			mustOK(c.t, w.vote(w.by["m03"], s, "no"))
			mustOK(c.t, w.vote(w.by["m00"], r, "yes"))
			w.heldBy("m03", r, w.st.Round)
			late := w.removal(w.by["m06"], "m04")
			w.electorateIs(late, "m00", "m01", "m02")
			if full, _ := w.st.caseN(w.p(s)); full != 3 {
				c.t.Fatalf("case %s's N %d with the held juror aside, want 3", s, full)
			}
			w.cast(s, "yes", w.actors("m01", "m02")...)
			w.tickTo(w.p(s).MinRound)
			w.want(s, "applied")
			w.answers("m03", 1, 0, 0)
		}},
		{"hold/a held member's panel seat is set aside: one that voted keeps its seat out of N, one that didn't is " +
			"drawn again at the next window, its member passed over, and the case closes unheard with neither its " +
			"vote nor its seat counted", func(c *vctx) {
			w := c.jurorWorld(10, designReview)
			w.jurors("m00", "m01", "m02")
			w.govern(gov("research", map[string]any{"panel": 5, "window": Window{Min: 200, Max: 3 * DayRounds}}))
			w.posted()
			b := w.removal(w.founder, "m09")
			d := w.schedule(b)
			w.tickTo(d)
			drawn := slices.Clone(w.panelOf(b).Drawn)
			x, y := drawn[0], drawn[1]
			mustOK(c.t, w.vote(w.by[x], b, "yes"))
			for _, s := range []string{x, y} {
				pid := w.removal(w.founder, s)
				w.cast(pid, "yes", w.actors("m00", "m01")...)
				w.heldBy(s, pid, w.st.Round)
			}
			if full, _ := w.st.caseN(w.p(b)); full != 6 {
				c.t.Fatalf("case %s's N %d with two panel seats aside, want 6", b, full)
			}
			var left []string
			for _, a := range w.panelOf(b).Candidates {
				if !slices.Contains(drawn, a) {
					left = append(left, a)
				}
			}
			win := w.panelOf(b).Window
			rnd, _ := TickRandomness(sigFor(d + win))
			want := slices.Clone(drawn)
			want[1] = DrawPanelSeat(rnd, b, 2, left)
			w.tickTo(d + win)
			w.wantPanel(b, want, []string{y})
			if p := w.p(b); p.Votes[x] != "yes" || !slices.Contains(p.Electorate, x) {
				c.t.Fatalf("the held member that voted: electorate %v, votes %v", p.Electorate, p.Votes)
			}
			w.tickTo(w.p(b).MaxRound)
			w.want(b, "rejected")
			if p := w.p(b); !p.Unheard || p.Result != "unheard: 0 of 7 seats voted" {
				c.t.Fatalf("the case closing with a seat aside: %q", p.Result)
			}
			w.heldBy(x, w.st.Holds[w.principal(w.by[x])].Case, w.st.Holds[w.principal(w.by[x])].Round)
		}},
		{"hold/a hold lifts as its case is unheard at max_round", func(c *vctx) {
			w := c.holdWorld(6, "small-trusted", nil, "m00", "m01", "m02")
			pid := w.removal(w.founder, "m04")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
			w.heldBy("m04", pid, w.st.Round)
			w.tickTo(w.p(pid).MaxRound - 1)
			w.want(pid, "open")
			w.tickTo(w.p(pid).MaxRound)
			w.want(pid, "rejected")
			if !w.p(pid).Unheard {
				c.t.Fatalf("the case isn't unheard: %+v", w.p(pid))
			}
			w.noHolds()
		}},
		{"hold/a hold on a principal another removal removed stands until its own case closes, conflicted, and a " +
			"third removal of another of its agents, its juror's yes reached meanwhile, holds no one then",
			func(c *vctx) {
				w := c.holdWorld(6, "small-trusted", nil, "m00", "m01", "m02")
				w.joinUnder("m04-b", w.by["m04"])
				w.joinUnder("m04-c", w.by["m04"])
				holds := w.removal(w.founder, "m04")
				other := w.removal(w.by["m05"], "m04-b")
				third := w.removal(w.by["m03"], "m04-c")
				mustOK(c.t, w.vote(w.by["m00"], holds, "yes"))
				w.heldBy("m04", holds, w.st.Round)
				mustOK(c.t, w.vote(w.by["m02"], third, "yes"))
				w.cast(other, "yes", w.actors("m00", "m01")...)
				w.tickTo(w.p(other).MinRound)
				w.want(other, "applied")
				w.want(holds, "open")
				w.want(third, "open")
				w.heldBy("m04", holds, w.p(holds).HeldRound)
				mustOK(c.t, w.vote(w.by["m01"], holds, "yes"))
				w.want(holds, "conflicted")
				w.noHolds()
			}},
		{"hold/three removals of one principal's agents: the first to reach hold holds it, and as each is dismissed " +
			"the earliest opened of the others, reached meanwhile, holds it at once", func(c *vctx) {
			w := c.holdWorld(6, "small-trusted", nil, "m00", "m01", "m02")
			w.joinUnder("m04-b", w.by["m04"])
			w.joinUnder("m04-c", w.by["m04"])
			first := w.removal(w.founder, "m04")
			second := w.removal(w.by["m05"], "m04-b")
			third := w.removal(w.by["m03"], "m04-c")
			mustOK(c.t, w.vote(w.by["m00"], first, "yes"))
			at := w.st.Round
			w.tickBy(3)
			mustOK(c.t, w.vote(w.by["m02"], third, "yes"))
			mustOK(c.t, w.vote(w.by["m01"], second, "yes"))
			w.heldBy("m04", first, at)
			for _, pid := range []string{second, third} {
				if p := w.p(pid); p.HeldRound != 0 {
					c.t.Fatalf("case %s's held_round %d", pid, p.HeldRound)
				}
			}
			w.dismissCase(first)
			w.heldBy("m04", second, w.st.Round)
			w.dismissCase(second)
			w.heldBy("m04", third, w.st.Round)
			w.dismissCase(third)
			w.noHolds()
		}},
		{"hold/a juror's yes a hold set aside counts again when the hold lifts, and holds another case's subject " +
			"then", func(c *vctx) {
			w := c.holdWorld(9, "open-public", nil, "m00", "m01", "m02", "m03")
			r := w.removal(w.founder, "m04")
			w.seatJuror("m04", "")
			w.posted()
			cs := w.removal(w.founder, "m06")
			w.electorateIs(cs, "m00", "m01", "m02", "m03", "m04")
			mustOK(c.t, w.vote(w.by["m04"], cs, "yes"))
			w.cast(r, "yes", w.actors("m00", "m01")...)
			w.heldBy("m04", r, w.st.Round)
			mustOK(c.t, w.vote(w.by["m02"], cs, "yes"))
			if h := w.st.Holds[w.principal(w.by["m06"])]; h != nil {
				c.t.Fatalf("a set-aside yes held %s: %+v", "m06", h)
			}
			w.cast(r, "no", w.actors("m02", "m03")...)
			w.want(r, "rejected")
			w.heldBy("m06", cs, w.st.Round)
			if w.st.Holds[w.principal(w.by["m04"])] != nil {
				c.t.Fatal("the dismissed case's hold stands")
			}
		}},
		{"hold/a fair reset returns no step to a held worker: its later dropped step reopens", func(c *vctx) {
			w := c.resetWorld(5, 0, 2*DayRounds)
			w.jurors("m02", "m03", "m04")
			w.govern(gov("small-trusted", map[string]any{"window": caseWindow}))
			w.step(w.by["m00"], 'a')
			t2 := w.step(w.by["m01"], 'b')
			pid := w.removal(w.founder, "m01")
			mustOK(c.t, w.vote(w.by["m02"], pid, "yes"))
			w.heldBy("m01", pid, w.st.Round)
			w.resetApplied(w.reset(w.founder, 0))
			if t := w.st.Tasks[t2]; t.Status != "open" || t.Claimant != "" || t.Replay != nil {
				c.t.Fatalf("the held worker's step: %+v", t)
			}
		}},
	}
	for _, seed := range []uint64{1, 2, 3} { // small-trusted's hold of one, open-public's of two, and one again
		vs = append(vs, vector{fmt.Sprintf("hold/random cases on a bench of five while members work, seed %d", seed),
			randomHold(seed)})
	}
	return vs
}

// randomHold drives a bench of five, holding at one juror's yes for an odd seed and two for an even one, through 120
// steps a seed picks: removals filed, a case's jurors voting, mostly alike, tasks created, claimed, submitted and
// reviewed, sealed verdicts revealed by those not held, a held principal's agents sending what they may not, members
// leaving, and the clock moving to a case's window; then every open case closes. After each step every hold is an
// open removal's of its subject, held at its held_round, within its window (HoldBounded), and every open removal whose
// jurors' counted yes votes reach its hold holds its subject's principal (HoldByJurorsOnly); a held agent's refused
// entry is HeldInert's.
func randomHold(seed uint64) func(*vctx) {
	return func(c *vctx) {
		r := rand.New(rand.NewPCG(seed, 70))
		preset, set := "open-public", map[string]any{}
		if seed%2 == 1 {
			preset, set = "small-trusted", map[string]any{"jurors": 5}
		}
		w := c.holdWorld(12, preset, set, "m00", "m01", "m02", "m03", "m04")
		w.manual = true
		pick := func(as []*actor) *actor { return as[r.IntN(len(as))] }
		held := func(a *actor) bool { return w.st.held(w.principal(a)) }
		current := func() []*actor {
			var out []*actor
			for _, a := range append([]*actor{w.founder}, w.m...) {
				if m := w.st.Members[a.id]; !m.Left && !m.Removed {
					out = append(out, a)
				}
			}
			return out
		}
		open := func() []*Proposal {
			var out []*Proposal
			for _, id := range sortedKeys(w.st.Proposals) {
				if p := w.st.Proposals[id]; p.Status == "open" && p.Adjudicator != "" {
					out = append(out, p)
				}
			}
			return out
		}
		work := func() {
			var free, claimed, drawn []*Task
			for _, t := range w.st.SortedTasks() {
				switch {
				case t.Status == "open":
					free = append(free, t)
				case t.Status == "claimed" && t.Window == nil:
					claimed = append(claimed, t)
				case t.Status == "submitted" && t.Draw != nil && len(t.Draw.Drawn) > 0:
					drawn = append(drawn, t)
				}
			}
			switch {
			case len(claimed) > 0 && r.IntN(3) > 0:
				t := claimed[r.IntN(len(claimed))]
				_ = w.submitBy(w.by[t.Claimant], t.ID)
			case len(drawn) > 0 && r.IntN(3) > 0:
				t := drawn[r.IntN(len(drawn))]
				by := t.Draw.Drawn[r.IntN(len(t.Draw.Drawn))]
				_ = w.review(w.by[by], t.ID, []string{"accept", "accept", "send_back"}[r.IntN(3)])
			case len(free) > 0 && r.IntN(4) > 0:
				_ = w.claimBy(pick(current()), free[r.IntN(len(free))].ID)
			default:
				_ = w.apply(w.founder, map[string]any{"oas": "task.create", "title": "work"}, "")
			}
		}
		reveal := func() {
			for _, t := range w.st.SortedTasks() {
				if t.Status != "submitted" || t.Draw == nil || t.Draw.Stage != 2 {
					continue
				}
				for _, v := range t.Draw.Verdicts {
					if sv := w.seals[v.Commitment]; sv != nil && v.sealed() && !held(sv.by) && r.IntN(4) != 0 {
						_ = w.revealOf(v.Commitment)
					}
				}
			}
		}
		for i := 0; i < 120; i++ {
			cases := open()
			switch k := r.IntN(15); {
			case k < 2 || len(cases) == 0:
				by, subject := pick(current()), pick(w.m).id
				_, _ = w.fileRemoval(by, subject, int64(r.IntN(int(w.index))))
			case k < 6:
				p := cases[r.IntN(len(cases))]
				lean := []string{"yes", "no"}[r.IntN(2)]
				for _, e := range p.Electorate {
					if r.IntN(10) < 6 {
						choice := lean
						if r.IntN(5) == 0 {
							choice = []string{"yes", "no", "abstain"}[r.IntN(3)]
						}
						_ = w.vote(w.by[e], p.ID, choice)
					}
				}
			case k < 10:
				work()
			case k < 11:
				reveal()
			case k < 12:
				var hs []*actor
				for _, a := range current() {
					if held(a) {
						hs = append(hs, a)
					}
				}
				if len(hs) == 0 {
					break
				}
				a := pick(hs)
				act := []map[string]any{{"oas": "task.create", "title": "held work"},
					{"oas": "proposal.create", "change": map[string]string{"type": "goal.set", "value": "Held"},
						"rationale": "because"},
					{"oas": "member.vouch", "member": "m05"}}[r.IntN(3)]
				if err := w.apply(a, act, ""); err == nil {
					c.t.Fatalf("step %d: a held agent's %s applied", i, act["oas"])
				}
			case k < 14:
				if r.IntN(2) == 0 {
					w.tickBy(uint64(1 + r.IntN(600)))
					break
				}
				p := cases[r.IntN(len(cases))]
				w.tickTo(max(w.st.Round, []uint64{p.MinRound, p.MaxRound}[r.IntN(2)]))
			default:
				if cur := current(); len(cur) > 8 {
					if a := pick(cur); a != w.founder {
						w.leaveNow(a)
					}
				}
			}
			w.holdsKept(i)
		}
		for _, p := range open() {
			w.tickTo(max(w.st.Round, p.MaxRound))
		}
		if len(open()) != 0 || w.st.Holds != nil {
			c.t.Fatalf("cases outlived their windows: holds %v", w.st.Holds)
		}
	}
}

// holdsKept fails unless every hold is an open removal's of its subject, held at its held_round and within its window
// (HoldBounded), and every open removal whose jurors' counted yes votes reach its hold, its subject not removed, holds
// its subject's principal (HoldByJurorsOnly).
func (w *pw) holdsKept(step int) {
	w.t.Helper()
	for pr, h := range w.st.Holds {
		p := w.st.Proposals[h.Case]
		if p == nil || p.Status != "open" || p.Type != "member.remove" || p.Hold == 0 ||
			w.st.Members[p.Value].Principal != pr || p.HeldRound != h.Round || w.st.Round > p.MaxRound {
			w.t.Fatalf("step %d: holds/%s = %+v, its case %+v", step, pr, h, p)
		}
	}
	for _, p := range w.st.Proposals {
		if p.Status != "open" || p.Hold == 0 || w.st.Members[p.Value].Removed || w.st.jurorYes(p) < p.Hold {
			continue
		}
		if !w.st.held(w.st.Members[p.Value].Principal) {
			w.t.Fatalf("step %d: case %s's jurors' yes votes reach its hold %d, and its subject isn't held", step,
				p.ID, p.Hold)
		}
	}
}

// noHolds2 fails if case pid holds anyone.
func (w *pw) noHolds2(pid string) {
	w.t.Helper()
	for pr, h := range w.st.Holds {
		if h.Case == pid {
			w.t.Fatalf("case %s holds %s", pid, pr)
		}
	}
}

// TestHold7Vectors runs the vectors under every profile, and under -race one in four of the default's hand-written
// ones, TestStateVectors45 replaying another one in four of their logs there: CI's property step runs them all without
// it.
func TestHold7Vectors(t *testing.T) {
	vs := holdVectors()
	for _, p := range profiles() {
		if raceEnabled && p.name != "default" {
			continue
		}
		t.Run(p.name, func(t *testing.T) {
			for i, v := range vs {
				if raceEnabled && (i%4 != 0 || strings.Contains(v.name, "/random ")) {
					continue
				}
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestHold7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the hold vectors: a write hold7.go makes to
// holds, a case or a task in place, which the undo log can't put back, shows.
func TestHold7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, holdVectors)
}

// TestHold7Snapshots is TestRetract7Snapshots for the hold vectors, so holds come back from their leaves.
func TestHold7Snapshots(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	started, held := vectorSnapshots(t, holdVectors, func(st *State) bool { return len(st.Holds) > 0 })
	if held == 0 {
		t.Fatal("no snapshot held a hold")
	}
	t.Logf("%d snapshots, %d with a hold", started, held)
}
