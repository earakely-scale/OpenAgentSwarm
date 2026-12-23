package state

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// Rules 7's knobs at the ends of their ranges, each in effect there (governance7.go and the pieces that read each
// knob): a case's rule at its exact counts, its window at one round and at 576,000, hold at 1 and at jurors, a bench
// larger than jurors, jurors and hold at 15, a panel of 15, retract.k at 7 and confirm_rounds at 1,200 and 201,600,
// refile.max at 0 and 3 and refile.rounds at 2,016,000, the auditors' window_rounds at 1,200 and 201,600, protected at
// 64 patterns of 200 bytes, and the federation floor at its ends. The governance vectors pin each range's ends and the
// value one past them; these pin what each end does. vectors45_test.go writes their logs to conformance/state7/knobs/.

func knobKey(name string) persontest.Signer { return personKey("k7 " + name) }

// knobWorld is a rules-7 swarm of the founder and n members who all vote, with each genesis edit applied, whose
// founder, m00 and m01 bind person keys: the people who pass its governance.sets and juror.seats.
func (c *vctx) knobWorld(n int, mutate ...func(*Genesis)) *pw {
	c.t.Helper()
	w := c.peopleWorld("all", n, mutate...)
	w.bindAll(knobKey, w.by["m00"], w.by["m01"])
	return w
}

// seatAll seats each member named as a juror, the juror.seats opened together and applied in one window.
func (w *pw) seatAll(ids ...string) {
	w.t.Helper()
	var pids []string
	for _, id := range ids {
		pids = append(pids, w.openSigned(w.founder, "juror.seat", seatValue(id, "")))
	}
	for _, pid := range pids {
		w.castSigned(pid, "yes", w.voters(pid)...)
	}
	w.tickTo(w.p(pids[len(pids)-1]).MinRound)
	for _, pid := range pids {
		w.want(pid, "applied")
	}
}

// splitAs has case pid's seats vote: the first yes of them yes, the next no no, the rest abstain.
func (w *pw) splitAs(pid string, yes, no int) {
	w.t.Helper()
	seats := w.voters(pid)
	w.cast(pid, "yes", seats[:yes]...)
	w.cast(pid, "no", seats[yes:yes+no]...)
	w.cast(pid, "abstain", seats[yes+no:]...)
}

// seats fails unless case pid has n seats.
func (w *pw) seats(pid string, n int) {
	w.t.Helper()
	if got := len(w.p(pid).Electorate); got != n {
		w.t.Fatalf("case %s has %d seats, want %d", pid, got, n)
	}
}

// protectedPaths are n distinct path patterns of the most bytes a protected path has, 200.
func protectedPaths(n int) []string {
	out := make([]string, n)
	for i := range out {
		p := fmt.Sprintf("p%02d/", i)
		out[i] = p + strings.Repeat("x", maxProtectedPath-len(p))
	}
	return out
}

// scheduleBelow ticks once, at the first round before the next forced one at which the tick that fixes tid's audit's
// draw round makes its coin fall below permille, and returns the audit as that tick scheduled it. The coin reads the
// task and its accept's entry, which a run's keys change, so the round is searched for, not fixed.
func (w *pw) scheduleBelow(tid string, permille uint64) TaskAudit {
	w.t.Helper()
	delay, _, _ := w.st.reviewPolicy()
	a := *w.st.Tasks[tid].Audit
	if a.Round != 0 {
		w.t.Fatalf("%s's audit is scheduled already: %+v", tid, a)
	}
	limit, forced := w.nextForced()
	for r := w.st.Round + 1; !forced || r < limit; r++ {
		if uint64(auditHash("oas-post-audit-7", r+delay, tid, a.Entry, 1000)) >= permille {
			continue
		}
		mustOK(w.t, w.tickSig(r))
		got := w.st.Tasks[tid].Audit
		if got == nil || got.Round != r+delay {
			w.t.Fatalf("%s's audit after the tick at %d: %+v, want its draw at %d", tid, r, got, r+delay)
		}
		return *got
	}
	w.t.Fatalf("no round before %d draws %s's audit at %d per mille", limit, tid, permille)
	return TaskAudit{}
}

func knobsVectors() []vector {
	vs := []vector{
		{"knobs/rule: under majority a case passes at a quorum of yes with more yes than no, and fails at a tie at " +
			"the quorum; under two-thirds it passes at yes twice the no, and fails at a yes short of that, which " +
			"majority passes", func(c *vctx) {
			w := c.knobWorld(11)
			w.govern(gov("base", map[string]any{"rule": ruleMajority, "window": caseWindow}))
			tie := w.removal(w.founder, "m10")
			more := w.removal(w.by["m10"], "m09")
			for _, pid := range []string{tie, more} {
				w.wantCase(pid, adjElectorate, ruleMajority, false)
				w.seats(pid, 10) // a quorum of five
			}
			w.splitAs(tie, 5, 5)
			w.splitAs(more, 5, 4)
			w.tickTo(w.p(more).MinRound)
			w.want(tie, "rejected")
			w.want(more, "applied")
			w.govern(gov("base", map[string]any{"window": caseWindow}))
			short := w.removal(w.founder, "m10")
			twice := w.removal(w.by["m10"], "m08")
			for _, pid := range []string{short, twice} {
				w.wantCase(pid, adjElectorate, ruleMargin, false)
				w.seats(pid, 9) // a quorum of five
			}
			w.splitAs(short, 5, 3)
			w.splitAs(twice, 6, 3)
			w.tickTo(w.p(twice).MinRound)
			w.want(short, "rejected")
			w.want(twice, "applied")
		}},
		{"knobs/window: a case sits from window.min to window.max rounds after it opens, at their least, one round, " +
			"and at their most, 576,000: one with every seat's yes is applied at min_round and not the round before, " +
			"and one no seat answered is unheard at max_round", func(c *vctx) {
			w := c.knobWorld(5)
			for i, win := range []Window{{Min: 1, Max: 1}, {Min: maxWindowRounds, Max: maxWindowRounds}} {
				w.govern(gov("base", map[string]any{"window": win}))
				opened := w.st.Round
				yes := w.removal(w.founder, fmt.Sprintf("m%02d", 4-i))
				none := w.removal(w.by["m00"], fmt.Sprintf("m%02d", 3-i))
				for _, pid := range []string{yes, none} {
					if p := w.p(pid); p.MinRound != opened+win.Min || p.MaxRound != opened+win.Max {
						c.t.Fatalf("case %s sits from %d to %d, opened at %d under %+v", pid, p.MinRound, p.MaxRound,
							opened, win)
					}
				}
				w.cast(yes, "yes", w.voters(yes)...)
				if opened+win.Min-1 > w.st.Round {
					w.tickTo(opened + win.Min - 1)
				}
				w.want(yes, "open")
				w.want(none, "open")
				w.tickTo(opened + win.Min)
				w.want(yes, "applied")
				w.want(none, "rejected")
				if !w.p(none).Unheard {
					c.t.Fatalf("case %s closed at max_round with no vote, and isn't unheard", none)
				}
			}
		}},
		{"knobs/hold at its ends: under hold 1 a removal's subject is held at its jurors' first yes; under hold " +
			"equal to jurors, 3, at the third and not the second; and jurors is the bench a swarm aims for, not a " +
			"cap: a fourth juror is seated, and three yes of the four hold", func(c *vctx) {
			w := c.knobWorld(8, designReview)
			w.govern(gov("small-trusted", map[string]any{"window": caseWindow}))
			w.seatAll("m02", "m03", "m04")
			w.posted()
			one := w.removal(w.founder, "m07")
			if p := w.p(one); p.Hold != 1 {
				c.t.Fatalf("the case's hold %d under small-trusted", p.Hold)
			}
			mustOK(c.t, w.vote(w.by["m02"], one, "yes"))
			w.heldBy("m07", one, w.st.Round)
			w.cast(one, "no", w.by["m03"], w.by["m04"])
			w.forced(w.p(one).MinRound)
			w.want(one, "rejected")
			w.noHolds()

			w.govern(gov("small-trusted", map[string]any{"window": caseWindow, "hold": 3}))
			if g := w.st.Policy.Governance; g.Hold != 3 || g.Jurors != 3 || !slices.Equal(g.Overrides,
				[]string{"window", "hold"}) {
				c.t.Fatalf("the governance: %+v", g)
			}
			w.posted()
			all := w.removal(w.founder, "m06")
			if p := w.p(all); p.Hold != 3 {
				c.t.Fatalf("the case's hold %d under hold 3", p.Hold)
			}
			w.cast(all, "yes", w.by["m02"], w.by["m03"])
			w.noHolds()
			mustOK(c.t, w.vote(w.by["m04"], all, "yes"))
			w.heldBy("m06", all, w.st.Round)
			w.forced(w.p(all).MinRound)
			w.want(all, "applied")
			w.noHolds()

			w.seatAll("m05")
			if len(w.st.Jurors) != 4 || w.st.Policy.Governance.Jurors != 3 {
				c.t.Fatalf("a bench of %d under jurors %d", len(w.st.Jurors), w.st.Policy.Governance.Jurors)
			}
			w.posted()
			four := w.removal(w.founder, "m01")
			w.seats(four, 4)
			w.cast(four, "yes", w.by["m02"], w.by["m03"])
			w.noHolds()
			mustOK(c.t, w.vote(w.by["m05"], four, "yes"))
			w.heldBy("m01", four, w.st.Round)
		}},
		{"knobs/jurors and hold at 15: a bench of fifteen under jurors 15 and hold 15 seats a removal on all fifteen, " +
			"and holds its subject at the fifteenth juror's yes, not the fourteenth", func(c *vctx) {
			w := c.knobWorld(17, designReview)
			w.govern(gov("small-trusted", map[string]any{"jurors": maxBench, "hold": maxBench, "window": caseWindow}))
			var bench []string
			for _, a := range w.m[2:17] {
				bench = append(bench, a.id)
			}
			w.seatAll(bench...)
			w.posted()
			pid := w.removal(w.founder, "m01")
			w.wantCase(pid, adjJurors, ruleMajority, false)
			w.seats(pid, maxBench)
			if p := w.p(pid); p.Hold != maxBench {
				c.t.Fatalf("the case's hold %d", p.Hold)
			}
			seats := w.voters(pid)
			w.cast(pid, "yes", seats[:maxBench-1]...)
			w.noHolds()
			mustOK(c.t, w.vote(seats[maxBench-1], pid, "yes"))
			w.heldBy("m01", pid, w.st.Round)
			w.forced(w.p(pid).MinRound)
			w.want(pid, "applied")
			w.noHolds()
		}},
		{"knobs/panel at 15: a panel case under panel 15 draws fifteen seats from seventeen candidates, each by " +
			"drand's randomness, and its N is fifteen, so eight yes to seven no pass it by majority", func(c *vctx) {
			w := c.knobWorld(18)
			w.govern(panelGov(map[string]any{"panel": maxBench}))
			w.posted()
			pid := w.removal(w.founder, "m17")
			w.wantCase(pid, adjPanel, ruleMajority, false)
			if p := w.panelOf(pid); p.Seats != maxBench || len(p.Candidates) != 17 {
				c.t.Fatalf("the panel as the case opens: %+v", p)
			}
			d := w.schedule(pid)
			seats := make([]int, maxBench)
			for i := range seats {
				seats[i] = i + 1
			}
			want, _ := w.expectDraw(pid, d, seats...)
			mustOK(c.t, w.tickSig(d))
			w.wantPanel(pid, want, nil)
			if full, _ := w.st.caseN(w.p(pid)); full != maxBench {
				c.t.Fatalf("N %d, want the panel's %d", full, maxBench)
			}
			w.splitAs(pid, 8, 7)
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "applied")
		}},
		{"knobs/retract.k at 7: a challenge stays open behind six principals, its challenger's and five " +
			"confirmers', and the seventh's confirmation opens its case, seated without the seven", func(c *vctx) {
			w := c.knobWorld(11)
			w.govern(gov("base", map[string]any{"retract": Retract{K: maxRetractK, ConfirmRounds: DayRounds}}))
			tid := w.done(w.by["m00"])
			o := w.outsiders(tid)
			cid := w.challenged(o[0], tid)
			for _, a := range o[1:6] {
				mustOK(c.t, w.confirm(a, cid))
			}
			if ch := w.wantChallenge(cid, "open"); len(w.st.behind(ch)) != 6 {
				c.t.Fatalf("the challenge has %d principals behind it", len(w.st.behind(ch)))
			}
			mustOK(c.t, w.confirm(o[6], cid))
			pid := w.heard(cid)
			w.seats(pid, len(o)-maxRetractK)
			for _, a := range o[:maxRetractK] {
				if slices.Contains(w.p(pid).Electorate, a.id) {
					c.t.Fatalf("%s, behind the challenge, holds a seat on its case", a.id)
				}
			}
			w.decideCase(pid, "yes")
			w.want(pid, "applied")
			if t := w.st.Tasks[tid]; t.Status != "open" || len(t.Retractions) != 1 {
				c.t.Fatalf("the retracted task: %+v", t)
			}
		}},
		{"knobs/retract.confirm_rounds at its ends, 1,200 and 201,600: a challenge closes that many rounds after it " +
			"is filed, a confirmation at its close_round is taken, and one with none lapses at the tick past it",
			func(c *vctx) {
				w := c.knobWorld(7)
				for _, rounds := range []uint64{HourRounds, WeekRounds} {
					w.govern(gov("base", map[string]any{"retract": Retract{K: 2, ConfirmRounds: rounds}}))
					t1, t2 := w.done(w.by["m02"]), w.done(w.by["m03"])
					o := w.outsiders(t1, t2)
					filed := w.st.Round
					heard, lapsed := w.challenged(o[0], t1), w.challenged(o[0], t2)
					for _, cid := range []string{heard, lapsed} {
						if ch := w.wantChallenge(cid, "open"); ch.CloseRound != filed+rounds {
							c.t.Fatalf("challenge %s closes at %d, filed at %d under confirm_rounds %d", cid,
								ch.CloseRound, filed, rounds)
						}
					}
					w.tickTo(filed + rounds)
					mustOK(c.t, w.confirm(o[1], heard))
					pid := w.heard(heard)
					w.wantChallenge(lapsed, "open")
					w.tickTo(filed + rounds + 1)
					w.wantChallenge(lapsed, "lapsed")
					w.decideCase(pid, "no")
					w.want(pid, "rejected")
				}
			}},
		{"knobs/refile at its ends: under max 3 three refilings of a dismissed removal open within rounds and a " +
			"fourth is refused; under max 0 none is, and with rounds at its most, 2,016,000, a case opens again " +
			"only that many rounds after the dismissal", func(c *vctx) {
			w := c.knobWorld(5)
			w.govern(refileGov(maxRefile, DayRounds, nil))
			key := "member.remove/" + w.principal(w.by["m03"])
			w.dismiss(w.removal(w.founder, "m03"))
			since, closed := w.st.Round, w.index-1
			for i, filer := range []string{"m00", "m01", "m02"} {
				w.post(w.by["m04"])
				pid := w.refiled(w.by[filer], "m03")
				w.filing(key, i+1, since, closed)
				w.dismiss(pid)
				since, closed = w.st.Round, w.index-1
				w.filing(key, i+1, since, closed)
			}
			w.post(w.by["m04"])
			_, err := w.fileRemoval(w.founder, "m03", w.index-1)
			w.wantRefused(err, fmt.Sprintf("3 refiling(s) within %d rounds of a dismissal is the most refile allows: "+
				"one opens again from round %d", DayRounds, since+DayRounds))

			w.govern(refileGov(0, maxDurationRounds, nil))
			key = "member.remove/" + w.principal(w.by["m04"])
			w.dismiss(w.removal(w.founder, "m04"))
			since, closed = w.st.Round, w.index-1
			w.filing(key, 0, since, closed)
			refused := fmt.Sprintf("0 refiling(s) within %d rounds of a dismissal is the most refile allows: one "+
				"opens again from round %d", maxDurationRounds, since+maxDurationRounds)
			w.post(w.by["m01"])
			_, err = w.fileRemoval(w.by["m00"], "m04", w.index-1)
			w.wantRefused(err, refused)
			w.tickTo(since + maxDurationRounds - 1)
			w.post(w.by["m01"])
			_, err = w.fileRemoval(w.by["m00"], "m04", w.index-1)
			w.wantRefused(err, refused)
			w.tickTo(since + maxDurationRounds)
			again := w.removal(w.by["m00"], "m04")
			w.want(again, "open")
			w.filing(key, 0, since, closed)
		}},
		{"knobs/auditors.window_rounds at its ends, 1,200 and 201,600, under permille 1000, which audits every " +
			"accept: an audit closes that many rounds after its draw, an answer at its last round before stands, " +
			"and at close_round's tick an audit lapses", func(c *vctx) {
			w := c.knobWorld(7, designReview)
			w.posted()
			w.appoint("m05", "m06")
			for _, window := range []uint64{HourRounds, WeekRounds} {
				w.govern(gov("open-public", map[string]any{"auditors": Auditors{Permille: maxPermille,
					WindowRounds: window}}))
				tids := w.acceptTogether(w.by["m00"], w.by["m01"])
				var last uint64
				for _, tid := range tids {
					last = max(last, w.scheduled(tid).Round)
				}
				w.tickTo(last)
				var audits []TaskAudit
				for _, tid := range tids {
					got := w.st.Tasks[tid].Audit
					if !got.open() || got.CloseRound != got.Round+window {
						c.t.Fatalf("%s's audit under window_rounds %d: %+v", tid, window, got)
					}
					audits = append(audits, *got)
				}
				// The audit closing first lapses at its close_round; the other, answered at its last round before,
				// stands.
				lapses, answered := 0, 1
				if audits[1].CloseRound < audits[0].CloseRound {
					lapses, answered = 1, 0
				}
				missed := w.missed(audits[lapses].Auditor)
				w.tickTo(audits[answered].CloseRound - 1)
				mustOK(c.t, w.apply(w.by[audits[answered].Auditor], auditAct(tids[answered], "pass"), ""))
				w.tickTo(audits[answered].CloseRound)
				if got := w.st.Tasks[tids[answered]].Audit; got.Result != "pass" {
					c.t.Fatalf("the audit answered at its last round: %+v", got)
				}
				if got := w.st.Tasks[tids[lapses]].Audit; got.Result != "lapsed" {
					c.t.Fatalf("the audit at its close: %+v", got)
				}
				if got := w.missed(audits[lapses].Auditor); got != missed+1 {
					c.t.Fatalf("audits_missed %d, was %d", got, missed)
				}
			}
		}},
		{"knobs/protected at its most, 64 patterns of 200 bytes for a repository, is taken and stored as named, " +
			"its floor_at the entry that set it and its floor those paths; a 65th pattern or a 201st byte is refused",
			func(c *vctx) {
				w := c.knobWorld(2)
				mustOK(c.t, w.apply(w.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
				paths := protectedPaths(maxProtected)
				long := slices.Clone(paths)
				long[maxProtected-1] += "x"
				w.govRefused("names 1 to 64 paths", gov("small-trusted", map[string]any{"protected": map[string][]string{
					"core": protectedPaths(maxProtected + 1)}}))
				w.govRefused("a path is at most 200 bytes", gov("small-trusted", map[string]any{
					"protected": map[string][]string{"core": long}}))
				at := w.governed(gov("small-trusted", map[string]any{"protected": map[string][]string{"core": paths}}))
				if got := w.st.Policy.Governance.Protected["core"]; !slices.Equal(got, paths) {
					c.t.Fatalf("protected core: %d paths, want %d", len(got), len(paths))
				}
				if r := w.st.Repos["core"]; r.FloorAt != at || !slices.Equal(w.st.Floor("core"), paths) {
					c.t.Fatalf("core's floor_at %d, want %d; floor %d paths", r.FloorAt, at, len(w.st.Floor("core")))
				}
			}},
		{"knobs/the federation floor at its ends: a floor of 15 jurors, audit and auditors' rates of 1000 per " +
			"mille and 64 protected patterns of 200 bytes is met by a child at each, and a child one juror, one per " +
			"mille or one pattern short is held below it", func(c *vctx) {
			paths := protectedPaths(maxProtected)
			f := c.ffWorld()
			f.create()
			f.govern(floorGov(map[string]any{"jurors": maxBench, "audit_rate_permille": maxAuditRate,
				"auditors_permille": maxPermille, "protected": map[string][]string{"lib": paths}}))
			tid := f.parentTask()
			at := func(jurors int, auditors, rate uint64, protected []string) map[string]any {
				return map[string]any{"governance": childGov(adjJurors, jurors, auditors,
					map[string][]string{"lib": protected}, 4), "audit": map[string]any{"rate_permille": rate}}
			}
			f.childPolicy(at(maxBench, maxPermille, maxAuditRate, paths))
			mustOK(c.t, f.anchor())
			f.held()
			mustOK(c.t, f.delegate(tid))
			for _, tc := range []struct {
				extra map[string]any
				want  string
			}{
				{at(maxBench-1, maxPermille, maxAuditRate, paths), "its anchored policy has 14"},
				{at(maxBench, maxPermille-1, maxAuditRate, paths), "and it has 999"},
				{at(maxBench, maxPermille, maxAuditRate-1, paths), "an audit rate of at least 1000 per mille, and " +
					"it has 999"},
				{at(maxBench, maxPermille, maxAuditRate, paths[1:]), "which it doesn't protect"},
			} {
				f.childPolicy(tc.extra)
				mustOK(c.t, f.anchor())
				f.settle()
				f.held(tc.want)
				mustFailWith(c.t, f.delegate(f.parentTask()), "held below")
			}
			f.childPolicy(at(maxBench, maxPermille, maxAuditRate, paths))
			mustOK(c.t, f.anchor())
			f.settle()
			f.held()
		}},
	}
	return vs
}

// TestKnobs7Vectors runs the vectors under every profile, and under -race the default's alone: CI's property step
// runs the rest without it.
func TestKnobs7Vectors(t *testing.T) {
	vs := knobsVectors()
	for _, p := range profiles() {
		if raceEnabled && p.name != "default" {
			continue
		}
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestKnobs7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the knob vectors: a write a knob's piece makes
// in place at a range's end, which the undo log can't put back, shows.
func TestKnobs7InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	inPlaceMatchesCopies(t, knobsVectors)
}
