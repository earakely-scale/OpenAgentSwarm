package state

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// Rules 7's jurors and how a case is seated and decided (jurors7.go): the vectors here drive juror.seat and
// juror.unseat to each boundary, what a juror's principal can't send and the draws that pass it over, the bench as
// jurors leave or are removed, a case's seats under each adjudicator, a short bench, the bench's ties and recusal, a
// case with one seat or two, N at max_round with absent jurors, the late-quorum extension, unheard and dismissed cases,
// member.remove as a case, a fair reset's step whose worker sits as a juror, and random cases on a bench of five.
// vectors45_test.go writes their logs to conformance/state7/jurors/.

func jurorKey(name string) persontest.Signer { return personKey("j7 " + name) }

// jurorWorld is a rules-7 swarm of the founder and n members who all vote, every principal bound, with each genesis
// edit applied.
func (c *vctx) jurorWorld(n int, mutate ...func(*Genesis)) *pw {
	c.t.Helper()
	w := c.peopleWorld("all", n, mutate...)
	w.bindAll(jurorKey, w.m...)
	return w
}

// seatValue is a juror.seat's value: member, replacing replaces unless it is "".
func seatValue(member, replaces string) string {
	v := map[string]string{"member": member}
	if replaces != "" {
		v["replaces"] = replaces
	}
	return jsonOf(v)
}

// passSigned passes a constitutional change of typ and value, opened by the founder, with every seat's signed yes.
func (w *pw) passSigned(typ, value string) string {
	w.t.Helper()
	pid := w.openSigned(w.founder, typ, value)
	w.castSigned(pid, "yes", w.voters(pid)...)
	w.tickTo(w.p(pid).MinRound)
	w.want(pid, "applied")
	return pid
}

// seatJuror passes a juror.seat of member, replacing replaces unless it is "".
func (w *pw) seatJuror(member, replaces string) string {
	w.t.Helper()
	return w.passSigned("juror.seat", seatValue(member, replaces))
}

// unseatJuror passes a juror.unseat of member.
func (w *pw) unseatJuror(member string) string {
	w.t.Helper()
	return w.passSigned("juror.unseat", jsonOf(map[string]string{"member": member}))
}

// jurors seats each member, one juror.seat after another.
func (w *pw) jurors(ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		w.seatJuror(id, "")
	}
}

// fileRemoval is a's member.remove of subject citing ev, entry 0 when it names none, and the case it opens.
func (w *pw) fileRemoval(a *actor, subject string, ev ...int64) (string, error) {
	if len(ev) == 0 {
		ev = []int64{0}
	}
	return w.propose(a, "member.remove", subject, map[string]any{"evidence": ev})
}

// removal is fileRemoval, which must open.
func (w *pw) removal(a *actor, subject string) string {
	w.t.Helper()
	pid, err := w.fileRemoval(a, subject)
	mustOK(w.t, err)
	return pid
}

// refiled is removal citing the entry logged last: a refiling within refile.rounds of a dismissal cites one logged
// after it.
func (w *pw) refiled(a *actor, subject string) string {
	w.t.Helper()
	pid, err := w.fileRemoval(a, subject, w.index-1)
	mustOK(w.t, err)
	return pid
}

// answers fails unless agent's juror record is answered, missed and streak.
func (w *pw) answers(agent string, answered, missed, streak int) {
	w.t.Helper()
	j := w.st.Jurors[agent]
	if j == nil || j.Answered != answered || j.Missed != missed || j.Streak != streak {
		w.t.Fatalf("juror %s: %+v, want answered %d, missed %d, streak %d", agent, j, answered, missed, streak)
	}
}

// principals are the principals of the actors named, sorted.
func (w *pw) principals(ids ...string) []string {
	var out []string
	for _, id := range ids {
		out = append(out, w.principal(w.by[id]))
	}
	slices.Sort(out)
	return out
}

// wantCase fails unless case pid has adjudicator adj, rule rule, short_bench short and recused the principals of
// recused.
func (w *pw) wantCase(pid, adj, rule string, short bool, recused ...string) {
	w.t.Helper()
	p := w.p(pid)
	if p.Adjudicator != adj || p.Rule != rule || p.ShortBench != short ||
		!slices.Equal(p.Recused, w.principals(recused...)) {
		w.t.Fatalf("case %s: adjudicator %q, rule %q, short_bench %v, recused %v; want %q, %q, %v, %v", pid,
			p.Adjudicator, p.Rule, p.ShortBench, p.Recused, adj, rule, short, w.principals(recused...))
	}
}

// leaveNow has a leave the swarm.
func (w *pw) leaveNow(a *actor) {
	w.t.Helper()
	mustOK(w.t, w.apply(a, map[string]any{"oas": "member.leave"}, ""))
}

// vouchJurorWorld is jurorWorld(6) with vouching on, two vouches each: the founder vouches for m00, m02, m03 and m04
// while it is the only principal established, then m00 and m04 for m05, then m05 and m03 for m01, so m00 and m04
// vouched for m05 and they and m01 are m05's ties.
func (c *vctx) vouchJurorWorld() *pw {
	c.t.Helper()
	w := c.jurorWorld(6, func(g *Genesis) { g.Policy.Vouching = c.vouching() })
	vouch := func(member string, by ...string) {
		for _, b := range by {
			mustOK(c.t, w.vouch(w.by[b], w.by[member]))
		}
	}
	for _, id := range []string{"m00", "m02", "m03", "m04"} {
		mustOK(c.t, w.vouch(w.founder, w.by[id]))
	}
	w.establish()
	vouch("m05", "m00", "m04")
	w.establish()
	vouch("m01", "m05", "m03")
	w.vouched(true, w.m...)
	return w
}

var caseWindow = Window{Min: 200, Max: 2 * DayRounds} // a case's window that outlasts a juror.seat's day

func jurorsVectors() []vector {
	vs := []vector{
		{"jurors/a juror.seat is a constitutional change its people sign: it seats the member with its principal, " +
			"the round and the proposal, and a juror.unseat takes it off the bench", func(c *vctx) {
			w := c.jurorWorld(3)
			w.wantRefused(w.proposeErr(w.founder, "juror.seat", seatValue("m00", "")), "person_sig")
			pid := w.seatJuror("m00", "")
			want := Juror{Principal: w.principal(w.by["m00"]), Round: w.st.Round, Proposal: pid}
			if j := w.st.Jurors["m00"]; j == nil || *j != want {
				c.t.Fatalf("the juror: %+v, want %+v", j, want)
			}
			w.unseatJuror("m00")
			if w.st.Jurors != nil {
				c.t.Fatalf("the bench after the unseat: %v", w.st.Jurors)
			}
		}},
		{"jurors/a juror.seat names a current member whose principal holds no other juror seat, and replaces only " +
			"another juror; a juror.unseat names a juror", func(c *vctx) {
			w := c.jurorWorld(4)
			w.seatJuror("m00", "")
			w.joinUnder("m00-b", w.by["m00"])
			w.leaveNow(w.by["m03"])
			for _, r := range []struct{ value, want string }{
				{seatValue("ghost", ""), `no current member "ghost"`},
				{seatValue("m03", ""), `no current member "m03"`},
				{seatValue("m00", ""), "one juror per principal"},
				{seatValue("m00-b", ""), "one juror per principal"},
				{seatValue("m01", "m02"), `"m02" isn't a juror`},
				{seatValue("m00", "m00"), "a juror doesn't replace itself"},
				{`{"member":"m01","x":1}`, `a juror.seat value is {"member", "replaces"}`},
				{`"m01"`, `a juror.seat value is {"member", "replaces"}`},
			} {
				w.wantRefused(w.proposeSigned(w.founder, "juror.seat", r.value), r.want)
			}
			w.wantRefused(w.proposeSigned(w.founder, "juror.unseat", `{"member":"m01"}`), `"m01" isn't a juror`)
			w.wantRefused(w.proposeSigned(w.founder, "juror.unseat", `{"member":"m00","replaces":""}`),
				`a juror.unseat value is {"member"}`)
		}},
		{"jurors/a juror.seat that replaces unseats the juror as it seats the member, its principal's own seat " +
			"free for another of its agents, and the juror replaced leaves the cases it sat on", func(c *vctx) {
			w := c.jurorWorld(6)
			w.govern(gov("small-trusted", map[string]any{"window": caseWindow}))
			w.jurors("m00", "m01", "m02")
			w.joinUnder("m00-b", w.by["m00"])
			pid := w.removal(w.founder, "m05")
			w.electorateIs(pid, "m00", "m01", "m02")
			w.seatJuror("m00-b", "m00")
			if w.st.Jurors["m00"] != nil || w.st.Jurors["m00-b"] == nil || len(w.st.Jurors) != 3 {
				c.t.Fatalf("the bench after the replacement: %v", w.st.Jurors)
			}
			w.want(pid, "open")
			w.electorateIs(pid, "m01", "m02") // a case keeps the seats it opened with, less those struck
		}},
		{"jurors/a member holding a bid, a claim or a submission waiting for review isn't seated, and a seat whose " +
			"member claimed while it was open conflicts", func(c *vctx) {
			w := c.jurorWorld(3)
			m0, seat := w.by["m00"], seatValue("m00", "")
			t1 := w.newTask()
			mustOK(c.t, w.claimBy(m0, t1))
			inFlight := "holds a claim or a submission waiting for review (" + t1 + ")"
			w.wantRefused(w.proposeSigned(w.founder, "juror.seat", seat), inFlight) // a bid in the claim window
			w.settle(t1)
			w.wantRefused(w.proposeSigned(w.founder, "juror.seat", seat), inFlight) // the claim
			mustOK(c.t, w.submitBy(m0, t1))
			w.wantRefused(w.proposeSigned(w.founder, "juror.seat", seat), inFlight) // the submission
			w.acceptNow(t1)
			pid := w.openSigned(w.founder, "juror.seat", seat)
			w.castSigned(pid, "yes", w.voters(pid)...)
			w.tickTo(w.p(pid).MinRound - 1)
			t2 := w.newTask()
			mustOK(c.t, w.claimBy(m0, t2))
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "conflicted")
			if r := w.p(pid).Result; !strings.Contains(r, "("+t2+")") {
				c.t.Fatalf("the conflicted seat's result: %s", r)
			}
			if w.st.Jurors != nil {
				c.t.Fatalf("a conflicted seat seated %v", w.st.Jurors)
			}
		}},
		{"jurors/a member that bid in a claim window another member holds isn't seated", func(c *vctx) {
			w := c.jurorWorld(3)
			tid := w.newTask()
			mustOK(c.t, w.claimBy(w.by["m01"], tid))
			mustOK(c.t, w.claimBy(w.by["m00"], tid))
			if t := w.st.Tasks[tid]; t.Claimant != "m01" || t.Window == nil || len(t.Window.Bids) != 2 {
				c.t.Fatalf("the window: %+v", t)
			}
			w.wantRefused(w.proposeSigned(w.founder, "juror.seat", seatValue("m00", "")),
				"holds a claim or a submission waiting for review ("+tid+")")
		}},
		{"jurors/a runner-up isn't seated", func(c *vctx) {
			w := c.jurorWorld(3)
			tid := w.drawnTask("m00", "m01")
			t := w.st.Tasks[tid]
			if len(t.RunnersUp) == 0 {
				c.t.Fatalf("the contested task has no runner-up: %+v", t)
			}
			up := t.RunnersUp[0].Member
			w.wantRefused(w.proposeSigned(w.founder, "juror.seat", seatValue(up, "")),
				"holds a claim or a submission waiting for review ("+tid+")")
		}},
		{"jurors/a juror's principal sends no task.claim, task.submit, task.review, task.reveal, task.audit, " +
			"task.challenge, task.confirm or member.vouch from any of its agents, and posts and votes on proposals " +
			"that aren't cases", func(c *vctx) {
			w := c.jurorWorld(3)
			m0 := w.by["m00"]
			tid := w.newTask()
			w.seatJuror("m00", "")
			twin := w.joinUnder("m00-b", m0)
			acts := []map[string]any{
				{"oas": "task.claim", "task": tid},
				{"oas": "task.submit", "task": tid, "claim": "x", "summary": "s"},
				{"oas": "task.review", "task": tid, "decision": "accept"},
				{"oas": "task.reveal", "task": tid},
				{"oas": "task.audit", "task": tid, "result": "pass"},
				{"oas": "task.challenge", "task": tid, "evidence": []int64{1}},
				{"oas": "task.confirm", "challenge": "c-0000000000", "evidence": []int64{1}},
				{"oas": "member.vouch", "member": "m01"},
			}
			for _, a := range []*actor{m0, twin} {
				for _, act := range acts {
					w.wantRefused(w.apply(a, act, ""), "holds a juror seat, so its agents send no "+act["oas"].(string))
				}
			}
			w.post(m0, twin)
			goal := w.open(w.founder, "goal.set", "A goal a juror votes on")
			mustOK(c.t, w.vote(m0, goal, "yes"))
		}},
		{"jurors/a review is drawn past a juror's agents", func(c *vctx) {
			w := c.jurorWorld(3)
			w.jurors("m00", "m01")
			tid := w.newTask()
			mustOK(c.t, w.claimBy(w.by["m02"], tid))
			w.settle(tid)
			mustOK(c.t, w.submitBy(w.by["m02"], tid))
			if r := w.reviewer(tid); r != w.founder {
				c.t.Fatalf("the reviewer drawn is %s, not the one member that isn't a juror or the worker", r.id)
			}
		}},
		{"jurors/a draw passes over a candidate seated as a juror after the submission listed it, and one seated " +
			"after it sealed its drawn verdict doesn't reveal it", func(c *vctx) {
			w := c.jurorWorld(4)
			w.manual = true
			w.seatJuror("m01", "")
			delay, _, _ := w.st.reviewPolicy()
			drawnAt := func(tid string, from uint64, who string) uint64 { // a round whose tick fixes a draw that picks who
				d, entry := w.drawOf(tid), w.st.Tasks[tid].Submission.Entry
				for at := from; ; at++ {
					rnd, _ := TickRandomness(sigFor(at + delay))
					if DrawReviewer5(rnd, tid, entry, 0, 1, d.Candidates, d.Weights, nil) == who {
						return at
					}
				}
			}
			seat := func() (string, uint64) {
				pid := w.openSigned(w.founder, "juror.seat", seatValue("m00", ""))
				w.castSigned(pid, "yes", w.voters(pid)...)
				min := w.p(pid).MinRound
				w.tickTo(min - 400)
				w.post(w.by["m00"], w.by["m03"]) // the candidates, not dormant
				return pid, min
			}
			pid, min := seat()
			sealed := w.submitted(w.by["m02"])
			if d := w.drawOf(sealed); !slices.Equal(d.Candidates, []string{"m00", "m03"}) || !d.Unscheduled() {
				c.t.Fatalf("the draw at the submission: %+v", d)
			}
			mustOK(c.t, w.tickSig(drawnAt(sealed, w.st.Round, "m00")))
			mustOK(c.t, w.tickSig(w.drawOf(sealed).Rounds[0]))
			if d := w.drawOf(sealed); w.st.Round >= min || !slices.Equal(d.Drawn, []string{"m00"}) {
				c.t.Fatalf("at round %d, before the seat's %d, drawn %v", w.st.Round, min, d.Drawn)
			}
			mustOK(c.t, w.review(w.by["m00"], sealed, "accept"))
			mustOK(c.t, w.tickSig(min))
			w.want(pid, "applied")
			mustOK(c.t, w.tickSig(w.drawOf(sealed).Rounds[0])) // no panel of two is left to audit it: on to the reveal
			if d := w.drawOf(sealed); d.Stage != 2 {
				c.t.Fatalf("the draw isn't at its reveal: %+v", d)
			}
			w.wantRefused(w.revealOf(w.sealOf(sealed, "m00")), "holds a juror seat, so its agents send no task.reveal")
			w.unseatJuror("m00")
			pid, min = seat()
			listed := w.submitted(w.by["m02"])
			mustOK(c.t, w.tickSig(drawnAt(listed, min, "m00"))) // the tick that seats m00 fixes the draw's round
			w.want(pid, "applied")
			mustOK(c.t, w.tickSig(w.drawOf(listed).Rounds[0]))
			if d := w.drawOf(listed); !slices.Equal(d.Candidates, []string{"m00", "m03"}) ||
				!slices.Equal(d.Drawn, []string{"m03"}) {
				c.t.Fatalf("drawn %v of %v, not the candidate that isn't a juror", d.Drawn, d.Candidates)
			}
		}},
		{"jurors/a juror that leaves, or whose principal is removed, is unseated and struck from every open jurors " +
			"case, its vote with it", func(c *vctx) {
			w := c.jurorWorld(7)
			w.govern(gov("small-trusted", map[string]any{"window": caseWindow}))
			w.jurors("m00", "m01", "m02", "m03")
			first := w.removal(w.founder, "m06")
			mustOK(c.t, w.vote(w.by["m00"], first, "yes"))
			w.leaveNow(w.by["m00"])
			if w.st.Jurors["m00"] != nil {
				c.t.Fatal("a juror that left keeps its seat")
			}
			if p := w.p(first); p.Votes["m00"] != "" {
				c.t.Fatalf("a juror that left keeps its vote: %v", p.Votes)
			}
			w.electorateIs(first, "m01", "m02", "m03")
			second := w.removal(w.by["m04"], "m01")
			w.electorateIs(second, "m02", "m03")
			w.cast(second, "yes", w.by["m02"], w.by["m03"])
			w.tickTo(w.p(second).MinRound)
			w.want(second, "applied")
			if w.st.Jurors["m01"] != nil || len(w.st.Jurors) != 2 {
				c.t.Fatalf("the bench after a juror's removal: %v", w.st.Jurors)
			}
			w.electorateIs(first, "m02", "m03")
			short := w.removal(w.by["m04"], "m05") // two jurors left: a short bench
			w.wantCase(short, adjElectorate, ruleMargin, true)
		}},
		{"jurors/a short bench: under the jurors adjudicator with fewer than three jurors a case sits on the " +
			"electorate less its parties and the jurors' principals, by two-thirds, and says so", func(c *vctx) {
			w := c.jurorWorld(6)
			w.govern(gov("small-trusted", nil))
			none := w.removal(w.founder, "m05")
			w.wantCase(none, adjElectorate, ruleMargin, true)
			w.electorateIs(none, "m00", "m01", "m02", "m03", "m04")
			w.jurors("m00", "m01")
			two := w.removal(w.by["m02"], "m04")
			w.wantCase(two, adjElectorate, ruleMargin, true)
			w.electorateIs(two, "founder", "m03", "m05")
			w.electorateIs(none, "m00", "m01", "m02", "m03", "m04") // a case keeps its seats as jurors sit
		}},
		{"jurors/the electorate: under the base a case sits on every voter but its parties and the jurors' " +
			"principals, by two-thirds, and under panel+jurors on the bench with a panel drawn from those voters",
			func(c *vctx) {
				w := c.jurorWorld(6)
				w.jurors("m00", "m01", "m02")
				base := w.removal(w.founder, "m04")
				w.wantCase(base, adjElectorate, ruleMargin, false)
				w.electorateIs(base, "m03", "m05")
				w.govern(gov("research", map[string]any{"rule": ruleMajority}))
				w.post(w.founder, w.by["m04"]) // a panel is drawn from members who answer, not the dormant
				panel := w.removal(w.by["m03"], "m05")
				w.wantCase(panel, adjPanelJurors, ruleMajority, false)
				w.electorateIs(panel, "m00", "m01", "m02")
				if c := w.p(panel).Panel; c == nil || c.Seats != 2 || !slices.Equal(c.Candidates, []string{"founder",
					"m04"}) {
					w.t.Fatalf("the panel: %+v", c)
				}
			}},
		{"jurors/the bench: with three or more jurors seated a case sits on every juror but the parties', by the " +
			"governance's rule, with no dormant seat, and keeps its seats as the bench grows", func(c *vctx) {
			w := c.jurorWorld(7)
			w.govern(gov("small-trusted", map[string]any{"window": caseWindow}))
			w.jurors("m00", "m01", "m02", "m03")
			if a, d := w.st.RemovalSeats("m06"); fmt.Sprint(a) != "[m00 m01 m02 m03]" || d != nil {
				c.t.Fatalf("RemovalSeats of m06: %v, dormant %v", a, d)
			}
			pid := w.removal(w.founder, "m06")
			w.wantCase(pid, adjJurors, ruleMajority, false)
			w.electorateIs(pid, "m00", "m01", "m02", "m03")
			if p := w.p(pid); p.Dormant != nil || !slices.Equal(p.Parties, w.principals("founder", "m06")) {
				c.t.Fatalf("the bench case: dormant %v, parties %v", p.Dormant, p.Parties)
			}
			ofJuror := w.removal(w.by["m04"], "m00")
			w.electorateIs(ofJuror, "m01", "m02", "m03")
			w.seatJuror("m05", "")
			w.electorateIs(pid, "m00", "m01", "m02", "m03")
		}},
		{"jurors/a bench case one juror or none could sit on doesn't open; one two sit on opens with N three, and " +
			"passes only both saying yes", func(c *vctx) {
			w := c.jurorWorld(6)
			w.govern(gov("small-trusted", map[string]any{"refile": map[string]any{}})) // m00's removal filed thrice
			w.jurors("m00", "m01", "m02")
			w.wantRefused(w.proposeErr(w.by["m01"], "member.remove", "m00"), "would sit on 1 of the bench's 3 jurors")
			split := w.removal(w.founder, "m00") // a member's filing leaves out only the member
			w.electorateIs(split, "m01", "m02")
			mustOK(c.t, w.vote(w.by["m01"], split, "yes"))
			mustOK(c.t, w.vote(w.by["m02"], split, "no"))
			w.tickTo(w.p(split).MinRound)
			w.want(split, "rejected")
			if p := w.p(split); p.Result != "yes 1, no 1" || p.Unheard {
				c.t.Fatalf("the split case is dismissed: %+v", p)
			}
			one := w.removal(w.by["m03"], "m00")
			mustOK(c.t, w.vote(w.by["m01"], one, "yes"))
			w.tickTo(w.p(one).MaxRound - 1)
			w.want(one, "open")
			w.tickTo(w.p(one).MaxRound)
			w.want(one, "rejected") // one yes of N three
			both := w.removal(w.by["m04"], "m00")
			w.cast(both, "yes", w.by["m01"], w.by["m02"])
			w.tickTo(w.p(both).MinRound)
			w.want(both, "applied")
			if w.st.Jurors["m00"] != nil {
				c.t.Fatal("a removed juror keeps its seat")
			}
		}},
		{"jurors/a juror that vouched for the subject never sits on its case, and with recusal on its ties don't " +
			"either; each is recorded in recused", func(c *vctx) {
			w := c.vouchJurorWorld()
			w.jurors("m00", "m01", "m02", "m03")
			w.govern(gov("small-trusted", nil))
			off := w.removal(w.by["m04"], "m05")
			w.wantCase(off, adjJurors, ruleMajority, false, "m00")
			w.electorateIs(off, "m01", "m02", "m03")
			w.cast(off, "no", w.by["m01"], w.by["m02"], w.by["m03"])
			w.tickTo(w.p(off).MinRound)
			w.want(off, "rejected")
			w.govern(gov("open-public", nil))
			on := w.refiled(w.by["m04"], "m05")
			w.wantCase(on, adjJurors, ruleMajority, false, "m00", "m01")
			w.electorateIs(on, "m02", "m03")
		}},
		{"jurors/with recusal on, an electorate case leaves out the subject's ties too, and recorded in recused",
			func(c *vctx) {
				w := c.vouchJurorWorld()
				w.seatJuror("m03", "")
				w.govern(gov("base", map[string]any{"recusal": true}))
				pid := w.removal(w.by["m04"], "m05")
				w.wantCase(pid, adjElectorate, ruleMargin, false, "m00", "m01")
				w.electorateIs(pid, "founder", "m02")
			}},
		{"jurors/N at max_round leaves out an absent juror that didn't vote, never below three: two cases in a row " +
			"closed without its vote make a juror absent, and a vote clears it", func(c *vctx) {
			w := c.jurorWorld(10)
			w.govern(gov("small-trusted", map[string]any{"jurors": 5}))
			w.jurors("m00", "m01", "m02", "m03", "m04")
			m := func(ids ...string) []*actor {
				var out []*actor
				for _, id := range ids {
					out = append(out, w.by[id])
				}
				return out
			}
			first := w.removal(w.founder, "m05")
			w.cast(first, "yes", m("m00", "m01", "m02")...)
			w.tickTo(w.p(first).MinRound)
			w.want(first, "applied") // three yes of five pass at once, two jurors away
			w.answers("m00", 1, 0, 0)
			w.answers("m03", 0, 1, 1)
			second := w.removal(w.founder, "m06")
			w.cast(second, "no", m("m00", "m01", "m02")...)
			w.tickTo(w.p(second).MinRound)
			w.want(second, "rejected")
			w.answers("m03", 0, 2, 2)
			w.answers("m04", 0, 2, 2)
			third := w.removal(w.by["m07"], "m08")
			w.cast(third, "yes", m("m00", "m01")...)
			mustOK(c.t, w.vote(w.by["m02"], third, "no"))
			w.tickTo(w.p(third).MaxRound - 1)
			w.want(third, "open") // before max_round N is all five: two yes don't reach Q(5)
			w.tickTo(w.p(third).MaxRound)
			w.want(third, "applied") // at it the two absent jurors leave N: two yes against one no of three
			fourth := w.removal(w.by["m07"], "m09")
			mustOK(c.t, w.vote(w.by["m00"], fourth, "yes"))
			mustOK(c.t, w.vote(w.by["m03"], fourth, "abstain"))
			w.answers("m03", 0, 3, 0) // a vote clears the streak; the case counts when it closes
			w.tickTo(w.p(fourth).MaxRound)
			w.want(fourth, "rejected")
			if p := w.p(fourth); !p.Unheard || p.Result != "unheard: 2 of 5 seats voted" {
				c.t.Fatalf("the unanswered case: %+v", p)
			}
			w.answers("m01", 3, 1, 1)
			w.answers("m03", 1, 3, 0)
			w.answers("m04", 0, 4, 4)
		}},
		{"jurors/a jurors case's late quorum extends its window, its N leaving out the absent, and a case whose " +
			"losing side reaches that N's quorum is dismissed, not unheard", func(c *vctx) {
			w := c.jurorWorld(8)
			w.govern(gov("small-trusted", map[string]any{"jurors": 5}))
			w.jurors("m00", "m01", "m02", "m03", "m04")
			for _, s := range []string{"m05", "m06"} { // two cases m03 and m04 don't answer
				pid := w.removal(w.founder, s)
				w.cast(pid, "no", w.by["m00"], w.by["m01"], w.by["m02"])
				w.tickTo(w.p(pid).MinRound)
			}
			pid := w.removal(w.founder, "m07")
			w.tickTo(w.p(pid).MaxRound - 10)
			w.cast(pid, "yes", w.by["m00"], w.by["m01"])
			mustOK(c.t, w.vote(w.by["m02"], pid, "no"))
			p := w.p(pid)
			if p.QuorumRound != w.st.Round || p.MaxRound != w.st.Round+w.st.extensionRounds() {
				c.t.Fatalf("the late quorum: quorum round %d, max round %d, at round %d", p.QuorumRound, p.MaxRound,
					w.st.Round)
			}
			w.tickTo(p.MaxRound - 1)
			w.want(pid, "open")
			w.tickTo(p.MaxRound)
			w.want(pid, "applied")
			last := w.refiled(w.founder, "m05") // m03 and m04 still away
			mustOK(c.t, w.vote(w.by["m00"], last, "yes"))
			w.cast(last, "no", w.by["m01"], w.by["m02"])
			w.tickTo(w.p(last).MaxRound - 1)
			w.want(last, "open") // three more yes of five could still pass it
			w.tickTo(w.p(last).MaxRound)
			w.want(last, "rejected")
			if p := w.p(last); p.Unheard || p.Result != "yes 1, no 2" {
				c.t.Fatalf("two no of N three is a quorum, so the case is dismissed: %+v", p)
			}
		}},
		{"jurors/only a removal reads evidence: another proposal under rules 7 ignores an evidence key, however " +
			"malformed", func(c *vctx) {
			w := c.jurorWorld(3)
			for _, ev := range []map[string]any{{"evidence": "x"}, {"Evidence": []int64{0}}, {"evidence": []int64{}}} {
				_, err := w.propose(w.founder, "goal.set", "A goal with "+jsonOf(ev), ev)
				mustOK(c.t, err)
			}
		}},
		{"jurors/a retraction's case and a reset's are about the worker of the step: a juror that vouched for it " +
			"doesn't sit on them", func(c *vctx) {
			w := c.vouchJurorWorld()
			w.jurors("m00", "m01", "m02", "m03")
			w.govern(gov("small-trusted", nil))
			mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			tid := w.done(w.by["m05"])
			var by *actor // the member that is neither a party nor a juror
			for _, a := range w.outsiders(tid) {
				if by == nil && w.st.Jurors[a.id] == nil {
					by = a
				}
			}
			retraction := w.heard(w.challenged(by, tid))
			w.wantCase(retraction, adjJurors, ruleMajority, false, "m00")
			w.electorateIs(retraction, "m01", "m02", "m03")
			w.step(w.by["m05"], 'a')
			reset := w.reset(w.founder, 0)
			w.wantCase(reset, adjJurors, ruleMajority, false, "m00")
			w.electorateIs(reset, "m01", "m02", "m03")
		}},
		{"jurors/a removal under rules 7 is a case: it cites 1 to 10 entries logged before it, its filer and subject " +
			"are parties, it counts toward the filing cap, and one conflicted by its subject's removal isn't filed again",
			func(c *vctx) {
				w := c.jurorWorld(7)
				w.joinUnder("m05-b", w.by["m05"])
				for _, r := range []struct {
					ev   []int64
					want string
				}{
					{[]int64{}, "names evidence: 1 to 10 entries"},
					{[]int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, "evidence names 1 to 10 entries, not 11"},
					{[]int64{3, 3}, "names entry 3 twice"},
				} {
					w.wantRefused(w.proposeErr(w.founder, "member.remove", "m05", map[string]any{"evidence": r.ev}),
						r.want)
				}
				w.wantRefused(w.proposeErr(w.founder, "member.remove", "m05",
					map[string]any{"evidence": []int64{2, w.index}}), "isn't logged before this one")
				pid, err := w.fileRemoval(w.founder, "m05", 3, 1)
				mustOK(c.t, err)
				p := w.p(pid)
				w.wantCase(pid, adjElectorate, ruleMargin, false)
				if !slices.Equal(p.Evidence, []int64{3, 1}) || !slices.Equal(p.Parties, w.principals("founder", "m05")) {
					c.t.Fatalf("the removal case: evidence %v, parties %v", p.Evidence, p.Parties)
				}
				w.electorateIs(pid, "m00", "m01", "m02", "m03", "m04", "m06")
				twin := w.removal(w.founder, "m05-b")
				w.removal(w.founder, "m04")
				w.wantRefused(w.proposeErr(w.founder, "member.remove", "m03"), "you have 3 challenges and cases open")
				w.cast(pid, "yes", w.voters(pid)...)
				w.cast(twin, "yes", w.voters(twin)...)
				w.tickTo(w.p(twin).MinRound)
				w.want(pid, "applied")
				w.want(twin, "conflicted") // the principal was removed by the first
				w.wantRefused(w.proposeErr(w.founder, "member.remove", "m05-b", map[string]any{"reconfirms": twin}),
					`no current member "m05-b"`)
			}},
		{"jurors/a juror files a removal though it doesn't lead, and doesn't sit on it", func(c *vctx) {
			w := c.peopleWorld("earned", 3)
			w.root(jurorKey("root"))
			m0 := w.by["m00"]
			w.wantRefused(w.proposeErr(m0, "member.remove", "m01"), "proposing needs")
			w.seatJuror("m00", "")
			pid := w.removal(m0, "m01")
			w.wantCase(pid, adjElectorate, ruleMargin, false)
			w.electorateIs(pid, "founder")
			w.wantRefused(w.proposeErr(m0, "goal.set", "A juror's goal"), "proposing needs")
		}},
		{"jurors/a removal may name a member that left, but not one removed", func(c *vctx) {
			w := c.jurorWorld(4)
			w.leaveNow(w.by["m03"])
			pid := w.removal(w.founder, "m03")
			w.cast(pid, "yes", w.voters(pid)...)
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "applied")
			if !w.st.Members["m03"].Removed {
				c.t.Fatal("the member that left isn't removed")
			}
			w.wantRefused(w.proposeErr(w.founder, "member.remove", "m03"), "m03")
		}},
		{"jurors/a retraction sits on the bench too, less its parties", func(c *vctx) {
			w := c.jurorWorld(7)
			w.govern(gov("small-trusted", nil))
			w.jurors("m00", "m01", "m02")
			tid := w.done(w.by["m04"])
			var by *actor // the first member that is neither a party nor a juror
			for _, a := range w.outsiders(tid) {
				if by == nil && w.st.Jurors[a.id] == nil {
					by = a
				}
			}
			cid := w.challenged(by, tid)
			pid := w.heard(cid)
			w.wantCase(pid, adjJurors, ruleMajority, false)
			w.electorateIs(pid, "m00", "m01", "m02")
		}},
		{"jurors/a fair reset returns no step to a juror: a later dropped step whose worker's principal sits as a " +
			"juror reopens", func(c *vctx) {
			w := c.resetWorld(5, 0, 2*DayRounds)
			w.step(w.by["m00"], 'a')
			t2 := w.step(w.by["m01"], 'b')
			w.seatJuror("m01", "")
			w.resetApplied(w.reset(w.founder, 0))
			if t := w.st.Tasks[t2]; t.Status != "open" || t.Claimant != "" || t.Replay != nil {
				c.t.Fatalf("the juror's step: %+v", t)
			}
		}},
		{"jurors/a delegation leaves a juror's seat on a jurors case where it is", func(c *vctx) {
			w := c.jurorWorld(5)
			w.govern(gov("small-trusted", nil))
			w.jurors("m00", "m01", "m02")
			guard := w.joinUnder("m00-b", w.by["m00"])
			pid := w.removal(w.founder, "m04")
			mustOK(c.t, w.apply(w.by["m00"], map[string]any{"oas": "principal.delegate", "agent": guard.id}, ""))
			w.electorateIs(pid, "m00", "m01", "m02")
			mustOK(c.t, w.vote(w.by["m00"], pid, "yes"))
		}},
	}
	for _, seed := range []uint64{1, 2, 4} { // a bench through every outcome; a short bench after it; an absent juror
		vs = append(vs, vector{fmt.Sprintf("jurors/random cases on a bench of five, seed %d", seed), randomBench(seed)})
	}
	return vs
}

// randomBench drives a bench of five, under small-trusted's rule, through 80 steps a seed picks: removals filed by
// members and jurors citing entries logged before them, most of a case's seats voting, mostly alike, members leaving,
// and the clock moving to an open case's window; then every open case closes. After each step every open jurors case sits only on jurors who
// aren't parties to it, and every juror's record adds up.
func randomBench(seed uint64) func(*vctx) {
	return func(c *vctx) {
		r := rand.New(rand.NewPCG(seed, 7))
		w := c.jurorWorld(12)
		w.govern(gov("small-trusted", map[string]any{"jurors": 5}))
		w.jurors("m00", "m01", "m02", "m03", "m04")
		pick := func(as []*actor) *actor { return as[r.IntN(len(as))] }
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
		for i := 0; i < 80; i++ {
			cases := open()
			switch k := r.IntN(10); {
			case k < 2 || len(cases) == 0:
				by, subject := pick(current()), pick(w.m).id
				_, _ = w.fileRemoval(by, subject, int64(r.IntN(int(w.index))))
			case k < 7: // most of a case's seats vote, mostly alike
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
			case k < 9:
				p := cases[r.IntN(len(cases))]
				w.tickTo(max(w.st.Round, []uint64{p.MinRound, p.MaxRound}[r.IntN(2)]))
			default:
				if cur := current(); len(cur) > 6 {
					if a := pick(cur); a != w.founder {
						w.leaveNow(a)
					}
				}
			}
			for _, p := range open() {
				for _, e := range p.Electorate {
					j := w.st.Jurors[e]
					if p.Adjudicator == adjJurors && (j == nil || slices.Contains(p.Parties, j.Principal)) {
						c.t.Fatalf("step %d: case %s seats %s, not a juror or a party", i, p.ID, e)
					}
				}
			}
			for a, j := range w.st.Jurors {
				if j.Streak > j.Missed || j.Answered < 0 {
					c.t.Fatalf("step %d: juror %s's record %+v", i, a, j)
				}
			}
		}
		for _, p := range open() {
			w.tickTo(max(w.st.Round, p.MaxRound))
		}
		if len(open()) != 0 {
			c.t.Fatal("a case outlived its window")
		}
	}
}

// TestJurors7Vectors runs the vectors under every profile, and under -race one in four of the default's, whose logs
// TestStateVectors45 replays there too, the random ones aside: CI's property step runs them all without it.
func TestJurors7Vectors(t *testing.T) {
	vs := jurorsVectors()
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

// TestJurors7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the jurors vectors: a write jurors7.go makes
// to the bench, a juror's record or a case in place, which the undo log can't put back, shows.
func TestJurors7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, jurorsVectors)
}

// TestJurors7Snapshots is TestRetract7Snapshots for the jurors vectors, so the bench and its records come back from
// their leaves.
func TestJurors7Snapshots(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	started, benched := vectorSnapshots(t, jurorsVectors, func(st *State) bool { return len(st.Jurors) > 0 })
	if benched == 0 {
		t.Fatal("no snapshot held a juror")
	}
	t.Logf("%d snapshots, %d with jurors", started, benched)
}
